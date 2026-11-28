package videodl

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"videosat/internal/db"
)

func mp4(n int) []byte {
	b := make([]byte, n)
	copy(b, []byte{0, 0, 0, 0x20, 'f', 't', 'y', 'p', 'm', 'p', '4', '2'})
	return b
}

func TestExtractSourcePicksTheBestMP4(t *testing.T) {
	page := `var sources = [ { file: "https://s1.example.net/a.mp4?token=x&expires=1", type: 'video/mp4', res: '480', label: '480p' },
		{ file: "https://s1.example.net/b.mp4?token=y", label: '720p' } ];`
	got, err := ExtractSource(page)
	require.NoError(t, err)
	assert.Equal(t, "https://s1.example.net/b.mp4?token=y", got)
}

func TestExtractSourceRejectsUnsafeOrMissing(t *testing.T) {
	for _, page := range []string{
		``,
		`{ file: "http://x.example/a.mp4", label: '720p' }`,
		`{ file: "https://127.0.0.1/a.mp4", label: '720p' }`,
		`{ file: "https://x.example/a.m3u8", label: '720p' }`,
	} {
		_, err := ExtractSource(page)
		assert.Error(t, err, page)
	}
}

type fakeStore struct {
	done, failed string
	progress     int64
	progressErr  error
	requeued     bool
	used         int64
}

func (f *fakeStore) NextLocal(context.Context) (*db.LocalVideo, error) { return nil, db.ErrNotFound }
func (f *fakeStore) RequeueInterrupted(context.Context) error          { return nil }
func (f *fakeStore) LocalProgress(_ context.Context, _ int64, _ string, b, _ int64) error {
	f.progress = b
	return f.progressErr
}
func (f *fakeStore) LocalDone(_ context.Context, _ int64, file string, _ int64) error {
	f.done = file
	return nil
}
func (f *fakeStore) LocalRequeue(context.Context, int64) error              { f.requeued = true; return nil }
func (f *fakeStore) LocalFailed(_ context.Context, _ int64, r string) error { f.failed = r; return nil }
func (f *fakeStore) LocalBytes(context.Context) (int64, error)              { return f.used, nil }

// site serves a recording page and the video behind a redirect; the video honours Range.
func site(t *testing.T, video []byte) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/rec/abc", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `var sources = [ { file: "%s/real.mp4", label: '720p' } ];`, srv.URL)
	})
	mux.HandleFunc("/real.mp4", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "v.mp4", time.Time{}, strings.NewReader(string(video)))
	})
	srv = httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func allowTestSource(t *testing.T) {
	rejectIPHosts = false
	t.Cleanup(func() { rejectIPHosts = true })
}

func newService(t *testing.T, srv *httptest.Server, st *fakeStore) *Service {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".part"), 0o755))
	s := &Service{Store: st, Dir: dir, Client: srv.Client(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Hosts: []string{"127.0.0.1"}, FreeBytes: func(string) (int64, error) { return 100 << 30, nil }}
	s.init()
	return s
}

func TestDownloadStoresAnMP4(t *testing.T) {
	video := mp4(3 << 20)
	srv := site(t, video)
	st := &fakeStore{}
	s := newService(t, srv, st)
	allowTestSource(t)
	s.Run(context.Background(), &db.LocalVideo{ID: 7, SourceURL: srv.URL + "/rec/abc"})
	require.Empty(t, st.failed)
	require.True(t, ValidName(st.done), st.done)
	got, err := os.ReadFile(s.Path(st.done))
	require.NoError(t, err)
	assert.Equal(t, video, got)
	_, err = os.Stat(filepath.Join(s.Dir, ".part", "7"))
	assert.True(t, os.IsNotExist(err), "the unfinished file is gone")
}

func TestDownloadResumesAnUnfinishedFile(t *testing.T) {
	video := mp4(2 << 20)
	srv := site(t, video)
	st := &fakeStore{}
	s := newService(t, srv, st)
	allowTestSource(t)
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, ".part", "9"), video[:1<<20], 0o644))
	s.Run(context.Background(), &db.LocalVideo{ID: 9, SourceURL: srv.URL + "/rec/abc"})
	require.Empty(t, st.failed)
	got, err := os.ReadFile(s.Path(st.done))
	require.NoError(t, err)
	assert.Equal(t, video, got)
}

func TestDownloadRejectsANonMP4(t *testing.T) {
	srv := site(t, []byte("RIFF....AVI LIST"+strings.Repeat("x", 1000)))
	st := &fakeStore{}
	s := newService(t, srv, st)
	allowTestSource(t)
	s.Run(context.Background(), &db.LocalVideo{ID: 3, SourceURL: srv.URL + "/rec/abc"})
	assert.Contains(t, st.failed, "not an MP4")
	assert.Empty(t, st.done)
	_, err := os.Stat(filepath.Join(s.Dir, ".part", "3"))
	assert.True(t, os.IsNotExist(err))
}

func TestDownloadStopsOnLowSpaceAndOnTheLimit(t *testing.T) {
	srv := site(t, mp4(1<<20))
	st := &fakeStore{}
	s := newService(t, srv, st)
	allowTestSource(t)
	s.FreeBytes = func(string) (int64, error) { return 10 << 20, nil }
	s.Run(context.Background(), &db.LocalVideo{ID: 1, SourceURL: srv.URL + "/rec/abc"})
	assert.Contains(t, st.failed, "not enough free space")

	st.failed = ""
	s.FreeBytes = func(string) (int64, error) { return 100 << 30, nil }
	s.MaxBytes, st.used = 1<<30, 1<<30
	s.Run(context.Background(), &db.LocalVideo{ID: 2, SourceURL: srv.URL + "/rec/abc"})
	assert.Contains(t, st.failed, "limit")
}

func TestOnlySupportedSitesAreFetched(t *testing.T) {
	st := &fakeStore{}
	s := &Service{Store: st, Dir: t.TempDir(), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s.Run(context.Background(), &db.LocalVideo{ID: 1, SourceURL: "https://evil.example/x"})
	assert.Contains(t, st.failed, "not on a supported site")
	s.Run(context.Background(), &db.LocalVideo{ID: 2, SourceURL: "http://prehraj.to/x"})
	assert.Contains(t, st.failed, "not on a supported site")
}

func TestValidName(t *testing.T) {
	assert.True(t, ValidName("0123456789abcdef.mp4"))
	for _, n := range []string{"", "../etc/passwd", "0123456789abcdef.mkv", "0123456789ABCDEF.mp4", "a/0123456789abcdef.mp4"} {
		assert.False(t, ValidName(n), n)
	}
}

func TestCancelledDownloadStopsAndLeavesNothing(t *testing.T) {
	srv := site(t, mp4(8<<20))
	st := &fakeStore{progressErr: db.ErrNotFound}
	s := newService(t, srv, st)
	allowTestSource(t)
	s.ProgressEvery = time.Nanosecond
	s.Run(context.Background(), &db.LocalVideo{ID: 5, SourceURL: srv.URL + "/rec/abc"})
	assert.Empty(t, st.done)
	assert.Empty(t, st.failed, "a cancelled download is not a failure")
	_, err := os.Stat(filepath.Join(s.Dir, ".part", "5"))
	assert.True(t, os.IsNotExist(err))
}

func TestProbeSizeReadsTheSizeWithoutDownloading(t *testing.T) {
	video := mp4(3 << 20)
	srv := site(t, video)
	s := newService(t, srv, &fakeStore{})
	allowTestSource(t)
	total, err := s.probeSize(context.Background(), srv.URL+"/rec/abc")
	require.NoError(t, err)
	assert.EqualValues(t, len(video), total)
}

type busy struct{ active bool }

func (b *busy) Active() bool             { return b.active }
func (b *busy) Wait(ctx context.Context) {}

func TestDownloadPausesWhileAVideoIsPlayingAndResumesLater(t *testing.T) {
	video := mp4(8 << 20)
	srv := site(t, video)
	st := &fakeStore{}
	s := newService(t, srv, st)
	allowTestSource(t)
	s.ProgressEvery = time.Nanosecond
	b := &busy{active: true}
	s.Playing = b
	s.Run(context.Background(), &db.LocalVideo{ID: 4, SourceURL: srv.URL + "/rec/abc"})
	assert.True(t, st.requeued, "back in the queue, not failed")
	assert.Empty(t, st.failed)
	assert.Empty(t, st.done)
	part := filepath.Join(s.Dir, ".part", "4")
	fi, err := os.Stat(part)
	require.NoError(t, err, "the unfinished file stays")
	assert.Less(t, fi.Size(), int64(len(video)))

	b.active = false // quiet again: the download continues where it stopped
	s.Run(context.Background(), &db.LocalVideo{ID: 4, SourceURL: srv.URL + "/rec/abc"})
	require.Empty(t, st.failed)
	got, err := os.ReadFile(s.Path(st.done))
	require.NoError(t, err)
	assert.Equal(t, video, got)
}
