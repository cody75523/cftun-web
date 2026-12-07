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

func TestSettingsAndRunnerCRUD(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr := runner.NewManager(st)
	defer mgr.Shutdown()

	srv := New(st, mgr, nil)
	h := srv.Handler()

	// 1. Overview returns 200
	req := httptest.NewRequest(http.MethodGet, "/api/system/overview", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("overview expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Create Profile & verify token is masked
	body := bytes.NewBufferString(`{"name":"主账号","apiToken":"cf_secret_token_1234567890","accountId":"acc123"}`)
	req = httptest.NewRequest(http.MethodPost, "/api/settings/profiles", body)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upsert profile expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var prof map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &prof)
	if prof["apiTokenMasked"] == "cf_secret_token_1234567890" {
		t.Fatal("expected API token to be masked in response")
	}

	// 3. Create Local Runner
	body = bytes.NewBufferString(`{"name":"本地测试隧道","token":"eyJtesttoken1234567890","protocol":"http2","autoStart":true}`)
	req = httptest.NewRequest(http.MethodPost, "/api/runners", body)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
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
	body = bytes.NewBufferString(`{"enabled":true,"checkIntervalSec":8,"failureThreshold":2,"startupGraceSec":10,"reconnectBackoffSec":2,"maxBackoffSec":20,"autoReconnectOnNetRestore":true,"netRestoreWaitSec":6,"probeTargets":["1.1.1.1:443"]}`)
	req = httptest.NewRequest(http.MethodPut, "/api/settings/health", body)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("update health expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// 5. Delete Runner
	req = httptest.NewRequest(http.MethodDelete, "/api/runners/"+runnerID, nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete runner expected 200, got %d", rec.Code)
	}
}
