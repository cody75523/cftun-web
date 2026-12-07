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

func setupAuthedSession(t *testing.T, h http.Handler) *http.Cookie {
	t.Helper()
	body := bytes.NewBufferString(`{"username":"admin","password":"password123"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/auth/setup", body)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("auth setup expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookieName {
			return c
		}
	}
	t.Fatal("expected session cookie after setup")
	return nil
}

func TestSettingsAndRunnerCRUD(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr := runner.NewManager(st)
	defer mgr.Shutdown()

	srv := New(st, mgr, nil)
	h := srv.Handler()
	cookie := setupAuthedSession(t, h)

	doReq := func(method, path, payload string) *httptest.ResponseRecorder {
		var body *bytes.Buffer
		if payload != "" {
			body = bytes.NewBufferString(payload)
		} else {
			body = bytes.NewBuffer(nil)
		}
		req := httptest.NewRequest(method, path, body)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Overview returns 200 when authenticated
	rec := doReq(http.MethodGet, "/api/system/overview", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("overview expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Create Profile & verify token is masked
	rec = doReq(http.MethodPost, "/api/settings/profiles", `{"name":"主账号","apiToken":"cf_secret_token_1234567890","accountId":"acc123"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("upsert profile expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var prof map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &prof)
	if prof["apiTokenMasked"] == "cf_secret_token_1234567890" {
		t.Fatal("expected API token to be masked in response")
	}

	// 3. Create Local Runner
	rec = doReq(http.MethodPost, "/api/runners", `{"name":"本地测试隧道","token":"eyJtesttoken1234567890","protocol":"http2","autoStart":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("upsert runner expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var rSnap map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &rSnap)
	runnerID, _ := rSnap["id"].(string)
	if runnerID == "" {
		t.Fatal("expected runner id")
	}

	// 4. Update Health Config
	rec = doReq(http.MethodPut, "/api/settings/health", `{"enabled":true,"checkIntervalSec":8,"failureThreshold":2,"startupGraceSec":10,"reconnectBackoffSec":2,"maxBackoffSec":20,"autoReconnectOnNetRestore":true,"netRestoreWaitSec":6,"probeTargets":["1.1.1.1:443"]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("update health expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// 5. Delete Runner
	rec = doReq(http.MethodDelete, "/api/runners/"+runnerID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete runner expected 200, got %d", rec.Code)
	}
}
