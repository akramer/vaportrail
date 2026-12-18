package scheduler

import (
	"fmt"
	"math"
	"sync"
	"testing"
	"time"
	"vaportrail/internal/db"
	"vaportrail/internal/probe"

	"github.com/jonboulle/clockwork"
)

func TestScheduler_RunProbeLoop_WithMocks(t *testing.T) {
	// Setup Mock DB
	mockDB := NewMockStore()

	// Setup fake clock
	fakeClock := clockwork.NewFakeClock()
	s := New(mockDB)
	s.Clock = fakeClock
	s.Start()
	defer s.Stop()

	// Setup Mock Runner
	mockRunner := &MockRunner{
		RunFn: func(cfg probe.Config) (float64, error) {
			return 500.0, nil // Return 500ns
		},
	}
	s.probeRunner = mockRunner

	// Add a target
	target := db.Target{
		Name:          "MockTarget",
		Address:       "example.com",
		ProbeType:     "http",
		ProbeInterval: 0.1, // 100ms
	}

	id, _ := mockDB.AddTarget(&target)
	target.ID = id

	s.AddTarget(target)

	// Step-wise advance to ensure goroutines get scheduled

	// Advance 2.5s total, in 100ms increments (Batch writer flushes every 2s)
	for i := 0; i < 25; i++ {
		fakeClock.Advance(100 * time.Millisecond)
		time.Sleep(20 * time.Millisecond) // Yield to runtime
	}

	// We expect the mockDB to have received a Result
	// Poll for result
	// We expect the mockDB to have received RawResults
	// Poll for results
	var results []db.RawResult
	for i := 0; i < 5; i++ {
		// Use a wide time range to catch everything
		results, _ = mockDB.GetRawResults(id, time.Time{}, time.Now().Add(24*time.Hour), 1000)
		if len(results) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	if len(results) == 0 {
		t.Fatal("Expected raw results to be committed, but found none")
	}

	// Verify the data
	r := results[0]
	if r.Latency != 500.0 {
		t.Errorf("Expected Latency 500.0, got %v", r.Latency)
	}

	s.RemoveTarget(id)
}

func TestTargetRemovalRace_WithMocks(t *testing.T) {
	mockDB := NewMockStore()
	fakeClock := clockwork.NewFakeClock()
	s := New(mockDB)
	s.Clock = fakeClock
	s.Start()
	defer s.Stop()

	// Mock that takes a bit of time
	s.probeRunner = &MockRunner{
		RunFn: func(cfg probe.Config) (float64, error) {
			time.Sleep(1 * time.Millisecond)
			return 100, nil
		},
	}

	target := db.Target{
		Name:          "RaceTarget",
		Address:       "127.0.0.1",
		ProbeType:     "ping",
		ProbeInterval: 0.01,
	}
	id, _ := mockDB.AddTarget(&target)
	target.ID = id

	// Run multiple iterations of Add / Run / Remove
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		s.AddTarget(target)

		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				fakeClock.Advance(15 * time.Millisecond)
				time.Sleep(1 * time.Millisecond)
			}
		}()

		time.Sleep(5 * time.Millisecond)
		s.RemoveTarget(id)
		wg.Wait()
	}
}

func TestScheduler_TimeoutLogic(t *testing.T) {
	mockDB := NewMockStore()
	fakeClock := clockwork.NewFakeClock()
	s := New(mockDB)
	s.Clock = fakeClock
	s.Start()
	defer s.Stop()

	// Setup Mock Runner to simulate timeout
	// In probe.go we return: fmt.Errorf("probe timed out after %v", cfg.Timeout)
	mockRunner := &MockRunner{
		RunFn: func(cfg probe.Config) (float64, error) {
			// Simulate timeout logic
			// Since we aren't actually running exec.CommandContext under the hood in the mock,
			// we just return the error string that the scheduler looks for.
			return 0, fmt.Errorf("probe timed out after %v", cfg.Timeout)
		},
	}
	s.probeRunner = mockRunner

	target := db.Target{
		Name:          "TimeoutTarget",
		Address:       "timeout.com",
		ProbeType:     "http",
		ProbeInterval: 0.1,  // 100ms
		Timeout:       0.05, // 50ms (irrelevant for mock but good for consistency)
	}

	id, _ := mockDB.AddTarget(&target)
	target.ID = id
	s.AddTarget(target)

	// Advance clock to trigger probes
	// Advance > 2s for batch flush
	for i := 0; i < 25; i++ {
		fakeClock.Advance(100 * time.Millisecond)
		time.Sleep(20 * time.Millisecond)
	}

	// Verify results
	var results []db.RawResult
	for i := 0; i < 5; i++ {
		results, _ = mockDB.GetRawResults(id, time.Time{}, time.Now().Add(24*time.Hour), 1000)
		if len(results) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	if len(results) == 0 {
		t.Fatal("Expected raw results, got none")
	}

	r := results[0]
	// All probes should have failed with timeout -> Latency -1
	if r.Latency != -1.0 {
		t.Errorf("Expected Latency -1.0 (timeout), got %f", r.Latency)
	}

	s.RemoveTarget(id)
}

func TestScheduler_StopFlushesBufferedRawResults(t *testing.T) {
	mockDB := NewMockStore()
	s := New(mockDB)

	if err := s.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	now := time.Now().UTC()
	s.rawResultChan <- db.RawResult{
		Time:     now,
		TargetID: 42,
		Latency:  123.4,
	}

	s.Stop()

	results, err := mockDB.GetRawResults(42, now.Add(-time.Second), now.Add(time.Second), 10)
	if err != nil {
		t.Fatalf("GetRawResults failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 flushed result, got %d", len(results))
	}
	if results[0].Latency != 123.4 {
		t.Fatalf("expected latency 123.4, got %v", results[0].Latency)
	}
}

func TestDurationFromSeconds(t *testing.T) {
	cases := []struct {
		name        string
		secs        float64
		defaultSecs float64
		want        time.Duration
	}{
		{"zero uses default", 0, 1.0, time.Second},
		{"negative uses default", -5, 5.0, 5 * time.Second},
		{"NaN uses default", math.NaN(), 1.0, time.Second},
		{"+Inf uses default", math.Inf(1), 5.0, 5 * time.Second},
		{"-Inf uses default", math.Inf(-1), 5.0, 5 * time.Second},
		{"sub-millisecond clamped to 1ms", 0.0001, 1.0, time.Millisecond},
		{"tiny positive clamped to 1ms", 1e-12, 1.0, time.Millisecond},
		{"overflow clamped to 24h", 1e16, 1.0, 24 * time.Hour},
		{"exact 1ms", 0.001, 1.0, time.Millisecond},
		{"normal value", 2.5, 1.0, 2500 * time.Millisecond},
		{"max 24h", 86400, 1.0, 24 * time.Hour},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := durationFromSeconds(tc.secs, tc.defaultSecs)
			if got != tc.want {
				t.Errorf("durationFromSeconds(%v, %v) = %v, want %v", tc.secs, tc.defaultSecs, got, tc.want)
			}
		})
	}
}

func TestScheduler_RunProbeLoop_SubMillisecondDoesNotPanic(t *testing.T) {
	database, err := db.New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer database.Close()

	fakeClock := clockwork.NewFakeClock()
	s := New(database)
	s.Clock = fakeClock

	probeTimeouts := make(chan time.Duration, 10)
	s.probeRunner = &MockRunner{
		RunFn: func(cfg probe.Config) (float64, error) {
			select {
			case probeTimeouts <- cfg.Timeout:
			default:
			}
			return 250.0, nil
		},
	}

	if err := s.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer s.Stop()

	target := db.Target{
		Name:          "SubMillisecondTarget",
		Address:       "example.com",
		ProbeType:     "http",
		ProbeInterval: 0.0001,
		Timeout:       0.0001,
	}
	id, err := database.AddTarget(&target)
	if err != nil {
		t.Fatalf("AddTarget failed: %v", err)
	}
	target.ID = id
	s.AddTarget(target)

	// Wait for runProbeLoop to register its ticker, then advance until a probe executes.
	deadline := time.Now().Add(2 * time.Second)
	var gotTimeout time.Duration
	executed := false
	for time.Now().Before(deadline) && !executed {
		fakeClock.Advance(time.Millisecond)
		select {
		case gotTimeout = <-probeTimeouts:
			executed = true
		case <-time.After(10 * time.Millisecond):
		}
	}

	if !executed {
		t.Fatal("Expected sub-millisecond target probe to execute cleanly")
	}
	if gotTimeout != time.Millisecond {
		t.Fatalf("Expected clamped timeout of 1ms, got %v", gotTimeout)
	}
}

func TestScheduler_BatchWriterPreservesValidTargetsWhenOneTargetDeleted(t *testing.T) {
	database, err := db.New(":memory:")
	if err != nil {
		t.Fatalf("Failed to create db: %v", err)
	}
	defer database.Close()

	validTargetID, err := database.AddTarget(&db.Target{
		Name:      "ValidTarget",
		Address:   "valid.example",
		ProbeType: "http",
	})
	if err != nil {
		t.Fatalf("AddTarget valid failed: %v", err)
	}
	deletedTargetID, err := database.AddTarget(&db.Target{
		Name:      "DeletedTarget",
		Address:   "deleted.example",
		ProbeType: "http",
	})
	if err != nil {
		t.Fatalf("AddTarget deleted failed: %v", err)
	}
	if err := database.DeleteTarget(deletedTargetID); err != nil {
		t.Fatalf("DeleteTarget failed: %v", err)
	}

	s := New(database)
	s.batchWG.Add(1)
	go s.runBatchWriter()

	baseTime := time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC)
	s.rawResultChan <- db.RawResult{Time: baseTime, TargetID: validTargetID, Latency: 10.5}
	s.rawResultChan <- db.RawResult{Time: baseTime.Add(time.Second), TargetID: deletedTargetID, Latency: 99.9}
	s.rawResultChan <- db.RawResult{Time: baseTime.Add(2 * time.Second), TargetID: validTargetID, Latency: 20.5}

	close(s.batchStopChan)
	s.batchWG.Wait()

	validRows, err := database.GetRawResults(validTargetID, baseTime.Add(-time.Minute), baseTime.Add(time.Minute), 100)
	if err != nil {
		t.Fatalf("GetRawResults for valid target failed: %v", err)
	}
	if len(validRows) != 2 {
		t.Fatalf("Expected 2 raw results persisted for valid target, got %d (%+v)", len(validRows), validRows)
	}
	if validRows[0].Latency != 10.5 || validRows[1].Latency != 20.5 {
		t.Fatalf("Unexpected latencies for valid target: %+v", validRows)
	}

	deletedRows, err := database.GetRawResults(deletedTargetID, baseTime.Add(-time.Minute), baseTime.Add(time.Minute), 100)
	if err != nil {
		t.Fatalf("GetRawResults for deleted target failed: %v", err)
	}
	if len(deletedRows) != 0 {
		t.Fatalf("Expected 0 raw results persisted for deleted target, got %d", len(deletedRows))
	}
}
