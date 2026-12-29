package gate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

// singboxHotUsersHTTP 复用 clash_api 观测客户端的禁代理、禁重定向策略；关闭连接可能较慢，超时放宽到 10 秒。
var singboxHotUsersHTTP = &http.Client{
	Timeout: 10 * time.Second,
	Transport: &http.Transport{
		Proxy:       nil,
		DialContext: (&net.Dialer{Timeout: time.Second}).DialContext,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

const singboxHotUsersMaxRespBytes = 1 << 20

type singboxHotUsersPaired struct {
	Tag   string          `json:"tag"`
	Users json.RawMessage `json:"users"`
}

type singboxHotUsersPayload struct {
	Users      json.RawMessage        `json:"users"`
	Paired     *singboxHotUsersPaired `json:"paired,omitempty"`
	StatsUsers *[]string              `json:"stats_users,omitempty"`
	Revoke     []string               `json:"revoke,omitempty"`
}

type singboxHotUsersItemResult struct {
	Name              string `json:"name"`
	ClosedConnections *int   `json:"closed_connections"`
	ClosedSessions    *int   `json:"closed_sessions"`
}

type singboxHotUsersResponse struct {
	OK      bool                        `json:"ok"`
	Stage   string                      `json:"stage"`
	Error   string                      `json:"error"`
	Results []singboxHotUsersItemResult `json:"results"`
}

func (h *Helper) singboxHTTPClient() *http.Client {
	if h.sbHotHTTP != nil {
		return h.sbHotHTTP
	}
	return singboxHotUsersHTTP
}

func parseWeirHotUsersVersion(raw json.RawMessage) (int, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || strings.ContainsAny(trimmed, ".eE\"'") {
		return 0, false
	}
	v, err := strconv.Atoi(trimmed)
	if err != nil || v < 1 {
		return 0, false
	}
	return v, true
}

func (h *Helper) probeSingboxHotUsers(ctx context.Context, observer contracts.ConnectionObserver, pid int) (bool, string) {
	if observer.Port < 1 || observer.Port > 65535 {
		return false, "observer_missing"
	}
	if len(observer.Secret) < 32 {
		return false, "probe_failed: observer_configuration_invalid"
	}
	if pid > 0 {
		h.sbHotMu.Lock()
		if h.sbHotPID == pid {
			ok, why := h.sbHotOK, h.sbHotWhy
			h.sbHotMu.Unlock()
			return ok, why
		}
		h.sbHotMu.Unlock()
	}
	ok, why := h.doProbeSingboxHotUsers(ctx, observer)
	if pid > 0 && (ok || strings.HasPrefix(why, "unpatched_binary")) {
		h.sbHotMu.Lock()
		h.sbHotPID = pid
		h.sbHotOK = ok
		h.sbHotWhy = why
		h.sbHotMu.Unlock()
	}
	return ok, why
}

func (h *Helper) doProbeSingboxHotUsers(ctx context.Context, observer contracts.ConnectionObserver) (bool, string) {
	endpoint := "http://127.0.0.1:" + strconv.Itoa(observer.Port) + "/version"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return false, "probe_failed: " + err.Error()
	}
	req.Header.Set("Authorization", "Bearer "+observer.Secret)
	resp, err := h.singboxHTTPClient().Do(req)
	if err != nil {
		return false, "probe_failed: " + err.Error()
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, singboxHotUsersMaxRespBytes+1))
	if err != nil {
		return false, "probe_failed: " + err.Error()
	}
	if len(body) > singboxHotUsersMaxRespBytes {
		return false, "probe_failed: response_too_large"
	}
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Sprintf("probe_failed: http %d", resp.StatusCode)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(body, &doc); err != nil {
		return false, "probe_failed: " + err.Error()
	}
	raw, exists := doc["weir_hot_users"]
	if !exists {
		return false, "unpatched_binary: /version 缺 weir_hot_users"
	}
	if _, valid := parseWeirHotUsersVersion(raw); !valid {
		return false, "unpatched_binary: /version 缺 weir_hot_users"
	}
	return true, ""
}

func intersectRevoked(removed []string, revoked map[string]bool) []string {
	if len(removed) == 0 || len(revoked) == 0 {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, name := range removed {
		if revoked[name] && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

func (h *Helper) putSingboxInboundUsers(ctx context.Context, observer contracts.ConnectionObserver, ib singboxInboundUsers, statsUsers []string, revoke []string) (singboxHotUsersResponse, int, error) {
	users := ib.Users
	if len(users) == 0 {
		users = json.RawMessage("[]")
	}
	payload := singboxHotUsersPayload{
		Users:  users,
		Revoke: revoke,
	}
	if ib.PairedTag != "" {
		pairedUsers := ib.PairedUsers
		if len(pairedUsers) == 0 {
			pairedUsers = json.RawMessage("[]")
		}
		payload.Paired = &singboxHotUsersPaired{Tag: ib.PairedTag, Users: pairedUsers}
	}
	if statsUsers != nil {
		copied := append([]string{}, statsUsers...)
		payload.StatsUsers = &copied
	}
	rawReq, err := json.Marshal(payload)
	if err != nil {
		return singboxHotUsersResponse{}, 0, err
	}
	endpoint := "http://127.0.0.1:" + strconv.Itoa(observer.Port) + "/weir/inbounds/" + url.PathEscape(ib.Tag) + "/users"
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, bytes.NewReader(rawReq))
	if err != nil {
		return singboxHotUsersResponse{}, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+observer.Secret)
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.singboxHTTPClient().Do(req)
	if err != nil {
		return singboxHotUsersResponse{}, 0, err
	}
	defer resp.Body.Close()
	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, singboxHotUsersMaxRespBytes+1))
	if err != nil {
		return singboxHotUsersResponse{}, resp.StatusCode, err
	}
	if len(rawResp) > singboxHotUsersMaxRespBytes {
		return singboxHotUsersResponse{}, resp.StatusCode, fmt.Errorf("response too large")
	}
	var parsed singboxHotUsersResponse
	if err := json.Unmarshal(rawResp, &parsed); err != nil {
		return singboxHotUsersResponse{}, resp.StatusCode, err
	}
	return parsed, resp.StatusCode, nil
}

// trySingboxHotUsers 尝试通过 sing-box 补丁接口热更新用户。
// 返回 handled=true 表示已处理完毕（热更新成功或纯用户无变化），调用方不应再重启 sing-box；
// 返回 handled=false, err=nil 表示需走原有重启路径（已按需记录 fallback/failed 事件）。
func (h *Helper) trySingboxHotUsers(ctx context.Context, req ApplyRequest, cur string, existing, body []byte, res *ApplyResult) (bool, error) {
	const name = "sing-box"
	plan, only, reason, deltaErr := singboxUserDelta(existing, body)
	pidPtr := runningPID(h.Sup, name)
	if deltaErr != nil {
		h.noteKernel(name, contracts.KernelEventHotUsersFallback, req.Revision, req.TraceID, deltaErr.Error(), pidPtr, nil)
		res.Reason = name + " 热更新回退重启：" + deltaErr.Error()
		return false, nil
	}
	if !only {
		if reason != "" {
			h.noteKernel(name, contracts.KernelEventHotUsersFallback, req.Revision, req.TraceID, reason, pidPtr, nil)
			res.Reason = name + " 热更新回退重启：" + reason
		}
		return false, nil
	}
	if len(plan.Inbounds) == 0 {
		if err := writeAtomic(cur, body); err != nil {
			return false, err
		}
		res.Mode = firstMode(res.Mode, contracts.ApplyUnchanged)
		return true, nil
	}
	observer, hasObserver := req.Observers[name]
	if !hasObserver || observer.Port < 1 || observer.Port > 65535 {
		const why = "observer_missing"
		h.noteKernel(name, contracts.KernelEventHotUsersFallback, req.Revision, req.TraceID, why, pidPtr, nil)
		res.Reason = name + " 热更新回退重启：" + why
		return false, nil
	}
	pid := 0
	if pidPtr != nil {
		pid = *pidPtr
	}
	if ok, why := h.probeSingboxHotUsers(ctx, observer, pid); !ok {
		h.noteKernel(name, contracts.KernelEventHotUsersFallback, req.Revision, req.TraceID, why, pidPtr, nil)
		res.Reason = name + " 热更新回退重启：" + why
		return false, nil
	}
	h.noteKernel(name, contracts.KernelEventHotUsersAttempted, req.Revision, req.TraceID, "hot_users", pidPtr, nil)
	revokedSet := map[string]bool{}
	for _, u := range req.RevokedUsers[name] {
		if u != "" {
			revokedSet[u] = true
		}
	}
	totalDisconnects := 0
	allHaveDisconnects := true
	anyRevoke := false
	for _, ib := range plan.Inbounds {
		revoke := intersectRevoked(ib.Removed, revokedSet)
		if len(revoke) > 0 {
			anyRevoke = true
		}
		parsed, status, err := h.putSingboxInboundUsers(ctx, observer, ib, plan.StatsUsers, revoke)
		if err != nil {
			failReason := fmt.Sprintf("tag=%s status=%d error=%s", ib.Tag, status, err.Error())
			h.noteKernel(name, contracts.KernelEventHotUsersFailed, req.Revision, req.TraceID, failReason, pidPtr, nil)
			h.noteKernel(name, contracts.KernelEventHotUsersFallback, req.Revision, req.TraceID, failReason, pidPtr, nil)
			res.Reason = name + " 热更新失败，改为重启：" + failReason
			return false, nil
		}
		if status != http.StatusOK || !parsed.OK {
			failReason := fmt.Sprintf("tag=%s status=%d stage=%s error=%s", ib.Tag, status, parsed.Stage, parsed.Error)
			h.noteKernel(name, contracts.KernelEventHotUsersFailed, req.Revision, req.TraceID, failReason, pidPtr, nil)
			h.noteKernel(name, contracts.KernelEventHotUsersFallback, req.Revision, req.TraceID, failReason, pidPtr, nil)
			res.Reason = name + " 热更新失败，改为重启：" + failReason
			return false, nil
		}
		if len(revoke) > 0 && len(parsed.Results) == 0 {
			allHaveDisconnects = false
			continue
		}
		for _, item := range parsed.Results {
			if item.ClosedConnections == nil || item.ClosedSessions == nil || *item.ClosedConnections < 0 || *item.ClosedSessions < 0 {
				allHaveDisconnects = false
				continue
			}
			totalDisconnects += *item.ClosedConnections + *item.ClosedSessions
		}
	}
	if err := writeAtomic(cur, body); err != nil {
		return false, err
	}
	var disconnects *int
	if allHaveDisconnects {
		d := 0
		if anyRevoke {
			d = totalDisconnects
		}
		disconnects = &d
	}
	h.noteKernel(name, contracts.KernelEventHotUsersSucceeded, req.Revision, req.TraceID, "hot_users", pidPtr, disconnects)
	res.Mode = firstMode(res.Mode, contracts.ApplyHotUsers)
	res.PID = h.Sup.Running()
	res.Disconnects[name] = disconnects
	return true, nil
}
