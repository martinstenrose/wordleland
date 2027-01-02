// Package picture turns an image somebody supplied into the ones the site
// serves: small squares with nothing in the file but the pixels.
package picture

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // registers the decoder: a Gravatar may be one
	"image/jpeg"
	"image/png"
	"sync"
)

const (
	// MaxBytes bounds the file as supplied.
	MaxBytes = 10 << 20

	// maxPixels bounds what the file unpacks to, which its size says
	// nothing about: a few kilobytes of PNG can declare a picture that
	// takes gigabytes to hold. Room for the 24 megapixels a phone takes
	// by default.
	maxPixels = 25_000_000

	// Size is the side of the square kept, in pixels. A smaller picture is
	// kept at its own size.
	Size = 512
)

var (
	// ErrFormat is a file that cannot be read as a picture.
	ErrFormat = errors.New("not a picture that can be read")
	// ErrTooLarge is a file over MaxBytes.
	ErrTooLarge = errors.New("file is too large")
	// ErrTooManyPixels is a picture too big to unpack.
	ErrTooManyPixels = errors.New("picture has too many pixels")
)

// The parts of a picture that can be kept: three down a tall one, three
// across a wide one.
const (
	Top    = "top"
	Left   = "left"
	Middle = "middle"
	Right  = "right"
	Bottom = "bottom"
)

// Cut is a square cut out of a picture, ready to store and serve.
type Cut struct {
	Name        string
	ContentType string
	Data        []byte
}

// decoding admits one picture at a time. Unpacked, the largest one allowed
// takes a few hundred megabytes, and the box this runs on may not have that
// several times over.
var decoding sync.Mutex

// Cuts makes the squares a picture can become, each at most Size a side: the
// middle one alone when it is square already, and otherwise three, from the
// top or the left.
//
// Every one is encoded afresh. What was supplied is never served: a photo
// carries where it was taken, and a file made to be read as something other
// than a picture does not survive becoming pixels. An animation keeps its
// first frame.
func Cuts(data []byte) ([]Cut, error) {
	if len(data) > MaxBytes {
		return nil, ErrTooLarge
	}
	// The header alone, before anything is unpacked.
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		return nil, ErrTooManyPixels
	}

	decoding.Lock()
	defer decoding.Unlock()

	small, err := shrink(data)
	if err != nil {
		return nil, err
	}
	// Turned before it is cut, so that the top is the top as it is seen.
	small = upright(small, orientation(data))

	w, h := small.Rect.Dx(), small.Rect.Dy()
	side := min(w, h)
	names := []string{Top, Middle, Bottom}
	if w > h {
		names = []string{Left, Middle, Right}
	}
	// Within two hundredths of square is square: three cuts nobody could
	// tell apart are not a question worth asking.
	if max(w, h)*50 <= side*51 {
		names = []string{Middle}
	}

	cuts := make([]Cut, 0, len(names))
	for i, name := range names {
		at := image.Pt((w-side)/2, (h-side)/2)
		if len(names) > 1 {
			at = image.Pt((w-side)*i/2, (h-side)*i/2)
		}
		part := small.SubImage(image.Rectangle{Min: at, Max: at.Add(image.Pt(side, side))}).(*image.RGBA)
		cut, err := encode(name, part)
		if err != nil {
			return nil, err
		}
		cuts = append(cuts, cut)
	}
	return cuts, nil
}

func encode(name string, img *image.RGBA) (Cut, error) {
	var out bytes.Buffer
	// JPEG for a photo; PNG only for what JPEG cannot carry, which is a
	// transparent ground.
	if img.Opaque() {
		if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 88}); err != nil {
			return Cut{}, fmt.Errorf("encode picture: %w", err)
		}
		return Cut{Name: name, ContentType: "image/jpeg", Data: out.Bytes()}, nil
	}
	if err := png.Encode(&out, img); err != nil {
		return Cut{}, fmt.Errorf("encode picture: %w", err)
	}
	return Cut{Name: name, ContentType: "image/png", Data: out.Bytes()}, nil
}

// shrink decodes a picture and scales it until its shorter side is Size.
//
// Each pixel is the plain average of those it covers. That is the right
// filter for making a picture smaller and no use for making one larger, which
// is why this never does; it saves a dependency on golang.org/x/image.
func shrink(data []byte) (*image.RGBA, error) {
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	// Every type the three decoders return has this; At would allocate for
	// each of several million pixels.
	src, ok := decoded.(image.RGBA64Image)
	if !ok {
		return nil, fmt.Errorf("%w: %T", ErrFormat, decoded)
	}

	// A GIF's first frame may be smaller than the picture it declared.
	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	if side == 0 {
		return nil, fmt.Errorf("%w: no pixels", ErrFormat)
	}
	size := min(side, Size)
	w, h := b.Dx()*size/side, b.Dy()*size/side

	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		y0, y1 := b.Min.Y+y*b.Dy()/h, b.Min.Y+(y+1)*b.Dy()/h
		for x := range w {
			x0, x1 := b.Min.X+x*b.Dx()/w, b.Min.X+(x+1)*b.Dx()/w
			var r, g, bl, a uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					c := src.RGBA64At(sx, sy)
					r, g, bl, a = r+uint64(c.R), g+uint64(c.G), bl+uint64(c.B), a+uint64(c.A)
				}
			}
			n := uint64((y1-y0)*(x1-x0)) * 257 // 16 bits a channel to 8
			dst.SetRGBA(x, y, color.RGBA{uint8(r / n), uint8(g / n), uint8(bl / n), uint8(a / n)})
		}
	}
	return dst, nil
}

// upright undoes an EXIF orientation. A phone writes the picture as its sensor
// saw it and notes which way up it was held, so without this a portrait lies
// on its side.
func upright(src *image.RGBA, orientation int) *image.RGBA {
	if orientation <= 1 || orientation > 8 {
		return src
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	if orientation >= 5 { // lying down
		w, h = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			sx, sy := x, y
			switch orientation {
			case 2:
				sx = w - 1 - x
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sy = h - 1 - y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, w-1-x
			case 7:
				sx, sy = h-1-y, w-1-x
			case 8:
				sx, sy = h-1-y, x
			}
			dst.SetRGBA(x, y, src.RGBAAt(sx, sy))
		}
	}
	return dst
}

// orientation reads the EXIF orientation out of a JPEG, 1 to 8, or 0 when
// there is none to read. The standard library decodes the pixels and ignores
// the note beside them.
func orientation(data []byte) int {
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xD8 {
		return 0
	}
	// Segments: a marker, then a length that counts itself.
	for data = data[2:]; len(data) >= 4 && data[0] == 0xFF; {
		marker, size := data[1], int(binary.BigEndian.Uint16(data[2:]))
		if marker == 0xDA || size < 2 || len(data) < 2+size { // 0xDA: pixels from here on
			return 0
		}
		body := data[4 : 2+size]
		if tiff, ok := bytes.CutPrefix(body, []byte("Exif\x00\x00")); ok && marker == 0xE1 {
			return tiffOrientation(tiff)
		}
		data = data[2+size:]
	}
	return 0
}

func tiffOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 0
	}
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 0
	}
	// The first directory: a count, then entries of twelve bytes.
	at := uint64(order.Uint32(tiff[4:]))
	if at+2 > uint64(len(tiff)) {
		return 0
	}
	count, entries := int(order.Uint16(tiff[at:])), tiff[at+2:]
	for ; count > 0 && len(entries) >= 12; count-- {
		if order.Uint16(entries) == 0x0112 {
			return int(order.Uint16(entries[8:]))
		}
		entries = entries[12:]
	}
	return 0
}
