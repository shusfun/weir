package center

// 本文件是订阅快照的进程内缓存：每用户最近摘要与当前覆盖行，按用户数设上限。

import (
	"encoding/json"
	"fmt"
	"sync"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
)

type subSnapshotCacheEntry struct {
	lastDigest     string
	digestLoaded   bool
	override       *ent.SubSnapshot
	overrideLoaded bool
	overrideGen    uint64
	lastAccess     uint64
}

// subSnapshotCache 缓存每用户最近快照摘要与当前覆盖行，保证摘要不变或无覆盖时零读零写。
// 内存按用户数设上限，避免长期运行后无界增长。
type subSnapshotCache struct {
	mu              sync.Mutex
	store           *store.Store
	seq             uint64
	overrideSeq     uint64
	overrideBaseGen uint64
	entries         map[int]*subSnapshotCacheEntry
}

// resetStoreLocked 在检测到缓存绑定的 store 与 st 不一致时，整体重置缓存到 st。
// 当从另一个非空 store 切换过来时推进 overrideBaseGen 使旧读回填失效，并返回 true 表示调用方应按未加载处理。
func (c *subSnapshotCache) resetStoreLocked(st *store.Store) (switched bool) {
	if c.store == st {
		return false
	}
	switched = c.store != nil
	if switched {
		c.overrideSeq++
		c.overrideBaseGen = c.overrideSeq
	}
	c.store = st
	c.entries = nil
	c.seq = 0
	return switched
}

func (c *subSnapshotCache) entryLocked(st *store.Store, uid int) *subSnapshotCacheEntry {
	c.resetStoreLocked(st)
	if c.entries == nil {
		c.entries = make(map[int]*subSnapshotCacheEntry)
	}
	e, ok := c.entries[uid]
	if ok {
		c.seq++
		e.lastAccess = c.seq
		return e
	}
	if len(c.entries) >= subSnapshotCacheMaxUsers {
		oldestID := 0
		var oldestSeq uint64
		for id, cur := range c.entries {
			if oldestID == 0 || cur.lastAccess < oldestSeq {
				oldestID = id
				oldestSeq = cur.lastAccess
			}
		}
		if oldestID != 0 {
			delete(c.entries, oldestID)
			// 驱逐后若旧读在回填前被唤醒，推进 baseGen 强制丢弃旧结果并重读。
			c.overrideSeq++
			c.overrideBaseGen = c.overrideSeq
		}
	}
	c.seq++
	e = &subSnapshotCacheEntry{lastAccess: c.seq}
	c.entries[uid] = e
	return e
}

func (c *subSnapshotCache) overrideGenLocked(uid int) uint64 {
	if c.entries != nil {
		if e, ok := c.entries[uid]; ok && e.overrideGen != 0 {
			return e.overrideGen
		}
	}
	return c.overrideBaseGen
}

func (c *subSnapshotCache) getDigest(st *store.Store, uid int) (digest string, loaded bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.store != st || c.entries == nil {
		return "", false
	}
	e, ok := c.entries[uid]
	if !ok || !e.digestLoaded {
		return "", false
	}
	c.seq++
	e.lastAccess = c.seq
	return e.lastDigest, true
}

// setDigest 写入用户最近快照摘要。若传入 store 与缓存不一致，会先整体重置缓存到新 store，再按未加载重新写入。
func (c *subSnapshotCache) setDigest(st *store.Store, uid int, digest string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entryLocked(st, uid)
	e.lastDigest = digest
	e.digestLoaded = true
}

// getOverrideWithGen 读取用户当前覆盖行与代次。若传入 store 与缓存不一致，会先整体重置缓存到新 store，再按未加载返回。
func (c *subSnapshotCache) getOverrideWithGen(st *store.Store, uid int) (snap *ent.SubSnapshot, loaded bool, gen uint64, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.resetStoreLocked(st) || c.entries == nil {
		return nil, false, c.overrideBaseGen, nil
	}
	gen = c.overrideGenLocked(uid)
	e, ok := c.entries[uid]
	if !ok || !e.overrideLoaded {
		return nil, false, gen, nil
	}
	c.seq++
	e.lastAccess = c.seq
	cp, err := cloneSubSnapshot(e.override)
	if err != nil {
		return nil, true, gen, err
	}
	return cp, true, gen, nil
}

// setOverride 无代次写入覆盖行，仅允许在已持有 sub-snapshot:<uid> 锁的路径上调用。
// 若传入 store 与缓存不一致，会先整体重置缓存到新 store，再按未加载重新写入。
func (c *subSnapshotCache) setOverride(st *store.Store, uid int, snap *ent.SubSnapshot) error {
	cp, err := cloneSubSnapshot(snap)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entryLocked(st, uid)
	c.overrideSeq++
	e.override = cp
	e.overrideLoaded = true
	e.overrideGen = c.overrideSeq
	return nil
}

// setOverrideIfGen 仅当当前用户的覆盖代次仍等于 expectedGen 时才回填缓存，防止并发清除或改写被旧读覆盖。
// 若传入 store 与缓存不一致（且原 store 非空），会先整体重置缓存到新 store，再按未加载返回 (false, nil) 交由调用方重试。
func (c *subSnapshotCache) setOverrideIfGen(st *store.Store, uid int, expectedGen uint64, snap *ent.SubSnapshot) (bool, error) {
	cp, err := cloneSubSnapshot(snap)
	if err != nil {
		return false, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.resetStoreLocked(st) {
		return false, nil
	}
	if c.overrideGenLocked(uid) != expectedGen {
		return false, nil
	}
	e := c.entryLocked(st, uid)
	c.overrideSeq++
	e.override = cp
	e.overrideLoaded = true
	e.overrideGen = c.overrideSeq
	return true, nil
}

func (c *subSnapshotCache) evictUsers(st *store.Store, uids []int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.store != st || c.entries == nil {
		return
	}
	removed := false
	for _, uid := range uids {
		if _, ok := c.entries[uid]; ok {
			delete(c.entries, uid)
			removed = true
		}
	}
	if removed {
		c.overrideSeq++
		c.overrideBaseGen = c.overrideSeq
	}
}

func cloneJSONValue(v any) (any, error) {
	switch x := v.(type) {
	case nil, string, float64, bool, json.Number:
		return x, nil
	case map[string]any:
		if x == nil {
			return map[string]any(nil), nil
		}
		cp := make(map[string]any, len(x))
		for k, elem := range x {
			cloned, err := cloneJSONValue(elem)
			if err != nil {
				return nil, err
			}
			cp[k] = cloned
		}
		return cp, nil
	case []any:
		if x == nil {
			return []any(nil), nil
		}
		cp := make([]any, len(x))
		for i, elem := range x {
			cloned, err := cloneJSONValue(elem)
			if err != nil {
				return nil, err
			}
			cp[i] = cloned
		}
		return cp, nil
	default:
		return nil, fmt.Errorf("快照输入含不支持的类型 %T", v)
	}
}

func cloneSubSnapshot(snap *ent.SubSnapshot) (*ent.SubSnapshot, error) {
	if snap == nil {
		return nil, nil
	}
	cp := *snap
	if snap.OverrideAt != nil {
		t := *snap.OverrideAt
		cp.OverrideAt = &t
	}
	if snap.Inputs != nil {
		cloned, err := cloneJSONValue(snap.Inputs)
		if err != nil {
			return nil, err
		}
		inputs, ok := cloned.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("快照输入根节点类型无效 %T", cloned)
		}
		cp.Inputs = inputs
	}
	return &cp, nil
}
