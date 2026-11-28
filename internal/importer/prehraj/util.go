// Package prehraj searches recordings on prehraj.to and turns them into catalog titles. It respects robots.txt and the rate limit of
// the server (about 5 requests in a 60 s window), and caches everything it fetches.
package prehraj

import (
	"fmt"
	"strings"

	"videosat/internal/importer/titles"
)

type (
	outEpisode = titles.Episode
	outSeason  = titles.Season
	outMeta    = titles.Meta
	outTitle   = titles.Title
)

func fmtDur(s int) string { return fmt.Sprintf("%02d:%02d:%02d", s/3600, s/60%60, s%60) }

func minutes(sec int) *int {
	if sec <= 0 {
		return nil
	}
	m := (sec + 30) / 60
	if m < 1 {
		m = 1
	}
	return &m
}

func intPtr(n int) *int {
	if n == 0 {
		return nil
	}
	return &n
}

func slug(s string) string {
	return strings.Join(strings.FieldsFunc(fold(s), func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') }), "-")
}
