package web

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"vaportrail/internal/config"
	"vaportrail/internal/db"
	"vaportrail/internal/scheduler"

	"github.com/caio/go-tdigest/v4"
)

func setupTestServer(t *testing.T) (*Server, *db.DB) {
	// Use shared cache to allow multiple connections to the same in-memory DB
	// This is required because nested queries (like in GetDashboardGraphs)
	// will trigger new connections from the pool.
	database, err := db.New("file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}

	cfg := &config.ServerConfig{
		HTTPPort: 8080,
	}

	s := New(cfg, database, nil)
	return s, database
}

func TestHandleGetResults(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	// Add a target
	target := &db.Target{
		Name:              "Test Target",
		Address:           "example.com",
		ProbeType:         "http",
		RetentionPolicies: `[{"window": 0, "retention": 604800}, {"window": 60, "retention": 15768000}]`,
	}
	id, err := database.AddTarget(target)
	if err != nil {
		t.Fatalf("Failed to add target: %v", err)
	}

	// Add some aggregated results
	now := time.Now().UTC().Truncate(time.Second)

	// Create dummy tdigest
	td, _ := tdigest.New(tdigest.Compression(100))
	td.Add(100)
	tdBytes, _ := db.SerializeTDigest(td)

	r1 := &db.AggregatedResult{
		Time:          now.Add(-50 * time.Minute),
		TargetID:      id,
		WindowSeconds: 60,
		TDigestData:   tdBytes,
		TimeoutCount:  0,
	}
	r2 := &db.AggregatedResult{
		Time:          now.Add(-30 * time.Minute),
		TargetID:      id,
		WindowSeconds: 60,
		TDigestData:   tdBytes,
		TimeoutCount:  0,
	}
	if err := database.AddAggregatedResult(r1); err != nil {
		t.Fatalf("Failed to add result 1: %v", err)
	}
	if err := database.AddAggregatedResult(r2); err != nil {
		t.Fatalf("Failed to add result 2: %v", err)
	}

	// Add some raw results for fallback/raw testing
	// Raw results added but should NOT be used.
	raw1 := &db.RawResult{
		Time:     now.Add(-40 * time.Minute),
		TargetID: id,
		Latency:  50,
	}
	if err := database.AddRawResults([]db.RawResult{*raw1}); err != nil {
		t.Fatalf("Failed to add raw result: %v", err)
	}

	// Test 1: No params (default limit 100, should see both if within limit, sorted DESC)
	req := httptest.NewRequest("GET", "/api/results/1", nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %v", rr.Code)
	}

	var results []APIResult
	if err := json.NewDecoder(rr.Body).Decode(&results); err != nil {
		t.Errorf("Failed to decode response: %v", err)
	}
	if len(results) != 2 {
		t.Errorf("Expected 2 results, got %d", len(results))
	}

	// Test 2: Time range filtering (Select only r2)
	// r1 is -50m, r2 is -30m.
	// Query: -40m to now. Should skip r1.
	start := now.Add(-40 * time.Minute).Format(time.RFC3339)
	end := now.Format(time.RFC3339)
	req = httptest.NewRequest("GET", "/api/results/1?start="+start+"&end="+end, nil)
	rr = httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %v", rr.Code)
	}

	if err := json.NewDecoder(rr.Body).Decode(&results); err != nil {
		t.Errorf("Failed to decode response: %v", err)
	}
	if len(results) != 1 {
		t.Errorf("Expected 1 result, got %d", len(results))
	} else {
		// Verify it is r2
		// DB stores time with some precision, compare unix or verify ID/order
		// result doesn't have ID, check Time.
		// Note: JSON time might lose monotonic clock, compare Unix()
		if results[0].Time.Unix() != r2.Time.Unix() {
			t.Errorf("Expected result 2 time %v, got %v", r2.Time, results[0].Time)
		}
	}

	// Test 3: Invalid time params
	req = httptest.NewRequest("GET", "/api/results/1?start=invalid&end="+end, nil)
	rr = httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Errorf("Expected status 400 for invalid start time, got %v", rr.Code)
	}
}

func TestHandleGetResults_NonUTCOffsets(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	target := &db.Target{
		Name:              "TZ Target",
		Address:           "example.com",
		ProbeType:         "http",
		RetentionPolicies: `[{"window": 0, "retention": 604800}, {"window": 60, "retention": 15768000}]`,
	}
	id, err := database.AddTarget(target)
	if err != nil {
		t.Fatalf("Failed to add target: %v", err)
	}

	baseUTC := time.Date(2025, 6, 15, 10, 0, 0, 0, time.UTC)
	tBefore := baseUTC.Add(-2 * time.Hour)   // 08:00 UTC
	tMatch := baseUTC.Add(-30 * time.Minute) // 09:30 UTC
	tAfter := baseUTC.Add(30 * time.Minute)  // 10:30 UTC

	td, _ := tdigest.New(tdigest.Compression(100))
	td.Add(123)
	tdBytes, _ := db.SerializeTDigest(td)

	for _, ts := range []time.Time{tBefore, tMatch, tAfter} {
		if err := database.AddAggregatedResult(&db.AggregatedResult{
			Time:          ts,
			TargetID:      id,
			WindowSeconds: 60,
			TDigestData:   tdBytes,
		}); err != nil {
			t.Fatalf("AddAggregatedResult failed: %v", err)
		}
		if err := database.AddRawResults([]db.RawResult{
			{Time: ts, TargetID: id, Latency: 123},
		}); err != nil {
			t.Fatalf("AddRawResults failed: %v", err)
		}
	}

	utcPlus8 := time.FixedZone("UTC+8", 8*3600)
	utcMinus8 := time.FixedZone("UTC-8", -8*3600)
	rangeStart := baseUTC.Add(-1 * time.Hour) // 09:00 UTC
	rangeEnd := baseUTC                       // 10:00 UTC

	cases := []struct {
		name  string
		start string
		end   string
		raw   bool
	}{
		{
			name:  "aggregated with -08:00 offset",
			start: rangeStart.In(utcMinus8).Format(time.RFC3339),
			end:   rangeEnd.In(utcMinus8).Format(time.RFC3339),
		},
		{
			name:  "aggregated with +08:00 offset",
			start: rangeStart.In(utcPlus8).Format(time.RFC3339),
			end:   rangeEnd.In(utcPlus8).Format(time.RFC3339),
		},
		{
			name:  "raw with -08:00 and +08:00 offsets",
			start: rangeStart.In(utcMinus8).Format(time.RFC3339),
			end:   rangeEnd.In(utcPlus8).Format(time.RFC3339),
			raw:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := url.Values{}
			q.Set("start", tc.start)
			q.Set("end", tc.end)
			if tc.raw {
				q.Set("raw", "true")
			}
			req := httptest.NewRequest("GET", "/api/results/"+strconv.FormatInt(id, 10)+"?"+q.Encode(), nil)
			rr := httptest.NewRecorder()
			s.router.ServeHTTP(rr, req)

			if rr.Code != http.StatusOK {
				t.Fatalf("Expected status 200, got %d: %s", rr.Code, rr.Body.String())
			}

			var results []APIResult
			if err := json.NewDecoder(rr.Body).Decode(&results); err != nil {
				t.Fatalf("Failed to decode response: %v", err)
			}
			if len(results) != 1 {
				t.Fatalf("Expected 1 matching result, got %d (%+v)", len(results), results)
			}
			if !results[0].Time.Equal(tMatch) {
				t.Fatalf("Expected result time %v, got %v", tMatch, results[0].Time)
			}
		})
	}
}

func TestDashboardGraphRoutesRequireMatchingDashboard(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	dashboardAID, err := database.AddDashboard(&db.Dashboard{Name: "dash-a"})
	if err != nil {
		t.Fatalf("Failed to add dashboard A: %v", err)
	}
	dashboardBID, err := database.AddDashboard(&db.Dashboard{Name: "dash-b"})
	if err != nil {
		t.Fatalf("Failed to add dashboard B: %v", err)
	}
	graphID, err := database.AddDashboardGraph(&db.DashboardGraph{
		DashboardID: dashboardBID,
		Title:       "original",
		Position:    1,
	})
	if err != nil {
		t.Fatalf("Failed to add graph: %v", err)
	}

	updateURL := "/api/dashboards/" + strconv.FormatInt(dashboardAID, 10) + "/graphs/" + strconv.FormatInt(graphID, 10)
	updateBody := `{"title":"wrong dashboard","position":2,"targetIds":[]}`
	req := httptest.NewRequest("PUT", updateURL, strings.NewReader(updateBody))
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("Expected dashboard mismatch update to return 404, got %d: %s", rr.Code, rr.Body.String())
	}

	graphs, err := database.GetDashboardGraphs(dashboardBID)
	if err != nil {
		t.Fatalf("Failed to get dashboard B graphs: %v", err)
	}
	if len(graphs) != 1 || graphs[0].Title != "original" || graphs[0].Position != 1 {
		t.Fatalf("Graph changed after mismatched update: %+v", graphs)
	}

	deleteURL := "/api/dashboards/" + strconv.FormatInt(dashboardAID, 10) + "/graphs/" + strconv.FormatInt(graphID, 10)
	req = httptest.NewRequest("DELETE", deleteURL, nil)
	rr = httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("Expected dashboard mismatch delete to return 404, got %d: %s", rr.Code, rr.Body.String())
	}

	graphs, err = database.GetDashboardGraphs(dashboardBID)
	if err != nil {
		t.Fatalf("Failed to get dashboard B graphs after delete: %v", err)
	}
	if len(graphs) != 1 {
		t.Fatalf("Expected graph to remain after mismatched delete, got %d graphs", len(graphs))
	}
}

func TestHandleGetResults_Raw(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	// Add a target
	target := &db.Target{
		Name:              "Test Target",
		Address:           "example.com",
		ProbeType:         "http",
		RetentionPolicies: `[{"window": 0, "retention": 604800}, {"window": 60, "retention": 15768000}]`,
	}
	id, err := database.AddTarget(target)
	if err != nil {
		t.Fatalf("Failed to add target: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	// Add 900 raw results (below 1000 limit)
	var batch []db.RawResult
	for i := 0; i < 900; i++ {
		batch = append(batch, db.RawResult{
			Time:     now.Add(time.Duration(-i) * time.Minute),
			TargetID: id,
			Latency:  float64(i * 100),
		})
	}
	if err := database.AddRawResults(batch); err != nil {
		t.Fatalf("Failed to add raw results: %v", err)
	}

	// Test 1: Fetch raw results (should succeed)
	start := now.Add(-1000 * time.Minute).Format(time.RFC3339)
	end := now.Add(time.Minute).Format(time.RFC3339)

	req := httptest.NewRequest("GET", "/api/results/"+strconv.Itoa(int(id))+"?start="+start+"&end="+end+"&raw=true", nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %v body: %s", rr.Code, rr.Body.String())
	}

	var results []APIResult
	if err := json.NewDecoder(rr.Body).Decode(&results); err != nil {
		t.Errorf("Failed to decode response: %v", err)
	}
	if len(results) != 900 {
		t.Errorf("Expected 900 results, got %d", len(results))
	}
	// Check one result
	if results[0].ProbeCount != 1 {
		t.Errorf("Expected ProbCount 1 for raw result, got %d", results[0].ProbeCount)
	}

	// Test 2: Add more results to exceed 1000
	var batch2 []db.RawResult
	for i := 0; i < 200; i++ {
		batch2 = append(batch2, db.RawResult{
			Time:     now.Add(time.Duration(-1000-i) * time.Minute),
			TargetID: id,
			Latency:  1.0,
		})
	}
	if err := database.AddRawResults(batch2); err != nil {
		t.Fatalf("Failed to add raw results batch 2: %v", err)
	}

	// Now total 1100. Range covers all.
	startWide := now.Add(-2000 * time.Minute).Format(time.RFC3339)
	req = httptest.NewRequest("GET", "/api/results/"+strconv.Itoa(int(id))+"?start="+startWide+"&end="+end+"&raw=true", nil)
	rr = httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("Expected status 200 for >1000 results (capped), got %v", rr.Code)
	}

	var cappedResults []APIResult
	if err := json.NewDecoder(rr.Body).Decode(&cappedResults); err != nil {
		t.Errorf("Failed to decode response: %v", err)
	}
	if len(cappedResults) != 1000 {
		t.Errorf("Expected 1000 capped results, got %d", len(cappedResults))
	}
	if len(cappedResults) > 0 {
		if cappedResults[0].Time.Unix() != now.Add(-1099*time.Minute).Unix() {
			t.Errorf("Expected capped raw results to start at newest retained boundary %v, got %v", now.Add(-1099*time.Minute), cappedResults[0].Time)
		}
		if cappedResults[len(cappedResults)-1].Time.Unix() != now.Unix() {
			t.Errorf("Expected capped raw results to include latest sample %v, got %v", now, cappedResults[len(cappedResults)-1].Time)
		}
		for i := 1; i < len(cappedResults); i++ {
			if cappedResults[i].Time.Before(cappedResults[i-1].Time) {
				t.Fatalf("Expected capped raw results in ascending time order, got %v before %v at index %d", cappedResults[i].Time, cappedResults[i-1].Time, i)
			}
		}
	}
}

func TestHandleGraph(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	// Add a target
	target := &db.Target{
		Name:              "Test Target",
		Address:           "example.com",
		ProbeType:         "http",
		RetentionPolicies: `[{"window": 0, "retention": 604800}, {"window": 60, "retention": 15768000}]`,
	}
	id, err := database.AddTarget(target)
	if err != nil {
		t.Fatalf("Failed to add target: %v", err)
	}

	// Test valid ID
	req := httptest.NewRequest("GET", "/graph/"+strconv.Itoa(int(id)), nil)
	rr := httptest.NewRecorder()

	// Need to register route properly in setupTestServer or use router
	// setupTestServer calls s.routes() which registers routes on s.router

	// chi router context needs to be set up if calling handler directly,
	// but ServeHTTP does it for us.
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %v", rr.Code)
	}

	// Test invalid ID
	req = httptest.NewRequest("GET", "/graph/999", nil)
	rr = httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	// GetTarget returns error if not found, handler returns 404
	// Wait, GetTarget implementation:
	// err := d.QueryRow(...).Scan(...)
	// if err == sql.ErrNoRows ...
	// My GetTarget implementation returns err if Scan fails.
	// If id not found, Scan returns ErrNoRows.
	// Handler checks err and returns 404?
	// Handler:
	// 	target, err := s.db.GetTarget(id)
	// 	if err != nil { http.Error(w, ..., http.StatusNotFound) }
	// So 404 is expected.

	if rr.Code != http.StatusNotFound {
		t.Errorf("Expected status 404 for non-existent target, got %v", rr.Code)
	}
}

func TestHandleStatus(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	req := httptest.NewRequest("GET", "/status", nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %v", rr.Code)
	}

	// Verify some content to ensure template rendered
	if !contains(rr.Body.String(), "System Status") {
		t.Errorf("Expected 'System Status' in response body, got:\n%s", rr.Body.String())
	}
	if !contains(rr.Body.String(), "Database Statistics") {
		t.Errorf("Expected 'Database Statistics' in response body")
	}
	if !contains(rr.Body.String(), "Raw Data Statistics") {
		t.Errorf("Expected 'Raw Data Statistics' in response body, got:\n%s", rr.Body.String())
	}
	if !contains(rr.Body.String(), "/status/cleanup-orphaned-data") {
		t.Errorf("Expected orphaned data cleanup form in response body")
	}
}

func TestHandleStatusCleanupOrphanedData(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()
	database.SetMaxOpenConns(1)

	now := time.Now().UTC().Truncate(time.Second)
	if _, err := database.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatalf("Disable foreign keys failed: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO raw_results (time, target_id, latency) VALUES (?, ?, ?)`, now, int64(999), 12.3); err != nil {
		t.Fatalf("Insert orphaned raw row failed: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO aggregated_results (time, target_id, window_seconds, tdigest_data, timeout_count) VALUES (?, ?, ?, ?, ?)`, now, int64(999), 60, []byte{1, 2, 3, 4}, 0); err != nil {
		t.Fatalf("Insert orphaned aggregated row failed: %v", err)
	}
	if _, err := database.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		t.Fatalf("Enable foreign keys failed: %v", err)
	}

	req := httptest.NewRequest("POST", "/status/cleanup-orphaned-data", nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %v body: %s", rr.Code, rr.Body.String())
	}
	if !contains(rr.Body.String(), "Orphaned Data Cleanup Report") {
		t.Fatalf("Expected cleanup report in response body, got:\n%s", rr.Body.String())
	}
	if !contains(rr.Body.String(), "Deleted 1 raw data rows") || !contains(rr.Body.String(), "1 aggregated data rows.") {
		t.Fatalf("Expected deleted row counts in response body, got:\n%s", rr.Body.String())
	}

	var rawCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM raw_results WHERE target_id = ?`, int64(999)).Scan(&rawCount); err != nil {
		t.Fatalf("Count orphaned raw rows failed: %v", err)
	}
	if rawCount != 0 {
		t.Fatalf("Expected orphaned raw rows to be deleted, got %d", rawCount)
	}
	var aggregatedCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM aggregated_results WHERE target_id = ?`, int64(999)).Scan(&aggregatedCount); err != nil {
		t.Fatalf("Count orphaned aggregated rows failed: %v", err)
	}
	if aggregatedCount != 0 {
		t.Fatalf("Expected orphaned aggregated rows to be deleted, got %d", aggregatedCount)
	}
}

func TestHandleDashboard(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	req := httptest.NewRequest("GET", "/", nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %v", rr.Code)
	}

	if !contains(rr.Body.String(), "Dashboard") {
		t.Errorf("Expected 'Dashboard' in response body, got:\n%s", rr.Body.String())
	}
}

func TestPublicDashboard(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	// Create a target
	target := &db.Target{
		Name:              "Test Target",
		Address:           "example.com",
		ProbeType:         "http",
		RetentionPolicies: `[{"window": 0, "retention": 604800}, {"window": 60, "retention": 15768000}]`,
	}
	targetId, err := database.AddTarget(target)
	if err != nil {
		t.Fatalf("Failed to add target: %v", err)
	}

	// Create another target (not in dashboard)
	otherTarget := &db.Target{
		Name:              "Other Target",
		Address:           "other.com",
		ProbeType:         "http",
		RetentionPolicies: `[{"window": 60, "retention": 604800}]`,
	}
	otherTargetId, err := database.AddTarget(otherTarget)
	if err != nil {
		t.Fatalf("Failed to add other target: %v", err)
	}

	// Create a dashboard
	dash := &db.Dashboard{
		Name:     "Test Dashboard",
		IsPublic: true,
	}
	dashId, err := database.AddDashboard(dash)
	if err != nil {
		t.Fatalf("Failed to add dashboard: %v", err)
	}

	// Generate a slug for the dashboard
	slug, err := database.RegenerateDashboardSlug(dashId)
	if err != nil {
		t.Fatalf("Failed to generate slug: %v", err)
	}

	// Update dashboard to be public
	dash.ID = dashId
	dash.IsPublic = true
	dash.PublicSlug = slug
	if err := database.UpdateDashboard(dash); err != nil {
		t.Fatalf("Failed to update dashboard: %v", err)
	}

	// Add a graph to the dashboard with the first target only
	graph := &db.DashboardGraph{
		DashboardID: dashId,
		Title:       "Test Graph",
		Position:    0,
	}
	graphId, err := database.AddDashboardGraph(graph)
	if err != nil {
		t.Fatalf("Failed to add graph: %v", err)
	}

	// Set graph targets (only the first target)
	if err := database.SetGraphTargets(graphId, []int64{targetId}); err != nil {
		t.Fatalf("Failed to set graph targets: %v", err)
	}

	// Add some aggregated results for both targets
	now := time.Now().UTC().Truncate(time.Second)
	td, _ := tdigest.New(tdigest.Compression(100))
	td.Add(100)
	tdBytes, _ := db.SerializeTDigest(td)

	r1 := &db.AggregatedResult{
		Time:          now.Add(-30 * time.Minute),
		TargetID:      targetId,
		WindowSeconds: 60,
		TDigestData:   tdBytes,
		TimeoutCount:  0,
	}
	if err := database.AddAggregatedResult(r1); err != nil {
		t.Fatalf("Failed to add result: %v", err)
	}

	r2 := &db.AggregatedResult{
		Time:          now.Add(-30 * time.Minute),
		TargetID:      otherTargetId,
		WindowSeconds: 60,
		TDigestData:   tdBytes,
		TimeoutCount:  0,
	}
	if err := database.AddAggregatedResult(r2); err != nil {
		t.Fatalf("Failed to add result: %v", err)
	}

	t.Run("Public dashboard page returns 200", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/public/"+slug, nil)
		rr := httptest.NewRecorder()
		s.router.ServeHTTP(rr, req)

		if rr.Code != http.StatusOK {
			t.Errorf("Expected status 200, got %v", rr.Code)
		}
	})

	t.Run("Public dashboard page returns 404 for invalid slug", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/public/invalidslug123", nil)
		rr := httptest.NewRecorder()
		s.router.ServeHTTP(rr, req)

		if rr.Code != http.StatusNotFound {
			t.Errorf("Expected status 404, got %v", rr.Code)
		}
	})

	t.Run("Public graphs endpoint returns graphs", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/public/"+slug+"/graphs", nil)
		rr := httptest.NewRecorder()
		s.router.ServeHTTP(rr, req)

		if rr.Code != http.StatusOK {
			t.Errorf("Expected status 200, got %v", rr.Code)
		}

		var graphs []db.DashboardGraph
		if err := json.NewDecoder(rr.Body).Decode(&graphs); err != nil {
			t.Errorf("Failed to decode response: %v", err)
		}
		if len(graphs) != 1 {
			t.Errorf("Expected 1 graph, got %d", len(graphs))
		}
	})

	t.Run("Public graphs endpoint returns 404 for invalid slug", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/public/invalidslug123/graphs", nil)
		rr := httptest.NewRecorder()
		s.router.ServeHTTP(rr, req)

		if rr.Code != http.StatusNotFound {
			t.Errorf("Expected status 404, got %v", rr.Code)
		}
	})

	t.Run("Public results returns data for allowed target", func(t *testing.T) {
		start := now.Add(-1 * time.Hour).Format(time.RFC3339)
		end := now.Format(time.RFC3339)
		req := httptest.NewRequest("GET", "/public/"+slug+"/results/"+strconv.FormatInt(targetId, 10)+"?start="+start+"&end="+end, nil)
		rr := httptest.NewRecorder()
		s.router.ServeHTTP(rr, req)

		if rr.Code != http.StatusOK {
			t.Errorf("Expected status 200, got %v", rr.Code)
		}
	})

	t.Run("Public results returns 404 for target not in dashboard", func(t *testing.T) {
		start := now.Add(-1 * time.Hour).Format(time.RFC3339)
		end := now.Format(time.RFC3339)
		req := httptest.NewRequest("GET", "/public/"+slug+"/results/"+strconv.FormatInt(otherTargetId, 10)+"?start="+start+"&end="+end, nil)
		rr := httptest.NewRecorder()
		s.router.ServeHTTP(rr, req)

		if rr.Code != http.StatusNotFound {
			t.Errorf("Expected status 404 for target not in dashboard, got %v", rr.Code)
		}
	})

	t.Run("Public results returns 404 for invalid slug", func(t *testing.T) {
		start := now.Add(-1 * time.Hour).Format(time.RFC3339)
		end := now.Format(time.RFC3339)
		req := httptest.NewRequest("GET", "/public/invalidslug123/results/"+strconv.FormatInt(targetId, 10)+"?start="+start+"&end="+end, nil)
		rr := httptest.NewRecorder()
		s.router.ServeHTTP(rr, req)

		if rr.Code != http.StatusNotFound {
			t.Errorf("Expected status 404 for invalid slug, got %v", rr.Code)
		}
	})
}

func TestCreatePublicDashboardGeneratesSlug(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	req := httptest.NewRequest("POST", "/api/dashboards", strings.NewReader(`{"Name":"Public Dash","IsPublic":true,"PublicSlug":"attacker-slug"}`))
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("Expected status 201, got %d: %s", rr.Code, rr.Body.String())
	}

	var created db.Dashboard
	if err := json.NewDecoder(rr.Body).Decode(&created); err != nil {
		t.Fatalf("Failed to decode response: %v", err)
	}
	if !created.IsPublic {
		t.Fatalf("Expected created dashboard to be public")
	}
	if created.PublicSlug == "" {
		t.Fatalf("Expected non-empty generated PublicSlug")
	}
	if created.PublicSlug == "attacker-slug" {
		t.Fatalf("Expected server-generated PublicSlug, not client-supplied value")
	}

	// Verify the public dashboard route works with the generated slug
	pubReq := httptest.NewRequest("GET", "/public/"+created.PublicSlug, nil)
	pubRR := httptest.NewRecorder()
	s.router.ServeHTTP(pubRR, pubReq)
	if pubRR.Code != http.StatusOK {
		t.Fatalf("Expected GET /public/%s to return 200, got %d: %s", created.PublicSlug, pubRR.Code, pubRR.Body.String())
	}

	// Verify private dashboard clears any client-supplied slug
	privReq := httptest.NewRequest("POST", "/api/dashboards", strings.NewReader(`{"Name":"Private Dash","IsPublic":false,"PublicSlug":"should-be-cleared"}`))
	privRR := httptest.NewRecorder()
	s.router.ServeHTTP(privRR, privReq)
	if privRR.Code != http.StatusCreated {
		t.Fatalf("Expected status 201 for private dashboard, got %d", privRR.Code)
	}
	var priv db.Dashboard
	if err := json.NewDecoder(privRR.Body).Decode(&priv); err != nil {
		t.Fatalf("Failed to decode private dashboard response: %v", err)
	}
	if priv.PublicSlug != "" {
		t.Fatalf("Expected empty PublicSlug for private dashboard, got %q", priv.PublicSlug)
	}
}

func TestEmptyListEndpointsReturnEmptyJSONArray(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	// Empty targets
	req := httptest.NewRequest("GET", "/api/targets", nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("Expected status 200 for /api/targets, got %d", rr.Code)
	}
	if got := strings.TrimSpace(rr.Body.String()); got != "[]" {
		t.Fatalf("Expected /api/targets to return [], got %q", got)
	}

	// Empty dashboards
	req = httptest.NewRequest("GET", "/api/dashboards", nil)
	rr = httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("Expected status 200 for /api/dashboards, got %d", rr.Code)
	}
	if got := strings.TrimSpace(rr.Body.String()); got != "[]" {
		t.Fatalf("Expected /api/dashboards to return [], got %q", got)
	}

	// Create a public dashboard with zero graphs
	dash := &db.Dashboard{Name: "Empty Dash", IsPublic: true}
	dashID, err := database.AddDashboard(dash)
	if err != nil {
		t.Fatalf("Failed to add dashboard: %v", err)
	}

	req = httptest.NewRequest("GET", "/api/dashboards/"+strconv.FormatInt(dashID, 10)+"/graphs", nil)
	rr = httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("Expected status 200 for dashboard graphs, got %d", rr.Code)
	}
	if got := strings.TrimSpace(rr.Body.String()); got != "[]" {
		t.Fatalf("Expected dashboard graphs to return [], got %q", got)
	}

	req = httptest.NewRequest("GET", "/public/"+dash.PublicSlug+"/graphs", nil)
	rr = httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("Expected status 200 for public dashboard graphs, got %d", rr.Code)
	}
	if got := strings.TrimSpace(rr.Body.String()); got != "[]" {
		t.Fatalf("Expected public dashboard graphs to return [], got %q", got)
	}
}

func TestHandleGetResults_RawTimeouts(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	target := &db.Target{
		Name:              "Timeout Target",
		Address:           "example.com",
		ProbeType:         "http",
		RetentionPolicies: `[{"window": 0, "retention": 604800}, {"window": 60, "retention": 15768000}]`,
	}
	id, err := database.AddTarget(target)
	if err != nil {
		t.Fatalf("Failed to add target: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	rawBatch := []db.RawResult{
		{Time: now.Add(-2 * time.Minute), TargetID: id, Latency: -1.0},
		{Time: now.Add(-1 * time.Minute), TargetID: id, Latency: 25000000.0},
	}
	if err := database.AddRawResults(rawBatch); err != nil {
		t.Fatalf("Failed to add raw results: %v", err)
	}

	start := now.Add(-5 * time.Minute).Format(time.RFC3339)
	end := now.Add(time.Minute).Format(time.RFC3339)
	req := httptest.NewRequest("GET", "/api/results/"+strconv.FormatInt(id, 10)+"?start="+start+"&end="+end+"&raw=true", nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d: %s", rr.Code, rr.Body.String())
	}

	var results []APIResult
	if err := json.NewDecoder(rr.Body).Decode(&results); err != nil {
		t.Fatalf("Failed to decode response: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("Expected 2 results, got %d", len(results))
	}

	timeoutRes := results[0]
	if timeoutRes.ProbeCount != 0 || timeoutRes.TimeoutCount != 1 {
		t.Fatalf("Expected ProbeCount=0 TimeoutCount=1 for timeout raw result, got ProbeCount=%d TimeoutCount=%d", timeoutRes.ProbeCount, timeoutRes.TimeoutCount)
	}
	if timeoutRes.MinNS != 0 || timeoutRes.MaxNS != 0 || timeoutRes.AvgNS != 0 || timeoutRes.P0 != 0 || timeoutRes.P50 != 0 || timeoutRes.P100 != 0 {
		t.Fatalf("Expected 0 latency fields for timeout raw result, got %+v", timeoutRes)
	}

	okRes := results[1]
	if okRes.ProbeCount != 1 || okRes.TimeoutCount != 0 {
		t.Fatalf("Expected ProbeCount=1 TimeoutCount=0 for ok raw result, got ProbeCount=%d TimeoutCount=%d", okRes.ProbeCount, okRes.TimeoutCount)
	}
	if okRes.MinNS != 25000000 || okRes.MaxNS != 25000000 || okRes.AvgNS != 25000000 || okRes.P0 != 25000000 || okRes.P50 != 25000000 || okRes.P100 != 25000000 {
		t.Fatalf("Expected populated latency fields for ok raw result, got %+v", okRes)
	}
}

func TestHandleGetResults_EmptyReturnsEmptyJSONArray(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	target := &db.Target{
		Name:              "Empty Results Target",
		Address:           "example.com",
		ProbeType:         "http",
		RetentionPolicies: `[{"window": 0, "retention": 604800}, {"window": 60, "retention": 15768000}]`,
	}
	id, err := database.AddTarget(target)
	if err != nil {
		t.Fatalf("Failed to add target: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	start := now.Add(-1 * time.Hour).Format(time.RFC3339)
	end := now.Format(time.RFC3339)

	// Aggregated empty results
	req := httptest.NewRequest("GET", "/api/results/"+strconv.FormatInt(id, 10)+"?start="+start+"&end="+end, nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("Expected status 200 for empty aggregated results, got %d", rr.Code)
	}
	if got := strings.TrimSpace(rr.Body.String()); got != "[]" {
		t.Fatalf("Expected empty aggregated results to return [], got %q", got)
	}

	// Raw empty results
	req = httptest.NewRequest("GET", "/api/results/"+strconv.FormatInt(id, 10)+"?start="+start+"&end="+end+"&raw=true", nil)
	rr = httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("Expected status 200 for empty raw results, got %d", rr.Code)
	}
	if got := strings.TrimSpace(rr.Body.String()); got != "[]" {
		t.Fatalf("Expected empty raw results to return [], got %q", got)
	}
}

func TestHandleUpdateDashboard(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	t.Run("Returns 404 for non-existent dashboard", func(t *testing.T) {
		req := httptest.NewRequest("PUT", "/api/dashboards/9999", strings.NewReader(`{"Name":"Missing","IsPublic":true}`))
		rr := httptest.NewRecorder()
		s.router.ServeHTTP(rr, req)

		if rr.Code != http.StatusNotFound {
			t.Fatalf("Expected status 404 for non-existent dashboard, got %d: %s", rr.Code, rr.Body.String())
		}
	})

	t.Run("Updating public dashboard without PublicSlug preserves existing slug", func(t *testing.T) {
		dash := &db.Dashboard{Name: "Public Original", IsPublic: true}
		dashID, err := database.AddDashboard(dash)
		if err != nil {
			t.Fatalf("Failed to add dashboard: %v", err)
		}
		origSlug := dash.PublicSlug
		if origSlug == "" {
			t.Fatalf("Expected generated slug on AddDashboard")
		}

		// Update without sending PublicSlug
		req := httptest.NewRequest("PUT", "/api/dashboards/"+strconv.FormatInt(dashID, 10),
			strings.NewReader(`{"Name":"Public Renamed","IsPublic":true}`))
		rr := httptest.NewRecorder()
		s.router.ServeHTTP(rr, req)

		if rr.Code != http.StatusOK {
			t.Fatalf("Expected status 200, got %d: %s", rr.Code, rr.Body.String())
		}
		var updated db.Dashboard
		if err := json.NewDecoder(rr.Body).Decode(&updated); err != nil {
			t.Fatalf("Failed to decode response: %v", err)
		}
		if updated.PublicSlug != origSlug {
			t.Fatalf("Expected PublicSlug %q to be preserved, got %q", origSlug, updated.PublicSlug)
		}

		// Also verify client-supplied PublicSlug is ignored and existing slug preserved
		req2 := httptest.NewRequest("PUT", "/api/dashboards/"+strconv.FormatInt(dashID, 10),
			strings.NewReader(`{"Name":"Public Renamed 2","IsPublic":false,"PublicSlug":"evil-slug"}`))
		rr2 := httptest.NewRecorder()
		s.router.ServeHTTP(rr2, req2)
		if rr2.Code != http.StatusOK {
			t.Fatalf("Expected status 200, got %d: %s", rr2.Code, rr2.Body.String())
		}
		var updated2 db.Dashboard
		if err := json.NewDecoder(rr2.Body).Decode(&updated2); err != nil {
			t.Fatalf("Failed to decode response: %v", err)
		}
		if updated2.PublicSlug != origSlug {
			t.Fatalf("Expected PublicSlug %q to be preserved when disabling public access, got %q", origSlug, updated2.PublicSlug)
		}
	})

	t.Run("Enabling public access generates slug and failed update does not mutate DB", func(t *testing.T) {
		// Create two private dashboards (neither has a slug)
		_, err := database.AddDashboard(&db.Dashboard{Name: "Taken Name", IsPublic: false})
		if err != nil {
			t.Fatalf("Failed to add first dashboard: %v", err)
		}
		dash2ID, err := database.AddDashboard(&db.Dashboard{Name: "Private Two", IsPublic: false})
		if err != nil {
			t.Fatalf("Failed to add second dashboard: %v", err)
		}

		// Attempt update with duplicate name AND IsPublic: true — must fail without mutating slug in DB
		failReq := httptest.NewRequest("PUT", "/api/dashboards/"+strconv.FormatInt(dash2ID, 10),
			strings.NewReader(`{"Name":"Taken Name","IsPublic":true}`))
		failRR := httptest.NewRecorder()
		s.router.ServeHTTP(failRR, failReq)
		if failRR.Code == http.StatusOK {
			t.Fatalf("Expected duplicate name update to fail, got 200")
		}

		afterFail, err := database.GetDashboard(dash2ID)
		if err != nil {
			t.Fatalf("Failed to fetch dashboard after failed update: %v", err)
		}
		if afterFail.PublicSlug != "" {
			t.Fatalf("Expected DB PublicSlug to remain empty after failed update, got %q", afterFail.PublicSlug)
		}
		if afterFail.IsPublic {
			t.Fatalf("Expected DB IsPublic to remain false after failed update")
		}

		// Now succeed with unique name + IsPublic: true
		okReq := httptest.NewRequest("PUT", "/api/dashboards/"+strconv.FormatInt(dash2ID, 10),
			strings.NewReader(`{"Name":"Public Two","IsPublic":true}`))
		okRR := httptest.NewRecorder()
		s.router.ServeHTTP(okRR, okReq)
		if okRR.Code != http.StatusOK {
			t.Fatalf("Expected status 200, got %d: %s", okRR.Code, okRR.Body.String())
		}
		var enabled db.Dashboard
		if err := json.NewDecoder(okRR.Body).Decode(&enabled); err != nil {
			t.Fatalf("Failed to decode response: %v", err)
		}
		if enabled.PublicSlug == "" {
			t.Fatalf("Expected generated PublicSlug when enabling public access")
		}

		afterSuccess, err := database.GetDashboard(dash2ID)
		if err != nil {
			t.Fatalf("Failed to fetch dashboard after successful update: %v", err)
		}
		if afterSuccess.PublicSlug != enabled.PublicSlug || !afterSuccess.IsPublic {
			t.Fatalf("Expected DB to reflect generated slug %q and IsPublic=true, got %+v", enabled.PublicSlug, afterSuccess)
		}
	})
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && s[0:len(substr)] == substr || len(s) > len(substr) && contains(s[1:], substr)
}

func TestTargetDurationValidation(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	// Create a valid baseline target for PUT tests
	createBody := `{"Name":"ValidTarget","Address":"example.com","ProbeType":"http","ProbeInterval":0,"Timeout":0}`
	req := httptest.NewRequest("POST", "/api/targets", strings.NewReader(createBody))
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)
	if rr.Code != http.StatusCreated {
		t.Fatalf("Expected 201 for valid target with default durations, got %d: %s", rr.Code, rr.Body.String())
	}
	var created db.Target
	if err := json.NewDecoder(rr.Body).Decode(&created); err != nil {
		t.Fatalf("Failed to decode created target: %v", err)
	}
	if created.ProbeInterval != 1.0 || created.Timeout != 5.0 {
		t.Fatalf("Expected defaults ProbeInterval=1.0, Timeout=5.0, got %v, %v", created.ProbeInterval, created.Timeout)
	}

	invalidPayloads := []struct {
		name string
		body string
	}{
		{
			name: "sub-millisecond ProbeInterval",
			body: `{"Name":"Bad","Address":"example.com","ProbeType":"http","ProbeInterval":0.0001,"Timeout":5}`,
		},
		{
			name: "negative ProbeInterval",
			body: `{"Name":"Bad","Address":"example.com","ProbeType":"http","ProbeInterval":-1,"Timeout":5}`,
		},
		{
			name: "overflow ProbeInterval",
			body: `{"Name":"Bad","Address":"example.com","ProbeType":"http","ProbeInterval":1e16,"Timeout":5}`,
		},
		{
			name: "sub-millisecond Timeout",
			body: `{"Name":"Bad","Address":"example.com","ProbeType":"http","ProbeInterval":1,"Timeout":0.0001}`,
		},
		{
			name: "negative Timeout",
			body: `{"Name":"Bad","Address":"example.com","ProbeType":"http","ProbeInterval":1,"Timeout":-1}`,
		},
		{
			name: "overflow Timeout",
			body: `{"Name":"Bad","Address":"example.com","ProbeType":"http","ProbeInterval":1,"Timeout":1e16}`,
		},
	}

	updateURL := "/api/targets/" + strconv.FormatInt(created.ID, 10)
	for _, tc := range invalidPayloads {
		t.Run("POST "+tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/api/targets", strings.NewReader(tc.body))
			rr := httptest.NewRecorder()
			s.router.ServeHTTP(rr, req)
			if rr.Code != http.StatusBadRequest {
				t.Errorf("POST %s: expected 400 Bad Request, got %d: %s", tc.name, rr.Code, rr.Body.String())
			}
		})

		t.Run("PUT "+tc.name, func(t *testing.T) {
			req := httptest.NewRequest("PUT", updateURL, strings.NewReader(tc.body))
			rr := httptest.NewRecorder()
			s.router.ServeHTTP(rr, req)
			if rr.Code != http.StatusBadRequest {
				t.Errorf("PUT %s: expected 400 Bad Request, got %d: %s", tc.name, rr.Code, rr.Body.String())
			}
		})
	}

	// Verify NaN and Inf are rejected directly by validateDurationSeconds.
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, err := validateDurationSeconds("probe interval", bad, 1.0); err == nil {
			t.Errorf("Expected validateDurationSeconds to reject %v", bad)
		}
	}
}

func TestHandleDeleteTarget(t *testing.T) {
	database, err := db.New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer database.Close()
	database.SetMaxOpenConns(1)

	sched := scheduler.New(database)
	if err := sched.Start(); err != nil {
		t.Fatalf("Failed to start scheduler: %v", err)
	}
	defer sched.Stop()

	s := New(&config.ServerConfig{HTTPPort: 8080}, database, sched)

	target := &db.Target{
		Name:          "ToDelete",
		Address:       "example.com",
		ProbeType:     "http",
		ProbeInterval: 60,
		Timeout:       5,
	}
	id, err := database.AddTarget(target)
	if err != nil {
		t.Fatalf("AddTarget failed: %v", err)
	}
	target.ID = id
	sched.AddTarget(*target)

	req := httptest.NewRequest("DELETE", "/api/targets/"+strconv.FormatInt(id, 10), nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("Expected 200 deleting existing target, got %d: %s", rr.Code, rr.Body.String())
	}

	if _, err := database.GetTarget(id); err == nil {
		t.Fatalf("Expected target %d to be deleted from database", id)
	}

	// Deleting a non-existent target should still return 200 OK.
	req = httptest.NewRequest("DELETE", "/api/targets/999999", nil)
	rr = httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("Expected 200 deleting non-existent target, got %d: %s", rr.Code, rr.Body.String())
	}
}

func TestTargetRetentionPolicyValidationAndAtomicUpdate(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	// 1. POST /api/targets rejects invalid retention policies
	invalidPostBodies := []struct {
		name string
		body string
	}{
		{
			name: "empty array",
			body: `{"Name":"Bad","Address":"example.com","ProbeType":"http","RetentionPolicies":"[]"}`,
		},
		{
			name: "duplicate windows",
			body: `{"Name":"Bad","Address":"example.com","ProbeType":"http","RetentionPolicies":"[{\"window\":60,\"retention\":3600},{\"window\":60,\"retention\":7200}]"}`,
		},
		{
			name: "negative retention",
			body: `{"Name":"Bad","Address":"example.com","ProbeType":"http","RetentionPolicies":"[{\"window\":60,\"retention\":-10}]"}`,
		},
		{
			name: "raw only without aggregated window",
			body: `{"Name":"Bad","Address":"example.com","ProbeType":"http","RetentionPolicies":"[{\"window\":0,\"retention\":3600}]"}`,
		},
		{
			name: "overflowing retention",
			body: `{"Name":"Bad","Address":"example.com","ProbeType":"http","RetentionPolicies":"[{\"window\":60,\"retention\":9223372037}]"}`,
		},
	}

	for _, tc := range invalidPostBodies {
		t.Run("POST rejects "+tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/api/targets", strings.NewReader(tc.body))
			rr := httptest.NewRecorder()
			s.router.ServeHTTP(rr, req)
			if rr.Code != http.StatusBadRequest {
				t.Errorf("POST %s: expected 400 Bad Request, got %d: %s", tc.name, rr.Code, rr.Body.String())
			}
		})
	}

	// 2. Create a valid target with 0s, 60s, and 300s policies
	initialPolicies := `[{"window":0,"retention":3600},{"window":60,"retention":86400},{"window":300,"retention":604800}]`
	createReqBody, _ := json.Marshal(db.Target{
		Name:              "PolicyTarget",
		Address:           "policy.example",
		ProbeType:         "http",
		ProbeInterval:     1.0,
		Timeout:           5.0,
		RetentionPolicies: initialPolicies,
	})
	req := httptest.NewRequest("POST", "/api/targets", strings.NewReader(string(createReqBody)))
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)
	if rr.Code != http.StatusCreated {
		t.Fatalf("Expected 201 creating valid target, got %d: %s", rr.Code, rr.Body.String())
	}
	var created db.Target
	if err := json.NewDecoder(rr.Body).Decode(&created); err != nil {
		t.Fatalf("Decode created target failed: %v", err)
	}

	// Seed aggregated data for both 60s and 300s windows
	now := time.Now().UTC().Truncate(time.Minute)
	if err := database.AddAggregatedResults([]*db.AggregatedResult{
		{Time: now, TargetID: created.ID, WindowSeconds: 60, TDigestData: []byte{1, 2}},
		{Time: now, TargetID: created.ID, WindowSeconds: 300, TDigestData: []byte{3, 4}},
	}); err != nil {
		t.Fatalf("AddAggregatedResults failed: %v", err)
	}

	updateURL := "/api/targets/" + strconv.FormatInt(created.ID, 10)

	// 3. PUT with omitted RetentionPolicies ("") preserves existing policies AND existing aggregated data
	omitPoliciesBody, _ := json.Marshal(db.Target{
		Name:          "PolicyTargetRenamed",
		Address:       "policy.example",
		ProbeType:     "http",
		ProbeInterval: 2.0,
		Timeout:       5.0,
	})
	req = httptest.NewRequest("PUT", updateURL, strings.NewReader(string(omitPoliciesBody)))
	rr = httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("Expected 200 for PUT with omitted RetentionPolicies, got %d: %s", rr.Code, rr.Body.String())
	}

	stored, err := database.GetTarget(created.ID)
	if err != nil {
		t.Fatalf("GetTarget failed: %v", err)
	}
	if stored.Name != "PolicyTargetRenamed" {
		t.Fatalf("Expected renamed target, got %q", stored.Name)
	}
	if stored.RetentionPolicies != initialPolicies {
		t.Fatalf("Expected existing RetentionPolicies %s to be preserved, got %s", initialPolicies, stored.RetentionPolicies)
	}

	aggs60, _ := database.GetAggregatedResults(created.ID, 60, now.Add(-time.Hour), now.Add(time.Hour))
	aggs300, _ := database.GetAggregatedResults(created.ID, 300, now.Add(-time.Hour), now.Add(time.Hour))
	if len(aggs60) != 1 || len(aggs300) != 1 {
		t.Fatalf("Expected aggregated data preserved when RetentionPolicies omitted, got w60=%d w300=%d", len(aggs60), len(aggs300))
	}

	// 4. PUT with invalid RetentionPolicies ("[]") returns 400 and preserves data
	badUpdateBody, _ := json.Marshal(db.Target{
		Name:              "PolicyTargetRenamed",
		Address:           "policy.example",
		ProbeType:         "http",
		ProbeInterval:     2.0,
		Timeout:           5.0,
		RetentionPolicies: "[]",
	})
	req = httptest.NewRequest("PUT", updateURL, strings.NewReader(string(badUpdateBody)))
	rr = httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("Expected 400 for PUT with empty RetentionPolicies array, got %d: %s", rr.Code, rr.Body.String())
	}

	// 5. PUT removing window 60 deletes ONLY window 60's data while keeping window 300 and updating target
	reducedPolicies := `[{"window":0,"retention":3600},{"window":300,"retention":604800}]`
	removeWindowBody, _ := json.Marshal(db.Target{
		Name:              "PolicyTargetReduced",
		Address:           "policy.example",
		ProbeType:         "http",
		ProbeInterval:     2.0,
		Timeout:           5.0,
		RetentionPolicies: reducedPolicies,
	})
	req = httptest.NewRequest("PUT", updateURL, strings.NewReader(string(removeWindowBody)))
	rr = httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("Expected 200 removing window 60, got %d: %s", rr.Code, rr.Body.String())
	}

	stored, err = database.GetTarget(created.ID)
	if err != nil {
		t.Fatalf("GetTarget after window removal failed: %v", err)
	}
	if stored.Name != "PolicyTargetReduced" || stored.RetentionPolicies != reducedPolicies {
		t.Fatalf("Unexpected target after window removal: %+v", stored)
	}

	aggs60, _ = database.GetAggregatedResults(created.ID, 60, now.Add(-time.Hour), now.Add(time.Hour))
	aggs300, _ = database.GetAggregatedResults(created.ID, 300, now.Add(-time.Hour), now.Add(time.Hour))
	if len(aggs60) != 0 {
		t.Fatalf("Expected window 60 data deleted, got %d rows", len(aggs60))
	}
	if len(aggs300) != 1 {
		t.Fatalf("Expected window 300 data preserved, got %d rows", len(aggs300))
	}
}
