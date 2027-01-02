package main

// export.go: the board, or what is selected, as PNG, SVG, a page to share or Mermaid. SVG is written
// from the same finished drawing that the window shows; its letters are outlines, so it looks alike without our fonts.

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
)

//go:embed share.html
var sharePage string

// exported is what goes out: a finished drawing and its place on the board.
type exported struct {
	name, project string
	els           []*element
	s             *scene
	x, y, w, h    float64
	info          *boardMap
	tour          *tour
	boxes         []*rect4 // of the steps of the tour
	picked        int
}

func (u *ui) toExport() *exported {
	hidden := folded(u.doc.els, u.measure)
	x := &exported{name: u.doc.title, picked: len(u.selected()), tour: u.doc.tour, s: &scene{board: u.doc.id, clean: u.doc.root != ""}}
	if b := u.info(); b != nil {
		x.info = b.Map
	}
	for _, p := range u.projects {
		if p.ID == u.doc.project {
			x.project = p.Title
		}
	}
	from := u.doc.els
	if x.picked > 0 {
		from = withInside(u.sel, u.doc.els, u.measure)
	}
	for _, e := range from {
		if !hidden[e.ID] {
			x.els = append(x.els, e)
			x.s.items = append(x.s.items, u.finished(e))
		}
	}
	b, ok := u.around(x.els)
	if !ok {
		return nil
	}
	const pad = 24
	x.x, x.y, x.w, x.h = b[0]-pad, b[1]-pad, b[2]-b[0]+2*pad, b[3]-b[1]+2*pad
	if x.tour != nil {
		for _, s := range x.tour.Steps {
			var els []*element
			for _, id := range s.Elements {
				if i := indexOf(x.els, id); i >= 0 {
					els = append(els, x.els[i])
				}
			}
			if b, ok := u.around(els); ok {
				x.boxes = append(x.boxes, &b)
			} else {
				x.boxes = append(x.boxes, nil)
			}
		}
	}
	return x
}

// around is the area that holds all of them.
func (u *ui) around(els []*element) (r rect4, ok bool) {
	r = rect4{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, e := range els {
		b := e.bounds(u.measure)
		r = rect4{math.Min(r[0], b[0]), math.Min(r[1], b[1]), math.Max(r[2], b[2]), math.Max(r[3], b[3])}
	}
	return r, len(els) > 0
}

func (x *exported) picture() *image.RGBA {
	k := math.Min(2, math.Min(math.Sqrt(3e7/(x.w*x.h)), 12000/math.Max(x.w, x.h)))
	img := image.NewRGBA(image.Rect(0, 0, max(1, int(math.Ceil(x.w*k))), max(1, int(math.Ceil(x.h*k)))))
	draw.Draw(img, img.Rect, image.White, image.Point{}, draw.Src)
	x.s.draw(img, k, -x.x*k, -x.y*k)
	return img
}

// ---------- SVG ----------

func short(v float64) string { return strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64) }

func pathData(ops []rop, digits func(float64) string) string {
	var b strings.Builder
	for _, o := range ops {
		b.WriteByte(o.kind)
		for i := range argCount(o.kind) {
			if i > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(digits(o.d[i]))
		}
	}
	return b.String()
}

func paintOf(what string, c color.NRGBA) string {
	s := fmt.Sprintf(` %s="#%02x%02x%02x"`, what, c.R, c.G, c.B)
	if c.A < 255 {
		s += fmt.Sprintf(` %s-opacity="%s"`, what, short(float64(c.A)/255))
	}
	return s
}

func (x *exported) svg() string {
	var defs, body strings.Builder
	letters, gradients, pictures := map[string]string{}, map[*gradient]string{}, map[image.Image]string{}
	paint := func(what string, p *prim) string {
		if p.grad == nil {
			return paintOf(what, p.c)
		}
		id, ok := gradients[p.grad]
		if !ok {
			id = fmt.Sprint("p", len(gradients))
			gradients[p.grad] = id
			g, m := p.grad, p.grad.m.inverse()
			kind, place := "linearGradient", fmt.Sprintf(`x1="%g" y1="%g" x2="%g" y2="%g"`, g.x1, g.y1, g.x2, g.y2)
			if g.radial {
				kind, place = "radialGradient", fmt.Sprintf(`cx="%g" cy="%g" r="%g"`, g.x1, g.y1, g.x2)
			}
			fmt.Fprintf(&defs, `<%s id="%s" gradientUnits="userSpaceOnUse" %s gradientTransform="matrix(%g %g %g %g %g %g)" spreadMethod="%s">`, kind, id, place, m[0], m[1], m[2], m[3], m[4], m[5], or(g.spread, "pad"))
			for i := range g.at {
				fmt.Fprintf(&defs, `<stop offset="%g"%s/>`, g.at[i], strings.ReplaceAll(paintOf("stop", g.c[i]), ` stop="`, ` stop-color="`))
			}
			fmt.Fprintf(&defs, "</%s>", kind)
		}
		s := fmt.Sprintf(` %s="url(#%s)"`, what, id)
		if p.c.A < 255 {
			s += fmt.Sprintf(` %s-opacity="%s"`, what, short(float64(p.c.A)/255))
		}
		return s
	}
	fine := func(v float64) string { return strconv.FormatFloat(math.Round(v*1e4)/1e4, 'f', -1, 64) }
	for i := range x.s.items {
		it := &x.s.items[i]
		fmt.Fprintf(&body, `<g transform="translate(%s %s)">`, short(it.x-x.x), short(it.y-x.y))
		for k := range it.prims {
			switch p := &it.prims[k]; p.kind {
			case 'F':
				rule := ""
				if p.even {
					rule = ` fill-rule="evenodd"`
				}
				fmt.Fprintf(&body, `<path d="%s"%s%s/>`, pathData(p.ops, short), paint("fill", p), rule)
			case 'S':
				end := ""
				if p.round {
					end = ` stroke-linecap="round"`
				}
				fmt.Fprintf(&body, `<path d="%s" fill="none"%s stroke-width="%s" stroke-linejoin="round"%s/>`, pathData(p.ops, short), paint("stroke", p), short(p.width), end)
			case 'T':
				turn := ""
				if p.turn != 0 {
					turn = fmt.Sprintf(" rotate(%s)", short(p.turn*180/math.Pi))
				}
				fmt.Fprintf(&body, `<g transform="translate(%s %s)%s scale(%s)"%s>`, short(p.x), short(p.y), turn, fine(p.size), paint("fill", p))
				for _, g := range p.text {
					if len(g.outline) == 0 {
						continue
					}
					d := pathData(g.outline, fine)
					id, ok := letters[d]
					if !ok {
						id = fmt.Sprint("g", len(letters))
						letters[d] = id
						fmt.Fprintf(&defs, `<path id="%s" d="%s"/>`, id, d)
					}
					fmt.Fprintf(&body, `<use href="#%s" x="%s" y="%s"/>`, id, fine(g.x), fine(g.y))
				}
				body.WriteString("</g>")
			case 'I':
				data, ok := pictures[p.img]
				if !ok {
					var b bytes.Buffer
					_ = png.Encode(&b, p.img)
					data = base64.StdEncoding.EncodeToString(b.Bytes())
					pictures[p.img] = data
				}
				size, opacity := p.img.Bounds().Size(), ""
				if p.c.A < 255 {
					opacity = fmt.Sprintf(` opacity="%s"`, short(float64(p.c.A)/255))
				}
				fmt.Fprintf(&body, `<image href="data:image/png;base64,%s" x="%s" y="%s" width="%s" height="%s" preserveAspectRatio="none"%s/>`, data, short(p.x), short(p.y),
					short(float64(size.X)*p.size), short(float64(size.Y)*p.size), opacity)
			}
		}
		body.WriteString("</g>")
	}
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%[1]s" height="%[2]s" viewBox="0 0 %[1]s %[2]s"><title>%[3]s</title><defs>%[4]s</defs><rect width="100%%" height="100%%" fill="#fff"/>%[5]s</svg>`,
		short(x.w), short(x.h), html.EscapeString(x.name), defs.String(), body.String())
}

// ---------- the page to share ----------

func (x *exported) page(now time.Time) string {
	type step struct {
		Text string    `json:"text"`
		Box  []float64 `json:"box"`
	}
	data := struct {
		W     float64 `json:"w"`
		H     float64 `json:"h"`
		Steps []step  `json:"steps"`
		Title string  `json:"title"`
	}{W: x.w, H: x.h, Steps: []step{}}
	play := ""
	if x.tour != nil && len(x.tour.Steps) > 0 {
		play, data.Title = `<button class="go" id="play">▶ `+tr("Walkthrough")+`</button>`, x.tour.Title
		for i, s := range x.tour.Steps {
			o := step{Text: s.Text}
			if b := x.boxes[i]; b != nil {
				o.Box = []float64{b[0] - x.x, b[1] - x.y, b[2] - b[0], b[3] - b[1]}
			}
			data.Steps = append(data.Steps, o)
		}
	}
	var side strings.Builder
	list := func(title string, items []string) {
		if len(items) == 0 {
			return
		}
		side.WriteString("<h3>" + title + "</h3><ul>")
		for _, s := range items {
			side.WriteString("<li>" + html.EscapeString(s) + "</li>")
		}
		side.WriteString("</ul>")
	}
	if m := x.info; m != nil {
		if m.Summary != "" {
			side.WriteString("<h3>" + tr("Summary") + "</h3><p>" + html.EscapeString(m.Summary) + "</p>")
		}
		list(tr("Decisions"), m.Decisions)
		list(tr("Open questions"), m.Open)
		var links []string
		for _, l := range m.Links {
			links = append(links, l.From+" → "+l.Verb+" → "+l.To)
		}
		list(tr("Links"), links)
	}
	aside := ""
	if side.Len() > 0 {
		aside = "<aside>" + side.String() + "</aside>"
	}
	about := fmt.Sprint(now.Day(), " ", monthName(now.Month()), " ", now.Year())
	if x.project != "" {
		about = x.project + " · " + about
	}
	b, _ := json.Marshal(data) // escapes <, so nothing in it can end the script
	lang := langEnglish
	if inTurkish() {
		lang = langTurkish
	}
	return strings.NewReplacer("{{lang}}", lang, "{{whole}}", tr("The whole drawing"), "{{name}}", html.EscapeString(x.name), "{{about}}", html.EscapeString(about), "{{play}}", play, "{{svg}}", x.svg(), "{{side}}", aside, "{{data}}", string(b)).Replace(sharePage)
}

// ---------- where it goes ----------

// outlets are the ways out of the window; tests put their own in their place.
type outlets struct {
	file    func(owner uintptr, name, ext, kind string) string  // "" when cancelled
	open    func(owner uintptr, title, kind, ext string) string // "" when cancelled
	picture func(image.Image)
	text    func(string)
	close   func(owner uintptr)
	sure    func(owner uintptr, question string) bool
}

func fileName(title string) string {
	s := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`\/:*?"<>|`, r) || r < ' ' {
			return '-'
		}
		return r
	}, title)
	return or(strings.Trim(s, " ."), tr("board"))
}

var exports = []struct{ id, title, about string }{
	{"png", "Save PNG", "Picture file, sharp at twice the size"}, {"copy", "Copy PNG", "To the clipboard: paste into a document or a chat"}, {"svg", "Save SVG", "Drawing that scales, with its pictures inside"},
	{"page", "Page to share", "One file: drawing, map, walkthrough; opens without the program"}, {"mermaid", "Copy Mermaid", "Text: README, document"}}

func (u *ui) export(kind string) {
	u.exporting = false
	x := u.toExport()
	if x == nil {
		return
	}
	owner := u.hwnd
	save := func(ext, what string, data func() ([]byte, error)) (string, error) {
		file := u.out.file(owner, fileName(x.name), ext, what)
		if file == "" {
			return "", nil
		}
		b, err := data()
		if err == nil {
			err = os.WriteFile(file, b, 0o644)
		}
		return tr("Saved: ") + filepath.Base(file), err
	}
	go func() {
		done, err := "", error(nil)
		switch kind {
		case "png":
			done, err = save("png", tr("PNG picture"), func() ([]byte, error) {
				var b bytes.Buffer
				err := png.Encode(&b, x.picture())
				return b.Bytes(), err
			})
		case "copy":
			u.out.picture(x.picture())
			done = tr("PNG on the clipboard")
		case "svg":
			done, err = save("svg", tr("SVG drawing"), func() ([]byte, error) { return []byte(x.svg()), nil })
		case "page":
			done, err = save("html", tr("Web page"), func() ([]byte, error) { return []byte(x.page(time.Now())), nil })
		case "mermaid":
			var v struct{ Text, Kind string }
			els := make([]map[string]any, len(x.els))
			for i, e := range x.els {
				els[i] = e.data()
			}
			if err = u.c.post("/api/mermaid", map[string]any{"elements": els}, &v); err == nil && v.Text == "" {
				err = errors.New(tr("There is no box to turn into Mermaid: it needs boxes and arrows, a sequence diagram or a table"))
			}
			if err == nil {
				u.out.text(v.Text)
				done = tr("Mermaid on the clipboard (") + map[string]string{"flowchart": tr("flow"), "sequence": tr("sequence"), "er": tr("table"), "mixed": tr("several diagrams, Markdown")}[v.Kind] + ")"
			}
		}
		u.mu.Lock()
		defer u.mu.Unlock()
		if err != nil {
			done = tr("Could not export: ") + err.Error()
		}
		if done != "" {
			u.say(done)
		}
	}()
}

func (u *ui) exportMenu(gtx layout.Context) {
	if !u.exporting {
		return
	}
	u.island(gtx, &u.tags[22], func(s image.Point) image.Point {
		return image.Pt(int(u.side())+gtx.Dp(12), u.size.Y-s.Y-gtx.Dp(58))
	}, func(gtx layout.Context) layout.Dimensions {
		w := gtx.Dp(300)
		c := &column{u: u, gtx: gtx, w: w}
		title := tr("The whole board")
		if n := len(u.selected()); n > 0 {
			title = fmt.Sprintf(tr("%d selected elements"), n)
		}
		o := op.Offset(image.Pt(gtx.Dp(8), 0)).Push(gtx.Ops)
		c.title(title, muted)
		o.Pop()
		for _, x := range exports {
			c.item(func(gtx layout.Context) layout.Dimensions {
				size := image.Pt(w, gtx.Dp(42))
				hit, d := u.button(gtx, "export:"+x.id, "", size, color0, hover, func(gtx layout.Context) layout.Dimensions {
					free := gtx
					free.Constraints = layout.Constraints{Max: image.Pt(w-gtx.Dp(16), size.Y)}
					at(gtx, gtx.Dp(8), gtx.Dp(3), func() { u.label(free, tr(x.title), 13, font.SemiBold, "#1e1e1e") })
					at(gtx, gtx.Dp(8), gtx.Dp(21), func() { u.label(free, tr(x.about), 11.5, font.Normal, muted) })
					return layout.Dimensions{Size: size}
				})
				if hit {
					u.export(x.id)
				}
				return d
			})
		}
		o = op.Offset(image.Pt(gtx.Dp(8), 0)).Push(gtx.Ops)
		c.gap(2)
		c.w -= gtx.Dp(16)
		c.text(tr("Mermaid text pasted on the board becomes a diagram"), 11, font.Normal, muted)
		o.Pop()
		return layout.Dimensions{Size: image.Pt(w, c.y)}
	})
}
