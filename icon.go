package main

import (
	"bytes"
	"encoding/binary"
	"math"
)

// The icon of the program is drawn with code (no file or library): a yellow pencil on a light blue square.
// It goes to CreateIconFromResourceEx for the tray and to an .ico file for the shortcuts.

// iconRGBA is the n×n icon, row by row from top to bottom, RGBA.
func iconRGBA(n int) []byte {
	pencil := [][2]float64{{4, 20}, {8, 19}, {19, 8}, {16, 5}, {5, 16}} // on a grid of 24 units
	const samples = 4
	out := make([]byte, n*n*4)
	for y := range n {
		for x := range n {
			var r, g, b, a float64
			for sy := range samples {
				for sx := range samples {
					px := (float64(x) + (float64(sx)+0.5)/samples) * 24 / float64(n)
					py := (float64(y) + (float64(sy)+0.5)/samples) * 24 / float64(n)
					cr, cg, cb, ca := iconSample(px, py, pencil, 24/float64(n))
					r, g, b, a = r+cr*ca, g+cg*ca, b+cb*ca, a+ca
				}
			}
			i := (y*n + x) * 4
			if a > 0 {
				out[i], out[i+1], out[i+2] = byte(r/a+0.5), byte(g/a+0.5), byte(b/a+0.5)
			}
			out[i+3] = byte(a/(samples*samples)*255 + 0.5)
		}
	}
	return out
}

// iconSample is the colour of a point on the grid of 24 units; unit is the size of a pixel on the grid (thin lines are at least one pixel).
func iconSample(x, y float64, pencil [][2]float64, unit float64) (r, g, b, a float64) {
	line := math.Max(0.9, unit)
	if d := roundedBox(x-12, y-12, 11.5, 5); d > 0 {
		return 0, 0, 0, 0
	} else if d > -line {
		r, g, b, a = 0x1e, 0x1e, 0x1e, 1
	} else {
		r, g, b, a = 0xa5, 0xd8, 0xff, 1
	}
	edge := math.Inf(1)
	for i := range pencil {
		p, q := pencil[i], pencil[(i+1)%len(pencil)]
		edge = math.Min(edge, segmentDistance(x, y, p[0], p[1], q[0], q[1]))
	}
	switch {
	case edge < line*0.8:
		return 0x1e, 0x1e, 0x1e, 1
	case insidePolygon(x, y, pencil):
		return 0xff, 0xd4, 0x3b, 1
	}
	return r, g, b, a
}

// roundedBox is the signed distance to the square with round corners (negative inside).
func roundedBox(x, y, half, radius float64) float64 {
	qx, qy := math.Abs(x)-half+radius, math.Abs(y)-half+radius
	return math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - radius
}

func segmentDistance(x, y, ax, ay, bx, by float64) float64 {
	dx, dy := bx-ax, by-ay
	t := math.Max(0, math.Min(1, ((x-ax)*dx+(y-ay)*dy)/(dx*dx+dy*dy)))
	return math.Hypot(x-ax-t*dx, y-ay-t*dy)
}

func insidePolygon(x, y float64, poly [][2]float64) bool {
	in := false
	for i, j := 0, len(poly)-1; i < len(poly); j, i = i, i+1 {
		a, b := poly[i], poly[j]
		if (a[1] > y) != (b[1] > y) && x < (b[0]-a[0])*(y-a[1])/(b[1]-a[1])+a[0] {
			in = !in
		}
	}
	return in
}

// iconResource is the icon resource of Windows: BITMAPINFOHEADER (twice the height), BGRA from bottom to top, empty AND mask.
func iconResource(n int) []byte {
	rgba := iconRGBA(n)
	var buf bytes.Buffer
	le := func(v any) { _ = binary.Write(&buf, binary.LittleEndian, v) }
	le(uint32(40))
	le(int32(n))
	le(int32(n * 2))
	le(uint16(1))
	le(uint16(32))
	le(make([]byte, 24)) // no compression, size and resolution fields empty
	for y := n - 1; y >= 0; y-- {
		for x := range n {
			i := (y*n + x) * 4
			buf.Write([]byte{rgba[i+2], rgba[i+1], rgba[i], rgba[i+3]})
		}
	}
	buf.Write(make([]byte, n*((n+31)/32*4))) // AND mask: transparency is in the alpha channel already
	return buf.Bytes()
}

// icoFile is the .ico file used by the shortcuts, with the given sizes.
func icoFile(sizes ...int) []byte {
	var head, body bytes.Buffer
	le := func(w *bytes.Buffer, v any) { _ = binary.Write(w, binary.LittleEndian, v) }
	le(&head, []uint16{0, 1, uint16(len(sizes))})
	offset := 6 + 16*len(sizes)
	for _, n := range sizes {
		res := iconResource(n)
		head.Write([]byte{byte(n % 256), byte(n % 256), 0, 0})
		le(&head, []uint16{1, 32})
		le(&head, []uint32{uint32(len(res)), uint32(offset)})
		offset += len(res)
		body.Write(res)
	}
	return append(head.Bytes(), body.Bytes()...)
}
