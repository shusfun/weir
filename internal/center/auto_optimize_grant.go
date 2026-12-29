package center

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/packages/contracts"
)

type (
	optimizeRunKey    struct{}
	optimizeGateKey   struct{}
	autoOptimizeGrant struct {
		RunID   string    `json:"run_id"`
		TraceID string    `json:"trace_id"`
		GateID  int       `json:"gate_id"`
		Until   time.Time `json:"until"`
	}
)

func (s *Server) mintOptimizeGrant(ctx context.Context, st *store.Store, identity string) (token string, cleanup func(), err error) {
	if st == nil || st.KV == nil {
		return "", nil, errStoreClosed
	}
	gateID, _ := ctx.Value(optimizeGateKey{}).(int)
	grant := autoOptimizeGrant{RunID: identity, TraceID: taskTrace(ctx), GateID: gateID, Until: time.Now().UTC().Add(6 * time.Minute)}
	token = randomHex(32)
	encoded, err := json.Marshal(grant)
	if err != nil {
		return "", nil, fmt.Errorf("编码自优化授权失败: %w", err)
	}
	key := "optimize-run:" + digest(token)
	if err = st.KV.Set(ctx, key, string(encoded), 6*time.Minute); err != nil {
		return "", nil, err
	}
	cleanup = func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cleanupCancel()
		if cur, ok := s.storeSnapshot(); ok && cur != nil && cur.KV != nil {
			if err := cur.KV.Del(cleanupCtx, key); err != nil {
				slog.WarnContext(cleanupCtx, "dsh optimize-run key cleanup failed", "key", key, "err", sanitizeReasonError(err))
			}
		} else {
			slog.WarnContext(cleanupCtx, "dsh optimize-run key cleanup skipped: store closed", "key", key, "err", sanitizeReasonError(errStoreClosed))
		}
	}
	return token, cleanup, nil
}

func (s *Server) resolveRunGrant(ctx context.Context, bearer string) (ctx2 context.Context, traceID string, ok bool, conflict bool) {
	sec, secOK := s.securityRunForToken(ctx, bearer)
	opt, optOK := s.optimizeRunForToken(ctx, bearer)
	if secOK && optOK {
		return ctx, "", false, true
	}
	if secOK {
		ctx2 = context.WithValue(ctx, securityRunKey{}, sec)
		if sec.Automatic {
			ctx2 = context.WithValue(ctx2, automaticDraftKey{}, true)
		}
		return ctx2, sec.TraceID, true, false
	}
	if optOK {
		return context.WithValue(context.WithValue(ctx, optimizeRunKey{}, opt), automaticDraftKey{}, true), opt.TraceID, true, false
	}
	return ctx, "", false, false
}

func (s *Server) optimizeRunForToken(ctx context.Context, token string) (autoOptimizeGrant, bool) {
	var grant autoOptimizeGrant
	if s == nil || len(token) != 64 {
		return grant, false
	}
	st, ready := s.storeSnapshot()
	if !ready || st == nil || st.KV == nil {
		return grant, false
	}
	raw, ok, err := st.KV.Get(ctx, "optimize-run:"+digest(token))
	if err != nil || !ok || contracts.DecodeStrict([]byte(raw), &grant, 2048) != nil || grant.RunID == "" || !grant.Until.After(time.Now()) || !validTraceHex(grant.TraceID, 32) {
		return autoOptimizeGrant{}, false
	}
	return grant, true
}
