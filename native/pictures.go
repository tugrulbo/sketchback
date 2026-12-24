package main

// pictures.go: brings pictures and 3D models onto the board: pasted, dropped or chosen files.
// Photos are encoded again: they get smaller, and hidden details such as the place they were taken are gone.

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	xdraw "golang.org/x/image/draw"
)

const (
	longestSide = 2000      // px
	largestFile = 200 << 20 // the server has its own, smaller limits
)

// source is something to put on the board: a file, or a picture from the clipboard.
type source struct {
	name string
	data []byte
	img  image.Image
}

var (
	svgText     = regexp.MustCompile(`(?s)^\s*(<\?xml|<!--|<svg[\s>]).*</svg>\s*$`)
	mermaidText = regexp.MustCompile(`(?s)^\s*(---.*?---\s*)?(%%[^\n]*\n\s*)*(flowchart|graph|sequenceDiagram|erDiagram)\b`)
	otherModels = regexp.MustCompile(`(?i)\.(3mf|obj|step|stp|f3d|blend)$`)
)

// missingFiles loads the photos and models of a board that are not here yet.
func (u *ui) missingFiles(b *board) map[string]any {
	u.mu.Lock()
	var want []*element
	for _, e := range b.Elements {
		if (e.Shape == "image" || e.Shape == "model") && e.Src != "" && u.images[e.Src] == nil && u.models[e.Src] == nil && !u.broken[e.Src] {
			want = append(want, e)
		}
	}
	u.mu.Unlock()
	got := map[string]any{}
	for _, e := range want {
		if _, done := got[e.Src]; !done {
			got[e.Src] = u.load(e.Shape, e.Src)
		}
	}
	return got
}

// load returns an image.Image, a *mesh or the error.
func (u *ui) load(shape, src string) any {
	if shape == "model" {
		b, err := u.c.model(src)
		if err != nil {
			return err
		}
		m, err := parseSTL(b)
		if err != nil {
			return err
		}
		return m
	}
	img, err := u.c.image(src)
	if err != nil {
		return err
	}
	return img
}

func (u *ui) keep(files map[string]any) {
	for src, f := range files {
		switch f := f.(type) {
		case *mesh:
			u.models[src] = f
		case image.Image:
			u.images[src] = f
		case error:
			u.broken[src] = true
		}
	}
}

func readFiles(paths []string) (out []source) {
	for _, p := range paths {
		s := source{name: filepath.Base(p)}
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Size() <= largestFile {
			s.data, _ = os.ReadFile(p)
		}
		out = append(out, s)
	}
	return
}

// prepare uploads one source and returns the fields of its element, with w and h.
func (u *ui) prepare(s source) (map[string]any, any, error) {
	fail := func(why string) (map[string]any, any, error) {
		return nil, nil, fmt.Errorf("%s: %s", or(s.name, tr("Picture")), why)
	}
	ext := strings.ToLower(filepath.Ext(s.name))
	switch {
	case otherModels.MatchString(s.name):
		return fail(tr("only STL can be opened, export it as STL from your program"))
	case ext == ".stl":
		var v map[string]any
		if err := u.c.send("/api/models", "application/octet-stream", bytes.NewReader(s.data), &v); err != nil {
			return fail(err.Error())
		}
		maps.Copy(v, map[string]any{"w": 400.0, "h": 300.0, "shape": "model", "label": strings.TrimSuffix(s.name, filepath.Ext(s.name))})
		return v, u.load("model", v["src"].(string)), nil
	case ext == ".svg" || s.img == nil && svgText.Match(s.data):
		var v map[string]any
		if err := u.c.send("/api/images", "image/svg+xml", strings.NewReader(cleanSVG(string(s.data))), &v); err != nil {
			return fail(err.Error())
		}
		return v, nil, nil
	}
	img, photo := s.img, false
	if img == nil {
		cfg, kind, err := image.DecodeConfig(bytes.NewReader(s.data))
		if err != nil || cfg.Width*cfg.Height > 120e6 {
			return fail(tr("it is not a picture or could not be opened"))
		}
		if img, _, err = image.Decode(bytes.NewReader(s.data)); err != nil {
			return fail(tr("the picture could not be opened"))
		}
		if photo = kind == "jpeg"; photo {
			img = upright(img, orientation(s.data))
		}
	}
	size := img.Bounds().Size()
	k := math.Min(1, longestSide/float64(max(size.X, size.Y)))
	small := image.NewRGBA(image.Rect(0, 0, max(1, int(math.Round(float64(size.X)*k))), max(1, int(math.Round(float64(size.Y)*k)))))
	if k == 1 {
		draw.Draw(small, small.Rect, img, img.Bounds().Min, draw.Src)
	} else {
		xdraw.CatmullRom.Scale(small, small.Rect, img, img.Bounds(), xdraw.Src, nil)
	}
	var b bytes.Buffer
	kind, err := "image/png", error(nil)
	if photo {
		kind, err = "image/jpeg", jpeg.Encode(&b, small, &jpeg.Options{Quality: 90})
	} else {
		err = png.Encode(&b, small)
	}
	if err != nil {
		return fail(err.Error())
	}
	var v map[string]any
	if err := u.c.send("/api/images", kind, &b, &v); err != nil {
		return fail(err.Error())
	}
	v["w"], v["h"] = float64(size.X), float64(size.Y)
	return v, small, nil
}

var (
	svgScripts = regexp.MustCompile(`(?is)<(script|foreignObject|metadata)\b[^>]*?(/>|>.*?</(script|foreignObject|metadata)\s*>)`)
	svgEvents  = regexp.MustCompile(`(?is)\s(on[a-z]+)\s*=\s*("[^"]*"|'[^']*')`)
	svgLinks   = regexp.MustCompile(`(?is)\s((?:xlink:)?href)\s*=\s*("[^"]*"|'[^']*')`)
	svgHead    = regexp.MustCompile(`(?is)^.*?(<svg\b)`)
)

// cleanSVG takes out what the server refuses: scripts, events and outside addresses.
func cleanSVG(s string) string {
	s = svgHead.ReplaceAllString(s, "$1")
	s = svgEvents.ReplaceAllString(svgScripts.ReplaceAllString(s, ""), "")
	return svgLinks.ReplaceAllStringFunc(s, func(a string) string {
		_, v, _ := strings.Cut(a, "=")
		if v = strings.Trim(v, " \t\r\n\"'"); strings.HasPrefix(v, "#") || strings.HasPrefix(v, "data:image/") {
			return a
		}
		return ""
	})
}

// addPictures prepares the sources in the background and puts them around at (nil: the middle of the window).
func (u *ui) addPictures(list []source, at *pt) {
	if u.doc == nil || len(list) == 0 {
		return
	}
	board, chosen := u.doc.id, u.selected()
	u.say(tr("Adding the picture…"))
	go func() {
		var fields []map[string]any
		files := map[string]any{}
		var bad []error
		for _, s := range list {
			v, f, err := u.prepare(s)
			if err != nil {
				bad = append(bad, err)
				continue
			}
			fields = append(fields, v)
			if src, ok := v["src"].(string); ok && f != nil {
				files[src] = f
			}
		}
		u.mu.Lock()
		defer u.mu.Unlock()
		u.keep(files)
		if u.doc == nil || u.doc.id != board {
			return
		}
		if len(fields) > 0 {
			u.placePictures(fields, chosen, at)
		}
		switch {
		case len(bad) > 0:
			u.say(bad[0].Error())
		case fields[0]["shape"] == "model":
			u.say(tr("3D model added: double click to turn it"))
		default:
			u.say(fmt.Sprintf(tr("%d pictures added"), len(fields)))
		}
	}()
}

func (u *ui) placePictures(fields []map[string]any, chosen []*element, at *pt) {
	u.endAction()
	u.finishTyping()
	// a single picture dropped on a picture placeholder, or added while one is selected, takes its place
	var slot *element
	if len(fields) == 1 {
		for _, e := range u.doc.els {
			if e.Shape == "image" && !e.picture() && (at != nil && e.hit(at[0], at[1], 0, true, u.measure) || at == nil && len(chosen) == 1 && chosen[0].ID == e.ID) {
				slot = e
			}
		}
	}
	w, h := float64(u.size.X)-u.side()-u.right(), float64(u.size.Y)
	c := pt{(u.side() + w/2 - u.view.x) / u.view.z, (float64(u.ceiling())/2 + h/2 - u.view.y) / u.view.z}
	if at != nil {
		c = *at
	}
	x := 0.0
	var now []*element
	for _, f := range fields {
		pw, ph := px(fmt.Sprint(f["w"]), 0, 1), px(fmt.Sprint(f["h"]), 0, 1)
		bw, bh, most := w*0.5/u.view.z, h*0.6/u.view.z, 1.0
		if slot != nil {
			bw, bh, most = slot.W, slot.H, math.Inf(1)
		} else if f["svg"] != nil {
			most = math.Max(1, 160/math.Max(pw, ph))
		}
		k := math.Min(most, math.Min(bw/pw, bh/ph))
		pw, ph = pw*k, ph*k
		if slot != nil {
			maps.Copy(f, map[string]any{"w": pw, "h": ph, "x": slot.X + (slot.W-pw)/2, "y": slot.Y + (slot.H-ph)/2})
			now = append(now, slot.with(f, u.measure))
			break
		}
		d := map[string]any{"id": newID(), "seed": float64(newSeed()), "type": "rect", "shape": "image", "author": "user"}
		maps.Copy(d, f)
		maps.Copy(d, map[string]any{"w": pw, "h": ph, "x": c[0] + x, "y": c[1] - ph/2})
		now = append(now, newElement(d, u.measure))
		x += pw + 20
	}
	if slot != nil {
		u.commit(replaced(u.doc.els, now...))
	} else {
		for i, e := range now {
			now[i] = e.at(e.X-(x-20)/2, e.Y)
		}
		u.commit(append(slices.Clone(u.doc.els), now...))
	}
	u.setTool("select")
	u.sel = map[string]bool{}
	for _, e := range now {
		u.sel[e.ID] = true
	}
}

func (u *ui) choosePictures() {
	owner := u.hwnd
	go func() {
		if list := readFiles(openDialog(owner)); len(list) > 0 {
			u.mu.Lock()
			defer u.mu.Unlock()
			u.addPictures(list, nil)
		}
	}()
}

// dropped: files let go over the window at a pixel of it.
func (u *ui) dropped(paths []string, x, y int) {
	go func() {
		list := readFiles(paths)
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.dev != nil { // the board is covered
			return
		}
		at := pt{(float64(x) - u.view.x) / u.view.z, (float64(y) - u.view.y) / u.view.z}
		u.addPictures(list, &at)
	}()
}

// paste: files or a picture first, then SVG or Mermaid text, else what was copied on a board.
func (u *ui) paste() {
	var at *pt
	if u.over {
		p := u.toBoard(u.mouse)
		at = &p
	}
	go func() {
		c := readClipboard()
		list := readFiles(c.files)
		if len(list) == 0 && c.img != nil {
			list = []source{{img: c.img}}
		}
		if len(list) == 0 && svgText.MatchString(c.text) {
			list = []source{{name: "SVG.svg", data: []byte(c.text)}}
		}
		u.mu.Lock()
		defer u.mu.Unlock()
		switch {
		case u.doc == nil:
		case len(list) > 0:
			u.addPictures(list, at)
		case mermaidText.MatchString(c.text):
			u.pasteMermaid(c.text, at)
		case len(u.clip) > 0:
			u.duplicate(u.clip)
			u.clip = u.selected()
			u.refresh()
		}
	}()
}

// pasteMermaid lets the server turn the text into a diagram.
func (u *ui) pasteMermaid(text string, at *pt) {
	to := pt{(u.side() + 40 - u.view.x) / u.view.z, (float64(u.ceiling()) + 80 - u.view.y) / u.view.z}
	if at != nil {
		to = *at
	} else if u.scene != nil && len(u.scene.items) > 0 {
		_, y0, x1, _ := u.scene.extent()
		to = pt{x1 + 80, y0}
	}
	board := u.doc.id
	go func() {
		var v struct{ Elements []*element }
		err := u.c.post("/api/mermaid/import", map[string]any{"text": text, "x": jsRound(to[0]), "y": jsRound(to[1])}, &v)
		u.mu.Lock()
		defer u.mu.Unlock()
		if err != nil {
			u.say(err.Error())
			return
		}
		if u.doc == nil || u.doc.id != board {
			return
		}
		u.sel = map[string]bool{}
		next := slices.Clone(u.doc.els)
		for _, e := range v.Elements {
			e.normalize(u.measure)
			e = e.with(map[string]any{"author": "user", "seed": float64(or(e.Seed, newSeed()))}, u.measure)
			next = append(next, e)
			u.sel[e.ID] = true
		}
		u.commit(next)
		u.say(tr("Drawn from Mermaid — Ctrl+Z takes it back"))
	}()
}

// orientation reads how a camera was held (1–8) from a JPEG.
func orientation(b []byte) int {
	for i := 2; i+4 <= len(b) && b[i] == 0xff; {
		n := int(b[i+2])<<8 | int(b[i+3])
		if b[i+1] != 0xe1 || i+2+n > len(b) || n < 16 || !bytes.HasPrefix(b[i+4:], []byte("Exif\x00\x00")) {
			i += 2 + n
			continue
		}
		t := b[i+10 : i+2+n]
		var o binary.ByteOrder = binary.LittleEndian
		if t[0] == 'M' {
			o = binary.BigEndian
		}
		at := int(o.Uint32(t[4:]))
		if at < 8 || at+2 > len(t) {
			return 1
		}
		for k := range int(o.Uint16(t[at:])) {
			f := at + 2 + 12*k
			if f+12 > len(t) {
				return 1
			}
			if o.Uint16(t[f:]) == 0x112 {
				return int(o.Uint16(t[f+8:]))
			}
		}
		return 1
	}
	return 1
}

func upright(img image.Image, o int) image.Image {
	if o < 2 || o > 8 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	if o > 4 {
		out = image.NewRGBA(image.Rect(0, 0, h, w))
	}
	for y := range h {
		for x := range w {
			X, Y := x, y
			switch o {
			case 2:
				X = w - 1 - x
			case 3:
				X, Y = w-1-x, h-1-y
			case 4:
				Y = h - 1 - y
			case 5:
				X, Y = y, x
			case 6:
				X, Y = h-1-y, x
			case 7:
				X, Y = h-1-y, w-1-x
			case 8:
				X, Y = y, w-1-x
			}
			out.Set(X, Y, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out
}
