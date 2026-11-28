package media

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func solid(w, h int, c color.Color) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	return img
}

func TestDownscaleKeepsAspectRatioAndAveragesColor(t *testing.T) {
	tests := []struct {
		name         string
		w, h, maxPx  int
		wantW, wantH int
	}{
		{"landscape", 400, 200, 100, 100, 50},
		{"portrait", 200, 400, 100, 50, 100},
		{"already small", 80, 40, 100, 80, 40},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := downscale(solid(tt.w, tt.h, color.RGBA{200, 100, 50, 255}), tt.maxPx)
			assert.Equal(t, tt.wantW, out.Bounds().Dx())
			assert.Equal(t, tt.wantH, out.Bounds().Dy())
			r, g, b, _ := out.At(0, 0).RGBA()
			assert.InDelta(t, 200, r>>8, 1)
			assert.InDelta(t, 100, g>>8, 1)
			assert.InDelta(t, 50, b>>8, 1)
		})
	}
}

func TestOrientSwapsDimensionsAndMovesPixels(t *testing.T) {
	img := solid(4, 2, color.RGBA{0, 0, 0, 255})
	img.Set(0, 0, color.RGBA{255, 0, 0, 255}) // top-left corner
	rot := orient(img, 6)                     // rotation by 90° clockwise
	require.Equal(t, 2, rot.Bounds().Dx())
	require.Equal(t, 4, rot.Bounds().Dy())
	r, _, _, _ := rot.At(1, 0).RGBA() // the top-left corner goes to the top-right
	assert.EqualValues(t, 255, r>>8)
	assert.Equal(t, 4, orient(img, 1).Bounds().Dx(), "orientation 1 changes nothing")
	assert.Equal(t, 4, orient(img, 3).Bounds().Dx(), "a 180° rotation does not change the dimensions")
}

// jpegWithOrientation inserts an EXIF segment with the given orientation into a JPEG.
func jpegWithOrientation(t *testing.T, img image.Image, o uint16, be bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, img, nil))
	var bo binary.ByteOrder = binary.LittleEndian
	head := "II"
	if be {
		bo, head = binary.BigEndian, "MM"
	}
	tiff := []byte(head + "\x00\x00\x00\x00\x00\x00")
	bo.PutUint16(tiff[2:], 42)
	bo.PutUint32(tiff[4:], 8)
	entries := make([]byte, 2+12+4)
	bo.PutUint16(entries[0:], 1) // one entry
	bo.PutUint16(entries[2:], 0x0112)
	bo.PutUint16(entries[4:], 3) // SHORT
	bo.PutUint32(entries[6:], 1)
	bo.PutUint16(entries[10:], o)
	exif := append([]byte("Exif\x00\x00"), append(tiff, entries...)...)
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(exif)+2))
	seg = append(seg, exif...)
	b := buf.Bytes()
	return append(append(append([]byte{}, b[:2]...), seg...), b[2:]...)
}

func TestExifOrientation(t *testing.T) {
	img := solid(40, 20, color.White)
	for _, be := range []bool{false, true} {
		assert.Equal(t, 6, exifOrientation(jpegWithOrientation(t, img, 6, be)), "big endian = %v", be)
	}
	var plain bytes.Buffer
	require.NoError(t, jpeg.Encode(&plain, img, nil))
	assert.Equal(t, 0, exifOrientation(plain.Bytes()), "without EXIF")
	assert.Equal(t, 0, exifOrientation([]byte("není jpeg")))
}

func TestShrinkFileAppliesExifRotationAndLimits(t *testing.T) {
	// 400×200 with orientation 6 → after shrinking to 100 px and rotating it should be 50×100 (portrait)
	path := t.TempDir() + "/in.jpg"
	require.NoError(t, writeFile(path, jpegWithOrientation(t, solid(400, 200, color.RGBA{10, 120, 200, 255}), 6, false)))
	w, h, size, err := shrinkFile(path, kindSpec{maxPx: 100, maxBytes: 1 << 20})
	require.NoError(t, err)
	assert.Equal(t, 50, w)
	assert.Equal(t, 100, h)
	assert.Positive(t, size)
}

func TestEncodeJPEGFailsWhenImpossible(t *testing.T) {
	noisy := image.NewRGBA(image.Rect(0, 0, 200, 200))
	for i := range noisy.Pix {
		noisy.Pix[i] = byte(i * 7919)
	}
	_, err := encodeJPEG(noisy, 100)
	assert.Error(t, err)
}

func writeFile(path string, b []byte) error { return os.WriteFile(path, b, 0o644) }
