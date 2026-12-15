package ocr

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"slices"
)

const (
	// pad is the white margin around the text, in output pixels: Tesseract
	// reads badly when glyphs touch the edge.
	pad = 20
	// inkThreshold splits ink from background after the cleanup (0 to 1).
	inkThreshold = 0.5
)

// prepared is a cropped cell ready for Tesseract.
type prepared struct {
	png []byte
	// glyphs counts the separate ink blobs, a check of what Tesseract reads.
	glyphs int
}

// prepare crops the inside of a cell and cleans it for Tesseract: the
// background (the mutator's color, white or the header's gray) becomes
// white and the text black, scaled up 3× (2× for tall cells), thresholded,
// without remains of the grid lines and with a white margin. It returns nil
// when no ink is left.
func prepare(src *image.RGBA, cell image.Rectangle) (*prepared, error) {
	inset := max(2, min(cell.Dx(), cell.Dy())/10)
	in := cell.Inset(inset).Intersect(src.Bounds())
	if in.Dx() < 2 || in.Dy() < 2 {
		return nil, nil
	}
	ink := inkMap(src, in)
	scale := 3
	if in.Dy() >= 40 {
		scale = 2
	}
	w, h := in.Dx()*scale, in.Dy()*scale
	bin := make([]bool, w*h)
	for y := range h {
		for x := range w {
			bin[y*w+x] = sample(ink, in.Dx(), in.Dy(), (float64(x)+0.5)/float64(scale)-0.5, (float64(y)+0.5)/float64(scale)-0.5) >= inkThreshold
		}
	}
	glyphs := keepGlyphs(bin, w, h, scale*scale)
	if glyphs == 0 {
		return nil, nil
	}

	out := image.NewGray(image.Rect(0, 0, w+2*pad, h+2*pad))
	for i := range out.Pix {
		out.Pix[i] = 0xff
	}
	for y := range h {
		for x := range w {
			if bin[y*w+x] {
				out.SetGray(x+pad, y+pad, color.Gray{})
			}
		}
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, out); err != nil {
		return nil, fmt.Errorf("encode cell: %w", err)
	}
	return &prepared{png: buf.Bytes(), glyphs: glyphs}, nil
}

// inkMap gives each pixel of r how far it is from the background color
// toward black, from 0 (background) to 1 (black). The background is the
// median color of r, as most of a cell is background.
func inkMap(src *image.RGBA, r image.Rectangle) []float64 {
	n := r.Dx() * r.Dy()
	chans := [3][]uint8{make([]uint8, 0, n), make([]uint8, 0, n), make([]uint8, 0, n)}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			i := src.PixOffset(x, y)
			for c := range chans {
				chans[c] = append(chans[c], src.Pix[i+c])
			}
		}
	}
	var bg [3]float64
	for c := range chans {
		s := slices.Clone(chans[c])
		slices.Sort(s)
		bg[c] = float64(s[len(s)/2])
	}
	full := math.Max(math.Sqrt(bg[0]*bg[0]+bg[1]*bg[1]+bg[2]*bg[2]), 1)
	bgLum := luma(bg[0], bg[1], bg[2])
	ink := make([]float64, n)
	for i := range ink {
		// Only pixels darker than the background are ink.
		if luma(float64(chans[0][i]), float64(chans[1][i]), float64(chans[2][i])) >= bgLum {
			continue
		}
		var d2 float64
		for c := range chans {
			d := float64(chans[c][i]) - bg[c]
			d2 += d * d
		}
		ink[i] = math.Min(math.Sqrt(d2)/full, 1)
	}
	return ink
}

func luma(r, g, b float64) float64 { return 0.299*r + 0.587*g + 0.114*b }

// sample interpolates the ink map bilinearly at (x, y), clamped to its edges.
func sample(ink []float64, w, h int, x, y float64) float64 {
	x = math.Min(math.Max(x, 0), float64(w-1))
	y = math.Min(math.Max(y, 0), float64(h-1))
	x0, y0 := int(x), int(y)
	x1, y1 := min(x0+1, w-1), min(y0+1, h-1)
	fx, fy := x-float64(x0), y-float64(y0)
	top := ink[y0*w+x0]*(1-fx) + ink[y0*w+x1]*fx
	bottom := ink[y1*w+x0]*(1-fx) + ink[y1*w+x1]*fx
	return top*(1-fy) + bottom*fy
}

// keepGlyphs clears the ink blobs (4-connected) that touch the edge, the
// remains of a grid line, or are smaller than minArea pixels, and returns
// how many blobs are left.
func keepGlyphs(bin []bool, w, h, minArea int) int {
	seen := make([]bool, len(bin))
	var stack, blob []int
	count := 0
	for start := range bin {
		if !bin[start] || seen[start] {
			continue
		}
		blob = blob[:0]
		edge := false
		stack = append(stack[:0], start)
		seen[start] = true
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			blob = append(blob, p)
			x, y := p%w, p/w
			if x == 0 || y == 0 || x == w-1 || y == h-1 {
				edge = true
			}
			for _, q := range [4]int{p - 1, p + 1, p - w, p + w} {
				switch {
				case q == p-1 && x == 0, q == p+1 && x == w-1, q < 0, q >= len(bin):
					continue
				}
				if bin[q] && !seen[q] {
					seen[q] = true
					stack = append(stack, q)
				}
			}
		}
		if edge || len(blob) < minArea {
			for _, p := range blob {
				bin[p] = false
			}
			continue
		}
		count++
	}
	return count
}
