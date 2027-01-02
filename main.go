// Sketchback: one process with the board API the window (native/) talks to, live sync (SSE) and MCP (/mcp).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	ossignal "os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "version" {
		fmt.Println(releaseTag)
		return
	}
	if len(os.Args) > 1 && slices.Contains([]string{"install", "uninstall", "quit"}, os.Args[1]) {
		setLanguage(storedLanguage(dataHome(appDir(), "data")))
		if err := command(os.Args[1], os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		return
	}
	addr := flag.String("addr", defaultAddr, "address to listen on (this computer only)")
	dataFlag := flag.String("data", "data", "data folder (projects, boards, brain); a relative path is taken from the program's folder")
	appMode := flag.Bool("app", false, "run as a program: own window (sketchback-window.exe), tray icon, log in data/server.log")
	background := flag.Bool("background", false, "with -app: start without opening the window (Windows start-up)")
	flag.Parse()
	dataDir := dataHome(appDir(), *dataFlag)
	page := pageURL(*addr)
	setLanguage(storedLanguage(dataDir))

	// One instance: if the address is taken by a Sketchback only bring its window up.
	listener, err := net.Listen("tcp", *addr)
	if *appMode && (err == nil || !running(*addr)) {
		logToFile(dataDir)
	}
	if err != nil {
		if *appMode && running(*addr) {
			if !*background {
				openWindow(page)
			}
			return
		}
		log.Fatalf("%s is in use: Sketchback may already be open (to close it: sketchback.exe quit): %v", *addr, err)
	}

	// Do not trust wrong MIME mappings in the Windows registry.
	for ext, typ := range map[string]string{
		".png": "image/png", ".webp": "image/webp", ".jpg": "image/jpeg", ".svg": "image/svg+xml",
	} {
		_ = mime.AddExtensionType(ext, typ)
	}

	// Soft memory limit: near it the garbage collector runs more often (budget: ≤ 20 MB when idle).
	debug.SetMemoryLimit(24 << 20)

	// A restore asked for before the restart: the parts change places now, while nothing has been read yet (backup.go).
	if restored, err := applyRestore(dataDir); err != nil {
		if *appMode {
			tellError(err.Error())
		}
		log.Fatal(err)
	} else if restored != nil {
		setLanguage(storedLanguage(dataDir))
		log.Printf("restored from %s: %v %s", restored.File, restored.OK, restored.Error)
		if !restored.OK && *appMode {
			showError(tr("The backup could not be restored; your data is as it was:\n") + restored.Error)
		}
	}

	hub := NewHub()
	modelDir = filepath.Join(dataDir, "models")
	store, err := NewStore(dataDir, hub)
	if err != nil {
		log.Fatal(err)
	}
	startExample(store)
	brain, err := NewBrain(dataDir, store, hub)
	if err != nil {
		log.Fatal(err)
	}
	go func() {
		for range time.Tick(time.Second) {
			store.poll()
		}
	}()

	go keepLean()
	go keepBackups(dataDir)

	tools := boardTools(store, hub, brain)
	agent := NewAgent(dataDir, store, hub, brain, tools)
	agent.addr = listener.Addr().String()
	mcpHandler, sessions := newMCPHandler(store, hub, brain, tools)
	api := &API{store: store, hub: hub, brain: brain, agent: agent, sessions: sessions, update: newUpdater(appDir(), hub)}
	go api.update.watch(context.Background())
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/projects", api.projects)
	mux.HandleFunc("POST /api/projects", api.createProject)
	mux.HandleFunc("PATCH /api/projects/{id}", api.updateProject)
	mux.HandleFunc("GET /api/brain", api.getBrain)
	mux.HandleFunc("GET /api/brain/scene", api.getBrainScene)
	mux.HandleFunc("GET /api/boards", api.list)
	mux.HandleFunc("POST /api/boards", api.create)
	mux.HandleFunc("GET /api/boards/{id}", api.get)
	mux.HandleFunc("PATCH /api/boards/{id}", api.updateBoard)
	mux.HandleFunc("POST /api/boards/{id}/ops", api.ops)
	mux.HandleFunc("POST /api/boards/{id}/selection", api.selection)
	mux.HandleFunc("PUT /api/boards/{id}/snapshot", api.snapshot)
	mux.HandleFunc("GET /api/boards/{id}/suggest", api.suggest)
	mux.HandleFunc("GET /api/boards/{id}/speech", api.speeches)
	mux.HandleFunc("POST /api/boards/{id}/speech", api.speak)
	mux.HandleFunc("POST /api/boards/{id}/gate", api.answerGate)
	mux.HandleFunc("GET /api/boards/{id}/code", api.code)
	mux.HandleFunc("GET /api/boards/{id}/code/{el}", api.codeView)
	mux.HandleFunc("GET /api/boards/{id}/files", api.projectFiles) // project area (project.go)
	mux.HandleFunc("GET /api/boards/{id}/file", api.projectFile)
	mux.HandleFunc("PUT /api/boards/{id}/file", api.saveFile)
	mux.HandleFunc("GET /api/boards/{id}/timeline", api.timeline)
	mux.HandleFunc("GET /api/boards/{id}/step/{n}", api.step)
	mux.HandleFunc("GET /api/boards/{id}/codemap", api.codeMapHandler) // code map (codemap.go)
	mux.HandleFunc("GET /api/boards/{id}/trace", api.traceHandler)     // call path between two points (trace.go)
	mux.HandleFunc("GET /api/boards/{id}/why", api.whyHandler)         // Select and ask: the evidence for the selection (why.go)
	mux.HandleFunc("GET /api/boards/{id}/at", api.boardAt)             // an earlier state of the board (project.go)
	mux.HandleFunc("GET /api/boards/{id}/diff", api.projectDiff)
	mux.HandleFunc("GET /api/activity", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, api.agent.Activity()) })
	mux.HandleFunc("GET /api/boards/{id}/chat", api.getChat)
	mux.HandleFunc("POST /api/boards/{id}/chat", api.sendChat)
	mux.HandleFunc("POST /api/boards/{id}/chat/stop", api.stopChat)
	mux.HandleFunc("POST /api/boards/{id}/chat/permission/{perm}", api.answerPermission)
	mux.HandleFunc("DELETE /api/boards/{id}/chat", api.resetChat)
	mux.HandleFunc("POST /api/boards/{id}/map", api.mapBoard)
	mux.HandleFunc("POST /api/boards/{id}/map/confirm", api.confirmMap)
	mux.HandleFunc("POST /api/boards/{id}/map/unconfirm", api.unconfirmMap)
	mux.HandleFunc("POST /api/boards/{id}/recall/{question}", api.answerRecall)
	mux.HandleFunc("POST /api/boards/{id}/archive", api.archive)
	mux.HandleFunc("POST /api/projects/{id}/review", api.review)
	mux.HandleFunc("POST /api/projects/{id}/facts/{fact}", api.answerFact)
	mux.HandleFunc("POST /api/rules", api.addRule)
	mux.HandleFunc("POST /api/rules/{id}", api.answerRule)
	mux.HandleFunc("POST /api/glossary", api.addTerm)
	mux.HandleFunc("POST /api/glossary/{id}", api.answerTerm)
	mux.HandleFunc("POST /api/images", api.addImage)
	mux.HandleFunc("POST /api/mermaid", api.mermaidOut)
	mux.HandleFunc("POST /api/mermaid/import", api.mermaidIn)
	mux.HandleFunc("GET /api/images/{name}", api.getImage)
	mux.HandleFunc("POST /api/models", api.addModel)
	mux.HandleFunc("GET /api/models/{name}", api.getModel)
	mux.HandleFunc("GET /api/settings", api.getSettings)
	mux.HandleFunc("GET /api/update", api.getUpdate)
	mux.HandleFunc("POST /api/update", api.runUpdate)
	mux.HandleFunc("POST /api/routes", api.learnRoute)
	mux.HandleFunc("PUT /api/settings", api.putSettings)
	mux.HandleFunc("GET /api/events", hub.ServeSSE)
	mux.HandleFunc("GET /api/dev", api.devStatus)
	mux.HandleFunc("GET /api/dev/context", api.devContext)
	mux.HandleFunc("GET /api/dev/prompt", api.devPrompt)
	mux.HandleFunc("GET /api/dev/signals", api.devSignals)
	mux.HandleFunc("GET /api/dev/harness", api.devHarness)
	mux.HandleFunc("DELETE /api/dev/signals/{id}", api.devForget)
	mux.HandleFunc("DELETE /api/dev/pending/{kind}/{id}", api.devCancel)
	mux.Handle("/mcp", mcpHandler)
	mux.Handle("/mcp/app", newAppMCPHandler(agent)) // only the in-app Claude Code: permission card (cli.go)
	mux.HandleFunc("GET /{$}", home)

	srv := &http.Server{Addr: *addr, Handler: localOnly(mux), ReadHeaderTimeout: 10 * time.Second}

	// Shutdown (Quit in the tray, sketchback.exe quit, Ctrl+C): requests finish, pending writes reach the disk.
	stopping := make(chan struct{})
	var stopOnce sync.Once
	stop := func() { stopOnce.Do(func() { close(stopping) }) }
	var again atomic.Bool
	api.restart = func() { again.Store(true); stop() }
	mux.HandleFunc("GET /api/backup", api.getBackup)
	mux.HandleFunc("POST /api/backup", api.makeBackup)
	mux.HandleFunc("POST /api/backup/check", api.checkBackup)
	mux.HandleFunc("POST /api/backup/restore", api.restoreBackup)
	mux.HandleFunc("POST /api/quit", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(quitHeader) != "quit" {
			http.Error(w, "not a quit request", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		stop()
	})
	interrupt := make(chan os.Signal, 1)
	ossignal.Notify(interrupt, os.Interrupt)
	go func() { <-interrupt; stop() }()
	stopped := make(chan struct{})
	go func() {
		<-stopping
		hub.CloseWindows(2 * time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if srv.Shutdown(ctx) != nil {
			_ = srv.Close() // live connections (SSE, listen) are not waited for
		}
		close(stopped)
	}()

	if *appMode {
		go runTray(func() { openWindow(page) }, stop)
		go ensureClaude()
		if !*background {
			openWindow(page)
		}
	}
	log.Printf("Sketchback: %s  ·  MCP: http://%s/mcp  ·  data: %s", page, *addr, dataDir)
	if err := srv.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-stopped
	store.Flush()
	brain.Flush()
	removeTray()
	log.Printf("Sketchback closed")
	if again.Load() { // the very last thing: nothing of this program writes to the data any more
		if err := startAgain(); err != nil {
			log.Printf("Sketchback could not be started again: %v", err)
			if *appMode {
				tellError(tr("Sketchback closed but could not open again; open it from its icon:\n") + err.Error())
			}
		}
	}
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

// releaseMemorySoon gives memory back right after large temporary buffers (screen pictures).
// It runs rarely, because a picture is made only when Claude asks for one.
var releasePending atomic.Bool

func releaseMemorySoon() {
	if releasePending.Swap(true) {
		return
	}
	time.AfterFunc(2*time.Second, func() {
		releasePending.Store(false)
		debug.FreeOSMemory()
	})
}

// home tells whoever comes with a browser where the interface is.
func home(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintln(w, tr("Sketchback is running. Its interface is a window of its own: the Sketchback icon on the desktop or in the tray opens it."))
}

// localOnly keeps other sites out (DNS rebinding, a foreign Origin from a browser).
func localOnly(next http.Handler) http.Handler {
	isLocal := func(host string) bool {
		h, _, err := net.SplitHostPort(host)
		if err != nil {
			h = host
		}
		return h == "localhost" || h == "127.0.0.1" || h == "::1"
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLocal(r.Host) {
			http.Error(w, "local access only", http.StatusForbidden)
			return
		}
		if o := r.Header.Get("Origin"); o != "" {
			u, err := url.Parse(o)
			if err != nil || !isLocal(u.Host) {
				http.Error(w, "local access only", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// ---------- pencerenin API'si ----------

type API struct {
	store *Store
	hub   *Hub
	brain *Brain
	agent *Agent

	update   *updater
	restart  func()     // closes the program and opens it again (backup.go)
	sessions func() int // number of open MCP sessions
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(jsonBytes(v))
}

func writeErr(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	if errors.Is(err, ErrNoBoard) || errors.Is(err, ErrNoProject) {
		status = http.StatusNotFound
	} else if errors.Is(err, ErrBoardSave) {
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func readJSON(r *http.Request, limit int64, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, limit)).Decode(v)
}

func (a *API) list(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, a.store.List())
}

func (a *API) projects(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, a.store.Projects())
}

func (a *API) createProject(w http.ResponseWriter, r *http.Request) {
	var in struct{ ID, Title string }
	if err := readJSON(r, 1<<16, &in); err != nil {
		writeErr(w, err)
		return
	}
	info, err := a.store.CreateProject(in.ID, in.Title)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 201, info)
}

func (a *API) updateProject(w http.ResponseWriter, r *http.Request) {
	var in struct{ Title string }
	if err := readJSON(r, 1<<16, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := a.store.RenameProject(r.PathValue("id"), in.Title); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) updateBoard(w http.ResponseWriter, r *http.Request) {
	var in struct{ Title, Project string }
	if err := readJSON(r, 1<<16, &in); err != nil {
		writeErr(w, err)
		return
	}
	info, err := a.store.UpdateBoard(r.PathValue("id"), in.Title, in.Project)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, info)
}

func (a *API) getBrain(w http.ResponseWriter, r *http.Request) {
	v := a.brain.View()
	cardFacts(v)
	writeJSON(w, 200, struct {
		BrainView
		Badges map[string]cardBadge `json:"badges"` // the buttons of the cards before the cards are loaded (review.go cardBadges)
	}{v, cardBadges(v, time.Now())})
}

func (a *API) getBrainScene(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, a.brain.Scene())
}

func (a *API) create(w http.ResponseWriter, r *http.Request) {
	var in struct{ Project, ID, Title string }
	if err := readJSON(r, 1<<16, &in); err != nil {
		writeErr(w, err)
		return
	}
	info, err := a.store.Create(in.Project, in.ID, in.Title)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 201, info)
}

func (a *API) get(w http.ResponseWriter, r *http.Request) {
	v, err := a.store.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	a.brain.Touch(v)
	root, _, _ := a.store.boardRoot(v.ID)
	writeJSON(w, 200, struct {
		BoardView
		Gate *gate                `json:"gate,omitempty"`
		Code map[string]codeState `json:"code,omitempty"`
		Root string               `json:"root,omitempty"` // code folder: the board opens in the project view
	}{v, pendingGate(v.ID), a.store.CodeStates(v), root})
}

// code is the state of the code links; the window asks when it comes to the front (the user may have edited the code).
func (a *API) code(w http.ResponseWriter, r *http.Request) {
	v, err := a.store.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"code": a.store.CodeStates(v)})
}

// codeView is the code card: the code an element is linked to and the lines that changed in that work.
func (a *API) codeView(w http.ResponseWriter, r *http.Request) {
	defer relax()
	v, err := a.store.CodeView(r.PathValue("id"), r.PathValue("el"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}

// answerGate is the answer at the plan gate: approval or correction.
func (a *API) answerGate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID     string `json:"id"`
		Answer string `json:"answer"`
		Note   string `json:"note"`
	}
	if err := readJSON(r, 64<<10, &in); err != nil {
		writeErr(w, err)
		return
	}
	board := r.PathValue("id")
	g, err := answerGate(board, in.ID, in.Answer, shorten(in.Note, 2000))
	if err != nil {
		writeJSON(w, 409, map[string]string{"error": err.Error()})
		return
	}
	kind, after := map[string]string{"approve": "plan_ok", "revise": "plan_fix"}[in.Answer], g.note
	if pick, ok := strings.CutPrefix(in.Answer, "pick:"); ok {
		kind, after = "plan_pick", strings.TrimSpace(pick+" "+g.note)
	}
	a.store.signals.add(signal{Project: a.store.projectOf(board), Board: board, Kind: kind, Before: g.Question, After: after})
	a.hub.Broadcast(board, Op{"type": "gate", "board": board, "gate": nil})
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (a *API) ops(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Client string `json:"client"`
		Ops    []Op   `json:"ops"`

		Decided  []string `json:"decided"`  // suggestions leaving the layer: accepted (they are in ops) or rejected
		Restored []Op     `json:"restored"` // suggestions brought back with Ctrl+Z
	}
	if err := readJSON(r, 20<<20, &in); err != nil {
		writeErr(w, err)
		return
	}
	rev, err := a.store.Edit(r.PathValue("id"), in.Ops, in.Client, in.Decided, in.Restored)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]int64{"rev": rev})
}

// speeches lists words not in the map yet, so that they show and can be corrected when the card opens again.
func (a *API) speeches(w http.ResponseWriter, r *http.Request) {
	v, err := a.store.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	type line struct {
		Speech
		Where string `json:"where"`
	}
	out := []line{}
	for _, x := range v.Speech {
		if !x.Mapped {
			out = append(out, line{x, x.where(v.Elements)})
		}
	}
	writeJSON(w, 200, out)
}

// speak is something said while drawing. If it starts with "Claude, …" and Claude can be reached it also goes to the chat.
func (a *API) speak(w http.ResponseWriter, r *http.Request) {
	var in speechIn
	if err := readJSON(r, 1<<16, &in); err != nil {
		writeErr(w, err)
		return
	}
	board := r.PathValue("id")
	x, err := a.store.Speak(board, in)
	if err != nil {
		writeErr(w, err)
		return
	}
	if x == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	asked := false
	if in.ID == "" && callsClaude(x.Text) && a.agent.Settings().Ready {
		asked = a.agent.Send(board, tr("I called you while drawing: ")+x.Text, "🎙 "+x.Text, nil) == nil // if Claude is busy the words wait on the board
	}
	v, _ := a.store.Get(board)
	writeJSON(w, 200, map[string]any{"speech": x, "where": x.where(v.Elements), "known": a.brain.KnownIn(board, x.Text), "asked": asked})
}

func (a *API) selection(w http.ResponseWriter, r *http.Request) {
	var in struct{ IDs []string }
	if err := readJSON(r, 1<<20, &in); err != nil {
		writeErr(w, err)
		return
	}
	a.store.SetSelection(r.PathValue("id"), in.IDs)
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) snapshot(w http.ResponseWriter, r *http.Request) {
	png, err := io.ReadAll(io.LimitReader(r.Body, 30<<20))
	if err != nil {
		writeErr(w, err)
		return
	}
	if len(png) > 0 {
		a.store.SaveSnapshot(r.PathValue("id"), png)
		releaseMemorySoon()
	}
	a.hub.Deliver(r.URL.Query().Get("req"), png)
	w.WriteHeader(http.StatusNoContent)
}

// ---------- chat (the API end of the harness) ----------

func (a *API) getChat(w http.ResponseWriter, r *http.Request) {
	v, err := a.agent.View(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (a *API) sendChat(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text string
		Ask  *whyIn // Select and ask: the question goes with the evidence for the selection (why.go)
		Note string // id of the note the user left on the board: Text is what the note says
	}
	if err := readJSON(r, 1<<20, &in); err != nil {
		writeErr(w, err)
		return
	}
	board, text, shown := r.PathValue("id"), in.Text, ""
	if in.Ask != nil && strings.TrimSpace(text) != "" {
		in.Ask.Board = board
		res, err := a.store.Why(a.brain, *in.Ask)
		if err != nil {
			writeErr(w, err)
			return
		}
		text, shown = askMessage(board, text, res)
	} else if in.Note != "" {
		text, shown = noteMessage(board, in.Note, text)
	}
	if err := a.agent.Send(board, text, shown, nil); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// learnRoute: the chat's "Should have been Opus" button; similar requests go to that model from now on (route.go).
func (a *API) learnRoute(w http.ResponseWriter, r *http.Request) {
	var in struct{ Text, Model string }
	if err := readJSON(r, 1<<14, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := routes.learn(in.Text, in.Model); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) stopChat(w http.ResponseWriter, r *http.Request) {
	a.agent.Stop(r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) resetChat(w http.ResponseWriter, r *http.Request) {
	if err := a.agent.Reset(r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// mapBoard: the Map button and the corrections on the card. If Claude can be reached it reads at once; otherwise the request
// waits in the brain, where Claude Code (MCP) sees it.
func (a *API) mapBoard(w http.ResponseWriter, r *http.Request) {
	var in struct{ Replies []Reply }
	if err := readJSON(r, 1<<18, &in); err != nil {
		writeErr(w, err)
		return
	}
	id := r.PathValue("id")
	shown := tr("Map")
	if len(in.Replies) > 0 {
		if err := a.brain.AddReplies(id, in.Replies); err != nil {
			writeErr(w, err)
			return
		}
		// the side picked in a contradiction and a changed decision are applied without Claude; if nothing is left the work is done
		rest, settled := a.brain.Settle(id)
		if settled && rest == 0 && !a.brain.Stale(id) {
			writeJSON(w, http.StatusOK, map[string]bool{"started": false, "settled": true})
			return
		}
		shown = tr("Map · ") + joinReplies(in.Replies)
	}
	if err := a.brain.RequestMap(id); err != nil {
		writeErr(w, err)
		return
	}
	hasKey := a.agent.Settings().Ready
	if hasKey {
		if err := a.agent.Send(id, mapRequest(id), shown, func(ctx context.Context) toolOut { return mapBundle(ctx, a.store, a.hub, a.brain, id) }); err != nil {
			a.brain.CancelRequest(id)
			writeErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"started": hasKey})
}

func (a *API) confirmMap(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Mapped time.Time `json:"mapped"`
	}
	if err := readJSON(r, 1<<12, &in); err != nil {
		writeErr(w, err)
		return
	}
	at, err := a.brain.ConfirmMap(r.PathValue("id"), in.Mapped)
	if mapRefused(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]time.Time{"confirmed": at})
}

func (a *API) unconfirmMap(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Mapped    time.Time `json:"mapped"`
		Confirmed time.Time `json:"confirmed"`
	}
	if err := readJSON(r, 1<<12, &in); err != nil {
		writeErr(w, err)
		return
	}
	if !mapRefused(w, a.brain.UnconfirmMap(r.PathValue("id"), in.Mapped, in.Confirmed)) {
		w.WriteHeader(http.StatusNoContent)
	}
}

// mapRefused answers an approval that could not be done; 409: the board or the map changed meanwhile.
func mapRefused(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, ErrStaleMap):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	default:
		writeErr(w, err)
	}
	return true
}

func (a *API) answerRecall(w http.ResponseWriter, r *http.Request) {
	var in struct{ Result string }
	err := readJSON(r, 1<<12, &in)
	if err == nil {
		err = a.brain.AnswerRecall(r.PathValue("id"), r.PathValue("question"), in.Result)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) archive(w http.ResponseWriter, r *http.Request) {
	var in struct{ Archived bool }
	err := readJSON(r, 1<<12, &in)
	if err == nil {
		err = a.brain.Archive(r.PathValue("id"), in.Archived)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) answerFact(w http.ResponseWriter, r *http.Request) {
	var in struct{ Action, Text string }
	err := readJSON(r, 1<<14, &in)
	if err == nil {
		if id := r.PathValue("fact"); strings.HasPrefix(id, "skill-") {
			err = a.brain.AnswerSkill(id, in.Action, in.Text)
		} else {
			err = a.brain.AnswerFact(r.PathValue("id"), id, in.Action, in.Text)
		}
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// review: the "Let Claude review" button of the card. Like Map: if Claude can be reached it starts at once in the board's chat,
// otherwise the request waits for Claude Code.
func (a *API) review(w http.ResponseWriter, r *http.Request) {
	var in struct{ Board string }
	if err := readJSON(r, 1<<12, &in); err != nil {
		writeErr(w, err)
		return
	}
	id := r.PathValue("id")
	if err := a.brain.RequestReview(id); err != nil {
		writeErr(w, err)
		return
	}
	started := a.agent.Settings().Ready && in.Board != ""
	if started {
		if err := a.agent.Send(in.Board, reviewRequest(id), tr("Review"), func(context.Context) toolOut { return textOut("%s", a.brain.reviewBundle(id)) }); err != nil {
			a.brain.CancelReview(id)
			writeErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"started": started})
}

// Settings: the key itself is never sent back, only whether there is one.
func (a *API) answerPermission(w http.ResponseWriter, r *http.Request) {
	var in struct{ Allow, Always bool }
	if err := readJSON(r, 1<<10, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := a.agent.AnswerPermission(r.PathValue("id"), r.PathValue("perm"), in.Allow, in.Always); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) getSettings(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Has("check") { // "Look again": the user has just installed Claude Code or signed in
		refreshCLI()
	}
	writeJSON(w, 200, a.agent.Settings())
}

func (a *API) putSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsIn
	if err := readJSON(r, 1<<16, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := a.agent.UpdateSettings(in); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, a.agent.Settings())
}
