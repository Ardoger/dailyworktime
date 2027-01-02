package intake

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"image"
	"image/draw"
	"image/jpeg"
	"os"
	"path/filepath"
	"sync"
)

// SKUDir is the folder of the product photos inside STORAGE_DIR.
const SKUDir = "skus"

const (
	// MaxSKUPixels caps the area of a product photo: MaxDimension alone would
	// let 64 megapixels through, up to half a gigabyte once decoded.
	MaxSKUPixels = 32_000_000

	skuMaxSide     = 1280
	skuJPEGQuality = 78
)

// skuDecode lets one photo be decoded at a time in the whole process, so the
// memory in use does not grow with the simultaneous uploads.
var skuDecode sync.Mutex

// SaveSKUPhoto validates data with Check and writes an optimized copy as
// skus/<random>.jpg inside root, returning its relative path. The copy is a
// JPEG of at most 1280 px per side, upright, on white and without metadata.
func SaveSKUPhoto(root *os.Root, data []byte) (string, error) {
	encoded, err := optimizeSKUPhoto(data)
	if err != nil {
		return "", err
	}
	buf := make([]byte, 16)
	_, _ = rand.Read(buf) // never fails (crypto/rand)
	name := hex.EncodeToString(buf) + ".jpg"
	if err := root.MkdirAll(SKUDir, 0o700); err != nil {
		return "", err
	}
	diskPath := filepath.Join(SKUDir, name)
	f, err := root.OpenFile(diskPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, err = f.Write(encoded)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = root.Remove(diskPath)
		return "", err
	}
	return SKUDir + "/" + name, nil
}

func optimizeSKUPhoto(data []byte) ([]byte, error) {
	kind, cfg, err := Check(data)
	if err != nil {
		return nil, err
	}
	if cfg.Width*cfg.Height > MaxSKUPixels {
		return nil, ErrDimensions
	}
	orientation := 1
	switch kind.Format {
	case "jpeg":
		orientation = exifOrientation(data)
	case "webp":
		if !webpFramesMatch(data, cfg.Width, cfg.Height) {
			return nil, ErrType
		}
	}

	skuDecode.Lock()
	defer skuDecode.Unlock()
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrType
	}
	b := img.Bounds()
	w, h := fitWithin(b.Dx(), b.Dy(), skuMaxSide)
	// JPEG cannot hold transparency, and re-encoding pixels drops every
	// metadata block (EXIF, GPS, comments).
	var out bytes.Buffer
	if err := jpeg.Encode(&out, orient(shrinkOnWhite(img, w, h), orientation), &jpeg.Options{Quality: skuJPEGQuality}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// fitWithin scales w×h down, keeping its proportions, so no side is over
// maxSide. A smaller image keeps its size.
func fitWithin(w, h, maxSide int) (int, int) {
	if w <= maxSide && h <= maxSide {
		return w, h
	}
	if w >= h {
		return maxSide, max(1, (h*maxSide+w/2)/w)
	}
	return max(1, (w*maxSide+h/2)/h), maxSide
}

// shrinkOnWhite draws src over white scaled down to dw×dh (never larger than
// src), averaging the source area under each pixel. It works one source row
// at a time, so besides src it only needs the small result. Areas are exact:
// a source pixel is dw×dh units and a result pixel w×h units.
func shrinkOnWhite(src image.Image, dw, dh int) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	row := image.NewRGBA(image.Rect(0, 0, w, 1))
	line := make([]int, dw*3) // the current source row, shrunk horizontally
	area := make([]int, dw*3) // the weighted rows of result row y so far
	y := 0
	for sy := range h {
		draw.Draw(row, row.Bounds(), image.White, image.Point{}, draw.Src)
		draw.Draw(row, row.Bounds(), src, image.Pt(b.Min.X, b.Min.Y+sy), draw.Over)
		clear(line)
		x := 0
		for sx := range w {
			px := row.Pix[sx*4 : sx*4+3]
			for from, to := sx*dw, (sx+1)*dw; from < to; {
				end := min(to, (x+1)*w)
				for c, v := range px {
					line[x*3+c] += (end - from) * int(v)
				}
				if from = end; from == (x+1)*w {
					x++
				}
			}
		}
		for from, to := sy*dh, (sy+1)*dh; from < to; {
			end := min(to, (y+1)*h)
			for i, v := range line {
				area[i] += (end - from) * v
			}
			if from = end; from == (y+1)*h {
				pix := dst.Pix[y*dst.Stride:]
				for i, v := range area {
					pix[i/3*4+i%3] = uint8((v + w*h/2) / (w * h)) // #nosec G115 -- an average of bytes is a byte
				}
				for i := range dw {
					pix[i*4+3] = 0xff
				}
				clear(area)
				y++
			}
		}
	}
	return dst
}

// orient turns src upright according to its EXIF orientation (1 to 8).
func orient(src *image.RGBA, orientation int) *image.RGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	var from func(x, y int) (int, int) // the source pixel of each result pixel
	switch orientation {
	case 2: // mirrored
		from = func(x, y int) (int, int) { return w - 1 - x, y }
	case 3: // upside down
		from = func(x, y int) (int, int) { return w - 1 - x, h - 1 - y }
	case 4: // upside down and mirrored
		from = func(x, y int) (int, int) { return x, h - 1 - y }
	case 5: // transposed
		from = func(x, y int) (int, int) { return y, x }
	case 6: // needs a quarter turn clockwise
		from = func(x, y int) (int, int) { return y, h - 1 - x }
	case 7: // transposed over the other diagonal
		from = func(x, y int) (int, int) { return w - 1 - y, h - 1 - x }
	case 8: // needs a quarter turn counterclockwise
		from = func(x, y int) (int, int) { return w - 1 - y, x }
	default:
		return src
	}
	dw, dh := w, h
	if orientation >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		for x := range dw {
			dst.SetRGBA(x, y, src.RGBAAt(from(x, y)))
		}
	}
	return dst
}

// exifOrientation reads the EXIF orientation of a JPEG: phones store the
// sensor's pixels and say here how to turn them. Anything missing or
// malformed is 1, as stored.
func exifOrientation(data []byte) int {
	for i := 2; i+4 <= len(data) && data[i] == 0xff; {
		marker := data[i+1]
		if marker == 0xff { // fill byte
			i++
			continue
		}
		size := int(binary.BigEndian.Uint16(data[i+2:]))
		end := i + 2 + size
		if marker == 0xda || size < 2 || end > len(data) { // 0xda: the pixels start
			break
		}
		if marker == 0xe1 {
			if tiff, ok := bytes.CutPrefix(data[i+4:end], []byte("Exif\x00\x00")); ok {
				return tiffOrientation(tiff)
			}
		}
		i = end
	}
	return 1
}

func tiffOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1
	}
	start := int64(order.Uint32(tiff[4:]))
	if start+2 > int64(len(tiff)) {
		return 1
	}
	ifd := tiff[start:]
	entries := int(order.Uint16(ifd))
	for ifd = ifd[2:]; entries > 0 && len(ifd) >= 12; entries-- {
		const tagOrientation, typeShort = 0x0112, 3
		if order.Uint16(ifd) == tagOrientation {
			if v := order.Uint16(ifd[8:]); order.Uint16(ifd[2:]) == typeShort && v >= 1 && v <= 8 {
				return int(v)
			}
			return 1
		}
		ifd = ifd[12:]
	}
	return 1
}

// webpFramesMatch reports whether every frame of a WebP has the size its
// header declares. In the extended format image.DecodeConfig reads only the
// canvas size, and the decoder allocates what the frame says: without this a
// tiny file could declare 1×1 and decode to hundreds of megapixels.
func webpFramesMatch(data []byte, w, h int) bool {
	for i := int64(12); i+8 <= int64(len(data)); {
		size := int64(binary.LittleEndian.Uint32(data[i+4:]))
		chunk := data[i+8:]
		fw, fh := w, h
		switch string(data[i : i+4]) {
		case "VP8 ":
			if len(chunk) < 10 {
				return false
			}
			fw = int(binary.LittleEndian.Uint16(chunk[6:]) & 0x3fff)
			fh = int(binary.LittleEndian.Uint16(chunk[8:]) & 0x3fff)
		case "VP8L":
			if len(chunk) < 5 {
				return false
			}
			bits := binary.LittleEndian.Uint32(chunk[1:])
			fw, fh = int(bits&0x3fff)+1, int(bits>>14&0x3fff)+1
		}
		if fw != w || fh != h {
			return false
		}
		i += 8 + size + size%2 // chunks are padded to an even size
	}
	return true
}
