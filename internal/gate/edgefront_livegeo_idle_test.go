package gate

import (
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func TestEdgeFrontLiveGeoZeroWritesWithoutObserver(t *testing.T) {
	ef := newEdgeFrontService("", "", "127.0.0.1")
	defer ef.Close()
	tNow := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	ef.nowFn = func() time.Time { return tNow }

	geo := contracts.ClientGeoKey{Country: "CN", Carrier: "ct"}
	_, hash, _ := ef.geoDB.LookupAndHash("203.0.113.55")

	// 1. 从未有观察者调用 LiveClientGeo：连接关闭时不得写入 liveGeo，但必须继续写入 batchGeo。
	c1 := ef.registerActiveEdgeConn(contracts.ClientGeoViaEdge, 10, "lnk-1", "HKG", geo, hash, tNow)
	c1.up.Add(100)
	c1.down.Add(200)
	tNow = tNow.Add(time.Second)
	ef.finishActiveEdgeConn(c1, false, 1, tNow)

	ef.liveGeo.mu.Lock()
	idleEntries := len(ef.liveGeo.entries)
	ef.liveGeo.mu.Unlock()
	if idleEntries != 0 {
		t.Fatalf("expected 0 liveGeo entries without observer, got %d", idleEntries)
	}

	// 2. 观察者出现：应拿到空样本，不能看到空闲期累积的数据。
	live0 := ef.LiveClientGeo()
	if len(live0.Samples) != 0 {
		t.Fatalf("expected no stale live samples on first poll, got %+v", live0.Samples)
	}

	// 3. 观察者活跃窗口内：连接关闭应正常写入 liveGeo。
	tNow = tNow.Add(2 * time.Second)
	c2 := ef.registerActiveEdgeConn(contracts.ClientGeoViaEdge, 10, "lnk-1", "HKG", geo, hash, tNow)
	c2.up.Add(30)
	c2.down.Add(40)
	ef.finishActiveEdgeConn(c2, false, 1, tNow)

	live1 := ef.LiveClientGeo()
	if len(live1.Samples) != 1 || live1.Samples[0].Up != 30 || live1.Samples[0].Down != 40 || live1.Samples[0].LowGoodput != 1 {
		t.Fatalf("expected active observer live sample {30,40,lg=1}, got %+v", live1.Samples)
	}

	// 4. 观察者超过活跃 TTL 未轮询：连接关闭再次零写入 liveGeo。
	tNow = tNow.Add(15 * time.Second)
	c3 := ef.registerActiveEdgeConn(contracts.ClientGeoViaEdge, 10, "lnk-1", "HKG", geo, hash, tNow)
	c3.up.Add(500)
	c3.down.Add(600)
	ef.finishActiveEdgeConn(c3, false, 1, tNow)

	ef.liveGeo.mu.Lock()
	idleEntries = len(ef.liveGeo.entries)
	ef.liveGeo.mu.Unlock()
	if idleEntries != 0 {
		t.Fatalf("expected 0 liveGeo entries after observer expired, got %d", idleEntries)
	}

	// 5. 空闲期间打开的长连接在观察者重新出现后，不应把空闲积压当作实时突发上报。
	c4 := ef.registerActiveEdgeConn(contracts.ClientGeoViaEdge, 10, "lnk-1", "HKG", geo, hash, tNow)
	c4.up.Add(700)
	c4.down.Add(800)
	tNow = tNow.Add(time.Second)
	liveResume := ef.LiveClientGeo()
	if len(liveResume.Samples) != 0 {
		t.Fatalf("expected 0 backlog samples when observer resumes, got %+v", liveResume.Samples)
	}

	// 6. 观察者恢复后，下一条新连接及存续连接的新增字节必须正确累积。
	tNow = tNow.Add(time.Second)
	c4.up.Add(10)
	c4.down.Add(20)
	ef.finishActiveEdgeConn(c4, false, 0, tNow)

	c5 := ef.registerActiveEdgeConn(contracts.ClientGeoViaEdge, 10, "lnk-1", "HKG", geo, hash, tNow)
	c5.up.Add(5)
	c5.down.Add(6)
	ef.finishActiveEdgeConn(c5, false, 0, tNow)

	liveAfter := ef.LiveClientGeo()
	if len(liveAfter.Samples) != 1 || liveAfter.Samples[0].Up != 15 || liveAfter.Samples[0].Down != 26 {
		t.Fatalf("expected resumed delta {15,26}, got %+v", liveAfter.Samples)
	}

	// 7. batchGeo 始终完整记录全部 5 条连接的流量与低吞吐次数。
	batch := ef.DrainClientGeo()
	if len(batch.Samples) != 1 {
		t.Fatalf("expected 1 batch sample, got %+v", batch.Samples)
	}
	bs := batch.Samples[0]
	if bs.Up != 1345 || bs.Down != 1666 || bs.LowGoodput != 3 {
		t.Fatalf("unexpected batch totals: %+v (want up=1345 down=1666 lg=3)", bs)
	}
}
