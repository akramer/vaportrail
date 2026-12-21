package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"vaportrail/internal/db"
)

func TestDashboardDuplicateNameReturns409Conflict(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	t.Run("POST /api/dashboards returns 409 Conflict on duplicate name", func(t *testing.T) {
		firstReq := httptest.NewRequest(http.MethodPost, "/api/dashboards", strings.NewReader(`{"Name":"Core Network","IsPublic":false}`))
		firstRR := httptest.NewRecorder()
		s.router.ServeHTTP(firstRR, firstReq)
		if firstRR.Code != http.StatusCreated {
			t.Fatalf("first POST /api/dashboards status = %d, want %d: %s", firstRR.Code, http.StatusCreated, firstRR.Body.String())
		}

		dupReq := httptest.NewRequest(http.MethodPost, "/api/dashboards", strings.NewReader(`{"Name":"Core Network","IsPublic":true}`))
		dupRR := httptest.NewRecorder()
		s.router.ServeHTTP(dupRR, dupReq)

		if dupRR.Code != http.StatusConflict {
			t.Fatalf("duplicate POST /api/dashboards status = %d, want %d: %s", dupRR.Code, http.StatusConflict, dupRR.Body.String())
		}

		body := strings.TrimSpace(dupRR.Body.String())
		if body != "A dashboard with that name already exists." {
			t.Errorf("duplicate POST /api/dashboards body = %q, want %q", body, "A dashboard with that name already exists.")
		}
		if strings.Contains(strings.ToLower(body), "unique constraint failed") {
			t.Errorf("duplicate POST /api/dashboards leaked raw SQLite error: %q", body)
		}

		dashboards, err := database.GetDashboards()
		if err != nil {
			t.Fatalf("GetDashboards failed: %v", err)
		}
		if len(dashboards) != 1 {
			t.Fatalf("expected 1 dashboard in DB after rejected duplicate create, got %d", len(dashboards))
		}
	})

	t.Run("PUT /api/dashboards/{id} returns 409 Conflict on duplicate name", func(t *testing.T) {
		_, err := database.AddDashboard(&db.Dashboard{Name: "Primary Edge", IsPublic: false})
		if err != nil {
			t.Fatalf("AddDashboard Primary Edge failed: %v", err)
		}
		secondID, err := database.AddDashboard(&db.Dashboard{Name: "Secondary Edge", IsPublic: false})
		if err != nil {
			t.Fatalf("AddDashboard Secondary Edge failed: %v", err)
		}

		updateURL := "/api/dashboards/" + strconv.FormatInt(secondID, 10)
		dupReq := httptest.NewRequest(http.MethodPut, updateURL, strings.NewReader(`{"Name":"Primary Edge","IsPublic":true}`))
		dupRR := httptest.NewRecorder()
		s.router.ServeHTTP(dupRR, dupReq)

		if dupRR.Code != http.StatusConflict {
			t.Fatalf("duplicate PUT %s status = %d, want %d: %s", updateURL, dupRR.Code, http.StatusConflict, dupRR.Body.String())
		}

		body := strings.TrimSpace(dupRR.Body.String())
		if body != "A dashboard with that name already exists." {
			t.Errorf("duplicate PUT %s body = %q, want %q", updateURL, body, "A dashboard with that name already exists.")
		}
		if strings.Contains(strings.ToLower(body), "unique constraint failed") {
			t.Errorf("duplicate PUT %s leaked raw SQLite error: %q", updateURL, body)
		}

		stored, err := database.GetDashboard(secondID)
		if err != nil {
			t.Fatalf("GetDashboard failed: %v", err)
		}
		if stored.Name != "Secondary Edge" || stored.IsPublic || stored.PublicSlug != "" {
			t.Fatalf("dashboard unexpectedly mutated after 409 conflict: %+v", stored)
		}

		// Updating a dashboard while keeping its own name must still succeed.
		sameNameReq := httptest.NewRequest(http.MethodPut, updateURL, strings.NewReader(`{"Name":"Secondary Edge","IsPublic":true}`))
		sameNameRR := httptest.NewRecorder()
		s.router.ServeHTTP(sameNameRR, sameNameReq)
		if sameNameRR.Code != http.StatusOK {
			t.Fatalf("PUT %s keeping own name status = %d, want %d: %s", updateURL, sameNameRR.Code, http.StatusOK, sameNameRR.Body.String())
		}
		var updated db.Dashboard
		if err := json.NewDecoder(sameNameRR.Body).Decode(&updated); err != nil {
			t.Fatalf("failed to decode updated dashboard: %v", err)
		}
		if !updated.IsPublic || updated.PublicSlug == "" {
			t.Fatalf("expected updated dashboard to become public with generated slug, got %+v", updated)
		}
	})

	t.Run("isDuplicateDashboardNameError distinguishes name vs slug constraints", func(t *testing.T) {
		cases := []struct {
			name string
			err  error
			want bool
		}{
			{"nil error", nil, false},
			{"sqlite dashboards.name unique", errors.New("UNIQUE constraint failed: dashboards.name"), true},
			{"sqlite dashboards.public_slug unique", errors.New("UNIQUE constraint failed: dashboards.public_slug"), false},
			{"unrelated error", errors.New("database is locked"), false},
		}
		for _, tc := range cases {
			if got := isDuplicateDashboardNameError(tc.err); got != tc.want {
				t.Errorf("%s: isDuplicateDashboardNameError(%v) = %v, want %v", tc.name, tc.err, got, tc.want)
			}
		}
	})
}

func TestDashboardCreatePageOverhaulMarkupAndFeatures(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	req := httptest.NewRequest(http.MethodGet, "/dashboards/create", nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("GET /dashboards/create status = %d, want %d", rr.Code, http.StatusOK)
	}

	body := rr.Body.String()

	requiredFragments := []struct {
		name     string
		fragment string
	}{
		{"narrow form container", `class="vt-form-narrow mx-auto"`},
		{"breadcrumb navigation", `aria-label="Breadcrumb"`},
		{"breadcrumb dashboards link", `<a href="/dashboards/view">Dashboards</a>`},
		{"page title h1", `<h1 id="page-title"`},
		{"inline alert slot", `id="form-alert"`},
		{"inline alert helper", `VaporTrailUI.showInlineAlert`},
		{"clear inline alert helper", `VaporTrailUI.clearInlineAlert`},
		{"confirm modal helper", `VaporTrailUI.confirmAction`},
		{"toast helper", `VaporTrailUI.showToast`},
		{"not found card", `id="not-found-card"`},
		{"not found heading text", `Dashboard not found`},
		{"public url label", `<label for="public-url"`},
		{"clipboard helper", `VaporTrailUI.copyToClipboard`},
		{"savedIsPublic guard", `savedIsPublic`},
		{"initial load res.ok check targets", `if (!targetsRes.ok)`},
		{"initial load res.ok check dashboards", `if (!dashRes.ok)`},
		{"initial load res.ok check graphs", `if (!graphsRes.ok)`},
		{"sequential graph header", "Graph ${position} of ${total}"},
		{"move up button", `Move Up`},
		{"move down button", `Move Down`},
		{"move up handler", `moveGraphUp`},
		{"move down handler", `moveGraphDown`},
		{"bootstrap outline secondary sm button", `btn btn-outline-secondary btn-sm`},
		{"bootstrap outline danger sm button", `btn btn-outline-danger btn-sm`},
		{"graph title label association", `<label for="${titleInputId}"`},
		{"empty targets state message", `No targets configured yet.`},
		{"empty targets add link", `Add a target`},
		{"target filter placeholder", `placeholder="Filter targets..."`},
		{"select all button", `Select All`},
		{"clear button", `Clear`},
		{"selected count badge", `${count} selected`},
		{"target address display", `VaporTrail.escapeHTML(t.Address)`},
		{"target probe type display", `VaporTrail.escapeHTML(t.ProbeType)`},
		{"target name display", `VaporTrail.escapeHTML(t.Name)`},
		{"initial graph ids tracking", `initialGraphIds`},
		{"non-destructive graph PUT", `method: 'PUT'`},
		{"non-destructive graph POST", `method: 'POST'`},
		{"non-destructive graph DELETE", `method: 'DELETE'`},
		{"graph update endpoint", "/api/dashboards/${dashboardId}/graphs/${g.existingId}"},
		{"saving spinner text", `Saving...`},
	}

	for _, tc := range requiredFragments {
		if !strings.Contains(body, tc.fragment) {
			t.Errorf("GET /dashboards/create missing %s (%q)", tc.name, tc.fragment)
		}
	}

	// Verify non-destructive save order: graph PUT/POST loop precedes graph DELETE loop.
	putGraphIdx := strings.Index(body, "/api/dashboards/${dashboardId}/graphs/${g.existingId}")
	delGraphIdx := strings.Index(body, "/api/dashboards/${dashboardId}/graphs/${delId}")
	if putGraphIdx < 0 || delGraphIdx < 0 || delGraphIdx < putGraphIdx {
		t.Errorf("expected graph PUT update (%d) to precede graph DELETE cleanup (%d)", putGraphIdx, delGraphIdx)
	}

	// Verify removed legacy CSS overrides and hardcoded light-only colors.
	forbiddenFragments := []struct {
		name     string
		fragment string
	}{
		{"custom .btn-primary override", `.btn-primary {`},
		{"custom .btn-secondary override", `.btn-secondary {`},
		{"unused .dashboard-form rule", `.dashboard-form`},
		{"hardcoded #f9f9f9", `#f9f9f9`},
		{"hardcoded #f0f8ff", `#f0f8ff`},
		{"hardcoded #ccc", `#ccc`},
		{"hardcoded #fff", `#fff`},
		{"legacy execCommand copy", `execCommand`},
		{"legacy placeholder value copied", `'(URL will be generated when saved)'`},
	}
	for _, tc := range forbiddenFragments {
		if strings.Contains(body, tc.fragment) {
			t.Errorf("GET /dashboards/create unexpectedly contains %s (%q)", tc.name, tc.fragment)
		}
	}

	// Verify no raw blocking alert(...) or confirm(...) calls exist anywhere on the page.
	rawAlertRe := regexp.MustCompile(`\balert\s*\(`)
	rawConfirmRe := regexp.MustCompile(`\bconfirm\s*\(`)
	if rawAlertRe.MatchString(body) {
		t.Errorf("GET /dashboards/create contains raw alert() call")
	}
	if rawConfirmRe.MatchString(body) {
		t.Errorf("GET /dashboards/create contains raw confirm() call")
	}
}

func TestDashboardCreatePageInlineJSLexicalBalance(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	req := httptest.NewRequest(http.MethodGet, "/dashboards/create", nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("GET /dashboards/create status = %d, want %d", rr.Code, http.StatusOK)
	}

	body := rr.Body.String()
	scriptRe := regexp.MustCompile(`(?s)<script>(.*?)</script>`)
	matches := scriptRe.FindAllStringSubmatch(body, -1)

	foundBuilder := false
	for _, m := range matches {
		if strings.TrimSpace(m[1]) == "" {
			continue
		}
		assertJSLexicalBalance(t, m[1])
		if strings.Contains(m[1], "saveDashboard") {
			foundBuilder = true
		}
	}
	if !foundBuilder {
		t.Fatal("could not locate inline dashboard builder <script> block in /dashboards/create")
	}
}

func assertJSLexicalBalance(t *testing.T, src string) {
	t.Helper()

	type delim struct {
		ch   string
		line int
	}
	var stack []delim
	i := 0
	n := len(src)
	line := 1

	advance := func(count int) {
		for k := 0; k < count && i < n; k++ {
			if src[i] == '\n' {
				line++
			}
			i++
		}
	}

	var scanCode func(inTemplateExpr bool)
	scanTemplate := func(startLine int) {
		for i < n {
			ch := src[i]
			if ch == '\\' {
				advance(2)
			} else if ch == '`' {
				advance(1)
				return
			} else if ch == '$' && i+1 < n && src[i+1] == '{' {
				el := line
				advance(2)
				stack = append(stack, delim{"${", el})
				scanCode(true)
			} else {
				advance(1)
			}
		}
		t.Fatalf("unterminated template literal started at line %d", startLine)
	}

	scanCode = func(inTemplateExpr bool) {
		prevSig := ""
		for i < n {
			ch := src[i]
			if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
				advance(1)
				continue
			}
			// Line comment
			if ch == '/' && i+1 < n && src[i+1] == '/' {
				for i < n && src[i] != '\n' {
					advance(1)
				}
				continue
			}
			// Block comment
			if ch == '/' && i+1 < n && src[i+1] == '*' {
				sl := line
				advance(2)
				closed := false
				for i+1 < n {
					if src[i] == '*' && src[i+1] == '/' {
						advance(2)
						closed = true
						break
					}
					advance(1)
				}
				if !closed {
					t.Fatalf("unterminated block comment at line %d", sl)
				}
				continue
			}
			// String literal
			if ch == '\'' || ch == '"' {
				quote := ch
				sl := line
				advance(1)
				closed := false
				for i < n {
					if src[i] == '\\' {
						advance(2)
					} else if src[i] == '\n' {
						t.Fatalf("unescaped newline in string started at line %d", sl)
					} else if src[i] == quote {
						advance(1)
						closed = true
						break
					} else {
						advance(1)
					}
				}
				if !closed {
					t.Fatalf("unterminated string started at line %d", sl)
				}
				prevSig = "STR"
				continue
			}
			// Template literal
			if ch == '`' {
				sl := line
				advance(1)
				scanTemplate(sl)
				prevSig = "TPL"
				continue
			}
			// Regex literal
			if ch == '/' && (prevSig == "" || prevSig == "(" || prevSig == "=" || prevSig == ":" ||
				prevSig == "," || prevSig == "!" || prevSig == "?" || prevSig == "[" ||
				prevSig == "{" || prevSig == ";" || prevSig == "&" || prevSig == "|" || prevSig == "return") {
				sl := line
				advance(1)
				inClass := false
				closed := false
				for i < n {
					if src[i] == '\\' {
						advance(2)
					} else if src[i] == '\n' {
						t.Fatalf("unterminated regex literal at line %d", sl)
					} else if src[i] == '[' {
						inClass = true
						advance(1)
					} else if src[i] == ']' {
						inClass = false
						advance(1)
					} else if src[i] == '/' && !inClass {
						advance(1)
						for i < n && ((src[i] >= 'a' && src[i] <= 'z') || (src[i] >= 'A' && src[i] <= 'Z')) {
							advance(1)
						}
						closed = true
						break
					} else {
						advance(1)
					}
				}
				if !closed {
					t.Fatalf("unterminated regex literal started at line %d", sl)
				}
				prevSig = "REG"
				continue
			}
			// Opening delimiters
			if ch == '(' || ch == '[' || ch == '{' {
				stack = append(stack, delim{string(ch), line})
				prevSig = string(ch)
				advance(1)
				continue
			}
			// Closing delimiters
			if ch == ')' || ch == ']' || ch == '}' {
				if len(stack) == 0 {
					t.Fatalf("unmatched %q at line %d", string(ch), line)
				}
				top := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if ch == '}' && top.ch == "${" && inTemplateExpr {
					advance(1)
					return
				}
				want := map[string]byte{"(": ')', "[": ']', "{": '}'}[top.ch]
				if want != ch {
					t.Fatalf("mismatched %q (line %d) closed by %q (line %d)", top.ch, top.line, string(ch), line)
				}
				prevSig = string(ch)
				advance(1)
				continue
			}
			// Identifiers
			if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' || ch == '$' {
				start := i
				for i < n && ((src[i] >= 'a' && src[i] <= 'z') || (src[i] >= 'A' && src[i] <= 'Z') || (src[i] >= '0' && src[i] <= '9') || src[i] == '_' || src[i] == '$') {
					advance(1)
				}
				word := src[start:i]
				if word == "return" || word == "case" || word == "throw" || word == "typeof" || word == "in" || word == "of" {
					prevSig = word
				} else {
					prevSig = "ID"
				}
				continue
			}
			// Numbers
			if ch >= '0' && ch <= '9' {
				for i < n && ((src[i] >= '0' && src[i] <= '9') || (src[i] >= 'a' && src[i] <= 'z') || (src[i] >= 'A' && src[i] <= 'Z') || src[i] == '.' || src[i] == '_') {
					advance(1)
				}
				prevSig = "NUM"
				continue
			}
			prevSig = string(ch)
			advance(1)
		}
	}

	scanCode(false)
	if len(stack) != 0 {
		t.Fatalf("unclosed delimiters at EOF: %+v", stack)
	}
}
