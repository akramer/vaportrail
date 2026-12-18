package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"embed"
	"errors"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/sqlite3"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	_ "github.com/mattn/go-sqlite3"
)

//go:embed migrations/*.sql
var fs embed.FS

type Store interface {
	AddTarget(t *Target) (int64, error)
	UpdateTarget(t *Target) error
	GetTargets() ([]Target, error)
	GetTarget(id int64) (*Target, error)
	DeleteTarget(id int64) error
	AddResult(r *Result) error
	GetResults(targetID int64, limit int) ([]Result, error)
	GetResultsByTime(targetID int64, start, end time.Time) ([]Result, error)
	Close() error

	// New methods
	AddRawResults(results []RawResult) error
	AddAggregatedResult(r *AggregatedResult) error
	AddAggregatedResults(results []*AggregatedResult) error
	GetLastRollupTime(targetID int64, windowSeconds int) (time.Time, error)
	GetRawResults(targetID int64, start, end time.Time, limit int) ([]RawResult, error)
	GetAggregatedResults(targetID int64, windowSeconds int, start, end time.Time) ([]AggregatedResult, error)
	DeleteRawResultsBefore(targetID int64, cutoff time.Time) error
	DeleteAggregatedResultsBefore(targetID int64, windowSeconds int, cutoff time.Time) error
	DeleteAggregatedResultsByWindow(targetID int64, windowSeconds int) error
	GetEarliestRawResultTime(targetID int64) (time.Time, error)
	GetEarliestAggregatedResultTime(targetID int64, windowSeconds int) (time.Time, error)

	// Status Page Stats
	GetDBSizeBytes() (int64, error)
	GetPageCount() (int64, error)
	GetPageSize() (int64, error)
	GetFreelistCount() (int64, error)
	GetTDigestStats() ([]TDigestStat, error)
	GetRawStats() (*RawStats, error)
	DeleteOrphanedData() (*OrphanedDataCleanupReport, error)

	// Dashboard methods
	AddDashboard(d *Dashboard) (int64, error)
	UpdateDashboard(d *Dashboard) error
	GetDashboards() ([]Dashboard, error)
	GetDashboard(id int64) (*Dashboard, error)
	DeleteDashboard(id int64) error
	AddDashboardGraph(g *DashboardGraph) (int64, error)
	UpdateDashboardGraph(g *DashboardGraph) error
	GetDashboardGraphs(dashboardID int64) ([]DashboardGraph, error)
	DeleteDashboardGraph(id, dashboardID int64) error
	SetGraphTargets(graphID int64, targetIDs []int64) error
	GetDashboardBySlug(slug string) (*Dashboard, error)
	RegenerateDashboardSlug(id int64) (string, error)
}

type TDigestStat struct {
	TargetName          string
	TargetID            int64
	WindowSeconds       int
	RetentionSeconds    int64
	TotalBytes          int64
	Count               int64
	AvgBytes            float64
	EstimatedTotalBytes int64
}

type RawStats struct {
	Count      int64
	TotalBytes int64
}

type OrphanedRawDataGroup struct {
	TargetID int64
	Count    int64
}

type OrphanedAggregatedDataGroup struct {
	TargetID      int64
	WindowSeconds int
	Count         int64
	TotalBytes    int64
}

type OrphanedDataCleanupReport struct {
	RawData               []OrphanedRawDataGroup
	AggregatedData        []OrphanedAggregatedDataGroup
	BatchLimit            int
	RawRowsFound          int64
	AggregatedRowsFound   int64
	RawRowsDeleted        int64
	AggregatedRowsDeleted int64
	MoreRemaining         bool
	StoppedEarly          bool
	StopReason            string
}

type DB struct {
	*sql.DB
	cleanupMu sync.Mutex
}

func New(path string) (*DB, error) {
	db, err := sql.Open("sqlite3", sqliteDSN(path))
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}

	if !isInMemorySQLitePath(path) {
		if _, err := db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
			db.Close()
			return nil, fmt.Errorf("failed to enable WAL journal mode: %w", err)
		}
	}

	s := &DB{DB: db}
	if err := s.init(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func isInMemorySQLitePath(path string) bool {
	return path == ":memory:" || strings.Contains(path, ":memory:") || strings.Contains(path, "mode=memory")
}

func sqliteDSN(path string) string {
	var params []string
	if !strings.Contains(path, "_foreign_keys=") && !strings.Contains(path, "_fk=") {
		params = append(params, "_foreign_keys=on")
	}
	if !strings.Contains(path, "_busy_timeout=") && !strings.Contains(path, "busy_timeout=") {
		params = append(params, "_busy_timeout=5000")
	}
	if len(params) == 0 {
		return path
	}
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	return path + separator + strings.Join(params, "&")
}

func (d *DB) init() error {
	driver, err := sqlite3.WithInstance(d.DB, &sqlite3.Config{})
	if err != nil {
		return fmt.Errorf("failed to create sqlite3 driver: %w", err)
	}

	src, err := iofs.New(fs, "migrations")
	if err != nil {
		return fmt.Errorf("failed to create iofs source: %w", err)
	}

	m, err := migrate.NewWithInstance("iofs", src, "sqlite3", driver)
	if err != nil {
		return fmt.Errorf("failed to create migrate instance: %w", err)
	}

	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("failed to run migrations: %w", err)
	}

	return nil
}

type Target struct {
	ID                int64
	Name              string
	Address           string
	ProbeType         string
	ProbeConfig       string // JSON
	ProbeInterval     float64
	Timeout           float64
	RetentionPolicies string // JSON
}

type Result struct {
	Time         time.Time
	TargetID     int64
	TimeoutCount int64
	TDigestData  []byte
}

type RawResult struct {
	Time     time.Time
	TargetID int64
	Latency  float64
}

type AggregatedResult struct {
	Time          time.Time
	TargetID      int64
	WindowSeconds int
	TDigestData   []byte
	TimeoutCount  int64
}

type Dashboard struct {
	ID         int64
	Name       string
	IsPublic   bool
	PublicSlug string
}

type DashboardGraph struct {
	ID          int64
	DashboardID int64
	Title       string
	Position    int
	TargetIDs   []int64          // Populated on read
	TargetNames map[int64]string // Populated on read, implementation detail for API
}

func (d *DB) AddTarget(t *Target) (int64, error) {
	if t.ProbeInterval <= 0 {
		t.ProbeInterval = 1.0
	}
	if t.Timeout <= 0 {
		t.Timeout = 5.0
	}
	res, err := d.Exec(`INSERT INTO targets (name, address, probe_type, probe_config, probe_interval, timeout, retention_policies) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		t.Name, t.Address, t.ProbeType, t.ProbeConfig, t.ProbeInterval, t.Timeout, t.RetentionPolicies)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (d *DB) UpdateTarget(t *Target) error {
	if t.ProbeInterval <= 0 {
		t.ProbeInterval = 1.0
	}
	if t.Timeout <= 0 {
		t.Timeout = 5.0
	}
	_, err := d.Exec(`UPDATE targets SET name=?, address=?, probe_type=?, probe_interval=?, timeout=?, retention_policies=? WHERE id=?`,
		t.Name, t.Address, t.ProbeType, t.ProbeInterval, t.Timeout, t.RetentionPolicies, t.ID)
	return err
}

func (d *DB) UpdateTargetAndDeleteWindows(t *Target, removedWindows []int) error {
	if t.ProbeInterval <= 0 {
		t.ProbeInterval = 1.0
	}
	if t.Timeout <= 0 {
		t.Timeout = 5.0
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`UPDATE targets SET name=?, address=?, probe_type=?, probe_interval=?, timeout=?, retention_policies=? WHERE id=?`,
		t.Name, t.Address, t.ProbeType, t.ProbeInterval, t.Timeout, t.RetentionPolicies, t.ID); err != nil {
		return err
	}

	for _, windowSeconds := range removedWindows {
		if windowSeconds <= 0 {
			continue
		}
		if _, err := tx.Exec(`DELETE FROM aggregated_results WHERE target_id = ? AND window_seconds = ?`, t.ID, windowSeconds); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func (d *DB) AddResult(r *Result) error {
	_, err := d.Exec(`INSERT INTO results (time, target_id, timeout_count, tdigest_data) 
		VALUES (?, ?, ?, ?)`,
		r.Time.UTC(), r.TargetID, r.TimeoutCount, r.TDigestData)
	return err
}

func (d *DB) GetTargets() ([]Target, error) {
	rows, err := d.Query(`SELECT id, name, address, probe_type, probe_config, probe_interval, timeout, COALESCE(retention_policies, '[]') FROM targets`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var targets []Target
	for rows.Next() {
		var t Target
		if err := rows.Scan(&t.ID, &t.Name, &t.Address, &t.ProbeType, &t.ProbeConfig, &t.ProbeInterval, &t.Timeout, &t.RetentionPolicies); err != nil {
			return nil, err
		}
		targets = append(targets, t)
	}
	return targets, nil
}

func (d *DB) GetTarget(id int64) (*Target, error) {
	var t Target
	err := d.QueryRow(`SELECT id, name, address, probe_type, probe_config, probe_interval, timeout, COALESCE(retention_policies, '[]') FROM targets WHERE id = ?`, id).Scan(
		&t.ID, &t.Name, &t.Address, &t.ProbeType, &t.ProbeConfig, &t.ProbeInterval, &t.Timeout, &t.RetentionPolicies,
	)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (d *DB) GetResults(targetID int64, limit int) ([]Result, error) {
	rows, err := d.Query(`SELECT time, target_id, timeout_count, tdigest_data 
		FROM results WHERE target_id = ? ORDER BY time DESC LIMIT ?`, targetID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []Result
	for rows.Next() {
		var r Result
		if err := rows.Scan(&r.Time, &r.TargetID, &r.TimeoutCount, &r.TDigestData); err != nil {
			return nil, err
		}
		results = append(results, r)
	}
	return results, nil
}

func (d *DB) GetResultsByTime(targetID int64, start, end time.Time) ([]Result, error) {
	rows, err := d.Query(`SELECT time, target_id, timeout_count, tdigest_data 
		FROM results WHERE target_id = ? AND time >= ? AND time <= ? ORDER BY time ASC`, targetID, start.UTC(), end.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []Result
	for rows.Next() {
		var r Result
		if err := rows.Scan(&r.Time, &r.TargetID, &r.TimeoutCount, &r.TDigestData); err != nil {
			return nil, err
		}
		results = append(results, r)
	}
	return results, nil
}

func (d *DB) DeleteTarget(id int64) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}

	for _, query := range []string{
		`DELETE FROM results WHERE target_id = ?`,
		`DELETE FROM raw_results WHERE target_id = ?`,
		`DELETE FROM aggregated_results WHERE target_id = ?`,
		`DELETE FROM dashboard_graph_targets WHERE target_id = ?`,
		`DELETE FROM targets WHERE id = ?`,
	} {
		if _, err := tx.Exec(query, id); err != nil {
			tx.Rollback()
			return err
		}
	}

	return tx.Commit()
}

func (d *DB) AddRawResults(results []RawResult) error {
	if len(results) == 0 {
		return nil
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}

	// Prepare statement for bulk insert
	stmt, err := tx.Prepare(`INSERT INTO raw_results (time, target_id, latency) VALUES (?, ?, ?)`)
	if err != nil {
		tx.Rollback()
		return err
	}
	defer stmt.Close()

	for _, r := range results {
		_, err = stmt.Exec(r.Time.UTC(), r.TargetID, r.Latency)
		if err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) AddAggregatedResult(r *AggregatedResult) error {
	_, err := d.Exec(`INSERT INTO aggregated_results (time, target_id, window_seconds, tdigest_data, timeout_count) 
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(time, target_id, window_seconds) DO UPDATE SET
		tdigest_data=excluded.tdigest_data,
		timeout_count=excluded.timeout_count`,
		r.Time.UTC(), r.TargetID, r.WindowSeconds, r.TDigestData, r.TimeoutCount)
	return err
}

func (d *DB) AddAggregatedResults(results []*AggregatedResult) error {
	if len(results) == 0 {
		return nil
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}

	stmt, err := tx.Prepare(`INSERT INTO aggregated_results (time, target_id, window_seconds, tdigest_data, timeout_count) 
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(time, target_id, window_seconds) DO UPDATE SET
		tdigest_data=excluded.tdigest_data,
		timeout_count=excluded.timeout_count`)
	if err != nil {
		tx.Rollback()
		return err
	}
	defer stmt.Close()

	for _, r := range results {
		_, err = stmt.Exec(r.Time.UTC(), r.TargetID, r.WindowSeconds, r.TDigestData, r.TimeoutCount)
		if err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) GetLastRollupTime(targetID int64, windowSeconds int) (time.Time, error) {
	var ns sql.NullString
	err := d.QueryRow(`SELECT MAX(time) FROM aggregated_results WHERE target_id = ? AND window_seconds = ?`, targetID, windowSeconds).Scan(&ns)
	if err != nil {
		return time.Time{}, err
	}
	if ns.Valid {
		return parseDBTime(ns.String)
	}
	return time.Time{}, nil
}

func (d *DB) GetRawResults(targetID int64, start, end time.Time, limit int) ([]RawResult, error) {
	query := `SELECT time, target_id, latency FROM raw_results
		WHERE target_id = ? AND time >= ? AND time < ? ORDER BY time ASC`
	args := []any{targetID, start.UTC(), end.UTC()}
	if limit > 0 {
		query = `SELECT time, target_id, latency FROM (
			SELECT time, target_id, latency FROM raw_results
			WHERE target_id = ? AND time >= ? AND time < ? ORDER BY time DESC LIMIT ?
		) ORDER BY time ASC`
		args = append(args, limit)
	}

	rows, err := d.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var res []RawResult
	for rows.Next() {
		var r RawResult
		if err := rows.Scan(&r.Time, &r.TargetID, &r.Latency); err != nil {
			return nil, err
		}
		res = append(res, r)
	}
	return res, nil
}

func (d *DB) GetAggregatedResults(targetID int64, windowSeconds int, start, end time.Time) ([]AggregatedResult, error) {
	rows, err := d.Query(`SELECT time, target_id, window_seconds, tdigest_data, timeout_count 
		FROM aggregated_results 
		WHERE target_id = ? AND window_seconds = ? AND time >= ? AND time < ? ORDER BY time ASC`, targetID, windowSeconds, start.UTC(), end.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var res []AggregatedResult
	for rows.Next() {
		var r AggregatedResult
		if err := rows.Scan(&r.Time, &r.TargetID, &r.WindowSeconds, &r.TDigestData, &r.TimeoutCount); err != nil {
			return nil, err
		}
		res = append(res, r)
	}
	return res, nil
}

func (d *DB) DeleteRawResultsBefore(targetID int64, cutoff time.Time) error {
	_, err := d.Exec(`DELETE FROM raw_results WHERE target_id = ? AND time < ?`, targetID, cutoff.UTC())
	return err
}

func (d *DB) DeleteAggregatedResultsBefore(targetID int64, windowSeconds int, cutoff time.Time) error {
	_, err := d.Exec(`DELETE FROM aggregated_results WHERE target_id = ? AND window_seconds = ? AND time < ?`, targetID, windowSeconds, cutoff.UTC())
	return err
}

func (d *DB) DeleteAggregatedResultsByWindow(targetID int64, windowSeconds int) error {
	_, err := d.Exec(`DELETE FROM aggregated_results WHERE target_id = ? AND window_seconds = ?`, targetID, windowSeconds)
	return err
}

func (d *DB) GetEarliestRawResultTime(targetID int64) (time.Time, error) {
	var ns sql.NullString
	err := d.QueryRow(`SELECT MIN(time) FROM raw_results WHERE target_id = ?`, targetID).Scan(&ns)
	if err != nil {
		return time.Time{}, err
	}
	if ns.Valid {
		return parseDBTime(ns.String)
	}
	return time.Time{}, nil
}

func (d *DB) GetEarliestAggregatedResultTime(targetID int64, windowSeconds int) (time.Time, error) {
	var ns sql.NullString
	err := d.QueryRow(`SELECT MIN(time) FROM aggregated_results WHERE target_id = ? AND window_seconds = ?`, targetID, windowSeconds).Scan(&ns)
	if err != nil {
		return time.Time{}, err
	}
	if ns.Valid {
		return parseDBTime(ns.String)
	}
	return time.Time{}, nil
}

func parseDBTime(s string) (time.Time, error) {
	// Try standard formats
	// SQLite driver usually uses RFC3339Nano or similar
	formats := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05",
	}
	for _, f := range formats {
		if t, err := time.Parse(f, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("failed to parse DB time: %s", s)
}

func (d *DB) GetDBSizeBytes() (int64, error) {
	var pageCount, pageSize int64
	if err := d.QueryRow("PRAGMA page_count").Scan(&pageCount); err != nil {
		return 0, err
	}
	if err := d.QueryRow("PRAGMA page_size").Scan(&pageSize); err != nil {
		return 0, err
	}
	return pageCount * pageSize, nil
}

func (d *DB) GetPageCount() (int64, error) {
	var count int64
	if err := d.QueryRow("PRAGMA page_count").Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

func (d *DB) GetPageSize() (int64, error) {
	var size int64
	if err := d.QueryRow("PRAGMA page_size").Scan(&size); err != nil {
		return 0, err
	}
	return size, nil
}

func (d *DB) GetFreelistCount() (int64, error) {
	var count int64
	if err := d.QueryRow("PRAGMA freelist_count").Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

func (d *DB) GetTDigestStats() ([]TDigestStat, error) {
	// Query pre-computed stats from data_stats table
	// stat_key format: 'agg:<target_id>:<window_seconds>'
	// We need to extract target_id and window_seconds from the key
	// Also join with targets to get retention policies
	rows, err := d.Query(`
		WITH parsed AS (
			SELECT 
				stat_key,
				total_bytes,
				row_count,
				SUBSTR(stat_key, 5) as rest
			FROM data_stats 
			WHERE stat_key LIKE 'agg:%'
		),
		extracted AS (
			SELECT 
				stat_key,
				total_bytes,
				row_count,
				CAST(SUBSTR(rest, 1, INSTR(rest, ':') - 1) AS INTEGER) as target_id,
				CAST(SUBSTR(rest, INSTR(rest, ':') + 1) AS INTEGER) as window_seconds
			FROM parsed
		)
		SELECT 
			t.name,
			e.target_id,
			e.window_seconds,
			e.total_bytes,
			e.row_count,
			COALESCE(t.retention_policies, '[]')
		FROM extracted e
		JOIN targets t ON e.target_id = t.id
		WHERE e.row_count > 0
		ORDER BY e.total_bytes DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var stats []TDigestStat
	for rows.Next() {
		var s TDigestStat
		var retentionPoliciesJSON string
		if err := rows.Scan(&s.TargetName, &s.TargetID, &s.WindowSeconds, &s.TotalBytes, &s.Count, &retentionPoliciesJSON); err != nil {
			return nil, err
		}
		if s.Count > 0 {
			s.AvgBytes = float64(s.TotalBytes) / float64(s.Count)
		}

		// Parse retention policies to find retention for this window
		type retentionPolicy struct {
			Window    int   `json:"window"`
			Retention int64 `json:"retention"`
		}
		var policies []retentionPolicy
		json.Unmarshal([]byte(retentionPoliciesJSON), &policies)
		for _, p := range policies {
			if p.Window == s.WindowSeconds {
				s.RetentionSeconds = p.Retention
				break
			}
		}

		// Calculate estimated total bytes based on retention
		// EstimatedTotalBytes = (RetentionSeconds / WindowSeconds) * AvgBytes
		if s.WindowSeconds > 0 && s.RetentionSeconds > 0 && s.AvgBytes > 0 {
			estimatedBlobs := float64(s.RetentionSeconds) / float64(s.WindowSeconds)
			s.EstimatedTotalBytes = int64(estimatedBlobs * s.AvgBytes)
		}

		stats = append(stats, s)
	}
	return stats, nil
}

func (d *DB) GetRawStats() (*RawStats, error) {
	// Query pre-computed stats from data_stats table
	var count, totalBytes int64
	err := d.QueryRow(`
		SELECT COALESCE(row_count, 0), COALESCE(total_bytes, 0) 
		FROM data_stats 
		WHERE stat_key = 'raw_count'
	`).Scan(&count, &totalBytes)
	if err == sql.ErrNoRows {
		// No stats yet (empty table)
		return &RawStats{Count: 0, TotalBytes: 0}, nil
	}
	if err != nil {
		return nil, err
	}
	return &RawStats{
		Count:      count,
		TotalBytes: totalBytes,
	}, nil
}

const orphanedDataCleanupBatchLimit = 100000
const orphanedDataCleanupDeleteChunkSize = 1000

func (d *DB) DeleteOrphanedData() (*OrphanedDataCleanupReport, error) {
	d.cleanupMu.Lock()
	defer d.cleanupMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()

	conn, err := d.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	var prevBusyTimeout int
	hasPrevBusyTimeout := conn.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&prevBusyTimeout) == nil
	if _, err := conn.ExecContext(ctx, `PRAGMA busy_timeout = 1000`); err != nil {
		return nil, err
	}
	if hasPrevBusyTimeout {
		defer func() {
			_, _ = conn.ExecContext(context.Background(), fmt.Sprintf(`PRAGMA busy_timeout = %d`, prevBusyTimeout))
		}()
	}

	report := &OrphanedDataCleanupReport{BatchLimit: orphanedDataCleanupBatchLimit}

	rawRows, err := conn.QueryContext(ctx, `
		SELECT r.rowid, r.target_id
		FROM raw_results r
		LEFT JOIN targets t ON t.id = r.target_id
		WHERE t.id IS NULL
		ORDER BY r.rowid
		LIMIT ?
	`, orphanedDataCleanupBatchLimit)
	if err != nil {
		if isCleanupBusyError(err) {
			report.StoppedEarly = true
			report.StopReason = "The database stayed busy while looking for orphaned raw data."
			return report, nil
		}
		return nil, err
	}
	rawRowIDs := make([]int64, 0, orphanedDataCleanupBatchLimit)
	rawGroups := map[int64]int64{}
	for rawRows.Next() {
		var rowID, targetID int64
		if err := rawRows.Scan(&rowID, &targetID); err != nil {
			rawRows.Close()
			return nil, err
		}
		rawRowIDs = append(rawRowIDs, rowID)
		rawGroups[targetID]++
	}
	if err := rawRows.Err(); err != nil {
		rawRows.Close()
		if isCleanupBusyError(err) {
			report.StoppedEarly = true
			report.StopReason = "The database stayed busy while looking for orphaned raw data."
			return report, nil
		}
		return nil, err
	}
	rawRows.Close()
	for targetID, count := range rawGroups {
		report.RawData = append(report.RawData, OrphanedRawDataGroup{TargetID: targetID, Count: count})
		report.RawRowsFound += count
	}
	sort.Slice(report.RawData, func(i, j int) bool {
		return report.RawData[i].TargetID < report.RawData[j].TargetID
	})

	aggregatedRows, err := conn.QueryContext(ctx, `
		SELECT a.rowid, a.target_id, a.window_seconds, COALESCE(LENGTH(a.tdigest_data), 0)
		FROM aggregated_results a
		LEFT JOIN targets t ON t.id = a.target_id
		WHERE t.id IS NULL
		ORDER BY a.rowid
		LIMIT ?
	`, orphanedDataCleanupBatchLimit)
	if err != nil {
		if isCleanupBusyError(err) {
			report.StoppedEarly = true
			report.StopReason = "The database stayed busy while looking for orphaned aggregated data."
			return report, nil
		}
		return nil, err
	}
	aggregatedRowIDs := make([]int64, 0, orphanedDataCleanupBatchLimit)
	aggregatedGroups := map[string]*OrphanedAggregatedDataGroup{}
	for aggregatedRows.Next() {
		var rowID, targetID, totalBytes int64
		var windowSeconds int
		if err := aggregatedRows.Scan(&rowID, &targetID, &windowSeconds, &totalBytes); err != nil {
			aggregatedRows.Close()
			return nil, err
		}
		aggregatedRowIDs = append(aggregatedRowIDs, rowID)
		key := fmt.Sprintf("%d:%d", targetID, windowSeconds)
		group := aggregatedGroups[key]
		if group == nil {
			group = &OrphanedAggregatedDataGroup{TargetID: targetID, WindowSeconds: windowSeconds}
			aggregatedGroups[key] = group
		}
		group.Count++
		group.TotalBytes += totalBytes
	}
	if err := aggregatedRows.Err(); err != nil {
		aggregatedRows.Close()
		if isCleanupBusyError(err) {
			report.StoppedEarly = true
			report.StopReason = "The database stayed busy while looking for orphaned aggregated data."
			return report, nil
		}
		return nil, err
	}
	aggregatedRows.Close()
	for _, group := range aggregatedGroups {
		report.AggregatedData = append(report.AggregatedData, *group)
		report.AggregatedRowsFound += group.Count
	}
	sort.Slice(report.AggregatedData, func(i, j int) bool {
		if report.AggregatedData[i].TargetID == report.AggregatedData[j].TargetID {
			return report.AggregatedData[i].WindowSeconds < report.AggregatedData[j].WindowSeconds
		}
		return report.AggregatedData[i].TargetID < report.AggregatedData[j].TargetID
	})

	rawDeleted, stopped, err := deleteOrphanedRowIDsInChunks(ctx, conn, "raw_results", rawRowIDs)
	if err != nil {
		return nil, err
	}
	report.RawRowsDeleted = rawDeleted
	if stopped {
		report.StoppedEarly = true
		report.StopReason = "The database stayed busy while deleting orphaned raw data."
		report.MoreRemaining = true
		return report, nil
	}

	aggregatedDeleted, stopped, err := deleteOrphanedRowIDsInChunks(ctx, conn, "aggregated_results", aggregatedRowIDs)
	if err != nil {
		return nil, err
	}
	report.AggregatedRowsDeleted = aggregatedDeleted
	if stopped {
		report.StoppedEarly = true
		report.StopReason = "The database stayed busy while deleting orphaned aggregated data."
		report.MoreRemaining = true
		return report, nil
	}

	report.MoreRemaining = len(rawRowIDs) == orphanedDataCleanupBatchLimit || len(aggregatedRowIDs) == orphanedDataCleanupBatchLimit

	return report, nil
}

func deleteOrphanedRowIDsInChunks(ctx context.Context, conn *sql.Conn, table string, rowIDs []int64) (int64, bool, error) {
	var deleted int64
	for start := 0; start < len(rowIDs); start += orphanedDataCleanupDeleteChunkSize {
		end := start + orphanedDataCleanupDeleteChunkSize
		if end > len(rowIDs) {
			end = len(rowIDs)
		}

		chunkDeleted, stopped, err := deleteOrphanedRowIDChunk(ctx, conn, table, rowIDs[start:end])
		deleted += chunkDeleted
		if err != nil || stopped {
			return deleted, stopped, err
		}
	}
	return deleted, false, nil
}

func deleteOrphanedRowIDChunk(ctx context.Context, conn *sql.Conn, table string, rowIDs []int64) (int64, bool, error) {
	for {
		if err := ctx.Err(); err != nil {
			if isCleanupBusyError(err) {
				return 0, true, nil
			}
			return 0, false, err
		}

		deleted, err := deleteOrphanedRowIDChunkOnce(ctx, conn, table, rowIDs)
		if err == nil {
			return deleted, false, nil
		}
		if !isCleanupBusyError(err) {
			return 0, false, err
		}
	}
}

func deleteOrphanedRowIDChunkOnce(ctx context.Context, conn *sql.Conn, table string, rowIDs []int64) (int64, error) {
	if len(rowIDs) == 0 {
		return 0, nil
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	result, err := tx.ExecContext(
		ctx,
		`DELETE FROM `+table+` WHERE rowid IN (`+placeholders(len(rowIDs))+`) AND target_id NOT IN (SELECT id FROM targets)`,
		int64sToAnys(rowIDs)...,
	)
	if err != nil {
		return 0, err
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return deleted, nil
}

func isCleanupBusyError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "database is locked") || strings.Contains(msg, "database table is locked")
}

func placeholders(count int) string {
	return strings.TrimRight(strings.Repeat("?,", count), ",")
}

func int64sToAnys(values []int64) []any {
	args := make([]any, len(values))
	for i, value := range values {
		args[i] = value
	}
	return args
}

// Dashboard methods

func (d *DB) AddDashboard(dash *Dashboard) (int64, error) {
	if dash.IsPublic && dash.PublicSlug == "" {
		slug, err := GenerateSlug(16)
		if err != nil {
			return 0, err
		}
		dash.PublicSlug = slug
	}
	res, err := d.Exec(`INSERT INTO dashboards (name, is_public, public_slug) VALUES (?, ?, ?)`,
		dash.Name, dash.IsPublic, sql.NullString{String: dash.PublicSlug, Valid: dash.PublicSlug != ""})
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (d *DB) UpdateDashboard(dash *Dashboard) error {
	_, err := d.Exec(`UPDATE dashboards SET name=?, is_public=?, public_slug=? WHERE id=?`,
		dash.Name, dash.IsPublic, sql.NullString{String: dash.PublicSlug, Valid: dash.PublicSlug != ""}, dash.ID)
	return err
}

func (d *DB) GetDashboards() ([]Dashboard, error) {
	rows, err := d.Query(`SELECT id, name, COALESCE(is_public, 0), COALESCE(public_slug, '') FROM dashboards ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var dashboards []Dashboard
	for rows.Next() {
		var dash Dashboard
		if err := rows.Scan(&dash.ID, &dash.Name, &dash.IsPublic, &dash.PublicSlug); err != nil {
			return nil, err
		}
		dashboards = append(dashboards, dash)
	}
	return dashboards, nil
}

func (d *DB) GetDashboard(id int64) (*Dashboard, error) {
	var dash Dashboard
	err := d.QueryRow(`SELECT id, name, COALESCE(is_public, 0), COALESCE(public_slug, '') FROM dashboards WHERE id = ?`, id).Scan(
		&dash.ID, &dash.Name, &dash.IsPublic, &dash.PublicSlug)
	if err != nil {
		return nil, err
	}
	return &dash, nil
}

func (d *DB) DeleteDashboard(id int64) error {
	// Dashboard graphs and their targets will be deleted via CASCADE
	_, err := d.Exec(`DELETE FROM dashboards WHERE id = ?`, id)
	return err
}

func (d *DB) AddDashboardGraph(g *DashboardGraph) (int64, error) {
	res, err := d.Exec(`INSERT INTO dashboard_graphs (dashboard_id, title, position) VALUES (?, ?, ?)`,
		g.DashboardID, g.Title, g.Position)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (d *DB) UpdateDashboardGraph(g *DashboardGraph) error {
	res, err := d.Exec(`UPDATE dashboard_graphs SET title=?, position=? WHERE id=? AND dashboard_id=?`,
		g.Title, g.Position, g.ID, g.DashboardID)
	if err != nil {
		return err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (d *DB) GetDashboardGraphs(dashboardID int64) ([]DashboardGraph, error) {
	rows, err := d.Query(`SELECT id, dashboard_id, title, position FROM dashboard_graphs WHERE dashboard_id = ? ORDER BY position`, dashboardID)
	if err != nil {
		return nil, err
	}

	var graphs []DashboardGraph
	for rows.Next() {
		var g DashboardGraph
		if err := rows.Scan(&g.ID, &g.DashboardID, &g.Title, &g.Position); err != nil {
			rows.Close()
			return nil, err
		}
		graphs = append(graphs, g)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	for i := range graphs {
		// Fetch target IDs and names for this graph
		targetRows, err := d.Query(`
			SELECT dgt.target_id, t.name 
			FROM dashboard_graph_targets dgt
			JOIN targets t ON dgt.target_id = t.id 
			WHERE dgt.graph_id = ?`, graphs[i].ID)
		if err != nil {
			return nil, err
		}
		graphs[i].TargetNames = make(map[int64]string)
		for targetRows.Next() {
			var tid int64
			var tName string
			if err := targetRows.Scan(&tid, &tName); err != nil {
				targetRows.Close()
				return nil, err
			}
			graphs[i].TargetIDs = append(graphs[i].TargetIDs, tid)
			graphs[i].TargetNames[tid] = tName
		}
		if err := targetRows.Err(); err != nil {
			targetRows.Close()
			return nil, err
		}
		if err := targetRows.Close(); err != nil {
			return nil, err
		}
	}
	return graphs, nil
}

func (d *DB) DeleteDashboardGraph(id, dashboardID int64) error {
	// Graph target links will be deleted via CASCADE
	res, err := d.Exec(`DELETE FROM dashboard_graphs WHERE id = ? AND dashboard_id = ?`, id, dashboardID)
	if err != nil {
		return err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (d *DB) SetGraphTargets(graphID int64, targetIDs []int64) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}

	// Delete existing targets for this graph
	_, err = tx.Exec(`DELETE FROM dashboard_graph_targets WHERE graph_id = ?`, graphID)
	if err != nil {
		tx.Rollback()
		return err
	}

	// Insert new targets
	stmt, err := tx.Prepare(`INSERT INTO dashboard_graph_targets (graph_id, target_id) VALUES (?, ?)`)
	if err != nil {
		tx.Rollback()
		return err
	}
	defer stmt.Close()

	for _, tid := range targetIDs {
		_, err = stmt.Exec(graphID, tid)
		if err != nil {
			tx.Rollback()
			return err
		}
	}

	return tx.Commit()
}

// GenerateSlug creates a random URL-safe slug of the specified length
func GenerateSlug(length int) (string, error) {
	// Generate random bytes (we need more bytes because base64 encoding expands)
	bytes := make([]byte, length)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	// Use URL-safe base64 encoding and trim to desired length
	slug := base64.URLEncoding.EncodeToString(bytes)
	// Remove padding and limit to length
	slug = slug[:length]
	return slug, nil
}

func (d *DB) GetDashboardBySlug(slug string) (*Dashboard, error) {
	if slug == "" {
		return nil, sql.ErrNoRows
	}
	var dash Dashboard
	err := d.QueryRow(`SELECT id, name, COALESCE(is_public, 0), COALESCE(public_slug, '') 
		FROM dashboards WHERE public_slug = ? AND is_public = 1`, slug).Scan(
		&dash.ID, &dash.Name, &dash.IsPublic, &dash.PublicSlug)
	if err != nil {
		return nil, err
	}
	return &dash, nil
}

func (d *DB) RegenerateDashboardSlug(id int64) (string, error) {
	slug, err := GenerateSlug(16)
	if err != nil {
		return "", err
	}
	_, err = d.Exec(`UPDATE dashboards SET public_slug = ? WHERE id = ?`, slug, id)
	if err != nil {
		return "", err
	}
	return slug, nil
}
