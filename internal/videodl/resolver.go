package videodl

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Resolver finds the address of the video on the page of a recording. The address is signed and expires,
// so it is taken fresh each time (right before downloading or playing).
type Resolver struct {
	Client *http.Client // nil = a client with a timeout that follows https redirects only
	Hosts  []string     // the sites whose pages are read (default prehraj.to)
}

func (s *Resolver) allowedHost(host string) bool {
	host = strings.TrimPrefix(strings.ToLower(host), "www.")
	hosts := s.Hosts
	if len(hosts) == 0 {
		hosts = []string{"prehraj.to", "prehrajto.cz"}
	}
	for _, h := range hosts {
		if host == h {
			return true
		}
	}
	return false
}

func (s *Resolver) get(ctx context.Context, u string, rangeFrom int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) videosat-agent")
	if rangeFrom > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(rangeFrom, 10)+"-")
	}
	c := s.Client
	if c == nil {
		c = defaultClient
	}
	return c.Do(req)
}

// defaultClient reads pages: it gives up after a while and follows https redirects only.
var defaultClient = &http.Client{Timeout: 30 * time.Second, CheckRedirect: httpsOnly}

// httpsOnly refuses a redirect to a plain http address, to an IP address or localhost (the same hosts ExtractSource refuses, so a
// source cannot send the download to the local network by a redirect), and a chain of more than 10 redirects (a custom
// CheckRedirect must stop it itself).
func httpsOnly(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" {
		return errors.New("redirect to a non-https address")
	}
	if isIP(req.URL.Hostname()) {
		return errors.New("redirect to an IP address or localhost")
	}
	if len(via) >= 10 {
		return errors.New("too many redirects")
	}
	return nil
}

// pageTimeout bounds reading the page of a recording. The downloader's client has no overall timeout (a film takes long to
// transfer), so the page gets its own.
var pageTimeout = 30 * time.Second

// Source reads the page of the recording and returns the address of the best video the player plays.
func (s *Resolver) Source(ctx context.Context, page string) (string, error) {
	u, err := url.Parse(page)
	if err != nil || u.Scheme != "https" || !s.allowedHost(u.Hostname()) {
		return "", permanent{fmt.Errorf("the address %q is not on a supported site", page)}
	}
	ctx, cancel := context.WithTimeout(ctx, pageTimeout)
	defer cancel()
	resp, err := s.get(ctx, page, 0)
	if err != nil {
		return "", fmt.Errorf("loading the page: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the page answered %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes))
	if err != nil {
		return "", fmt.Errorf("loading the page: %w", err)
	}
	src, err := ExtractSource(string(body))
	if err != nil {
		return "", permanent{err}
	}
	return src, nil
}

// Supports reports whether the page address is on a site the resolver reads (a cheap check, no request).
func (s *Resolver) Supports(page string) bool {
	u, err := url.Parse(page)
	return err == nil && u.Scheme == "https" && s.allowedHost(u.Hostname())
}
