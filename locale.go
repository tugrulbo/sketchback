package main

// The words the user sees. The code holds the English text; locale/tr.json holds the Turkish one, with the English text as its key.
// What only Claude reads (instructions, tool descriptions, the digest of the brain) is English: Claude itself answers in the
// language of the user. locale_test.go finds texts without a translation.

import (
	_ "embed"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
)

const (
	langEnglish = "en"
	langTurkish = "tr"
)

var languages = []string{langEnglish, langTurkish}

//go:embed locale/tr.json
var turkishFile []byte

// catalogue is nil in English; it is read only when Turkish is chosen.
var catalogue atomic.Pointer[map[string]string]

func tr(text string) string {
	if c := catalogue.Load(); c != nil {
		if t, ok := (*c)[text]; ok {
			return t
		}
	}
	return text
}

func language() string {
	if catalogue.Load() != nil {
		return langTurkish
	}
	return langEnglish
}

func setLanguage(lang string) {
	if lang != langTurkish {
		catalogue.Store(nil)
		return
	}
	c := map[string]string{}
	if err := json.Unmarshal(turkishFile, &c); err != nil {
		log.Printf("locale/tr.json: %v", err)
		return
	}
	catalogue.Store(&c)
}

// phraseError is an error made once for the whole program: it is worded when it is shown.
type phraseError string

func (e phraseError) Error() string { return tr(string(e)) }

// storedLanguage is the language chosen in the settings (data/settings.json). Without a choice a new data folder starts in English;
// a folder from before there was a choice stays in Turkish, the only language of those versions. The answer is written down once,
// so that the folder of a new user does not look like an old one at the next start.
func storedLanguage(dir string) string {
	path := filepath.Join(dir, "settings.json")
	set := map[string]json.RawMessage{}
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &set)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return langEnglish
	}
	var lang string
	if _ = json.Unmarshal(set["language"], &lang); slices.Contains(languages, lang) {
		return lang
	}
	lang = langEnglish
	if _, err := os.Stat(filepath.Join(dir, "brain.json")); err == nil {
		lang = langTurkish
	}
	set["language"], _ = json.Marshal(lang)
	if data, err := json.MarshalIndent(set, "", "  "); err == nil && os.MkdirAll(dir, 0o755) == nil {
		_ = os.WriteFile(path, append(data, '\n'), 0o600)
	}
	return lang
}

// dateForm picks the way a date is written (a layout of time.Format).
func dateForm(english, turkish string) string {
	if language() == langTurkish {
		return turkish
	}
	return english
}
