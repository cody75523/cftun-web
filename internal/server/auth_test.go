package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"cf-panel/internal/runner"
	"cf-panel/internal/store"
)

func TestAuthLifecycleAndProtection(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr := runner.NewManager(st)
	defer mgr.Shutdown()

	srv := New(st, mgr, nil)
	h := srv.Handler()

	// 1. Initially needsSetup = true, protected API blocked with 401
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/auth/status", nil))
	var status map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &status)
	if status["needsSetup"] != true || status["authenticated"] != false {
		t.Fatalf("unexpected initial auth status: %v", status)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 before setup, got %d", rec.Code)
	}

	// 2. Setup admin password -> returns session cookie
	cookie1 := setupAuthedSession(t, h)

	// 3. Second setup must be rejected with 403
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/auth/setup", bytes.NewBufferString(`{"username":"hacker","password":"password123"}`)))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on duplicate setup, got %d", rec.Code)
	}

	// 4. Wrong password rejected with 401
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"username":"admin","password":"wrong"}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong password, got %d", rec.Code)
	}

	// 5. Right password returns 200 + cookie
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"username":"admin","password":"password123"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid login, got %d", rec.Code)
	}

	// 6. Change password invalidates previous session cookie
	req := httptest.NewRequest(http.MethodPut, "/api/auth/password", bytes.NewBufferString(`{"currentPassword":"password123","newUsername":"alandong","newPassword":"newpassword456"}`))
	req.AddCookie(cookie1)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on password update, got %d: %s", rec.Code, rec.Body.String())
	}
	var cookie2 *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookieName {
			cookie2 = c
		}
	}
	if cookie2 == nil {
		t.Fatal("expected rotated cookie after password change")
	}

	// Old cookie1 must now be rejected (401)
	req = httptest.NewRequest(http.MethodGet, "/api/settings", nil)
	req.AddCookie(cookie1)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected old cookie to be invalidated (401), got %d", rec.Code)
	}

	// New cookie2 succeeds (200)
	req = httptest.NewRequest(http.MethodGet, "/api/settings", nil)
	req.AddCookie(cookie2)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected new cookie to succeed (200), got %d", rec.Code)
	}
}
