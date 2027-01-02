package picture

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var (
	red    = color.RGBA{255, 0, 0, 255}
	green  = color.RGBA{0, 255, 0, 255}
	blue   = color.RGBA{0, 0, 255, 255}
	yellow = color.RGBA{255, 255, 0, 255}
)

// quarters is a picture with a colour in each corner: red and green above,
// blue and yellow below.
func quarters(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := [2][2]color.RGBA{{red, green}, {blue, yellow}}[y*2/h][x*2/w]
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatalf("encode: %v", err)
	}
	return b.Bytes()
}

func encodeJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatalf("encode: %v", err)
	}
	return b.Bytes()
}

// withEXIF puts an EXIF segment saying which way up the picture is, and a
// marker to look for afterwards, into a JPEG.
func withEXIF(jpg []byte, order binary.AppendByteOrder, orientation uint16) []byte {
	tiff := []byte("MM")
	if order.String() == "LittleEndian" {
		tiff = []byte("II")
	}
	tiff = order.AppendUint16(tiff, 42)
	tiff = order.AppendUint32(tiff, 8)
	tiff = order.AppendUint16(tiff, 2)
	for _, tag := range []struct{ id, value uint16 }{{0x0100, 7}, {0x0112, orientation}} {
		tiff = order.AppendUint16(tiff, tag.id)
		tiff = order.AppendUint16(tiff, 3)
		tiff = order.AppendUint32(tiff, 1)
		tiff = order.AppendUint16(tiff, tag.value)
		tiff = order.AppendUint16(tiff, 0)
	}
	body := append([]byte("Exif\x00\x00"), tiff...)
	body = append(body, "SECRET-PLACE"...)
	out := append([]byte{}, jpg[:2]...)
	out = append(out, 0xFF, 0xE1)
	out = binary.BigEndian.AppendUint16(out, uint16(len(body)+2))
	out = append(out, body...)
	return append(out, jpg[2:]...)
}

func decode(t *testing.T, img Cut) image.Image {
	t.Helper()
	got, format, err := image.Decode(bytes.NewReader(img.Data))
	if err != nil {
		t.Fatalf("decode the result: %v", err)
	}
	if img.ContentType != "image/"+format {
		t.Errorf("content type %q on a %s", img.ContentType, format)
	}
	return got
}

// corners names the colour in each corner: top left, top right, bottom left,
// bottom right.
func corners(img image.Image) string {
	b := img.Bounds()
	q := b.Dx() / 4
	var s strings.Builder
	for _, p := range []image.Point{{q, q}, {3 * q, q}, {q, 3 * q}, {3 * q, 3 * q}} {
		r, g, bl, _ := img.At(b.Min.X+p.X, b.Min.Y+p.Y).RGBA()
		switch hi := uint32(0xC000); {
		case r > hi && g > hi:
			s.WriteByte('Y')
		case r > hi:
			s.WriteByte('R')
		case g > hi:
			s.WriteByte('G')
		case bl > hi:
			s.WriteByte('B')
		default:
			s.WriteByte('?')
		}
	}
	return s.String()
}

// only makes the one cut a square picture has.
func only(t *testing.T, data []byte) Cut {
	t.Helper()
	cuts, err := Cuts(data)
	if err != nil {
		t.Fatalf("Cuts: %v", err)
	}
	if len(cuts) != 1 {
		t.Fatalf("%d cuts, want one", len(cuts))
	}
	return cuts[0]
}

func TestASquarePictureIsScaledDownAndNeverUp(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		w, h, want int
	}{
		{"large", 1000, 1000, Size},
		{"small", 40, 40, 40},
		{"one pixel", 1, 1, 1},
		{"all but square", 1000, 1015, Size},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := decode(t, only(t, encodePNG(t, quarters(tc.w, tc.h))))
			if b := got.Bounds(); b.Dx() != tc.want || b.Dy() != tc.want {
				t.Errorf("size = %v, want %d square", b, tc.want)
			}
			if tc.want > 1 && corners(got) != "RGBY" {
				t.Errorf("corners = %s, want RGBY", corners(got))
			}
		})
	}
}

// bands is a picture three squares long, red, green and blue from the top or
// the left.
func bands(side int, tall bool) *image.RGBA {
	r := image.Rect(0, 0, 3*side, side)
	if tall {
		r = image.Rect(0, 0, side, 3*side)
	}
	img := image.NewRGBA(r)
	for y := range r.Dy() {
		for x := range r.Dx() {
			img.SetRGBA(x, y, []color.RGBA{red, green, blue}[max(x, y)/side])
		}
	}
	return img
}

func describe(t *testing.T, cuts []Cut) string {
	t.Helper()
	var s []string
	for _, c := range cuts {
		img := decode(t, c)
		if b := img.Bounds(); b.Dx() != b.Dy() || b.Dx() > Size {
			t.Errorf("%s is %v, want a square within %d", c.Name, b, Size)
		}
		s = append(s, c.Name+" "+corners(img))
	}
	return strings.Join(s, ", ")
}

func TestAPictureThatIsNotSquareHasThreeCuts(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		tall bool
		want string
	}{
		{true, "top RRRR, middle GGGG, bottom BBBB"},
		{false, "left RRRR, middle GGGG, right BBBB"},
	} {
		for _, side := range []int{100, 700} {
			cuts, err := Cuts(encodePNG(t, bands(side, tc.tall)))
			if err != nil {
				t.Fatalf("Cuts: %v", err)
			}
			if got := describe(t, cuts); got != tc.want {
				t.Errorf("side %d: %s, want %s", side, got, tc.want)
			}
		}
	}
}

// The top is the top as the picture is seen, not as the sensor wrote it: a
// portrait off a phone is stored lying down.
func TestCutsAreMadeOnceThePhotoIsUpright(t *testing.T) {
	t.Parallel()

	lying := encodeJPEG(t, bands(100, false))
	for orientation, want := range map[uint16]string{
		1: "left RRRR, middle GGGG, right BBBB",
		3: "left BBBB, middle GGGG, right RRRR",
		6: "top RRRR, middle GGGG, bottom BBBB",
		8: "top BBBB, middle GGGG, bottom RRRR",
	} {
		cuts, err := Cuts(withEXIF(lying, binary.BigEndian, orientation))
		if err != nil {
			t.Fatalf("Cuts: %v", err)
		}
		if got := describe(t, cuts); got != want {
			t.Errorf("orientation %d: %s, want %s", orientation, got, want)
		}
	}
}

func TestAPhotoIsTurnedUpright(t *testing.T) {
	t.Parallel()

	// What RG/BY as stored should look like under each orientation.
	want := map[uint16]string{
		0: "RGBY", 1: "RGBY", 2: "GRYB", 3: "YBGR", 4: "BYRG",
		5: "RBGY", 6: "BRYG", 7: "YGBR", 8: "GYRB", 9: "RGBY",
	}
	jpg := encodeJPEG(t, quarters(200, 200))
	for orientation, corner := range want {
		for _, order := range []binary.AppendByteOrder{binary.BigEndian, binary.LittleEndian} {
			if got := corners(decode(t, only(t, withEXIF(jpg, order, orientation)))); got != corner {
				t.Errorf("orientation %d (%s) = %s, want %s", orientation, order, got, corner)
			}
		}
	}
}

func TestCutsDropWhatIsNotPixels(t *testing.T) {
	t.Parallel()

	in := withEXIF(encodeJPEG(t, quarters(50, 50)), binary.BigEndian, 1)
	if !bytes.Contains(in, []byte("SECRET-PLACE")) {
		t.Fatal("the fixture carries no metadata")
	}
	out := only(t, in)
	if bytes.Contains(out.Data, []byte("SECRET-PLACE")) || bytes.Contains(out.Data, []byte("Exif")) {
		t.Error("the photo's metadata survived")
	}
}

func TestCutsKeepTransparency(t *testing.T) {
	t.Parallel()

	out := only(t, encodePNG(t, image.NewRGBA(image.Rect(0, 0, 500, 500))))
	if out.ContentType != "image/png" {
		t.Errorf("content type = %q, want a PNG", out.ContentType)
	}
	if _, _, _, a := decode(t, out).At(10, 10).RGBA(); a != 0 {
		t.Errorf("alpha = %d, want 0", a)
	}
}

// A GIF's first frame may sit anywhere inside the picture it declares.
func TestCutsTakeAGIFFrameAwayFromTheOrigin(t *testing.T) {
	t.Parallel()

	frame := image.NewPaletted(image.Rect(30, 40, 60, 70), color.Palette{red})
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, &gif.GIF{
		Image: []*image.Paletted{frame}, Delay: []int{0},
		Config: image.Config{Width: 100, Height: 100, ColorModel: frame.Palette},
	}); err != nil {
		t.Fatalf("encode: %v", err)
	}
	out := only(t, b.Bytes())
	if got := corners(decode(t, out)); got != "RRRR" {
		t.Errorf("corners = %s, want RRRR", got)
	}
}

func TestCutsRefuse(t *testing.T) {
	t.Parallel()

	whole := encodePNG(t, quarters(100, 100))
	// A few dozen bytes that declare a picture nobody could hold.
	bomb := bytes.Clone(whole)
	binary.BigEndian.PutUint32(bomb[16:], 100_000)
	binary.BigEndian.PutUint32(bomb[20:], 100_000)
	binary.BigEndian.PutUint32(bomb[29:], crc32.ChecksumIEEE(bomb[12:29]))

	for _, tc := range []struct {
		name string
		in   []byte
		want error
	}{
		{"nothing", nil, ErrFormat},
		{"svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script/></svg>`), ErrFormat},
		{"cut short", whole[:len(whole)/2], ErrFormat},
		{"too many pixels", bomb, ErrTooManyPixels},
		{"too many bytes", append(bytes.Clone(whole), make([]byte, MaxBytes)...), ErrTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := Cuts(tc.in); !errors.Is(err, tc.want) {
				t.Errorf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

// The reader of the note walks offsets the file supplies.
func FuzzOrientation(f *testing.F) {
	var b bytes.Buffer
	_ = jpeg.Encode(&b, quarters(8, 8), nil)
	f.Add(withEXIF(b.Bytes(), binary.BigEndian, 6))
	f.Add(withEXIF(b.Bytes(), binary.LittleEndian, 3))
	f.Fuzz(func(_ *testing.T, data []byte) { orientation(data) })
}

func TestGravatarFetch(t *testing.T) {
	t.Parallel()

	picture := encodePNG(t, quarters(Size, Size))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// sha256 of reader@example.tld.
		const known = "/avatar/553f022689e5a736c9b8cd4ea9ae765b5773f16d9fe0a3608161e44b05acfaec"
		switch {
		case r.URL.Query().Get("d") != "404":
			t.Errorf("query = %q, want no placeholder", r.URL.RawQuery)
		case r.URL.Path == known:
			_, _ = w.Write(picture)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	g := NewGravatar(srv.URL)

	out, err := g.Fetch(context.Background(), " Reader@Example.tld ")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if got := corners(decode(t, out)); got != "RGBY" {
		t.Errorf("corners = %s, want RGBY", got)
	}
	if _, err := g.Fetch(context.Background(), "nobody@example.tld"); !errors.Is(err, ErrNoGravatar) {
		t.Errorf("error = %v, want ErrNoGravatar", err)
	}
}

func TestGravatarFailures(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	g := NewGravatar(srv.URL)
	if _, err := g.Fetch(context.Background(), "reader@example.tld"); err == nil || errors.Is(err, ErrNoGravatar) {
		t.Errorf("a 503 gave %v, want a failure that is not ErrNoGravatar", err)
	}

	srv.Close()
	_, err := g.Fetch(context.Background(), "reader@example.tld")
	if err == nil {
		t.Fatal("no error from a server that is gone")
	}
	// The address's hash names a person, and errors are logged.
	if strings.Contains(err.Error(), "/avatar/") {
		t.Errorf("error carries the address's hash: %v", err)
	}
}
