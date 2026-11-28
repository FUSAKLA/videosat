package videodl

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// redirecting serves a recording page that redirects to a page with a source, both on the same https test server (an IP address).
func redirecting(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/rec/old", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL+"/rec/new", http.StatusFound)
	})
	mux.HandleFunc("/rec/new", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `var sources = [ { file: "%s/real.mp4", label: '720p' } ];`, srv.URL)
	})
	srv = httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestARedirectToAnIPAddressIsRefused(t *testing.T) {
	srv := redirecting(t)
	c := srv.Client()
	c.CheckRedirect = httpsOnly // what the downloader's client has
	r := &Resolver{Client: c, Hosts: []string{"127.0.0.1"}}

	_, err := r.Source(context.Background(), srv.URL+"/rec/old")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "redirect to an IP address", "the page cannot send the download to an address inside the network")

	allowTestSource(t) // the same chain is followed when IP addresses are allowed, so the refusal above is the check and not the test setup
	got, err := r.Source(context.Background(), srv.URL+"/rec/old")
	require.NoError(t, err)
	assert.Equal(t, srv.URL+"/real.mp4", got)
}

func TestARedirectChainIsStopped(t *testing.T) {
	allowTestSource(t)
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL+r.URL.Path, http.StatusFound) // to itself, for ever
	}))
	t.Cleanup(srv.Close)
	c := srv.Client()
	c.CheckRedirect = httpsOnly
	_, err := (&Resolver{Client: c, Hosts: []string{"127.0.0.1"}}).Source(context.Background(), srv.URL+"/rec/loop")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "too many redirects")
}

func TestAStalledPageGivesUp(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select { // the headers never come
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(release); srv.Close() })
	old := pageTimeout
	pageTimeout = 150 * time.Millisecond
	t.Cleanup(func() { pageTimeout = old })

	// the client has no timeout of its own, as the downloader's has none
	r := &Resolver{Client: &http.Client{Transport: srv.Client().Transport}, Hosts: []string{"127.0.0.1"}}
	start := time.Now()
	_, err := r.Source(context.Background(), srv.URL+"/rec/stalled")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "loading the page")
	assert.Less(t, time.Since(start), 3*time.Second, "it did not wait for ever")
}
