package videodl

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAttachCopiesAnMP4UnderAServerName(t *testing.T) {
	dir, src := t.TempDir(), filepath.Join(t.TempDir(), "01 Mr. Carton.mp4")
	content := append([]byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2'}, make([]byte, 1000)...)
	require.NoError(t, os.WriteFile(src, content, 0o644))

	name, size, err := Attach(dir, src)
	require.NoError(t, err)
	assert.True(t, ValidName(name), "the name is one the server serves: %s", name)
	assert.EqualValues(t, len(content), size)
	got, err := os.ReadFile(filepath.Join(dir, name))
	require.NoError(t, err)
	assert.Equal(t, content, got)
	assert.FileExists(t, src, "the source is left where it is")
	left, _ := os.ReadDir(filepath.Join(dir, ".part"))
	assert.Empty(t, left, "no temporary file stays")
}

func TestAttachRefusesWhatTheProjectorCannotPlay(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(t.TempDir(), "video.webm")
	require.NoError(t, os.WriteFile(bad, []byte("\x1a\x45\xdf\xa3 not an mp4 at all"), 0o644))
	_, _, err := Attach(dir, bad)
	assert.Error(t, err)
	_, _, err = Attach(dir, filepath.Join(t.TempDir(), "missing.mp4"))
	assert.Error(t, err)
	_, _, err = Attach(dir, t.TempDir())
	assert.Error(t, err, "a directory is not a video")
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		assert.True(t, e.Name() == ".part", "nothing was copied: %s", e.Name())
	}
}

func TestThumbNamesAndRemoval(t *testing.T) {
	assert.True(t, ValidThumb("1.jpg"))
	assert.True(t, ValidThumb("60.jpg"))
	for _, bad := range []string{"", "0.png", "../1.jpg", "1.jpg/x", "1234.jpg", "a.jpg"} {
		assert.False(t, ValidThumb(bad), bad)
	}
	dir, name := t.TempDir(), "0123456789abcdef.mp4"
	assert.False(t, HasThumbs(dir, name))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "thumbs", name), 0o755))
	require.NoError(t, os.WriteFile(ThumbPath(dir, name, "1.jpg"), []byte("x"), 0o644))
	assert.True(t, HasThumbs(dir, name))
	assert.False(t, HasThumbs(dir, "../x"), "an invalid name has none")

	require.NoError(t, (&Service{Dir: dir}).Remove([]string{name}))
	assert.False(t, HasThumbs(dir, name), "the snapshots go with the video")
}

func TestMakeThumbsSpreadsSnapshotsOverTheVideo(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is not installed")
	}
	dir := t.TempDir()
	src := filepath.Join(t.TempDir(), "in.mp4")
	out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc=d=30:s=128x72:r=5", "-pix_fmt", "yuv420p", "-c:v", "libx264", src).CombinedOutput()
	require.NoError(t, err, string(out))
	name, _, err := Attach(dir, src)
	require.NoError(t, err)

	require.NoError(t, MakeThumbs(context.Background(), dir, name))
	assert.True(t, HasThumbs(dir, name))
	entries, err := os.ReadDir(filepath.Join(dir, "thumbs", name))
	require.NoError(t, err)
	assert.Len(t, entries, 5, "a video of 30 s gets a snapshot every 6 s")
	assert.FileExists(t, ThumbPath(dir, name, "5.jpg"))
	assert.NoFileExists(t, ThumbPath(dir, name, "6.jpg"))
	left, _ := os.ReadDir(filepath.Join(dir, "thumbs"))
	assert.Len(t, left, 1, "no temporary directory stays")
}
