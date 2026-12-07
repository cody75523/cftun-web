package store

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSQLiteEncryptionAndLegacyJSONMigration(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CF_PANEL_SECRET_KEY", "my-super-secret-master-key-2026")

	// 1. Seed a legacy plaintext data/config.json
	legacyCfg := Config{
		ActiveProfileID: "p1",
		CloudflaredPath: "/usr/local/bin/cloudflared",
		Health:          DefaultHealthConfig(),
		Auth: AuthConfig{
			Enabled:       true,
			Username:      "alandong",
			PasswordHash:  "hmac-sha256-v1$100000$abcd$ef01",
			SessionSecret: "legacy-session-secret-xyz",
			UpdatedAt:     time.Now(),
		},
		Profiles: []Profile{
			{
				ID:        "p1",
				Name:      "主账号",
				APIToken:  "PLAINTEXT_CF_API_TOKEN_987654321",
				AccountID: "acc_12345",
			},
		},
		Runners: []LocalRunnerConfig{
			{
				ID:        "r1",
				Name:      "NAS隧道",
				TunnelID:  "tun_abc",
				Token:     "PLAINTEXT_TUNNEL_TOKEN_1122334455",
				Protocol:  "http2",
				AutoStart: true,
			},
		},
	}
	rawJSON, _ := json.MarshalIndent(legacyCfg, "", "  ")
	legacyPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(legacyPath, rawJSON, 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. Open Store -> must migrate into cftun.db AND delete legacy config.json
	st, err := New(dir)
	if err != nil {
		t.Fatalf("New store failed: %v", err)
	}

	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatalf("expected legacy config.json to be deleted after migration, stat err=%v", err)
	}

	// 3. Verify raw SQLite file does NOT contain plaintext API Token or Tunnel Token!
	dbBytes, err := os.ReadFile(st.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(dbBytes, []byte("PLAINTEXT_CF_API_TOKEN_987654321")) {
		t.Fatal("API token found in plaintext inside SQLite DB!")
	}
	if bytes.Contains(dbBytes, []byte("PLAINTEXT_TUNNEL_TOKEN_1122334455")) {
		t.Fatal("Tunnel token found in plaintext inside SQLite DB!")
	}
	if bytes.Contains(dbBytes, []byte("legacy-session-secret-xyz")) {
		t.Fatal("Session secret found in plaintext inside SQLite DB!")
	}

	// 4. Verify decrypted values match in memory & persist across reopen
	prof, ok := st.ActiveProfile()
	if !ok || prof.APIToken != "PLAINTEXT_CF_API_TOKEN_987654321" || prof.AccountID != "acc_12345" {
		t.Fatalf("migrated profile mismatch: %+v", prof)
	}
	r, ok := st.GetRunner("r1")
	if !ok || r.Token != "PLAINTEXT_TUNNEL_TOKEN_1122334455" || !r.AutoStart {
		t.Fatalf("migrated runner mismatch: %+v", r)
	}
	if st.GetAuthConfig().SessionSecret != "legacy-session-secret-xyz" {
		t.Fatalf("migrated session secret mismatch")
	}

	// 5. Health events persist across restart
	if err := st.AppendHealthEvent(HealthEventRecord{
		Level:      "success",
		Type:       "network_restored",
		RunnerName: "NAS隧道",
		Message:    "断网恢复自动重连成功",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen with same key
	st2, err := New(dir)
	if err != nil {
		t.Fatalf("reopen store failed: %v", err)
	}
	defer st2.Close()

	evs := st2.ListHealthEvents(10)
	if len(evs) != 1 || evs[0].Message != "断网恢复自动重连成功" {
		t.Fatalf("expected persisted health event after reopen, got %+v", evs)
	}

	// 6. Reopening with WRONG CF_PANEL_SECRET_KEY must fail decryption cleanly
	t.Setenv("CF_PANEL_SECRET_KEY", "wrong-key")
	if stBad, err := New(dir); err == nil {
		_ = stBad.Close()
		t.Fatal("expected decryption failure with wrong master key")
	}
}
