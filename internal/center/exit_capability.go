package center

func exitBody(args map[string]any) map[string]any {
	return pick(args, "gate_id", "remark", "kind", "address", "port", "username", "password", "link", "source_id", "profile_id", "mode", "match", "node_id", "enabled", "pin_mode", "pinned_gate_id", "confirm_offline_switch", "expires_at", "max_concurrency", "queue_ms", "idle_evict_sec")
}

func exitKindOptions() [][2]string {
	out := [][2]string{}
	for _, k := range exitKinds {
		if k.Kind != "freedom" {
			out = append(out, [2]string{k.Kind, k.Label})
		}
	}
	return out
}
