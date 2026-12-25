package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"hitomi-docker/internal/config"
	"hitomi-docker/internal/db"
)

type SessionUser struct {
	ID        int64
	Username  string
	TokenHash string
	AuthType  string
}

type RateLimiter struct {
	mu          sync.Mutex
	maxFailures int
	window      time.Duration
	failures    map[string][]time.Time
}

func NewRateLimiter(maxFailures int, window time.Duration) *RateLimiter {
	return &RateLimiter{
		maxFailures: maxFailures,
		window:      window,
		failures:    make(map[string][]time.Time),
	}
}

func (rl *RateLimiter) pruneLocked(key string, now time.Time) []time.Time {
	cutoff := now.Add(-rl.window)
	list := rl.failures[key]
	i := 0
	for i < len(list) && list[i].Before(cutoff) {
		i++
	}
	if i > 0 {
		list = list[i:]
		if len(list) == 0 {
			delete(rl.failures, key)
			return nil
		}
		rl.failures[key] = list
	}
	return list
}

func (rl *RateLimiter) IsBlocked(key string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	list := rl.pruneLocked(key, time.Now())
	return len(list) >= rl.maxFailures
}

func (rl *RateLimiter) RecordFailure(key string) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	now := time.Now()
	list := rl.pruneLocked(key, now)
	rl.failures[key] = append(list, now)
}

func (rl *RateLimiter) Reset(key string) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	delete(rl.failures, key)
}

type Manager struct {
	cfg     *config.Config
	db      *db.Database
	Limiter *RateLimiter
}

func NewManager(cfg *config.Config, database *db.Database) *Manager {
	return &Manager{
		cfg:     cfg,
		db:      database,
		Limiter: NewRateLimiter(10, 5*time.Minute),
	}
}

func signToken(token, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(token))
	return token + "." + hex.EncodeToString(mac.Sum(nil))
}

func verifySignedCookie(val, secret string) (string, bool) {
	idx := strings.LastIndex(val, ".")
	if idx <= 0 || idx >= len(val)-1 {
		return "", false
	}
	token := val[:idx]
	sig := val[idx+1:]
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(token))
	expected := hex.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(sig), []byte(expected)) != 1 {
		return "", false
	}
	return token, true
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func IsHTTPSRequest(r *http.Request) bool {
	proto := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]))
	if proto != "" {
		return proto == "https"
	}
	return r.TLS != nil
}

func GetClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		first := strings.TrimSpace(strings.Split(xff, ",")[0])
		if first != "" {
			return first
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	if r.RemoteAddr != "" {
		return r.RemoteAddr
	}
	return "unknown"
}

func (m *Manager) AuthenticateUser(username, password string) *db.User {
	u := m.db.GetUserByUsername(username)
	if u == nil {
		return nil
	}
	if !db.VerifyPassword(password, u.PasswordHash) {
		return nil
	}
	return u
}

func (m *Manager) CreateSession(userID int64) (string, string, error) {
	rawToken := db.RandomURLSafe(32)
	th := hashToken(rawToken)
	exp := time.Now().Unix() + m.cfg.SessionTTLSeconds
	if err := m.db.CreateSessionRecord(th, userID, exp); err != nil {
		return "", "", err
	}
	signed := signToken(rawToken, m.db.GetAuthSecret())
	return rawToken, signed, nil
}

func (m *Manager) SetSessionCookie(w http.ResponseWriter, r *http.Request, signed string) {
	http.SetCookie(w, &http.Cookie{
		Name:     m.cfg.SessionCookieName,
		Value:    signed,
		Path:     "/",
		MaxAge:   int(m.cfg.SessionTTLSeconds),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   IsHTTPSRequest(r),
	})
}

func (m *Manager) ClearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     m.cfg.SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   IsHTTPSRequest(r),
	})
}

func (m *Manager) GetSessionUser(r *http.Request) *SessionUser {
	c, err := r.Cookie(m.cfg.SessionCookieName)
	if err != nil || c.Value == "" {
		return nil
	}
	rawToken, ok := verifySignedCookie(c.Value, m.db.GetAuthSecret())
	if !ok {
		return nil
	}
	th := hashToken(rawToken)
	u := m.db.GetSessionUser(th)
	if u == nil {
		return nil
	}
	return &SessionUser{
		ID:        u.ID,
		Username:  u.Username,
		TokenHash: th,
		AuthType:  "session",
	}
}

func (m *Manager) DestroySession(r *http.Request) {
	c, err := r.Cookie(m.cfg.SessionCookieName)
	if err != nil || c.Value == "" {
		return
	}
	rawToken, ok := verifySignedCookie(c.Value, m.db.GetAuthSecret())
	if !ok {
		return
	}
	m.db.DeleteSession(hashToken(rawToken))
}

func verifyLRRBearerToken(token, apiKey string) bool {
	if apiKey == "" || token == "" {
		return false
	}
	tok := strings.TrimSpace(token)
	if subtle.ConstantTimeCompare([]byte(tok), []byte(apiKey)) == 1 {
		return true
	}
	if decoded, err := base64.StdEncoding.DecodeString(tok); err == nil {
		if subtle.ConstantTimeCompare(decoded, []byte(apiKey)) == 1 {
			return true
		}
	}
	if decoded, err := base64.RawStdEncoding.DecodeString(tok); err == nil {
		if subtle.ConstantTimeCompare(decoded, []byte(apiKey)) == 1 {
			return true
		}
	}
	return false
}

func (m *Manager) verifyLRRBasicAuth(b64Creds, apiKey string) *SessionUser {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64Creds))
	if err != nil {
		return nil
	}
	s := string(raw)
	idx := strings.IndexByte(s, ':')
	if idx < 0 {
		return nil
	}
	username := s[:idx]
	password := s[idx+1:]
	if apiKey != "" && subtle.ConstantTimeCompare([]byte(password), []byte(apiKey)) == 1 {
		if username == "" {
			username = "opds"
		}
		return &SessionUser{Username: username, AuthType: "api_key"}
	}
	if u := m.AuthenticateUser(username, password); u != nil {
		return &SessionUser{ID: u.ID, Username: u.Username, AuthType: "basic"}
	}
	return nil
}

func (m *Manager) CheckOPDSAuth(r *http.Request) *SessionUser {
	apiKey := m.db.GetLRRAPIKey()
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if authHeader != "" {
		lower := strings.ToLower(authHeader)
		if strings.HasPrefix(lower, "bearer ") {
			if verifyLRRBearerToken(strings.TrimSpace(authHeader[7:]), apiKey) {
				return &SessionUser{Username: "opds_api", AuthType: "bearer"}
			}
		} else if strings.HasPrefix(lower, "basic ") {
			if u := m.verifyLRRBasicAuth(strings.TrimSpace(authHeader[6:]), apiKey); u != nil {
				return u
			}
		}
	}
	qKey := strings.TrimSpace(r.URL.Query().Get("key"))
	if qKey != "" && apiKey != "" && verifyLRRBearerToken(qKey, apiKey) {
		return &SessionUser{Username: "opds_api", AuthType: "query_key"}
	}
	return nil
}

func (m *Manager) CheckLRRAuth(r *http.Request) *SessionUser {
	if u := m.GetSessionUser(r); u != nil {
		return u
	}
	apiKey := m.db.GetLRRAPIKey()
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if authHeader != "" {
		lower := strings.ToLower(authHeader)
		if strings.HasPrefix(lower, "bearer ") {
			if verifyLRRBearerToken(strings.TrimSpace(authHeader[7:]), apiKey) {
				return &SessionUser{Username: "lrr_api", AuthType: "bearer"}
			}
		} else if strings.HasPrefix(lower, "basic ") {
			if u := m.verifyLRRBasicAuth(strings.TrimSpace(authHeader[6:]), apiKey); u != nil {
				return u
			}
		}
	}
	qKey := strings.TrimSpace(r.URL.Query().Get("key"))
	if qKey != "" && apiKey != "" && verifyLRRBearerToken(qKey, apiKey) {
		return &SessionUser{Username: "lrr_api", AuthType: "query_key"}
	}
	return nil
}
