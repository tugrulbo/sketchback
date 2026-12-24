package main

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var formatVerb = regexp.MustCompile(`%[-+# 0]*(\[\d+\])?[\d.*]*[a-zA-Z%]`)

// Every text the user sees has a Turkish one with the same format verbs in the same order, and no entry is left over (as in
// locale_test.go of the server).
func TestCatalogue(t *testing.T) {
	entries := map[string]string{}
	if err := json.Unmarshal(turkishFile, &entries); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob("*.go")
	used := map[string]bool{}
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		src, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(src, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BasicLit:
				if s, err := strconv.Unquote(n.Value); err == nil && n.Kind == token.STRING {
					used[s] = true
				}
			case *ast.CallExpr:
				if f, ok := n.Fun.(*ast.Ident); !ok || f.Name != "tr" || len(n.Args) != 1 {
					return true
				}
				if lit, ok := n.Args[0].(*ast.BasicLit); ok {
					if s, _ := strconv.Unquote(lit.Value); entries[s] == "" {
						t.Errorf("%s: no Turkish text for %q", path, s)
					}
				}
			}
			return true
		})
	}
	for key, text := range entries {
		if !used[key] {
			t.Errorf("not used in the code: %q", key)
		}
		if a, b := formatVerb.FindAllString(key, -1), formatVerb.FindAllString(text, -1); !slices.Equal(a, b) {
			t.Errorf("%q has the verbs %v, its translation %v", key, a, b)
		}
	}
}

// Labels kept in tables are translated where they are shown; every one of them needs a Turkish text.
func TestLabelsAreTranslated(t *testing.T) {
	entries := map[string]string{}
	_ = json.Unmarshal(turkishFile, &entries)
	var labels []string
	for _, s := range tools {
		labels = append(labels, s.label)
	}
	for _, s := range sections {
		labels = append(labels, s.label)
		for _, o := range s.opts {
			labels = append(labels, o.text, o.hint)
		}
	}
	for _, x := range exports {
		labels = append(labels, x.title, x.about)
	}
	for _, list := range [][][2]string{devTabs, devSources, codeColumns} {
		for _, x := range list {
			labels = append(labels, x[1])
		}
	}
	for _, x := range fits {
		labels = append(labels, x[0])
	}
	for _, m := range []map[string]string{kindNames, devReactions, devOps, devFields, devShapes} {
		for _, s := range m {
			labels = append(labels, s)
		}
	}
	labels = append(append(labels, months...), markColors...)
	for _, s := range labels {
		if len([]rune(s)) > 2 && s != "Harness" && entries[s] == "" {
			t.Errorf("no Turkish text for %q", s)
		}
	}
}

func TestPlainNumber(t *testing.T) {
	defer setLanguage(langEnglish)
	for text, want := range map[string][2]float64{"1.250": {1.25, 1250}, "1,250": {1250, 1.25}, "12,5": {12.5, 12.5}, "12.5": {12.5, 12.5}, "1.234.567,8": {1234567.8, 1234567.8}, "1,234,567.8": {1234567.8, 1234567.8}, "40%": {40, 40}, "%40": {40, 40}} {
		for i, lang := range []string{langEnglish, langTurkish} {
			setLanguage(lang)
			if got := chartValue(text); math.Abs(got-want[i]) > 1e-9 {
				t.Errorf("%s in %s: %v, want %v", text, lang, got, want[i])
			}
		}
	}
}

// The choice on the Settings page goes to the server at once; the window changes its words when the server says so.
func TestLanguageChoice(t *testing.T) {
	defer setLanguage(langEnglish)
	w := brainWindow(t, box("a", 0, 300, 100, 50))
	measured(w)
	w.developer("settings")
	w.push("dev:language:tr")
	w.soon("the choice is sent", func() bool {
		w.f.Lock()
		defer w.f.Unlock()
		return strings.Contains(strings.Join(w.f.posts, "\n"), `PUT /api/settings {"language":"tr"}`)
	})
	if inTurkish() {
		t.Error("the words changed before the server answered")
	}
	drawn := w.u.doc.find("a")
	if drawn.prims == nil {
		t.Fatal("the box is not drawn yet")
	}
	w.u.happened(serverEvent{Type: "language", Language: langTurkish})
	if !inTurkish() || drawn.prims != nil {
		t.Errorf("Turkish %v; the drawing with the old words is kept: %v", inTurkish(), drawn.prims != nil)
	}
	w.frame()
	if tr("Settings") != "Ayarlar" {
		t.Errorf("Settings is %q", tr("Settings"))
	}
}

// What goes to the server and into the brain is English in every language; the user reads it in their own.
func TestShownReply(t *testing.T) {
	defer setLanguage(langEnglish)
	setLanguage(langTurkish)
	for said, want := range map[string]string{
		conflictQuestion(reading{Text: `iki "büyük" depo`, Against: "Tek depo"}): `Çelişki: yeni "iki "büyük" depo" ↔ önceki "Tek depo"`,
		"the new one holds; reason: şube açıldı":                                 "yenisi geçerli; neden: şube açıldı",
		"Recall question: Kargo kimin?":                                          "Hatırlama sorusu: Kargo kimin?",
		"not so any more: bizim":                                                 "artık böyle değil: bizim",
		"Dış firma":                                                              "Dış firma",
	} {
		if got := shownReply(said); got != want {
			t.Errorf("%q is shown as %q, want %q", said, got, want)
		}
	}
}
