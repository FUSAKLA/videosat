// Package importer finds the wanted films and series on DAFilms (preferred) and prehraj.to, saves what it fetches to disk and
// puts it into the catalog as it goes. The searches, the image downloads (with the conversion of snapshots to GIFs) and the
// import run concurrently, so waiting for the rate limit of prehraj.to does not stop the rest. The state of every wanted title
// is kept in <dir>/state.json, so an interrupted run continues and a repeated one only does what is missing. It runs inside
// the server and is controlled from the administration.
package importer

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"
)

// Options configures a Service.
type Options struct {
	Dir          string // working directory: cache, images, titles, reports, state.json and wanted.yaml
	Sink         Sink
	Wanted       WantedStore
	Logger       *slog.Logger
	Workers      int           // concurrent image downloads and imports (default 2)
	PrehrajDelay time.Duration // the shortest pause between prehraj.to requests (default 1 s; the rate limit is kept anyway)
	DAFilmsDelay time.Duration // pause between DAFilms requests (default 1.5 s)
	Refresh      time.Duration // how often the content of the catalog is read again (default 30 s)
	AutoStart    bool          // work through the unfinished wanted titles when the service starts
}

// Service is the importer as the administration sees it.
type Service struct {
	p         *Pipeline
	wanted    *WantedList
	log       *Log
	started   time.Time
	autoStart bool
}

// New prepares the service; nothing runs until Start.
func New(o Options) (*Service, error) {
	if o.Workers == 0 {
		o.Workers = 2
	}
	if o.PrehrajDelay == 0 {
		o.PrehrajDelay = time.Second
	}
	if o.DAFilmsDelay == 0 {
		o.DAFilmsDelay = 1500 * time.Millisecond
	}
	if o.Refresh == 0 {
		o.Refresh = 30 * time.Second
	}
	state, err := loadState(filepath.Join(o.Dir, "state.json"))
	if err != nil {
		return nil, fmt.Errorf("import state: %w", err)
	}
	wanted := &WantedList{store: o.Wanted}
	if err := mkdir(o.Dir); err != nil {
		return nil, err
	}
	if _, err := wanted.Reload(context.Background()); err != nil {
		return nil, fmt.Errorf("wanted list: %w", err)
	}
	log := NewLog(300, o.Logger)
	cfg := Config{Dir: o.Dir, Workers: o.Workers, PrehrajDelay: o.PrehrajDelay, DAFilmsDelay: o.DAFilmsDelay, Refresh: o.Refresh}
	return &Service{p: NewPipeline(cfg, o.Sink, state, log), wanted: wanted, log: log, started: time.Now(), autoStart: o.AutoStart}, nil
}

// Start runs the stages until ctx ends.
func (s *Service) Start(ctx context.Context) {
	s.p.Start(ctx)
	if s.autoStart {
		n := s.EnqueueUnfinished()
		s.log.Printf("start: %d wanted titles queued", n)
	}
}

// EnqueueUnfinished queues every wanted title that is not finished; it returns how many were queued.
func (s *Service) EnqueueUnfinished() int {
	n := 0
	for _, w := range s.wanted.All() {
		if s.p.Enqueue(w) {
			n++
		}
	}
	return n
}

// Reprocess queues the titles with the given keys again, also finished ones (to complete what they lack); fresh ignores the
// cache of the search pages.
func (s *Service) Reprocess(keys []string, fresh bool) (queued, skipped int) {
	for _, k := range keys {
		if w, ok := s.wanted.Find(k); ok && s.p.Reprocess(w, fresh) {
			queued++
		} else {
			skipped++
		}
	}
	s.log.Printf("reprocess: %d queued, %d skipped (fresh search: %v)", queued, skipped, fresh)
	return queued, skipped
}

// Process queues the given titles (all unfinished ones when keys is empty) and returns how many were queued.
func (s *Service) Process(keys []string, fresh bool) int {
	if len(keys) == 0 {
		return s.EnqueueUnfinished()
	}
	queued, _ := s.Reprocess(keys, fresh)
	return queued
}

// Wanted returns the wanted list (its entries are edited through it).
func (s *Service) Wanted() *WantedList { return s.wanted }

// WantedView is a wanted title with how its processing stands and what the catalog has of it.
type WantedView struct {
	Wanted
	Key      string   `json:"key"`
	Status   string   `json:"status"`             // idle, queued, searching, found, uploading, done, duplicate, not_found, error, interrupted
	FoundIn  string   `json:"found_in,omitempty"` // dafilms | prehraj
	Detail   string   `json:"detail,omitempty"`
	Episodes int      `json:"episodes,omitempty"`
	TitleID  int64    `json:"title_id,omitempty"`
	Coverage Coverage `json:"coverage"`
}

// InFlight tells whether the title is queued or being worked on.
func (v WantedView) InFlight() bool { return Entry{Status: v.Status}.inFlight() }

// List returns the wanted titles in the order of the list.
func (s *Service) List() []WantedView {
	var out []WantedView
	for _, w := range s.wanted.All() {
		v := WantedView{Wanted: w, Key: w.Key(), Status: statusIdle, Coverage: s.p.catalog.Coverage(w)}
		if e, ok := s.p.state.Get(v.Key); ok {
			v.Status, v.FoundIn, v.Detail, v.Episodes, v.TitleID = e.Status, e.Source, e.Detail, e.Episodes, e.TitleID
		}
		out = append(out, v)
	}
	return out
}

// Snapshot is what the progress page shows.
type Snapshot struct {
	Started time.Time      `json:"started"`
	Entries []WantedView   `json:"entries"`
	Counts  map[string]int `json:"counts"`
	Pending int            `json:"pending"` // queued + being worked on
	Budget  BudgetView     `json:"budget"`
	Catalog CatalogStatus  `json:"catalog"`
	Log     []string       `json:"log"`
}

type BudgetView struct {
	Used          int `json:"used"`
	Limit         int `json:"limit"`
	WindowSeconds int `json:"window_seconds"`
	NextInSeconds int `json:"next_in_seconds"`
}

type CatalogStatus struct {
	Fetched time.Time `json:"fetched"`
	Error   string    `json:"error,omitempty"`
}

// Snapshot returns the current progress.
func (s *Service) Snapshot() Snapshot {
	snap := Snapshot{Started: s.started, Counts: map[string]int{}, Log: s.log.Lines(), Entries: s.List()}
	for _, v := range snap.Entries {
		snap.Counts[v.Status]++
		if v.InFlight() {
			snap.Pending++
		}
	}
	b := s.p.Budget()
	snap.Budget = BudgetView{Used: b.Used, Limit: b.Limit, WindowSeconds: int(b.Window.Seconds()), NextInSeconds: int(b.NextIn.Seconds() + 0.5)}
	fetched, errMsg := s.p.catalog.Status()
	snap.Catalog = CatalogStatus{Fetched: fetched, Error: errMsg}
	return snap
}
