package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newManager(t *testing.T) (*Manager, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tasks.json")
	m, err := New(path, nil)
	require.NoError(t, err)
	return m, path
}

// runUntilIdle works through the queue and stops when nothing is waiting.
func runUntilIdle(t *testing.T, m *Manager) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	require.Eventually(t, func() bool { return m.Pending() == 0 }, 3*time.Second, 5*time.Millisecond)
	cancel()
	<-done
}

func TestSuccessfulTasksDisappearAndFailedOnesStay(t *testing.T) {
	m, _ := newManager(t)
	m.Register("ok", "Works", 1, func(context.Context, Task) Result { return Result{} })
	m.Register("bad", "Fails", 1, func(context.Context, Task) Result { return Result{Err: errors.New("boom")} })
	m.Register("unsure", "Unsure", 1, func(context.Context, Task) Result { return Result{Review: "two matches"} })
	assert.True(t, m.Enqueue("ok", "1", "One"))
	assert.True(t, m.Enqueue("bad", "2", "Two"))
	assert.True(t, m.Enqueue("unsure", "3", "Three"))
	assert.False(t, m.Enqueue("ok", "1", "One"), "the same task is not queued twice")
	assert.False(t, m.Enqueue("nope", "1", "x"), "an unknown kind")

	runUntilIdle(t, m)
	list := m.List()
	require.Len(t, list, 2, "the successful task is gone")
	assert.Equal(t, "unsure:3", list[0].ID)
	assert.Equal(t, Review, list[0].Status)
	assert.Equal(t, "two matches", list[0].Detail)
	assert.Equal(t, "bad:2", list[1].ID)
	assert.Equal(t, Failed, list[1].Status)
	assert.Equal(t, "boom", list[1].Detail)
}

func TestRetryDismissAndRestart(t *testing.T) {
	m, path := newManager(t)
	fail := true
	m.Register("k", "K", 1, func(context.Context, Task) Result {
		if fail {
			return Result{Err: errors.New("down")}
		}
		return Result{}
	})
	m.Enqueue("k", "1", "One")
	m.Enqueue("k", "2", "Two")
	runUntilIdle(t, m)
	require.Len(t, m.List(), 2)

	assert.Equal(t, 1, m.Dismiss([]string{"k:2"}), "a failed task can be dismissed")
	assert.Zero(t, m.Dismiss([]string{"k:nope"}))

	// the list is on disk: a new manager sees it, and a task that was running goes back to the queue
	m2, err := New(path, nil)
	require.NoError(t, err)
	m2.Register("k", "K", 1, func(context.Context, Task) Result { return Result{} })
	require.Len(t, m2.List(), 1)

	fail = false
	require.Equal(t, 1, m.Retry([]string{"k:1", "k:nope"}))
	assert.True(t, m.Enqueue("k", "9", "Nine"))
	runUntilIdle(t, m)
	assert.Empty(t, m.List(), "after the retry it succeeded and is gone")
}

func TestTheGateHoldsTheWorkWhileAVideoPlays(t *testing.T) {
	m, _ := newManager(t)
	var mu sync.Mutex
	playing := true
	ran := false
	m.Gate = func(ctx context.Context) {
		for {
			mu.Lock()
			p := playing
			mu.Unlock()
			if !p {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	m.Register("k", "K", 1, func(context.Context, Task) Result { mu.Lock(); ran = true; mu.Unlock(); return Result{} })
	m.Enqueue("k", "1", "One")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	assert.False(t, ran, "nothing runs while a video is playing")
	playing = false
	mu.Unlock()
	require.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return ran }, 2*time.Second, 5*time.Millisecond)
}

func TestAPanickingHandlerFailsOnlyItsTask(t *testing.T) {
	m, _ := newManager(t)
	m.Register("k", "K", 1, func(context.Context, Task) Result { panic("oops") })
	m.Enqueue("k", "1", "One")
	runUntilIdle(t, m)
	list := m.List()
	require.Len(t, list, 1)
	assert.Equal(t, Failed, list[0].Status)
	assert.Contains(t, list[0].Detail, "oops")
}

func TestEveryKindHasItsOwnWorkers(t *testing.T) {
	m, _ := newManager(t)
	var mu sync.Mutex
	running := map[string]int{}
	peak := map[string]int{}
	slow := func(kind string) Handler {
		return func(ctx context.Context, _ Task) Result {
			mu.Lock()
			running[kind]++
			peak[kind] = max(peak[kind], running[kind])
			mu.Unlock()
			time.Sleep(60 * time.Millisecond)
			mu.Lock()
			running[kind]--
			mu.Unlock()
			return Result{}
		}
	}
	m.Register("serial", "Serial", 1, slow("serial")) // a site with a request limit: one at a time
	m.Register("wide", "Wide", 3, slow("wide"))       // a fast service: three at a time
	for _, k := range []string{"1", "2", "3", "4", "5", "6"} {
		m.Enqueue("serial", k, k)
		m.Enqueue("wide", k, k)
	}
	runUntilIdle(t, m)
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, 1, peak["serial"], "one worker: never two at once")
	assert.Equal(t, 3, peak["wide"], "three workers run side by side")
}

func TestPayloadPauseAttemptsAndProgress(t *testing.T) {
	m, path := newManager(t)
	type spec struct{ Name string }
	var seen []spec
	var attempts []int
	m.Register("k", "K", 1, func(ctx context.Context, tk Task) Result {
		var s spec
		require.NoError(t, json.Unmarshal(tk.Payload, &s))
		seen = append(seen, s)
		attempts = append(attempts, tk.Attempts)
		Report(ctx, "searching")
		if tk.Key == "1" && tk.Attempts == 0 {
			return Result{Err: errors.New("not found")}
		}
		return Result{}
	})
	assert.True(t, m.EnqueueWith("k", "1", "One", spec{Name: "Film"}))
	assert.True(t, m.EnqueueWith("k", "2", "Two", spec{Name: "Other"}))
	require.Equal(t, 1, m.Pause([]string{"k:2"}), "a waiting task can be paused")
	assert.False(t, m.EnqueueWith("k", "2", "Two", spec{Name: "Other"}), "and a paused one is not replaced")
	assert.Zero(t, m.Pause([]string{"k:2", "k:nope"}), "already paused")

	runUntilIdle(t, m)
	require.Len(t, m.List(), 2)
	list := m.List()
	assert.Equal(t, Paused, list[0].Status, "the paused one was not run")
	assert.Equal(t, Failed, list[1].Status)
	assert.Equal(t, []spec{{Name: "Film"}}, seen, "the handler got the payload")

	// retrying a failed task counts an attempt, resuming a paused one does not
	require.Equal(t, 2, m.Retry([]string{"k:1", "k:2"}))
	tk, ok := m.Get("k:1")
	require.True(t, ok)
	assert.Equal(t, 1, tk.Attempts)
	tk, _ = m.Get("k:2")
	assert.Zero(t, tk.Attempts)
	runUntilIdle(t, m)
	assert.Empty(t, m.List())
	assert.Equal(t, []int{0, 1, 0}, attempts)

	// the payload survives a restart
	require.True(t, m.EnqueueWith("k", "3", "Three", spec{Name: "Saved"}))
	m.Flush() // the list is written a moment after a change, Flush makes it now
	m2, err := New(path, nil)
	require.NoError(t, err)
	got, ok := m2.Get("k:3")
	require.True(t, ok)
	assert.JSONEq(t, `{"Name":"Saved"}`, string(got.Payload))
}

func TestACanceledRequestIsRepeatedByItself(t *testing.T) {
	m, _ := newManager(t)
	var mu sync.Mutex
	calls := 0
	m.Register("flaky", "Flaky", 1, func(context.Context, Task) Result {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls < 3 {
			return Result{Err: errors.New("search failed: Get https://x: context canceled")} // only the text is kept
		}
		return Result{}
	})
	m.Register("always", "Always", 1, func(context.Context, Task) Result { return Result{Err: context.DeadlineExceeded} })
	m.Enqueue("flaky", "1", "One")
	m.Enqueue("always", "2", "Two")

	runUntilIdle(t, m)
	list := m.List()
	require.Len(t, list, 1, "the flaky task succeeded after two repeats")
	assert.Equal(t, "always:2", list[0].ID)
	assert.Equal(t, Failed, list[0].Status, "it gives up after a few repeats")
	assert.Equal(t, maxAuto, list[0].Auto)
}

func TestAStoppedQueueDoesNotFailItsTask(t *testing.T) {
	m, _ := newManager(t)
	started := make(chan struct{})
	m.Register("slow", "Slow", 1, func(ctx context.Context, _ Task) Result {
		close(started)
		<-ctx.Done()
		return Result{Err: ctx.Err()}
	})
	m.Enqueue("slow", "1", "One")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	<-started
	cancel()
	<-done
	list := m.List()
	require.Len(t, list, 1)
	assert.Equal(t, Queued, list[0].Status, "it waits for the next start instead of failing")
}

func TestAnEmptyOrDamagedListDoesNotStopTheStart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tasks.json")
	require.NoError(t, os.WriteFile(path, nil, 0o644))
	m, err := New(path, nil)
	require.NoError(t, err, "an empty file is an empty list")
	assert.Empty(t, m.List())

	require.NoError(t, os.WriteFile(path, []byte(`[{"id":"a:1",`), 0o644))
	m, err = New(path, nil)
	require.NoError(t, err, "a broken file is put aside")
	assert.Empty(t, m.List())
	_, err = os.Stat(path + ".damaged")
	assert.NoError(t, err)
}

func TestAHugeBatchIsQueuedAtOnceAndWrittenOnce(t *testing.T) {
	m, path := newManager(t)
	m.Register("k", "K", 1, func(context.Context, Task) Result { return Result{} })
	var items []Item
	for i := 0; i < 2000; i++ {
		items = append(items, Item{Kind: "k", Key: strconv.Itoa(i), Label: "T"})
	}
	items = append(items, Item{Kind: "nope", Key: "x"}, Item{Kind: "k", Key: "0"}) // an unknown kind and a duplicate
	start := time.Now()
	assert.Equal(t, 2000, m.EnqueueAll(items), "only the new ones of a known kind")
	assert.Less(t, time.Since(start), 2*time.Second, "one lock and one write, not one write per task")
	m2, err := New(path, nil)
	require.NoError(t, err)
	assert.Len(t, m2.List(), 2000, "it is in the file at once")
}

func TestChangesOfTheListAreWrittenLaterAndTogether(t *testing.T) {
	m, path := newManager(t)
	m.Register("k", "K", 1, func(context.Context, Task) Result { return Result{} })
	for i := 0; i < 50; i++ {
		m.Enqueue("k", strconv.Itoa(i), "T")
	}
	m.Flush()
	m2, err := New(path, nil)
	require.NoError(t, err)
	assert.Len(t, m2.List(), 50)
}

func TestPrioritizedTasksRunFirst(t *testing.T) {
	m, _ := newManager(t)
	var mu sync.Mutex
	var order []string
	m.Register("k", "K", 1, func(_ context.Context, tk Task) Result {
		mu.Lock()
		order = append(order, tk.Key)
		mu.Unlock()
		return Result{}
	})
	for _, k := range []string{"a", "b", "c", "d"} {
		m.Enqueue("k", k, k)
		time.Sleep(2 * time.Millisecond) // distinct times: the oldest goes first
	}
	require.Equal(t, 1, m.Pause([]string{"k:d"}))
	assert.Equal(t, 2, m.Prioritize([]string{"k:d", "k:c"}), "a paused task is resumed by it")
	list := m.List()
	assert.Equal(t, []string{"k:d", "k:c", "k:a", "k:b"}, []string{list[0].ID, list[1].ID, list[2].ID, list[3].ID}, "the list shows the order of the run")
	runUntilIdle(t, m)
	assert.Equal(t, []string{"d", "c", "a", "b"}, order)
}
