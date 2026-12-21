package web

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"vaportrail/internal/db"
)

func TestVendorStaticAssetsServed(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	assets := []struct {
		path        string
		contentType string
	}{
		{"/static/vendor/bootstrap.min.css", "text/css"},
		{"/static/vendor/bootstrap.bundle.min.js", "application/javascript"},
		{"/static/vendor/chart.umd.min.js", "application/javascript"},
		{"/static/vendor/luxon.min.js", "application/javascript"},
		{"/static/vendor/chartjs-adapter-luxon.umd.min.js", "application/javascript"},
		{"/static/vendor/hammer.min.js", "application/javascript"},
		{"/static/vendor/chartjs-plugin-zoom.min.js", "application/javascript"},
	}

	for _, asset := range assets {
		t.Run(asset.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, asset.path, nil)
			rr := httptest.NewRecorder()
			s.router.ServeHTTP(rr, req)

			if rr.Code != http.StatusOK {
				t.Fatalf("GET %s returned status %d, want %d", asset.path, rr.Code, http.StatusOK)
			}

			ct := rr.Header().Get("Content-Type")
			if !strings.HasPrefix(ct, asset.contentType) {
				t.Errorf("GET %s Content-Type = %q, want prefix %q", asset.path, ct, asset.contentType)
			}

			body := rr.Body.String()
			if len(body) == 0 {
				t.Fatalf("GET %s returned empty body", asset.path)
			}

			prefix := strings.ToLower(strings.TrimSpace(body[:min(len(body), 64)]))
			if strings.HasPrefix(prefix, "<!doctype") || strings.HasPrefix(prefix, "<html") {
				t.Errorf("GET %s appears to contain HTML instead of CSS/JS: %q", asset.path, prefix)
			}
		})
	}

	// Verify directories and invalid/traversal paths return 404.
	invalidPaths := []string{
		"/static/",
		"/static/vendor",
		"/static/vendor/",
		"/static/vendor/does-not-exist.js",
		"/static/../templates/layout.html",
	}
	for _, p := range invalidPaths {
		t.Run("404_"+p, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, p, nil)
			rr := httptest.NewRecorder()
			s.router.ServeHTTP(rr, req)

			if rr.Code != http.StatusNotFound {
				t.Errorf("GET %s returned status %d, want %d", p, rr.Code, http.StatusNotFound)
			}
		})
	}
}

func TestPagesUseLocalVendorAssetsAndConditionalCharts(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	target := &db.Target{
		Name:          "Latency Target",
		Address:       "1.1.1.1",
		ProbeType:     "ping",
		ProbeInterval: 1.0,
		Timeout:       5.0,
	}
	targetID, err := database.AddTarget(target)
	if err != nil {
		t.Fatalf("Failed to add target: %v", err)
	}

	dash := &db.Dashboard{
		Name:     "Public Status Dashboard",
		IsPublic: true,
	}
	dashID, err := database.AddDashboard(dash)
	if err != nil {
		t.Fatalf("Failed to add dashboard: %v", err)
	}
	slug, err := database.RegenerateDashboardSlug(dashID)
	if err != nil {
		t.Fatalf("Failed to regenerate dashboard slug: %v", err)
	}
	dash.ID = dashID
	dash.PublicSlug = slug
	if err := database.UpdateDashboard(dash); err != nil {
		t.Fatalf("Failed to update dashboard: %v", err)
	}

	chartScripts := []string{
		"/static/vendor/chart.umd.min.js",
		"/static/vendor/luxon.min.js",
		"/static/vendor/chartjs-adapter-luxon.umd.min.js",
		"/static/vendor/hammer.min.js",
		"/static/vendor/chartjs-plugin-zoom.min.js",
		"/static/vaportrail-charts.js",
	}

	pages := []struct {
		name           string
		method         string
		path           string
		needsCharts    bool
		expectContains []string
	}{
		{
			name:           "dashboard",
			method:         http.MethodGet,
			path:           "/",
			needsCharts:    true,
			expectContains: []string{"<title>VaporTrail</title>"},
		},
		{
			name:           "graph",
			method:         http.MethodGet,
			path:           "/graph/" + strconv.FormatInt(targetID, 10),
			needsCharts:    true,
			expectContains: []string{"<title>Latency Target - VaporTrail</title>", "1.1.1.1"},
		},
		{
			name:           "dashboards_view",
			method:         http.MethodGet,
			path:           "/dashboards/view",
			needsCharts:    true,
			expectContains: []string{"<title>VaporTrail</title>"},
		},
		{
			name:           "dashboards_create",
			method:         http.MethodGet,
			path:           "/dashboards/create",
			needsCharts:    false,
			expectContains: []string{"<title>VaporTrail</title>", "escapeHTML"},
		},
		{
			name:           "status",
			method:         http.MethodGet,
			path:           "/status",
			needsCharts:    false,
			expectContains: []string{"<title>System Status - VaporTrail</title>", "Database Size"},
		},
		{
			name:           "status_cleanup",
			method:         http.MethodPost,
			path:           "/status/cleanup-orphaned-data",
			needsCharts:    false,
			expectContains: []string{"<title>System Status - VaporTrail</title>", "Orphaned Data Cleanup Report"},
		},
		{
			name:           "public_dashboard",
			method:         http.MethodGet,
			path:           "/public/" + slug,
			needsCharts:    true,
			expectContains: []string{"<title>Public Status Dashboard - VaporTrail</title>", slug},
		},
	}

	for _, tc := range pages {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			rr := httptest.NewRecorder()
			s.router.ServeHTTP(rr, req)

			if rr.Code != http.StatusOK {
				t.Fatalf("%s %s returned status %d, want %d; body: %s", tc.method, tc.path, rr.Code, http.StatusOK, rr.Body.String())
			}

			body := rr.Body.String()

			if strings.Contains(body, "cdn.jsdelivr.net") {
				t.Errorf("%s %s unexpectedly references cdn.jsdelivr.net", tc.method, tc.path)
			}

			if !strings.Contains(body, "/static/vendor/bootstrap.min.css") {
				t.Errorf("%s %s missing local bootstrap.min.css", tc.method, tc.path)
			}
			if !strings.Contains(body, "/static/vendor/bootstrap.bundle.min.js") {
				t.Errorf("%s %s missing local bootstrap.bundle.min.js", tc.method, tc.path)
			}

			for _, script := range chartScripts {
				hasScript := strings.Contains(body, script)
				if tc.needsCharts && !hasScript {
					t.Errorf("%s %s should include %q", tc.method, tc.path, script)
				}
				if !tc.needsCharts && hasScript {
					t.Errorf("%s %s should NOT include %q", tc.method, tc.path, script)
				}
			}

			for _, expected := range tc.expectContains {
				if !strings.Contains(body, expected) {
					t.Errorf("%s %s missing expected content %q", tc.method, tc.path, expected)
				}
			}
		})
	}
}
