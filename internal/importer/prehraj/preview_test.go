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
	t.Run("skips snapshots of another size so that the file can be read back", func(t *testing.T) {
		big := image.NewRGBA(image.Rect(0, 0, 428, 240))
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, big, nil); err != nil {
			t.Fatal(err)
		}
		out, err := buildGIF([][]byte{solidJPEG(t, color.RGBA{200, 30, 30, 255}), buf.Bytes(), solidJPEG(t, color.RGBA{30, 30, 200, 255})})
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

func TestLargeThumbURL(t *testing.T) {
	if got := largeThumbURL("https://thumb.prehrajto.cz//4/b/ab/1.jpg"); got != "https://thumb.prehrajto.cz//4/b/ab/index/1.jpg" {
		t.Fatalf("got %q", got)
	}
	if got := largeThumbURL("https://x/cover.png"); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestAdaptivePaletteKeepsTheColorsOfTheImage(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ { // a skin tone and a green: neither is in the 216 web colors
			if x < 32 {
				img.Set(x, y, color.RGBA{233, 190, 160, 255})
			} else {
				img.Set(x, y, color.RGBA{37, 160, 97, 255})
			}
		}
	}
	pal := adaptivePalette(img, 256)
	if len(pal) != 2 {
		t.Fatalf("a two-color image needs two colors, got %d", len(pal))
	}
	for _, want := range []color.RGBA{{233, 190, 160, 255}, {37, 160, 97, 255}} {
		if pal.Convert(want) != color.Color(want) {
			t.Errorf("%v is not reproduced exactly: %v", want, pal.Convert(want))
		}
	}
}

func TestThumbURLFromTheLinkOfARecording(t *testing.T) {
	tests := []struct{ link, want string }{
		{"https://prehraj.to/mach-a-sebestova-k-tabuli-1985-cz-dabing/25ec799d5d1bcd18", "https://thumb.prehrajto.cz/2/5/e/c/7/9/25ec799d5d1bcd18/1.jpg"},
		{"https://prehraj.to/med-a-ctyrlistek-s01e04-czdab/61bbb476877e5", "https://thumb.prehrajto.cz/6/1/b/b/b/4/61bbb476877e5/1.jpg"},
		{"https://prehraj.to/clanek", ""},
		{"https://www.dafilms.cz/film/1-x", ""},
	}
	for _, tt := range tests {
		if got := ThumbURL(tt.link); got != tt.want {
			t.Errorf("ThumbURL(%q) = %q; chci %q", tt.link, got, tt.want)
		}
	}
}
