package scheduler

import (
	"errors"
	"math"
	"testing"
	"time"
	"vaportrail/internal/db"
	"vaportrail/internal/probe"

	"github.com/caio/go-tdigest/v4"
	"github.com/jonboulle/clockwork"
)

func TestRollupManager(t *testing.T) {
	mockDB := NewMockStore()
	rm := NewRollupManager(mockDB)
	fakeClock := clockwork.NewFakeClock()
	rm.clock = fakeClock

	// Setup a target with 60s rollup
	target := db.Target{
		Name:              "RollupTarget",
		Address:           "start.pcom",
		ProbeType:         "http",
		ProbeInterval:     1.0,
		Timeout:           1.0,
		RetentionPolicies: `[{"window": 60, "retention": 3600}]`, // 1m rollup, 1h retention
	}
	id, _ := mockDB.AddTarget(&target)
	target.ID = id

	// Start RollupManager
	rm.Start()
	defer rm.Stop()

	// Start time: Now
	startTime := fakeClock.Now().Truncate(time.Minute)

	// 1. Pre-seed a "last rollup" to avoid 24h backfill
	// We say the previous minute (T-60s) was done.
	mockDB.AddAggregatedResult(&db.AggregatedResult{
		Time:          startTime.Add(-60 * time.Second),
		TargetID:      id,
		WindowSeconds: 60,
	})

	// 2. Insert Raw Data for the first minute (00:00:00 to 00:01:00)

	// Insert 60 points of data (1 per second)
	for i := 0; i < 60; i++ {
		pointTime := startTime.Add(time.Duration(i) * time.Second)
		mockDB.AddRawResults([]db.RawResult{{
			Time:     pointTime,
			TargetID: id,
			Latency:  100.0, // Constant latency for easy verification
		}})
	}

	// Advance clock past window + buffer (Window 60s + Timeout 1s + Buffer 2s = 63s)
	// We need to advance enough to trigger the ticker (10s) and pass the cutoff
	// Wait for goroutine to initialize ticker
	time.Sleep(10 * time.Millisecond)
	fakeClock.Advance(70 * time.Second)

	// Wait for goroutine to process
	time.Sleep(500 * time.Millisecond)

	// Verify we have 1 aggregated result for window=60
	results, _ := mockDB.GetAggregatedResults(id, 60, startTime, startTime.Add(2*time.Minute))
	if len(results) != 1 {
		t.Fatalf("Expected 1 aggregated result, got %d", len(results))
	}

	agg := results[0]
	if !agg.Time.Equal(startTime) {
		t.Errorf("Expected AggTime %v, got %v", startTime, agg.Time)
	}

	// Verify TDigest content (min/max/quantile)
	td, _ := db.DeserializeTDigest(agg.TDigestData)
	if td.Quantile(0.5) != 100.0 {
		t.Errorf("Expected Median 100.0, got %v", td.Quantile(0.5))
	}
}

func TestRollupManager_CatchUp(t *testing.T) {
	mockDB := NewMockStore()
	rm := NewRollupManager(mockDB)
	fakeClock := clockwork.NewFakeClock()
	rm.clock = fakeClock

	target := db.Target{
		Name:              "CatchUpTarget",
		Address:           "catch.up",
		ProbeType:         "http",
		Timeout:           1.0,
		RetentionPolicies: `[{"window": 60, "retention": 3600}]`,
	}
	id, _ := mockDB.AddTarget(&target)
	target.ID = id

	rm.Start()
	defer rm.Stop()

	startTime := fakeClock.Now().Truncate(time.Minute)

	// Pre-seed prior rollup to avoid backfill
	mockDB.AddAggregatedResult(&db.AggregatedResult{
		Time:          startTime.Add(-60 * time.Second),
		TargetID:      id,
		WindowSeconds: 60,
	})

	// Simulate data for 3 minutes
	for m := 0; m < 3; m++ {
		baseTime := startTime.Add(time.Duration(m) * time.Minute)
		// Add one point per minute to keep it simple
		mockDB.AddRawResults([]db.RawResult{{
			Time:     baseTime,
			TargetID: id,
			Latency:  float64(m + 1), // 1.0, 2.0, 3.0
		}})
	}

	// Advance clock by 5 minutes (well past the 3 minutes of data)
	// This should trigger catch-up for all 3 windows
	time.Sleep(10 * time.Millisecond)
	fakeClock.Advance(5 * time.Minute)
	time.Sleep(500 * time.Millisecond)

	// Fetch only the 3 minutes we care about (T0, T1, T2)
	results, _ := mockDB.GetAggregatedResults(id, 60, startTime, startTime.Add(3*time.Minute))
	if len(results) != 3 {
		t.Fatalf("Expected 3 aggregated results, got %d", len(results))
	}

	for i, res := range results {
		expectedTime := startTime.Add(time.Duration(i) * time.Minute)
		if !res.Time.Equal(expectedTime) {
			t.Errorf("Result %d: Expected Time %v, got %v", i, expectedTime, res.Time)
		}

		td, _ := db.DeserializeTDigest(res.TDigestData)
		if td.Quantile(0.5) != float64(i+1) {
			t.Errorf("Result %d: Expected Value %v, got %v", i, float64(i+1), td.Quantile(0.5))
		}
	}
}

func TestRollupManager_Cascading(t *testing.T) {
	mockDB := NewMockStore()
	rm := NewRollupManager(mockDB)
	fakeClock := clockwork.NewFakeClock()
	rm.clock = fakeClock

	// Setup target with cascading policies: 10s -> 60s
	target := db.Target{
		Name:              "CascadingTarget",
		Address:           "cascade.pcom",
		ProbeType:         "http",
		Timeout:           1.0,
		RetentionPolicies: `[{"window": 10, "retention": 3600}, {"window": 60, "retention": 3600}]`,
	}
	id, _ := mockDB.AddTarget(&target)
	target.ID = id

	rm.Start()
	defer rm.Stop()

	startTime := fakeClock.Now().Truncate(time.Minute)

	// Seed previous 60s window (and 10s windows) to avoid backfill
	mockDB.AddAggregatedResult(&db.AggregatedResult{
		Time:          startTime.Add(-60 * time.Second),
		TargetID:      id,
		WindowSeconds: 60,
	})
	mockDB.AddAggregatedResult(&db.AggregatedResult{
		Time:          startTime.Add(-10 * time.Second),
		TargetID:      id,
		WindowSeconds: 10,
	})

	// Add Raw Data for 1 full minute (60 points)
	for i := 0; i < 60; i++ {
		pointTime := startTime.Add(time.Duration(i) * time.Second)
		mockDB.AddRawResults([]db.RawResult{{
			Time:     pointTime,
			TargetID: id,
			Latency:  100.0,
		}})
	}

	// 1. Advance clock to trigger 10s rollups
	time.Sleep(10 * time.Millisecond)
	fakeClock.Advance(70 * time.Second) // Pass 1m + buffer
	time.Sleep(500 * time.Millisecond)

	// Verify 10s rollups exist (should be 6 of them)
	results10s, _ := mockDB.GetAggregatedResults(id, 10, startTime, startTime.Add(60*time.Second))
	if len(results10s) != 6 {
		t.Fatalf("Expected 6 10s rollups, got %d", len(results10s))
	}

	// 2. DELETE RAW DATA to force cascading
	mockDB.mu.Lock()
	mockDB.RawResults[id] = nil
	mockDB.mu.Unlock()

	// 3. Clear 60s results if any were seemingly created (should check)
	// Actually, if we advanced 70s, the 60s window (ending at +60s) SHOULD have been processed.
	// But let's check if it was processed from Raw.
	// The implementation iterates sorted policies: 10s, then 60s.
	// When processing 60s window (0:00-1:00), it uses 10s (0:00-1:00) as source.
	// Wait, did the 10s rollups finish BEFORE the 60s rollup started?
	// The loop iterates policies sequentially. So 10s loop runs first.
	// 10s loop processes 0:00-0:10, 0:10-0:20... until caught up.
	// Then 60s loop runs. It looks for data for 0:00-1:00.
	// It uses sourceWindow=10.
	// So it should successfully aggregate from the just-created 10s rollups!

	results60s, _ := mockDB.GetAggregatedResults(id, 60, startTime, startTime.Add(60*time.Second))
	if len(results60s) != 1 {
		t.Fatalf("Expected 1 60s rollup, got %d", len(results60s))
	}

	// Verify content
	td, _ := db.DeserializeTDigest(results60s[0].TDigestData)
	if td.Count() != 60 { // Should include all points
		// Wait, count might be count of sub-digests if merge logic isn't perfect?
		// No, Merge adds weights. TDigest count should be sum of weights.
		t.Errorf("Expected Count 60, got %v", td.Count())
	}
	if td.Quantile(0.5) != 100.0 {
		t.Errorf("Expected Median 100.0, got %v", td.Quantile(0.5))
	}
}

type hookStore struct {
	db.Store
	onGetRawResults        func(targetID int64, start, end time.Time, limit int) ([]db.RawResult, error)
	onAddAggregatedResults func(results []*db.AggregatedResult) error
}

func (h *hookStore) GetRawResults(targetID int64, start, end time.Time, limit int) ([]db.RawResult, error) {
	if h.onGetRawResults != nil {
		return h.onGetRawResults(targetID, start, end, limit)
	}
	return h.Store.GetRawResults(targetID, start, end, limit)
}

func (h *hookStore) AddAggregatedResults(results []*db.AggregatedResult) error {
	if h.onAddAggregatedResults != nil {
		return h.onAddAggregatedResults(results)
	}
	return h.Store.AddAggregatedResults(results)
}

func TestRollupManager_ConsistentCutoffPreventsIncompleteCascade(t *testing.T) {
	database, err := db.New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer database.Close()

	target := &db.Target{
		Name:              "SkewTarget",
		Address:           "skew.example",
		ProbeType:         "http",
		Timeout:           1.0,
		RetentionPolicies: `[{"window": 10, "retention": 3600}, {"window": 60, "retention": 3600}]`,
	}
	id, err := database.AddTarget(target)
	if err != nil {
		t.Fatalf("AddTarget failed: %v", err)
	}

	t0 := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
	var raws []db.RawResult
	for i := 0; i < 60; i++ {
		raws = append(raws, db.RawResult{
			Time:     t0.Add(time.Duration(i) * time.Second),
			TargetID: id,
			Latency:  100.0,
		})
	}
	if err := database.AddRawResults(raws); err != nil {
		t.Fatalf("AddRawResults failed: %v", err)
	}

	// At t0+62s with timeout=1s, cutoff is t0+58s: only [0..50s) of 10s rollups are ready.
	// Simulate the clock advancing by 10s mid-pass while committing 10s rollups.
	fakeClock := clockwork.NewFakeClockAt(t0.Add(62 * time.Second))
	advanced := false
	hs := &hookStore{
		Store: database,
		onAddAggregatedResults: func(results []*db.AggregatedResult) error {
			err := database.AddAggregatedResults(results)
			if err == nil && !advanced && len(results) > 0 && results[0].WindowSeconds == 10 {
				advanced = true
				fakeClock.Advance(10 * time.Second)
			}
			return err
		},
	}

	rm := NewRollupManager(hs)
	rm.clock = fakeClock

	// Pass 1: 10s commits 5 windows [0..50s); 60s MUST NOT write an incomplete [0..60s) window.
	rm.RunOnce()

	res10, err := database.GetAggregatedResults(id, 10, t0, t0.Add(time.Minute))
	if err != nil {
		t.Fatalf("GetAggregatedResults(10) failed: %v", err)
	}
	if len(res10) != 5 {
		t.Fatalf("Expected 5 10s rollups on pass 1, got %d", len(res10))
	}

	res60, err := database.GetAggregatedResults(id, 60, t0, t0.Add(time.Minute))
	if err != nil {
		t.Fatalf("GetAggregatedResults(60) failed: %v", err)
	}
	if len(res60) != 0 {
		t.Fatalf("Expected 0 60s rollups on pass 1 before source 10s window finished, got %d", len(res60))
	}

	// Pass 2: clock is now at t0+72s (cutoff t0+68s); 6th 10s window and full 60s window commit.
	rm.RunOnce()

	res10, err = database.GetAggregatedResults(id, 10, t0, t0.Add(time.Minute))
	if err != nil {
		t.Fatalf("GetAggregatedResults(10) pass 2 failed: %v", err)
	}
	if len(res10) != 6 {
		t.Fatalf("Expected 6 10s rollups on pass 2, got %d", len(res10))
	}

	res60, err = database.GetAggregatedResults(id, 60, t0, t0.Add(time.Minute))
	if err != nil {
		t.Fatalf("GetAggregatedResults(60) pass 2 failed: %v", err)
	}
	if len(res60) != 1 {
		t.Fatalf("Expected 1 60s rollup on pass 2, got %d", len(res60))
	}
	td, err := db.DeserializeTDigest(res60[0].TDigestData)
	if err != nil {
		t.Fatalf("DeserializeTDigest failed: %v", err)
	}
	if td.Count() != 60 {
		t.Fatalf("Expected full 60 points in 60s rollup, got %v", td.Count())
	}
}

func TestRollupManager_TransientErrorsDoNotSkipOrCascadeEmpty(t *testing.T) {
	t.Run("read error on W1 stops without skipping or cascading", func(t *testing.T) {
		database, err := db.New(":memory:")
		if err != nil {
			t.Fatalf("Failed to create db: %v", err)
		}
		defer database.Close()

		target := &db.Target{
			Name:              "ReadErrTarget",
			Address:           "readerr.example",
			ProbeType:         "http",
			Timeout:           1.0,
			RetentionPolicies: `[{"window": 10, "retention": 3600}, {"window": 60, "retention": 3600}]`,
		}
		id, err := database.AddTarget(target)
		if err != nil {
			t.Fatalf("AddTarget failed: %v", err)
		}

		t0 := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
		var raws []db.RawResult
		for i := 0; i < 60; i++ {
			raws = append(raws, db.RawResult{
				Time:     t0.Add(time.Duration(i) * time.Second),
				TargetID: id,
				Latency:  50.0,
			})
		}
		if err := database.AddRawResults(raws); err != nil {
			t.Fatalf("AddRawResults failed: %v", err)
		}

		failW1 := true
		w1Start := t0.Add(10 * time.Second)
		hs := &hookStore{
			Store: database,
			onGetRawResults: func(targetID int64, start, end time.Time, limit int) ([]db.RawResult, error) {
				if failW1 && start.Equal(w1Start) {
					return nil, errors.New("transient read failure on W1")
				}
				return database.GetRawResults(targetID, start, end, limit)
			},
		}

		rm := NewRollupManager(hs)
		rm.clock = clockwork.NewFakeClockAt(t0.Add(70 * time.Second))

		// Pass 1: W0 succeeds, W1 fails -> W2..W5 must NOT be written and 60s must NOT run.
		rm.RunOnce()

		res10, err := database.GetAggregatedResults(id, 10, t0, t0.Add(time.Minute))
		if err != nil {
			t.Fatalf("GetAggregatedResults(10) failed: %v", err)
		}
		if len(res10) != 1 || !res10[0].Time.Equal(t0) {
			t.Fatalf("Expected only W0 (%v) committed before W1 failure, got %d rows", t0, len(res10))
		}

		res60, err := database.GetAggregatedResults(id, 60, t0, t0.Add(time.Minute))
		if err != nil {
			t.Fatalf("GetAggregatedResults(60) failed: %v", err)
		}
		if len(res60) != 0 {
			t.Fatalf("Expected 0 60s rollups after 10s read failure, got %d", len(res60))
		}

		// Clear transient error -> Pass 2 rolls up W1..W5 and full 60s window with all 60 points.
		failW1 = false
		rm.RunOnce()

		res10, err = database.GetAggregatedResults(id, 10, t0, t0.Add(time.Minute))
		if err != nil {
			t.Fatalf("GetAggregatedResults(10) after recovery failed: %v", err)
		}
		if len(res10) != 6 {
			t.Fatalf("Expected all 6 10s rollups after recovery, got %d", len(res10))
		}

		res60, err = database.GetAggregatedResults(id, 60, t0, t0.Add(time.Minute))
		if err != nil {
			t.Fatalf("GetAggregatedResults(60) after recovery failed: %v", err)
		}
		if len(res60) != 1 {
			t.Fatalf("Expected 1 60s rollup after recovery, got %d", len(res60))
		}
		td, err := db.DeserializeTDigest(res60[0].TDigestData)
		if err != nil {
			t.Fatalf("DeserializeTDigest failed: %v", err)
		}
		if td.Count() != 60 {
			t.Fatalf("Expected full 60 points in 60s rollup after recovery, got %v", td.Count())
		}
	})

	t.Run("write error on source window stops cascading", func(t *testing.T) {
		database, err := db.New(":memory:")
		if err != nil {
			t.Fatalf("Failed to create db: %v", err)
		}
		defer database.Close()

		target := &db.Target{
			Name:              "WriteErrTarget",
			Address:           "writeerr.example",
			ProbeType:         "http",
			Timeout:           1.0,
			RetentionPolicies: `[{"window": 10, "retention": 3600}, {"window": 60, "retention": 3600}]`,
		}
		id, err := database.AddTarget(target)
		if err != nil {
			t.Fatalf("AddTarget failed: %v", err)
		}

		t0 := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
		var raws []db.RawResult
		for i := 0; i < 60; i++ {
			raws = append(raws, db.RawResult{
				Time:     t0.Add(time.Duration(i) * time.Second),
				TargetID: id,
				Latency:  75.0,
			})
		}
		if err := database.AddRawResults(raws); err != nil {
			t.Fatalf("AddRawResults failed: %v", err)
		}

		failWrite10s := true
		hs := &hookStore{
			Store: database,
			onAddAggregatedResults: func(results []*db.AggregatedResult) error {
				if failWrite10s && len(results) > 0 && results[0].WindowSeconds == 10 {
					return errors.New("transient write failure on 10s window")
				}
				return database.AddAggregatedResults(results)
			},
		}

		rm := NewRollupManager(hs)
		rm.clock = clockwork.NewFakeClockAt(t0.Add(70 * time.Second))

		// Pass 1: 10s write fails -> 60s MUST NOT write an empty rollup.
		rm.RunOnce()

		res10, _ := database.GetAggregatedResults(id, 10, t0, t0.Add(time.Minute))
		if len(res10) != 0 {
			t.Fatalf("Expected 0 10s rollups after failed write, got %d", len(res10))
		}
		res60, _ := database.GetAggregatedResults(id, 60, t0, t0.Add(time.Minute))
		if len(res60) != 0 {
			t.Fatalf("Expected 0 60s rollups after failed 10s write, got %d", len(res60))
		}

		// Clear write error -> Pass 2 succeeds for both 10s and 60s with full counts.
		failWrite10s = false
		rm.RunOnce()

		res60, err = database.GetAggregatedResults(id, 60, t0, t0.Add(time.Minute))
		if err != nil {
			t.Fatalf("GetAggregatedResults(60) after recovery failed: %v", err)
		}
		if len(res60) != 1 {
			t.Fatalf("Expected 1 60s rollup after recovery, got %d", len(res60))
		}
		td, err := db.DeserializeTDigest(res60[0].TDigestData)
		if err != nil {
			t.Fatalf("DeserializeTDigest failed: %v", err)
		}
		if td.Count() != 60 {
			t.Fatalf("Expected full 60 points in 60s rollup after recovery, got %v", td.Count())
		}
	})
}

func TestRollupManager_BackfillHigherWindowWithoutRawData(t *testing.T) {
	database, err := db.New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer database.Close()

	target := &db.Target{
		Name:              "BackfillTarget",
		Address:           "backfill.example",
		ProbeType:         "http",
		Timeout:           1.0,
		RetentionPolicies: `[{"window": 60, "retention": 3600}, {"window": 300, "retention": 86400}]`,
	}
	id, err := database.AddTarget(target)
	if err != nil {
		t.Fatalf("AddTarget failed: %v", err)
	}

	// raw_results is intentionally completely empty; seed 5 existing 60s rollups covering [t0, t0+300s).
	t0 := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
	for m := 0; m < 5; m++ {
		td, _ := tdigest.New(tdigest.Compression(100))
		for s := 0; s < 10; s++ {
			td.Add(42.0)
		}
		tdBytes, err := db.SerializeTDigest(td)
		if err != nil {
			t.Fatalf("SerializeTDigest failed: %v", err)
		}
		if err := database.AddAggregatedResult(&db.AggregatedResult{
			Time:          t0.Add(time.Duration(m) * time.Minute),
			TargetID:      id,
			WindowSeconds: 60,
			TDigestData:   tdBytes,
		}); err != nil {
			t.Fatalf("AddAggregatedResult(60s) failed: %v", err)
		}
	}

	rm := NewRollupManager(database)
	rm.clock = clockwork.NewFakeClockAt(t0.Add(305 * time.Second))
	rm.RunOnce()

	res300, err := database.GetAggregatedResults(id, 300, t0, t0.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("GetAggregatedResults(300) failed: %v", err)
	}
	if len(res300) != 1 {
		t.Fatalf("Expected 1 backfilled 300s rollup, got %d", len(res300))
	}
	if !res300[0].Time.Equal(t0) {
		t.Fatalf("Expected 300s rollup at %v, got %v", t0, res300[0].Time)
	}
	td, err := db.DeserializeTDigest(res300[0].TDigestData)
	if err != nil {
		t.Fatalf("DeserializeTDigest failed: %v", err)
	}
	if td.Count() != 50 {
		t.Fatalf("Expected 50 merged points in backfilled 300s rollup, got %v", td.Count())
	}
	if td.Quantile(0.5) != 42.0 {
		t.Fatalf("Expected median 42.0, got %v", td.Quantile(0.5))
	}
}

func TestScheduler_StartRollsUpBeforeRetentionPrunesOldRawData(t *testing.T) {
	database, err := db.New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer database.Close()
	database.SetMaxOpenConns(1)

	// Raw data expires after 5 minutes (300s); 60s rollups are kept for 1 hour (3600s).
	target := &db.Target{
		Name:              "DowntimeTarget",
		Address:           "downtime.example",
		ProbeType:         "http",
		ProbeInterval:     60,
		Timeout:           1.0,
		RetentionPolicies: `[{"window": 0, "retention": 300}, {"window": 60, "retention": 3600}]`,
	}
	id, err := database.AddTarget(target)
	if err != nil {
		t.Fatalf("AddTarget failed: %v", err)
	}

	now := time.Date(2025, 6, 15, 12, 10, 0, 0, time.UTC)
	oldWindowStart := now.Add(-10 * time.Minute) // 12:00:00Z (older than 5m raw retention!)
	var raws []db.RawResult
	for i := 0; i < 10; i++ {
		raws = append(raws, db.RawResult{
			Time:     oldWindowStart.Add(time.Duration(i) * time.Second),
			TargetID: id,
			Latency:  88.0,
		})
	}
	if err := database.AddRawResults(raws); err != nil {
		t.Fatalf("AddRawResults failed: %v", err)
	}

	fakeClock := clockwork.NewFakeClockAt(now)
	s := New(database)
	s.Clock = fakeClock
	s.rollupManager.clock = fakeClock
	s.retentionManager.clock = fakeClock
	s.probeRunner = &MockRunner{
		RunFn: func(cfg probe.Config) (float64, error) {
			return 10.0, nil
		},
	}

	if err := s.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	s.Stop()

	// RetentionManager's startup run should have pruned the 10-minute-old raw rows.
	remainingRaw, err := database.GetRawResults(id, oldWindowStart.Add(-time.Hour), now.Add(time.Hour), 100)
	if err != nil {
		t.Fatalf("GetRawResults failed: %v", err)
	}
	if len(remainingRaw) != 0 {
		t.Fatalf("Expected expired raw data to be pruned by retention, got %d rows", len(remainingRaw))
	}

	// RollupManager's synchronous startup pass must have rolled up the data BEFORE retention deleted it.
	aggs, err := database.GetAggregatedResults(id, 60, oldWindowStart, oldWindowStart.Add(time.Minute))
	if err != nil {
		t.Fatalf("GetAggregatedResults failed: %v", err)
	}
	if len(aggs) != 1 {
		t.Fatalf("Expected 1 rolled-up 60s window for %v, got %d", oldWindowStart, len(aggs))
	}
	td, err := db.DeserializeTDigest(aggs[0].TDigestData)
	if err != nil {
		t.Fatalf("DeserializeTDigest failed: %v", err)
	}
	if td.Count() != 10 {
		t.Fatalf("Expected 10 rolled-up points preserved from expired raw data, got %v", td.Count())
	}
	if td.Quantile(0.5) != 88.0 {
		t.Fatalf("Expected median 88.0, got %v", td.Quantile(0.5))
	}
}

func TestValidateRetentionPolicies(t *testing.T) {
	maxValid := int64(math.MaxInt64) / int64(time.Second)

	invalidCases := []struct {
		name     string
		policies []RetentionPolicy
	}{
		{
			name:     "empty slice",
			policies: []RetentionPolicy{},
		},
		{
			name:     "nil slice",
			policies: nil,
		},
		{
			name: "negative window",
			policies: []RetentionPolicy{
				{Window: -10, Retention: 3600},
				{Window: 60, Retention: 3600},
			},
		},
		{
			name: "duplicate raw window 0",
			policies: []RetentionPolicy{
				{Window: 0, Retention: 3600},
				{Window: 0, Retention: 7200},
				{Window: 60, Retention: 86400},
			},
		},
		{
			name: "duplicate aggregated window 60",
			policies: []RetentionPolicy{
				{Window: 60, Retention: 3600},
				{Window: 60, Retention: 7200},
			},
		},
		{
			name: "zero retention",
			policies: []RetentionPolicy{
				{Window: 60, Retention: 0},
			},
		},
		{
			name: "negative retention",
			policies: []RetentionPolicy{
				{Window: 60, Retention: -60},
			},
		},
		{
			name: "overflowing retention",
			policies: []RetentionPolicy{
				{Window: 60, Retention: maxValid + 1},
			},
		},
		{
			name: "raw only without aggregated window",
			policies: []RetentionPolicy{
				{Window: 0, Retention: 3600},
			},
		},
		{
			name: "non-multiple windows",
			policies: []RetentionPolicy{
				{Window: 60, Retention: 3600},
				{Window: 90, Retention: 7200},
			},
		},
	}

	for _, tc := range invalidCases {
		t.Run("reject "+tc.name, func(t *testing.T) {
			if err := ValidateRetentionPolicies(tc.policies); err == nil {
				t.Errorf("ValidateRetentionPolicies(%+v) succeeded, want error", tc.policies)
			}
		})
	}

	validCases := []struct {
		name     string
		policies []RetentionPolicy
	}{
		{
			name:     "default policies",
			policies: DefaultPolicies(),
		},
		{
			name: "single aggregated window",
			policies: []RetentionPolicy{
				{Window: 60, Retention: 3600},
			},
		},
		{
			name: "unsorted valid policies",
			policies: []RetentionPolicy{
				{Window: 300, Retention: 86400},
				{Window: 0, Retention: 3600},
				{Window: 60, Retention: 7200},
			},
		},
		{
			name: "max supported retention boundary",
			policies: []RetentionPolicy{
				{Window: 60, Retention: maxValid},
			},
		},
	}

	for _, tc := range validCases {
		t.Run("accept "+tc.name, func(t *testing.T) {
			if err := ValidateRetentionPolicies(tc.policies); err != nil {
				t.Errorf("ValidateRetentionPolicies(%+v) failed: %v", tc.policies, err)
			}
		})
	}
}
