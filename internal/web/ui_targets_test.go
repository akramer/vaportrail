package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func renderTargetsPage(t *testing.T) string {
	t.Helper()
	s, database := setupTestServer(t)
	defer database.Close()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("GET / returned status %d, want %d", rr.Code, http.StatusOK)
	}
	return rr.Body.String()
}

func readEmbeddedDashboardHTML(t *testing.T) string {
	t.Helper()
	raw, err := templatesJS.ReadFile("templates/dashboard.html")
	if err != nil {
		t.Fatalf("failed to read embedded templates/dashboard.html: %v", err)
	}
	if len(raw) == 0 {
		t.Fatal("embedded templates/dashboard.html is empty")
	}
	return string(raw)
}

func extractInlineScripts(t *testing.T, html string) []string {
	t.Helper()
	re := regexp.MustCompile(`(?is)<script(?:\s+[^>]*)?>([\s\S]*?)</script>`)
	matches := re.FindAllStringSubmatch(html, -1)
	var scripts []string
	for _, m := range matches {
		openTagEnd := strings.Index(m[0], ">")
		openTag := ""
		if openTagEnd > 0 {
			openTag = m[0][:openTagEnd+1]
		}
		if strings.Contains(strings.ToLower(openTag), "src=") {
			continue
		}
		if strings.TrimSpace(m[1]) != "" {
			scripts = append(scripts, m[1])
		}
	}
	return scripts
}

func verifyJSLexicalBalance(t *testing.T, name, src string) {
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
		t.Fatalf("%s: unterminated template literal started at line %d", name, startLine)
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
					t.Fatalf("%s: unterminated block comment at line %d", name, sl)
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
						t.Fatalf("%s: unescaped newline in string started at line %d", name, sl)
					} else if src[i] == quote {
						advance(1)
						closed = true
						break
					} else {
						advance(1)
					}
				}
				if !closed {
					t.Fatalf("%s: unterminated string started at line %d", name, sl)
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
						t.Fatalf("%s: unterminated regex literal at line %d", name, sl)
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
					t.Fatalf("%s: unterminated regex literal started at line %d", name, sl)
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
					t.Fatalf("%s: unmatched %q at line %d", name, string(ch), line)
				}
				top := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if ch == '}' && top.ch == "${" && inTemplateExpr {
					advance(1)
					return
				}
				want := map[string]byte{"(": ')', "[": ']', "{": '}'}[top.ch]
				if want != ch {
					t.Fatalf("%s: mismatched %q (line %d) closed by %q (line %d)", name, top.ch, top.line, string(ch), line)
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
		t.Fatalf("%s: unclosed delimiters at EOF: %+v", name, stack)
	}
}

func TestTargetsPageHeaderSearchAndHeadingHierarchy(t *testing.T) {
	body := renderTargetsPage(t)

	required := []string{
		`<h1 class="h2 mb-0">Targets</h1>`,
		`id="target-count-badge"`,
		`<label for="target-search" class="visually-hidden">Filter targets</label>`,
		`id="target-search"`,
		`id="add-target-btn"`,
		`btn btn-primary`,
		`<h2 class="h5 mb-0">`,
	}
	for _, frag := range required {
		if !strings.Contains(body, frag) {
			t.Errorf("GET / missing expected header/hierarchy fragment %q", frag)
		}
	}

	// Verify no skipped heading levels (no <h3> tags in targets page).
	if strings.Contains(body, "<h3") {
		t.Errorf("GET / unexpectedly contains <h3> heading tag; expected semantic h1 -> h2 hierarchy")
	}
}

func TestTargetsPageToolbarCardsAndToolkitWiring(t *testing.T) {
	body := renderTargetsPage(t)

	required := []struct {
		name    string
		snippet string
	}{
		{"toolbar container", `id="targets-toolbar"`},
		{"createTimeToolbar call", `VaporTrailUI.createTimeToolbar(`},
		{"toolbar idPrefix", `idPrefix: 'targets-tb'`},
		{"toolbar presets", `presets: ['1h', '6h', '24h', '7d', '30d']`},
		{"toolbar defaultPreset", `defaultPreset: '1h'`},
		{"toolbar showGraphMode", `showGraphMode: true`},
		{"toolbar showLogScale", `showLogScale: true`},
		{"toolbar showUncapY", `showUncapY: true`},
		{"toolbar showRawToggle", `showRawToggle: false`},
		{"toolbar showAutoRefresh", `showAutoRefresh: true`},
		{"toolbar syncURL", `syncURL: true`},
		{"request guard creation", `VaporTrailUI.createRequestGuard()`},
		{"abort signal passed to fetch", `fetch(url, { signal })`},
		{"zoom complete wired to toolbar.setRange", `toolbar.setRange(start, end,`},
		{"zoom reason zoom", `reason: 'zoom'`},
		{"zoom replaceHistory true", `replaceHistory: true`},
		{"chart loading overlay", `VaporTrailUI.setChartLoading(`},
		{"summary stats computation", `VaporTrail.computeSummaryStats(data)`},
		{"chart legend rendering", `VaporTrail.renderChartLegend(`},
		{"hidden legend state preservation", `VaporTrail.getHiddenLabels(`},
		{"latency chart rendering", `VaporTrail.renderLatencyChart(`},
		{"health status dot", `vt-status-dot`},
		{"KPI pills", `vt-kpi-pill`},
		{"chart container", `vt-chart-container`},
		{"external tooltip overlay", `vt-tooltip-overlay`},
		{"accessible chart canvas role", `role="img" aria-label="Latency chart for`},
		{"Details button", `btn btn-outline-primary btn-sm`},
		{"Edit button", `btn btn-outline-secondary btn-sm`},
		{"Delete button", `btn btn-outline-danger btn-sm`},
		{"accessible confirmAction delete", `VaporTrailUI.confirmAction(`},
		{"toast notifications", `VaporTrailUI.showToast(`},
		{"inline alerts", `VaporTrailUI.showInlineAlert(`},
		{"clear inline alerts", `VaporTrailUI.clearInlineAlert(`},
		{"empty targets CTA", `Add Your First Target`},
	}

	for _, tc := range required {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(body, tc.snippet) {
				t.Errorf("GET / missing %s (%q)", tc.name, tc.snippet)
			}
		})
	}
}

func TestTargetsPageModalAccessibilityAndValidation(t *testing.T) {
	body := renderTargetsPage(t)

	required := []struct {
		name    string
		snippet string
	}{
		{"Bootstrap modal container", `<div class="modal fade" id="target-modal" tabindex="-1" aria-labelledby="target-modal-title" aria-hidden="true">`},
		{"scrollable lg modal dialog", `<div class="modal-dialog modal-lg modal-dialog-scrollable">`},
		{"modal title heading", `id="target-modal-title"`},
		{"bootstrap.Modal.getOrCreateInstance", `bootstrap.Modal.getOrCreateInstance(modalEl)`},
		{"modal inline error container", `id="target-modal-error"`},
		{"label for name", `<label for="name"`},
		{"label for probe-type", `<label for="probe-type"`},
		{"label for address", `<label for="address"`},
		{"label for probe-interval", `<label for="probe-interval"`},
		{"label for timeout", `<label for="timeout"`},
		{"address aria-describedby", `aria-describedby="address-help"`},
		{"address help element", `id="address-help"`},
		{"ping placeholder", `e.g. 8.8.8.8 or google.com`},
		{"ping help text", `Hostname or IP address to ICMP ping (must not start with '-').`},
		{"http placeholder", `e.g. https://example.com`},
		{"http help text", `URL or hostname to HTTP GET (http:// is prepended if omitted).`},
		{"dns placeholder", `e.g. 1.1.1.1 or 8.8.8.8:53`},
		{"dns help text", `DNS server IP or host:port to query (sends a UDP DNS query for example.com to this server).`},
		{"retention details section", `<details id="retention-config-section"`},
		{"retention divisibility help text", `Each aggregated window must be an exact multiple of the next smaller window`},
		{"retention at least one aggregated window help", `At least one aggregated window (&gt; 0) is required.`},
		{"retention removal warning container", `id="retention-removal-warning"`},
		{"retention removal warning copy", `will permanently delete their stored aggregated data when saved.`},
		{"accessible window input aria-label", `aria-label="Aggregation window in seconds"`},
		{"accessible remove tier button", `btn btn-outline-danger btn-sm remove-tier-btn`},
	}

	for _, tc := range required {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(body, tc.snippet) {
				t.Errorf("GET / missing %s (%q)", tc.name, tc.snippet)
			}
		})
	}

	// Verify BOTH #probe-interval and #timeout inputs have min="0.001", max="86400", and step="any".
	for _, inputID := range []string{"probe-interval", "timeout"} {
		re := regexp.MustCompile(`<input\b[^>]*\bid="` + inputID + `"[^>]*>`)
		match := re.FindString(body)
		if match == "" {
			t.Fatalf("GET / missing <input id=%q>", inputID)
		}
		for _, attr := range []string{`min="0.001"`, `max="86400"`, `step="any"`} {
			if !strings.Contains(match, attr) {
				t.Errorf("<input id=%q> missing required attribute %s; tag: %s", inputID, attr, match)
			}
		}
	}
}

func TestTargetsPageNoBrowserDialogsOrLegacyFixedModal(t *testing.T) {
	tmpl := readEmbeddedDashboardHTML(t)
	body := renderTargetsPage(t)

	// Disallow raw alert(...) and confirm(...) calls.
	dialogRe := regexp.MustCompile(`\b(alert|confirm)\s*\(`)
	if m := dialogRe.FindString(tmpl); m != "" {
		t.Errorf("dashboard.html must not contain raw browser dialog call %q", m)
	}
	if m := dialogRe.FindString(body); m != "" {
		t.Errorf("GET / response must not contain raw browser dialog call %q", m)
	}

	// Disallow legacy broken fixed modal or hardcoded light-only inline styling.
	forbidden := []string{
		`position:fixed`,
		`background:white`,
		`background: #f9f9f9`,
		`background-color: #ff4444`,
		`border:1px solid black`,
	}
	for _, bad := range forbidden {
		if strings.Contains(tmpl, bad) {
			t.Errorf("dashboard.html still contains legacy inline style %q", bad)
		}
	}
}

func TestTargetsPageInlineScriptLexicalBalance(t *testing.T) {
	tmpl := readEmbeddedDashboardHTML(t)
	scripts := extractInlineScripts(t, tmpl)
	if len(scripts) == 0 {
		t.Fatal("expected at least one inline <script> block in dashboard.html")
	}
	for idx, script := range scripts {
		verifyJSLexicalBalance(t, fmt.Sprintf("dashboard.html script[%d]", idx), script)
	}
}
