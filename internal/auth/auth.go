// Package auth handles the PIN, session cookie, API token and login attempt limiting.
package auth

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	CookieName     = "videosat_session"
	CSRFHeader     = "X-Videosat"
	SessionTTL     = 30 * 24 * time.Hour // the defaults, see Configure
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
	// pinHash and tokenHash replace the PIN and the token from the environment once they are changed in the administration
	pinHash, tokenHash string
	envPINHash         string // the hash given in VIDEOSAT_ADMIN_PIN
	open               bool   // the administration needs no login (set in the administration, never through the API)
	apiOpen            bool   // the API needs no token
	maxFailures        int
	window, ttl        time.Duration
	now                func() time.Time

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
	a := &Auth{maxFailures: maxFailures, window: failuresWindow, ttl: SessionTTL, pin: pin, token: token, csrfKey: key, now: time.Now, sessions: map[string]time.Time{}, failures: map[string][]time.Time{}}
	if IsPINHash(pin) { // VIDEOSAT_ADMIN_PIN may hold the hash from `videosat hash-pin` instead of the PIN itself
		a.pin, a.envPINHash = "", pin
	}
	return a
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
	cutoff := a.now().Add(-a.window)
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
	if len(a.recentFailures(ip)) >= a.maxFailures {
		return "", ErrRateLimited
	}
	if !a.pinOK(pin) {
		a.failures[ip] = append(a.failures[ip], a.now())
		return "", ErrBadPIN
	}
	delete(a.failures, ip)
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := hex.EncodeToString(b)
	a.sessions[id] = a.now().Add(a.ttl)
	return id, nil
}

func (a *Auth) Logout(id string) {
	a.mu.Lock()
	delete(a.sessions, id)
	a.mu.Unlock()
}

// Check determines whether the request is authenticated by a token or a session.
func (a *Auth) Check(r *http.Request) Method {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") && a.tokenOK(strings.TrimPrefix(h, "Bearer ")) {
		return Token
	}
	// a login counts before the open API: the administration needs a session, and a GET would otherwise be taken for an open API call
	if a.SessionOf(r) != "" {
		return Session
	}
	if a.APIOpen() && (r.Method == http.MethodGet || r.Method == http.MethodHead || r.Header.Get(CSRFHeader) == "1") {
		// without a token the writes need the custom header, which a web page of another site cannot send without a preflight
		return Token
	}
	return None
}

// SessionOf returns the ID of the live session the request carries ("" when there is none). Cookies are shared by every port of
// a host, so a request may carry several of ours (a stale one of another instance first); any live one counts.
func (a *Auth) SessionOf(r *http.Request) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range r.Cookies() {
		if c.Name != CookieName {
			continue
		}
		exp, ok := a.sessions[c.Value]
		if !ok {
			continue
		}
		if a.now().After(exp) {
			delete(a.sessions, c.Value)
			continue
		}
		return c.Value
	}
	return ""
}

// SessionID returns the session ID from the cookie (empty if missing).
func SessionID(r *http.Request) string {
	if c, err := r.Cookie(CookieName); err == nil {
		return c.Value
	}
	return ""
}

// Configure sets the limit of failed logins per address, the window they are counted in and the lifetime of a login.
func (a *Auth) Configure(maxFailures int, window, ttl time.Duration) {
	a.mu.Lock()
	a.maxFailures, a.window, a.ttl = maxFailures, window, ttl
	a.mu.Unlock()
}

// Cookie is the session cookie for the configured lifetime of a login.
func (a *Auth) Cookie(id string) *http.Cookie {
	a.mu.Lock()
	ttl := a.ttl
	a.mu.Unlock()
	return &http.Cookie{Name: CookieName, Value: id, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: int(ttl.Seconds())}
}

func Cookie(id string) *http.Cookie {
	return &http.Cookie{Name: CookieName, Value: id, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: int(SessionTTL.Seconds())}
}

func ClearCookie() *http.Cookie {
	return &http.Cookie{Name: CookieName, Value: "", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1}
}

const (
	pbkdf2Iter = 100_000
	// MinPINLen is the shortest PIN that can be set in the administration.
	MinPINLen = 6
	maxPINLen = 64
)

// ErrWeakPIN says why a new PIN is refused.
var ErrWeakPIN = errors.New("PIN musí mít 6 až 64 znaků")

// HashPIN returns the stored form of a PIN: pbkdf2$iterations$salt$hash.
func HashPIN(pin string) (string, error) {
	if n := len(pin); n < MinPINLen || n > maxPINLen {
		return "", ErrWeakPIN
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	h, err := pbkdf2.Key(sha256.New, pin, salt, pbkdf2Iter, 32)
	if err != nil {
		return "", err
	}
	return "pbkdf2$" + strconv.Itoa(pbkdf2Iter) + "$" + hex.EncodeToString(salt) + "$" + hex.EncodeToString(h), nil
}

// IsPINHash reports whether the text is a hash made by HashPIN and not a PIN.
func IsPINHash(s string) bool { return strings.HasPrefix(s, "pbkdf2$") }

func verifyPIN(stored, pin string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 || iter > 10_000_000 {
		return false
	}
	salt, err := hex.DecodeString(parts[2])
	if err != nil {
		return false
	}
	h, err := pbkdf2.Key(sha256.New, pin, salt, iter, 32)
	return err == nil && equal(hex.EncodeToString(h), parts[3])
}

// HashToken returns the stored form of an API token (the token is random and long, so a plain SHA-256 is enough
// and keeps the check of every API request fast).
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// NewToken returns a new random API token.
func NewToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// SetPINHash makes the stored hash (from HashPIN) the PIN; empty returns to the PIN from the environment.
func (a *Auth) SetPINHash(h string) {
	a.mu.Lock()
	a.pinHash = h
	a.mu.Unlock()
}

// SetTokenHash makes the stored hash (from HashToken) the API token; empty returns to the token from the environment.
func (a *Auth) SetTokenHash(h string) {
	a.mu.Lock()
	a.tokenHash = h
	a.mu.Unlock()
}

func (a *Auth) pinOK(pin string) bool {
	switch {
	case a.pin == "" && a.pinHash == "" && a.envPINHash == "":
		return false // no PIN is set yet (first start): nobody logs in, the setup page sets it
	case a.pinHash != "":
		return verifyPIN(a.pinHash, pin)
	case a.envPINHash != "":
		return verifyPIN(a.envPINHash, pin)
	}
	return equal(pin, a.pin)
}

func (a *Auth) tokenOK(token string) bool {
	a.mu.Lock()
	h := a.tokenHash
	a.mu.Unlock()
	if h != "" {
		return equal(HashToken(token), h)
	}
	return a.token != "" && equal(token, a.token) // without a token the API stays closed
}

// VerifyPIN checks the PIN without opening a session (for changing it); wrong attempts count to the same limit as logging in.
func (a *Auth) VerifyPIN(ip, pin string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.recentFailures(ip)) >= a.maxFailures {
		return ErrRateLimited
	}
	if !a.pinOK(pin) {
		a.failures[ip] = append(a.failures[ip], a.now())
		return ErrBadPIN
	}
	return nil
}

// LogoutOthers ends every session except the given one (after the PIN changes).
func (a *Auth) LogoutOthers(keep string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for id := range a.sessions {
		if id != keep {
			delete(a.sessions, id)
		}
	}
}

// ErrAlreadySetup is returned by Setup once a PIN exists.
var ErrAlreadySetup = errors.New("the PIN is already set")

// SetupNeeded reports that no PIN exists yet (neither in the environment nor saved): the first visit sets it.
func (a *Auth) SetupNeeded() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.pin == "" && a.pinHash == "" && a.envPINHash == ""
}

// Setup sets the first PIN (the hash from HashPIN); it works only while no PIN exists, so only the first caller wins.
func (a *Auth) Setup(hash string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pin != "" || a.pinHash != "" || a.envPINHash != "" {
		return ErrAlreadySetup
	}
	a.pinHash = hash
	return nil
}

// HasToken reports whether an API token exists (from the environment or saved).
func (a *Auth) HasToken() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.token != "" || a.tokenHash != ""
}

// SetOpen switches the login of the administration off (true) or on. The API token is not affected.
func (a *Auth) SetOpen(open bool) {
	a.mu.Lock()
	a.open = open
	a.mu.Unlock()
}

// Open reports that the administration needs no login.
func (a *Auth) Open() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.open
}

// StartSession opens a session without a PIN (used while the login is switched off, so that the forms keep their CSRF token).
func (a *Auth) StartSession() (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := hex.EncodeToString(b)
	a.sessions[id] = a.now().Add(a.ttl)
	return id, nil
}

// SetAPIOpen switches the token of the API off (true) or on.
func (a *Auth) SetAPIOpen(open bool) {
	a.mu.Lock()
	a.apiOpen = open
	a.mu.Unlock()
}

// APIOpen reports that the API needs no token.
func (a *Auth) APIOpen() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.apiOpen
}

// Secure marks the cookie "only over https" when the request came over https (a cookie that is secure is not sent over plain http).
func Secure(c *http.Cookie, r *http.Request) *http.Cookie {
	if r != nil && r.TLS != nil {
		c.Secure = true
	}
	return c
}
