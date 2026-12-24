package main

// "Which comes first?": things stand side by side in the drawing, their order matters and nothing tells it. Claude writes the question
// with map_board, the user presses the answer on the "How I read it" card, and it goes into the brain with the next mapping.
// The server remembers what was answered: the same question does not come again.

import (
	"slices"
	"strings"
)

const (
	maxOrder  = 2 // questions on one card
	maxThings = 5
	orderAsk  = "Which comes first: " // the window makes the same question (native/mapcard.go)
	orderSep  = " / "
)

type OrderQuestion struct {
	Things   []string `json:"things" jsonschema:"2 to 5 short names whose order is not clear, as the user wrote them"`
	Elements []string `json:"elements,omitempty" jsonschema:"ids of their elements"`
}

func (q OrderQuestion) question() string { return orderAsk + strings.Join(q.Things, orderSep) }

// orderKey is the same for the same things in whatever order; "" if it is not a question about the order.
func orderKey(question string) string {
	rest, ok := strings.CutPrefix(question, orderAsk)
	if !ok {
		return ""
	}
	things := strings.Split(foldText(rest), orderSep)
	slices.Sort(things)
	return strings.Join(things, orderSep)
}

func cleanOrder(els []Element, in []OrderQuestion) (out []OrderQuestion) {
	for _, q := range in {
		q.Things, q.Elements = cleanList(q.Things), keepOn(els, q.Elements)
		if n := len(q.Things); n >= 2 && n <= maxThings && len(out) < maxOrder {
			out = append(out, q)
		}
	}
	return out
}

// settleOrder takes over what the user answered and drops the questions about it.
func (m *BoardMap) settleOrder(old *BoardMap) {
	m.Ordered = slices.Clone(old.Ordered)
	for _, r := range old.Replies {
		if k := orderKey(r.Question); k != "" && !slices.Contains(m.Ordered, k) {
			m.Ordered = append(m.Ordered, k)
		}
	}
	m.Order = slices.DeleteFunc(m.Order, func(q OrderQuestion) bool { return slices.Contains(m.Ordered, orderKey(q.question())) })
}

func (m *BoardMap) orderAsked() (out []string) {
	for _, q := range m.Order {
		out = append(out, strings.Join(q.Things, orderSep))
	}
	return
}
