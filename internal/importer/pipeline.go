package importer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"katalog/internal/importer/csfd"
	"katalog/internal/importer/dafilms"
	"katalog/internal/importer/prehraj"
	"katalog/internal/importer/titles"
	"katalog/internal/importer/tmdb"
)

// Config is the setup of a run.
type Config struct {
	Dir          string // working directory: cache/, posters/, previews/, titles/, reports/, state.json, wanted.yaml
	Workers      int
	PrehrajDelay time.Duration
	DAFilmsDelay time.Duration
	Refresh      time.Duration // how often the catalog is read again
}

// task is a wanted title waiting for a search; fresh ignores the cache of the search pages.
type task struct {
	w     Wanted
	fresh bool
	prio  bool // a request to process again goes before the first run of the rest (it is mostly served from the cache)
	// fromPrehraj: the task is a fallback after prehraj.to had nothing (or was not usable), so DAFilms is the last place to look
	fromPrehraj bool
}

// job is a title that was found and waits for its images and for the import.
type job struct {
	w      Wanted
	title  titles.Title
	source string
	recs   []prehraj.Result // prehraj.to: the recordings whose snapshots become the images
	report string
}

// Pipeline runs three stages concurrently: the searches (DAFilms, and the rate-limited prehraj.to), the download of the images
// with the conversion to GIFs, and the import into the API. A slow search of one title does not hold back the import of another.
// It is a service: titles are added with Enqueue at any time (also again, to complete what is missing).
type Pipeline struct {
	// OnProgress, when set, is told what a title being imported is doing now (searching, found, uploading…).
	OnProgress func(w Wanted, status, detail string)
	// Gate, when set, blocks while the importer should not work (a video is playing).
	Gate    func(ctx context.Context)
	cfg     Config
	state   *State
	log     *Log
	ph      *prehraj.Client
	sink    Sink
	catalog *CatalogView
	ctx     context.Context             // set by Start; the work of the stages ends with it
	csfd    csfdReader                  // the pages of ČSFD, for the entries made from a link to ČSFD
	tmdb    atomic.Pointer[tmdb.Client] // nil: the directors are not looked up; replaceable while running (SetTMDBKey)

	waitMu  sync.Mutex
	waiters map[string]chan Outcome // titles that Run waits for, by key

	dafQ   chan task
	phQ    chan task
	phPrio chan task
	jobs   chan job

	pending sync.WaitGroup // entries that were enqueued and are not finished yet

	dafMu  sync.Mutex // the DAFilms index, its loading and its fetcher (not safe for concurrent use)
	daf    *dafilms.Index
	loadIx func(ctx context.Context) (*dafilms.Index, error)
}

func NewPipeline(cfg Config, sink Sink, state *State, log *Log) *Pipeline {
	ph := prehraj.NewClient(cfg.PrehrajDelay, filepath.Join(cfg.Dir, "cache"))
	ph.Logf = log.Printf
	p := &Pipeline{cfg: cfg, state: state, log: log, ph: ph, sink: sink, catalog: NewCatalogView(sink), ctx: context.Background(), csfd: csfd.NewClient(),
		dafQ: make(chan task, 1024), phQ: make(chan task, 1024), phPrio: make(chan task, 1024), jobs: make(chan job, 1024)}
	p.loadIx = func(ctx context.Context) (*dafilms.Index, error) {
		return dafilms.LoadIndex(dafilms.Options{Ctx: ctx, Dir: cfg.Dir, Delay: cfg.DAFilmsDelay, Progress: log.Printf})
	}
	return p
}

// wait holds the work back while a video is being played (see Options.Gate).
func (p *Pipeline) wait(ctx context.Context) {
	if p.Gate != nil {
		p.Gate(ctx)
	}
}

// Budget exposes the request budget of prehraj.to for the UI.
func (p *Pipeline) Budget() prehraj.Budget { return p.ph.Budget() }

// Start runs the stages until ctx ends.
func (p *Pipeline) Start(ctx context.Context) {
	p.ctx = ctx
	go p.catalogLoop(ctx)
	go p.dafilmsStage(ctx)
	go p.prehrajStage(ctx)
	for i := 0; i < max(1, p.cfg.Workers); i++ {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case j := <-p.jobs:
					p.wait(ctx)
					p.importJob(j)
				}
			}
		}()
	}
}

func (p *Pipeline) catalogLoop(ctx context.Context) {
	p.catalog.Refresh(ctx)
	t := time.NewTicker(max(p.cfg.Refresh, time.Second))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.catalog.Refresh(ctx)
		}
	}
}

// Enqueue puts a wanted title to the queue unless it is finished or being worked on.
func (p *Pipeline) Enqueue(w Wanted) bool { return p.enqueue(w, false, false) }

// Reprocess puts a title to the queue again, also a finished one (to complete what it lacks); fresh ignores the search cache.
// It returns false when the title is being worked on.
func (p *Pipeline) Reprocess(w Wanted, fresh bool) bool { return p.enqueue(w, fresh, true) }

func (p *Pipeline) enqueue(w Wanted, fresh, force bool) bool {
	if !p.state.Register(w, force) {
		return false
	}
	p.pending.Add(1)
	p.route(task{w: w, fresh: fresh, prio: force})
	return true
}

// route puts a task to the queue of prehraj.to, or of DAFilms when that is its only source. prehraj.to goes first because
// its recordings can be played and stored by the catalog itself, a DAFilms title only links to the site.
func (p *Pipeline) route(t task) {
	if t.w.source() == sourceDAFilms {
		p.dafQ <- t
		return
	}
	p.toPrehraj(t)
}

// fallbackToDAFilms hands a title that prehraj.to could not provide over to DAFilms (only for the automatic source).
func (p *Pipeline) fallbackToDAFilms(t task) bool {
	if t.w.source() != sourceAuto {
		return false
	}
	p.set(t.w, statusQueued, "waits for DAFilms")
	t.fromPrehraj = true
	p.dafQ <- t
	return true
}

func (p *Pipeline) toPrehraj(t task) {
	if t.prio {
		p.phPrio <- t
	} else {
		p.phQ <- t
	}
}

// Outcome is how the work on one title ended.
type Outcome struct {
	Status   string   // done | duplicate | not_found | error
	Detail   string   // what happened, with the notes
	Notes    []string // what needs a look even though the title was imported (an unsure match, an image that failed)
	TitleID  int64
	Episodes int
}

// Run puts a title to the queue of the stages and waits until it is finished; ok is false when the title is being worked on
// already. fresh ignores the cache of the search pages (a second attempt).
func (p *Pipeline) Run(ctx context.Context, w Wanted, fresh bool) (out Outcome, ok bool) {
	ch := make(chan Outcome, 1)
	p.waitMu.Lock()
	if p.waiters == nil {
		p.waiters = map[string]chan Outcome{}
	}
	p.waiters[w.Key()] = ch
	p.waitMu.Unlock()
	if !p.enqueue(w, fresh, true) {
		p.waitMu.Lock()
		delete(p.waiters, w.Key())
		p.waitMu.Unlock()
		return Outcome{}, false
	}
	select {
	case out = <-ch:
		return out, true
	case <-ctx.Done():
		p.waitMu.Lock()
		delete(p.waiters, w.Key())
		p.waitMu.Unlock()
		return Outcome{Status: statusError, Detail: ctx.Err().Error()}, true
	}
}

// Wait blocks until everything enqueued so far is finished.
func (p *Pipeline) Wait() { p.pending.Wait() }

func (p *Pipeline) set(w Wanted, status, detail string) {
	p.state.Update(w.Key(), func(e *Entry) { e.Status, e.Detail = status, detail })
	if p.OnProgress != nil && status != statusDone && status != statusDuplicate && status != statusNotFound && status != statusError {
		p.OnProgress(w, status, detail)
	}
}

// finish ends the work on an entry (every enqueued entry is finished exactly once).
func (p *Pipeline) finish(w Wanted, status, detail string, notes ...string) {
	p.set(w, status, detail)
	p.pending.Done()
	e, _ := p.state.Get(w.Key())
	p.waitMu.Lock()
	ch := p.waiters[w.Key()]
	delete(p.waiters, w.Key())
	p.waitMu.Unlock()
	if ch != nil {
		ch <- Outcome{Status: status, Detail: detail, Notes: notes, TitleID: e.TitleID, Episodes: e.Episodes}
	}
}

func (p *Pipeline) fail(w Wanted, err error) {
	p.log.Errorf("%s: %v", w.DisplayName(), err)
	p.finish(w, statusError, err.Error())
}

// index loads the DAFilms index on first use (cached pages are not fetched again) and keeps it.
func (p *Pipeline) index(ctx context.Context) (*dafilms.Index, error) {
	p.dafMu.Lock()
	defer p.dafMu.Unlock()
	if p.daf != nil {
		return p.daf, nil
	}
	p.log.Infof("DAFilms: reading the index")
	ix, err := p.loadIx(ctx)
	if err != nil {
		return nil, err // not remembered, the next title tries again
	}
	p.daf = ix
	p.log.Infof("DAFilms: %d films, %d titles", len(ix.Films), len(ix.Titles))
	return ix, nil
}

// dafilmsStage hands over what DAFilms has: the titles meant for DAFilms only, and those that prehraj.to did not have.
func (p *Pipeline) dafilmsStage(ctx context.Context) {
	for {
		var t task
		select {
		case <-ctx.Done():
			return
		case t = <-p.dafQ:
		}
		p.wait(ctx)
		w := t.w
		p.set(w, statusSearching, "DAFilms")
		ix, err := p.index(ctx)
		if err != nil {
			p.log.Warnf("DAFilms: %v", err)
			if w.source() == sourceDAFilms || t.fromPrehraj {
				p.fail(w, err)
			} else {
				p.set(w, statusQueued, "waits for prehraj.to")
				p.toPrehraj(t) // DAFilms being down must not block the other source
			}
			continue
		}
		p.dafMu.Lock()
		found, ok := ix.Find(append([]string{w.Name, w.DisplayName()}, w.Aka...)...)
		p.dafMu.Unlock()
		switch {
		case ok && sameTitle(w, found):
			found.Tags = uniqueStrings(append(found.Tags, w.Tags...))
			found.Collection = w.Collection
			p.set(w, statusFound, "DAFilms")
			p.jobs <- job{w: w, title: found, source: sourceDAFilms}
		case w.source() == sourceDAFilms:
			p.finish(w, statusNotFound, "not in the DAFilms Junior catalog")
		case t.fromPrehraj:
			p.finish(w, statusNotFound, "not on prehraj.to and not in the DAFilms Junior catalog")
		default:
			p.set(w, statusQueued, "waits for prehraj.to")
			p.toPrehraj(t)
		}
	}
}

// sameTitle tells whether a DAFilms title with the wanted name is really the wanted one: the Junior section has many short
// films whose names collide with well-known features, so the kind, the year and the length have to agree as well.
func sameTitle(w Wanted, t titles.Title) bool {
	if w.Kind != t.Type {
		return false
	}
	if w.Year > 0 && t.Year != nil && *t.Year != w.Year {
		return false
	}
	return w.Kind != "film" || w.MinMin == 0 || t.RuntimeMin == nil || *t.RuntimeMin >= w.MinMin
}

func (p *Pipeline) prehrajStage(ctx context.Context) {
	robots := p.ph.CheckRobots()
	if robots != nil {
		p.log.Errorf("prehraj.to: %v", robots)
	}
	for {
		var t task
		select { // requests to process again first
		case t = <-p.phPrio:
		default:
			select {
			case <-ctx.Done():
				return
			case t = <-p.phPrio:
			case t = <-p.phQ:
			}
		}
		p.wait(ctx)
		if robots != nil {
			if !p.fallbackToDAFilms(t) {
				p.fail(t.w, robots)
			}
			continue
		}
		p.searchPrehraj(t)
	}
}

func (p *Pipeline) searchPrehraj(t task) {
	w := t.w
	p.set(w, statusSearching, "prehraj.to")
	p.log.Infof("prehraj.to: searching %s %q", w.Kind, w.DisplayName())
	p.ph.Refresh = t.fresh
	defer func() { p.ph.Refresh = false }()
	var f *prehraj.Found
	var err error
	if w.Kind == "series" {
		f, err = prehraj.Series(p.ph, w.Want)
	} else {
		f, err = prehraj.Film(p.ph, w.Want)
	}
	if err != nil {
		p.log.Warnf("%s: %v", w.DisplayName(), err)
		if p.fallbackToDAFilms(t) {
			return
		}
		p.finish(w, statusNotFound, err.Error())
		return
	}
	p.set(w, statusFound, "prehraj.to")
	p.jobs <- job{w: w, title: f.Title, source: sourcePrehraj, recs: f.Recordings, report: f.Report}
}

// importJob saves the result to disk, downloads the images and sends the title to the API (a title that is already there is
// completed instead: only what it lacks is added).
func (p *Pipeline) importJob(j job) {
	w, key := j.w, j.w.Key()
	p.state.Update(key, func(e *Entry) { e.Status, e.Source, e.Detail = statusUploading, j.source, "" })
	slug := prehraj.Slug(w.DisplayName())
	if err := titles.WriteJSON(filepath.Join(p.cfg.Dir, "titles", slug+".json"), j.title); err != nil {
		p.fail(w, err)
		return
	}
	if j.report != "" {
		_ = os.MkdirAll(filepath.Join(p.cfg.Dir, "reports"), 0o755)
		_ = os.WriteFile(filepath.Join(p.cfg.Dir, "reports", slug+".md"), []byte(j.report), 0o644)
	}
	tm := p.lookupDirector(w, &j.title)
	p.checkAgainstCSFD(&j)
	p.checkAgainstTMDB(&j, tm)
	notes := p.fetchImages(j)
	notes = append(notes, p.useTMDBDetails(&j, tm)...)
	if j.title.Meta != nil {
		notes = append(notes, j.title.Meta.Review...)
	}
	episodes := 0
	for _, s := range j.title.Seasons {
		episodes += len(s.Episodes)
	}
	notes = append(notes, expectNotes(j)...) // how complete the series is, when a database said how many episodes it has
	postersDir := filepath.Join(p.cfg.Dir, "posters")

	img := NewImages(p.ctx, p.uploader(), postersDir)
	switch have, exists := p.catalog.Lookup(w); {
	case exists:
		fresh, err := p.sink.Get(p.ctx, have.ID) // the cached copy may be a few seconds old
		if err != nil {
			fresh = have
		}
		added, err := p.sink.Fill(p.ctx, fresh, j.title, img)
		if err != nil {
			notes = append(notes, err.Error())
		}
		msg := "nothing was missing"
		if len(added) > 0 {
			msg = "added: " + strings.Join(added, ", ")
		}
		status := statusDone
		if err != nil {
			status = statusError
		}
		p.rememberTMDB(have.ID, tm)
		p.finishImport(j, status, have.ID, episodes, notes, msg)
	default:
		id, err := p.sink.Create(p.ctx, j.title, img)
		if msg := img.Errors(); msg != "" {
			notes = append(notes, msg)
		}
		switch {
		case err == nil:
			p.rememberTMDB(id, tm)
			p.finishImport(j, statusDone, id, episodes, notes, "imported")
		case errors.Is(err, ErrDuplicate): // the same address exists under another name
			p.finishImport(j, statusDuplicate, 0, episodes, notes, "already in the catalog (same link)")
		default:
			p.fail(w, err)
			return
		}
	}
	p.catalog.Refresh(p.ctx)
}

// uploader is the sink as the store of images.
func (p *Pipeline) uploader() Uploader {
	if up, ok := p.sink.(Uploader); ok {
		return up
	}
	return noUploads{}
}

type noUploads struct{}

func (noUploads) Upload(context.Context, string, string) (string, error) {
	return "", errors.New("the sink cannot store images")
}

func (p *Pipeline) finishImport(j job, status string, id int64, episodes int, notes []string, msg string) {
	detail := strings.Join(append([]string{msg}, notes...), "; ")
	p.state.Update(j.w.Key(), func(e *Entry) { e.TitleID, e.Episodes = id, episodes })
	p.log.Infof("%s: %s (%s, %d episodes)", j.w.DisplayName(), msg, j.source, episodes)
	p.finish(j.w, status, detail, notes...)
}

// fetchImages downloads the images of a found title; a missing image only adds a note, the title is imported anyway.
func (p *Pipeline) fetchImages(j job) (notes []string) {
	switch j.source {
	case sourcePrehraj:
		for _, r := range j.recs {
			if err := prehraj.DownloadAssets(p.cfg.Dir, r); err != nil {
				notes = append(notes, fmt.Sprintf("images of %d: %v", r.ID, err))
			}
		}
	case sourceDAFilms:
		dir := filepath.Join(p.cfg.Dir, "posters")
		_ = os.MkdirAll(dir, 0o755)
		for _, id := range dafilms.PosterIDs(j.title) {
			dst := filepath.Join(dir, fmt.Sprintf("%d.jpg", id))
			if _, err := os.Stat(dst); err == nil {
				continue
			}
			p.dafMu.Lock()
			data, err := p.daf.Poster(id)
			p.dafMu.Unlock()
			if err == nil {
				err = os.WriteFile(dst, data, 0o644)
			}
			if err != nil {
				notes = append(notes, fmt.Sprintf("poster %d: %v", id, err))
			}
		}
	}
	return notes
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
