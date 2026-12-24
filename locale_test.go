package main

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// inTurkish switches the language for one test.
func inTurkish(t *testing.T) {
	setLanguage(langTurkish)
	t.Cleanup(func() { setLanguage(langEnglish) })
}

var formatVerb = regexp.MustCompile(`%[-+# 0]*(\[\d+\])?[\d.*]*[a-zA-Z%]`)

// Every text the user sees has a Turkish one: tr("…") and phraseError("…") in the code, with the same format verbs in the same order.
// Entries nobody uses go away too: a key counts as used if it is a string anywhere in the code (labels kept in maps are translated later).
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
				if f, ok := n.Fun.(*ast.Ident); !ok || f.Name != "tr" && f.Name != "phraseError" || len(n.Args) != 1 {
					return true
				}
				lit, ok := n.Args[0].(*ast.BasicLit)
				if !ok {
					return true
				}
				if s, _ := strconv.Unquote(lit.Value); entries[s] == "" {
					t.Errorf("%s: no Turkish text for %q", path, s)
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

// The labels in these maps reach the user through tr.
func TestLabelsAreTranslated(t *testing.T) {
	inTurkish(t)
	for _, list := range []map[string]string{toolLabels, askLabels} {
		for name, label := range list {
			if tr(label) == label {
				t.Errorf("%s: %q has no Turkish text", name, label)
			}
		}
	}
}

// A new data folder starts in English and stays so; one from before the choice existed stays in Turkish; a choice is kept.
func TestStoredLanguage(t *testing.T) {
	fresh, old := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(old, "brain.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "settings.json"), []byte(`{"model":"m"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if a, b := storedLanguage(fresh), storedLanguage(old); a != langEnglish || b != langTurkish {
			t.Fatal(a, b)
		}
		_ = os.WriteFile(filepath.Join(fresh, "brain.json"), []byte("{}"), 0o600) // made by the first start
	}
	if data, _ := os.ReadFile(filepath.Join(old, "settings.json")); !strings.Contains(string(data), `"model": "m"`) {
		t.Fatalf("other settings must stay: %s", data)
	}
	if err := os.WriteFile(filepath.Join(old, "settings.json"), []byte(`{"language":"en"}`), 0o600); err != nil || storedLanguage(old) != langEnglish {
		t.Fatal("the choice counts", err)
	}
}
