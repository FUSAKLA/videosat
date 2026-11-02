package importer

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Statuses of an entry, in the order it passes through them.
const (
	statusIdle        = "idle"        // on the wanted list, not queued yet
	statusQueued      = "queued"      // waiting for its turn
	statusSearching   = "searching"   // looking for it
	statusFound       = "found"       // chosen, waiting for the download and import
	statusUploading   = "uploading"   // images are being fetched and the title is being sent
	statusDone        = "done"        // in the catalog
	statusDuplicate   = "duplicate"   // the catalog already had it
	statusPaused      = "paused"      // taken off the queue by hand; it waits until it is tried again
	statusInterrupted = "interrupted" // the tool stopped while it was being worked on; it is retried
	statusNotFound    = "not_found"
	statusError       = "error"
)

// Entry is the progress of one wanted title.
type Entry struct {
	Key      string    `json:"key"`
	Name     string    `json:"name"`
	Kind     string    `json:"kind"`
	Status   string    `json:"status"`
	Source   string    `json:"source,omitempty"` // where it was found: dafilms | prehraj
	Detail   string    `json:"detail,omitempty"`
	Episodes int       `json:"episodes,omitempty"`
	TitleID  int64     `json:"title_id,omitempty"`
	Updated  time.Time `json:"updated"`
}

// finished entries are not worked on again; the rest is retried on the next run.
func (e Entry) finished() bool { return e.Status == statusDone || e.Status == statusDuplicate }

// inFlight entries are being worked on right now.
func (e Entry) inFlight() bool {
	return e.Status == statusQueued || e.Status == statusSearching || e.Status == statusFound || e.Status == statusUploading
}

// State keeps the progress of all entries and saves it after every change, so an interrupted run continues where it stopped.
type State struct {
	path   string
	mu     sync.Mutex
	m      map[string]*Entry
	ord    []string
	listed map[string]bool
}

func loadState(path string) (*State, error) {
	s := &State{path: path, m: map[string]*Entry{}, listed: map[string]bool{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Entry
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].inFlight() { // nothing is running yet, so the entry is a leftover of a stopped run
			list[i].Status, list[i].Detail = statusInterrupted, "stopped before it was finished"
		}
		s.m[list[i].Key] = &list[i]
	}
	return s, nil
}

// Register makes sure the entry exists and returns whether it has to be worked on: not when it is finished (unless force, which
// is a request to process it again) and not when it is being worked on right now.
func (s *State) Register(w Wanted, force bool) (todo bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.m[w.Key()]
	if e == nil {
		e = &Entry{Key: w.Key(), Name: w.DisplayName(), Kind: w.Kind}
		s.m[e.Key] = e
	}
	if !s.listed[e.Key] {
		s.listed[e.Key] = true
		s.ord = append(s.ord, e.Key)
	}
	if (e.finished() && !force) || (e.Status == statusPaused && !force) || e.inFlight() {
		return false
	}
	e.Status, e.Detail, e.Updated = statusQueued, "", time.Now()
	return true
}

// Update changes an entry and saves the file.
func (s *State) Update(key string, change func(*Entry)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.m[key]; e != nil {
		change(e)
		e.Updated = time.Now()
	}
	_ = s.saveLocked()
}

// Get returns a copy of the entry with the key.
func (s *State) Get(key string) (Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.m[key]; e != nil {
		return *e, true
	}
	return Entry{}, false
}

// Entries returns a copy in the order of the wanted list.
func (s *State) Entries() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Entry, 0, len(s.ord))
	for _, k := range s.ord {
		out = append(out, *s.m[k])
	}
	return out
}

func (s *State) saveLocked() error {
	list := make([]Entry, 0, len(s.m))
	for _, e := range s.m {
		list = append(list, *e)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Key < list[j].Key })
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
