package web

import (
	"bytes"
	"context"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestHandleFavicon(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	req := httptest.NewRequest(http.MethodGet, "/favicon.png", nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rr.Code)
	}
	if ct := rr.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("expected Content-Type image/png, got %q", ct)
	}
	if cc := rr.Header().Get("Cache-Control"); cc != "public, max-age=604800" {
		t.Errorf("expected Cache-Control %q, got %q", "public, max-age=604800", cc)
	}

	etag := rr.Header().Get("ETag")
	if etag == "" || !strings.HasPrefix(etag, "\"") || !strings.HasSuffix(etag, "\"") {
		t.Fatalf("expected strong quoted ETag, got %q", etag)
	}

	body := rr.Body.Bytes()
	const maxFaviconBytes = 20 * 1024
	if len(body) == 0 || len(body) >= maxFaviconBytes {
		t.Fatalf("expected favicon size in (0, %d), got %d bytes", maxFaviconBytes, len(body))
	}

	pngMagic := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	if !bytes.HasPrefix(body, pngMagic) {
		t.Fatalf("favicon body does not start with valid PNG header")
	}

	img, err := png.Decode(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("failed to decode favicon PNG: %v", err)
	}
	bounds := img.Bounds()
	if bounds.Dx() != 64 || bounds.Dy() != 64 {
		t.Fatalf("expected 64x64 favicon, got %dx%d", bounds.Dx(), bounds.Dy())
	}

	// Verify transparent corners
	corners := [][2]int{{0, 0}, {63, 0}, {0, 63}, {63, 63}}
	for _, c := range corners {
		_, _, _, a := img.At(c[0], c[1]).RGBA()
		if a != 0 {
			t.Errorf("expected transparent corner pixel (%d,%d) with A==0, got A=%d", c[0], c[1], a)
		}
	}

	// Verify opaque interior badge pixels (center and navy field)
	for _, pt := range [][2]int{{32, 32}, {32, 10}} {
		_, _, _, a := img.At(pt[0], pt[1]).RGBA()
		if a != 0xffff {
			t.Errorf("expected opaque badge pixel (%d,%d) with A==65535, got A=%d", pt[0], pt[1], a)
		}
	}

	// Verify conditional GET with exact, weak, list, and wildcard If-None-Match
	matchHeaders := []string{
		etag,
		"W/" + etag,
		`"other-etag", W/` + etag + `, "third"`,
		"*",
	}
	for _, inm := range matchHeaders {
		condReq := httptest.NewRequest(http.MethodGet, "/favicon.png", nil)
		condReq.Header.Set("If-None-Match", inm)
		condRR := httptest.NewRecorder()
		s.router.ServeHTTP(condRR, condReq)

		if condRR.Code != http.StatusNotModified {
			t.Errorf("If-None-Match=%q: expected 304 Not Modified, got %d", inm, condRR.Code)
		}
		if condRR.Body.Len() != 0 {
			t.Errorf("If-None-Match=%q: expected empty body on 304, got %d bytes", inm, condRR.Body.Len())
		}
		if got := condRR.Header().Get("ETag"); got != etag {
			t.Errorf("If-None-Match=%q: expected ETag %q on 304, got %q", inm, etag, got)
		}
		if got := condRR.Header().Get("Cache-Control"); got != "public, max-age=604800" {
			t.Errorf("If-None-Match=%q: expected Cache-Control %q on 304, got %q", inm, "public, max-age=604800", got)
		}
	}

	// Verify non-matching If-None-Match returns 200 with full body
	missReq := httptest.NewRequest(http.MethodGet, "/favicon.png", nil)
	missReq.Header.Set("If-None-Match", `"not-the-etag"`)
	missRR := httptest.NewRecorder()
	s.router.ServeHTTP(missRR, missReq)
	if missRR.Code != http.StatusOK {
		t.Errorf("expected 200 on non-matching If-None-Match, got %d", missRR.Code)
	}
	if !bytes.Equal(missRR.Body.Bytes(), body) {
		t.Errorf("expected full favicon body on non-matching If-None-Match")
	}
}

func TestHandleStaticChartsJS(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	req := httptest.NewRequest(http.MethodGet, "/static/vaportrail-charts.js", nil)
	rr := httptest.NewRecorder()
	s.router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rr.Code)
	}
	if ct := rr.Header().Get("Content-Type"); ct != "application/javascript" {
		t.Errorf("expected Content-Type application/javascript, got %q", ct)
	}

	cc := rr.Header().Get("Cache-Control")
	if cc != "public, max-age=3600" {
		t.Errorf("expected Cache-Control %q, got %q", "public, max-age=3600", cc)
	}
	if strings.Contains(cc, "no-store") {
		t.Errorf("expected Cache-Control without no-store, got %q", cc)
	}

	etag := rr.Header().Get("ETag")
	if etag == "" || !strings.HasPrefix(etag, "\"") || !strings.HasSuffix(etag, "\"") {
		t.Fatalf("expected strong quoted ETag, got %q", etag)
	}
	if rr.Body.Len() == 0 {
		t.Fatal("expected non-empty JavaScript body")
	}

	// Exact If-None-Match -> 304 Not Modified
	condReq := httptest.NewRequest(http.MethodGet, "/static/vaportrail-charts.js", nil)
	condReq.Header.Set("If-None-Match", etag)
	condRR := httptest.NewRecorder()
	s.router.ServeHTTP(condRR, condReq)

	if condRR.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d", condRR.Code)
	}
	if condRR.Body.Len() != 0 {
		t.Errorf("expected empty body on 304, got %d bytes", condRR.Body.Len())
	}
	if got := condRR.Header().Get("ETag"); got != etag {
		t.Errorf("expected ETag %q on 304, got %q", etag, got)
	}
	if got := condRR.Header().Get("Cache-Control"); got != "public, max-age=3600" {
		t.Errorf("expected Cache-Control %q on 304, got %q", "public, max-age=3600", got)
	}

	// Comma-separated list with weak tag -> 304 Not Modified
	weakListReq := httptest.NewRequest(http.MethodGet, "/static/vaportrail-charts.js", nil)
	weakListReq.Header.Set("If-None-Match", `"stale", W/`+etag)
	weakListRR := httptest.NewRecorder()
	s.router.ServeHTTP(weakListRR, weakListReq)

	if weakListRR.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified for weak ETag list, got %d", weakListRR.Code)
	}
	if weakListRR.Body.Len() != 0 {
		t.Errorf("expected empty body on 304, got %d bytes", weakListRR.Body.Len())
	}
}

func TestHandleStaticPathTraversal(t *testing.T) {
	s, database := setupTestServer(t)
	defer database.Close()

	routerCases := []string{
		"/static/../templates/layout.html",
		"/static/%2e%2e/templates/layout.html",
		"/static/..%2Ftemplates%2Flayout.html",
		"/static/foo/../../templates/layout.html",
		"/static/..",
		"/static/.",
		"/static/",
		"/static//vaportrail-charts.js",
		"/static/nonexistent.js",
	}

	for _, targetPath := range routerCases {
		req := httptest.NewRequest(http.MethodGet, targetPath, nil)
		rr := httptest.NewRecorder()
		s.router.ServeHTTP(rr, req)

		if rr.Code != http.StatusNotFound {
			t.Errorf("GET %s: expected 404 Not Found, got %d", targetPath, rr.Code)
		}
	}

	// Also invoke handleStatic directly to ensure handler-level sanitization rejects unsafe params
	directParams := []string{
		"../templates/layout.html",
		"sub/../../templates/layout.html",
		"/vaportrail-charts.js",
		"..",
		".",
		"",
		`..\templates\layout.html`,
	}

	for _, param := range directParams {
		req := httptest.NewRequest(http.MethodGet, "/static/test", nil)
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("*", param)
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		rr := httptest.NewRecorder()
		s.handleStatic(rr, req)

		if rr.Code != http.StatusNotFound {
			t.Errorf("handleStatic(*=%q): expected 404 Not Found, got %d", param, rr.Code)
		}
	}
}

func TestStaticContentTypes(t *testing.T) {
	cases := map[string]string{
		"app.js":          "application/javascript",
		"dir/app.JS":      "application/javascript",
		"styles.css":      "text/css",
		"favicon.png":     "image/png",
		"logo.svg":        "image/svg+xml",
		"favicon.ico":     "image/x-icon",
		"font.woff2":      "font/woff2",
		"app.js.map":      "application/json",
		"unknown.bin":     "",
	}

	for name, want := range cases {
		if got := staticContentType(name); got != want {
			t.Errorf("staticContentType(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestIfNoneMatchMatches(t *testing.T) {
	const etag = `"abcdef123456"`

	cases := []struct {
		name   string
		values []string
		want   bool
	}{
		{name: "exact match", values: []string{etag}, want: true},
		{name: "weak match", values: []string{"W/" + etag}, want: true},
		{name: "list match", values: []string{`"111", ` + etag + `, "222"`}, want: true},
		{name: "list weak match", values: []string{`"111", W/` + etag}, want: true},
		{name: "quoted comma before match", values: []string{`"a,b", ` + etag}, want: true},
		{name: "wildcard", values: []string{"*"}, want: true},
		{name: "multiple headers", values: []string{`"other"`, `W/` + etag}, want: true},
		{name: "mismatch", values: []string{`"different"`}, want: false},
		{name: "empty", values: nil, want: false},
		{name: "unquoted invalid", values: []string{"abcdef123456"}, want: false},
		{name: "trailing garbage", values: []string{etag + "extra"}, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ifNoneMatchMatches(tc.values, etag); got != tc.want {
				t.Errorf("ifNoneMatchMatches(%q, %q) = %v, want %v", tc.values, etag, got, tc.want)
			}
		})
	}
}
