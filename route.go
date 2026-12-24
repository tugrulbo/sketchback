package main

// route.go: with the model setting on "auto" (the default) each in-app request goes to the model that fits the work,
// decided by rules on the server (no extra call): mapping, review and short questions → Haiku; plans, designs and
// long requests → Opus; everything else (drawing, fixing, small code) → Sonnet. When the user says a request should
// have gone to another model ("Should have been Opus" in the chat), the request's words are kept in data/routes.json and a
// later request sharing them goes to that model first. A model picked by hand in the settings always wins.
// The word lists are in English and Turkish.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	autoModel   = "auto"
	haikuModel  = "claude-haiku-5-5"
	sonnetModel = "claude-sonnet-5-5"
	opusModel   = "claude-opus-5-5"
	maxHints    = 60
)

// routeModels: the short names the chat's correction buttons send.
var routeModels = map[string]string{"haiku": haikuModel, "sonnet": sonnetModel, "opus": opusModel}

var (
	// plans, designs, comparisons: worth the strongest model
	opusWords = []string{"plan", "design", "option", "architect", "interface", "screen", "rewrite", "from scratch", "strategy", "compare", "research", "thorough", "several files",
		"tasarla", "tasarım", "seçenek", "mimari", "arayüz", "ekran", "refactor", "yeniden yaz",
		"baştan", "strateji", "karşılaştır", "araştır", "kapsamlı", "birkaç dosya"}
	// reading and summing up: the cheap model is enough
	haikuWords = []string{"summar", "what is", "what does", "list the", "list all", "remind", "özetle", "özet", "nedir", "ne demek", "listele", "hatırlat"}
	// a question that asks for a change is work, not a question
	workWords = []string{"draw", "add ", "fix", "correct", "change", "delete", "remove", "move", "make", "code", "write", "build", "çiz", "ekle", "düzelt", "değiştir", "sil", "taşı", "yap", "kod", "yaz"}
	stopWords = []string{"this", "that", "these", "those", "with", "from", "into", "should", "would", "could", "please", "then", "there", "here", "what", "when", "where", "which", "have", "more", "like", "also", "because", "them", "they",
		"bunu", "şunu", "bunun", "şunun", "olsun", "için", "daha", "gibi", "nasıl", "neden", "şimdi",
		"burada", "şurada", "orada", "lütfen", "sonra", "önce", "hepsi", "tüm", "bütün", "olarak", "ama", "çünkü"}
)

// routeHint is one correction: the words of a request and the model the user said it needed.
type routeHint struct {
	Words []string  `json:"words"`
	Model string    `json:"model"`
	Time  time.Time `json:"time"`
}

type router struct {
	mu    sync.Mutex
	path  string
	hints []routeHint // newest last
}

var routes = &router{}

func (r *router) open(dir string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.path = filepath.Join(dir, "routes.json")
	r.hints = nil
	if data, err := os.ReadFile(r.path); err == nil {
		_ = json.Unmarshal(data, &r.hints)
	}
}

// learn keeps a correction; a newer one with the same words replaces the older.
func (r *router) learn(text, model string) error {
	model = either(routeModels[model], model)
	if !slices.Contains([]string{haikuModel, sonnetModel, opusModel}, model) {
		return errors.New("model: haiku, sonnet or opus")
	}
	words := routeWords(text)
	if len(words) == 0 {
		return errors.New(tr("there are no words to learn from"))
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hints = slices.DeleteFunc(r.hints, func(h routeHint) bool { return slices.Equal(h.Words, words) })
	r.hints = append(r.hints, routeHint{Words: words, Model: model, Time: time.Now()})
	if len(r.hints) > maxHints {
		r.hints = r.hints[len(r.hints)-maxHints:]
	}
	if r.path == "" {
		return nil
	}
	data, _ := json.MarshalIndent(r.hints, "", "  ")
	return os.WriteFile(r.path, append(data, '\n'), 0o644)
}

// match returns the model of the newest correction whose words the request mostly shares.
func (r *router) match(words []string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.hints) - 1; i >= 0; i-- {
		h := r.hints[i]
		shared := 0
		for _, w := range h.Words {
			if slices.Contains(words, w) {
				shared++
			}
		}
		if shared >= min(2, len(h.Words)) && 2*shared >= len(h.Words) {
			return h.Model, true
		}
	}
	return "", false
}

// routeWords: the request's meaningful words, lower case (Turkish rules), sorted, without repeats.
func routeWords(text string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(trLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if len([]rune(w)) >= 4 && !slices.Contains(stopWords, w) {
			out = append(out, w)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func trLower(s string) string { return strings.ToLowerSpecial(unicode.TurkishCase, s) }

// pickModel: the model for one request and, when it was chosen automatically, why (shown in the chat).
// shown is what the user sees of the request ("Map", their own words); text may carry more context.
func pickModel(setting, text, shown string) (model, why string) {
	if setting != "" && setting != autoModel {
		return setting, ""
	}
	said := strings.TrimSpace(either(shown, text))
	if m, ok := routes.match(routeWords(said)); ok {
		return m, tr("learned from your correction")
	}
	low := trLower(said) + "\n" + strings.ToLower(said) // a capital I is another letter in Turkish
	has := func(list []string) bool {
		return slices.ContainsFunc(list, func(w string) bool { return strings.Contains(low, w) })
	}
	switch {
	case said == "Map" || strings.HasPrefix(said, "Map · ") || strings.HasPrefix(said, "Haritala"):
		return haikuModel, tr("mapping")
	case said == "Review" || strings.HasPrefix(said, "Gözden geçir"):
		return haikuModel, tr("review")
	case has(opusWords):
		return opusModel, tr("plan, design")
	case len([]rune(said)) > 700:
		return opusModel, tr("long work")
	case has(haikuWords):
		return haikuModel, tr("summary, reading")
	case strings.HasSuffix(said, "?") && len([]rune(said)) < 160 && !has(workWords):
		return haikuModel, tr("short question")
	}
	return sonnetModel, tr("drawing, corrections")
}

// isBig says whether the request is work worth sharing out (helpers.go): what the rules give to Opus, unless a smaller model was picked by hand.
func isBig(setting, text, shown string) bool {
	if setting == haikuModel || setting == sonnetModel {
		return false
	}
	model, _ := pickModel(autoModel, text, shown)
	return model == opusModel
}

// stripThinking drops thinking blocks from earlier turns: they are signed by the model that wrote them, so when the
// next request goes to another model they are left out (the API allows omitting earlier turns' thinking).
func stripThinking(raw []json.RawMessage) []json.RawMessage {
	out := make([]json.RawMessage, 0, len(raw))
	for _, m := range raw {
		var msg map[string]json.RawMessage
		var blocks []map[string]any
		if json.Unmarshal(m, &msg) != nil || json.Unmarshal(msg["content"], &blocks) != nil {
			out = append(out, m)
			continue
		}
		kept := slices.DeleteFunc(slices.Clone(blocks), func(b map[string]any) bool {
			return b["type"] == "thinking" || b["type"] == "redacted_thinking"
		})
		if len(kept) == len(blocks) {
			out = append(out, m)
			continue
		}
		if len(kept) == 0 { // a turn that only thought: keep the turn order with a short stand-in
			kept = []map[string]any{{"type": "text", "text": "(thought)"}}
		}
		msg["content"], _ = json.Marshal(kept)
		data, _ := json.Marshal(msg)
		out = append(out, data)
	}
	return out
}
