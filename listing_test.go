package main

import (
	"strings"
	"testing"
)

// The map and the code links go to a viewer once in the same form; again when they change, with full:true always.
func TestOnce(t *testing.T) {
	var sb strings.Builder
	once(&sb, "v1", "b", "map", "decisions: x\n", false, "the same\n")
	once(&sb, "v1", "b", "map", "decisions: x\n", false, "the same\n")
	once(&sb, "v2", "b", "map", "decisions: x\n", false, "the same\n") // another viewer
	once(&sb, "v1", "b", "map", "decisions: x · y\n", false, "the same\n")
	once(&sb, "v1", "b", "map", "decisions: x · y\n", true, "the same\n")
	if got := sb.String(); got != "decisions: x\nthe same\ndecisions: x\ndecisions: x · y\ndecisions: x · y\n" {
		t.Errorf("once:\n%s", got)
	}
}
