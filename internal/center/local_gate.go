package center

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/gate"
	"github.com/shusfun/weir/internal/selfupdate"
	"github.com/shusfun/weir/internal/store/ent"
	entgate "github.com/shusfun/weir/internal/store/ent/gate"
)

type localGatePreview struct {
	Actor    int                           `json:"actor"`
	Role     string                        `json:"role"`
	Expires  time.Time                     `json:"expires"`
	Action   string                        `json:"action"`
	Identity *selfupdate.LocalGateIdentity `json:"identity,omitempty"`
}

func (s *Server) localGateState(c *gin.Context) (gin.H, *selfupdate.LocalGateIdentity) {
	role := selfupdate.LocalRole()
	state, reason, id := "disabled", "", int64(0)
	var retired *gateTombstone
	var identity *selfupdate.LocalGateIdentity
	listen := selfupdate.LocalListen()
	if runtime.GOOS != "linux" || role != "center" && role != "standalone" {
		state, reason = "unavailable", "需要通过安装器部署的 Linux 中心"
	} else if info, err := os.Lstat(selfupdate.LocalGateConfig); err == nil && !info.Mode().IsRegular() {
		state, reason = "conflict", "本机设备身份文件不是普通文件，保留原身份并停止启用"
	} else if err == nil {
		cfg, err := selfupdate.LocalIdentity()
		if err != nil {
			state, reason = "unknown", "本机设备身份无法读取，不能覆盖或重新配对"
		} else {
			ctx := c.Request.Context()
			g, err := s.Store.Ent.Gate.Get(ctx, int(cfg.GateID))
			switch {
			case ent.IsNotFound(err):
				retired, err = s.retiredLocalGate(ctx, cfg, listen)
				if err != nil {
					state, reason = "unknown", "本机设备墓碑暂时无法核验"
				} else if retired != nil {
					state, reason, id = "retired", "本机 VPS 曾被删除，重新启用将备份旧身份并重配对", cfg.GateID
					identity = &selfupdate.LocalGateIdentity{GateID: int64(retired.GateID), Center: retired.Center, PublicKey: retired.PublicKey, Retired: true}
				} else {
					state, reason = "conflict", "本机设备未绑定当前中心，保留原身份并停止启用"
				}
			case err != nil:
				state, reason = "unknown", "本机设备身份暂时无法核验"
			default:
				candidate := selfupdate.LocalGateIdentity{GateID: int64(g.ID), Center: listen, PublicKey: g.PublicKey}
				if !candidate.Matches(cfg, listen) || g.Status != entgate.StatusActive {
					state, reason = "conflict", "本机设备未绑定当前中心，保留原身份并停止启用"
					break
				}
				identity = &candidate
				id = cfg.GateID
				seen, err := s.effectiveGateSeenAt(ctx, g)
				if err != nil {
					state, reason = "unknown", "本机设备心跳暂时无法核验"
				} else if role == "standalone" && seen != nil && time.Since(*seen) < gateOnlineTTL {
					state = "enabled"
				} else {
					state, reason = "pending", "本机执行端等待启动或恢复在线"
				}
			}
		}
	} else if !os.IsNotExist(err) {
		state, reason = "unknown", "本机设备文件状态未知"
	} else if role == "standalone" {
		state, reason = "pending", "等待本机自动配对"
	}
	out := gin.H{"role": role, "state": state, "reason": reason, "gate_id": id, "can_enable": state == "disabled" || state == "pending" || state == "retired"}
	if retired != nil {
		out["gate_name"], out["note"] = retired.Name, reason
	}
	if st, ok := selfupdate.ReadStatus(); ok && st.Action == "enable-local-gate" {
		out["operation"] = normalizeHostOperation(st, time.Now())
	}
	return out, identity
}

func (s *Server) getLocalGate(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	state, _ := s.localGateState(c)
	c.JSON(200, state)
}

func (s *Server) previewLocalGate(c *gin.Context) {
	state, identity := s.localGateState(c)
	if state["state"] == "enabled" {
		c.JSON(200, state)
		return
	}
	if state["can_enable"] != true {
		failDetail(c, 409, "local_gate_unavailable", state["reason"].(string), nil)
		return
	}
	if why := selfUpdateBlocker(); why != "" {
		failDetail(c, 409, "local_gate_unavailable", why, nil)
		return
	}
	if err := selfupdate.PreflightLocalGate(); err != nil {
		failInternal(c, 409, "local_gate_preflight_failed", err)
		return
	}
	id := randomHex(16)
	p := localGatePreview{Actor: c.GetInt("user_id"), Role: selfupdate.LocalRole(), Expires: time.Now().Add(10 * time.Minute), Action: "enable-local-gate", Identity: identity}
	b, err := json.Marshal(p)
	if err != nil {
		failInternal(c, 500, "encode_failed", err)
		return
	}
	if err := s.Store.KV.Set(c.Request.Context(), "local-gate-preview:"+id, string(b), 10*time.Minute); err != nil {
		failInternal(c, 503, "local_gate_unavailable", err)
		return
	}
	c.JSON(200, gin.H{"id": id, "expires_at": p.Expires, "restart_required": true})
}

func (s *Server) confirmLocalGate(c *gin.Context) {
	ctx := c.Request.Context()
	err := s.Store.Lock.Do(ctx, "local-gate-enable", func(_ctx context.Context) error {
		st, identity := s.localGateState(c)
		if st["state"] == "enabled" {
			c.JSON(200, st)
			return nil
		} else if st["can_enable"] != true {
			failure(c, 409, "local_gate_unavailable")
			return nil
		}
		raw, ok, err := s.Store.KV.Get(ctx, "local-gate-preview:"+c.Param("id"))
		if err != nil {
			return err
		}
		var p localGatePreview
		if !ok {
			failure(c, 409, "local_gate_preview_expired")
			return nil
		}
		if err = json.Unmarshal([]byte(raw), &p); err != nil || p.Actor != c.GetInt("user_id") || time.Now().After(p.Expires) || p.Role != selfupdate.LocalRole() || p.Action != "enable-local-gate" {
			failure(c, 409, "local_gate_preview_expired")
			return nil
		}
		id := "local-" + c.Param("id")
		if st, ok := selfupdate.ReadOperation(id); ok {
			c.JSON(200, normalizeHostOperation(st, time.Now()))
			return nil
		}
		if (identity == nil) != (p.Identity == nil) || identity != nil && *identity != *p.Identity {
			failure(c, 409, "local_gate_identity_conflict")
			return nil
		}
		finish := operationStage(ctx, "center.local_gate.enable", "actor_id", p.Actor)
		err = selfupdate.WriteRequest(selfupdate.Request{ID: id, Action: "enable-local-gate", TraceID: taskTrace(ctx), LocalGate: identity})
		finish(err)
		if err != nil {
			return err
		}
		s.audit(c, "center.local_gate.enable", "center", "queued")
		c.JSON(202, gin.H{"id": id, "state": "queued"})
		return nil
	})
	if err != nil {
		failInternal(c, 503, "local_gate_enable_failed", err)
	}
}

func (s *Server) retiredLocalGate(ctx context.Context, cfg gate.Config, listen string) (*gateTombstone, error) {
	row, err := s.deletedGate(ctx, int(cfg.GateID))
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t, err := decodeTombstone(row)
	identity := selfupdate.LocalGateIdentity{GateID: int64(t.GateID), Center: t.Center, PublicKey: t.PublicKey, Retired: true}
	if err != nil || !identity.Matches(cfg, listen) {
		return nil, err
	}
	return &t, nil
}

func prepareRetiredLocalGate(paths gate.Paths, trusted gate.Config, queue func() error) error {
	rollback, err := selfupdate.BackupRetiredLocalGate(paths, trusted)
	if err != nil {
		return err
	}
	if err := queue(); err != nil {
		return errors.Join(err, rollback())
	}
	return nil
}
