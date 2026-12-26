package store

import (
	"container/list"
	"context"
	"errors"
	"sync"
	"time"
)

const (
	defaultTransientMaxEntries = 10000
	defaultTransientMaxBytes   = 16 << 20 // 16 MiB
)

// Transient holds replaceable observations, never identity, accounting or
// business state. SQLite keeps it in memory; PostgreSQL centers share Redis.
type Transient interface {
	Get(context.Context, string) (string, bool, error)
	MGet(context.Context, ...string) (map[string]string, error)
	Set(context.Context, string, string, time.Duration) error
	Del(context.Context, ...string) error
}

type transientValue struct {
	value string
	until time.Time
}

type memoryTransient struct {
	mu         sync.Mutex
	values     map[string]transientValue
	elems      map[string]*list.Element
	lru        *list.List
	bytes      int
	maxBytes   int
	maxEntries int
}

func (m *memoryTransient) initLocked() {
	if m.values == nil {
		m.values = map[string]transientValue{}
	}
	if m.elems == nil {
		m.elems = map[string]*list.Element{}
	}
	if m.lru == nil {
		m.lru = list.New()
	}
	if m.maxBytes <= 0 {
		m.maxBytes = defaultTransientMaxBytes
	}
	if m.maxEntries <= 0 {
		m.maxEntries = defaultTransientMaxEntries
	}
}

func (m *memoryTransient) removeLocked(key string) {
	if v, ok := m.values[key]; ok {
		m.bytes -= len(v.value)
		delete(m.values, key)
	}
	if elem, ok := m.elems[key]; ok {
		m.lru.Remove(elem)
		delete(m.elems, key)
	}
}

func (m *memoryTransient) touchLocked(key string) {
	if elem, ok := m.elems[key]; ok {
		m.lru.MoveToFront(elem)
	} else {
		m.elems[key] = m.lru.PushFront(key)
	}
}

func (m *memoryTransient) evictExpiredLocked(now time.Time) {
	for elem := m.lru.Back(); elem != nil; {
		prev := elem.Prev()
		key := elem.Value.(string)
		if v, ok := m.values[key]; !ok || !now.Before(v.until) {
			m.removeLocked(key)
		}
		elem = prev
	}
}

func (m *memoryTransient) Get(ctx context.Context, key string) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.values[key]
	if ok && !time.Now().Before(v.until) {
		m.removeLocked(key)
		ok = false
	}
	if !ok {
		return "", false, nil
	}
	m.initLocked()
	m.touchLocked(key)
	return v.value, true, nil
}

func (m *memoryTransient) MGet(ctx context.Context, keys ...string) (map[string]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, key := range keys {
		v, ok := m.values[key]
		if !ok {
			continue
		}
		if !now.Before(v.until) {
			m.removeLocked(key)
			continue
		}
		m.initLocked()
		m.touchLocked(key)
		out[key] = v.value
	}
	return out, nil
}

func (m *memoryTransient) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(key) == 0 || len(key) > 200 || len(value) > 256<<10 || ttl <= 0 || ttl > 24*time.Hour {
		return errors.New("invalid transient observation")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.initLocked()
	if len(value) > m.maxBytes {
		return errors.New("transient observation exceeds memory budget")
	}
	now := time.Now()
	if old, exists := m.values[key]; exists {
		m.bytes -= len(old.value)
		delete(m.values, key)
	}
	if len(m.values) >= m.maxEntries || m.bytes+len(value) > m.maxBytes {
		m.evictExpiredLocked(now)
	}
	for len(m.values) >= m.maxEntries || m.bytes+len(value) > m.maxBytes {
		back := m.lru.Back()
		if back == nil {
			break
		}
		oldKey := back.Value.(string)
		if oldKey == key {
			m.lru.Remove(back)
			delete(m.elems, oldKey)
			continue
		}
		m.removeLocked(oldKey)
	}
	m.values[key] = transientValue{value: value, until: now.Add(ttl)}
	m.bytes += len(value)
	m.touchLocked(key)
	return nil
}

func (m *memoryTransient) Del(ctx context.Context, keys ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, key := range keys {
		m.removeLocked(key)
	}
	return nil
}
