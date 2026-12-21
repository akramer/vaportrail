package web

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

var (
	rawBrowserAlertRe   = regexp.MustCompile(`\balert\s*\(`)
	rawBrowserConfirmRe = regexp.MustCompile(`\bconfirm\s*\(`)
)

func TestDashboardViewPageOverhaul(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	req := httptest.NewRequest(http.MethodGet, "/dashboards/view", nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("GET /dashboards/view returned status %d, want %d", rr.Code, http.StatusOK)
	}

	body := rr.Body.String()

	requiredFragments := []struct {
		name     string
		fragment string
	}{
		{"page heading", `<h1 class="h3 mb-0">Dashboards</h1>`},
		{"accessible select label", `<label for="dashboard-select" class="visually-hidden">Select Dashboard</label>`},
		{"bootstrap select", `<select id="dashboard-select" class="form-select form-select-sm"`},
		{"edit button", `id="edit-btn"`},
		{"edit button classes", `btn btn-outline-secondary btn-sm`},
		{"delete button", `id="delete-btn"`},
		{"delete button classes", `btn btn-outline-danger btn-sm`},
		{"new dashboard button", `<a href="/dashboards/create" class="btn btn-success btn-sm">+ New Dashboard</a>`},
		{"overview grid container", `id="dashboard-directory"`},
		{"overview grid bootstrap row", `row row-cols-1 row-cols-md-2 row-cols-lg-3 g-3`},
		{"empty state CTA", `+ Create Your First Dashboard`},
		{"not found warning title", `Dashboard not found.`},
		{"not found warning variant", `variant: 'warning'`},
		{"public link banner alert", `id="public-link-banner" class="alert alert-success`},
		{"copy link button", `id="copy-public-link-btn"`},
		{"copyToClipboard usage", `VaporTrailUI.copyToClipboard(`},
		{"toolbar container", `id="toolbar-container"`},
		{"shared toolbar mount", `VaporTrailUI.createTimeToolbar(`},
		{"toolbar idPrefix", `idPrefix: 'dash-view-tb'`},
		{"toolbar presets", `presets: ['1h', '6h', '24h', '7d', '30d']`},
		{"toolbar extraURLParams", `extraURLParams:`},
		{"popstate listener", `window.addEventListener('popstate'`},
		{"cached graphs variable", `let currentGraphs = []`},
		{"request guard", `VaporTrailUI.createRequestGuard()`},
		{"parallel target fetching", `Promise.all(`},
		{"abort signal passed to fetch", `{ signal }`},
		{"res.ok check", `if (!res.ok)`},
		{"confirmAction modal", `VaporTrailUI.confirmAction(`},
		{"loading overlay helper", `VaporTrailUI.setChartLoading(`},
		{"chart legend renderer", `VaporTrail.renderChartLegend(`},
		{"hidden labels preservation", `VaporTrail.getHiddenLabels(`},
		{"XSS escaping", `VaporTrail.escapeHTML(`},
		{"bootstrap card class", `card mb-4 shadow-sm`},
		{"h2 graph title", `<h2 id="graph-title-`},
		{"chart container class", `class="vt-chart-container"`},
		{"tooltip overlay class", `class="vt-tooltip-overlay"`},
		{"legend bar class", `class="vt-chart-legend`},
		{"accessible canvas role", `role="img"`},
		{"accessible canvas aria-label", `aria-label="${safeAriaLabel}"`},
		{"uncapY option forwarded", `uncapY: tbState.uncapY`},
	}

	for _, tc := range requiredFragments {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(body, tc.fragment) {
				t.Errorf("GET /dashboards/view missing %s (%q)", tc.name, tc.fragment)
			}
		})
	}

	// Graphs endpoint must only be fetched in one place (cached in currentGraphs, never re-fetched on update).
	if count := strings.Count(body, `/graphs`); count != 1 {
		t.Errorf("GET /dashboards/view expected exactly 1 /graphs API fetch reference, got %d", count)
	}

	forbiddenFragments := []struct {
		name     string
		fragment string
	}{
		{"dead #tooltip-overlay CSS", `#tooltip-overlay`},
		{"custom .btn-create CSS", `.btn-create`},
		{"hardcoded #f5f5f5 background", `#f5f5f5`},
		{"hardcoded #d4edda banner", `#d4edda`},
		{"hardcoded #ddd border", `#ddd`},
		{"hardcoded white card background", `background: white`},
		{"legacy h3 graph header", `<h3>`},
		{"inline dark tooltip styles", `background: rgba(0, 0, 0, 0.8)`},
	}

	for _, tc := range forbiddenFragments {
		t.Run("no_"+tc.name, func(t *testing.T) {
			if strings.Contains(body, tc.fragment) {
				t.Errorf("GET /dashboards/view unexpectedly contains %s (%q)", tc.name, tc.fragment)
			}
		})
	}

	if rawBrowserAlertRe.MatchString(body) {
		t.Errorf("GET /dashboards/view must not call raw browser alert()")
	}
	if rawBrowserConfirmRe.MatchString(body) {
		t.Errorf("GET /dashboards/view must not call raw browser confirm()")
	}
}

func TestPublicDashboardPageOverhaul(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	_, slug := setupLayoutTestFixtures(t, database)

	req := httptest.NewRequest(http.MethodGet, "/public/"+slug, nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("GET /public/%s returned status %d, want %d", slug, rr.Code, http.StatusOK)
	}

	body := rr.Body.String()

	requiredFragments := []struct {
		name     string
		fragment string
	}{
		{"dashboard h1 title", `<h1 class="h5 mb-0 text-break">Public Layout Dashboard</h1>`},
		{"public dashboard badge", `Public Dashboard`},
		{"theme toggle", `id="theme-toggle"`},
		{"vaportrail css", `/static/vaportrail.css`},
		{"vaportrail ui js", `/static/vaportrail-ui.js`},
		{"vaportrail charts js", `/static/vaportrail-charts.js`},
		{"public alert container", `id="public-alert"`},
		{"toolbar container", `id="toolbar-container"`},
		{"shared toolbar mount", `VaporTrailUI.createTimeToolbar(`},
		{"toolbar idPrefix", `idPrefix: 'dash-public-tb'`},
		{"toolbar presets", `presets: ['1h', '6h', '24h', '7d', '30d']`},
		{"cached graphs variable", `let currentGraphs = []`},
		{"request guard", `VaporTrailUI.createRequestGuard()`},
		{"parallel target fetching", `Promise.all(`},
		{"abort signal passed to fetch", `{ signal }`},
		{"res.ok check", `if (!res.ok)`},
		{"inline alert on error", `VaporTrailUI.showInlineAlert(`},
		{"loading overlay helper", `VaporTrailUI.setChartLoading(`},
		{"chart legend renderer", `VaporTrail.renderChartLegend(`},
		{"hidden labels preservation", `VaporTrail.getHiddenLabels(`},
		{"XSS escaping", `VaporTrail.escapeHTML(`},
		{"bootstrap card class", `card mb-4 shadow-sm`},
		{"h2 graph title", `<h2 id="graph-title-`},
		{"chart container class", `class="vt-chart-container"`},
		{"tooltip overlay class", `class="vt-tooltip-overlay"`},
		{"legend bar class", `class="vt-chart-legend`},
		{"accessible canvas role", `role="img"`},
		{"accessible canvas aria-label", `aria-label="${safeAriaLabel}"`},
		{"uncapY option forwarded", `uncapY: tbState.uncapY`},
		{"public slug embedded", slug},
	}

	for _, tc := range requiredFragments {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(body, tc.fragment) {
				t.Errorf("GET /public/%s missing %s (%q)", slug, tc.name, tc.fragment)
			}
		})
	}

	// Graphs endpoint must only be fetched in one place (cached in currentGraphs, never re-fetched on update).
	if count := strings.Count(body, `/graphs`); count != 1 {
		t.Errorf("GET /public/%s expected exactly 1 /graphs API fetch reference, got %d", slug, count)
	}

	forbiddenFragments := []struct {
		name     string
		fragment string
	}{
		{"stale target lookup comment", `Public dashboards don't need target name lookup`},
		{"dead #tooltip-overlay CSS", `#tooltip-overlay`},
		{"hardcoded #f5f5f5 background", `#f5f5f5`},
		{"hardcoded white card background", `background: white`},
		{"inline dark tooltip styles", `background: rgba(0, 0, 0, 0.8)`},
		{"legacy graph-card class", `class="graph-card"`},
		{"legacy h3 graph header", `<h3>`},
		{"authenticated main navbar", `id="mainNavbar"`},
	}

	for _, tc := range forbiddenFragments {
		t.Run("no_"+tc.name, func(t *testing.T) {
			if strings.Contains(body, tc.fragment) {
				t.Errorf("GET /public/%s unexpectedly contains %s (%q)", slug, tc.name, tc.fragment)
			}
		})
	}

	if rawBrowserAlertRe.MatchString(body) {
		t.Errorf("GET /public/%s must not call raw browser alert()", slug)
	}
	if rawBrowserConfirmRe.MatchString(body) {
		t.Errorf("GET /public/%s must not call raw browser confirm()", slug)
	}
}

func TestDashboardViewsInlineJSLexicalBalance(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	_, slug := setupLayoutTestFixtures(t, database)

	pages := []struct {
		name string
		path string
	}{
		{name: "dashboards_view", path: "/dashboards/view"},
		{name: "public_dashboard", path: "/public/" + slug},
	}

	for _, tc := range pages {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rr := httptest.NewRecorder()
			s.router.ServeHTTP(rr, req)

			if rr.Code != http.StatusOK {
				t.Fatalf("GET %s returned status %d, want %d", tc.path, rr.Code, http.StatusOK)
			}

			scripts := extractInlineScripts(t, rr.Body.String())
			if len(scripts) == 0 {
				t.Fatalf("GET %s contained no inline scripts", tc.path)
			}

			foundPageScript := false
			for idx, script := range scripts {
				verifyJSLexicalBalance(t, tc.name+" script", script)
				if strings.Contains(script, "createTimeToolbar") {
					foundPageScript = true
				}
				_ = idx
			}
			if !foundPageScript {
				t.Errorf("GET %s inline scripts did not include page dashboard controller script", tc.path)
			}
		})
	}
}
