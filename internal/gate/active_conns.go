package gate

import (
	"sync"
	"time"
)

const activeConnMaxAge = 2 * time.Minute

type activeConnCounter struct {
	mu     sync.Mutex
	counts map[string]*int
	at     time.Time
}

func (c *activeConnCounter) observe(engine string, conns []nativeConnection, err error) {
	c.observeAt(engine, conns, err, time.Now().UTC())
}

func (c *activeConnCounter) observeAt(engine string, conns []nativeConnection, err error, now time.Time) {
	if engine == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.counts == nil {
		c.counts = map[string]*int{}
	}
	if err != nil {
		c.counts[engine] = nil
	} else {
		n := len(conns)
		c.counts[engine] = &n
	}
	c.at = now
}

func (c *activeConnCounter) snapshot() map[string]*int {
	return c.snapshotAt(time.Now().UTC())
}

// snapshotAt 返回各内核最近一次观测到的活跃连接数副本；超过 2 分钟未更新则视为未知（返回 nil）。
func (c *activeConnCounter) snapshotAt(now time.Time) map[string]*int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.at.IsZero() || len(c.counts) == 0 || now.Sub(c.at) > activeConnMaxAge {
		return nil
	}
	out := make(map[string]*int, len(c.counts))
	for engine, v := range c.counts {
		if v == nil {
			out[engine] = nil
			continue
		}
		n := *v
		out[engine] = &n
	}
	return out
}
