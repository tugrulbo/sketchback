package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// bigBrain: many boards with maps of a realistic size.
func bigBrain(t *testing.T, n int) (*Store, *Brain, []string) {
	t.Helper()
	store, brain := newTestBrain(t)
	topics := strings.Fields("fatura kargo stok iade kampanya kupon abonelik rapor yetki bildirim arama sepet ödeme yorum favori adres tedarik muhasebe bordro vardiya")
	verbs := strings.Fields("besler gerektirir engeller sınırlar başlatır")
	var ids []string
	for i := range n {
		a, c := topics[i%len(topics)], topics[(i*7+3)%len(topics)]
		id := drawnBoard(t, store, fmt.Sprintf("%s ekranı %d", a, i))
		ids = append(ids, id)
		mustMap(t, brain, mapBoardIn{Board: id,
			Summary:   fmt.Sprintf("%s ekranının akışı: kullanıcı önce %s bilgisini girer, sunucu denetler, sonra %s tarafına haber gider. Taslak %d, ayrıntılar sonraki toplantıda konuşulacak.", a, a, c, i),
			Concepts:  []string{a, c, fmt.Sprintf("modül%d", i)},
			Decisions: []string{fmt.Sprintf("%s kaydı %d gün saklanır", a, i+10), fmt.Sprintf("%s onayı modül%d içinde verilir", c, i)},
			Open:      []string{fmt.Sprintf("%s için yedek gerekir mi?", a)},
			Links:     []linkIn{{From: a, Verb: verbs[i%len(verbs)], To: c}}})
	}
	return store, brain, ids
}

func TestBriefStaysShort(t *testing.T) {
	store, brain, ids := bigBrain(t, 300)
	for i := range 40 {
		if _, err := brain.Remember(fmt.Sprintf("Kullanıcı %d numaralı alışkanlığını anlattı: raporları sabah okur ve kısa ister.", i), nil, ""); err != nil {
			t.Fatal(err)
		}
	}
	old := ids[3] // one of the oldest; an answer of the user is waiting
	brain.mu.Lock()
	brain.data.Boards[old].Replies = []Reply{{Question: "Doğru mu?", Answer: "hayır, iade kalksın"}}
	brain.mu.Unlock()

	start := time.Now()
	got := brain.Brief(briefIn{Project: "demo", Focus: "modül42 için yeni bordro ekranı çiz"})
	t.Logf("%d karakter, %v", runes(got), time.Since(start))
	if n := runes(got); n > briefBudget*11/10 {
		t.Errorf("brief is %d characters", n)
	}
	for _, want := range []string{
		"iade kalksın",                     // a waiting answer does not get lost
		"onayı modül42 içinde verilir",     // an old board close to the work comes in detail
		" more boards", "get_brain(query)", // what stays hidden is said
		" more notes", "Knowledge map (",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
	if strings.Index(got, "modül42") > strings.Index(got, ids[299]) {
		t.Error("the related board should come before the newest one")
	}

	// every decision hidden in the digest is found by searching
	for i := range ids {
		if c := brain.Context("demo", fmt.Sprintf("modül%d ", i)); !strings.Contains(c, fmt.Sprintf("onayı modül%d içinde verilir", i)) {
			t.Fatalf("decision of board %d cannot be found:\n%s", i, c)
		}
	}
	if c := brain.Context("demo", "modül77 onayını kim veriyor"); !strings.Contains(c, "onayı modül77 içinde") {
		t.Errorf("question with several words:\n%s", c)
	}
	if n := runes(brain.Context("demo", "kayd")); n > searchBudget*12/10 { // a word on every board
		t.Errorf("broad search is %d characters", n)
	}
	if n := runes(brain.Context("", "")); n > briefBudget*12/10 {
		t.Errorf("brief without a project is %d characters", n)
	}
	if c := brain.reviewBundle("demo"); runes(c) > reviewBudget*11/10 || !strings.Contains(c, "kaydı 10 gün") || !strings.Contains(c, "kaydı 309 gün") {
		t.Errorf("review has to see every decision (%d): %s", runes(c), c[len(c)-1200:])
	}
	_ = store
}

// In a small brain no decision, question or link is hidden.
func TestSmallBrainHidesNothing(t *testing.T) {
	_, brain, _ := bigBrain(t, 8)
	got := brain.Context("demo", "")
	for i := range 8 {
		if !strings.Contains(got, fmt.Sprintf("kaydı %d gün", i+10)) || !strings.Contains(got, fmt.Sprintf("modül%d içinde", i)) {
			t.Errorf("decisions of board %d are missing:\n%s", i, got)
		}
	}
	if strings.Contains(got, " more boards") {
		t.Error(got)
	}
}

func TestSimilarDecisions(t *testing.T) {
	_, brain, _ := bigBrain(t, 60)
	store := brain.store
	board := drawnBoard(t, store, "yeni bordro")
	mustMap(t, brain, mapBoardIn{Board: board, Summary: "x", Decisions: []string{"Bordro kaydı bir yıl saklanır", "Düğmeler mor olur"}})
	near := brain.SimilarDecisions(board, []string{"Bordro kaydı bir yıl saklanır", "Düğmeler mor olur"})
	if len(near) == 0 || !strings.Contains(near[0], "bordro kaydı") {
		t.Fatal(near)
	}
	if near := brain.SimilarDecisions(board, []string{"Düğmeler mor olur"}); len(near) != 0 {
		t.Fatal(near)
	}
}

func TestGist(t *testing.T) {
	for in, want := range map[string]string{
		"kısa": "kısa",
		"Birinci cümle burada biter. İkinci cümle uzun sürer.": "Birinci cümle burada biter.",
		"tek ve epey uzun bir cümle, sonu gelmiyor işte":       "tek ve epey uzun bir cümle…",
	} {
		if got := gist(in, 30); got != want {
			t.Errorf("%q → %q", in, got)
		}
	}
}
