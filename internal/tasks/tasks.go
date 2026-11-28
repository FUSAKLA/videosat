// Package tasks is a small persistent work queue for the actions of the administration (renew the images, look up the metadata,
// check the links…): one task is one action on one subject (a title). A task that succeeds disappears; one that fails or needs
// a look stays in the list with the reason until it is tried again or dismissed. The work waits while a video is playing.
package tasks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// Status of a task that is still in the list.
const (
	Queued  = "queued"
	Running = "running"
	Paused  = "paused" // taken off the queue by hand; it waits until it is queued again
	Failed  = "failed" // the work failed; Detail says why
	Review  = "review" // the work finished but needs a decision of a person (an unsure match)
)

// Task is one action on one subject.
type Task struct {
	ID      string    `json:"id"`    // kind + ":" + key, so the same action is not queued twice
	Kind    string    `json:"kind"`  // see Register
	Key     string    `json:"key"`   // the subject, here the id of a title
	Label   string    `json:"label"` // the name of the subject for the list
	Status  string    `json:"status"`
	Detail  string    `json:"detail,omitempty"`
	Updated time.Time `json:"updated"`
	// Attempts counts how many times the task was queued again after it failed (a handler may search harder the next time).
	Attempts int `json:"attempts,omitempty"`
	// Auto counts the automatic repeats after a canceled request or a timeout (they are transient, so the task tries again by itself).
	Auto int `json:"auto,omitempty"`
	// Payload is what the handler needs besides the key (for example the description of a title to import).
	Payload json.RawMessage `json:"payload,omitempty"`
	// TitleID is the title the work ended on (0 when none); Created tells that the work made it, so dropping the task can drop the
	// title as well. Created stays over the repeats of the task: the title is still the one this task made.
	TitleID int64 `json:"title_id,omitempty"`
	Created bool  `json:"created,omitempty"`
	// Priority puts the task before the ones that wait with a lower one (the owner moved it to the front); then the oldest goes first.
	Priority int `json:"priority,omitempty"`
	// Done and Total are the progress of a running task (episodes searched, images fetched); 0 Total = not known.
	Done  int `json:"done,omitempty"`
	Total int `json:"total,omitempty"`
	// Extra is what the handler left for the review (for example the recordings to choose from); it is replaced by every run.
	Extra json.RawMessage `json:"extra,omitempty"`
}

// Result is the outcome of a handler. The zero value is a success: the task disappears.
type Result struct {
	Err     error           // the work failed
	Review  string          // the work finished, but this needs a look (set when Err is nil)
	TitleID int64           // the title the work ended on (0 when none)
	Created bool            // the work made the title
	Extra   json.RawMessage // what the review shows besides the detail (nil for nothing)
}

// Handler does the work of one kind of task.
type Handler func(ctx context.Context, t Task) Result

// Manager keeps the list, runs the handlers one at a time and survives a restart.
type Manager struct {
	Log *slog.Logger
	// Gate, when set, blocks before every task while the work should not run (a video is playing).
	Gate func(ctx context.Context)

	path    string
	mu      sync.Mutex
	list    map[string]*Task
	kinds   map[string]*kind
	started bool
	dirty   bool        // changes that are not in the file yet (see saveSoon)
	timer   *time.Timer // the pending write of the list
}

// kind is a type of task with its handler and how many of its tasks may run at the same time: work that talks to a site with a
// request limit runs one at a time, work that talks to a fast service can run several.
type kind struct {
	name    string
	h       Handler
	workers int
	wake    chan struct{}
}

// New loads the list from the file (a task that was running when the server stopped goes back to the queue).
func New(path string, log *slog.Logger) (*Manager, error) {
	m := &Manager{Log: log, path: path, list: map[string]*Task{}, kinds: map[string]*kind{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	var items []Task
	if len(bytes.TrimSpace(b)) > 0 { // an empty file is an empty list
		if err := json.Unmarshal(b, &items); err != nil {
			// the list only keeps what failed and what waits: a broken file is not worth stopping the server, it is put aside
			if log != nil {
				log.Warn("the task list is damaged, starting with an empty one", "file", path, "err", err)
			}
			_ = os.Rename(path, path+".damaged")
			items = nil
		}
	}
	for _, t := range items {
		if t.Status == Running {
			t.Status = Queued
		}
		t := t
		m.list[t.ID] = &t
	}
	return m, nil
}

// Register sets the handler of a kind of task, its name for the list and how many tasks of this kind may run at the same
// time (at least 1). It must be called before Run.
func (m *Manager) Register(name_, label string, workers int, h Handler) {
	m.mu.Lock()
	defer m.mu.Unlock()
	workers = max(1, workers)
	m.kinds[name_] = &kind{name: label, h: h, workers: workers, wake: make(chan struct{}, workers)}
}

// KindName is the name of a kind for the list.
func (m *Manager) KindName(kindName string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if k := m.kinds[kindName]; k != nil && k.name != "" {
		return k.name
	}
	return kindName
}

// signal wakes a worker of the kind (the caller holds the lock).
func (m *Manager) signal(kindName string) {
	if k := m.kinds[kindName]; k != nil {
		select {
		case k.wake <- struct{}{}:
		default:
		}
	}
}

// saveSoon writes the list a moment later, once for all the changes of that moment: hundreds of tasks are queued and taken one after
// another, and writing the whole list every time costs more than the work. Run writes it at the end, Flush on demand.
func (m *Manager) saveSoon() { // the caller holds the lock
	m.dirty = true
	if m.timer == nil {
		m.timer = time.AfterFunc(500*time.Millisecond, func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.timer = nil
			if m.dirty {
				m.save()
			}
		})
	}
}

// Flush writes the changes that are waiting for the next write (the file is then what the list is now).
func (m *Manager) Flush() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
	if m.dirty {
		m.save()
	}
}

func (m *Manager) save() { // the caller holds the lock
	m.dirty = false
	items := make([]Task, 0, len(m.list))
	for _, t := range m.list {
		items = append(items, *t)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	b, err := json.MarshalIndent(items, "", " ")
	if err == nil {
		err = writeAtomic(m.path, b)
	}
	if err != nil && m.Log != nil {
		m.Log.Warn("saving the task list", "err", err)
	}
}

func id(kind, key string) string { return kind + ":" + key }

// ID is the identifier of the task of a kind for a subject (what List, Retry and Dismiss use).
func ID(kind, key string) string { return id(kind, key) }

// Progress sets the detail and the progress of a task that is running (not saved, like Note).
func (m *Manager) Progress(tid, detail string, done, total int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := m.list[tid]; t != nil && t.Status == Running {
		t.Detail, t.Done, t.Total = detail, done, total
	}
}

// Prioritize moves the given tasks that wait (or are paused, which resumes them) before all the others that wait; it returns how many.
func (m *Manager) Prioritize(ids []string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	top := 0
	for _, t := range m.list {
		top = max(top, t.Priority)
	}
	n := 0
	for i := len(ids) - 1; i >= 0; i-- { // the first given ends first
		t, ok := m.list[ids[i]]
		if !ok || (t.Status != Queued && t.Status != Paused) {
			continue
		}
		top++
		t.Priority, t.Status, t.Updated = top, Queued, time.Now()
		m.signal(t.Kind)
		n++
	}
	if n > 0 {
		m.save()
	}
	return n
}

// Note sets the detail of a task that is running (what it is doing now); it is not saved, it is only a progress note.
func (m *Manager) Note(tid, detail string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := m.list[tid]; t != nil && t.Status == Running {
		t.Detail = detail
	}
}

// Enqueue adds a task; it returns false when the same one is waiting or running (a failed one is queued again).
func (m *Manager) Enqueue(kindName, key, label string) bool {
	return m.EnqueueWith(kindName, key, label, nil)
}

// EnqueueWith adds a task with a payload (marshalled to JSON; nil for none). A task that is waiting, running or paused is
// not replaced (false); a failed one is replaced by the new one.
func (m *Manager) EnqueueWith(kindName, key, label string, payload any) bool {
	var raw json.RawMessage
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return false
		}
		raw = b
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.kinds[kindName]; !ok {
		return false
	}
	kind := kindName
	tid := id(kind, key)
	old, had := m.list[tid]
	if had && (old.Status == Queued || old.Status == Running || old.Status == Paused) {
		return false
	}
	nt := &Task{ID: tid, Kind: kind, Key: key, Label: label, Status: Queued, Updated: time.Now(), Payload: raw}
	if had { // the title a failed task made is still the one of this task
		nt.TitleID, nt.Created = old.TitleID, old.Created
	}
	m.list[tid] = nt
	m.saveSoon()
	m.signal(kind)
	return true
}

// List returns the tasks: those being worked on first, then the waiting ones, the ones that need a look and the failed ones.
func (m *Manager) List() []Task {
	m.mu.Lock()
	defer m.mu.Unlock()
	order := map[string]int{Running: 0, Queued: 1, Paused: 2, Review: 3, Failed: 4}
	out := make([]Task, 0, len(m.list))
	for _, t := range m.list {
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool {
		if order[out[i].Status] != order[out[j].Status] {
			return order[out[i].Status] < order[out[j].Status]
		}
		if out[i].Priority != out[j].Priority { // the order they will run in
			return out[i].Priority > out[j].Priority
		}
		if !out[i].Updated.Equal(out[j].Updated) {
			return out[i].Updated.Before(out[j].Updated)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Item is a task to queue with EnqueueAll.
type Item struct {
	Kind, Key, Label string
}

// EnqueueAll queues the tasks under one lock and writes the list once (hundreds of titles at a time); it returns how many were new.
func (m *Manager) EnqueueAll(items []Item) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	woken := map[string]bool{}
	for _, it := range items {
		if _, ok := m.kinds[it.Kind]; !ok {
			continue
		}
		tid := id(it.Kind, it.Key)
		if t, ok := m.list[tid]; ok && (t.Status == Queued || t.Status == Running || t.Status == Paused) {
			continue
		}
		m.list[tid] = &Task{ID: tid, Kind: it.Kind, Key: it.Key, Label: it.Label, Status: Queued, Updated: time.Now()}
		woken[it.Kind] = true
		n++
	}
	if n > 0 {
		m.save()
		for k := range woken {
			m.signal(k)
		}
	}
	return n
}

// Retry queues the given tasks again (the failed ones, those that need a look and the paused ones); it returns how many were
// queued. A task that had failed counts an attempt, so its handler can try harder.
func (m *Manager) Retry(ids []string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, tid := range ids {
		if t, ok := m.list[tid]; ok && (t.Status == Failed || t.Status == Review || t.Status == Paused) {
			if t.Status != Paused {
				t.Attempts++
			}
			t.Status, t.Detail, t.Updated, t.Auto = Queued, "", time.Now(), 0
			n++
		}
	}
	if n > 0 {
		m.save()
		for _, tid := range ids {
			if t, ok := m.list[tid]; ok && t.Status == Queued {
				m.signal(t.Kind)
			}
		}
	}
	return n
}

// Pause takes the given tasks that wait for their turn off the queue; it returns how many it paused. A task that a worker has
// taken already cannot be paused.
func (m *Manager) Pause(ids []string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, tid := range ids {
		if t, ok := m.list[tid]; ok && t.Status == Queued {
			t.Status, t.Detail, t.Updated = Paused, "", time.Now()
			n++
		}
	}
	if n > 0 {
		m.save()
	}
	return n
}

// SetTitle sets the title of a task that is not running (see Task.TitleID); it returns false when there is no such task.
func (m *Manager) SetTitle(tid string, titleID int64, created bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.list[tid]
	if !ok || t.Status == Running {
		return false
	}
	t.TitleID, t.Created = titleID, created
	m.saveSoon()
	return true
}

// UpdatePayload replaces the payload of a task that is not running (the owner changed what the task is to do); false when there is
// no such task.
func (m *Manager) UpdatePayload(tid string, payload any) bool {
	b, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.list[tid]
	if !ok || t.Status == Running {
		return false
	}
	t.Payload = b
	m.saveSoon()
	return true
}

// Get returns a copy of the task.
func (m *Manager) Get(tid string) (Task, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.list[tid]; ok {
		return *t, true
	}
	return Task{}, false
}

// Dismiss removes the given tasks that are not being worked on; it returns how many were removed.
func (m *Manager) Dismiss(ids []string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, tid := range ids {
		if t, ok := m.list[tid]; ok && t.Status != Running {
			delete(m.list, tid)
			n++
		}
	}
	if n > 0 {
		m.save()
	}
	return n
}

// Pending is the number of tasks waiting or running.
func (m *Manager) Pending() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, t := range m.list {
		if t.Status == Queued || t.Status == Running {
			n++
		}
	}
	return n
}

// next takes the oldest waiting task of the kind and marks it as running.
func (m *Manager) next(kindName string) (Task, Handler, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var best *Task
	for _, t := range m.list {
		if t.Kind != kindName || t.Status != Queued {
			continue
		}
		if best == nil || t.Priority > best.Priority || t.Priority == best.Priority && (t.Updated.Before(best.Updated) || (t.Updated.Equal(best.Updated) && t.ID < best.ID)) {
			best = t
		}
	}
	if best == nil {
		return Task{}, nil, false
	}
	best.Status, best.Updated = Running, time.Now()
	m.saveSoon()
	return *best, m.kinds[kindName].h, true
}

// maxAuto is how many times a task is repeated by itself after a canceled request or a timeout before it counts as failed.
const maxAuto = 3

// transient tells that the error is a canceled request or a timeout: nothing is wrong with the task itself.
func transient(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	msg := err.Error() // the handlers often keep only the text of the error
	return strings.Contains(msg, "context canceled") || strings.Contains(msg, "context deadline exceeded")
}

// finish records the result of a task. stopping: the whole queue is being stopped, so a canceled task is not a failed one.
func (m *Manager) finish(t Task, r Result, stopping bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.list[t.ID]
	if !ok {
		return
	}
	switch {
	case r.Err != nil && transient(r.Err) && (stopping || cur.Auto < maxAuto):
		if !stopping {
			cur.Auto++
		}
		cur.Status, cur.Detail = Queued, "" // tries again by itself
	case r.Err != nil:
		cur.Status, cur.Detail = Failed, r.Err.Error()
	case r.Review != "":
		cur.Status, cur.Detail = Review, r.Review
	default:
		delete(m.list, t.ID) // success: the task is done and gone
	}
	if cur != nil && m.list[t.ID] != nil {
		cur.Updated, cur.Done, cur.Total = time.Now(), 0, 0
		if r.TitleID != 0 {
			cur.TitleID = r.TitleID
		}
		cur.Created = cur.Created || r.Created
		cur.Extra = r.Extra
	}
	m.saveSoon()
}

// Run works through the tasks until the context ends: every kind has its own workers, so a slow kind does not hold up the others.
// A handler that panics fails its task, not the server.
func (m *Manager) Run(ctx context.Context) {
	m.mu.Lock()
	kinds := make(map[string]*kind, len(m.kinds))
	for name, k := range m.kinds {
		kinds[name] = k
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for name, k := range kinds {
		for i := 0; i < k.workers; i++ {
			wg.Add(1)
			go func() { defer wg.Done(); m.work(ctx, name, k) }()
		}
	}
	wg.Wait()
	m.Flush()
}

func (m *Manager) work(ctx context.Context, name string, k *kind) {
	for ctx.Err() == nil {
		if m.Gate != nil {
			m.Gate(ctx)
			if ctx.Err() != nil {
				return
			}
		}
		t, h, ok := m.next(name)
		if !ok {
			select {
			case <-ctx.Done():
			case <-k.wake:
			case <-time.After(time.Minute):
			}
			continue
		}
		if ctx.Err() != nil { // stopped while taking it: it stays queued for the next start
			m.requeue(t)
			return
		}
		m.finish(t, run(context.WithValue(ctx, reportKey{}, reporter{m, t.ID}), h, t), ctx.Err() != nil)
	}
}

type reportKey struct{}

type reporter struct {
	m  *Manager
	id string
}

// Report tells what the running task is doing now (shown as its detail); it does nothing outside a handler.
func Report(ctx context.Context, detail string) {
	r, ok := ctx.Value(reportKey{}).(reporter)
	if !ok {
		return
	}
	r.m.mu.Lock()
	defer r.m.mu.Unlock()
	if t := r.m.list[r.id]; t != nil && t.Status == Running {
		t.Detail = detail // not saved: it is only a progress note
	}
}

// requeue puts a task that was taken but not started back to the queue.
func (m *Manager) requeue(t Task) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur, ok := m.list[t.ID]; ok && cur.Status == Running {
		cur.Status = Queued
		m.saveSoon()
	}
}

func run(ctx context.Context, h Handler, t Task) (r Result) {
	defer func() {
		if p := recover(); p != nil {
			r = Result{Err: fmt.Errorf("the handler crashed: %v", p)}
		}
	}()
	if h == nil {
		return Result{Err: errors.New("no handler for this kind of task")}
	}
	return h(ctx, t)
}

// writeAtomic writes the file whole or not at all (a stop in the middle of the write leaves the old one).
func writeAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
