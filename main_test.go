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
	defer st.Close()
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

func TestBootstrapFromEnv(t *testing.T) {
	t.Setenv("CF_PANEL_USER", "envadmin")
	t.Setenv("CF_PANEL_PASS", "envpass123")
	t.Setenv("CF_API_TOKEN", "cf_env_token_123456")
	t.Setenv("CF_ACCOUNT_ID", "acc_env_999")
	t.Setenv("CF_PROFILE_NAME", "Docker主账号")
	t.Setenv("CF_TUNNEL_TOKEN", "eyJ_env_tunnel_token")
	t.Setenv("CF_TUNNEL_NAME", "主隧道")
	t.Setenv("CF_TUNNEL_PROTOCOL", "http2")

	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	bootstrapFromEnv(st)

	auth := st.GetAuthConfig()
	if auth.Username != "envadmin" || auth.PasswordHash == "" {
		t.Fatalf("expected env admin credentials initialized, got user=%q", auth.Username)
	}
	prof, ok := st.ActiveProfile()
	if !ok || prof.APIToken != "cf_env_token_123456" || prof.AccountID != "acc_env_999" || prof.Name != "Docker主账号" {
		t.Fatalf("unexpected active profile: %+v", prof)
	}
	r, ok := st.GetRunner("env-tunnel")
	if !ok || r.Name != "主隧道" || !r.AutoStart || r.Protocol != "http2" {
		t.Fatalf("unexpected env runner: %+v", r)
	}
}
