package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log"
	"math"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
	"vaportrail/internal/config"
	"vaportrail/internal/db"

	"sort"
	"vaportrail/internal/probe"
	"vaportrail/internal/scheduler"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

//go:embed templates/*.html
var templatesJS embed.FS

//go:embed static
var staticFS embed.FS

type PageData struct {
	Name        string
	NeedsCharts bool
	ActiveNav   string
}

type GraphPageData struct {
	*db.Target
	NeedsCharts bool
	ActiveNav   string
}

type PublicDashboardPageData struct {
	*db.Dashboard
	NeedsCharts bool
}

type Server struct {
	cfg       *config.ServerConfig
	db        *db.DB
	scheduler *scheduler.Scheduler
	router    *chi.Mux
	templates *template.Template
}

func formatByteSize(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

func formatDurationSeconds(v any) string {
	var seconds int64
	switch x := v.(type) {
	case int:
		seconds = int64(x)
	case int64:
		seconds = x
	case int32:
		seconds = int64(x)
	case uint:
		seconds = int64(x)
	case uint64:
		seconds = int64(x)
	default:
		return "-"
	}
	if seconds <= 0 {
		return "-"
	}
	const (
		minute = 60
		hour   = 60 * minute
		day    = 24 * hour
		month  = 30 * day
		year   = 365 * day
	)
	switch {
	case seconds >= year:
		years := float64(seconds) / float64(year)
		if years == float64(int(years)) {
			return fmt.Sprintf("%dy", int(years))
		}
		return fmt.Sprintf("%.1fy", years)
	case seconds >= month:
		months := float64(seconds) / float64(month)
		if months == float64(int(months)) {
			return fmt.Sprintf("%dmo", int(months))
		}
		return fmt.Sprintf("%.1fmo", months)
	case seconds >= day:
		days := float64(seconds) / float64(day)
		if days == float64(int(days)) {
			return fmt.Sprintf("%dd", int(days))
		}
		return fmt.Sprintf("%.1fd", days)
	case seconds >= hour:
		hours := float64(seconds) / float64(hour)
		if hours == float64(int(hours)) {
			return fmt.Sprintf("%dh", int(hours))
		}
		return fmt.Sprintf("%.1fh", hours)
	case seconds >= minute:
		mins := float64(seconds) / float64(minute)
		if mins == float64(int(mins)) {
			return fmt.Sprintf("%dm", int(mins))
		}
		return fmt.Sprintf("%.1fm", mins)
	default:
		return fmt.Sprintf("%ds", seconds)
	}
}

func formatInt(v any) string {
	var n int64
	switch x := v.(type) {
	case int:
		n = int64(x)
	case int64:
		n = x
	case int32:
		n = int64(x)
	case int16:
		n = int64(x)
	case int8:
		n = int64(x)
	case uint:
		return formatIntDigits(strconv.FormatUint(uint64(x), 10))
	case uint64:
		return formatIntDigits(strconv.FormatUint(x, 10))
	case uint32:
		return formatIntDigits(strconv.FormatUint(uint64(x), 10))
	default:
		return fmt.Sprintf("%v", v)
	}
	s := strconv.FormatInt(n, 10)
	if strings.HasPrefix(s, "-") {
		return "-" + formatIntDigits(s[1:])
	}
	return formatIntDigits(s)
}

func formatIntDigits(digits string) string {
	if len(digits) <= 3 {
		return digits
	}
	var b strings.Builder
	b.Grow(len(digits) + (len(digits)-1)/3)
	rem := len(digits) % 3
	if rem > 0 {
		b.WriteString(digits[:rem])
		b.WriteByte(',')
	}
	for i := rem; i < len(digits); i += 3 {
		if i > rem {
			b.WriteByte(',')
		}
		b.WriteString(digits[i : i+3])
	}
	return b.String()
}

func New(cfg *config.ServerConfig, database *db.DB, sched *scheduler.Scheduler) *Server {
	funcMap := template.FuncMap{
		"byteSize":       formatByteSize,
		"formatDuration": formatDurationSeconds,
		"formatInt":      formatInt,
		"printf":         fmt.Sprintf,
	}

	tmpl, err := template.New("").Funcs(funcMap).ParseFS(templatesJS, "templates/*.html")
	if err != nil {
		panic(err)
	}

	s := &Server{
		cfg:       cfg,
		db:        database,
		scheduler: sched,
		router:    chi.NewRouter(),
		templates: tmpl,
	}
	s.routes()
	return s
}

func (s *Server) routes() {
	s.router.Use(middleware.Logger)
	s.router.Use(middleware.Recoverer)
	s.router.Get("/", s.handleDashboard)
	s.router.Get("/api/targets", s.handleGetTargets)
	s.router.Post("/api/targets", s.handleCreateTarget)
	s.router.Put("/api/targets/{id}", s.handleUpdateTarget)
	s.router.Delete("/api/targets/{id}", s.handleDeleteTarget)
	s.router.Get("/api/results/{id}", s.handleGetResults)
	s.router.Get("/graph/{id}", s.handleGraph)
	s.router.Get("/status", s.handleStatus)
	s.router.Post("/status/cleanup-orphaned-data", s.handleStatusCleanupOrphanedData)
	s.router.Get("/favicon.png", s.handleFavicon)
	s.router.Get("/static/*", s.handleStatic)

	// Dashboard routes
	s.router.Get("/api/dashboards", s.handleGetDashboards)
	s.router.Post("/api/dashboards", s.handleCreateDashboard)
	s.router.Put("/api/dashboards/{id}", s.handleUpdateDashboard)
	s.router.Delete("/api/dashboards/{id}", s.handleDeleteDashboard)
	s.router.Get("/api/dashboards/{id}/graphs", s.handleGetDashboardGraphs)
	s.router.Post("/api/dashboards/{id}/graphs", s.handleCreateDashboardGraph)
	s.router.Put("/api/dashboards/{dashboardId}/graphs/{graphId}", s.handleUpdateDashboardGraph)
	s.router.Delete("/api/dashboards/{dashboardId}/graphs/{graphId}", s.handleDeleteDashboardGraph)

	// Dashboard pages
	s.router.Get("/dashboards/create", s.handleDashboardCreatePage)
	s.router.Get("/dashboards/view", s.handleDashboardViewPage)

	// Public dashboard routes
	s.router.Get("/public/{slug}", s.handlePublicDashboard)
	s.router.Get("/public/{slug}/graphs", s.handlePublicDashboardGraphs)
	s.router.Get("/public/{slug}/results/{targetId}", s.handlePublicDashboardResults)
	s.router.Post("/api/dashboards/{id}/regenerate-slug", s.handleRegenerateDashboardSlug)
}

func (s *Server) Start() error {
	return http.ListenAndServe(":"+strconv.Itoa(s.cfg.HTTPPort), s.router)
}

const (
	minProbeDurationSeconds = 0.001
	maxProbeDurationSeconds = 86400.0
)

func validateTargetDurations(t *db.Target) error {
	var err error
	if t.ProbeInterval, err = validateDurationSeconds("probe interval", t.ProbeInterval, 1.0); err != nil {
		return err
	}
	if t.Timeout, err = validateDurationSeconds("timeout", t.Timeout, 5.0); err != nil {
		return err
	}
	return nil
}

func validateDurationSeconds(name string, val, defaultVal float64) (float64, error) {
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, fmt.Errorf("invalid %s: must be a finite number", name)
	}
	if val == 0 {
		return defaultVal, nil
	}
	if val < 0 {
		return 0, fmt.Errorf("invalid %s: must be positive", name)
	}
	if val < minProbeDurationSeconds {
		return 0, fmt.Errorf("invalid %s: must be at least %.3f seconds", name, minProbeDurationSeconds)
	}
	if val > maxProbeDurationSeconds {
		return 0, fmt.Errorf("invalid %s: must be at most %.0f seconds", name, maxProbeDurationSeconds)
	}
	return val, nil
}

func (s *Server) handleCreateTarget(w http.ResponseWriter, r *http.Request) {
	var t db.Target
	if err := json.NewDecoder(r.Body).Decode(&t); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Basic validation

	if t.RetentionPolicies != "" {
		var policies []scheduler.RetentionPolicy
		// First unmarshal to check JSON validity
		if err := json.Unmarshal([]byte(t.RetentionPolicies), &policies); err != nil {
			http.Error(w, "Invalid retention policies JSON", http.StatusBadRequest)
			return
		}
		// Then validate policies logic (this also sorts them)
		if err := scheduler.ValidateRetentionPolicies(policies); err != nil {
			http.Error(w, "Invalid retention policies: "+err.Error(), http.StatusBadRequest)
			return
		}
		// Re-serialize sorted policies
		sortedJSON, _ := json.Marshal(policies)
		t.RetentionPolicies = string(sortedJSON)
	}

	if t.Name == "" || t.Address == "" || t.ProbeType == "" {
		http.Error(w, "Missing required fields", http.StatusBadRequest)
		return
	}

	if err := validateTargetDurations(&t); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Check for valid probe type
	if _, err := probe.GetConfig(t.ProbeType, t.Address); err != nil {
		http.Error(w, "Invalid probe type", http.StatusBadRequest)
		return
	}

	// Drop any user provided config
	t.ProbeConfig = ""

	// Apply default retention policies if not provided
	if t.RetentionPolicies == "" {
		t.RetentionPolicies = scheduler.DefaultPoliciesJSON()
	}

	id, err := s.db.AddTarget(&t)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	t.ID = id
	// Notify scheduler
	if s.scheduler != nil {
		s.scheduler.AddTarget(t)
	}

	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(t)
}

func (s *Server) handleDeleteTarget(w http.ResponseWriter, r *http.Request) {
	idStr := chi.URLParam(r, "id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	var existingTarget *db.Target
	if s.scheduler != nil {
		if t, err := s.db.GetTarget(id); err == nil {
			existingTarget = t
		}
		s.scheduler.RemoveTarget(id)
	}

	if err := s.db.DeleteTarget(id); err != nil {
		if s.scheduler != nil && existingTarget != nil {
			s.scheduler.AddTarget(*existingTarget)
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleUpdateTarget(w http.ResponseWriter, r *http.Request) {
	idStr := chi.URLParam(r, "id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	// Fetch existing target to compare retention policies
	existingTarget, err := s.db.GetTarget(id)
	if err != nil {
		http.Error(w, "Target not found", http.StatusNotFound)
		return
	}

	var t db.Target
	if err := json.NewDecoder(r.Body).Decode(&t); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	t.ID = id

	var removedWindows []int
	if t.RetentionPolicies == "" {
		t.RetentionPolicies = existingTarget.RetentionPolicies
	} else {
		var newPolicies []scheduler.RetentionPolicy
		if err := json.Unmarshal([]byte(t.RetentionPolicies), &newPolicies); err != nil {
			http.Error(w, "Invalid retention policies JSON", http.StatusBadRequest)
			return
		}
		// Validate (this also sorts them)
		if err := scheduler.ValidateRetentionPolicies(newPolicies); err != nil {
			http.Error(w, "Invalid retention policies: "+err.Error(), http.StatusBadRequest)
			return
		}
		// Re-serialize sorted policies
		sortedJSON, _ := json.Marshal(newPolicies)
		t.RetentionPolicies = string(sortedJSON)

		// Detect removed retention policies to delete their data atomically with the target update
		oldPolicies, _ := scheduler.GetRetentionPolicies(*existingTarget)
		newWindowSet := make(map[int]bool, len(newPolicies))
		for _, p := range newPolicies {
			newWindowSet[p.Window] = true
		}
		for _, oldP := range oldPolicies {
			if oldP.Window > 0 && !newWindowSet[oldP.Window] {
				removedWindows = append(removedWindows, oldP.Window)
			}
		}
	}

	if t.Name == "" || t.Address == "" || t.ProbeType == "" {
		http.Error(w, "Missing required fields", http.StatusBadRequest)
		return
	}
	if err := validateTargetDurations(&t); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if _, err := probe.GetConfig(t.ProbeType, t.Address); err != nil {
		http.Error(w, "Invalid probe type", http.StatusBadRequest)
		return
	}

	if err := s.db.UpdateTargetAndDeleteWindows(&t, removedWindows); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Update scheduler
	if s.scheduler != nil {
		s.scheduler.RemoveTarget(id)
		s.scheduler.AddTarget(t)
	}

	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(t)
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	data := PageData{
		NeedsCharts: true,
		ActiveNav:   "targets",
	}
	if err := s.templates.ExecuteTemplate(w, "dashboard.html", data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (s *Server) handleGetTargets(w http.ResponseWriter, r *http.Request) {
	targets, err := s.db.GetTargets()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if targets == nil {
		targets = []db.Target{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(targets)
}

type APIResult struct {
	Time          time.Time
	TargetID      int64
	MinNS         int64
	MaxNS         int64
	AvgNS         int64
	P0            float64
	P1            float64
	P25           float64
	P50           float64
	P75           float64
	P99           float64
	P100          float64
	Percentiles   []float64 // 0th, 5th, 10th... 100th
	TimeoutCount  int64
	ProbeCount    int64
	WindowSeconds int
}

func sanitizeFloat(f float64) float64 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0.0
	}
	return f
}

func (s *Server) handleGetResults(w http.ResponseWriter, r *http.Request) {
	idStr := chi.URLParam(r, "id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	startStr := r.URL.Query().Get("start")
	endStr := r.URL.Query().Get("end")

	var start, end time.Time
	var window int
	// Fetch target to get retention policies
	target, err := s.db.GetTarget(id)
	if err != nil {
		// If target not found, we can't really determine policies.
		// Return 404 or just fail? The ID validation passed int parsing but DB check might fail.
		http.Error(w, "Target not found: "+err.Error(), http.StatusNotFound)
		return
	}

	if startStr != "" && endStr != "" {
		start, err = time.Parse(time.RFC3339, startStr)
		if err != nil {
			http.Error(w, "Invalid start time", http.StatusBadRequest)
			return
		}
		start = start.UTC()
		end, err = time.Parse(time.RFC3339, endStr)
		if err != nil {
			http.Error(w, "Invalid end time", http.StatusBadRequest)
			return
		}
		end = end.UTC()
	} else {
		// Default view (last hour)
		end = time.Now().UTC()
		start = end.Add(-1 * time.Hour)
	}

	// Dynamic Window Selection
	// Goal: < 1000 datapoints
	durationSeconds := end.Sub(start).Seconds()
	desiredWindow := max(int(durationSeconds/1000.0), 1)

	policies, err := scheduler.GetRetentionPolicies(*target)
	if err != nil {
		http.Error(w, "Target has no retention policies configured", http.StatusInternalServerError)
		return
	}

	// Collect available windows from policies (and 0 for raw if 0 exists)
	// Actually policies usually define what we HAVE.
	// We want to pick the smallest window >= desiredWindow
	// availableWindows should include those defined in policies.

	var availableWindows []int
	for _, p := range policies {
		if p.Window > 0 {
			availableWindows = append(availableWindows, p.Window)
		}
	}
	sort.Ints(availableWindows)

	// Pick best window
	window = -1
	for _, w := range availableWindows {
		if w >= desiredWindow {
			window = w
			break
		}
	}

	// If no window found (all smaller than desired? Or desired is huge?)
	// If window is still -1, it means desiredWindow > all available windows.
	// Pick the largest one.
	if window == -1 && len(availableWindows) > 0 {
		window = availableWindows[len(availableWindows)-1]
	}

	// If we still don't have a window (e.g. policies empty?), default to 60
	if window == -1 {
		window = 60
	}

	apiResults := make([]APIResult, 0)

	if r.URL.Query().Get("raw") == "true" {
		// Fetch up to 1001 newest raw samples (returned in ASC order) so we can detect
		// exact truncation and return the newest 1000 samples with an explicit header.
		const maxRawResults = 1000
		rawResults, err := s.db.GetRawResults(id, start, end, maxRawResults+1)
		if err != nil {
			http.Error(w, "Failed to get raw results: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if len(rawResults) > maxRawResults {
			rawResults = rawResults[len(rawResults)-maxRawResults:]
			w.Header().Set("X-VaporTrail-Raw-Truncated", "true")
		} else {
			w.Header().Set("X-VaporTrail-Raw-Truncated", "false")
		}

		for _, rr := range rawResults {
			var apiRes APIResult
			if rr.Latency < 0 {
				apiRes = APIResult{
					Time:         rr.Time,
					TargetID:     rr.TargetID,
					ProbeCount:   0,
					TimeoutCount: 1,
				}
			} else {
				apiRes = APIResult{
					Time:         rr.Time,
					TargetID:     rr.TargetID,
					ProbeCount:   1,
					TimeoutCount: 0,
					MinNS:        int64(rr.Latency),
					MaxNS:        int64(rr.Latency),
					AvgNS:        int64(rr.Latency), // Set Avg to latency for simple display usually
					P0:           rr.Latency,
					P100:         rr.Latency,
					P50:          rr.Latency, // Median is the value itself
				}
			}
			apiResults = append(apiResults, apiRes)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(apiResults)
		return
	}

	results, err := s.db.GetAggregatedResults(id, window, start, end)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	for _, res := range results {
		apiRes := APIResult{
			Time:          res.Time,
			TargetID:      res.TargetID,
			TimeoutCount:  res.TimeoutCount,
			ProbeCount:    0, // Will be populated from TDigest if available
			WindowSeconds: res.WindowSeconds,
		}

		if len(res.TDigestData) > 0 {
			td, err := db.DeserializeTDigest(res.TDigestData)
			if err == nil {
				// Compute average from centroids
				var totalMass, weightedSum float64
				td.ForEachCentroid(func(mean float64, count uint64) bool {
					totalMass += float64(count)
					weightedSum += mean * float64(count)
					return true
				})
				if totalMass > 0 {
					apiRes.AvgNS = int64(weightedSum / totalMass)
				}

				apiRes.ProbeCount = int64(td.Count())
				apiRes.P0 = sanitizeFloat(td.Quantile(0.0))
				apiRes.P1 = sanitizeFloat(td.Quantile(0.01))
				apiRes.P25 = sanitizeFloat(td.Quantile(0.25))
				apiRes.P50 = sanitizeFloat(td.Quantile(0.5))
				apiRes.P75 = sanitizeFloat(td.Quantile(0.75))
				apiRes.P99 = sanitizeFloat(td.Quantile(0.99))
				apiRes.P100 = sanitizeFloat(td.Quantile(1.0))

				apiRes.MinNS = int64(apiRes.P0)
				apiRes.MaxNS = int64(apiRes.P100)

				// Calculate every 5th percentile
				apiRes.Percentiles = make([]float64, 21)
				for i := 0; i <= 20; i++ {
					p := float64(i) * 0.05
					apiRes.Percentiles[i] = sanitizeFloat(td.Quantile(p))
				}
			}
		}
		apiResults = append(apiResults, apiRes)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(apiResults)
}

func (s *Server) handleGraph(w http.ResponseWriter, r *http.Request) {
	idStr := chi.URLParam(r, "id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	target, err := s.db.GetTarget(id)
	if err != nil {
		http.Error(w, "Target not found: "+err.Error(), http.StatusNotFound)
		return
	}

	data := GraphPageData{
		Target:      target,
		NeedsCharts: true,
		ActiveNav:   "targets",
	}
	if err := s.templates.ExecuteTemplate(w, "graph.html", data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

type StatusPageTimings struct {
	DBSize        time.Duration
	PageCount     time.Duration
	PageSize      time.Duration
	FreelistCount time.Duration
	TDigestStats  time.Duration
	RawStats      time.Duration
}

type StatusPageData struct {
	Name          string
	NeedsCharts   bool
	ActiveNav     string
	DBSize        int64
	PageCount     int64
	PageSize      int64
	FreelistCount int64
	TDigestStats  []db.TDigestStat
	RawStats      *db.RawStats
	Timings       StatusPageTimings
	CleanupReport *db.OrphanedDataCleanupReport
	StatusError   string
}

func (s StatusPageData) DBSizeString() string {
	return formatByteSize(s.DBSize)
}

func (s StatusPageData) ReclaimableBytes() int64 {
	if s.FreelistCount <= 0 || s.PageSize <= 0 {
		return 0
	}
	return s.FreelistCount * s.PageSize
}

type statusTimingsJSON struct {
	DBSize        string `json:"dbSize"`
	PageCount     string `json:"pageCount"`
	PageSize      string `json:"pageSize"`
	FreelistCount string `json:"freelistCount"`
	TDigestStats  string `json:"tdigestStats"`
	RawStats      string `json:"rawStats"`
}

type statusCleanupJSONResponse struct {
	Report           *db.OrphanedDataCleanupReport `json:"report"`
	StatusError      string                        `json:"statusError"`
	DBSizeString     string                        `json:"dbSizeString"`
	PageCount        int64                         `json:"pageCount"`
	PageSize         int64                         `json:"pageSize"`
	FreelistCount    int64                         `json:"freelistCount"`
	ReclaimableBytes int64                         `json:"reclaimableBytes"`
	RawStats         *db.RawStats                  `json:"rawStats"`
	TDigestStats     []db.TDigestStat              `json:"tdigestStats"`
	StatsRefreshed   bool                          `json:"statsRefreshed"`
	Timings          *statusTimingsJSON            `json:"timings,omitempty"`
}

func acceptsJSON(r *http.Request) bool {
	var jsonQ, htmlQ float64
	for _, header := range r.Header.Values("Accept") {
		for _, part := range strings.Split(header, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			mediaType := part
			q := 1.0
			if semi := strings.IndexByte(part, ';'); semi >= 0 {
				mediaType = strings.TrimSpace(part[:semi])
				for _, param := range strings.Split(part[semi+1:], ";") {
					param = strings.TrimSpace(param)
					if strings.HasPrefix(strings.ToLower(param), "q=") {
						if parsed, err := strconv.ParseFloat(strings.TrimSpace(param[2:]), 64); err == nil {
							q = parsed
						}
					}
				}
			}
			switch strings.ToLower(mediaType) {
			case "application/json":
				if q > jsonQ {
					jsonQ = q
				}
			case "text/html":
				if q > htmlQ {
					htmlQ = q
				}
			}
		}
	}
	return jsonQ > 0 && jsonQ >= htmlQ
}

func defaultStatusPageData(report *db.OrphanedDataCleanupReport, statusErr string) StatusPageData {
	return StatusPageData{
		Name:          "System Status",
		NeedsCharts:   false,
		ActiveNav:     "status",
		RawStats:      &db.RawStats{},
		CleanupReport: report,
		StatusError:   statusErr,
	}
}

func (s *Server) renderStatusPage(w http.ResponseWriter, statusCode int, data StatusPageData) {
	if data.RawStats == nil {
		data.RawStats = &db.RawStats{}
	}
	var buf bytes.Buffer
	if err := s.templates.ExecuteTemplate(&buf, "status.html", data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(statusCode)
	_, _ = w.Write(buf.Bytes())
}

func (s *Server) writeStatusErrorResponse(w http.ResponseWriter, r *http.Request, statusCode int, errMsg string, report *db.OrphanedDataCleanupReport) {
	if acceptsJSON(r) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(statusCode)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": errMsg})
		return
	}

	data, statsErr := s.statusPageData(report)
	if statsErr != nil {
		data = defaultStatusPageData(report, errMsg)
	} else {
		data.StatusError = errMsg
	}
	s.renderStatusPage(w, statusCode, data)
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	data, err := s.statusPageData(nil)
	if err != nil {
		statusCode := http.StatusInternalServerError
		errMsg := "Failed to load system status: " + err.Error()
		if isDatabaseBusyError(err) {
			statusCode = http.StatusServiceUnavailable
			errMsg = "Database is busy; status statistics could not be loaded. Try refreshing in a moment."
		}
		s.renderStatusPage(w, statusCode, defaultStatusPageData(nil, errMsg))
		return
	}

	s.renderStatusPage(w, http.StatusOK, data)
}

func (s *Server) handleStatusCleanupOrphanedData(w http.ResponseWriter, r *http.Request) {
	wantJSON := acceptsJSON(r)

	report, err := s.db.DeleteOrphanedData()
	if err != nil {
		if isDatabaseBusyError(err) {
			s.writeStatusErrorResponse(
				w,
				r,
				http.StatusServiceUnavailable,
				"Database is busy; no orphaned data was deleted. Try cleanup again in a moment.",
				nil,
			)
			return
		}
		s.writeStatusErrorResponse(
			w,
			r,
			http.StatusInternalServerError,
			"Failed to clean up orphaned data: "+err.Error(),
			nil,
		)
		return
	}

	statsRefreshed := true
	data, err := s.statusPageData(report)
	if err != nil {
		if isDatabaseBusyError(err) {
			statsRefreshed = false
			if !report.StoppedEarly {
				report.StoppedEarly = true
				report.StopReason = "Cleanup completed, but the status statistics could not refresh because the database was busy."
			}
			data = defaultStatusPageData(report, "")
		} else {
			errMsg := "Cleanup completed, but failed to refresh status statistics: " + err.Error()
			if wantJSON {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": errMsg})
				return
			}
			s.renderStatusPage(w, http.StatusInternalServerError, defaultStatusPageData(report, errMsg))
			return
		}
	}

	if wantJSON {
		tdStats := data.TDigestStats
		if tdStats == nil {
			tdStats = []db.TDigestStat{}
		}
		rawStats := data.RawStats
		if rawStats == nil {
			rawStats = &db.RawStats{}
		}
		resp := statusCleanupJSONResponse{
			Report:           report,
			StatusError:      data.StatusError,
			DBSizeString:     data.DBSizeString(),
			PageCount:        data.PageCount,
			PageSize:         data.PageSize,
			FreelistCount:    data.FreelistCount,
			ReclaimableBytes: data.ReclaimableBytes(),
			RawStats:         rawStats,
			TDigestStats:     tdStats,
			StatsRefreshed:   statsRefreshed,
		}
		if statsRefreshed {
			resp.Timings = &statusTimingsJSON{
				DBSize:        data.Timings.DBSize.String(),
				PageCount:     data.Timings.PageCount.String(),
				PageSize:      data.Timings.PageSize.String(),
				FreelistCount: data.Timings.FreelistCount.String(),
				TDigestStats:  data.Timings.TDigestStats.String(),
				RawStats:      data.Timings.RawStats.String(),
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(resp)
		return
	}

	s.renderStatusPage(w, http.StatusOK, data)
}

func isDatabaseBusyError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "database is locked") || strings.Contains(msg, "database table is locked")
}

func (s *Server) statusPageData(cleanupReport *db.OrphanedDataCleanupReport) (StatusPageData, error) {
	start := time.Now()
	dbSize, err := s.db.GetDBSizeBytes()
	dbSizeDuration := time.Since(start)
	if err != nil {
		return StatusPageData{}, fmt.Errorf("failed to get DB size: %w", err)
	}
	start = time.Now()
	pageCount, err := s.db.GetPageCount()
	pageCountDuration := time.Since(start)
	if err != nil {
		return StatusPageData{}, fmt.Errorf("failed to get page count: %w", err)
	}
	start = time.Now()
	pageSize, err := s.db.GetPageSize()
	pageSizeDuration := time.Since(start)
	if err != nil {
		return StatusPageData{}, fmt.Errorf("failed to get page size: %w", err)
	}
	start = time.Now()
	freelistCount, err := s.db.GetFreelistCount()
	freelistCountDuration := time.Since(start)
	if err != nil {
		return StatusPageData{}, fmt.Errorf("failed to get freelist count: %w", err)
	}
	start = time.Now()
	tdStats, err := s.db.GetTDigestStats()
	tdStatsDuration := time.Since(start)
	if err != nil {
		return StatusPageData{}, fmt.Errorf("failed to get tdigest stats: %w", err)
	}
	start = time.Now()
	rawStats, err := s.db.GetRawStats()
	rawStatsDuration := time.Since(start)
	if err != nil {
		return StatusPageData{}, fmt.Errorf("failed to get raw stats: %w", err)
	}

	log.Printf("Status Page Timings: DBSize=%v PageCount=%v PageSize=%v FreelistCount=%v TDigestStats=%v RawStats=%v",
		dbSizeDuration, pageCountDuration, pageSizeDuration, freelistCountDuration, tdStatsDuration, rawStatsDuration)

	return StatusPageData{
		Name:          "System Status",
		NeedsCharts:   false,
		ActiveNav:     "status",
		DBSize:        dbSize,
		PageCount:     pageCount,
		PageSize:      pageSize,
		FreelistCount: freelistCount,
		TDigestStats:  tdStats,
		RawStats:      rawStats,
		Timings: StatusPageTimings{
			DBSize:        dbSizeDuration,
			PageCount:     pageCountDuration,
			PageSize:      pageSizeDuration,
			FreelistCount: freelistCountDuration,
			TDigestStats:  tdStatsDuration,
			RawStats:      rawStatsDuration,
		},
		CleanupReport: cleanupReport,
	}, nil
}

func computeETag(data []byte) string {
	sum := sha256.Sum256(data)
	return fmt.Sprintf("\"%x\"", sum)
}

func ifNoneMatchMatches(values []string, etag string) bool {
	target := strings.TrimPrefix(etag, "W/")
	for _, raw := range values {
		s := raw
		for len(s) > 0 {
			s = strings.TrimLeft(s, " \t,")
			if s == "" {
				break
			}
			if s[0] == '*' {
				rest := strings.TrimLeft(s[1:], " \t")
				if rest == "" || rest[0] == ',' {
					return true
				}
				if idx := strings.IndexByte(s, ','); idx >= 0 {
					s = s[idx+1:]
					continue
				}
				break
			}

			candidate := s
			if strings.HasPrefix(candidate, "W/") {
				candidate = candidate[2:]
			}
			if len(candidate) == 0 || candidate[0] != '"' {
				if idx := strings.IndexByte(s, ','); idx >= 0 {
					s = s[idx+1:]
					continue
				}
				break
			}

			endQuote := strings.IndexByte(candidate[1:], '"')
			if endQuote < 0 {
				break
			}
			quoted := candidate[:endQuote+2]
			consumed := len(s) - len(candidate) + endQuote + 2
			rest := strings.TrimLeft(s[consumed:], " \t")
			if (rest == "" || rest[0] == ',') && quoted == target {
				return true
			}
			s = s[consumed:]
		}
	}
	return false
}

func staticContentType(assetPath string) string {
	switch strings.ToLower(path.Ext(assetPath)) {
	case ".js":
		return "application/javascript"
	case ".css":
		return "text/css"
	case ".png":
		return "image/png"
	case ".svg":
		return "image/svg+xml"
	case ".ico":
		return "image/x-icon"
	case ".woff2":
		return "font/woff2"
	case ".map":
		return "application/json"
	default:
		return ""
	}
}

func (s *Server) serveStaticAsset(w http.ResponseWriter, r *http.Request, data []byte, contentType, cacheControl string) {
	etag := computeETag(data)
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", cacheControl)
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}

	if ifNoneMatchMatches(r.Header.Values("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	w.Write(data)
}

func (s *Server) handleFavicon(w http.ResponseWriter, r *http.Request) {
	data, err := staticFS.ReadFile("static/favicon.png")
	if err != nil {
		http.Error(w, "Favicon not found", http.StatusNotFound)
		return
	}
	s.serveStaticAsset(w, r, data, "image/png", "public, max-age=604800") // Cache for 1 week
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	// Get the path after /static/
	rawPath := chi.URLParam(r, "*")
	if rawPath == "" || strings.Contains(rawPath, "..") || strings.Contains(rawPath, "\\") {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}

	cleaned := path.Clean(rawPath)
	if cleaned == "" || cleaned == "." || strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, "..") || strings.Contains(cleaned, "..") {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}

	data, err := staticFS.ReadFile("static/" + cleaned)
	if err != nil {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}

	contentType := staticContentType(cleaned)
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}

	s.serveStaticAsset(w, r, data, contentType, "public, max-age=3600")
}

// Dashboard API handlers

func (s *Server) handleGetDashboards(w http.ResponseWriter, r *http.Request) {
	dashboards, err := s.db.GetDashboards()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if dashboards == nil {
		dashboards = []db.Dashboard{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(dashboards)
}

func isDuplicateDashboardNameError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	if !strings.Contains(msg, "unique constraint failed") {
		return false
	}
	return strings.Contains(msg, "dashboards.name") || !strings.Contains(msg, "public_slug")
}

func (s *Server) handleCreateDashboard(w http.ResponseWriter, r *http.Request) {
	var dash db.Dashboard
	if err := json.NewDecoder(r.Body).Decode(&dash); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if dash.Name == "" {
		http.Error(w, "Name is required", http.StatusBadRequest)
		return
	}

	// Never trust client-supplied slug; let the server generate one if public.
	dash.PublicSlug = ""

	id, err := s.db.AddDashboard(&dash)
	if err != nil {
		if isDuplicateDashboardNameError(err) {
			http.Error(w, "A dashboard with that name already exists.", http.StatusConflict)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	dash.ID = id
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(dash)
}

func (s *Server) handleUpdateDashboard(w http.ResponseWriter, r *http.Request) {
	idStr := chi.URLParam(r, "id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	existing, err := s.db.GetDashboard(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "Dashboard not found", http.StatusNotFound)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	var dash db.Dashboard
	if err := json.NewDecoder(r.Body).Decode(&dash); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	dash.ID = id

	if dash.Name == "" {
		http.Error(w, "Name is required", http.StatusBadRequest)
		return
	}

	// Preserve existing slug rather than trusting client input;
	// only generate a new slug in memory when enabling public access on a dashboard without one.
	if dash.IsPublic && existing.PublicSlug == "" {
		slug, err := db.GenerateSlug(16)
		if err != nil {
			http.Error(w, "Failed to generate public URL: "+err.Error(), http.StatusInternalServerError)
			return
		}
		dash.PublicSlug = slug
	} else {
		dash.PublicSlug = existing.PublicSlug
	}

	if err := s.db.UpdateDashboard(&dash); err != nil {
		if isDuplicateDashboardNameError(err) {
			http.Error(w, "A dashboard with that name already exists.", http.StatusConflict)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(dash)
}

func (s *Server) handleDeleteDashboard(w http.ResponseWriter, r *http.Request) {
	idStr := chi.URLParam(r, "id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	if err := s.db.DeleteDashboard(id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleGetDashboardGraphs(w http.ResponseWriter, r *http.Request) {
	idStr := chi.URLParam(r, "id")
	dashboardID, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		http.Error(w, "Invalid dashboard ID", http.StatusBadRequest)
		return
	}

	graphs, err := s.db.GetDashboardGraphs(dashboardID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if graphs == nil {
		graphs = []db.DashboardGraph{}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(graphs)
}

type CreateGraphRequest struct {
	Title     string  `json:"title"`
	Position  int     `json:"position"`
	TargetIDs []int64 `json:"targetIds"`
}

func (s *Server) handleCreateDashboardGraph(w http.ResponseWriter, r *http.Request) {
	idStr := chi.URLParam(r, "id")
	dashboardID, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		http.Error(w, "Invalid dashboard ID", http.StatusBadRequest)
		return
	}

	var req CreateGraphRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if req.Title == "" {
		http.Error(w, "Title is required", http.StatusBadRequest)
		return
	}

	graph := &db.DashboardGraph{
		DashboardID: dashboardID,
		Title:       req.Title,
		Position:    req.Position,
	}

	graphID, err := s.db.AddDashboardGraph(graph)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Set targets if provided
	if len(req.TargetIDs) > 0 {
		if err := s.db.SetGraphTargets(graphID, req.TargetIDs); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	graph.ID = graphID
	graph.TargetIDs = req.TargetIDs
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(graph)
}

func (s *Server) handleUpdateDashboardGraph(w http.ResponseWriter, r *http.Request) {
	dashboardIdStr := chi.URLParam(r, "dashboardId")
	dashboardID, err := strconv.ParseInt(dashboardIdStr, 10, 64)
	if err != nil {
		http.Error(w, "Invalid dashboard ID", http.StatusBadRequest)
		return
	}

	graphIdStr := chi.URLParam(r, "graphId")
	graphID, err := strconv.ParseInt(graphIdStr, 10, 64)
	if err != nil {
		http.Error(w, "Invalid graph ID", http.StatusBadRequest)
		return
	}

	var req CreateGraphRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if req.Title == "" {
		http.Error(w, "Title is required", http.StatusBadRequest)
		return
	}

	graph := &db.DashboardGraph{
		ID:          graphID,
		DashboardID: dashboardID,
		Title:       req.Title,
		Position:    req.Position,
	}

	if err := s.db.UpdateDashboardGraph(graph); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "Graph not found", http.StatusNotFound)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Update targets
	if err := s.db.SetGraphTargets(graphID, req.TargetIDs); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	graph.TargetIDs = req.TargetIDs
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(graph)
}

func (s *Server) handleDeleteDashboardGraph(w http.ResponseWriter, r *http.Request) {
	dashboardIdStr := chi.URLParam(r, "dashboardId")
	dashboardID, err := strconv.ParseInt(dashboardIdStr, 10, 64)
	if err != nil {
		http.Error(w, "Invalid dashboard ID", http.StatusBadRequest)
		return
	}

	graphIdStr := chi.URLParam(r, "graphId")
	graphID, err := strconv.ParseInt(graphIdStr, 10, 64)
	if err != nil {
		http.Error(w, "Invalid graph ID", http.StatusBadRequest)
		return
	}

	if err := s.db.DeleteDashboardGraph(graphID, dashboardID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "Graph not found", http.StatusNotFound)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
}

// Dashboard page handlers

func (s *Server) handleDashboardCreatePage(w http.ResponseWriter, r *http.Request) {
	data := PageData{
		NeedsCharts: false,
		ActiveNav:   "create",
	}
	if err := s.templates.ExecuteTemplate(w, "dashboard_create.html", data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (s *Server) handleDashboardViewPage(w http.ResponseWriter, r *http.Request) {
	data := PageData{
		NeedsCharts: true,
		ActiveNav:   "dashboards",
	}
	if err := s.templates.ExecuteTemplate(w, "dashboard_view.html", data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// Public dashboard handlers

func (s *Server) handlePublicDashboard(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	if slug == "" {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}

	dash, err := s.db.GetDashboardBySlug(slug)
	if err != nil {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}

	data := PublicDashboardPageData{
		Dashboard:   dash,
		NeedsCharts: true,
	}
	if err := s.templates.ExecuteTemplate(w, "dashboard_public.html", data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (s *Server) handleRegenerateDashboardSlug(w http.ResponseWriter, r *http.Request) {
	idStr := chi.URLParam(r, "id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	slug, err := s.db.RegenerateDashboardSlug(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"slug": slug})
}

func (s *Server) handlePublicDashboardGraphs(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	if slug == "" {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}

	dash, err := s.db.GetDashboardBySlug(slug)
	if err != nil {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}

	graphs, err := s.db.GetDashboardGraphs(dash.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if graphs == nil {
		graphs = []db.DashboardGraph{}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(graphs)
}

func (s *Server) handlePublicDashboardResults(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	targetIdStr := chi.URLParam(r, "targetId")

	if slug == "" {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}

	targetId, err := strconv.ParseInt(targetIdStr, 10, 64)
	if err != nil {
		http.Error(w, "Invalid target ID", http.StatusBadRequest)
		return
	}

	// Verify the dashboard exists and is public
	dash, err := s.db.GetDashboardBySlug(slug)
	if err != nil {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}

	// Verify the target is part of this dashboard
	graphs, err := s.db.GetDashboardGraphs(dash.ID)
	if err != nil {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}

	targetAllowed := false
	for _, g := range graphs {
		for _, tid := range g.TargetIDs {
			if tid == targetId {
				targetAllowed = true
				break
			}
		}
		if targetAllowed {
			break
		}
	}

	if !targetAllowed {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}

	// Reuse existing results logic - pass the request to handleGetResults
	// But we need to set the URL param for the ID
	// Create a new request context with the target ID
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", targetIdStr)
	r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))

	s.handleGetResults(w, r)
}
