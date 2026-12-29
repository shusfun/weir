package publiclayers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/shusfun/weir/packages/publicnet"
)

const (
	DefaultAtlasProbesURL     = "https://atlas.ripe.net/api/v2/probes/?status=1&fields=id,country_code,asn_v4,asn_v6,geometry,is_anchor&page_size=500"
	DefaultAtlasAnchorsURL    = "https://atlas.ripe.net/api/v2/anchors/?fields=id,country,as_v4,geometry&page_size=500"
	DefaultTorDetailsURL      = "https://onionoo.torproject.org/details?running=true&fields=country,as,as_name,observed_bandwidth"
	DefaultOONIBaseURL        = "https://api.ooni.io/api/v1/aggregation"
	DefaultRadarOutagesURL    = "https://api.cloudflare.com/client/v4/radar/annotations/outages?limit=50&dateRange=7d&format=json"
	DefaultRadarAnomaliesURL  = "https://api.cloudflare.com/client/v4/radar/traffic_anomalies?limit=50&dateRange=7d&format=json"
	atlasMaxPoints            = 6000
	torMaxCountries           = 250
	torMaxASNs                = 300
	ooniLookbackDays          = 14
	radarMaxItems             = 100
	defaultAtlasWireLimit     = 4 << 20
	defaultAtlasDecodedLimit  = 8 << 20
	defaultTorWireLimit       = 16 << 20
	defaultTorDecodedLimit    = 64 << 20
	defaultOONIWireLimit      = 4 << 20
	defaultOONIDecodedLimit   = 8 << 20
	defaultRadarWireLimit     = 2 << 20
	defaultRadarDecodedLimit  = 4 << 20
	defaultMaxRedirectsResult = 5
)

// Endpoints holds upstream URLs. Zero values fall back to the official public APIs.
type Endpoints struct {
	AtlasProbes    string
	AtlasAnchors   string
	TorDetails     string
	OONIBase       string
	RadarOutages   string
	RadarAnomalies string
}

func (e Endpoints) resolved() Endpoints {
	if e.AtlasProbes == "" {
		e.AtlasProbes = DefaultAtlasProbesURL
	}
	if e.AtlasAnchors == "" {
		e.AtlasAnchors = DefaultAtlasAnchorsURL
	}
	if e.TorDetails == "" {
		e.TorDetails = DefaultTorDetailsURL
	}
	if e.OONIBase == "" {
		e.OONIBase = DefaultOONIBaseURL
	}
	if e.RadarOutages == "" {
		e.RadarOutages = DefaultRadarOutagesURL
	}
	if e.RadarAnomalies == "" {
		e.RadarAnomalies = DefaultRadarAnomaliesURL
	}
	return e
}

// FetchRequest specifies one layer refresh execution.
type FetchRequest struct {
	Layer           string
	Now             time.Time
	GateMode        bool
	IfNoneMatch     string
	IfModifiedSince string
	RadarToken      string
	// GateFetch is used only in explicit VPS proxy mode (TaskSubscriptionFetch).
	// When GateMode is true, GateFetch must be non-nil and Radar is rejected.
	GateFetch func(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error)
}

// FetchResult holds the normalized snapshot and upstream cache validators.
type FetchResult struct {
	NotModified   bool
	Snapshot      Snapshot
	JSON          []byte
	ContentSHA256 string
	UpstreamETag  string
	LastModified  string
}

// Fetcher executes outbound public layer requests using publicnet.Client and publicnet.ReadBody.
type Fetcher struct {
	// HTTP overrides the transport only in tests (httptest servers).
	// Production callers leave HTTP nil so publicnet.Client enforces SSRF protection.
	HTTP      *http.Client
	Endpoints Endpoints
}

// Fetch retrieves, validates, normalizes, and serializes a single public data layer.
func (f Fetcher) Fetch(ctx context.Context, req FetchRequest) (FetchResult, error) {
	spec, ok := Lookup(req.Layer)
	if !ok {
		return FetchResult{}, ErrUnknownLayer
	}
	if spec.Builtin {
		return FetchResult{}, ErrBuiltinLayer
	}
	if req.GateMode && !spec.AllowGateFetch {
		return FetchResult{}, ErrRadarGateUnsupported
	}
	if req.Layer == LayerRadar && strings.TrimSpace(req.RadarToken) == "" {
		return FetchResult{}, ErrRadarTokenMissing
	}
	now := req.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	eps := f.Endpoints.resolved()

	var (
		data         any
		partial      bool
		truncated    bool
		dropped      int
		upstreamETag string
		lastModified string
		err          error
	)

	switch req.Layer {
	case LayerAtlas:
		budgetCtx, cancel := context.WithTimeout(ctx, DefaultAtlasBudget)
		defer cancel()
		data, truncated, dropped, err = f.fetchAtlas(budgetCtx, eps, req)
	case LayerTor:
		budgetCtx, cancel := context.WithTimeout(ctx, DefaultTorBudget)
		defer cancel()
		var notMod bool
		data, dropped, upstreamETag, lastModified, notMod, err = f.fetchTor(budgetCtx, eps, req)
		if notMod {
			return FetchResult{NotModified: true, UpstreamETag: upstreamETag, LastModified: lastModified}, nil
		}
	case LayerOONI:
		budgetCtx, cancel := context.WithTimeout(ctx, DefaultOONIBudget)
		defer cancel()
		data, partial, dropped, err = f.fetchOONI(budgetCtx, eps, req, now)
	case LayerRadar:
		budgetCtx, cancel := context.WithTimeout(ctx, DefaultRadarBudget)
		defer cancel()
		data, partial, dropped, err = f.fetchRadar(budgetCtx, eps, req)
	default:
		return FetchResult{}, ErrUnknownLayer
	}
	if err != nil {
		return FetchResult{}, err
	}

	snap := Snapshot{
		Layer:       spec.ID,
		Schema:      SchemaVersion,
		GeneratedAt: now,
		Attribution: spec.Attribution,
		License:     spec.License,
		LicenseURL:  spec.LicenseURL,
		Partial:     partial,
		Truncated:   truncated,
		Dropped:     dropped,
		Data:        data,
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return FetchResult{}, fmt.Errorf("marshal snapshot: %w", err)
	}
	if len(raw) > MaxSnapshotBytes {
		return FetchResult{}, ErrSnapshotTooLarge
	}
	contentSnap := snap
	contentSnap.GeneratedAt = time.Time{}
	contentBytes, err := json.Marshal(contentSnap)
	if err != nil {
		return FetchResult{}, fmt.Errorf("marshal snapshot digest: %w", err)
	}
	contentSHA, _ := ContentETag(contentBytes)
	return FetchResult{
		Snapshot:      snap,
		JSON:          raw,
		ContentSHA256: contentSHA,
		UpstreamETag:  upstreamETag,
		LastModified:  lastModified,
	}, nil
}

type rawHTTPResp struct {
	body         []byte
	notModified  bool
	etag         string
	lastModified string
}

func (f Fetcher) doGet(ctx context.Context, rawURL string, req FetchRequest, wireLimit, decodedLimit int64, bearer string) (rawHTTPResp, error) {
	if req.GateMode {
		if req.GateFetch == nil {
			return rawHTTPResp{}, errors.New("public_layer_gate_fetch_missing")
		}
		if bearer != "" {
			return rawHTTPResp{}, ErrRadarGateUnsupported
		}
		limit := decodedLimit
		if limit > MaxGateFetchBytes {
			limit = MaxGateFetchBytes
		}
		if limit < 1 {
			return rawHTTPResp{}, ErrInvalidResponse
		}
		body, err := req.GateFetch(ctx, rawURL, limit)
		if err != nil {
			return rawHTTPResp{}, err
		}
		if int64(len(body)) > limit {
			return rawHTTPResp{}, ErrInvalidResponse
		}
		return rawHTTPResp{body: body}, nil
	}

	client := f.HTTP
	if client == nil {
		client = publicnet.Client(30 * time.Second)
	}
	// Production transport must pass strict SSRF checks before sending.
	if f.HTTP == nil {
		if _, err := publicnet.URL(rawURL); err != nil {
			return rawHTTPResp{}, fmt.Errorf("public_url_rejected: %w", err)
		}
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return rawHTTPResp{}, err
	}
	httpReq.Header.Set("User-Agent", UserAgent)
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("Accept-Encoding", "gzip")
	if req.IfNoneMatch != "" {
		httpReq.Header.Set("If-None-Match", req.IfNoneMatch)
	}
	if req.IfModifiedSince != "" {
		httpReq.Header.Set("If-Modified-Since", req.IfModifiedSince)
	}
	if bearer != "" {
		if strings.ContainsAny(bearer, "\r\n") {
			return rawHTTPResp{}, ErrRadarTokenMissing
		}
		httpReq.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return rawHTTPResp{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		return rawHTTPResp{
			notModified:  true,
			etag:         strings.TrimSpace(resp.Header.Get("ETag")),
			lastModified: strings.TrimSpace(resp.Header.Get("Last-Modified")),
		}, nil
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return rawHTTPResp{}, fmt.Errorf("%w: HTTP %d", ErrUnauthorized, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return rawHTTPResp{}, fmt.Errorf("%w: HTTP %d", ErrUpstreamStatus, resp.StatusCode)
	}
	body, err := publicnet.ReadBody(resp, wireLimit, decodedLimit)
	if err != nil {
		return rawHTTPResp{}, err
	}
	return rawHTTPResp{
		body:         body,
		etag:         strings.TrimSpace(resp.Header.Get("ETag")),
		lastModified: strings.TrimSpace(resp.Header.Get("Last-Modified")),
	}, nil
}

// validateNextURL enforces that pagination links stay on the same scheme+host
// as the initial endpoint and never downgrade security or traverse to another host.
func validateNextURL(baseRaw, nextRaw string) (string, error) {
	base, err := url.Parse(baseRaw)
	if err != nil || base.Host == "" {
		return "", ErrInvalidResponse
	}
	next, err := url.Parse(strings.TrimSpace(nextRaw))
	if err != nil || next.User != nil || next.Fragment != "" {
		return "", ErrInvalidResponse
	}
	resolved := base.ResolveReference(next)
	if resolved.Host == "" || resolved.User != nil || resolved.Fragment != "" {
		return "", ErrInvalidResponse
	}
	if !strings.EqualFold(base.Scheme, resolved.Scheme) || !strings.EqualFold(base.Host, resolved.Host) {
		return "", ErrInvalidResponse
	}
	return resolved.String(), nil
}

// --- RIPE Atlas ---

type atlasPage struct {
	Next    string          `json:"next"`
	Results json.RawMessage `json:"results"`
}

type atlasProbeRow struct {
	ID          *int           `json:"id"`
	CountryCode string         `json:"country_code"`
	IsAnchor    bool           `json:"is_anchor"`
	Geometry    *atlasGeometry `json:"geometry"`
}

type atlasAnchorRow struct {
	ID       *int           `json:"id"`
	Country  string         `json:"country"`
	Geometry *atlasGeometry `json:"geometry"`
}

type atlasGeometry struct {
	Type        string    `json:"type"`
	Coordinates []float64 `json:"coordinates"`
}

type atlasGridKey struct {
	latIdx int
	lonIdx int
}

type atlasGridVal struct {
	count   int
	anchors int
}

type atlasCountryVal struct {
	probes  int
	anchors int
}

func (f Fetcher) fetchAtlas(ctx context.Context, eps Endpoints, req FetchRequest) (AtlasData, bool, int, error) {
	probesMaxPages := DirectAtlasProbesMaxPages
	anchorsMaxPages := DirectAtlasAnchorsMaxPages
	if req.GateMode {
		probesMaxPages = GateAtlasProbesMaxPages
		anchorsMaxPages = GateAtlasAnchorsMaxPages
	}
	// Strip conditional headers on paginated requests.
	pageReq := req
	pageReq.IfNoneMatch = ""
	pageReq.IfModifiedSince = ""

	gridStep := 1.0
	grid := make(map[atlasGridKey]*atlasGridVal)
	countries := make(map[string]*atlasCountryVal)
	seenProbes := make(map[int]struct{})
	seenAnchors := make(map[int]struct{})
	var probesTotal, anchorsTotal, dropped, pagesFetched int
	var truncated bool

	addPoint := func(lat, lon float64, isAnchor bool) {
		latIdx := int(math.Floor(lat / gridStep))
		lonIdx := int(math.Floor(lon / gridStep))
		k := atlasGridKey{latIdx: latIdx, lonIdx: lonIdx}
		v := grid[k]
		if v == nil {
			v = &atlasGridVal{}
			grid[k] = v
		}
		v.count++
		if isAnchor {
			v.anchors++
		}
	}
	addCountry := func(cc string, isAnchor bool) {
		if cc == "" {
			return
		}
		v := countries[cc]
		if v == nil {
			v = &atlasCountryVal{}
			countries[cc] = v
		}
		if isAnchor {
			v.anchors++
		} else {
			v.probes++
		}
	}

	// Probes pagination
	nextURL := eps.AtlasProbes
	seenURLs := make(map[string]struct{})
	for page := 0; nextURL != ""; page++ {
		if page >= probesMaxPages {
			truncated = true
			break
		}
		if _, dup := seenURLs[nextURL]; dup {
			truncated = true
			break
		}
		seenURLs[nextURL] = struct{}{}
		resp, err := f.doGet(ctx, nextURL, pageReq, defaultAtlasWireLimit, defaultAtlasDecodedLimit, "")
		if err != nil {
			if pagesFetched == 0 {
				return AtlasData{}, false, dropped, err
			}
			truncated = true
			break
		}
		pagesFetched++
		var pg atlasPage
		if err := decodeJSONObject(resp.body, &pg); err != nil {
			if pagesFetched == 1 {
				return AtlasData{}, false, dropped, err
			}
			truncated = true
			break
		}
		var rows []atlasProbeRow
		if err := json.Unmarshal(pg.Results, &rows); err != nil {
			if pagesFetched == 1 {
				return AtlasData{}, false, dropped, ErrInvalidResponse
			}
			truncated = true
			break
		}
		for _, row := range rows {
			if row.ID == nil || *row.ID <= 0 || row.Geometry == nil || len(row.Geometry.Coordinates) < 2 {
				dropped++
				continue
			}
			lon, lat := row.Geometry.Coordinates[0], row.Geometry.Coordinates[1]
			if !validLatLon(lat, lon) {
				dropped++
				continue
			}
			if _, dup := seenProbes[*row.ID]; dup {
				continue
			}
			seenProbes[*row.ID] = struct{}{}
			probesTotal++
			addPoint(lat, lon, row.IsAnchor)
			if cc, ok := normalizeCC(row.CountryCode); ok {
				addCountry(cc, false)
			}
		}
		if pg.Next == "" {
			break
		}
		validated, err := validateNextURL(eps.AtlasProbes, pg.Next)
		if err != nil {
			truncated = true
			break
		}
		nextURL = validated
	}

	// Anchors pagination (serial)
	nextURL = eps.AtlasAnchors
	seenURLs = make(map[string]struct{})
	for page := 0; nextURL != ""; page++ {
		if page >= anchorsMaxPages {
			truncated = true
			break
		}
		if _, dup := seenURLs[nextURL]; dup {
			truncated = true
			break
		}
		seenURLs[nextURL] = struct{}{}
		resp, err := f.doGet(ctx, nextURL, pageReq, defaultAtlasWireLimit, defaultAtlasDecodedLimit, "")
		if err != nil {
			if probesTotal == 0 && anchorsTotal == 0 {
				return AtlasData{}, false, dropped, err
			}
			truncated = true
			break
		}
		pagesFetched++
		var pg atlasPage
		if err := decodeJSONObject(resp.body, &pg); err != nil {
			if probesTotal == 0 && anchorsTotal == 0 {
				return AtlasData{}, false, dropped, err
			}
			truncated = true
			break
		}
		var rows []atlasAnchorRow
		if err := json.Unmarshal(pg.Results, &rows); err != nil {
			if probesTotal == 0 && anchorsTotal == 0 {
				return AtlasData{}, false, dropped, ErrInvalidResponse
			}
			truncated = true
			break
		}
		for _, row := range rows {
			if row.ID == nil || *row.ID <= 0 || row.Geometry == nil || len(row.Geometry.Coordinates) < 2 {
				dropped++
				continue
			}
			lon, lat := row.Geometry.Coordinates[0], row.Geometry.Coordinates[1]
			if !validLatLon(lat, lon) {
				dropped++
				continue
			}
			if _, dup := seenAnchors[*row.ID]; dup {
				continue
			}
			seenAnchors[*row.ID] = struct{}{}
			anchorsTotal++
			if _, hasProbe := seenProbes[*row.ID]; !hasProbe {
				addPoint(lat, lon, true)
			}
			if cc, ok := normalizeCC(row.Country); ok {
				addCountry(cc, true)
			}
		}
		if pg.Next == "" {
			break
		}
		validated, err := validateNextURL(eps.AtlasAnchors, pg.Next)
		if err != nil {
			truncated = true
			break
		}
		nextURL = validated
	}

	if probesTotal == 0 && anchorsTotal == 0 {
		return AtlasData{}, false, dropped, ErrEmptySnapshot
	}

	points := make([]AtlasPoint, 0, len(grid))
	for k, v := range grid {
		lat := float64(k.latIdx)*gridStep + gridStep/2
		lon := float64(k.lonIdx)*gridStep + gridStep/2
		if lat > 90 {
			lat = 90
		}
		if lon > 180 {
			lon = 180
		}
		points = append(points, AtlasPoint{
			Lat:         roundCoord(lat, 2),
			Lon:         roundCoord(lon, 2),
			Count:       v.count,
			AnchorCount: v.anchors,
		})
	}
	sort.Slice(points, func(i, j int) bool {
		if points[i].Count != points[j].Count {
			return points[i].Count > points[j].Count
		}
		if points[i].Lat != points[j].Lat {
			return points[i].Lat < points[j].Lat
		}
		return points[i].Lon < points[j].Lon
	})
	if len(points) > atlasMaxPoints {
		points = points[:atlasMaxPoints]
		truncated = true
	}

	countryList := make([]AtlasCountry, 0, len(countries))
	for cc, v := range countries {
		countryList = append(countryList, AtlasCountry{
			CC:      cc,
			Probes:  v.probes,
			Anchors: v.anchors,
		})
	}
	sort.Slice(countryList, func(i, j int) bool {
		ti := countryList[i].Probes + countryList[i].Anchors
		tj := countryList[j].Probes + countryList[j].Anchors
		if ti != tj {
			return ti > tj
		}
		return countryList[i].CC < countryList[j].CC
	})

	return AtlasData{
		ProbesTotal:  probesTotal,
		AnchorsTotal: anchorsTotal,
		GridStepDeg:  gridStep,
		Points:       points,
		Countries:    countryList,
		PagesFetched: pagesFetched,
	}, truncated, dropped, nil
}

// --- Tor Onionoo ---

type onionooDetailsResp struct {
	Relays []onionooRelay `json:"relays"`
}

type onionooRelay struct {
	Country           string          `json:"country"`
	AS                string          `json:"as"`
	ASName            string          `json:"as_name"`
	ObservedBandwidth json.RawMessage `json:"observed_bandwidth"`
}

func (f Fetcher) fetchTor(ctx context.Context, eps Endpoints, req FetchRequest) (TorData, int, string, string, bool, error) {
	resp, err := f.doGet(ctx, eps.TorDetails, req, defaultTorWireLimit, defaultTorDecodedLimit, "")
	if err != nil {
		return TorData{}, 0, "", "", false, err
	}
	if resp.notModified {
		return TorData{}, 0, resp.etag, resp.lastModified, true, nil
	}
	var payload onionooDetailsResp
	if err := decodeJSONObject(resp.body, &payload); err != nil {
		return TorData{}, 0, "", "", false, err
	}

	type asnAgg struct {
		name      string
		ccCounts  map[string]int
		relays    int
		bandwidth int64
	}
	byCountry := make(map[string]*TorCountry)
	byASN := make(map[string]*asnAgg)
	var totalRelays, dropped int
	var totalBW int64

	for _, r := range payload.Relays {
		cc, okCC := normalizeCC(r.Country)
		var bw int64
		if len(r.ObservedBandwidth) > 0 {
			parsed, okBW := parseNonNegInt64(r.ObservedBandwidth)
			if !okBW {
				dropped++
				continue
			}
			bw = parsed
		}
		if !okCC {
			// Skip rows with malformed country codes so counts stay geographically faithful.
			dropped++
			continue
		}
		totalRelays++
		totalBW += bw
		cAgg := byCountry[cc]
		if cAgg == nil {
			cAgg = &TorCountry{CC: cc}
			byCountry[cc] = cAgg
		}
		cAgg.Relays++
		cAgg.Bandwidth += bw

		if asn, okASN := normalizeASN(r.AS); okASN {
			aAgg := byASN[asn]
			if aAgg == nil {
				aAgg = &asnAgg{ccCounts: make(map[string]int)}
				byASN[asn] = aAgg
			}
			aAgg.relays++
			aAgg.bandwidth += bw
			aAgg.ccCounts[cc]++
			if aAgg.name == "" {
				aAgg.name = cleanText(r.ASName, 80)
			}
		}
	}

	if totalRelays == 0 {
		return TorData{}, dropped, "", "", false, ErrEmptySnapshot
	}

	countries := make([]TorCountry, 0, len(byCountry))
	for _, v := range byCountry {
		countries = append(countries, *v)
	}
	sort.Slice(countries, func(i, j int) bool {
		if countries[i].Relays != countries[j].Relays {
			return countries[i].Relays > countries[j].Relays
		}
		return countries[i].CC < countries[j].CC
	})
	if len(countries) > torMaxCountries {
		countries = countries[:torMaxCountries]
	}

	asns := make([]TorASN, 0, len(byASN))
	for asn, v := range byASN {
		var topCC string
		var topCount int
		for cc, n := range v.ccCounts {
			if n > topCount || (n == topCount && cc < topCC) {
				topCC = cc
				topCount = n
			}
		}
		asns = append(asns, TorASN{
			ASN:       asn,
			Name:      v.name,
			CC:        topCC,
			Relays:    v.relays,
			Bandwidth: v.bandwidth,
		})
	}
	sort.Slice(asns, func(i, j int) bool {
		if asns[i].Relays != asns[j].Relays {
			return asns[i].Relays > asns[j].Relays
		}
		if asns[i].Bandwidth != asns[j].Bandwidth {
			return asns[i].Bandwidth > asns[j].Bandwidth
		}
		return asns[i].ASN < asns[j].ASN
	})
	if len(asns) > torMaxASNs {
		asns = asns[:torMaxASNs]
	}

	return TorData{
		TotalRelays:    totalRelays,
		TotalBandwidth: totalBW,
		Countries:      countries,
		ASNs:           asns,
	}, dropped, resp.etag, resp.lastModified, false, nil
}

// --- OONI ---

type ooniTestSpec struct {
	name        string
	lowCoverage bool
}

var ooniTests = []ooniTestSpec{
	{name: "psiphon", lowCoverage: false},
	{name: "torsf", lowCoverage: false},
	{name: "web_connectivity", lowCoverage: false},
	{name: "vanilla_tor", lowCoverage: true},
	{name: "riseupvpn", lowCoverage: true},
}

type ooniAggResp struct {
	Result []ooniAggRow `json:"result"`
}

type ooniAggRow struct {
	ProbeCC          string          `json:"probe_cc"`
	OKCount          json.RawMessage `json:"ok_count"`
	AnomalyCount     json.RawMessage `json:"anomaly_count"`
	ConfirmedCount   json.RawMessage `json:"confirmed_count"`
	FailureCount     json.RawMessage `json:"failure_count"`
	MeasurementCount json.RawMessage `json:"measurement_count"`
}

func (f Fetcher) fetchOONI(ctx context.Context, eps Endpoints, req FetchRequest, now time.Time) (OONIData, bool, int, error) {
	untilTime := now.UTC().Truncate(24 * time.Hour)
	sinceTime := untilTime.AddDate(0, 0, -ooniLookbackDays)
	since := sinceTime.Format("2006-01-02")
	until := untilTime.Format("2006-01-02")

	base, err := url.Parse(eps.OONIBase)
	if err != nil {
		return OONIData{}, false, 0, ErrInvalidResponse
	}
	pageReq := req
	pageReq.IfNoneMatch = ""
	pageReq.IfModifiedSince = ""

	testsToFetch := ooniTests
	if req.GateMode {
		// Keep serial VPS proxy fetch bounded to the 3 primary tests.
		testsToFetch = ooniTests[:3]
	}

	var (
		results      []OONITest
		partialTests []string
		dropped      int
		totalRows    int
		lastErr      error
	)
	for _, ts := range testsToFetch {
		q := base.Query()
		q.Set("axis_x", "probe_cc")
		q.Set("test_name", ts.name)
		q.Set("since", since)
		q.Set("until", until)
		u := *base
		u.RawQuery = q.Encode()

		resp, err := f.doGet(ctx, u.String(), pageReq, defaultOONIWireLimit, defaultOONIDecodedLimit, "")
		if err != nil {
			lastErr = err
			partialTests = append(partialTests, ts.name)
			continue
		}
		var payload ooniAggResp
		if err := decodeJSONObject(resp.body, &payload); err != nil {
			lastErr = err
			partialTests = append(partialTests, ts.name)
			continue
		}
		countries := make([]OONICountry, 0, len(payload.Result))
		for _, row := range payload.Result {
			cc, ok := normalizeCC(row.ProbeCC)
			if !ok {
				dropped++
				continue
			}
			okN, ok1 := parseNonNegInt64(row.OKCount)
			anomN, ok2 := parseNonNegInt64(row.AnomalyCount)
			confN, ok3 := parseNonNegInt64(row.ConfirmedCount)
			failN, ok4 := parseNonNegInt64(row.FailureCount)
			totN, ok5 := parseNonNegInt64(row.MeasurementCount)
			if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
				dropped++
				continue
			}
			if totN <= 0 {
				dropped++
				continue
			}
			rate := float64(anomN+confN) / float64(totN)
			if rate < 0 {
				rate = 0
			} else if rate > 1 {
				rate = 1
			}
			rounded := roundCoord(rate, 4)
			countries = append(countries, OONICountry{
				CC:          cc,
				OK:          okN,
				Anomaly:     anomN,
				Confirmed:   confN,
				Failure:     failN,
				Total:       totN,
				AnomalyRate: &rounded,
			})
		}
		sort.Slice(countries, func(i, j int) bool {
			return countries[i].CC < countries[j].CC
		})
		totalRows += len(countries)
		results = append(results, OONITest{
			Name:        ts.name,
			LowCoverage: ts.lowCoverage,
			Countries:   countries,
		})
	}

	if len(results) == 0 {
		if lastErr != nil {
			return OONIData{}, false, dropped, lastErr
		}
		return OONIData{}, false, dropped, ErrEmptySnapshot
	}
	if totalRows == 0 {
		return OONIData{}, false, dropped, ErrEmptySnapshot
	}

	return OONIData{
		Since:        since,
		Until:        until,
		PartialTests: partialTests,
		Tests:        results,
	}, len(partialTests) > 0, dropped, nil
}

// --- Cloudflare Radar ---

type radarEnvelope struct {
	Success *bool           `json:"success"`
	Result  json.RawMessage `json:"result"`
}

type radarOutagesResult struct {
	Annotations []radarOutageRow `json:"annotations"`
}

type radarOutageRow struct {
	ID        string          `json:"id"`
	Scope     string          `json:"scope"`
	StartDate string          `json:"startDate"`
	EndDate   string          `json:"endDate"`
	EventType string          `json:"eventType"`
	Locations []string        `json:"locations"`
	ASNs      json.RawMessage `json:"asns"`
	Outage    *struct {
		OutageCause string `json:"outageCause"`
		OutageType  string `json:"outageType"`
	} `json:"outage"`
}

type radarAnomaliesResult struct {
	TrafficAnomalies []radarAnomalyRow `json:"trafficAnomalies"`
}

type radarAnomalyRow struct {
	UUID      string `json:"uuid"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
	Status    string `json:"status"`
	Locations []struct {
		Code string `json:"code"`
	} `json:"locations"`
	ASNs []struct {
		ASN int `json:"asn"`
	} `json:"asns"`
}

func (f Fetcher) fetchRadar(ctx context.Context, eps Endpoints, req FetchRequest) (RadarData, bool, int, error) {
	token := strings.TrimSpace(req.RadarToken)
	if token == "" {
		return RadarData{}, false, 0, ErrRadarTokenMissing
	}
	if req.GateMode {
		return RadarData{}, false, 0, ErrRadarGateUnsupported
	}
	pageReq := req
	pageReq.IfNoneMatch = ""
	pageReq.IfModifiedSince = ""

	var (
		outages      []RadarOutage
		anomalies    []RadarAnomaly
		outagesErr   error
		anomaliesErr error
		dropped      int
	)

	// 1) Outage annotations
	resp, err := f.doGet(ctx, eps.RadarOutages, pageReq, defaultRadarWireLimit, defaultRadarDecodedLimit, token)
	if err != nil {
		outagesErr = err
	} else {
		var env radarEnvelope
		var res radarOutagesResult
		if err := decodeJSONObject(resp.body, &env); err != nil || env.Success == nil || !*env.Success {
			outagesErr = ErrInvalidResponse
		} else if err := json.Unmarshal(env.Result, &res); err != nil {
			outagesErr = ErrInvalidResponse
		} else {
			outages = make([]RadarOutage, 0, len(res.Annotations))
			for _, row := range res.Annotations {
				if len(outages) >= radarMaxItems {
					break
				}
				locs := cleanCCList(row.Locations)
				asns := parseRadarASNs(row.ASNs)
				start := cleanISO(row.StartDate)
				if start == "" && len(locs) == 0 && len(asns) == 0 {
					dropped++
					continue
				}
				var cause, otype string
				if row.Outage != nil {
					cause = cleanText(row.Outage.OutageCause, 48)
					otype = cleanText(row.Outage.OutageType, 48)
				}
				outages = append(outages, RadarOutage{
					ID:          cleanText(row.ID, 64),
					Scope:       cleanText(row.Scope, 64),
					StartDate:   start,
					EndDate:     cleanISO(row.EndDate),
					EventType:   cleanText(row.EventType, 48),
					OutageCause: cause,
					OutageType:  otype,
					Locations:   locs,
					ASNs:        asns,
				})
			}
		}
	}

	// 2) Traffic anomalies
	resp, err = f.doGet(ctx, eps.RadarAnomalies, pageReq, defaultRadarWireLimit, defaultRadarDecodedLimit, token)
	if err != nil {
		anomaliesErr = err
	} else {
		var env radarEnvelope
		var res radarAnomaliesResult
		if err := decodeJSONObject(resp.body, &env); err != nil || env.Success == nil || !*env.Success {
			anomaliesErr = ErrInvalidResponse
		} else if err := json.Unmarshal(env.Result, &res); err != nil {
			anomaliesErr = ErrInvalidResponse
		} else {
			anomalies = make([]RadarAnomaly, 0, len(res.TrafficAnomalies))
			for _, row := range res.TrafficAnomalies {
				if len(anomalies) >= radarMaxItems {
					break
				}
				locs := make([]string, 0, len(row.Locations))
				seen := make(map[string]struct{}, len(row.Locations))
				for _, l := range row.Locations {
					if cc, ok := normalizeCC(l.Code); ok {
						if _, dup := seen[cc]; !dup {
							seen[cc] = struct{}{}
							locs = append(locs, cc)
						}
					}
				}
				asns := make([]int, 0, len(row.ASNs))
				for _, a := range row.ASNs {
					if a.ASN > 0 {
						asns = append(asns, a.ASN)
					}
				}
				start := cleanISO(row.StartDate)
				if start == "" && len(locs) == 0 && len(asns) == 0 {
					dropped++
					continue
				}
				anomalies = append(anomalies, RadarAnomaly{
					UUID:      cleanText(row.UUID, 64),
					StartDate: start,
					EndDate:   cleanISO(row.EndDate),
					Status:    cleanText(row.Status, 32),
					Locations: locs,
					ASNs:      asns,
				})
			}
		}
	}

	if outagesErr != nil && anomaliesErr != nil {
		if errors.Is(outagesErr, ErrUnauthorized) {
			return RadarData{}, false, dropped, outagesErr
		}
		if errors.Is(anomaliesErr, ErrUnauthorized) {
			return RadarData{}, false, dropped, anomaliesErr
		}
		return RadarData{}, false, dropped, outagesErr
	}
	if outages == nil {
		outages = []RadarOutage{}
	}
	if anomalies == nil {
		anomalies = []RadarAnomaly{}
	}
	partial := outagesErr != nil || anomaliesErr != nil
	return RadarData{
		Outages:   outages,
		Anomalies: anomalies,
		Partial:   partial,
	}, partial, dropped, nil
}

func cleanCCList(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, s := range raw {
		cc, ok := normalizeCC(s)
		if !ok {
			continue
		}
		if _, dup := seen[cc]; !dup {
			seen[cc] = struct{}{}
			out = append(out, cc)
		}
	}
	return out
}

func parseRadarASNs(raw json.RawMessage) []int {
	if len(bytesTrimSpace(raw)) == 0 {
		return nil
	}
	var ints []int
	if err := json.Unmarshal(raw, &ints); err == nil {
		out := make([]int, 0, len(ints))
		for _, n := range ints {
			if n > 0 {
				out = append(out, n)
			}
		}
		return out
	}
	var strs []string
	if err := json.Unmarshal(raw, &strs); err == nil {
		out := make([]int, 0, len(strs))
		for _, s := range strs {
			s = strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(s)), "AS")
			if n, err := strconv.Atoi(s); err == nil && n > 0 {
				out = append(out, n)
			}
		}
		return out
	}
	return nil
}

func bytesTrimSpace(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

func cleanISO(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 40 {
		return ""
	}
	if _, err := time.Parse(time.RFC3339, s); err == nil {
		return s
	}
	if _, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return s
	}
	return ""
}
