package importer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"videosat/internal/importer/csfd"
	"videosat/internal/importer/dafilms"
	"videosat/internal/importer/firecrawl"
	"videosat/internal/importer/prehraj"
	"videosat/internal/importer/serialzone"
	"videosat/internal/importer/titles"
	"videosat/internal/importer/tmdb"
	"videosat/internal/model"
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
	// fromPrehraj: the task is a fallback after prehraj.to had nothing (or was not usable), so DAFilms is the last place to look
	fromPrehraj bool
	cands       []prehraj.Candidate // what prehraj.to found close, kept for the review when DAFilms has nothing either
}

// job is a title that was found and waits for its images and for the import.
type job struct {
	w      Wanted
	title  titles.Title
	source string
	recs   []prehraj.Result // prehraj.to: the recordings whose snapshots become the images
	report string
	info   []string            // what was done by itself (for the log; not a note for the owner)
	cands  []prehraj.Candidate // recordings the owner may pick instead (shown in the review)
	// known, when set and the search asked for them (a series with a gap), gives the episode names a database knows: the ones without
	// a recording are kept in the title as grey episodes, as the evidence that they exist.
	known func() (map[prehraj.Episode]string, bool)
	// catalogSeasons is how many seasons with recordings the title of the catalog has (0: a new title): its shape wins over the
	// seasons of a database (see applyShow), as the owner may have put it together otherwise.
	catalogSeasons int
}

// Pipeline runs three stages concurrently: the searches (DAFilms, and the rate-limited prehraj.to), the download of the images
// with the conversion to GIFs, and the import into the API. A slow search of one title does not hold back the import of another.
// It is a service: titles are added with Enqueue at any time (also again, to complete what is missing).
type Pipeline struct {
	// OnProgress, when set, is told what a title being imported is doing now (searching, found, uploading…) and how far it is
	// (done of total; total 0 = not known).
	OnProgress func(w Wanted, status, detail string, done, total int)
	// Gate, when set, blocks while the importer should not work (a video is playing).
	Gate    func(ctx context.Context)
	cfg     Config
	log     *Log
	ph      *prehraj.Client
	sink    Sink
	catalog *CatalogView
	ctx     context.Context            // set by Start; the work of the stages ends with it
	langs   func(page string) []string // the audio languages of a recording (replaced in tests)
	csfd    csfdReader                 // the pages of ČSFD, for the entries made from a link to ČSFD
	sz      episodeLister              // SerialZone: the names of the episodes neither ČSFD nor TMDB list (nil: not asked)
	szMu    sync.Mutex
	szSeen  map[string]szAnswer              // the lists of SerialZone read (by slug): one search reads a page once
	tmdb    atomic.Pointer[tmdb.Client]      // nil: the directors are not looked up; replaceable while running (SetTMDBKey)
	enabled atomic.Bool                      // the switch of the importer (SetEnabled)
	fc      atomic.Pointer[firecrawl.Client] // nil: no web search for titles prehraj.to does not know (SetFirecrawlKey)
	// fcPaused is when the web search may be used again (unix seconds) after Firecrawl ran out of credits
	fcPaused atomic.Int64
	// fcBackoff is the last pause after a 429 of Firecrawl (nanoseconds); it doubles while Firecrawl keeps refusing, 0 after a success
	fcBackoff atomic.Int64
	fcMu      sync.Mutex
	fcSent    []time.Time // when the searches of Firecrawl in the last minute were sent

	waitMu   sync.Mutex
	waiters  map[string]chan Outcome // titles that Run waits for, by key
	inflight map[string]bool         // titles in the stages, by key: one title is worked on once at a time

	phMu      sync.Mutex // the line for the search on prehraj.to
	phWaiting []Wanted   // the titles waiting for it, in order
	phBusy    bool       // a title is being searched now

	dafQ chan task
	phQ  chan task
	jobs chan job

	pending sync.WaitGroup // entries that were enqueued and are not finished yet

	dafMu  sync.Mutex // the DAFilms index, its loading and its fetcher (not safe for concurrent use)
	daf    *dafilms.Index
	loadIx func(ctx context.Context) (*dafilms.Index, error)
}

func NewPipeline(cfg Config, sink Sink, log *Log) *Pipeline {
	ph := prehraj.NewClient(cfg.PrehrajDelay, filepath.Join(cfg.Dir, "cache"))
	ph.Logf = log.Printf
	ph.Debugf = log.Debugf
	p := &Pipeline{cfg: cfg, log: log, inflight: map[string]bool{}, ph: ph, sink: sink, catalog: NewCatalogView(sink), ctx: context.Background(), csfd: csfd.NewClient(), sz: serialzone.NewClient(),
		dafQ: make(chan task, 1024), phQ: make(chan task, 1024), jobs: make(chan job, 1024)}
	p.loadIx = func(ctx context.Context) (*dafilms.Index, error) {
		return dafilms.LoadIndex(dafilms.Options{Ctx: ctx, Dir: cfg.Dir, Delay: cfg.DAFilmsDelay, Progress: log.Printf})
	}
	p.ph.Web = p.webPages // the web search finds what the search of the site does not list (works only with a key of Firecrawl)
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

// enqueue puts a title to the stages; false when it is being worked on already. fresh ignores the cache of the search pages.
func (p *Pipeline) enqueue(w Wanted, fresh bool) bool {
	p.waitMu.Lock()
	if p.inflight[w.Key()] {
		p.waitMu.Unlock()
		return false
	}
	p.inflight[w.Key()] = true
	p.waitMu.Unlock()
	p.pending.Add(1)
	p.route(task{w: w, fresh: fresh})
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
		p.log.Debugf("%s: not on prehraj.to, and the source is %q only: DAFilms is not tried", t.w.DisplayName(), t.w.source())
		return false
	}
	p.log.Debugf("%s: not on prehraj.to, trying DAFilms", t.w.DisplayName())
	p.set(t.w, statusQueued, "waits for DAFilms")
	t.fromPrehraj = true
	p.dafQ <- t
	return true
}

func (p *Pipeline) toPrehraj(t task) {
	p.phMu.Lock()
	p.phWaiting = append(p.phWaiting, t.w)
	p.tellWaiting()
	p.phMu.Unlock()
	p.phQ <- t
}

// tellWaiting tells every title that waits for the search on prehraj.to its place in the line (the one being searched is before all
// of them); the caller holds phMu.
func (p *Pipeline) tellWaiting() {
	for i, w := range p.phWaiting {
		before := i
		if p.phBusy {
			before++
		}
		switch before {
		case 0:
			p.set(w, statusQueued, "next for the search on prehraj.to")
		default:
			p.set(w, statusQueued, fmt.Sprintf("waits for the search on prehraj.to, %d before it", before))
		}
	}
}

// phTaken is called when the search stage takes a title: it is no longer waiting, and the places of the others move up.
func (p *Pipeline) phTaken(w Wanted) {
	p.phMu.Lock()
	defer p.phMu.Unlock()
	for i, x := range p.phWaiting {
		if x.Key() == w.Key() {
			p.phWaiting = append(p.phWaiting[:i], p.phWaiting[i+1:]...)
			break
		}
	}
	p.phBusy = true
	p.tellWaiting()
}

// phIdle is called when the search stage has finished a title.
func (p *Pipeline) phIdle() {
	p.phMu.Lock()
	p.phBusy = false
	p.tellWaiting()
	p.phMu.Unlock()
}

// What a title in the stages is doing (a progress note of its task) and how its work ended.
const (
	statusQueued    = "queued"    // waiting for its turn
	statusSearching = "searching" // looking for it
	statusFound     = "found"     // chosen, waiting for the download and import
	statusUploading = "uploading" // images are being fetched and the title is being sent
	statusDone      = "done"      // in the catalog
	statusDuplicate = "duplicate" // the catalog already had it (kept for the tasks of older versions)
	statusNotFound  = "not_found"
	statusError     = "error"
)

// Outcome is how the work on one title ended.
type Outcome struct {
	Status   string   // done | duplicate | not_found | error
	Detail   string   // what happened, with the notes
	Notes    []string // what needs a look even though the title was imported (an unsure match, an image that failed)
	TitleID  int64
	Episodes int
	Created  bool // the import made the title (it was not in the catalog before)
	// Candidates are recordings the owner may pick instead of the chosen one (or at all, when nothing was taken)
	Candidates []prehraj.Candidate
}

// Run puts a title to the queue of the stages and waits until it is finished; ok is false when the title is being worked on
// already. fresh ignores the cache of the search pages (a second attempt).
func (p *Pipeline) Run(ctx context.Context, w Wanted, fresh bool) (out Outcome, ok bool) {
	ch := p.watch(w.Key())
	if !p.enqueue(w, fresh) {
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

// set tells what a title being imported is doing now (searching, found, uploading…).
func (p *Pipeline) set(w Wanted, status, detail string) { p.progress(w, status, detail, 0, 0) }

// progress tells what a title is doing and how far it is.
func (p *Pipeline) progress(w Wanted, status, detail string, done, total int) {
	if p.OnProgress != nil {
		p.OnProgress(w, status, detail, done, total)
	}
}

// watch returns the channel the outcome of the title is sent to (what Run waits on; tests that drive a stage by hand use it too).
func (p *Pipeline) watch(key string) chan Outcome {
	ch := make(chan Outcome, 1)
	p.waitMu.Lock()
	if p.waiters == nil {
		p.waiters = map[string]chan Outcome{}
	}
	p.waiters[key] = ch
	p.waitMu.Unlock()
	return ch
}

// finish ends the work on a title. Every enqueued title is finished once: a second call (a crash after the end) does nothing.
func (p *Pipeline) finish(w Wanted, out Outcome) {
	p.waitMu.Lock()
	if !p.inflight[w.Key()] {
		p.waitMu.Unlock()
		return
	}
	delete(p.inflight, w.Key())
	ch := p.waiters[w.Key()]
	delete(p.waiters, w.Key())
	p.waitMu.Unlock()
	p.pending.Done()
	if ch != nil {
		ch <- out
	}
}

func (p *Pipeline) fail(w Wanted, err error) {
	p.log.Errorf("%s: %v", w.DisplayName(), err)
	p.finish(w, Outcome{Status: statusError, Detail: err.Error()})
}

func (p *Pipeline) notFound(w Wanted, detail string) {
	p.finish(w, Outcome{Status: statusNotFound, Detail: detail})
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
		case ok && !sameTitle(w, found):
			p.log.Debugf("%s: DAFilms has %q (%s), but the kind, the year or the length does not agree", w.DisplayName(), found.Name, found.Type)
		case !ok:
			p.log.Debugf("%s: not in the DAFilms Junior catalog", w.DisplayName())
		}
		switch {
		case ok && sameTitle(w, found):
			found.Tags = uniqueStrings(append(found.Tags, w.Tags...))
			found.Collection = w.Collection
			p.set(w, statusFound, "DAFilms")
			p.jobs <- job{w: w, title: found, source: sourceDAFilms}
		case w.source() == sourceDAFilms:
			p.notFound(w, "not in the DAFilms Junior catalog")
		case t.fromPrehraj:
			p.finish(w, Outcome{Status: statusNotFound, Detail: "not on prehraj.to and not in the DAFilms Junior catalog", Candidates: t.cands})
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
		select {
		case <-ctx.Done():
			return
		case t = <-p.phQ:
		}
		p.phTaken(t.w)
		p.wait(ctx)
		if robots != nil {
			if !p.fallbackToDAFilms(t) {
				p.fail(t.w, robots)
			}
			p.phIdle()
			continue
		}
		p.searchPrehraj(t)
		p.phIdle()
	}
}

func (p *Pipeline) searchPrehraj(t task) {
	w := t.w
	p.set(w, statusSearching, "prehraj.to")
	p.log.Infof("prehraj.to: searching %s %q", w.Kind, w.DisplayName())
	p.fillYardstick(&w)
	var f *prehraj.Found
	var err error
	var known func() (map[prehraj.Episode]string, bool)
	p.withPrehraj(t.fresh, func(c *prehraj.Client) {
		if w.Kind == "series" {
			var once sync.Once
			var names map[prehraj.Episode]string
			var asked bool
			w.EpNamesFn = func() map[prehraj.Episode]string {
				once.Do(func() { asked = true; names = p.episodeNames(w) })
				return names
			}
			known = func() (map[prehraj.Episode]string, bool) { return names, asked }
			w.Progress = func(detail string, done, total int) { p.progress(w, statusSearching, detail, done, total) }
			f, err = prehraj.Series(c, w.Want)
		} else {
			f, err = prehraj.Film(c, w.Want)
		}
	})
	if err != nil {
		p.log.Warnf("%s: %v", w.DisplayName(), err)
		var nf *prehraj.NotFoundError
		if errors.As(err, &nf) {
			t.cands = nf.Candidates
		}
		if len(t.cands) == 0 && p.fallbackToDAFilms(t) { // a recording that came close is worth a look before another site
			return
		}
		p.finish(w, Outcome{Status: statusNotFound, Detail: err.Error() + p.suggest(w), Candidates: t.cands})
		return
	}
	if len(f.Recordings) > 0 && f.Title.Meta != nil { // the audio tags of the one chosen recording (the first episode of a series)
		if n := p.audioNote(w.Want, f.Recordings[0]); n != "" {
			f.Title.Meta.Review = append(f.Title.Meta.Review, n)
		}
	}
	p.set(w, statusFound, "prehraj.to")
	p.jobs <- job{w: w, title: f.Title, source: sourcePrehraj, recs: f.Recordings, report: f.Report, cands: f.Candidates, known: known}
}

// withPrehraj runs fn with the prehraj.to client; fresh ignores the cache of the pages for this one use. The client is safe for
// concurrent use and keeps one budget for all its users, so a check of the links does not wait for the search of a series.
func (p *Pipeline) withPrehraj(fresh bool, fn func(c *prehraj.Client)) {
	fn(p.ph.WithRefresh(fresh))
}

// importJob saves the result to disk, downloads the images and sends the title to the API (a title that is already there is
// completed instead: only what it lacks is added; a locked one is left alone before anything is downloaded).
func (p *Pipeline) importJob(j job) {
	defer func() { // a crash on one title must not take the server down: the title fails, the stages go on
		if r := recover(); r != nil {
			p.fail(j.w, fmt.Errorf("the import crashed: %v", r))
		}
	}()
	w := j.w
	p.set(w, statusUploading, j.source)
	have, exists := p.current(w)
	switch {
	case exists:
		p.log.Debugf("%s: found on %s, in the catalog as #%d %q (locked %v, reimport %v)", w.DisplayName(), j.source, have.ID, have.Name, have.Locked, w.Replace)
	default:
		p.log.Debugf("%s: found on %s, not in the catalog: a new title", w.DisplayName(), j.source)
	}
	if exists && have.Locked { // locked by the owner: the import adds nothing and reports nothing
		p.finishImport(j, statusDone, have.ID, 0, false, nil, "the title is locked, left as it is")
		return
	}
	slug := prehraj.Slug(w.DisplayName())
	if err := titles.WriteJSON(filepath.Join(p.cfg.Dir, "titles", slug+".json"), j.title); err != nil {
		p.fail(w, err)
		return
	}
	if j.report != "" {
		_ = os.MkdirAll(filepath.Join(p.cfg.Dir, "reports"), 0o755)
		_ = os.WriteFile(filepath.Join(p.cfg.Dir, "reports", slug+".md"), []byte(j.report), 0o644)
	}
	if exists && have.Type == model.TypeSeries {
		j.catalogSeasons = seasonsWithRecordings(have)
	}
	tm := p.lookupDirector(w, &j.title)
	p.checkAgainstCSFD(&j)
	p.checkAgainstTMDB(&j, tm)
	var notes []string
	if exists && !w.Replace { // only what the title can take is worth downloading (a reimport takes the new recordings whole)
		before := episodeCount(j.title)
		notes = append(notes, keepWhatFits(&j, have)...)
		p.log.Debugf("%s: %d of %d found episodes can add something to the title (images or a new episode)", w.DisplayName(), episodeCount(j.title), before)
	}
	p.fillResolutions(&j)
	notes = append(notes, p.fetchImages(j)...)
	notes = append(notes, p.useTMDBDetails(&j, tm)...)
	if j.title.Meta != nil {
		notes = append(notes, j.title.Meta.Review...)
	}
	notes = append(notes, expectNotes(j)...) // how complete the series is, when a database said how many episodes it has
	if exists {                              // the missing episodes the title has are no news
		notes = withoutWhatTheTitleHas(notes, have)
	}
	img := NewImages(p.ctx, p.uploader(), filepath.Join(p.cfg.Dir, "posters"))
	defer p.dropUnused(img)
	defer p.catalog.Refresh(p.ctx)
	if exists && w.Replace {
		p.replaceExisting(j, have, img, tm, notes)
		return
	}
	if exists {
		p.fillExisting(j, have, img, tm, notes, "")
		return
	}
	id, err := p.sink.Create(p.ctx, j.title, img)
	if msg := img.Errors(); msg != "" {
		notes = append(notes, msg)
	}
	var dup *DuplicateError
	switch {
	case err == nil:
		p.rememberTMDB(id, tm)
		p.rememberSpec(id, w, true)
		p.finishImport(j, statusDone, id, episodeCount(j.title), true, notes, "imported")
	case errors.As(err, &dup) && dup.ID != 0: // the same recording is in the catalog under another name: that title is completed
		other, gerr := p.sink.Get(p.ctx, dup.ID)
		switch {
		case gerr != nil:
			p.fail(w, fmt.Errorf("%v (%v)", err, gerr))
		case other.Type != j.title.Type:
			p.finishImport(j, statusError, dup.ID, 0, false, notes, fmt.Sprintf("the link is already used by %q, which is not a %s", dup.Name, j.title.Type))
		case other.Locked:
			p.finishImport(j, statusDone, dup.ID, 0, false, append(notes, fmt.Sprintf("the link is already the one of %q (locked, left as it is)", other.Name)), "already in the catalog")
		default:
			notes = append(notes, keepWhatFits(&j, other)...)
			p.fillExisting(j, other, img, tm, notes, fmt.Sprintf("the link is already the one of %q: that title was completed", other.Name))
		}
	case errors.Is(err, ErrDuplicate):
		p.finishImport(j, statusError, 0, 0, false, notes, "already in the catalog (same link)")
	default:
		p.fail(w, err)
	}
}

// current is the title of the catalog that corresponds to the wanted one, as it is stored now (the copy of the catalog view may be
// a few seconds old, the lock must not be).
func (p *Pipeline) current(w Wanted) (model.Title, bool) {
	if w.TitleID != 0 { // a reimport names its title
		if t, err := p.sink.Get(p.ctx, w.TitleID); err == nil {
			return t, true
		}
		return model.Title{}, false
	}
	have, ok := p.catalog.Lookup(w)
	if !ok {
		return model.Title{}, false
	}
	if fresh, err := p.sink.Get(p.ctx, have.ID); err == nil {
		return fresh, true
	}
	return have, true
}

// fillExisting completes a title of the catalog with the found one. why, when set, is a note for the owner (the title was matched
// in a way that is worth a look).
func (p *Pipeline) fillExisting(j job, have model.Title, img *Images, tm tmdb.Result, notes []string, why string) {
	if why != "" {
		notes = append([]string{why}, notes...)
	}
	added, err := p.sink.Fill(p.ctx, have, j.title, img)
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
	p.rememberSpec(have.ID, j.w, false)
	p.finishImport(j, status, have.ID, episodeCount(j.title), false, notes, msg)
}

// Replacer is implemented by a sink that can put new recordings into a title of the catalog (StoreSink does), for a reimport.
type Replacer interface {
	// Replace returns the images it replaced without deleting them: they stay with the snapshot of the title until the reimport cannot be
	// undone any more.
	Replace(ctx context.Context, id int64, found titles.Title, img *Images) (changed, notes, dropped []string, err error)
}

// replaceExisting puts what a reimport found into the title: the links, the images made from the recordings and the length of the
// recordings; what the owner set (the name, the tags, a wide poster, the description) stays. Episodes the search did not find stay too,
// and are listed.
func (p *Pipeline) replaceExisting(j job, have model.Title, img *Images, tm tmdb.Result, notes []string) {
	r, ok := p.sink.(Replacer)
	if !ok {
		p.fail(j.w, errors.New("this catalog cannot replace the content of a title"))
		return
	}
	p.pruneSnapshots()
	if err := p.takeSnapshot(have); err != nil {
		p.log.Warnf("%s: the snapshot before the reimport: %v (it cannot be undone)", j.w.DisplayName(), err)
	}
	changed, more, dropped, err := r.Replace(p.ctx, have.ID, j.title, img)
	p.keepDropped(have.ID, dropped)
	notes = append(notes, more...)
	if msg := img.Errors(); msg != "" {
		notes = append(notes, msg)
	}
	status := statusDone
	if err != nil {
		status = statusError
		notes = append(notes, err.Error())
	}
	msg := "nothing changed"
	if len(changed) > 0 {
		msg = "reimported: " + strings.Join(changed, ", ")
	}
	p.rememberTMDB(have.ID, tm)
	if err == nil {
		p.rememberSpec(have.ID, j.w, true)
	}
	p.finishImport(j, status, have.ID, episodeCount(j.title), false, notes, msg)
}

// SpecStore is implemented by a sink that keeps the description of the import a title came from (StoreSink does).
type SpecStore interface {
	SetImportSpec(ctx context.Context, id int64, spec string) error
	ImportSpec(ctx context.Context, id int64) (string, error)
}

// rememberSpec keeps the description of the import with the title, so a reimport searches the same way. replace: also when the title
// has one already (a new import or a reimport); otherwise only when it has none.
func (p *Pipeline) rememberSpec(id int64, w Wanted, replace bool) {
	st, ok := p.sink.(SpecStore)
	if !ok || id == 0 {
		return
	}
	if !replace {
		if cur, err := st.ImportSpec(p.ctx, id); err != nil || cur != "" {
			return
		}
	}
	if err := st.SetImportSpec(p.ctx, id, w.spec()); err != nil {
		p.log.Warnf("%s: the description of the import was not kept: %v", w.DisplayName(), err)
	}
}

func episodeCount(t titles.Title) int {
	n := 0
	for _, s := range t.Seasons {
		n += len(s.Episodes)
	}
	return n
}

// dropUnused removes the uploaded images nothing uses (see StoreSink.DropUnused).
func (p *Pipeline) dropUnused(img *Images) {
	if d, ok := p.sink.(interface {
		DropUnused(context.Context, *Images)
	}); ok {
		d.DropUnused(p.ctx, img)
	}
}

// fillResolutions reads the pages of the recordings that are about to be stored and notes the height of their pictures (the pages have no
// request limit of their own; nothing is noted for a page that cannot be read).
func (p *Pipeline) fillResolutions(j *job) {
	if j.source != sourcePrehraj {
		return
	}
	read := func(u string) *int {
		var h int
		p.withPrehraj(false, func(c *prehraj.Client) { h = c.Height(u) })
		if h > 0 {
			return &h
		}
		return nil
	}
	if j.title.URL != "" && j.title.Resolution == nil {
		j.title.Resolution = read(j.title.URL)
	}
	n := 0
	for si := range j.title.Seasons {
		for ei := range j.title.Seasons[si].Episodes {
			e := &j.title.Seasons[si].Episodes[ei]
			if e.URL != "" && e.Resolution == nil {
				if e.Resolution = read(e.URL); e.Resolution != nil {
					n++
				}
			}
		}
	}
	if n > 0 {
		p.log.Debugf("%s: the resolution of %d recordings read from their pages", j.w.DisplayName(), n)
	}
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

func (p *Pipeline) finishImport(j job, status string, id int64, episodes int, created bool, notes []string, msg string) {
	detail := strings.Join(append([]string{msg}, notes...), "; ")
	p.log.Infof("%s: %s (%s, %d episodes)", j.w.DisplayName(), msg, j.source, episodes)
	p.keepKnownEpisodes(j, id)
	p.finish(j.w, Outcome{Status: status, Detail: detail, Notes: notes, TitleID: id, Episodes: episodes, Created: created, Candidates: j.cands})
}

// KnownEpisodeSink keeps the episodes that are known by name only (no recording yet) in a title, as grey episodes.
type KnownEpisodeSink interface {
	AddKnown(ctx context.Context, id int64, names map[prehraj.Episode]string) (int, error)
}

// keepKnownEpisodes adds to the series the episodes a database knows (ČSFD) and the search did not find a recording of, so the catalog
// shows that they exist and the search for sources can fill them in later. It does nothing when the search had no gap to look into.
func (p *Pipeline) keepKnownEpisodes(j job, id int64) {
	ks, ok := p.sink.(KnownEpisodeSink)
	if !ok || j.known == nil || id == 0 || j.w.Kind != "series" {
		return
	}
	names, asked := j.known()
	if !asked || len(names) == 0 {
		return
	}
	if n, err := ks.AddKnown(p.ctx, id, names); err != nil {
		p.log.Warnf("%s: episodes without a source: %v", j.w.DisplayName(), err)
	} else if n > 0 {
		p.log.Infof("%s: %d episodes known by name only kept as grey episodes", j.w.DisplayName(), n)
	}
}

// fetchImages downloads the images of a found title; a missing image only adds a note, the title is imported anyway.
func (p *Pipeline) fetchImages(j job) (notes []string) {
	switch j.source {
	case sourcePrehraj:
		for i, r := range j.recs {
			if len(j.recs) > 1 {
				p.progress(j.w, statusUploading, fmt.Sprintf("images %d/%d", i+1, len(j.recs)), i, len(j.recs))
			}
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

// suggest asks the web search of Firecrawl for pages of the title on prehraj.to when prehraj.to itself found nothing: the addresses
// are for the owner to look at (they end in the note of the task), nothing is imported from them. "" without a key or a result.
func (p *Pipeline) suggest(w Wanted) string {
	c := p.fc.Load()
	if c == nil || time.Now().Unix() < p.fcPaused.Load() || !p.webSlot() {
		return ""
	}
	found, err := c.Search(p.ctx, strings.TrimSpace(w.DisplayName()), 8, prehrajHosts...)
	if err != nil {
		p.log.Warnf("%s: web search: %v", w.DisplayName(), err)
		return ""
	}
	found = firecrawl.OnHost(found, prehrajHosts...)
	if len(found) == 0 {
		return ""
	}
	var urls []string
	for _, r := range found[:min(3, len(found))] {
		urls = append(urls, r.URL)
	}
	p.log.Infof("%s: the web search found %d pages on prehraj.to", w.DisplayName(), len(found))
	return "; web search: " + strings.Join(urls, " ")
}

// Firecrawl allows 10 searches a minute on its free plan (docs.firecrawl.dev/rate-limits); the importer keeps one below that, and
// does not wait for a slot longer than webSlotWait (the search of prehraj.to is the other way).
const (
	webPerMinute = 9
	webSlotWait  = 10 * time.Second
)

// webSlot takes a slot of the request limit of Firecrawl, waiting a little when the next one is near; false when it is not near.
func (p *Pipeline) webSlot() bool {
	for {
		p.fcMu.Lock()
		now := time.Now()
		keep := p.fcSent[:0]
		for _, t := range p.fcSent {
			if now.Sub(t) < time.Minute {
				keep = append(keep, t)
			}
		}
		p.fcSent = keep
		if len(p.fcSent) < webPerMinute {
			p.fcSent = append(p.fcSent, now)
			p.fcMu.Unlock()
			return true
		}
		wait := p.fcSent[len(p.fcSent)-webPerMinute].Add(time.Minute).Sub(now)
		p.fcMu.Unlock()
		if wait > webSlotWait {
			return false
		}
		select {
		case <-time.After(wait):
		case <-p.ctx.Done():
			return false
		}
	}
}

// webPause is how long the web search is left alone after Firecrawl said the credits are gone.
const webPause = 6 * time.Hour

// prehrajHosts are the sites the web search is limited to.
var prehrajHosts = []string{"prehraj.to", "prehrajto.cz"}

// webPages are the pages on prehraj.to that the web search (Firecrawl) finds for a query; none without a key.
func (p *Pipeline) webPages(query string) []string {
	c := p.fc.Load()
	if c == nil {
		return nil
	}
	if until := p.fcPaused.Load(); time.Now().Unix() < until {
		p.log.Debugf("web search %q: left out, Firecrawl is paused until %s", query, time.Unix(until, 0).Format("15:04:05"))
		return nil
	}
	if !p.webSlot() {
		p.log.Debugf("web search %q: left out, the request limit of Firecrawl is used up for now", query)
		return nil
	}
	found, err := c.Search(p.ctx, query, 8, prehrajHosts...)
	var limited *firecrawl.RateLimitError
	switch {
	case errors.Is(err, firecrawl.ErrNoCredits):
		p.fcPaused.Store(time.Now().Add(webPause).Unix())
		p.log.Warnf("web search: Firecrawl has no credits left, not used for %v", webPause)
		return nil
	case errors.As(err, &limited):
		// Firecrawl has a request limit of its own: wait what it says, or longer and longer while it keeps refusing (up to 10 min)
		wait := time.Duration(p.fcBackoff.Load())
		wait = min(max(2*wait, 30*time.Second), 10*time.Minute)
		p.fcBackoff.Store(int64(wait))
		wait = max(wait, limited.RetryAfter)
		p.fcPaused.Store(time.Now().Add(wait).Unix())
		p.log.Warnf("web search: Firecrawl asks to slow down, not used for %v (the search goes on on prehraj.to)", wait.Round(time.Second))
		return nil
	case err != nil:
		p.log.Warnf("web search %q: %v", query, err)
		return nil
	}
	p.fcBackoff.Store(0)
	var out []string
	for _, r := range firecrawl.OnHost(found, prehrajHosts...) {
		out = append(out, r.URL)
	}
	p.log.Debugf("web search %q: %d pages on prehraj.to %q", query, len(out), out)
	return out
}

// episodeNames are the names of the episodes ČSFD lists for a series made from a ČSFD link (nil without one): the missing episodes
// are looked up by them. It reads the page of the series and of its seasons.
func (p *Pipeline) episodeNames(w Wanted) map[prehraj.Episode]string {
	if w.Kind != "series" {
		return nil
	}
	if names := p.episodeNamesCSFD(w); len(names) > 0 {
		return names
	}
	if names := p.episodeNamesTMDB(w); len(names) > 0 { // ČSFD lists no episodes of some series (Ferda Mravenec): TMDB may
		return names
	}
	return p.episodeNamesSerialZone(w)
}

// episodeNamesSerialZone reads the names of the episodes on SerialZone, from the page made of the name of the series (the title in the
// catalog, then the name searched for); the year tells another series of the name.
func (p *Pipeline) episodeNamesSerialZone(w Wanted) map[prehraj.Episode]string {
	list, ok := p.serialZoneList(w)
	if !ok {
		return nil
	}
	out := map[prehraj.Episode]string{}
	for _, e := range list.Episodes {
		out[prehraj.Episode{Season: e.Season, Number: e.Number}] = e.Name
	}
	p.log.Debugf("%s: %d names of episodes from SerialZone", w.DisplayName(), len(out))
	return out
}

type szAnswer struct {
	list serialzone.List
	ok   bool
}

// serialZoneList reads the list of episodes of the series on SerialZone, from the page made of its name (the title in the catalog, then
// the name searched for); the year tells another series of the name. A page is read once per run of the importer.
func (p *Pipeline) serialZoneList(w Wanted) (serialzone.List, bool) {
	if p.sz == nil {
		return serialzone.List{}, false
	}
	for _, name := range []string{w.DisplayName(), w.Name} {
		slug := prehraj.Slug(name)
		if slug == "" {
			continue
		}
		key := slug + "|" + strconv.Itoa(w.Year)
		p.szMu.Lock()
		a, seen := p.szSeen[key]
		p.szMu.Unlock()
		if !seen {
			list, err := p.sz.Episodes(p.ctx, slug, w.Year)
			if err != nil && !errors.Is(err, serialzone.ErrNotFound) {
				p.log.Warnf("episodes of %q on SerialZone: %v", w.DisplayName(), err)
			}
			a = szAnswer{list, err == nil}
			p.szMu.Lock()
			if p.szSeen == nil {
				p.szSeen = map[string]szAnswer{}
			}
			p.szSeen[key] = a
			p.szMu.Unlock()
		}
		if a.ok {
			return a.list, true
		}
	}
	return serialzone.List{}, false
}

// episodeNamesTMDB reads the Czech names of the episodes of all seasons on TMDB (the id of the entry, or the one its names find).
func (p *Pipeline) episodeNamesTMDB(w Wanted) map[prehraj.Episode]string {
	client := p.tmdb.Load()
	if client == nil {
		return nil
	}
	id := w.TMDB
	if id == 0 {
		found, err := client.MatchID(p.ctx, tmdb.Query{Series: true, Names: append([]string{w.Name}, w.Aka...), Year: w.Year})
		if err != nil {
			return nil
		}
		id = found
	}
	seasons, err := client.Seasons(p.ctx, id)
	if err != nil {
		p.log.Warnf("episodes of %q on TMDB: %v", w.DisplayName(), err)
		return nil
	}
	out := map[prehraj.Episode]string{}
	for sn := range seasons {
		eps, err := client.SeasonEpisodes(p.ctx, id, sn)
		if err != nil {
			continue
		}
		for n, e := range eps {
			out[prehraj.Episode{Season: sn, Number: n}] = e.Name
		}
	}
	p.log.Debugf("%s: %d names of episodes from TMDB", w.DisplayName(), len(out))
	return out
}

// episodeNamesCSFD reads the names of the episodes on the page of the series on ČSFD and the pages of its seasons.
func (p *Pipeline) episodeNamesCSFD(w Wanted) map[prehraj.Episode]string {
	if !csfdLink(w.Link) || p.csfd == nil {
		return nil
	}
	show, err := p.csfd.Title(p.ctx, w.Link)
	if err != nil {
		p.log.Warnf("episodes of %q on ČSFD: %v", w.DisplayName(), err)
		return nil
	}
	out := map[prehraj.Episode]string{}
	for _, e := range show.Episodes {
		out[prehraj.Episode{Season: max(e.Season, 1), Number: e.Number}] = e.Name
	}
	for _, se := range show.Seasons {
		eps, err := p.csfd.Season(p.ctx, se.URL)
		if err != nil {
			p.log.Warnf("season %d of %q on ČSFD: %v", se.Number, w.DisplayName(), err)
			continue
		}
		for _, e := range eps {
			season := e.Season
			if season == 0 {
				season = se.Number
			}
			out[prehraj.Episode{Season: season, Number: e.Number}] = e.Name
		}
	}
	return out
}
