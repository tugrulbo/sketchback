package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPickModel(t *testing.T) {
	routes.open(t.TempDir())
	t.Cleanup(func() { routes.open(t.TempDir()) })
	cases := []struct{ shown, model string }{
		{"Haritala", haikuModel},
		{"Map", haikuModel}, {"Map · yes, right", haikuModel}, {"Review", haikuModel}, {"Interface for the settings", opusModel}, {"Compare the two options", opusModel},
		{"Summarize this board", haikuModel}, {"Why are there two boxes?", haikuModel}, {"Can you fix the arrow?", sonnetModel}, {"Draw the map of the city", sonnetModel},
		{"Haritala · evet, doğru", haikuModel},
		{"Gözden geçir", haikuModel},
		{"Bu kutu ne işe yarıyor?", haikuModel},
		{"Bu tahtayı özetle", haikuModel},
		{"Giriş ekranı için üç tasarım seçeneği çiz", opusModel},
		{"Önbellek katmanını planla", opusModel},
		{strings.Repeat("uzun bir istek ", 60), opusModel},
		{"Şu kutuyu sola taşı", sonnetModel},
		{"Buraya bir ok ekler misin?", sonnetModel}, // a question asking for a change is work
		{"Kırmızıları yeşil yap", sonnetModel},
	}
	for _, c := range cases {
		if got, why := pickModel(autoModel, c.shown, c.shown); got != c.model || why == "" {
			t.Errorf("%q: got %s (%s), want %s", shorten(c.shown, 40), got, why, c.model)
		}
	}
	if got, why := pickModel(opusModel, "Haritala", "Haritala"); got != opusModel || why != "" {
		t.Errorf("a model picked by hand must win: got %s %q", got, why)
	}
	if got, _ := pickModel("", "Haritala", "Haritala"); got != haikuModel {
		t.Errorf("an empty setting means auto: got %s", got)
	}
}

func TestRouteLearning(t *testing.T) {
	dir := t.TempDir()
	routes.open(dir)
	t.Cleanup(func() { routes.open(t.TempDir()) })
	if err := routes.learn("Haritala", "gpt"); err == nil {
		t.Fatal("an unknown model must be refused")
	}
	if err := routes.learn("Haritala", "sonnet"); err != nil {
		t.Fatal(err)
	}
	if got, why := pickModel(autoModel, "", "Haritala"); got != sonnetModel || !strings.Contains(why, "learned") {
		t.Fatalf("a correction must win over the rules: got %s (%s)", got, why)
	}
	if err := routes.learn("Kahve makinesinin devresini çiz", "opus"); err != nil {
		t.Fatal(err)
	}
	if got, _ := pickModel(autoModel, "", "kahve makinesinin devresine bir röle ekle"); got != opusModel {
		t.Errorf("a request sharing most words must follow the correction: got %s", got)
	}
	if got, _ := pickModel(autoModel, "", "devreyi sola taşı"); got != sonnetModel {
		t.Errorf("one shared word is not enough: got %s", got)
	}
	// kept on disk: a restart remembers
	routes.open(dir)
	if got, _ := pickModel(autoModel, "", "Haritala"); got != sonnetModel {
		t.Errorf("corrections must survive a restart: got %s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "routes.json")); err != nil {
		t.Error(err)
	}
	// the same words again: replaced, not added
	_ = routes.learn("haritala", "haiku")
	if n := len(routes.hints); n != 2 {
		t.Errorf("hints: %d, want 2", n)
	}
}

func TestStripThinking(t *testing.T) {
	raw := []json.RawMessage{
		json.RawMessage(`{"role":"user","content":[{"type":"text","text":"selam"}]}`),
		json.RawMessage(`{"role":"assistant","content":[{"type":"thinking","thinking":"x","signature":"s"},{"type":"text","text":"merhaba"}]}`),
		json.RawMessage(`{"role":"assistant","content":[{"type":"redacted_thinking","data":"d"}]}`),
	}
	out := stripThinking(raw)
	if len(out) != 3 {
		t.Fatalf("turns must stay: %d", len(out))
	}
	if string(out[0]) != string(raw[0]) {
		t.Error("a turn without thinking must be kept as it is")
	}
	for _, m := range out[1:] {
		if strings.Contains(string(m), "thinking") {
			t.Errorf("thinking left: %s", m)
		}
	}
	if !strings.Contains(string(out[1]), "merhaba") || !strings.Contains(string(out[2]), "thought") {
		t.Errorf("text must stay and an empty turn gets a stand-in: %s %s", out[1], out[2])
	}
}
