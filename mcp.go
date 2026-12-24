package main

// MCP server: Claude Code sees the canvas and draws with these tools.

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Claude Code reads only the first 4096 characters of the instructions and of each tool description and cuts the rest (tested in
// harness_test.go). So only behaviour is written here; the element format is in the description of the tool that uses it (elementGuide).
const instructions = `Sketchback: a drawing board shared with the user. The user thinks visually: explain ideas, plans and designs
by drawing them here, and improve their sketches.
Layout: BRAIN (map of all projects) → PROJECTS (folder) → BOARDS (like a chat, one board per piece of work).

LANGUAGE: write to the user and on the board in the language they write in. Ids stay English.

FLOW
1. Starting work: get_brain(project, task): a short digest, boards close to your work in detail. Before writing a decision
   search its subject with get_brain(query). Do not contradict earlier decisions, refer to related boards.
   Open a fitting one of the SKILLS with get_skill: it is a way of working the user approved and outranks your habits.
2. New work = new board (create_board); new subject = create_project.
3. get_board → draw → answer with add_comment. Look at the selected elements first; comments with by=user are the user's notes.
4. When done map_board: source_version is in the result of the last drawing tool (else get_board): only what is new or changed.
   If the project changed direction, map_project. A lasting thing about the user (preference, unit, constraint): remember. How
   you should behave ("from now on always…"): propose_rule. Follow the RULES of the digest in all work. Read what the user
   writes with the GLOSSARY; when they explain or correct a term of their own, define_term.

WHICH DRAWING TOOL
- Boxes and arrows (flow, architecture, process), database schema, lanes → draw_diagram. The server does the layout.
- Who says what to whom in which order → draw_sequence.
- Everything whose size matters (3D print, furniture, section) → draw_technical, mm. Do not invent an unknown size, ask.
- Screen, form, dashboard design → draw_wireframe. Numbers → draw_chart (never invent numbers).
- Icon, logo, illustration, free form → apply_ops, shape:image + svg.
- Everything else and small corrections → apply_ops.
- Explaining a drawing step by step ("explain", a presentation, after a large drawing) → tell.
For an arrow tied to a shape do not work out points: give from / to. Fix warnings; no get_board just to check.
Coordinates are world pixels, y grows downwards. Give your elements readable English ids.

PENCIL: on a board the user drew, what you draw, change or delete becomes a suggestion: faint on their screen, accepted or
thrown away piece by piece. The server does this, draw as usual; drawing again with the same id updates the suggestion. Before
the decision say "I suggested", not "I added". Do not repeat what was thrown away: try another way or ask why. Notes show directly.

TALK: the user talks while drawing; SPEECH in get_board says what they said and what they drew or pointed at then. "This" and
"that" are those elements. If the user says "let's talk / listen", call listen in a loop: a short reply, a small drawing if
needed, listen again. No long work while they draw.

MAP (the heart of the product): the user writes or draws, then says "map it" or presses the button. Read the drawing and write
what you understood with map_board (reading, unsure, suggestions); they see it on the "How I read it" card and correct it. Do not
change the drawing; put doubts in unsure, do not write your suggestion as a decision; the user's answer outranks your reading. If it
contradicts an earlier decision use fit:conflicts: the user picks. If no board was named look at the end of list_boards.

PLAN: for work on a few files draw the plan first (draw_diagram; the first box "Your request: …" restates it) and wait with ask_approval; no code before approval. While working give the boxes
status (doing, done) and code:"file:line". When done show_work: every changed file with its reason; not file by file in the chat.
DESIGN (screen, layout): do not push one solution: draw 2-4 options in separate frames, let the user pick with ask_approval options.

REVIEW: propose what repeats on boards with facts of map_project. PROJECT FACTS hold on every board. A faded board has not been
opened for long; decisions of archived ones still hold, get_brain(query) brings the details.`

// elementGuide lists the element fields: it is part of the description of apply_ops; Claude Code sees all of it when it loads the tool.
const elementGuide = `
Element fields (most are optional): id, type, x, y, stroke (#1e1e1e), fill ("transparent"), fillStyle (hachure|cross-hatch|solid),
strokeWidth (2), strokeStyle (solid|dashed|dotted|dashdot), roughness (0 clean, 1 light, 2 heavy hand-drawn look), opacity (0-1).
- rect, ellipse, diamond: w, h; label (centred text), fontSize (20), labelColor; round:true for rect
  shape on a rect: pill (start/end) | data (input/output) | cylinder (database) | document | subroutine | hexagon | cloud | table.
  shape:table is a database table: the first line of label is the name, each next line a column "name type PK|FK|UK"; the server works out w/h.
  Adding or changing a column = updating label.
  shape:lifeline is a participant of a sequence diagram (name box + line going down, h is the whole height). An arrow between two lifelines
  is a message: give above:true, its y is the time of the message (shown as y470 in the list); from equal to to is a message to itself.
  shape:bar-chart | stacked-chart | row-chart | line-chart | pie-chart | scatter-chart is a chart: the first line of label is the title, the next
  lines "name | number | number"; with several series the second line is "| series | series". Changing a number = updating label.
  Wireframe: shape:phone | browser is a frame (label written above it), image (crossed box), dropdown; align:left aligns text left.
  Phase frame: shape:frame (label on top, e.g. "Phase 1 · Design"); its contents move with it, folded:true folds it. Keep it at the back (order).
  Picture: shape:image + svg:"<svg viewBox=\"0 0 width height\">…</svg>" is a picture you draw; give w, the server works out h, label goes below it.
  No script, foreignObject or outside address. The list shows its size instead of the svg; full:true brings the text. src is the user's picture: do not change it, to
  see it use get_board(image:true, region).
  3D model: shape:model is an STL (its size in mm is in the list); change the angle with view:[horizontal, vertical] in degrees. You place a .stl of the code folder
  with path:"cad/part.stl" (relative to the root), give w.
- line, arrow: points [[dx,dy],...] relative to x,y; curve:true for a smooth curve; the arrow head is at the last point.
  from / to: id of a shape → the end sits on its edge and follows it (leave points as [[0,0],[0,0]]). label: text in the middle of the arrow.
  arrow also: elbow:true for a path with corners; head (last end, default arrow) and tail (first end, default none): none | arrow | one |
  zero-one | many | zero-many (database relation) | triangle | diamond; fromRow / toRow: column name of a table, the arrow ties to that row.
- line also: closed:true for a closed polygon (takes fill).
- dim: dimension line; x,y is the first measured point, points [[0,0],[dx,dy]] the second; axis x | y (else parallel);
  offset is the distance of the dimension line (px); scale is px per mm; the value is automatic (prefix Ø/R, suffix, replace with text).
- pen: free drawing, relative points
- text: text ("\n" for more lines), fontSize (24); the window works out w/h
- comment: x, y, text — a sticky note
- Plan box (any shape): status todo|doing|done|blocked shows as a mark in the corner; code:"C:/repo/x.go:120-160" ties the box to its
  place in the code (full path the first time, then relative to the root: "x.go:120"). If the code changes later get_board says so under "code links".
- Research claim (any shape): claim:true, sources:[{url, quote, title}]; quote must be on the page word for word (the server
  looks for it). A claim without a source is drawn grey. In a diagram: draw_diagram research:true + sources on the node.
The order of the elements is the drawing order (last on top). In the picture there is a grey grid line every 100 units.
Colours: blue #1971c2/#a5d8ff, green #2f9e44/#b2f2bb, red #e03131/#ffc9c9, orange #e8590c/#ffd8a8, purple #9c36b5/#eebefa,
grey #868e96/#e9ecef.`

func newMCPHandler(store *Store, hub *Hub, brain *Brain, tools []toolDef) (handler http.Handler, sessions func() int) {
	server := mcp.NewServer(&mcp.Implementation{Name: "sketchback", Version: "0.4.0"},
		&mcp.ServerOptions{Instructions: instructions})
	for _, t := range tools {
		t.addMCP(server)
	}

	// The Claude Code end of the harness: "/mcp__sketchback__start" loads the brain as context and starts the work.
	server.AddPrompt(&mcp.Prompt{
		Name:        "start",
		Title:       "Start work in Sketchback",
		Description: "Loads the brain as context and does the given work by drawing it on a board.",
		Arguments: []*mcp.PromptArgument{
			{Name: "project", Description: "project id (Claude picks or opens one if empty)"},
			{Name: "task", Description: "what to do"},
		},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		project, task := req.Params.Arguments["project"], req.Params.Arguments["task"]
		if req.Session != nil {
			harness.briefed("mcp:" + req.Session.ID())
		}
		var sb strings.Builder
		sb.WriteString("We are working in Sketchback. Below is your brain as it is now; take it into account first.\n\n")
		sb.WriteString(brain.Brief(briefIn{Project: project, Focus: task}))
		sb.WriteString("\nMethod: do the work by drawing it on a new board in the fitting project (show instead of telling), " +
			"leave the user short notes with add_comment, map it with map_board when done; " +
			"if you learned something lasting about the user, remember.\n")
		if strings.TrimSpace(task) != "" {
			sb.WriteString("\nWork: " + task + "\n")
		} else {
			sb.WriteString("\nWork: ask the user what they want to draw; if there are boards that are not mapped or whose map is out of date suggest mapping them first.\n")
		}
		return &mcp.GetPromptResult{
			Description: "Sketchback: start with the brain",
			Messages:    []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: sb.String()}}},
		}, nil
	})

	// prompts that carry the board and the brain in the request: /mcp__sketchback__map and /mcp__sketchback__talk
	boardPrompt := func(ctx context.Context, req *mcp.GetPromptRequest, about string, waiting []string, request func(board string) string) (*mcp.GetPromptResult, error) {
		board := strings.TrimSpace(req.Params.Arguments["board"])
		for _, ids := range [][]string{waiting, hub.OpenBoards()} {
			if board == "" && len(ids) > 0 {
				board = ids[0]
			}
		}
		if board == "" {
			return nil, errors.New("no board: open one in Sketchback or give its id")
		}
		if _, err := store.Get(board); err != nil {
			return nil, err
		}
		if req.Session != nil {
			ctx = withViewer(ctx, "mcp:"+req.Session.ID())
			harness.briefed(viewerOf(ctx))
		}
		out := mapBundle(ctx, store, hub, brain, board)
		msgs := []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: out.Text + "\n\n" + request(board)}}}
		if out.PNG != nil {
			msgs = append(msgs, &mcp.PromptMessage{Role: "user", Content: &mcp.ImageContent{Data: out.PNG, MIMEType: "image/png"}})
			releaseMemorySoon()
		}
		return &mcp.GetPromptResult{Description: "Sketchback: " + about, Messages: msgs}, nil
	}
	boardArg := []*mcp.PromptArgument{{Name: "board", Description: "board id (if empty: the board that is waiting, or the one open on screen)"}}
	server.AddPrompt(&mcp.Prompt{
		Name:        "map",
		Title:       "Map",
		Description: "Reads the user's drawing, writes what it understood on the card and maps it into the brain.",
		Arguments:   boardArg,
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return boardPrompt(ctx, req, "map", brain.RequestedBoards(), mapRequest)
	})
	server.AddPrompt(&mcp.Prompt{
		Name:        "talk",
		Title:       "Talk while drawing",
		Description: "Claude listens live while the user draws and talks, and answers briefly.",
		Arguments:   boardArg,
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return boardPrompt(ctx, req, "talk while drawing", nil, func(board string) string { return talkRequest + "\nBoard: " + board })
	})

	server.AddPrompt(&mcp.Prompt{
		Name:        "review",
		Title:       "Review",
		Description: "Collects the maps of the project and proposes what repeats as project facts.",
		Arguments:   []*mcp.PromptArgument{{Name: "project", Description: "project id (if empty: the one waiting, or the project of the board on screen)"}},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		project := strings.TrimSpace(req.Params.Arguments["project"])
		if asked := brain.RequestedReviews(); project == "" && len(asked) > 0 {
			project = asked[0]
		}
		if open := hub.OpenBoards(); project == "" && len(open) > 0 {
			if v, err := store.Get(open[0]); err == nil {
				project = v.Project
			}
		}
		if _, err := brain.boardsOf(project); err != nil {
			return nil, err
		}
		return &mcp.GetPromptResult{
			Description: "Sketchback: review",
			Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{
				Text: reviewRequest(project) + "\n\nThe brain as it is now:\n" + brain.reviewBundle(project)}}},
		}, nil
	})

	// Sessions that stay idle are closed after 30 min; otherwise every connection would pile up in memory.
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
			&mcp.StreamableHTTPOptions{SessionTimeout: 30 * time.Minute}), func() (n int) {
			for range server.Sessions() {
				n++
			}
			return n
		}
}
