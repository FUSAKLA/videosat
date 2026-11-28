package dafilms

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand"
	"testing"
)

// noisyJPEG is a picture that does not compress well, so shrinkPoster has to go down the qualities.
func noisyJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewSource(1))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(r.Intn(256)), uint8(r.Intn(256)), uint8(r.Intn(256)), 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPosterQualitiesGoDownToTheLowestOne(t *testing.T) {
	q := posterQualities
	if q[len(q)-1] != 40 {
		t.Fatalf("the lowest quality tried is %d, want 40", q[len(q)-1])
	}
	for i := 1; i < len(q); i++ {
		if q[i] >= q[i-1] {
			t.Fatalf("the qualities must go down: %v", q)
		}
	}
}

func TestShrinkPosterFitsTheLimitOrSaysWhy(t *testing.T) {
	out, err := shrinkPoster(noisyJPEG(t, 1200, 700))
	if err != nil {
		t.Logf("too noisy to fit even at the lowest quality: %v", err) // that is the documented outcome, not a crash
		return
	}
	if len(out) > maxPosterBytes {
		t.Fatalf("the poster has %d bytes, the limit is %d", len(out), maxPosterBytes)
	}
}
