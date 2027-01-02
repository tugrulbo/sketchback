# Architecture

Two programs: the server `sketchback.exe` (repository root) and its window `sketchback-window.exe` (`native/`, a
separate Go module). The window talks to the server over HTTP on this computer; Claude Code talks to it over MCP.
Closing the window frees its memory, the server stays in the tray.

```
you ── window (native/) ──┐
                          ├── server ── data/ (boards, brain)
Claude Code ── MCP ───────┤
Claude in the app ────────┘   (API, or the Claude Code CLI)
```

## Server

**Program**
- `main.go` HTTP server on 127.0.0.1 only; refuses foreign Host and Origin headers. The API of the window.
- `app.go` running as a program (`-app`, `-background`): one instance, opens the window, log file. `home.go` where `data/` is, `relPath` (sees through the short names of Windows),
  daily backup of the brain. `tray_windows.go`, `icon.go` tray icon.
- `install.go` `install`, `uninstall`, `quit`. `plugins.go` the default Claude Code plugins.
- `backup.go` one file with everything but the API key, and the way back: the file is unpacked beside the data, the program starts itself again and the parts
  change places before anything is read. The data from before is kept; an interrupted restore is undone at the next start.
- `locale.go` languages. `memory*.go` gives memory back to Windows when idle. `tuning.go` periods that can be set.
- `update.go` asks GitHub once a day for a newer release (only a program built by a release, `releaseTag`). After the user presses Update it
  fetches the zip, compares it with the sha256 GitHub gives, tries the new program and installs it; when a step fails the old one stays.
- `hub.go` events to the open windows (server-sent events); asks a window for a picture of the board when Claude wants one.

**Boards**
- `store.go` projects and boards; changes are operations: `put`, `update`, `remove`, `order`, `replace`, `clear`.
- `geometry.go` text widths, shape edges, arrows tied to shapes, `review` (warnings about a drawing). `shapes.go` tables, elbow
  arrows. `chart.go` chart data. `notes.go` where a note of Claude goes. `pencil.go` Claude's changes as suggestions.
- `images.go`, `models.go` pictures and STL models. `mermaid.go` Mermaid in and out. `suggest.go` suggestions from earlier boards.

**Tools of Claude**
- `tools.go` all tools, defined once. `mcp.go` instructions and the MCP server. `labels.go` their names for the user.
- `agent.go` Claude through the API, `cli.go` through the Claude Code CLI with permission cards, `route.go` picks the model by
  the work, `usage.go` counts cost.
- `helpers.go` big work shared out (Claude Code only): a reader, builders and a drawer run side by side through `--agents`. None starts before
  the user approved the plan on the board or a card for it; at most 3 at a time, none can start another. Their steps stay in the log
  (`ChatEntry.By`), the chat shows one row for each, and the server marks the boxes of their parts.
- `diagram.go`, `diagram_elbow.go`, `sequence.go`, `technical.go`, `wireframe.go` drawing tools: Claude gives the content, the
  server does the layout. `listing.go`, `seen.go` the board as short text, only what changed since the last look.
- `gate.go` waiting for approval of a plan or a choice. `tour.go` walkthrough. `speech.go` words said while drawing.

**Brain** (no model is called here: Claude writes the meaning, the server stores, joins and finds it)
- `brain.go` maps of boards, project summaries, notes. `brain_context.go` the digest Claude gets, limited in size however many
  boards there are. `brain_scene.go` the brain as a picture.
- `mapping.go` the Map loop: draw → `map_board` → the card "How I read it" → confirm or correct. `settle.go` answers that need
  no model. `order.go` "Which comes first?". `knowledge.go` links and contradictions. `proof.go` where on a board a link was drawn.
- `example.go` the example board of the first start: a drawing, a suggestion in pencil, a walkthrough. Made only when there is no project;
  nothing is learned from it (`signals.go`, `review.go` skip `exampleBoard`). The window shows its "Start here" card there (`native/start.go`).
- `recall.go` questions at growing intervals. `review.go` facts that repeat, boards that fade, maps that wait for "correct" (`approvable`). `rules.go` rules the user approved.
  `glossary.go` the user's own terms. `signals.go` reactions to Claude's work, `skills.go` skills made from them.

**Code of a project** (no model either)
- `code.go` boxes tied to lines of code. `project.go` files, changes, timeline, the board as it was. `worklog.go` "what I did".
- `codemap.go` files and what connects them. `trace.go` the way of the calls between two places. `why.go` evidence for "why is
  this so?". `sources.go` checks quotes on source pages.
- `dev.go`, `harness.go` figures for the Settings page.

## Window (`native/`)

- **Data:** `shapes.go` elements (unknown fields are kept), `doc.go` the open board with undo and merging, `link.go` saving and
  loading, `events.go` events, `client.go` HTTP.
- **Drawing:** `draw.go` element → list of strokes, `rough.go` and `freehand.go` hand-drawn look and pen, `chart.go`, `svg.go`,
  `stl.go`, `text.go`; `raster.go` and `tiles.go` turn it into pixels in the background, tile by tile.
- **Editing:** `edit.go` tools, mouse, keys; `typing.go` text; `geometry.go` hits and arrows; `recognize.go` pen → shape;
  `pictures.go` paste, drop, choose; `chrome.go` toolbar and style panel (short: `section.often`, the rest under More); `cards.go` building blocks of cards.
- **Claude:** `chat.go`, `gate.go`, `mapcard.go`, `pencil.go`, `ask.go`, `tour.go`, `talk.go`, `voice.go`, `arrive.go`, `helpers.go`, `order.go`.
- **Project area:** `area.go` file tree, `pane.go` tabs, `sheet.go` and `script.go` editor, `timeline.go`, `codeview.go` code map,
  `codelinks.go`.
- **The rest:** `sidebar.go` list of boards, `brain.go`, `sidecards.go` recall, review and rules, `approval.go` maps approved one by one on the Review card, `developer.go` Settings,
  `export.go` PNG, SVG, page to share, `locale.go`, `lone.go` one window per server, `windows.go` calls to Windows,
  `update.go` the card of a new version. `backup.go` the Backup part of the settings.

The shared workspace header (`native/workspace.go`) switches Canvas, Brain and Develop modes, provides board search
(including mapped summaries and decisions in Brain), and shows AI readiness. Canvas hides developer panes without
discarding tabs or drafts; switching keeps the zoom and the middle of the board. The drawing toolbar is always
at the bottom, beside the zoom bar or above it where both do not fit; a click on the file name below a box opens it
in Develop; the brain has a contextual
board detail inspector, settings use vertical navigation on wider windows, and first start is a three-step guide.
On smaller workspaces the timeline folds automatically; opening it temporarily hides the editor or chat without
discarding tabs, drafts or messages. Empty boards offer drawing, shape and AI actions; chat starters only fill the
composer, never send automatically. Settings link to AI connection controls, and onboarding progress reflects actual steps.

The state of the window is under one lock (`ui.mu`), held for a whole frame. The calls in `windows.go` wait for the thread of
the window: do not make them while holding the lock.

`native/testdata` holds recorded answers for arrow paths, pen recognition, charts and the hand-drawn look, so that old boards
keep looking the same.

## Data

```
data/brain.json                     brain
data/projects/<project>/project.json   title, code folder
data/projects/<project>/<board>.json   board, one line per element
data/images/, data/models/          pictures, STL models
data/settings.json                  API key, model, language, periods
data/chats/                         chats inside the app
data/history/                       who changed what and when, for the timeline
data/usage.json, signals.json, harness.json, routes.json, plugins.json   figures and small memories
data/backups/                       brain, last 14 days; the data from before a restore, last 3
```

## Elements

World pixels, y grows downwards; the last element is on top. Common fields: `id`, `type`, `x`, `y`, `stroke`, `fill`,
`fillStyle`, `strokeWidth`, `strokeStyle`, `roughness`, `opacity`, `author`, `group`, `status`, `code`.

| type | more fields |
|---|---|
| `rect`, `ellipse`, `diamond` | `w`, `h`, `label`, `fontSize`; `rect` also `round` and `shape` (table, cylinder, document, frame, phone, bar-chart, image, model …) |
| `line`, `arrow` | `points` relative to `x`, `y`; `from`, `to` (ids of shapes), `label`, `curve`, `elbow`, `head`, `tail` |
| `pen` | `points` |
| `text`, `comment` | `text`, `fontSize` |
| `dim` | dimension: `points`, `axis`, `offset`, `scale` |

The whole list is in `elementGuide` (`mcp.go`).

## The project page

`docs/index.html` is served by GitHub Pages (`main`, `/docs`): one file, with pictures in `docs/site/`. The drawings are SVG
exports of the app. Its drawing area follows the rules of `native/recognize.go`; when they change, change the script too.
The workspace gallery uses example-data native screenshots; the download link always targets the latest published release.
`.github/workflows/build.yml` validates stable version tags against `CHANGELOG.md` and publishes the verified Windows ZIP and checksum only after checks pass. See `docs/releasing.md` for the release checklist and updater package contract.
