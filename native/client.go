package main

// client.go: the local API of the running Sketchback.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"time"

	_ "golang.org/x/image/webp"
)

type boardInfo struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Rev   int    `json:"rev"`
}

type projectInfo struct {
	ID     string      `json:"id"`
	Title  string      `json:"title"`
	Boards []boardInfo `json:"boards"`
}

type board struct {
	ID       string        `json:"id"`
	Title    string        `json:"title"`
	Project  string        `json:"project"`
	Rev      int           `json:"rev"`
	Root     string        `json:"root"`
	Elements []*element    `json:"elements"`
	Pencil   []*suggestion `json:"pencil"`
	Version  string        `json:"drawing_version"`
	Gate     *gate         `json:"gate"`
	Tour     *tour         `json:"tour"`
}

type client struct {
	base string
	http http.Client
}

func newClient(base string) *client {
	return &client{base: base, http: http.Client{Timeout: 10 * time.Second}}
}

func (c *client) get(path string, out any) error {
	r, err := c.http.Get(c.base + path)
	return read(r, err, out)
}

// refusal is an answer of the server that says no, in words for the user.
type refusal struct{ text string }

func (r *refusal) Error() string { return r.text }

func read(r *http.Response, err error, out any) error {
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode >= 300 {
		var v struct{ Error string }
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&v)
		return &refusal{or(v.Error, r.Status)}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(r.Body).Decode(out)
}

func (c *client) send(path, kind string, body io.Reader, out any) error {
	r, err := c.http.Post(c.base+path, kind, body)
	return read(r, err, out)
}

func (c *client) post(path string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return c.send(path, "application/json", bytes.NewReader(b), out)
}

// ops saves edits and returns the board's new revision.
func (c *client) ops(board, me string, ch change) (int, error) {
	var v struct{ Rev int }
	body := map[string]any{"client": me, "ops": ch.ops()}
	if len(ch.decided)+len(ch.restored) > 0 {
		body["decided"], body["restored"] = suggestedIDs(ch.decided), rawOf(ch.restored)
	}
	err := c.post(boardPath(board, "/ops"), body, &v)
	return v.Rev, err
}

func boardPath(id, rest string) string { return "/api/boards/" + url.PathEscape(id) + rest }

// do sends a request with another method.
func (c *client) do(method, path string, body io.Reader, kind string) error {
	r, err := http.NewRequest(method, c.base+path, body)
	if err != nil {
		return err
	}
	if kind != "" {
		r.Header.Set("Content-Type", kind)
	}
	a, err := c.http.Do(r)
	return read(a, err, nil)
}

func (c *client) put(path string, body []byte, out any) error {
	r, err := http.NewRequest("PUT", c.base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	a, err := c.http.Do(r)
	return read(a, err, out)
}

// newBoard makes an empty board in the project.
func (c *client) newBoard(project string) (string, error) {
	var v struct{ ID string }
	err := c.post("/api/boards", map[string]any{"project": project, "title": ""}, &v)
	return v.ID, err
}

// model fetches an STL file.
func (c *client) model(src string) ([]byte, error) {
	r, err := c.http.Get(c.base + "/api/models/" + url.PathEscape(src))
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("model %s: %s", src, r.Status)
	}
	return io.ReadAll(r.Body)
}

func (c *client) projects() (out []projectInfo, err error) {
	return out, c.get("/api/projects", &out)
}

func (c *client) board(id string) (*board, error) {
	b := new(board)
	return b, c.get("/api/boards/"+url.PathEscape(id), b)
}

func (c *client) image(src string) (image.Image, error) {
	r, err := c.http.Get(c.base + "/api/images/" + url.PathEscape(src))
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("image %s: %s", src, r.Status)
	}
	img, _, err := image.Decode(r.Body)
	return img, err
}
