package nodeprobe

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// 存库日志：滤掉常规启动 info 噪音，保留开头结论与末尾关键错误行，超长时截中间而不是丢尾巴。
func TestCondenseLogKeepsTailErrors(t *testing.T) {
	head := "经节点访问测试端点失败：TLS 握手失败：EOF"
	tailLine := "level=warning msg=\"[TCP] dial node-test --> center.example.test:443 error: context deadline exceeded\""
	noise := strings.Repeat(mihomoStartupNoise, 30)
	got := CondenseLog(head+"；"+noise+tailLine, 500)
	if utf8.RuneCountInString(got) > 500 {
		t.Fatalf("condensed log has %d runes, want <= 500", utf8.RuneCountInString(got))
	}
	if !strings.Contains(got, "context deadline exceeded") || !strings.HasPrefix(got, head) || strings.Contains(got, "level=info") {
		t.Fatalf("condensed log lost key lines or kept noise: %q", got)
	}
	long := head + "\n" + strings.Repeat("level=warning msg=\"other warning line\"\n", 40) + tailLine
	got = CondenseLog(long, 300)
	if utf8.RuneCountInString(got) > 300 || !strings.Contains(got, "context deadline exceeded") || !strings.HasPrefix(got, "经节点访问") {
		t.Fatalf("over-long warnings must keep head and tail: %q", got)
	}
	if CondenseLog("", 500) != "" || CondenseLog("短原因", 500) != "短原因" {
		t.Fatal("short inputs must be unchanged")
	}
	if got := CondenseLog(mihomoStartupNoise, 500); got != "" {
		t.Fatalf("noise-only log = %q, want empty", got)
	}
}
