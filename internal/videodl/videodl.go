// Package videodl stores videos locally: it takes the queued videos from the database one at a time,
// finds the file the original site plays, downloads it unchanged (resuming after an interruption)
// and checks that it is an MP4 before it becomes available.
package videodl

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"videosat/internal/db"
)

// defaultReserve is the free space always left on the disk.
const defaultReserve = 1 << 30

// maxPageBytes bounds the page of a recording that is searched for the source.
const maxPageBytes = 4 << 20

// Store is what the downloader needs from the database.
type Store interface {
	NextLocal(ctx context.Context) (*db.LocalVideo, error)
	RequeueInterrupted(ctx context.Context) error
	LocalProgress(ctx context.Context, id int64, file string, bytes, total int64) error
	LocalDone(ctx context.Context, id int64, file string, bytes int64) error
	LocalFailed(ctx context.Context, id int64, reason string) error
	LocalBytes(ctx context.Context) (int64, error)
}

// SizeStore is implemented by a store that can also record the sizes of the videos still in the queue; the downloader then
// finds them out in the background, so the queue can tell how long it will take.
type SizeStore interface {
	UnsizedLocal(ctx context.Context, limit int) ([]db.LocalVideo, error)
	LocalSize(ctx context.Context, id, total int64) error
}

// TrashStore is implemented by a store that knows the stored videos that no longer belong to their title (the link changed) and the
// videos still being downloaded; the downloader then deletes the old files and the unfinished parts nothing will resume.
type TrashStore interface {
	TakeTrash(ctx context.Context) ([]string, error)
	ActiveLocalIDs(ctx context.Context) (map[int64]bool, error)
}

// Service downloads the queued videos, one at a time.
type Service struct {
	Store    Store
	Dir      string // where the finished videos are; unfinished ones are in Dir/.part
	MaxBytes int64  // 0 = no limit besides the free space
	Client   *http.Client
	Log      *slog.Logger
	// Hosts are the sites whose pages are searched for a video (default prehraj.to and prehrajto.cz, the same service).
	Hosts []string
	// Pause is the wait between two videos (default 5 s).
	Pause time.Duration
	// Playing, when set, tells that a video is being watched: the downloader then waits (and a running download pauses).
	Playing interface {
		Active() bool
		Wait(ctx context.Context)
	}
	// Reserve is the free space always left on the disk (default 1 GB).
	Reserve int64
	// ProgressEvery is how often the progress is stored (default 2 s).
	ProgressEvery time.Duration
	// FreeBytes returns the free space of the directory; replaceable for tests.
	FreeBytes func(dir string) (int64, error)

	// ProbePause is the wait between two lookups of the size of a queued video (default 2 s).
	ProbePause time.Duration

	wake  chan struct{}
	probe chan struct{}
	speed atomic.Int64 // bytes per second of the running download, or of the last one
}

// Speed returns the download speed in bytes per second (the running download, else the last one); 0 when unknown.
func (s *Service) Speed() int64 { return s.speed.Load() }

var reFile = regexp.MustCompile(`^[0-9a-f]{16}\.mp4$`)

// ValidName reports whether the name is a name of a stored video as the server generates them.
func ValidName(name string) bool { return reFile.MatchString(name) }

// Path is the location of a stored video; the name must be valid.
func (s *Service) Path(name string) string { return filepath.Join(s.Dir, name) }

// Remove deletes the stored files (a missing one is not an error).
func (s *Service) Remove(files []string) error {
	var errs []error
	for _, f := range files {
		if !ValidName(f) {
			continue
		}
		if err := os.Remove(s.Path(f)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
		if err := RemoveThumbs(s.Dir, f); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Wake tells the downloader that the queue changed.
func (s *Service) Wake() {
	if s.wake == nil {
		return
	}
	for _, c := range []chan struct{}{s.wake, s.probe} {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

// Start works through the queue until the context ends. It is meant to run in a goroutine.
func (s *Service) Start(ctx context.Context) {
	s.init()
	if err := os.MkdirAll(filepath.Join(s.Dir, ".part"), 0o755); err != nil {
		s.Log.Error("video directory", "err", err)
		return
	}
	if err := s.Store.RequeueInterrupted(ctx); err != nil {
		s.Log.Error("requeueing the interrupted downloads", "err", err)
	}
	if ps, ok := s.Store.(SizeStore); ok {
		go s.probeLoop(ctx, ps)
	}
	for ctx.Err() == nil {
		if s.Playing != nil {
			s.Playing.Wait(ctx)
			if ctx.Err() != nil {
				return
			}
		}
		s.cleanup(ctx)
		v, err := s.Store.NextLocal(ctx)
		if errors.Is(err, db.ErrNotFound) {
			select {
			case <-ctx.Done():
			case <-s.wake:
			case <-time.After(time.Minute):
			}
			continue
		}
		if err != nil {
			s.Log.Error("reading the download queue", "err", err)
			sleep(ctx, 10*time.Second)
			continue
		}
		s.Run(ctx, v)
		sleep(ctx, s.Pause)
	}
}

// cleanup deletes the videos of the trash and the unfinished parts of videos that are not in the queue any more (the link changed, the
// download was switched off).
func (s *Service) cleanup(ctx context.Context) {
	ts, ok := s.Store.(TrashStore)
	if !ok {
		return
	}
	files, err := ts.TakeTrash(ctx)
	if err != nil {
		s.Log.Warn("reading the trash of the videos", "err", err)
	}
	for _, f := range files {
		if f == "" || f != filepath.Base(f) || strings.HasPrefix(f, ".") {
			continue // only a name of a file in the video directory
		}
		if err := os.Remove(s.Path(f)); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.Log.Warn("deleting an old video", "file", f, "err", err)
		}
	}
	active, err := ts.ActiveLocalIDs(ctx)
	if err != nil {
		return
	}
	parts, _ := os.ReadDir(filepath.Join(s.Dir, ".part"))
	for _, p := range parts {
		id, err := strconv.ParseInt(p.Name(), 10, 64)
		if err != nil || active[id] {
			continue
		}
		_ = os.Remove(filepath.Join(s.Dir, ".part", p.Name()))
	}
}

// probeLoop finds out the size of the queued videos one by one, gently, and stores it.
func (s *Service) probeLoop(ctx context.Context, ps SizeStore) {
	tried := map[int64]time.Time{} // a failed lookup is repeated after a while, not in a loop
	for ctx.Err() == nil {
		list, err := ps.UnsizedLocal(ctx, 200)
		if err != nil {
			s.Log.Error("reading the unsized videos", "err", err)
		}
		did := false
		for _, v := range list {
			if t, ok := tried[v.ID]; ok && time.Since(t) < 30*time.Minute {
				continue
			}
			tried[v.ID] = time.Now()
			did = true
			if total, err := s.probeSize(ctx, v.SourceURL); err != nil {
				s.Log.Debug("size of a queued video unknown", "id", v.ID, "err", err)
			} else if err := ps.LocalSize(ctx, v.ID, total); err != nil {
				s.Log.Error("storing the size", "id", v.ID, "err", err)
			}
			sleep(ctx, s.ProbePause)
		}
		if !did {
			select {
			case <-ctx.Done():
			case <-s.probe:
			case <-time.After(time.Minute):
			}
		}
	}
}

// probeSize asks for the first byte of the video the page plays and reads the full size from the answer.
func (s *Service) probeSize(ctx context.Context, page string) (int64, error) {
	src, err := s.findSource(ctx, page)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) videosat-agent")
	req.Header.Set("Range", "bytes=0-0")
	resp, err := s.Client.Do(req)
	if err != nil {
		return 0, err
	}
	resp.Body.Close() // only the headers are needed
	var total int64
	switch resp.StatusCode {
	case http.StatusPartialContent:
		var start, end int64
		if _, err := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &start, &end, &total); err != nil {
			return 0, errors.New("unexpected Content-Range")
		}
	case http.StatusOK:
		total = resp.ContentLength
	default:
		return 0, fmt.Errorf("the server answered %s", resp.Status)
	}
	if total <= 0 {
		return 0, errors.New("the server did not tell the size of the file")
	}
	return total, nil
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func (s *Service) reserve() int64 {
	if s.Reserve > 0 {
		return s.Reserve
	}
	return defaultReserve
}

func (s *Service) init() {
	if s.wake == nil {
		s.wake = make(chan struct{}, 1)
		s.probe = make(chan struct{}, 1)
	}
	if s.ProbePause == 0 {
		s.ProbePause = 2 * time.Second
	}
	if s.Client == nil {
		s.Client = &http.Client{CheckRedirect: httpsOnly} // no overall timeout: a film takes long
	}
	if len(s.Hosts) == 0 {
		s.Hosts = []string{"prehraj.to", "prehrajto.cz"}
	}
	if s.Pause == 0 {
		s.Pause = 5 * time.Second
	}
	if s.ProgressEvery == 0 {
		s.ProgressEvery = 2 * time.Second
	}
	if s.FreeBytes == nil {
		s.FreeBytes = FreeBytes
	}
	if s.Log == nil {
		s.Log = slog.Default()
	}
}

// FreeBytes returns the free space of the disk the directory is on.
func FreeBytes(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}

// Run downloads one video and records the result. An interruption by the context leaves it
// as downloading; the next start puts it back to the queue and the download resumes.
func (s *Service) Run(ctx context.Context, v *db.LocalVideo) {
	s.init()
	err := s.download(ctx, v)
	switch {
	case err == nil:
	case errors.Is(err, errPaused):
		s.Log.Info("download paused: a video is playing", "id", v.ID)
		if rq, ok := s.Store.(interface {
			LocalRequeue(ctx context.Context, id int64) error
		}); ok {
			if e := rq.LocalRequeue(context.WithoutCancel(ctx), v.ID); e != nil {
				s.Log.Error("requeueing the paused download", "id", v.ID, "err", e)
			}
		}
	case errors.Is(err, errCancelled):
		s.Log.Info("download cancelled", "id", v.ID)
	case ctx.Err() != nil:
		s.Log.Info("download interrupted", "id", v.ID)
	default:
		s.Log.Warn("download failed", "id", v.ID, "err", err)
		if e := s.Store.LocalFailed(context.WithoutCancel(ctx), v.ID, err.Error()); e != nil {
			s.Log.Error("recording the failure", "id", v.ID, "err", e)
		}
	}
}

var errCancelled = errors.New("cancelled")

// errPaused stops a download while a video is playing; the unfinished file stays and the download resumes later.
var errPaused = errors.New("paused")

// permanent marks an error after which the unfinished file is useless.
type permanent struct{ error }

func (s *Service) download(ctx context.Context, v *db.LocalVideo) error {
	src, err := s.findSource(ctx, v.SourceURL)
	if err != nil {
		return err
	}
	part := filepath.Join(s.Dir, ".part", strconv.FormatInt(v.ID, 10))
	err = s.fetch(ctx, v, src, part)
	var p permanent
	if errors.As(err, &p) {
		os.Remove(part)
		return p.error
	}
	return err
}

func (s *Service) resolver() *Resolver { return &Resolver{Client: s.Client, Hosts: s.Hosts} }

func (s *Service) get(ctx context.Context, u string, rangeFrom int64) (*http.Response, error) {
	return s.resolver().get(ctx, u, rangeFrom)
}

func (s *Service) findSource(ctx context.Context, page string) (string, error) {
	return s.resolver().Source(ctx, page)
}

var reSource = regexp.MustCompile(`\{\s*file:\s*"(https://[^"]+)"[^}]*?label:\s*'(\d+)p'`)

// ExtractSource returns the address of the best (highest resolution) MP4 in the player's sources.
func ExtractSource(page string) (string, error) {
	best, bestRes := "", -1
	for _, m := range reSource.FindAllStringSubmatch(page, -1) {
		res, _ := strconv.Atoi(m[2])
		u, err := url.Parse(m[1])
		if err != nil || u.Scheme != "https" || !strings.HasSuffix(u.Path, ".mp4") || isIP(u.Hostname()) {
			continue
		}
		if res > bestRes {
			best, bestRes = m[1], res
		}
	}
	if best == "" {
		return "", errors.New("the page has no video to download (it may need a login)")
	}
	return best, nil
}

// rejectIPHosts refuses sources given by an IP address or localhost, so a page cannot aim the download at the local network.
// Tests turn it off because their servers listen on 127.0.0.1.
var rejectIPHosts = true

func isIP(host string) bool {
	return rejectIPHosts && (net.ParseIP(host) != nil || host == "localhost")
}

func (s *Service) fetch(ctx context.Context, v *db.LocalVideo, src, part string) error {
	var have int64
	if st, err := os.Stat(part); err == nil {
		have = st.Size()
	}
	resp, err := s.get(ctx, src, have)
	if err != nil {
		return fmt.Errorf("downloading: %w", err)
	}
	defer resp.Body.Close()
	flags := os.O_CREATE | os.O_WRONLY
	var total int64
	switch resp.StatusCode {
	case http.StatusPartialContent:
		flags |= os.O_APPEND
		var start, end int64
		if _, err := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &start, &end, &total); err != nil || start != have {
			return permanent{errors.New("the server answered with an unexpected range")}
		}
	case http.StatusOK:
		have, flags, total = 0, flags|os.O_TRUNC, resp.ContentLength
	case http.StatusRequestedRangeNotSatisfiable:
		return permanent{errors.New("the server refused to resume; try again")}
	default:
		return fmt.Errorf("the server answered %s", resp.Status)
	}
	if total <= 0 {
		return permanent{errors.New("the server did not tell the size of the file")}
	}
	if err := s.checkSpace(ctx, v, total-have); err != nil {
		return err
	}
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := s.copy(ctx, f, resp.Body, v, part, have, total); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := checkMP4(part); err != nil {
		return permanent{err}
	}
	name, err := randomName()
	if err != nil {
		return err
	}
	if err := os.Rename(part, s.Path(name)); err != nil {
		return err
	}
	if err := s.Store.LocalDone(context.WithoutCancel(ctx), v.ID, name, total); err != nil {
		os.Remove(s.Path(name))
		return err
	}
	s.Log.Info("video stored", "id", v.ID, "bytes", total)
	return nil
}

func (s *Service) checkSpace(ctx context.Context, v *db.LocalVideo, need int64) error {
	free, err := s.FreeBytes(s.Dir)
	if err != nil {
		return err
	}
	if free-need < s.reserve() {
		return fmt.Errorf("not enough free space on the disk (%d MB free, %d MB needed)", free>>20, need>>20)
	}
	if s.MaxBytes > 0 {
		used, err := s.Store.LocalBytes(ctx)
		if err != nil {
			return err
		}
		if used-v.Bytes+need > s.MaxBytes {
			return fmt.Errorf("the limit of %d GB for stored videos would be exceeded", s.MaxBytes>>30)
		}
	}
	return nil
}

func (s *Service) copy(ctx context.Context, f *os.File, r io.Reader, v *db.LocalVideo, part string, have, total int64) error {
	buf := make([]byte, 256<<10)
	start := time.Now()
	last, begun := start, have
	note := func() { // the average speed of this download so far (a resumed one counts only what it fetched now)
		if el := time.Since(start).Seconds(); el >= 1 {
			s.speed.Store(int64(float64(have-begun) / el))
		}
	}
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return werr
			}
			have += int64(n)
			if time.Since(last) > s.ProgressEvery {
				last = time.Now()
				if s.Playing != nil && s.Playing.Active() {
					return errPaused
				}
				note()
				if err := s.Store.LocalProgress(ctx, v.ID, "", have, total); errors.Is(err, db.ErrNotFound) {
					return permanent{errCancelled}
				}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("downloading: %w", err)
		}
	}
	note()
	if have != total {
		return fmt.Errorf("the download stopped at %d of %d bytes", have, total)
	}
	return nil
}

// checkMP4 accepts only a file that starts with an MP4 "ftyp" box, the container the projector plays.
func checkMP4(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, 12)
	if _, err := io.ReadFull(f, head); err != nil || string(head[4:8]) != "ftyp" {
		return errors.New("the file is not an MP4 the projector can play")
	}
	return nil
}

func randomName() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b) + ".mp4", nil
}
