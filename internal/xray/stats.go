package xray

import (
	"cmp"
	"slices"
	"strings"
)

// Traffic scope identifiers reported in TrafficStat.ScopeType.
const (
	ScopeClient   = "client"
	ScopeInbound  = "inbound"
	ScopeOutbound = "outbound"
	ScopeCore     = "core"
)

// TrafficStat holds cumulative directional byte counts for a single engine scope.
type TrafficStat struct {
	Engine    string
	ScopeType string
	ScopeKey  string
	Uplink    int64
	Downlink  int64
}

func foldCounters(engine string, samples []counterSample) []TrafficStat {
	type scopeID struct {
		kind string
		key  string
	}
	grouped := make(map[scopeID]*TrafficStat)
	for _, item := range samples {
		scopeType, scopeKey, dir, ok := parseCounterName(item.name)
		if !ok {
			continue
		}
		id := scopeID{kind: scopeType, key: scopeKey}
		rec, exists := grouped[id]
		if !exists {
			rec = &TrafficStat{
				Engine:    engine,
				ScopeType: scopeType,
				ScopeKey:  scopeKey,
			}
			grouped[id] = rec
		}
		switch dir {
		case "uplink":
			rec.Uplink = item.value
		case "downlink":
			rec.Downlink = item.value
		}
	}
	result := make([]TrafficStat, 0, len(grouped))
	for _, rec := range grouped {
		result = append(result, *rec)
	}
	slices.SortFunc(result, func(a, b TrafficStat) int {
		if c := cmp.Compare(a.ScopeType, b.ScopeType); c != 0 {
			return c
		}
		return cmp.Compare(a.ScopeKey, b.ScopeKey)
	})
	return result
}

func parseCounterName(name string) (scopeType, scopeKey, direction string, ok bool) {
	segments := strings.Split(name, ">>>")
	if len(segments) != 4 || segments[2] != "traffic" {
		return "", "", "", false
	}
	if strings.TrimSpace(segments[1]) == "" {
		return "", "", "", false
	}
	switch segments[0] {
	case "user":
		scopeType = ScopeClient
	case ScopeInbound, ScopeOutbound, ScopeCore:
		scopeType = segments[0]
	default:
		return "", "", "", false
	}
	return scopeType, segments[1], segments[3], true
}
