package videodl

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Settings are what the administration switches: where the videos are stored, whether they are downloaded
// and whether the videos of the sites are streamed in the catalog's player.
type Settings struct {
	Dir      string // empty = no local videos
	Download bool   // download the queued videos (needs Dir)
	Stream   bool
	// MaxBytes caps the space of the stored videos (0 = only the free space limits it), Reserve is the free space left on the disk
	// and Pause the wait between two downloads (0 = the defaults).
	MaxBytes int64
	Reserve  int64
	Pause    time.Duration
}

// Playing tells whether a video is being watched (see Service.Playing).
type Playing interface {
	Active() bool
	Wait(ctx context.Context)
}

// Controller runs the downloader according to the settings, which can change while the server runs.
// The stored videos stay playable when only the downloading is switched off.
type Controller struct {
	Store Store
	Log   *slog.Logger

	mu      sync.RWMutex
	cfg     Settings
	root    context.Context
	svc     *Service
	cancel  context.CancelFunc
	done    chan struct{}
	res     Resolver
	started bool
	// Playing, when set, makes the downloader wait while a video is playing.
	Playing Playing
}

// NewController applies the settings; the downloader works until ctx ends.
func NewController(ctx context.Context, st Store, log *slog.Logger, playing Playing, s Settings) *Controller {
	c := &Controller{Store: st, Log: log, root: ctx, Playing: playing}
	c.Apply(s)
	return c
}

// The reasons CheckDir refuses a directory; the pages translate them for the owner.
var (
	ErrDirNotAbsolute = errors.New("path must be absolute (start with a slash)")
	ErrDirMissing     = errors.New("directory does not exist (is the disk mounted?)")
	ErrDirNotWritable = errors.New("directory is not writable")
)

// CheckDir tells why a directory cannot hold the videos (nil when it can).
func CheckDir(dir string) error {
	if !filepath.IsAbs(dir) {
		return ErrDirNotAbsolute
	}
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		return ErrDirMissing
	}
	f, err := os.CreateTemp(dir, ".write-test-*")
	if err != nil {
		return ErrDirNotWritable
	}
	f.Close()
	os.Remove(f.Name())
	return nil
}

// Apply stops the downloader and starts it again for the new settings (when downloading is on and the directory is usable).
func (c *Controller) Apply(s Settings) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s == c.cfg && (c.svc != nil || !s.Download || s.Dir == "") && c.started {
		return // nothing changed: do not interrupt a running download
	}
	c.started = true
	if c.cancel != nil {
		c.cancel()
		select {
		case <-c.done:
		case <-time.After(10 * time.Second):
			c.Log.Warn("the downloader did not stop in time")
		}
		c.svc, c.cancel, c.done = nil, nil, nil
	}
	c.cfg = s
	if s.Dir == "" || !s.Download {
		return
	}
	if err := CheckDir(s.Dir); err != nil {
		c.Log.Warn("local videos: downloading is off", "dir", s.Dir, "reason", err)
		return
	}
	ctx, cancel := context.WithCancel(c.root)
	svc := &Service{Playing: c.Playing, Store: c.Store, Dir: s.Dir, MaxBytes: s.MaxBytes, Reserve: s.Reserve, Pause: s.Pause, Log: c.Log}
	done := make(chan struct{})
	go func() { defer close(done); svc.Start(ctx) }()
	c.svc, c.cancel, c.done = svc, cancel, done
}

// Settings returns the settings in force.
func (c *Controller) Settings() Settings {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cfg
}

// Dir is the directory of the stored videos (empty when there is none).
func (c *Controller) Dir() string { return c.Settings().Dir }

// Stored reports whether stored videos can be served: a directory is set and exists (the disk may be missing).
func (c *Controller) Stored() bool {
	dir := c.Dir()
	if dir == "" {
		return false
	}
	fi, err := os.Stat(dir)
	return err == nil && fi.IsDir()
}

// Downloading reports whether the downloader runs.
func (c *Controller) Downloading() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.svc != nil
}

// Path is the location of a stored video; the name must be valid.
func (c *Controller) Path(name string) string { return filepath.Join(c.Dir(), name) }

// Remove deletes the stored files (a missing one is not an error).
func (c *Controller) Remove(files []string) error {
	if c.Dir() == "" {
		return nil
	}
	return (&Service{Dir: c.Dir()}).Remove(files)
}

// Wake tells the downloader that the queue changed.
func (c *Controller) Wake() {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.svc != nil {
		c.svc.Wake()
	}
}

// Speed is the download speed in bytes per second (0 when not known).
func (c *Controller) Speed() int64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.svc == nil {
		return 0
	}
	return c.svc.Speed()
}

// Supports reports whether the recording can be streamed (streaming is on and the site is supported).
func (c *Controller) Supports(page string) bool { return c.Settings().Stream && c.res.Supports(page) }

// Source finds the address of the video on the page of the recording.
func (c *Controller) Source(ctx context.Context, page string) (string, error) {
	if !c.Settings().Stream {
		return "", fmt.Errorf("streaming is off")
	}
	return c.res.Source(ctx, page)
}
