// Command native is Sketchback in a window of its own, without a browser (native-ui board). It shows and edits the boards
// of the running Sketchback with Gio: drawing, Claude (chat, permissions, approvals, Map, suggestions), the project
// area, the brain and its cards, walkthroughs, export and talking while drawing.
package main

import (
	"flag"
	"fmt"
	"image"
	"image/png"
	"log"
	"maps"
	"math"
	"os"
	"runtime/debug"
	"runtime/pprof"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/widget"
)

type view struct{ x, y, z float64 }

type ui struct {
	c      *client
	p      *painter
	window *app.Window
	hwnd   uintptr
	title  string // of the window
	id     string // names this window to the server
	wake   chan struct{}
	quiet  bool // nothing is sent to Claude (trials)

	leaving, asksLeave bool // the window closes, or asks whether it may

	// mu guards everything below: held during a frame, and for moments by the background work.
	mu       sync.Mutex
	doc      *doc
	projects []projectInfo
	want     string // the board that should be open
	trouble  string // what keeps the board from being saved
	sentSel  []string
	images   map[string]image.Image
	models   map[string]*mesh
	broken   map[string]bool // files that could not be loaded

	scene   *scene
	stale   bool // the scene is older than the board
	again   bool // draw another frame at once
	tiles   *tiles
	labels  *text.Shaper
	icons   map[string]paint.ImageOp
	view    view
	size    image.Point
	scale   float64 // pixels per dp
	fitNext bool
	now     time.Time

	tool      string
	style     map[string]any // of the next drawing
	sel       map[string]bool
	act       *action
	draft     *element
	typing    *typing
	turning   *turning
	clip      []*element
	space     bool
	mouse     f32.Point
	over      bool // the mouse is on the board
	lastPress time.Duration
	lastAt    f32.Point

	list, panelList widget.List
	clicks          map[string]*widget.Clickable
	tags            [32]bool // where islands lie: they keep clicks from the board
	headerTag       bool
	canvasOnly      bool            // hide developer panels without losing their open tabs
	toolsAt         image.Rectangle // the toolbar at the bottom; empty while it is not shown
	rise            int             // how much higher the bars at the bottom reach when the toolbar has to lie above the zoom bar
	startAt         image.Rectangle // the card of the first start
	pencilAt        image.Rectangle // the bar of the suggestions
	cardsLeft       int             // left end of the cards at the right: suggestions, map
	topEnd          int             // lower end of the buttons at the top right
	bars            int             // where the cards at the top begin
	hint            string
	mouseAt         image.Point
	toast           string
	toastEnd        time.Time
	bench           *bench

	// Claude
	live        bool   // on the event stream
	leave       func() // the stream of the board that is open
	layer       *pencilLayer
	listClosed  bool // the list of suggestions
	lit         map[string]bool
	litNext     map[string]bool
	chat        chat
	chatOpen    bool
	focusChat   bool
	chatList    layout.List
	settings    *settings
	work        []*task
	strip       image.Rectangle // what Claude does, under the tools (chat.go); empty when nothing
	stripTop    int             // where it begins
	gate        *gate
	gateDone    string // answered
	gateError   string
	gateFit     bool
	overGate    bool
	brain       map[string]*boardBrain
	drawn       int    // counts changes of the drawing
	sending     string // the board that waits to be read
	mapOpen     bool
	mapBoard    string
	mapWanted   string // the board whose map card opens when it arrives
	mapSeen     string // the map the user has seen
	mapKnown    bool   // the brain has told about this board
	mapError    string
	update      *updateInfo
	updateOpen  bool // the card of the new version (update.go)
	startClosed bool // the card of the example board (start.go)
	picks       map[string]string
	editors     map[string]*widget.Editor
	scrolls     map[string]*widget.List
	keysTaken   bool       // a text field has the keys
	dev         *developer // the page of settings and measurements, when it is open

	// the project area
	area       *workspace // of the open board
	areas      map[string]*workspace
	look       look
	cellSizes  map[int]cellSize
	focusSheet *sheet // gets the keys
	gripAt     time.Duration
	gripX      float64

	// the brain and the cards about it
	know             knowledge
	brainOn          bool // the board of the brain is shown instead of the open one
	brainFit         bool
	brainScene       *scene
	brainEls         []*element
	brainDetails     string // board whose decisions are displayed in the brain inspector
	brainPanelClosed bool
	brainOver        string    // board whose card the mouse is on, until its details show
	brainOverAt      time.Time // since then
	boardView        view
	marks            []string // elements that were asked for, on the board marksOn
	marksOn          string
	marksNew         bool
	card             string // the card that is open: ask | code | recall | review | rules
	cardError        string
	cardBusy         bool
	row              approvalRow
	sure             string // the line that asks before it goes
	editing          string
	quiz             *quiz
	inviteOn         string
	ask              *asking
	linkOpen         *linkedCode
	reviewed         string
	markRule         bool
	markColor        string
	focusField       string // the text field that gets the keys next

	// the list of boards
	renaming  string
	renameHad bool
	rowsAt    []rowPlace
	carried   *grab
	archives  map[string]bool

	play      *playing
	tourNew   bool
	voice     voice
	exporting bool
	out       outlets
	talk      *talk
	flow      bool // what comes next was drawn by Claude
	arriving  map[string]int
	arriveGap time.Duration
	arriveAt  time.Time
	ghosts    []ghost
}

func newUI(base string) (*ui, error) {
	t, err := newTypesetter()
	if err != nil {
		return nil, err
	}
	u := &ui{c: newClient(base), id: "native-" + newID(), wake: make(chan struct{}, 1), images: map[string]image.Image{}, models: map[string]*mesh{}, broken: map[string]bool{},
		clicks: map[string]*widget.Clickable{}, icons: map[string]paint.ImageOp{}, view: view{z: 1}, scale: 1, tool: "select", style: newStyle(), sel: map[string]bool{}, lastPress: -time.Hour,
		lit: map[string]bool{}, litNext: map[string]bool{}, picks: map[string]string{}, editors: map[string]*widget.Editor{}, scrolls: map[string]*widget.List{}, areas: map[string]*workspace{}, look: newLook(),
		out: outlets{file: saveDialog, open: openOne, picture: writePicture, text: writeClipboard, close: closeWindow, sure: askYes}}
	u.list.Axis, u.panelList.Axis = layout.Vertical, layout.Vertical
	u.chatList.Axis, u.chatList.ScrollToEnd = layout.Vertical, true
	u.p = &painter{text: t, images: func(src string) image.Image { return u.images[src] }, models: func(src string) *mesh { return u.models[src] }}
	u.labels = text.NewShaper(text.NoSystemFonts(), text.WithCollection(t.ui))
	return u, nil
}

// refresh asks for a new frame, from any goroutine.
func (u *ui) refresh() {
	if u.window != nil {
		u.window.Invalidate()
	}
}

// open shows another board.
func (u *ui) open(d *doc) {
	u.doc, u.act, u.draft, u.typing, u.turning = d, nil, nil, nil, nil
	u.sel, u.sentSel, u.fitNext, u.stale = map[string]bool{}, []string{}, true, true
	u.gate, u.chat, u.listClosed = nil, chat{gear: u.chat.gear}, d.id == exampleBoard // there it would lie on the drawing
	u.newMap()
	u.p.states, u.ghosts, u.arriving, u.flow, u.tourNew, u.exporting, u.inviteOn = nil, nil, nil, false, false, false, d.id
	if u.card == "ask" || u.card == "code" {
		u.closeCard()
	}
	u.loadStates()
	if u.leave != nil {
		u.leave() // listen joins the stream of this board
	}
}

// rescene lists what the tiles have to draw. Elements that did not change keep their finished drawing.
func (u *ui) rescene() {
	u.stale = false
	u.p.clean, u.p.missing = u.doc.root != "", map[string]int{}
	s := &scene{board: u.doc.id, clean: u.p.clean}
	hidden := folded(u.doc.els, u.measure)
	s.items = u.leaders(u.doc.els, hidden)
	add := func(e *element) { s.items = append(s.items, u.finished(e)) }
	pencil := u.pencil()
	for _, e := range u.doc.els {
		if hidden[e.ID] || u.coming(e.ID) {
			continue
		}
		if t := u.typing; t != nil && t.el != nil && t.el.ID == e.ID {
			if w := u.typed(t); w != nil {
				u.p.mute = true
				s.items = append(s.items, itemOf(w, u.p.record(w)))
				u.p.mute = false
			}
			continue
		}
		if pencil != nil && pencil.faint[e.ID] {
			e = pencil.fade(e)
		}
		add(u.spot(e))
	}
	if pencil != nil {
		for _, e := range pencil.drawn {
			it := u.finished(e)
			it.id = "~" + it.id
			s.items = append(s.items, it)
		}
	}
	if t := u.typing; t != nil && t.el == nil && t.mode == "comment" {
		w := u.typed(t)
		u.p.mute = true
		s.items = append(s.items, itemOf(w, u.p.record(w)))
		u.p.mute = false
	}
	for _, g := range u.ghosts {
		for _, e := range g.drawn {
			it := u.finished(e)
			it.id = "?" + it.id
			s.items = append(s.items, it)
		}
	}
	if u.draft != nil {
		add(u.draft)
	}
	u.scene = s
}

// finished is the element with its drawing, made once.
func (u *ui) finished(e *element) item {
	if e.prims == nil || e.waits && (u.images[e.Src] != nil || u.models[e.Src] != nil) {
		e.prims = append([]prim{}, u.p.record(e)...)
	}
	return itemOf(e, e.prims)
}

// leaders are the lines from notes to what they are about.
func (u *ui) leaders(els []*element, hidden map[string]bool) (out []item) {
	byID := map[string]*element{}
	for _, e := range els {
		byID[e.ID] = e
	}
	for _, e := range els {
		if t := byID[e.Target]; e.Type == "comment" && t != nil && !hidden[t.ID] && !hidden[e.ID] && !u.coming(e.ID) {
			out = append(out, u.leader(e, t))
		}
	}
	return
}

func itemOf(e *element, ps []prim) item {
	x0, y0, x1, y1 := e.covers()
	const pad = 24
	return item{e.ID, ps, e.X, e.Y, x0 - pad, y0 - pad, x1 + pad, y1 + pad}
}

// leader is the thin dashed line from a note to what it is about.
func (u *ui) leader(note, about *element) item {
	a, b := note.bounds(u.measure), about.bounds(u.measure)
	toward := func(r rect4, x, y float64) pt {
		c := pt{(r[0] + r[2]) / 2, (r[1] + r[3]) / 2}
		dx, dy := x-c[0], y-c[1]
		t := math.Min(1, math.Min(math.Abs((r[2]-r[0])/2/or(dx, 1e-9)), math.Abs((r[3]-r[1])/2/or(dy, 1e-9))))
		return pt{c[0] + dx*t, c[1] + dy*t}
	}
	p, q := toward(a, (b[0]+b[2])/2, (b[1]+b[3])/2), toward(b, (a[0]+a[2])/2, (a[1]+a[3])/2)
	c := hex("#f2b366")
	if note.Author == "claude" {
		c = hex("#c08bd1")
	}
	return item{"leader:" + note.ID, []prim{{kind: 'S', ops: dashed([]rop{move(p[0], p[1]), line(q[0], q[1])}, []float64{6, 5}), width: 1.5, c: c}, {kind: 'F', ops: oval(q[0], q[1], 3, 3), c: c}},
		0, 0, math.Min(p[0], q[0]) - 5, math.Min(p[1], q[1]) - 5, math.Max(p[0], q[0]) + 5, math.Max(p[1], q[1]) + 5}
}

// extent is the area of the whole board.
func (s *scene) extent() (x0, y0, x1, y1 float64) {
	x0, y0, x1, y1 = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, i := range s.items {
		x0, y0, x1, y1 = math.Min(x0, i.x0), math.Min(y0, i.y0), math.Max(x1, i.x1), math.Max(y1, i.y1)
	}
	return
}

// shown is what lies on the board: the open one, or the brain.
func (u *ui) shown() *scene {
	if u.brainOn {
		return u.brainScene
	}
	return u.scene
}

func (u *ui) fit() {
	s := u.shown()
	if s == nil || len(s.items) == 0 {
		u.view = view{u.side(), float64(u.ceiling()), u.scale}
		return
	}
	x0, y0, x1, y1 := s.extent()
	if u.brainOn { // its cards are buttons: none may lie below the bars
		u.fitArea(x0, y0, x1, y1, 60*u.scale, 60*u.scale)
		return
	}
	left := u.side() + u.startWidth()
	w, h := float64(u.size.X)-left-u.right(), float64(u.size.Y-u.ceiling())
	z := math.Min(u.scale, math.Min(w/(x1-x0), h/(y1-y0)))
	u.view = view{left + (w-(x1-x0)*z)/2 - x0*z, float64(u.ceiling()) + (h-(y1-y0)*z)/2 - y0*z, z}
}

func (u *ui) zoomAt(x, y, k float64) {
	z := math.Max(0.05, math.Min(8*u.scale, u.view.z*k))
	k = z / u.view.z
	u.view = view{x - (x-u.view.x)*k, y - (y-u.view.y)*k, z}
}

func (u *ui) frame(gtx layout.Context) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.size, u.scale, u.again = gtx.Constraints.Max, float64(gtx.Metric.PxPerDp), false
	u.tendArea()
	u.keysTaken = u.writing(gtx)
	u.litNext = map[string]bool{}
	u.cardsLeft = u.size.X - int(u.right())
	u.tendTour(gtx)
	u.tendArrivals(gtx)
	if u.stale && u.doc != nil {
		u.rescene()
	}
	if u.fitNext && u.doc != nil && !u.brainOn {
		u.fit()
		u.fitNext = false
	}
	if u.brainFit && u.brainOn && u.brainScene != nil {
		u.fit()
		if u.view.z < 0.25*u.scale { // a long brain begins at its top, as wide as it fits: the button shows all of it
			x0, y0, x1, _ := u.brainScene.extent()
			u.fitArea(x0, y0, x1, y0+1, 60*u.scale, 60*u.scale)
			u.view.y = float64(u.ceiling()) + 60*u.scale - y0*u.view.z
		}
		u.brainFit = false
	}
	u.tendMarks()
	if u.inviteOn != "" && u.doc != nil && !u.brainOn && len(u.know.Projects) > 0 {
		u.invite()
	}
	u.input(gtx)
	if u.bench != nil {
		u.bench.step(u, gtx)
	}
	if u.stale && u.doc != nil {
		u.rescene()
	}
	hidden := u.boardHidden()
	switch {
	case u.brainOn:
		if u.brainScene != nil {
			u.tiles.layout(gtx, u.brainScene, u.view, u.scale)
		}
	case u.scene == nil || u.mapOn():
	case hidden:
		u.tiles.layout(gtx, u.area.past, u.view, u.scale)
		u.pastMarks(gtx)
	default:
		u.tiles.layout(gtx, u.scene, u.view, u.scale)
		u.overlay(gtx)
	}
	u.layoutTyping(gtx)
	if u.doc != nil && !hidden {
		u.gateBadges(gtx)
	}
	u.sidebar(gtx)
	u.bars, u.toolsAt, u.rise = u.ceiling()+gtx.Dp(12), image.Rectangle{}, 0
	if u.mapOn() {
		u.codePane(gtx)
	}
	if u.quizzing() && !hidden {
		u.veil(gtx)
	}
	switch {
	case u.doc == nil:
	case u.brainOn:
		u.zoombar(gtx)
		u.brainBar(gtx)
		u.brainInspector(gtx)
		u.updateCard(gtx)
	case hidden:
	case u.play != nil:
		u.zoombar(gtx)
		u.tourCard(gtx)
	default:
		u.toolbar(gtx)
		u.zoombar(gtx)
		u.panel(gtx)
		u.startCard(gtx)
		u.emptyBoard(gtx)
		u.topButtons(gtx)
		u.pencilBar(gtx)
		u.suggestions(gtx)
		if u.talk == nil && !u.quizzing() {
			u.mapCard(gtx)
		}
		u.talkCard(gtx)
		u.updateCard(gtx) // the user opened it: over the others
		u.exportMenu(gtx)
	}
	if u.doc != nil && !u.brainOn {
		u.workStrip(gtx)
		u.gateCard(gtx)
		u.chatPanel(gtx)
	}
	if u.area != nil {
		u.editorPane(gtx)
		u.grip(gtx)
		u.timeline(gtx)
		u.topBar(gtx)
		u.banner(gtx)
	}
	u.developerPage(gtx)
	u.sideCard(gtx)
	u.workspaceHeader(gtx)
	if !maps.Equal(u.lit, u.litNext) {
		u.lit, u.again = u.litNext, true
	}
	u.layoutModel(gtx)
	u.messages(gtx)
	if u.doc != nil && u.hwnd != 0 {
		if t := u.doc.title + tr(" — Sketchback"); t != u.title {
			u.title = t
			go setTitle(u.hwnd, t)
		}
	}
	if u.again {
		gtx.Execute(op.InvalidateCmd{})
	}
}

func (u *ui) run() error {
	go u.link()
	go u.listen()
	var ops op.Ops
	idle, focused := rest(), false
	for {
		switch e := u.window.Event().(type) {
		case app.DestroyEvent:
			u.flush()
			return e.Err
		case app.ConfigEvent:
			if e.Config.Focused != focused {
				if focused = e.Config.Focused; focused { // files may have changed in another program
					u.mu.Lock()
					u.soon(false)
					u.loadStates()
					u.mu.Unlock()
				}
			}
		case app.Win32ViewEvent:
			if u.hwnd = e.HWND; e.HWND != 0 {
				go func(hwnd uintptr) { // these wait for the thread of the window, which waits for this event
					markWindow(hwnd, u.c.base)
					dressWindow(hwnd)
					acceptDrops(hwnd, u.dropped, u.mayClose)
				}(e.HWND)
			}
		case app.FrameEvent:
			start := time.Now()
			gtx := app.NewContext(&ops, e)
			u.frame(gtx)
			built := time.Since(start)
			e.Frame(gtx.Ops)
			idle.Reset(restAfter)
			if u.bench != nil && u.bench.add(built, time.Since(start)) {
				return nil
			}
		}
	}
}

// shot draws the board into a PNG, without a window.
func (u *ui) shot(id, file string, long int, region string) error {
	if id == "" {
		ps, err := u.c.projects()
		if err != nil {
			return err
		}
		for _, p := range ps {
			if id == "" && len(p.Boards) > 0 {
				id = p.Boards[0].ID // the one worked on last
			}
		}
	}
	b, err := u.c.board(id)
	if err != nil {
		return err
	}
	u.keep(u.missingFiles(b))
	u.open(newDoc(b, u.measure))
	u.rescene()
	x0, y0, x1, y1 := u.scene.extent()
	if region != "" { // framed in whole hundreds
		if _, err := fmt.Sscanf(region, "%f,%f,%f,%f", &x0, &y0, &x1, &y1); err != nil {
			return fmt.Errorf("-region x0,y0,x1,y1: %w", err)
		}
		x0, y0, x1, y1 = math.Floor(x0/100)*100, math.Floor(y0/100)*100, math.Ceil(x1/100)*100, math.Ceil(y1/100)*100
	}
	z := math.Min(3, float64(long)/math.Max(x1-x0, y1-y0))
	img := image.NewRGBA(image.Rect(0, 0, int(math.Ceil((x1-x0)*z)), int(math.Ceil((y1-y0)*z))))
	start := time.Now()
	u.scene.background(img, 1, -x0*z, -y0*z)
	u.scene.draw(img, z, -x0*z, -y0*z)
	took := time.Since(start)
	f, err := os.Create(file)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		return err
	}
	fmt.Printf("%s: %d elements, %d×%d, %d ms, could not be drawn: %v\n", id, len(b.Elements), img.Rect.Dx(), img.Rect.Dy(), took.Milliseconds(), u.p.missing)
	return f.Close()
}

func main() {
	addr := flag.String("addr", "http://localhost:4321", "address of the open Sketchback")
	id := flag.String("board", "", "board to open (default: the one worked on last)")
	file := flag.String("png", "", "draw the board into this file without opening a window")
	region := flag.String("region", "", "-png: only this region (x0,y0,x1,y1)")
	long := flag.Int("size", 1600, "-png: long side of the picture")
	frames := flag.Int("bench", 0, "pan and zoom for this many frames, print the times and close")
	mode := flag.String("move", "both", "-bench: pan, zoom, both or drag")
	quiet := flag.Bool("quiet", false, "do not send notes to Claude (trial)")
	prof := flag.String("cpuprofile", "", "-bench: write the processor profile to this file")
	lang := flag.String("lang", "", "language of the window: en or tr (default: the one of the open Sketchback)")
	flag.Parse()
	log.SetFlags(0)
	debug.SetGCPercent(50) // little memory matters more than a little time

	u, err := newUI(*addr)
	if err != nil {
		log.Fatal(err)
	}
	if *lang == "" {
		var s settings
		if u.c.get("/api/settings", &s) == nil {
			*lang = s.Language
		}
	}
	setLanguage(*lang)
	if *file != "" {
		if err := u.shot(*id, *file, *long, *region); err != nil {
			log.Fatal(err)
		}
		return
	}
	u.want, u.quiet = *id, *quiet
	if !u.quiet {
		u.loadLook()
		if *frames == 0 {
			keepLog()
			log.SetFlags(log.LstdFlags)
		}
	}
	if *frames > 0 {
		u.bench = &bench{left: *frames, mode: *mode}
		if *prof != "" {
			f, err := os.Create(*prof)
			if err != nil {
				log.Fatal(err)
			}
			pprof.StartCPUProfile(f)
			defer f.Close()
		}
	}
	if *frames == 0 && !lonely(*addr) && bringForward(*addr) {
		return
	}
	u.window = new(app.Window)
	u.tiles = newTiles(u.window.Invalidate)
	u.window.Option(app.Title(tr("Sketchback")), app.Size(1280, 800))
	go func() {
		if err := u.run(); err != nil {
			fail(err)
		}
		pprof.StopCPUProfile()
		os.Exit(0)
	}()
	app.Main()
}
