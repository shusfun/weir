package kernels

import (
	"embed"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/shusfun/weir/internal/kernelconf"
)

//go:embed drivers/*.yaml
var builtinFS embed.FS

type resolvedDriver struct {
	drv  kernelconf.Driver
	full string
	err  error
}

type driverResolveCache struct {
	snapshot map[string]Saved
	mu       sync.RWMutex
	entries  map[string]resolvedDriver
}

var (
	builtinOnce          sync.Once
	builtinDrivers       map[string]string
	builtinDriverNames   []string
	builtinResolvedOnce  sync.Once
	builtinResolvedCache map[string]resolvedDriver
)

func loadBuiltin() {
	builtinOnce.Do(func() {
		out := map[string]string{}
		files, _ := builtinFS.ReadDir("drivers")
		for _, f := range files {
			b, err := builtinFS.ReadFile("drivers/" + f.Name())
			if err == nil {
				out[strings.TrimSuffix(f.Name(), ".yaml")] = string(b)
			}
		}
		names := make([]string, 0, len(out))
		for n := range out {
			names = append(names, n)
		}
		sort.Strings(names)
		builtinDrivers = out
		builtinDriverNames = names
	})
}

func builtinMap() map[string]string {
	loadBuiltin()
	return builtinDrivers
}

func builtinNames() []string {
	loadBuiltin()
	return append([]string(nil), builtinDriverNames...)
}

func builtinResolvedMap() map[string]resolvedDriver {
	builtinResolvedOnce.Do(func() {
		src := builtinMap()
		lookup := func(name string) (string, bool) {
			t, ok := src[name]
			return t, ok
		}
		out := make(map[string]resolvedDriver, len(src))
		for name, text := range src {
			drv, full, err := resolveDriverText(name, text, lookup)
			out[name] = resolvedDriver{drv: drv, full: full, err: err}
		}
		builtinResolvedCache = out
	})
	return builtinResolvedCache
}

// Builtin 返回内置驱动的只读副本：名称 → 原文。
func Builtin() map[string]string {
	src := builtinMap()
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

// Saved 是中心保存的一个驱动版本：覆盖同名内置驱动，或新增。Disabled 表示停用；Text 为空表示恢复内置。
type Saved struct {
	Name     string
	Text     string
	Disabled bool
}

// Drivers 合并内置与保存的驱动，按名称解析 extends，按内核版本选用。
type Drivers struct {
	Saved map[string]Saved // 每个名称最新的保存版本
	cache *driverResolveCache
}

// NewDrivers 构造带并发安全解析缓存的驱动集合；独立复制 Saved 快照并在原地改写 Saved 时自动失效缓存。
func NewDrivers(saved map[string]Saved) Drivers {
	var cloned, snapshot map[string]Saved
	if len(saved) > 0 {
		cloned = make(map[string]Saved, len(saved))
		snapshot = make(map[string]Saved, len(saved))
		for k, v := range saved {
			cloned[k] = v
			snapshot[k] = v
		}
	}
	return Drivers{
		Saved: cloned,
		cache: &driverResolveCache{
			snapshot: snapshot,
			entries:  map[string]resolvedDriver{},
		},
	}
}

func (d Drivers) cacheValid() bool {
	if d.cache == nil || len(d.Saved) != len(d.cache.snapshot) {
		return false
	}
	for k, v := range d.Saved {
		sv, ok := d.cache.snapshot[k]
		if !ok || sv != v {
			return false
		}
	}
	return true
}

func (d Drivers) hasTextOverride() bool {
	for _, s := range d.Saved {
		if s.Text != "" {
			return true
		}
	}
	return false
}

// Entry 是管理页上的一个驱动。
type Entry struct {
	Name       string `json:"name"`
	Kernel     string `json:"kernel"`
	MinVersion string `json:"min_version"`
	MaxVersion string `json:"max_version,omitempty"` // 半开区间上界（不含）
	Extends    string `json:"extends,omitempty"`
	Source     string `json:"source"` // builtin / custom / modified
	Disabled   bool   `json:"disabled"`
	Text       string `json:"text"`
	Error      string `json:"error,omitempty"`
}

// source 返回某名称当前生效的原文（停用的也能被继承，只是不参与选用）。
func (d Drivers) source(name string) (string, bool) {
	if s, ok := d.Saved[name]; ok && s.Text != "" {
		return s.Text, true
	}
	t, ok := builtinMap()[name]
	return t, ok
}

func resolveDriverText(name, text string, lookup func(string) (string, bool)) (kernelconf.Driver, string, error) {
	drv, full, err := kernelconf.Resolve(text, lookup)
	if err != nil {
		return drv, "", fmt.Errorf("%s：%w", name, err)
	}
	if drv.Name != name {
		return drv, "", fmt.Errorf("驱动 %s 里写的名称是 %s", name, drv.Name)
	}
	return drv, full, nil
}

func (d Drivers) resolveUncached(name string) resolvedDriver {
	text, ok := d.source(name)
	if !ok {
		return resolvedDriver{err: fmt.Errorf("没有驱动 %s", name)}
	}
	drv, full, err := resolveDriverText(name, text, d.source)
	return resolvedDriver{drv: drv, full: full, err: err}
}

// Resolve 解析某名称的驱动，返回展开后的驱动与全文。
func (d Drivers) Resolve(name string) (kernelconf.Driver, string, error) {
	if !d.hasTextOverride() {
		if res, ok := builtinResolvedMap()[name]; ok {
			return res.drv.Clone(), res.full, res.err
		}
		return kernelconf.Driver{}, "", fmt.Errorf("没有驱动 %s", name)
	}
	useCache := d.cacheValid()
	if useCache {
		d.cache.mu.RLock()
		res, hit := d.cache.entries[name]
		d.cache.mu.RUnlock()
		if hit {
			return res.drv.Clone(), res.full, res.err
		}
	}
	res := d.resolveUncached(name)
	if useCache {
		d.cache.mu.Lock()
		if prev, hit := d.cache.entries[name]; hit {
			res = prev
		} else {
			d.cache.entries[name] = res
		}
		d.cache.mu.Unlock()
	}
	return res.drv.Clone(), res.full, res.err
}

func (d Drivers) names() []string {
	if !d.hasTextOverride() {
		return builtinNames()
	}
	builtin := builtinMap()
	set := make(map[string]bool, len(builtin)+len(d.Saved))
	for n := range builtin {
		set[n] = true
	}
	for n, s := range d.Saved {
		if s.Text != "" || set[n] {
			set[n] = true
		}
	}
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func (d Drivers) disabled(name string) bool {
	s, ok := d.Saved[name]
	return ok && s.Disabled
}

// Select 返回适用于该内核版本的驱动：版本区间覆盖它、没有停用、min_version 最高者。
func (d Drivers) Select(kernel, version string) (kernelconf.Driver, string, error) {
	var best *kernelconf.Driver
	var bestText string
	for _, name := range d.names() {
		if d.disabled(name) {
			continue
		}
		drv, full, err := d.Resolve(name)
		if err != nil {
			// 同一内核的驱动坏了：可能它本该被选中，不悄悄换成别的。
			if text, _ := d.source(name); kernelconf.RawField(text, "kernel") == kernel {
				return kernelconf.Driver{}, "", err
			}
			continue
		}
		if drv.Kernel != kernel || !drv.Covers(version) {
			continue
		}
		if best == nil {
			c := drv
			best, bestText = &c, full
		} else if cmp, err := kernelconf.CompareVersionsStrict(drv.MinVersion, best.MinVersion); err != nil {
			return kernelconf.Driver{}, "", err
		} else if cmp > 0 {
			c := drv
			best, bestText = &c, full
		}
	}
	if best == nil {
		return kernelconf.Driver{}, "", fmt.Errorf("没有适用于 %s %s 的驱动", kernel, version)
	}
	return *best, bestText, nil
}

// Newest 返回某内核 min_version 最高的可用驱动（还没有任何已下载版本时，用它的方案建节点）。
func (d Drivers) Newest(kernel string) (kernelconf.Driver, bool) {
	var best *kernelconf.Driver
	for _, name := range d.names() {
		if d.disabled(name) {
			continue
		}
		drv, _, err := d.Resolve(name)
		if err != nil || drv.Kernel != kernel {
			continue
		}
		if best == nil {
			c := drv
			best = &c
		} else if cmp, err := kernelconf.CompareVersionsStrict(drv.MinVersion, best.MinVersion); err == nil && cmp > 0 {
			c := drv
			best = &c
		}
	}
	if best == nil {
		return kernelconf.Driver{}, false
	}
	return *best, true
}

// List 列出全部驱动（管理页与 dsh 查看用）。
func (d Drivers) List() []Entry {
	builtin := builtinMap()
	out := []Entry{}
	for _, name := range d.names() {
		text, _ := d.source(name)
		e := Entry{Name: name, Text: text, Disabled: d.disabled(name), Source: "builtin"}
		if s, ok := d.Saved[name]; ok && s.Text != "" {
			e.Source = "custom"
			if _, isBuiltin := builtin[name]; isBuiltin {
				e.Source = "modified"
			}
		}
		if drv, _, err := d.Resolve(name); err != nil {
			e.Error = err.Error()
		} else {
			e.Kernel, e.MinVersion, e.MaxVersion = drv.Kernel, drv.MinVersion, drv.MaxVersion
		}
		e.Extends = kernelconf.RawField(text, "extends")
		if e.Kernel == "" {
			e.Kernel = kernelconf.RawField(text, "kernel")
		}
		out = append(out, e)
	}
	return out
}

// ParseVersion 严格解析内核版本号。
func ParseVersion(v string) ([]int, error) { return kernelconf.ParseVersion(v) }

// CompareVersionsStrict 严格解析并按数字段比较两个版本号：a<b 返回负数。
func CompareVersionsStrict(a, b string) (int, error) {
	return kernelconf.CompareVersionsStrict(a, b)
}
