package importer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"videosat/internal/importer/prehraj"
)

// acceptedStore remembers, per title of the queue, what the owner marked as "ignore" in the review: the episodes that are missing
// or oddly numbered ("1x08") and "unnumbered". A later check of the same title does not report them again; anything new is still
// reported. It is a small file next to the other state of the importer, so it survives restarts.
type acceptedStore struct {
	mu   sync.Mutex
	path string
	m    map[string][]string // title key -> accepted codes
}

func loadAccepted(path string) *acceptedStore {
	a := &acceptedStore{path: path, m: map[string][]string{}}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &a.m) // an unreadable file starts empty: nothing is lost but the memory of what was ignored
	}
	return a
}

// Of returns what is accepted for the title (a copy).
func (a *acceptedStore) Of(key string) []string {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.m[key])
}

// Add remembers more accepted codes for the title.
func (a *acceptedStore) Add(key string, codes []string) error {
	if a == nil || len(codes) == 0 {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	cur := a.m[key]
	for _, c := range codes {
		if !slices.Contains(cur, c) {
			cur = append(cur, c)
		}
	}
	slices.Sort(cur)
	a.m[key] = cur
	b, err := json.MarshalIndent(a.m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(a.path), 0o755); err != nil {
		return err
	}
	tmp := a.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, a.path)
}

var (
	reMissingNote  = regexp.MustCompile(`chybí díly: ([^;]*)`)
	reNotAdded     = regexp.MustCompile(`not added: ([^;]*)`)
	reURL          = regexp.MustCompile(`https?://\S+`)
	reNumberedNote = regexp.MustCompile(`episode (\d+x\d+) is numbered above`)
	reCode         = regexp.MustCompile(`\b(\d+)x(\d+)\b`)
	reSxE          = regexp.MustCompile(`(?i)\bs(\d+)\s*e(\d+)\b`)
)

// code formats an episode as the notes do: season x episode with two digits.
func code(season, episode int) string { return fmt.Sprintf("%dx%02d", season, episode) }

// acceptedFromDetail reads what a review note asks the owner to look at: the missing episodes, the episodes numbered above what a
// database has and the unnumbered names. This is what "ignore" accepts.
func acceptedFromDetail(detail string) []string {
	var out []string
	add := func(c string) {
		if m := reCode.FindStringSubmatch(c); m != nil {
			s, _ := strconv.Atoi(m[1])
			e, _ := strconv.Atoi(m[2])
			if c = code(s, e); !slices.Contains(out, c) {
				out = append(out, c)
			}
		}
	}
	for _, m := range reMissingNote.FindAllStringSubmatch(detail, -1) {
		for _, c := range reCode.FindAllString(m[1], -1) {
			add(c)
		}
	}
	for _, m := range reNotAdded.FindAllStringSubmatch(detail, -1) {
		for _, c := range reCode.FindAllString(m[1], -1) {
			add(c)
		}
	}
	if i := strings.Index(detail, prehraj.OddNote); i >= 0 { // the recordings of another length: accepted by their links
		rest := detail[i+len(prehraj.OddNote):]
		if j := strings.Index(rest, ";"); j >= 0 {
			rest = rest[:j]
		}
		for _, u := range reURL.FindAllString(rest, -1) {
			if !slices.Contains(out, u) {
				out = append(out, u)
			}
		}
	}
	for _, m := range reNumberedNote.FindAllStringSubmatch(detail, -1) {
		add(m[1])
	}
	if strings.Contains(detail, "díly nemají čísla v názvech") {
		out = append(out, prehraj.AcceptedUnnumbered)
	}
	if strings.Contains(detail, prehraj.LowResNote) {
		out = append(out, prehraj.AcceptedLowRes)
	}
	return out
}

// acceptedEpisodes turns the accepted codes into the set of episodes that count as present.
func acceptedEpisodes(accepted []string) map[int]map[int]bool {
	have := map[int]map[int]bool{}
	for _, c := range accepted {
		if strings.HasPrefix(c, "http") { // an accepted recording, not an episode
			continue
		}
		if m := reCode.FindStringSubmatch(c); m != nil {
			s, _ := strconv.Atoi(m[1])
			e, _ := strconv.Atoi(m[2])
			if have[s] == nil {
				have[s] = map[int]bool{}
			}
			have[s][e] = true
		}
	}
	return have
}
