package main

// Research with sources: in a research drawing every box is a claim. The sources of a claim are an address + a short quote that is on the page
// word for word. While drawing the server opens the page and looks for the quote (no tokens): ✓ there · not found ·
// could not be opened. The result is written to the element (sources[].check) and becomes the tag "↗ 2 sources ✓" below the box (cite, citeColor;
// native/draw.go). A claim without a source is drawn grey and dashed; when it gets one Claude's colour comes back (claimColors).
// Quotes not found and claims without a source are named to Claude in the tool result; the Why card shows the sources.
// Only outside addresses are opened (not the local network or the computer itself), 2 MB, 8 s; tuning → no_source_check switches it off.

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

type sourceIn struct {
	URL   string `json:"url" jsonschema:"address of the source (http/https)"`
	Quote string `json:"quote" jsonschema:"a short quote that is on the page WORD FOR WORD (at most 200 characters); the server looks for it, do not invent"`
	Title string `json:"title,omitempty" jsonschema:"name of the source (page title, document name)"`
}

const (
	sourceQuoteMax = 200
	sourceMaxBody  = 2 << 20
	sourceTimeout  = 8 * time.Second
	sourceMaxPer   = 6 // sources per element
	claimGray      = "#868e96"
	claimFill      = "#f1f3f5"
)

// sourceCheck is the state of the quote on the page.
type sourceCheck struct {
	State string // ok | missing | unreachable | unchecked
	Why   string // unreachable / reason for unchecked
	At    time.Time
}

var sourceCache = struct {
	sync.Mutex
	m map[string]sourceCheck // url + "\x00" + quote; 1 hour
}{m: map[string]sourceCheck{}}

// checkSources handles claims and sources in Claude's drawing operations (before store.Draw): checks the sources,
// writes the tag, greys a claim without a source. The notes it returns are added to the tool result.
func (s *Store) checkSources(board string, ops []Op) []string {
	v, _ := s.Get(board)
	cur := map[string]Element{}
	for _, e := range v.Elements {
		cur[str(e, "id")] = e
	}
	type job struct {
		src map[string]any
		key string
	}
	var jobs []job
	var touched []Element // the element (put) or the fields (update) to handle
	var bases []Element   // for update its state on the board
	for _, op := range ops {
		var el, base Element
		switch op["op"] {
		case "put":
			el = asElement(op["element"])
			if el != nil {
				op["element"] = el
			}
		case "update":
			id, _ := op["id"].(string)
			el = asElement(op["props"])
			if el != nil {
				op["props"] = el
				base = cur[id]
			}
		}
		if el == nil {
			continue
		}
		_, hasSrc := el["sources"]
		claim := el["claim"] == true || (el["claim"] == nil && base != nil && base["claim"] == true)
		if !hasSrc && !claim {
			continue
		}
		if hasSrc {
			list := normSources(el["sources"])
			el["sources"] = list
			for _, raw := range list {
				if src := raw.(map[string]any); src["url"] != "" {
					jobs = append(jobs, job{src, src["url"].(string) + "\x00" + src["quote"].(string)})
				}
			}
		}
		touched, bases = append(touched, el), append(bases, base)
	}
	if len(touched) == 0 {
		return nil
	}
	// checking: at most 6 pages at a time, all of it at most ~10 s
	results := map[string]sourceCheck{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for _, j := range jobs {
		if _, ok := results[j.key]; ok {
			continue
		}
		mu.Lock()
		results[j.key] = sourceCheck{}
		mu.Unlock()
		wg.Add(1)
		go func(j job) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			c := verifySource(j.src["url"].(string), j.src["quote"].(string))
			mu.Lock()
			results[j.key] = c
			mu.Unlock()
		}(j)
	}
	wg.Wait()
	var notes []string
	var bare []string
	for i, el := range touched {
		base := bases[i]
		get := func(k string) any {
			if v, ok := el[k]; ok {
				return v
			}
			if base != nil {
				return base[k]
			}
			return nil
		}
		id, _ := get("id").(string)
		list, _ := get("sources").([]any)
		ok, bad := 0, 0
		for _, raw := range list {
			src, _ := raw.(map[string]any)
			if src == nil {
				continue
			}
			if el["sources"] != nil { // newly written sources: the result goes to the element
				c := results[fmt.Sprint(src["url"])+"\x00"+fmt.Sprint(src["quote"])]
				src["check"] = c.State
				src["checked"] = c.At.UTC().Format(time.RFC3339)
				if c.Why != "" {
					src["why"] = c.Why
				} else {
					delete(src, "why")
				}
			}
			switch src["check"] {
			case "ok":
				ok++
			case "missing":
				bad++
				notes = append(notes, fmt.Sprintf("%s: the quote was not found on the page: %q (%s): write it word for word or give another source", id, gist(fmt.Sprint(src["quote"]), 60), src["url"]))
			case "unreachable":
				bad++
				notes = append(notes, fmt.Sprintf("%s: %s could not be opened (%s): give another source or tell the user", id, src["url"], src["why"]))
			}
		}
		claim := get("claim") == true
		colors, _ := get("claimColors").([]any)
		switch {
		case len(list) == 0 && claim:
			bare = append(bare, id)
			if len(colors) == 0 { // Claude's colour is kept and comes back with a source
				el["claimColors"] = []any{orDefault(get("stroke"), "#1e1e1e"), orDefault(get("fill"), "transparent"), orDefault(get("strokeStyle"), "solid")}
			}
			el["stroke"], el["fill"], el["strokeStyle"], el["fillStyle"] = claimGray, claimFill, "dashed", "solid"
			el["cite"], el["citeColor"] = tr("↗ no source"), claimGray
		case len(list) == 0:
			el["cite"], el["citeColor"] = nil, nil
		default:
			if len(colors) == 3 {
				el["stroke"], el["fill"], el["strokeStyle"] = colors[0], colors[1], colors[2]
				el["claimColors"] = nil
			}
			label, color := "↗ "+tr("1 source"), "#1971c2"
			if len(list) > 1 {
				label = "↗ " + fmt.Sprintf(tr("%d sources"), len(list))
			}
			switch {
			case bad > 0:
				label, color = fmt.Sprintf(tr("%s · %d not verified"), label, bad), "#e8590c"
			case ok == len(list):
				label += " ✓"
			}
			el["cite"], el["citeColor"] = label, color
		}
		if base == nil { // put: do not write empty fields
			for _, k := range []string{"cite", "citeColor", "claimColors"} {
				if el[k] == nil {
					delete(el, k)
				}
			}
		}
	}
	if len(bare) > 0 {
		notes = append(notes, "claims without a source (shown grey and dashed): "+strings.Join(bare, ", ")+": give sources, or claim:false if it is not a claim")
	}
	return notes
}

func asElement(v any) Element {
	m, _ := v.(map[string]any) // Element = map[string]any
	return m
}

func orDefault(v any, d string) any {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return d
}

// normSources tidies the sources given: address, quote (at most 200 characters), title; at most 6.
func normSources(v any) []any {
	var in []any
	switch l := v.(type) {
	case []any:
		in = l
	case []sourceIn:
		for _, s := range l {
			in = append(in, map[string]any{"url": s.URL, "quote": s.Quote, "title": s.Title})
		}
	case []map[string]any:
		for _, s := range l {
			in = append(in, s)
		}
	}
	out := []any{}
	for _, raw := range in {
		m, _ := raw.(map[string]any)
		if m == nil {
			continue
		}
		u := strings.TrimSpace(fmt.Sprint(orDefault(m["url"], "")))
		q := strings.Join(strings.Fields(fmt.Sprint(orDefault(m["quote"], ""))), " ")
		if r := []rune(q); len(r) > sourceQuoteMax {
			q = string(r[:sourceQuoteMax])
		}
		src := map[string]any{"url": u, "quote": q}
		if t := strings.TrimSpace(fmt.Sprint(orDefault(m["title"], ""))); t != "" {
			src["title"] = t
		}
		for _, k := range []string{"check", "checked", "why"} { // if a source checked earlier comes back unchanged
			if x, ok := m[k]; ok {
				src[k] = x
			}
		}
		out = append(out, src)
		if len(out) == sourceMaxPer {
			break
		}
	}
	return out
}

// verifySource opens the page and looks for the quote (cached).
func verifySource(raw, quote string) sourceCheck {
	key := raw + "\x00" + quote
	sourceCache.Lock()
	if c, ok := sourceCache.m[key]; ok && time.Since(c.At) < time.Hour {
		sourceCache.Unlock()
		return c
	}
	sourceCache.Unlock()
	c := sourceCheck{At: time.Now()}
	switch {
	case tuning().NoSourceCheck:
		c.State, c.Why = "unchecked", "checking is switched off"
	case strings.TrimSpace(quote) == "":
		c.State, c.Why = "unchecked", "no quote"
	default:
		text, err := fetchText(raw)
		switch {
		case err != nil:
			c.State, c.Why = "unreachable", err.Error()
		case quoteIn(text, quote):
			c.State = "ok"
		default:
			c.State = "missing"
		}
	}
	sourceCache.Lock()
	if len(sourceCache.m) > 500 {
		clear(sourceCache.m)
	}
	sourceCache.m[key] = c
	sourceCache.Unlock()
	return c
}

var errLocal = errors.New("local addresses are not opened")

// sourceLocalOK only in tests: the test page runs on the computer itself.
var sourceLocalOK = false

// sourceClient connects to outside addresses only: the computer itself and the local network are blocked (after a redirect too).
var sourceClient = &http.Client{
	Timeout: sourceTimeout,
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{Timeout: 5 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if sourceLocalOK && ip != nil && ip.IsLoopback() {
				return nil
			}
			if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
				return errLocal
			}
			return nil
		}}).DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 6 * time.Second,
		MaxIdleConns:          2,
		IdleConnTimeout:       10 * time.Second,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		return nil
	},
}

func fetchText(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("the address is not http(s)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), sourceTimeout)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; sketchback source check)")
	req.Header.Set("Accept", "text/html,text/plain,application/xhtml+xml;q=0.9,*/*;q=0.5")
	res, err := sourceClient.Do(req)
	if err != nil {
		if errors.Is(err, errLocal) {
			return "", errLocal
		}
		return "", errors.New("could not connect")
	}
	defer res.Body.Close()
	if res.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP %d", res.StatusCode)
	}
	ct, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if ct != "" && !strings.HasPrefix(ct, "text/") && !strings.Contains(ct, "html") && !strings.Contains(ct, "json") && !strings.Contains(ct, "xml") {
		return "", fmt.Errorf("%s cannot be read", ct)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, sourceMaxBody))
	if err != nil {
		return "", errors.New("could not be read")
	}
	return pageText(string(body)), nil
}

var (
	pageDrop  = regexp.MustCompile(`(?is)<(script|style|noscript|svg|template)\b.*?</(script|style|noscript|svg|template)\s*>|<!--.*?-->`)
	pageTag   = regexp.MustCompile(`(?s)<[^>]*>`)
	quoteFold = strings.NewReplacer("’", "'", "‘", "'", "‛", "'", "“", `"`, "”", `"`, "„", `"`, "«", `"`, "»", `"`, "–", "-", "—", "-", "\u00a0", " ", "\u200b", "", "ı", "i", "İ", "i") // Turkish I: let upper and lower case be the same
)

// pageText is the visible text of the page: scripts / styles go, tags become spaces, entities are decoded.
func pageText(page string) string {
	page = pageDrop.ReplaceAllString(page, " ")
	page = pageTag.ReplaceAllString(page, " ")
	return foldQuote(html.UnescapeString(page))
}

// foldQuote is the form for comparing: lower case, one kind of quotes and dashes, single spaces.
func foldQuote(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(quoteFold.Replace(s))), " ")
}

// quoteIn: is the quote on the page; of a quote shortened with "…" every piece is looked for in order.
func quoteIn(text, quote string) bool {
	q := strings.ReplaceAll(quote, "...", "…")
	at := 0
	found := false
	for _, part := range strings.Split(q, "…") {
		p := strings.Trim(foldQuote(part), ` "'.,;:`)
		if len([]rune(p)) < 4 {
			continue
		}
		i := strings.Index(text[at:], p)
		if i < 0 {
			return false
		}
		at += i + len(p)
		found = true
	}
	return found
}

// sourceNotes is the line about sources in the tool result.
func sourceNotes(notes []string) string {
	if len(notes) == 0 {
		return ""
	}
	return "\nsources: " + strings.Join(notes, " · ")
}
