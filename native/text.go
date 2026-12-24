package main

// text.go: shapes a line of text with Segoe UI, as the browser does, and gives the outlines of its letters.

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	giofont "gioui.org/font"
	"gioui.org/font/opentype"
	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/math/fixed"
)

// glyph is one letter: its outline (1 = the font size, y down) and its place on the line, in the same unit.
type glyph struct {
	outline []rop
	x, y    float64
}

type glyphKey struct {
	face *font.Face
	id   font.GID
}

type typesetter struct {
	regular, bold []*font.Face // the first face that has a letter draws it
	shaper        shaping.HarfbuzzShaper
	outlines      map[glyphKey][]rop
	families      map[string][2][]*font.Face // other fonts, for SVG pictures
	ui            []giofont.FontFace         // the same fonts for the window's own labels
	fixed         *font.Face                 // Consolas, for code
}

func fontDir() string { return filepath.Join(os.Getenv("WINDIR"), "Fonts") }

var fontFiles = map[string][2]string{
	"consolas": {"consola.ttf", "consolab.ttf"}, "monospace": {"consola.ttf", "consolab.ttf"}, "courier new": {"cour.ttf", "courbd.ttf"},
	"calibri": {"calibri.ttf", "calibrib.ttf"}, "segoe print": {"segoepr.ttf", "segoeprb.ttf"}, "arial": {"arial.ttf", "arialbd.ttf"},
	"helvetica": {"arial.ttf", "arialbd.ttf"}, "sans-serif": {"arial.ttf", "arialbd.ttf"}, "verdana": {"verdana.ttf", "verdanab.ttf"},
	"georgia": {"georgia.ttf", "georgiab.ttf"}, "times new roman": {"times.ttf", "timesbd.ttf"}, "serif": {"times.ttf", "timesbd.ttf"},
}

// lineIn is line with another font: the first of the CSS list that Windows has. Empty: Times, as a browser does.
func (t *typesetter) lineIn(family, s string, bold bool) ([]glyph, float64) {
	pair, ok := t.families[family]
	if !ok {
		pair = [2][]*font.Face{t.regular, t.bold}
		for _, name := range strings.Split(or(family, "serif"), ",") {
			name = strings.ToLower(strings.Trim(name, ` "'`))
			if strings.HasPrefix(name, "segoe ui") || name == "system-ui" {
				break
			}
			files, known := fontFiles[name]
			if !known {
				continue
			}
			for i, f := range files {
				if data, err := os.ReadFile(filepath.Join(fontDir(), f)); err == nil {
					if face, err := opentype.Parse(data); err == nil {
						pair[i] = append([]*font.Face{face.Face()}, pair[i]...)
					}
				}
			}
			break
		}
		t.families[family] = pair
	}
	if bold {
		return t.shape(pair[1], s)
	}
	return t.shape(pair[0], s)
}

func newTypesetter() (*typesetter, error) {
	t := &typesetter{outlines: map[glyphKey][]rop{}, families: map[string][2][]*font.Face{}}
	dir := fontDir()
	var faces []*font.Face
	for _, f := range []struct {
		file, name string
		weight     giofont.Weight
	}{{"segoeui.ttf", "Segoe UI", giofont.Normal}, {"seguisb.ttf", "Segoe UI", giofont.SemiBold}, {"seguisym.ttf", "Segoe UI Symbol", giofont.Normal}} {
		data, err := os.ReadFile(filepath.Join(dir, f.file))
		if err != nil {
			return nil, err
		}
		face, err := opentype.Parse(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.file, err)
		}
		faces = append(faces, face.Face())
		t.ui = append(t.ui, giofont.FontFace{Font: giofont.Font{Typeface: giofont.Typeface(f.name), Weight: f.weight}, Face: face})
	}
	// Gio looks for a missing sign only among fonts of the same weight: ✓ on a bold button
	t.ui = append(t.ui, giofont.FontFace{Font: giofont.Font{Typeface: "Segoe UI Symbol", Weight: giofont.SemiBold}, Face: t.ui[2].Face})
	if data, err := os.ReadFile(filepath.Join(dir, "consola.ttf")); err == nil { // code in the chat
		if face, err := opentype.Parse(data); err == nil {
			t.ui = append(t.ui, giofont.FontFace{Font: giofont.Font{Typeface: "Consolas", Weight: giofont.Normal}, Face: face})
			t.fixed = face.Face()
		}
	}
	t.regular, t.bold = []*font.Face{faces[0], faces[2]}, []*font.Face{faces[1], faces[2]}
	return t, nil
}

// mono: the letter has the width of every other one in code.
func (t *typesetter) mono(r rune) bool {
	if t.fixed == nil {
		return true
	}
	_, ok := t.fixed.NominalGlyph(r)
	return ok
}

// line shapes one line; everything is in units of the font size.
func (t *typesetter) line(s string, bold bool) (out []glyph, width float64) {
	if bold {
		return t.shape(t.bold, s)
	}
	return t.shape(t.regular, s)
}

func (t *typesetter) shape(faces []*font.Face, s string) (out []glyph, width float64) {
	pick := func(r rune) *font.Face {
		for _, f := range faces {
			if _, ok := f.NominalGlyph(r); ok {
				return f
			}
		}
		return faces[0]
	}
	text := []rune(s)
	const em = 1024 // shape at a large size: positions must not depend on the zoom
	for i := 0; i < len(text); {
		face, j := pick(text[i]), i+1
		for j < len(text) && pick(text[j]) == face {
			j++
		}
		run := t.shaper.Shape(shaping.Input{Text: text, RunStart: i, RunEnd: j, Direction: di.DirectionLTR, Face: face,
			Size: fixed.I(em), Script: language.Latin, Language: "tr"})
		for _, g := range run.Glyphs {
			out = append(out, glyph{t.outline(face, g.GlyphID), width + float64(g.XOffset)/64/em, -float64(g.YOffset) / 64 / em})
			width += float64(g.Advance) / 64 / em
		}
		i = j
	}
	return out, width
}

func (t *typesetter) measure(s string, size float64) float64 {
	_, w := t.line(s, false)
	return w * size
}

func (t *typesetter) outline(face *font.Face, id font.GID) []rop {
	k := glyphKey{face, id}
	if o, ok := t.outlines[k]; ok {
		return o
	}
	var out []rop
	if g, ok := face.GlyphDataOutline(id); ok {
		em := float64(face.Upem())
		for _, s := range g.Segments {
			r := rop{kind: map[ot.SegmentOp]byte{ot.SegmentOpMoveTo: 'M', ot.SegmentOpLineTo: 'L', ot.SegmentOpQuadTo: 'Q', ot.SegmentOpCubeTo: 'C'}[s.Op]}
			for i, a := range s.Args {
				r.d[2*i], r.d[2*i+1] = float64(a.X)/em, -float64(a.Y)/em
			}
			out = append(out, r)
		}
	}
	t.outlines[k] = out
	return out
}

func textHeight(s string, size float64) float64 {
	return math.Ceil(float64(lineCount(s)) * size * lineHeight)
}
