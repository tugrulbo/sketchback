package main

// Tools: the one set of tools Claude sees the canvas and draws with. The same definition goes to MCP (Claude Code)
// and to the harness of the in-app chat (Claude API): two entrances, one protocol.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// toolOut is the result of a tool: text and, optionally, a picture of the board.
type toolOut struct {
	Text string
	PNG  []byte
}

type toolDef struct {
	Name   string
	Desc   string
	Schema map[string]any
	Run    func(ctx context.Context, raw []byte) (toolOut, error)
	addMCP func(*mcp.Server)
}

func textOut(format string, a ...any) toolOut { return toolOut{Text: fmt.Sprintf(format, a...)} }

// defTool takes the JSON schema from the input type; MCP and the API use the same schema and the same handler.
func defTool[T any](name, desc string, fn func(context.Context, T) (toolOut, error)) toolDef {
	s, err := jsonschema.For[T](nil)
	if err != nil {
		panic(fmt.Sprintf("schema of %s: %v", name, err))
	}
	trimSchema(s)
	fn = logged(name, fn)
	var schema map[string]any
	b, _ := json.Marshal(s)
	_ = json.Unmarshal(b, &schema)
	return toolDef{
		Name: name, Desc: desc, Schema: schema,
		Run: func(ctx context.Context, raw []byte) (toolOut, error) {
			var in T
			if len(bytes.TrimSpace(raw)) == 0 {
				raw = []byte("{}")
			}
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&in); err != nil {
				return toolOut{}, fmt.Errorf("INVALID_JSON: the input could not be read (%v); call the tool again with valid input", err)
			}
			return fn(ctx, in)
		},
		addMCP: func(server *mcp.Server) {
			mcp.AddTool(server, &mcp.Tool{Name: name, Description: desc, InputSchema: s},
				func(ctx context.Context, req *mcp.CallToolRequest, in T) (*mcp.CallToolResult, any, error) {
					viewer := "mcp"
					if req != nil && req.Session != nil {
						viewer = "mcp:" + req.Session.ID()
					}
					out, err := fn(withViewer(ctx, viewer), in)
					if err != nil {
						return nil, nil, err
					}
					res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: out.Text}}}
					if out.PNG != nil {
						res.Content = append(res.Content, &mcp.ImageContent{Data: out.PNG, MIMEType: "image/png"})
						releaseMemorySoon() // picture buffers are large; give the memory back once the answer is out
					}
					return res, nil, nil
				})
		},
	}
}

// trimSchema drops the "null or …" choices that come from Go types: they take room and help nobody.
func trimSchema(s *jsonschema.Schema) {
	if s == nil {
		return
	}
	if len(s.Types) == 2 && slices.Contains(s.Types, "null") {
		s.Type = s.Types[0]
		if s.Type == "null" {
			s.Type = s.Types[1]
		}
		s.Types = nil
	}
	trimSchema(s.Items)
	for _, p := range s.Properties {
		trimSchema(p)
	}
}

// ---------- inputs ----------

type boardIn struct {
	Board string `json:"board" jsonschema:"board id (list_boards shows them)"`
}

type getBoardIn struct {
	Board  string    `json:"board" jsonschema:"board id"`
	Image  *bool     `json:"image,omitempty" jsonschema:"PNG picture: automatic when left out (comes only if the user drew something by hand and it changed since you last looked); true always, false never"`
	Region []float64 `json:"region,omitempty" jsonschema:"look at this area only: [x0, y0, x1, y1] in world coordinates; the picture zooms in on it and the element list is limited to it"`
	Full   bool      `json:"full,omitempty" jsonschema:"every element with every field, as JSON (default: a short list, on a second look only what changed)"`
	Size   *float64  `json:"size,omitempty" jsonschema:"long side of the picture in pixels (default 1600; 800 is enough for a quick look and costs fewer tokens)"`
	Format string    `json:"format,omitempty" jsonschema:"mermaid: gives the board (or the region, if set) as Mermaid text (for a README, PR or document; converted by code, do not write it yourself)"`

	small bool // keep the automatic picture small (listen)
}

type createBoardIn struct {
	Project string `json:"project" jsonschema:"id of the project the board goes into (list_boards / get_brain)"`
	Title   string `json:"title" jsonschema:"title of the board"`
	ID      string `json:"id,omitempty" jsonschema:"short English id (lower case, digits, -; e.g. table-leg-v2); made from the title when left out, so give one"`
	Show    *bool  `json:"show,omitempty" jsonschema:"open it in the user's window right away (default: yes)"`
}

type applyOpsIn struct {
	Board string           `json:"board" jsonschema:"board id"`
	Ops   []map[string]any `json:"ops" jsonschema:"operations, applied in order; if one is wrong none is applied. {op:put, element:{...}} add/replace · {op:update, id, props:{...}} change fields (null removes a field) · {op:remove, ids:[...]} delete · {op:order, ids:[...]} drawing order · {op:replace, elements:[...]} replace everything · {op:clear}"`
}

type commentIn struct {
	Board  string   `json:"board" jsonschema:"board id"`
	Text   string   `json:"text" jsonschema:"text of the note"`
	Target string   `json:"target,omitempty" jsonschema:"id of the element the note is about: the note is placed next to it and tied to it with a line"`
	X      *float64 `json:"x,omitempty" jsonschema:"x of the note when there is no target"`
	Y      *float64 `json:"y,omitempty" jsonschema:"y of the note when there is no target"`
}

type brainIn struct {
	Project string `json:"project,omitempty" jsonschema:"id of the project to focus on (the others are shown briefly)"`
	Query   string `json:"query,omitempty" jsonschema:"search: summaries, concepts, decisions, notes and the text on boards"`
	Task    string `json:"task,omitempty" jsonschema:"the work you are about to do, in a few words (e.g. 'flow of the stock screen'); boards close to it come in detail"`
}

type createProjectIn struct {
	Title string `json:"title" jsonschema:"title of the project"`
	ID    string `json:"id,omitempty" jsonschema:"short English id (e.g. home-network); made from the title when left out, so give one"`
}

type updateBoardIn struct {
	Board   string `json:"board" jsonschema:"board id"`
	Title   string `json:"title,omitempty" jsonschema:"new title"`
	Project string `json:"project,omitempty" jsonschema:"id of the project to move it to"`
	Archive *bool  `json:"archive,omitempty" jsonschema:"true archives, false takes it back; only when the user asked for it"`
}

type mapBoardIn struct {
	Board         string   `json:"board" jsonschema:"board id"`
	SourceVersion string   `json:"source_version" jsonschema:"version of the board you read while preparing the map: source_version from get_board, from the Map context or from the result of the last drawing tool; do not call get_board just for this"`
	Summary       string   `json:"summary,omitempty" jsonschema:"1-3 sentences: what is on the board and what it is for (write for the future you). Needed in the first map; leave it out if it did not change"`
	Concepts      []string `json:"concepts,omitempty" jsonschema:"new key concepts (e.g. 3D printing, MCP); they connect projects with each other"`
	Decisions     []string `json:"decisions,omitempty" jsonschema:"new decisions only; the old ones stay by themselves"`
	Open          []string `json:"open_questions,omitempty" jsonschema:"new open questions / next steps"`
	Remove        []string `json:"remove,omitempty" jsonschema:"open questions, concepts or links to take out of the map, written as in the map (link: a → verb → b; name: other = main). To take out a decision use changed"`

	Links   []linkIn   `json:"links,omitempty" jsonschema:"new relations: concept → verb → concept; writing an existing one with new elements renews its proof"`
	Same    []Alias    `json:"same,omitempty" jsonschema:"two names of the same thing: they become one node in the brain. Only when certain"`
	Changed []changeIn `json:"changed,omitempty" jsonschema:"decisions that no longer hold: the old one, the new one, the reason. Only when the user changed them"`

	Recall []recallIn `json:"recall,omitempty" jsonschema:"at most 3 questions to ask the user days later ('try to remember first'); the reasons of important decisions. Left out, the existing ones stay; if you give any, give the whole list"`

	Title       string          `json:"title,omitempty" jsonschema:"short name for the board; applied only if it has no name yet"`
	Reading     []Reading       `json:"reading,omitempty" jsonschema:"how you read the user's drawing, piece by piece; shown to the user on the 'How I read it' card, where they correct it. Replaces the previous reading; left out, the previous one stays"`
	Unsure      []string        `json:"unsure,omitempty" jsonschema:"places you are not sure you read correctly, as short questions to the user (at most 3)"`
	Order       []OrderQuestion `json:"order,omitempty" jsonschema:"the order matters but the drawing does not tell it: the card asks 'which comes first?' and the user presses the answer (at most 2)"`
	Suggestions []string        `json:"suggestions,omitempty" jsonschema:"your own comments: something missing, a risk, a suggestion (at most 3); not decisions"`
}

type mapProjectIn struct {
	Project string   `json:"project" jsonschema:"project id"`
	Summary string   `json:"summary" jsonschema:"purpose, scope and current state of the project (short)"`
	Facts   []factIn `json:"facts,omitempty" jsonschema:"when reviewing: facts that repeat on at least two boards and hold for the whole project (at most 5). They are proposed to the user, who approves them. Replaces older proposals that are still waiting; give an empty list if nothing repeats"`
}

type rememberIn struct {
	Text     string   `json:"text" jsonschema:"the lasting thing you learned (a preference of the user, a constraint, a lesson)"`
	Concepts []string `json:"concepts,omitempty" jsonschema:"related concepts"`
	Project  string   `json:"project,omitempty" jsonschema:"project id, if it is about one project only"`
}

type forgetIn struct {
	Note string `json:"note" jsonschema:"id of the note to delete (get_brain shows it)"`
}

// opIDs are the ids of the elements the operations touched (added or changed).
func opIDs(ops []map[string]any) []string {
	var ids []string
	for _, o := range ops {
		switch o["op"] {
		case "put", "add":
			if el, ok := o["element"].(map[string]any); ok {
				if id, _ := el["id"].(string); id != "" {
					ids = append(ids, id)
				}
			}
		case "update":
			if id, _ := o["id"].(string); id != "" {
				ids = append(ids, id)
			}
		case "replace":
			arr, _ := o["elements"].([]any)
			for _, x := range arr {
				if el, ok := x.(map[string]any); ok {
					if id, _ := el["id"].(string); id != "" {
						ids = append(ids, id)
					}
				}
			}
		}
	}
	return ids
}

// ---------- tools ----------

func boardTools(store *Store, hub *Hub, brain *Brain) []toolDef {
	return []toolDef{
		defTool("list_boards", "Lists the projects and the boards in them (latest work first). For the detailed map use get_brain.",
			func(ctx context.Context, _ struct{}) (toolOut, error) {
				var sb strings.Builder
				for _, p := range brain.View().Projects {
					fmt.Fprintf(&sb, "project %s · %q\n", p.ID, p.Title)
					for _, b := range p.Boards {
						state := "mapped"
						switch {
						case b.Archived:
							state = "archived"
						case b.Map == nil:
							state = "not mapped"
						case b.Stale:
							state = "map is out of date"
						}
						fmt.Fprintf(&sb, "   %s · %q · %d elements · %s · %s\n", b.ID, b.Title, b.Count, b.Updated.Format("2006-01-02 15:04"), state)
						if b.Pencil > 0 {
							fmt.Fprintf(&sb, "      %d of your suggestions are waiting for the user's decision\n", b.Pencil)
						}
					}
				}
				fmt.Fprintf(&sb, "open windows: %d", hub.ClientCount())
				if open := hub.OpenBoards(); len(open) > 0 {
					sb.WriteString(" · board the user is looking at: " + strings.Join(open, ", "))
				}
				if asked := brain.RequestedBoards(); len(asked) > 0 {
					sb.WriteString(" · the user pressed Map, waiting: " + strings.Join(asked, ", "))
				}
				if asked := brain.RequestedReviews(); len(asked) > 0 {
					sb.WriteString(" · the user pressed Review, project waiting: " + strings.Join(asked, ", "))
				}
				return toolOut{Text: sb.String()}, nil
			}),

		defTool("get_board", "Gets the board: the elements the user selected, a short list of elements (on a second look at the same board only what changed) "+
			"and, when needed, a PNG picture (with a grid in world coordinates). The picture is automatic: it comes only if the user drew something by hand "+
			"and it changed since you last looked; boxes, arrows and text drawn by Claude are complete in the list.",
			func(ctx context.Context, in getBoardIn) (toolOut, error) {
				return readBoard(ctx, store, hub, brain, in, false)
			}),

		defTool("listen", "Listens live while the user talks and draws: returns with the new words and drawing when the user pauses (or says your name), returns empty after 45 s of silence. Call it in a loop; answer with reply.",
			func(ctx context.Context, in listenIn) (toolOut, error) {
				return listen(ctx, store, hub, brain, in)
			}),

		defTool("ask_approval", "Puts the plan before the user for approval and waits for the answer: a card opens on the board, the user approves or corrects (in writing or by drawing). "+
			"Returns empty if there is no answer in 45 s: repeat the same call. On a correction it returns the changed elements of the board. Call it before starting code in any work that touches a few files. "+
			"For a design (screen, layout, look) draw 2-4 options, each in its own frame (shape:frame, label 'A · …'), and pass options: "+
			"the card asks 'Which one?' and the user picks one on the card or with '✓ Pick this' above the option on the board (with a note, e.g. 'A but with the panel of B').",
			func(ctx context.Context, in approvalIn) (toolOut, error) {
				return askApproval(ctx, store, hub, brain, in)
			}),

		defTool("trace", "The real call path in the code: for questions like 'how does the Map button reach map_board?' pass from and to (a file, a function, "+
			"an HTTP path, a tool name or Claude). The server builds a call graph at function level from Go and JS (JS fetch → HTTP path → handler, Claude API → Claude → tool), "+
			"writes the shortest path with file:line and draws it on the board as a sequence diagram (participant = file, linked to its code); costs no tokens. Use this instead of "+
			"reading file after file to work out a path. If there is no path it names the callers of the target: it may be a dynamic call or an event, read the code.",
			func(ctx context.Context, in traceIn) (toolOut, error) {
				return traceTool(store, in)
			}),

		defTool("why", "Select and ask: when the user asks 'what is this, why?' about an element or a piece of code, call this first (the selected elements if ids is left out; "+
			"or file + lines). The server collects the evidence, no tokens: who drew or wrote it, when and on which request, what was said meanwhile, how the map reads it and its links, "+
			"connected arrows; for code the commit history, the Claude step that wrote an uncommitted line, plan boxes linked to the code, the note on the file, its definitions and callers. "+
			"Base your answer on these; if there is no evidence, say that you are guessing.",
			func(ctx context.Context, in whyIn) (toolOut, error) {
				return whyTool(store, brain, in)
			}),

		defTool("code_map", "Code map: links between the project's files, HTTP paths, database tables, data files and outside services. The server "+
			"reads them from the code (Go: which file uses names of which; JS: imports and /api calls; SQL; HTML), no tokens. Before starting on code, or for "+
			"'how does this project work', look here first instead of reading file by file; with file you get the users of one file and what it uses. "+
			"With notes you write what files are for (the user sees them in the Code map tab); with draw it is drawn on the board as a diagram with lanes.",
			func(ctx context.Context, in codeMapIn) (toolOut, error) {
				defer relax()
				v, err := store.Get(in.Board)
				if err != nil {
					return toolOut{}, err
				}
				note := ""
				if len(in.Notes) > 0 {
					n, err := store.SetCodeNotes(v.Project, in.Notes)
					if err != nil {
						return toolOut{}, err
					}
					note = fmt.Sprintf("%d file notes written\n", n)
				}
				m, err := store.CodeMap(in.Board)
				if err != nil {
					return toolOut{}, err
				}
				if in.Draw {
					d, err := m.diagram(in.Board, in.File)
					if err != nil {
						return toolOut{}, err
					}
					out, err := draw(store, in.Board, d, buildDiagram)
					out.Text = note + out.Text
					return out, err
				}
				if in.File != "" {
					text, err := m.FileText(in.File)
					return textOut("%s%s", note, text), err
				}
				return textOut("%s%s", note, m.Text()), nil
			}),

		defTool("show_work", "What I did: after finishing work on a few files (once the checks pass) give every changed file with the REASON; the server finds from git which file changed "+
			"how much and draws it on the board of the work: one column per part, box = file (+added −removed), linked to the change in the code; the user selects a box and sees the code. "+
			"Changed files you did not explain are shown in a grey column and named to you: add them and call again with the same id. New work on the same board = new id; files explained in an earlier "+
			"drawing and not committed yet stay in one box, write only what you changed in this work. Do not explain file by file in the chat, draw this.",
			func(ctx context.Context, in workIn) (toolOut, error) {
				return showWork(store, in)
			}),

		defTool("tell", "Walks the user through the board step by step: at each step the camera goes to the elements you give, the others fade, your text appears below "+
			"(read aloud if wanted). Use it when the user says 'explain / walk me through / present', or to explain a large drawing you just finished. Draw first, then tell; "+
			"one walkthrough per board, a new one replaces the old one.",
			func(ctx context.Context, in tellIn) (toolOut, error) {
				return tell(store, hub, in)
			}),

		defTool("apply_ops", "Draws on the board: adds, changes, deletes or orders elements. The change appears on the user's screen at once; on a board the user drew it appears in pencil (as a suggestion)."+elementGuide,
			func(ctx context.Context, in applyOpsIn) (toolOut, error) {
				ops := make([]Op, len(in.Ops))
				for i, o := range in.Ops {
					ops[i] = o
				}
				if err := store.linkCode(in.Board, ops); err != nil {
					return toolOut{}, err
				}
				if err := store.importModels(in.Board, ops); err != nil {
					return toolOut{}, err
				}
				notes := store.checkSources(in.Board, ops)
				d, err := store.Draw(in.Board, ops)
				if err != nil {
					return toolOut{}, err
				}
				msg := fmt.Sprintf("applied · rev %d · source_version %s%s", d.Rev, d.Version, d.Note)
				if len(d.Added) > 0 {
					msg += " · eklenen: " + strings.Join(d.Added, ", ")
				}
				if hub.ClientCount() == 0 {
					msg += " · note: no window is open now, the user will see it when they open one"
				}
				return toolOut{Text: msg + sourceNotes(notes) + review(d.Elements, append(opIDs(in.Ops), d.Added...))}, nil
			}),

		defTool("draw_diagram", "Draws a box-and-arrow diagram with automatic layout: give the nodes and the connections, the server "+
			"works out the coordinates (layered layout, fewer crossings, box size from the text). Arrows are tied to boxes: "+
			"when the user moves a box its arrows follow. Use this instead of apply_ops for flow charts, architecture, processes, decision trees, flows with lanes (lane) and database schemas (shape:table, columns). "+
			"Calling it again with the same id updates the diagram.",
			func(ctx context.Context, in diagramIn) (toolOut, error) {
				return draw(store, in.Board, in, buildDiagram)
			}),

		defTool("draw_sequence", "Sequence diagram: who says what to whom, in which order. Give the participants and the steps in time order; the server draws the layout, "+
			"the activity bars and the loop / alt / opt / par frames. Use it for API calls, sign-in flows and messages between services. "+
			"Messages are tied to the participants. Calling it again with the same id updates it.",
			func(ctx context.Context, in sequenceIn) (toolOut, error) {
				return draw(store, in.Board, in, buildSequence)
			}),

		defTool("draw_technical", "Technical drawing with dimensions: give parts and dimensions in MILLIMETRES; the server does the scale and the layout. "+
			"Straight lines, hidden edges (dashed), centre lines (dash-dot), section hatching, centre marks for holes. Dimensions are real dimension "+
			"lines (extension lines, arrows and value are automatic; those on the same side are staggered). Use it instead of apply_ops for everything whose size matters: "+
			"3D printed parts, furniture, assembly; every view has its own id. Calling it again with the same id updates it.",
			func(ctx context.Context, in technicalIn) (toolOut, error) {
				return draw(store, in.Board, in, buildTechnical)
			}),

		defTool("draw_wireframe", "Wireframe: draws the screens of an app or a site. Give the parts of each screen from top to bottom; the server does the layout, the heights and "+
			"the arrows between screens. Put things side by side between row … end, a column between column … end, a card between card … end. The screen a tap opens: to. "+
			"The parts are separate elements the user can move and correct; the frame moves with its contents. For small corrections apply_ops is enough; if the screens changed a lot call it again with the same id. "+
			"Use it instead of apply_ops when designing a product, a form or a dashboard.",
			func(ctx context.Context, in wireframeIn) (toolOut, error) {
				return draw(store, in.Board, in, buildWireframe)
			}),

		defTool("draw_chart", "Draws a chart from numbers: bar, row, stacked, line, pie, scatter. Give only numbers you know, never invent any; if it is sample data say so in the title. "+
			"Do not put two series with different units (ms and MB) in one chart, draw two. The chart is one element and its data is in its label: the user double-clicks and changes a number, "+
			"you can update the label with apply_ops too. Calling it again with the same id updates the data and keeps the place and size the user gave it.",
			func(ctx context.Context, in chartIn) (toolOut, error) {
				return draw(store, in.Board, in, buildChart)
			}),

		defTool("add_comment", "Leaves a sticky note signed Claude on the board: to ask a question, suggest or explain. If it is about one part give target: "+
			"the note goes to a free place next to it and a thin line shows what it belongs to. A general note (no target and no x/y) goes to the column of notes on the right.",
			func(ctx context.Context, in commentIn) (toolOut, error) {
				var x, y float64
				if in.X != nil && in.Y != nil && in.Target == "" {
					x, y = *in.X, *in.Y
				} else {
					v, err := store.Get(in.Board)
					if err != nil {
						return toolOut{}, err
					}
					if x, y, err = placeNote(withPencil(v.Elements, v.Pencil), in.Target, in.Text); err != nil {
						return toolOut{}, err
					}
				}
				el := Element{"type": "comment", "x": x, "y": y, "text": in.Text}
				if in.Target != "" {
					el["target"] = in.Target
				}
				d, err := store.Draw(in.Board, []Op{{"op": "put", "element": el}})
				if err != nil {
					return toolOut{}, err
				}
				return textOut("note added: %s%s", strings.Join(d.Added, ", "), review(d.Elements, d.Added)), nil
			}),

		defTool("create_board", "Opens a new empty board in a project (new work = new board); by default it is also shown in the user's window.",
			func(ctx context.Context, in createBoardIn) (toolOut, error) {
				info, err := store.Create(in.Project, in.ID, in.Title)
				if err != nil {
					return toolOut{}, err
				}
				if in.Show == nil || *in.Show {
					hub.Broadcast("", Op{"type": "focus", "board": info.ID})
				}
				return textOut("board created: %s", info.ID), nil
			}),

		defTool("show_board", "Opens the given board in the user's window (to show them something).",
			func(ctx context.Context, in boardIn) (toolOut, error) {
				if _, err := store.Get(in.Board); err != nil {
					return toolOut{}, err
				}
				hub.Broadcast("", Op{"type": "focus", "board": in.Board})
				return textOut("shown: %s", in.Board), nil
			}),

		defTool("create_project", "Opens a new project (folder). Boards live in projects.",
			func(ctx context.Context, in createProjectIn) (toolOut, error) {
				p, err := store.CreateProject(in.ID, in.Title)
				if err != nil {
					return toolOut{}, err
				}
				return textOut("project created: %s", p.ID), nil
			}),

		defTool("update_board", "Renames a board, moves it to another project or (if the user asked) archives it.",
			func(ctx context.Context, in updateBoardIn) (toolOut, error) {
				info, err := store.UpdateBoard(in.Board, in.Title, in.Project)
				if err != nil {
					return toolOut{}, err
				}
				if in.Archive != nil {
					if err := brain.Archive(in.Board, *in.Archive); err != nil {
						return toolOut{}, err
					}
				}
				return textOut("updated: %s · %q · project %s", info.ID, info.Title, info.Project), nil
			}),

		defTool("get_brain", "Reads the brain: notes, project facts, summaries and decisions of the boards, open questions, the knowledge map (concept → relation → concept). The digest is short: with task the boards close to that work come in detail, "+
			"what does not fit is counted. query brings everything known about a subject (decisions, outdated ones, links, archive). Call it before starting any work.",
			func(ctx context.Context, in brainIn) (toolOut, error) {
				return toolOut{Text: brain.Brief(briefIn{Project: in.Project, Query: in.Query, Focus: in.Task})}, nil
			}),

		defTool("map_board", "Maps a board into the brain. source_version: from the result of the last drawing tool or from get_board (no extra get_board needed after drawing). It adds to the existing map: write only what is new or changed, do not repeat the old. "+
			"If you read a drawing of the user, give reading and unsure too: they appear on the \"How I read it\" card, where the user corrects them.",
			func(ctx context.Context, in mapBoardIn) (toolOut, error) {
				replies, err := brain.MapBoard(in)
				if err != nil {
					return toolOut{}, err
				}
				store.SpeechMapped(in.Board, viewerOf(ctx))
				msg := "mapped: " + in.Board
				if v, err := store.Get(in.Board); err == nil && unnamed(v.Title) && strings.TrimSpace(in.Title) != "" {
					if info, err := store.UpdateBoard(in.Board, in.Title, ""); err == nil {
						msg += fmt.Sprintf(" · name: %q", info.Title)
					}
				}
				if len(replies) > 0 {
					msg += "\nthe user's answers on the previous map were removed; if there are any you did not work into the new map call map_board again: " + joinReplies(replies)
				}
				if near := brain.SimilarDecisions(in.Board, in.Decisions); len(near) > 0 {
					msg += "\nsimilar earlier decisions (if one contradicts, ask the user and write it in reading with fit:conflicts): " + strings.Join(near, " · ")
				}
				return toolOut{Text: msg}, nil
			}),

		defTool("map_project", "Writes the project's summary in the brain (purpose, scope, state). When reviewing it also proposes repeated facts with facts.",
			func(ctx context.Context, in mapProjectIn) (toolOut, error) {
				skipped, err := brain.MapProject(in.Project, in.Summary, in.Facts)
				if err != nil {
					return toolOut{}, err
				}
				msg := "project summary written: " + in.Project
				if n := len(in.Facts) - len(skipped); n > 0 {
					msg += fmt.Sprintf("\n%d suggestions are waiting for approval on the user's Review card", n)
				}
				if len(skipped) > 0 {
					msg += "\nnot taken (already a project fact, or the user did not want it): " + strings.Join(skipped, " · ")
				}
				return toolOut{Text: msg}, nil
			}),

		defTool("propose_rule", "Proposes a rule of behaviour: when the user asks for a lasting way of working ('from now on always draw first') or gives a mark in their drawing "+
			"a meaning ('red = should not be there'). Once the user approves it on the Rules card it holds for all work; do not treat it as a rule before that. "+
			"For information about the user use remember, for a way of working learned from reactions write_skill.",
			func(ctx context.Context, in proposeRuleIn) (toolOut, error) {
				text, err := brain.ProposeRule(in)
				if err != nil {
					return toolOut{}, err
				}
				return textOut("%s", text), nil
			}),

		defTool("define_term", "Proposes a term for the glossary: when the user has their own name for something or corrects you with 'by X I meant Y' "+
			"(e.g. 'time stamp' = the timeline on the right). Once the user approves it, it stands in the GLOSSARY part of the digest and you read what they write with it. "+
			"Do not add common words or typos; only the user's own terms.",
			func(ctx context.Context, in defineTermIn) (toolOut, error) {
				text, err := brain.DefineTerm(in)
				if err != nil {
					return toolOut{}, err
				}
				return textOut("%s", text), nil
			}),

		defTool("remember", "Adds a lasting note to the brain: the user's preferences, constraints, lessons learned. It comes with get_brain in later work. "+
			"If the user is telling you how to behave, that is propose_rule, not a note.",
			func(ctx context.Context, in rememberIn) (toolOut, error) {
				id, err := brain.Remember(in.Text, in.Concepts, in.Project)
				if err != nil {
					return toolOut{}, err
				}
				return textOut("noted: %s", id), nil
			}),

		defTool("get_skill", "Opens the steps of an approved skill (names under SKILLS in get_brain). Call it before starting work it fits.",
			func(ctx context.Context, in getSkillIn) (toolOut, error) {
				text, err := brain.UseSkill(in.Skill, in.Board)
				return toolOut{Text: text}, err
			}),

		defTool("get_signals", "The user's reactions to Claude's work (accepted, rejected, corrected, deleted) and how useful the skills were. Call it before writing a skill.",
			func(ctx context.Context, in noneIn) (toolOut, error) {
				return toolOut{Text: brain.SignalText()}, nil
			}),

		defTool("write_skill", "Writes a draft skill from a reaction of the user that repeated on two different boards; it holds once the user approves it on the Review card.",
			func(ctx context.Context, in writeSkillIn) (toolOut, error) {
				id, err := brain.WriteSkill(in)
				if err != nil {
					return toolOut{}, err
				}
				return textOut("%s: waiting for approval on the user's Review card", id), nil
			}),

		defTool("forget", "Deletes a note from the brain (if it is wrong or no longer holds).",
			func(ctx context.Context, in forgetIn) (toolOut, error) {
				if err := brain.Forget(in.Note); err != nil {
					return toolOut{}, err
				}
				return textOut("deleted: %s", in.Note), nil
			}),
	}
}

// draw is the common path of the drawing tools: build the elements, write them to the board (or to the pencil layer), check the result.
func draw[T any](store *Store, board string, in T, build func(T, []Element) ([]Op, []string, string, error)) (toolOut, error) {
	v, err := store.Get(board)
	if err != nil {
		return toolOut{}, err
	}
	ops, touched, info, err := build(in, withPencil(v.Elements, v.Pencil))
	if err != nil {
		return toolOut{}, err
	}
	notes := store.checkSources(board, ops)
	d, err := store.Draw(board, ops)
	if err != nil {
		return toolOut{}, err
	}
	return textOut("%s · rev %d · source_version %s%s%s%s", info, d.Rev, d.Version, d.Note, sourceNotes(notes), review(d.Elements, touched)), nil
}
