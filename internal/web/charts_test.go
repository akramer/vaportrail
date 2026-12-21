package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func readEmbeddedChartsJS(t *testing.T) string {
	t.Helper()
	raw, err := staticFS.ReadFile("static/vaportrail-charts.js")
	if err != nil {
		t.Fatalf("failed to read embedded vaportrail-charts.js: %v", err)
	}
	if len(raw) == 0 {
		t.Fatal("embedded vaportrail-charts.js is empty")
	}
	return string(raw)
}

func TestChartsJSExportsAndPalette(t *testing.T) {
	src := readEmbeddedChartsJS(t)

	// Verify all 8 Okabe-Ito-inspired palette colors are defined
	paletteColors := []string{
		"#0072B2",
		"#D55E00",
		"#009E73",
		"#CC79A7",
		"#E69F00",
		"#56B4E9",
		"#7E57C2",
		"#26A69A",
	}
	for _, hex := range paletteColors {
		if !strings.Contains(src, hex) {
			t.Errorf("expected PALETTE color %s in vaportrail-charts.js", hex)
		}
	}

	// Verify unreadable legacy neon palette colors are completely removed
	forbiddenColors := []string{
		"#FF0000",
		"#00FF00",
		"#0000FF",
		"#FF00FF",
		"#00FFFF",
		"#FFFF00",
		"#00ffff",
		"rgba(0, 255, 0",
		"rgba(255, 0, 0",
	}
	for _, bad := range forbiddenColors {
		if strings.Contains(src, bad) {
			t.Errorf("unexpected legacy neon color %q still present in vaportrail-charts.js", bad)
		}
	}

	// Verify public API block exports both legacy and newly added helpers
	apiIdx := strings.LastIndex(src, "return {")
	if apiIdx == -1 {
		t.Fatal("could not locate public API return block in vaportrail-charts.js")
	}
	apiBlock := src[apiIdx:]

	requiredExports := []string{
		"PALETTE",
		"getSeriesColor",
		"escapeHTML",
		"toLocalISO",
		"TIME_DISPLAY_FORMATS",
		"formatDurationSeconds",
		"formatLatencyMs",
		"computeSummaryStats",
		"getHiddenLabels",
		"renderChartLegend",
		"calculateSuggestedYMax",
		"transformToBarData",
		"createTimeoutBackgroundPlugin",
		"createLineTimeoutPlugin",
		"createMedianLinePlugin",
		"createHoverHighlightPlugin",
		"createHeatmapGradient",
		"createExternalTooltipHandler",
		"renderLatencyChart",
		"getTimeParamsFromURL",
		"updateURLTimeParams",
	}
	for _, exp := range requiredExports {
		if !strings.Contains(apiBlock, exp) {
			t.Errorf("expected VaporTrail public export %q in return block", exp)
		}
	}
}

func TestChartsJSFeaturesAndFixes(t *testing.T) {
	src := readEmbeddedChartsJS(t)

	requiredSnippets := []struct {
		name    string
		snippet string
	}{
		{"dark theme detection", `getAttribute('data-bs-theme') === 'dark'`},
		{"theme change listener", `addEventListener('vaportrail:themechange'`},
		{"theme live update", `chart.update('none')`},
		{"wheel zoom ctrl modifier", `modifierKey: 'ctrl'`},
		{"drag zoom shift modifier", `modifierKey: 'shift'`},
		{"external tooltip 100% timeout NA", `N/A (100% timeout)`},
		{"single-target builtin 100% timeout", `100% Timeout`},
		{"external tooltip max-height clamp", `calc(100% - 12px)`},
		{"external tooltip overflow-y", `overflowY = 'auto'`},
		{"single-target line timeout fill", `rgba(220, 53, 69, 0.45)`},
		{"single-target line timeout border", `rgba(220, 53, 69, 0.85)`},
		{"single-target line y1 title", `text: 'Timeout (%)'`},
		{"raw scatter amber fill", `#f59e0b`},
		{"raw scatter dark border", `#92400e`},
		{"raw timeouts dataset", `label: 'Raw Timeouts'`},
		{"raw timeouts crossRot marker", `pointStyle: 'crossRot'`},
		{"noDataOverlay plugin id", `id: 'noDataOverlay'`},
		{"noDataOverlay empty message", `No data for this time range`},
		{"uncapY option", `uncapY`},
		{"vtMeta clipping metadata", `$vtMeta`},
		{"onMetaUpdate callback", `onMetaUpdate`},
		{"yClipped indicator plugin", `id: 'yClippedIndicator'`},
		{"multi-target line timeout plugin", `id: 'multiTargetLineTimeout'`},
		{"legend visibility preservation", `hiddenLabels`},
		{"URL replaceState support", `window.history.replaceState`},
		{"URL pushState backward compat", `window.history.pushState`},
		{"legend interaction hint", `Ctrl+scroll or Shift+drag to zoom`},
		{"Bootstrap theme CSS vars in legend", `var(--bs-`},
		{"proportional timeout wash max alpha", `TIMEOUT_WASH_MAX_ALPHA`},
		{"timeout wash min alpha cutoff", `TIMEOUT_WASH_MIN_ALPHA`},
		{"timeout top stripe minimum loss ratio", `TIMEOUT_STRIPE_MIN_RATIO`},
		{"timeout line marker minimum loss ratio", `TIMEOUT_MARKER_MIN_RATIO`},
		{"proportional top stripe opacity", `ctx.globalAlpha = Math.max(0, Math.min(1, stripe.timeoutPct))`},
	}

	for _, tc := range requiredSnippets {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(src, tc.snippet) {
				t.Errorf("vaportrail-charts.js missing %s (%q)", tc.name, tc.snippet)
			}
		})
	}

	if strings.Contains(src, "0.08 + 0.37") {
		t.Errorf("vaportrail-charts.js must not use a non-zero 0.08 background wash floor for tiny packet loss")
	}
}

func TestChartsJSLexicalBalance(t *testing.T) {
	src := readEmbeddedChartsJS(t)

	// Verify strings, template literals (including nested ${...}), comments, and brackets are balanced.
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

func TestChartsJSServedViaHTTP(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	req := httptest.NewRequest(http.MethodGet, "/static/vaportrail-charts.js", nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rr.Code)
	}
	body := rr.Body.String()
	for _, needle := range []string{"computeSummaryStats", "renderChartLegend", "getSeriesColor", "noDataOverlay"} {
		if !strings.Contains(body, needle) {
			t.Errorf("HTTP response for /static/vaportrail-charts.js missing %q", needle)
		}
	}
}
