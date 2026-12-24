package main

import (
	"strings"
	"testing"
)

func TestMermaidFlowchart(t *testing.T) {
	src := `---
title: sipariş
---
flowchart LR
  %% yorum
  start([Başla]) --> cart[Sepet] -->|ödeme| pay{Ödendi mi?}
  pay -- evet --> ship[(Depo)]
  pay -. hayır .-> cart
  subgraph ops["Depo ekibi"]
    ship --> done(("Bitti<br>teslim"))
  end
  a & b --- cart
  style cart fill:#a5d8ff
  classDef x fill:#fff;
`
	p, err := fromMermaid(src)
	if err != nil {
		t.Fatal(err)
	}
	in := p.(*diagramIn)
	if in.Direction != "right" || len(in.Nodes) != 7 || len(in.Edges) != 7 {
		t.Fatalf("%+v", in)
	}
	want := map[string][2]string{"start": {"Başla", "pill"}, "pay": {"Ödendi mi?", "diamond"}, "ship": {"Depo", "cylinder"}, "done": {"Bitti\nteslim", "ellipse"}}
	for _, n := range in.Nodes {
		id := strings.SplitN(n.ID, "-", 2)[1]
		if w, ok := want[id]; ok && (n.Label != w[0] || n.Shape != w[1]) {
			t.Errorf("%s: %q %q", id, n.Label, n.Shape)
		}
		if (id == "ship" || id == "done") != (n.Lane == "Depo ekibi") && id != "ship" {
			t.Errorf("%s lane %q", id, n.Lane)
		}
	}
	e := in.Edges
	if e[1].Label != "ödeme" || e[2].Label != "evet" || !e[3].Dashed || e[3].Label != "hayır" || e[5].Head != "none" {
		t.Errorf("arrows: %+v", e)
	}

	// there and back: draw, turn into Mermaid, read again
	els, _, err := importMermaid(src, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	text, kind := toMermaid(els)
	if kind != "flowchart" || !strings.Contains(text, `subgraph`) || !strings.Contains(text, `"Bitti<br>teslim"`) || !strings.Contains(text, `-.->|hayır|`) {
		t.Errorf("export:\n%s", text)
	}
	if strings.Contains(text, "m"+strings.SplitN(in.ID, "m", 2)[1]+"-") {
		t.Errorf("the import prefix must not stay:\n%s", text)
	}
	back, err := fromMermaid(text)
	if err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	if b := back.(*diagramIn); len(b.Nodes) != 7 || len(b.Edges) != 7 {
		t.Errorf("read back: %d boxes %d arrows\n%s", len(b.Nodes), len(b.Edges), text)
	}
}

func TestMermaidSequence(t *testing.T) {
	src := `sequenceDiagram
  participant U as Kullanıcı
  actor S as Sunucu
  U->>+S: Haritala
  activate S
  loop her tahta
    S->>C: map_board
    C-->>S: tamam
  end
  alt anahtar var
    S->>C: sor
  else yok
    Note over U,S: bekler
  end
  S-->>-U: kart`
	p, err := fromMermaid(src)
	if err != nil {
		t.Fatal(err)
	}
	in := p.(*sequenceIn)
	if len(in.Participants) != 3 || in.Participants[0].Label != "Kullanıcı" || len(in.Steps) != 11 {
		t.Fatalf("%+v", in)
	}
	if s := in.Steps[3]; !s.Reply || s.Label != "tamam" {
		t.Errorf("answer: %+v", s)
	}
	els, _, err := importMermaid(src, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	text, kind := toMermaid(els)
	order := []string{"participant U as Kullanıcı", "U->>S: Haritala", "loop her tahta", "S->>C: map_board", "C-->>S: tamam", "end", "alt anahtar var", "else yok", "Note over U,S: bekler", "end", "S-->>U: kart"}
	at := 0
	for _, w := range order {
		k := strings.Index(text[at:], w)
		if k < 0 {
			t.Fatalf("%s has no %q in this order:\n%s", kind, w, text)
		}
		at += k + len(w)
	}
	if _, err := fromMermaid(text); err != nil {
		t.Errorf("geri okuma: %v\n%s", err, text)
	}
}

func TestMermaidER(t *testing.T) {
	src := `erDiagram
  CUSTOMER ||--o{ ORDER : places
  ORDER {
    int id PK
    int customer_id FK "kim"
    string note
  }
  CUSTOMER { int id PK
  }
  PRODUCT { string sku PK }
  ORDER }|..|| PRODUCT : ""`
	p, err := fromMermaid(src)
	if err != nil {
		t.Fatal(err)
	}
	in := p.(*diagramIn)
	if len(in.Nodes) != 3 || len(in.Edges) != 2 || in.Edges[0].Tail != "one" || in.Edges[0].Head != "zero-many" || !in.Edges[1].Dashed {
		t.Fatalf("%+v", in)
	}
	if c := in.Nodes[1].Columns; len(c) != 3 || c[1] != "customer_id int FK" {
		t.Errorf("columns: %q", c)
	}
	els, _, err := importMermaid(src, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	text, kind := toMermaid(els)
	for _, w := range []string{"CUSTOMER ||--o{ ORDER", "int customer_id FK", "ORDER }|..|| PRODUCT"} {
		if kind != "er" || !strings.Contains(text, w) {
			t.Errorf("no %q:\n%s", w, text)
		}
	}
}

func TestMermaidRejects(t *testing.T) {
	for _, s := range []string{"", "pie title x", "flowchart\n  A -->", "sequenceDiagram\n  ne ki bu"} {
		if _, err := fromMermaid(s); err == nil {
			t.Errorf("%q was accepted", s)
		}
	}
	if text, _ := toMermaid([]Element{{"id": "p", "type": "pen"}}); text != "" {
		t.Errorf("board without boxes: %q", text)
	}
}

// Several diagrams on one board: each in its own block, none mixed with another.
func TestMermaidMixed(t *testing.T) {
	var all []Element
	for i, src := range []string{
		"flowchart LR\n  A[Fikir] --> B[Çizim]",
		"sequenceDiagram\n  Sen->>Claude: haritala",
		"erDiagram\n  BOARD }|--|| PROJECT : içinde",
	} {
		els, _, err := importMermaid(src, float64(i)*1000, 0)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, els...)
	}
	text, kind := toMermaid(all)
	if kind != "mixed" || strings.Count(text, "```mermaid\n") != 3 {
		t.Fatalf("%s\n%s", kind, text)
	}
	for _, want := range []string{"sequenceDiagram\n", "Sen->>Claude: haritala", "flowchart", "A --> B", "erDiagram\n", "BOARD }|--|| PROJECT"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "Sen[") || strings.Contains(text, "    BOARD[") {
		t.Errorf("the diagrams got mixed:\n%s", text)
	}
}
