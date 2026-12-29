package center

import (
	"container/list"
	"context"
	"sort"
	"sync"
	"time"

	"github.com/shusfun/weir/packages/clientproto"
)

const (
	clientNonceCap       = 65536
	clientNonceTTL       = 2 * clientproto.MaxClockSkew * time.Second
	clientDigestCacheCap = 4096
	clientDigestCacheTTL = 60 * time.Second
	clientPollTimeout    = 25 * time.Second
	clientPollInterval   = 60
	clientSweepInterval  = 60 * time.Second
	clientMaxConnsGlobal = 512
	clientMaxConnsUser   = 8
	clientMaxSweepDevs   = 512
)

type clientNonceKey struct {
	deviceID int64
	nonce    string
}

type clientNonceEntry struct {
	key     clientNonceKey
	expires time.Time
}

type clientDigestKey struct {
	linkID int
	target string
}

type clientDigestEntry struct {
	key    clientDigestKey
	digest string
	at     time.Time
}

type clientTelemetryRateEntry struct {
	deviceID int
	last     time.Time
}

// clientChannel holds in-memory client channel state. Zero value is ready to use.
// Nonce replay protection stays strictly in memory (bounded LRU/expiry queue) to keep idle traffic zero-write.
type clientChannel struct {
	mu         sync.Mutex
	now        func() time.Time
	nonces     map[clientNonceKey]*list.Element
	nonceOrder *list.List

	// Digest cache keyed by (link_id, target) to avoid redundant renders and DB writes on idle Hello calls.
	digests     map[clientDigestKey]*list.Element
	digestOrder *list.List

	// Online presence and connection counters populated by long-poll handlers (BE2).
	online      map[int]int
	perUser     map[int]int
	total       int
	pollTimeout time.Duration

	// Per-device telemetry rate limiter (1 report per 50s, bounded to 4096 entries).
	telemetry      map[int]*list.Element
	telemetryOrder *list.List

	sweepOnce sync.Once
	sweepKick chan struct{}
}

func (s *Server) clientNow() time.Time {
	s.client.mu.Lock()
	fn := s.client.now
	s.client.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return time.Now()
}

// seen records (deviceID, nonce) with TTL = 2*MaxClockSkew and returns true if it is still active (replay).
// When the cache reaches clientNonceCap, the earliest-expiring entry is evicted.
func (ch *clientChannel) seen(deviceID int64, nonce string, now time.Time) bool {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if ch.nonces == nil {
		ch.nonces = make(map[clientNonceKey]*list.Element)
		ch.nonceOrder = list.New()
	}
	for elem := ch.nonceOrder.Front(); elem != nil; {
		next := elem.Next()
		ent := elem.Value.(clientNonceEntry)
		if ent.expires.After(now) {
			break
		}
		ch.nonceOrder.Remove(elem)
		delete(ch.nonces, ent.key)
		elem = next
	}
	key := clientNonceKey{deviceID: deviceID, nonce: nonce}
	if elem, ok := ch.nonces[key]; ok {
		ent := elem.Value.(clientNonceEntry)
		if ent.expires.After(now) {
			return true
		}
		ch.nonceOrder.Remove(elem)
		delete(ch.nonces, key)
	}
	for len(ch.nonces) >= clientNonceCap {
		front := ch.nonceOrder.Front()
		if front == nil {
			break
		}
		ent := front.Value.(clientNonceEntry)
		ch.nonceOrder.Remove(front)
		delete(ch.nonces, ent.key)
	}
	elem := ch.nonceOrder.PushBack(clientNonceEntry{
		key:     key,
		expires: now.Add(clientNonceTTL),
	})
	ch.nonces[key] = elem
	return false
}

func (ch *clientChannel) telemetryPruneLocked(now time.Time) {
	if ch.telemetryOrder == nil {
		return
	}
	for elem := ch.telemetryOrder.Front(); elem != nil; {
		next := elem.Next()
		entry := elem.Value.(clientTelemetryRateEntry)
		if !clientTelemetryWithinInterval(now, entry.last) {
			ch.telemetryOrder.Remove(elem)
			delete(ch.telemetry, entry.deviceID)
		} else {
			break
		}
		elem = next
	}
}

func (ch *clientChannel) telemetryLimited(deviceID int, now time.Time) bool {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	ch.telemetryPruneLocked(now)
	elem, ok := ch.telemetry[deviceID]
	if !ok {
		return false
	}
	return clientTelemetryWithinInterval(now, elem.Value.(clientTelemetryRateEntry).last)
}

func (ch *clientChannel) telemetryAcquire(deviceID int, now time.Time) bool {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if ch.telemetry == nil {
		ch.telemetry = make(map[int]*list.Element)
		ch.telemetryOrder = list.New()
	}
	ch.telemetryPruneLocked(now)
	if elem, ok := ch.telemetry[deviceID]; ok {
		if clientTelemetryWithinInterval(now, elem.Value.(clientTelemetryRateEntry).last) {
			return false
		}
		elem.Value = clientTelemetryRateEntry{deviceID: deviceID, last: now}
		ch.telemetryOrder.MoveToBack(elem)
		return true
	}
	for len(ch.telemetry) >= clientTelemetryRateCap {
		front := ch.telemetryOrder.Front()
		if front == nil {
			break
		}
		entry := front.Value.(clientTelemetryRateEntry)
		ch.telemetryOrder.Remove(front)
		delete(ch.telemetry, entry.deviceID)
	}
	elem := ch.telemetryOrder.PushBack(clientTelemetryRateEntry{deviceID: deviceID, last: now})
	ch.telemetry[deviceID] = elem
	return true
}

func (ch *clientChannel) telemetryRelease(deviceID int, at time.Time) {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	elem, ok := ch.telemetry[deviceID]
	if !ok {
		return
	}
	if elem.Value.(clientTelemetryRateEntry).last.Equal(at) {
		ch.telemetryOrder.Remove(elem)
		delete(ch.telemetry, deviceID)
	}
}

func (ch *clientChannel) getPollTimeout() time.Duration {
	ch.mu.Lock()
	d := ch.pollTimeout
	ch.mu.Unlock()
	if d > 0 {
		return d
	}
	return clientPollTimeout
}

func (ch *clientChannel) isOnline(deviceID int) bool {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	return ch.online[deviceID] > 0
}

func (ch *clientChannel) getDigest(linkID int, target string, now time.Time) (string, bool) {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if ch.digests == nil {
		return "", false
	}
	key := clientDigestKey{linkID: linkID, target: target}
	elem, ok := ch.digests[key]
	if !ok {
		return "", false
	}
	entry := elem.Value.(clientDigestEntry)
	if !now.Before(entry.at.Add(clientDigestCacheTTL)) {
		ch.digestOrder.Remove(elem)
		delete(ch.digests, key)
		return "", false
	}
	return entry.digest, true
}

func (ch *clientChannel) setDigest(linkID int, target, digest string, now time.Time) {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if ch.digests == nil {
		ch.digests = make(map[clientDigestKey]*list.Element)
		ch.digestOrder = list.New()
	}
	key := clientDigestKey{linkID: linkID, target: target}
	if elem, ok := ch.digests[key]; ok {
		ch.digestOrder.Remove(elem)
		delete(ch.digests, key)
	}
	for front := ch.digestOrder.Front(); front != nil; {
		next := front.Next()
		entry := front.Value.(clientDigestEntry)
		if now.Before(entry.at.Add(clientDigestCacheTTL)) {
			break
		}
		ch.digestOrder.Remove(front)
		delete(ch.digests, entry.key)
		front = next
	}
	for len(ch.digests) >= clientDigestCacheCap {
		front := ch.digestOrder.Front()
		if front == nil {
			break
		}
		entry := front.Value.(clientDigestEntry)
		ch.digestOrder.Remove(front)
		delete(ch.digests, entry.key)
	}
	entry := clientDigestEntry{key: key, digest: digest, at: now}
	var elem *list.Element
	if back := ch.digestOrder.Back(); back == nil || !now.Before(back.Value.(clientDigestEntry).at) {
		elem = ch.digestOrder.PushBack(entry)
	} else {
		inserted := false
		for e := ch.digestOrder.Back(); e != nil; e = e.Prev() {
			if !now.Before(e.Value.(clientDigestEntry).at) {
				elem = ch.digestOrder.InsertAfter(entry, e)
				inserted = true
				break
			}
		}
		if !inserted {
			elem = ch.digestOrder.PushFront(entry)
		}
	}
	ch.digests[key] = elem
}

func (ch *clientChannel) acquirePoll(userID, deviceID int) bool {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if ch.total >= clientMaxConnsGlobal || ch.perUser[userID] >= clientMaxConnsUser {
		return false
	}
	if ch.online == nil {
		ch.online = make(map[int]int)
	}
	if ch.perUser == nil {
		ch.perUser = make(map[int]int)
	}
	ch.total++
	ch.perUser[userID]++
	ch.online[deviceID]++
	return true
}

func (ch *clientChannel) releasePoll(userID, deviceID int) {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if ch.total > 0 {
		ch.total--
	}
	if n := ch.perUser[userID]; n <= 1 {
		delete(ch.perUser, userID)
	} else {
		ch.perUser[userID] = n - 1
	}
	if n := ch.online[deviceID]; n <= 1 {
		delete(ch.online, deviceID)
	} else {
		ch.online[deviceID] = n - 1
	}
}

func (ch *clientChannel) onlineDeviceIDs(limit int) []int {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if len(ch.online) == 0 {
		return nil
	}
	ids := make([]int, 0, len(ch.online))
	for id, count := range ch.online {
		if count > 0 {
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)
	if limit > 0 && len(ids) > limit {
		ids = ids[:limit]
	}
	return ids
}

func (s *Server) wakeClientDevice(ctx context.Context, id int) error {
	return s.Store.Notifications.Publish(ctx, "client-device:"+itoa(id))
}
