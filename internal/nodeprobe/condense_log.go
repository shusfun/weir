package nodeprobe

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// routineLogLine 匹配三种内核的常规 info/debug/trace 日志行（mihomo level=info、sing-box INFO、xray [Info]）。
var routineLogLine = regexp.MustCompile(`(?i:\blevel=(info|debug|trace)\b)|\s(INFO|DEBUG|TRACE)\s|(?i:\[(info|debug)\])`)

const condenseGap = " … "

// CondenseLog 把实测原因与内核日志压到 max 个字符以内存库：去掉常规启动 info 噪音，
// 保留开头的结论与末尾的关键错误行；仍超长时截掉中间，不丢尾巴（超时告警通常在最后）。
func CondenseLog(s string, max int) string {
	s = strings.TrimSpace(s)
	if s == "" || max <= 0 {
		return ""
	}
	var kept []string
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		for _, seg := range strings.Split(line, "；") {
			seg = strings.TrimSpace(seg)
			if seg == "" || routineLogLine.MatchString(seg) {
				continue
			}
			kept = append(kept, seg)
		}
	}
	out := strings.Join(kept, "\n")
	if utf8.RuneCountInString(out) <= max {
		return out
	}
	gap := utf8.RuneCountInString(condenseGap)
	if max <= gap+2 {
		return string([]rune(out)[:max])
	}
	head := []rune(kept[0])
	headBudget := max / 3
	if len(kept) == 1 {
		// 只有一段时同样保头保尾，截掉中间。
		return string(head[:headBudget]) + condenseGap + string(head[len(head)-(max-headBudget-gap):])
	}
	if len(head) > headBudget {
		head = head[:headBudget]
	}
	tailBudget := max - len(head) - gap
	var tail []rune
	for i := len(kept) - 1; i >= 1 && tailBudget > 0; i-- {
		line := []rune(kept[i])
		if len(tail) > 0 {
			line = append(line, '\n')
		}
		if len(line) > tailBudget {
			line = line[len(line)-tailBudget:]
		}
		tail = append(line, tail...)
		tailBudget -= len(line)
	}
	return string(head) + condenseGap + string(tail)
}
