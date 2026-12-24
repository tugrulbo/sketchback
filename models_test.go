package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Claude places an STL from the project's code folder: path is resolved inside the root and copied
// into data/models; outside the root and non-STL files are refused.
func TestImportModels(t *testing.T) {
	was := modelDir
	modelDir = t.TempDir()
	defer func() { modelDir = was }()
	store, _ := newTestBrain(t)
	info, err := store.Create("demo", "plan", "Plan")
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	os.Mkdir(filepath.Join(repo, ".git"), 0o755)
	os.Mkdir(filepath.Join(repo, "cad"), 0o755)
	os.WriteFile(filepath.Join(repo, "cad", "cube.stl"), cubeSTL(), 0o644)
	os.WriteFile(filepath.Join(repo, "notes.txt"), []byte("x"), 0o644)
	store.SetProjectRoot("demo", repo)

	e := map[string]any{"id": "cube", "type": "rect", "shape": "model", "path": "cad/cube.stl", "x": 0.0, "y": 0.0, "w": 200.0}
	ops := []Op{{"op": "put", "element": e}}
	if err := store.importModels(info.ID, ops); err != nil {
		t.Fatal(err)
	}
	if !modelName.MatchString(str(e, "src")) || e["label"] != "cube.stl" || e["h"] != 150.0 {
		t.Fatalf("imported element %v", e)
	}
	if _, err := store.Draw(info.ID, ops); err != nil {
		t.Fatal(err)
	}
	v, _ := store.Get(info.ID)
	if s, _ := v.Elements[0]["size"].([]any); len(s) != 3 || s[0] != 20.0 || s[2] != 5.0 {
		t.Fatalf("size %v", v.Elements[0]["size"])
	}
	for name, path := range map[string]string{"outside root": "../x.stl", "not an stl": "notes.txt", "missing": "cad/none.stl"} {
		bad := []Op{{"op": "put", "element": map[string]any{"type": "rect", "shape": "model", "path": path}}}
		if err := store.importModels(info.ID, bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// cubeSTL are the 12 triangles of a 20 × 10 × 5 mm box, binary STL; its header starts with "solid" (many programs write it so).
func cubeSTL() []byte {
	p := [8][3]float32{}
	for i := range p {
		p[i] = [3]float32{float32(i&1) * 20, float32(i>>1&1) * 10, float32(i>>2&1) * 5}
	}
	faces := [][3]int{{0, 1, 3}, {0, 3, 2}, {4, 6, 7}, {4, 7, 5}, {0, 4, 5}, {0, 5, 1}, {2, 3, 7}, {2, 7, 6}, {0, 2, 6}, {0, 6, 4}, {1, 5, 7}, {1, 7, 3}}
	var b bytes.Buffer
	head := make([]byte, 80)
	copy(head, "solid cube exported")
	b.Write(head)
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(faces)))
	for _, f := range faces {
		b.Write(make([]byte, 12))
		for _, i := range f {
			for _, c := range p[i] {
				_ = binary.Write(&b, binary.LittleEndian, math.Float32bits(c))
			}
		}
		b.Write([]byte{0, 0})
	}
	return b.Bytes()
}

const textSTL = `solid tri
  facet normal 0 0 1
    outer loop
      vertex 0 0 0
      vertex 12.5 0 0
      vertex 0 8 3
    endloop
  endfacet
endsolid tri
`

func TestModels(t *testing.T) {
	was := modelDir
	modelDir = t.TempDir()
	defer func() { modelDir = was }()
	api := &API{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/models", api.addModel)
	mux.HandleFunc("GET /api/models/{name}", api.getModel)
	post := func(body []byte) (int, stlInfo, string) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/models", bytes.NewReader(body)))
		var out struct {
			stlInfo
			Src string
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out.stlInfo, out.Src
	}

	code, info, src := post(cubeSTL())
	if code != 200 || info.Size != [3]float64{20, 10, 5} || info.Tris != 12 || !modelName.MatchString(src) {
		t.Fatalf("ikili: %d %+v %s", code, info, src)
	}
	if _, _, again := post(cubeSTL()); again != src {
		t.Error("the same model was stored twice")
	}
	code, info, tsrc := post([]byte(textSTL))
	if code != 200 || info.Size != [3]float64{12.5, 8, 3} || info.Tris != 1 {
		t.Fatalf("text: %d %+v", code, info)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/models/"+tsrc, nil))
	if w.Code != 200 || w.Body.Len() != 84+50 { // a text STL is converted to binary
		t.Errorf("indirme: %d %d bayt", w.Code, w.Body.Len())
	}
	for name, body := range map[string][]byte{
		"empty":  []byte("solid x\nfacet\nendsolid x\n"),
		"short":  []byte("abc"),
		"eksik":  cubeSTL()[:84+50*5],
		"number": []byte(strings.Replace(textSTL, "12.5", "on", 1)),
		"sonsuz": []byte(strings.Replace(textSTL, "12.5", "1e99", 1)),
	} {
		if code, _, _ := post(body); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
	if files, _ := os.ReadDir(modelDir); len(files) != 2 {
		t.Errorf("%d files left (the temporary file must be deleted)", len(files))
	}

	// element: the server writes the size from the file, limits the angle, short in the list
	modelInfo.Lock()
	delete(modelInfo.m, src) // try reading from disk too
	modelInfo.Unlock()
	e := Element{"type": "rect", "shape": "model", "src": src, "x": 0.0, "y": 0.0, "w": 200.0, "h": 150.0,
		"size": []any{1.0, 1.0, 1.0}, "view": []any{-30.0, 120.0}}
	if err := fixElement(e, "user"); err != nil {
		t.Fatal(err)
	}
	if line := elementLine(e); !strings.Contains(line, "model:"+src[:6]+" 20×10×5mm 12triangles view=330,90") || strings.Contains(line, "size=") {
		t.Error(line)
	}
	for name, bad := range map[string]Element{
		"uydurma src": {"type": "rect", "shape": "model", "src": "../x.stl"},
		"view":        {"type": "rect", "shape": "model", "src": src, "view": []any{1.0}},
	} {
		if err := fixElement(bad, "claude"); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// A binary STL whose header starts with "solid … facet" is read as binary too (its size fits the binary form); a text STL in capitals works as well.
func TestSTLKinds(t *testing.T) {
	bin := cubeSTL()
	copy(bin, "solid facet normal exported by CAD")
	if info, err := convertSTL(bytes.NewReader(bin), io.Discard, int64(len(bin))); err != nil || info.Tris != 12 {
		t.Fatalf("ikili: %v %+v", err, info)
	}
	if info, err := convertSTL(strings.NewReader(strings.ToUpper(textSTL)), io.Discard, 0); err != nil || info.Tris != 1 {
		t.Fatalf("capitals: %v %+v", err, info)
	}
}
