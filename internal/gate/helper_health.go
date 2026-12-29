package gate

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
)

func (h *Helper) savedAuxiliaryHealth(name string) ([]int, error) {
	body, err := os.ReadFile(h.Sup.config(name))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s config: %w", name, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		log.Printf("operation=gate.helper.aux_health.decode outcome=failed kernel=%s reason=%q", name, err.Error())
		return nil, fmt.Errorf("decode %s config: %w", name, err)
	}
	var ports []int
	key, portKey := "inbounds", "listen_port"
	if name == "mihomo" {
		key, portKey = "listeners", "port"
	}
	items, _ := doc[key].([]any)
	for _, raw := range items {
		in, _ := raw.(map[string]any)
		tag, _ := in["tag"].(string)
		if name != "mihomo" && !strings.HasPrefix(tag, "weir-bridge-") {
			continue
		}
		if p, ok := in[portKey].(float64); ok && p > 0 {
			ports = append(ports, int(p))
		}
	}
	return ports, nil
}
