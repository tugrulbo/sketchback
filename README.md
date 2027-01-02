# Sketchback

**You sketch, Claude sketches back.** Sketchback is a drawing board you share with Claude. You draw, sketch a diagram or
leave a note; Claude sees the board and answers by drawing on it. What you decide on the way is kept in a brain that every project and
every chat can read.

**[Try the interactive demo](https://tugrulbo.github.io/sketchback/)** · **[Download the latest Windows release](https://github.com/tugrulbo/sketchback/releases/latest)** · [Changelog](CHANGELOG.md)

![Canvas mode with the floating drawing tools and quick-start actions](docs/site/workspace-canvas.png)

It is a small Windows program: one Go server (designed to stay below 20 MB of memory when idle) and a native window. No browser, no Electron,
no account of its own. Your boards are plain JSON files on your computer.

## The v1.1.0 workspace

One shared workspace, three ways to work. Switch modes without losing the open files or drafts in your project.

| Canvas | Brain | Develop |
|---|---|---|
| Draw freely, use the floating toolbar and start a new idea with one click. | Browse projects and boards, search decisions, and inspect mapped summaries and open questions. | Work with the file tree, canvas, code editor, changes and activity timeline. Smaller windows fold the timeline automatically. |

![Develop mode with the native code editor, drawing area and timeline](docs/site/workspace-develop.png)

The AI conversation has a multi-line composer, starter prompts and permission cards; settings have category navigation
and a shortcut to the AI connection. First-time users get an onboarding checklist with real progress.

| AI conversation | First start |
|---|---|
| ![AI conversation and permission card](docs/site/workspace-chat.png) | ![First-start walkthrough](docs/site/workspace-onboarding.png) |

Screenshots are taken from the native application using example/test data. The source may be newer than the latest published Windows release.

## What it does

- **Talk by drawing.** Boxes and arrows, sequence diagrams, database tables, wireframes, charts, dimensioned technical
  drawings, pictures and 3D models (STL). A rough pen line becomes a clean shape when you hold still.
- **Map.** Press *Map* and Claude writes what it read from your drawing on a card. You confirm or correct it; only then
  does it count.
- **Pencil.** On a board you drew, Claude's changes come as faint suggestions. You accept or throw away each one.
- **Plan first.** For larger work Claude draws the plan and waits for your approval before it writes code. The boxes are
  linked to the lines of code and show when that code changes.
- **Helpers for big work.** Once you approve the plan, Claude can share it out: a reader, builders and a drawer work side by side,
  and you see on the board who does what. At most three at a time; can be switched off in *Settings*.
- **A brain that stays.** Decisions, open questions and links between things, gathered from all boards. It asks you now and
  then what you remember, and tells when something new contradicts an old decision.
- **Project area.** File tree, editor, changes, code map and a timeline that shows the board as it was at any moment.

![The brain: projects, boards and a contextual detail inspector](docs/site/workspace-brain.png)

## Install

You need **Windows 10 or 11** and [**Claude Code**](https://claude.com/claude-code), signed in. Claude can also work inside
the app with an Anthropic API key instead.

**From a release:** download `sketchback-windows.zip` from [the latest published release](https://github.com/tugrulbo/sketchback/releases/latest) and unpack it to a folder that will
stay there: the program runs from that folder and keeps your boards in `data` beside it. The programs are not signed, so
Windows may warn the first time you start them.

**From source:** you need [Go](https://go.dev/dl/) 1.27.5 or newer. Clone this repository, then in its folder:

```powershell
go build -trimpath -ldflags "-s -w" -o sketchback.exe .
go build -C native -trimpath -ldflags "-s -w -H windowsgui" -o sketchback-window.exe .
```

**Then, both ways:**

```powershell
.\sketchback.exe install
```

This is everything `install` does; it prints each step:

1. Puts *Sketchback* on the desktop and in the Start menu, and starts it in the background with Windows.
2. Connects Claude Code to it in every project: an entry `sketchback` in `~/.claude.json` (a copy of the file is kept
   beside it) and the `/canvas` skill in `~/.claude/skills`.
3. Adds two Claude Code plugins for every project:

   | Plugin | What for | License |
   |---|---|---|
   | [Superpowers](https://github.com/obra/superpowers) | Ways of working: think first, plan, test, review | MIT |
   | [Context Mode](https://github.com/mksglu/context-mode) | Keeps long outputs out of Claude's context. Needs Node.js 24.15 or newer | Elastic License 2.0 |

   They are made by other people and are not part of this repository: Claude Code downloads them from their own
   marketplaces, and like all plugins they run with your rights. To leave them out:

   ```powershell
   .\sketchback.exe install --no-plugins
   ```

   A plugin you remove later (`claude plugin uninstall …`) does not come back with the next `install`;
   `install --plugins` adds it again.

The first start opens a small example with a "Start here" card: three steps to try, whether Claude is ready, and a button for a board of your own.

Restart the Claude Code chats that are open. Then ask, in any project: *"/canvas draw how this repository works"*.

## Use

- **From Claude Code**, in any project: "draw the plan", "map it", "what did we decide about …?". Claude has some thirty
  tools for the board and the brain.
- **From the window:** draw, press *Map*, write in the *Claude* panel, or put a note on the board.
- **From the workspace header:** choose *Canvas*, *Brain* or *Develop* and search boards. On a blank canvas, choose a drawing action or open the AI conversation.
- **Language:** English or Turkish, under *Settings*. Claude answers in the language you write in.

```powershell
.\sketchback.exe quit        # close it (or Quit on the tray icon)
.\sketchback.exe uninstall   # remove shortcuts, the connection and the /canvas skill; your data and the plugins stay
```

To update a release: *New version* appears in the list on the left when a newer stable version is published; press it, then *Update*. From source: `git pull`, build again, then `install`.
The release archive name remains `sketchback-windows.zip` so existing installations can update. Back up `data/` before replacing a build manually.

## Your data

- Everything is in `data/` beside the program: `brain.json`, one JSON file per board, pictures. Settings → Backup puts all of it into one file (without the API key) and brings it back.
- The server listens on this computer only (`127.0.0.1:4321`) and refuses requests from web pages.
- What leaves the computer: what you ask Claude, sent by Claude Code or to the Anthropic API; and, when Claude draws research
  with sources, a request to each source page to check the quote (can be switched off with `no_source_check` in
  `data/settings.json`).
  A release also asks GitHub once a day whether there is a newer one (off: *Settings → Updates*).
- An API key entered in the app is stored in `data/settings.json`, readable by your Windows user. `data/` is in `.gitignore`.

## Develop

```powershell
go vet .; go test .
go vet -C native .; go test -C native .
.\sketchback.exe -addr 127.0.0.1:4331 -data C:\temp\trial-data   # a trial beside the installed one
```

[docs/architecture.md](docs/architecture.md) says which file does what. Texts the user sees are English in the code and
Turkish in `locale/tr.json` and `native/locale/tr.json`; the tests find a missing translation. Another language needs a
second catalogue and small changes in `locale.go`.

The server also builds on macOS and Linux, but installing, the tray and the window are Windows only for now.

## Releases and project website

Official builds get their version from a stable `vMAJOR.MINOR.PATCH` Git tag. Check the Releases page for the latest published version;
ordinary source builds do not check for releases. The [changelog](CHANGELOG.md) lists changes and the [release checklist](docs/releasing.md)
explains how to test and publish a version without changing the update contract. The GitHub Pages site lives in `docs/`.

## License

[MIT](LICENSE); the software it contains is listed in [THIRD_PARTY.md](THIRD_PARTY.md). Not affiliated with Anthropic; Claude is a trademark of Anthropic.
