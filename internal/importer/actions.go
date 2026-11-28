package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"videosat/internal/db"
	"videosat/internal/importer/prehraj"
	"videosat/internal/model"
	"videosat/internal/tasks"
)

// The kinds of action on a title that run as tasks in the queue.
const (
	// TaskUpdate completes a title: what is missing from ČSFD and TMDB (director, description, year, original name, the score, the
	// names of episodes), then the images (the small ones made again from the snapshots, a sharp poster from TMDB or ČSFD). In this
	// order, so the poster is looked up with the links the metadata found.
	TaskUpdate = "update"
	TaskLinks  = "links" // check that the links still lead to a video

	// The kinds of older versions, in task lists written before: they run as an update (images, metadata) or fail with a word (the
	// switching of links to prehraj.to is a reimport now).
	TaskImages   = "images"
	TaskMetadata = "metadata"
	taskPrehraj  = "prehraj"
	// TaskReimport is not a kind of its own: a reimport is an import task (see EnqueueReimport); the name is what the actions ask for.
	TaskReimport = "reimport"
	// TaskSources is not a kind of its own either: it completes the titles that have grey episodes (known by name, without a recording)
	// with the recordings the search finds now; nothing that is there is replaced (see EnqueueFillMissing).
	TaskSources = "sources"
)

// TaskWorkers is how many tasks of a kind run at the same time. Links go through the request limit of the sites, so one at
// a time; the others talk to fast services.
type TaskWorkers struct{ Update, Links, Import int }

func (w TaskWorkers) orDefault() TaskWorkers {
	if w.Update <= 0 {
		w.Update = 2
	}
	if w.Links <= 0 {
		w.Links = 1
	}
	if w.Import <= 0 {
		w.Import = 4 // the stages work side by side: while one title waits for the request limit, another uploads its images
	}
	return w
}

// notes collects what went wrong while one task runs (a task may touch a title, its episodes and several services, so the
// helpers report into the context instead of returning an error each).
type notes struct {
	mu     sync.Mutex
	failed []string
	review []string
	skip   []string // what the owner accepted for this title: such a note is not reported again
}

type notesKey struct{}

func withNotes(ctx context.Context) (context.Context, *notes) {
	n := &notes{}
	return context.WithValue(ctx, notesKey{}, n), n
}

func noteFail(ctx context.Context, format string, args ...any) {
	if n, ok := ctx.Value(notesKey{}).(*notes); ok {
		n.mu.Lock()
		n.failed = append(n.failed, fmt.Sprintf(format, args...))
		n.mu.Unlock()
	}
}

func noteReview(ctx context.Context, format string, args ...any) {
	if n, ok := ctx.Value(notesKey{}).(*notes); ok {
		msg := fmt.Sprintf(format, args...)
		n.mu.Lock()
		if !slices.Contains(n.skip, msg) {
			n.review = append(n.review, msg)
		}
		n.mu.Unlock()
	}
}

// result is the outcome of a task: failed when anything failed, otherwise "review" when something needs a look.
func (n *notes) result() tasks.Result {
	n.mu.Lock()
	defer n.mu.Unlock()
	switch {
	case len(n.failed) > 0:
		return tasks.Result{Err: errors.New(strings.Join(n.failed, "; "))}
	case len(n.review) > 0:
		return tasks.Result{Review: strings.Join(n.review, "; ")}
	}
	return tasks.Result{}
}

// registerTasks sets the handlers of the actions and the number of workers of each.
func (s *Service) registerTasks(w TaskWorkers) {
	w = w.orDefault()
	s.tasks.Register(TaskUpdate, "Update", w.Update, s.taskHandler(TaskUpdate))
	s.tasks.Register(TaskLinks, "Check links", w.Links, s.taskHandler(TaskLinks))
	s.tasks.Register(TaskImport, "Import", w.Import, s.importHandler)
	// the kinds of older versions: a task of them that is still in the list becomes the action that replaced it (see convertOldTasks;
	// the handlers cover a task that is queued again later)
	s.tasks.Register(TaskImages, "Update", 1, s.taskHandler(TaskUpdate))
	s.tasks.Register(TaskMetadata, "Update", 1, s.taskHandler(TaskUpdate))
	s.tasks.Register(taskPrehraj, "Reimport", 1, func(ctx context.Context, t tasks.Task) tasks.Result {
		id, err := strconv.ParseInt(t.Key, 10, 64)
		if err != nil {
			return tasks.Result{Err: fmt.Errorf("bad title id %q", t.Key)}
		}
		if _, err := s.EnqueueReimport(ctx, []int64{id}); err != nil {
			return tasks.Result{Err: err}
		}
		return tasks.Result{} // the reimport is in the list now
	})
}

// convertOldTasks turns the tasks of the kinds of older versions into the actions that replaced them: "find on prehraj.to" into a
// reimport of the title, "update images" and "update metadata" into an update. A task that runs is left to its handler.
func (s *Service) convertOldTasks(ctx context.Context) {
	var updates []tasks.Item
	var reimport []int64
	var old []string
	for _, t := range s.tasks.List() {
		if t.Status == tasks.Running || (t.Kind != taskPrehraj && t.Kind != TaskImages && t.Kind != TaskMetadata) {
			continue
		}
		id, err := strconv.ParseInt(t.Key, 10, 64)
		if err != nil {
			continue
		}
		if t.Kind == taskPrehraj {
			reimport = append(reimport, id)
		} else {
			updates = append(updates, tasks.Item{Kind: TaskUpdate, Key: t.Key, Label: t.Label})
		}
		old = append(old, t.ID)
	}
	if len(old) == 0 {
		return
	}
	n := s.tasks.EnqueueAll(updates)
	r, err := s.EnqueueReimport(ctx, reimport)
	if err != nil {
		s.log.Warnf("converting the old tasks: %v", err)
	}
	s.tasks.Dismiss(old)
	s.log.Infof("old tasks: %d became updates and %d reimports", n, r)
}

// taskHandler runs one action on one title with the code of the rescan.
func (s *Service) taskHandler(kind string) tasks.Handler {
	return func(ctx context.Context, t tasks.Task) tasks.Result {
		id, err := strconv.ParseInt(t.Key, 10, 64)
		if err != nil {
			return tasks.Result{Err: fmt.Errorf("bad title id %q", t.Key)}
		}
		ctx, n := withNotes(ctx)
		n.skip = s.accepted.Of(noteKey(t.Key))
		if kind == TaskUpdate && s.p.tmdb.Load() == nil && !s.linkedToCSFD(ctx, id) {
			noteReview(ctx, "není nastavený klíč TMDB a titul není propojený s ČSFD: údaje se nedohledaly") // the images still are
		}
		s.runRescan(ctx, RescanOptions{TitleIDs: []int64{id}, Links: kind == TaskLinks, Images: kind == TaskUpdate, Metadata: kind == TaskUpdate})
		if ctx.Err() != nil {
			return tasks.Result{Err: ctx.Err()}
		}
		return n.result()
	}
}

// EnqueueTasks queues the given actions on the given titles (all titles when titleIDs is empty); it returns how many tasks
// were queued (a task that is queued or running already is not queued again).
func (s *Service) EnqueueTasks(ctx context.Context, kinds []string, titleIDs []int64) (int, error) {
	var plain []string // the kinds of older callers are an update now
	reimport, sources := false, false
	for _, k := range kinds {
		switch k {
		case TaskImages, TaskMetadata:
			k = TaskUpdate
		case TaskReimport, taskPrehraj:
			reimport = true
			continue
		case TaskSources:
			sources = true
			continue
		}
		if !slices.Contains(plain, k) {
			plain = append(plain, k)
		}
	}
	kinds = plain
	queued := 0
	if sources {
		n, err := s.EnqueueFillMissing(ctx, titleIDs)
		if err != nil {
			return n, err
		}
		queued = n
	}
	if reimport {
		ids := titleIDs
		if len(ids) == 0 {
			return 0, errors.New("a reimport needs the titles")
		}
		n, err := s.EnqueueReimport(ctx, ids)
		if err != nil {
			return n, err
		}
		queued = n
	}
	if len(kinds) == 0 {
		return queued, nil
	}
	all, err := s.p.sink.Catalog(ctx)
	if err != nil {
		return 0, err
	}
	var want map[int64]bool // a set instead of a search of the list for every title
	if len(titleIDs) > 0 {
		want = make(map[int64]bool, len(titleIDs))
		for _, id := range titleIDs {
			want[id] = true
		}
	}
	var items []tasks.Item
	for _, t := range all {
		if want != nil && !want[t.ID] {
			continue
		}
		for _, k := range kinds {
			items = append(items, tasks.Item{Kind: k, Key: strconv.FormatInt(t.ID, 10), Label: t.Name})
		}
	}
	return queued + s.tasks.EnqueueAll(items), nil
}

func containsID(ids []int64, id int64) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// TaskView is a task of the list as the administration shows it.
type TaskView struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Key     string `json:"key"`
	Name    string `json:"name"` // the name of the kind
	TitleID int64  `json:"title_id"`
	Label   string `json:"label"`
	Status  string `json:"status"` // queued | running | failed | review
	Detail  string `json:"detail,omitempty"`
	Done    int    `json:"done,omitempty"`    // progress of a running task
	Total   int    `json:"total,omitempty"`   // 0 = not known
	Created bool   `json:"created,omitempty"` // the import made the title: retrying or discarding the import deletes it
	// Reimport: the import searches a title of the catalog again and replaces its recordings
	Reimport bool `json:"reimport,omitempty"`
	// Series: the import is of a series (a recording is chosen for an episode)
	Series bool `json:"series,omitempty"`
	// Candidates are the recordings the owner may choose in the review (an import)
	Candidates []prehraj.Candidate `json:"candidates,omitempty"`
	// Notes are the findings of an import that needs a look, taken apart (the page shows a short line and the episodes on request)
	Notes []NoteView `json:"notes,omitempty"`
	// where to look at the title by hand: its pages on ČSFD and TMDB (when known) and the search on prehraj.to with its name
	CsfdURL   string `json:"csfd_url,omitempty"`
	TmdbURL   string `json:"tmdb_url,omitempty"`
	SearchURL string `json:"search_url,omitempty"`
	// what the title is filed under: its collections and tags (the wanted entry gives them until the title is in the catalog)
	Collections []string `json:"collections,omitempty"`
	Tags        []string `json:"tags,omitempty"`
}

// Tasks lists the tasks that wait, run or need a look; the successful ones are gone.
func (s *Service) Tasks() []TaskView {
	list := s.tasks.List()
	out := make([]TaskView, 0, len(list))
	for _, t := range list {
		id, _ := strconv.ParseInt(t.Key, 10, 64)
		if t.TitleID != 0 {
			id = t.TitleID
		}
		v := TaskView{ID: t.ID, Kind: t.Kind, Key: t.Key, Name: s.tasks.KindName(t.Kind), Label: t.Label, Status: t.Status, Detail: t.Detail, Done: t.Done, Total: t.Total}
		if t.Kind == TaskImport && t.Created && t.TitleID != 0 {
			if have, ok := s.catalogTitle(t.TitleID); ok && !have.Locked { // a locked title is not deleted, so the warning would be wrong
				v.Created = true
			}
		}
		name, series := t.Label, false
		if t.Kind == TaskImport { // an import is keyed by what is wanted: if the title is in the catalog already, the row links to it
			var w Wanted
			if json.Unmarshal(t.Payload, &w) == nil {
				name, series = w.DisplayName(), w.Kind == "series"
				v.Reimport, v.Series = w.Replace, series
				if len(t.Extra) > 0 && (t.Status == tasks.Review || t.Status == tasks.Failed) {
					_ = json.Unmarshal(t.Extra, &v.Candidates)
				}
				v.Tags = w.Tags
				if w.Collection != "" {
					v.Collections = strings.Split(w.Collection, ",")
					for i := range v.Collections {
						v.Collections[i] = strings.TrimSpace(v.Collections[i])
					}
				}
				switch {
				case csfdLink(w.Link):
					v.CsfdURL = w.Link
				case strings.Contains(strings.ToLower(w.Link), "themoviedb.org/"):
					v.TmdbURL = w.Link
				}
				if w.TMDB != 0 && v.TmdbURL == "" {
					v.TmdbURL = tmdbLink(series, w.TMDB)
				}
				if s.p.catalog != nil && t.TitleID == 0 {
					if have, ok := s.p.catalog.Lookup(w); ok {
						id = have.ID
					}
				}
			}
		}
		if have, ok := s.catalogTitle(id); ok { // the title that is in the catalog knows its own pages
			name, series = have.Name, have.Type == model.TypeSeries
			v.Tags, v.Collections = have.Tags, have.Collections
			if have.CsfdURL != nil && csfdLink(*have.CsfdURL) {
				v.CsfdURL = *have.CsfdURL
			}
			if have.TmdbID != nil {
				v.TmdbURL = tmdbLink(series, *have.TmdbID)
			}
		}
		v.TitleID = id
		if t.Kind == TaskImport && (t.Status == tasks.Review || t.Status == tasks.Failed) {
			if notes := parseNotes(t.Detail); worthTaking(notes) {
				v.Notes = notes
			}
		}
		if strings.TrimSpace(name) != "" {
			v.SearchURL = "https://prehraj.to/hledej/" + url.PathEscape(strings.TrimSpace(name))
		}
		out = append(out, v)
	}
	return out
}

// catalogTitle is the title of the catalog with the id (the copy that is refreshed from time to time).
func (s *Service) catalogTitle(id int64) (model.Title, bool) {
	if id == 0 || s.p == nil || s.p.catalog == nil {
		return model.Title{}, false
	}
	return s.p.catalog.ByID(id)
}

// RetryTasks queues the given tasks again. An import that made a title which was not accepted yet starts over: that title is
// deleted when the import runs (see importHandler).
func (s *Service) RetryTasks(ids []string) int { return s.tasks.Retry(ids) }

// DismissTasks removes the given tasks from the list and does nothing else (a title that is in the catalog stays as it is).
func (s *Service) DismissTasks(ids []string) int { return s.tasks.Dismiss(ids) }

// AcceptTasks is "it is fine as it is" for tasks that failed or need a look: they leave the list, and what the check of an import
// reported (missing episodes, episodes left out) is not reported again for that title. Nothing is locked: the title keeps getting
// updates.
func (s *Service) AcceptTasks(ids []string) int {
	for _, t := range s.tasks.List() {
		if t.Kind != TaskImport && t.Status == tasks.Review && slices.Contains(ids, t.ID) {
			// an update or a check of the links: what it noted for the title ("not found on TMDB") is not noted again
			if err := s.accepted.Add(noteKey(t.Key), strings.Split(t.Detail, "; ")); err != nil {
				s.log.Warnf("%s: what was accepted could not be saved: %v", t.Key, err)
			}
			continue
		}
		if t.Kind != TaskImport || (t.Status != tasks.Review && t.Status != tasks.Failed) || !slices.Contains(ids, t.ID) {
			continue
		}
		var w Wanted
		if json.Unmarshal(t.Payload, &w) != nil {
			continue
		}
		if err := s.accepted.Add(w.Key(), acceptedFromDetail(t.Detail)); err != nil {
			s.log.Warnf("%s: what was accepted could not be saved: %v", w.Key(), err)
		}
	}
	return s.tasks.Dismiss(ids)
}

// DiscardResult is what DiscardTasks did.
type DiscardResult struct {
	Removed int      // tasks that left the list
	Deleted []string // the titles that were deleted with their import
	Kept    []string // the titles an import made that were kept because they are locked
}

// DiscardTasks gives up the given imports: they leave the list, and a title an import made (and that was not accepted) is deleted
// with it, unless the owner locked it since. Other tasks only leave the list.
func (s *Service) DiscardTasks(ctx context.Context, ids []string) (DiscardResult, error) {
	var res DiscardResult
	for _, t := range s.tasks.List() {
		if !slices.Contains(ids, t.ID) || t.Status == tasks.Running {
			continue
		}
		if t.Kind == TaskImport && t.Created && t.TitleID != 0 {
			name, deleted, err := s.deleteMadeTitle(ctx, t.TitleID)
			if err != nil {
				return res, err
			}
			if deleted {
				res.Deleted = append(res.Deleted, name)
			} else if name != "" {
				res.Kept = append(res.Kept, name)
			}
		}
		res.Removed += s.tasks.Dismiss([]string{t.ID})
	}
	return res, nil
}

// TitleDeleter is implemented by a sink that can delete a title with what only it uses (StoreSink does).
type TitleDeleter interface {
	DeleteTitle(ctx context.Context, id int64) error
}

// deleteMadeTitle deletes a title an import made; a locked one stays (the owner took it over). name is "" when the title is gone already.
func (s *Service) deleteMadeTitle(ctx context.Context, id int64) (name string, deleted bool, err error) {
	t, err := s.p.sink.Get(ctx, id)
	if errors.Is(err, db.ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if t.Locked {
		return t.Name, false, nil
	}
	d, ok := s.p.sink.(TitleDeleter)
	if !ok {
		return t.Name, false, errors.New("this catalog cannot delete titles")
	}
	if err := d.DeleteTitle(ctx, id); err != nil && !errors.Is(err, db.ErrNotFound) {
		return t.Name, false, err
	}
	s.log.Infof("%q: deleted with its import", t.Name)
	s.p.catalog.Refresh(ctx)
	return t.Name, true, nil
}

// tasksPath is where the list of tasks is kept.
func tasksPath(dir string) string { return filepath.Join(dir, "tasks.json") }

// linkedToCSFD tells whether the title is linked to its page on ČSFD, so the metadata can be read without a TMDB key.
func (s *Service) linkedToCSFD(ctx context.Context, id int64) bool {
	t, err := s.p.sink.Get(ctx, id)
	return err == nil && t.CsfdURL != nil && csfdLink(*t.CsfdURL)
}

// TaskImport imports a wanted title: it searches the sources, fetches the images and puts the title into the catalog.
const TaskImport = "import"

// importHandler runs one import through the stages of the pipeline and waits for the result. A title that was imported
// disappears from the queue (it is in the catalog); one that was not found or failed stays with the reason. A title that was
// imported but needs a look (an unsure match, an image that failed) stays as "review" with what to check.
func (s *Service) importHandler(ctx context.Context, t tasks.Task) tasks.Result {
	var w Wanted
	if err := json.Unmarshal(t.Payload, &w); err != nil {
		return tasks.Result{Err: fmt.Errorf("bad description of the title: %w", err)}
	}
	w.normalize()
	if err := w.validate(); err != nil {
		return tasks.Result{Err: err}
	}
	if t.Created && t.TitleID != 0 { // the title an earlier run made was not accepted: the import starts over without it
		if name, deleted, err := s.deleteMadeTitle(ctx, t.TitleID); err != nil {
			return tasks.Result{Err: err}
		} else if deleted {
			s.log.Infof("%s: the import runs again, %q it made before was deleted", w.Key(), name)
		}
	}
	if have, ok := s.p.current(w); ok && have.Locked {
		return tasks.Result{} // the title is locked: it is neither searched nor changed, and leaves the queue
	}
	w.Accepted = s.accepted.Of(w.Key()) // what the owner ignored in an earlier review is not reported again
	// a second attempt searches again without the cache of the search pages
	run := s.runImport
	if run == nil {
		run = s.p.Run
	}
	out, ok := run(ctx, w, t.Attempts > 0)
	switch {
	case !ok:
		return tasks.Result{Err: errors.New("the title is being worked on already")}
	case ctx.Err() != nil:
		return tasks.Result{Err: ctx.Err()}
	}
	var extra json.RawMessage
	if len(out.Candidates) > 0 {
		extra, _ = json.Marshal(out.Candidates)
	}
	verb := "imported"
	if w.Replace {
		verb = "reimported"
	}
	switch {
	case out.Status == statusNotFound:
		return tasks.Result{Err: errors.New(out.Detail), Extra: extra}
	case out.Status == statusError:
		return tasks.Result{Err: errors.New(out.Detail), TitleID: out.TitleID, Created: out.Created, Extra: extra}
	case len(out.Notes) > 0:
		return tasks.Result{Review: verb + ", check: " + strings.Join(out.Notes, "; "), TitleID: out.TitleID, Created: out.Created, Extra: extra}
	}
	return tasks.Result{TitleID: out.TitleID}
}

// noteProgress shows what a title that is being imported is doing now as the detail of its task.
func (s *Service) noteProgress(w Wanted, status, detail string, done, total int) {
	text := status
	if detail != "" {
		text += ": " + detail
	}
	if total == 0 && done > 0 {
		text += fmt.Sprintf(" (%d found)", done)
	}
	s.tasks.Progress(tasks.ID(TaskImport, w.Key()), text, done, total)
}

// PrioritizeTasks moves the given tasks that wait (or are paused) before all the others; it returns how many.
func (s *Service) PrioritizeTasks(ids []string) int { return s.tasks.Prioritize(ids) }

// EnqueueImport queues the import of a title; it returns the title as stored (normalized) and false when the same title is
// waiting, running or paused already. A failed task of the same title is replaced.
func (s *Service) EnqueueImport(w Wanted) (Wanted, bool, error) {
	w.normalize()
	if err := w.validate(); err != nil {
		return Wanted{}, false, err
	}
	return w, s.tasks.EnqueueWith(TaskImport, w.Key(), w.DisplayName(), w), nil
}

// ImportYAML queues the titles of a YAML list (all or nothing when the list is invalid); it returns how many it had.
func (s *Service) ImportYAML(text string) (int, error) {
	list, err := parseWanted([]byte(text))
	if err != nil {
		return 0, err
	}
	for _, w := range list {
		if _, _, err := s.EnqueueImport(w); err != nil {
			return 0, err
		}
	}
	return len(list), nil
}

// WantedOf returns the description of a title in the queue (to edit it).
func (s *Service) WantedOf(key string) (Wanted, bool) {
	t, ok := s.tasks.Get(tasks.ID(TaskImport, key))
	if !ok {
		return Wanted{}, false
	}
	var w Wanted
	if json.Unmarshal(t.Payload, &w) != nil {
		return Wanted{}, false
	}
	return w, true
}

// MadeTitle is the name of the title the import with the key made and the owner did not accept yet ("" when none): saving an
// edited description runs the import again, and that deletes this title.
func (s *Service) MadeTitle(key string) string {
	t, ok := s.tasks.Get(tasks.ID(TaskImport, key))
	if !ok || !t.Created || t.TitleID == 0 {
		return ""
	}
	if have, ok := s.catalogTitle(t.TitleID); ok && !have.Locked {
		return have.Name
	}
	return ""
}

// ReplaceImport saves an edited description in place of the task with oldKey (the key changes with the name) and queues it
// again. It fails when the old task is being worked on.
func (s *Service) ReplaceImport(oldKey string, w Wanted) (Wanted, error) {
	w.normalize()
	if err := w.validate(); err != nil {
		return Wanted{}, err
	}
	var made tasks.Task // the title the old task made goes with the edited one, so its next run starts over without it
	if oldKey != "" {
		old, ok := s.tasks.Get(tasks.ID(TaskImport, oldKey))
		if ok && old.Status == tasks.Running {
			return Wanted{}, ErrBusy
		}
		if ok {
			made = old
		}
		s.tasks.Dismiss([]string{tasks.ID(TaskImport, oldKey)})
	}
	s.tasks.Dismiss([]string{tasks.ID(TaskImport, w.Key())}) // a task that failed (or waits) with the same key is replaced
	if !s.tasks.EnqueueWith(TaskImport, w.Key(), w.DisplayName(), w) {
		return Wanted{}, ErrBusy
	}
	if made.Created {
		s.tasks.SetTitle(tasks.ID(TaskImport, w.Key()), made.TitleID, true)
	}
	return w, nil
}

// ErrBusy means the title is being imported right now, so its task cannot be replaced.
var ErrBusy = errors.New("the title is being imported right now, try again in a moment")

// DismissImport removes the import of the title with the key from the queue (nothing else); it returns false when there is none
// or it is running.
func (s *Service) DismissImport(key string) bool {
	return s.DismissTasks([]string{tasks.ID(TaskImport, key)}) == 1
}

// RetryImports queues the given imports again (without keys all that failed, need a look or are paused); it returns how many.
func (s *Service) RetryImports(keys []string) int {
	var ids []string
	if len(keys) == 0 {
		for _, t := range s.tasks.List() {
			if t.Kind == TaskImport {
				ids = append(ids, t.ID)
			}
		}
	}
	for _, k := range keys {
		ids = append(ids, tasks.ID(TaskImport, k))
	}
	return s.tasks.Retry(ids)
}

// ExportYAML returns the titles that are in the queue (waiting, running, paused or failed) as YAML.
func (s *Service) ExportYAML() (string, error) {
	var list []Wanted
	for _, t := range s.tasks.List() {
		if t.Kind != TaskImport {
			continue
		}
		var w Wanted
		if json.Unmarshal(t.Payload, &w) == nil {
			list = append(list, w)
		}
	}
	return exportWanted(list)
}

// ImportView is a title in the queue of imports as the API shows it.
type ImportView struct {
	Wanted
	Key    string `json:"key"`
	Status string `json:"status"` // queued | running | paused | failed | review
	Detail string `json:"detail,omitempty"`
}

// ImportViews lists the imports that wait, run, were paused or failed.
func (s *Service) ImportViews() []ImportView {
	var out []ImportView
	for _, t := range s.tasks.List() {
		if t.Kind != TaskImport {
			continue
		}
		var w Wanted
		if json.Unmarshal(t.Payload, &w) != nil {
			continue
		}
		out = append(out, ImportView{Wanted: w, Key: w.Key(), Status: t.Status, Detail: t.Detail})
	}
	return out
}

// PauseTasks takes the given tasks that wait for their turn off the queue; RetryTasks (also) resumes them.
func (s *Service) PauseTasks(ids []string) int { return s.tasks.Pause(ids) }

// migrateWanted turns what the old wanted list in the database still holds into import tasks, once: a title that is in the
// catalog already is dropped, the rest is queued. Afterwards the old list is emptied. It waits for the catalog to be read, so
// a catalog that cannot be read postpones it to the next start.
func (s *Service) migrateWanted(ctx context.Context) {
	if s.legacy == nil {
		return
	}
	rows, err := s.legacy.ListWanted(ctx)
	if err != nil || len(rows) == 0 {
		return
	}
	s.p.catalog.Refresh(ctx)
	if _, errMsg := s.p.catalog.Status(); errMsg != "" {
		s.log.Warnf("old wanted list: the catalog cannot be read (%s), converting it at the next start", errMsg)
		return
	}
	queued := 0
	for _, r := range rows {
		var w Wanted
		if json.Unmarshal([]byte(r.Spec), &w) != nil || w.validate() != nil {
			continue
		}
		if _, exists := s.p.catalog.Lookup(w); exists {
			continue
		}
		if _, ok, err := s.EnqueueImport(w); err == nil && ok {
			queued++
		}
	}
	for _, r := range rows {
		_ = s.legacy.DeleteWanted(ctx, r.Key)
	}
	s.log.Infof("old wanted list: %d titles were not in the catalog yet and are queued as imports, the list is gone", queued)
}

// Attention counts what waits for the owner: the tasks that finished with something to look at ("ke kontrole") and those that failed.
// It is read by every page of the catalog (the badge on the icon of the administration), so the result is kept for a moment.
func (s *Service) Attention() (review, failed int) {
	s.attMu.Lock()
	defer s.attMu.Unlock()
	if time.Since(s.attAt) < 2*time.Second {
		return s.attReview, s.attFailed
	}
	for _, t := range s.tasks.List() {
		switch t.Status {
		case tasks.Review:
			review++
		case tasks.Failed:
			failed++
		}
	}
	s.attAt, s.attReview, s.attFailed = time.Now(), review, failed
	return review, failed
}

// noteKey is the key under which the notes of the actions on one title (key = its id) that the owner accepted are remembered.
func noteKey(titleKey string) string { return "note:" + titleKey }
