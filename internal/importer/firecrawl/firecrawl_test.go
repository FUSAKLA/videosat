package firecrawl

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchSendsTheQueryWithTheKeyAndReadsTheWebResults(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v2/search", r.URL.Path)
		assert.Equal(t, "Bearer fc-key", r.Header.Get("Authorization"))
		w.Write([]byte(`{"success":true,"data":{"web":[{"url":"https://prehrajto.cz/a/1","title":"A","description":"d"},{"url":"https://prehrajto.cz/hledej/x","title":"search"},{"url":"https://example.org/z","title":"Z"}]}}`))
	}))
	defer srv.Close()
	c := &Client{Key: "fc-key", Base: srv.URL, HTTP: srv.Client()}
	res, err := c.Search(context.Background(), "dasenka prehraj to", 5)
	require.NoError(t, err)
	require.Len(t, res, 3)
	kept := OnHost(res, "prehraj.to", "prehrajto.cz")
	require.Len(t, kept, 1, "another site and the search page of the site are dropped")
	assert.Equal(t, "https://prehrajto.cz/a/1", kept[0].URL)
}

func TestARefusedKeyIsSaid(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }))
	defer srv.Close()
	_, err := (&Client{Key: "bad", Base: srv.URL, HTTP: srv.Client()}).Search(context.Background(), "x", 1)
	assert.ErrorContains(t, err, "refused the key")
}

func TestSearchLimitsTheDomainsAndSaysWhenTheCreditsAreGone(t *testing.T) {
	var body map[string]any
	paid := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		if !paid {
			w.WriteHeader(http.StatusPaymentRequired)
			return
		}
		w.Write([]byte(`{"success":true,"data":{"web":[]}}`))
	}))
	defer srv.Close()
	c := &Client{Key: "k", Base: srv.URL, HTTP: srv.Client()}
	_, err := c.Search(context.Background(), "krtek", 8, "prehraj.to", "prehrajto.cz")
	require.NoError(t, err)
	assert.Equal(t, []any{"prehraj.to", "prehrajto.cz"}, body["includeDomains"])
	paid = false
	_, err = c.Search(context.Background(), "krtek", 8)
	assert.ErrorIs(t, err, ErrNoCredits)
}
