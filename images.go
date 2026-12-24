package main

// Pictures: rect + shape:"image". They come from two sources:
//
// 	src  a picture the user pasted: data/images/<digest of the contents>.webp. The board has only its name, the picture is not kept in memory
// 	svg  the text of the drawing, inside the element: Claude and the user can change it, git shows the difference
//
// Without either it is the crossed "place for a picture" of a wireframe. Its label is written below it. The window draws both as
// pictures: no script runs there and no outside address is loaded. The checks here are to tell Claude its mistake.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	maxImage = 12 << 20  // bytes; the window makes it smaller before uploading
	maxSVG   = 100 << 10 // bytes; the window turns a larger one into a picture
	svgNS    = "http://www.w3.org/2000/svg"
)

var (
	imageName = regexp.MustCompile(`^[0-9a-f]{24}\.(webp|png|jpg)$`)
	imageExt  = map[string]string{"image/webp": ".webp", "image/png": ".png", "image/jpeg": ".jpg"}
)

func isPicture(e Element) bool {
	s := str(e, "shape")
	return (s == "image" || s == "model") && str(e, "src") != "" || s == "image" && str(e, "svg") != ""
}

// fixPicture checks the source of the picture; for svg it adds the namespace and the missing part of the size.
func fixPicture(e Element) error {
	if str(e, "shape") == "model" {
		return fixModel(e)
	}
	if str(e, "shape") != "image" {
		return nil
	}
	if src := str(e, "src"); src != "" && !imageName.MatchString(src) {
		return errors.New("src is only the name of a picture the user added; to draw one yourself give svg")
	}
	svg := strings.TrimSpace(str(e, "svg"))
	if svg == "" {
		return nil
	}
	svg, w, h, err := checkSVG(svg)
	if err != nil {
		return fmt.Errorf("svg: %w", err)
	}
	e["svg"] = svg
	if num(e, "w", 0) <= 0 {
		e["w"] = math.Round(min(max(w, 24), 480))
	}
	// Let the box fit the drawing exactly: arrows should touch its edge. Leave a size the window rounded alone.
	if want := num(e, "w", 0) * h / w; math.Abs(num(e, "h", 0)-want) > 1 {
		e["h"] = round1(want)
	}
	return nil
}

// checkSVG checks the text and returns its real size. Adds the namespace if it is missing: the window does not draw it without.
func checkSVG(svg string) (out string, w, h float64, err error) {
	fail := func(format string, args ...any) (string, float64, float64, error) {
		return "", 0, 0, fmt.Errorf(format, args...)
	}
	if len(svg) > maxSVG {
		return fail(tr("it has %d KB, at most %d KB are allowed"), len(svg)>>10, maxSVG>>10)
	}
	dec := xml.NewDecoder(strings.NewReader(svg))
	root := false
	for {
		at := dec.InputOffset()
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fail(tr("not valid XML: %v"), err)
		}
		switch t := tok.(type) {
		case xml.Directive:
			return fail("%s", tr("do not use DOCTYPE"))
		case xml.StartElement:
			if !root {
				root = true
				if t.Name.Local != "svg" {
					return fail(tr("the root element must be <svg>, it is <%s>"), t.Name.Local)
				}
				if t.Name.Space == "" {
					tag := int(at) + len("<svg")
					svg = svg[:tag] + ` xmlns="` + svgNS + `"` + svg[tag:]
				} else if t.Name.Space != svgNS {
					return fail(tr("the namespace must be %s"), svgNS)
				}
				if w, h = svgSize(t.Attr); w <= 0 || h <= 0 {
					return fail(`viewBox="0 0 width height" is required`)
				}
			}
			if n := strings.ToLower(t.Name.Local); n == "script" || n == "foreignobject" {
				return fail(tr("<%s> cannot be used"), t.Name.Local)
			}
			for _, a := range t.Attr {
				if n := strings.ToLower(a.Name.Local); strings.HasPrefix(n, "on") {
					return fail(tr("the event %s cannot be used"), a.Name.Local)
				} else if n == "href" && !strings.HasPrefix(a.Value, "#") && !strings.HasPrefix(a.Value, "data:image/") {
					return fail(tr("no outside address is loaded: %s"), shorten(a.Value, 60))
				}
			}
		}
	}
	if !root {
		return fail("%s", tr("there is no <svg>"))
	}
	return svg, w, h, nil
}

// svgSize is the drawing's own size: width and height if both are numbers (as the window does), else the viewBox.
func svgSize(attrs []xml.Attr) (w, h float64) {
	var bw, bh float64
	for _, a := range attrs {
		switch a.Name.Local {
		case "viewBox":
			f := strings.FieldsFunc(a.Value, func(r rune) bool { return strings.ContainsRune(" ,\t\r\n", r) })
			if len(f) == 4 {
				bw, _ = strconv.ParseFloat(f[2], 64)
				bh, _ = strconv.ParseFloat(f[3], 64)
			}
		case "width":
			w, _ = strconv.ParseFloat(strings.TrimSuffix(a.Value, "px"), 64)
		case "height":
			h, _ = strconv.ParseFloat(strings.TrimSuffix(a.Value, "px"), 64)
		}
	}
	if w > 0 && h > 0 {
		return w, h
	}
	return bw, bh
}

// svgMark stands for the svg text in the list: its size and digest (so that the line changes when it does).
func svgMark(svg string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(svg))
	return fmt.Sprintf("svg:%dB#%04x", len(svg), h.Sum32()&0xffff)
}

// addImage streams the picture to disk (without taking it into memory) and returns its name; the same picture takes no room twice.
// An SVG is not stored, the form to be written into the element is returned.
func (a *API) addImage(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.Header.Get("Content-Type"), "image/svg+xml") {
		text, err := io.ReadAll(io.LimitReader(r.Body, maxSVG+1))
		if err != nil {
			writeErr(w, err)
			return
		}
		svg, sw, sh, err := checkSVG(strings.TrimSpace(string(text)))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"svg": svg, "w": sw, "h": sh})
		return
	}
	dir := filepath.Join(a.agent.dir, "images")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeErr(w, err)
		return
	}
	body := http.MaxBytesReader(w, r.Body, maxImage)
	head := make([]byte, 512)
	n, _ := io.ReadFull(body, head)
	ext := imageExt[http.DetectContentType(head[:n])]
	if ext == "" {
		writeErr(w, errors.New(tr("this file is not a picture (webp, png, jpeg)")))
		return
	}
	f, err := os.CreateTemp(dir, "upload-*.tmp")
	if err != nil {
		writeErr(w, err)
		return
	}
	defer os.Remove(f.Name()) // deletes nothing if it was renamed
	sum := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, sum), io.MultiReader(bytes.NewReader(head[:n]), body))
	if err = errors.Join(err, f.Close()); err != nil {
		writeErr(w, err)
		return
	}
	name := hex.EncodeToString(sum.Sum(nil))[:24] + ext
	if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
		if err := os.Rename(f.Name(), filepath.Join(dir, name)); err != nil {
			writeErr(w, err)
			return
		}
	}
	writeJSON(w, 200, map[string]string{"src": name})
}

func (a *API) getImage(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !imageName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "max-age=31536000, immutable") // the name is the digest of the contents
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, filepath.Join(a.agent.dir, "images", name))
}
