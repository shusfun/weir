package center

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/shusfun/weir/packages/contracts"
)

const (
	edgeFeedMaxBodyBytes = 2 << 20
	edgeFeedMaxEntries   = 200
	edgeFeedDefaultLimit = 20
)

var (
	errEdgeFeedTooLarge     = errors.New("edge_feed_too_large")
	errEdgeFeedBadFormat    = errors.New("invalid_edge_feed_format")
	errEdgeFeedBadPort      = errors.New("invalid_edge_candidate_port")
	errEdgeFeedBadCSVHeader = errors.New("invalid_cfst_csv_header")
	errEdgeFeedBadJSON      = errors.New("invalid_edge_feed_json")
)

var knownCFColos = map[string]bool{
	"AMS": true, "ARN": true, "ATL": true, "BKK": true, "BNE": true, "BOG": true,
	"BOM": true, "BOS": true, "CDG": true, "CGK": true, "CLT": true, "CMH": true,
	"CPH": true, "DEL": true, "DEN": true, "DFW": true, "DOH": true, "DUB": true,
	"DXB": true, "EWR": true, "FRA": true, "FUK": true, "GRU": true, "HEL": true,
	"HKG": true, "HNL": true, "IAH": true, "IAD": true, "ICN": true, "IND": true,
	"JNB": true, "KHH": true, "KIX": true, "KUL": true, "LAS": true, "LAX": true,
	"LHR": true, "LIS": true, "MAD": true, "MAN": true, "MEL": true, "MIA": true,
	"MNL": true, "MRS": true, "MSP": true, "MXP": true, "NRT": true, "ORD": true,
	"ORY": true, "OSL": true, "OTP": true, "PDX": true, "PHL": true, "PHX": true,
	"PRG": true, "SAN": true, "SCL": true, "SEA": true, "SEL": true, "SGP": true,
	"SIN": true, "SJC": true, "SLC": true, "SMF": true, "SOF": true, "SYD": true,
	"TPA": true, "TPE": true, "TYO": true, "VIE": true, "WAW": true, "YUL": true,
	"YVR": true, "YYZ": true, "ZRH": true,
}

type parsedEdgeFeedEntry struct {
	Addr     string `json:"addr"`
	Port     int    `json:"port"`
	Label    string `json:"label,omitempty"`
	ColoHint string `json:"colo_hint,omitempty"`
}

type parsedEdgeFeed struct {
	ResolvedFormat contracts.EdgeFeedFormat
	Entries        []parsedEdgeFeedEntry
	TotalRecords   int
	InvalidCount   int
	DuplicateCount int
}

type edgeAddrPortKey struct {
	addr string
	port int
}

func validEdgeFeedHost(addr string) bool {
	v := strings.TrimSpace(addr)
	if v == "" || len(v) > 253 {
		return false
	}
	if ip := net.ParseIP(v); ip != nil {
		if !ip.IsGlobalUnicast() ||
			ip.IsPrivate() ||
			ip.IsLoopback() ||
			ip.IsLinkLocalUnicast() ||
			ip.IsLinkLocalMulticast() ||
			ip.IsMulticast() ||
			ip.IsUnspecified() {
			return false
		}
		if ip4 := ip.To4(); ip4 != nil {
			if ip4[0] == 0 {
				return false
			}
			// Reject RFC 6598 CGNAT (100.64.0.0/10).
			if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
				return false
			}
		}
		return true
	}
	lower := strings.ToLower(strings.TrimSuffix(v, "."))
	if lower == "localhost" ||
		strings.HasSuffix(lower, ".localhost") ||
		strings.HasSuffix(lower, ".local") ||
		strings.HasSuffix(lower, ".internal") ||
		strings.HasSuffix(lower, ".localdomain") ||
		strings.HasSuffix(lower, ".arpa") ||
		strings.HasSuffix(lower, ".lan") ||
		strings.HasSuffix(lower, ".home") {
		return false
	}
	if !strings.Contains(lower, ".") {
		return false
	}
	labels := strings.Split(lower, ".")
	for idx, lbl := range labels {
		if lbl == "" || len(lbl) > 63 {
			return false
		}
		if lbl[0] == '-' || lbl[len(lbl)-1] == '-' {
			return false
		}
		allDigits := true
		for i := 0; i < len(lbl); i++ {
			c := lbl[i]
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
			if c < '0' || c > '9' {
				allDigits = false
			}
		}
		if idx == len(labels)-1 && allDigits {
			return false
		}
	}
	return true
}

func normalizeColoCode(raw string) string {
	cleaned := strings.TrimSpace(strings.TrimFunc(raw, func(r rune) bool {
		return !unicode.IsLetter(r)
	}))
	if len(cleaned) != 3 {
		return ""
	}
	upper := strings.ToUpper(cleaned)
	for i := 0; i < 3; i++ {
		if upper[i] < 'A' || upper[i] > 'Z' {
			return ""
		}
	}
	switch upper {
	case "N/A", "ERR", "API", "CDN", "DNS", "TCP", "UDP", "TLS", "SSL", "WEB", "ALL", "TOP", "NEW", "GET":
		return ""
	}
	return upper
}

func extractColoHintFromText(parts ...string) string {
	for _, part := range parts {
		if part == "" {
			continue
		}
		tokens := strings.FieldsFunc(part, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r)
		})
		for _, tok := range tokens {
			if len(tok) != 3 {
				continue
			}
			upper := strings.ToUpper(tok)
			if knownCFColos[upper] {
				return upper
			}
		}
	}
	return ""
}

func parseEdgeExplicitPortStr(raw string) (int, bool) {
	v := strings.TrimSpace(raw)
	if v == "" || len(v) > 5 {
		return 0, false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return 0, false
		}
	}
	p, err := strconv.Atoi(v)
	if err != nil || p < 1 || p > 65535 {
		return 0, false
	}
	return p, true
}

func stripEdgeLineComment(line string) (mainPart, comment string) {
	bestIdx := -1
	cutLen := 0
	if i := strings.IndexByte(line, '#'); i >= 0 {
		bestIdx, cutLen = i, 1
	}
	if i := strings.IndexByte(line, ';'); i >= 0 && (bestIdx < 0 || i < bestIdx) {
		bestIdx, cutLen = i, 1
	}
	if i := strings.Index(line, "//"); i >= 0 && (bestIdx < 0 || i < bestIdx) {
		bestIdx, cutLen = i, 2
	}
	if bestIdx < 0 {
		return strings.TrimSpace(line), ""
	}
	return strings.TrimSpace(line[:bestIdx]), strings.TrimSpace(line[bestIdx+cutLen:])
}

func detectEdgeFeedFormat(content string) contracts.EdgeFeedFormat {
	trimmed := strings.TrimSpace(content)
	if (strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "{")) && json.Valid([]byte(trimmed)) {
		return contracts.EdgeFeedFormatJSON
	}
	checked := 0
	for _, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "//") {
			continue
		}
		checked++
		if strings.Contains(line, ",") && isCFSTHeaderFields(strings.Split(line, ",")) {
			return contracts.EdgeFeedFormatCFSTCSV
		}
		if checked >= 10 {
			break
		}
	}
	return contracts.EdgeFeedFormatText
}

func isCFSTHeaderFields(fields []string) bool {
	if len(fields) < 3 {
		return false
	}
	hasIP := false
	hasMetric := false
	for _, f := range fields {
		low := strings.ToLower(strings.TrimSpace(f))
		if low == "ip" || low == "ip地址" || low == "ip 地址" || strings.Contains(low, "ip address") || low == "addr" || low == "address" {
			hasIP = true
		}
		if strings.Contains(low, "丢包") || strings.Contains(low, "loss") ||
			strings.Contains(low, "延迟") || strings.Contains(low, "latency") || strings.Contains(low, "delay") ||
			strings.Contains(low, "下载") || strings.Contains(low, "download") || strings.Contains(low, "speed") ||
			strings.Contains(low, "已发送") || strings.Contains(low, "sent") {
			hasMetric = true
		}
	}
	return hasIP && hasMetric
}

// ParseEdgeFeed 解析并过滤外部优选 IP / 域名源（auto/text/cfst_csv/json），去重并拦截内网/环回/无效端口。
func ParseEdgeFeed(raw []byte, format contracts.EdgeFeedFormat, defaultPort int, limit int) (parsedEdgeFeed, error) {
	if len(raw) > edgeFeedMaxBodyBytes {
		return parsedEdgeFeed{}, errEdgeFeedTooLarge
	}
	if format == "" {
		format = contracts.EdgeFeedFormatAuto
	}
	if !contracts.ValidEdgeFeedFormat(format) {
		return parsedEdgeFeed{}, errEdgeFeedBadFormat
	}
	if !contracts.ValidEdgeCandidatePort(defaultPort) {
		return parsedEdgeFeed{}, errEdgeFeedBadPort
	}
	if limit <= 0 {
		limit = edgeFeedDefaultLimit
	}
	if limit > edgeFeedMaxEntries {
		limit = edgeFeedMaxEntries
	}

	cleaned := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	resolved := format
	if resolved == contracts.EdgeFeedFormatAuto {
		resolved = detectEdgeFeedFormat(string(cleaned))
	}

	out := parsedEdgeFeed{ResolvedFormat: resolved}
	seen := make(map[edgeAddrPortKey]bool)

	addEntry := func(rawAddr string, explicitPort *int, label, coloHint string) {
		out.TotalRecords++
		parsedAddr, parsedPort, ok := contracts.ParseEdgeAddrPort(rawAddr)
		if !ok || !validEdgeFeedHost(parsedAddr) {
			out.InvalidCount++
			return
		}
		finalPort := parsedPort
		if explicitPort != nil {
			if !contracts.ValidEdgeCandidatePort(*explicitPort) {
				out.InvalidCount++
				return
			}
			if parsedPort > 0 && *explicitPort > 0 && parsedPort != *explicitPort {
				out.InvalidCount++
				return
			}
			if *explicitPort > 0 {
				finalPort = *explicitPort
			}
		}
		if finalPort == 0 && defaultPort > 0 {
			finalPort = defaultPort
		}
		key := edgeAddrPortKey{addr: parsedAddr, port: finalPort}
		if seen[key] {
			out.DuplicateCount++
			return
		}
		seen[key] = true
		if len(out.Entries) >= limit {
			return
		}
		colo := strings.ToUpper(strings.TrimSpace(coloHint))
		if colo == "" {
			colo = extractColoHintFromText(label)
		}
		lbl := truncateRunes(strings.TrimSpace(label), 64)
		if lbl == "" && colo != "" {
			lbl = colo
		}
		out.Entries = append(out.Entries, parsedEdgeFeedEntry{
			Addr:     parsedAddr,
			Port:     finalPort,
			Label:    lbl,
			ColoHint: truncateRunes(colo, 32),
		})
	}

	switch resolved {
	case contracts.EdgeFeedFormatText:
		parseEdgeFeedText(string(cleaned), addEntry)
	case contracts.EdgeFeedFormatCFSTCSV:
		if err := parseEdgeFeedCFSTCSV(string(cleaned), addEntry, &out); err != nil {
			return out, err
		}
	case contracts.EdgeFeedFormatJSON:
		if err := parseEdgeFeedJSON(cleaned, addEntry, &out); err != nil {
			return out, err
		}
	default:
		return out, errEdgeFeedBadFormat
	}
	return out, nil
}

func looksLikeEdgeEndpointToken(raw string) bool {
	v := strings.TrimSpace(raw)
	if v == "" || strings.Contains(v, "://") {
		return false
	}
	host := v
	if h, portStr, err := net.SplitHostPort(v); err == nil {
		if _, ok := parseEdgeExplicitPortStr(portStr); !ok {
			return false
		}
		host = h
	} else {
		host = strings.TrimSuffix(strings.TrimPrefix(v, "["), "]")
	}
	if net.ParseIP(host) != nil {
		return true
	}
	addr, _, ok := contracts.ParseEdgeAddrPort(v)
	return ok && strings.Contains(addr, ".") && validEdgeFeedHost(addr)
}

func parseEdgeLineEntry(line string, add func(string, *int, string, string)) {
	mainPart, comment := stripEdgeLineComment(line)
	if mainPart == "" {
		return
	}
	if strings.Contains(mainPart, ",") {
		rawSegs := strings.Split(mainPart, ",")
		segs := make([]string, 0, len(rawSegs))
		for _, s := range rawSegs {
			trimmed := strings.TrimSpace(s)
			if trimmed != "" {
				segs = append(segs, trimmed)
			}
		}
		if len(segs) > 1 {
			isMulti := false
			for _, seg := range segs[1:] {
				if fields := strings.Fields(seg); len(fields) > 0 && looksLikeEdgeEndpointToken(fields[0]) {
					isMulti = true
					break
				}
			}
			if isMulti {
				for _, seg := range segs {
					parseEdgeSingleEntry(seg, comment, add)
				}
				return
			}
		}
	}
	parseEdgeSingleEntry(mainPart, comment, add)
}

func parseEdgeSingleEntry(mainPart, comment string, add func(string, *int, string, string)) {
	normalized := strings.ReplaceAll(mainPart, ",", " ")
	fields := strings.Fields(normalized)
	if len(fields) == 0 {
		return
	}
	rawAddr := fields[0]
	var explicitPort *int
	extraStart := 1
	_, parsedPort, parsedOK := contracts.ParseEdgeAddrPort(rawAddr)
	if parsedOK && parsedPort == 0 && len(fields) > 1 {
		if p, ok := parseEdgeExplicitPortStr(fields[1]); ok {
			explicitPort = &p
			extraStart = 2
		}
	}
	var labelParts []string
	if extraStart < len(fields) {
		labelParts = append(labelParts, strings.Join(fields[extraStart:], " "))
	}
	if comment != "" {
		labelParts = append(labelParts, comment)
	}
	label := strings.Join(labelParts, " ")
	add(rawAddr, explicitPort, label, extractColoHintFromText(label))
}

func parseEdgeFeedText(content string, add func(string, *int, string, string)) {
	for _, rawLine := range strings.Split(content, "\n") {
		parseEdgeLineEntry(rawLine, add)
	}
}

func parseEdgeFeedCFSTCSV(content string, add func(string, *int, string, string), stats *parsedEdgeFeed) error {
	r := csv.NewReader(strings.NewReader(content))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	r.TrimLeadingSpace = true

	var (
		ipIdx       = -1
		portIdx     = -1
		sentIdx     = -1
		recvIdx     = -1
		lossIdx     = -1
		coloIdx     = -1
		foundHdr    = false
		rowsScanned = 0
	)

	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil && len(rec) == 0 {
			stats.TotalRecords++
			stats.InvalidCount++
			continue
		}
		empty := true
		for _, cell := range rec {
			if strings.TrimSpace(cell) != "" {
				empty = false
				break
			}
		}
		if empty {
			continue
		}
		if !foundHdr {
			rowsScanned++
			if isCFSTHeaderFields(rec) {
				foundHdr = true
				for i, col := range rec {
					low := strings.ToLower(strings.TrimSpace(col))
					switch {
					case ipIdx < 0 && (low == "ip" || low == "ip地址" || low == "ip 地址" || strings.Contains(low, "ip address") || low == "addr" || low == "address"):
						ipIdx = i
					case portIdx < 0 && (low == "port" || strings.Contains(low, "端口")):
						portIdx = i
					case sentIdx < 0 && (strings.Contains(low, "已发送") || low == "sent" || strings.Contains(low, "packets sent")):
						sentIdx = i
					case recvIdx < 0 && (strings.Contains(low, "已接收") || low == "received" || low == "recv" || strings.Contains(low, "packets received")):
						recvIdx = i
					case lossIdx < 0 && (strings.Contains(low, "丢包") || strings.Contains(low, "loss")):
						lossIdx = i
					case coloIdx < 0 && (strings.Contains(low, "地区") || strings.Contains(low, "colo") || strings.Contains(low, "datacenter") || strings.Contains(low, "region") || strings.Contains(low, "airport")):
						coloIdx = i
					}
				}
				continue
			}
			if rowsScanned >= 20 {
				return errEdgeFeedBadCSVHeader
			}
			continue
		}
		if ipIdx < 0 || ipIdx >= len(rec) {
			stats.TotalRecords++
			stats.InvalidCount++
			continue
		}
		rawAddr := strings.TrimSpace(rec[ipIdx])
		if rawAddr == "" {
			stats.TotalRecords++
			stats.InvalidCount++
			continue
		}
		if sentIdx >= 0 && recvIdx >= 0 && sentIdx < len(rec) && recvIdx < len(rec) {
			sent, sErr := strconv.Atoi(strings.TrimSpace(rec[sentIdx]))
			recv, rErr := strconv.Atoi(strings.TrimSpace(rec[recvIdx]))
			if sErr == nil && rErr == nil && sent > 0 && recv == 0 {
				stats.TotalRecords++
				stats.InvalidCount++
				continue
			}
		}
		if lossIdx >= 0 && lossIdx < len(rec) {
			trimmedLoss := strings.TrimSpace(rec[lossIdx])
			hasPct := strings.HasSuffix(trimmedLoss, "%")
			lossStr := strings.TrimSpace(strings.TrimSuffix(trimmedLoss, "%"))
			if lossStr != "" {
				if lossVal, err := strconv.ParseFloat(lossStr, 64); err == nil {
					badLoss := false
					if hasPct {
						badLoss = lossVal >= 50.0
					} else if lossVal <= 1.0 {
						badLoss = lossVal >= 0.5
					} else {
						badLoss = lossVal >= 50.0
					}
					if badLoss {
						stats.TotalRecords++
						stats.InvalidCount++
						continue
					}
				}
			}
		}
		var explicitPort *int
		if portIdx >= 0 && portIdx < len(rec) {
			pStr := strings.TrimSpace(rec[portIdx])
			if pStr != "" {
				p, ok := parseEdgeExplicitPortStr(pStr)
				if !ok {
					stats.TotalRecords++
					stats.InvalidCount++
					continue
				}
				explicitPort = &p
			}
		}
		var colo string
		if coloIdx >= 0 && coloIdx < len(rec) {
			colo = normalizeColoCode(rec[coloIdx])
			if colo == "" {
				colo = extractColoHintFromText(rec[coloIdx])
			}
		}
		add(rawAddr, explicitPort, colo, colo)
	}
	if !foundHdr {
		return errEdgeFeedBadCSVHeader
	}
	return nil
}

func parseEdgeJSONPort(v any) (*int, bool) {
	if v == nil {
		return nil, true
	}
	switch val := v.(type) {
	case float64:
		if val != float64(int(val)) || val < 0 || val > 65535 {
			return nil, false
		}
		p := int(val)
		if p == 0 {
			return nil, true
		}
		return &p, true
	case string:
		trimmed := strings.TrimSpace(val)
		if trimmed == "" || trimmed == "0" {
			return nil, true
		}
		p, ok := parseEdgeExplicitPortStr(trimmed)
		if !ok {
			return nil, false
		}
		return &p, true
	default:
		return nil, false
	}
}

func firstJSONString(obj map[string]any, keys ...string) (string, bool) {
	for _, want := range keys {
		for k, v := range obj {
			if strings.EqualFold(strings.TrimSpace(k), want) {
				if s, ok := v.(string); ok {
					s = strings.TrimSpace(s)
					if s != "" {
						return s, true
					}
				}
			}
		}
	}
	return "", false
}

func firstJSONValue(obj map[string]any, keys ...string) (any, bool) {
	for _, want := range keys {
		for k, v := range obj {
			if strings.EqualFold(strings.TrimSpace(k), want) {
				return v, true
			}
		}
	}
	return nil, false
}

func walkEdgeFeedJSON(v any, depth int, add func(string, *int, string, string), stats *parsedEdgeFeed) {
	if depth > 8 || v == nil {
		return
	}
	switch node := v.(type) {
	case string:
		parseEdgeLineEntry(node, add)
	case []any:
		for _, item := range node {
			walkEdgeFeedJSON(item, depth+1, add, stats)
		}
	case map[string]any:
		hasChildren := false
		for _, child := range node {
			switch child.(type) {
			case []any, map[string]any:
				hasChildren = true
			}
			if hasChildren {
				break
			}
		}
		rawAddr, hasStrongAddr := firstJSONString(node, "addr", "address", "ip", "server")
		if !hasStrongAddr && !hasChildren {
			rawAddr, _ = firstJSONString(node, "host", "domain")
		}
		if rawAddr != "" {
			var explicitPort *int
			if pv, hasPort := firstJSONValue(node, "port"); hasPort {
				p, pok := parseEdgeJSONPort(pv)
				if !pok {
					stats.TotalRecords++
					stats.InvalidCount++
					return
				}
				explicitPort = p
			}
			coloRaw, _ := firstJSONString(node, "colo_hint", "colo", "datacenter", "iata", "airport", "region")
			colo := normalizeColoCode(coloRaw)
			if colo == "" {
				colo = extractColoHintFromText(coloRaw)
			}
			label, _ := firstJSONString(node, "label", "name", "remark", "line", "isp", "carrier", "tag")
			if label == "" && colo != "" {
				label = colo
			}
			add(rawAddr, explicitPort, label, colo)
			return
		}
		keys := make([]string, 0, len(node))
		for k := range node {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			child := node[k]
			switch child.(type) {
			case []any, map[string]any:
				walkEdgeFeedJSON(child, depth+1, add, stats)
			}
		}
	}
}

func parseEdgeFeedJSON(raw []byte, add func(string, *int, string, string), stats *parsedEdgeFeed) error {
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		slog.Warn("parse edge feed json failed", "err", sanitizeReasonError(err))
		return wrapSentinelCause(errEdgeFeedBadJSON, err)
	}
	walkEdgeFeedJSON(doc, 0, add, stats)
	return nil
}
