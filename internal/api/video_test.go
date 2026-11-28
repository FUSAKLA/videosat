package api

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeVideos struct {
	dir     string
	woke    int
	removed []string
}

func (f *fakeVideos) Path(n string) string     { return filepath.Join(f.dir, n) }
func (f *fakeVideos) Remove(fs []string) error { f.removed = append(f.removed, fs...); return nil }
func (f *fakeVideos) Wake()                    { f.woke++ }
func (f *fakeVideos) Stored() bool             { return true }
func (f *fakeVideos) Downloading() bool        { return true }

func TestVideoDownloadLifecycleAndServing(t *testing.T) {
	e := newEnv(t)
	assert.Equal(t, 404, e.do("POST", "/api/v1/titles/1/download", nil).Code, "off without the storage")
	assert.Equal(t, 404, e.doAs("", "GET", "/video/0123456789abcdef.mp4", nil).Code)

	fv := &fakeVideos{dir: t.TempDir()}
	e.srv.SetVideos(fv)
	id := int(e.createFilm("Film", "https://prehraj.to/film/x")["id"].(float64))
	assert.Equal(t, 401, e.doAs("", "POST", "/api/v1/titles/"+itoa(id)+"/download", nil).Code)
	assert.Equal(t, 404, e.do("POST", "/api/v1/titles/9999/download", nil).Code)
	require.Equal(t, 204, e.do("POST", "/api/v1/titles/"+itoa(id)+"/download", nil).Code)
	assert.Equal(t, 1, fv.woke)

	// finish the download by hand, as the downloader would
	ctx := context.Background()
	v, err := e.srv.store.NextLocal(ctx)
	require.NoError(t, err)
	name := "0123456789abcdef.mp4"
	require.NoError(t, os.WriteFile(fv.Path(name), []byte("0123456789"), 0o644))
	require.NoError(t, e.srv.store.LocalDone(ctx, v.ID, name, 10))

	w := e.doAs("", "GET", "/video/"+name, nil)
	assert.Equal(t, 200, w.Code)
	assert.Equal(t, "0123456789", w.Body.String())
	assert.Equal(t, "video/mp4", w.Header().Get("Content-Type"))

	req := httptest.NewRequest("GET", "/video/"+name, nil)
	req.Header.Set("Range", "bytes=2-4")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	assert.Equal(t, 206, rec.Code)
	assert.Equal(t, "234", rec.Body.String())

	// the snapshots of the video for the preview of the seek bar
	require.NoError(t, os.MkdirAll(filepath.Join(fv.dir, "thumbs", name), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(fv.dir, "thumbs", name, "1.jpg"), []byte("JPEG"), 0o644))
	th := e.doAs("", "GET", "/video-thumbs/"+name+"/1.jpg", nil)
	assert.Equal(t, 200, th.Code)
	assert.Equal(t, "JPEG", th.Body.String())
	assert.Equal(t, "image/jpeg", th.Header().Get("Content-Type"))
	assert.Equal(t, 404, e.doAs("", "GET", "/video-thumbs/"+name+"/2.jpg", nil).Code, "a snapshot that was not made")
	assert.Equal(t, 404, e.doAs("", "GET", "/video-thumbs/"+name+"/..%2F..%2F"+name, nil).Code, "not a snapshot name")
	assert.Equal(t, 404, e.doAs("", "GET", "/video-thumbs/fedcba9876543210.mp4/1.jpg", nil).Code, "a video the catalog does not serve")

	assert.Equal(t, 404, e.doAs("", "GET", "/video/fedcba9876543210.mp4", nil).Code, "unknown file")
	assert.Equal(t, 404, e.doAs("", "GET", "/video/..%2Fx.mp4", nil).Code, "invalid name")

	require.Equal(t, 204, e.do("DELETE", "/api/v1/titles/"+itoa(id)+"/download", nil).Code)
	assert.Equal(t, []string{name}, fv.removed)
	assert.Equal(t, 404, e.doAs("", "GET", "/video/"+name, nil).Code, "no longer served")
	assert.Equal(t, 404, e.doAs("", "GET", "/video-thumbs/"+name+"/1.jpg", nil).Code, "nor its snapshots")
}
