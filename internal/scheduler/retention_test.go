package scheduler

import (
	"testing"
	"time"
	"vaportrail/internal/db"

	"github.com/jonboulle/clockwork"
)

func TestRetentionManager(t *testing.T) {
	mockDB := NewMockStore()
	rm := NewRetentionManager(mockDB)
	fakeClock := clockwork.NewFakeClock()
	rm.clock = fakeClock

	// Setup target with short retention policies for testing
	// Raw: 10s retention
	// Window 60: 20s retention
	target := db.Target{
		Name:      "RetentionTarget",
		ProbeType: "http",
		RetentionPolicies: `[
			{"window": 0, "retention": 10},
			{"window": 60, "retention": 20}
		]`,
	}
	id, _ := mockDB.AddTarget(&target)
	target.ID = id

	rm.Start()
	defer rm.Stop()

	baseTime := fakeClock.Now()

	// 1. Insert Data
	// Raw data at T-30s (Should be deleted)
	// Raw data at T-5s (Should be kept)
	mockDB.AddRawResults([]db.RawResult{
		{Time: baseTime.Add(-30 * time.Second), TargetID: id, Latency: 100},
		{Time: baseTime.Add(-5 * time.Second), TargetID: id, Latency: 200},
	})

	// Aggr data at T-30s (Should be deleted, retention 20s)
	// Aggr data at T-10s (Should be kept)
	mockDB.AddAggregatedResult(&db.AggregatedResult{
		Time: baseTime.Add(-30 * time.Second), TargetID: id, WindowSeconds: 60,
	})
	mockDB.AddAggregatedResult(&db.AggregatedResult{
		Time: baseTime.Add(-10 * time.Second), TargetID: id, WindowSeconds: 60,
	})

	// 2. Trigger Retention
	// We rely on rm.Start() calling enforceRetention() immediately.
	// We just wait a bit to ensure the goroutine has run.
	time.Sleep(100 * time.Millisecond)

	// 3. Verify Raw Results
	raws, _ := mockDB.GetRawResults(id, baseTime.Add(-100*time.Second), baseTime.Add(1*time.Hour), -1)
	if len(raws) != 1 {
		t.Fatalf("Expected 1 raw result kept, got %d", len(raws))
	}
	if raws[0].Latency != 200 {
		t.Errorf("Expected latecy 200 (T-5s) to be kept, got %v", raws[0].Latency)
	}

	// 4. Verify Aggregated Results
	aggs, _ := mockDB.GetAggregatedResults(id, 60, baseTime.Add(-100*time.Second), baseTime.Add(1*time.Hour))
	if len(aggs) != 1 {
		t.Fatalf("Expected 1 aggregated result kept, got %d", len(aggs))
	}
	if !aggs[0].Time.Equal(baseTime.Add(-10 * time.Second)) {
		t.Errorf("Expected T-10s agg to be kept, got %v", aggs[0].Time)
	}
}

func TestRetentionManager_SQLiteNonUTCClock(t *testing.T) {
	database, err := db.New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create sqlite db: %v", err)
	}
	defer database.Close()

	// Retention: 1 hour (3600s) for both raw and 60s aggregated data.
	target := &db.Target{
		Name:              "NonUTCRetentionTarget",
		Address:           "example.com",
		ProbeType:         "http",
		RetentionPolicies: `[{"window": 0, "retention": 3600}, {"window": 60, "retention": 3600}]`,
	}
	id, err := database.AddTarget(target)
	if err != nil {
		t.Fatalf("AddTarget failed: %v", err)
	}

	utcPlus8 := time.FixedZone("UTC+8", 8*3600)
	nowUTC := time.Date(2025, 6, 15, 10, 0, 0, 0, time.UTC)
	nowPlus8 := nowUTC.In(utcPlus8) // 18:00:00+08:00 (cutoff is 17:00:00+08:00 = 09:00:00Z)

	oldTime := nowUTC.Add(-2 * time.Hour)      // 08:00Z -> older than 1h, MUST be deleted
	recentTime := nowUTC.Add(-30 * time.Minute) // 09:30Z -> within 1h, MUST be kept

	if err := database.AddRawResults([]db.RawResult{
		{Time: oldTime, TargetID: id, Latency: 100},
		{Time: recentTime, TargetID: id, Latency: 200},
	}); err != nil {
		t.Fatalf("AddRawResults failed: %v", err)
	}

	if err := database.AddAggregatedResults([]*db.AggregatedResult{
		{Time: oldTime, TargetID: id, WindowSeconds: 60, TDigestData: []byte{1}},
		{Time: recentTime, TargetID: id, WindowSeconds: 60, TDigestData: []byte{2}},
	}); err != nil {
		t.Fatalf("AddAggregatedResults failed: %v", err)
	}

	rm := NewRetentionManager(database)
	rm.clock = clockwork.NewFakeClockAt(nowPlus8)

	rm.Start()
	rm.Stop()

	raws, err := database.GetRawResults(id, nowUTC.Add(-24*time.Hour), nowUTC.Add(24*time.Hour), 100)
	if err != nil {
		t.Fatalf("GetRawResults failed: %v", err)
	}
	if len(raws) != 1 {
		t.Fatalf("Expected 1 recent raw row kept, got %d (%+v)", len(raws), raws)
	}
	if !raws[0].Time.Equal(recentTime) || raws[0].Latency != 200 {
		t.Fatalf("Expected recent raw row (%v, latency=200), got %+v", recentTime, raws[0])
	}

	aggs, err := database.GetAggregatedResults(id, 60, nowUTC.Add(-24*time.Hour), nowUTC.Add(24*time.Hour))
	if err != nil {
		t.Fatalf("GetAggregatedResults failed: %v", err)
	}
	if len(aggs) != 1 {
		t.Fatalf("Expected 1 recent aggregated row kept, got %d (%+v)", len(aggs), aggs)
	}
	if !aggs[0].Time.Equal(recentTime) {
		t.Fatalf("Expected recent aggregated row (%v), got %+v", recentTime, aggs[0])
	}
}
