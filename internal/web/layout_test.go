package web

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"vaportrail/internal/db"
)

func setupLayoutTestFixtures(t *testing.T, database *db.DB) (int64, string) {
	t.Helper()

	target := &db.Target{
		Name:          "Layout Test Target",
		Address:       "1.1.1.1",
		ProbeType:     "ping",
		ProbeInterval: 1.0,
		Timeout:       5.0,
	}
	targetID, err := database.AddTarget(target)
	if err != nil {
		t.Fatalf("AddTarget failed: %v", err)
	}

	dash := &db.Dashboard{
		Name:     "Public Layout Dashboard",
		IsPublic: true,
	}
	dashID, err := database.AddDashboard(dash)
	if err != nil {
		t.Fatalf("AddDashboard failed: %v", err)
	}
	slug, err := database.RegenerateDashboardSlug(dashID)
	if err != nil {
		t.Fatalf("RegenerateDashboardSlug failed: %v", err)
	}
	dash.ID = dashID
	dash.PublicSlug = slug
	if err := database.UpdateDashboard(dash); err != nil {
		t.Fatalf("UpdateDashboard failed: %v", err)
	}

	return targetID, slug
}

func TestLayoutMetadataThemeAndLandmarks(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	targetID, slug := setupLayoutTestFixtures(t, database)

	routes := []struct {
		name string
		path string
	}{
		{name: "targets", path: "/"},
		{name: "graph", path: "/graph/" + strconv.FormatInt(targetID, 10)},
		{name: "dashboards_view", path: "/dashboards/view"},
		{name: "dashboards_create", path: "/dashboards/create"},
		{name: "status", path: "/status"},
		{name: "public_dashboard", path: "/public/" + slug},
	}

	for _, tc := range routes {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rr := httptest.NewRecorder()
			s.router.ServeHTTP(rr, req)

			if rr.Code != http.StatusOK {
				t.Fatalf("GET %s returned status %d, want %d", tc.path, rr.Code, http.StatusOK)
			}

			body := rr.Body.String()

			requiredFragments := []string{
				`<html lang="en" data-bs-theme="light">`,
				`<meta charset="utf-8">`,
				`<meta name="viewport" content="width=device-width, initial-scale=1">`,
				`localStorage.getItem('vaportrail-theme')`,
				`prefers-color-scheme: dark`,
				`document.documentElement.setAttribute('data-bs-theme', theme)`,
				`/static/vendor/bootstrap.min.css`,
				`/static/vaportrail.css`,
				`<main class="container-fluid pb-4">`,
				`</main>`,
				`id="theme-toggle"`,
				`aria-label="Toggle color theme"`,
				`vaportrail:themechange`,
			}
			for _, frag := range requiredFragments {
				if !strings.Contains(body, frag) {
					t.Errorf("GET %s missing expected fragment %q", tc.path, frag)
				}
			}

			// Verify anti-flash theme initialization runs before stylesheets render.
			themeInitIdx := strings.Index(body, `localStorage.getItem('vaportrail-theme')`)
			bootstrapCSSIdx := strings.Index(body, `/static/vendor/bootstrap.min.css`)
			vtCSSIdx := strings.Index(body, `/static/vaportrail.css`)
			if themeInitIdx < 0 || bootstrapCSSIdx < 0 || themeInitIdx > bootstrapCSSIdx {
				t.Errorf("GET %s anti-flash theme script must precede bootstrap.min.css (theme=%d, bootstrap=%d)", tc.path, themeInitIdx, bootstrapCSSIdx)
			}
			if bootstrapCSSIdx < 0 || vtCSSIdx < 0 || vtCSSIdx < bootstrapCSSIdx {
				t.Errorf("GET %s /static/vaportrail.css must be linked after bootstrap.min.css (bootstrap=%d, vaportrail=%d)", tc.path, bootstrapCSSIdx, vtCSSIdx)
			}

			// Dead .target CSS rule must not be present.
			if strings.Contains(body, ".target {") {
				t.Errorf("GET %s still contains dead .target CSS rule", tc.path)
			}
		})
	}
}

func TestAuthenticatedNavbarAndActiveState(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	targetID, slug := setupLayoutTestFixtures(t, database)

	cases := []struct {
		name           string
		path           string
		expectedActive string
	}{
		{
			name:           "targets_root",
			path:           "/",
			expectedActive: `<a class="nav-link active" href="/" aria-current="page">Targets</a>`,
		},
		{
			name:           "target_graph",
			path:           "/graph/" + strconv.FormatInt(targetID, 10),
			expectedActive: `<a class="nav-link active" href="/" aria-current="page">Targets</a>`,
		},
		{
			name:           "dashboards_view",
			path:           "/dashboards/view",
			expectedActive: `<a class="nav-link active" href="/dashboards/view" aria-current="page">Dashboards</a>`,
		},
		{
			name:           "dashboards_create",
			path:           "/dashboards/create",
			expectedActive: `<a class="nav-link active" href="/dashboards/create" aria-current="page">Create Dashboard</a>`,
		},
		{
			name:           "status",
			path:           "/status",
			expectedActive: `<a class="nav-link active" href="/status" aria-current="page">Status</a>`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rr := httptest.NewRecorder()
			s.router.ServeHTTP(rr, req)

			if rr.Code != http.StatusOK {
				t.Fatalf("GET %s returned status %d, want %d", tc.path, rr.Code, http.StatusOK)
			}

			body := rr.Body.String()

			navChecks := []string{
				`aria-label="Main navigation"`,
				`class="navbar navbar-expand-lg bg-body-tertiary border-bottom mb-4"`,
				`class="navbar-brand d-flex align-items-center gap-2 fw-semibold" href="/"`,
				`<img src="/favicon.png" alt="" width="24" height="24">`,
				`class="navbar-toggler"`,
				`data-bs-toggle="collapse"`,
				`data-bs-target="#mainNavbar"`,
				`aria-controls="mainNavbar"`,
				`class="collapse navbar-collapse" id="mainNavbar"`,
				`id="theme-toggle"`,
				`btn btn-outline-secondary btn-sm`,
			}
			for _, check := range navChecks {
				if !strings.Contains(body, check) {
					t.Errorf("GET %s missing navbar element/attribute %q", tc.path, check)
				}
			}

			if !strings.Contains(body, tc.expectedActive) {
				t.Errorf("GET %s missing expected active nav link %q", tc.path, tc.expectedActive)
			}

			if count := strings.Count(body, `aria-current="page"`); count != 1 {
				t.Errorf("GET %s expected exactly 1 aria-current=\"page\" attribute, got %d", tc.path, count)
			}
		})
	}

	// Verify public dashboard does not render the authenticated main navbar.
	req := httptest.NewRequest(http.MethodGet, "/public/"+slug, nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /public/%s returned status %d, want %d", slug, rr.Code, http.StatusOK)
	}
	if strings.Contains(rr.Body.String(), `id="mainNavbar"`) {
		t.Errorf("public dashboard unexpectedly rendered authenticated #mainNavbar")
	}
}

func TestStaticVaporTrailCSS(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	req := httptest.NewRequest(http.MethodGet, "/static/vaportrail.css", nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("GET /static/vaportrail.css returned status %d, want %d", rr.Code, http.StatusOK)
	}

	if ct := rr.Header().Get("Content-Type"); ct != "text/css" {
		t.Errorf("GET /static/vaportrail.css Content-Type = %q, want %q", ct, "text/css")
	}

	etag := rr.Header().Get("ETag")
	if etag == "" {
		t.Errorf("GET /static/vaportrail.css missing ETag header")
	}

	body := rr.Body.String()
	expectedSelectors := []string{
		".chart-container",
		".vt-chart-container",
		".vt-chart-container-lg",
		".vt-tooltip-overlay",
		".vt-chart-loading",
		".vt-chart-legend",
		".vt-y-capped-badge",
		".vt-toolbar",
		".target-card",
		".vt-status-dot",
		".vt-kpi-pill",
		".vt-form-narrow",
		".vt-toast-container",
	}
	for _, sel := range expectedSelectors {
		if !strings.Contains(body, sel) {
			t.Errorf("/static/vaportrail.css missing expected selector %q", sel)
		}
	}

	// Verify conditional GET returns 304 Not Modified.
	condReq := httptest.NewRequest(http.MethodGet, "/static/vaportrail.css", nil)
	condReq.Header.Set("If-None-Match", etag)
	condRR := httptest.NewRecorder()
	s.router.ServeHTTP(condRR, condReq)
	if condRR.Code != http.StatusNotModified {
		t.Errorf("conditional GET /static/vaportrail.css returned status %d, want %d", condRR.Code, http.StatusNotModified)
	}
}
