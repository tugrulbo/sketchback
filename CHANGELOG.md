# Changelog

The [GitHub Releases page](https://github.com/tugrulbo/sketchback/releases) is the source of truth for published builds. A version listed here may be in preparation; it is not available for download until its release is published.

## [1.2.0]

### Review

- The Review card shows the maps that wait for your approval one by one, with everything they say: confirm, put off, correct on the board, or look at the drawing. The last approval can be undone.
- Maps from early versions whose drawing did not change since can be approved again; before, they always counted as out of date.

## [1.1.0]

### Workspace

- A new shared header with Canvas, Brain and Develop modes, board search and AI connection status.
- A drawing-focused Canvas with a floating toolbar, compact style controls and quick actions on empty boards.
- Brain project and board cards, knowledge status colours, and a detail inspector for summaries, decisions and open questions.
- Develop mode with an adaptive timeline and editor layout. Switching modes keeps open project tabs and drafts intact.
- AI conversation with a multi-line composer, starter prompts that do not send automatically, refreshed messages and permission cards.
- Settings category navigation and direct access to connection controls; guided first start with progress based on completed actions.

### Backup

- Settings → Backup puts all projects, boards and the brain into one file, without the API key, and restores it. The data from before a restore is kept.

### Working with Claude

- Plan-approved parallel helpers for larger work, with their progress shown on the board.
- Questions that help establish the order of steps when a drawing is ambiguous.
- Click the file name below a box that is linked to code to open that line in Develop.
- First-start example board and a walkthrough to learn the drawing and approval flow.

### Installation and updates

- Stable release builds can check for new versions and download a verified update after the user approves it.
- Coming from 1.0.0, which could not update itself: run `.\sketchback.exe quit`, unpack `sketchback-windows.zip` over the same folder and run `.\sketchback.exe install`. Your boards and the brain in `data` stay.

## [1.0.0]

- Initial Windows release of Sketchback, with a native drawing window, board mapping, knowledge memory, code-linked plans, and a walkthrough.

[1.1.0]: https://github.com/tugrulbo/sketchback/releases/tag/v1.1.0
[1.0.0]: https://github.com/tugrulbo/sketchback/releases/tag/v1.0.0
