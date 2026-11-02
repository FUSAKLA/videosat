package prehraj

import (
	"image"
	"image/color"
	"sort"
)

type rgb [3]uint8

// adaptivePalette picks up to n colors that suit the image (median cut): a fixed palette such as the 216 web colors
// turns skin tones and gradients into blotches, which is what made the previews look so heavily compressed.
func adaptivePalette(img image.Image, n int) color.Palette {
	b := img.Bounds()
	px := make([]rgb, 0, b.Dx()*b.Dy())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			px = append(px, rgb{uint8(r >> 8), uint8(g >> 8), uint8(bl >> 8)})
		}
	}
	boxes := [][]rgb{px}
	for len(boxes) < n {
		best, bestScore, bestCh := -1, 0, 0
		for i, bx := range boxes {
			if len(bx) < 2 {
				continue
			}
			ch, span := widestChannel(bx)
			if score := span * len(bx); span > 0 && score > bestScore {
				best, bestScore, bestCh = i, score, ch
			}
		}
		if best < 0 {
			break // every box is a single color
		}
		bx := boxes[best]
		sort.Slice(bx, func(i, j int) bool { return bx[i][bestCh] < bx[j][bestCh] })
		mid := len(bx) / 2
		boxes[best] = bx[:mid]
		boxes = append(boxes, bx[mid:])
	}
	pal := make(color.Palette, 0, len(boxes))
	for _, bx := range boxes {
		var sum [3]int
		for _, p := range bx {
			for c := 0; c < 3; c++ {
				sum[c] += int(p[c])
			}
		}
		k := len(bx)
		pal = append(pal, color.RGBA{uint8(sum[0] / k), uint8(sum[1] / k), uint8(sum[2] / k), 255})
	}
	return pal
}

// widestChannel returns the channel with the largest range of values in the box and that range.
func widestChannel(bx []rgb) (channel, span int) {
	lo, hi := rgb{255, 255, 255}, rgb{}
	for _, p := range bx {
		for c := 0; c < 3; c++ {
			if p[c] < lo[c] {
				lo[c] = p[c]
			}
			if p[c] > hi[c] {
				hi[c] = p[c]
			}
		}
	}
	for c := 0; c < 3; c++ {
		if s := int(hi[c]) - int(lo[c]); s > span {
			channel, span = c, s
		}
	}
	return channel, span
}
