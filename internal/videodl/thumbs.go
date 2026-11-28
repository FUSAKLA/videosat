package videodl

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// The snapshots for the preview of the seek bar of a stored video are numbered pictures 1.jpg, 2.jpg … spread evenly over its length,
// the same as the ones the catalog uses for a recording on přehraj.to. They are made with ffmpeg when a video is attached by hand
// and kept in <video directory>/thumbs/<file>/.
const (
	thumbWidth    = 320
	maxThumbs     = 60
	minThumbStepS = 6 // seconds between two snapshots, at least
)

// ErrNoFFmpeg means that ffmpeg or ffprobe is not installed, so the snapshots cannot be made.
var ErrNoFFmpeg = errors.New("ffmpeg is not installed")

var reThumb = regexp.MustCompile(`^[0-9]{1,3}\.jpg$`)

// ValidThumb reports whether the name is the name of a snapshot as MakeThumbs writes them.
func ValidThumb(img string) bool { return reThumb.MatchString(img) }

// ThumbPath is the location of a snapshot of a stored video; both names must be valid.
func ThumbPath(dir, name, img string) string { return filepath.Join(dir, "thumbs", name, img) }

// HasThumbs reports whether the stored video has snapshots.
func HasThumbs(dir, name string) bool {
	if !ValidName(name) {
		return false
	}
	_, err := os.Stat(ThumbPath(dir, name, "1.jpg"))
	return err == nil
}

// RemoveThumbs deletes the snapshots of a stored video.
func RemoveThumbs(dir, name string) error {
	if !ValidName(name) {
		return nil
	}
	return os.RemoveAll(filepath.Join(dir, "thumbs", name))
}

// MakeThumbs makes the snapshots of a stored video (and replaces the old ones). It returns ErrNoFFmpeg when ffmpeg is missing.
func MakeThumbs(ctx context.Context, dir, name string) error {
	if !ValidName(name) {
		return fmt.Errorf("%q is not a name of a stored video", name)
	}
	ffmpeg, err1 := exec.LookPath("ffmpeg")
	ffprobe, err2 := exec.LookPath("ffprobe")
	if err1 != nil || err2 != nil {
		return ErrNoFFmpeg
	}
	src := filepath.Join(dir, name)
	out, err := exec.CommandContext(ctx, ffprobe, "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", src).Output()
	if err != nil {
		return fmt.Errorf("the length of %s: %w", name, err)
	}
	seconds, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil || seconds <= 0 {
		return fmt.Errorf("the length of %s is not known", name)
	}
	step := max(float64(minThumbStepS), seconds/maxThumbs)
	tmp := filepath.Join(dir, "thumbs", ".tmp-"+name)
	_ = os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	cmd := exec.CommandContext(ctx, ffmpeg, "-v", "error", "-y", "-i", src,
		"-vf", fmt.Sprintf("fps=1/%.3f,scale=%d:-2", step, thumbWidth), "-q:v", "5", "-frames:v", strconv.Itoa(maxThumbs), filepath.Join(tmp, "%d.jpg"))
	if msg, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(string(msg)))
	}
	if _, err := os.Stat(filepath.Join(tmp, "1.jpg")); err != nil {
		return errors.New("ffmpeg made no snapshot")
	}
	final := filepath.Join(dir, "thumbs", name)
	_ = os.RemoveAll(final)
	return os.Rename(tmp, final)
}
