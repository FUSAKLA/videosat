package playback

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestActiveOnlyAfterABeatAndWhileEnabled(t *testing.T) {
	now := time.Now()
	tr := New()
	tr.now = func() time.Time { return now }
	assert.False(t, tr.Active(), "nothing played")
	tr.Beat()
	assert.False(t, tr.Active(), "waiting is off by default")
	tr.SetEnabled(true)
	assert.True(t, tr.Active())
	now = now.Add(Hold + time.Second)
	assert.False(t, tr.Active(), "quiet again after the hold")
	tr.Beat()
	tr.SetEnabled(false)
	assert.False(t, tr.Active())
	var nilTracker *Tracker
	assert.False(t, nilTracker.Active(), "a missing tracker never waits")
}
