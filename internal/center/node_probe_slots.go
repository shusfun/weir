package center

import (
	"context"
	"fmt"
	"sync"
)

// 节点实测的执行名额（ADR 0100）：先等 VPS 应用配置，再申请名额，等待配置期间不占名额。
// 同一节点同一时刻只执行一次实测；中心本机运行测试内核的实测共享 centerNodeProbeConcurrency 个名额，
// 指定 VPS 执行的实测按执行 VPS 各自 gateNodeProbeConcurrency 个名额。名额只在内存里，随进程释放。
const (
	centerNodeProbeConcurrency = 3
	gateNodeProbeConcurrency   = 2
)

type probeToken struct {
	ch   chan struct{}
	refs int
}

// nodeProbeSlots 的每个键都带引用计数：最后一个持有或等待者离开时删掉条目，空闲时不留状态。
type nodeProbeSlots struct {
	mu     sync.Mutex
	nodes  map[int]*probeToken
	execs  map[int]*probeToken // 0 表示中心本机，其余为执行 VPS 的 ID
	onWait func(nodeID, executorID int)
}

func (p *nodeProbeSlots) notifyWait(nodeID, executorID int) {
	p.mu.Lock()
	fn := p.onWait
	p.mu.Unlock()
	if fn != nil {
		fn(nodeID, executorID)
	}
}

func (p *nodeProbeSlots) ref(m *map[int]*probeToken, key, capacity int) *probeToken {
	p.mu.Lock()
	defer p.mu.Unlock()
	if *m == nil {
		*m = map[int]*probeToken{}
	}
	t := (*m)[key]
	if t == nil {
		t = &probeToken{ch: make(chan struct{}, capacity)}
		(*m)[key] = t
	}
	t.refs++
	return t
}

func (p *nodeProbeSlots) unref(m *map[int]*probeToken, key int, t *probeToken) {
	p.mu.Lock()
	defer p.mu.Unlock()
	t.refs--
	if t.refs == 0 && (*m)[key] == t {
		delete(*m, key)
	}
}

// acquire 依次占用节点独占与执行名额；等待受 ctx 约束，取消或超时时已占的部分立即归还。
// 返回的 release 只能调用一次。
func (p *nodeProbeSlots) acquire(ctx context.Context, nodeID, executorID int) (func(), error) {
	node := p.ref(&p.nodes, nodeID, 1)
	select {
	case node.ch <- struct{}{}:
	default:
		p.notifyWait(nodeID, executorID)
		select {
		case node.ch <- struct{}{}:
		case <-ctx.Done():
			p.unref(&p.nodes, nodeID, node)
			return nil, fmt.Errorf("等待同一节点的其他实测结束超时：%w", ctx.Err())
		}
	}
	capacity := centerNodeProbeConcurrency
	if executorID > 0 {
		capacity = gateNodeProbeConcurrency
	}
	exec := p.ref(&p.execs, executorID, capacity)
	select {
	case exec.ch <- struct{}{}:
	default:
		p.notifyWait(nodeID, executorID)
		select {
		case exec.ch <- struct{}{}:
		case <-ctx.Done():
			p.unref(&p.execs, executorID, exec)
			<-node.ch
			p.unref(&p.nodes, nodeID, node)
			return nil, fmt.Errorf("等待实测执行名额超时：%w", ctx.Err())
		}
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			<-exec.ch
			p.unref(&p.execs, executorID, exec)
			<-node.ch
			p.unref(&p.nodes, nodeID, node)
		})
	}, nil
}

// idle 报告是否没有任何持有或等待者，供测试核对名额没有泄漏。
func (p *nodeProbeSlots) idle() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.nodes) == 0 && len(p.execs) == 0
}

// inUse 返回某个执行位置当前被占用的名额数。
func (p *nodeProbeSlots) inUse(executorID int) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if t := p.execs[executorID]; t != nil {
		return len(t.ch)
	}
	return 0
}
