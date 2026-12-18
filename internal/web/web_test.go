package web_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/exokomodo/organon/internal/web"
)

func TestWebHandlerServesEmbeddedSPAAndAssets(t *testing.T) {
	h := web.Handler()

	cases := []struct {
		name            string
		method          string
		path            string
		wantStatus      int
		wantContentType string
		wantContains    string
	}{
		{
			name:            "root index",
			method:          http.MethodGet,
			path:            "/",
			wantStatus:      http.StatusOK,
			wantContentType: "text/html; charset=utf-8",
			wantContains:    `<div id="app"`,
		},
		{
			name:            "run route index",
			method:          http.MethodGet,
			path:            "/runs/run_01JXYZ",
			wantStatus:      http.StatusOK,
			wantContentType: "text/html; charset=utf-8",
			wantContains:    `/assets/app.js`,
		},
		{
			name:            "head root",
			method:          http.MethodHead,
			path:            "/",
			wantStatus:      http.StatusOK,
			wantContentType: "text/html; charset=utf-8",
		},
		{
			name:            "assets app.js",
			method:          http.MethodGet,
			path:            "/assets/app.js",
			wantStatus:      http.StatusOK,
			wantContentType: "application/javascript; charset=utf-8",
			wantContains:    "Organon",
		},
		{
			name:            "top-level app.js",
			method:          http.MethodGet,
			path:            "/app.js",
			wantStatus:      http.StatusOK,
			wantContentType: "application/javascript; charset=utf-8",
			wantContains:    "Organon",
		},
		{
			name:            "assets styles.css",
			method:          http.MethodGet,
			path:            "/assets/styles.css",
			wantStatus:      http.StatusOK,
			wantContentType: "text/css; charset=utf-8",
			wantContains:    "--bg-canvas",
		},
		{
			name:            "top-level styles.css",
			method:          http.MethodGet,
			path:            "/styles.css",
			wantStatus:      http.StatusOK,
			wantContentType: "text/css; charset=utf-8",
			wantContains:    "--bg-canvas",
		},
		{
			name:       "unknown api returns 404",
			method:     http.MethodGet,
			path:       "/api/unknown",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "missing asset extension returns 404",
			method:     http.MethodGet,
			path:       "/assets/nonexistent.js",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "unknown top-level asset returns 404",
			method:     http.MethodGet,
			path:       "/missing.png",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "nested run subpath returns 404",
			method:     http.MethodGet,
			path:       "/runs/run_1/extra",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "post rejected with 405",
			method:     http.MethodPost,
			path:       "/",
			wantStatus: http.StatusMethodNotAllowed,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, http.NoBody)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("%s %s: status=%d, want %d (body=%q)", tc.method, tc.path, rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantContentType != "" {
				if got := rec.Header().Get("Content-Type"); got != tc.wantContentType {
					t.Fatalf("%s %s: Content-Type=%q, want %q", tc.method, tc.path, got, tc.wantContentType)
				}
				if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
					t.Fatalf("%s %s: Cache-Control=%q, want no-cache", tc.method, tc.path, got)
				}
			}
			if tc.method == http.MethodHead && rec.Body.Len() != 0 {
				t.Fatalf("HEAD %s returned non-empty body (%d bytes)", tc.path, rec.Body.Len())
			}
			if tc.wantContains != "" && !strings.Contains(rec.Body.String(), tc.wantContains) {
				t.Fatalf("%s %s: body missing %q", tc.method, tc.path, tc.wantContains)
			}
		})
	}
}
