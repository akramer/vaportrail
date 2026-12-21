package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"vaportrail/internal/db"
)

func TestHandleGetResults_RawTruncatedHeader(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	target := &db.Target{
		Name:              "Raw Truncation Target",
		Address:           "1.1.1.1",
		ProbeType:         "ping",
		ProbeInterval:     1.0,
		Timeout:           5.0,
		RetentionPolicies: `[{"window": 0, "retention": 604800}, {"window": 60, "retention": 15768000}]`,
	}
	id, err := database.AddTarget(target)
	if err != nil {
		t.Fatalf("AddTarget failed: %v", err)
	}

	base := time.Now().UTC().Truncate(time.Second)

	fetchRaw := func(start, end time.Time) (*httptest.ResponseRecorder, []APIResult) {
		t.Helper()
		q := url.Values{}
		q.Set("start", start.Format(time.RFC3339))
		q.Set("end", end.Format(time.RFC3339))
		q.Set("raw", "true")

		req := httptest.NewRequest(http.MethodGet, "/api/results/"+strconv.FormatInt(id, 10)+"?"+q.Encode(), nil)
		rr := httptest.NewRecorder()
		s.router.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("GET raw results returned status %d, want %d: %s", rr.Code, http.StatusOK, rr.Body.String())
		}
		var results []APIResult
		if err := json.NewDecoder(rr.Body).Decode(&results); err != nil {
			t.Fatalf("failed to decode raw results JSON: %v", err)
		}
		return rr, results
	}

	// 1. 0 rows -> X-VaporTrail-Raw-Truncated: false
	t.Run("zero_rows", func(t *testing.T) {
		rr, results := fetchRaw(base.Add(-2000*time.Second), base.Add(10*time.Second))
		if got := rr.Header().Get("X-VaporTrail-Raw-Truncated"); got != "false" {
			t.Errorf("X-VaporTrail-Raw-Truncated = %q, want %q", got, "false")
		}
		if len(results) != 0 {
			t.Errorf("expected 0 results, got %d", len(results))
		}
	})

	// Insert 1000 rows at base-999s .. base (inclusive).
	batch1000 := make([]db.RawResult, 0, 1000)
	for i := 0; i < 1000; i++ {
		batch1000 = append(batch1000, db.RawResult{
			Time:     base.Add(time.Duration(-999+i) * time.Second),
			TargetID: id,
			Latency:  float64(1000 + i),
		})
	}
	if err := database.AddRawResults(batch1000); err != nil {
		t.Fatalf("AddRawResults(1000) failed: %v", err)
	}

	// 2. < 1000 rows (sub-range of 500 rows) -> X-VaporTrail-Raw-Truncated: false
	t.Run("below_limit", func(t *testing.T) {
		rr, results := fetchRaw(base.Add(-499*time.Second), base.Add(time.Second))
		if got := rr.Header().Get("X-VaporTrail-Raw-Truncated"); got != "false" {
			t.Errorf("X-VaporTrail-Raw-Truncated = %q, want %q", got, "false")
		}
		if len(results) != 500 {
			t.Fatalf("expected 500 results, got %d", len(results))
		}
		if !results[0].Time.Equal(base.Add(-499 * time.Second)) {
			t.Errorf("first result time = %v, want %v", results[0].Time, base.Add(-499*time.Second))
		}
		if !results[len(results)-1].Time.Equal(base) {
			t.Errorf("last result time = %v, want %v", results[len(results)-1].Time, base)
		}
	})

	// 3. Exact 1000 rows -> X-VaporTrail-Raw-Truncated: false (exact boundary)
	t.Run("exact_1000_rows", func(t *testing.T) {
		rr, results := fetchRaw(base.Add(-2000*time.Second), base.Add(time.Second))
		if got := rr.Header().Get("X-VaporTrail-Raw-Truncated"); got != "false" {
			t.Errorf("X-VaporTrail-Raw-Truncated = %q, want %q for exact 1000 rows", got, "false")
		}
		if len(results) != 1000 {
			t.Fatalf("expected 1000 results, got %d", len(results))
		}
		if !results[0].Time.Equal(base.Add(-999 * time.Second)) {
			t.Errorf("first result time = %v, want %v", results[0].Time, base.Add(-999*time.Second))
		}
		if !results[len(results)-1].Time.Equal(base) {
			t.Errorf("last result time = %v, want %v", results[len(results)-1].Time, base)
		}
	})

	// 4. 1001 rows -> X-VaporTrail-Raw-Truncated: true, returns newest 1000 in ASC order
	if err := database.AddRawResults([]db.RawResult{
		{
			Time:     base.Add(-1000 * time.Second),
			TargetID: id,
			Latency:  500.0,
		},
	}); err != nil {
		t.Fatalf("AddRawResults(1001st) failed: %v", err)
	}

	t.Run("1001_rows_truncated", func(t *testing.T) {
		rr, results := fetchRaw(base.Add(-2000*time.Second), base.Add(time.Second))
		if got := rr.Header().Get("X-VaporTrail-Raw-Truncated"); got != "true" {
			t.Errorf("X-VaporTrail-Raw-Truncated = %q, want %q for 1001 rows", got, "true")
		}
		if len(results) != 1000 {
			t.Fatalf("expected 1000 capped results, got %d", len(results))
		}
		wantFirst := base.Add(-999 * time.Second)
		if !results[0].Time.Equal(wantFirst) {
			t.Errorf("first result time = %v, want newest 1000 start %v", results[0].Time, wantFirst)
		}
		if !results[len(results)-1].Time.Equal(base) {
			t.Errorf("last result time = %v, want %v", results[len(results)-1].Time, base)
		}
		for i := 1; i < len(results); i++ {
			if results[i].Time.Before(results[i-1].Time) {
				t.Fatalf("results not in ASC order at index %d: %v < %v", i, results[i].Time, results[i-1].Time)
			}
		}
	})

	// 5. 1150 rows (add 149 newer samples at base+1s .. base+149s) -> newest 1000 in ASC order
	extra := make([]db.RawResult, 0, 149)
	for i := 1; i <= 149; i++ {
		extra = append(extra, db.RawResult{
			Time:     base.Add(time.Duration(i) * time.Second),
			TargetID: id,
			Latency:  float64(2000 + i),
		})
	}
	if err := database.AddRawResults(extra); err != nil {
		t.Fatalf("AddRawResults(extra) failed: %v", err)
	}

	t.Run("1150_rows_keeps_newest_1000_asc", func(t *testing.T) {
		rr, results := fetchRaw(base.Add(-2000*time.Second), base.Add(200*time.Second))
		if got := rr.Header().Get("X-VaporTrail-Raw-Truncated"); got != "true" {
			t.Errorf("X-VaporTrail-Raw-Truncated = %q, want %q", got, "true")
		}
		if len(results) != 1000 {
			t.Fatalf("expected 1000 capped results, got %d", len(results))
		}
		// Timestamps span base-1000s .. base+149s (1150 points).
		// Newest 1000 span base-850s .. base+149s.
		wantFirst := base.Add(-850 * time.Second)
		wantLast := base.Add(149 * time.Second)
		if !results[0].Time.Equal(wantFirst) {
			t.Errorf("first result time = %v, want %v", results[0].Time, wantFirst)
		}
		if !results[len(results)-1].Time.Equal(wantLast) {
			t.Errorf("last result time = %v, want %v", results[len(results)-1].Time, wantLast)
		}
		for i := 1; i < len(results); i++ {
			if results[i].Time.Before(results[i-1].Time) {
				t.Fatalf("results not in ASC order at index %d: %v < %v", i, results[i].Time, results[i-1].Time)
			}
		}
	})
}

func TestGraphPageOverhaulAndFeatures(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	target := &db.Target{
		Name:              "Cloudflare Primary DNS",
		Address:           "1.1.1.1",
		ProbeType:         "ping",
		ProbeInterval:     1.5,
		Timeout:           3.5,
		RetentionPolicies: `[{"window":0,"retention":604800},{"window":60,"retention":15768000},{"window":300,"retention":31536000}]`,
	}
	id, err := database.AddTarget(target)
	if err != nil {
		t.Fatalf("AddTarget failed: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/graph/"+strconv.FormatInt(id, 10), nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("GET /graph/%d returned status %d, want %d", id, rr.Code, http.StatusOK)
	}

	body := rr.Body.String()

	requiredFragments := []struct {
		name string
		frag string
	}{
		// Breadcrumb & Header
		{"breadcrumb nav landmark", `<nav aria-label="breadcrumb"`},
		{"breadcrumb Targets link", `<a href="/">Targets</a>`},
		{"breadcrumb active item", `class="breadcrumb-item active"`},
		{"page h1 title", `>Cloudflare Primary DNS</h1>`},
		{"edit target quick link", `href="/?edit=` + strconv.FormatInt(id, 10) + `"`},
		{"back to targets link", `Back to Targets`},
		// Metadata summary strip
		{"metadata address", `1.1.1.1`},
		{"metadata probe type", `Probe Type:`},
		{"metadata interval", `1.5s`},
		{"metadata timeout label", `Timeout:`},
		{"metadata timeout value", `3.5s`},
		{"metadata retention summary hook", `id="retention-summary"`},
		{"metadata retention policies data attr", `data-retention-policies=`},
		{"retention formatter uses formatDurationSeconds", `VaporTrail.formatDurationSeconds`},
		// KPI Summary Cards
		{"KPI responsive grid", `row-cols-2 row-cols-md-4 g-3 mb-3`},
		{"KPI Median card", `Median (P50)`},
		{"KPI P95 card", `P95 Latency`},
		{"KPI Max card", `Max (P100)`},
		{"KPI Packet Loss card", `Packet Loss`},
		{"KPI Y-capped badge", `Y-capped`},
		{"KPI computeSummaryStats call", `VaporTrail.computeSummaryStats`},
		{"KPI rollup bucket label", `buckets`},
		// Shared Responsive Time Toolbar
		{"toolbar mount call", `VaporTrailUI.createTimeToolbar`},
		{"toolbar idPrefix", `idPrefix: 'graph-tb'`},
		{"toolbar presets", `presets: ['1h', '6h', '24h', '7d', '30d']`},
		{"toolbar defaultPreset", `defaultPreset: '1h'`},
		{"toolbar showRawToggle", `showRawToggle: true`},
		{"toolbar showUncapY", `showUncapY: true`},
		{"toolbar showAutoRefresh", `showAutoRefresh: true`},
		{"toolbar syncURL", `syncURL: true`},
		{"toolbar zoom wiring", `toolbar.setRange(`},
		// Truncation banner & inline error handling
		{"raw truncation header check", `X-VaporTrail-Raw-Truncated`},
		{"raw truncation alert-warning banner", `alert-warning`},
		{"raw truncation banner copy", `Showing only the latest 1,000 raw probe samples in this range. Zoom into a shorter time range to inspect all raw timings.`},
		{"inline error alert helper", `VaporTrailUI.showInlineAlert`},
		{"inline error clear helper", `VaporTrailUI.clearInlineAlert`},
		// Taller Detail Chart Card
		{"large chart container", `vt-chart-container-lg`},
		{"external tooltip overlay class", `id="tooltip-overlay" class="vt-tooltip-overlay"`},
		{"accessible canvas role and label", `<canvas id="chart" role="img" aria-label="Latency chart for Cloudflare Primary DNS"></canvas>`},
		{"chart loading overlay helper", `VaporTrailUI.setChartLoading`},
		{"chart legend renderer", `VaporTrail.renderChartLegend`},
		{"preserve hidden legend datasets", `VaporTrail.getHiddenLabels`},
		{"onMetaUpdate yClipped callback", `onMetaUpdate`},
		{"interactive Full Y-Axis button", `id="btn-toggle-uncap-y"`},
		// Race-safe parallel fetching
		{"request guard", `VaporTrailUI.createRequestGuard()`},
		{"parallel Promise.all fetch", `Promise.all`},
		{"AbortError handling", `AbortError`},
	}

	for _, tc := range requiredFragments {
		if !strings.Contains(body, tc.frag) {
			t.Errorf("GET /graph/%d missing %s (%q)", id, tc.name, tc.frag)
		}
	}

	// Ensure dead legacy alert() and status === 400 handlers are completely gone.
	forbiddenFragments := []string{
		`alert(`,
		`rawRes.status === 400`,
		`onclick="setRange(`,
		`onclick="moveTime(`,
	}
	for _, bad := range forbiddenFragments {
		if strings.Contains(body, bad) {
			t.Errorf("GET /graph/%d still contains forbidden legacy fragment %q", id, bad)
		}
	}
}

func TestGraphPageEscapesTargetName(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	target := &db.Target{
		Name:              `Edge <script>alert("xss")</script> & "Node"`,
		Address:           `example.com`,
		ProbeType:         `http`,
		ProbeInterval:     2.0,
		Timeout:           4.0,
		RetentionPolicies: `[{"window":0,"retention":86400}]`,
	}
	id, err := database.AddTarget(target)
	if err != nil {
		t.Fatalf("AddTarget failed: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/graph/"+strconv.FormatInt(id, 10), nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("GET /graph/%d returned status %d, want %d", id, rr.Code, http.StatusOK)
	}

	body := rr.Body.String()
	if strings.Contains(body, `<script>alert("xss")</script>`) {
		t.Fatalf("GET /graph/%d rendered unescaped script tag from target name", id)
	}
	if !strings.Contains(body, `&lt;script&gt;alert(&#34;xss&#34;)&lt;/script&gt;`) {
		t.Errorf("GET /graph/%d did not HTML-escape target name as expected", id)
	}
}

func TestGraphPageInlineJSLexicalBalance(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	target := &db.Target{
		Name:              "Lexical Check Target",
		Address:           "8.8.8.8",
		ProbeType:         "ping",
		ProbeInterval:     1.0,
		Timeout:           5.0,
		RetentionPolicies: `[{"window":0,"retention":604800},{"window":60,"retention":15768000}]`,
	}
	id, err := database.AddTarget(target)
	if err != nil {
		t.Fatalf("AddTarget failed: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/graph/"+strconv.FormatInt(id, 10), nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /graph/%d returned status %d, want %d", id, rr.Code, http.StatusOK)
	}

	body := rr.Body.String()
	scripts := extractInlineScripts(t, body)
	if len(scripts) == 0 {
		t.Fatal("expected at least one inline <script> block in rendered /graph page")
	}

	foundGraphScript := false
	for idx, src := range scripts {
		if strings.Contains(src, "createTimeToolbar") {
			foundGraphScript = true
		}
		verifyJSLexicalBalance(t, "graph inline script #"+strconv.Itoa(idx), src)
	}
	if !foundGraphScript {
		t.Fatal("did not find graph.html inline script containing createTimeToolbar")
	}
}
