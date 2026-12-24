package main

// Digest of the brain: the text Claude reads when starting work. Its length is limited (briefBudget) even when the brain grows: boards close to
// the work and waiting ones come in detail, the others on one line, what does not fit only as a number. Everything left out comes with
// get_brain(query). Code makes the choice (shared words), Claude is not called.

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	briefBudget  = 6000  // characters
	searchBudget = 8000  // get_brain(query)
	reviewBudget = 60000 // a review looks for repetition: it has to see all decisions
)

type briefIn struct {
	Project, Query string
	Focus          string // the work to do or the text of the board being looked at: close boards come first
	Board          string // the board being looked at
	Budget         int
}

// Context builds the digest of the brain as text for Claude (MCP or our own harness).
func (b *Brain) Context(project, query string) string {
	return b.Brief(briefIn{Project: project, Query: query})
}

// BoardContext is the digest given when working with one board: those close to its subject in detail.
func (b *Brain) BoardContext(board string) string {
	v, err := b.store.Get(board)
	if err != nil {
		return b.Context("", "")
	}
	focus := append(boardTexts(v.Elements), v.Title)
	for _, x := range v.Speech {
		focus = append(focus, x.Text)
	}
	return b.Brief(briefIn{Project: v.Project, Board: board, Focus: strings.Join(focus, " ")})
}

func (b *Brain) Brief(in briefIn) string {
	v := b.View()
	q := foldText(in.Query)
	if in.Budget == 0 {
		in.Budget = briefBudget
		if q != "" {
			in.Budget = searchBudget
		}
	}
	if !slices.ContainsFunc(v.Projects, func(p BrainProject) bool { return p.ID == in.Project }) {
		in.Project = ""
	}
	var sb strings.Builder
	nBoards, nMapped := 0, 0
	for _, p := range v.Projects {
		for _, bb := range p.Boards {
			nBoards++
			if bb.Map != nil {
				nMapped++
			}
		}
	}
	fmt.Fprintf(&sb, "BRAIN · %d projects · %d boards (%d mapped) · %d notes", len(v.Projects), nBoards, nMapped, len(v.Notes))
	if q != "" {
		fmt.Fprintf(&sb, " · search: %q", in.Query)
	}
	sb.WriteString("\n")
	sb.WriteString(ruleLines(v.Rules))
	if language() == langTurkish {
		sb.WriteString("LANGUAGE: the user set the app to Turkish: write to them and on their boards in Turkish.\n")
	}
	sb.WriteString(glossaryLines(v.Glossary))
	sb.WriteString(noteLines(v.Notes, in, q))
	sb.WriteString(skillLines(v.Skills, in.Project, q))
	if n, boards, ready := b.skillsReady(); ready && q == "" {
		fmt.Fprintf(&sb, "\nTHE USER'S REACTIONS HAVE PILED UP (%d corrections, %d boards): when your main work is done look with get_signals and, if something repeats, propose a skill with write_skill.\n", n, boards)
	}

	if q != "" {
		b.searchProjects(&sb, v, in, q)
		return sb.String()
	}
	others := ""
	if in.Project != "" {
		others = otherProjects(v.Projects, in.Project)
	}
	for _, p := range v.Projects {
		switch {
		case p.ID == in.Project:
			b.projectBrief(&sb, v, p, in, max(in.Budget-runes(sb.String())-runes(others), in.Budget/3))
		case in.Project == "":
			b.projectBrief(&sb, v, p, in, max((in.Budget-runes(sb.String()))/len(v.Projects), 500))
		}
	}
	sb.WriteString(others)
	return sb.String()
}

// otherProjects are the projects not in focus, one line each.
func otherProjects(projects []BrainProject, project string) string {
	var lines []string
	for _, p := range projects {
		if p.ID != project {
			line := fmt.Sprintf("- %s %q · %d boards", p.ID, p.Title, len(p.Boards))
			if p.Reviewing {
				line += " · THE USER PRESSED REVIEW, WAITING"
			}
			if p.Summary != "" {
				line += ": " + gist(p.Summary, 110)
			}
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	shown, left := fitLines(lines, 800)
	if left > 0 {
		shown += fmt.Sprintf("- and %d more projects (list_boards)\n", left)
	}
	return "\nOther projects:\n" + shown
}

// noteLines: general notes about the user first, then the newer ones; what does not fit as a number.
func noteLines(notes []*Note, in briefIn, q string) string {
	var lines []string
	for _, general := range []bool{true, false} {
		for _, n := range slices.Backward(notes) {
			if (n.Project == "") != general || q != "" && !matches(q, append([]string{n.Text}, n.Concepts...)...) ||
				q == "" && in.Project != "" && n.Project != "" && n.Project != in.Project {
				continue
			}
			line := fmt.Sprintf("- [%s] %s", n.ID, n.Text)
			if n.Project != "" && n.Project != in.Project {
				line += "  (project: " + n.Project + ")"
			}
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	shown, left := fitLines(lines, briefBudget/4)
	if left > 0 {
		shown += fmt.Sprintf("- and %d more notes: get_brain(query)\n", left)
	}
	return "\nWhat I learned (notes):\n" + shown
}

// fitLines are the lines that fit (at least one) and the number of those left out.
func fitLines(lines []string, room int) (string, int) {
	var sb strings.Builder
	for i, l := range lines {
		if room -= runes(l) + 1; room < 0 && i > 0 {
			return sb.String(), len(lines) - i
		}
		sb.WriteString(l + "\n")
	}
	return sb.String(), 0
}

// gist is the start of a text; ends at the end of a sentence if possible.
func gist(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	cut := string(r[:n])
	if i := strings.LastIndex(cut, ". "); i > len(cut)/2 {
		return cut[:i+1]
	}
	if i := strings.LastIndex(cut, " "); i > 0 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:.") + "…"
}

// ---------- closeness: shared word stems ----------

var stopStems = func() map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields("the and for with that this from are was not but all has have into its what which when how why now new more after before then than there they will would should could bir ile ama her var yok ise çok için gibi kadar sonra önce daha yeni olur olan olsun yapılır değil şimdi nasıl hangi neden zaman") {
		r := []rune(foldText(w))
		out[string(r[:min(len(r), 5)])] = true
	}
	return out
}()

// stems are the first five letters of words, so that endings (Turkish has many) do not break a match. A name with digits (module42) stays whole.
func stems(texts ...string) map[string]bool {
	out := map[string]bool{}
	for _, t := range texts {
		for _, w := range strings.FieldsFunc(foldText(t), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			r := []rune(w)
			if len(r) > 5 && !strings.ContainsAny(w, "0123456789") {
				w = string(r[:5])
			}
			if len(r) >= 3 && !stopStems[w] {
				out[w] = true
			}
		}
	}
	return out
}

func (m *BoardMap) words(title string) map[string]bool {
	return stems(slices.Concat([]string{title, m.Summary}, m.Concepts, m.Decisions, m.Open)...)
}

// nearest is how close boards are to the focus: shared stems, those on fewer boards weigh more. Needs at least two shared stems or one rare one.
func nearest(boards []BrainBoard, focus string) map[string]float64 {
	want := stems(focus)
	if len(want) == 0 {
		return nil
	}
	words, count := make([]map[string]bool, len(boards)), map[string]int{}
	for i, bb := range boards {
		if bb.Map != nil {
			words[i] = bb.Map.words(bb.Title)
			for w := range words[i] {
				count[w]++
			}
		}
	}
	out := map[string]float64{}
	for i, bb := range boards {
		shared, score, rare := 0, 0.0, false
		for w := range want {
			if !words[i][w] { // a short stem may have an ending: "hızını" → hız
				if r := []rune(w); len(r) > 3 && words[i][string(r[:3])] {
					w = string(r[:3])
				} else {
					continue
				}
			}
			shared++
			rare = rare || count[w]*20 < len(boards)+20
			score += math.Log(float64(len(boards)+1) / float64(count[w]))
		}
		if shared >= 2 || rare {
			out[bb.ID] = score
		}
	}
	return out
}

// SimilarDecisions are decisions on other boards close in words to the new ones: the digest may have left them out.
func (b *Brain) SimilarDecisions(board string, decisions []string) []string {
	if len(decisions) == 0 {
		return nil
	}
	project := b.store.projectOf(board)
	type hit struct {
		text  string
		score float64
	}
	var hits []hit
	for _, p := range b.view().Projects {
		for _, bb := range p.Boards {
			if p.ID != project || bb.ID == board || bb.Map == nil {
				continue
			}
			for _, old := range bb.Map.Decisions {
				have, best := stems(old), 0.0
				for _, d := range decisions {
					want, shared := stems(d), 0
					for w := range want {
						if have[w] {
							shared++
						}
					}
					if shared >= 2 && !sameDecision(old, d) {
						best = max(best, float64(shared)/float64(min(len(want), len(have))))
					}
				}
				if best >= 0.4 {
					hits = append(hits, hit{fmt.Sprintf("%q [%s]", old, bb.ID), best})
				}
			}
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return cmp.Compare(b.score, a.score) })
	var out []string
	for _, h := range hits[:min(len(hits), 3)] {
		out = append(out, h.text)
	}
	return out
}

// ---------- project ----------

// waiting is a board on which the user waits for an answer: shown however old it is.
func (bb BrainBoard) waiting() bool {
	return bb.Asked || bb.Map != nil && (len(bb.Map.Replies) > 0 || len(bb.Map.openConflicts()) > 0)
}

func (b *Brain) projectBrief(sb *strings.Builder, v BrainView, p BrainProject, in briefIn, room int) {
	start := runes(sb.String())
	left := func() int { return room - (runes(sb.String()) - start) }
	full := in.Project != ""
	fmt.Fprintf(sb, "\n## %s (%s) · %d boards\n", p.Title, p.ID, len(p.Boards))
	if p.Summary != "" {
		sb.WriteString("   " + gist(p.Summary, 450) + "\n")
	} else {
		sb.WriteString("   (no project summary: write one with map_project)\n")
	}
	if p.Reviewing {
		sb.WriteString("   THE USER PRESSED REVIEW, WAITING (map_project, with facts)\n")
	}
	sb.WriteString(factLines(p, in.Budget >= reviewBudget, "", max(left()/3, 400)))

	// order: the board being looked at, waiting ones, the four closest to the work, then newer ones; archived ones last
	near := nearest(p.Boards, in.Focus)
	delete(near, in.Board)
	top := []string{}
	for id := range near {
		top = append(top, id)
	}
	slices.SortFunc(top, func(a, b string) int { return cmp.Or(cmp.Compare(near[b], near[a]), strings.Compare(a, b)) })
	top = top[:min(len(top), 4)]
	rank := func(bb BrainBoard) int {
		at := slices.Index(top, bb.ID)
		switch {
		case bb.ID == in.Board:
			return 0
		case bb.waiting():
			return 1
		case at >= 0:
			return 2 + at
		case bb.Archived:
			return 9
		case bb.Faded:
			return 8
		case bb.Map == nil && bb.Count == 0:
			return 10
		}
		return 7
	}
	boards := slices.Clone(p.Boards) // yeniden eskiye
	slices.SortStableFunc(boards, func(a, b BrainBoard) int { return rank(a) - rank(b) })

	links := ""
	if full {
		links = linkBrief(p, in, min(max(left()/6, 300), 3000)) + conceptBrief(v, p, min(max(left()/12, 200), 600))
	}
	lines := left() - runes(links)
	detail := lines // the room left for details once everyone's decisions fit (at least a third)
	if full {
		for _, bb := range boards {
			detail -= runes(boardShort(p, bb, full))
		}
		detail = min(max(detail, lines/3), briefBudget)
	}
	var hidden []string
	decisions, shown := 0, 0
	for _, bb := range boards {
		text := ""
		if full && (!bb.Faded && !bb.Archived || rank(bb) < 7) {
			if text = boardLine(p, bb, false); runes(text)-runes(boardShort(p, bb, full)) > detail && !bb.waiting() && shown > 0 {
				text = ""
			}
			if text != "" {
				detail -= runes(text) - runes(boardShort(p, bb, full)) // the room of its short line was already set aside
			}
		}
		if text == "" {
			if text = boardShort(p, bb, full); runes(text) > lines && shown > 0 {
				hidden = append(hidden, bb.ID)
				if bb.Map != nil {
					decisions += len(bb.Map.Decisions)
				}
				continue
			}
			detail = 0 // detailed ones come first; once a short one is in the rest are short too
		}
		lines -= runes(text)
		sb.WriteString(text)
		shown++
	}
	if len(hidden) > 0 {
		fmt.Fprintf(sb, "   and %d more boards with %d decisions (search your subject with get_brain(query)): %s\n", len(hidden), decisions, gist(strings.Join(hidden, ", "), 200))
	}
	sb.WriteString(links)
}

// boardShort is the one line of a board: its name and decisions; without decisions what it is.
func boardShort(p BrainProject, bb BrainBoard, full bool) string {
	line := fmt.Sprintf("   • %s %q%s", bb.ID, bb.Title, bb.state())
	switch {
	case bb.Map == nil:
	case full && len(bb.Map.Decisions) > 0:
		if ds, _ := p.ownDecisions(bb.Map.Decisions); len(ds) > 0 {
			for i := range ds {
				ds[i] = gist(ds[i], 200)
			}
			line += " · decisions: " + gist(strings.Join(ds, " · "), 600)
		}
	default:
		line += ": " + gist(bb.Map.Summary, 110)
	}
	if full && bb.Map != nil && len(bb.Map.Open) > 0 {
		line += fmt.Sprintf(" · %d open questions", len(bb.Map.Open))
	}
	return line + "\n"
}

// state of the board: written only when it needs to be known.
func (bb BrainBoard) state() string {
	out := ""
	if bb.Archived {
		out += " · archived"
	} else if bb.Faded {
		out += fmt.Sprintf(" · faded (%d days)", bb.Idle)
	}
	if bb.Asked {
		out += " · THE USER PRESSED MAP, WAITING"
	}
	switch {
	case bb.Map == nil && bb.Count == 0:
		out += " · empty"
	case bb.Map == nil:
		out += " · NOT MAPPED"
	case bb.Stale:
		out += " · map is out of date"
	case bb.Map.Confirmed:
		out += " · confirmed by the user"
	}
	return out
}

// boardLine are the detailed lines of a board; if searched for, with concepts and old decisions and not shortened.
func boardLine(p BrainProject, bb BrainBoard, searched bool) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "   • %s %q%s\n", bb.ID, bb.Title, bb.state())
	if bb.Map == nil {
		if len(bb.Texts) > 0 {
			sb.WriteString("     texts: " + shorten(strings.Join(bb.Texts, " | "), 220) + "\n")
		}
		return sb.String()
	}
	row := func(name string, items []string, n int) {
		if len(items) > 0 {
			text := strings.Join(items, " · ")
			if !searched && n > 0 {
				text = gist(text, n)
			}
			sb.WriteString("     " + name + ": " + text + "\n")
		}
	}
	m := bb.Map
	if searched {
		sb.WriteString("     " + m.Summary + "\n")
		row("concepts", m.Concepts, 0)
	} else {
		sb.WriteString("     " + gist(m.Summary, 240) + "\n")
	}
	if ds, covered := p.ownDecisions(m.Decisions); len(ds) > 0 {
		if covered > 0 {
			ds = append(slices.Clone(ds), fmt.Sprintf("(+%d decisions in the project facts)", covered))
		}
		row("decisions", ds, 0)
	}
	if n := len(m.Changes); n > 0 && searched {
		sb.WriteString("     outdated decisions (no longer hold): " + joinChanges(m.Changes[max(0, n-5):]) + "\n")
	}
	row("what the user could not recall (remind them briefly when it fits)", m.forgotten(), 0)
	row("CONTRADICTION WAITING FOR A DECISION", m.openConflicts(), 0)
	row("open questions", m.Open, 180)
	if !m.Confirmed {
		row("not sure about", m.Unsure, 180)
		row("asked which comes first", m.orderAsked(), 180)
	}
	if len(m.Replies) > 0 {
		sb.WriteString("     ANSWERS OF THE USER (not in the map yet): " + joinReplies(m.Replies) + "\n")
	}
	return sb.String()
}

// linkBrief are the links that fit: those the user confirmed or drew, those close to the work, then the most connected concepts.
func linkBrief(p BrainProject, in briefIn, room int) string {
	if len(p.Links) == 0 {
		return ""
	}
	degree := map[string]int{}
	for _, l := range p.Links {
		degree[foldText(l.From)]++
		degree[foldText(l.To)]++
	}
	focus := stems(in.Focus)
	weight := func(l BoardLink) int {
		w := int(l.best().state())*1000 + degree[foldText(l.From)] + degree[foldText(l.To)]
		for s := range stems(l.From, l.To) {
			if focus[s] {
				w += 100
			}
		}
		return w
	}
	links := slices.Clone(p.Links)
	slices.SortStableFunc(links, func(a, b BoardLink) int { return weight(b) - weight(a) })
	var out []string
	for _, l := range links {
		text := l.String() + l.mark()
		if room -= runes(text) + 3; room < 0 && len(out) > 0 {
			break
		}
		out = append(out, text)
	}
	head := fmt.Sprintf("   Knowledge map (%d links", len(links))
	if len(out) < len(links) {
		head += fmt.Sprintf(", %d'i burada", len(out))
	}
	text := head + "; " + linkMarks + "): " + strings.Join(out, " · ") + "\n"
	if same := p.names.lines(); len(same) > 0 {
		text += "   same thing: " + gist(strings.Join(same, " · "), 300) + "\n"
	}
	return text
}

// conceptBrief are the concept names, so that mapping uses the same ones; those in other projects too with their board.
func conceptBrief(v BrainView, p BrainProject, room int) string {
	here := idsOf(p.Boards)
	var names, shared []string
	for _, c := range v.Concepts { // the most frequent first
		var away []string
		for _, id := range c.Boards {
			if !here[id] {
				away = append(away, id)
			}
		}
		if len(away) == len(c.Boards) {
			continue
		}
		names = append(names, c.Name)
		if len(away) > 0 {
			shared = append(shared, c.Name+" → "+away[0])
		}
	}
	if len(names) == 0 {
		return ""
	}
	text := "   concept names (use the same ones when mapping): " + gist(strings.Join(names, ", "), room) + "\n"
	if len(shared) > 0 {
		text += "   also in other projects: " + gist(strings.Join(shared, ", "), room) + "\n"
	}
	return text
}

func idsOf(boards []BrainBoard) map[string]bool {
	out := map[string]bool{}
	for _, bb := range boards {
		out[bb.ID] = true
	}
	return out
}

// factLines are project facts and waiting proposals. Proposals are written only in a review and when searched for.
func factLines(p BrainProject, proposals bool, q string, room int) string {
	var known, asked []string
	waiting := 0
	for _, f := range p.Facts {
		if q != "" && !matches(q, append([]string{f.Text}, f.Decisions...)...) {
			continue
		}
		switch {
		case f.Confirmed == nil:
			waiting++
			asked = append(asked, fmt.Sprintf("   - %s  [%s]", f.Text, strings.Join(f.Boards, ", ")))
		case f.Changed != nil:
			known = append([]string{fmt.Sprintf("   - %s  (CAREFUL, the decision it rests on changed: %s; the user has not looked yet)", f.Text, f.Changed)}, known...)
		default:
			known = append(known, "   - "+f.Text)
		}
	}
	out := ""
	if len(known) > 0 {
		text, left := fitLines(known, room)
		out += "   PROJECT FACTS (confirmed by the user, hold on every board):\n" + text
		if left > 0 {
			out += fmt.Sprintf("   - and %d more facts: get_brain(query)\n", left)
		}
	}
	switch {
	case waiting == 0:
	case proposals || q != "":
		out += "   proposed project facts (not confirmed by the user yet, do not treat as decided):\n" + strings.Join(asked, "\n") + "\n"
	default:
		out += fmt.Sprintf("   proposed project facts: %d waiting for the user's approval\n", waiting)
	}
	return out
}

// ---------- arama ----------

func wholeWord(q string, fields []string) bool {
	letter := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	for _, f := range fields {
		for f = foldText(f); ; {
			i := strings.Index(f, q)
			if i < 0 {
				break
			}
			before, _ := utf8.DecodeLastRuneInString(f[:i])
			after, size := utf8.DecodeRuneInString(f[i+len(q):])
			if !letter(before) && !letter(after) {
				return true
			}
			f = f[i+len(q)+size:]
		}
	}
	return false
}

// searchProjects is everything about the subject. Boards with it in their map first, then those with it only in their text.
func (b *Brain) searchProjects(sb *strings.Builder, v BrainView, in briefIn, q string) {
	found := false
	for _, p := range v.Projects {
		type hit struct {
			bb   BrainBoard
			rank int
		}
		var hits []hit
		named := matches(q, p.Title, p.Summary)
		var near map[string]float64
		if strings.Contains(q, " ") { // boards that have the words even if not in the same order
			near = nearest(p.Boards, q)
		}
		for _, bb := range p.Boards {
			var text []string
			if m := bb.Map; m != nil {
				text = slices.Concat([]string{m.Summary}, m.Concepts, m.Decisions, m.Open)
				for _, c := range m.Changes {
					text = append(text, c.Old, c.New, c.Why)
				}
			}
			text = append(text, bb.Title, bb.ID)
			rank := 0
			switch {
			case bb.Map != nil && matches(q, bb.Map.Decisions...):
				rank = 1
			case matches(q, text...):
				rank = 2
			case matches(q, bb.Texts...):
				rank = 3
			case near[bb.ID] > 0:
				rank = 4
			case named:
				rank = 5
			default:
				continue
			}
			if rank < 4 && !wholeWord(q, append(text, bb.Texts...)) {
				rank += 5 // a search for "module1" must not put module198 first
			}
			hits = append(hits, hit{bb, rank})
		}
		slices.SortStableFunc(hits, func(a, b hit) int {
			return cmp.Or(a.rank-b.rank, cmp.Compare(near[b.bb.ID], near[a.bb.ID]))
		})
		links, facts := relatedLinks(p.Links, q, p.names), factLines(p, true, q, 2000)
		code := codeSearch(b.store, p, q)
		if len(hits)+len(links) == 0 && facts == "" && code == "" && !named {
			continue
		}
		found = true
		fmt.Fprintf(sb, "\n## %s (%s) · %d boards\n", p.Title, p.ID, len(p.Boards))
		if p.Summary != "" {
			sb.WriteString("   " + gist(p.Summary, 200) + "\n")
		}
		sb.WriteString(facts)
		var hidden []string
		for i, h := range hits {
			text := boardLine(p, h.bb, true)
			if left := in.Budget*4/5 - runes(sb.String()); runes(text) > left && i > 0 {
				if text = boardShort(p, h.bb, true); runes(text) > left+in.Budget/10 {
					hidden = append(hidden, h.bb.ID)
					continue
				}
			}
			sb.WriteString(text)
		}
		if len(hidden) > 0 {
			fmt.Fprintf(sb, "   and %d more boards (search with a narrower word): %s\n", len(hidden), gist(strings.Join(hidden, ", "), 300))
		}
		if len(links) > 0 {
			var lines []string
			for _, l := range links {
				lines = append(lines, fmt.Sprintf("   - %s%s  [%s]", l, l.mark(), gist(strings.Join(l.Boards, ", "), 80)))
			}
			text, left := fitLines(lines, 1500)
			sb.WriteString("   Knowledge map (concept → relation → concept; " + linkMarks + "):\n" + text)
			if left > 0 {
				fmt.Fprintf(sb, "   - and %d more links\n", left)
			}
		}
		sb.WriteString(code)
		if same := p.names.lines(); len(same) > 0 {
			sb.WriteString("   same thing: " + gist(strings.Join(same, " · "), 300) + "\n")
		}
	}
	if !found {
		sb.WriteString("\nThis word is on no board; search with a shorter one or another name.\n")
	}
}
