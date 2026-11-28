// Package firecrawl searches the web through the Firecrawl API. The importer uses it as a last help when prehraj.to itself finds
// nothing for a title: the results are only addresses for the owner to look at, nothing is imported from them by itself.
package firecrawl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const defaultBase = "https://api.firecrawl.dev"

// Client calls the search of Firecrawl; the key is the owner's.
type Client struct {
	Key  string
	Base string // default https://api.firecrawl.dev
	HTTP *http.Client
}

// New makes a client with the usual timeout.
func New(key string) *Client { return &Client{Key: key, HTTP: &http.Client{Timeout: 30 * time.Second}} }

// Result is one found page.
type Result struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

// ErrNoCredits means the account has no credits left (HTTP 402).
var ErrNoCredits = errors.New("Firecrawl: no credits left")

// RateLimitError is a refusal for asking too often (HTTP 429); RetryAfter is what the service said to wait (0: it did not say).
type RateLimitError struct{ RetryAfter time.Duration }

func (e *RateLimitError) Error() string { return "Firecrawl: too many requests (HTTP 429)" }

// Search returns the pages the web search finds for the query (at most limit); domains, when given, keeps only pages on them (the
// search does it, so no credit is spent on other sites). It costs credits of the owner's account (2 per 10 results).
func (c *Client) Search(ctx context.Context, query string, limit int, domains ...string) ([]Result, error) {
	base := c.Base
	if base == "" {
		base = defaultBase
	}
	req := map[string]any{"query": query, "limit": limit}
	if len(domains) > 0 {
		req["includeDomains"] = domains
	}
	body, _ := json.Marshal(req)
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v2/search", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Authorization", "Bearer "+c.Key)
	hreq.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(hreq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusPaymentRequired {
		return nil, ErrNoCredits
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		e := &RateLimitError{}
		if secs, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); err == nil && secs > 0 {
			e.RetryAfter = time.Duration(secs) * time.Second
		}
		return nil, e
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("Firecrawl refused the key (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Firecrawl: HTTP %d", resp.StatusCode)
	}
	var out struct {
		Success bool `json:"success"`
		Data    struct {
			Web []Result `json:"web"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("Firecrawl: %w", err)
	}
	return out.Data.Web, nil
}

// OnHost keeps the results whose address is on one of the hosts (also their subdomains), without the search pages of the site
// ("/hledej/…"): those only list what the site already offers to a search.
func OnHost(results []Result, hosts ...string) []Result {
	var out []Result
	for _, r := range results {
		u, err := url.Parse(r.URL)
		if err != nil || u.Scheme != "https" && u.Scheme != "http" {
			continue
		}
		host := strings.ToLower(u.Hostname())
		ok := false
		for _, h := range hosts {
			if host == h || strings.HasSuffix(host, "."+h) {
				ok = true
			}
		}
		if ok && !strings.HasPrefix(u.Path, "/hledej") {
			out = append(out, r)
		}
	}
	return out
}
