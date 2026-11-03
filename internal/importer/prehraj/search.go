package prehraj

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"html"
	"io"
	"math/rand"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const baseURL = "https://prehraj.to"

// Result is one recording from the search results.
type Result struct {
	ID    int     `json:"id"`
	URL   string  `json:"url"`
	Title string  `json:"title"`
	Dur   int     `json:"duration_sec"`
	MB    float64 `json:"size_mb"`
	Thumb string  `json:"thumb,omitempty"` // the first snapshot of the recording
}

var (
	reBlock = regexp.MustCompile(`<div class="video__picture--container"`)
	reHref  = regexp.MustCompile(`href="(/[^"]+/[0-9a-f]{10,})"`)
	reTitle = regexp.MustCompile(`title="([^"]+)"`)
	reID    = regexp.MustCompile(`data-video-id="(\d+)"`)
	reDur   = regexp.MustCompile(`\b(\d{1,2}):(\d{2}):(\d{2})\b`)
	reSize  = regexp.MustCompile(`(\d+(?:[.,]\d+)?)\s*(MB|GB)`)
	reThumb = regexp.MustCompile(`src="(https://thumb\.prehrajto\.cz/[^"]+/1\.jpg)"`)
	reTags  = regexp.MustCompile(`<[^>]+>`)
)

// parseResults extracts the recordings from the HTML of a search (verified structure of the video__picture--container blocks).
func parseResults(page string) []Result {
	loc := reBlock.FindAllStringIndex(page, -1)
	var out []Result
	for i, l := range loc {
		end := len(page)
		if i+1 < len(loc) {
			end = loc[i+1][0]
		}
		b := page[l[0]:end]
		h, t := reHref.FindStringSubmatch(b), reTitle.FindStringSubmatch(b)
		if h == nil || t == nil {
			continue
		}
		r := Result{URL: baseURL + h[1], Title: strings.TrimSpace(html.UnescapeString(t[1]))}
		if m := reID.FindStringSubmatch(page[l[0]:min(end, l[0]+400)]); m != nil {
			r.ID, _ = strconv.Atoi(m[1])
		}
		text := reTags.ReplaceAllString(b, " ")
		if m := reDur.FindStringSubmatch(text); m != nil {
			hh, _ := strconv.Atoi(m[1])
			mm, _ := strconv.Atoi(m[2])
			ss, _ := strconv.Atoi(m[3])
			r.Dur = hh*3600 + mm*60 + ss
		}
		if m := reSize.FindStringSubmatch(text); m != nil {
			r.MB, _ = strconv.ParseFloat(strings.Replace(m[1], ",", ".", 1), 64)
			if m[2] == "GB" {
				r.MB *= 1024
			}
		}
		if m := reThumb.FindStringSubmatch(b); m != nil {
			r.Thumb = m[1]
		}
		out = append(out, r)
	}
	return out
}

// Client downloads pages politely: a pause between requests, a disk cache, robots.txt.
type Client struct {
	HTTP      *http.Client
	Delay     time.Duration // current pause between requests (grows after a 429, returns after successes)
	BaseDelay time.Duration // the pause we return to
	CacheDir  string
	Refresh   bool // do not read the cache (the answers are still stored), for a fresh search
	last      time.Time

	// The server allows about 5 requests in any 60 s window (measured; independent of the spacing, a 429 ends once old
	// requests leave the window). The client keeps that budget up front, so a 429 should not happen at all.
	Limit  int           // requests allowed per Window
	Window time.Duration // sliding window of the server (with a safety margin)
	sent   []time.Time   // when the requests inside the window were sent
	mu     sync.Mutex    // guards sent (Stats is read from the UI)

	now func() time.Time
	// Logf receives the progress messages (default: stderr).
	Logf   func(format string, args ...any)
	sleep  func(time.Duration) // replaced in tests
	jitter bool                // random spread of the wait (±20 %)
}

func NewClient(delay time.Duration, cacheDir string) *Client {
	jar, _ := cookiejar.New(nil)
	return &Client{HTTP: &http.Client{Timeout: 30 * time.Second, Jar: jar}, Delay: delay, BaseDelay: delay, CacheDir: cacheDir,
		Limit: defaultLimit, Window: defaultWindow, sleep: time.Sleep, now: time.Now, jitter: true,
		Logf: func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) }}
}

const (
	defaultLimit  = 5
	defaultWindow = 62 * time.Second
	backoffBase   = 45 * time.Second
	backoffCap    = 5 * time.Minute
	maxRetries    = 5
)

// backoffWait is the exponential wait after 429/503: 45 s, 90 s, 3 min, 5 min (at most 5 min). The first one covers the usual ban.
// The Retry-After header (seconds), if longer, takes precedence.
func backoffWait(retry int, retryAfter string, jitter bool) time.Duration {
	w := backoffBase << retry
	if secs, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && time.Duration(secs)*time.Second > w {
		w = time.Duration(secs) * time.Second
	}
	if w > backoffCap {
		w = backoffCap
	}
	if jitter {
		w = time.Duration(float64(w) * (0.8 + 0.4*rand.Float64()))
	}
	return w
}

// waitForSlot sleeps until fewer than Limit requests were sent in the last Window.
func (c *Client) waitForSlot() {
	for {
		c.mu.Lock()
		now := c.now()
		keep := c.sent[:0]
		for _, t := range c.sent {
			if now.Sub(t) < c.Window {
				keep = append(keep, t)
			}
		}
		c.sent = keep
		if len(c.sent) < c.Limit {
			c.sent = append(c.sent, now) // the slot is reserved here, the request follows at once
			c.mu.Unlock()
			return
		}
		wait := c.sent[len(c.sent)-c.Limit].Add(c.Window).Sub(now)
		c.mu.Unlock()
		c.Logf("prehraj.to: request budget (%d per %v) used up, waiting %v", c.Limit, c.Window, wait.Round(time.Second))
		c.sleep(wait)
	}
}

func (c *Client) cachePath(u string) string {
	sum := sha1.Sum([]byte(u))
	return filepath.Join(c.CacheDir, hex.EncodeToString(sum[:]))
}

// Get returns the response body (from the cache, otherwise from the network after a pause).
func (c *Client) Get(u string) ([]byte, error) { return c.get(u, 0) }

func (c *Client) get(u string, retry int) ([]byte, error) {
	if c.CacheDir != "" && !c.Refresh {
		if b, err := os.ReadFile(c.cachePath(u)); err == nil {
			return b, nil
		}
	}
	c.waitForSlot()
	if wait := c.Delay - c.now().Sub(c.last); wait > 0 {
		c.sleep(wait)
	}
	c.last = c.now()
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) katalog-agent")
	req.Header.Set("Accept-Language", "cs-CZ,cs;q=0.9,en;q=0.8")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 429 || resp.StatusCode == 503 {
		// a 429 while our own budget was used up means that it was guessed too high (the window is a guess too): shrink it.
		// Otherwise the ban comes from somebody else (another run on the same address), which says nothing about our budget.
		if b := c.Budget(); b.Used >= c.Limit {
			c.Limit = max(3, c.Limit-1)
		}
		if retry >= maxRetries {
			return nil, fmt.Errorf("HTTP %d even after %d attempts", resp.StatusCode, maxRetries)
		}
		wait := backoffWait(retry, resp.Header.Get("Retry-After"), c.jitter)
		c.Logf("prehraj.to: HTTP %d, attempt %d/%d in %v, limit now %d per %v", resp.StatusCode, retry+1, maxRetries, wait.Round(time.Second), c.Limit, c.Window)
		c.sleep(wait)
		return c.get(u, retry+1)
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if c.CacheDir != "" {
		if err := os.MkdirAll(c.CacheDir, 0o755); err == nil {
			_ = os.WriteFile(c.cachePath(u), b, 0o644)
		}
	}
	return b, nil
}

// CheckRobots fails when robots.txt forbids searching.
func (c *Client) CheckRobots() error {
	b, err := c.Get(baseURL + "/robots.txt")
	if err != nil {
		return fmt.Errorf("robots.txt: %w", err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		l := strings.ToLower(strings.TrimSpace(line))
		if strings.HasPrefix(l, "disallow:") && strings.Contains(l, "/hledej") {
			return fmt.Errorf("robots.txt zakazuje /hledej: %s", line)
		}
	}
	return nil
}

// Search returns the recordings for a query.
func (c *Client) Search(q string) ([]Result, error) {
	b, err := c.Get(baseURL + "/hledej/" + url.PathEscape(q))
	if err != nil {
		return nil, fmt.Errorf("search %q: %w", q, err)
	}
	return parseResults(string(b)), nil
}

// SearchPages returns the recordings of the first pages of a query (the site shows only a few results per page; it ends at the
// first empty page or when a page repeats the previous one).
func (c *Client) SearchPages(q string, pages int) ([]Result, error) {
	rs, err := c.Search(q)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, r := range rs {
		seen[r.URL] = true
	}
	for p := 2; p <= pages && len(rs) > 0; p++ {
		b, err := c.Get(baseURL + "/hledej/" + url.PathEscape(q) + "?videoListing-visualPaginator-page=" + strconv.Itoa(p))
		if err != nil {
			break // fewer candidates only
		}
		fresh := 0
		for _, r := range parseResults(string(b)) {
			if !seen[r.URL] {
				seen[r.URL] = true
				rs = append(rs, r)
				fresh++
			}
		}
		if fresh == 0 {
			break
		}
	}
	return rs, nil
}

// Budget describes the state of the request budget (for the progress UI).
type Budget struct {
	Used   int           `json:"used"`    // requests in the current window
	Limit  int           `json:"limit"`   // requests allowed per window
	Window time.Duration `json:"window"`  // length of the window
	NextIn time.Duration `json:"next_in"` // how long until the next request may be sent (0 = now)
}

// Budget returns the current state of the request budget.
func (c *Client) Budget() Budget {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	var in []time.Time
	for _, t := range c.sent {
		if now.Sub(t) < c.Window {
			in = append(in, t)
		}
	}
	b := Budget{Used: len(in), Limit: c.Limit, Window: c.Window}
	if len(in) >= c.Limit {
		b.NextIn = max(0, in[len(in)-c.Limit].Add(c.Window).Sub(now))
	}
	return b
}

// Probe asks for a page and returns the HTTP status (redirects are followed), within the request budget and without the cache.
// 429 and 503 are retried after a wait; a network failure is an error.
func (c *Client) Probe(u string) (int, error) {
	for retry := 0; ; retry++ {
		c.waitForSlot()
		if wait := c.Delay - c.now().Sub(c.last); wait > 0 {
			c.sleep(wait)
		}
		c.last = c.now()
		req, err := http.NewRequest("GET", u, nil)
		if err != nil {
			return 0, err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) katalog-agent")
		req.Header.Set("Accept-Language", "cs-CZ,cs;q=0.9,en;q=0.8")
		resp, err := c.HTTP.Do(req)
		if err != nil {
			return 0, err
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if (resp.StatusCode == 429 || resp.StatusCode == 503) && retry < maxRetries {
			wait := backoffWait(retry, resp.Header.Get("Retry-After"), c.jitter)
			c.Logf("prehraj.to: HTTP %d, attempt %d/%d in %v", resp.StatusCode, retry+1, maxRetries, wait.Round(time.Second))
			c.sleep(wait)
			continue
		}
		return resp.StatusCode, nil
	}
}
