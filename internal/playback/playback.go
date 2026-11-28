// Package playback tells whether somebody is watching a video, so that the importer and the downloader can wait:
// the Pi is slow and the sites limit the requests, which the start of a video needs too.
package playback

import (
	"context"
	"sync/atomic"
	"time"
)

// Hold is how long after the last sign of playing the others still wait (the player reports every ~15 s).
const Hold = 45 * time.Second

// Tracker remembers the last sign of playing.
type Tracker struct {
	last    atomic.Int64 // unix nanoseconds
	enabled atomic.Bool
	now     func() time.Time
}

// New returns a tracker; pausing is off until SetEnabled.
func New() *Tracker { return &Tracker{now: time.Now} }

// SetEnabled switches the waiting on or off (the setting "pause on play").
func (t *Tracker) SetEnabled(on bool) { t.enabled.Store(on) }

// Beat records that a video is playing right now.
func (t *Tracker) Beat() {
	if t == nil {
		return
	}
	t.last.Store(t.now().UnixNano())
}

// Active reports that a video was playing lately and the waiting is on.
func (t *Tracker) Active() bool {
	if t == nil || !t.enabled.Load() {
		return false
	}
	last := t.last.Load()
	return last != 0 && t.now().Sub(time.Unix(0, last)) < Hold
}

// Wait blocks while a video is playing; it returns when it is quiet or the context ends.
func (t *Tracker) Wait(ctx context.Context) {
	for t.Active() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}
