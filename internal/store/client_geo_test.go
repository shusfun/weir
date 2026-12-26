package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/clientgeominute"
)

func TestClientGeoMinuteUpsert(t *testing.T) {
	st := openSQLiteForTest(t)
	ctx := context.Background()
	bucket := time.Date(2026, 12, 22, 1, 2, 0, 0, time.UTC)
	lat, lon := 31.23, 121.47
	longKey := strings.Repeat("k", 200)

	// 两次上报同一分钟键：clients_max 取 MAX(5, 3)=5 绝不 SUM(8)；up/down/errors/low_goodput 累加；last_seen_at 取较新。
	first := ClientGeoMinuteRow{
		GateID:      1,
		NodeID:      10,
		Source:      "sing-box",
		Via:         "direct",
		StatsKey:    "", // 空串唯一键必须去重，不能出现 NULL != NULL
		LinkTag:     "",
		GeoKey:      "CN:shanghai:shanghai:ct:AS4134",
		Country:     "CN",
		Subdivision: "shanghai",
		City:        "shanghai",
		CityName:    "上海",
		Lat:         &lat,
		Lon:         &lon,
		ASN:         4134,
		Org:         "Chinanet",
		Province:    "shanghai",
		Carrier:     "ct",
		Colo:        "",
		BucketAt:    bucket,
		ClientsMax:  5,
		BytesKnown:  true,
		Up:          100,
		Down:        200,
		Errors:      1,
		LowGoodput:  0,
		LastSeenAt:  bucket.Add(30 * time.Second),
	}
	second := first
	second.ClientsMax = 3
	second.Up = 50
	second.Down = 75
	second.Errors = 2
	second.LowGoodput = 1
	second.LastSeenAt = bucket.Add(10 * time.Second) // 较旧，不应回退

	third := first
	third.StatsKey = longKey
	third.Source = "xray"
	third.BytesKnown = false
	third.Up = 0
	third.Down = 0

	if err := st.UpsertClientGeoMinutes(ctx, []ClientGeoMinuteRow{first, second, third}); err != nil {
		t.Fatalf("UpsertClientGeoMinutes: %v", err)
	}
	rows, err := st.Ent.ClientGeoMinute.Query().Order(clientgeominute.ByStatsKey()).All(ctx)
	if err != nil {
		t.Fatalf("query client_geo_minutes: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("want 2 deduplicated rows, got %d", len(rows))
	}
	r := rows[0]
	if r.ClientsMax != 5 || r.Up != 150 || r.Down != 275 || r.Errors != 3 || r.LowGoodput != 1 {
		t.Fatalf("unexpected merged row: clients=%d up=%d down=%d errs=%d lg=%d", r.ClientsMax, r.Up, r.Down, r.Errors, r.LowGoodput)
	}
	if !r.LastSeenAt.UTC().Equal(bucket.Add(30 * time.Second)) {
		t.Fatalf("last_seen_at regressed: got %s", r.LastSeenAt.UTC())
	}
	if rows[1].StatsKey != longKey {
		t.Fatalf("stats_key length 200 truncated: got len=%d", len(rows[1].StatsKey))
	}
	// 空批次零写入。
	if err := st.UpsertClientGeoMinutes(ctx, nil); err != nil {
		t.Fatalf("empty upsert failed: %v", err)
	}
}
