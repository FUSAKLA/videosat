package dafilms

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png"
)

const (
	maxPosterWidth = 1200
	maxPosterBytes = 900 * 1024 // the server limit is 1 MB
)

// shrinkPoster decodes JPEG/PNG, shrinks to a width of at most 1200 px
// (by block averaging) and encodes as JPEG up to 900 kB.
func shrinkPoster(data []byte) ([]byte, error) {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("unsupported image (only JPEG and PNG are supported): %w", err)
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return nil, fmt.Errorf("empty image")
	}
	dst := image.Image(src)
	if w > maxPosterWidth {
		nw := maxPosterWidth
		nh := h * nw / w
		if nh < 1 {
			nh = 1
		}
		dst = boxResize(src, nw, nh)
	}
	for i, q := range posterQualities {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: q}); err != nil {
			return nil, err
		}
		if buf.Len() <= maxPosterBytes {
			return buf.Bytes(), nil
		}
		if i == len(posterQualities)-1 {
			return nil, fmt.Errorf("the image is still %d kB at the lowest quality", buf.Len()/1024)
		}
	}
	return nil, fmt.Errorf("no JPEG quality to try")
}

// posterQualities are the JPEG qualities tried one after another until the poster fits; the last one is the lowest that is used.
var posterQualities = []int{85, 75, 65, 55, 45, 40}

// boxResize shrinks by the average of all source pixels in the corresponding rectangle.
func boxResize(src image.Image, nw, nh int) image.Image {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	out := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		y0, y1 := y*sh/nh, (y+1)*sh/nh
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for x := 0; x < nw; x++ {
			x0, x1 := x*sw/nw, (x+1)*sw/nw
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var r, g, bl, n uint64
			for yy := y0; yy < y1; yy++ {
				for xx := x0; xx < x1; xx++ {
					cr, cg, cb, _ := src.At(b.Min.X+xx, b.Min.Y+yy).RGBA()
					r, g, bl, n = r+uint64(cr), g+uint64(cg), bl+uint64(cb), n+1
				}
			}
			out.SetRGBA(x, y, color.RGBA{uint8(r / n >> 8), uint8(g / n >> 8), uint8(bl / n >> 8), 255})
		}
	}
	return out
}

// posterIDs returns the IDs of the films whose image the title needs: the title's poster and, for a series, the image
// of every episode (film_ids are in the same order as the episodes).
func posterIDs(t Title) []int {
	if t.Meta == nil {
		return nil
	}
	var ids []int
	if t.Meta.PosterID != 0 {
		ids = append(ids, t.Meta.PosterID)
	}
	if t.Type == "series" {
		for _, id := range t.Meta.FilmIDs {
			ids = appendUniqueInt(ids, id)
		}
	}
	return ids
}

func appendUniqueInt(s []int, v int) []int {
	for _, x := range s {
		if x == v {
			return s
		}
	}
	return append(s, v)
}
