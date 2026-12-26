package taskqueue_test

import (
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func TestClaimPaginatesPastOtherGatesTasks(t *testing.T) {
	q := queue(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// Enqueue 100 pending tasks exclusively targeting Gate 1.
	for i := 0; i < 100; i++ {
		req := request(contracts.ActionCoreRestart, "gate1-task-"+now.Format("150405")+"-"+string(rune('a'+i%26))+"-"+string(rune('a'+i/26)), now)
		req.Candidates = []int{1}
		req.Requirements.TargetGateID = 1
		if _, err := q.Enqueue(ctx, req, "sealed", now.Add(time.Duration(i)*time.Millisecond)); err != nil {
			t.Fatal(err)
		}
	}
	// Enqueue 1 pending task for Gate 2 as the 101st task.
	g2Req := request(contracts.ActionCoreRestart, "gate2-task-101", now)
	g2Req.Candidates = []int{2}
	g2Req.Requirements.TargetGateID = 2
	want, err := q.Enqueue(ctx, g2Req, "sealed", now.Add(200*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}

	claimed, err := q.Claim(ctx, 2, capabilities(contracts.ActionCoreRestart), contracts.WorkerResources{Concurrency: 1}, now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed) != 1 || claimed[0].Task.ID != want.Task.ID {
		t.Fatalf("Gate 2 starved behind 100 Gate 1 tasks: got %d claimed (%v), want %s", len(claimed), claimed, want.Task.ID)
	}
}
