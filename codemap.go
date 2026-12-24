package main

// Code map: links between the project's files, database tables, data files and outside services.
// The server reads them from the code, no tokens: Go with go/parser (package-level names: which file uses a function / type of which,
// HTTP paths, strings naming data files and addresses, SQL), JS with regular expressions (imports, /api calls matched to paths), SQL files
// (CREATE TABLE, REFERENCES), HTML (script / link). The scan of each file is cached by size + modification time: only a changed
// file is read again. Claude writes the meaning (code_map notes → project.json code_notes); the window shows the Code map tab (native/codemap.go).

import (
	"cmp"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	codeMapMaxFiles = 3000
	codeMapMaxSize  = 512 << 10 // a larger file is not scanned (generated code)
	codeNoteMax     = 160
)

type codeDecl struct {
	Name string `json:"name"`
	Line int    `json:"line"`
}

type codeNode struct {
	ID      string     `json:"id"`   // file path; table:name, data:name, ext:domain
	Kind    string     `json:"kind"` // go | js | html | css | sql | table | data | ext
	Col     string     `json:"col"`  // browser | server | data | external
	Label   string     `json:"label"`
	Lines   int        `json:"lines,omitempty"`
	Decls   []codeDecl `json:"decls,omitempty"`
	Routes  []string   `json:"routes,omitempty"` // HTTP paths this file answers
	Changed string     `json:"changed,omitempty"`
	Note    string     `json:"note,omitempty"`
}

type codeEdge struct {
	From  string   `json:"from"`
	To    string   `json:"to"`
	Kind  string   `json:"kind"` // uses | import | route | asset | sql | data | ext | ref
	N     int      `json:"n"`
	Names []string `json:"names,omitempty"`
	Line  int      `json:"line,omitempty"` // first line it appears on in From
}

type codeMap struct {
	Root  string     `json:"root"`
	Name  string     `json:"name"`
	Nodes []codeNode `json:"nodes"`
	Edges []codeEdge `json:"edges"`
	Cut   bool       `json:"cut,omitempty"`
	Ms    int64      `json:"ms"`
}

// ---------- scanning a file ----------

type nameRef struct {
	Name string
	Line int
}

type fileScan struct {
	size  int64
	mod   time.Time
	kind  string
	lines int
	pkg   string     // Go package (folder + package name)
	decls []codeDecl // Go: package-level name; JS: export / function
	meths []codeDecl // Go: methods (matched by name, not by receiver type)
	refs  []nameRef  // Go: names used (first occurrence)
	sels  []nameRef  // Go: x.Name selectors (a method or another package)
	impts map[string]string
	// common
	specs   []nameRef // JS import paths, HTML src/href
	routes  []nameRef // Go: registered path ("GET /api/x") and the name of its handler (Name = "path\x00handler")
	paths   []nameRef // JS / Go: strings starting with "/" (a path or a served file)
	urls    []nameRef
	datas   []nameRef
	tables  []nameRef // tables used in SQL
	creates []nameRef // CREATE TABLE
	refsTo  [][2]string
}

var scanCache = struct {
	sync.Mutex
	m    map[string]*fileScan
	drop *time.Timer
}{m: map[string]*fileScan{}}

// forgetScans: if the map is not asked for in 2 minutes the cache is emptied (memory budget; reading again takes ~0.4 s).
func forgetScans() {
	scanCache.Lock()
	defer scanCache.Unlock()
	if scanCache.drop != nil {
		scanCache.drop.Stop()
	}
	scanCache.drop = time.AfterFunc(2*time.Minute, func() {
		scanCache.Lock()
		scanCache.m = map[string]*fileScan{}
		scanCache.Unlock()
		release()
	})
}

var (
	urlRe     = regexp.MustCompile(`https?://([a-zA-Z0-9.-]+\.[a-zA-Z]{2,})`)
	dataRe    = regexp.MustCompile(`^(?:[\w.-]+/)*([\w.-]+\.(?:json|jsonl|db|sqlite|sqlite3|csv))$`)
	sqlStart  = regexp.MustCompile(`(?is)^\s*(select|insert|update|delete|with|create|alter|drop|replace)\b`)
	sqlTable  = regexp.MustCompile(`(?i)\b(?:from|join|into|update|table(?: if not exists)?)\s+["` + "`" + `\[]?([a-zA-Z_][\w.]*)`)
	sqlCreate = regexp.MustCompile(`(?i)\bcreate\s+(?:temp(?:orary)?\s+)?table\s+(?:if\s+not\s+exists\s+)?["` + "`" + `\[]?([a-zA-Z_][\w.]*)`)
	sqlRefs   = regexp.MustCompile(`(?i)\breferences\s+["` + "`" + `\[]?([a-zA-Z_][\w.]*)`)
	jsImport  = regexp.MustCompile(`(?:\bimport\s*(?:[\w*{}\s,$]+\s*from\s*)?|\bexport\s*[\w*{}\s,$]*\s*from\s*|\bimport\s*\(\s*|\brequire\s*\(\s*)["']([^"'\n]+)["']`)
	jsString  = regexp.MustCompile("\"((?:\\\\.|[^\"\\\\\\n])*)\"|'((?:\\\\.|[^'\\\\\\n])*)'|`([^`]*)`")
	jsDecl    = regexp.MustCompile(`(?m)^\s*(?:export\s+)?(?:default\s+)?(?:async\s+)?(?:function\*?\s+([A-Za-z_$][\w$]*)|class\s+([A-Za-z_$][\w$]*)|(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=\s*(?:async\s*)?(?:\([^)]*\)|[A-Za-z_$][\w$]*)\s*=>)`)
	htmlSrc   = regexp.MustCompile(`(?i)<(?:script|link|img)\b[^>]*?\b(?:src|href)\s*=\s*["']([^"'#?]+)`)
	tplHole   = regexp.MustCompile(`\$\{[^}]*\}`)
	nonWord   = regexp.MustCompile(`[^a-z0-9]+`)
	sqlWords  = map[string]bool{"primary": true, "key": true, "if": true, "not": true, "exists": true, "select": true, "from": true, "where": true,
		"set": true, "values": true, "table": true, "into": true, "join": true, "update": true, "delete": true, "references": true, "as": true}
)

func codeKind(f string) string {
	switch strings.ToLower(path.Ext(f)) {
	case ".go":
		if strings.HasSuffix(f, "_test.go") {
			return ""
		}
		return "go"
	case ".js", ".mjs", ".cjs", ".ts", ".tsx", ".jsx":
		if strings.HasSuffix(f, ".min.js") {
			return ""
		}
		return "js"
	case ".html", ".htm":
		return "html"
	case ".css":
		return "css"
	case ".sql":
		return "sql"
	}
	return ""
}

func skipDir(f string) bool {
	for _, p := range strings.Split(path.Dir(f), "/") {
		switch p {
		case "vendor", "node_modules", "testdata", "dist", "build", ".git":
			return true
		}
	}
	return false
}

func lineAt(src string, off int) int { return strings.Count(src[:min(off, len(src))], "\n") + 1 }

// blankJSComments replaces comments and regular expressions (/…/) with spaces (line numbers stay the same); strings are not touched.
// ${…} in a template string is read as code (nested templates too).
func blankJSComments(src string) string {
	b := []byte(src)
	blankJS(b, 0, false)
	return string(b)
}

// blankJS handles the code from i on; with hole it is inside ${ … } and returns the position of the closing }.
func blankJS(b []byte, i int, hole bool) int {
	prev := byte('(') // last character that is not a space: is / a division or a regular expression
	depth := 0
	for ; i < len(b); i++ {
		c := b[i]
		switch {
		case c == '"' || c == '\'':
			for i++; i < len(b) && b[i] != c; i++ {
				if b[i] == '\\' {
					i++
				} else if b[i] == '\n' {
					break
				}
			}
			prev = c
		case c == '`':
			for i++; i < len(b) && b[i] != '`'; i++ {
				if b[i] == '\\' {
					i++
				} else if b[i] == '$' && i+1 < len(b) && b[i+1] == '{' {
					i = blankJS(b, i+2, true)
				}
			}
			prev = c
		case hole && c == '{':
			depth++
			prev = c
		case hole && c == '}':
			if depth == 0 {
				return i
			}
			depth--
			prev = c
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			for ; i < len(b) && b[i] != '\n'; i++ {
				b[i] = ' '
			}
		case c == '/' && i+1 < len(b) && b[i+1] == '*':
			for ; i < len(b) && !(b[i] == '*' && i+1 < len(b) && b[i+1] == '/'); i++ {
				if b[i] != '\n' {
					b[i] = ' '
				}
			}
			if i+1 < len(b) {
				b[i], b[i+1] = ' ', ' '
				i++
			}
		case c == '/' && strings.IndexByte("(,=:[!&|?{};+-*%<>~^", prev) >= 0:
			class := false
			for i++; i < len(b) && b[i] != '\n'; i++ {
				if b[i] == '\\' {
					b[i] = ' '
					if i+1 < len(b) && b[i+1] != '\n' {
						i++
						b[i] = ' '
					}
					continue
				}
				if b[i] == '[' {
					class = true
				} else if b[i] == ']' {
					class = false
				} else if b[i] == '/' && !class {
					break
				}
				b[i] = ' '
			}
			prev = '/'
		case c != ' ' && c != '\t' && c != '\n' && c != '\r':
			prev = c
		}
	}
	return i
}

// literal is what is taken from strings: address, data file, path, SQL
func (sc *fileScan) literal(s string, line int) {
	if len(s) > 4000 {
		s = s[:4000]
	}
	if m := urlRe.FindStringSubmatch(s); m != nil && strings.HasPrefix(strings.TrimSpace(s), "http") {
		host := strings.ToLower(m[1])
		if !strings.Contains(host, "localhost") && !strings.HasPrefix(host, "127.") && !strings.HasSuffix(host, "w3.org") &&
			!strings.Contains(host, "example.") && !strings.HasSuffix(host, "schemas.microsoft.com") {
			sc.urls = append(sc.urls, nameRef{host, line})
		}
	}
	t := strings.TrimSpace(s)
	if m := dataRe.FindStringSubmatch(t); m != nil && !strings.ContainsAny(t, "%*") && m[1] != "package.json" {
		sc.datas = append(sc.datas, nameRef{m[1], line})
	}
	if strings.HasPrefix(t, "/") && len(t) >= 3 && !strings.ContainsAny(t, " \n") && strings.ContainsAny(t, "abcdefghijklmnopqrstuvwxyz") {
		sc.paths = append(sc.paths, nameRef{t, line})
	}
	if sqlStart.MatchString(t) {
		for _, m := range sqlCreate.FindAllStringSubmatch(t, -1) {
			if !sqlWords[strings.ToLower(m[1])] {
				sc.creates = append(sc.creates, nameRef{strings.ToLower(m[1]), line})
			}
		}
		for _, m := range sqlTable.FindAllStringSubmatch(t, -1) {
			sc.tables = append(sc.tables, nameRef{strings.ToLower(m[1]), line})
		}
	}
}

func scanGo(src []byte) *fileScan {
	sc := &fileScan{kind: "go", impts: map[string]string{}}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, parser.SkipObjectResolution)
	if err != nil || f == nil {
		return sc
	}
	sc.pkg = f.Name.Name
	line := func(p token.Pos) int { return fset.Position(p).Line }
	for _, im := range f.Imports {
		p, _ := strconv.Unquote(im.Path.Value)
		name := path.Base(p)
		if im.Name != nil {
			name = im.Name.Name
		}
		sc.impts[name] = p
	}
	declared := map[*ast.Ident]bool{}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			declared[d.Name] = true
			if d.Recv != nil {
				sc.meths = append(sc.meths, codeDecl{d.Name.Name, line(d.Pos())})
				if len(d.Recv.List) > 0 {
					t := d.Recv.List[0].Type
					if st, ok := t.(*ast.StarExpr); ok {
						t = st.X
					}
					if id, ok := t.(*ast.Ident); ok {
						sc.meths = append(sc.meths, codeDecl{id.Name + "." + d.Name.Name, line(d.Pos())})
					}
				}
			} else if d.Name.Name != "init" && d.Name.Name != "main" {
				sc.decls = append(sc.decls, codeDecl{d.Name.Name, line(d.Pos())})
			}
		case *ast.GenDecl:
			for _, s := range d.Specs {
				switch s := s.(type) {
				case *ast.TypeSpec:
					declared[s.Name] = true
					sc.decls = append(sc.decls, codeDecl{s.Name.Name, line(s.Pos())})
				case *ast.ValueSpec:
					for _, n := range s.Names {
						declared[n] = true
						if n.Name != "_" {
							sc.decls = append(sc.decls, codeDecl{n.Name, line(n.Pos())})
						}
					}
				}
			}
		}
	}
	seenRef, seenSel := map[string]bool{}, map[string]bool{}
	varType := map[string]string{} // x := &T{…} / T{…}: receiver type of a path handler
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			if len(n.Lhs) == 1 && len(n.Rhs) == 1 {
				x := n.Rhs[0]
				if u, ok := x.(*ast.UnaryExpr); ok && u.Op == token.AND {
					x = u.X
				}
				if cl, ok := x.(*ast.CompositeLit); ok {
					if t, ok := cl.Type.(*ast.Ident); ok {
						if l, ok := n.Lhs[0].(*ast.Ident); ok {
							varType[l.Name] = t.Name
						}
					}
				}
			}
		case *ast.ImportSpec:
			return false
		case *ast.SelectorExpr:
			if x, ok := n.X.(*ast.Ident); ok {
				if p, ok := sc.impts[x.Name]; ok {
					k := p + "." + n.Sel.Name
					if !seenSel[k] {
						seenSel[k] = true
						sc.sels = append(sc.sels, nameRef{k, line(n.Pos())})
					}
					return false
				}
			}
			if !seenSel[n.Sel.Name] {
				seenSel[n.Sel.Name] = true
				sc.sels = append(sc.sels, nameRef{n.Sel.Name, line(n.Sel.Pos())})
			}
			ast.Inspect(n.X, func(m ast.Node) bool { // the left side of a selector uses a name too
				if id, ok := m.(*ast.Ident); ok && !declared[id] && !seenRef[id.Name] {
					seenRef[id.Name] = true
					sc.refs = append(sc.refs, nameRef{id.Name, line(id.Pos())})
				}
				return true
			})
			return false
		case *ast.KeyValueExpr:
			if _, ok := n.Key.(*ast.Ident); ok { // the name of a struct field is not a use of a name
				ast.Inspect(n.Value, func(m ast.Node) bool { return visitIdent(m, declared, seenRef, &sc.refs, line) })
				return false
			}
		case *ast.CallExpr:
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "HandleFunc" || sel.Sel.Name == "Handle") && len(n.Args) == 2 {
				if lit, ok := n.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					pat, _ := strconv.Unquote(lit.Value)
					h := ""
					switch a := n.Args[1].(type) {
					case *ast.SelectorExpr:
						h = a.Sel.Name
						if x, ok := a.X.(*ast.Ident); ok && varType[x.Name] != "" {
							h = varType[x.Name] + "." + h
						}
					case *ast.Ident:
						h = a.Name
					}
					sc.routes = append(sc.routes, nameRef{pat + "\x00" + h, line(n.Pos())})
				}
			}
		case *ast.BasicLit:
			if n.Kind == token.STRING {
				if s, err := strconv.Unquote(n.Value); err == nil {
					sc.literal(s, line(n.Pos()))
				}
			}
		case *ast.Ident:
			return visitIdent(n, declared, seenRef, &sc.refs, line)
		}
		return true
	})
	return sc
}

func visitIdent(n ast.Node, declared map[*ast.Ident]bool, seen map[string]bool, refs *[]nameRef, line func(token.Pos) int) bool {
	id, ok := n.(*ast.Ident)
	if !ok {
		return true
	}
	if !declared[id] && (len(id.Name) > 2 || id.Name[0] >= 'A' && id.Name[0] <= 'Z') && !seen[id.Name] {
		seen[id.Name] = true
		*refs = append(*refs, nameRef{id.Name, line(id.Pos())})
	}
	return true
}

func scanJS(src string) *fileScan {
	sc := &fileScan{kind: "js"}
	code := blankJSComments(src)
	for _, m := range jsImport.FindAllStringSubmatchIndex(code, -1) {
		sc.specs = append(sc.specs, nameRef{code[m[2]:m[3]], lineAt(code, m[0])})
	}
	for _, m := range jsDecl.FindAllStringSubmatchIndex(code, -1) {
		for k := 2; k < 8; k += 2 {
			if m[k] >= 0 {
				sc.decls = append(sc.decls, codeDecl{code[m[k]:m[k+1]], lineAt(code, m[0])})
				break
			}
		}
	}
	for _, m := range jsString.FindAllStringSubmatchIndex(code, -1) {
		for k := 2; k < 8; k += 2 {
			if m[k] >= 0 {
				s := code[m[k]:m[k+1]]
				if k == 6 {
					s = tplHole.ReplaceAllString(s, "{}")
				}
				sc.literal(s, lineAt(code, m[0]))
				break
			}
		}
	}
	return sc
}

func scanSQL(src string) *fileScan {
	sc := &fileScan{kind: "sql"}
	for _, m := range sqlCreate.FindAllStringSubmatchIndex(src, -1) {
		name := strings.ToLower(src[m[2]:m[3]])
		sc.creates = append(sc.creates, nameRef{name, lineAt(src, m[0])})
		end := len(src)
		if k := strings.Index(src[m[1]:], ";"); k >= 0 {
			end = m[1] + k
		}
		for _, r := range sqlRefs.FindAllStringSubmatch(src[m[1]:end], -1) {
			sc.refsTo = append(sc.refsTo, [2]string{name, strings.ToLower(r[1])})
		}
	}
	for _, m := range sqlTable.FindAllStringSubmatchIndex(src, -1) {
		sc.tables = append(sc.tables, nameRef{strings.ToLower(src[m[2]:m[3]]), lineAt(src, m[0])})
	}
	return sc
}

func scanHTML(src string) *fileScan {
	sc := &fileScan{kind: "html"}
	for _, m := range htmlSrc.FindAllStringSubmatchIndex(src, -1) {
		sc.specs = append(sc.specs, nameRef{src[m[2]:m[3]], lineAt(src, m[0])})
	}
	return sc
}

// scanFile scans the file; from the cache if size and modification time are the same.
func scanFile(root, rel, kind string) *fileScan {
	abs := filepath.Join(root, filepath.FromSlash(rel))
	info, err := os.Stat(abs)
	if err != nil || info.IsDir() || info.Size() > codeMapMaxSize {
		return nil
	}
	key := abs
	scanCache.Lock()
	old := scanCache.m[key]
	scanCache.Unlock()
	if old != nil && old.size == info.Size() && old.mod.Equal(info.ModTime()) {
		return old
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil
	}
	var sc *fileScan
	switch kind {
	case "go":
		sc = scanGo(data)
	case "js":
		sc = scanJS(string(data))
	case "sql":
		sc = scanSQL(string(data))
	case "html":
		sc = scanHTML(string(data))
	default:
		sc = &fileScan{kind: kind}
	}
	sc.size, sc.mod, sc.lines = info.Size(), info.ModTime(), strings.Count(string(data), "\n")+1
	if kind == "go" {
		sc.pkg = path.Dir(rel) + ":" + sc.pkg
	}
	scanCache.Lock()
	if len(scanCache.m) > 2*codeMapMaxFiles {
		clear(scanCache.m)
	}
	scanCache.m[key] = sc
	scanCache.Unlock()
	return sc
}

// ---------- map ----------

type edgeKey struct{ from, to, kind string }

type mapBuilder struct {
	nodes map[string]*codeNode
	order []string
	edges map[edgeKey]*codeEdge
}

func (mb *mapBuilder) node(id, kind, col, label string) *codeNode {
	if n := mb.nodes[id]; n != nil {
		return n
	}
	n := &codeNode{ID: id, Kind: kind, Col: col, Label: label}
	mb.nodes[id] = n
	mb.order = append(mb.order, id)
	return n
}

func (mb *mapBuilder) edge(from, to, kind, name string, line int) {
	if from == to {
		return
	}
	k := edgeKey{from, to, kind}
	e := mb.edges[k]
	if e == nil {
		e = &codeEdge{From: from, To: to, Kind: kind, Line: line}
		mb.edges[k] = e
	}
	if name != "" && !slices.Contains(e.Names, name) {
		e.N++
		if len(e.Names) < 8 {
			e.Names = append(e.Names, name)
		}
	} else if name == "" && e.N == 0 {
		e.N = 1
	}
	if line > 0 && (e.Line == 0 || line < e.Line) {
		e.Line = line
	}
}

func colOf(kind string) string {
	switch kind {
	case "go", "sql":
		return "server"
	case "js", "html", "css":
		return "browser"
	}
	return "data"
}

// routeScore: how well a path string in the browser ("/api/boards/{}/files" or only "/files") fits this HTTP path
// (-1: does not fit; else the number of parts equal to the string). If only the end is given its last part must be equal.
func routeScore(route, lit string) int {
	if i := strings.IndexByte(route, ' '); i >= 0 {
		route = route[i+1:]
	}
	if i := strings.IndexAny(lit, "?#"); i >= 0 {
		lit = lit[:i]
	}
	more := strings.HasSuffix(lit, "/") && len(lit) > 1 // "/step/" + n: a part is added at the end
	rs, ls := strings.Split(strings.Trim(route, "/"), "/"), strings.Split(strings.Trim(lit, "/"), "/")
	if more {
		ls = append(ls, "{}")
	}
	wild := func(s string) bool { return strings.HasPrefix(s, "{") }
	if len(rs) == 0 || len(ls) == 0 || ls[0] == "" {
		return -1
	}
	if len(rs) > 0 && strings.HasSuffix(rs[len(rs)-1], "...}") && len(ls) >= len(rs) {
		ls = ls[:len(rs)]
	}
	if len(ls) > len(rs) {
		return -1
	}
	off := len(rs) - len(ls)
	if off > 0 && !slices.ContainsFunc(rs[:off], wild) { // only the end is given: the start comes from a helper such as boardUrl
		return -1
	}
	if off > 0 && !more && (wild(rs[len(rs)-1]) || wild(ls[len(ls)-1])) {
		return -1
	}
	score := 0
	for i, l := range ls {
		r := rs[off+i]
		switch {
		case !wild(r) && !wild(l) && r != l:
			return -1
		case r == l:
			score++
		}
	}
	if off > 0 && score == 0 {
		return -1
	}
	return score
}

func (s *Store) CodeMap(board string) (*codeMap, error) {
	start := time.Now()
	defer forgetScans()
	pf, err := s.ProjectFiles(board)
	if err != nil {
		return nil, err
	}
	v, _ := s.Get(board)
	notes := s.CodeNotes(v.Project)
	root := pf.Root
	out := &codeMap{Root: root, Name: pf.Name}
	changed := map[string]string{}
	for _, c := range pf.Changed {
		switch {
		case c.Gone:
			changed[c.File] = "D"
		case c.New:
			changed[c.File] = "A"
		default:
			changed[c.File] = "M"
		}
	}
	tracked := map[string]bool{}
	for _, f := range pf.All {
		tracked[f] = true
	}
	mb := &mapBuilder{nodes: map[string]*codeNode{}, edges: map[edgeKey]*codeEdge{}}
	scans := map[string]*fileScan{}
	var files []string
	for _, f := range pf.All {
		k := codeKind(f)
		if k == "" || skipDir(f) || changed[f] == "D" {
			continue
		}
		if len(files) >= codeMapMaxFiles {
			out.Cut = true
			break
		}
		sc := scanFile(root, f, k)
		if sc == nil {
			continue
		}
		files = append(files, f)
		scans[f] = sc
		n := mb.node(f, k, colOf(k), path.Base(f))
		n.Lines, n.Changed, n.Note = sc.lines, changed[f], notes[f]
		n.Decls = slices.Clone(sc.decls[:min(len(sc.decls), 40)])
	}

	// Go: where package-level names and methods are defined
	type owner struct {
		file string
		line int
	}
	defs := map[string]map[string]owner{}  // package → name → file
	meths := map[string]map[string]owner{} // package → method name → file (first definition)
	dirPkg := map[string]string{}          // folder → package key
	modPath := ""
	if data, err := os.ReadFile(filepath.Join(root, "go.mod")); err == nil {
		for _, l := range strings.Split(string(data), "\n") {
			if p, ok := strings.CutPrefix(strings.TrimSpace(l), "module "); ok {
				modPath = strings.TrimSpace(p)
				break
			}
		}
	}
	for _, f := range files {
		sc := scans[f]
		if sc.kind != "go" || sc.pkg == "" {
			continue
		}
		dirPkg[path.Dir(f)] = sc.pkg
		if defs[sc.pkg] == nil {
			defs[sc.pkg], meths[sc.pkg] = map[string]owner{}, map[string]owner{}
		}
		for _, d := range sc.decls {
			defs[sc.pkg][d.Name] = owner{f, d.Line}
		}
		for _, d := range sc.meths {
			if _, ok := meths[sc.pkg][d.Name]; !ok {
				meths[sc.pkg][d.Name] = owner{f, d.Line}
			}
		}
	}
	routes := map[string]string{} // path → file that answers it
	var routeList []string
	for _, f := range files {
		sc := scans[f]
		switch sc.kind {
		case "go":
			for _, r := range sc.refs {
				if o, ok := defs[sc.pkg][r.Name]; ok && o.file != f {
					mb.edge(f, o.file, "uses", r.Name, r.Line)
				}
			}
			for _, r := range sc.sels {
				if p, name, ok := strings.Cut(r.Name, "."); ok && modPath != "" && strings.HasPrefix(p, modPath+"/") {
					pk := dirPkg[strings.TrimPrefix(p, modPath+"/")]
					if o, ok := defs[pk][name]; ok {
						mb.edge(f, o.file, "uses", name, r.Line)
					}
					continue
				}
				if o, ok := meths[sc.pkg][r.Name]; ok && o.file != f {
					mb.edge(f, o.file, "uses", r.Name, r.Line)
				}
			}
			for _, r := range sc.routes {
				pat, h, _ := strings.Cut(r.Name, "\x00")
				at := f
				if _, short, ok := strings.Cut(h, "."); ok && meths[sc.pkg][h].file == "" {
					h = short // type unknown: by name
				}
				if o, ok := meths[sc.pkg][h]; ok {
					at = o.file
				} else if o, ok := defs[sc.pkg][h]; ok {
					at = o.file
				}
				routes[pat] = at
				routeList = append(routeList, pat)
				mb.nodes[at].Routes = append(mb.nodes[at].Routes, pat)
			}
		case "js", "html":
			for _, r := range sc.specs {
				if strings.HasPrefix(r.Name, "http") {
					continue
				}
				target := resolveSpec(f, r.Name, tracked)
				if target == "" || mb.nodes[target] == nil {
					continue
				}
				kind := "import"
				if sc.kind == "html" || mb.nodes[target].Kind == "css" {
					kind = "asset"
				}
				mb.edge(f, target, kind, "", r.Line)
			}
		}
	}
	slices.Sort(routeList)
	// browser → server: path strings to HTTP paths; a served file ("/style.css") to the file
	for _, f := range files {
		sc := scans[f]
		for _, p := range sc.paths {
			if sc.kind == "go" {
				continue
			}
			best, bestScore := "", 0
			for _, r := range routeList {
				if sc := routeScore(r, p.Name); sc > bestScore {
					best, bestScore = r, sc
				}
			}
			if best != "" {
				mb.edge(f, routes[best], "route", best, p.Line)
			} else {
				if t := servedFile(f, p.Name, tracked); t != "" && mb.nodes[t] != nil {
					mb.edge(f, t, "asset", "", p.Line)
				}
			}
		}
	}
	// SQL tables, data files, outside services
	tables := map[string]bool{}
	for _, f := range files {
		for _, c := range scans[f].creates {
			tables[c.Name] = true
		}
	}
	for _, f := range files {
		sc := scans[f]
		for _, c := range sc.creates {
			mb.node("table:"+c.Name, "table", "data", c.Name)
			mb.edge(f, "table:"+c.Name, "sql", "CREATE", c.Line)
		}
		for _, t := range sc.tables {
			if tables[t.Name] {
				mb.edge(f, "table:"+t.Name, "sql", "", t.Line)
			}
		}
		for _, r := range sc.refsTo {
			if tables[r[1]] {
				mb.edge("table:"+r[0], "table:"+r[1], "ref", "", 0)
			}
		}
		for _, d := range sc.datas {
			if tracked[d.Name] && mb.nodes[d.Name] != nil {
				continue
			}
			mb.node("data:"+d.Name, "data", "data", d.Name)
			mb.edge(f, "data:"+d.Name, "data", "", d.Line)
		}
		for _, u := range sc.urls {
			mb.node("ext:"+u.Name, "ext", "external", u.Name)
			mb.edge(f, "ext:"+u.Name, "ext", "", u.Line)
		}
	}
	browserSide(mb)
	for _, id := range mb.order {
		out.Nodes = append(out.Nodes, *mb.nodes[id])
	}
	for _, e := range mb.edges {
		out.Edges = append(out.Edges, *e)
	}
	slices.SortFunc(out.Edges, func(a, b codeEdge) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(b.N, a.N), cmp.Compare(a.To, b.To), cmp.Compare(a.Kind, b.Kind))
	})
	out.Ms = time.Since(start).Milliseconds()
	return out, nil
}

// browserSide: JS running in the browser = reached from an HTML page (through imports / loads) or standing under
// public, static …; the others (Node scripts, tools) go to the server column.
func browserSide(mb *mapBuilder) {
	web := map[string]bool{}
	var queue []string
	for _, id := range mb.order {
		n := mb.nodes[id]
		inWeb := slices.ContainsFunc(strings.Split(path.Dir(id), "/"), func(p string) bool {
			return p == "public" || p == "static" || p == "www" || p == "web" || p == "client" || p == "frontend" || p == "wwwroot"
		})
		if n.Kind == "html" || inWeb && (n.Kind == "js" || n.Kind == "css") {
			web[id] = true
			queue = append(queue, id)
		}
	}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for k := range mb.edges {
			if k.from == id && (k.kind == "import" || k.kind == "asset") && !web[k.to] {
				web[k.to] = true
				queue = append(queue, k.to)
			}
		}
	}
	for _, id := range mb.order {
		if n := mb.nodes[id]; (n.Kind == "js" || n.Kind == "css") && !web[id] {
			n.Col = "server"
		}
	}
}

// resolveSpec turns a relative path in JS / HTML into a file of the repository.
func resolveSpec(from, spec string, tracked map[string]bool) string {
	if !strings.HasPrefix(spec, ".") && !strings.HasPrefix(spec, "/") {
		if strings.Contains(spec, "/") || strings.Contains(spec, ".") { // index.html: "js/app.js", "style.css"
			spec = "./" + spec
		} else {
			return "" // npm package
		}
	}
	if strings.HasPrefix(spec, "/") {
		return servedFile(from, spec, tracked)
	}
	base := path.Join(path.Dir(from), spec)
	for _, c := range []string{base, base + ".js", base + ".ts", base + "/index.js", base + ".mjs"} {
		if tracked[c] {
			return c
		}
	}
	return ""
}

// servedFile looks for a path from the root such as "/x/y.css" below one of the file's parent folders (public/ is served).
func servedFile(from, p string, tracked map[string]bool) string {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	if path.Ext(p) == "" {
		return ""
	}
	for d := path.Dir(from); ; d = path.Dir(d) {
		c := path.Join(d, p)
		if tracked[c] {
			return c
		}
		if d == "." || d == "/" || d == "" {
			return ""
		}
	}
}

// ---------- Claude's notes on meaning (project.json → code_notes) ----------

func (s *Store) CodeNotes(project string) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.projects[project]; p != nil {
		return maps.Clone(p.Notes)
	}
	return nil
}

func (s *Store) SetCodeNotes(project string, notes map[string]string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.projects[project]
	if p == nil {
		return 0, errors.New("no such project")
	}
	if p.Notes == nil {
		p.Notes = map[string]string{}
	}
	n := 0
	for f, t := range notes {
		f = strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(f)), "./")
		t = strings.Join(strings.Fields(t), " ")
		if f == "" {
			continue
		}
		if t == "" {
			delete(p.Notes, f)
		} else {
			p.Notes[f] = shorten(t, codeNoteMax)
		}
		n++
	}
	s.saveProjectLocked(p)
	return n, nil
}

// ---------- text for Claude ----------

var colTitle = map[string]string{"browser": "BROWSER", "server": "SERVER", "data": "DATA", "external": "OUTSIDE SERVICES"}

func (m *codeMap) node(id string) *codeNode {
	i := slices.IndexFunc(m.Nodes, func(n codeNode) bool { return n.ID == id })
	if i < 0 {
		return nil
	}
	return &m.Nodes[i]
}

func edgeWord(e codeEdge) string {
	switch e.Kind {
	case "route":
		return "calls " + strings.Join(e.Names, ", ")
	case "import":
		return "import"
	case "asset":
		return "loads"
	case "sql":
		return "SQL"
	case "data":
		return "reads/writes"
	case "ext":
		return "request"
	case "ref":
		return "FK"
	}
	return strings.Join(e.Names, ", ")
}

// Text is the digest of code_map: files by column (lines, changed, note), links between columns, what each Go file uses most.
func (m *codeMap) Text() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "code map: %s · %d nodes · %d links (%d ms; read from the code by the server)\n", m.Name, len(m.Nodes), len(m.Edges), m.Ms)
	for _, col := range []string{"browser", "server", "data", "external"} {
		var lines []string
		for _, n := range m.Nodes {
			if n.Col != col {
				continue
			}
			l := "- " + n.ID
			if n.Lines > 0 {
				l += fmt.Sprintf(" (%d)", n.Lines)
			}
			if n.Changed != "" {
				l += " [" + n.Changed + "]"
			}
			if n.Note != "" {
				l += " — " + n.Note
			}
			lines = append(lines, l)
		}
		if len(lines) > 0 {
			sb.WriteString(colTitle[col] + ":\n" + strings.Join(lines, "\n") + "\n")
		}
	}
	var cross, inner []string
	byFrom := map[string][]codeEdge{}
	for _, e := range m.Edges {
		a, b := m.node(e.From), m.node(e.To)
		if a == nil || b == nil {
			continue
		}
		if a.Col != b.Col || e.Kind != "uses" && e.Kind != "import" {
			cross = append(cross, fmt.Sprintf("- %s → %s: %s", e.From, strings.TrimPrefix(strings.TrimPrefix(e.To, "data:"), "ext:"), shorten(edgeWord(e), 140)))
		} else {
			byFrom[e.From] = append(byFrom[e.From], e)
		}
	}
	if len(cross) > 0 {
		sb.WriteString("BETWEEN COLUMNS:\n" + strings.Join(cross[:min(len(cross), 120)], "\n") + "\n")
		if len(cross) > 120 {
			fmt.Fprintf(&sb, "(+%d links)\n", len(cross)-120)
		}
	}
	for _, n := range m.Nodes {
		es := byFrom[n.ID]
		if len(es) == 0 {
			continue
		}
		var parts []string
		for _, e := range es[:min(len(es), 6)] {
			parts = append(parts, fmt.Sprintf("%s(%d)", path.Base(e.To), max(e.N, 1)))
		}
		more := ""
		if len(es) > 6 {
			more = fmt.Sprintf(" +%d", len(es)-6)
		}
		inner = append(inner, fmt.Sprintf("- %s → %s%s", path.Base(n.ID), strings.Join(parts, " "), more))
	}
	if len(inner) > 0 {
		sb.WriteString("WITHIN A COLUMN (file → what it uses most, number of names in brackets):\n" + strings.Join(inner, "\n") + "\n")
	}
	if m.Cut {
		sb.WriteString("(file limit: not all were scanned)\n")
	}
	sb.WriteString("For details code_map(file); to write what files are for use notes.\n")
	return sb.String()
}

// FileText is the detail of one file: its definitions, what it uses, what uses it, its paths.
func (m *codeMap) FileText(file string) (string, error) {
	file = strings.TrimPrefix(filepath.ToSlash(file), "./")
	n := m.node(file)
	if n == nil {
		for i := range m.Nodes {
			if path.Base(m.Nodes[i].ID) == file || strings.HasSuffix(m.Nodes[i].ID, "/"+file) {
				n = &m.Nodes[i]
				break
			}
		}
	}
	if n == nil {
		return "", fmt.Errorf("%s is not on the map (only Go, JS, HTML, CSS and SQL files; no tests or vendor)", file)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s · %s · %d lines", n.ID, colTitle[n.Col], n.Lines)
	if n.Changed != "" {
		sb.WriteString(" · changed [" + n.Changed + "]")
	}
	sb.WriteString("\n")
	if n.Note != "" {
		sb.WriteString("not: " + n.Note + "\n")
	}
	if len(n.Decls) > 0 {
		var ds []string
		for _, d := range n.Decls {
			ds = append(ds, fmt.Sprintf("%s:%d", d.Name, d.Line))
		}
		sb.WriteString("definitions: " + strings.Join(ds, " ") + "\n")
	}
	if len(n.Routes) > 0 {
		sb.WriteString("paths it answers: " + strings.Join(n.Routes, " · ") + "\n")
	}
	var outE, inE []string
	for _, e := range m.Edges {
		if e.From == n.ID {
			outE = append(outE, fmt.Sprintf("- %s: %s (line %d)", e.To, shorten(edgeWord(e), 160), e.Line))
		}
		if e.To == n.ID {
			inE = append(inE, fmt.Sprintf("- %s: %s", e.From, shorten(edgeWord(e), 160)))
		}
	}
	if len(outE) > 0 {
		sb.WriteString("USES:\n" + strings.Join(outE[:min(len(outE), 60)], "\n") + "\n")
	}
	if len(inE) > 0 {
		sb.WriteString("USED BY:\n" + strings.Join(inE[:min(len(inE), 60)], "\n") + "\n")
	}
	return sb.String(), nil
}

// ---------- drawing on the board ----------

// diagram is the map to be drawn on the board: the neighbourhood of the given file, else what has links between columns.
func (m *codeMap) diagram(board, focus string) (diagramIn, error) {
	in := diagramIn{Board: board, ID: "code-map", Direction: "right", Lines: "elbow", Style: "clean"}
	keep := map[string]bool{}
	var edges []codeEdge
	if focus != "" {
		focus = strings.TrimPrefix(filepath.ToSlash(focus), "./")
		if m.node(focus) == nil {
			for _, n := range m.Nodes {
				if path.Base(n.ID) == focus {
					focus = n.ID
				}
			}
		}
		if m.node(focus) == nil {
			return in, fmt.Errorf("%s is not on the map", focus)
		}
		in.ID = "code-map-" + strings.NewReplacer("/", "-", ".", "-").Replace(focus)
		keep[focus] = true
		for _, e := range m.Edges {
			if e.From == focus || e.To == focus {
				keep[e.From], keep[e.To] = true, true
				edges = append(edges, e)
			}
		}
	} else {
		for _, e := range m.Edges {
			a, b := m.node(e.From), m.node(e.To)
			if a != nil && b != nil && (a.Col != b.Col || e.Kind == "ref") {
				keep[e.From], keep[e.To] = true, true
				edges = append(edges, e)
			}
		}
	}
	if len(keep) == 0 {
		return in, errors.New("there are no links to draw")
	}
	if len(keep) > 70 {
		return in, fmt.Errorf("%d nodes do not fit on the board: draw the neighbourhood of one file with file", len(keep))
	}
	ids := map[string]string{}
	color := map[string]string{"browser": "blue", "server": "green", "data": "purple", "external": "gray"}
	shape := map[string]string{"table": "cylinder", "data": "document", "ext": "cloud"}
	for _, n := range m.Nodes {
		if !keep[n.ID] {
			continue
		}
		id := "cm-" + strings.Trim(nonWord.ReplaceAllString(strings.ToLower(n.ID), "-"), "-")
		ids[n.ID] = id
		c := color[n.Col]
		if n.Changed != "" {
			c = "orange"
		}
		in.Nodes = append(in.Nodes, diagramNode{ID: id, Label: n.Label, Shape: shape[n.Kind], Lane: map[string]string{"browser": tr("Browser"), "server": tr("Server"), "data": tr("Data"), "external": tr("Outside services")}[n.Col], Color: c})
	}
	for _, e := range edges {
		label := ""
		if e.Kind == "route" && len(e.Names) == 1 {
			label = e.Names[0]
		} else if e.Kind == "route" {
			label = fmt.Sprintf(tr("%d routes"), len(e.Names))
		}
		in.Edges = append(in.Edges, diagramEdge{From: ids[e.From], To: ids[e.To], Label: shorten(label, 40), Dashed: e.Kind == "data" || e.Kind == "ext"})
	}
	return in, nil
}

// ---------- browser ----------

func (a *API) codeMapHandler(w http.ResponseWriter, r *http.Request) {
	defer relax()
	m, err := a.store.CodeMap(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, m)
}

type codeMapIn struct {
	Board string            `json:"board" jsonschema:"a board whose project has a code folder"`
	File  string            `json:"file,omitempty" jsonschema:"details of one file: definitions, what it uses, what uses it, HTTP paths it answers"`
	Notes map[string]string `json:"notes,omitempty" jsonschema:"file → what it is for, one short sentence in the user's language (at most 160 characters; an empty text deletes the note). Shown in the Code map tab and in the digest"`
	Draw  bool              `json:"draw,omitempty" jsonschema:"draw the map on the board (diagram with lanes): with file its neighbourhood, else the files that have links between columns"`
}

// ---------- tie to the brain: get_brain(query) also brings the code of the subject ----------

// codeSearch is the subject looked up in the project's code: boxes linked to code on boards (concept → its code → file), files whose name /
// definition / path / note matches, and their neighbours one step away. Empty without a code folder. The boxes are the bridge between concept
// and code: a word like "timeline strip" may not be in the code, but is found if a plan box is linked to it.
func codeSearch(s *Store, p BrainProject, q string) string {
	if q == "" || len(p.Boards) == 0 || s.ProjectRoot(p.ID) == "" {
		return ""
	}
	var bridges []string
	files := map[string]bool{}
	for _, bb := range p.Boards {
		v, err := s.Get(bb.ID)
		if err != nil {
			continue
		}
		for _, e := range v.Elements {
			m, ok := e["code"].(map[string]any)
			if !ok {
				continue
			}
			file, _ := m["file"].(string)
			label := str(e, "label")
			if file == "" || !matches(q, label, file) {
				continue
			}
			a, z := linkLines(m)
			bridges = append(bridges, fmt.Sprintf("   - %q (%s) → its code → %s", gist(strings.ReplaceAll(label, "\n", " "), 70), bb.ID, codeRef(file, a, z)))
			files[file] = true
		}
	}
	cm, err := s.CodeMap(p.Boards[0].ID)
	if err != nil {
		if len(bridges) == 0 {
			return ""
		}
		cm = &codeMap{}
	}
	byID := map[string]*codeNode{}
	for i := range cm.Nodes {
		n := &cm.Nodes[i]
		byID[n.ID] = n
		names := append([]string{n.ID, n.Note}, n.Routes...)
		for _, d := range n.Decls {
			names = append(names, d.Name)
		}
		if matches(q, names...) {
			files[n.ID] = true
		}
	}
	if len(bridges)+len(files) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("   In the code (code map; details with code_map(file)):\n")
	text, left := fitLines(bridges, 700)
	sb.WriteString(text)
	if left > 0 {
		fmt.Fprintf(&sb, "   - and %d more boxes\n", left)
	}
	var lines []string
	for _, f := range slices.Sorted(maps.Keys(files)) {
		n := byID[f]
		if n == nil {
			continue
		}
		var uses, by []string
		for _, e := range cm.Edges {
			switch {
			case e.From == f && len(uses) < 6:
				uses = append(uses, path.Base(e.To))
			case e.To == f && len(by) < 6:
				by = append(by, path.Base(e.From))
			}
		}
		l := "   - " + f
		if n.Note != "" {
			l += " — " + gist(n.Note, 100)
		}
		if len(uses) > 0 {
			l += " · uses: " + strings.Join(uses, ", ")
		}
		if len(by) > 0 {
			l += " · used by: " + strings.Join(by, ", ")
		}
		lines = append(lines, l)
	}
	text, left = fitLines(lines, 1200)
	sb.WriteString(text)
	if left > 0 {
		fmt.Fprintf(&sb, "   - and %d more files\n", left)
	}
	return sb.String()
}
