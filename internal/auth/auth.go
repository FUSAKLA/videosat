// Package auth handles the PIN, session cookie, API token and login attempt limiting.
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	CookieName     = "katalog_session"
	CSRFHeader     = "X-Katalog"
	SessionTTL     = 30 * 24 * time.Hour
	maxFailures    = 5
	failuresWindow = 15 * time.Minute
)

var (
	ErrBadPIN      = errors.New("wrong PIN")
	ErrRateLimited = errors.New("too many attempts")
)

// Method says how a request was authenticated.
type Method int

const (
	None Method = iota
	Token
	Session
)

type Auth struct {
	pin, token string
	now        func() time.Time

	csrfKey []byte

	mu       sync.Mutex
	sessions map[string]time.Time
	failures map[string][]time.Time
}

func New(pin, token string) *Auth {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		panic(err) // we cannot run safely without random data
	}
	return &Auth{pin: pin, token: token, csrfKey: key, now: time.Now, sessions: map[string]time.Time{}, failures: map[string][]time.Time{}}
}

// CSRFToken is an HMAC of the session ID; it is placed into the hidden fields of the admin forms.
func (a *Auth) CSRFToken(sessionID string) string {
	m := hmac.New(sha256.New, a.csrfKey)
	m.Write([]byte(sessionID))
	return hex.EncodeToString(m.Sum(nil))
}

func (a *Auth) ValidCSRF(sessionID, token string) bool {
	return sessionID != "" && equal(token, a.CSRFToken(sessionID))
}

func equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// ClientIP returns the client IP address for the rate limit.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (a *Auth) recentFailures(ip string) []time.Time {
	cutoff := a.now().Add(-failuresWindow)
	var kept []time.Time
	for _, t := range a.failures[ip] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(a.failures, ip)
	} else {
		a.failures[ip] = kept
	}
	return kept
}

// Login verifies the PIN and returns the ID of the new session.
func (a *Auth) Login(ip, pin string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.recentFailures(ip)) >= maxFailures {
		return "", ErrRateLimited
	}
	if !equal(pin, a.pin) {
		a.failures[ip] = append(a.failures[ip], a.now())
		return "", ErrBadPIN
	}
	delete(a.failures, ip)
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := hex.EncodeToString(b)
	a.sessions[id] = a.now().Add(SessionTTL)
	return id, nil
}

func (a *Auth) Logout(id string) {
	a.mu.Lock()
	delete(a.sessions, id)
	a.mu.Unlock()
}

// Check determines whether the request is authenticated by a token or a session.
func (a *Auth) Check(r *http.Request) Method {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") && equal(strings.TrimPrefix(h, "Bearer "), a.token) {
		return Token
	}
	c, err := r.Cookie(CookieName)
	if err != nil {
		return None
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	exp, ok := a.sessions[c.Value]
	if !ok {
		return None
	}
	if a.now().After(exp) {
		delete(a.sessions, c.Value)
		return None
	}
	return Session
}

// SessionID returns the session ID from the cookie (empty if missing).
func SessionID(r *http.Request) string {
	if c, err := r.Cookie(CookieName); err == nil {
		return c.Value
	}
	return ""
}

func Cookie(id string) *http.Cookie {
	return &http.Cookie{Name: CookieName, Value: id, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: int(SessionTTL.Seconds())}
}

func ClearCookie() *http.Cookie {
	return &http.Cookie{Name: CookieName, Value: "", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1}
}
