package center

import (
	"fmt"
	"strings"
)

func nodeSetting(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return strings.TrimSpace(v)
}

func firstOf(list string) string {
	for _, part := range strings.Split(list, ",") {
		if p := strings.TrimSpace(part); p != "" {
			return p
		}
	}
	return ""
}

func nodeTag(id int) string { return fmt.Sprintf("node-%d", id) }
