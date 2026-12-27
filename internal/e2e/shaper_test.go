//go:build e2e && linux

package e2e

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/gate"
	"github.com/shusfun/weir/packages/contracts"
)

// 真内核端到端：客户端 → 真实 sing-box（socks 入站 → socks 出站改连回环准入端口）→ weir gate shaper → 上游 SOCKS5。
// 覆盖硬上限、排队放行与超时快断、真实 TCP_INFO 空闲驱逐、UDP ASSOCIATE 豁免与 SIGHUP 热重载不断连。

type e2eSOCKS5Upstream struct {
	ln       net.Listener
	accepted atomic.Int64
	live     atomic.Int64
}

func startE2ESOCKS5(t *testing.T) *e2eSOCKS5Upstream {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	u := &e2eSOCKS5Upstream{ln: ln}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			u.accepted.Add(1)
			u.live.Add(1)
			go func() {
				defer u.live.Add(-1)
				u.serve(c)
			}()
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return u
}

func (u *e2eSOCKS5Upstream) port() int { return u.ln.Addr().(*net.TCPAddr).Port }

func (u *e2eSOCKS5Upstream) serve(c net.Conn) {
	defer c.Close()
	var h [2]byte
	if _, err := io.ReadFull(c, h[:]); err != nil || h[0] != 5 {
		return
	}
	methods := make([]byte, h[1])
	if _, err := io.ReadFull(c, methods); err != nil || !bytes.Contains(methods, []byte{2}) {
		_, _ = c.Write([]byte{5, 0xff})
		return
	}
	_, _ = c.Write([]byte{5, 2})
	var v [2]byte
	if _, err := io.ReadFull(c, v[:]); err != nil {
		return
	}
	user := make([]byte, v[1])
	_, _ = io.ReadFull(c, user)
	var pl [1]byte
	_, _ = io.ReadFull(c, pl[:])
	pass := make([]byte, pl[0])
	_, _ = io.ReadFull(c, pass)
	if string(user) != "alice" || string(pass) != "s3cret" {
		_, _ = c.Write([]byte{1, 1})
		return
	}
	_, _ = c.Write([]byte{1, 0})
	var req [4]byte
	if _, err := io.ReadFull(c, req[:]); err != nil {
		return
	}
	if err := skipSOCKSAddr(c, req[3]); err != nil {
		return
	}
	if req[1] == 3 {
		pc, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			return
		}
		defer pc.Close()
		port := pc.LocalAddr().(*net.UDPAddr).Port
		_, _ = c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, byte(port >> 8), byte(port)})
		go func() {
			buf := make([]byte, 64<<10)
			for {
				n, from, err := pc.ReadFrom(buf)
				if err != nil {
					return
				}
				_, _ = pc.WriteTo(buf[:n], from)
			}
		}()
		_, _ = io.Copy(io.Discard, c)
		return
	}
	_, _ = c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0})
	_, _ = io.Copy(c, c)
}

func skipSOCKSAddr(r io.Reader, atyp byte) error {
	n := 0
	switch atyp {
	case 1:
		n = 4
	case 4:
		n = 16
	case 3:
		var l [1]byte
		if _, err := io.ReadFull(r, l[:]); err != nil {
			return err
		}
		n = int(l[0])
	default:
		return errors.New("bad atyp")
	}
	_, err := io.CopyN(io.Discard, r, int64(n+2))
	return err
}

type shaperE2E struct {
	t       *testing.T
	up      *e2eSOCKS5Upstream
	inPort  int
	spec    contracts.ExitShaperSpec
	cfgPath string
}

func writeShaperConfig(t *testing.T, path string, spec contracts.ExitShaperSpec) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"exit_shapers": []contracts.ExitShaperSpec{spec}})
	if err != nil {
		t.Fatal(err)
	}
	tmp := path + ".tmp"
	if err = os.WriteFile(tmp, body, 0o640); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

func startShaperE2E(t *testing.T, edit func(*contracts.ExitShaperSpec)) *shaperE2E {
	t.Helper()
	bin := os.Getenv("WEIR_E2E_SINGBOX")
	if bin == "" {
		t.Fatal("WEIR_E2E_SINGBOX is required for the exit shaper end-to-end test")
	}
	dir := t.TempDir()
	h := &shaperE2E{t: t, up: startE2ESOCKS5(t), inPort: freePort(t), cfgPath: filepath.Join(dir, "shaper.json")}
	h.spec = contracts.ExitShaperSpec{OutboundTag: "x-shaper", ListenPort: freePort(t), UpstreamAddr: "127.0.0.1", UpstreamPort: h.up.port(), MaxConcurrency: 2, QueueMS: 1500, IdleEvictSec: contracts.MinExitShaperIdleSec, MaxTotalConns: 64}
	if edit != nil {
		edit(&h.spec)
	}
	writeShaperConfig(t, h.cfgPath, h.spec)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- gate.RunShaper(ctx, h.cfgPath) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("shaper exited with error: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("shaper did not stop")
		}
	})
	eventually(t, 5*time.Second, "shaper listening", func() bool {
		c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(h.spec.ListenPort)), 200*time.Millisecond)
		if err == nil {
			_ = c.Close()
			return true
		}
		return false
	})

	sbCfg := map[string]any{
		"log":      map[string]any{"level": "warn"},
		"inbounds": []any{map[string]any{"type": "socks", "tag": "in", "listen": "127.0.0.1", "listen_port": h.inPort}},
		"outbounds": []any{map[string]any{
			"type": "socks", "tag": h.spec.OutboundTag, "version": "5",
			"server": "127.0.0.1", "server_port": h.spec.ListenPort, "username": "alice", "password": "s3cret",
		}},
		"route": map[string]any{"final": h.spec.OutboundTag},
	}
	raw, _ := json.Marshal(sbCfg)
	sbPath := filepath.Join(dir, "sing-box.json")
	if err := os.WriteFile(sbPath, raw, 0o640); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(bin, "check", "-c", sbPath).CombinedOutput(); err != nil {
		t.Fatalf("sing-box check: %v\n%s", err, out)
	}
	cmd := exec.Command(bin, "run", "-c", sbPath)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	eventually(t, 10*time.Second, "sing-box socks inbound", func() bool {
		c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(h.inPort)), 200*time.Millisecond)
		if err == nil {
			_ = c.Close()
			return true
		}
		return false
	})
	return h
}

// clientConnect 经 sing-box 入站发起 CONNECT（无认证）。sing-box 可能先应答再拨出站，所以以回显判定是否真正连通。
func (h *shaperE2E) clientConnect() net.Conn {
	h.t.Helper()
	c, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(h.inPort)))
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { _ = c.Close() })
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	defer c.SetDeadline(time.Time{})
	if _, err = c.Write([]byte{5, 1, 0}); err != nil {
		h.t.Fatal(err)
	}
	var r [2]byte
	if _, err = io.ReadFull(c, r[:]); err != nil {
		h.t.Fatal(err)
	}
	req := []byte{5, 1, 0, 1, 203, 0, 113, 9, 0x01, 0xbb}
	if _, err = c.Write(req); err != nil {
		h.t.Fatal(err)
	}
	var rep [10]byte
	_, _ = io.ReadFull(c, rep[:])
	return c
}

func roundTrip(c net.Conn, msg string, wait time.Duration) error {
	_ = c.SetDeadline(time.Now().Add(wait))
	defer c.SetDeadline(time.Time{})
	if _, err := c.Write([]byte(msg)); err != nil {
		return err
	}
	got := make([]byte, len(msg))
	if _, err := io.ReadFull(c, got); err != nil {
		return err
	}
	if string(got) != msg {
		return fmt.Errorf("echo mismatch %q", got)
	}
	return nil
}

func TestShaperSingboxE2E(t *testing.T) {
	t.Run("hard limit and queue timeout never dial upstream", func(t *testing.T) {
		h := startShaperE2E(t, func(s *contracts.ExitShaperSpec) { s.QueueMS = 500 })
		a, b := h.clientConnect(), h.clientConnect()
		for _, c := range []net.Conn{a, b} {
			if err := roundTrip(c, "within-limit", 5*time.Second); err != nil {
				t.Fatalf("connection within the limit failed: %v", err)
			}
		}
		before := h.up.accepted.Load()
		started := time.Now()
		over := h.clientConnect()
		if err := roundTrip(over, "over-limit", 4*time.Second); err == nil {
			t.Fatal("third connection passed a limit of 2")
		}
		if elapsed := time.Since(started); elapsed > time.Duration(contracts.SingboxTCPConnectTimeoutMS)*time.Millisecond {
			t.Fatalf("queue timeout took %v; must fail before sing-box's own connect timeout", elapsed)
		}
		if n := h.up.accepted.Load() - before; n != 0 {
			t.Fatalf("rejected connection reached upstream %d times", n)
		}
	})

	t.Run("queued connection admitted when a slot frees", func(t *testing.T) {
		h := startShaperE2E(t, func(s *contracts.ExitShaperSpec) { s.QueueMS = 2500 })
		a, b := h.clientConnect(), h.clientConnect()
		for _, c := range []net.Conn{a, b} {
			if err := roundTrip(c, "hold", 5*time.Second); err != nil {
				t.Fatal(err)
			}
		}
		go func() { time.Sleep(400 * time.Millisecond); _ = a.Close() }()
		waiting := h.clientConnect()
		if err := roundTrip(waiting, "granted", 4*time.Second); err != nil {
			t.Fatalf("queued connection not admitted after a slot freed: %v", err)
		}
		if err := roundTrip(b, "still-alive", 3*time.Second); err != nil {
			t.Fatalf("unrelated connection disturbed: %v", err)
		}
	})

	t.Run("idle connection evicted via TCP_INFO", func(t *testing.T) {
		h := startShaperE2E(t, nil)
		idle, busy := h.clientConnect(), h.clientConnect()
		for _, c := range []net.Conn{idle, busy} {
			if err := roundTrip(c, "warm", 5*time.Second); err != nil {
				t.Fatal(err)
			}
		}
		deadline := time.Now().Add(time.Duration(h.spec.IdleEvictSec+2) * time.Second)
		for time.Now().Before(deadline) {
			if err := roundTrip(busy, "keepalive", 3*time.Second); err != nil {
				t.Fatalf("busy connection broke: %v", err)
			}
			time.Sleep(2 * time.Second)
		}
		fresh := h.clientConnect()
		if err := roundTrip(fresh, "after-evict", 4*time.Second); err != nil {
			t.Fatalf("new connection not admitted by evicting the idle one: %v", err)
		}
		if err := roundTrip(idle, "zombie", 3*time.Second); err == nil {
			t.Fatal("idle connection survived eviction")
		}
		if err := roundTrip(busy, "busy-survives", 3*time.Second); err != nil {
			t.Fatalf("busy connection was evicted instead of the idle one: %v", err)
		}
	})

	t.Run("udp associate exempt from the limit", func(t *testing.T) {
		h := startShaperE2E(t, nil)
		tcp1 := h.clientConnect()
		if err := roundTrip(tcp1, "tcp1", 5*time.Second); err != nil {
			t.Fatal(err)
		}
		ctrl, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(h.inPort)))
		if err != nil {
			t.Fatal(err)
		}
		defer ctrl.Close()
		_ = ctrl.SetDeadline(time.Now().Add(5 * time.Second))
		_, _ = ctrl.Write([]byte{5, 1, 0})
		var r [2]byte
		if _, err = io.ReadFull(ctrl, r[:]); err != nil {
			t.Fatal(err)
		}
		_, _ = ctrl.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0})
		var rep [10]byte
		if _, err = io.ReadFull(ctrl, rep[:]); err != nil || rep[1] != 0 {
			t.Fatalf("UDP ASSOCIATE via sing-box failed: %v %v", rep, err)
		}
		_ = ctrl.SetDeadline(time.Time{})
		relay := &net.UDPAddr{IP: net.IP(rep[4:8]), Port: int(binary.BigEndian.Uint16(rep[8:10]))}
		if relay.IP.IsUnspecified() {
			relay.IP = net.IPv4(127, 0, 0, 1)
		}
		pc, err := net.DialUDP("udp", nil, relay)
		if err != nil {
			t.Fatal(err)
		}
		defer pc.Close()
		packet := append([]byte{0, 0, 0, 1, 203, 0, 113, 53, 0, 53}, "udp-through-shaper"...)
		got := make([]byte, 2048)
		ok := false
		for i := 0; i < 5 && !ok; i++ {
			_, _ = pc.Write(packet)
			_ = pc.SetReadDeadline(time.Now().Add(time.Second))
			if n, err := pc.Read(got); err == nil && bytes.Contains(got[:n], []byte("udp-through-shaper")) {
				ok = true
			}
		}
		if !ok {
			t.Fatal("UDP datagram did not round-trip through sing-box and the upstream relay")
		}
		// UDP 控制连接已让出名额：上限 2 时还能再建一条 TCP。
		tcp2 := h.clientConnect()
		if err = roundTrip(tcp2, "tcp2", 5*time.Second); err != nil {
			t.Fatalf("UDP control connection still occupies a TCP slot: %v", err)
		}
		_ = pc.SetReadDeadline(time.Now().Add(time.Second))
		_, _ = pc.Write(packet)
		if n, err := pc.Read(got); err != nil || !bytes.Contains(got[:n], []byte("udp-through-shaper")) {
			t.Fatalf("UDP association broken after TCP slots filled: %v", err)
		}
	})

	t.Run("sighup reload keeps connections", func(t *testing.T) {
		h := startShaperE2E(t, func(s *contracts.ExitShaperSpec) { s.QueueMS = 300 })
		a, b := h.clientConnect(), h.clientConnect()
		for _, c := range []net.Conn{a, b} {
			if err := roundTrip(c, "pre-reload", 5*time.Second); err != nil {
				t.Fatal(err)
			}
		}
		next := h.spec
		next.MaxConcurrency = 3
		writeShaperConfig(t, h.cfgPath, next)
		if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
			t.Fatal(err)
		}
		var c net.Conn
		eventually(t, 5*time.Second, "raised limit applied", func() bool {
			c = h.clientConnect()
			return roundTrip(c, "third", 2*time.Second) == nil
		})
		for _, conn := range []net.Conn{a, b} {
			if err := roundTrip(conn, "post-reload", 3*time.Second); err != nil {
				t.Fatalf("reload dropped an existing connection: %v", err)
			}
		}
	})
}
