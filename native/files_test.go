package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"slices"
	"testing"
	"unicode/utf16"
	"unsafe"
)

// cube is a binary STL of 10 mm.
func cube() []byte {
	var b bytes.Buffer
	b.Write(make([]byte, 80))
	_ = binary.Write(&b, binary.LittleEndian, uint32(12))
	at := func(i int) [3]float32 {
		return [3]float32{float32(i&1) * 10, float32(i>>1&1) * 10, float32(i>>2&1) * 10}
	}
	for _, q := range [][4]int{{0, 2, 3, 1}, {4, 5, 7, 6}, {0, 1, 5, 4}, {2, 6, 7, 3}, {0, 4, 6, 2}, {1, 3, 7, 5}} {
		for _, t := range [][3]int{{q[0], q[1], q[2]}, {q[0], q[2], q[3]}} {
			_ = binary.Write(&b, binary.LittleEndian, [3]float32{})
			for _, v := range t {
				_ = binary.Write(&b, binary.LittleEndian, at(v))
			}
			_ = binary.Write(&b, binary.LittleEndian, uint16(0))
		}
	}
	return b.Bytes()
}

func TestModelIsDrawn(t *testing.T) {
	m, err := parseSTL(cube())
	if err != nil {
		t.Fatal(err)
	}
	covered := func(view []float64) (n int) {
		img := m.render(view, 200, 200, 1, 1)
		for i := 3; i < len(img.Pix); i += 4 {
			if img.Pix[i] > 128 {
				n++
			}
		}
		return
	}
	front, iso := covered([]float64{0, 0}), covered(defaultView)
	if front < 2000 || iso < 2000 || front > 39000 {
		t.Errorf("the cube covers %d and %d pixels", front, iso)
	}
	if r := math.Sqrt(float64(front)); math.Abs(r-math.Round(r)) > 0.6 {
		t.Logf("front view covers %d pixels", front)
	}
	for _, bad := range [][]byte{nil, []byte("solid x"), cube()[:200], []byte("not a model at all")} {
		if _, err := parseSTL(bad); err == nil {
			t.Errorf("%q is read as a model", bad)
		}
	}
}

func TestSVGIsDrawn(t *testing.T) {
	face, err := newTypesetter()
	if err != nil {
		t.Skip(err)
	}
	p := &painter{text: face, missing: map[string]int{}}
	draw := func(src string) *image.RGBA {
		o := list{alpha: 1}
		if !p.svg(&o, src, 100, 100) {
			return nil
		}
		s := scene{clean: true, items: []item{{prims: o.prims, x1: 100, y1: 100}}}
		img := image.NewRGBA(image.Rect(0, 0, 100, 100))
		s.draw(img, 1, 0, 0)
		return img
	}
	img := draw(`<svg viewBox="0 0 10 10"><style>.r{fill:#ff0000}</style><defs><linearGradient id="g"><stop offset="0" stop-color="blue"/><stop offset="1" stop-color="lime"/></linearGradient></defs>
		<rect class="r" width="5" height="5"/><g transform="translate(5 5)"><path d="M0 0h5v5h-5z" fill="url(#g)"/></g><circle cx="7.5" cy="2.5" r="2" fill="none" stroke="black"/></svg>`)
	if img == nil {
		t.Fatal("not drawn")
	}
	if c := img.RGBAAt(20, 20); c != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("class colour: %v", c)
	}
	if l, r := img.RGBAAt(53, 75), img.RGBAAt(97, 75); l.B < 200 || r.G < 200 {
		t.Errorf("gradient: %v … %v", l, r)
	}
	if img.RGBAAt(75, 25).A != 0 || img.RGBAAt(75, 5).A == 0 {
		t.Error("the circle is an outline")
	}
	for _, bad := range []string{"", "<svg", "<svg viewBox='0 0 0 0'/>", "<svg><path d='M0 0 L'/></svg>", "<svg><use href='#a' id='a'/></svg>"} {
		draw(bad) // must not crash or hang
	}
}

func TestScreenshotFromClipboard(t *testing.T) {
	var b bytes.Buffer
	for _, v := range []any{uint32(40), int32(2), int32(2), uint16(1), uint16(32), uint32(0), [5]uint32{}} {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	b.Write([]byte{0, 0, 9, 0, 0, 0, 8, 0, 7, 0, 0, 0, 0, 6, 0, 0}) // the lower row first; blue, green, red
	img := decodeDIB(b.Bytes())
	if img == nil || img.At(0, 0) != (color.RGBA{0, 0, 7, 255}) || img.At(0, 1) != (color.RGBA{9, 0, 0, 255}) {
		t.Errorf("read as %v", img)
	}
	if decodeDIB(b.Bytes()[:50]) != nil {
		t.Error("half a picture is accepted")
	}
}

func TestPhotoIsTurnedUpright(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 1))
	img.SetRGBA(0, 0, color.RGBA{255, 0, 0, 255})
	out := upright(img, 6) // the camera was turned: the left side is the top
	if out.Bounds().Dx() != 1 || out.At(0, 0) != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("%v, top %v", out.Bounds(), out.At(0, 0))
	}
	exif := append([]byte{0xff, 0xd8, 0xff, 0xe1, 0, 34}, "Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00"...)
	if o := orientation(exif); o != 6 {
		t.Errorf("orientation %d", o)
	}
	for n := range exif {
		orientation(exif[:n]) // must not crash
	}
}

// A list of dropped files as Windows hands it over.
func TestDroppedFileNames(t *testing.T) {
	names := utf16.Encode([]rune("C:\\Çizimler\\ayak.stl\x00D:\\b.png\x00\x00"))
	b := make([]byte, 20, 20+2*len(names))
	b[0], b[16] = 20, 1 // where the names start; they are UTF-16
	for _, c := range names {
		b = append(b, byte(c), byte(c>>8))
	}
	h, _, _ := globalAlloc.Call(2, uintptr(len(b)))
	p, _, _ := globalLock.Call(h)
	if p == 0 {
		t.Skip("no memory from Windows")
	}
	moveMemory.Call(p, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	globalUnlock.Call(h)
	if got := copyOut(h); !bytes.Equal(got[:len(b)], b) {
		t.Error("copyOut changed the bytes")
	}
	if got := dropNames(h); !slices.Equal(got, []string{`C:\Çizimler\ayak.stl`, `D:\b.png`}) {
		t.Errorf("dropped: %q", got)
	}
	dragFinish.Call(h)
}
