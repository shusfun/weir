package center

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/ratehourlyrollup"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	peakDaytimeWindowLabel = "09:00-18:00 CST"
	peakEveningWindowLabel = "19:00-24:00 CST"
)

var peakShanghaiLoc = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("CST", 8*3600)
	}
	return loc
}()

func maxFloatPtr(vals []float64) *float64 {
	if len(vals) == 0 {
		return nil
	}
	best := vals[0]
	for _, v := range vals[1:] {
		if v > best {
			best = v
		}
	}
	return &best
}

func p90Ptr(vals []float64) *float64 {
	if len(vals) == 0 {
		return nil
	}
	v := p90(vals)
	return &v
}

// peakCompare 供晚高峰对比接口与资产画像共用。
func (s *Server) peakCompare(ctx context.Context, gateID, days int) (contracts.PeakCompare, error) {
	if days < 1 || days > 30 {
		return contracts.PeakCompare{}, errors.New("invalid_days")
	}
	since := time.Now().UTC().AddDate(0, 0, -days)
	rows, err := s.Store.Ent.RateHourlyRollup.Query().
		Where(
			ratehourlyrollup.GateIDEQ(gateID),
			ratehourlyrollup.ChainIDEQ(0),
			ratehourlyrollup.BucketAtGTE(since),
		).
		Order(ent.Asc(ratehourlyrollup.FieldNodeID), ent.Asc(ratehourlyrollup.FieldBucketAt)).
		All(ctx)
	if err != nil {
		return contracts.PeakCompare{}, err
	}
	nodes, err := s.Store.Ent.Node.Query().
		Where(node.GateIDEQ(gateID)).
		All(ctx)
	if err != nil {
		return contracts.PeakCompare{}, err
	}
	nodeByID := make(map[int]*ent.Node, len(nodes))
	for _, n := range nodes {
		nodeByID[n.ID] = n
	}

	type bucket struct {
		nodeID  int
		name    string
		dayP90  []float64
		dayMax  []float64
		peakP90 []float64
		peakMax []float64
	}
	byNode := make(map[int]*bucket)
	for _, r := range rows {
		hour := r.BucketAt.In(peakShanghaiLoc).Hour()
		isDay := hour >= 9 && hour <= 17
		isPeak := hour >= 19 && hour <= 23
		if !isDay && !isPeak {
			continue
		}
		b := byNode[r.NodeID]
		if b == nil {
			b = &bucket{nodeID: r.NodeID}
			byNode[r.NodeID] = b
		}
		if r.NodeName != "" {
			b.name = r.NodeName
		}
		if isDay {
			if r.P90Bps != nil {
				b.dayP90 = append(b.dayP90, *r.P90Bps)
			}
			if r.MaxBps != nil {
				b.dayMax = append(b.dayMax, *r.MaxBps)
			}
		} else {
			if r.P90Bps != nil {
				b.peakP90 = append(b.peakP90, *r.P90Bps)
			}
			if r.MaxBps != nil {
				b.peakMax = append(b.peakMax, *r.MaxBps)
			}
		}
	}

	out := contracts.PeakCompare{
		RangeDays:     days,
		DaytimeWindow: peakDaytimeWindowLabel,
		PeakWindow:    peakEveningWindowLabel,
		Nodes:         make([]contracts.PeakNode, 0, len(byNode)),
	}
	for _, b := range byNode {
		name := b.name
		var exitID *int
		if n, ok := nodeByID[b.nodeID]; ok {
			if n.Name != "" {
				name = n.Name
			}
			eid := n.ExitID
			exitID = &eid
		}
		dayP90 := p90Ptr(b.dayP90)
		peakP90 := p90Ptr(b.peakP90)
		var dropPct *float64
		if dayP90 != nil && peakP90 != nil && *dayP90 != 0 {
			d := (*dayP90 - *peakP90) / *dayP90 * 100
			dropPct = &d
		}
		out.Nodes = append(out.Nodes, contracts.PeakNode{
			NodeID:        b.nodeID,
			Name:          name,
			ExitID:        exitID,
			DaytimeP90BPS: dayP90,
			PeakP90BPS:    peakP90,
			DaytimeMaxBPS: maxFloatPtr(b.dayMax),
			PeakMaxBPS:    maxFloatPtr(b.peakMax),
			DropPct:       dropPct,
			SamplesDay:    len(b.dayP90),
			SamplesPeak:   len(b.peakP90),
		})
	}
	sort.Slice(out.Nodes, func(i, j int) bool {
		return out.Nodes[i].NodeID < out.Nodes[j].NodeID
	})
	return out, nil
}

func (s *Server) getPeakCompare(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	days := 7
	if raw := strings.TrimSpace(c.Query("days")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > 30 {
			failure(c, 400, "invalid_days")
			return
		}
		days = v
	}
	res, err := s.peakCompare(c.Request.Context(), g.ID, days)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	c.JSON(200, res)
}
