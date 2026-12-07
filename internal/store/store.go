package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// Profile represents a Cloudflare API account configuration.
type Profile struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	APIToken    string    `json:"apiToken"`
	AccountID   string    `json:"accountId"`
	AccountName string    `json:"accountName,omitempty"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// LocalRunnerConfig stores persistent configuration for a locally managed cloudflared process.
type LocalRunnerConfig struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	TunnelID    string    `json:"tunnelId,omitempty"`
	Token       string    `json:"token"`
	Protocol    string    `json:"protocol"` // auto, http2, quic
	AutoStart   bool      `json:"autoStart"`
	ExtraArgs   []string  `json:"extraArgs,omitempty"`
	MetricsPort int       `json:"metricsPort,omitempty"` // 0 = auto assign
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// HealthConfig controls network detection and automatic reconnection behavior.
type HealthConfig struct {
	Enabled                   bool     `json:"enabled"`
	CheckIntervalSec          int      `json:"checkIntervalSec"`
	FailureThreshold          int      `json:"failureThreshold"`
	StartupGraceSec           int      `json:"startupGraceSec"`
	ReconnectBackoffSec       int      `json:"reconnectBackoffSec"`
	MaxBackoffSec             int      `json:"maxBackoffSec"`
	AutoReconnectOnNetRestore bool     `json:"autoReconnectOnNetRestore"`
	NetRestoreWaitSec         int      `json:"netRestoreWaitSec"`
	ProbeTargets              []string `json:"probeTargets"`
}

// AuthConfig stores web panel login credentials and session signing key.
type AuthConfig struct {
	Enabled       bool      `json:"enabled"`
	Username      string    `json:"username"`
	PasswordHash  string    `json:"passwordHash,omitempty"`
	SessionSecret string    `json:"sessionSecret,omitempty"`
	UpdatedAt     time.Time `json:"updatedAt,omitempty"`
}

// HealthEventRecord is a persisted health / auto-reconnect event.
type HealthEventRecord struct {
	ID         string    `json:"id"`
	Timestamp  time.Time `json:"timestamp"`
	Level      string    `json:"level"`
	Type       string    `json:"type"`
	RunnerID   string    `json:"runnerId,omitempty"`
	RunnerName string    `json:"runnerName,omitempty"`
	Message    string    `json:"message"`
}

// Config is the in-memory view of the persisted SQLite configuration.
type Config struct {
	ActiveProfileID string              `json:"activeProfileId"`
	Profiles        []Profile           `json:"profiles"`
	CloudflaredPath string              `json:"cloudflaredPath"`
	Health          HealthConfig        `json:"health"`
	Auth            AuthConfig          `json:"auth"`
	Runners         []LocalRunnerConfig `json:"runners"`
}

func DefaultHealthConfig() HealthConfig {
	return HealthConfig{
		Enabled:                   true,
		CheckIntervalSec:          10,
		FailureThreshold:          3,
		StartupGraceSec:           15,
		ReconnectBackoffSec:       3,
		MaxBackoffSec:             30,
		AutoReconnectOnNetRestore: true,
		NetRestoreWaitSec:         8,
		ProbeTargets: []string{
			"1.1.1.1:443",
			"api.cloudflare.com:443",
			"223.5.5.5:443",
		},
	}
}

func DefaultConfig() Config {
	return Config{
		Profiles: []Profile{},
		Health:   DefaultHealthConfig(),
		Auth: AuthConfig{
			Enabled:       true,
			Username:      "admin",
			SessionSecret: NewSecret(32),
		},
		Runners: []LocalRunnerConfig{},
	}
}

func NewID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func NewSecret(numBytes int) string {
	b := make([]byte, numBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type Store struct {
	mu      sync.RWMutex
	dataDir string
	dbPath  string
	db      *sql.DB
	cipher  *Cipher
	cfg     Config
}

func New(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}

	ciph, err := NewCipher(dataDir)
	if err != nil {
		return nil, err
	}

	dbPath := filepath.Join(dataDir, "cftun.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("打开 SQLite 数据库失败: %w", err)
	}
	// Single writer connection prevents SQLITE_BUSY under concurrent Go goroutines
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(`PRAGMA journal_mode=WAL; PRAGMA busy_timeout=5000; PRAGMA foreign_keys=ON;`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("初始化 SQLite PRAGMA 失败: %w", err)
	}

	s := &Store{
		dataDir: dataDir,
		dbPath:  dbPath,
		db:      db,
		cipher:  ciph,
		cfg:     DefaultConfig(),
	}

	if err := s.initSchema(); err != nil {
		_ = db.Close()
		return nil, err
	}

	if err := s.migrateLegacyJSONIfPresent(); err != nil {
		_ = db.Close()
		return nil, err
	}

	if err := s.loadAll(); err != nil {
		_ = db.Close()
		return nil, err
	}

	return s, nil
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != nil {
		err := s.db.Close()
		s.db = nil
		return err
	}
	return nil
}

func (s *Store) DataDir() string {
	return s.dataDir
}

func (s *Store) DBPath() string {
	return s.dbPath
}

func (s *Store) KeySource() string {
	return s.cipher.KeySource()
}

func (s *Store) initSchema() error {
	ddl := `
CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS profiles (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	api_token_enc TEXT NOT NULL,
	account_id TEXT NOT NULL,
	account_name TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS runners (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	tunnel_id TEXT NOT NULL DEFAULT '',
	token_enc TEXT NOT NULL,
	protocol TEXT NOT NULL DEFAULT 'auto',
	auto_start INTEGER NOT NULL DEFAULT 0,
	extra_args TEXT NOT NULL DEFAULT '[]',
	metrics_port INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS health_events (
	id TEXT PRIMARY KEY,
	timestamp TEXT NOT NULL,
	level TEXT NOT NULL,
	type TEXT NOT NULL,
	runner_id TEXT NOT NULL DEFAULT '',
	runner_name TEXT NOT NULL DEFAULT '',
	message TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_health_events_ts ON health_events(timestamp DESC);
`
	_, err := s.db.Exec(ddl)
	return err
}

// migrateLegacyJSONIfPresent migrates plaintext data/config.json into encrypted SQLite
// inside a single transaction, then securely zeroes & deletes the legacy JSON file.
func (s *Store) migrateLegacyJSONIfPresent() error {
	legacyPath := filepath.Join(s.dataDir, "config.json")
	raw, err := os.ReadFile(legacyPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("读取旧版 config.json 失败: %w", err)
	}

	var old Config
	if err := json.Unmarshal(raw, &old); err != nil {
		return fmt.Errorf("解析旧版 config.json 失败: %w", err)
	}
	normalizeConfig(&old)

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if tx != nil {
			_ = tx.Rollback()
		}
	}()

	nowStr := time.Now().Format(time.RFC3339Nano)
	upsertSetting := func(k, v string) error {
		_, err := tx.Exec(
			`INSERT INTO settings(key, value, updated_at) VALUES(?, ?, ?)
			 ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`,
			k, v, nowStr,
		)
		return err
	}

	if err := upsertSetting("active_profile_id", old.ActiveProfileID); err != nil {
		return err
	}
	if err := upsertSetting("cloudflared_path", old.CloudflaredPath); err != nil {
		return err
	}
	healthJSON, _ := json.Marshal(old.Health)
	if err := upsertSetting("health_config", string(healthJSON)); err != nil {
		return err
	}

	authToStore := old.Auth
	if authToStore.SessionSecret != "" {
		encSec, err := s.cipher.Encrypt(authToStore.SessionSecret)
		if err != nil {
			return err
		}
		authToStore.SessionSecret = encSec
	}
	authJSON, _ := json.Marshal(authToStore)
	if err := upsertSetting("auth_config", string(authJSON)); err != nil {
		return err
	}

	for _, p := range old.Profiles {
		encTok, err := s.cipher.Encrypt(p.APIToken)
		if err != nil {
			return err
		}
		ts := p.UpdatedAt
		if ts.IsZero() {
			ts = time.Now()
		}
		if _, err := tx.Exec(
			`INSERT INTO profiles(id, name, api_token_enc, account_id, account_name, updated_at)
			 VALUES(?, ?, ?, ?, ?, ?)
			 ON CONFLICT(id) DO UPDATE SET name=excluded.name, api_token_enc=excluded.api_token_enc, account_id=excluded.account_id, account_name=excluded.account_name, updated_at=excluded.updated_at`,
			p.ID, p.Name, encTok, p.AccountID, p.AccountName, ts.Format(time.RFC3339Nano),
		); err != nil {
			return err
		}
	}

	for _, r := range old.Runners {
		encTok, err := s.cipher.Encrypt(r.Token)
		if err != nil {
			return err
		}
		extraJSON, _ := json.Marshal(r.ExtraArgs)
		createdAt := r.CreatedAt
		if createdAt.IsZero() {
			createdAt = time.Now()
		}
		updatedAt := r.UpdatedAt
		if updatedAt.IsZero() {
			updatedAt = time.Now()
		}
		autoInt := 0
		if r.AutoStart {
			autoInt = 1
		}
		if _, err := tx.Exec(
			`INSERT INTO runners(id, name, tunnel_id, token_enc, protocol, auto_start, extra_args, metrics_port, created_at, updated_at)
			 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT(id) DO UPDATE SET name=excluded.name, tunnel_id=excluded.tunnel_id, token_enc=excluded.token_enc, protocol=excluded.protocol, auto_start=excluded.auto_start, extra_args=excluded.extra_args, metrics_port=excluded.metrics_port, updated_at=excluded.updated_at`,
			r.ID, r.Name, r.TunnelID, encTok, r.Protocol, autoInt, string(extraJSON), r.MetricsPort,
			createdAt.Format(time.RFC3339Nano), updatedAt.Format(time.RFC3339Nano),
		); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交旧配置迁移事务失败: %w", err)
	}
	tx = nil

	if err := SecureRemove(legacyPath); err != nil {
		log.Printf("警告：已迁移至 SQLite，但清理旧 config.json 失败: %v", err)
	} else {
		log.Printf("已将旧版明文 config.json 迁移至 AES-256-GCM 加密的 SQLite (%s)，并安全删除旧文件", s.dbPath)
	}
	return nil
}

func (s *Store) loadAll() error {
	cfg := DefaultConfig()

	// 1. Load settings
	rows, err := s.db.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return err
	}
	hasAuthSetting := false
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			_ = rows.Close()
			return err
		}
		switch k {
		case "active_profile_id":
			cfg.ActiveProfileID = v
		case "cloudflared_path":
			cfg.CloudflaredPath = v
		case "health_config":
			_ = json.Unmarshal([]byte(v), &cfg.Health)
		case "auth_config":
			hasAuthSetting = true
			_ = json.Unmarshal([]byte(v), &cfg.Auth)
			if cfg.Auth.SessionSecret != "" {
				decSec, decErr := s.cipher.Decrypt(cfg.Auth.SessionSecret)
				if decErr != nil {
					_ = rows.Close()
					return decErr
				}
				cfg.Auth.SessionSecret = decSec
			}
		}
	}
	_ = rows.Close()

	// 2. Load profiles
	pRows, err := s.db.Query(`SELECT id, name, api_token_enc, account_id, account_name, updated_at FROM profiles ORDER BY rowid ASC`)
	if err != nil {
		return err
	}
	for pRows.Next() {
		var p Profile
		var encTok, updStr string
		if err := pRows.Scan(&p.ID, &p.Name, &encTok, &p.AccountID, &p.AccountName, &updStr); err != nil {
			_ = pRows.Close()
			return err
		}
		plainTok, decErr := s.cipher.Decrypt(encTok)
		if decErr != nil {
			_ = pRows.Close()
			return decErr
		}
		p.APIToken = plainTok
		p.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updStr)
		cfg.Profiles = append(cfg.Profiles, p)
	}
	_ = pRows.Close()

	// 3. Load runners
	rRows, err := s.db.Query(`SELECT id, name, tunnel_id, token_enc, protocol, auto_start, extra_args, metrics_port, created_at, updated_at FROM runners ORDER BY rowid ASC`)
	if err != nil {
		return err
	}
	for rRows.Next() {
		var r LocalRunnerConfig
		var encTok, extraStr, createdStr, updStr string
		var autoInt int
		if err := rRows.Scan(&r.ID, &r.Name, &r.TunnelID, &encTok, &r.Protocol, &autoInt, &extraStr, &r.MetricsPort, &createdStr, &updStr); err != nil {
			_ = rRows.Close()
			return err
		}
		plainTok, decErr := s.cipher.Decrypt(encTok)
		if decErr != nil {
			_ = rRows.Close()
			return decErr
		}
		r.Token = plainTok
		r.AutoStart = autoInt != 0
		_ = json.Unmarshal([]byte(extraStr), &r.ExtraArgs)
		r.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdStr)
		r.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updStr)
		cfg.Runners = append(cfg.Runners, r)
	}
	_ = rRows.Close()

	normalizeConfig(&cfg)
	s.cfg = cfg

	// Persist initial default auth/health settings on brand-new DB so SessionSecret stays stable across restarts
	if !hasAuthSetting {
		if err := s.persistSettingLocked("health_config", mustJSON(s.cfg.Health)); err != nil {
			return err
		}
		if err := s.persistAuthLocked(s.cfg.Auth); err != nil {
			return err
		}
	}
	return nil
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (s *Store) persistSettingLocked(key, value string) error {
	_, err := s.db.Exec(
		`INSERT INTO settings(key, value, updated_at) VALUES(?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`,
		key, value, time.Now().Format(time.RFC3339Nano),
	)
	return err
}

func (s *Store) persistAuthLocked(auth AuthConfig) error {
	stored := auth
	if stored.SessionSecret != "" {
		enc, err := s.cipher.Encrypt(stored.SessionSecret)
		if err != nil {
			return err
		}
		stored.SessionSecret = enc
	}
	return s.persistSettingLocked("auth_config", mustJSON(stored))
}

func normalizeConfig(cfg *Config) {
	if cfg.Profiles == nil {
		cfg.Profiles = []Profile{}
	}
	if cfg.Runners == nil {
		cfg.Runners = []LocalRunnerConfig{}
	}
	def := DefaultHealthConfig()
	if cfg.Health.CheckIntervalSec <= 0 {
		cfg.Health.CheckIntervalSec = def.CheckIntervalSec
	}
	if cfg.Health.FailureThreshold <= 0 {
		cfg.Health.FailureThreshold = def.FailureThreshold
	}
	if cfg.Health.StartupGraceSec <= 0 {
		cfg.Health.StartupGraceSec = def.StartupGraceSec
	}
	if cfg.Health.ReconnectBackoffSec <= 0 {
		cfg.Health.ReconnectBackoffSec = def.ReconnectBackoffSec
	}
	if cfg.Health.MaxBackoffSec <= 0 {
		cfg.Health.MaxBackoffSec = def.MaxBackoffSec
	}
	if cfg.Health.NetRestoreWaitSec <= 0 {
		cfg.Health.NetRestoreWaitSec = def.NetRestoreWaitSec
	}
	if len(cfg.Health.ProbeTargets) == 0 {
		cfg.Health.ProbeTargets = def.ProbeTargets
	}
	if cfg.Auth.Username == "" {
		cfg.Auth.Username = "admin"
	}
	if cfg.Auth.SessionSecret == "" {
		cfg.Auth.SessionSecret = NewSecret(32)
	}
	if cfg.Auth.PasswordHash == "" && cfg.Auth.UpdatedAt.IsZero() {
		cfg.Auth.Enabled = true
	}
}

func (s *Store) GetConfig() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneConfig(s.cfg)
}

func cloneConfig(c Config) Config {
	out := c
	out.Profiles = append([]Profile(nil), c.Profiles...)
	out.Runners = make([]LocalRunnerConfig, len(c.Runners))
	for i, r := range c.Runners {
		rc := r
		rc.ExtraArgs = append([]string(nil), r.ExtraArgs...)
		out.Runners[i] = rc
	}
	out.Health.ProbeTargets = append([]string(nil), c.Health.ProbeTargets...)
	return out
}

func (s *Store) ActiveProfile() (*Profile, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.cfg.Profiles {
		if s.cfg.Profiles[i].ID == s.cfg.ActiveProfileID {
			p := s.cfg.Profiles[i]
			return &p, true
		}
	}
	if len(s.cfg.Profiles) > 0 {
		p := s.cfg.Profiles[0]
		return &p, true
	}
	return nil, false
}

func (s *Store) UpsertProfile(p Profile) (Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if p.ID == "" {
		p.ID = NewID()
	}
	p.UpdatedAt = now

	foundIdx := -1
	for i := range s.cfg.Profiles {
		if s.cfg.Profiles[i].ID == p.ID {
			foundIdx = i
			if p.APIToken == "" {
				p.APIToken = s.cfg.Profiles[i].APIToken
			}
			break
		}
	}

	encTok, err := s.cipher.Encrypt(p.APIToken)
	if err != nil {
		return Profile{}, err
	}

	if _, err := s.db.Exec(
		`INSERT INTO profiles(id, name, api_token_enc, account_id, account_name, updated_at)
		 VALUES(?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET name=excluded.name, api_token_enc=excluded.api_token_enc, account_id=excluded.account_id, account_name=excluded.account_name, updated_at=excluded.updated_at`,
		p.ID, p.Name, encTok, p.AccountID, p.AccountName, p.UpdatedAt.Format(time.RFC3339Nano),
	); err != nil {
		return Profile{}, err
	}

	if foundIdx >= 0 {
		s.cfg.Profiles[foundIdx] = p
	} else {
		s.cfg.Profiles = append(s.cfg.Profiles, p)
	}
	if s.cfg.ActiveProfileID == "" {
		s.cfg.ActiveProfileID = p.ID
		_ = s.persistSettingLocked("active_profile_id", p.ID)
	}
	return p, nil
}

func (s *Store) DeleteProfile(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec(`DELETE FROM profiles WHERE id=?`, id); err != nil {
		return err
	}
	next := make([]Profile, 0, len(s.cfg.Profiles))
	for _, p := range s.cfg.Profiles {
		if p.ID != id {
			next = append(next, p)
		}
	}
	s.cfg.Profiles = next
	if s.cfg.ActiveProfileID == id {
		if len(next) > 0 {
			s.cfg.ActiveProfileID = next[0].ID
		} else {
			s.cfg.ActiveProfileID = ""
		}
		return s.persistSettingLocked("active_profile_id", s.cfg.ActiveProfileID)
	}
	return nil
}

func (s *Store) SetActiveProfile(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.cfg.Profiles {
		if p.ID == id {
			if err := s.persistSettingLocked("active_profile_id", id); err != nil {
				return err
			}
			s.cfg.ActiveProfileID = id
			return nil
		}
	}
	return errors.New("profile not found")
}

func (s *Store) UpdateCloudflaredPath(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.persistSettingLocked("cloudflared_path", path); err != nil {
		return err
	}
	s.cfg.CloudflaredPath = path
	return nil
}

func (s *Store) UpdateHealthConfig(hc HealthConfig) (HealthConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cfg
	next.Health = hc
	normalizeConfig(&next)
	if err := s.persistSettingLocked("health_config", mustJSON(next.Health)); err != nil {
		return HealthConfig{}, err
	}
	s.cfg.Health = next.Health
	out := s.cfg.Health
	out.ProbeTargets = append([]string(nil), s.cfg.Health.ProbeTargets...)
	return out, nil
}

func (s *Store) GetAuthConfig() AuthConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.Auth
}

func (s *Store) UpdateAuthConfig(auth AuthConfig) (AuthConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	auth.UpdatedAt = time.Now()
	if auth.SessionSecret == "" {
		auth.SessionSecret = NewSecret(32)
	}
	if err := s.persistAuthLocked(auth); err != nil {
		return AuthConfig{}, err
	}
	s.cfg.Auth = auth
	return s.cfg.Auth, nil
}

func (s *Store) UpsertRunner(r LocalRunnerConfig) (LocalRunnerConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if r.ID == "" {
		r.ID = NewID()
		r.CreatedAt = now
	}
	if r.Protocol == "" {
		r.Protocol = "auto"
	}
	r.UpdatedAt = now

	foundIdx := -1
	for i := range s.cfg.Runners {
		if s.cfg.Runners[i].ID == r.ID {
			foundIdx = i
			if r.Token == "" {
				r.Token = s.cfg.Runners[i].Token
			}
			if r.CreatedAt.IsZero() {
				r.CreatedAt = s.cfg.Runners[i].CreatedAt
			}
			break
		}
	}

	encTok, err := s.cipher.Encrypt(r.Token)
	if err != nil {
		return LocalRunnerConfig{}, err
	}
	autoInt := 0
	if r.AutoStart {
		autoInt = 1
	}
	if r.ExtraArgs == nil {
		r.ExtraArgs = []string{}
	}

	if _, err := s.db.Exec(
		`INSERT INTO runners(id, name, tunnel_id, token_enc, protocol, auto_start, extra_args, metrics_port, created_at, updated_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET name=excluded.name, tunnel_id=excluded.tunnel_id, token_enc=excluded.token_enc, protocol=excluded.protocol, auto_start=excluded.auto_start, extra_args=excluded.extra_args, metrics_port=excluded.metrics_port, updated_at=excluded.updated_at`,
		r.ID, r.Name, r.TunnelID, encTok, r.Protocol, autoInt, mustJSON(r.ExtraArgs), r.MetricsPort,
		r.CreatedAt.Format(time.RFC3339Nano), r.UpdatedAt.Format(time.RFC3339Nano),
	); err != nil {
		return LocalRunnerConfig{}, err
	}

	if foundIdx >= 0 {
		s.cfg.Runners[foundIdx] = r
	} else {
		s.cfg.Runners = append(s.cfg.Runners, r)
	}
	return r, nil
}

func (s *Store) GetRunner(id string) (LocalRunnerConfig, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, r := range s.cfg.Runners {
		if r.ID == id {
			rc := r
			rc.ExtraArgs = append([]string(nil), r.ExtraArgs...)
			return rc, true
		}
	}
	return LocalRunnerConfig{}, false
}

func (s *Store) DeleteRunner(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec(`DELETE FROM runners WHERE id=?`, id); err != nil {
		return err
	}
	next := make([]LocalRunnerConfig, 0, len(s.cfg.Runners))
	for _, r := range s.cfg.Runners {
		if r.ID != id {
			next = append(next, r)
		}
	}
	s.cfg.Runners = next
	return nil
}

// AppendHealthEvent persists a health/reconnect event and keeps the newest 300 entries.
func (s *Store) AppendHealthEvent(ev HealthEventRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	if ev.ID == "" {
		ev.ID = NewID()
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now()
	}
	if _, err := s.db.Exec(
		`INSERT INTO health_events(id, timestamp, level, type, runner_id, runner_name, message) VALUES(?, ?, ?, ?, ?, ?, ?)`,
		ev.ID, ev.Timestamp.Format(time.RFC3339Nano), ev.Level, ev.Type, ev.RunnerID, ev.RunnerName, ev.Message,
	); err != nil {
		return err
	}
	_, _ = s.db.Exec(
		`DELETE FROM health_events WHERE id NOT IN (SELECT id FROM health_events ORDER BY timestamp DESC LIMIT 300)`,
	)
	return nil
}

// ListHealthEvents loads the most recent health/reconnect events from SQLite.
func (s *Store) ListHealthEvents(limit int) []HealthEventRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return []HealthEventRecord{}
	}
	if limit <= 0 {
		limit = 120
	}
	rows, err := s.db.Query(
		`SELECT id, timestamp, level, type, runner_id, runner_name, message FROM health_events ORDER BY timestamp DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return []HealthEventRecord{}
	}
	defer rows.Close()

	out := make([]HealthEventRecord, 0, limit)
	for rows.Next() {
		var ev HealthEventRecord
		var tsStr string
		if err := rows.Scan(&ev.ID, &tsStr, &ev.Level, &ev.Type, &ev.RunnerID, &ev.RunnerName, &ev.Message); err == nil {
			ev.Timestamp, _ = time.Parse(time.RFC3339Nano, tsStr)
			out = append(out, ev)
		}
	}
	return out
}

// MaskSecret masks tokens for safe display in frontend responses.
func MaskSecret(secret string) string {
	if secret == "" {
		return ""
	}
	if len(secret) <= 8 {
		return "****"
	}
	return secret[:4] + "••••••••" + secret[len(secret)-4:]
}
