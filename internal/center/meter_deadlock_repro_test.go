package center

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	entgo "entgo.io/ent"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/budget"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/resource"
	entsample "github.com/shusfun/weir/internal/store/ent/sample"
	"github.com/shusfun/weir/packages/contracts"
)

type meterFixture struct {
	gates   []*fakeGate
	nodes   []*ent.Node
	routes  []*ent.Route
	users   []*ent.User
	links   []*ent.Link
	creds   [][]*ent.Credential // [gateIdx][userIdx]
	exits   []*ent.Exit
	ruleKey []string
}

func setupMeterFixture(t *testing.T, s *Server, admin *testClient, gateCount, userCount int) meterFixture {
	t.Helper()
	ctx := t.Context()
	f := meterFixture{
		gates:  make([]*fakeGate, gateCount),
		nodes:  make([]*ent.Node, gateCount),
		routes: make([]*ent.Route, gateCount),
		exits:  make([]*ent.Exit, gateCount),
		users:  make([]*ent.User, userCount),
		links:  make([]*ent.Link, userCount),
		creds:  make([][]*ent.Credential, gateCount),
	}
	for gi := 0; gi < gateCount; gi++ {
		fg := pairFakeGate(t, admin)
		f.gates[gi] = fg
		ex := s.Store.Ent.Exit.Query().Where(entexit.GateIDEQ(int(fg.id)), entexit.TagEQ("direct")).OnlyX(ctx)
		f.exits[gi] = ex
		n := s.Store.Ent.Node.Create().
			SetGateID(int(fg.id)).
			SetExitID(ex.ID).
			SetName(fmt.Sprintf("meter-n-%d", gi)).
			SetKernel("sing-box").
			SetProtocol("shadowsocks").
			SetPort(32000 + gi).
			SaveX(ctx)
		f.nodes[gi] = n
		r := s.Store.Ent.Route.Create().
			SetGateID(int(fg.id)).
			SetExitID(ex.ID).
			SetDomain(fmt.Sprintf("domain:meter-r-%d.test", gi)).
			SetPriority(10).
			SaveX(ctx)
		f.routes[gi] = r
		f.creds[gi] = make([]*ent.Credential, userCount)
	}
	for ui := 0; ui < userCount; ui++ {
		u := s.Store.Ent.User.Create().
			SetEmail(fmt.Sprintf("meter-user-%d@example.test", ui)).
			SetPasswordHash("unused").
			SetQuota(1 << 40).
			SaveX(ctx)
		l := s.Store.Ent.Link.Create().
			SetUserID(u.ID).
			SetName(fmt.Sprintf("link-%d", ui)).
			SetToken(fmt.Sprintf("tok-meter-deadlock-%d-%d", ui, time.Now().UnixNano())).
			SaveX(ctx)
		f.users[ui] = u
		f.links[ui] = l
		for gi := 0; gi < gateCount; gi++ {
			cred := s.Store.Ent.Credential.Create().
				SetNodeID(f.nodes[gi].ID).
				SetUserID(u.ID).
				SetLinkID(l.ID).
				SetStatsKey(fmt.Sprintf("meter-deadlock-g%d-u%d", gi, ui)).
				SaveX(ctx)
			f.creds[gi][ui] = cred
		}
	}
	// Ensure users slice is sorted by ID ascending so reverse order is truly descending by PK.
	slices.SortFunc(f.users, func(a, b *ent.User) int { return a.ID - b.ID })
	return f
}

func (f *meterFixture) reportFor(gi int, seq int64, up, down []int64, reverse bool, now time.Time) contracts.MeterReport {
	usage := make([]contracts.MeterSample, 0, len(f.users))
	for i := 0; i < len(f.users); i++ {
		ui := i
		if reverse {
			ui = len(f.users) - 1 - i
		}
		usage = append(usage, contracts.MeterSample{
			StatsKey: f.creds[gi][ui].StatsKey,
			Up:       up[ui],
			Down:     down[ui],
		})
	}
	return contracts.MeterReport{
		Protocol: 2,
		Revision: 1,
		Epoch:    "e1",
		Seq:      seq,
		Status:   "fresh",
		Usage:    usage,
		Rules: []contracts.RuleMeterSample{
			{
				RuleID:     int64(f.routes[gi].ID),
				Engine:     "sing-box",
				Up:         seq * 100,
				Down:       seq * 200,
				ObservedAt: now,
				Status:     "fresh",
			},
		},
	}
}

func assertMeterAccounting(t *testing.T, s *Server, f meterFixture, expectedUser, expectedLink []int64, expectedBudget [][]int64, expectedGateTotal []int64) {
	t.Helper()
	ctx := t.Context()
	for ui, u := range f.users {
		gotUser := s.Store.Ent.User.GetX(ctx, u.ID)
		if gotUser.Used != expectedUser[ui] {
			t.Fatalf("user %d used = %d, want %d", u.ID, gotUser.Used, expectedUser[ui])
		}
		gotLink := s.Store.Ent.Link.GetX(ctx, f.links[ui].ID)
		if gotLink.Used != expectedLink[ui] {
			t.Fatalf("link %d used = %d, want %d", f.links[ui].ID, gotLink.Used, expectedLink[ui])
		}
		sampleRows := s.Store.Ent.Sample.Query().
			Where(entsample.ScopeEQ(entsample.ScopeUser), entsample.SubjectIDEQ(u.ID)).
			AllX(ctx)
		var sampleSum int64
		for _, row := range sampleRows {
			sampleSum += row.Traffic
		}
		if sampleSum != expectedUser[ui] {
			t.Fatalf("user %d samples traffic sum = %d, want %d", u.ID, sampleSum, expectedUser[ui])
		}
		for gi, fg := range f.gates {
			b := s.Store.Ent.Budget.Query().
				Where(budget.UserIDEQ(u.ID), budget.GateIDEQ(int(fg.id))).
				OnlyX(ctx)
			if b.Used != expectedBudget[gi][ui] {
				t.Fatalf("budget (user=%d, gate=%d) used = %d, want %d", u.ID, fg.id, b.Used, expectedBudget[gi][ui])
			}
		}
	}
	for gi, fg := range f.gates {
		sampleRows := s.Store.Ent.Sample.Query().
			Where(entsample.ScopeEQ(entsample.ScopeGate), entsample.SubjectIDEQ(int(fg.id))).
			AllX(ctx)
		var sampleSum int64
		for _, row := range sampleRows {
			sampleSum += row.Traffic
		}
		if sampleSum != expectedGateTotal[gi] {
			t.Fatalf("gate %d samples traffic sum = %d, want %d", fg.id, sampleSum, expectedGateTotal[gi])
		}
	}
	// Check traffic-daily sum matches total user traffic.
	dailyRows := s.Store.Ent.Resource.Query().Where(resource.KindEQ(dailyUsageKind)).AllX(ctx)
	gotDailyByUser := map[int]int64{}
	for _, row := range dailyRows {
		var d dailyUsage
		if err := decodeResource(row, &d); err != nil {
			t.Fatal(err)
		}
		gotDailyByUser[d.UserID] += d.Bytes
	}
	for ui, u := range f.users {
		if gotDailyByUser[u.ID] != expectedUser[ui] {
			t.Fatalf("traffic-daily sum for user %d = %d, want %d", u.ID, gotDailyByUser[u.ID], expectedUser[ui])
		}
	}
	// Check link query doesn't leave unexpected rows.
	if gotLinks := s.Store.Ent.Link.Query().Where(link.IDIn(func() []int {
		ids := make([]int, len(f.links))
		for i, l := range f.links {
			ids[i] = l.ID
		}
		return ids
	}()...)).CountX(ctx); gotLinks != len(f.links) {
		t.Fatalf("link count = %d, want %d", gotLinks, len(f.links))
	}
}

func TestMeterDeadlockConcurrentOppositeOrder(t *testing.T) {
	if os.Getenv("WEIR_CENTER_STORE") != "postgres" {
		t.Skip("set WEIR_CENTER_STORE=postgres with deploy/test.compose.yml running")
	}
	parallelTest(t)
	s, admin := newInstalledServer(t)
	const gateCount = 2
	const userCount = 6
	f := setupMeterFixture(t, s, admin, gateCount, userCount)

	now := time.Now().UTC()
	cumUp := make([][]int64, gateCount)
	cumDown := make([][]int64, gateCount)
	expectedUser := make([]int64, userCount)
	expectedLink := make([]int64, userCount)
	expectedBudget := make([][]int64, gateCount)
	expectedGateTotal := make([]int64, gateCount)
	for gi := 0; gi < gateCount; gi++ {
		cumUp[gi] = make([]int64, userCount)
		cumDown[gi] = make([]int64, userCount)
		expectedBudget[gi] = make([]int64, userCount)
		// Baseline seq 1 so users/links/budgets/samples exist before concurrent contention.
		rep := f.reportFor(gi, 1, cumUp[gi], cumDown[gi], gi == 1, now)
		if code, body := f.gates[gi].call("POST", "/api/v1/agent/meter", rep); code != 200 {
			t.Fatalf("baseline gate %d = %d %s", gi, code, body)
		}
	}

	// Rendezvous barrier after each transaction acquires its first user row lock:
	// - When user updates follow report order (opposite across gates), both gates
	//   immediately lock different rows (u[0] vs u[5]), release the barrier, and
	//   then cross-lock into a deterministic PostgreSQL 40P01 deadlock.
	// - When user updates follow ascending PK order, the second gate blocks on u[0]
	//   until the first gate's bounded timer releases it and commits cleanly.
	var barrierActive atomic.Bool
	var firstLocked atomic.Int32
	var barrierCh atomic.Pointer[chan struct{}]
	s.Store.Ent.User.Use(func(next entgo.Mutator) entgo.Mutator {
		return entgo.MutateFunc(func(ctx context.Context, m entgo.Mutation) (entgo.Value, error) {
			v, err := next.Mutate(ctx, m)
			if err == nil && barrierActive.Load() {
				if firstLocked.Add(1) <= 2 {
					ch := barrierCh.Load()
					if firstLocked.Load() == 2 && ch != nil {
						select {
						case <-*ch:
						default:
							close(*ch)
						}
					} else if ch != nil {
						select {
						case <-*ch:
						case <-time.After(300 * time.Millisecond):
						}
					}
				}
			}
			return v, err
		})
	})

	const rounds = 6
	for round := 1; round <= rounds; round++ {
		ch := make(chan struct{})
		barrierCh.Store(&ch)
		firstLocked.Store(0)
		barrierActive.Store(round <= 2)

		reps := make([]contracts.MeterReport, gateCount)
		for gi := 0; gi < gateCount; gi++ {
			for ui := 0; ui < userCount; ui++ {
				du := int64((round*100 + gi*10 + ui + 1) * 1024)
				dd := int64((round*200 + gi*20 + ui + 1) * 1024)
				cumUp[gi][ui] += du
				cumDown[gi][ui] += dd
				delta := du + dd
				expectedUser[ui] += delta
				expectedLink[ui] += delta
				expectedBudget[gi][ui] += delta
				expectedGateTotal[gi] += delta
			}
			reps[gi] = f.reportFor(gi, int64(round+1), cumUp[gi], cumDown[gi], gi == 1, now)
		}

		type callResult struct {
			gi   int
			code int
			body string
		}
		resCh := make(chan callResult, gateCount)
		var start sync.WaitGroup
		start.Add(gateCount)
		var goSignal = make(chan struct{})
		for gi := 0; gi < gateCount; gi++ {
			gi := gi
			go func() {
				start.Done()
				<-goSignal
				code, body := f.gates[gi].call("POST", "/api/v1/agent/meter", reps[gi])
				resCh <- callResult{gi: gi, code: code, body: string(body)}
			}()
		}
		start.Wait()
		close(goSignal)

		var errs []string
		for range gateCount {
			res := <-resCh
			if res.code != 200 {
				errs = append(errs, fmt.Sprintf("round %d gate %d status=%d body=%s", round, res.gi, res.code, strings.TrimSpace(res.body)))
			}
		}
		barrierActive.Store(false)
		if len(errs) > 0 {
			t.Fatalf("concurrent opposite-order meter failed:\n%s", strings.Join(errs, "\n"))
		}
	}

	assertMeterAccounting(t, s, f, expectedUser, expectedLink, expectedBudget, expectedGateTotal)
}

func TestMeterDeadlockWriteOrder(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	const gateCount = 1
	const userCount = 6
	f := setupMeterFixture(t, s, admin, gateCount, userCount)

	now := time.Now().UTC()
	up := make([]int64, userCount)
	down := make([]int64, userCount)
	expectedUser := make([]int64, userCount)
	expectedLink := make([]int64, userCount)
	expectedBudget := [][]int64{make([]int64, userCount)}
	expectedGateTotal := make([]int64, 1)
	for ui := 0; ui < userCount; ui++ {
		up[ui] = int64((ui + 1) * 100)
		down[ui] = int64((ui + 1) * 200)
		delta := up[ui] + down[ui]
		expectedUser[ui] = delta
		expectedLink[ui] = delta
		expectedBudget[0][ui] = delta
		expectedGateTotal[0] += delta
	}

	// Pre-create budget rows so the order test isolates update lock ordering cleanly.
	budgetUserByID := map[int]int{}
	for _, u := range f.users {
		b := s.Store.Ent.Budget.Create().SetUserID(u.ID).SetGateID(int(f.gates[0].id)).SaveX(t.Context())
		budgetUserByID[b.ID] = u.ID
	}

	var mu sync.Mutex
	var record bool
	type writeEvent struct {
		table string
		id    int
	}
	var events []writeEvent

	s.Store.Ent.Use(func(next entgo.Mutator) entgo.Mutator {
		return entgo.MutateFunc(func(ctx context.Context, m entgo.Mutation) (entgo.Value, error) {
			if record {
				switch mut := m.(type) {
				case *ent.UserMutation:
					if id, ok := mut.ID(); ok {
						mu.Lock()
						events = append(events, writeEvent{table: "users", id: id})
						mu.Unlock()
					}
				case *ent.LinkMutation:
					if id, ok := mut.ID(); ok {
						mu.Lock()
						events = append(events, writeEvent{table: "links", id: id})
						mu.Unlock()
					}
				case *ent.BudgetMutation:
					if id, ok := mut.ID(); ok {
						mu.Lock()
						events = append(events, writeEvent{table: "budgets", id: budgetUserByID[id]})
						mu.Unlock()
					} else if uid, ok := mut.UserID(); ok {
						mu.Lock()
						events = append(events, writeEvent{table: "budgets", id: uid})
						mu.Unlock()
					}
				}
			}
			return next.Mutate(ctx, m)
		})
	})

	// Reverse input order: largest user ID first. Call applyMeter directly to
	// isolate the meter transaction from post-commit rebalanceUser budget writes.
	gateRow := s.Store.Ent.Gate.GetX(t.Context(), int(f.gates[0].id))
	rep := f.reportFor(0, 1, up, down, true, now)
	record = true
	_, err := s.applyMeter(t.Context(), gateRow, rep)
	record = false
	if err != nil {
		t.Fatalf("applyMeter = %v", err)
	}

	// Verify global table order (users before links before budgets) and ascending PK order within each table.
	rank := map[string]int{"users": 1, "links": 2, "budgets": 3}
	if len(events) != userCount*3 {
		t.Fatalf("unexpected mutation count = %d, want %d; events=%v", len(events), userCount*3, events)
	}
	for i := 1; i < len(events); i++ {
		prev, cur := events[i-1], events[i]
		if rank[cur.table] < rank[prev.table] {
			t.Fatalf("table out of order at %d: %v before %v (all=%v)", i, prev, cur, events)
		}
		if cur.table == prev.table && cur.id < prev.id {
			t.Fatalf("row out of ascending order in %s at %d: %d before %d (all=%v)", cur.table, i, prev.id, cur.id, events)
		}
	}

	assertMeterAccounting(t, s, f, expectedUser, expectedLink, expectedBudget, expectedGateTotal)
}
