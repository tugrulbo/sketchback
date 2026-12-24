package main

// stl.go: draws 3D models: looking slightly from above, light from the upper left, near faces a
// little lighter. Hidden faces are left out pixel by pixel, so no thin lines stay between triangles.

import (
	"encoding/binary"
	"errors"
	"image"
	"math"
)

var defaultView = []float64{35, 25} // degrees: around, up

type mesh struct {
	pos    []float32 // nine numbers per triangle
	normal []float32
	flat   []int32 // which flat face the triangle belongs to
	flats  int
	center [3]float64
	lo, hi [3]float64
}

// parseSTL reads a binary STL; the server keeps every model in this form.
func parseSTL(b []byte) (*mesh, error) {
	if len(b) < 84 {
		return nil, errors.New("short STL file")
	}
	n := int(binary.LittleEndian.Uint32(b[80:]))
	if n == 0 || len(b) < 84+50*n {
		return nil, errors.New("broken STL file")
	}
	m := &mesh{pos: make([]float32, 9*n), normal: make([]float32, 3*n), flat: make([]int32, n)}
	for i := range 3 {
		m.lo[i], m.hi[i] = math.Inf(1), math.Inf(-1)
	}
	faces := map[[4]int32]int32{}
	for t := range n {
		p := m.pos[9*t : 9*t+9]
		for k := range p {
			p[k] = math.Float32frombits(binary.LittleEndian.Uint32(b[84+50*t+12+4*k:]))
			m.lo[k%3], m.hi[k%3] = math.Min(m.lo[k%3], float64(p[k])), math.Max(m.hi[k%3], float64(p[k]))
		}
		ux, uy, uz := float64(p[3]-p[0]), float64(p[4]-p[1]), float64(p[5]-p[2])
		vx, vy, vz := float64(p[6]-p[0]), float64(p[7]-p[1]), float64(p[8]-p[2])
		nx, ny, nz := uy*vz-uz*vy, uz*vx-ux*vz, ux*vy-uy*vx
		l := or(math.Sqrt(nx*nx+ny*ny+nz*nz), 1)
		nx, ny, nz = nx/l, ny/l, nz/l
		m.normal[3*t], m.normal[3*t+1], m.normal[3*t+2] = float32(nx), float32(ny), float32(nz)
		r := func(v float64) int32 { return int32(math.Round(v)) }
		key := [4]int32{r(nx * 100), r(ny * 100), r(nz * 100), r(10 * (nx*float64(p[0]) + ny*float64(p[1]) + nz*float64(p[2])))}
		id, ok := faces[key]
		if !ok {
			id = int32(len(faces))
			faces[key] = id
		}
		m.flat[t] = id
	}
	m.flats = len(faces)
	for i := range 3 {
		m.center[i] = (m.lo[i] + m.hi[i]) / 2
	}
	return m, nil
}

// render draws the model into a w × h picture with a transparent background; step > 1 leaves out triangles (while turning).
func (m *mesh) render(view []float64, w, h, step int, zoom float64) *image.RGBA {
	if len(view) < 2 {
		view = defaultView
	}
	sa, ca := math.Sincos(view[0] * math.Pi / 180)
	sb, cb := math.Sincos(view[1] * math.Pi / 180)
	rot := [3][3]float64{{ca, sa, 0}, {-sa * sb, ca * sb, cb}, {sa * cb, -ca * cb, sb}} // right, up, towards the eye
	const over = 2                                                                      // samples per pixel and side
	W, H := w*over, h*over
	ex, ey := 0.0, 0.0
	for i := range 8 {
		var c [3]float64
		for k := range 3 {
			c[k] = m.lo[k] - m.center[k]
			if i>>k&1 == 1 {
				c[k] = m.hi[k] - m.center[k]
			}
		}
		ex = math.Max(ex, math.Abs(rot[0][0]*c[0]+rot[0][1]*c[1]+rot[0][2]*c[2]))
		ey = math.Max(ey, math.Abs(rot[1][0]*c[0]+rot[1][1]*c[1]+rot[1][2]*c[2]))
	}
	k := math.Min(float64(W)/(2*or(ex, 0.5)), float64(H)/(2*or(ey, 0.5))) * 0.92 * zoom
	n := len(m.flat)
	sx := make([][3]pt, 0, n/step+1)
	dz := make([][3]float64, 0, n/step+1)
	sum, count := make([]float64, m.flats), make([]float64, m.flats)
	lo, hi := math.Inf(1), math.Inf(-1)
	for t := 0; t < n; t += step {
		var p [3]pt
		var z [3]float64
		for v := range 3 {
			q := m.pos[9*t+3*v:]
			x, y, c := float64(q[0])-m.center[0], float64(q[1])-m.center[1], float64(q[2])-m.center[2]
			p[v] = pt{float64(W)/2 + k*(rot[0][0]*x+rot[0][1]*y+rot[0][2]*c), float64(H)/2 - k*(rot[1][0]*x+rot[1][1]*y+rot[1][2]*c)}
			z[v] = rot[2][0]*x + rot[2][1]*y + rot[2][2]*c
		}
		sx, dz = append(sx, p), append(dz, z)
		d := z[0] + z[1] + z[2]
		lo, hi = math.Min(lo, d), math.Max(hi, d)
		sum[m.flat[t]] += d
		count[m.flat[t]]++
	}
	depth := make([]float32, W*H)
	shade := make([]uint8, W*H) // 0: nothing here
	light := [3]float64{-0.35, 0.55, 0.76}
	for j := range sx {
		t := j * step
		nx, ny, nz := float64(m.normal[3*t]), float64(m.normal[3*t+1]), float64(m.normal[3*t+2])
		s := 0.0
		for r := range 3 {
			s += (rot[r][0]*nx + rot[r][1]*ny + rot[r][2]*nz) * light[r]
		}
		l := math.Min(1, 0.32+0.68*math.Abs(s)) // both sides: a file with turned faces is visible too
		f := m.flat[t]
		l *= 0.78 + 0.22*(sum[f]/count[f]-lo)/or(hi-lo, 1)
		tone := uint8(1 + math.Round(l*63))
		a, b, c := sx[j][0], sx[j][1], sx[j][2]
		area := (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
		if math.Abs(area) < 1e-9 {
			continue
		}
		x0, x1 := max(0, int(math.Floor(min(a[0], b[0], c[0])))), min(W-1, int(math.Ceil(max(a[0], b[0], c[0]))))
		y0, y1 := max(0, int(math.Floor(min(a[1], b[1], c[1])))), min(H-1, int(math.Ceil(max(a[1], b[1], c[1]))))
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				px, py := float64(x)+0.5, float64(y)+0.5
				u := ((b[0]-px)*(c[1]-py) - (b[1]-py)*(c[0]-px)) / area
				v := ((c[0]-px)*(a[1]-py) - (c[1]-py)*(a[0]-px)) / area
				q := 1 - u - v
				if u < -1e-6 || v < -1e-6 || q < -1e-6 {
					continue
				}
				d := float32(u*dz[j][0] + v*dz[j][1] + q*dz[j][2])
				if i := y*W + x; shade[i] == 0 || d > depth[i] {
					depth[i], shade[i] = d, tone
				}
			}
		}
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			var f, a float64
			for i := range over * over {
				if s := shade[(y*over+i/over)*W+x*over+i%over]; s > 0 {
					f += float64(s-1) / 63
					a++
				}
			}
			if a == 0 {
				continue
			}
			o := img.PixOffset(x, y)
			all := float64(over * over)
			img.Pix[o] = uint8((25*a + 90*f) / all) // #1971c2 → #73daff
			img.Pix[o+1] = uint8((113*a + 105*f) / all)
			img.Pix[o+2] = uint8((194*a + 61*f) / all)
			img.Pix[o+3] = uint8(255 * a / all)
		}
	}
	return img
}
