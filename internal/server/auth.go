package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"cf-panel/internal/store"
)

const (
	sessionCookieName = "cf_panel_session"
	sessionDuration   = 7 * 24 * time.Hour
	hashIterations    = 100000
)

// HashPassword derives a salted iterated HMAC-SHA256 hash using only the Go standard library.
func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk := deriveKey([]byte(password), salt, hashIterations)
	return fmt.Sprintf("hmac-sha256-v1$%d$%s$%s", hashIterations, hex.EncodeToString(salt), hex.EncodeToString(dk)), nil
}

// VerifyPassword compares a plaintext password against a stored HashPassword digest in constant time.
func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "hmac-sha256-v1" {
		return false
	}
	iters, err := strconv.Atoi(parts[1])
	if err != nil || iters < 1000 {
		return false
	}
	salt, err := hex.DecodeString(parts[2])
	if err != nil {
		return false
	}
	expected, err := hex.DecodeString(parts[3])
	if err != nil {
		return false
	}
	actual := deriveKey([]byte(password), salt, iters)
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

// deriveKey implements PBKDF2-HMAC-SHA256 (1 block = 32 bytes) using stdlib crypto/hmac + sha256.
func deriveKey(password, salt []byte, iterations int) []byte {
	mac := hmac.New(sha256.New, password)
	mac.Write(salt)
	mac.Write([]byte{0, 0, 0, 1})
	u := mac.Sum(nil)
	out := make([]byte, len(u))
	copy(out, u)
	for i := 1; i < iterations; i++ {
		mac.Reset()
		mac.Write(u)
		u = mac.Sum(u[:0])
		for j := range out {
			out[j] ^= u[j]
		}
	}
	return out
}

func signSession(username, secret string, exp time.Time) string {
	payload := fmt.Sprintf("%s|%d", username, exp.Unix())
	encodedPayload := base64.RawURLEncoding.EncodeToString([]byte(payload))
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(encodedPayload))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return encodedPayload + "." + sig
}

func verifySession(token, secret string) (string, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return "", false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(parts[0]))
	expectedSig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(parts[1]), []byte(expectedSig)) != 1 {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", false
	}
	idx := strings.LastIndex(string(raw), "|")
	if idx <= 0 {
		return "", false
	}
	username := string(raw[:idx])
	expUnix, err := strconv.ParseInt(string(raw[idx+1:]), 10, 64)
	if err != nil || time.Now().Unix() > expUnix {
		return "", false
	}
	return username, true
}

// loginLimiter prevents brute-force login attempts per client IP.
type loginLimiter struct {
	mu       sync.Mutex
	attempts map[string][]time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{attempts: make(map[string][]time.Time)}
}

func (l *loginLimiter) check(ip string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := time.Now().Add(-5 * time.Minute)
	recent := l.attempts[ip][:0]
	for _, t := range l.attempts[ip] {
		if t.After(cutoff) {
			recent = append(recent, t)
		}
	}
	l.attempts[ip] = recent
	if len(recent) >= 10 {
		wait := int(time.Until(recent[0].Add(5*time.Minute)).Seconds()) + 1
		return fmt.Errorf("登录失败次数过多，请在 %d 秒后重试", wait)
	}
	return nil
}

func (l *loginLimiter) recordFail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.attempts[ip] = append(l.attempts[ip], time.Now())
}

func (l *loginLimiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, ip)
}

func clientIP(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		parts := strings.Split(xff, ",")
		if len(parts) > 0 && strings.TrimSpace(parts[0]) != "" {
			return strings.TrimSpace(parts[0])
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, username, secret string) {
	exp := time.Now().Add(sessionDuration)
	tok := signSession(username, secret, exp)
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    tok,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
		Expires:  exp,
		MaxAge:   int(sessionDuration.Seconds()),
	})
}

func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
	})
}

func (s *Server) isAuthenticated(r *http.Request) (string, bool) {
	auth := s.store.GetAuthConfig()
	if !auth.Enabled {
		return auth.Username, true
	}
	if auth.PasswordHash == "" {
		return "", false
	}
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		return "", false
	}
	u, ok := verifySession(c.Value, auth.SessionSecret)
	if !ok || u != auth.Username {
		return "", false
	}
	return u, true
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		// Non-API static routes and public auth/healthz endpoints pass through
		if !strings.HasPrefix(p, "/api/") ||
			p == "/api/healthz" ||
			p == "/api/auth/status" ||
			p == "/api/auth/setup" ||
			p == "/api/auth/login" ||
			p == "/api/auth/logout" {
			next.ServeHTTP(w, r)
			return
		}

		if _, ok := s.isAuthenticated(r); !ok {
			writeError(w, http.StatusUnauthorized, errors.New("未登录或登录已过期，请先登录"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// --- Auth Handlers ---

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	auth := s.store.GetAuthConfig()
	needsSetup := auth.Enabled && auth.PasswordHash == ""
	user, authed := s.isAuthenticated(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":       auth.Enabled,
		"needsSetup":    needsSetup,
		"authenticated": authed,
		"username":      user,
	})
}

func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	auth := s.store.GetAuthConfig()
	if auth.PasswordHash != "" {
		writeError(w, http.StatusForbidden, errors.New("管理员密码已初始化，请直接登录"))
		return
	}

	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	username := strings.TrimSpace(body.Username)
	if username == "" {
		username = "admin"
	}
	if len(body.Password) < 6 {
		writeError(w, http.StatusBadRequest, errors.New("密码长度不能少于 6 位"))
		return
	}

	hash, err := HashPassword(body.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	updated, err := s.store.UpdateAuthConfig(store.AuthConfig{
		Enabled:       true,
		Username:      username,
		PasswordHash:  hash,
		SessionSecret: store.NewSecret(32),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	s.setSessionCookie(w, r, updated.Username, updated.SessionSecret)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"username": updated.Username,
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if err := s.limiter.check(ip); err != nil {
		writeError(w, http.StatusTooManyRequests, err)
		return
	}

	auth := s.store.GetAuthConfig()
	if auth.PasswordHash == "" {
		writeError(w, http.StatusBadRequest, errors.New("尚未设置管理员密码，请先完成初始化"))
		return
	}

	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	if strings.TrimSpace(body.Username) != auth.Username || !VerifyPassword(body.Password, auth.PasswordHash) {
		s.limiter.recordFail(ip)
		writeError(w, http.StatusUnauthorized, errors.New("用户名或密码错误"))
		return
	}

	s.limiter.reset(ip)
	s.setSessionCookie(w, r, auth.Username, auth.SessionSecret)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"username": auth.Username,
	})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	clearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAuthUpdateCredentials(w http.ResponseWriter, r *http.Request) {
	auth := s.store.GetAuthConfig()
	var body struct {
		CurrentPassword string `json:"currentPassword"`
		NewUsername     string `json:"newUsername"`
		NewPassword     string `json:"newPassword"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	if auth.PasswordHash != "" && !VerifyPassword(body.CurrentPassword, auth.PasswordHash) {
		writeError(w, http.StatusBadRequest, errors.New("当前密码不正确"))
		return
	}

	nextUser := strings.TrimSpace(body.NewUsername)
	if nextUser == "" {
		nextUser = auth.Username
	}
	nextHash := auth.PasswordHash
	if body.NewPassword != "" {
		if len(body.NewPassword) < 6 {
			writeError(w, http.StatusBadRequest, errors.New("新密码长度不能少于 6 位"))
			return
		}
		var err error
		nextHash, err = HashPassword(body.NewPassword)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
	}
	if nextHash == "" {
		writeError(w, http.StatusBadRequest, errors.New("请设置至少 6 位密码"))
		return
	}

	// Rotate SessionSecret to invalidate all previously issued sessions
	updated, err := s.store.UpdateAuthConfig(store.AuthConfig{
		Enabled:       auth.Enabled,
		Username:      nextUser,
		PasswordHash:  nextHash,
		SessionSecret: store.NewSecret(32),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	s.setSessionCookie(w, r, updated.Username, updated.SessionSecret)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"username": updated.Username,
	})
}

func (s *Server) handleAuthToggle(w http.ResponseWriter, r *http.Request) {
	auth := s.store.GetAuthConfig()
	var body struct {
		Enabled         bool   `json:"enabled"`
		CurrentPassword string `json:"currentPassword"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if auth.PasswordHash != "" && !VerifyPassword(body.CurrentPassword, auth.PasswordHash) {
		writeError(w, http.StatusBadRequest, errors.New("请填写正确的当前密码以修改登录开关"))
		return
	}
	if body.Enabled && auth.PasswordHash == "" {
		writeError(w, http.StatusBadRequest, errors.New("请先设置密码后再开启登录验证"))
		return
	}
	updated, err := s.store.UpdateAuthConfig(store.AuthConfig{
		Enabled:       body.Enabled,
		Username:      auth.Username,
		PasswordHash:  auth.PasswordHash,
		SessionSecret: auth.SessionSecret,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if updated.Enabled {
		s.setSessionCookie(w, r, updated.Username, updated.SessionSecret)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"enabled": updated.Enabled,
	})
}
