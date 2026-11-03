// Package importer finds the wanted films and series on prehraj.to (preferred) and DAFilms, saves what it fetches to disk and
// puts it into the catalog as it goes. The searches, the image downloads (with the conversion of snapshots to GIFs) and the
// import run concurrently, so waiting for the rate limit of prehraj.to does not stop the rest. Every import and every other
// action on a title is a task of the queue (see internal/tasks): a successful one is gone, a failed one stays with the reason.
// It runs inside the server and is controlled from the administration.
package importer

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"time"

	"katalog/internal/importer/prehraj"
	"katalog/internal/importer/tmdb"
	"katalog/internal/tasks"
)

// Options configures a Service.
type Options struct {
	Dir          string // working directory: cache, images, titles, reports and the task list
	Sink         Sink
	Wanted       WantedStore // the old wanted list: what is left in it is turned into import tasks once (nil: nothing to convert)
	Logger       *slog.Logger
	Workers      int                       // concurrent image downloads and imports (default 2)
	PrehrajDelay time.Duration             // the shortest pause between prehraj.to requests (default 1 s; the rate limit is kept anyway)
	DAFilmsDelay time.Duration             // pause between DAFilms requests (default 1.5 s)
	Refresh      time.Duration             // how often the content of the catalog is read again (default 30 s)
	TaskWorkers  TaskWorkers               // how many tasks of each kind run at the same time
	Gate         func(ctx context.Context) // blocks while the importer should not work (a video is playing)
	TMDBKey      string                    // looks up the directors on TMDB (empty: switched off)
}

// Service is the importer as the administration sees it.
type Service struct {
	p         *Pipeline
	legacy    WantedStore
	log       *Log
	started   time.Time
	lookingUp atomic.Bool // the directors are being looked up
	dir       string
	rescan    *rescanState
	// runImport sends a title through the stages and waits for the result (replaced in tests)
	runImport func(ctx context.Context, w Wanted, fresh bool) (Outcome, bool)
	// findFilm and findSeries search prehraj.to (replaced in tests)
	findFilm   func(prehraj.Want) (*prehraj.Found, error)
	findSeries func(prehraj.Want) (*prehraj.Found, error)
	tasks      *tasks.Manager // the actions on titles (update images, metadata, check links)
	rescanning atomic.Bool
	// linkCheck judges one link (replaced in tests)
	linkCheck func(ctx context.Context, h *http.Client, link string) (bool, string)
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
	if err := mkdir(o.Dir); err != nil {
		return nil, err
	}
	log, err := OpenLog(filepath.Join(o.Dir, "import.log"), 300, o.Logger)
	if err != nil {
		return nil, err
	}
	cfg := Config{Dir: o.Dir, Workers: o.Workers, PrehrajDelay: o.PrehrajDelay, DAFilmsDelay: o.DAFilmsDelay, Refresh: o.Refresh}
	p := NewPipeline(cfg, o.Sink, newState(), log)
	p.Gate = o.Gate
	if o.TMDBKey != "" {
		p.tmdb.Store(tmdb.New(o.TMDBKey))
	}
	s := &Service{p: p, legacy: o.Wanted, log: log, started: time.Now(), dir: o.Dir, rescan: loadRescan(filepath.Join(o.Dir, "rescan.json"))}
	s.linkCheck = s.checkLink
	tm, err := tasks.New(tasksPath(o.Dir), o.Logger)
	if err != nil {
		return nil, fmt.Errorf("task list: %w", err)
	}
	tm.Gate = o.Gate
	s.tasks = tm
	s.findFilm = func(w prehraj.Want) (*prehraj.Found, error) { return prehraj.Film(p.ph, w) }
	s.findSeries = func(w prehraj.Want) (*prehraj.Found, error) { return prehraj.Series(p.ph, w) }
	s.registerTasks(o.TaskWorkers)
	p.OnProgress = s.noteProgress
	return s, nil
}

// Start runs the stages and the task queue until ctx ends. What was waiting or running when the server stopped is queued again
// (the task list is on disk), so an interrupted import continues.
func (s *Service) Start(ctx context.Context) {
	s.p.Start(ctx)
	go s.tasks.Run(ctx)
	go s.migrateWanted(ctx)
}

// Snapshot is what the progress page shows.
type Snapshot struct {
	Started time.Time     `json:"started"`
	Pending int           `json:"pending"` // tasks that wait or run
	Budget  BudgetView    `json:"budget"`
	Catalog CatalogStatus `json:"catalog"`
	Log     []LogLine     `json:"log"`
	Tasks   []TaskView    `json:"tasks"` // imports and actions that wait, run or failed (the successful ones are gone)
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
	snap := Snapshot{Started: s.started, Log: s.log.Lines(), Tasks: s.Tasks(), Pending: s.tasks.Pending()}
	b := s.p.Budget()
	snap.Budget = BudgetView{Used: b.Used, Limit: b.Limit, WindowSeconds: int(b.Window.Seconds()), NextInSeconds: int(b.NextIn.Seconds() + 0.5)}
	fetched, errMsg := s.p.catalog.Status()
	snap.Catalog = CatalogStatus{Fetched: fetched, Error: errMsg}
	return snap
}

// SearchLog searches the whole history of the importer log (it survives restarts), see Filter.
func (s *Service) SearchLog(minLevel, q string, since time.Time, limit int) []LogLine {
	return s.log.Search(minLevel, q, since, limit)
}
