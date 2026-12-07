package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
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
	CheckIntervalSec          int      `json:"checkIntervalSec"`          // interval for health & network checks
	FailureThreshold          int      `json:"failureThreshold"`          // consecutive /ready failures before restart
	StartupGraceSec           int      `json:"startupGraceSec"`           // grace period after process start before probing /ready
	ReconnectBackoffSec       int      `json:"reconnectBackoffSec"`       // initial backoff on crash
	MaxBackoffSec             int      `json:"maxBackoffSec"`             // max backoff on repeated failures
	AutoReconnectOnNetRestore bool     `json:"autoReconnectOnNetRestore"` // force check/restart when network returns
	NetRestoreWaitSec         int      `json:"netRestoreWaitSec"`         // seconds to wait for natural recovery before forced restart
	ProbeTargets              []string `json:"probeTargets"`              // TCP host:port targets for internet connectivity
}

// AuthConfig stores web panel login credentials and session signing key.
type AuthConfig struct {
	Enabled       bool      `json:"enabled"`
	Username      string    `json:"username"`
	PasswordHash  string    `json:"passwordHash,omitempty"`
	SessionSecret string    `json:"sessionSecret,omitempty"`
	UpdatedAt     time.Time `json:"updatedAt,omitempty"`
}

// Config is the root persisted configuration document.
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
	mu       sync.RWMutex
	filePath string
	cfg      Config
}

func New(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	filePath := filepath.Join(dataDir, "config.json")
	s := &Store{
		filePath: filePath,
		cfg:      DefaultConfig(),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	data, err := os.ReadFile(s.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s.saveLocked()
		}
		return err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	normalizeConfig(&cfg)
	s.cfg = cfg
	return nil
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
	// If existing config predates Auth feature (no PasswordHash yet), default Enabled to true so setup triggers.
	if cfg.Auth.PasswordHash == "" && cfg.Auth.UpdatedAt.IsZero() {
		cfg.Auth.Enabled = true
	}
}

func (s *Store) saveLocked() error {
	data, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.filePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	// On Windows os.Rename fails if target exists in some cases; remove or replace cleanly.
	if err := os.Rename(tmp, s.filePath); err != nil {
		_ = os.Remove(s.filePath)
		if err2 := os.Rename(tmp, s.filePath); err2 != nil {
			_ = os.Remove(tmp)
			return err2
		}
	}
	return nil
}

func (s *Store) DataDir() string {
	return filepath.Dir(s.filePath)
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
	found := false
	for i := range s.cfg.Profiles {
		if s.cfg.Profiles[i].ID == p.ID {
			// Keep existing token if frontend sends empty token on edit
			if p.APIToken == "" {
				p.APIToken = s.cfg.Profiles[i].APIToken
			}
			s.cfg.Profiles[i] = p
			found = true
			break
		}
	}
	if !found {
		s.cfg.Profiles = append(s.cfg.Profiles, p)
	}
	if s.cfg.ActiveProfileID == "" {
		s.cfg.ActiveProfileID = p.ID
	}
	if err := s.saveLocked(); err != nil {
		return Profile{}, err
	}
	return p, nil
}

func (s *Store) DeleteProfile(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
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
	}
	return s.saveLocked()
}

func (s *Store) SetActiveProfile(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.cfg.Profiles {
		if p.ID == id {
			s.cfg.ActiveProfileID = id
			return s.saveLocked()
		}
	}
	return errors.New("profile not found")
}

func (s *Store) UpdateCloudflaredPath(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.CloudflaredPath = path
	return s.saveLocked()
}

func (s *Store) UpdateHealthConfig(hc HealthConfig) (HealthConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.Health = hc
	normalizeConfig(&s.cfg)
	if err := s.saveLocked(); err != nil {
		return HealthConfig{}, err
	}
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
	s.cfg.Auth = auth
	if err := s.saveLocked(); err != nil {
		return AuthConfig{}, err
	}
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
	found := false
	for i := range s.cfg.Runners {
		if s.cfg.Runners[i].ID == r.ID {
			if r.Token == "" {
				r.Token = s.cfg.Runners[i].Token
			}
			if r.CreatedAt.IsZero() {
				r.CreatedAt = s.cfg.Runners[i].CreatedAt
			}
			s.cfg.Runners[i] = r
			found = true
			break
		}
	}
	if !found {
		s.cfg.Runners = append(s.cfg.Runners, r)
	}
	if err := s.saveLocked(); err != nil {
		return LocalRunnerConfig{}, err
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
	next := make([]LocalRunnerConfig, 0, len(s.cfg.Runners))
	for _, r := range s.cfg.Runners {
		if r.ID != id {
			next = append(next, r)
		}
	}
	s.cfg.Runners = next
	return s.saveLocked()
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
