# Sketchback

"Draw to AI": the user draws, sketches or leaves notes in the Sketchback window; Claude sees the board and answers by
drawing. **Which file does what: `docs/architecture.md`.** Read the entry of a file before changing it, update it afterwards.

## What matters
- **Two entrances, one protocol:** Claude Code (MCP, `mcp.go`) and Claude inside the app (API `agent.go` or the Claude Code
  CLI `cli.go`) use the same tools (`tools.go` defines them once).
- **Light:** the server stays under 20 MB of memory and near 0 % CPU when idle; measure after a change
  (`Get-Process sketchback*`, at least 20 s after the start). Handlers that do a lot of work `defer relax()`; build long
  texts with `strings.Builder`.
- **No browser:** the window is native (`native/`, Gio, its own Go module). No Electron, WebView or web framework.
  Ask before adding a dependency.

## Code
- Names, comments and test messages are English. Texts the user sees go through `tr("…")`, with the Turkish text in
  `locale/tr.json` (server) or `native/locale/tr.json` (window).
- What the window sends and what is stored is English in every language (`settle.go`); it is translated where it is shown.
- Claude Code reads the first **4096 characters** of the MCP instructions and of each tool description (`harness_test.go`).
- Calculations that exist in the server and in the window (`geometry.go`, `chart.go`) must give the same result.
- Everything done in the window counts as the user's doing: try things on another data folder
  (`-addr 127.0.0.1:4331 -data <folder>`), and never send questions to the real Claude from tests.

## Checks
```powershell
gofmt -l .
go vet .; go test .
go vet -C native .; go test -C native .
```
Pictures of the window without opening it: `$env:NATIVE_SHOTS="<folder>"; go test -C native -run Look .`
