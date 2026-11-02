package auth

import (
	"net/http"
	"net/http/httptest"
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
