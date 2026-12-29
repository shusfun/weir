package center

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent/clientdevice"
	"github.com/shusfun/weir/internal/store/ent/clientlinestat"
	"github.com/shusfun/weir/packages/clientproto"
)

const clientQualityMinSamples int64 = 20

type clientQualityRow struct {
	ASN          *int64   `json:"asn"`
	Org          *string  `json:"org"`
	Line         string   `json:"line"`
	Devices      int      `json:"devices"`
	Attempts     int64    `json:"attempts"`
	Successes    int64    `json:"successes"`
	Drops        int64    `json:"drops"`
	SuccessRate  *float64 `json:"success_rate"`
	P50Ms        *int     `json:"p50_ms"`
	P50Over      bool     `json:"p50_over,omitempty"`
	P90Ms        *int     `json:"p90_ms"`
	P90Over      bool     `json:"p90_over,omitempty"`
	Insufficient bool     `json:"insufficient"`
}

type clientQualityView struct {
	Hours      int                `json:"hours"`
	MinSamples int64              `json:"min_samples"`
	Rows       []clientQualityRow `json:"rows"`
}

func parseQualityHours(raw string) (int, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 24, true
	}
	h, err := strconv.Atoi(raw)
	if err != nil {
		return 0, false
	}
	switch h {
	case 1, 6, 24, 168:
		return h, true
	default:
		return 0, false
	}
}

func histogramPercentile(hist []int64, num, den int64) (*int, bool) {
	var total int64
	for _, v := range hist {
		total += v
	}
	if total <= 0 {
		return nil, false
	}
	target := total * num
	var cum int64
	buckets := clientproto.LatencyBucketsMs
	lastIdx := len(buckets) - 1
	for i := 0; i < len(hist); i++ {
		cum += hist[i]
		if cum*den >= target {
			if i < len(buckets) {
				v := buckets[i]
				return &v, false
			}
			v := buckets[lastIdx]
			return &v, true
		}
	}
	return nil, false
}

func (s *Server) getClientQuality(c *gin.Context) {
	hours, ok := parseQualityHours(c.Query("hours"))
	if !ok {
		failure(c, http.StatusBadRequest, "invalid_hours")
		return
	}

	v := viewerOf(c)
	filterByUser := false
	filterUID := 0
	if !v.admin {
		filterByUser = true
		filterUID = v.uid
	} else if raw := strings.TrimSpace(c.Query("user")); raw != "" {
		uid, err := strconv.Atoi(raw)
		if err != nil || uid <= 0 {
			failure(c, http.StatusBadRequest, "invalid_request")
			return
		}
		filterByUser = true
		filterUID = uid
	}

	ctx := c.Request.Context()
	devQuery := s.Store.Ent.ClientDevice.Query().Where(clientdevice.RevokedAtIsNil())
	if filterByUser {
		devQuery.Where(clientdevice.UserIDEQ(filterUID))
	}
	activeDeviceIDs, err := devQuery.IDs(ctx)
	if err != nil {
		failInternal(c, http.StatusServiceUnavailable, "client_unavailable", err)
		return
	}
	if len(activeDeviceIDs) == 0 {
		c.JSON(http.StatusOK, clientQualityView{
			Hours:      hours,
			MinSamples: clientQualityMinSamples,
			Rows:       []clientQualityRow{},
		})
		return
	}

	since := s.clientNow().UTC().Add(-time.Duration(hours) * time.Hour).Truncate(time.Hour)
	statQuery := s.Store.Ent.ClientLineStat.Query().Where(
		clientlinestat.DeviceIDIn(activeDeviceIDs...),
		clientlinestat.BucketAtGTE(since),
	)
	if filterByUser {
		statQuery.Where(clientlinestat.UserIDEQ(filterUID))
	}
	stats, err := statQuery.All(ctx)
	if err != nil {
		failInternal(c, http.StatusServiceUnavailable, "client_unavailable", err)
		return
	}

	type groupKey struct {
		asn  int64
		line string
	}
	type groupAgg struct {
		asn       int64
		org       string
		line      string
		devices   map[int]struct{}
		attempts  int64
		successes int64
		drops     int64
		hist      []int64
	}
	histLen := len(clientproto.LatencyBucketsMs) + 1
	groups := make(map[groupKey]*groupAgg)
	for _, st := range stats {
		key := groupKey{asn: st.Asn, line: st.Line}
		g := groups[key]
		if g == nil {
			g = &groupAgg{
				asn:     st.Asn,
				org:     st.Org,
				line:    st.Line,
				devices: make(map[int]struct{}),
				hist:    make([]int64, histLen),
			}
			groups[key] = g
		} else if g.org == "" && st.Org != "" {
			g.org = st.Org
		}
		g.devices[st.DeviceID] = struct{}{}
		g.attempts += st.Attempts
		g.successes += st.Successes
		g.drops += st.Drops
		g.hist = addHistogram(g.hist, st.LatencyHist, histLen)
	}

	rows := make([]clientQualityRow, 0, len(groups))
	for _, g := range groups {
		row := clientQualityRow{
			Line:      g.line,
			Devices:   len(g.devices),
			Attempts:  g.attempts,
			Successes: g.successes,
			Drops:     g.drops,
		}
		if g.asn > 0 {
			asn := g.asn
			org := g.org
			row.ASN = &asn
			row.Org = &org
		}
		if g.attempts < clientQualityMinSamples {
			row.Insufficient = true
		} else {
			sr := float64(g.successes) / float64(g.attempts)
			row.SuccessRate = &sr
			row.P50Ms, row.P50Over = histogramPercentile(g.hist, 1, 2)
			row.P90Ms, row.P90Over = histogramPercentile(g.hist, 9, 10)
		}
		rows = append(rows, row)
	}

	sort.Slice(rows, func(i, j int) bool {
		ai, aj := rows[i].ASN, rows[j].ASN
		switch {
		case ai == nil && aj != nil:
			return false
		case ai != nil && aj == nil:
			return true
		case ai != nil && aj != nil && *ai != *aj:
			return *ai < *aj
		default:
			return rows[i].Line < rows[j].Line
		}
	})

	c.JSON(http.StatusOK, clientQualityView{
		Hours:      hours,
		MinSamples: clientQualityMinSamples,
		Rows:       rows,
	})
}
