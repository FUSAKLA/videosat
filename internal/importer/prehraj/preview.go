package prehraj

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"videosat/internal/model"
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

// largeThumbURL is the address of the large first snapshot (.../index/1.jpg, 428x240 instead of 214x120).
func largeThumbURL(first string) string {
	if m := reFrameURL.FindStringSubmatch(first); m != nil {
		return m[1] + "index/1.jpg"
	}
	return ""
}

// buildGIF joins the JPEG snapshots into a looping GIF; undecodable frames are skipped, and so are the ones of another size than
// the first usable one (the GIF takes its canvas from the first frame, a bigger later frame would reach outside it and the
// file could not be read back: "gif: image block is out of bounds").
func buildGIF(frames [][]byte) ([]byte, error) {
	anim := &gif.GIF{}
	var size image.Rectangle
	for _, f := range frames {
		img, err := jpeg.Decode(bytes.NewReader(f))
		if err != nil {
			continue
		}
		if len(anim.Image) == 0 {
			size = img.Bounds()
		} else if img.Bounds() != size {
			continue
		}
		pal := image.NewPaletted(img.Bounds(), adaptivePalette(img, 256)) // every frame has its own palette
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
	h := &http.Client{Timeout: 30 * time.Second}
	var b []byte
	var err error
	for _, u := range []string{largeThumbURL(r.Thumb), r.Thumb} { // the large one is twice as big (428x240), not every recording has it
		if u == "" {
			continue
		}
		if b, err = fetchFrame(h, u); err == nil && b != nil {
			break
		}
	}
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

var reHash = regexp.MustCompile(`^[0-9a-f]{10,}$`)

// ThumbURL returns the address of the first snapshot of a recording from the link to its page (.../<name>/<hash>): the
// thumbnail host keeps the snapshots in directories made of the first six characters of the hash. Empty: not a prehraj.to link.
func ThumbURL(pageURL string) string {
	u, err := url.Parse(pageURL)
	if err != nil {
		return ""
	}
	if !model.IsPrehrajHost(u.Hostname()) {
		return ""
	}
	hash := path.Base(strings.TrimRight(u.Path, "/"))
	if !reHash.MatchString(hash) {
		return ""
	}
	return "https://thumb.prehrajto.cz/" + strings.Join(strings.Split(hash[:6], ""), "/") + "/" + hash + "/1.jpg"
}

// GIFFromFiles joins JPEG files (the snapshots of a stored video, in the order they are given) into the looping preview, with at most
// maxPreviewFrames of them spread evenly over the list; when the animation is too big, it is made again from fewer frames.
func GIFFromFiles(paths []string) ([]byte, error) {
	var lastErr error
	for n := maxPreviewFrames; n >= 6; n -= 4 {
		picked := paths
		if len(paths) > n {
			picked = make([]string, 0, n)
			for i := 0; i < n; i++ {
				picked = append(picked, paths[i*len(paths)/n])
			}
		}
		frames := make([][]byte, 0, len(picked))
		for _, p := range picked {
			b, err := os.ReadFile(p)
			if err != nil {
				return nil, err
			}
			frames = append(frames, b)
		}
		b, err := buildGIF(frames)
		if err == nil {
			return b, nil
		}
		lastErr = err
		if len(paths) <= n && len(paths) < 6 {
			break
		}
	}
	return nil, lastErr
}
