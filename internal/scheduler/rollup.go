package scheduler

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"sort"
	"sync"
	"time"
	"vaportrail/internal/db"

	"github.com/caio/go-tdigest/v4"
	"github.com/jonboulle/clockwork"
)

type RetentionPolicy struct {
	Window    int   `json:"window"`
	Retention int64 `json:"retention"`
}

const maxRetentionSeconds = math.MaxInt64 / int64(time.Second)

var defaultPolicies = []RetentionPolicy{
	{Window: 0, Retention: 604800},         // Raw: 7 days
	{Window: 60, Retention: 15768000},      // 1m: 6 months
	{Window: 300, Retention: 31536000},     // 5m: 1 year
	{Window: 3600, Retention: 315360000},   // 1h: 10 years
	{Window: 86400, Retention: 3153600000}, // 1d: ~100 years (User didn't specify retention for 1d, assuming long)
}

func ValidateRetentionPolicies(policies []RetentionPolicy) error {
	if len(policies) == 0 {
		return errors.New("at least one retention policy is required")
	}

	// Sort policies by window size
	sortPolicies(policies)

	hasAggregatedWindow := false
	for i, p := range policies {
		if p.Window < 0 {
			return errors.New("retention window cannot be negative")
		}
		if p.Retention <= 0 {
			return errors.New("retention duration must be positive")
		}
		if p.Retention > maxRetentionSeconds {
			return fmt.Errorf("retention duration %d exceeds maximum supported duration", p.Retention)
		}
		if p.Window > 0 {
			hasAggregatedWindow = true
		}
		if i > 0 {
			prevWindow := policies[i-1].Window
			if p.Window == prevWindow {
				return fmt.Errorf("duplicate retention window %d", p.Window)
			}
			if prevWindow > 0 && p.Window%prevWindow != 0 {
				return fmt.Errorf("window %d is not a multiple of smaller window %d", p.Window, prevWindow)
			}
		}
	}
	if !hasAggregatedWindow {
		return errors.New("at least one aggregated retention window (> 0) is required")
	}
	return nil
}

func sortPolicies(policies []RetentionPolicy) {
	sort.Slice(policies, func(i, j int) bool {
		return policies[i].Window < policies[j].Window
	})
}

// DefaultPolicies returns the default retention policies for use at target creation time.
func DefaultPolicies() []RetentionPolicy {
	// Return a copy to prevent mutation
	result := make([]RetentionPolicy, len(defaultPolicies))
	copy(result, defaultPolicies)
	return result
}

// DefaultPoliciesJSON returns the default retention policies as a JSON string.
func DefaultPoliciesJSON() string {
	data, _ := json.Marshal(defaultPolicies)
	return string(data)
}

// ErrNoRetentionPolicies is returned when a target has no retention policies configured.
var ErrNoRetentionPolicies = errors.New("no retention policies configured")

// GetRetentionPolicies parses and returns retention policies for a target.
// Returns ErrNoRetentionPolicies if no policies are configured.
func GetRetentionPolicies(t db.Target) ([]RetentionPolicy, error) {
	if t.RetentionPolicies == "" || t.RetentionPolicies == "[]" {
		return nil, ErrNoRetentionPolicies
	}
	var p []RetentionPolicy
	if err := json.Unmarshal([]byte(t.RetentionPolicies), &p); err != nil {
		return nil, fmt.Errorf("failed to parse retention policies: %w", err)
	}
	if len(p) == 0 {
		return nil, ErrNoRetentionPolicies
	}
	return p, nil
}

type RollupManager struct {
	db    db.Store
	clock clockwork.Clock
	stop  chan struct{}
	wg    sync.WaitGroup
	runMu sync.Mutex
}

func NewRollupManager(database db.Store) *RollupManager {
	return &RollupManager{
		db:    database,
		clock: clockwork.NewRealClock(),
		stop:  make(chan struct{}),
	}
}

func (rm *RollupManager) Start() {
	rm.wg.Add(1)
	go rm.run()
}

func (rm *RollupManager) Stop() {
	close(rm.stop)
	rm.wg.Wait()
}

// RunOnce executes a single synchronous rollup pass across all targets.
func (rm *RollupManager) RunOnce() {
	rm.processRollups()
}

func (rm *RollupManager) run() {
	defer rm.wg.Done()
	ticker := rm.clock.NewTicker(10 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-rm.stop:
			return
		case <-ticker.Chan():
			rm.processRollups()
		}
	}
}

func (rm *RollupManager) processRollups() {
	rm.runMu.Lock()
	defer rm.runMu.Unlock()

	targets, err := rm.db.GetTargets()
	if err != nil {
		log.Printf("RollupManager: Failed to get targets: %v", err)
		return
	}

	for _, t := range targets {
		policies, err := GetRetentionPolicies(t)
		if err != nil {
			// Skip targets with no policies configured
			continue
		}
		// Ensure sorted
		sortPolicies(policies)

		// Capture one consistent timestamp and cutoff for the entire target pass so
		// cascading higher windows cannot advance ahead of their source window.
		now := rm.clock.Now().UTC()
		cutoff := now.Add(-time.Duration((t.Timeout + 3) * float64(time.Second)))

		// Map windows to find source: 0 -> Raw
		lastWindow := 0
		sourceCompletedEnd := cutoff

		for _, p := range policies {
			if p.Window == 0 {
				lastWindow = 0
				sourceCompletedEnd = cutoff
				continue
			}

			effectiveCutoff := cutoff
			if lastWindow > 0 && sourceCompletedEnd.Before(effectiveCutoff) {
				effectiveCutoff = sourceCompletedEnd
			}

			// Process this window using lastWindow as source
			completedEnd, err := rm.processTargetWindow(t, p.Window, lastWindow, effectiveCutoff)
			if err != nil {
				log.Printf("RollupManager: Stopping cascading rollups for %s at window %ds due to error: %v", t.Name, p.Window, err)
				break
			}
			if completedEnd.IsZero() {
				// Nothing committed for this window yet; do not cascade higher windows on this pass.
				break
			}
			lastWindow = p.Window
			sourceCompletedEnd = completedEnd
		}
	}
}

func (rm *RollupManager) processTargetWindow(t db.Target, windowSeconds int, sourceWindow int, cutoff time.Time) (time.Time, error) {
	windowDuration := time.Duration(windowSeconds) * time.Second

	// 1. Get last rollup time
	lastTime, err := rm.db.GetLastRollupTime(t.ID, windowSeconds)
	if err != nil {
		log.Printf("RollupManager: Failed to get last rollup time for %s (w=%d): %v", t.Name, windowSeconds, err)
		return time.Time{}, err
	}

	// 2. Determine start time and previously committed upper bound
	var start time.Time
	var nextWindowStart time.Time
	var lastCommittedEnd time.Time

	if lastTime.IsZero() {
		var earliest time.Time
		if sourceWindow == 0 {
			earliest, err = rm.db.GetEarliestRawResultTime(t.ID)
			if err != nil {
				log.Printf("RollupManager: Error getting earliest raw time: %v", err)
				return time.Time{}, err
			}
		} else {
			earliest, err = rm.db.GetEarliestAggregatedResultTime(t.ID, sourceWindow)
			if err != nil {
				log.Printf("RollupManager: Error getting earliest aggregated time (w=%d): %v", sourceWindow, err)
				return time.Time{}, err
			}
		}
		if earliest.IsZero() {
			// No source data yet; nothing to roll up.
			return time.Time{}, nil
		}
		// Truncate to window alignment
		start = earliest.UTC().Truncate(windowDuration)
		nextWindowStart = start
	} else {
		start = lastTime.UTC()
		nextWindowStart = start.Add(windowDuration)
		lastCommittedEnd = nextWindowStart
	}

	// Collect all aggregated results to commit in a single transaction
	var results []*db.AggregatedResult

	for {
		windowEnd := nextWindowStart.Add(windowDuration)
		if windowEnd.After(cutoff) {
			break // Caught up
		}

		agg, err := rm.aggregateWindow(t, windowSeconds, sourceWindow, nextWindowStart, windowEnd)
		if err != nil {
			// Commit any strictly contiguous successful windows preceding the failure,
			// but never skip past the failed window.
			if len(results) > 0 {
				if writeErr := rm.db.AddAggregatedResults(results); writeErr != nil {
					log.Printf("RollupManager: Failed to save partial batch AggResults for %s (w=%ds): %v", t.Name, windowSeconds, writeErr)
					return time.Time{}, writeErr
				}
				lastCommittedEnd = results[len(results)-1].Time.UTC().Add(windowDuration)
			}
			return lastCommittedEnd, err
		}
		if agg != nil {
			results = append(results, agg)
		}
		nextWindowStart = windowEnd
	}

	// Commit all results in a single transaction
	if len(results) > 0 {
		if err := rm.db.AddAggregatedResults(results); err != nil {
			log.Printf("RollupManager: Failed to save batch AggResults for %s (w=%ds): %v", t.Name, windowSeconds, err)
			return time.Time{}, err
		}
		lastCommittedEnd = results[len(results)-1].Time.UTC().Add(windowDuration)
	}

	return lastCommittedEnd, nil
}

func (rm *RollupManager) aggregateWindow(t db.Target, windowSeconds int, sourceWindow int, start, end time.Time) (*db.AggregatedResult, error) {
	// Source Data Fetching
	var tDigest *tdigest.TDigest
	var timeoutCount int64
	var rowsProcessed int
	var err error

	if sourceWindow == 0 {
		// Aggregate from Raw
		raws, err := rm.db.GetRawResults(t.ID, start, end, -1)
		if err != nil {
			log.Printf("RollupManager: Error fetching raw results: %v", err)
			return nil, err
		}
		rowsProcessed = len(raws)
		if len(raws) == 0 {
			return rm.createEmptyRollup(t, windowSeconds, start)
		}

		tDigest, err = tdigest.New(tdigest.Compression(100))
		if err != nil {
			return nil, err
		}
		for _, r := range raws {
			if r.Latency == -1 {
				timeoutCount++
			} else {
				tDigest.Add(r.Latency)
			}
		}

	} else {
		// Aggregate from Sub-Rollup
		// Fetch aggregated results for the source window that fall within [start, end).
		results, err := rm.db.GetAggregatedResults(t.ID, sourceWindow, start, end)
		if err != nil {
			log.Printf("RollupManager: Error fetching aggregated results (w=%d): %v", sourceWindow, err)
			return nil, err
		}
		rowsProcessed = len(results)
		if len(results) == 0 {
			return rm.createEmptyRollup(t, windowSeconds, start)
		}

		tDigest, err = tdigest.New(tdigest.Compression(100))
		if err != nil {
			return nil, err
		}
		for _, res := range results {
			timeoutCount += res.TimeoutCount
			if len(res.TDigestData) > 0 {
				subTD, err := db.DeserializeTDigest(res.TDigestData)
				if err == nil {
					tDigest.Merge(subTD)
				}
			}
		}
	}

	tdBytes, err := db.SerializeTDigest(tDigest)
	if err != nil {
		log.Printf("RollupManager: Serialization failed: %v", err)
		return nil, err
	}

	log.Printf("RollupManager: Aggregated %s (w=%ds, start=%s): %d rows, %d timeouts", t.Name, windowSeconds, start.Format("15:04:05"), rowsProcessed, timeoutCount)

	return &db.AggregatedResult{
		Time:          start.UTC(),
		TargetID:      t.ID,
		WindowSeconds: windowSeconds,
		TDigestData:   tdBytes,
		TimeoutCount:  timeoutCount,
	}, nil
}

func (rm *RollupManager) createEmptyRollup(t db.Target, windowSeconds int, start time.Time) (*db.AggregatedResult, error) {
	td, err := tdigest.New(tdigest.Compression(100))
	if err != nil {
		return nil, err
	}
	tdBytes, err := db.SerializeTDigest(td)
	if err != nil {
		return nil, err
	}
	return &db.AggregatedResult{
		Time:          start.UTC(),
		TargetID:      t.ID,
		WindowSeconds: windowSeconds,
		TDigestData:   tdBytes,
		TimeoutCount:  0,
	}, nil
}
