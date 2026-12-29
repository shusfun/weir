package gate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shusfun/weir/packages/contracts"
)

func firstMode(current, next string) string {
	if current == "" || current == contracts.ApplyUnchanged {
		return next
	}
	if next == contracts.ApplyRestart {
		return next
	}
	return current
}

func errString(err error) string {
	if err == nil {
		return "健康检查未通过"
	}
	return err.Error()
}

func writeAtomic(path string, body []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, body, 0640); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (h *Helper) tryXrayHotUsers(ctx context.Context, req ApplyRequest, cur string, existing, body []byte, res *ApplyResult) (bool, error) {
	const name = "xray"
	added, removed, only, deltaErr := userDelta(existing, body)
	if deltaErr != nil {
		pid := runningPID(h.Sup, name)
		h.noteKernel(name, contracts.KernelEventHotUsersFallback, req.Revision, req.TraceID, deltaErr.Error(), pid, nil)
		res.Reason = name + " 热更新回退重启：" + deltaErr.Error()
		return false, nil
	}
	if !only || (len(added) == 0 && len(removed) == 0) {
		return false, nil
	}
	pid := runningPID(h.Sup, name)
	if req.StatsPorts[name] <= 0 {
		h.noteKernel(name, contracts.KernelEventHotUsersFallback, req.Revision, req.TraceID, "stats_port_missing", pid, nil)
		res.Reason = name + " 热更新回退重启：stats_port_missing"
		return false, nil
	}
	h.noteKernel(name, contracts.KernelEventHotUsersAttempted, req.Revision, req.TraceID, contracts.KernelEventHotUsersAttempted, pid, nil)
	if err := h.applyUserDelta(ctx, name, req.StatsPorts[name], added, removed); err != nil {
		h.noteKernel(name, contracts.KernelEventHotUsersFailed, req.Revision, req.TraceID, err.Error(), pid, nil)
		h.noteKernel(name, contracts.KernelEventHotUsersFallback, req.Revision, req.TraceID, err.Error(), pid, nil)
		res.Reason = name + " 热更新失败，改为重启：" + err.Error()
		return false, nil
	}
	if err := writeAtomic(cur, body); err != nil {
		return false, err
	}
	pid = runningPID(h.Sup, name)
	var disconnects *int
	if len(removed) == 0 {
		d := 0
		disconnects = &d
	}
	h.noteKernel(name, contracts.KernelEventHotUsersSucceeded, req.Revision, req.TraceID, contracts.KernelEventHotUsersSucceeded, pid, disconnects)
	res.Mode = firstMode(res.Mode, contracts.ApplyHotUsers)
	res.PID = h.Sup.Running()
	res.Disconnects[name] = disconnects
	if req.ForceRestart[name] {
		oldPID := runningPID(h.Sup, name)
		h.noteKernel(name, "stop", req.Revision, req.TraceID, "force_disconnect", oldPID, nil)
		if err := h.Sup.Start(name); err != nil || !h.requestHealthy(name, req) {
			return false, &xrayForceRestartError{msg: name + " 撤权后重启失败：" + errString(err)}
		}
		h.noteKernel(name, "start", req.Revision, req.TraceID, "force_disconnect", runningPID(h.Sup, name), nil)
		res.Mode = contracts.ApplyRestart
		res.Reason = "force_disconnect"
		res.PID = h.Sup.Running()
	}
	return true, nil
}

type xrayForceRestartError struct {
	msg string
}

func (e *xrayForceRestartError) Error() string { return e.msg }

func (h *Helper) applyUserDelta(ctx context.Context, kernel string, port int, added, removed []userChange) error {
	if port <= 0 {
		return fmt.Errorf("%s 没有统计端口，不能热更新用户", kernel)
	}
	server := fmt.Sprintf("127.0.0.1:%d", port)
	bin, err := h.kernelBinary(kernel)
	if err != nil {
		return err
	}
	for _, item := range removed {
		if err := h.xrayRemoveUser(ctx, bin, server, item.Tag, item.Email); err != nil {
			return err
		}
	}
	for _, item := range added {
		if err := h.xrayAddUser(ctx, bin, server, item); err != nil {
			return err
		}
	}
	return nil
}

func (h *Helper) kernelBinary(name string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(h.P.KernelsDir, name+".version"))
	if err != nil {
		return "", err
	}
	version := strings.TrimSpace(string(raw))
	if version == "" {
		return "", fmt.Errorf("%s version missing", name)
	}
	return filepath.Join(h.P.KernelsDir, name+"-"+version), nil
}

func runXrayAPI(ctx context.Context, bin string, args []string, stdin []byte) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	if len(stdin) > 0 {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if text == "" {
			text = err.Error()
		}
		return text, fmt.Errorf("%s", text)
	}
	return text, nil
}

// xrayAddUser 按 Xray 26.3 的 `api adu` 写入一份入站配置。
// 命令把 JSON 当配置文件解析，再调用 HandlerService.AlterInbound/AddUserOperation。
// 接口失败时进程仍可能以 0 退出，所以必须看到「Added 1 user」和「result: ok」。
func (h *Helper) xrayAddUser(ctx context.Context, bin, server string, item userChange) error {
	if item.Protocol == "" {
		return fmt.Errorf("xray api adu: 入站 %s 没有协议", item.Tag)
	}
	if strings.TrimSpace(item.Email) == "" || strings.HasPrefix(item.Email, "-") {
		return fmt.Errorf("xray api adu: 邮箱不能作为命令参数")
	}
	settings := map[string]any{"clients": []json.RawMessage{item.Add}}
	if item.Protocol == "vless" {
		settings["decryption"] = "none"
	}
	body, err := json.Marshal(map[string]any{
		"inbounds": []any{map[string]any{
			"tag": item.Tag, "listen": "127.0.0.1", "port": 1, "protocol": item.Protocol, "settings": settings,
		}},
	})
	if err != nil {
		return err
	}
	text, err := runXrayAPI(ctx, bin, []string{"api", "adu", "--server=" + server, "-timeout=7", "stdin:"}, body)
	if err != nil {
		return fmt.Errorf("xray api adu: %w", err)
	}
	if !strings.Contains(text, "Added 1 user") || !strings.Contains(text, "result: ok") {
		return fmt.Errorf("xray api adu: %s", text)
	}
	return nil
}

// xrayRemoveUser 使用 `api rmu -tag <入站> <邮箱>`。只把字段放进 stdin 时，26.3.27 返回 inbound tag not specified。
func xrayRemoveArgs(server, tag, email string) []string {
	return []string{"api", "rmu", "--server=" + server, "-timeout=7", "-tag=" + tag, email}
}

func (h *Helper) xrayRemoveUser(ctx context.Context, bin, server, tag, email string) error {
	if tag == "" || strings.ContainsAny(tag, " \t\r\n") {
		return fmt.Errorf("xray api rmu: 入站标签无效")
	}
	if strings.TrimSpace(email) == "" || strings.HasPrefix(email, "-") || strings.ContainsAny(email, " \t\r\n") {
		return fmt.Errorf("xray api rmu: 邮箱不能作为命令参数")
	}
	text, err := runXrayAPI(ctx, bin, xrayRemoveArgs(server, tag, email), nil)
	if err != nil {
		return fmt.Errorf("xray api rmu: %w", err)
	}
	if strings.Contains(text, "inbound tag not specified") || !strings.Contains(text, "Removed 1 user") {
		return fmt.Errorf("xray api rmu: %s", text)
	}
	return nil
}

const maxKernelEventReasonBytes = 200

func truncateKernelEventReason(reason string) string {
	if len(reason) <= maxKernelEventReasonBytes {
		return reason
	}
	cut := maxKernelEventReasonBytes
	for cut > 0 && !utf8.RuneStart(reason[cut]) {
		cut--
	}
	return reason[:cut]
}

func (h *Helper) noteKernel(kernel, kind string, revision int64, traceID, reason string, pid *int, disconnects *int) {
	event := contracts.KernelEvent{
		At:          time.Now().UTC(),
		Kernel:      kernel,
		Kind:        kind,
		Revision:    revision,
		Reason:      truncateKernelEventReason(reason),
		TraceID:     traceID,
		PID:         pid,
		Disconnects: disconnects,
	}
	h.recordKernel(event)
}

func (h *Helper) recordKernel(event contracts.KernelEvent) {
	h.eventsMu.Lock()
	h.events = append(h.events, event)
	if len(h.events) > 200 {
		h.events = h.events[len(h.events)-200:]
	}
	h.eventsMu.Unlock()
	path := filepath.Join(h.P.CoresDir, "kernel-events.jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0640)
	if err != nil {
		return
	}
	defer f.Close()
	raw, err := json.Marshal(event)
	// json-err-tolerated: kernel event log append is best-effort local telemetry
	if err != nil {
		log.Printf("operation=gate.kernel_event.marshal outcome=failed reason=%q", err.Error())
		return
	}
	_, _ = f.Write(append(raw, '\n'))
}

func (h *Helper) peekKernelEvents() []contracts.KernelEvent {
	h.eventsMu.Lock()
	defer h.eventsMu.Unlock()
	return append([]contracts.KernelEvent(nil), h.events...)
}

func (h *Helper) takeKernelEvents() []contracts.KernelEvent {
	h.eventsMu.Lock()
	defer h.eventsMu.Unlock()
	if len(h.events) == 0 {
		return nil
	}
	out := append([]contracts.KernelEvent(nil), h.events...)
	h.events = nil
	return out
}
