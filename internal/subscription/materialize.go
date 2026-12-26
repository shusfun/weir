package subscription

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/shusfun/weir/internal/kernelconf/model"
)

const (
	maxTagSlugBytes = 48
	fallbackTagSlug = "node"
	fallbackTagBase = "sub-node"
)

// StableIdentity computes a deterministic SHA-256 identity from the endpoint tuple.
func StableIdentity(_ string, parsed ParsedLink) string {
	parts := []string{
		strings.ToLower(strings.TrimSpace(parsed.Protocol)),
		strings.TrimSpace(parsed.Address),
		strconv.Itoa(parsed.Port),
		strings.TrimSpace(parsed.Username),
		strings.TrimSpace(parsed.Password),
	}
	digest := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(digest[:])
}

// Materialize reconciles parsed links against existing subscription outbounds,
// keeping existing IDs and tags stable by identity first and then by sort order.
func Materialize(subscriptionID int64, links []ParsedLink, existing []model.Outbound, tagPrefix string) ([]model.MaterializedSubscriptionOutbound, []string) {
	reservedTags := make(map[string]bool, len(existing)+len(links))
	byIdentity := make(map[string]model.Outbound)
	prior := make([]model.Outbound, 0)

	for _, item := range existing {
		if strings.TrimSpace(item.Tag) != "" {
			reservedTags[item.Tag] = true
		}
		if item.SubscriptionID != subscriptionID || item.Source != model.OutboundSourceSubscription {
			continue
		}
		prior = append(prior, item)
		if strings.TrimSpace(item.SubscriptionIdentity) != "" {
			byIdentity[item.SubscriptionIdentity] = item
		}
	}

	sort.Slice(prior, func(i, j int) bool {
		if prior[i].Sort != prior[j].Sort {
			return prior[i].Sort < prior[j].Sort
		}
		return prior[i].ID < prior[j].ID
	})

	result := make([]model.MaterializedSubscriptionOutbound, 0, len(links))
	identities := make([]string, 0, len(links))

	for idx, link := range links {
		id := strings.TrimSpace(link.Identity)
		if id == "" {
			id = StableIdentity(link.RawLink, link)
		}
		identities = append(identities, id)

		var existingID int64
		var tag string
		if match, ok := byIdentity[id]; ok {
			existingID = match.ID
			tag = match.Tag
		} else if idx < len(prior) {
			existingID = prior[idx].ID
			tag = prior[idx].Tag
		}
		if strings.TrimSpace(tag) == "" {
			tag = allocateUniqueTag(tagPrefix+formatTagSlug(link.Remark), reservedTags)
		}
		reservedTags[tag] = true

		remark := strings.TrimSpace(link.Remark)
		if remark == "" {
			remark = strings.TrimSpace(link.Address)
		}
		result = append(result, model.MaterializedSubscriptionOutbound{
			ID:                   existingID,
			Tag:                  tag,
			Remark:               remark,
			Protocol:             link.Protocol,
			Address:              link.Address,
			Port:                 link.Port,
			Username:             link.Username,
			Password:             link.Password,
			SubscriptionIdentity: id,
			RawLink:              link.RawLink,
			SettingsJSON:         link.SettingsJSON,
			Position:             idx,
		})
	}
	return result, identities
}

func formatTagSlug(input string) string {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return fallbackTagSlug
	}
	var out strings.Builder
	pendingDash := false
	for _, r := range strings.ToLower(trimmed) {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if isAlnum || r > 0x7f {
			out.WriteRune(r)
			pendingDash = false
		} else if !pendingDash {
			out.WriteByte('-')
			pendingDash = true
		}
		if out.Len() >= maxTagSlugBytes {
			break
		}
	}
	slug := strings.Trim(out.String(), "-")
	if slug == "" {
		return fallbackTagSlug
	}
	return slug
}

func allocateUniqueTag(candidate string, reserved map[string]bool) string {
	base := strings.TrimSpace(candidate)
	if base == "" {
		base = fallbackTagBase
	}
	if !reserved[base] {
		return base
	}
	for suffix := 2; ; suffix++ {
		next := fmt.Sprintf("%s-%d", base, suffix)
		if !reserved[next] {
			return next
		}
	}
}
