package main

// raster.go: turns the drawn elements into pixels on the processor. Gio's own path renderer works out every outline
// again when the zoom changes (350 ms on a large board); a finished picture only has to be moved. Colours are mixed as
// a browser mixes them, so thin lines and small letters keep their weight.

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/vector"
)

type prim struct {
	kind       byte // 'F' fill, 'S' stroke, 'T' text, 'I' picture
	ops        []rop
	width      float64
	c          color.NRGBA
	text       []glyph
	x, y, size float64 // text: baseline start and font size; picture: corner and scale
	turn       float64 // text: angle around x, y
	img        image.Image
	grad       *gradient // instead of c, which gives the opacity
	even       bool      // holes by the even-odd rule
	round      bool      // round line ends
}

// list collects what an element draws, in the element's own coordinates.
type list struct {
	prims []prim
	alpha float64
}

func (l *list) add(p prim) {
	if p.kind == 'I' {
		p.c.A = 255 // of a picture only the opacity counts
	}
	p.c.A = uint8(math.Round(float64(p.c.A) * l.alpha))
	l.prims = append(l.prims, p)
}

// scene is a board ready to be drawn; it never changes, so many workers can read it.
type scene struct {
	board string
	items []item
	clean bool
}

type item struct {
	id             string
	prims          []prim
	x, y           float64
	x0, y0, x1, y1 float64
}

type raster struct {
	dst       *image.RGBA
	r         vector.Rasterizer
	z, ox, oy float64 // board point p is drawn at p*z + o
	pts       []pt
}

func (r *raster) at(x, y float64) pt { return pt{x*r.z + r.ox, y*r.z + r.oy} }

// begin prepares the area the points cover; false when it is outside the picture.
func (r *raster) begin(x0, y0, x1, y1 float64) (image.Rectangle, bool) {
	b := image.Rect(int(math.Floor(x0)), int(math.Floor(y0)), int(math.Ceil(x1))+1, int(math.Ceil(y1))+1).Intersect(r.dst.Rect)
	if b.Empty() || math.IsNaN(x0+y0+x1+y1) {
		return b, false
	}
	r.r.Reset(b.Dx(), b.Dy())
	return b, true
}

func (r *raster) paint(b image.Rectangle, p *prim) {
	r.r.Draw(r.dst, b, r.source(p), b.Min)
}

func (r *raster) source(p *prim) image.Image {
	if p.grad == nil {
		return image.NewUniform(p.c)
	}
	return &shading{p.grad, r.z, r.ox, r.oy, float64(p.c.A) / 255}
}

// shading is a gradient as an endless picture.
type shading struct {
	g         *gradient
	z, ox, oy float64
	alpha     float64
}

func (s *shading) ColorModel() color.Model { return color.NRGBAModel }
func (s *shading) Bounds() image.Rectangle { return image.Rect(-1e9, -1e9, 1e9, 1e9) }
func (s *shading) At(x, y int) color.Color {
	c := s.g.colorAt((float64(x)+0.5-s.ox)/s.z, (float64(y)+0.5-s.oy)/s.z)
	c.A = uint8(float64(c.A) * s.alpha)
	return c
}

func extent(ops []rop, f func(x, y float64) pt) (x0, y0, x1, y1 float64) {
	x0, y0, x1, y1 = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, o := range ops {
		for i := 0; i < argCount(o.kind); i += 2 {
			p := f(o.d[i], o.d[i+1])
			x0, y0, x1, y1 = math.Min(x0, p[0]), math.Min(y0, p[1]), math.Max(x1, p[0]), math.Max(y1, p[1])
		}
	}
	return
}

func argCount(kind byte) int {
	switch kind {
	case 'M', 'L':
		return 2
	case 'Q':
		return 4
	case 'C':
		return 6
	}
	return 0
}

// trace adds the path to the rasterizer.
func (r *raster) trace(ops []rop, b image.Rectangle, f func(x, y float64) pt) {
	at := func(d []float64) (float32, float32) {
		p := f(d[0], d[1])
		return float32(p[0] - float64(b.Min.X)), float32(p[1] - float64(b.Min.Y))
	}
	open := false
	for _, o := range ops {
		switch o.kind {
		case 'M':
			if open {
				r.r.ClosePath()
			}
			r.r.MoveTo(at(o.d[:]))
			open = true
		case 'L':
			r.r.LineTo(at(o.d[:]))
		case 'Q':
			ax, ay := at(o.d[:])
			bx, by := at(o.d[2:])
			r.r.QuadTo(ax, ay, bx, by)
		case 'C':
			ax, ay := at(o.d[:])
			bx, by := at(o.d[2:])
			cx, cy := at(o.d[4:])
			r.r.CubeTo(ax, ay, bx, by, cx, cy)
		}
	}
	if open {
		r.r.ClosePath()
	}
}

func (r *raster) fill(p *prim) {
	b, ok := r.begin(extent(p.ops, r.at))
	if !ok {
		return
	}
	if !p.even {
		r.trace(p.ops, b, r.at)
		r.paint(b, p)
		return
	}
	size := image.Rect(0, 0, b.Dx(), b.Dy())
	all, one := image.NewAlpha(size), image.NewAlpha(size)
	for i := 0; i < len(p.ops); {
		k := i + 1
		for k < len(p.ops) && p.ops[k].kind != 'M' {
			k++
		}
		r.r.Reset(b.Dx(), b.Dy())
		r.r.DrawOp = draw.Src
		r.trace(p.ops[i:k], b, r.at)
		r.r.Draw(one, size, image.Opaque, image.Point{})
		for n, v := range one.Pix {
			x, y := int(all.Pix[n]), int(v)
			all.Pix[n] = uint8(x + y - 2*x*y/255)
		}
		i = k
	}
	draw.DrawMask(r.dst, b, r.source(p), b.Min, all, image.Point{}, draw.Over)
}

// stroke draws every piece of the line as its own four-sided area, all turning the same way, so overlaps just add up.
func (r *raster) stroke(p *prim) {
	ops, w := p.ops, p.width*r.z/2
	x0, y0, x1, y1 := extent(ops, r.at)
	b, ok := r.begin(x0-w, y0-w, x1+w, y1+w)
	if !ok {
		return
	}
	poly := func(ps ...pt) {
		for i, p := range ps {
			x, y := float32(p[0]-float64(b.Min.X)), float32(p[1]-float64(b.Min.Y))
			if i == 0 {
				r.r.MoveTo(x, y)
			} else {
				r.r.LineTo(x, y)
			}
		}
		r.r.ClosePath()
	}
	var last pt // direction of the piece before
	joined := false
	round := p.round && w > 0.4
	piece := func(p, q pt) {
		l := math.Hypot(q[0]-p[0], q[1]-p[1])
		if l < 1e-6 {
			return
		}
		u := pt{(q[0] - p[0]) / l, (q[1] - p[1]) / l}
		if joined && w > 0.4 && dot(u, last) < 0.98 || round {
			n := max(8, min(24, int(w*3)))
			ring := make([]pt, n)
			for i := range ring {
				s, k := math.Sincos(-2 * math.Pi * float64(i) / float64(n))
				ring[i] = pt{p[0] + w*k, p[1] + w*s}
			}
			poly(ring...)
		}
		n := pt{-u[1] * w, u[0] * w}
		poly(add(p, n, 1), add(q, n, 1), add(q, n, -1), add(p, n, -1))
		last, joined = u, true
		if round { // the last end; the start got its ring above
			n := max(8, min(24, int(w*3)))
			ring := make([]pt, n)
			for i := range ring {
				s, k := math.Sincos(-2 * math.Pi * float64(i) / float64(n))
				ring[i] = pt{q[0] + w*k, q[1] + w*s}
			}
			poly(ring...)
		}
	}
	var cur, first pt
	for _, o := range ops {
		switch o.kind {
		case 'M':
			cur = r.at(o.d[0], o.d[1])
			first, joined = cur, false
		case 'L':
			to := r.at(o.d[0], o.d[1])
			piece(cur, to)
			cur = to
		case 'Q', 'C':
			var a, d, to pt
			if o.kind == 'C' {
				a, d, to = r.at(o.d[0], o.d[1]), r.at(o.d[2], o.d[3]), r.at(o.d[4], o.d[5])
			} else {
				k := r.at(o.d[0], o.d[1])
				to = r.at(o.d[2], o.d[3])
				a, d = lerp(cur, k, 2.0/3), lerp(to, k, 2.0/3)
			}
			bend := math.Max(math.Hypot(cur[0]-2*a[0]+d[0], cur[1]-2*a[1]+d[1]), math.Hypot(a[0]-2*d[0]+to[0], a[1]-2*d[1]+to[1]))
			n := max(1, min(64, int(math.Ceil(math.Sqrt(bend*3)))))
			from := cur
			for i := 1; i <= n; i++ {
				t := float64(i) / float64(n)
				ab, bc, cd := lerp(from, a, t), lerp(a, d, t), lerp(d, to, t)
				q := lerp(lerp(ab, bc, t), lerp(bc, cd, t), t)
				piece(cur, q)
				cur = q
			}
		case 'Z':
			piece(cur, first)
			cur = first
		}
	}
	r.paint(b, p)
}

func (r *raster) letters(p *prim, dx, dy float64) {
	if p.size*r.z < 1.5 { // too small to be seen as letters
		return
	}
	s, k := math.Sincos(p.turn)
	for i := range p.text {
		g := &p.text[i]
		f := func(x, y float64) pt {
			x, y = (x+g.x)*p.size, (y+g.y)*p.size
			return r.at(dx+p.x+x*k-y*s, dy+p.y+x*s+y*k)
		}
		if b, ok := r.begin(extent(g.outline, f)); ok {
			r.trace(g.outline, b, f)
			r.paint(b, p)
		}
	}
}

// draw paints the part of the board that falls on dst; false when nothing is there.
func (s *scene) draw(dst *image.RGBA, z, ox, oy float64) bool {
	r := raster{dst: dst}
	bg, any := dst.Rect, false
	for i := range s.items {
		it := &s.items[i]
		if it.x1*z+ox < float64(bg.Min.X) || it.y1*z+oy < float64(bg.Min.Y) || it.x0*z+ox > float64(bg.Max.X) || it.y0*z+oy > float64(bg.Max.Y) {
			continue
		}
		any = true
		r.z, r.ox, r.oy = z, ox+it.x*z, oy+it.y*z
		for k := range it.prims {
			switch p := &it.prims[k]; p.kind {
			case 'F':
				r.fill(p)
			case 'S':
				r.stroke(p)
			case 'T':
				r.letters(p, 0, 0)
			case 'I':
				a, sz := r.at(p.x, p.y), p.img.Bounds().Size()
				b := r.at(p.x+float64(sz.X)*p.size, p.y+float64(sz.Y)*p.size)
				to := image.Rect(int(math.Round(a[0])), int(math.Round(a[1])), int(math.Round(b[0])), int(math.Round(b[1])))
				var o *xdraw.Options
				if p.c.A < 255 {
					o = &xdraw.Options{SrcMask: image.NewUniform(color.Alpha{A: p.c.A})}
				}
				xdraw.ApproxBiLinear.Scale(dst, to, p.img, p.img.Bounds(), xdraw.Over, o)
			}
		}
	}
	return any
}

// dots of the empty board: gap and colour as in style.css / devmode.css.
func (s *scene) dots() (gap float64, c color.NRGBA) {
	if s.clean {
		return 20, color.NRGBA{0xd8, 0xde, 0xe4, 255}
	}
	return 24, color.NRGBA{0xd4, 0xd4, 0xdc, 255}
}

// background fills dst with white and the dots; a dot sits in the middle of every gap, counted from ox, oy.
func (s *scene) background(dst *image.RGBA, scale, ox, oy float64) {
	draw.Draw(dst, dst.Rect, image.White, image.Point{}, draw.Src)
	gap, c := s.dots()
	gap = math.Round(gap * scale)
	r := 1.1 * scale
	mod := func(v float64) float64 { return v - math.Floor(v/gap)*gap }
	for y := dst.Rect.Min.Y; y < dst.Rect.Max.Y; y++ {
		dy := mod(float64(y)+0.5-oy) - gap/2
		if math.Abs(dy) > r+1 {
			continue
		}
		for x := dst.Rect.Min.X; x < dst.Rect.Max.X; x++ {
			dx := mod(float64(x)+0.5-ox) - gap/2
			if a := r - math.Hypot(dx, dy) + 0.5; a > 0 {
				a = math.Min(a, 1)
				mix := func(c uint8) uint8 { return uint8(255 - (255-float64(c))*a) }
				dst.SetRGBA(x, y, color.RGBA{mix(c.R), mix(c.G), mix(c.B), 255})
			}
		}
	}
}
