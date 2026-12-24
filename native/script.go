package main

// script.go: the text of a code sheet: caret, selection, typing, undo, and how its lines break into rows. No drawing.

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const tabCells = 4

// place is a spot between letters; col counts letters, not bytes.
type place struct{ line, col int }

func (a place) before(b place) bool { return a.line < b.line || a.line == b.line && a.col < b.col }

// after is where the text ends that starts at a.
func (a place) after(text string) place {
	n := strings.Count(text, "\n")
	if n == 0 {
		return place{a.line, a.col + utf8.RuneCountInString(text)}
	}
	return place{a.line + n, utf8.RuneCountInString(text[strings.LastIndexByte(text, '\n')+1:])}
}

// fix is one change of the text, for undo.
type fix struct {
	at        place
	old, new  string
	caret     place // where the selection was
	other     place
	typed     bool // letters typed one after another are undone together
	finished  bool
	keepsSpan bool // indenting: the selection stays
}

type script struct {
	lines      []string
	caret      place
	other      place // the other end of the selection; the same as caret when nothing is selected
	undo, redo []fix
	version    int // counts changes of the text
}

func newScript(lines []string) script {
	if len(lines) == 0 {
		lines = []string{""}
	}
	return script{lines: slices.Clone(lines)}
}

func (s *script) text() string { return strings.Join(s.lines, "\n") }

func (s *script) size(line int) int { return utf8.RuneCountInString(s.lines[line]) }

func (s *script) clamp(p place) place {
	p.line = max(0, min(p.line, len(s.lines)-1))
	p.col = max(0, min(p.col, s.size(p.line)))
	return p
}

func (s *script) span() (a, b place) {
	if s.other.before(s.caret) {
		return s.other, s.caret
	}
	return s.caret, s.other
}

func (s *script) between(a, b place) string {
	first := []rune(s.lines[a.line])
	if a.line == b.line {
		return string(first[a.col:b.col])
	}
	var out strings.Builder
	out.WriteString(string(first[a.col:]))
	for _, l := range s.lines[a.line+1 : b.line] {
		out.WriteString("\n" + l)
	}
	out.WriteString("\n" + string([]rune(s.lines[b.line])[:b.col]))
	return out.String()
}

func (s *script) selected() string { return s.between(s.span()) }

// put replaces what lies between a and b.
func (s *script) put(a, b place, text string) {
	parts := strings.Split(string([]rune(s.lines[a.line])[:a.col])+text+string([]rune(s.lines[b.line])[b.col:]), "\n")
	if len(parts) == b.line-a.line+1 {
		copy(s.lines[a.line:], parts)
	} else {
		s.lines = slices.Concat(s.lines[:a.line], parts, s.lines[b.line+1:])
	}
	s.version++
}

// replace writes text over the selection.
func (s *script) replace(text string, typed bool) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	a, b := s.span()
	old := s.between(a, b)
	if old == "" && text == "" {
		return
	}
	if n := len(s.undo); typed && old == "" && n > 0 && s.undo[n-1].typed && !s.undo[n-1].finished && s.undo[n-1].at.after(s.undo[n-1].new) == a {
		s.undo[n-1].new += text
		s.undo[n-1].finished = text == " "
	} else {
		s.undo = append(s.undo, fix{at: a, old: old, new: text, caret: s.caret, other: s.other, typed: typed})
	}
	s.redo = nil
	s.put(a, b, text)
	s.caret = a.after(text)
	s.other = s.caret
}

func (s *script) travel(back bool) {
	from, to := &s.undo, &s.redo
	if !back {
		from, to = to, from
	}
	n := len(*from)
	if n == 0 {
		return
	}
	f := (*from)[n-1]
	*from = (*from)[:n-1]
	f.finished = true
	*to = append(*to, f)
	if back {
		s.put(f.at, f.at.after(f.new), f.old)
		s.caret, s.other = f.caret, f.other
		return
	}
	s.put(f.at, f.at.after(f.old), f.new)
	s.caret = f.at.after(f.new)
	if s.other = s.caret; f.keepsSpan {
		s.other = f.at
	}
}

func (s *script) goTo(p place, extend bool) {
	if s.caret = s.clamp(p); !extend {
		s.other = s.caret
	}
}

func kindOf(r rune) int {
	switch {
	case unicode.IsSpace(r):
		return 0
	case unicode.IsLetter(r), unicode.IsDigit(r), r == '_':
		return 1
	}
	return 2
}

// step is the place next to p, a letter or a word further.
func (s *script) step(p place, dir int, word bool) place {
	l := []rune(s.lines[p.line])
	if dir < 0 && p.col == 0 {
		if p.line == 0 {
			return p
		}
		return place{p.line - 1, s.size(p.line - 1)}
	}
	if dir > 0 && p.col == len(l) {
		if p.line == len(s.lines)-1 {
			return p
		}
		return place{p.line + 1, 0}
	}
	if !word {
		return place{p.line, p.col + dir}
	}
	i := p.col
	if dir < 0 {
		for i > 0 && kindOf(l[i-1]) == 0 {
			i--
		}
		for k := i; i > 0 && k > 0 && kindOf(l[i-1]) == kindOf(l[k-1]); {
			i--
		}
	} else {
		for k := i; i < len(l) && kindOf(l[i]) == kindOf(l[k]); {
			i++
		}
		for i < len(l) && kindOf(l[i]) == 0 {
			i++
		}
	}
	return place{p.line, i}
}

// wordAt is what a double click selects.
func (s *script) wordAt(p place) (a, b place) {
	l := []rune(s.lines[p.line])
	if len(l) == 0 {
		return p, p
	}
	i := min(p.col, len(l)-1)
	x, y := i, i
	for x > 0 && kindOf(l[x-1]) == kindOf(l[i]) {
		x--
	}
	for y < len(l) && kindOf(l[y]) == kindOf(l[i]) {
		y++
	}
	return place{p.line, x}, place{p.line, y}
}

// home goes to the first letter of the line, and from there to its start.
func (s *script) home() place {
	first := utf8.RuneCountInString(s.lines[s.caret.line]) - utf8.RuneCountInString(strings.TrimLeft(s.lines[s.caret.line], " \t"))
	if s.caret.col == first {
		first = 0
	}
	return place{s.caret.line, first}
}

func (s *script) erase(dir int, word bool) {
	if s.caret == s.other {
		s.other = s.step(s.caret, dir, word)
	}
	s.replace("", false)
}

// breakLine starts a line as deep as this one.
func (s *script) breakLine() {
	a, _ := s.span()
	l := string([]rune(s.lines[a.line])[:a.col])
	s.replace("\n"+l[:len(l)-len(strings.TrimLeft(l, " \t"))], false)
}

func (s *script) unit() string {
	for _, l := range s.lines {
		if strings.HasPrefix(l, "\t") {
			return "\t"
		}
	}
	return "  "
}

// indent moves the selected lines in or out; without a selection it writes a tab.
func (s *script) indent(out bool) {
	a, b := s.span()
	unit := s.unit()
	if a.line == b.line && !out {
		s.replace(unit, false)
		return
	}
	if b.col == 0 && b.line > a.line {
		b.line--
	}
	was, others := s.caret, s.other
	var lines []string
	for _, l := range s.lines[a.line : b.line+1] {
		switch {
		case !out && l != "":
			l = unit + l
		case out && strings.HasPrefix(l, "\t"):
			l = l[1:]
		case out:
			l = l[min(len(l)-len(strings.TrimLeft(l, " ")), len(unit)):]
		}
		lines = append(lines, l)
	}
	s.other, s.caret = place{a.line, 0}, place{b.line, s.size(b.line)}
	if text := strings.Join(lines, "\n"); text != s.selected() {
		s.replace(text, false)
		f := &s.undo[len(s.undo)-1]
		f.caret, f.other, f.keepsSpan = was, others, true
		s.other = place{a.line, 0}
	} else {
		s.caret, s.other = was, others
	}
}

// offset and placeAt translate to the letters of the whole text, the way Windows counts for input methods.
func (s *script) offset(p place) int {
	n := p.col
	for i := range p.line {
		n += s.size(i) + 1
	}
	return n
}

func (s *script) placeAt(n int) place {
	for i := range s.lines {
		if k := s.size(i); n <= k {
			return place{i, max(0, n)}
		} else {
			n -= k + 1
		}
	}
	return s.clamp(place{len(s.lines), 1 << 30})
}

// ---------- rows ----------

// row is a piece of a line that fits into the window; line -1: a line that was deleted (extra).
type row struct {
	line     int
	from, to int
	extra    string
	more     bool // there is a piece above
}

// cells tells in which cell each letter starts, and where the line ends. nil: letter n lies in cell n.
func cells(l string, mono func(rune) bool) []int {
	plain := true
	for i := 0; i < len(l) && plain; i++ {
		plain = l[i] >= ' ' && l[i] < utf8.RuneSelf
	}
	if plain {
		return nil
	}
	out := make([]int, 0, len(l)+1)
	x := 0
	for _, r := range l {
		out = append(out, x)
		switch {
		case r == '\t':
			x += tabCells - x%tabCells
		case r < utf8.RuneSelf || mono(r):
			x++
		default:
			x += 2
		}
	}
	return append(out, x)
}

func cellOf(cs []int, col int) int {
	if cs == nil {
		return col
	}
	return cs[min(col, len(cs)-1)]
}

// colAt is the letter whose left edge is nearest to the cell.
func colAt(cs []int, n int, cell float64) int {
	if cs == nil {
		return max(0, min(n, int(cell+0.5)))
	}
	for i := range n {
		if cell < float64(cs[i]+cs[i+1])/2 {
			return i
		}
	}
	return n
}

const hang = 2 // a continued line starts two cells further in, so that it does not read as a new one

// broken cuts a line where it has to go on below: after a space if there is one, else anywhere.
func broken(l string, cs []int, wide int) []int {
	rs := []rune(l)
	var cuts []int
	start, room := 0, wide
	for start < len(rs) {
		base, end, space := cellOf(cs, start), start, 0
		for end < len(rs) && cellOf(cs, end+1)-base <= room {
			if end++; unicode.IsSpace(rs[end-1]) {
				space = end
			}
		}
		if end == len(rs) {
			break
		}
		if space > start && strings.TrimSpace(string(rs[start:space])) != "" {
			end = space
		}
		if start = max(end, start+1); start < len(rs) {
			cuts = append(cuts, start)
		}
		room = max(1, wide-hang)
	}
	return cuts
}

// ---------- colours ----------

type tint struct {
	from, to int // letters
	class    byte
}

var (
	words = func() map[string]bool {
		m := map[string]bool{}
		for _, w := range strings.Fields("package import func return if else for range var const type struct interface map chan go defer select switch case default " +
			"break continue nil true false let function class new this export from async await try catch finally throw typeof of in null undefined " +
			"def elif while with as pass None True False lambda yield public private static void int string bool float64 int64 error SELECT FROM WHERE " +
			"INSERT INTO UPDATE DELETE CREATE TABLE PRIMARY KEY REFERENCES JOIN select from where insert into update delete create table") {
			m[w] = true
		}
		return m
	}()
	tokens     = regexp.MustCompile("(//.*$|/\\*.*?\\*/|--\\s.*$)|(\"(?:\\\\.|[^\"\\\\])*\"|'(?:\\\\.|[^'\\\\])*'|`[^`]*`)|\\b(\\d[\\d_.]*)\\b|\\b([A-Za-z_]\\w*)\\b")
	hashTokens = regexp.MustCompile("(#.*$)|(\"(?:\\\\.|[^\"\\\\])*\"|'(?:\\\\.|[^'\\\\])*')|\\b(\\d[\\d_.]*)\\b|\\b([A-Za-z_]\\w*)\\b")
	hashFiles  = regexp.MustCompile(`(?i)\.(py|sh|ya?ml|toml|rb|ps1|r|conf|ini)$`)
)

// colours finds comments, strings, numbers, keywords and called functions, like the browser's editor.
func colours(l string, hash bool) (out []tint) {
	if len(l) > 5000 { // generated code
		return nil
	}
	re := tokens
	if hash {
		re = hashTokens
	}
	at, n := 0, 0 // bytes and letters so far
	count := func(to int) int {
		n += utf8.RuneCountInString(l[at:to])
		at = to
		return n
	}
	for _, m := range re.FindAllStringSubmatchIndex(l, -1) {
		class := byte(0)
		switch {
		case m[2] >= 0:
			class = 'c'
		case m[4] >= 0:
			class = 's'
		case m[6] >= 0:
			class = 'n'
		case words[l[m[0]:m[1]]]:
			class = 'k'
		case m[1] < len(l) && l[m[1]] == '(':
			class = 'f'
		}
		if class != 0 {
			from := count(m[0])
			out = append(out, tint{from, count(m[1]), class})
		}
	}
	return
}
