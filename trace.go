package main

// trace.go — trace(a, b): the real call path in the code, no tokens. A call graph is built at function level:
// Go (go/parser): functions, methods (receiver type from the type or the name of the variable), tool closures (defTool("name", …, func…)),
// HandleFunc paths; JS: top-level functions, imported names, "/api/…" strings and wrappers that build the path from a parameter
// (post("map") → POST …/map). Claude is a participant of its own: function using the Claude API package → Claude → tool closure
// (the only step not visible in the code). The shortest path is drawn as a sequence diagram: participant = file (linked to its code), message = call.

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type fnNode struct {
	ID       string
	File     string // relative to the root; empty for claude
	Name     string // visible name: API.mapBoard, POST /api/…, map_board tool
	Kind     string // func | route | tool | claude | top
	From, To int    // lines
}

type fnEdge struct {
	To   string
	Line int    // line of the call (in the caller's file)
	Kind string // call | route | handles | claude
}

type callGraph struct {
	root  string
	nodes map[string]*fnNode
	out   map[string][]fnEdge
}

const claudeNode = "claude"

func (g *callGraph) add(n *fnNode) *fnNode {
	if old := g.nodes[n.ID]; old != nil {
		return old
	}
	g.nodes[n.ID] = n
	return n
}

func (g *callGraph) link(from, to string, line int, kind string) {
	if from == "" || to == "" || from == to && kind != "call" {
		return
	}
	for _, e := range g.out[from] {
		if e.To == to {
			return
		}
	}
	g.out[from] = append(g.out[from], fnEdge{to, line, kind})
}

// CallGraph builds the call graph from the Go and JS files in the project's root (anew on every call; trace is rare).
func (s *Store) CallGraph(board string) (*callGraph, error) {
	pf, err := s.ProjectFiles(board)
	if err != nil {
		return nil, err
	}
	g := &callGraph{root: pf.Root, nodes: map[string]*fnNode{}, out: map[string][]fnEdge{}}
	g.add(&fnNode{ID: claudeNode, Name: "Claude", Kind: "claude"})
	tracked := map[string]bool{}
	var goFiles, jsFiles []string
	for _, f := range pf.All {
		tracked[f] = true
		if skipDir(f) || len(goFiles)+len(jsFiles) >= codeMapMaxFiles {
			continue
		}
		switch codeKind(f) {
		case "go":
			goFiles = append(goFiles, f)
		case "js":
			jsFiles = append(jsFiles, f)
		}
	}
	routes := map[string]string{} // "POST /api/x" → node of the handler
	g.goGraph(goFiles, routes)
	g.jsGraph(jsFiles, tracked, routes)
	return g, nil
}

// ---------- Go ----------

type goFile struct {
	file string
	pkg  string // folder|package
	ast  *ast.File
	fset *token.FileSet
}

func (g *callGraph) goGraph(files []string, routes map[string]string) {
	var parsed []goFile
	funcs := map[string]map[string]string{}   // package → name → node
	meths := map[string]map[string][]string{} // package → method name → nodes ("Type.name")
	module := ""
	if b, err := os.ReadFile(filepath.Join(g.root, "go.mod")); err == nil {
		if m := regexp.MustCompile(`(?m)^module\s+(\S+)`).FindSubmatch(b); m != nil {
			module = string(m[1])
		}
	}
	for _, f := range files {
		src, err := os.ReadFile(filepath.Join(g.root, filepath.FromSlash(f)))
		if err != nil || len(src) > codeMapMaxSize {
			continue
		}
		fset := token.NewFileSet()
		af, err := parser.ParseFile(fset, f, src, parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		pkg := path.Dir(f) + "|" + af.Name.Name
		parsed = append(parsed, goFile{f, pkg, af, fset})
		if funcs[pkg] == nil {
			funcs[pkg], meths[pkg] = map[string]string{}, map[string][]string{}
		}
		for _, d := range af.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			name := fd.Name.Name
			if typ := recvType(fd); typ != "" {
				name = typ + "." + name
			}
			n := g.add(&fnNode{ID: f + ":" + name, File: f, Name: name, Kind: "func",
				From: fset.Position(fd.Pos()).Line, To: fset.Position(fd.End()).Line})
			if fd.Recv == nil {
				funcs[pkg][fd.Name.Name] = n.ID
			} else {
				meths[pkg][fd.Name.Name] = append(meths[pkg][fd.Name.Name], n.ID)
			}
		}
	}
	dirPkg := map[string]string{} // module path → package
	for _, p := range parsed {
		dirPkg[path.Join(module, path.Dir(p.file))] = p.pkg
		if path.Dir(p.file) == "." {
			dirPkg[module] = p.pkg
		}
	}
	for _, p := range parsed {
		line := func(pos token.Pos) int { return p.fset.Position(pos).Line }
		// strict: a function value, not a call (run := a.run); only if the receiver type is known, so that it is not mixed up with reading a field
		resolve := func(env map[string]string, call *ast.CallExpr, strict bool) (string, string) { // node, kind (claude)
			fun := call.Fun
			switch f := fun.(type) {
			case *ast.IndexExpr:
				fun = f.X
			case *ast.IndexListExpr:
				fun = f.X
			}
			switch f := fun.(type) {
			case *ast.Ident:
				return funcs[p.pkg][f.Name], "call"
			case *ast.SelectorExpr:
				if x, ok := f.X.(*ast.Ident); ok && env[x.Name] == "" {
					for _, im := range p.ast.Imports {
						ip, _ := strconv.Unquote(im.Path.Value)
						alias := path.Base(ip)
						if im.Name != nil {
							alias = im.Name.Name
						}
						if alias != x.Name {
							continue
						}
						if strings.Contains(ip, "anthropic") {
							return claudeNode, "claude"
						}
						if q := dirPkg[ip]; q != "" {
							return funcs[q][f.Sel.Name], "call"
						}
						return "", ""
					}
				}
				cands := meths[p.pkg][f.Sel.Name]
				if len(cands) == 0 {
					return "", ""
				}
				if typ := exprType(f.X, env); typ != "" {
					for _, c := range cands {
						if strings.HasSuffix(c, ":"+typ+"."+f.Sel.Name) {
							return c, "call"
						}
					}
				}
				if strict {
					return "", ""
				}
				if len(cands) == 1 {
					return cands[0], "call"
				}
				hint := strings.ToLower(lastName(f.X)) // a.agent.Send → Agent.Send
				for _, c := range cands {
					typ := strings.ToLower(strings.TrimSuffix(c[strings.LastIndex(c, ":")+1:], "."+f.Sel.Name))
					if hint != "" && (strings.Contains(hint, typ) || strings.Contains(typ, hint)) {
						return c, "call"
					}
				}
			}
			return "", ""
		}
		var walk func(cur string, body ast.Node, env map[string]string)
		walk = func(cur string, body ast.Node, env map[string]string) {
			ref := func(e ast.Expr, at token.Pos) { // function value: run := a.run, f(a.handler)
				switch e.(type) {
				case *ast.Ident, *ast.SelectorExpr:
					if to, kind := resolve(env, &ast.CallExpr{Fun: e}, true); to != "" {
						g.link(cur, to, line(at), kind)
					}
				}
			}
			ast.Inspect(body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.AssignStmt:
					for _, r := range n.Rhs {
						ref(r, n.Pos())
					}
					for i, l := range n.Lhs {
						if id, ok := l.(*ast.Ident); ok && i < len(n.Rhs) {
							if t := litType(n.Rhs[i]); t != "" {
								env[id.Name] = t
							}
						}
					}
				case *ast.CallExpr:
					name := callName(n.Fun)
					if len(n.Args) >= 2 {
						lit, isLit := n.Args[0].(*ast.BasicLit)
						fl, isFn := n.Args[len(n.Args)-1].(*ast.FuncLit)
						if isLit && lit.Kind == token.STRING {
							s, _ := strconv.Unquote(lit.Value)
							switch {
							case isFn && strings.Contains(strings.ToLower(name), "tool"): // tool registration: Claude calls it
								t := g.add(&fnNode{ID: "tool:" + s, File: p.file, Name: s + tr(" tool"), Kind: "tool", From: line(fl.Pos()), To: line(fl.End())})
								g.link(claudeNode, t.ID, 0, "claude")
								walk(t.ID, fl.Body, withParams(env, fl.Type))
								return false
							case name == "HandleFunc" || name == "Handle":
								r := g.add(&fnNode{ID: "route:" + s, File: p.file, Name: s, Kind: "route", From: line(n.Pos()), To: line(n.Pos())})
								routes[s] = r.ID
								if isFn {
									h := g.add(&fnNode{ID: p.file + ":" + s, File: p.file, Name: tr("handler ") + s, Kind: "func", From: line(fl.Pos()), To: line(fl.End())})
									g.link(r.ID, h.ID, line(n.Pos()), "handles")
									walk(h.ID, fl.Body, withParams(env, fl.Type))
									return false
								}
								if h, _ := resolve(env, &ast.CallExpr{Fun: n.Args[1]}, false); h != "" {
									g.link(r.ID, h, line(n.Pos()), "handles")
								}
								return true
							}
						}
					}
					if to, kind := resolve(env, n, false); to != "" {
						g.link(cur, to, line(n.Pos()), kind)
					}
					for _, a := range n.Args {
						ref(a, a.Pos())
					}
				}
				return true
			})
		}
		for _, d := range p.ast.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			name := fd.Name.Name
			env := map[string]string{}
			if typ := recvType(fd); typ != "" {
				name = typ + "." + name
				if len(fd.Recv.List[0].Names) > 0 {
					env[fd.Recv.List[0].Names[0].Name] = typ
				}
			}
			walk(p.file+":"+name, fd.Body, withParams(env, fd.Type))
		}
	}
}

func recvType(fd *ast.FuncDecl) string {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return ""
	}
	return typeName(fd.Recv.List[0].Type)
}

func typeName(t ast.Expr) string {
	switch t := t.(type) {
	case *ast.StarExpr:
		return typeName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return typeName(t.X)
	}
	return ""
}

// withParams adds the types of the parameters to the scope (a copy: an inner function must not spoil the outer one).
func withParams(env map[string]string, ft *ast.FuncType) map[string]string {
	out := make(map[string]string, len(env)+4)
	for k, v := range env {
		out[k] = v
	}
	if ft != nil && ft.Params != nil {
		for _, f := range ft.Params.List {
			if t := typeName(f.Type); t != "" {
				for _, n := range f.Names {
					out[n.Name] = t
				}
			}
		}
	}
	return out
}

// litType x := &T{…} / T{…}
func litType(e ast.Expr) string {
	if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.AND {
		e = u.X
	}
	if cl, ok := e.(*ast.CompositeLit); ok {
		return typeName(cl.Type)
	}
	return ""
}

func exprType(e ast.Expr, env map[string]string) string {
	if id, ok := e.(*ast.Ident); ok {
		return env[id.Name]
	}
	return ""
}

func lastName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	case *ast.CallExpr:
		return lastName(e.Fun)
	}
	return ""
}

func callName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	case *ast.IndexExpr:
		return callName(e.X)
	case *ast.IndexListExpr:
		return callName(e.X)
	}
	return ""
}

// ---------- JS ----------

var (
	jsFnDecl   = regexp.MustCompile(`(?m)^[ \t]*(?:export\s+)?(?:default\s+)?(?:async\s+)?function\s*\*?\s*([A-Za-z_$][\w$]*)\s*\(`)
	jsArrowDec = regexp.MustCompile(`(?m)^[ \t]*(?:export\s+)?(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=\s*(?:async\s*)?(?:function\b[^(]*\(|\(|[A-Za-z_$][\w$]*\s*=>)`)
	jsNamed    = regexp.MustCompile(`\bimport\s*\{([^}]*)\}\s*from\s*["']([^"'\n]+)["']`)
	jsCall     = regexp.MustCompile(`([A-Za-z_$][\w$]*)\s*\(`)
	jsMethod   = regexp.MustCompile(`["'](GET|POST|PUT|PATCH|DELETE)["']`)
	argHole    = regexp.MustCompile(`\{\d+\}`)
	jsKeywords = map[string]bool{"if": true, "for": true, "while": true, "switch": true, "catch": true, "function": true, "return": true,
		"typeof": true, "await": true, "new": true, "super": true, "import": true, "with": true, "do": true, "else": true, "of": true, "in": true}
)

type jsFunc struct {
	name     string
	from, to int // bytes
	params   []string
}

type jsWrap struct {
	tpl    string // like "/{0}": {k} is parameter k
	method string
}

// jsSpan walks the code (comments blanked) skipping strings: end of the block / expression starting at i.
func jsBlockEnd(code string, i int) int {
	depth := 0
	for ; i < len(code); i++ {
		switch c := code[i]; c {
		case '"', '\'', '`':
			i = jsStringEnd(code, i)
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth == 0 && c == '}' {
				return i + 1
			}
			if depth < 0 {
				return i
			}
		case ';':
			if depth == 0 {
				return i
			}
		case '\n':
			if depth == 0 {
				return i
			}
		}
	}
	return len(code)
}

// jsParenEnd is where the bracket opened at i closes.
func jsParenEnd(code string, i int) int {
	depth := 0
	for ; i < len(code); i++ {
		switch code[i] {
		case '"', '\'', '`':
			i = jsStringEnd(code, i)
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return len(code)
}

// jsStringEnd is the closing quote of the string starting at i; code inside ${…} of a template string (nested templates too) is skipped.
func jsStringEnd(code string, i int) int {
	q := code[i]
	for j := i + 1; j < len(code); j++ {
		switch c := code[j]; {
		case c == '\\':
			j++
		case c == q:
			return j
		case c == '\n' && q != '`':
			return j
		case q == '`' && c == '$' && j+1 < len(code) && code[j+1] == '{':
			j = jsParenEnd(code, j+1)
		}
	}
	return len(code)
}

// jsFuncs are the functions at the top level (nested ones belong to the outer one).
func jsFuncs(code string) []jsFunc {
	var out []jsFunc
	type hit struct{ at, open int }
	var hits []hit
	names := map[int]string{}
	for _, re := range []*regexp.Regexp{jsFnDecl, jsArrowDec} {
		for _, m := range re.FindAllStringSubmatchIndex(code, -1) {
			hits = append(hits, hit{m[0], m[1]})
			names[m[0]] = code[m[2]:m[3]]
		}
	}
	slices.SortFunc(hits, func(a, b hit) int { return a.at - b.at })
	end := 0
	for _, h := range hits {
		if h.at < end {
			continue // inside the previous one
		}
		f := jsFunc{name: names[h.at], from: h.at}
		// parameters: the first opening bracket
		p := strings.LastIndexByte(code[:h.open], '(')
		if p >= h.at {
			if q := jsParenEnd(code, p); q > p {
				for _, a := range strings.Split(code[p+1:q], ",") {
					a = strings.TrimSpace(a)
					if k := strings.IndexAny(a, " =:"); k >= 0 {
						a = a[:k]
					}
					f.params = append(f.params, a)
				}
			}
		} else if k := strings.Index(code[h.at:h.open], "="); k >= 0 { // x => …
			a := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(code[h.at+k+1:h.open]), "=>"))
			f.params = []string{strings.TrimPrefix(a, "async ")}
		}
		// body: the first { after the parameters or (for an arrow function) the expression
		i := h.open
		if p >= h.at {
			i = jsParenEnd(code, p) + 1
		}
		for i < len(code) && (code[i] == ' ' || code[i] == '\t' || code[i] == '=' || code[i] == '>' || code[i] == '\n' || code[i] == '\r') {
			i++
		}
		f.to = jsBlockEnd(code, i)
		if f.to <= f.from {
			f.to = min(len(code), f.from+1)
		}
		end = f.to
		out = append(out, f)
	}
	return out
}

func (g *callGraph) jsGraph(files []string, tracked map[string]bool, routes map[string]string) {
	type jsInfo struct {
		code    string
		funcs   []jsFunc
		imports map[string][2]string // local name → file, real name
	}
	infos := map[string]*jsInfo{}
	wraps := map[string]jsWrap{} // file:function → wrapper
	for _, f := range files {
		src, err := os.ReadFile(filepath.Join(g.root, filepath.FromSlash(f)))
		if err != nil || len(src) > codeMapMaxSize {
			continue
		}
		in := &jsInfo{code: blankJSComments(string(src)), imports: map[string][2]string{}}
		in.funcs = jsFuncs(in.code)
		for _, m := range jsNamed.FindAllStringSubmatch(in.code, -1) {
			target := resolveSpec(f, m[2], tracked)
			if target == "" {
				continue
			}
			for _, part := range strings.Split(m[1], ",") {
				orig, local, _ := strings.Cut(strings.TrimSpace(part), " as ")
				orig, local = strings.TrimSpace(orig), strings.TrimSpace(local)
				if local == "" {
					local = orig
				}
				if orig != "" {
					in.imports[local] = [2]string{target, orig}
				}
			}
		}
		infos[f] = in
		g.add(&fnNode{ID: f + ":(top)", File: f, Name: path.Base(f) + tr(" (top level)"), Kind: "top", From: 1, To: lineAt(in.code, len(in.code))})
		for _, fn := range in.funcs {
			g.add(&fnNode{ID: f + ":" + fn.name, File: f, Name: fn.name, Kind: "func", From: lineAt(in.code, fn.from), To: lineAt(in.code, fn.to)})
			body := in.code[fn.from:fn.to]
			for k, p := range fn.params { // a wrapper building the path from a parameter: `/${path}`
				if p == "" {
					continue
				}
				for _, m := range jsString.FindAllStringSubmatch(body, -1) {
					if m[3] == "" || !strings.Contains(m[3], "${"+p+"}") {
						continue
					}
					tpl := strings.ReplaceAll(m[3], "${"+p+"}", fmt.Sprintf("{%d}", k))
					tpl = tplHole.ReplaceAllString(tpl, "{}")
					if strings.HasPrefix(tpl, "/") {
						w := jsWrap{tpl: tpl}
						if mm := jsMethod.FindStringSubmatch(body); mm != nil {
							w.method = mm[1]
						}
						wraps[f+":"+fn.name] = w
					}
				}
			}
		}
	}
	routeList := make([]string, 0, len(routes))
	for r := range routes {
		routeList = append(routeList, r)
	}
	slices.Sort(routeList)
	toRoute := func(lit, method string) string {
		best, score := "", 0
		for _, r := range routeList {
			if m, _, ok := strings.Cut(r, " "); ok && method != "" && strings.ToUpper(m) != method && strings.Contains(r, " ") {
				continue
			}
			if s := routeScore(r, lit); s > score {
				best, score = r, s
			}
		}
		return routes[best]
	}
	for f, in := range infos {
		owner := func(off int) string {
			for _, fn := range in.funcs {
				if off >= fn.from && off < fn.to {
					return f + ":" + fn.name
				}
			}
			return f + ":(top)"
		}
		callee := func(name string) string {
			if slices.ContainsFunc(in.funcs, func(fn jsFunc) bool { return fn.name == name }) {
				return f + ":" + name
			}
			if im, ok := in.imports[name]; ok && g.nodes[im[0]+":"+im[1]] != nil {
				return im[0] + ":" + im[1]
			}
			return ""
		}
		code := in.code
		for _, m := range jsCall.FindAllStringSubmatchIndex(code, -1) {
			name := code[m[2]:m[3]]
			if jsKeywords[name] || m[2] > 0 && (code[m[2]-1] == '.' || code[m[2]-1] == '$' && name == "") {
				continue
			}
			if before := strings.TrimRight(code[max(0, m[2]-12):m[2]], " \t"); strings.HasSuffix(before, "function") {
				continue // the definition itself
			}
			from, to := owner(m[0]), callee(name)
			if to == "" || to == from && slices.ContainsFunc(in.funcs, func(fn jsFunc) bool { return fn.from == m[0] }) {
				continue
			}
			line := lineAt(code, m[0])
			if w, ok := wraps[to]; ok { // post("map") → POST …/map
				args := code[m[1]:jsBlockEnd(code, m[1]-1)]
				lit, known := w.tpl, false
				for k, a := range splitArgs(args) {
					s, ok := jsLiteral(a)
					if !ok {
						s = "{}" // a variable: that part of the path can be anything
					}
					known = known || ok
					lit = strings.ReplaceAll(lit, fmt.Sprintf("{%d}", k), s)
				}
				lit = argHole.ReplaceAllString(lit, "") // a parameter not given (default)
				if known || !strings.Contains(w.tpl, "{0}") {
					if r := toRoute(lit, w.method); r != "" {
						g.link(from, r, line, "route")
						continue
					}
				}
			}
			g.link(from, to, line, "call")
		}
		for _, m := range jsString.FindAllStringSubmatchIndex(code, -1) { // direct "/api/…" strings
			s := ""
			for k := 2; k < 8; k += 2 {
				if m[k] >= 0 {
					s = code[m[k]:m[k+1]]
					if k == 6 {
						s = tplHole.ReplaceAllString(s, "{}")
					}
					break
				}
			}
			if !strings.HasPrefix(s, "/") || len(s) < 3 || strings.ContainsAny(s, " \n") {
				continue
			}
			method := ""
			lineEnd := strings.IndexByte(code[m[1]:], '\n')
			if lineEnd < 0 {
				lineEnd = len(code) - m[1]
			}
			if mm := jsMethod.FindStringSubmatch(code[m[1] : m[1]+lineEnd]); mm != nil {
				method = mm[1]
			}
			if r := toRoute(s, method); r != "" {
				g.link(owner(m[0]), r, lineAt(code, m[0]), "route")
			}
		}
	}
}

func splitArgs(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"', '\'', '`':
			i = jsStringEnd(s, i)
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	return append(out, strings.TrimSpace(s[start:]))
}

func jsLiteral(a string) (string, bool) {
	if len(a) >= 2 && (a[0] == '"' || a[0] == '\'' || a[0] == '`') && a[len(a)-1] == a[0] && !strings.Contains(a, "${") {
		return a[1 : len(a)-1], true
	}
	return "", false
}

// ---------- path ----------

// find turns a name into nodes: "tool:map_board" / "map_board" (tool), "POST /api/x" or "/api/x" (path), "file:Function",
// "Type.method", "Function", a file path (every function in it), "Claude".
func (g *callGraph) find(q string) []string {
	q = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(q), "()"))
	if q == "" {
		return nil
	}
	if strings.EqualFold(q, "claude") {
		return []string{claudeNode}
	}
	var exact, loose []string
	for id, n := range g.nodes {
		switch {
		case id == q, id == "tool:"+q, id == "route:"+q:
			exact = append(exact, id)
		case n.Kind == "route" && strings.HasPrefix(q, "/") && strings.HasSuffix(n.Name, " "+q):
			exact = append(exact, id)
		case n.Kind == "func" && (n.Name == q || strings.HasSuffix(n.Name, "."+q) || strings.HasSuffix(id, "/"+q)):
			loose = append(loose, id)
		case n.File != "" && (n.File == q || strings.HasSuffix(n.File, "/"+q)) && n.Kind != "route":
			loose = append(loose, id)
		}
	}
	slices.Sort(exact)
	slices.Sort(loose)
	if len(exact) > 0 {
		return exact
	}
	return loose
}

// path is the shortest call path from a to b (BFS). nil if there is none.
func (g *callGraph) path(from, to []string) []string {
	want := map[string]bool{}
	for _, t := range to {
		want[t] = true
	}
	prev := map[string]string{}
	queue := slices.Clone(from)
	for _, f := range from {
		prev[f] = ""
		if want[f] {
			return []string{f}
		}
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, e := range g.out[cur] {
			if _, seen := prev[e.To]; seen {
				continue
			}
			prev[e.To] = cur
			if want[e.To] {
				var out []string
				for n := e.To; n != ""; n = prev[n] {
					out = append(out, n)
				}
				slices.Reverse(out)
				return out
			}
			queue = append(queue, e.To)
		}
	}
	return nil
}

func (g *callGraph) edge(from, to string) fnEdge {
	for _, e := range g.out[from] {
		if e.To == to {
			return e
		}
	}
	return fnEdge{}
}

func (n *fnNode) ref() string {
	if n.File == "" {
		return n.Name
	}
	return codeRef(n.File, n.From, n.To)
}

// callers are those calling b (to show where the path breaks when none is found).
func (g *callGraph) callers(ids []string) []string {
	var out []string
	for from, es := range g.out {
		for _, e := range es {
			if slices.Contains(ids, e.To) && !slices.Contains(out, from) {
				out = append(out, from)
			}
		}
	}
	slices.Sort(out)
	return out
}

type traceIn struct {
	Board string `json:"board" jsonschema:"a board whose project has a code folder"`
	From  string `json:"from" jsonschema:"start: a file (src/map.js), a function (runMap, API.mapBoard, main.go:API.mapBoard), an HTTP path (POST /api/boards/{id}/map), a tool (tool:map_board) or Claude"`
	To    string `json:"to" jsonschema:"target, written the same way"`
	Draw  *bool  `json:"draw,omitempty" jsonschema:"draw the path on the board as a sequence diagram (default true)"`
	ID    string `json:"id,omitempty" jsonschema:"id of the drawing (default trace); calling again with the same id updates it"`
}

// traceStep is one step of the path (for the code map in the window).
type traceStep struct {
	File string `json:"file,omitempty"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	From int    `json:"from,omitempty"`
	To   int    `json:"to,omitempty"`
	Line int    `json:"line,omitempty"` // line of the call (in the file of the previous step)
}

type traceResult struct {
	Text  string      `json:"text"`
	Steps []traceStep `json:"steps"`
	seq   *sequenceIn
	code  map[string]string
}

// Trace gives the path as text and builds the sequence diagram.
func (s *Store) Trace(in traceIn) (traceResult, error) {
	text, seq, code, steps, err := s.trace(in)
	return traceResult{text, steps, seq, code}, err
}

func (s *Store) trace(in traceIn) (string, *sequenceIn, map[string]string, []traceStep, error) {
	g, err := s.CallGraph(in.Board)
	if err != nil {
		return "", nil, nil, nil, err
	}
	from, to := g.find(in.From), g.find(in.To)
	switch {
	case len(from) == 0:
		return "", nil, nil, nil, fmt.Errorf(tr("from %q was not found in the code (a file, function, path or tool name; look with code_map)"), in.From)
	case len(to) == 0:
		return "", nil, nil, nil, fmt.Errorf(tr("to %q was not found in the code (a file, function, path or tool name; look with code_map)"), in.To)
	}
	p := g.path(from, to)
	if p == nil {
		var sb strings.Builder
		fmt.Fprintf(&sb, "%s → %s: no call path was found in the code (it may be a dynamic call, an event, a timer or a tool call of Claude Code itself).\n", in.From, in.To)
		if c := g.callers(to); len(c) > 0 {
			sb.WriteString("callers of the target: ")
			for i, id := range c[:min(len(c), 8)] {
				if i > 0 {
					sb.WriteString(" · ")
				}
				sb.WriteString(g.nodes[id].ref() + " " + g.nodes[id].Name)
			}
			sb.WriteString("\ntry one of them as from, or read the code.\n")
		}
		return sb.String(), nil, nil, []traceStep{}, nil
	}
	if len(p) > 40 {
		return "", nil, nil, nil, fmt.Errorf(tr("the path is too long (%d steps): give two points closer to each other"), len(p))
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s → %s: %d steps\n", in.From, in.To, len(p)-1)
	seq := &sequenceIn{Board: in.Board, ID: cmpOr(in.ID, "trace"), Style: "clean"}
	part := map[string]string{} // file → participant
	code := map[string]string{} // participant → code link (first function of the path in that file)
	who := func(n *fnNode) string {
		key := n.File
		if n.Kind == "claude" {
			key = "claude"
		}
		if id, ok := part[key]; ok {
			return id
		}
		id := fmt.Sprintf("p%d", len(part)+1)
		part[key] = id
		label, color := path.Base(n.File), "blue"
		switch {
		case n.Kind == "claude":
			label, color = "Claude", "purple"
		case strings.HasSuffix(n.File, ".js"):
			color = "green"
		}
		seq.Participants = append(seq.Participants, seqPart{ID: id, Label: label, Color: color})
		if n.File != "" {
			code[id] = codeRef(filepath.ToSlash(filepath.Join(g.root, n.File)), n.From, n.To)
		}
		return id
	}
	steps := make([]traceStep, 0, len(p))
	for i, id := range p {
		n := g.nodes[id]
		st := traceStep{File: n.File, Name: n.Name, Kind: n.Kind, From: n.From, To: n.To}
		if i > 0 {
			st.Line = g.edge(p[i-1], id).Line
		}
		steps = append(steps, st)
	}
	start := g.nodes[p[0]]
	fmt.Fprintf(&sb, "1. %s  %s\n", start.Name, start.ref())
	seq.Steps = append(seq.Steps, seqStep{Kind: "note", From: who(start), Label: tr("start: ") + start.Name})
	last, route := start, ""
	for i := 1; i < len(p); i++ {
		n, e := g.nodes[p[i]], g.edge(p[i-1], p[i])
		at := ""
		if e.Line > 0 && g.nodes[p[i-1]].File != "" {
			at = fmt.Sprintf(" (called at %s:%d)", g.nodes[p[i-1]].File, e.Line)
		}
		fmt.Fprintf(&sb, "%d. %s  %s%s\n", i+1, n.Name, n.ref(), at)
		if n.Kind == "route" { // a path is not a participant of its own: one message from the browser to the handler
			route = n.Name
			continue
		}
		label := n.Name + "()"
		switch {
		case route != "":
			label, route = route, ""
		case n.Kind == "tool":
			label = n.Name
		case n.Kind == "claude":
			label = "Claude API"
		}
		seq.Steps = append(seq.Steps, seqStep{From: who(last), To: who(n), Label: label})
		last = n
	}
	if route != "" { // ended on a path
		seq.Steps = append(seq.Steps, seqStep{Kind: "note", From: who(last), Label: route})
	}
	return sb.String(), seq, code, steps, nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// traceTool does the work of the trace tool: finds the path, draws it, links the participants to their code.
func traceTool(store *Store, in traceIn) (toolOut, error) {
	defer relax()
	res, err := store.Trace(in)
	if err != nil {
		return toolOut{}, err
	}
	text, seq, code := res.Text, res.seq, res.code
	if seq == nil || in.Draw != nil && !*in.Draw {
		return textOut("%s", text), nil
	}
	out, err := draw(store, in.Board, *seq, func(si sequenceIn, existing []Element) ([]Op, []string, string, error) {
		ops, touched, info, err := buildSequence(si, existing)
		if err != nil {
			return nil, nil, "", err
		}
		byLabel := map[string]string{}
		for _, p := range si.Participants {
			byLabel[p.Label] = code[p.ID]
		}
		for _, op := range ops {
			e, ok := op["element"].(Element)
			if !ok || str(e, "shape") != "lifeline" || byLabel[str(e, "label")] == "" {
				continue
			}
			e["code"] = byLabel[str(e, "label")]
		}
		if err := store.linkCode(in.Board, ops); err != nil {
			return nil, nil, "", err
		}
		return ops, touched, info, nil
	})
	if err != nil {
		return toolOut{}, errors.Join(errors.New(text), err)
	}
	out.Text = text + "\ndrawn: " + out.Text + "\nThe participant boxes are linked to their files: the user selects one and sees the code. Do not explain step by step in the chat, use tell if you want to."
	return out, nil
}

// traceHandler is the path between two files on the code map (GET …/trace?from=&to=); it does not draw.
func (a *API) traceHandler(w http.ResponseWriter, r *http.Request) {
	defer relax()
	q := r.URL.Query()
	res, err := a.store.Trace(traceIn{Board: r.PathValue("id"), From: q.Get("from"), To: q.Get("to")})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
