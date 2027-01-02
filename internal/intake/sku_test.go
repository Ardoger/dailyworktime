package intake

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/store"
)

var (
	red   = color.RGBA{R: 255, A: 255}
	green = color.RGBA{G: 255, A: 255}
	blue  = color.RGBA{B: 255, A: 255}
	white = color.RGBA{R: 255, G: 255, B: 255, A: 255}
)

// quadrants draws red and green over blue and white, so every turn and mirror
// of the image looks different.
func quadrants(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	fill := func(r image.Rectangle, c color.Color) {
		draw.Draw(img, r, image.NewUniform(c), image.Point{}, draw.Src)
	}
	fill(image.Rect(0, 0, w/2, h/2), red)
	fill(image.Rect(w/2, 0, w, h/2), green)
	fill(image.Rect(0, h/2, w/2, h), blue)
	fill(image.Rect(w/2, h/2, w, h), white)
	return img
}

// corners names the colour at the centre of each quadrant, in reading order.
func corners(img image.Image) string {
	b := img.Bounds()
	var out strings.Builder
	for _, p := range []image.Point{{X: 1, Y: 1}, {X: 3, Y: 1}, {X: 1, Y: 3}, {X: 3, Y: 3}} {
		r, g, bl, _ := img.At(b.Min.X+p.X*b.Dx()/4, b.Min.Y+p.Y*b.Dy()/4).RGBA()
		const mid = 0x8000
		switch {
		case r > mid && g > mid && bl > mid:
			out.WriteByte('W')
		case r > mid && g < mid && bl < mid:
			out.WriteByte('R')
		case r < mid && g > mid && bl < mid:
			out.WriteByte('G')
		case r < mid && g < mid && bl > mid:
			out.WriteByte('B')
		default:
			out.WriteByte('?')
		}
	}
	return out.String()
}

func jpegOf(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func pngOf(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

const exifMarker = "GPS-19.4326"

// withExif adds to a JPEG an EXIF block with its orientation and a text that
// must not survive.
func withExif(data []byte, order binary.AppendByteOrder, orientation uint16) []byte {
	tiff := []byte("II")
	if order.String() == binary.BigEndian.String() {
		tiff = []byte("MM")
	}
	tiff = order.AppendUint16(tiff, 42)
	tiff = order.AppendUint32(tiff, 8)
	tiff = order.AppendUint16(tiff, 2) // entries
	for _, e := range [][2]uint16{{0x0100, 77}, {0x0112, orientation}} {
		tiff = order.AppendUint16(tiff, e[0])
		tiff = order.AppendUint16(tiff, 3) // SHORT
		tiff = order.AppendUint32(tiff, 1)
		tiff = order.AppendUint16(tiff, e[1])
		tiff = order.AppendUint16(tiff, 0)
	}
	tiff = order.AppendUint32(tiff, 0)
	payload := append([]byte("Exif\x00\x00"), tiff...)
	payload = append(payload, exifMarker...)
	out := append([]byte{}, data[:2]...)
	out = append(out, 0xff, 0xe1)
	out = binary.BigEndian.AppendUint16(out, uint16(len(payload)+2)) // #nosec G115 -- a few dozen bytes
	out = append(out, payload...)
	return append(out, data[2:]...)
}

func tempRoot(t *testing.T) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

// savedPhoto saves data and returns the stored bytes and the decoded image.
func savedPhoto(t *testing.T, data []byte) ([]byte, image.Image) {
	t.Helper()
	root := tempRoot(t)
	rel, err := SaveSKUPhoto(root, data)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^skus/[0-9a-f]{32}\.jpg$`).MatchString(rel) {
		t.Fatalf("path = %q", rel)
	}
	saved, err := root.ReadFile(filepath.FromSlash(rel))
	if err != nil {
		t.Fatal(err)
	}
	img, format, err := image.Decode(bytes.NewReader(saved))
	if err != nil || format != "jpeg" {
		t.Fatalf("saved photo: format %q, %v", format, err)
	}
	return saved, img
}

func TestSaveSKUPhotoSize(t *testing.T) {
	for name, tc := range map[string]struct{ w, h, wantW, wantH int }{
		"small keeps its size": {400, 300, 400, 300},
		"exact limit":          {1280, 1280, 1280, 1280},
		"landscape":            {2560, 1280, 1280, 640},
		"portrait":             {1000, 2000, 640, 1280},
		"uneven ratio":         {1500, 1100, 1280, 939},
		"very thin":            {4000, 1, 1280, 1},
	} {
		t.Run(name, func(t *testing.T) {
			_, img := savedPhoto(t, pngOf(t, quadrants(tc.w, tc.h)))
			if b := img.Bounds(); b.Dx() != tc.wantW || b.Dy() != tc.wantH {
				t.Fatalf("size = %dx%d, want %dx%d", b.Dx(), b.Dy(), tc.wantW, tc.wantH)
			}
			if got := corners(img); tc.h > 1 && got != "RGBW" {
				t.Errorf("corners = %s, want RGBW", got)
			}
		})
	}
}

func TestSaveSKUPhotoAppliesExifOrientationAndDropsMetadata(t *testing.T) {
	plain := jpegOf(t, quadrants(1600, 800))
	// The pixels are stored as RGBW; each orientation says how to read them.
	want := []string{1: "RGBW", 2: "GRWB", 3: "WBGR", 4: "BWRG", 5: "RBGW", 6: "BRWG", 7: "WGBR", 8: "GWRB", 9: "RGBW"}
	for o := uint16(1); int(o) < len(want); o++ {
		for _, order := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
			saved, img := savedPhoto(t, withExif(plain, order, o))
			wantW, wantH := 1280, 640
			if o >= 5 && o <= 8 {
				wantW, wantH = 640, 1280
			}
			if b := img.Bounds(); b.Dx() != wantW || b.Dy() != wantH {
				t.Errorf("orientation %d (%s): size %v", o, order, b)
			}
			if got := corners(img); got != want[o] {
				t.Errorf("orientation %d (%s): corners %s, want %s", o, order, got, want[o])
			}
			if bytes.Contains(saved, []byte("Exif")) || bytes.Contains(saved, []byte(exifMarker)) {
				t.Errorf("orientation %d (%s): metadata survived", o, order)
			}
		}
	}
}

func TestExifOrientationIgnoresBrokenBlocks(t *testing.T) {
	full := withExif(jpegOf(t, quadrants(16, 16)), binary.LittleEndian, 6)
	if got := exifOrientation(full); got != 6 {
		t.Fatalf("orientation = %d, want 6", got)
	}
	// Cut anywhere it must not panic.
	for n := range full {
		exifOrientation(full[:n])
	}
	const tiffStart = 2 + 4 + 6
	for n := range len(full) - tiffStart {
		tiffOrientation(full[tiffStart : tiffStart+n])
	}
	far := bytes.Clone(full)
	binary.LittleEndian.PutUint32(far[tiffStart+4:], 0xffffffff)
	if got := exifOrientation(far); got != 1 {
		t.Errorf("IFD out of range: %d, want 1", got)
	}
}

func TestSaveSKUPhotoFlattensTransparencyOnWhite(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 100, 100)) // transparent black
	draw.Draw(img, image.Rect(0, 0, 50, 100), image.NewUniform(color.NRGBA{A: 128}), image.Point{}, draw.Src)
	_, got := savedPhoto(t, pngOf(t, img))
	if r, g, b, _ := got.At(75, 50).RGBA(); r>>8 < 250 || g>>8 < 250 || b>>8 < 250 {
		t.Errorf("transparent pixel = %d %d %d, want white", r>>8, g>>8, b>>8)
	}
	if r, _, _, _ := got.At(25, 50).RGBA(); r>>8 < 120 || r>>8 > 135 {
		t.Errorf("half transparent black = %d, want mid grey", r>>8)
	}
}

// webpOf joins chunks into a WebP file.
func webpOf(chunks ...[]byte) []byte {
	body := append([]byte("WEBP"), bytes.Join(chunks, nil)...)
	out := binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(body))) // #nosec G115 -- a few dozen bytes
	return append(out, body...)
}

func webpChunk(id string, data []byte) []byte {
	out := binary.LittleEndian.AppendUint32([]byte(id), uint32(len(data))) // #nosec G115 -- a few bytes
	out = append(out, data...)
	if len(data)%2 == 1 {
		out = append(out, 0)
	}
	return out
}

func TestSaveSKUPhotoRejections(t *testing.T) {
	// A VP8X canvas of 1×1 over a lossless frame of 16384×16384.
	bomb := webpOf(
		webpChunk("VP8X", make([]byte, 10)),
		webpChunk("VP8L", binary.LittleEndian.AppendUint32([]byte{0x2f}, 0x3fff|0x3fff<<14)),
	)
	if _, cfg, err := Check(bomb); err != nil || cfg.Width != 1 {
		t.Fatalf("the bomb must pass Check to prove anything: %+v, %v", cfg, err)
	}
	huge := webpOf(webpChunk("VP8L", binary.LittleEndian.AppendUint32([]byte{0x2f}, 7999|7999<<14)))
	photo := jpegOf(t, quadrants(64, 64))
	for name, tc := range map[string]struct {
		data []byte
		want error
	}{
		"not an image":           {[]byte("not an image"), ErrType},
		"over 10 MB":             {make([]byte, MaxBytes+1), ErrTooLarge},
		"64 megapixels":          {huge, ErrDimensions},
		"frame over its canvas":  {bomb, ErrType},
		"truncated after header": {photo[:len(photo)/2], ErrType},
	} {
		root := tempRoot(t)
		if _, err := SaveSKUPhoto(root, tc.data); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tc.want)
		}
		if n := photoCount(t, root); n != 0 {
			t.Errorf("%s: left %d files", name, n)
		}
	}
}

func photoCount(t *testing.T, root *os.Root) int {
	t.Helper()
	d, err := root.Open(SKUDir)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	names, err := d.Readdirnames(-1)
	if err != nil {
		t.Fatal(err)
	}
	return len(names)
}

// fakeSKUs knows the active employee 7 and the inactive 8.
type fakeSKUs struct {
	err     error
	saved   []store.SKUEntry
	adminID *int64
}

func (f *fakeSKUs) Employee(_ context.Context, id int64) (store.Employee, error) {
	if id != 7 && id != 8 {
		return store.Employee{}, store.ErrNotFound
	}
	return store.Employee{ID: id, DisplayName: "Lola", Active: id == 7}, nil
}

func (f *fakeSKUs) CreateSKUEntry(ctx context.Context, adminID *int64, e store.SKUEntry) (store.SKUEntry, error) {
	if err := errors.Join(f.err, ctx.Err()); err != nil {
		return store.SKUEntry{}, err
	}
	f.adminID = adminID
	f.saved = append(f.saved, e)
	return e, nil
}

func TestRegisterSKU(t *testing.T) {
	at := time.Date(2026, time.December, 15, 16, 0, 0, 0, time.UTC)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	photo := pngOf(t, quadrants(20, 20))
	id := func(n int64) *int64 { return &n }
	lola := SKUAuthor{EmployeeID: id(7)}
	good := SKUCapture{SKU: "7501055300075", Price: "19.90", Photo: photo}

	setup := func(t *testing.T, insertErr error) (*SKUService, *fakeSKUs, *os.Root) {
		f, root := &fakeSKUs{err: insertErr}, tempRoot(t)
		return NewSKUs(f, root, func() time.Time { return at }, quiet), f, root
	}

	t.Run("employee", func(t *testing.T) {
		svc, f, root := setup(t, nil)
		e, err := svc.Register(context.Background(), lola, good)
		if err != nil {
			t.Fatal(err)
		}
		if e.SavedBy != "Lola" || e.EmployeeID == nil || *e.EmployeeID != 7 || f.adminID != nil || e.Price != "19.90" || !e.CreatedAt.Equal(at) {
			t.Errorf("entry = %+v, admin %v", e, f.adminID)
		}
		if _, err := root.Stat(filepath.FromSlash(e.PhotoPath)); err != nil {
			t.Error(err)
		}
	})
	t.Run("admin", func(t *testing.T) {
		svc, f, _ := setup(t, nil)
		e, err := svc.Register(context.Background(), SKUAuthor{AdminID: id(3)}, good)
		if err != nil {
			t.Fatal(err)
		}
		if e.SavedBy != adminSavedBy || e.EmployeeID != nil || f.adminID == nil || *f.adminID != 3 {
			t.Errorf("entry = %+v, admin %v", e, f.adminID)
		}
	})
	t.Run("a failed insert leaves no photo", func(t *testing.T) {
		boom := errors.New("boom")
		svc, _, root := setup(t, boom)
		if _, err := svc.Register(context.Background(), lola, good); !errors.Is(err, boom) {
			t.Fatalf("err = %v", err)
		}
		if n := photoCount(t, root); n != 0 {
			t.Errorf("%d orphan photos", n)
		}
	})
	t.Run("a caller that hangs up does not cancel the insert", func(t *testing.T) {
		svc, f, _ := setup(t, nil)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := svc.Register(ctx, lola, good); err != nil || len(f.saved) != 1 {
			t.Errorf("saved %d, %v", len(f.saved), err)
		}
	})
	t.Run("rejections", func(t *testing.T) {
		svc, f, root := setup(t, nil)
		check := func(name string, by SKUAuthor, c SKUCapture, want error) {
			t.Helper()
			if _, err := svc.Register(context.Background(), by, c); !errors.Is(err, want) {
				t.Errorf("%s: err = %v, want %v", name, err, want)
			}
		}
		for _, sku := range []string{"", "abc", "12 3", "-1", "1\n", "١٢٣", strings.Repeat("1", 33), "' OR 1=1 --"} {
			check("sku "+sku, lola, SKUCapture{SKU: sku, Price: "1", Photo: photo}, ErrSKU)
		}
		for _, price := range []string{"", "-1", "+1", "1.", ".5", "1.999", "1,50", "1e3", "NaN", "Infinity", "0x10", " 1", "1\n", "10000000000"} {
			check("price "+price, lola, SKUCapture{SKU: "1", Price: price, Photo: photo}, ErrPrice)
		}
		check("no photo", lola, SKUCapture{SKU: "1", Price: "1"}, ErrType)
		check("no author", SKUAuthor{}, good, ErrSKUAuthor)
		check("two authors", SKUAuthor{EmployeeID: id(7), AdminID: id(3)}, good, ErrSKUAuthor)
		check("inactive employee", SKUAuthor{EmployeeID: id(8)}, good, ErrSKUAuthor)
		check("deleted employee", SKUAuthor{EmployeeID: id(9)}, good, ErrSKUAuthor)
		if n := photoCount(t, root); n != 0 || len(f.saved) != 0 {
			t.Errorf("rejections left %d photos and %d entries", n, len(f.saved))
		}
	})
}
