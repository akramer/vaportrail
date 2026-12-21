package web

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func readEmbeddedUIJS(t *testing.T) string {
	t.Helper()
	raw, err := staticFS.ReadFile("static/vaportrail-ui.js")
	if err != nil {
		t.Fatalf("failed to read embedded vaportrail-ui.js: %v", err)
	}
	if len(raw) == 0 {
		t.Fatal("embedded vaportrail-ui.js is empty")
	}
	return string(raw)
}

func TestStaticVaporTrailUIJSServedWithETag(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	req := httptest.NewRequest(http.MethodGet, "/static/vaportrail-ui.js", nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("GET /static/vaportrail-ui.js returned status %d, want %d", rr.Code, http.StatusOK)
	}
	if ct := rr.Header().Get("Content-Type"); ct != "application/javascript" {
		t.Errorf("GET /static/vaportrail-ui.js Content-Type = %q, want %q", ct, "application/javascript")
	}
	if cc := rr.Header().Get("Cache-Control"); cc != "public, max-age=3600" {
		t.Errorf("GET /static/vaportrail-ui.js Cache-Control = %q, want %q", cc, "public, max-age=3600")
	}

	etag := rr.Header().Get("ETag")
	if etag == "" || !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `"`) {
		t.Fatalf("GET /static/vaportrail-ui.js missing quoted ETag, got %q", etag)
	}
	if rr.Body.Len() == 0 {
		t.Fatal("GET /static/vaportrail-ui.js returned empty body")
	}

	// Exact ETag conditional GET -> 304 Not Modified
	condReq := httptest.NewRequest(http.MethodGet, "/static/vaportrail-ui.js", nil)
	condReq.Header.Set("If-None-Match", etag)
	condRR := httptest.NewRecorder()
	s.router.ServeHTTP(condRR, condReq)

	if condRR.Code != http.StatusNotModified {
		t.Fatalf("conditional GET /static/vaportrail-ui.js returned status %d, want %d", condRR.Code, http.StatusNotModified)
	}
	if condRR.Body.Len() != 0 {
		t.Errorf("conditional GET /static/vaportrail-ui.js expected empty body on 304, got %d bytes", condRR.Body.Len())
	}
	if got := condRR.Header().Get("ETag"); got != etag {
		t.Errorf("conditional GET /static/vaportrail-ui.js ETag = %q, want %q", got, etag)
	}
}

func TestUIJSLexicalBalance(t *testing.T) {
	src := readEmbeddedUIJS(t)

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

func TestUIJSExportsAndFeatures(t *testing.T) {
	src := readEmbeddedUIJS(t)

	apiIdx := strings.LastIndex(src, "const VaporTrailUI = {")
	if apiIdx == -1 {
		t.Fatal("could not locate VaporTrailUI public API block in vaportrail-ui.js")
	}
	apiBlock := src[apiIdx:]

	requiredExports := []string{
		"escapeHTML",
		"toLocalISO",
		"formatPresetDurationMs",
		"showToast",
		"showInlineAlert",
		"clearInlineAlert",
		"confirmAction",
		"copyToClipboard",
		"createRequestGuard",
		"setChartLoading",
		"createTimeToolbar",
	}
	for _, exp := range requiredExports {
		if !strings.Contains(apiBlock, exp) {
			t.Errorf("expected VaporTrailUI export %q in public API block", exp)
		}
	}

	requiredSnippets := []struct {
		name    string
		snippet string
	}{
		{"strict mode IIFE", `'use strict'`},
		{"global VaporTrailUI export", `window.VaporTrailUI = VaporTrailUI`},
		{"global VaporTrail escapeHTML fallback", `window.VaporTrail = { escapeHTML }`},
		{"preset 15m", `'15m'`},
		{"preset 1h", `'1h'`},
		{"preset 6h", `'6h'`},
		{"preset 24h", `'24h'`},
		{"preset 7d", `'7d'`},
		{"preset 30d", `'30d'`},
		{"toast container class", `vt-toast-container`},
		{"toast assertive aria-live", `'assertive'`},
		{"confirm modal role dialog", `setAttribute('role', 'dialog')`},
		{"confirm modal aria-modal", `setAttribute('aria-modal', 'true')`},
		{"clipboard fallback execCommand", `execCommand('copy')`},
		{"clipboard button feedback", `'Copied!'`},
		{"AbortController race guard", `new AbortController()`},
		{"chart loading overlay", `vt-chart-loading`},
		{"chart loading spinner", `spinner-border`},
		{"chart loading accessible label", `visually-hidden`},
		{"toolbar class", `vt-toolbar`},
		{"toolbar error slot", `vt-toolbar-error`},
		{"toolbar start >= end validation", `start >= end`},
		{"toolbar popstate listener", `addEventListener('popstate'`},
		{"toolbar popstate cleanup", `removeEventListener('popstate'`},
		{"history replaceState", `window.history.replaceState`},
		{"history pushState", `window.history.pushState`},
		{"auto-refresh hidden tab guard", `document.hidden`},
		{"toolbar controller getState", `getState`},
		{"toolbar controller setRange", `setRange`},
		{"toolbar controller applyPreset", `applyPreset`},
		{"toolbar controller shiftRange", `shiftRange`},
		{"toolbar controller resetZoom", `resetZoom`},
		{"toolbar controller setOption", `setOption`},
		{"toolbar controller syncFromURL", `syncFromURL`},
		{"toolbar controller setExtraURLParams", `setExtraURLParams`},
		{"toolbar controller triggerRefresh", `triggerRefresh`},
		{"toolbar controller destroy", `destroy`},
	}

	for _, tc := range requiredSnippets {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(src, tc.snippet) {
				t.Errorf("vaportrail-ui.js missing %s (%q)", tc.name, tc.snippet)
			}
		})
	}
}

func TestAllRenderedPagesIncludeVaporTrailUIJS(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	targetID, slug := setupLayoutTestFixtures(t, database)

	routes := []struct {
		name        string
		path        string
		needsCharts bool
	}{
		{name: "targets", path: "/", needsCharts: true},
		{name: "graph", path: "/graph/" + strconv.FormatInt(targetID, 10), needsCharts: true},
		{name: "dashboards_view", path: "/dashboards/view", needsCharts: true},
		{name: "dashboards_create", path: "/dashboards/create", needsCharts: false},
		{name: "status", path: "/status", needsCharts: false},
		{name: "public_dashboard", path: "/public/" + slug, needsCharts: true},
	}

	const uiScriptTag = `<script src="/static/vaportrail-ui.js"></script>`

	for _, tc := range routes {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rr := httptest.NewRecorder()
			s.router.ServeHTTP(rr, req)

			if rr.Code != http.StatusOK {
				t.Fatalf("GET %s returned status %d, want %d", tc.path, rr.Code, http.StatusOK)
			}

			body := rr.Body.String()
			if !strings.Contains(body, uiScriptTag) {
				t.Errorf("GET %s missing %s", tc.path, uiScriptTag)
			}

			// Inline escapeHTML shim should be completely removed from layout.html.
			if strings.Contains(body, "const VaporTrail = {") {
				t.Errorf("GET %s still contains legacy inline VaporTrail escapeHTML shim", tc.path)
			}

			// On chart pages, vaportrail-ui.js should load after vaportrail-charts.js.
			if tc.needsCharts {
				chartsIdx := strings.Index(body, `/static/vaportrail-charts.js`)
				uiIdx := strings.Index(body, `/static/vaportrail-ui.js`)
				if chartsIdx < 0 || uiIdx < 0 || uiIdx < chartsIdx {
					t.Errorf("GET %s expected /static/vaportrail-ui.js after /static/vaportrail-charts.js (charts=%d, ui=%d)", tc.path, chartsIdx, uiIdx)
				}
			}
		})
	}
}
