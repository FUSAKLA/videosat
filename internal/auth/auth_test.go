package auth

import (
	cryptotls "crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const token = "0123456789abcdef0123456789abcdef"

func TestLoginAndSession(t *testing.T) {
	a := New("1234", token)
	id, err := a.Login("1.1.1.1", "1234")
	require.NoError(t, err)

	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(Cookie(id))
	assert.Equal(t, Session, a.Check(r))

	a.Logout(id)
	assert.Equal(t, None, a.Check(r))
}

func TestBearerToken(t *testing.T) {
	a := New("1234", token)
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	assert.Equal(t, Token, a.Check(r))
	r.Header.Set("Authorization", "Bearer nope")
	assert.Equal(t, None, a.Check(r))
}

func TestRateLimitAfterFiveFailures(t *testing.T) {
	a := New("1234", token)
	for i := 0; i < 5; i++ {
		_, err := a.Login("2.2.2.2", "bad")
		assert.ErrorIs(t, err, ErrBadPIN)
	}
	_, err := a.Login("2.2.2.2", "1234")
	assert.ErrorIs(t, err, ErrRateLimited, "the correct PIN does not bypass the limit")
	_, err = a.Login("3.3.3.3", "1234")
	assert.NoError(t, err, "another IP is not limited")
}

func TestRateLimitExpires(t *testing.T) {
	a := New("1234", token)
	clock := time.Now()
	a.now = func() time.Time { return clock }
	for i := 0; i < 5; i++ {
		_, _ = a.Login("4.4.4.4", "bad")
	}
	clock = clock.Add(16 * time.Minute)
	_, err := a.Login("4.4.4.4", "1234")
	assert.NoError(t, err)
}

func TestSessionExpires(t *testing.T) {
	a := New("1234", token)
	clock := time.Now()
	a.now = func() time.Time { return clock }
	id, _ := a.Login("5.5.5.5", "1234")
	clock = clock.Add(SessionTTL + time.Minute)
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(&http.Cookie{Name: CookieName, Value: id})
	assert.Equal(t, None, a.Check(r))
}

func TestCSRFTokenBoundToSession(t *testing.T) {
	a := New("1234", token)
	t1 := a.CSRFToken("session-a")
	assert.True(t, a.ValidCSRF("session-a", t1))
	assert.False(t, a.ValidCSRF("session-b", t1))
	assert.False(t, a.ValidCSRF("", t1))
	assert.False(t, a.ValidCSRF("session-a", "x"))
}

func TestChangedPINAndTokenReplaceTheOnesFromTheEnvironment(t *testing.T) {
	a := New("123456", strings.Repeat("t", 32))
	h, err := HashPIN("newpin1")
	require.NoError(t, err)
	assert.NotContains(t, h, "newpin1")
	a.SetPINHash(h)
	_, err = a.Login("1.1.1.1", "123456")
	assert.ErrorIs(t, err, ErrBadPIN, "the PIN of the environment no longer works")
	_, err = a.Login("1.1.1.1", "newpin1")
	assert.NoError(t, err)

	_, err = HashPIN("abc")
	assert.ErrorIs(t, err, ErrWeakPIN)

	tok, err := NewToken()
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(tok), 32)
	a.SetTokenHash(HashToken(tok))
	req := func(tok string) Method {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		return a.Check(r)
	}
	assert.Equal(t, Token, req(tok))
	assert.Equal(t, None, req(strings.Repeat("t", 32)))

	a.SetPINHash("")
	a.SetTokenHash("")
	assert.Equal(t, Token, req(strings.Repeat("t", 32)), "an empty hash returns to the environment")
}

func TestLogoutOthersKeepsOnlyTheGivenSession(t *testing.T) {
	a := New("123456", strings.Repeat("t", 32))
	keep, _ := a.Login("1.1.1.1", "123456")
	other, _ := a.Login("1.1.1.2", "123456")
	a.LogoutOthers(keep)
	check := func(id string) Method {
		r := httptest.NewRequest("GET", "/", nil)
		r.AddCookie(Cookie(id))
		return a.Check(r)
	}
	assert.Equal(t, Session, check(keep))
	assert.Equal(t, None, check(other))
}

func TestEnvironmentPINMayBeAHash(t *testing.T) {
	h, err := HashPIN("secret1")
	require.NoError(t, err)
	assert.True(t, IsPINHash(h))
	a := New(h, strings.Repeat("t", 32))
	_, err = a.Login("1.1.1.1", "secret1")
	assert.NoError(t, err)
	_, err = a.Login("1.1.1.1", h)
	assert.ErrorIs(t, err, ErrBadPIN, "the hash itself is not a PIN")
	_, err = a.Login("1.1.1.1", "wrong")
	assert.ErrorIs(t, err, ErrBadPIN)

	a.SetPINHash("") // reset-auth returns to the environment, which still holds the hash
	_, err = a.Login("1.1.1.2", "secret1")
	assert.NoError(t, err)
}

// Cookies are shared by every port of a host: a stale cookie of another instance may come first and must not hide the live one.
func TestALiveSessionCookieCountsAfterAStaleOne(t *testing.T) {
	a := New("1234", token)
	id, err := a.Login("1.1.1.1", "1234")
	require.NoError(t, err)
	r := httptest.NewRequest("GET", "/admin/titles", nil)
	r.AddCookie(&http.Cookie{Name: CookieName, Value: "stale-from-another-instance"})
	r.AddCookie(&http.Cookie{Name: CookieName, Value: id})
	assert.Equal(t, Session, a.Check(r))
	assert.Equal(t, id, a.SessionOf(r))

	none := httptest.NewRequest("GET", "/admin/titles", nil)
	none.AddCookie(&http.Cookie{Name: CookieName, Value: "stale"})
	assert.Equal(t, None, a.Check(none))
	assert.Equal(t, "", a.SessionOf(none))
}

// With the API open, a logged-in administrator is still a session (the administration pages need one).
func TestASessionStaysASessionWhileTheAPIIsOpen(t *testing.T) {
	a := New("1234", token)
	a.SetAPIOpen(true)
	id, err := a.Login("1.1.1.1", "1234")
	require.NoError(t, err)
	r := httptest.NewRequest("GET", "/admin/titles", nil)
	r.AddCookie(&http.Cookie{Name: CookieName, Value: id})
	assert.Equal(t, Session, a.Check(r))
	assert.Equal(t, Token, a.Check(httptest.NewRequest("GET", "/api/v1/titles", nil)), "without a login the open API still answers")
}

func TestSecureMarksTheCookieOnlyOverHttps(t *testing.T) {
	plain := httptest.NewRequest("GET", "http://x/", nil)
	assert.False(t, Secure(&http.Cookie{Name: "a"}, plain).Secure, "plain http: the browser would not send a secure cookie back")
	tls := httptest.NewRequest("GET", "https://x/", nil)
	tls.TLS = &cryptotls.ConnectionState{}
	assert.True(t, Secure(&http.Cookie{Name: "a"}, tls).Secure)
}
