package subout

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/shusfun/weir/internal/subrender"
)

// CNDomainsRuleSetTag is the rule-set identifier for the embedded domestic domain suffix list.
const CNDomainsRuleSetTag = subrender.CNDomainsRuleSetTag

// Source: felixonmars/dnsmasq-china-list commit cec9ce1eb38bc8feced1282cf494a82e4e8b1e5f (accelerated-domains.china.conf).
// Refreshed via: python deploy/prepare_protocols.py --cn-domains
//
//go:embed data/cn-domains.txt
var cnDomainsRaw string

var (
	cnDomainsOnce   sync.Once
	cnDomainsList   []string
	cnDomainsSuffix map[string]struct{}
	cnRenderOnce    sync.Map // format -> renderedCNRuleSet
)

type renderedCNRuleSet struct {
	body        []byte
	contentType string
	etag        string
}

func loadCNDomains() {
	cnDomainsOnce.Do(func() {
		cnDomainsSuffix = make(map[string]struct{}, 110000)
		for line := range strings.SplitSeq(cnDomainsRaw, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			line = strings.Trim(strings.ToLower(line), ".")
			if line == "" {
				continue
			}
			cnDomainsList = append(cnDomainsList, line)
			cnDomainsSuffix[line] = struct{}{}
		}
	})
}

// CNDomains returns a cloned slice of the embedded sorted, deduplicated domestic domain suffixes.
func CNDomains() []string {
	loadCNDomains()
	return slices.Clone(cnDomainsList)
}

// CNDomainsCount returns the number of domestic domain suffixes in the embedded rule set.
func CNDomainsCount() int {
	loadCNDomains()
	return len(cnDomainsList)
}

// MatchCNDomain reports whether domain matches any embedded domestic domain suffix.
// It walks DNS labels from full hostname up to TLD in O(labels) time with zero allocations.
func MatchCNDomain(domain string) (string, bool) {
	loadCNDomains()
	d := strings.Trim(strings.ToLower(strings.TrimSpace(domain)), ".")
	if d == "" {
		return "", false
	}
	for {
		if _, ok := cnDomainsSuffix[d]; ok {
			return d, true
		}
		idx := strings.IndexByte(d, '.')
		if idx < 0 || idx+1 >= len(d) {
			return "", false
		}
		d = d[idx+1:]
	}
}

// NormalizeRuleSetFormat maps client format aliases to the canonical remote rule-set output format.
// Clients with distinct payload syntax keep distinct canonical format keys.
func NormalizeRuleSetFormat(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "clash", "mihomo", "clash-meta", "clashmeta", "meta", "stash", "clash-text":
		return "clash"
	case "singbox", "sing-box", "json":
		return "singbox"
	case "surge", "domain-set", "domainset":
		return "surge"
	case "shadowrocket":
		return "shadowrocket"
	case "loon":
		return "loon"
	case "quanx":
		return "quanx"
	case "egern":
		return "egern"
	default:
		return ""
	}
}

// ruleSetHostTarget extracts the host or IP literal from a remote rule-set URL so clients
// without a per-rule-set download proxy option can match the host as DIRECT before the rule set.
func ruleSetHostTarget(rawURL string) (host string, isIP bool, ok bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", false, false
	}
	h := strings.TrimSpace(strings.Trim(u.Hostname(), "[]"))
	if h == "" {
		return "", false, false
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.String(), true, true
	}
	return strings.ToLower(h), false, true
}

// RenderCNDomainsRuleSet renders the embedded domestic domain list in the requested client format.
// Returned body, contentType, and strong ETag are deterministically cached per format.
func RenderCNDomainsRuleSet(format string) (body []byte, contentType string, etag string, err error) {
	norm := NormalizeRuleSetFormat(format)
	if norm == "" {
		return nil, "", "", fmt.Errorf("unsupported rule-set format %q", format)
	}
	if cached, ok := cnRenderOnce.Load(norm); ok {
		r := cached.(renderedCNRuleSet)
		return r.body, r.contentType, r.etag, nil
	}
	loadCNDomains()
	var buf strings.Builder
	var out []byte
	var ct string
	switch norm {
	case "clash":
		// mihomo behavior:domain format:text uses "+." to match both the suffix and all subdomains.
		ct = "text/plain; charset=utf-8"
		buf.Grow(len(cnDomainsRaw) + len(cnDomainsList)*2)
		for _, d := range cnDomainsList {
			buf.WriteString("+.")
			buf.WriteString(d)
			buf.WriteByte('\n')
		}
		out = []byte(buf.String())
	case "singbox":
		ct = "application/json; charset=utf-8"
		doc := map[string]any{
			"version": 2,
			"rules":   []map[string]any{{"domain_suffix": cnDomainsList}},
		}
		out, err = json.Marshal(doc)
		if err != nil {
			return nil, "", "", err
		}
	case "surge", "shadowrocket":
		// Surge / Shadowrocket DOMAIN-SET format: leading dot matches the domain and all subdomains.
		// Surge compiles sets > 1,000 entries into an on-disk database index to minimize NE memory.
		ct = "text/plain; charset=utf-8"
		buf.Grow(len(cnDomainsRaw) + len(cnDomainsList)*2)
		for _, d := range cnDomainsList {
			buf.WriteByte('.')
			buf.WriteString(d)
			buf.WriteByte('\n')
		}
		out = []byte(buf.String())
	case "loon":
		// Loon [Remote Rule] expects standard rule lines (no DOMAIN-SET directive in Remote Rule).
		ct = "text/plain; charset=utf-8"
		buf.Grow(len(cnDomainsRaw) + len(cnDomainsList)*14)
		for _, d := range cnDomainsList {
			buf.WriteString("DOMAIN-SUFFIX,")
			buf.WriteString(d)
			buf.WriteByte('\n')
		}
		out = []byte(buf.String())
	case "quanx":
		// Quantumult X filter_remote format.
		ct = "text/plain; charset=utf-8"
		buf.Grow(len(cnDomainsRaw) + len(cnDomainsList)*22)
		for _, d := range cnDomainsList {
			buf.WriteString("host-suffix, ")
			buf.WriteString(d)
			buf.WriteString(", direct\n")
		}
		out = []byte(buf.String())
	case "egern":
		// Egern native YAML rule_set format.
		ct = "application/yaml; charset=utf-8"
		buf.Grow(len(cnDomainsRaw) + len(cnDomainsList)*4 + 32)
		buf.WriteString("domain_suffix_set:\n")
		for _, d := range cnDomainsList {
			buf.WriteString("  - ")
			buf.WriteString(d)
			buf.WriteByte('\n')
		}
		out = []byte(buf.String())
	}
	sum := sha256.Sum256(out)
	r := renderedCNRuleSet{
		body:        out,
		contentType: ct,
		etag:        `"` + hex.EncodeToString(sum[:16]) + `"`,
	}
	cnRenderOnce.Store(norm, r)
	return r.body, r.contentType, r.etag, nil
}
