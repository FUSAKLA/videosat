package dafilms

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const userAgent = "dafilms-videosat-import/1.0 (osobni pouziti; metadata)"

// Fetcher downloads pages politely: it checks robots.txt, waits between
// requests, stores responses in a cache and slows down on 429/503.
type Fetcher struct {
	Client   *http.Client
	Delay    time.Duration
	CacheDir string
	Refresh  bool
	Verbose  bool

	robots map[string]*robotsRules // key: scheme://host
	last   time.Time
}

func NewFetcher(delay time.Duration, cacheDir string, refresh bool) *Fetcher {
	return &Fetcher{
		Client:   &http.Client{Timeout: 30 * time.Second},
		Delay:    delay,
		CacheDir: cacheDir,
		Refresh:  refresh,
		robots:   map[string]*robotsRules{},
	}
}

func (f *Fetcher) cachePath(u string) string {
	h := sha1.Sum([]byte(u))
	return filepath.Join(f.CacheDir, hex.EncodeToString(h[:]))
}

// Get returns the response body. A 404 status is returned as an error of the type ErrNotFound.
func (f *Fetcher) Get(rawURL string) ([]byte, error) {
	if !f.Refresh {
		if b, err := os.ReadFile(f.cachePath(rawURL)); err == nil {
			return b, nil
		}
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	rules, err := f.robotsFor(u)
	if err != nil {
		return nil, err
	}
	if !rules.Allowed(u.RequestURI()) {
		return nil, fmt.Errorf("robots.txt zakazuje %s", u.RequestURI())
	}
	delay := f.Delay
	if rules.CrawlDelay > delay {
		delay = rules.CrawlDelay
	}
	body, err := f.do(rawURL, delay)
	if err != nil {
		return nil, err
	}
	if isBotChallenge(body) {
		return nil, fmt.Errorf("%s returns an anti-bot check; the tool does not bypass it", rawURL)
	}
	if err := os.MkdirAll(f.CacheDir, 0o755); err == nil {
		_ = os.WriteFile(f.cachePath(rawURL), body, 0o644)
	}
	return body, nil
}

// isBotChallenge recognizes an anti-bot protection page (Anubis) instead of content.
func isBotChallenge(body []byte) bool {
	return len(body) < 16<<10 && strings.Contains(string(body), "/.within.website/")
}

type notFoundError struct{ URL string }

func (e notFoundError) Error() string { return "404: " + e.URL }

func isNotFound(err error) bool {
	_, ok := err.(notFoundError)
	return ok
}

func (f *Fetcher) wait(delay time.Duration) {
	if d := time.Since(f.last); d < delay {
		time.Sleep(delay - d)
	}
	f.last = time.Now()
}

func (f *Fetcher) do(rawURL string, delay time.Duration) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		f.wait(delay)
		req, _ := http.NewRequest("GET", rawURL, nil)
		req.Header.Set("User-Agent", userAgent)
		// Without Accept the client gets an anti-bot check from ČSFD (curl sends it).
		req.Header.Set("Accept", "*/*")
		req.Header.Set("Accept-Language", "cs,en;q=0.5")
		resp, err := f.Client.Do(req)
		if err != nil {
			lastErr = err
			time.Sleep(time.Duration(5*(attempt+1)) * time.Second)
			continue
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
		resp.Body.Close()
		switch {
		case resp.StatusCode == 404:
			return nil, notFoundError{rawURL}
		case resp.StatusCode == 429 || resp.StatusCode == 503:
			wait := 30 * time.Second * time.Duration(attempt+1)
			if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 && s < 600 {
				wait = time.Duration(s) * time.Second
			}
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			fmt.Fprintf(os.Stderr, "the server asks to slow down (%d), waiting %s\n", resp.StatusCode, wait)
			time.Sleep(wait)
			continue
		case resp.StatusCode != 200:
			return nil, fmt.Errorf("HTTP %d pro %s", resp.StatusCode, rawURL)
		case rerr != nil:
			lastErr = rerr
			continue
		}
		return body, nil
	}
	return nil, fmt.Errorf("failed after retrying: %v", lastErr)
}

func (f *Fetcher) robotsFor(u *url.URL) (*robotsRules, error) {
	key := u.Scheme + "://" + u.Host
	if r, ok := f.robots[key]; ok {
		return r, nil
	}
	body, err := f.do(key+"/robots.txt", f.Delay)
	if err != nil {
		if isNotFound(err) {
			r := &robotsRules{}
			f.robots[key] = r
			return r, nil
		}
		// We do not continue without a verified robots.txt.
		return nil, fmt.Errorf("cannot load robots.txt (%v); not continuing", err)
	}
	r := parseRobots(string(body))
	f.robots[key] = r
	if f.Verbose {
		fmt.Fprintf(os.Stderr, "robots.txt: %d pravidel, crawl-delay %s\n", len(r.rules), r.CrawlDelay)
	}
	return r, nil
}

type robotsRule struct {
	allow bool
	re    *regexp.Regexp
	n     int // length of the pattern, the longer wins
}

type robotsRules struct {
	rules      []robotsRule
	CrawlDelay time.Duration
}

// parseRobots reads the groups for "*" and for our User-Agent.
func parseRobots(txt string) *robotsRules {
	out := &robotsRules{}
	inGroup, sawRule := false, false
	for _, line := range strings.Split(txt, "\n") {
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k, v = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)
		switch k {
		case "user-agent":
			if sawRule {
				inGroup, sawRule = false, false
			}
			lv := strings.ToLower(v)
			if lv == "*" || strings.Contains(strings.ToLower(userAgent), lv) && lv != "" {
				inGroup = true
			}
		case "allow", "disallow":
			sawRule = true
			if !inGroup || v == "" {
				continue
			}
			out.rules = append(out.rules, robotsRule{allow: k == "allow", re: robotsPattern(v), n: len(v)})
		case "crawl-delay":
			sawRule = true
			if inGroup {
				if s, err := strconv.ParseFloat(v, 64); err == nil && s > 0 && s < 120 {
					out.CrawlDelay = time.Duration(s * float64(time.Second))
				}
			}
		}
	}
	return out
}

func robotsPattern(p string) *regexp.Regexp {
	end := strings.HasSuffix(p, "$")
	p = strings.TrimSuffix(p, "$")
	parts := strings.Split(p, "*")
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	expr := "^" + strings.Join(parts, ".*")
	if end {
		expr += "$"
	}
	return regexp.MustCompile(expr)
}

// Allowed: the longest matching rule wins, Allow on a tie.
func (r *robotsRules) Allowed(path string) bool {
	best, allow := -1, true
	for _, rule := range r.rules {
		if rule.re.MatchString(path) && (rule.n > best || rule.n == best && rule.allow) {
			best, allow = rule.n, rule.allow
		}
	}
	return allow
}
