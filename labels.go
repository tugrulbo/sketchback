package main

import (
	"strconv"
	"strings"
)

// toolLabels are the words for a tool line in the chat ("drew ×3"), Turkish through the catalogue; the window only shows them.
var toolLabels = map[string]string{
	"list_boards":    "looked at the boards",
	"get_board":      "looked at the board",
	"apply_ops":      "drew",
	"draw_diagram":   "drew a diagram",
	"draw_technical": "drew a technical drawing",
	"draw_sequence":  "drew a sequence diagram",
	"draw_wireframe": "drew a wireframe",
	"draw_chart":     "drew a chart",
	"add_comment":    "left a note",
	"create_board":   "opened a new board",
	"show_board":     "showed a board",
	"create_project": "opened a project",
	"update_board":   "arranged the board",
	"get_brain":      "read the brain",
	"map_board":      "mapped the board",
	"map_project":    "mapped the project",
	"remember":       "took a note",
	"forget":         "deleted a note",
	"ask_approval":   "asked for approval",
	"show_work":      "drew what it did",
	"tell":           "prepared a walkthrough",
	"Read":           "read a file",
	"Edit":           "edited a file",
	"MultiEdit":      "edited a file",
	"Write":          "wrote a file",
	"NotebookEdit":   "edited a notebook",
	"Bash":           "ran a command",
	"PowerShell":     "ran a command",
	"Grep":           "searched the code",
	"Glob":           "looked for files",
	"WebFetch":       "read a web page",
	"WebSearch":      "searched the web",
	"TodoWrite":      "updated the to-do list",
	"Task":           "ran a helper",
	"ToolSearch":     "prepared the tools",
	"Agent":          "ran a helper",
}

// toolLabel turns a tool line of the log ("Bash · go test" or "apply_ops") into what the user reads.
func toolLabel(entry string) string {
	name, detail, _ := strings.Cut(entry, " · ")
	if l, ok := toolLabels[name]; ok {
		name = tr(l)
	}
	if detail != "" {
		return name + ": " + detail
	}
	return name
}

// trNum writes a number the way the language does: 12345 → 12,345 (Turkish 12.345).
func trNum(n int64) string {
	s, sep := strconv.FormatInt(n, 10), ","
	if language() == langTurkish {
		sep = "."
	}
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + sep + s[i:]
	}
	return s
}
