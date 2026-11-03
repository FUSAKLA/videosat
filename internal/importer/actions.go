package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"katalog/internal/tasks"
)

// The kinds of action on a title that run as tasks in the queue.
const (
	TaskImages   = "images"   // renew the small images from the snapshots and replace the poster by the picture of TMDB
	TaskMetadata = "metadata" // look up what is missing (director, description, year, original name, the score) on TMDB
	TaskLinks    = "links"    // check that the links still lead to a video
)

// TaskWorkers is how many tasks of a kind run at the same time. Links go through the request limit of the sites, so one at
// a time; the others talk to fast services.
type TaskWorkers struct{ Images, Metadata, Links, Prehraj, Import int }

func (w TaskWorkers) orDefault() TaskWorkers {
	if w.Images <= 0 {
		w.Images = 2
	}
	if w.Metadata <= 0 {
		w.Metadata = 2
	}
	if w.Links <= 0 {
		w.Links = 1
	}
	if w.Prehraj <= 0 {
		w.Prehraj = 1 // every search goes through the request limit of prehraj.to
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
		n.mu.Lock()
		n.review = append(n.review, fmt.Sprintf(format, args...))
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
	s.tasks.Register(TaskImages, "Update images", w.Images, s.taskHandler(TaskImages))
	s.tasks.Register(TaskMetadata, "Update metadata", w.Metadata, s.taskHandler(TaskMetadata))
	s.tasks.Register(TaskLinks, "Check links", w.Links, s.taskHandler(TaskLinks))
	s.tasks.Register(TaskPrehraj, "Find on prehraj.to", w.Prehraj, s.taskHandler(TaskPrehraj))
	s.tasks.Register(TaskImport, "Import", w.Import, s.importHandler)
}

// taskHandler runs one action on one title with the code of the rescan.
func (s *Service) taskHandler(kind string) tasks.Handler {
	return func(ctx context.Context, t tasks.Task) tasks.Result {
		id, err := strconv.ParseInt(t.Key, 10, 64)
		if err != nil {
			return tasks.Result{Err: fmt.Errorf("bad title id %q", t.Key)}
		}
		if kind == TaskMetadata && s.p.tmdb.Load() == nil && !s.linkedToCSFD(ctx, id) {
			return tasks.Result{Err: errors.New("no TMDB key is set")} // ČSFD alone is enough for a title linked to it
		}
		if kind == TaskPrehraj {
			return s.findOnPrehraj(ctx, id)
		}
		ctx, n := withNotes(ctx)
		s.runRescan(ctx, RescanOptions{TitleIDs: []int64{id}, Links: kind == TaskLinks, Images: kind == TaskImages, Metadata: kind == TaskMetadata})
		if ctx.Err() != nil {
			return tasks.Result{Err: ctx.Err()}
		}
		return n.result()
	}
}

// EnqueueTasks queues the given actions on the given titles (all titles when titleIDs is empty); it returns how many tasks
// were queued (a task that is queued or running already is not queued again).
func (s *Service) EnqueueTasks(ctx context.Context, kinds []string, titleIDs []int64) (int, error) {
	all, err := s.p.sink.Catalog(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, t := range all {
		if len(titleIDs) > 0 && !containsID(titleIDs, t.ID) {
			continue
		}
		for _, k := range kinds {
			if s.tasks.Enqueue(k, strconv.FormatInt(t.ID, 10), t.Name) {
				n++
			}
		}
	}
	return n, nil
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
}

// Tasks lists the tasks that wait, run or need a look; the successful ones are gone.
func (s *Service) Tasks() []TaskView {
	list := s.tasks.List()
	out := make([]TaskView, 0, len(list))
	for _, t := range list {
		id, _ := strconv.ParseInt(t.Key, 10, 64)
		out = append(out, TaskView{ID: t.ID, Kind: t.Kind, Key: t.Key, Name: s.tasks.KindName(t.Kind), TitleID: id, Label: t.Label, Status: t.Status, Detail: t.Detail})
	}
	return out
}

// RetryTasks queues the given tasks again; DismissTasks removes them from the list.
func (s *Service) RetryTasks(ids []string) int   { return s.tasks.Retry(ids) }
func (s *Service) DismissTasks(ids []string) int { return s.tasks.Dismiss(ids) }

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
	case out.Status == statusNotFound || out.Status == statusError:
		return tasks.Result{Err: errors.New(out.Detail)}
	case len(out.Notes) > 0:
		return tasks.Result{Review: "imported, check: " + strings.Join(out.Notes, "; ")}
	}
	return tasks.Result{}
}

// noteProgress shows what a title that is being imported is doing now as the detail of its task.
func (s *Service) noteProgress(w Wanted, status, detail string) {
	text := status
	if detail != "" {
		text += ": " + detail
	}
	s.tasks.Note(tasks.ID(TaskImport, w.Key()), text)
}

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

// ReplaceImport saves an edited description in place of the task with oldKey (the key changes with the name) and queues it
// again. It fails when the old task is being worked on.
func (s *Service) ReplaceImport(oldKey string, w Wanted) (Wanted, error) {
	w.normalize()
	if err := w.validate(); err != nil {
		return Wanted{}, err
	}
	if oldKey != "" {
		if old, ok := s.tasks.Get(tasks.ID(TaskImport, oldKey)); ok && old.Status == tasks.Running {
			return Wanted{}, ErrBusy
		}
		s.tasks.Dismiss([]string{tasks.ID(TaskImport, oldKey)})
	}
	s.tasks.Dismiss([]string{tasks.ID(TaskImport, w.Key())}) // a task that failed (or waits) with the same key is replaced
	if !s.tasks.EnqueueWith(TaskImport, w.Key(), w.DisplayName(), w) {
		return Wanted{}, ErrBusy
	}
	return w, nil
}

// ErrBusy means the title is being imported right now, so its task cannot be replaced.
var ErrBusy = errors.New("the title is being imported right now, try again in a moment")

// DismissImport removes the import of the title with the key from the queue; it returns false when there is none or it is
// running.
func (s *Service) DismissImport(key string) bool {
	return s.tasks.Dismiss([]string{tasks.ID(TaskImport, key)}) == 1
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
