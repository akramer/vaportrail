package db

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGetEarliestRawResultTime(t *testing.T) {
	d, err := New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer d.Close()

	// 1. Add target
	target := &Target{
		Name:      "test",
		Address:   "test",
		ProbeType: "http",
	}
	id, _ := d.AddTarget(target)

	// 2. Add raw results
	now := time.Now().UTC()
	raws := []RawResult{
		{Time: now.Add(-10 * time.Minute), TargetID: id, Latency: 100},
		{Time: now.Add(-5 * time.Minute), TargetID: id, Latency: 100},
	}
	d.AddRawResults(raws)

	// 3. Get Earliest
	earliest, err := d.GetEarliestRawResultTime(id)
	if err != nil {
		t.Fatalf("GetEarliestRawResultTime failed: %v", err)
	}

	// Compare unix timestamp to ignore nanosecond diffs if any
	// SQLite storage might truncate/round depending on format
	if !earliest.Equal(raws[0].Time) {
		// Try fuzzy match? RFC3339 doesn't have nanos usually unless specified.
		// Go time.Time has monotonic clock. Use Equal or check Unix().
		// If driver stores as string, monotonic clock is lost.
		// Let's compare UnixNano or just formatting.
		if earliest.Format(time.RFC3339) != raws[0].Time.Format(time.RFC3339) {
			t.Errorf("Expected earliest %v, got %v", raws[0].Time, earliest)
		}
	}
}

func TestGetLastRollupTime(t *testing.T) {
	d, err := New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer d.Close()

	id, _ := d.AddTarget(&Target{Name: "test", Address: "test", ProbeType: "http"})
	now := time.Now().UTC()

	// Add aggregated result
	agg := &AggregatedResult{
		Time:          now,
		TargetID:      id,
		WindowSeconds: 60,
		TDigestData:   []byte{},
		TimeoutCount:  0,
	}
	d.AddAggregatedResult(agg)

	// Get Last Rollup
	last, err := d.GetLastRollupTime(id, 60)
	if err != nil {
		t.Fatalf("GetLastRollupTime failed: %v", err)
	}

	if last.Format(time.RFC3339) != now.Format(time.RFC3339) {
		t.Errorf("Expected last rollup %v, got %v", now, last)
	}
}

func TestDataStatsTriggers_RawResults(t *testing.T) {
	d, err := New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer d.Close()

	// Verify stats start at 0 (or no row)
	stats, err := d.GetRawStats()
	if err != nil {
		t.Fatalf("GetRawStats failed: %v", err)
	}
	if stats.Count != 0 {
		t.Errorf("Expected initial count 0, got %d", stats.Count)
	}

	// Add target
	id, _ := d.AddTarget(&Target{Name: "test", Address: "test", ProbeType: "http"})
	now := time.Now().UTC()

	// Add raw results and check count increases
	raws := []RawResult{
		{Time: now.Add(-10 * time.Minute), TargetID: id, Latency: 100},
		{Time: now.Add(-5 * time.Minute), TargetID: id, Latency: 200},
		{Time: now.Add(-1 * time.Minute), TargetID: id, Latency: 300},
	}
	if err := d.AddRawResults(raws); err != nil {
		t.Fatalf("AddRawResults failed: %v", err)
	}

	stats, err = d.GetRawStats()
	if err != nil {
		t.Fatalf("GetRawStats failed: %v", err)
	}
	if stats.Count != 3 {
		t.Errorf("Expected count 3 after insert, got %d", stats.Count)
	}
	if stats.TotalBytes != 3*50 {
		t.Errorf("Expected total bytes %d, got %d", 3*50, stats.TotalBytes)
	}

	// Delete raw results and check count decreases
	if err := d.DeleteRawResultsBefore(id, now); err != nil {
		t.Fatalf("DeleteRawResultsBefore failed: %v", err)
	}

	stats, err = d.GetRawStats()
	if err != nil {
		t.Fatalf("GetRawStats failed: %v", err)
	}
	if stats.Count != 0 {
		t.Errorf("Expected count 0 after delete, got %d", stats.Count)
	}
	if stats.TotalBytes != 0 {
		t.Errorf("Expected total bytes 0 after delete, got %d", stats.TotalBytes)
	}
}

func TestDataStatsTriggers_AggregatedResults(t *testing.T) {
	d, err := New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer d.Close()

	// Add target
	id, _ := d.AddTarget(&Target{Name: "TestTarget", Address: "test", ProbeType: "http"})
	now := time.Now().UTC().Truncate(time.Minute)

	// Initially no tdigest stats
	tdStats, err := d.GetTDigestStats()
	if err != nil {
		t.Fatalf("GetTDigestStats failed: %v", err)
	}
	if len(tdStats) != 0 {
		t.Errorf("Expected 0 tdigest stats initially, got %d", len(tdStats))
	}

	// Add aggregated result with known blob size
	blob1 := make([]byte, 100)
	agg1 := &AggregatedResult{
		Time:          now,
		TargetID:      id,
		WindowSeconds: 60,
		TDigestData:   blob1,
		TimeoutCount:  0,
	}
	if err := d.AddAggregatedResult(agg1); err != nil {
		t.Fatalf("AddAggregatedResult failed: %v", err)
	}

	tdStats, err = d.GetTDigestStats()
	if err != nil {
		t.Fatalf("GetTDigestStats failed: %v", err)
	}
	if len(tdStats) != 1 {
		t.Fatalf("Expected 1 tdigest stat, got %d", len(tdStats))
	}
	if tdStats[0].Count != 1 {
		t.Errorf("Expected count 1, got %d", tdStats[0].Count)
	}
	if tdStats[0].TotalBytes != 100 {
		t.Errorf("Expected total bytes 100, got %d", tdStats[0].TotalBytes)
	}
	if tdStats[0].TargetName != "TestTarget" {
		t.Errorf("Expected target name 'TestTarget', got '%s'", tdStats[0].TargetName)
	}
	if tdStats[0].WindowSeconds != 60 {
		t.Errorf("Expected window 60, got %d", tdStats[0].WindowSeconds)
	}

	// Add another aggregated result at different time
	blob2 := make([]byte, 150)
	agg2 := &AggregatedResult{
		Time:          now.Add(time.Minute),
		TargetID:      id,
		WindowSeconds: 60,
		TDigestData:   blob2,
		TimeoutCount:  0,
	}
	if err := d.AddAggregatedResult(agg2); err != nil {
		t.Fatalf("AddAggregatedResult failed: %v", err)
	}

	tdStats, err = d.GetTDigestStats()
	if err != nil {
		t.Fatalf("GetTDigestStats failed: %v", err)
	}
	if len(tdStats) != 1 {
		t.Fatalf("Expected 1 tdigest stat (same target/window), got %d", len(tdStats))
	}
	if tdStats[0].Count != 2 {
		t.Errorf("Expected count 2, got %d", tdStats[0].Count)
	}
	if tdStats[0].TotalBytes != 250 {
		t.Errorf("Expected total bytes 250, got %d", tdStats[0].TotalBytes)
	}

	// Update an aggregated result (UPSERT) - blob size changes
	blob3 := make([]byte, 200)
	agg1Updated := &AggregatedResult{
		Time:          now,
		TargetID:      id,
		WindowSeconds: 60,
		TDigestData:   blob3,
		TimeoutCount:  1,
	}
	if err := d.AddAggregatedResult(agg1Updated); err != nil {
		t.Fatalf("AddAggregatedResult (update) failed: %v", err)
	}

	tdStats, err = d.GetTDigestStats()
	if err != nil {
		t.Fatalf("GetTDigestStats failed: %v", err)
	}
	// Count should still be 2 (upsert, not a new row)
	// Total bytes should be 200 + 150 = 350 (old 100 became 200)
	if tdStats[0].Count != 2 {
		t.Errorf("Expected count 2 after update, got %d", tdStats[0].Count)
	}
	if tdStats[0].TotalBytes != 350 {
		t.Errorf("Expected total bytes 350 after update, got %d", tdStats[0].TotalBytes)
	}

	// Delete aggregated results
	if err := d.DeleteAggregatedResultsByWindow(id, 60); err != nil {
		t.Fatalf("DeleteAggregatedResultsByWindow failed: %v", err)
	}

	tdStats, err = d.GetTDigestStats()
	if err != nil {
		t.Fatalf("GetTDigestStats failed: %v", err)
	}
	// After delete, either the stat is removed or count is 0
	// Our query only returns rows with count > 0 after join, so should be empty
	if len(tdStats) != 0 {
		t.Errorf("Expected 0 tdigest stats after delete, got %d (count=%d)", len(tdStats), tdStats[0].Count)
	}
}

func TestForeignKeysEnabled(t *testing.T) {
	d, err := New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer d.Close()

	var enabled int
	if err := d.QueryRow(`PRAGMA foreign_keys`).Scan(&enabled); err != nil {
		t.Fatalf("PRAGMA foreign_keys failed: %v", err)
	}
	if enabled != 1 {
		t.Fatalf("Expected foreign_keys to be enabled, got %d", enabled)
	}

	if err := d.AddRawResults([]RawResult{{
		Time:     time.Now().UTC(),
		TargetID: 999,
		Latency:  100,
	}}); err == nil {
		t.Fatal("Expected invalid raw result target_id to fail FK validation")
	}
}

func TestDeleteTargetRemovesTimeSeriesAndGraphReferences(t *testing.T) {
	d, err := New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer d.Close()

	targetID, err := d.AddTarget(&Target{Name: "test", Address: "test", ProbeType: "http"})
	if err != nil {
		t.Fatalf("AddTarget failed: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	if err := d.AddResult(&Result{Time: now, TargetID: targetID, TimeoutCount: 1, TDigestData: []byte{1}}); err != nil {
		t.Fatalf("AddResult failed: %v", err)
	}
	if err := d.AddRawResults([]RawResult{{Time: now, TargetID: targetID, Latency: 12.3}}); err != nil {
		t.Fatalf("AddRawResults failed: %v", err)
	}
	if err := d.AddAggregatedResult(&AggregatedResult{
		Time:          now,
		TargetID:      targetID,
		WindowSeconds: 60,
		TDigestData:   []byte{1, 2, 3},
		TimeoutCount:  0,
	}); err != nil {
		t.Fatalf("AddAggregatedResult failed: %v", err)
	}

	dashboardID, err := d.AddDashboard(&Dashboard{Name: "dash"})
	if err != nil {
		t.Fatalf("AddDashboard failed: %v", err)
	}
	graphID, err := d.AddDashboardGraph(&DashboardGraph{DashboardID: dashboardID, Title: "graph"})
	if err != nil {
		t.Fatalf("AddDashboardGraph failed: %v", err)
	}
	if err := d.SetGraphTargets(graphID, []int64{targetID}); err != nil {
		t.Fatalf("SetGraphTargets failed: %v", err)
	}

	if err := d.DeleteTarget(targetID); err != nil {
		t.Fatalf("DeleteTarget failed: %v", err)
	}

	for _, tc := range []struct {
		name  string
		query string
	}{
		{"results", `SELECT COUNT(*) FROM results WHERE target_id = ?`},
		{"raw_results", `SELECT COUNT(*) FROM raw_results WHERE target_id = ?`},
		{"aggregated_results", `SELECT COUNT(*) FROM aggregated_results WHERE target_id = ?`},
		{"dashboard_graph_targets", `SELECT COUNT(*) FROM dashboard_graph_targets WHERE target_id = ?`},
	} {
		var count int
		if err := d.QueryRow(tc.query, targetID).Scan(&count); err != nil {
			t.Fatalf("Count %s failed: %v", tc.name, err)
		}
		if count != 0 {
			t.Fatalf("Expected %s rows to be deleted, got %d", tc.name, count)
		}
	}

	rawStats, err := d.GetRawStats()
	if err != nil {
		t.Fatalf("GetRawStats failed: %v", err)
	}
	if rawStats.Count != 0 || rawStats.TotalBytes != 0 {
		t.Fatalf("Expected raw stats to be zero, got count=%d bytes=%d", rawStats.Count, rawStats.TotalBytes)
	}

	tdStats, err := d.GetTDigestStats()
	if err != nil {
		t.Fatalf("GetTDigestStats failed: %v", err)
	}
	if len(tdStats) != 0 {
		t.Fatalf("Expected tdigest stats to be empty, got %d rows", len(tdStats))
	}
}

func TestDeleteOrphanedDataReportsAndDeletesOnlyOrphans(t *testing.T) {
	d, err := New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer d.Close()
	d.SetMaxOpenConns(1)

	targetID, err := d.AddTarget(&Target{Name: "test", Address: "test", ProbeType: "http"})
	if err != nil {
		t.Fatalf("AddTarget failed: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)

	if err := d.AddRawResults([]RawResult{{Time: now, TargetID: targetID, Latency: 10}}); err != nil {
		t.Fatalf("AddRawResults valid row failed: %v", err)
	}
	if err := d.AddAggregatedResult(&AggregatedResult{
		Time:          now,
		TargetID:      targetID,
		WindowSeconds: 60,
		TDigestData:   []byte{1, 2, 3},
	}); err != nil {
		t.Fatalf("AddAggregatedResult valid row failed: %v", err)
	}

	if _, err := d.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatalf("Disable foreign keys failed: %v", err)
	}
	if _, err := d.Exec(`INSERT INTO raw_results (time, target_id, latency) VALUES (?, ?, ?)`, now, int64(999), 20); err != nil {
		t.Fatalf("Insert orphaned raw row failed: %v", err)
	}
	if _, err := d.Exec(`INSERT INTO raw_results (time, target_id, latency) VALUES (?, ?, ?)`, now.Add(time.Second), int64(999), 30); err != nil {
		t.Fatalf("Insert second orphaned raw row failed: %v", err)
	}
	if _, err := d.Exec(`INSERT INTO aggregated_results (time, target_id, window_seconds, tdigest_data, timeout_count) VALUES (?, ?, ?, ?, ?)`, now, int64(999), 60, []byte{1, 2, 3, 4}, 0); err != nil {
		t.Fatalf("Insert orphaned aggregated row failed: %v", err)
	}
	if _, err := d.Exec(`INSERT INTO aggregated_results (time, target_id, window_seconds, tdigest_data, timeout_count) VALUES (?, ?, ?, ?, ?)`, now, int64(1000), 300, []byte{1, 2}, 0); err != nil {
		t.Fatalf("Insert second orphaned aggregated row failed: %v", err)
	}
	if _, err := d.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		t.Fatalf("Enable foreign keys failed: %v", err)
	}

	report, err := d.DeleteOrphanedData()
	if err != nil {
		t.Fatalf("DeleteOrphanedData failed: %v", err)
	}

	if report.RawRowsDeleted != 2 {
		t.Fatalf("Expected 2 orphaned raw rows deleted, got %d", report.RawRowsDeleted)
	}
	if report.AggregatedRowsDeleted != 2 {
		t.Fatalf("Expected 2 orphaned aggregated rows deleted, got %d", report.AggregatedRowsDeleted)
	}
	if len(report.RawData) != 1 || report.RawData[0].TargetID != 999 || report.RawData[0].Count != 2 {
		t.Fatalf("Unexpected raw orphan report: %+v", report.RawData)
	}
	if len(report.AggregatedData) != 2 {
		t.Fatalf("Expected 2 aggregated orphan groups, got %+v", report.AggregatedData)
	}

	for _, tc := range []struct {
		name  string
		query string
		want  int
	}{
		{"valid raw rows", `SELECT COUNT(*) FROM raw_results WHERE target_id = ?`, 1},
		{"valid aggregated rows", `SELECT COUNT(*) FROM aggregated_results WHERE target_id = ?`, 1},
	} {
		var count int
		if err := d.QueryRow(tc.query, targetID).Scan(&count); err != nil {
			t.Fatalf("Count %s failed: %v", tc.name, err)
		}
		if count != tc.want {
			t.Fatalf("Expected %s count %d, got %d", tc.name, tc.want, count)
		}
	}

	for _, tc := range []struct {
		name  string
		query string
	}{
		{"orphaned raw rows", `SELECT COUNT(*) FROM raw_results WHERE target_id NOT IN (SELECT id FROM targets)`},
		{"orphaned aggregated rows", `SELECT COUNT(*) FROM aggregated_results WHERE target_id NOT IN (SELECT id FROM targets)`},
	} {
		var count int
		if err := d.QueryRow(tc.query).Scan(&count); err != nil {
			t.Fatalf("Count %s failed: %v", tc.name, err)
		}
		if count != 0 {
			t.Fatalf("Expected %s to be deleted, got %d", tc.name, count)
		}
	}
}

func TestDeleteDashboardCascadesGraphsAndTargets(t *testing.T) {
	d, err := New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer d.Close()

	targetID, err := d.AddTarget(&Target{Name: "test", Address: "test", ProbeType: "http"})
	if err != nil {
		t.Fatalf("AddTarget failed: %v", err)
	}
	dashboardID, err := d.AddDashboard(&Dashboard{Name: "dash"})
	if err != nil {
		t.Fatalf("AddDashboard failed: %v", err)
	}
	graphID, err := d.AddDashboardGraph(&DashboardGraph{DashboardID: dashboardID, Title: "graph"})
	if err != nil {
		t.Fatalf("AddDashboardGraph failed: %v", err)
	}
	if err := d.SetGraphTargets(graphID, []int64{targetID}); err != nil {
		t.Fatalf("SetGraphTargets failed: %v", err)
	}

	if err := d.DeleteDashboard(dashboardID); err != nil {
		t.Fatalf("DeleteDashboard failed: %v", err)
	}

	for _, tc := range []struct {
		name  string
		query string
		arg   int64
	}{
		{"dashboard_graphs", `SELECT COUNT(*) FROM dashboard_graphs WHERE dashboard_id = ?`, dashboardID},
		{"dashboard_graph_targets", `SELECT COUNT(*) FROM dashboard_graph_targets WHERE graph_id = ?`, graphID},
	} {
		var count int
		if err := d.QueryRow(tc.query, tc.arg).Scan(&count); err != nil {
			t.Fatalf("Count %s failed: %v", tc.name, err)
		}
		if count != 0 {
			t.Fatalf("Expected %s rows to be deleted, got %d", tc.name, count)
		}
	}
}

func TestDashboardGraphMutationsRequireMatchingDashboard(t *testing.T) {
	d, err := New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer d.Close()

	dashboardAID, err := d.AddDashboard(&Dashboard{Name: "dash-a"})
	if err != nil {
		t.Fatalf("AddDashboard A failed: %v", err)
	}
	dashboardBID, err := d.AddDashboard(&Dashboard{Name: "dash-b"})
	if err != nil {
		t.Fatalf("AddDashboard B failed: %v", err)
	}
	graphID, err := d.AddDashboardGraph(&DashboardGraph{DashboardID: dashboardBID, Title: "original", Position: 1})
	if err != nil {
		t.Fatalf("AddDashboardGraph failed: %v", err)
	}

	err = d.UpdateDashboardGraph(&DashboardGraph{
		ID:          graphID,
		DashboardID: dashboardAID,
		Title:       "wrong dashboard",
		Position:    2,
	})
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("Expected dashboard mismatch update to return sql.ErrNoRows, got %v", err)
	}

	var title string
	var position int
	if err := d.QueryRow(`SELECT title, position FROM dashboard_graphs WHERE id = ? AND dashboard_id = ?`, graphID, dashboardBID).Scan(&title, &position); err != nil {
		t.Fatalf("Failed to read graph after update: %v", err)
	}
	if title != "original" || position != 1 {
		t.Fatalf("Graph changed after dashboard mismatch update: title=%q position=%d", title, position)
	}

	if err := d.DeleteDashboardGraph(graphID, dashboardAID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("Expected dashboard mismatch delete to return sql.ErrNoRows, got %v", err)
	}

	var count int
	if err := d.QueryRow(`SELECT COUNT(*) FROM dashboard_graphs WHERE id = ? AND dashboard_id = ?`, graphID, dashboardBID).Scan(&count); err != nil {
		t.Fatalf("Failed to count graph after delete: %v", err)
	}
	if count != 1 {
		t.Fatalf("Expected graph to remain after dashboard mismatch delete, got %d graphs", count)
	}
}

func TestGetStatsFromDataStats(t *testing.T) {
	d, err := New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer d.Close()

	// Add target
	id, _ := d.AddTarget(&Target{Name: "StatsTest", Address: "test", ProbeType: "http"})
	now := time.Now().UTC()

	// Add some raw results
	raws := make([]RawResult, 100)
	for i := 0; i < 100; i++ {
		raws[i] = RawResult{
			Time:     now.Add(time.Duration(i) * time.Second),
			TargetID: id,
			Latency:  float64(i * 1000000), // ns
		}
	}
	if err := d.AddRawResults(raws); err != nil {
		t.Fatalf("AddRawResults failed: %v", err)
	}

	// Add some aggregated results with different windows
	for i := 0; i < 10; i++ {
		blob := make([]byte, 50+i*10)
		agg := &AggregatedResult{
			Time:          now.Add(time.Duration(i) * time.Minute),
			TargetID:      id,
			WindowSeconds: 60,
			TDigestData:   blob,
		}
		d.AddAggregatedResult(agg)
	}

	for i := 0; i < 5; i++ {
		blob := make([]byte, 100+i*20)
		agg := &AggregatedResult{
			Time:          now.Add(time.Duration(i) * time.Hour),
			TargetID:      id,
			WindowSeconds: 3600,
			TDigestData:   blob,
		}
		d.AddAggregatedResult(agg)
	}

	// Verify GetRawStats
	rawStats, err := d.GetRawStats()
	if err != nil {
		t.Fatalf("GetRawStats failed: %v", err)
	}
	if rawStats.Count != 100 {
		t.Errorf("Expected raw count 100, got %d", rawStats.Count)
	}
	if rawStats.TotalBytes != 100*50 {
		t.Errorf("Expected raw total bytes %d, got %d", 100*50, rawStats.TotalBytes)
	}

	// Verify GetTDigestStats
	tdStats, err := d.GetTDigestStats()
	if err != nil {
		t.Fatalf("GetTDigestStats failed: %v", err)
	}
	if len(tdStats) != 2 {
		t.Fatalf("Expected 2 tdigest stats (2 windows), got %d", len(tdStats))
	}

	// Find the 60s window stat
	var stat60, stat3600 *TDigestStat
	for i := range tdStats {
		if tdStats[i].WindowSeconds == 60 {
			stat60 = &tdStats[i]
		} else if tdStats[i].WindowSeconds == 3600 {
			stat3600 = &tdStats[i]
		}
	}

	if stat60 == nil {
		t.Fatal("60s window stat not found")
	}
	if stat60.Count != 10 {
		t.Errorf("Expected 60s window count 10, got %d", stat60.Count)
	}
	// Sum of 50+i*10 for i=0..9 = 50*10 + 10*(0+1+2+...+9) = 500 + 10*45 = 950
	if stat60.TotalBytes != 950 {
		t.Errorf("Expected 60s window total bytes 950, got %d", stat60.TotalBytes)
	}

	if stat3600 == nil {
		t.Fatal("3600s window stat not found")
	}
	if stat3600.Count != 5 {
		t.Errorf("Expected 3600s window count 5, got %d", stat3600.Count)
	}
	// Sum of 100+i*20 for i=0..4 = 100*5 + 20*(0+1+2+3+4) = 500 + 20*10 = 700
	if stat3600.TotalBytes != 700 {
		t.Errorf("Expected 3600s window total bytes 700, got %d", stat3600.TotalBytes)
	}
}

func TestTDigestStats_EstimatedTotalBytes(t *testing.T) {
	d, err := New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer d.Close()

	// Add target with retention policies
	// Window 60s with 6 months (15768000s) retention
	// Window 3600s with 10 years (315360000s) retention
	retentionPolicies := `[{"window":60,"retention":15768000},{"window":3600,"retention":315360000}]`
	target := &Target{
		Name:              "RetentionTest",
		Address:           "test",
		ProbeType:         "http",
		RetentionPolicies: retentionPolicies,
	}
	id, err := d.AddTarget(target)
	if err != nil {
		t.Fatalf("AddTarget failed: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Minute)

	// Add aggregated results for 60s window with 100 byte blobs
	for i := 0; i < 10; i++ {
		blob := make([]byte, 100)
		agg := &AggregatedResult{
			Time:          now.Add(time.Duration(i) * time.Minute),
			TargetID:      id,
			WindowSeconds: 60,
			TDigestData:   blob,
		}
		d.AddAggregatedResult(agg)
	}

	// Add aggregated results for 3600s window with 200 byte blobs
	for i := 0; i < 5; i++ {
		blob := make([]byte, 200)
		agg := &AggregatedResult{
			Time:          now.Add(time.Duration(i) * time.Hour),
			TargetID:      id,
			WindowSeconds: 3600,
			TDigestData:   blob,
		}
		d.AddAggregatedResult(agg)
	}

	// Verify GetTDigestStats returns correct estimate
	tdStats, err := d.GetTDigestStats()
	if err != nil {
		t.Fatalf("GetTDigestStats failed: %v", err)
	}
	if len(tdStats) != 2 {
		t.Fatalf("Expected 2 tdigest stats, got %d", len(tdStats))
	}

	// Find the stats by window
	var stat60, stat3600 *TDigestStat
	for i := range tdStats {
		if tdStats[i].WindowSeconds == 60 {
			stat60 = &tdStats[i]
		} else if tdStats[i].WindowSeconds == 3600 {
			stat3600 = &tdStats[i]
		}
	}

	// Verify 60s window stats
	if stat60 == nil {
		t.Fatal("60s window stat not found")
	}
	if stat60.TargetID != id {
		t.Errorf("Expected TargetID %d, got %d", id, stat60.TargetID)
	}
	if stat60.RetentionSeconds != 15768000 {
		t.Errorf("Expected RetentionSeconds 15768000 (6 months), got %d", stat60.RetentionSeconds)
	}
	if stat60.AvgBytes != 100 {
		t.Errorf("Expected AvgBytes 100, got %f", stat60.AvgBytes)
	}
	// EstimatedTotalBytes = (15768000 / 60) * 100 = 262800 * 100 = 26280000
	expectedEstimate60 := int64(26280000)
	if stat60.EstimatedTotalBytes != expectedEstimate60 {
		t.Errorf("Expected EstimatedTotalBytes %d, got %d", expectedEstimate60, stat60.EstimatedTotalBytes)
	}

	// Verify 3600s window stats
	if stat3600 == nil {
		t.Fatal("3600s window stat not found")
	}
	if stat3600.TargetID != id {
		t.Errorf("Expected TargetID %d, got %d", id, stat3600.TargetID)
	}
	if stat3600.RetentionSeconds != 315360000 {
		t.Errorf("Expected RetentionSeconds 315360000 (10 years), got %d", stat3600.RetentionSeconds)
	}
	if stat3600.AvgBytes != 200 {
		t.Errorf("Expected AvgBytes 200, got %f", stat3600.AvgBytes)
	}
	// EstimatedTotalBytes = (315360000 / 3600) * 200 = 87600 * 200 = 17520000
	expectedEstimate3600 := int64(17520000)
	if stat3600.EstimatedTotalBytes != expectedEstimate3600 {
		t.Errorf("Expected EstimatedTotalBytes %d, got %d", expectedEstimate3600, stat3600.EstimatedTotalBytes)
	}
}

func TestGetDashboardGraphsSingleConnMemoryDB(t *testing.T) {
	d, err := New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer d.Close()
	d.SetMaxOpenConns(1)

	target1ID, err := d.AddTarget(&Target{Name: "alpha", Address: "alpha.example", ProbeType: "http"})
	if err != nil {
		t.Fatalf("AddTarget alpha failed: %v", err)
	}
	target2ID, err := d.AddTarget(&Target{Name: "beta", Address: "beta.example", ProbeType: "http"})
	if err != nil {
		t.Fatalf("AddTarget beta failed: %v", err)
	}

	dashID, err := d.AddDashboard(&Dashboard{Name: "single-conn-dash"})
	if err != nil {
		t.Fatalf("AddDashboard failed: %v", err)
	}
	graph1ID, err := d.AddDashboardGraph(&DashboardGraph{DashboardID: dashID, Title: "g1", Position: 0})
	if err != nil {
		t.Fatalf("AddDashboardGraph g1 failed: %v", err)
	}
	graph2ID, err := d.AddDashboardGraph(&DashboardGraph{DashboardID: dashID, Title: "g2", Position: 1})
	if err != nil {
		t.Fatalf("AddDashboardGraph g2 failed: %v", err)
	}
	if err := d.SetGraphTargets(graph1ID, []int64{target1ID}); err != nil {
		t.Fatalf("SetGraphTargets g1 failed: %v", err)
	}
	if err := d.SetGraphTargets(graph2ID, []int64{target1ID, target2ID}); err != nil {
		t.Fatalf("SetGraphTargets g2 failed: %v", err)
	}

	done := make(chan struct{})
	var graphs []DashboardGraph
	var getErr error
	go func() {
		defer close(done)
		graphs, getErr = d.GetDashboardGraphs(dashID)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("GetDashboardGraphs deadlocked with SetMaxOpenConns(1)")
	}

	if getErr != nil {
		t.Fatalf("GetDashboardGraphs failed: %v", getErr)
	}
	if len(graphs) != 2 {
		t.Fatalf("Expected 2 graphs, got %d", len(graphs))
	}
	if len(graphs[0].TargetIDs) != 1 || graphs[0].TargetIDs[0] != target1ID || graphs[0].TargetNames[target1ID] != "alpha" {
		t.Fatalf("Unexpected targets for graph 1: %+v", graphs[0])
	}
	if len(graphs[1].TargetIDs) != 2 || graphs[1].TargetNames[target1ID] != "alpha" || graphs[1].TargetNames[target2ID] != "beta" {
		t.Fatalf("Unexpected targets for graph 2: %+v", graphs[1])
	}
}

func TestFileBackedDBEnablesWALAndBusyTimeout(t *testing.T) {
	tmpPath := filepath.Join(t.TempDir(), "test.db")
	d, err := New(tmpPath)
	if err != nil {
		t.Fatalf("Failed to create file-backed db: %v", err)
	}
	defer d.Close()

	var journalMode string
	if err := d.QueryRow(`PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		t.Fatalf("PRAGMA journal_mode failed: %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("Expected WAL journal_mode, got %q", journalMode)
	}

	var busyTimeout int
	if err := d.QueryRow(`PRAGMA busy_timeout`).Scan(&busyTimeout); err != nil {
		t.Fatalf("PRAGMA busy_timeout failed: %v", err)
	}
	if busyTimeout != 5000 {
		t.Fatalf("Expected busy_timeout 5000, got %d", busyTimeout)
	}
}

func TestDeleteOrphanedRowIDChunkOnceProtectsLiveTargetRows(t *testing.T) {
	d, err := New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer d.Close()
	d.SetMaxOpenConns(1)

	liveTargetID, err := d.AddTarget(&Target{Name: "live", Address: "live.example", ProbeType: "http"})
	if err != nil {
		t.Fatalf("AddTarget failed: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)

	if err := d.AddRawResults([]RawResult{{Time: now, TargetID: liveTargetID, Latency: 42}}); err != nil {
		t.Fatalf("AddRawResults failed: %v", err)
	}
	if err := d.AddAggregatedResult(&AggregatedResult{
		Time:          now,
		TargetID:      liveTargetID,
		WindowSeconds: 60,
		TDigestData:   []byte{1, 2, 3},
	}); err != nil {
		t.Fatalf("AddAggregatedResult failed: %v", err)
	}

	// Insert orphaned rows alongside live rows.
	if _, err := d.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatalf("Disable foreign keys failed: %v", err)
	}
	if _, err := d.Exec(`INSERT INTO raw_results (time, target_id, latency) VALUES (?, ?, ?)`, now, int64(999), 10); err != nil {
		t.Fatalf("Insert orphan raw failed: %v", err)
	}
	if _, err := d.Exec(`INSERT INTO aggregated_results (time, target_id, window_seconds, tdigest_data, timeout_count) VALUES (?, ?, ?, ?, ?)`, now, int64(999), 60, []byte{4, 5}, 0); err != nil {
		t.Fatalf("Insert orphan agg failed: %v", err)
	}
	if _, err := d.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		t.Fatalf("Enable foreign keys failed: %v", err)
	}

	var liveRawRowID, orphanRawRowID int64
	if err := d.QueryRow(`SELECT rowid FROM raw_results WHERE target_id = ?`, liveTargetID).Scan(&liveRawRowID); err != nil {
		t.Fatalf("Query live raw rowid failed: %v", err)
	}
	if err := d.QueryRow(`SELECT rowid FROM raw_results WHERE target_id = ?`, int64(999)).Scan(&orphanRawRowID); err != nil {
		t.Fatalf("Query orphan raw rowid failed: %v", err)
	}

	var liveAggRowID, orphanAggRowID int64
	if err := d.QueryRow(`SELECT rowid FROM aggregated_results WHERE target_id = ?`, liveTargetID).Scan(&liveAggRowID); err != nil {
		t.Fatalf("Query live agg rowid failed: %v", err)
	}
	if err := d.QueryRow(`SELECT rowid FROM aggregated_results WHERE target_id = ?`, int64(999)).Scan(&orphanAggRowID); err != nil {
		t.Fatalf("Query orphan agg rowid failed: %v", err)
	}

	ctx := context.Background()
	conn, err := d.Conn(ctx)
	if err != nil {
		t.Fatalf("Conn failed: %v", err)
	}
	defer conn.Close()

	// Pass BOTH live and orphaned rowids; only the orphaned row may be deleted.
	rawDeleted, err := deleteOrphanedRowIDChunkOnce(ctx, conn, "raw_results", []int64{liveRawRowID, orphanRawRowID})
	if err != nil {
		t.Fatalf("deleteOrphanedRowIDChunkOnce(raw_results) failed: %v", err)
	}
	if rawDeleted != 1 {
		t.Fatalf("Expected 1 orphaned raw row deleted, got %d", rawDeleted)
	}

	aggDeleted, err := deleteOrphanedRowIDChunkOnce(ctx, conn, "aggregated_results", []int64{liveAggRowID, orphanAggRowID})
	if err != nil {
		t.Fatalf("deleteOrphanedRowIDChunkOnce(aggregated_results) failed: %v", err)
	}
	if aggDeleted != 1 {
		t.Fatalf("Expected 1 orphaned aggregated row deleted, got %d", aggDeleted)
	}

	// Pass only the live rowids; nothing may be deleted.
	rawDeletedAgain, err := deleteOrphanedRowIDChunkOnce(ctx, conn, "raw_results", []int64{liveRawRowID})
	if err != nil {
		t.Fatalf("deleteOrphanedRowIDChunkOnce(raw_results live-only) failed: %v", err)
	}
	if rawDeletedAgain != 0 {
		t.Fatalf("Expected 0 live raw rows deleted, got %d", rawDeletedAgain)
	}

	var liveRawCount, liveAggCount int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM raw_results WHERE target_id = ?`, liveTargetID).Scan(&liveRawCount); err != nil {
		t.Fatalf("Count live raw rows failed: %v", err)
	}
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM aggregated_results WHERE target_id = ?`, liveTargetID).Scan(&liveAggCount); err != nil {
		t.Fatalf("Count live agg rows failed: %v", err)
	}
	if liveRawCount != 1 || liveAggCount != 1 {
		t.Fatalf("Expected live rows to remain intact, got raw=%d agg=%d", liveRawCount, liveAggCount)
	}
}

func TestUTCTimestampNormalizationAcrossTimezones(t *testing.T) {
	d, err := New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer d.Close()

	targetID, err := d.AddTarget(&Target{Name: "tz-test", Address: "tz.example", ProbeType: "http"})
	if err != nil {
		t.Fatalf("AddTarget failed: %v", err)
	}

	utcPlus8 := time.FixedZone("UTC+8", 8*3600)
	utcMinus8 := time.FixedZone("UTC-8", -8*3600)

	// Base instant: 2025-06-15 10:00:00 UTC.
	// In UTC+8 this is 18:00:00+08:00; in UTC-8 this is 02:00:00-08:00.
	baseUTC := time.Date(2025, 6, 15, 10, 0, 0, 0, time.UTC)
	tOld := baseUTC.Add(-2 * time.Hour)    // 08:00 UTC
	tMid := baseUTC.Add(-30 * time.Minute) // 09:30 UTC
	tNew := baseUTC.Add(30 * time.Minute)  // 10:30 UTC

	// Store rows in UTC (and also test one stored with a non-UTC zone to confirm insert normalization).
	if err := d.AddRawResults([]RawResult{
		{Time: tOld, TargetID: targetID, Latency: 10},
		{Time: tMid.In(utcMinus8), TargetID: targetID, Latency: 20},
		{Time: tNew, TargetID: targetID, Latency: 30},
	}); err != nil {
		t.Fatalf("AddRawResults failed: %v", err)
	}

	if err := d.AddAggregatedResults([]*AggregatedResult{
		{Time: tOld, TargetID: targetID, WindowSeconds: 60, TDigestData: []byte{1}},
		{Time: tMid.In(utcPlus8), TargetID: targetID, WindowSeconds: 60, TDigestData: []byte{2}},
		{Time: tNew, TargetID: targetID, WindowSeconds: 60, TDigestData: []byte{3}},
	}); err != nil {
		t.Fatalf("AddAggregatedResults failed: %v", err)
	}

	// Query range [09:00 UTC, 10:00 UTC) expressed in UTC+8 and UTC-8.
	// Without UTC normalization, lexical string comparison fails badly across offsets.
	rangeStartUTC := baseUTC.Add(-1 * time.Hour) // 09:00 UTC
	rangeEndUTC := baseUTC                       // 10:00 UTC

	for _, tc := range []struct {
		name  string
		start time.Time
		end   time.Time
	}{
		{"UTC+8 bounds", rangeStartUTC.In(utcPlus8), rangeEndUTC.In(utcPlus8)},
		{"UTC-8 bounds", rangeStartUTC.In(utcMinus8), rangeEndUTC.In(utcMinus8)},
		{"mixed bounds", rangeStartUTC.In(utcMinus8), rangeEndUTC.In(utcPlus8)},
	} {
		raws, err := d.GetRawResults(targetID, tc.start, tc.end, 100)
		if err != nil {
			t.Fatalf("GetRawResults (%s) failed: %v", tc.name, err)
		}
		if len(raws) != 1 || !raws[0].Time.Equal(tMid) {
			t.Fatalf("GetRawResults (%s): expected only tMid (%v), got %+v", tc.name, tMid, raws)
		}

		aggs, err := d.GetAggregatedResults(targetID, 60, tc.start, tc.end)
		if err != nil {
			t.Fatalf("GetAggregatedResults (%s) failed: %v", tc.name, err)
		}
		if len(aggs) != 1 || !aggs[0].Time.Equal(tMid) {
			t.Fatalf("GetAggregatedResults (%s): expected only tMid (%v), got %+v", tc.name, tMid, aggs)
		}
	}

	// Delete before 09:00 UTC using a UTC+8 cutoff (17:00:00+08:00).
	// Without UTC normalization, 09:30Z and 10:30Z would lexically compare < "17:00:00+08:00" and be deleted!
	cutoffPlus8 := baseUTC.Add(-1 * time.Hour).In(utcPlus8)
	if err := d.DeleteRawResultsBefore(targetID, cutoffPlus8); err != nil {
		t.Fatalf("DeleteRawResultsBefore (UTC+8) failed: %v", err)
	}
	if err := d.DeleteAggregatedResultsBefore(targetID, 60, cutoffPlus8); err != nil {
		t.Fatalf("DeleteAggregatedResultsBefore (UTC+8) failed: %v", err)
	}

	rawsAfterPlus8, err := d.GetRawResults(targetID, baseUTC.Add(-24*time.Hour), baseUTC.Add(24*time.Hour), 100)
	if err != nil {
		t.Fatalf("GetRawResults after UTC+8 delete failed: %v", err)
	}
	if len(rawsAfterPlus8) != 2 || !rawsAfterPlus8[0].Time.Equal(tMid) || !rawsAfterPlus8[1].Time.Equal(tNew) {
		t.Fatalf("Expected tMid and tNew raw rows to remain after UTC+8 cutoff, got %+v", rawsAfterPlus8)
	}

	aggsAfterPlus8, err := d.GetAggregatedResults(targetID, 60, baseUTC.Add(-24*time.Hour), baseUTC.Add(24*time.Hour))
	if err != nil {
		t.Fatalf("GetAggregatedResults after UTC+8 delete failed: %v", err)
	}
	if len(aggsAfterPlus8) != 2 || !aggsAfterPlus8[0].Time.Equal(tMid) || !aggsAfterPlus8[1].Time.Equal(tNew) {
		t.Fatalf("Expected tMid and tNew agg rows to remain after UTC+8 cutoff, got %+v", aggsAfterPlus8)
	}

	// Delete before 10:00 UTC using a UTC-8 cutoff (02:00:00-08:00).
	// Without UTC normalization, 09:30Z would lexically compare > "02:00:00-08:00" and fail to be deleted!
	cutoffMinus8 := baseUTC.In(utcMinus8)
	if err := d.DeleteRawResultsBefore(targetID, cutoffMinus8); err != nil {
		t.Fatalf("DeleteRawResultsBefore (UTC-8) failed: %v", err)
	}
	if err := d.DeleteAggregatedResultsBefore(targetID, 60, cutoffMinus8); err != nil {
		t.Fatalf("DeleteAggregatedResultsBefore (UTC-8) failed: %v", err)
	}

	rawsAfterMinus8, err := d.GetRawResults(targetID, baseUTC.Add(-24*time.Hour), baseUTC.Add(24*time.Hour), 100)
	if err != nil {
		t.Fatalf("GetRawResults after UTC-8 delete failed: %v", err)
	}
	if len(rawsAfterMinus8) != 1 || !rawsAfterMinus8[0].Time.Equal(tNew) {
		t.Fatalf("Expected only tNew raw row to remain after UTC-8 cutoff, got %+v", rawsAfterMinus8)
	}

	aggsAfterMinus8, err := d.GetAggregatedResults(targetID, 60, baseUTC.Add(-24*time.Hour), baseUTC.Add(24*time.Hour))
	if err != nil {
		t.Fatalf("GetAggregatedResults after UTC-8 delete failed: %v", err)
	}
	if len(aggsAfterMinus8) != 1 || !aggsAfterMinus8[0].Time.Equal(tNew) {
		t.Fatalf("Expected only tNew agg row to remain after UTC-8 cutoff, got %+v", aggsAfterMinus8)
	}
}

func TestUpdateTargetAndDeleteWindows(t *testing.T) {
	d, err := New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer d.Close()

	initialPolicies := `[{"window":0,"retention":3600},{"window":60,"retention":86400},{"window":300,"retention":604800}]`
	target := &Target{
		Name:              "AtomicTarget",
		Address:           "atomic.example",
		ProbeType:         "http",
		ProbeInterval:     1.0,
		Timeout:           5.0,
		RetentionPolicies: initialPolicies,
	}
	id, err := d.AddTarget(target)
	if err != nil {
		t.Fatalf("AddTarget failed: %v", err)
	}
	target.ID = id

	now := time.Now().UTC().Truncate(time.Minute)
	if err := d.AddRawResults([]RawResult{{Time: now, TargetID: id, Latency: 15}}); err != nil {
		t.Fatalf("AddRawResults failed: %v", err)
	}
	if err := d.AddAggregatedResults([]*AggregatedResult{
		{Time: now, TargetID: id, WindowSeconds: 60, TDigestData: []byte{1}},
		{Time: now, TargetID: id, WindowSeconds: 300, TDigestData: []byte{2}},
	}); err != nil {
		t.Fatalf("AddAggregatedResults failed: %v", err)
	}

	// Simulate an update failure via trigger and verify atomic rollback preserves window 60 data.
	if _, err := d.Exec(`CREATE TRIGGER fail_target_update BEFORE UPDATE ON targets BEGIN SELECT RAISE(ABORT, 'simulated failure'); END;`); err != nil {
		t.Fatalf("Create trigger failed: %v", err)
	}
	updatedPolicies := `[{"window":0,"retention":3600},{"window":300,"retention":604800}]`
	updatedTarget := *target
	updatedTarget.Name = "RenamedTarget"
	updatedTarget.RetentionPolicies = updatedPolicies
	if err := d.UpdateTargetAndDeleteWindows(&updatedTarget, []int{60}); err == nil {
		t.Fatal("Expected UpdateTargetAndDeleteWindows to fail with trigger active")
	}

	aggs60AfterFail, err := d.GetAggregatedResults(id, 60, now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatalf("GetAggregatedResults(60) after failed update failed: %v", err)
	}
	if len(aggs60AfterFail) != 1 {
		t.Fatalf("Expected window 60 data to remain after failed atomic update, got %d rows", len(aggs60AfterFail))
	}

	// Remove failure trigger and verify atomic update + selective window deletion succeeds.
	if _, err := d.Exec(`DROP TRIGGER fail_target_update`); err != nil {
		t.Fatalf("Drop trigger failed: %v", err)
	}
	if err := d.UpdateTargetAndDeleteWindows(&updatedTarget, []int{60}); err != nil {
		t.Fatalf("UpdateTargetAndDeleteWindows failed: %v", err)
	}

	stored, err := d.GetTarget(id)
	if err != nil {
		t.Fatalf("GetTarget failed: %v", err)
	}
	if stored.Name != "RenamedTarget" || stored.RetentionPolicies != updatedPolicies {
		t.Fatalf("Unexpected stored target: %+v", stored)
	}

	aggs60, err := d.GetAggregatedResults(id, 60, now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatalf("GetAggregatedResults(60) failed: %v", err)
	}
	if len(aggs60) != 0 {
		t.Fatalf("Expected window 60 rows deleted, got %d", len(aggs60))
	}

	aggs300, err := d.GetAggregatedResults(id, 300, now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatalf("GetAggregatedResults(300) failed: %v", err)
	}
	if len(aggs300) != 1 {
		t.Fatalf("Expected window 300 rows preserved, got %d", len(aggs300))
	}

	raws, err := d.GetRawResults(id, now.Add(-time.Hour), now.Add(time.Hour), 100)
	if err != nil {
		t.Fatalf("GetRawResults failed: %v", err)
	}
	if len(raws) != 1 {
		t.Fatalf("Expected raw rows preserved, got %d", len(raws))
	}
}
