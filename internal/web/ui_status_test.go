package web

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"vaportrail/internal/db"

	"github.com/caio/go-tdigest/v4"
)

func stripInlineScripts(html string) string {
	var b strings.Builder
	rest := html
	for {
		start := strings.Index(rest, "<script>")
		if start == -1 {
			b.WriteString(rest)
			break
		}
		b.WriteString(rest[:start])
		rest = rest[start+len("<script>"):]
		end := strings.Index(rest, "</script>")
		if end == -1 {
			break
		}
		rest = rest[end+len("</script>"):]
	}
	return b.String()
}

func TestStatusHelpers(t *testing.T) {
	t.Run("formatInt", func(t *testing.T) {
		cases := []struct {
			in   any
			want string
		}{
			{0, "0"},
			{1, "1"},
			{999, "999"},
			{1000, "1,000"},
			{123456, "123,456"},
			{1234567, "1,234,567"},
			{int64(1), "1"},
			{int64(1234567890), "1,234,567,890"},
			{-12345, "-12,345"},
			{int64(math.MinInt64), "-9,223,372,036,854,775,808"},
		}
		for _, tc := range cases {
			if got := formatInt(tc.in); got != tc.want {
				t.Errorf("formatInt(%v) = %q, want %q", tc.in, got, tc.want)
			}
		}
	})

	t.Run("formatDurationSeconds handles int and int64", func(t *testing.T) {
		cases := []struct {
			in   any
			want string
		}{
			{0, "-"},
			{30, "30s"},
			{60, "1m"},
			{300, "5m"},
			{3600, "1h"},
			{86400, "1d"},
			{int64(604800), "7d"},
			{int64(31536000), "1y"},
		}
		for _, tc := range cases {
			if got := formatDurationSeconds(tc.in); got != tc.want {
				t.Errorf("formatDurationSeconds(%v) = %q, want %q", tc.in, got, tc.want)
			}
		}
	})

	t.Run("ReclaimableBytes", func(t *testing.T) {
		if got := (StatusPageData{FreelistCount: 12, PageSize: 4096}).ReclaimableBytes(); got != 49152 {
			t.Errorf("ReclaimableBytes() = %d, want 49152", got)
		}
		if got := (StatusPageData{FreelistCount: 0, PageSize: 4096}).ReclaimableBytes(); got != 0 {
			t.Errorf("ReclaimableBytes() with 0 freelist = %d, want 0", got)
		}
	})

	t.Run("acceptsJSON", func(t *testing.T) {
		cases := []struct {
			accept string
			want   bool
		}{
			{"", false},
			{"text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8", false},
			{"application/json", true},
			{"application/json; charset=utf-8", true},
			{"application/json, text/plain, */*", true},
			{"text/html, application/json;q=0.5", false},
			{"application/json, text/html;q=0.5", true},
			{"application/json;q=0", false},
		}
		for _, tc := range cases {
			req := httptest.NewRequest(http.MethodPost, "/status/cleanup-orphaned-data", nil)
			if tc.accept != "" {
				req.Header.Set("Accept", tc.accept)
			}
			if got := acceptsJSON(req); got != tc.want {
				t.Errorf("acceptsJSON(%q) = %v, want %v", tc.accept, got, tc.want)
			}
		}
	})
}

func TestStatusPageEmptyStateLayoutAndBalancedJS(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	req := httptest.NewRequest(http.MethodGet, "/status", nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("GET /status returned %d, want 200", rr.Code)
	}

	body := rr.Body.String()
	markup := stripInlineScripts(body)

	requiredMarkup := []string{
		`<div class="row g-4 mb-4">`,
		`<div class="card h-100">`,
		`<div class="table-responsive">`,
		`<td colspan="7" class="text-center text-body-secondary py-4">No aggregated rollup data recorded yet.</td>`,
		`<form id="cleanup-form" method="POST" action="/status/cleanup-orphaned-data"`,
		`100,000 rows`,
		`50 seconds`,
		`<details`,
		`Status Generation Timings`,
		`text-body-secondary`,
	}
	for _, frag := range requiredMarkup {
		if !strings.Contains(markup, frag) {
			t.Errorf("GET /status markup missing expected fragment %q", frag)
		}
	}

	requiredJS := []string{
		`VaporTrailUI.confirmAction`,
		`VaporTrail.escapeHTML`,
		`'Accept': 'application/json'`,
		`!res.ok`,
		`Cleaning up...`,
	}
	for _, frag := range requiredJS {
		if !strings.Contains(body, frag) {
			t.Errorf("GET /status script missing expected fragment %q", frag)
		}
	}

	if cardCount := strings.Count(markup, `class="card h-100"`); cardCount < 2 {
		t.Errorf("GET /status expected at least 2 equalized 'card h-100' cards, got %d", cardCount)
	}

	// Verify all inline scripts on the rendered status page are lexically balanced.
	scripts := extractInlineScripts(t, body)
	if len(scripts) == 0 {
		t.Fatal("GET /status expected at least one inline <script> block")
	}
	for idx, script := range scripts {
		verifyJSLexicalBalance(t, "status.html inline script #"+strconv.Itoa(idx+1), script)
	}
}

func TestStatusPageTDigestStatsLinksDurationsAndCommas(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	target := &db.Target{
		Name:              "Core Edge Router",
		Address:           "192.0.2.1",
		ProbeType:         "ping",
		ProbeInterval:     1.0,
		Timeout:           5.0,
		RetentionPolicies: `[{"window":0,"retention":604800},{"window":60,"retention":15768000},{"window":3600,"retention":31536000},{"window":86400,"retention":315360000}]`,
	}
	targetID, err := database.AddTarget(target)
	if err != nil {
		t.Fatalf("AddTarget failed: %v", err)
	}

	td, _ := tdigest.New(tdigest.Compression(100))
	td.Add(15000000)
	tdBytes, err := db.SerializeTDigest(td)
	if err != nil {
		t.Fatalf("SerializeTDigest failed: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Minute)
	for _, win := range []int{60, 3600, 86400} {
		if err := database.AddAggregatedResult(&db.AggregatedResult{
			Time:          now,
			TargetID:      targetID,
			WindowSeconds: win,
			TDigestData:   tdBytes,
		}); err != nil {
			t.Fatalf("AddAggregatedResult(window=%d) failed: %v", win, err)
		}
	}

	// Seed large counts directly in data_stats to verify comma formatting end-to-end.
	if _, err := database.Exec(`UPDATE data_stats SET row_count = 1234567 WHERE stat_key = ?`, "agg:"+strconv.FormatInt(targetID, 10)+":60"); err != nil {
		t.Fatalf("Update agg data_stats failed: %v", err)
	}
	if _, err := database.Exec(`INSERT OR REPLACE INTO data_stats (stat_key, row_count, total_bytes) VALUES ('raw_count', 2345678, 56296272)`); err != nil {
		t.Fatalf("Update raw_count data_stats failed: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/status", nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("GET /status returned %d, want 200", rr.Code)
	}

	body := stripInlineScripts(rr.Body.String())
	expectedLink := `<a href="/graph/` + strconv.FormatInt(targetID, 10) + `">Core Edge Router</a>`

	requiredFragments := []string{
		expectedLink,
		`1m <span class="text-body-secondary small">(60s)</span>`,
		`1h <span class="text-body-secondary small">(3600s)</span>`,
		`1d <span class="text-body-secondary small">(86400s)</span>`,
		`1,234,567`,
		`2,345,678`,
		`class="text-end font-monospace"`,
	}
	for _, frag := range requiredFragments {
		if !strings.Contains(body, frag) {
			t.Errorf("GET /status with TDigest stats missing expected fragment %q", frag)
		}
	}

	if strings.Contains(body, "No aggregated rollup data recorded yet.") {
		t.Errorf("GET /status should not render empty-state message when TDigest stats exist")
	}
}

func TestStatusTemplateAlertSeveritiesAndReclaimableBytes(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	render := func(data StatusPageData) string {
		t.Helper()
		if data.RawStats == nil {
			data.RawStats = &db.RawStats{}
		}
		var buf bytes.Buffer
		if err := s.templates.ExecuteTemplate(&buf, "status.html", data); err != nil {
			t.Fatalf("ExecuteTemplate(status.html) failed: %v", err)
		}
		return stripInlineScripts(buf.String())
	}

	t.Run("status error alert", func(t *testing.T) {
		html := render(StatusPageData{
			Name:        "System Status",
			ActiveNav:   "status",
			StatusError: "Database is busy; try again.",
		})
		if !strings.Contains(html, `alert alert-danger`) || !strings.Contains(html, `role="alert"`) {
			t.Errorf("expected alert-danger with role=alert for StatusError")
		}
		if !strings.Contains(html, "Database is busy; try again.") {
			t.Errorf("expected StatusError text in rendered HTML")
		}
	})

	t.Run("freelist reclaimable bytes displayed when > 0", func(t *testing.T) {
		html := render(StatusPageData{
			Name:          "System Status",
			ActiveNav:     "status",
			PageCount:     12345,
			PageSize:      4096,
			FreelistCount: 12,
		})
		if !strings.Contains(html, `12,345`) {
			t.Errorf("expected comma-formatted PageCount 12,345")
		}
		if !strings.Contains(html, `(48.0 KiB reclaimable)`) {
			t.Errorf("expected '(48.0 KiB reclaimable)' alongside Freelist Count")
		}

		zeroHTML := render(StatusPageData{
			Name:          "System Status",
			ActiveNav:     "status",
			PageCount:     10,
			PageSize:      4096,
			FreelistCount: 0,
		})
		if strings.Contains(zeroHTML, "reclaimable)") {
			t.Errorf("did not expect reclaimable text when FreelistCount == 0")
		}
	})

	t.Run("cleanup report severity classes and responsive tables", func(t *testing.T) {
		// 1. Success with rows deleted
		successHTML := render(StatusPageData{
			Name:      "System Status",
			ActiveNav: "status",
			CleanupReport: &db.OrphanedDataCleanupReport{
				BatchLimit:            100000,
				RawRowsFound:          1500,
				AggregatedRowsFound:   2500,
				RawRowsDeleted:        1500,
				AggregatedRowsDeleted: 2500,
				RawData:               []db.OrphanedRawDataGroup{{TargetID: 42, Count: 1500}},
				AggregatedData:        []db.OrphanedAggregatedDataGroup{{TargetID: 42, WindowSeconds: 60, Count: 2500, TotalBytes: 20480}},
			},
		})
		if !strings.Contains(successHTML, `class="alert alert-success`) {
			t.Errorf("expected alert-success when rows deleted cleanly")
		}
		if !strings.Contains(successHTML, "Deleted 1,500 raw data rows and 2,500 aggregated data rows.") {
			t.Errorf("expected formatted deleted summary text")
		}
		// 2 detail tables inside report + 1 TDigest table = at least 3 table-responsive wrappers
		if cnt := strings.Count(successHTML, `class="table-responsive"`); cnt < 3 {
			t.Errorf("expected at least 3 .table-responsive wrappers (2 cleanup detail tables + TDigest table), got %d", cnt)
		}

		// 2. Info when zero orphans found
		infoHTML := render(StatusPageData{
			Name:      "System Status",
			ActiveNav: "status",
			CleanupReport: &db.OrphanedDataCleanupReport{
				BatchLimit: 100000,
			},
		})
		if !strings.Contains(infoHTML, `class="alert alert-info`) {
			t.Errorf("expected alert-info when zero orphaned rows found")
		}
		if !strings.Contains(infoHTML, "No orphaned raw or aggregated data was found.") {
			t.Errorf("expected zero-orphans message")
		}

		// 3. Warning when StoppedEarly is true
		stoppedHTML := render(StatusPageData{
			Name:      "System Status",
			ActiveNav: "status",
			CleanupReport: &db.OrphanedDataCleanupReport{
				BatchLimit:   100000,
				StoppedEarly: true,
				StopReason:   "Database stayed busy.",
			},
		})
		if !strings.Contains(stoppedHTML, `class="alert alert-warning`) {
			t.Errorf("expected alert-warning when StoppedEarly is true")
		}
		if !strings.Contains(stoppedHTML, "Database stayed busy.") {
			t.Errorf("expected StopReason in warning banner")
		}

		// 4. Warning when MoreRemaining is true
		moreHTML := render(StatusPageData{
			Name:      "System Status",
			ActiveNav: "status",
			CleanupReport: &db.OrphanedDataCleanupReport{
				BatchLimit:     100000,
				RawRowsFound:   100000,
				RawRowsDeleted: 100000,
				MoreRemaining:  true,
			},
		})
		if !strings.Contains(moreHTML, `class="alert alert-warning`) {
			t.Errorf("expected alert-warning when MoreRemaining is true")
		}
		if !strings.Contains(moreHTML, "batch limit of 100,000 rows") {
			t.Errorf("expected formatted batch limit in warning banner")
		}
	})
}

func TestHandleStatusCleanupOrphanedDataJSON(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()
	database.SetMaxOpenConns(1)

	// Add a real target with aggregated stats so tdigestStats is populated in JSON.
	target := &db.Target{
		Name:              "Live Target",
		Address:           "example.com",
		ProbeType:         "http",
		ProbeInterval:     1.0,
		Timeout:           5.0,
		RetentionPolicies: `[{"window":0,"retention":604800},{"window":60,"retention":15768000}]`,
	}
	targetID, err := database.AddTarget(target)
	if err != nil {
		t.Fatalf("AddTarget failed: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	if err := database.AddAggregatedResult(&db.AggregatedResult{
		Time:          now,
		TargetID:      targetID,
		WindowSeconds: 60,
		TDigestData:   []byte{1, 2, 3, 4},
	}); err != nil {
		t.Fatalf("AddAggregatedResult failed: %v", err)
	}

	// Insert orphaned rows for missing target 999.
	if _, err := database.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatalf("Disable foreign keys failed: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO raw_results (time, target_id, latency) VALUES (?, ?, ?), (?, ?, ?)`,
		now, int64(999), 11.1, now.Add(time.Second), int64(999), 22.2); err != nil {
		t.Fatalf("Insert orphaned raw rows failed: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO aggregated_results (time, target_id, window_seconds, tdigest_data, timeout_count) VALUES (?, ?, ?, ?, ?)`,
		now, int64(999), 60, []byte{9, 8, 7, 6}, 0); err != nil {
		t.Fatalf("Insert orphaned aggregated row failed: %v", err)
	}
	if _, err := database.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		t.Fatalf("Enable foreign keys failed: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/status/cleanup-orphaned-data", nil)
	req.Header.Set("Accept", "application/json")
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("POST /status/cleanup-orphaned-data (JSON) returned %d, want 200: %s", rr.Code, rr.Body.String())
	}
	if ct := rr.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}

	var resp statusCleanupJSONResponse
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("Failed to decode JSON response: %v", err)
	}

	if resp.Report == nil {
		t.Fatal("Expected non-nil report in JSON response")
	}
	if resp.Report.RawRowsFound != 2 || resp.Report.RawRowsDeleted != 2 {
		t.Errorf("Expected 2 raw rows found/deleted, got found=%d deleted=%d", resp.Report.RawRowsFound, resp.Report.RawRowsDeleted)
	}
	if resp.Report.AggregatedRowsFound != 1 || resp.Report.AggregatedRowsDeleted != 1 {
		t.Errorf("Expected 1 aggregated row found/deleted, got found=%d deleted=%d", resp.Report.AggregatedRowsFound, resp.Report.AggregatedRowsDeleted)
	}
	if resp.StatusError != "" {
		t.Errorf("Expected empty statusError, got %q", resp.StatusError)
	}
	if resp.DBSizeString == "" {
		t.Errorf("Expected non-empty dbSizeString")
	}
	if resp.PageCount <= 0 || resp.PageSize <= 0 {
		t.Errorf("Expected positive pageCount and pageSize, got pageCount=%d pageSize=%d", resp.PageCount, resp.PageSize)
	}
	if resp.ReclaimableBytes != resp.FreelistCount*resp.PageSize {
		t.Errorf("Expected reclaimableBytes=%d, got %d", resp.FreelistCount*resp.PageSize, resp.ReclaimableBytes)
	}
	if resp.RawStats == nil {
		t.Errorf("Expected non-nil rawStats")
	}
	if len(resp.TDigestStats) != 1 || resp.TDigestStats[0].TargetID != targetID || resp.TDigestStats[0].TargetName != "Live Target" {
		t.Errorf("Expected surviving target in tdigestStats, got %+v", resp.TDigestStats)
	}

	// Second call when no orphans remain should return 200 with 0 rows deleted.
	req2 := httptest.NewRequest(http.MethodPost, "/status/cleanup-orphaned-data", nil)
	req2.Header.Set("Accept", "application/json")
	rr2 := httptest.NewRecorder()
	s.router.ServeHTTP(rr2, req2)

	if rr2.Code != http.StatusOK {
		t.Fatalf("Second POST /status/cleanup-orphaned-data (JSON) returned %d, want 200", rr2.Code)
	}
	var resp2 statusCleanupJSONResponse
	if err := json.NewDecoder(rr2.Body).Decode(&resp2); err != nil {
		t.Fatalf("Failed to decode second JSON response: %v", err)
	}
	if resp2.Report == nil || resp2.Report.RawRowsDeleted != 0 || resp2.Report.AggregatedRowsDeleted != 0 {
		t.Errorf("Expected 0 rows deleted on second cleanup, got %+v", resp2.Report)
	}
}

func TestHandleStatusCleanupOrphanedDataHTMLAndErrors(t *testing.T) {
	t.Run("HTML POST with zero orphans renders alert-info", func(t *testing.T) {
		s, database := setupTestServer(t)
		defer database.Close()

		req := httptest.NewRequest(http.MethodPost, "/status/cleanup-orphaned-data", nil)
		rr := httptest.NewRecorder()
		s.router.ServeHTTP(rr, req)

		if rr.Code != http.StatusOK {
			t.Fatalf("Expected 200, got %d", rr.Code)
		}
		body := stripInlineScripts(rr.Body.String())
		if !strings.Contains(body, `class="alert alert-info`) {
			t.Errorf("Expected alert-info when zero orphans found")
		}
		if !strings.Contains(body, "No orphaned raw or aggregated data was found.") {
			t.Errorf("Expected empty cleanup message")
		}
	})

	t.Run("HTML and JSON 500 error handling when DB is unavailable", func(t *testing.T) {
		s, database := setupTestServer(t)
		// Close database to force internal error on DeleteOrphanedData.
		database.Close()

		// HTML POST should render status.html with 500 and styled alert-danger.
		htmlReq := httptest.NewRequest(http.MethodPost, "/status/cleanup-orphaned-data", nil)
		htmlRR := httptest.NewRecorder()
		s.router.ServeHTTP(htmlRR, htmlReq)

		if htmlRR.Code != http.StatusInternalServerError {
			t.Fatalf("Expected 500 for HTML POST on closed DB, got %d", htmlRR.Code)
		}
		htmlBody := htmlRR.Body.String()
		for _, frag := range []string{`<!DOCTYPE html>`, `System Status`, `alert alert-danger`, `role="alert"`, `Failed to clean up orphaned data:`} {
			if !strings.Contains(htmlBody, frag) {
				t.Errorf("HTML 500 response missing expected fragment %q", frag)
			}
		}

		// JSON POST should return 500 with structured JSON error.
		jsonReq := httptest.NewRequest(http.MethodPost, "/status/cleanup-orphaned-data", nil)
		jsonReq.Header.Set("Accept", "application/json")
		jsonRR := httptest.NewRecorder()
		s.router.ServeHTTP(jsonRR, jsonReq)

		if jsonRR.Code != http.StatusInternalServerError {
			t.Fatalf("Expected 500 for JSON POST on closed DB, got %d", jsonRR.Code)
		}
		if ct := jsonRR.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
			t.Errorf("JSON 500 Content-Type = %q, want application/json", ct)
		}
		var errPayload map[string]string
		if err := json.NewDecoder(jsonRR.Body).Decode(&errPayload); err != nil {
			t.Fatalf("Failed to decode JSON 500 error body: %v", err)
		}
		if !strings.Contains(errPayload["error"], "Failed to clean up orphaned data:") {
			t.Errorf("Unexpected JSON 500 error payload: %+v", errPayload)
		}
	})

	t.Run("503 busy error renders styled HTML or JSON error", func(t *testing.T) {
		s, database := setupTestServer(t)
		defer database.Close()

		const busyMsg = "Database is busy; no orphaned data was deleted. Try cleanup again in a moment."

		htmlReq := httptest.NewRequest(http.MethodPost, "/status/cleanup-orphaned-data", nil)
		htmlRR := httptest.NewRecorder()
		s.writeStatusErrorResponse(htmlRR, htmlReq, http.StatusServiceUnavailable, busyMsg, nil)

		if htmlRR.Code != http.StatusServiceUnavailable {
			t.Fatalf("Expected 503 for HTML busy error, got %d", htmlRR.Code)
		}
		htmlBody := htmlRR.Body.String()
		for _, frag := range []string{`<!DOCTYPE html>`, `alert alert-danger`, `role="alert"`, busyMsg} {
			if !strings.Contains(htmlBody, frag) {
				t.Errorf("HTML 503 response missing expected fragment %q", frag)
			}
		}

		jsonReq := httptest.NewRequest(http.MethodPost, "/status/cleanup-orphaned-data", nil)
		jsonReq.Header.Set("Accept", "application/json")
		jsonRR := httptest.NewRecorder()
		s.writeStatusErrorResponse(jsonRR, jsonReq, http.StatusServiceUnavailable, busyMsg, nil)

		if jsonRR.Code != http.StatusServiceUnavailable {
			t.Fatalf("Expected 503 for JSON busy error, got %d", jsonRR.Code)
		}
		var errPayload map[string]string
		if err := json.NewDecoder(jsonRR.Body).Decode(&errPayload); err != nil {
			t.Fatalf("Failed to decode JSON 503 error body: %v", err)
		}
		if errPayload["error"] != busyMsg {
			t.Errorf("JSON 503 error = %q, want %q", errPayload["error"], busyMsg)
		}
	})
}
