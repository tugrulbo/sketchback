package main

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

func wireElems(ops []Op) []Element {
	var out []Element
	for _, op := range ops {
		if op["op"] == "put" {
			out = append(out, op["element"].(Element))
		}
	}
	return out
}

// Random screens: the parts stay inside the frame and do not overlap; arrows do not go through another screen.
func TestWireframeLayout(t *testing.T) {
	rnd := rand.New(rand.NewSource(7))
	devices := []string{"phone", "tablet", "desktop", "dialog"}
	leaf := func() wireItem {
		k := wireKinds[rnd.Intn(len(wireKinds))]
		it := wireItem{Kind: k, Label: []string{"Kaydet", "E-posta adresi", "Uzun bir açıklama metni buraya sığmazsa alt satıra iner"}[rnd.Intn(3)]}
		if k == "button" || k == "avatar" || k == "dropdown" || k == "field" {
			it.Label = "Ad"
		}
		switch k {
		case "list", "tabs", "nav":
			it.Items, it.Active = []string{"Bir", "İki", "Üç"}, "İki"
		case "table":
			it.Items = []string{"Ad | Adet", "Kalem | 4"}
		}
		return it
	}
	back := func(i, n int) string {
		if n < 2 || rnd.Intn(2) == 0 {
			return ""
		}
		return fmt.Sprintf("s%d", (i+1+rnd.Intn(n-1))%n)
	}
	for round := range 300 {
		in := wireframeIn{}
		n := 1 + rnd.Intn(5)
		for i := range n {
			s := wireScreen{ID: fmt.Sprintf("s%d", i), Title: "Ekran", Device: devices[rnd.Intn(4)]}
			for range 1 + rnd.Intn(8) {
				switch rnd.Intn(5) {
				case 0:
					s.Items = append(s.Items, wireItem{Kind: "row"}, wireItem{Kind: "button", Label: "Vazgeç", To: back(i, n)}, wireItem{Kind: "button", Label: "Tamam"}, wireItem{Kind: "end"})
				case 1:
					s.Items = append(s.Items, wireItem{Kind: "card"}, leaf(), leaf(), wireItem{Kind: "end"})
				default:
					s.Items = append(s.Items, leaf())
				}
			}
			if n > 1 && rnd.Intn(3) > 0 {
				s.Items = append(s.Items, wireItem{Kind: "button", Label: "Git", To: fmt.Sprintf("s%d", (i+1+rnd.Intn(n-1))%n)})
			}
			in.Screens = append(in.Screens, s)
		}
		ops, touched, _, err := buildWireframe(in, nil)
		if err != nil {
			t.Fatal(err)
		}
		els := wireElems(ops)
		routeArrows(els)
		for _, e := range els {
			if err := checkShape(e); err != nil {
				t.Fatal(err)
			}
		}
		frames := map[string]shape{}
		for _, e := range els {
			if isFrame(e) {
				frames[str(e, "id")], _ = shapeOf(e)
			}
		}
		frame := ""
		var inside []Element
		check := func() {
			for i, a := range inside {
				sa, _ := shapeOf(a)
				if !encloses(frames[frame], sa) {
					t.Fatalf("round %d: %s outside %s: %+v %+v", round, str(a, "id"), frame, sa, frames[frame])
				}
				for _, b := range inside[i+1:] {
					sb, _ := shapeOf(b)
					ix, iy := min(sa.x+sa.w, sb.x+sb.w)-max(sa.x, sb.x), min(sa.y+sa.h, sb.y+sb.h)-max(sa.y, sb.y)
					if ix > 2 && iy > 2 && !encloses(sa, sb) && !encloses(sb, sa) {
						t.Fatalf("round %d: %s and %s overlap", round, str(a, "id"), str(b, "id"))
					}
				}
			}
			inside = nil
		}
		for _, s := range in.Screens {
			frame = s.ID
			for _, e := range els {
				if id := str(e, "id"); strings.HasPrefix(id, frame+"-") && str(e, "type") != "arrow" && str(e, "type") != "line" {
					inside = append(inside, e)
				}
			}
			check()
		}
		for _, e := range els {
			if str(e, "type") != "arrow" {
				continue
			}
			own := ""
			for _, s := range in.Screens {
				f := frames[s.ID]
				if p := absPoints(e)[0]; p[0] > f.x && p[0] < f.x+f.w {
					own = s.ID
				}
			}
			pts := absPoints(e)
			for id, f := range frames {
				for i := 1; id != own && i < len(pts); i++ {
					x0, x1, y0, y1 := min(pts[i-1][0], pts[i][0]), max(pts[i-1][0], pts[i][0]), min(pts[i-1][1], pts[i][1]), max(pts[i-1][1], pts[i][1])
					if x1 > f.x+1 && x0 < f.x+f.w-1 && y1 > f.y+1 && y0 < f.y+f.h-1 {
						t.Fatalf("round %d: %s crosses %s %v", round, str(e, "id"), id, pts)
					}
				}
			}
		}
		if len(touched) != len(els) {
			t.Fatal("touched")
		}
	}
}

func TestWireframeUpdate(t *testing.T) {
	login := wireScreen{ID: "login", Title: "Giriş", Items: []wireItem{{Kind: "field", Label: "E-posta", ID: "email"}, {Kind: "button", Label: "Giriş", ID: "enter", To: "home"}}}
	home := wireScreen{ID: "home", Title: "Ana sayfa", Items: []wireItem{{Kind: "heading", Label: "Merhaba"}}}
	ops, _, _, err := buildWireframe(wireframeIn{Screens: []wireScreen{login, home}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	els := wireElems(ops)
	ops, _, _, err = buildWireframe(wireframeIn{Screens: []wireScreen{login}}, els)
	if err == nil {
		t.Fatal("link to a missing screen must fail", ops)
	}
	login.Items = login.Items[:1]
	ops, _, _, err = buildWireframe(wireframeIn{Screens: []wireScreen{login}}, els)
	if err != nil {
		t.Fatal(err)
	}
	if gone := fmt.Sprint(ops[0]["ids"]); gone != "[home enter-to-home enter home-heading-1]" {
		t.Error(gone)
	}
	a, _ := shapeOf(els[0])
	b, _ := shapeOf(wireElems(ops)[0])
	if a.x != b.x || a.y != b.y {
		t.Error("update moved the screen", a, b)
	}
	if _, _, _, err := buildWireframe(wireframeIn{Screens: []wireScreen{{ID: "x", Items: []wireItem{{Kind: "end"}}}}}, nil); err == nil {
		t.Error("end without row")
	}
	if _, _, _, err := buildWireframe(wireframeIn{ID: "other", Screens: []wireScreen{login}}, els); err == nil {
		t.Error("id of another drawing must not be taken over")
	}
}
