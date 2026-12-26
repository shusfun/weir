package gate

import (
	"io"
	"net"
	"testing"
	"time"
)

func TestSocksUDPMeasuresUpstreamNotLocalRelay(t *testing.T) {
	reject := socksReply(t, 0x07)
	allow := socksReply(t, 0x00)
	ctx := t.Context()
	supported, known := socksUDP(ctx, reject, "", "")
	if !known || supported {
		t.Fatalf("rejected associate = supported %v known %v", supported, known)
	}
	supported, known = socksUDP(ctx, allow, "", "")
	if !known || !supported {
		t.Fatalf("accepted associate = supported %v known %v", supported, known)
	}
}

func socksReply(t *testing.T, code byte) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(2 * time.Second))
				buf := make([]byte, 32)
				if _, err := io.ReadFull(c, buf[:3]); err != nil {
					return
				}
				_, _ = c.Write([]byte{0x05, 0x00})
				if _, err := io.ReadFull(c, buf[:10]); err != nil {
					return
				}
				_, _ = c.Write([]byte{0x05, code, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
				// 读完完整请求后半关闭写端并等对端关闭，避免 Windows 关闭带未读字节的 socket 触发 TCP RST。
				if cw, ok := c.(interface{ CloseWrite() error }); ok {
					_ = cw.CloseWrite()
				}
				_, _ = io.Copy(io.Discard, c)
			}(c)
		}
	}()
	return ln.Addr().String()
}
