package main

import (
	"strings"
	"testing"
)

func TestGlossaryLife(t *testing.T) {
	_, brain := newTestBrain(t)
	msg, err := brain.DefineTerm(defineTermIn{Term: "zaman damgası", Means: "proje alanında en sağdaki zaman şeridi", Forms: []string{"zaman çizgisi", "Zaman Damgası"}, Why: "sağa zaman damgası çizer misin"})
	if err != nil || !strings.Contains(msg, "term proposed") {
		t.Fatalf("%q %v", msg, err)
	}
	terms := brain.Terms()
	if len(terms) != 1 || len(terms[0].Forms) != 1 || terms[0].Confirmed != nil {
		t.Fatalf("draft: %+v", terms)
	}
	// an unapproved term is in the digest only as a number, and never in the chat context
	if brief := glossaryLines(terms); strings.Contains(brief, "zaman şeridi") || !strings.Contains(brief, "1 of your proposed terms") {
		t.Fatalf("draft leaked: %q", brief)
	}
	if _, err := brain.DefineTerm(defineTermIn{Term: "Zaman çizgisi", Means: "başka"}); err == nil {
		t.Fatal("same term (by its other form) proposed twice")
	}
	if err := brain.AnswerTerm(terms[0].ID, "accept", "sağdaki zaman şeridi (timeline)"); err != nil {
		t.Fatal(err)
	}
	terms = brain.Terms()
	if terms[0].Confirmed == nil || terms[0].Means != "sağdaki zaman şeridi (timeline)" {
		t.Fatalf("accepted with the user's wording: %+v", terms[0])
	}
	if brief := glossaryLines(terms); !strings.Contains(brief, "GLOSSARY") || !strings.Contains(brief, "zaman damgası (zaman çizgisi) = sağdaki zaman şeridi (timeline)") {
		t.Fatalf("brief: %q", brief)
	}
	full := brain.Brief(briefIn{})
	if !strings.Contains(full, "GLOSSARY") {
		t.Fatalf("brain brief lacks the glossary:\n%s", full)
	}

	// what the user writes holds at once; an unwanted proposal does not come back
	if _, err := brain.AddTerm(Term{Term: "code alanı", Means: "proje alanı: kod klasörü olan tahta", Forms: []string{"kod alanı"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := brain.DefineTerm(defineTermIn{Term: "translator", Means: "çevirmen"}); err != nil {
		t.Fatal(err)
	}
	var draft string
	for _, x := range brain.Terms() {
		if x.Confirmed == nil {
			draft = x.ID
		}
	}
	if err := brain.AnswerTerm(draft, "dismiss", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := brain.DefineTerm(defineTermIn{Term: "Translator", Means: "yine"}); err == nil {
		t.Fatal("dismissed term proposed again")
	}
	if len(brain.Terms()) != 2 {
		t.Fatalf("%+v", brain.Terms())
	}
}

func TestTermsInMessage(t *testing.T) {
	_, brain := newTestBrain(t)
	for _, in := range []Term{
		{Term: "zaman damgası", Means: "zaman şeridi"},
		{Term: "code alanı", Means: "proje alanı", Forms: []string{"kod alanı"}},
		{Term: "haritala", Means: "map_board"},
	} {
		if _, err := brain.AddTerm(in); err != nil {
			t.Fatal(err)
		}
	}
	terms := brain.Terms()
	cases := map[string][]string{
		"sağa zaman damgasını çizer misin":            {"zaman damgası"},
		"Kod alanında daha düz bir görünüm istiyorum": {"code alanı"},
		"haritalayalım, sonra zaman damgası":          {"zaman damgası", "haritala"},
		"bu çok zamansız bir damga":                   nil,
		"yeni tahta aç":                               nil,
	}
	for msg, want := range cases {
		var got []string
		for _, h := range termsIn(terms, msg) {
			got = append(got, h.Term)
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%q: got %v, want %v", msg, got, want)
		}
	}
	var sb strings.Builder
	glossaryHits(&sb, terms, "zaman damgasına bak")
	if !strings.Contains(sb.String(), "GLOSSARY (in this message") || !strings.Contains(sb.String(), "zaman damgası = zaman şeridi") {
		t.Fatalf("%q", sb.String())
	}
}
