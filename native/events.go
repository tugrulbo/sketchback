package main

// events.go: the event stream of the server (GET /api/events). While it is open this window counts as an open Sketchback:
// Claude's changes appear at once, and Claude may ask it for approvals and for a picture of the board.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const (
	rejoin  = 1500 * time.Millisecond
	silence = 70 * time.Second // the server says something every 25 s
)

type serverEvent struct {
	Type, Board, Origin string
	Language            string // of type language: the one chosen in the settings
	Ops                 []struct{}
	Pencil              *json.RawMessage
	Gate                *gate

	// chat
	Kind, Text, ID, Tool string
	Files                bool
	Diff                 []string
	Who                  string // the helper that asks for permission
	Helper               *helper
	Update               *updateInfo

	Tour *tour

	// speech
	Speech       *spoken
	Reply, Where string
	Listening    bool

	// snapshot
	Req           string
	Region        []float64
	Size          float64
	SourceVersion string `json:"source_version"`
}

// listen stays on the event stream of the open board until the window closes.
func (u *ui) listen() {
	for {
		u.mu.Lock()
		id := ""
		if u.doc != nil {
			id = u.doc.id
		}
		ctx, cancel := context.WithCancel(context.Background())
		u.leave = cancel
		u.mu.Unlock()
		if id != "" {
			u.join(ctx, cancel, id)
		}
		moved := ctx.Err() != nil && u.boardIsNot(id)
		cancel()
		if !moved {
			time.Sleep(rejoin)
		}
	}
}

func (u *ui) boardIsNot(id string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.doc != nil && u.doc.id != id
}

func (u *ui) join(ctx context.Context, cancel func(), board string) {
	r, err := http.NewRequestWithContext(ctx, "GET", u.c.base+"/api/events?client="+url.QueryEscape(u.id)+"&board="+url.QueryEscape(board), nil)
	if err != nil {
		return
	}
	a, err := http.DefaultClient.Do(r)
	if err != nil {
		return
	}
	defer a.Body.Close()
	if a.StatusCode != http.StatusOK {
		return
	}
	dead := time.AfterFunc(silence, cancel)
	defer dead.Stop()
	u.mu.Lock()
	u.live = true
	if u.doc != nil && u.doc.id == board {
		u.doc.rev = -1 // something may have happened just before: load the board once more
	}
	u.mu.Unlock()
	u.poke()
	u.loadClaude(board)
	defer func() {
		u.mu.Lock()
		u.live = false
		u.mu.Unlock()
		u.poke()
	}()
	in := bufio.NewReader(a.Body)
	for {
		l, err := in.ReadBytes('\n')
		if err != nil {
			return
		}
		dead.Reset(silence)
		if data, ok := bytes.CutPrefix(l, []byte("data: ")); ok {
			var ev serverEvent
			if json.Unmarshal(data, &ev) == nil {
				u.happened(ev)
			}
		}
	}
}

func (u *ui) happened(ev serverEvent) {
	if ev.Type == "snapshot" {
		go u.answerSnapshot(ev)
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if ev.Type == "quit" {
		u.serverLeaves()
		u.refresh()
		return
	}
	here := u.doc != nil && u.doc.id == ev.Board
	u.areaHeard(ev)
	switch ev.Type {
	case "ops":
		if !here || ev.Origin == u.id && ev.Pencil == nil {
			return
		}
		if ev.Pencil != nil {
			u.doc.rev = -1 // a suggestion went away with its shape, or others came
		}
		if ev.Origin == "claude" {
			var list []any
			if ev.Pencil != nil {
				_ = json.Unmarshal(*ev.Pencil, &list)
			}
			if len(list) > 0 {
				u.listClosed = false
				u.say(tr("Claude suggested in pencil: Enter accepts, click to pick"))
			} else {
				u.flow = true
				u.say(tr("Claude drew ✎ — Ctrl+Z takes it back"))
			}
		}
		if len(ev.Ops) > 0 {
			u.drew()
		}
		u.poke()
	case "boards", "brain":
		u.poke()
		go u.loadBrain()
	case "gate":
		if here {
			u.setGate(ev.Gate)
		}
	case "focus":
		if !here {
			u.goTo(ev.Board)
			u.say(tr("Claude opened this board"))
		}
	case "update":
		u.update = ev.Update
	case "language":
		u.changeLanguage(ev.Language)
	case "chat":
		u.heard(ev)
	case "speech":
		u.heardSpeech(ev)
	case "tour":
		if here {
			if u.doc.tour = ev.Tour; u.play != nil {
				u.stopTour()
			}
			if u.tourNew = ev.Tour != nil; u.tourNew {
				u.say(tr("Claude prepared a walkthrough: ▶ Walkthrough"))
			}
		}
	}
	u.refresh()
}

// loadClaude fetches what the chat, the cards and the work strip show, when a board opens or the server came back.
func (u *ui) loadClaude(board string) {
	u.loadChat(board)
	u.loadWork(true)
	u.loadSettings()
	u.loadUpdate()
	u.loadBrain()
}

// ---------- a picture of the board for Claude ----------

func (u *ui) answerSnapshot(ev serverEvent) {
	var body bytes.Buffer
	if b, err := u.c.board(ev.Board); err == nil && (ev.SourceVersion == "" || b.Version == ev.SourceVersion) {
		if img, err := u.snapshot(b, ev.Region, or(ev.Size, 1600)); err == nil {
			_ = (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&body, img)
		}
	}
	_ = u.c.do("PUT", boardPath(ev.Board, "/snapshot?req="+url.QueryEscape(ev.Req)), &body, "image/png")
}

// boardScene is a board that is not the open one, with its suggestions, ready to be drawn.
func (u *ui) boardScene(b *board) *scene {
	files := u.missingFiles(b)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.keep(files)
	d := newDoc(b, u.measure)
	if o := u.doc; o != nil && o.id == b.ID && o.rev == b.Rev && o.unsent().empty() {
		d = o // its drawings are finished
	}
	defer func(clean bool, states map[string]codeState) { u.p.clean, u.p.states = clean, states }(u.p.clean, u.p.states)
	if u.p.clean = d.root != ""; u.doc != d {
		u.p.states = nil // of the open board
	}
	pale, faint := sketched(d.els, d.pencil, u.measure)
	s := &scene{board: b.ID, clean: u.p.clean}
	hidden := folded(d.els, u.measure)
	s.items = u.leaders(d.els, hidden)
	for _, e := range d.els {
		if faint[e.ID] {
			e = e.faded(0.15)
		}
		if !hidden[e.ID] {
			s.items = append(s.items, u.finished(e))
		}
	}
	for _, e := range pale {
		s.items = append(s.items, u.finished(e.faded(val(e.Opacity, 1)*0.5)))
	}
	return s
}

// snapshot draws the board on a grid with coordinates: Claude reads the positions from it.
func (u *ui) snapshot(b *board, region []float64, size float64) (image.Image, error) {
	s := u.boardScene(b)
	x0, y0, x1, y1, pad := 0.0, 0.0, 400.0, 300.0, 60.0
	if len(region) == 4 {
		x0, y0, x1, y1, pad = region[0], region[1], region[2], region[3], 0
	} else if len(s.items) > 0 {
		const slack = 24 // of itemOf
		x0, y0, x1, y1 = s.extent()
		x0, y0, x1, y1 = x0+slack, y0+slack, x1-slack, y1-slack
	}
	x0, y0 = math.Floor((x0-pad)/100)*100, math.Floor((y0-pad)/100)*100
	x1, y1 = math.Ceil((x1+pad)/100)*100, math.Ceil((y1+pad)/100)*100
	most := 1.5
	if len(region) == 4 {
		most = 3
	}
	z := math.Min(most, size/math.Max(x1-x0, y1-y0))
	img := image.NewRGBA(image.Rect(0, 0, int(math.Ceil((x1-x0)*z)), int(math.Ceil((y1-y0)*z))))
	draw.Draw(img, img.Rect, image.White, image.Point{}, draw.Src)
	for x := x0; x <= x1; x += 100 {
		at := int((x - x0) * z)
		draw.Draw(img, image.Rect(at, 0, at+1, img.Rect.Max.Y), image.NewUniform(gridInk), image.Point{}, draw.Src)
	}
	for y := y0; y <= y1; y += 100 {
		at := int((y - y0) * z)
		draw.Draw(img, image.Rect(0, at, img.Rect.Max.X, at+1), image.NewUniform(gridInk), image.Point{}, draw.Src)
	}
	numbers := &list{alpha: 1}
	u.mu.Lock()
	for x := x0; x <= x1; x += 100 {
		u.p.lines(numbers, strconv.Itoa(int(x)), (x-x0)*z+2, 2, 11, "#a0a4ad", "left")
	}
	for y := y0 + 100; y <= y1; y += 100 {
		u.p.lines(numbers, strconv.Itoa(int(y)), 2, (y-y0)*z+2, 11, "#a0a4ad", "left")
	}
	u.mu.Unlock()
	grid := scene{items: []item{{prims: numbers.prims, x1: 1e9, y1: 1e9}}}
	grid.draw(img, 1, 0, 0)
	s.draw(img, z, -x0*z, -y0*z)
	return img, nil
}

var gridInk = color.NRGBA{0xee, 0xf0, 0xf4, 255}
