package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"cf-panel/internal/cloudflare"
	"cf-panel/internal/runner"
	"cf-panel/internal/store"
)

type Server struct {
	store   *store.Store
	manager *runner.Manager
	mux     *http.ServeMux
	static  http.Handler
	limiter *loginLimiter
}

func New(st *store.Store, mgr *runner.Manager, static http.Handler) *Server {
	s := &Server{
		store:   st,
		manager: mgr,
		mux:     http.NewServeMux(),
		static:  static,
		limiter: newLoginLimiter(),
	}
	s.registerRoutes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.corsMiddleware(s.authMiddleware(s.mux))
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) registerRoutes() {
	// Public Healthz & Auth
	s.mux.HandleFunc("GET /api/healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	s.mux.HandleFunc("POST /api/auth/setup", s.handleAuthSetup)
	s.mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	s.mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)
	s.mux.HandleFunc("PUT /api/auth/password", s.handleAuthUpdateCredentials)
	s.mux.HandleFunc("PUT /api/auth/toggle", s.handleAuthToggle)

	// Overview & SSE
	s.mux.HandleFunc("GET /api/system/overview", s.handleOverview)
	s.mux.HandleFunc("GET /api/events/stream", s.handleSSE)
	s.mux.HandleFunc("POST /api/health/check-now", s.handleHealthCheckNow)
	s.mux.HandleFunc("POST /api/tools/probe-service", s.handleProbeService)

	// Settings & Profiles
	s.mux.HandleFunc("GET /api/settings", s.handleGetSettings)
	s.mux.HandleFunc("POST /api/settings/profiles", s.handleUpsertProfile)
	s.mux.HandleFunc("DELETE /api/settings/profiles/{id}", s.handleDeleteProfile)
	s.mux.HandleFunc("POST /api/settings/profiles/{id}/activate", s.handleActivateProfile)
	s.mux.HandleFunc("POST /api/settings/verify", s.handleVerifyToken)
	s.mux.HandleFunc("PUT /api/settings/cloudflared", s.handleUpdateCloudflared)
	s.mux.HandleFunc("POST /api/settings/cloudflared/download", s.handleDownloadCloudflared)
	s.mux.HandleFunc("PUT /api/settings/health", s.handleUpdateHealth)

	// Cloudflare Tunnels
	s.mux.HandleFunc("GET /api/tunnels", s.handleListTunnels)
	s.mux.HandleFunc("POST /api/tunnels", s.handleCreateTunnel)
	s.mux.HandleFunc("DELETE /api/tunnels/{id}", s.handleDeleteTunnel)
	s.mux.HandleFunc("GET /api/tunnels/{id}/token", s.handleGetTunnelToken)
	s.mux.HandleFunc("GET /api/tunnels/{id}/config", s.handleGetTunnelConfig)
	s.mux.HandleFunc("PUT /api/tunnels/{id}/config", s.handleUpdateTunnelConfig)
	s.mux.HandleFunc("POST /api/tunnels/{id}/adopt", s.handleAdoptTunnel)

	// Cloudflare Zones & DNS
	s.mux.HandleFunc("GET /api/zones", s.handleListZones)
	s.mux.HandleFunc("GET /api/zones/{zoneId}/dns", s.handleListDNS)
	s.mux.HandleFunc("POST /api/zones/{zoneId}/dns", s.handleCreateDNS)
	s.mux.HandleFunc("PUT /api/zones/{zoneId}/dns/{recordId}", s.handleUpdateDNS)
	s.mux.HandleFunc("DELETE /api/zones/{zoneId}/dns/{recordId}", s.handleDeleteDNS)

	// Local cloudflared runners
	s.mux.HandleFunc("GET /api/runners", s.handleListRunners)
	s.mux.HandleFunc("POST /api/runners", s.handleUpsertRunner)
	s.mux.HandleFunc("DELETE /api/runners/{id}", s.handleDeleteRunner)
	s.mux.HandleFunc("POST /api/runners/{id}/start", s.handleStartRunner)
	s.mux.HandleFunc("POST /api/runners/{id}/stop", s.handleStopRunner)
	s.mux.HandleFunc("POST /api/runners/{id}/restart", s.handleRestartRunner)
	s.mux.HandleFunc("GET /api/runners/{id}/logs", s.handleGetRunnerLogs)
	s.mux.HandleFunc("DELETE /api/runners/{id}/logs", s.handleClearRunnerLogs)

	// Static SPA fallback
	if s.static != nil {
		s.mux.Handle("/", s.static)
	}
}

// --- Helpers ---

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, err error) {
	msg := "unknown error"
	if err != nil {
		msg = err.Error()
	}
	writeJSON(w, status, map[string]any{"error": msg})
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(r.Body)
	return dec.Decode(dst)
}

func (s *Server) activeCFClient() (*cloudflare.Client, string, error) {
	p, ok := s.store.ActiveProfile()
	if !ok || p.APIToken == "" {
		return nil, "", errors.New("请先在「系统设置」中配置 Cloudflare API Token")
	}
	return cloudflare.NewClient(p.APIToken), p.AccountID, nil
}

type maskedProfile struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	APITokenMask  string    `json:"apiTokenMasked"`
	HasToken      bool      `json:"hasToken"`
	AccountID     string    `json:"accountId"`
	AccountName   string    `json:"accountName,omitempty"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

func toMaskedProfiles(profiles []store.Profile) []maskedProfile {
	out := make([]maskedProfile, 0, len(profiles))
	for _, p := range profiles {
		out = append(out, maskedProfile{
			ID:           p.ID,
			Name:         p.Name,
			APITokenMask: store.MaskSecret(p.APIToken),
			HasToken:     p.APIToken != "",
			AccountID:    p.AccountID,
			AccountName:  p.AccountName,
			UpdatedAt:    p.UpdatedAt,
		})
	}
	return out
}

// --- Overview & SSE ---

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.GetConfig()
	var active *maskedProfile
	if p, ok := s.store.ActiveProfile(); ok {
		mp := toMaskedProfiles([]store.Profile{*p})[0]
		active = &mp
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"network":       s.manager.GetNetworkStatus(),
		"cloudflared":   runner.DetectCloudflared(cfg.CloudflaredPath, s.store.DataDir()),
		"runners":       s.manager.ListRunners(),
		"health":        cfg.Health,
		"activeProfile": active,
		"events":        s.manager.GetEvents(),
	})
}

func (s *Server) handleHealthCheckNow(w http.ResponseWriter, r *http.Request) {
	s.manager.RunHealthCheckTick()
	writeJSON(w, http.StatusOK, map[string]any{
		"network": s.manager.GetNetworkStatus(),
		"runners": s.manager.ListRunners(),
	})
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, errors.New("streaming unsupported"))
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch := s.manager.Subscribe()
	defer s.manager.Unsubscribe(ch)

	send := func(event string, data any) {
		b, err := json.Marshal(data)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, string(b))
		flusher.Flush()
	}

	// Push initial state immediately
	send("network_status", s.manager.GetNetworkStatus())

	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case msg := <-ch:
			send(msg.Event, msg.Data)
		}
	}
}

// --- Settings ---

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.GetConfig()
	writeJSON(w, http.StatusOK, map[string]any{
		"activeProfileId": cfg.ActiveProfileID,
		"profiles":        toMaskedProfiles(cfg.Profiles),
		"cloudflaredPath": cfg.CloudflaredPath,
		"cloudflaredInfo": runner.DetectCloudflared(cfg.CloudflaredPath, s.store.DataDir()),
		"health":          cfg.Health,
	})
}

func (s *Server) handleUpsertProfile(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		APIToken    string `json:"apiToken"`
		AccountID   string `json:"accountId"`
		AccountName string `json:"accountName"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(body.Name) == "" {
		body.Name = "默认账号"
	}
	token := strings.TrimSpace(body.APIToken)
	accountID := strings.TrimSpace(body.AccountID)
	accountName := strings.TrimSpace(body.AccountName)

	if body.ID == "" && token == "" {
		writeError(w, http.StatusBadRequest, errors.New("API Token 不能为空"))
		return
	}

	// Resolve effective token for auto-discovering Account ID when left blank
	effectiveToken := token
	if effectiveToken == "" && body.ID != "" {
		for _, p := range s.store.GetConfig().Profiles {
			if p.ID == body.ID {
				effectiveToken = p.APIToken
				break
			}
		}
	}
	if accountID == "" && effectiveToken != "" {
		cf := cloudflare.NewClient(effectiveToken)
		if accs, _, _ := cf.DiscoverAccounts(r.Context()); len(accs) > 0 {
			accountID = accs[0].ID
			if accountName == "" {
				accountName = accs[0].Name
			}
		}
	}

	saved, err := s.store.UpsertProfile(store.Profile{
		ID:          body.ID,
		Name:        strings.TrimSpace(body.Name),
		APIToken:    token,
		AccountID:   accountID,
		AccountName: accountName,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, toMaskedProfiles([]store.Profile{saved})[0])
}

func (s *Server) handleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteProfile(id); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleActivateProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.SetActiveProfile(id); err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleVerifyToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		APIToken  string `json:"apiToken"`
		ProfileID string `json:"profileId"`
	}
	_ = decodeJSON(r, &body)

	token := strings.TrimSpace(body.APIToken)
	if token == "" {
		cfg := s.store.GetConfig()
		for _, p := range cfg.Profiles {
			if (body.ProfileID != "" && p.ID == body.ProfileID) || (body.ProfileID == "" && p.ID == cfg.ActiveProfileID) {
				token = p.APIToken
				break
			}
		}
	}
	if token == "" {
		writeError(w, http.StatusBadRequest, errors.New("请输入 API Token"))
		return
	}

	cf := cloudflare.NewClient(token)
	verifyRes, verifyErr := cf.VerifyToken(r.Context())
	accounts, source, warnMsg := cf.DiscoverAccounts(r.Context())

	// Support Account-owned API Tokens where /user/tokens/verify fails but /accounts or /zones succeeds
	if verifyErr != nil {
		if len(accounts) > 0 {
			verifyRes = &cloudflare.TokenVerifyResult{
				Status: "active (account-token)",
			}
		} else {
			writeError(w, http.StatusBadRequest, verifyErr)
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"token":    verifyRes,
		"accounts": accounts,
		"source":   source,
		"warning":  warnMsg,
	})
}

func (s *Server) handleUpdateCloudflared(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.UpdateCloudflaredPath(strings.TrimSpace(body.Path)); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"cloudflaredPath": strings.TrimSpace(body.Path),
		"cloudflaredInfo": runner.DetectCloudflared(strings.TrimSpace(body.Path), s.store.DataDir()),
	})
}

func (s *Server) handleDownloadCloudflared(w http.ResponseWriter, r *http.Request) {
	var body struct {
		MirrorOrURL string `json:"mirrorOrUrl"`
	}
	_ = decodeJSON(r, &body)

	savedPath, err := runner.DownloadCloudflared(r.Context(), s.store.DataDir(), body.MirrorOrURL)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	if err := s.store.UpdateCloudflaredPath(savedPath); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	info := runner.DetectCloudflared(savedPath, s.store.DataDir())
	writeJSON(w, http.StatusOK, map[string]any{
		"cloudflaredPath": savedPath,
		"cloudflaredInfo": info,
	})
}

func (s *Server) handleUpdateHealth(w http.ResponseWriter, r *http.Request) {
	var body store.HealthConfig
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	saved, err := s.store.UpdateHealthConfig(body)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

// --- Cloudflare Tunnels ---

func (s *Server) handleListTunnels(w http.ResponseWriter, r *http.Request) {
	cf, accountID, err := s.activeCFClient()
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	tunnels, err := cf.ListTunnels(r.Context(), accountID)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tunnels": tunnels})
}

func (s *Server) handleCreateTunnel(w http.ResponseWriter, r *http.Request) {
	cf, accountID, err := s.activeCFClient()
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	tunnel, err := cf.CreateTunnel(r.Context(), accountID, body.Name)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusCreated, tunnel)
}

func (s *Server) handleDeleteTunnel(w http.ResponseWriter, r *http.Request) {
	cf, accountID, err := s.activeCFClient()
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	id := r.PathValue("id")
	clean := r.URL.Query().Get("clean") != "false"
	cleanupDns := r.URL.Query().Get("cleanupDns") == "true"
	cleanupLocal := r.URL.Query().Get("cleanupLocal") == "true"

	// Stop & remove matching local runners first so cloudflared doesn't immediately reconnect
	removedLocal := 0
	if cleanupLocal {
		for _, item := range s.manager.ListRunners() {
			if item.TunnelID == id {
				if err := s.manager.DeleteRunner(item.ID); err == nil {
					removedLocal++
				}
			}
		}
	}

	if err := cf.DeleteTunnel(r.Context(), accountID, id, clean); err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}

	dnsResults := make([]cloudflare.SyncResult, 0)
	if cleanupDns {
		dnsResults = cf.DeleteTunnelDNSRecords(r.Context(), id)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                  true,
		"dnsCleanupResults":   dnsResults,
		"removedLocalRunners": removedLocal,
	})
}

func (s *Server) handleGetTunnelToken(w http.ResponseWriter, r *http.Request) {
	cf, accountID, err := s.activeCFClient()
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	id := r.PathValue("id")
	token, err := cf.GetTunnelToken(r.Context(), accountID, id)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"token": token,
		"commands": map[string]string{
			"windows": fmt.Sprintf("cloudflared.exe tunnel run --token %s", token),
			"linux":   fmt.Sprintf("cloudflared tunnel run --token %s", token),
			"docker":  fmt.Sprintf("docker run -d --restart unless-stopped cloudflare/cloudflared:latest tunnel --no-autoupdate run --token %s", token),
		},
	})
}

func (s *Server) handleGetTunnelConfig(w http.ResponseWriter, r *http.Request) {
	cf, accountID, err := s.activeCFClient()
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	id := r.PathValue("id")
	cfg, err := cf.GetTunnelConfig(r.Context(), accountID, id)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleUpdateTunnelConfig(w http.ResponseWriter, r *http.Request) {
	cf, accountID, err := s.activeCFClient()
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	id := r.PathValue("id")
	var body struct {
		Ingress []cloudflare.IngressRule `json:"ingress"`
		SyncDNS bool                     `json:"syncDns"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// Snapshot previous hostnames so removed ones can have their tunnel CNAME cleaned up
	oldHosts := make(map[string]struct{})
	if body.SyncDNS {
		if oldCfg, err := cf.GetTunnelConfig(r.Context(), accountID, id); err == nil && oldCfg != nil {
			for _, r := range oldCfg.Config.Ingress {
				if h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(r.Hostname), ".")); h != "" {
					oldHosts[h] = struct{}{}
				}
			}
		}
	}

	res, err := cf.UpdateTunnelConfig(r.Context(), accountID, id, body.Ingress)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}

	syncResults := make([]cloudflare.SyncResult, 0)
	if body.SyncDNS {
		seen := make(map[string]struct{})
		for _, rule := range body.Ingress {
			h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(rule.Hostname), "."))
			if h == "" {
				continue
			}
			if _, ok := seen[h]; ok {
				continue
			}
			seen[h] = struct{}{}
			syncResults = append(syncResults, cf.SyncTunnelHostnameDNS(r.Context(), h, id))
		}
		for oldH := range oldHosts {
			if _, stillPresent := seen[oldH]; !stillPresent {
				sr := cf.DeleteTunnelHostnameDNS(r.Context(), oldH, id)
				if sr.Action != "skipped" {
					syncResults = append(syncResults, sr)
				}
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"config":      res,
		"syncResults": syncResults,
	})
}

func (s *Server) handleAdoptTunnel(w http.ResponseWriter, r *http.Request) {
	cf, accountID, err := s.activeCFClient()
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	tunnelID := r.PathValue("id")
	var body struct {
		Name      string `json:"name"`
		Protocol  string `json:"protocol"`
		AutoStart bool   `json:"autoStart"`
		StartNow  bool   `json:"startNow"`
	}
	_ = decodeJSON(r, &body)

	token, err := cf.GetTunnelToken(r.Context(), accountID, tunnelID)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}

	if body.Name == "" {
		body.Name = "Tunnel-" + tunnelID[:min(8, len(tunnelID))]
	}
	if body.Protocol == "" {
		body.Protocol = "auto"
	}

	// Reuse existing runner for same TunnelID if present
	existingID := ""
	for _, rItem := range s.manager.ListRunners() {
		if rItem.TunnelID == tunnelID {
			existingID = rItem.ID
			break
		}
	}

	snap, err := s.manager.UpsertRunner(store.LocalRunnerConfig{
		ID:        existingID,
		Name:      body.Name,
		TunnelID:  tunnelID,
		Token:     token,
		Protocol:  body.Protocol,
		AutoStart: body.AutoStart,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	var startErr string
	if body.StartNow {
		if err := s.manager.StartRunner(snap.ID); err != nil {
			startErr = err.Error()
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"runner":     snap,
		"startError": startErr,
	})
}

// --- Cloudflare Zones & DNS ---

func (s *Server) handleListZones(w http.ResponseWriter, r *http.Request) {
	cf, _, err := s.activeCFClient()
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	zones, err := cf.ListZones(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"zones": zones})
}

func (s *Server) handleListDNS(w http.ResponseWriter, r *http.Request) {
	cf, _, err := s.activeCFClient()
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	zoneID := r.PathValue("zoneId")
	search := r.URL.Query().Get("search")
	recordType := r.URL.Query().Get("type")
	records, err := cf.ListDNSRecords(r.Context(), zoneID, search, recordType)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"records": records})
}

func (s *Server) handleCreateDNS(w http.ResponseWriter, r *http.Request) {
	cf, _, err := s.activeCFClient()
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	zoneID := r.PathValue("zoneId")
	var input cloudflare.DNSRecordInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	rec, err := cf.CreateDNSRecord(r.Context(), zoneID, input)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusCreated, rec)
}

func (s *Server) handleUpdateDNS(w http.ResponseWriter, r *http.Request) {
	cf, _, err := s.activeCFClient()
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	zoneID := r.PathValue("zoneId")
	recordID := r.PathValue("recordId")
	var input cloudflare.DNSRecordInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	rec, err := cf.UpdateDNSRecord(r.Context(), zoneID, recordID, input)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleDeleteDNS(w http.ResponseWriter, r *http.Request) {
	cf, _, err := s.activeCFClient()
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	zoneID := r.PathValue("zoneId")
	recordID := r.PathValue("recordId")
	if err := cf.DeleteDNSRecord(r.Context(), zoneID, recordID); err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- Local Runners ---

func (s *Server) handleListRunners(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"runners": s.manager.ListRunners(),
		"network": s.manager.GetNetworkStatus(),
		"events":  s.manager.GetEvents(),
	})
}

func (s *Server) handleUpsertRunner(w http.ResponseWriter, r *http.Request) {
	var body store.LocalRunnerConfig
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	snap, err := s.manager.UpsertRunner(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleDeleteRunner(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.manager.DeleteRunner(id); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleStartRunner(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.manager.StartRunner(id); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleStopRunner(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.manager.StopRunner(id); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRestartRunner(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.manager.RestartRunner(id); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleGetRunnerLogs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	writeJSON(w, http.StatusOK, map[string]any{
		"logs": s.manager.GetLogs(id),
	})
}

func (s *Server) handleClearRunnerLogs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.manager.ClearLogs(id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
