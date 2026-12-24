package main

// locale.go: the words of the window in the language of the user. The code holds the English text; locale/tr.json holds the
// Turkish one with the English text as its key (the server works the same way: locale.go in the folder above). The server
// passes the language when it opens the window (-lang) and tells when it is changed on the Settings page.

import (
	_ "embed"
	"encoding/json"
	"log"
	"strings"
	"sync/atomic"
	"time"
)

const (
	langEnglish = "en"
	langTurkish = "tr"
)

// languageNames are the choices on the Settings page, each in its own language.
var languageNames = map[string]string{langEnglish: "English", langTurkish: "Türkçe"}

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

func inTurkish() bool { return catalogue.Load() != nil }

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

// changeLanguage goes on in another language. What was drawn or answered with words in it is made again.
func (u *ui) changeLanguage(lang string) {
	setLanguage(lang)
	u.voice.stop()
	u.voice.forget()
	if u.doc != nil {
		for _, e := range u.doc.els {
			e.prims = nil // "folded", the names on notes, the mark of decimals
		}
		u.touch()
	}
	if u.dev != nil {
		u.dev.note = ""
	}
	go u.loadSettings()
	go u.loadBrain()
	u.loadTime() // names of days, and what happened in words of the server
	u.poke()
}

func monthName(m time.Month) string  { return tr(months[m-1]) }
func shortMonth(m time.Month) string { return string([]rune(monthName(m))[:3]) }

// percentage puts the sign where the language has it: 40% · %40.
func percentage(number string) string {
	if inTurkish() {
		return "%" + number
	}
	return number + "%"
}

// inMarks changes the decimal mark of a number to the one of the language.
func inMarks(number string) string {
	if inTurkish() {
		return strings.Replace(number, ".", ",", 1)
	}
	return number
}
