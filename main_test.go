package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cf-panel/internal/runner"
	"cf-panel/internal/server"
	"cf-panel/internal/store"
)

func TestEmbeddedStaticAndAPIIntegration(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr := runner.NewManager(st)
	defer mgr.Shutdown()

	srv := server.New(st, mgr, newStaticHandler())
	h := srv.Handler()

	// 1. Embedded Vue index.html
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /, got %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "CF-Panel") || !strings.Contains(body, "/assets/") {
		t.Fatalf("expected built Vue index.html with /assets/, got: %s", body)
	}

	// 2. SPA fallback route
	req = httptest.NewRequest(http.MethodGet, "/some/spa/route", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for SPA fallback, got %d", rec.Code)
	}

	// 3. Public healthz endpoint
	req = httptest.NewRequest(http.MethodGet, "/api/healthz", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /api/healthz, got %d", rec.Code)
	}

	// 4. Protected API returns 401 before login
	req = httptest.NewRequest(http.MethodGet, "/api/system/overview", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated /api/system/overview, got %d", rec.Code)
	}
}
