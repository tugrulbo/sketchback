package main

// order.go: "Which comes first?" on the "How I read it" card (order.go of the server). With two things one press is the answer; with more
// the user presses them in their order, the last one follows by itself. Pressing one again takes it back.

import (
	"fmt"
	"slices"
	"strings"

	"gioui.org/font"
)

type orderQuestion struct {
	Things   []string `json:"things"`
	Elements []string `json:"elements"`
}

const (
	orderAsk = "Which comes first: " // the server knows an answered question by these words
	noOrder  = "the order does not matter"
)

func (q orderQuestion) question() string { return orderAsk + strings.Join(q.Things, " / ") }

// chosen is what was pressed so far, in order; nil too if the user said the order does not matter.
func (u *ui) chosen(q orderQuestion) []string {
	s := u.picks[q.question()]
	if s == "" || s == noOrder {
		return nil
	}
	return strings.Split(s, "\n")
}

// orderAnswer is the answer to send; "" while things are missing.
func (u *ui) orderAnswer(q orderQuestion) string {
	if u.picks[q.question()] == noOrder {
		return noOrder
	}
	got := u.chosen(q)
	if len(got) < len(q.Things)-1 {
		return ""
	}
	for _, s := range q.Things {
		if !slices.Contains(got, s) {
			got = append(got, s)
		}
	}
	return strings.Join(got, " → ")
}

func (u *ui) orderRow(c *column, n int, q orderQuestion) {
	key, got := q.question(), u.chosen(q)
	c.title(tr("Which comes first?"), "#e8590c")
	var ps []pill
	for i, s := range q.Things {
		at := slices.Index(got, s)
		if at >= 0 {
			s = fmt.Sprint(at+1, " · ", s)
		}
		ps = append(ps, pill{id: fmt.Sprint("map:order", n, ":", i), text: s, on: at >= 0})
	}
	none := pill{id: fmt.Sprint("map:order", n, ":any"), text: tr("It does not matter"), on: u.picks[key] == noOrder}
	switch hit := c.pills(append(ps, none)...); {
	case hit < 0:
	case hit == len(q.Things):
		if none.on {
			delete(u.picks, key)
		} else {
			u.picks[key] = noOrder
		}
	default:
		s := q.Things[hit]
		if i := slices.Index(got, s); i >= 0 {
			got = slices.Delete(got, i, i+1)
		} else {
			got = append(got, s)
		}
		u.picks[key] = strings.Join(got, "\n")
		u.reveal(q.Elements)
	}
	if a := u.orderAnswer(q); a != "" && a != noOrder {
		c.text(a, 13, font.Normal, "#1e1e1e")
	} else if len(got) > 0 {
		c.text(tr("Press the next one"), 12.5, font.Normal, muted)
	}
}
