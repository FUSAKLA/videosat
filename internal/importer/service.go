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
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"videosat/internal/importer/firecrawl"
	"videosat/internal/importer/tmdb"
	"videosat/internal/model"
	"videosat/internal/tasks"
)

// Options configures a Service.
type Options struct {
	Dir            string // working directory: cache, images, titles, reports and the task list
	Sink           Sink
	Wanted         WantedStore // the old wanted list: what is left in it is turned into import tasks once (nil: nothing to convert)
	Logger         *slog.Logger
	Workers        int                       // concurrent image downloads and imports (default 2)
	PrehrajDelay   time.Duration             // the shortest pause between prehraj.to requests (default 1 s; the rate limit is kept anyway)
	DAFilmsDelay   time.Duration             // pause between DAFilms requests (default 1.5 s)
	Refresh        time.Duration             // how often the content of the catalog is read again (default 30 s)
	LinkCheckEvery time.Duration             // how often all the links are checked by themselves (default a day, negative: never)
	TaskWorkers    TaskWorkers               // how many tasks of each kind run at the same time
	Gate           func(ctx context.Context) // blocks while the importer should not work (a video is playing)
	TMDBKey        string                    // looks up the directors on TMDB (empty: switched off)
	FirecrawlKey   string                    // web search for titles prehraj.to does not know (empty: switched off)
}

// SetEnabled switches the importer on or off while the server runs: off, nothing new is accepted and the work that waits does not
// start (what runs just now finishes); the tasks that wait stay in the list.
func (s *Service) SetEnabled(on bool) { s.p.enabled.Store(on) }

// Enabled tells whether the importer is switched on.
func (s *Service) Enabled() bool { return s.p.enabled.Load() }

// SetSnapshotter sets how a picture is taken from the stored video of a title (the last source of a poster, after TMDB and ČSFD).
func (s *Service) SetSnapshotter(f func(ctx context.Context, t model.Title) string) { s.snapshot = f }

// SetFrames sets how the snapshots of the stored video of a title (or of one of its episodes; 0: the first stored one) are listed (in the order of the video; nil when it has none): the
// source of a preview for a title whose recording is not on a site with snapshots.
func (s *Service) SetFrames(f func(ctx context.Context, t model.Title, episodeID int64) []string) {
	s.frames = f
}

// Service is the importer as the administration sees it.
type Service struct {
	p                    *Pipeline
	legacy               WantedStore
	log                  *Log
	started              time.Time
	lookingUp            atomic.Bool // the directors are being looked up
	dir                  string
	rescan               *rescanState
	attMu                sync.Mutex // guards the cached count of Attention
	attAt                time.Time
	attReview, attFailed int
	linkEvery            time.Duration  // how often the links are checked by themselves (0: a day, negative: never)
	accepted             *acceptedStore // what the owner marked as "ignore" in the review, per title
	// runImport sends a title through the stages and waits for the result (replaced in tests)
	runImport func(ctx context.Context, w Wanted, fresh bool) (Outcome, bool)
	// snapshot gives the path of a picture taken from the stored video of a title ("" when it has none); the last source of a poster
	snapshot   func(ctx context.Context, t model.Title) string
	frames     func(ctx context.Context, t model.Title, episodeID int64) []string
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
	p := NewPipeline(cfg, o.Sink, log)
	gate := func(ctx context.Context) { // the work waits while the importer is switched off, and while a video is playing
		for !p.enabled.Load() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
		if o.Gate != nil {
			o.Gate(ctx)
		}
	}
	p.enabled.Store(true)
	p.Gate = gate
	if o.TMDBKey != "" {
		p.tmdb.Store(tmdb.New(o.TMDBKey))
	}
	if o.FirecrawlKey != "" {
		p.fc.Store(firecrawl.New(o.FirecrawlKey))
	}
	_ = os.RemoveAll(filepath.Join(o.Dir, "rescan")) // what an earlier run that was stopped left behind
	s := &Service{p: p, legacy: o.Wanted, log: log, started: time.Now(), dir: o.Dir, rescan: loadRescan(filepath.Join(o.Dir, "rescan.json")), accepted: loadAccepted(filepath.Join(o.Dir, "accepted.json")), linkEvery: o.LinkCheckEvery}
	s.linkCheck = s.checkLink
	tm, err := tasks.New(tasksPath(o.Dir), o.Logger)
	if err != nil {
		return nil, fmt.Errorf("task list: %w", err)
	}
	tm.Gate = gate
	s.tasks = tm
	s.registerTasks(o.TaskWorkers)
	p.OnProgress = s.noteProgress
	return s, nil
}

// Start runs the stages and the task queue until ctx ends. What was waiting or running when the server stopped is queued again
// (the task list is on disk), so an interrupted import continues.
func (s *Service) Start(ctx context.Context) {
	s.p.Start(ctx)
	s.convertOldTasks(ctx)
	go s.tasks.Run(ctx)
	go s.migrateWanted(ctx)
	go s.linkCheckLoop(ctx)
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

// LogSince returns the log of a period (see Log.Since): from memory when it holds the period, from the file otherwise.
func (s *Service) LogSince(minLevel, q string, since time.Time, limit int) []LogLine {
	return s.log.Since(minLevel, q, since, limit)
}

// Started is when the importer started (the start of "since the start" of the log).
func (s *Service) Started() time.Time { return s.started }

// OldestLog is the time of the oldest line the log still holds.
func (s *Service) OldestLog() time.Time { return s.log.Oldest() }

// SearchLog searches the whole history of the importer log (it survives restarts), see Filter.
func (s *Service) SearchLog(minLevel, q string, since time.Time, limit int) []LogLine {
	return s.log.Search(minLevel, q, since, limit)
}
