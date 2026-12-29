package center

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/clientlinestat"
	"github.com/shusfun/weir/packages/clientproto"
)

const (
	clientTelemetryMaxBytes = 256 << 10
	clientTelemetryInterval = 50 * time.Second
	clientTelemetryRateCap  = 4096
)

func clientTelemetryWithinInterval(now, last time.Time) bool {
	if !now.Before(last) {
		return now.Before(last.Add(clientTelemetryInterval))
	}
	return last.Before(now.Add(clientTelemetryInterval))
}

func (s *Server) clientTelemetryRoutes(device, auth *gin.RouterGroup) {
	device.POST("/telemetry", s.ingestClientTelemetry)
	auth.GET("/me/client-quality", s.getClientQuality)
}

func addHistogram(dst, src []int64, n int) []int64 {
	out := make([]int64, n)
	for i := 0; i < n; i++ {
		if i < len(dst) {
			out[i] += dst[i]
		}
		if i < len(src) {
			out[i] += src[i]
		}
	}
	return out
}

func mergeTelemetryLines(lines []clientproto.LineStat, histLen int) []clientproto.LineStat {
	idx := make(map[string]int, len(lines))
	merged := make([]clientproto.LineStat, 0, len(lines))
	for _, ls := range lines {
		if pos, ok := idx[ls.Line]; ok {
			cur := &merged[pos]
			cur.Attempts += ls.Attempts
			cur.Successes += ls.Successes
			cur.Drops += ls.Drops
			cur.LatencyMs = addHistogram(cur.LatencyMs, ls.LatencyMs, histLen)
			continue
		}
		idx[ls.Line] = len(merged)
		merged = append(merged, clientproto.LineStat{
			Line:      ls.Line,
			Attempts:  ls.Attempts,
			Successes: ls.Successes,
			Drops:     ls.Drops,
			LatencyMs: addHistogram(nil, ls.LatencyMs, histLen),
		})
	}
	return merged
}

func (s *Server) ingestClientTelemetry(c *gin.Context) {
	dev, _, _ := clientDeviceFrom(c)
	if dev == nil {
		failure(c, http.StatusUnauthorized, "client_auth_missing")
		return
	}
	now := s.clientNow().UTC()
	if s.client.telemetryLimited(dev.ID, now) {
		failure(c, http.StatusTooManyRequests, "telemetry_rate_limited")
		return
	}

	tel, err := clientproto.DecodeTelemetry(http.MaxBytesReader(c.Writer, c.Request.Body, clientTelemetryMaxBytes), now)
	if err != nil {
		if errors.Is(err, clientproto.ErrForbiddenField) {
			failure(c, http.StatusBadRequest, "telemetry_field_forbidden")
			return
		}
		failure(c, http.StatusBadRequest, "invalid_telemetry")
		return
	}

	if !s.client.telemetryAcquire(dev.ID, now) {
		failure(c, http.StatusTooManyRequests, "telemetry_rate_limited")
		return
	}
	committed := false
	defer func() {
		if !committed {
			s.client.telemetryRelease(dev.ID, now)
		}
	}()

	ctx := c.Request.Context()
	finish := operationStage(ctx, "client.telemetry.ingest", "device_id", dev.ID)
	var opErr error
	defer func() { finish(opErr) }()

	histLen := len(clientproto.LatencyBucketsMs) + 1
	lines := mergeTelemetryLines(tel.Lines, histLen)
	bucket := tel.WindowStart.UTC().Truncate(time.Hour)
	var asn int64
	var org string
	if dev.LastAsn != nil && *dev.LastAsn > 0 {
		asn = *dev.LastAsn
		org = dev.LastOrg
	}

	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		opErr = err
		failInternal(c, http.StatusServiceUnavailable, "client_unavailable", err)
		return
	}
	defer tx.Rollback()

	for _, ls := range lines {
		existing, qerr := tx.ClientLineStat.Query().
			Where(
				clientlinestat.DeviceIDEQ(dev.ID),
				clientlinestat.BucketAtEQ(bucket),
				clientlinestat.LineEQ(ls.Line),
			).
			Only(ctx)
		if ent.IsNotFound(qerr) {
			if err := tx.ClientLineStat.Create().
				SetDeviceID(dev.ID).
				SetUserID(dev.UserID).
				SetBucketAt(bucket).
				SetLine(ls.Line).
				SetAsn(asn).
				SetOrg(org).
				SetAttempts(ls.Attempts).
				SetSuccesses(ls.Successes).
				SetDrops(ls.Drops).
				SetLatencyHist(ls.LatencyMs).
				Exec(ctx); err != nil {
				opErr = err
				failInternal(c, http.StatusServiceUnavailable, "client_unavailable", err)
				return
			}
			continue
		}
		if qerr != nil {
			opErr = qerr
			failInternal(c, http.StatusServiceUnavailable, "client_unavailable", qerr)
			return
		}
		mergedHist := addHistogram(existing.LatencyHist, ls.LatencyMs, histLen)
		if err := tx.ClientLineStat.UpdateOneID(existing.ID).
			SetAsn(asn).
			SetOrg(org).
			AddAttempts(ls.Attempts).
			AddSuccesses(ls.Successes).
			AddDrops(ls.Drops).
			SetLatencyHist(mergedHist).
			Exec(ctx); err != nil {
			opErr = err
			failInternal(c, http.StatusServiceUnavailable, "client_unavailable", err)
			return
		}
	}

	if err := tx.Commit(); err != nil {
		opErr = err
		failInternal(c, http.StatusServiceUnavailable, "client_unavailable", err)
		return
	}
	committed = true
	c.Status(http.StatusNoContent)
}
