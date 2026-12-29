package center

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/subnode"
	"github.com/shusfun/weir/internal/store/ent/subsource"
)

// probeSourceSnapshot holds the persisted inputs behind an unbound source exit:
// the subscription source (admin) or the single airport node (user ref).
type probeSourceSnapshot struct {
	sources map[int]*ent.SubSource
	catalog map[int]*ent.Resource
	manual  map[int]*ent.SubNode
}

// probeSourceRefs splits source exit specs into the rows their fingerprints read.
func probeSourceRefs(specs []sourceSpec) (sourceIDs, catalogIDs, manualIDs []int) {
	for _, sp := range specs {
		if sp.SourceID > 0 {
			sourceIDs = append(sourceIDs, sp.SourceID)
		}
		kind, rawID, _ := strings.Cut(sp.Ref, ":")
		id, err := strconv.Atoi(rawID)
		if err != nil || id <= 0 {
			continue
		}
		switch kind {
		case "source":
			catalogIDs = append(catalogIDs, id)
		case "manual":
			manualIDs = append(manualIDs, id)
		}
	}
	return sourceIDs, catalogIDs, manualIDs
}

func (s *Server) readProbeSources(ctx context.Context, specs []sourceSpec) (*probeSourceSnapshot, error) {
	db := s.Store.Ent
	sourceIDs, catalogIDs, manualIDs := probeSourceRefs(specs)
	d := &probeSourceSnapshot{}
	var err error
	d.catalog, err = nodeViewMap(catalogIDs, func(ids []int) ([]*ent.Resource, error) {
		return db.Resource.Query().Where(resource.IDIn(ids...), resource.KindEQ(catalogSourceKind)).All(ctx)
	}, func(row *ent.Resource) int { return row.ID })
	if err != nil {
		return nil, err
	}
	// 机场节点的可用性还取决于它所属的订阅源是否启用。
	for _, row := range d.catalog {
		sourceIDs = append(sourceIDs, row.OwnerID)
	}
	d.sources, err = nodeViewMap(sourceIDs, func(ids []int) ([]*ent.SubSource, error) {
		return db.SubSource.Query().Where(subsource.IDIn(ids...)).All(ctx)
	}, func(row *ent.SubSource) int { return row.ID })
	if err != nil {
		return nil, err
	}
	d.manual, err = nodeViewMap(manualIDs, func(ids []int) ([]*ent.SubNode, error) {
		return db.SubNode.Query().Where(subnode.IDIn(ids...)).All(ctx)
	}, func(row *ent.SubNode) int { return row.ID })
	if err != nil {
		return nil, err
	}
	return d, nil
}

func (d *probeSourceSnapshot) sourceConfig(sp sourceSpec) (string, error) {
	if sp.legacyProfile {
		return "", errors.New(legacyProfileSourceError)
	}
	var config any
	if sp.Ref != "" {
		kind, rawID, _ := strings.Cut(sp.Ref, ":")
		id, _ := strconv.Atoi(rawID)
		switch kind {
		case "source":
			if row := d.catalog[id]; row != nil {
				record, err := catalogRecord(row)
				if err != nil {
					return "", err
				}
				var owner []any
				if src := d.sources[row.OwnerID]; src != nil {
					owner = probeSourceConfig(src)
				}
				// 密文每次同步都重新加密、观测时间每次刷新都变，只取连接身份与可用性作指纹。
				config = []any{sp.Ref, record.Identity, record.Protocol, record.Selected, record.Available, owner}
			}
		case "manual":
			if n := d.manual[id]; n != nil {
				config = []any{sp.Ref, n.URL, n.Enabled}
			}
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
