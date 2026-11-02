package prehraj

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color/palette"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

const (
	maxPreviewFrames = 20
	previewFrameCS   = 60 // frame delay in 1/100 s
	maxPreviewBytes  = 1536 << 10
)

var reFrameURL = regexp.MustCompile(`^(.*/)1\.jpg$`)

// frameURLs returns the URLs of the snapshots 1..n that sit next to the first one.
func frameURLs(first string, n int) []string {
	m := reFrameURL.FindStringSubmatch(first)
	if m == nil {
		return nil
	}
	urls := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		urls = append(urls, m[1]+strconv.Itoa(i)+".jpg")
	}
	return urls
}

// buildGIF joins the JPEG snapshots into a looping GIF; undecodable frames are skipped.
func buildGIF(frames [][]byte) ([]byte, error) {
	anim := &gif.GIF{}
	for _, f := range frames {
		img, err := jpeg.Decode(bytes.NewReader(f))
		if err != nil {
			continue
		}
		pal := image.NewPaletted(img.Bounds(), palette.Plan9)
		draw.FloydSteinberg.Draw(pal, img.Bounds(), img, img.Bounds().Min)
		anim.Image = append(anim.Image, pal)
		anim.Delay = append(anim.Delay, previewFrameCS)
	}
	if len(anim.Image) < 2 {
		return nil, fmt.Errorf("only %d usable snapshots", len(anim.Image))
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, anim); err != nil {
		return nil, err
	}
	if buf.Len() > maxPreviewBytes {
		return nil, fmt.Errorf("preview has %d B, limit is %d B", buf.Len(), maxPreviewBytes)
	}
	return buf.Bytes(), nil
}

// fetchFrame downloads one snapshot; the thumbnail host is not the throttled one, so no pause is needed. A missing snapshot gives nil.
func fetchFrame(h *http.Client, u string) ([]byte, error) {
	resp, err := h.Get(u)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d for %s", resp.StatusCode, u)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 2<<20))
}

// downloadPreview saves the snapshots of a recording as an animated out/previews/<id>.gif.
func downloadPreview(out string, r Result) error {
	urls := frameURLs(r.Thumb, maxPreviewFrames)
	if urls == nil || r.ID == 0 {
		return fmt.Errorf("recording %q has no snapshots", r.Title)
	}
	dst := filepath.Join(out, "previews", fmt.Sprintf("%d.gif", r.ID))
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	h := &http.Client{Timeout: 30 * time.Second}
	var frames [][]byte
	for _, u := range urls {
		b, err := fetchFrame(h, u)
		if err != nil {
			return err
		}
		if b == nil {
			break
		}
		frames = append(frames, b)
		time.Sleep(100 * time.Millisecond)
	}
	gifBytes, err := buildGIF(frames)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, gifBytes, 0o644)
}

// DownloadAssets saves the first snapshot of a recording as out/posters/<id>.jpg and the animation of all its snapshots as
// out/previews/<id>.gif. The thumbnail host is not the throttled one, so this can run while the search waits for its budget.
func DownloadAssets(out string, r Result) error {
	var errs []error
	if err := downloadPoster(out, r); err != nil {
		errs = append(errs, fmt.Errorf("poster: %w", err))
	}
	if err := downloadPreview(out, r); err != nil {
		errs = append(errs, fmt.Errorf("preview: %w", err))
	}
	return errors.Join(errs...)
}

func downloadPoster(out string, r Result) error {
	if r.Thumb == "" || r.ID == 0 {
		return fmt.Errorf("recording %q has no snapshot", r.Title)
	}
	dst := filepath.Join(out, "posters", fmt.Sprintf("%d.jpg", r.ID))
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	b, err := fetchFrame(&http.Client{Timeout: 30 * time.Second}, r.Thumb)
	if err != nil || b == nil {
		return fmt.Errorf("snapshot %s: %v", r.Thumb, err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o644)
}

// Slug turns a name into a file name part.
func Slug(s string) string { return slug(s) }
