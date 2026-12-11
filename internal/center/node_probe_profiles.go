package center

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/subnode"
	"github.com/shusfun/weir/internal/store/ent/subprofile"
	"github.com/shusfun/weir/internal/store/ent/subsource"
)

// probeProfileSnapshot holds the persisted inputs behind an unbound source exit.
type probeProfileSnapshot struct {
	profiles map[int]*ent.SubProfile
	sources  map[int]*ent.SubSource
	manual   map[int]*ent.SubNode
	settings SubscriptionSettings
	err      error
	now      time.Time
}

func (s *Server) readProbeProfiles(ctx context.Context, profileIDs, sourceIDs []int) (*probeProfileSnapshot, error) {
	db := s.Store.Ent
	d := &probeProfileSnapshot{profiles: map[int]*ent.SubProfile{}, now: time.Now()}
	var nodeIDs []int
	all := false
	seen := map[int]bool{}
	for depth := 0; depth <= 3 && len(profileIDs) != 0; depth++ {
		rows, err := nodeViewRows(markNodeViewIDs(seen, profileIDs), func(ids []int) ([]*ent.SubProfile, error) {
			return db.SubProfile.Query().Where(subprofile.IDIn(ids...)).All(ctx)
		})
		if err != nil {
			return nil, err
		}
		profileIDs = nil
		for _, p := range rows {
			d.profiles[p.ID] = p
			all = all || p.AllSources
			ss, ns := groupMemberIDs(p)
			sourceIDs, nodeIDs = append(sourceIDs, ss...), append(nodeIDs, ns...)
			for _, member := range p.Members {
				if member.Kind == "profile" && depth < 3 {
					profileIDs = append(profileIDs, member.ID)
				}
			}
		}
	}
	var err error
	if all {
		var sources []*ent.SubSource
		var manual []*ent.SubNode
		// Direct exits also need to observe changes to disabled source rows.
		sources, err = db.SubSource.Query().All(ctx)
		if err == nil {
			manual, err = db.SubNode.Query().Where(subnode.EnabledEQ(true)).All(ctx)
		}
		d.sources = indexNodeViewRows(sources, func(row *ent.SubSource) int { return row.ID })
		d.manual = indexNodeViewRows(manual, func(row *ent.SubNode) int { return row.ID })
	} else {
		d.sources, err = nodeViewMap(sourceIDs, func(ids []int) ([]*ent.SubSource, error) {
			return db.SubSource.Query().Where(subsource.IDIn(ids...)).All(ctx)
		}, func(row *ent.SubSource) int { return row.ID })
		if err == nil {
			d.manual, err = nodeViewMap(nodeIDs, func(ids []int) ([]*ent.SubNode, error) {
				return db.SubNode.Query().Where(subnode.IDIn(ids...)).All(ctx)
			}, func(row *ent.SubNode) int { return row.ID })
		}
	}
	if err != nil {
		return nil, err
	}
	if len(d.profiles) != 0 {
		d.settings, d.err = s.subscriptionSettings(context.WithValue(ctx, previewKey{}, true))
	}
	return d, nil
}

func (d *probeProfileSnapshot) sourceConfig(ctx context.Context, sp sourceSpec) (string, error) {
	var config any
	if sp.ProfileID > 0 {
		if d.err != nil {
			return "", d.err
		}
		p := d.profiles[sp.ProfileID]
		if p == nil {
			return "", errors.New("订阅组不存在")
		}
		remaining := maxSubscriptionMembers
		var err error
		config, err = d.profileConfig(ctx, p, map[int]bool{}, 0, &remaining)
		if err != nil {
			return "", err
		}
	} else if src := d.sources[sp.SourceID]; src != nil {
		config = probeSourceConfig(src)
	}
	data, err := json.Marshal(config)
	if err != nil {
		return "", err
	}
	return digest(string(data)), nil
}

func probeSourceConfig(src *ent.SubSource) []any {
	return []any{toSource(src), src.Enabled, src.Position, src.ExcludeTraffic}
}

func (d *probeProfileSnapshot) profileConfig(ctx context.Context, p *ent.SubProfile, path map[int]bool, depth int, remaining *int) ([]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if depth > 3 || path[p.ID] {
		return nil, errors.New("profile_graph_invalid")
	}
	path[p.ID] = true
	defer delete(path, p.ID)
	ps, err := decodeProfileSettings(p.Settings)
	if err != nil {
		return nil, err
	}
	sourceIDs, nodeIDs := groupMemberIDs(p)
	if p.AllSources {
		sourceIDs, nodeIDs = nil, nil
		for id := range d.sources {
			sourceIDs = append(sourceIDs, id)
		}
		for id := range d.manual {
			nodeIDs = append(nodeIDs, id)
		}
	}
	var sources []*ent.SubSource
	for _, id := range dedupeSortedInts(sourceIDs) {
		if src := d.sources[id]; src != nil && src.Enabled {
			sources = append(sources, src)
		}
	}
	var manual []*ent.SubNode
	for _, id := range dedupeSortedInts(nodeIDs) {
		if n := d.manual[id]; n != nil && n.Enabled {
			manual = append(manual, n)
		}
	}
	*remaining -= len(sources) + len(manual)
	if *remaining < 0 {
		return nil, errors.New("profile_expansion_exceeded")
	}
	slices.SortFunc(sources, func(a, b *ent.SubSource) int {
		return cmp.Or(cmp.Compare(a.Position, b.Position), cmp.Compare(a.ID, b.ID))
	})
	slices.SortFunc(manual, func(a, b *ent.SubNode) int {
		return cmp.Or(cmp.Compare(a.Position, b.Position), cmp.Compare(a.ID, b.ID))
	})
	sourceConfig := make([][]any, 0, len(sources))
	for _, src := range sources {
		sourceConfig = append(sourceConfig, probeSourceConfig(src))
	}
	var nested [][]any
	for _, member := range p.Members {
		switch member.Kind {
		case "source":
			if src := d.sources[member.ID]; src == nil || !src.Enabled {
				return nil, errors.New("unknown_source")
			}
		case "node":
			if n := d.manual[member.ID]; n == nil || !n.Enabled {
				return nil, errors.New("unknown_node")
			}
		case "profile":
			if depth == 3 {
				return nil, errors.New("profile_graph_invalid")
			}
			child := d.profiles[member.ID]
			if child == nil || !child.Enabled || child.ExpiresAt != nil && !d.now.Before(*child.ExpiresAt) {
				return nil, errors.New("profile_member_inactive")
			}
			*remaining -= 1
			if *remaining < 0 {
				return nil, errors.New("profile_expansion_exceeded")
			}
			config, err := d.profileConfig(ctx, child, path, depth+1, remaining)
			if err != nil {
				return nil, err
			}
			nested = append(nested, config)
		default:
			return nil, errors.New("invalid_profile_members")
		}
	}
	options, settings := groupNodeOptions(p, ps, d.settings, "clash-meta/2.5.0")
	return []any{p.ID, p.Enabled, p.ExpiresAt, p.AllSources, p.SourceIds, p.NodeIds, p.Members,
		p.Settings, options, settings.TrafficNodes, sourceConfig, manual, nested}, nil
}
