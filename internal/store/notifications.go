package store

import (
	"context"
	"errors"
	"sync"

	"github.com/redis/go-redis/v9"
)

// Notifications are hints only. Consumers subscribe before reading durable
// state and recheck after a timeout, so reconnects never lose committed work.
type Notifications struct {
	mu             sync.Mutex
	listeners      map[string]map[chan struct{}]struct{}
	console        map[chan []byte]struct{}
	client         *redis.Client
	pubsub         *redis.PubSub
	wakeChannel    string
	consoleChannel string
	cancel         context.CancelFunc
	done           chan struct{}
}

func newNotifications(ctx context.Context, c *redis.Client, prefix string) (*Notifications, error) {
	n := &Notifications{
		listeners:      map[string]map[chan struct{}]struct{}{},
		console:        map[chan []byte]struct{}{},
		client:         c,
		wakeChannel:    prefix + "worker-wake",
		consoleChannel: prefix + "console-events",
	}
	if c == nil {
		return n, nil
	}
	ctx, cancel := context.WithCancel(ctx)
	n.cancel = cancel
	n.done = make(chan struct{})
	n.pubsub = c.Subscribe(ctx, n.wakeChannel, n.consoleChannel)
	if _, err := n.pubsub.Receive(ctx); err != nil {
		cancel()
		n.pubsub.Close()
		return nil, err
	}
	go func() {
		defer close(n.done)
		for {
			select {
			case <-ctx.Done():
				return
			case m, ok := <-n.pubsub.Channel():
				if !ok {
					return
				}
				if m.Channel == n.consoleChannel {
					n.localConsoleEvent([]byte(m.Payload))
				} else {
					n.local(m.Payload)
				}
			}
		}
	}()
	return n, nil
}

func (n *Notifications) localConsoleEvent(payload []byte) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for ch := range n.console {
		copyPayload := append([]byte(nil), payload...)
		select {
		case ch <- copyPayload:
		default:
		}
	}
}

func (n *Notifications) PublishConsoleEvent(ctx context.Context, payload []byte) error {
	if len(payload) == 0 {
		return errors.New("empty console event")
	}
	n.localConsoleEvent(payload)
	if n.client != nil {
		return n.client.Publish(ctx, n.consoleChannel, payload).Err()
	}
	return nil
}

func (n *Notifications) SubscribeConsoleEvents() (<-chan []byte, func()) {
	ch := make(chan []byte, 32)
	n.mu.Lock()
	n.console[ch] = struct{}{}
	n.mu.Unlock()
	return ch, func() {
		n.mu.Lock()
		delete(n.console, ch)
		n.mu.Unlock()
	}
}

func (n *Notifications) local(topic string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for ch := range n.listeners[topic] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (n *Notifications) Publish(ctx context.Context, topic string) error {
	if len(topic) == 0 || len(topic) > 128 {
		return errors.New("invalid notification topic")
	}
	n.local(topic)
	if n.client != nil {
		return n.client.Publish(ctx, n.wakeChannel, topic).Err()
	}
	return nil
}

func (n *Notifications) Subscribe(topic string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	n.mu.Lock()
	if n.listeners[topic] == nil {
		n.listeners[topic] = map[chan struct{}]struct{}{}
	}
	n.listeners[topic][ch] = struct{}{}
	n.mu.Unlock()
	return ch, func() {
		n.mu.Lock()
		defer n.mu.Unlock()
		delete(n.listeners[topic], ch)
		if len(n.listeners[topic]) == 0 {
			delete(n.listeners, topic)
		}
	}
}

func (n *Notifications) Close() {
	if n.cancel != nil {
		n.cancel()
	}
	if n.pubsub != nil {
		n.pubsub.Close()
	}
	if n.done != nil {
		<-n.done
	}
}
