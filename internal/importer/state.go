package importer

import (
	"sync"
	"time"
)

// Statuses of an entry, in the order it passes through them.
const (
	statusQueued    = "queued"    // waiting for its turn
	statusSearching = "searching" // looking for it
	statusFound     = "found"     // chosen, waiting for the download and import
	statusUploading = "uploading" // images are being fetched and the title is being sent
	statusDone      = "done"      // in the catalog
	statusDuplicate = "duplicate" // the catalog already had it
	statusNotFound  = "not_found"
	statusError     = "error"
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

// State keeps the progress of the titles being imported, in memory: what has to survive a restart is in the task list, a title
// that is finished is in the catalog.
type State struct {
	mu     sync.Mutex
	m      map[string]*Entry
	ord    []string
	listed map[string]bool
}

func newState() *State { return &State{m: map[string]*Entry{}, listed: map[string]bool{}} }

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
	if (e.finished() && !force) || e.inFlight() {
		return false
	}
	e.Status, e.Detail, e.Updated = statusQueued, "", time.Now()
	return true
}

// Update changes an entry.
func (s *State) Update(key string, change func(*Entry)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.m[key]; e != nil {
		change(e)
		e.Updated = time.Now()
	}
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

// Entries returns a copy in the order the entries were registered.
func (s *State) Entries() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Entry, 0, len(s.ord))
	for _, k := range s.ord {
		out = append(out, *s.m[k])
	}
	return out
}
