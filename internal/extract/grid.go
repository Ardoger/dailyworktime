package extract

import (
	"image"
	"image/draw"
	"math"
)

const (
	// inkMax is the channel value below which a pixel is not background white.
	inkMax = 235
	// blockGap is the run of blank rows or columns that separates two blocks
	// (title, table, legend).
	blockGap = 4
	// reach is how far, in pixels, a line pixel is compared with its neighbors.
	reach = 2
	// minDiff is the sum of channel differences that marks a line or an edge.
	minDiff = 36
	// lineCoverage is the share of a block's width (or height) a line must span.
	lineCoverage = 0.5
	// minCell is the smallest row or column, in pixels; closer lines merge.
	minCell = 6
)

// raster is the image composited over white, with its origin at 0,0.
type raster struct {
	img  *image.RGBA
	w, h int
}

func newRaster(src image.Image) *raster {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Over)
	return &raster{img: dst, w: b.Dx(), h: b.Dy()}
}

// at returns the pixel at x,y, clamped to the image.
func (r *raster) at(x, y int) rgb {
	x = min(max(x, 0), r.w-1)
	y = min(max(y, 0), r.h-1)
	i := r.img.PixOffset(x, y)
	p := r.img.Pix[i : i+3 : i+3]
	return rgb{p[0], p[1], p[2]}
}

func diff(p, q rgb) int {
	return absDiff(p.r, q.r) + absDiff(p.g, q.g) + absDiff(p.b, q.b)
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func (r *raster) ink(x, y int) bool {
	p := r.at(x, y)
	return p.r < inkMax || p.g < inkMax || p.b < inkMax
}

// boundary reports whether x,y lies on a line or an edge across the given
// direction: dx,dy is the unit step perpendicular to the line (0,1 for a
// horizontal line). A thin line differs from both sides, lighter or darker;
// an edge between two fills differs from one side to the other.
func (r *raster) boundary(x, y, dx, dy int) bool {
	p := r.at(x, y)
	before := r.at(x-dx*reach, y-dy*reach)
	after := r.at(x+dx*reach, y+dy*reach)
	return diff(before, after) >= minDiff || (diff(p, before) >= minDiff && diff(p, after) >= minDiff)
}

// blocks splits the image into rectangles of ink separated by blank gaps:
// first by columns, then each column band by rows.
func (r *raster) blocks() []image.Rectangle {
	cols := make([]int, r.w)
	for y := range r.h {
		for x := range r.w {
			if r.ink(x, y) {
				cols[x]++
			}
		}
	}
	var out []image.Rectangle
	for _, xs := range runs(cols, 2) {
		rows := make([]int, r.h)
		for y := range r.h {
			for x := xs[0]; x < xs[1]; x++ {
				if r.ink(x, y) {
					rows[y]++
				}
			}
		}
		for _, ys := range runs(rows, 1) {
			out = append(out, image.Rect(xs[0], ys[0], xs[1], ys[1]))
		}
	}
	return out
}

// runs returns the [start, end) spans where counts reach minCount, joining
// spans separated by fewer than blockGap positions.
func runs(counts []int, minCount int) [][2]int {
	var out [][2]int
	for i := 0; i < len(counts); i++ {
		if counts[i] < minCount {
			continue
		}
		start := i
		end, gap := i+1, 0
		for i++; i < len(counts) && gap < blockGap; i++ {
			if counts[i] >= minCount {
				end, gap = i+1, 0
			} else {
				gap++
			}
		}
		out = append(out, [2]int{start, end})
		i = end
	}
	return out
}

// hLines returns the y of the horizontal lines that span most of area's width.
func (r *raster) hLines(area image.Rectangle) []int {
	scores := make([]float64, 0, area.Dy()+2*reach+2)
	lo := max(area.Min.Y-reach-1, 0)
	hi := min(area.Max.Y+reach+1, r.h)
	for y := lo; y < hi; y++ {
		n := 0
		for x := area.Min.X; x < area.Max.X; x++ {
			if r.boundary(x, y, 0, 1) {
				n++
			}
		}
		scores = append(scores, float64(n)/float64(area.Dx()))
	}
	return peaks(scores, lo)
}

// vLines returns the x of the vertical lines that span most of area's height.
func (r *raster) vLines(area image.Rectangle) []int {
	scores := make([]float64, 0, area.Dx()+2*reach+2)
	lo := max(area.Min.X-reach-1, 0)
	hi := min(area.Max.X+reach+1, r.w)
	for x := lo; x < hi; x++ {
		n := 0
		for y := area.Min.Y; y < area.Max.Y; y++ {
			if r.boundary(x, y, 1, 0) {
				n++
			}
		}
		scores = append(scores, float64(n)/float64(area.Dy()))
	}
	return peaks(scores, lo)
}

// peaks turns each band of positions scoring at least lineCoverage into one
// line at the band's weighted center, offset by origin. A 1-3 px line, with
// its antialiasing, gives a band a few pixels wide; bands closer than minCell
// are one line.
func peaks(scores []float64, origin int) []int {
	var out []int
	for i := 0; i < len(scores); i++ {
		if scores[i] < lineCoverage {
			continue
		}
		var sum, weight float64
		for ; i < len(scores) && scores[i] >= lineCoverage; i++ {
			sum += float64(i) * scores[i]
			weight += scores[i]
		}
		pos := origin + int(math.Round(sum/weight))
		if n := len(out); n > 0 && pos-out[n-1] < minCell {
			out[n-1] = (out[n-1] + pos) / 2
			continue
		}
		out = append(out, pos)
	}
	return out
}

// cellStats is what the interior of a cell shows.
type cellStats struct {
	color   rgb
	hasText bool
}

// textContrast is how much darker than the cell's median a pixel must be to
// count as text; halo is the band around the median kept for the color.
const (
	textContrast = 60
	halo         = 25
)

// cell measures the interior of bounds: it drops a margin for the borders,
// finds the dark text pixels and returns the per-channel median of the rest.
func (r *raster) cell(bounds image.Rectangle) cellStats {
	m := max(3, min(bounds.Dx(), bounds.Dy())/6)
	in := bounds.Inset(m)
	if in.Empty() {
		in = bounds.Inset(1)
	}
	if in.Empty() {
		return cellStats{color: rgb{255, 255, 255}}
	}
	var lumas [256]int
	for y := in.Min.Y; y < in.Max.Y; y++ {
		for x := in.Min.X; x < in.Max.X; x++ {
			lumas[r.at(x, y).luma()]++
		}
	}
	total := in.Dx() * in.Dy()
	med := medianIndex(lumas[:], total)
	textCount := 0
	for v := range max(med-textContrast, 0) {
		textCount += lumas[v]
	}

	var hr, hg, hb [256]int
	kept := 0
	for y := in.Min.Y; y < in.Max.Y; y++ {
		for x := in.Min.X; x < in.Max.X; x++ {
			p := r.at(x, y)
			if l := p.luma(); l < med-halo || l > med+halo {
				continue
			}
			hr[p.r]++
			hg[p.g]++
			hb[p.b]++
			kept++
		}
	}
	return cellStats{
		color:   rgb{medianByte(hr[:], kept), medianByte(hg[:], kept), medianByte(hb[:], kept)},
		hasText: textCount >= max(3, total/200),
	}
}

// medianIndex returns the median value of a histogram holding total samples.
func medianIndex(hist []int, total int) int {
	seen := 0
	for v, n := range hist {
		seen += n
		if 2*seen > total {
			return v
		}
	}
	return len(hist) - 1
}

// medianByte is medianIndex for a 256-bin channel histogram.
func medianByte(hist []int, total int) uint8 {
	seen := 0
	var v uint8
	for {
		seen += hist[v]
		if 2*seen > total || v == 255 {
			return v
		}
		v++
	}
}
