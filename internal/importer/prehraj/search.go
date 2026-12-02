package prehraj

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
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
	"videosat/internal/model"
)

const baseURL = "https://prehraj.to"

// Result is one recording from the search results.
type Result struct {
	ID    int     `json:"id"`
	Res   int     `json:"res,omitempty"` // the height of the picture in pixels as the page of the recording says (0 = not read)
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
	// Web is an optional web search (the importer gives it Firecrawl): it returns pages on prehraj.to for a query, the ones the site's
	// own search does not list. Every page is checked (RecordingFromPage, the name, the length) before it is used; nil = none.
	Web       func(query string) []string
	HTTP      *http.Client
	Delay     time.Duration // the shortest pause between two searches
	BaseDelay time.Duration // the pause we return to
	// PageDelay is the shortest pause between two other pages (a recording, robots.txt): the site limits only its search, these are
	// paced just to be polite and do not count to the budget of the search (measured: 10 pages of recordings in 1.6 s while the search
	// answered 429).
	PageDelay time.Duration
	CacheDir  string
	Refresh   bool // do not read the cache (the answers are still stored), for a fresh search
	// SearchTTL and PageTTL are how long a stored search page and another page (a recording) are taken from the cache: new uploads
	// show up in the search within days, a recording page hardly changes. 0 = for ever.
	SearchTTL, PageTTL time.Duration
	// SuggestOn uses the suggestions of the search box to tell which episodes of a series the site has before a search is spent on one
	SuggestOn bool

	// The search allows about 5 requests in any 60 s window (measured; independent of the spacing, a 429 ends once old requests
	// leave the window). The client keeps that budget up front, so a 429 should not happen at all. Limit is the most the budget
	// grows to: after a 429 of our own the budget shrinks, and grows back after a while without one.
	Limit  int           // searches allowed per Window
	Window time.Duration // sliding window of the server (with a safety margin)

	// st is the pacing shared by every copy of the client (see WithRefresh); the client is safe for concurrent use.
	st *pacer
	// budgetFile keeps the times of the last searches over a restart: the site counts them, so a client that forgot them would be
	// refused (429) right after a start ("" = not kept)
	budgetFile string

	now func() time.Time
	// Logf receives the progress messages (default: stderr).
	Logf func(format string, args ...any)
	// Debugf, when set, receives every request (from the cache or the network, how long it waited, what it answered) and the
	// decisions of the searches, for finding out why a title was or was not found.
	Debugf func(format string, args ...any)
	sleep  func(time.Duration) // replaced in tests
	jitter bool                // random spread of the wait (±20 %)
}

// pacer is the state of the pacing: when the searches inside the window were sent, when the last search and the last page were,
// and the current budget.
type pacer struct {
	mu       sync.Mutex
	sent     []time.Time // the searches inside the window
	last     time.Time   // the last search (or the time reserved for the next one)
	lastPage time.Time   // the last other page
	limit    int         // the current budget (0: Limit)
	dropped  time.Time   // when the budget last shrank or grew
	ok       int         // searches without a 429 since then
}

// WithRefresh returns a copy of the client that reads the cache (refresh false) or not; it shares the pacing with the original.
func (c *Client) WithRefresh(refresh bool) *Client {
	cp := *c
	cp.Refresh = refresh
	return &cp
}

func (c *Client) state() *pacer {
	if c.st == nil { // a client made without NewClient (tests)
		c.st = &pacer{}
	}
	return c.st
}

// limit is the current budget of the search; the caller holds the lock.
func (c *Client) limit() int {
	if l := c.state().limit; l > 0 {
		return l
	}
	return c.Limit
}

// isSearch tells whether the address is a page of the search (the only part of the site with a request limit).
func isSearch(u string) bool { return strings.Contains(u, "/hledej/") }

// pace waits for the turn of a request: the budget of the search and the pause between searches, or only the pause between pages.
func (c *Client) pace(search bool) (waited time.Duration) {
	start := c.now()
	defer func() { waited = c.now().Sub(start) }()
	if search {
		c.waitForSlot()
	}
	st := c.state()
	st.mu.Lock()
	gap, last := c.PageDelay, &st.lastPage
	if search {
		gap, last = c.Delay, &st.last
	}
	now := c.now()
	at := now
	if next := last.Add(gap); next.After(at) {
		at = next
	}
	*last = at // the turn is reserved: two callers at once do not take the same one
	st.mu.Unlock()
	if wait := at.Sub(now); wait > 0 {
		c.sleep(wait)
	}
	return 0
}

// debugf writes a debug line (nothing without Debugf).
func (c *Client) debugf(format string, args ...any) {
	if c.Debugf != nil {
		c.Debugf("prehraj.to: "+format, args...)
	}
}

// shortURL is the address without the site, for the debug lines.
func shortURL(u string) string {
	if s, err := url.PathUnescape(strings.TrimPrefix(u, baseURL)); err == nil {
		return s
	}
	return u
}

// After this many searches without a 429, and at least growBack after the budget last changed, it grows by one (up to Limit).
const (
	growAfter = 20
	growBack  = 2 * time.Hour // measured: the budget of 5 was refused twice in ten minutes, so a shrunk budget stays a while
)

// searchAnswered adjusts the budget after an answer of the search: a 429 while our own budget was used up means it was guessed too
// high, so it shrinks (a 429 with budget left comes from somebody else on the same address and says nothing about it); a long run
// without one lets it grow back.
func (c *Client) searchAnswered(refused bool) {
	if c.adjustBudget(refused) {
		c.saveBudget()
	}
}

// adjustBudget does the work of searchAnswered and says whether the budget changed.
func (c *Client) adjustBudget(refused bool) (changed bool) {
	st := c.state()
	st.mu.Lock()
	defer st.mu.Unlock()
	now := c.now()
	cur := c.limit()
	if refused {
		st.ok = 0
		if c.usedLocked(now) >= cur && cur > 3 {
			st.limit, st.dropped = cur-1, now
			c.Logf("prehraj.to: the budget of the search is now %d per %v", st.limit, c.Window)
			return true
		}
		return false
	}
	st.ok++
	if cur < c.Limit && st.ok >= growAfter && now.Sub(st.dropped) >= growBack {
		st.limit, st.dropped, st.ok = cur+1, now, 0
		c.Logf("prehraj.to: no refusal for a while, the budget of the search is %d per %v again", st.limit, c.Window)
		return true
	}
	return false
}

// usedLocked is how many searches are inside the window; the caller holds the lock.
func (c *Client) usedLocked(now time.Time) int {
	n := 0
	for _, t := range c.state().sent {
		if now.Sub(t) < c.Window {
			n++
		}
	}
	return n
}

func NewClient(delay time.Duration, cacheDir string) *Client {
	jar, _ := cookiejar.New(nil)
	c := &Client{HTTP: &http.Client{Timeout: 30 * time.Second, Jar: jar}, Delay: delay, BaseDelay: delay, CacheDir: cacheDir,
		PageDelay: 500 * time.Millisecond, st: &pacer{}, SuggestOn: true,
		Limit: defaultLimit, Window: defaultWindow, sleep: time.Sleep, now: time.Now, jitter: true,
		SearchTTL: 3 * 24 * time.Hour, PageTTL: 30 * 24 * time.Hour,
		Logf: func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) }}
	if cacheDir != "" {
		c.budgetFile = filepath.Join(cacheDir, "search-budget.json")
		c.loadBudget(time.Now())
	}
	return c
}

// budgetState is what the budget file keeps: the searches of the window, and a budget that shrank after a 429 (with when, so it
// grows back as it would have without the restart).
type budgetState struct {
	Sent    []time.Time `json:"sent"`
	Limit   int         `json:"limit,omitempty"`
	Changed time.Time   `json:"changed,omitempty"`
}

// loadBudget reads the budget file (nothing when it cannot be read).
func (c *Client) loadBudget(now time.Time) {
	b, err := os.ReadFile(c.budgetFile)
	if err != nil {
		return
	}
	var st budgetState
	if json.Unmarshal(b, &st) != nil {
		if json.Unmarshal(b, &st.Sent) != nil { // the first form of the file: only the times
			return
		}
	}
	for _, t := range st.Sent {
		if d := now.Sub(t); d >= 0 && d < c.Window {
			c.st.sent = append(c.st.sent, t)
		}
	}
	if st.Limit > 0 && st.Limit < c.Limit {
		c.st.limit, c.st.dropped = st.Limit, st.Changed
	}
}

// saveBudget writes the budget file (best effort: a failure only costs a 429 after a restart). The caller holds no lock.
func (c *Client) saveBudget() {
	if c.budgetFile == "" {
		return
	}
	st := c.state()
	st.mu.Lock()
	state := budgetState{Sent: append([]time.Time(nil), st.sent...), Limit: st.limit, Changed: st.dropped}
	st.mu.Unlock()
	b, err := json.Marshal(state)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(c.budgetFile), 0o755); err != nil {
		return
	}
	tmp := c.budgetFile + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, c.budgetFile)
	}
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

// waitForSlot sleeps until fewer searches than the budget were sent in the last Window, and takes the slot.
func (c *Client) waitForSlot() {
	st := c.state()
	for {
		st.mu.Lock()
		now := c.now()
		keep := st.sent[:0]
		for _, t := range st.sent {
			if now.Sub(t) < c.Window {
				keep = append(keep, t)
			}
		}
		st.sent = keep
		lim := c.limit()
		if len(st.sent) < lim {
			st.sent = append(st.sent, now) // the slot is reserved here, the request follows at once
			st.mu.Unlock()
			c.saveBudget()
			return
		}
		wait := st.sent[len(st.sent)-lim].Add(c.Window).Sub(now)
		st.mu.Unlock()
		c.Logf("prehraj.to: request budget (%d per %v) used up, waiting %v", lim, c.Window, wait.Round(time.Second))
		c.sleep(wait)
	}
}

func (c *Client) cachePath(u string) string {
	sum := sha1.Sum([]byte(u))
	return filepath.Join(c.CacheDir, hex.EncodeToString(sum[:]))
}

// cached returns the stored answer for the address while it is fresh enough (see SearchTTL, PageTTL).
func (c *Client) cached(u string) ([]byte, bool) {
	path := c.cachePath(u)
	st, err := os.Stat(path)
	if err != nil {
		return nil, false
	}
	ttl := c.PageTTL
	if strings.Contains(u, "/hledej/") || strings.Contains(u, suggestPath) {
		ttl = c.SearchTTL
	}
	if ttl > 0 && c.now().Sub(st.ModTime()) > ttl {
		return nil, false
	}
	b, err := os.ReadFile(path)
	return b, err == nil
}

// Get returns the response body (from the cache, otherwise from the network after a pause).
func (c *Client) Get(u string) ([]byte, error) { return c.get(u, 0) }

func (c *Client) get(u string, retry int) ([]byte, error) {
	if c.CacheDir != "" && !c.Refresh {
		if b, ok := c.cached(u); ok {
			c.debugf("GET %s: from the cache", shortURL(u))
			return b, nil
		}
	}
	search := isSearch(u)
	waited := c.pace(search)
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) videosat-agent")
	req.Header.Set("Accept-Language", "cs-CZ,cs;q=0.9,en;q=0.8")
	sent := c.now()
	resp, err := c.HTTP.Do(req)
	kind := "page"
	if search {
		kind = "search"
	}
	if err != nil {
		c.debugf("GET %s (%s, waited %v): %v", shortURL(u), kind, waited.Round(100*time.Millisecond), err)
		return nil, err
	}
	defer resp.Body.Close()
	c.debugf("GET %s (%s, waited %v): HTTP %d in %v%s", shortURL(u), kind, waited.Round(100*time.Millisecond), resp.StatusCode,
		c.now().Sub(sent).Round(10*time.Millisecond), map[bool]string{true: fmt.Sprintf(", budget %d/%d", c.Budget().Used, c.Budget().Limit), false: ""}[search])
	if resp.StatusCode == 429 || resp.StatusCode == 503 {
		if search {
			c.searchAnswered(true)
		}
		if retry >= maxRetries {
			return nil, fmt.Errorf("HTTP %d even after %d attempts", resp.StatusCode, maxRetries)
		}
		wait := backoffWait(retry, resp.Header.Get("Retry-After"), c.jitter)
		c.Logf("prehraj.to: HTTP %d, attempt %d/%d in %v", resp.StatusCode, retry+1, maxRetries, wait.Round(time.Second))
		c.sleep(wait)
		return c.get(u, retry+1)
	}
	if search {
		c.searchAnswered(false)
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
// searchPath is the query as the last part of the address of the search. A slash would end the part even escaped (the site answers
// 404 for "Modrý měsíc / Nat zachraňuje Azraela", the name of a double episode), so it becomes a space, which the search ignores.
func searchPath(q string) string {
	return url.PathEscape(strings.Join(strings.Fields(strings.NewReplacer("/", " ", "\\", " ").Replace(q)), " "))
}

func (c *Client) Search(q string) ([]Result, error) {
	b, err := c.Get(baseURL + "/hledej/" + searchPath(q))
	if err != nil {
		return nil, fmt.Errorf("search %q: %w", q, err)
	}
	return parseResults(string(b)), nil
}

// SearchPages returns the recordings of the first pages of a query (the site shows only a few results per page; it ends at the
// first empty page or when a page repeats the previous one).
func (c *Client) SearchPages(q string, pages int) ([]Result, error) {
	return c.SearchPagesWhile(q, pages, nil)
}

// SearchPagesWhile is SearchPages that also stops after a page without a single result useful says yes to (the site sorts by
// relevance: after a page of other titles the next ones hold none either, and every page costs a request of the budget).
func (c *Client) SearchPagesWhile(q string, pages int, useful func(Result) bool) ([]Result, error) {
	rs, err := c.Search(q)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, r := range rs {
		seen[r.URL] = true
	}
	if useful != nil && pages > 1 { // the first page already without anything useful: the next ones will not have it
		any := false
		for _, r := range rs {
			any = any || useful(r)
		}
		if !any {
			return rs, nil
		}
	}
	for p := 2; p <= pages && len(rs) > 0; p++ {
		b, err := c.Get(baseURL + "/hledej/" + searchPath(q) + "?videoListing-visualPaginator-page=" + strconv.Itoa(p))
		if err != nil {
			break // fewer candidates only
		}
		fresh, good := 0, 0
		for _, r := range parseResults(string(b)) {
			if !seen[r.URL] {
				seen[r.URL] = true
				rs = append(rs, r)
				fresh++
				if useful != nil && useful(r) {
					good++
				}
			}
		}
		if fresh == 0 || useful != nil && good == 0 {
			break
		}
	}
	return rs, nil
}

// suggestPath is the API of the suggestions of the search box: names of recordings (lower case, without diacritics) for the start of a
// query, at most six. It has no request limit (measured: 12 in 2.5 s while the search answered 429), so it tells for free whether a
// search is worth its budget.
const suggestPath = "/api/v1/public/suggest/"

// Suggest returns the names the search box suggests for the query.
func (c *Client) Suggest(q string) ([]string, error) {
	b, err := c.Get(baseURL + suggestPath + searchPath(q))
	if err != nil {
		return nil, err
	}
	var out struct {
		Items []struct {
			Name string `json:"name"`
		} `json:"items"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("suggest %q: %w", q, err)
	}
	names := make([]string, 0, len(out.Items))
	for _, it := range out.Items {
		names = append(names, it.Name)
	}
	c.debugf("suggestions for %q: %q", q, names)
	return names, nil
}

// searchCached tells whether the answer of the site's search for the query is in the cache (a search costs nothing then).
func (c *Client) searchCached(q string) bool {
	if c.CacheDir == "" || c.Refresh {
		return false
	}
	_, ok := c.cached(baseURL + "/hledej/" + searchPath(q))
	return ok
}

// searchWait is how long the next search of the site would wait for the budget (0: it can go now).
func (c *Client) searchWait() time.Duration { return c.Budget().NextIn }

// Budget describes the state of the request budget (for the progress UI).
type Budget struct {
	Used   int           `json:"used"`    // requests in the current window
	Limit  int           `json:"limit"`   // requests allowed per window
	Window time.Duration `json:"window"`  // length of the window
	NextIn time.Duration `json:"next_in"` // how long until the next request may be sent (0 = now)
}

// Budget returns the current state of the request budget.
func (c *Client) Budget() Budget {
	st := c.state()
	st.mu.Lock()
	defer st.mu.Unlock()
	now := c.now()
	var in []time.Time
	for _, t := range st.sent {
		if now.Sub(t) < c.Window {
			in = append(in, t)
		}
	}
	lim := c.limit()
	b := Budget{Used: len(in), Limit: lim, Window: c.Window}
	if len(in) >= lim {
		b.NextIn = max(0, in[len(in)-lim].Add(c.Window).Sub(now))
	}
	return b
}

// Probe asks for a page and returns the HTTP status (redirects are followed), within the request budget and without the cache.
// 429 and 503 are retried after a wait; a network failure is an error.
func (c *Client) Probe(u string) (int, error) {
	for retry := 0; ; retry++ {
		c.pace(isSearch(u)) // a page of a recording: not counted to the budget of the search
		req, err := http.NewRequest("GET", u, nil)
		if err != nil {
			return 0, err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) videosat-agent")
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

var (
	reOGTitle  = regexp.MustCompile(`<meta property="og:title" content="([^"]+)"`)
	reMetaDur  = regexp.MustCompile(`itemprop="duration" content="(\d{1,2}):(\d{2}):(\d{2})"`)
	reRecoPath = regexp.MustCompile(`^/[^/]+/([0-9a-f]{10,})$`)
	reTitleEnd = regexp.MustCompile(`\s*-\s*online ke zhlédnutí a stažení.*$`)
)

// RecordingFromPage reads one recording from its own page (title, length, size, the snapshot): for a recording that the search of
// the site does not list. The page may be on prehraj.to or prehrajto.cz; the recording is kept under prehraj.to like the others.
func (c *Client) RecordingFromPage(page string) (Result, error) {
	u, err := url.Parse(strings.TrimSpace(page))
	if err != nil {
		return Result{}, err
	}
	host := strings.ToLower(u.Hostname())
	if !model.IsPrehrajHost(host) {
		return Result{}, fmt.Errorf("not a prehraj.to page")
	}
	m := reRecoPath.FindStringSubmatch(u.Path)
	if m == nil {
		return Result{}, fmt.Errorf("not the page of a recording (…/name/hash)")
	}
	hash := m[1]
	b, err := c.Get(baseURL + u.Path)
	if err != nil {
		return Result{}, err
	}
	pg := string(b)
	r := Result{URL: baseURL + u.Path}
	if t := reOGTitle.FindStringSubmatch(pg); t != nil {
		r.Title = reTitleEnd.ReplaceAllString(strings.TrimSpace(html.UnescapeString(t[1])), "")
	}
	d := reMetaDur.FindStringSubmatch(pg)
	if d == nil {
		return Result{}, fmt.Errorf("the page has no length (is the recording still there?)")
	}
	hh, _ := strconv.Atoi(d[1])
	mm, _ := strconv.Atoi(d[2])
	ss, _ := strconv.Atoi(d[3])
	r.Dur = hh*3600 + mm*60 + ss
	r.Res = pageHeight(pg)
	if s := reSize.FindStringSubmatch(reTags.ReplaceAllString(pg, " ")); s != nil {
		r.MB, _ = strconv.ParseFloat(strings.Replace(s[1], ",", ".", 1), 64)
		if s[2] == "GB" {
			r.MB *= 1024
		}
	}
	if len(hash) >= 6 {
		r.Thumb = "https://thumb.prehrajto.cz/" + strings.Join(strings.Split(hash[:6], ""), "/") + "/" + hash + "/1.jpg"
	}
	id, _ := strconv.ParseInt(hash[:7], 16, 64) // the recording has no number of its own on its page: the file names of the snapshots use one made of the hash
	r.ID = int(id)
	return r, nil
}

// reSourceLabel is the label of a source in the player of a recording ("720p"): the pictures it is offered in.
var reSourceLabel = regexp.MustCompile(`label:\s*'(\d+)p'`)

// pageHeight is the height of the best picture a recording page offers (0 = none found).
func pageHeight(page string) int {
	best := 0
	for _, m := range reSourceLabel.FindAllStringSubmatch(page, -1) {
		if h, _ := strconv.Atoi(m[1]); h > best && h <= 8640 {
			best = h
		}
	}
	return best
}

// Height reads the page of a recording and returns the height of its picture in pixels (0 = not known: a page that cannot be read or one
// that offers no sources). Pages have no request limit of their own, only the pause between pages; they are cached like the others.
func (c *Client) Height(page string) int {
	u, err := url.Parse(strings.TrimSpace(page))
	if err != nil || !model.IsPrehrajHost(strings.ToLower(u.Hostname())) {
		return 0
	}
	b, err := c.Get(baseURL + u.Path)
	if err != nil {
		return 0
	}
	return pageHeight(string(b))
}

// webCandidates are the recordings on the pages the web search finds for the query (at most limit), each read from its own page.
func (c *Client) webCandidates(query string, limit int) []Result {
	if c.Web == nil {
		return nil
	}
	var out []Result
	seen := map[string]bool{} // the web search gives a page more times, with other parameters
	for _, u := range c.Web(query) {
		if len(out) >= limit {
			break
		}
		if pu, err := url.Parse(u); err == nil {
			if seen[pu.Path] {
				continue
			}
			seen[pu.Path] = true
		}
		if r, err := c.RecordingFromPage(u); err == nil {
			out = append(out, r)
		}
	}
	return out
}
