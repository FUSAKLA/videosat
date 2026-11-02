package prehraj

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"reflect"
	"testing"
)

func solidJPEG(t *testing.T, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 214, 120))
	for y := 0; y < 120; y++ {
		for x := 0; x < 214; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFrameURLs(t *testing.T) {
	tests := []struct {
		name  string
		first string
		want  []string
	}{
		{"numbers the snapshots next to the first one", "https://thumb.prehrajto.cz//4/b/ab/1.jpg", []string{"https://thumb.prehrajto.cz//4/b/ab/1.jpg", "https://thumb.prehrajto.cz//4/b/ab/2.jpg"}},
		{"unknown pattern gives nothing", "https://x/cover.png", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := frameURLs(tt.first, 2); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %v", got)
			}
		})
	}
}

func TestBuildGIF(t *testing.T) {
	t.Run("joins snapshots into an animation and skips broken ones", func(t *testing.T) {
		out, err := buildGIF([][]byte{solidJPEG(t, color.RGBA{200, 30, 30, 255}), []byte("broken"), solidJPEG(t, color.RGBA{30, 30, 200, 255})})
		if err != nil {
			t.Fatal(err)
		}
		g, err := gif.DecodeAll(bytes.NewReader(out))
		if err != nil || len(g.Image) != 2 {
			t.Fatalf("frames=%v err=%v", g, err)
		}
	})
	t.Run("a single snapshot is not an animation", func(t *testing.T) {
		_, err := buildGIF([][]byte{solidJPEG(t, color.White)})
		if err == nil {
			t.Fatal("expected an error")
		}
	})
}
