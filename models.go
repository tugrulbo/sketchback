package main

// 3D models: rect + shape:"model". src = the STL file the user dropped, data/models/<digest of the contents>.stl (always
// a binary STL; a text STL is converted). The board has only its name, its size (size [x, y, z] mm), the number of triangles (tris) and the
// view angle (view [horizontal, vertical] degrees). The window draws it (native/stl.go); the server checks
// the file and works out the size itself: Claude reads the real size in the list.

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

const (
	maxModel     = 100 << 20 // bytes
	maxTriangles = 2_000_000
)

var (
	modelName = regexp.MustCompile(`^[0-9a-f]{24}\.stl$`)
	modelDir  string // data/models; set by main and by tests
	modelInfo = struct {
		sync.Mutex
		m map[string]stlInfo // the name is the digest of the contents: the information never changes
	}{m: map[string]stlInfo{}}
)

type stlInfo struct {
	Size [3]float64 `json:"size"` // mm, width × depth × height
	Tris int        `json:"tris"`
}

// stlBounds counts the triangles and keeps the box around them.
type stlBounds struct {
	lo, hi [3]float32
	n      int
	seen   bool
}

func (b *stlBounds) add(v [3]float32) {
	for i, c := range v {
		if !b.seen || c < b.lo[i] {
			b.lo[i] = c
		}
		if !b.seen || c > b.hi[i] {
			b.hi[i] = c
		}
	}
	b.seen = true
}

func (b *stlBounds) info() stlInfo {
	var s [3]float64
	for i := range s {
		s[i] = math.Round(float64(b.hi[i]-b.lo[i])*10) / 10
	}
	return stlInfo{Size: s, Tris: b.n}
}

// convertSTL reads a binary or text STL and writes it to out as a binary STL. A wrong count, coordinates that are not numbers or
// infinite and an empty file are refused. size (if known) is the size of the file: there are binary STLs whose header starts with
// "solid" too; if the size fits the binary form exactly it counts as binary.
func convertSTL(in io.Reader, out io.Writer, size int64) (stlInfo, error) {
	r := bufio.NewReaderSize(in, 64<<10)
	head, _ := r.Peek(1024)
	text := bytes.HasPrefix(bytes.TrimLeft(bytes.ToLower(head), " \t\r\n"), []byte("solid")) && bytes.Contains(bytes.ToLower(head), []byte("facet"))
	if text && size > 84 && len(head) >= 84 && size == 84+50*int64(binary.LittleEndian.Uint32(head[80:])) {
		text = false
	}
	var tris []byte // in a text STL the number of triangles is known only at the end: into memory first (at most ~maxModel/5)
	var b stlBounds
	tri := make([]byte, 50)
	put := func(v [3][3]float32) error {
		for _, p := range v {
			for _, c := range p {
				if math.IsNaN(float64(c)) || math.IsInf(float64(c), 0) {
					return errors.New(tr("a coordinate is not a number"))
				}
			}
			b.add(p)
		}
		if b.n++; b.n > maxTriangles {
			return fmt.Errorf(tr("there can be at most %d triangles"), maxTriangles)
		}
		clear(tri)
		for i, p := range v { // the normal stays zero: the window works out the direction of a face from its corners
			for j, c := range p {
				binary.LittleEndian.PutUint32(tri[12+i*12+j*4:], math.Float32bits(c))
			}
		}
		return nil
	}
	header := make([]byte, 84)
	copy(header, "sketchback STL")
	if text {
		var v [3][3]float32
		k := 0
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			f := strings.Fields(sc.Text())
			if len(f) == 0 || !strings.EqualFold(f[0], "vertex") {
				continue
			}
			if len(f) != 4 {
				return stlInfo{}, errors.New(tr("a vertex line must have three numbers"))
			}
			for j := range 3 {
				c, err := strconv.ParseFloat(f[1+j], 32)
				if err != nil {
					return stlInfo{}, fmt.Errorf(tr("not a number: %s"), shorten(f[1+j], 20))
				}
				v[k][j] = float32(c)
			}
			if k++; k == 3 {
				k = 0
				if err := put(v); err != nil {
					return stlInfo{}, err
				}
				tris = append(tris, tri...)
			}
		}
		if err := sc.Err(); err != nil {
			return stlInfo{}, err
		}
		binary.LittleEndian.PutUint32(header[80:], uint32(b.n))
		if _, err := out.Write(header); err != nil {
			return stlInfo{}, err
		}
		if _, err := out.Write(tris); err != nil {
			return stlInfo{}, err
		}
	} else {
		if _, err := io.ReadFull(r, header[:84]); err != nil {
			return stlInfo{}, errors.New(tr("not an STL: too short"))
		}
		n := int(binary.LittleEndian.Uint32(header[80:]))
		if n > maxTriangles {
			return stlInfo{}, fmt.Errorf(tr("there can be at most %d triangles"), maxTriangles)
		}
		copy(header, "sketchback STL\x00")
		if _, err := out.Write(header); err != nil {
			return stlInfo{}, err
		}
		raw := make([]byte, 50)
		for range n {
			if _, err := io.ReadFull(r, raw); err != nil {
				return stlInfo{}, fmt.Errorf(tr("the STL is incomplete: it says %d triangles, there are %d"), n, b.n)
			}
			var v [3][3]float32
			for i := range 3 {
				for j := range 3 {
					v[i][j] = math.Float32frombits(binary.LittleEndian.Uint32(raw[12+i*12+j*4:]))
				}
			}
			if err := put(v); err != nil {
				return stlInfo{}, err
			}
			if _, err := out.Write(tri); err != nil {
				return stlInfo{}, err
			}
		}
	}
	if b.n == 0 {
		return stlInfo{}, errors.New(tr("there are no triangles in the STL"))
	}
	return b.info(), nil
}

// storeModel reads an STL, writes its binary form to data/models under its content hash (the same model never takes
// space twice) and returns that name with the measured size.
func storeModel(in io.Reader, size int64) (string, stlInfo, error) {
	if err := os.MkdirAll(modelDir, 0o755); err != nil {
		return "", stlInfo{}, err
	}
	f, err := os.CreateTemp(modelDir, "upload-*.tmp")
	if err != nil {
		return "", stlInfo{}, err
	}
	defer os.Remove(f.Name()) // no-op once renamed
	sum := sha256.New()
	bw := bufio.NewWriterSize(io.MultiWriter(f, sum), 64<<10)
	info, err := convertSTL(in, bw, size)
	if err == nil {
		err = bw.Flush()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return "", stlInfo{}, err
	}
	name := hex.EncodeToString(sum.Sum(nil))[:24] + ".stl"
	if _, err := os.Stat(filepath.Join(modelDir, name)); err != nil {
		if err := os.Rename(f.Name(), filepath.Join(modelDir, name)); err != nil {
			return "", stlInfo{}, err
		}
	}
	modelInfo.Lock()
	modelInfo.m[name] = info
	modelInfo.Unlock()
	return name, info, nil
}

// addModel: the user dropped an STL on the board.
func (a *API) addModel(w http.ResponseWriter, r *http.Request) {
	defer relax()
	name, info, err := storeModel(http.MaxBytesReader(w, r.Body, maxModel), r.ContentLength)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"src": name, "size": info.Size, "tris": info.Tris})
}

// importModels lets Claude place an STL from the project's code folder: shape:"model" + path:"cad/part.stl"
// (relative to the project root, or absolute inside it). The file is copied into data/models like a dropped one
// and src is filled in; path stays on the element so the user sees where it came from.
func (s *Store) importModels(board string, ops []Op) error {
	for _, op := range ops {
		var e map[string]any
		switch str(op, "op") {
		case "put":
			e, _ = op["element"].(map[string]any)
		case "update":
			e, _ = op["props"].(map[string]any)
		}
		path, ok := e["path"].(string)
		if !ok || path == "" {
			continue
		}
		project := s.projectOf(board)
		if project == "" {
			return fmt.Errorf("%w: %s", ErrNoBoard, board)
		}
		root := s.ProjectRoot(project)
		if root == "" {
			return errors.New("model: this board's project has no code folder yet; link a box to code first")
		}
		abs := filepath.FromSlash(path)
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(root, abs)
		}
		abs = filepath.Clean(abs)
		rel, err := filepath.Rel(root, abs)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("model: %s is outside the project's code folder (%s)", path, root)
		}
		if !strings.EqualFold(filepath.Ext(abs), ".stl") {
			return fmt.Errorf("model: %s is not an .stl file", path)
		}
		f, err := os.Open(abs)
		if err != nil {
			return fmt.Errorf("model: %v", err)
		}
		st, _ := f.Stat()
		if st.Size() > maxModel {
			f.Close()
			return fmt.Errorf("model: %s is larger than %d MB", path, maxModel>>20)
		}
		name, _, err := storeModel(f, st.Size())
		f.Close()
		if err != nil {
			return fmt.Errorf("model %s: %v", path, err)
		}
		e["src"] = name
		e["path"] = filepath.ToSlash(rel)
		if str(op, "op") == "put" {
			if e["label"] == nil {
				e["label"] = filepath.Base(abs)
			}
			w := num(e, "w", 400)
			e["w"] = w
			if e["h"] == nil {
				e["h"] = math.Round(w * 0.75) // same 4:3 box a dropped model gets
			}
		}
	}
	return nil
}

func (a *API) getModel(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !modelName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "max-age=31536000, immutable") // the name is the digest of the contents
	w.Header().Set("Content-Type", "model/stl")
	http.ServeFile(w, r, filepath.Join(modelDir, name))
}

// readModelInfo is the size of the model on disk; read once, then from memory.
func readModelInfo(name string) (stlInfo, bool) {
	modelInfo.Lock()
	info, ok := modelInfo.m[name]
	modelInfo.Unlock()
	if ok || modelDir == "" {
		return info, ok
	}
	f, err := os.Open(filepath.Join(modelDir, name))
	if err != nil {
		return stlInfo{}, false
	}
	defer f.Close()
	st, _ := f.Stat()
	info, err = convertSTL(f, io.Discard, st.Size())
	if err != nil {
		return stlInfo{}, false
	}
	modelInfo.Lock()
	modelInfo.m[name] = info
	modelInfo.Unlock()
	return info, true
}

// fixModel checks the source of the model, writes its size from the file (Claude cannot change it) and limits the view angle.
func fixModel(e Element) error {
	src := str(e, "src")
	if !modelName.MatchString(src) {
		return errors.New("model: src is the name of an STL the user dropped; for an STL in the code folder give path:\"cad/part.stl\"")
	}
	if info, ok := readModelInfo(src); ok {
		e["size"] = []any{info.Size[0], info.Size[1], info.Size[2]}
		e["tris"] = float64(info.Tris)
	}
	if v, ok := e["view"].([]any); ok {
		yaw, _ := v[0].(float64)
		pitch := 0.0
		if len(v) > 1 {
			pitch, _ = v[1].(float64)
		}
		if len(v) != 2 {
			return errors.New("model: view must be [horizontal, vertical] in degrees (e.g. [35, 25])")
		}
		e["view"] = []any{math.Round(math.Mod(math.Mod(yaw, 360)+360, 360)), math.Round(max(-90, min(90, pitch)))}
	} else if e["view"] != nil {
		return errors.New("model: view must be [horizontal, vertical] in degrees (e.g. [35, 25])")
	}
	return nil
}

// modelMark stands for the model in the list: model:2948e0 25×25×40mm 1,204triangles view=35,25
func modelMark(e Element) string {
	src := str(e, "src")
	out := "model:" + src[:min(len(src), 6)]
	if s, ok := e["size"].([]any); ok && len(s) == 3 {
		parts := make([]string, 3)
		for i, c := range s {
			f, _ := c.(float64)
			parts[i] = strconv.FormatFloat(f, 'f', -1, 64)
		}
		out += " " + strings.Join(parts, "×") + "mm"
	}
	if n := num(e, "tris", 0); n > 0 {
		out += " " + trNum(int64(n)) + "triangles"
	}
	if v, ok := e["view"].([]any); ok && len(v) == 2 {
		out += fmt.Sprintf(" view=%v,%v", v[0], v[1])
	}
	return out
}
