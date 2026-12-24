package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestShortNames: a folder given by its short name (C:\Users\RUNNER~1) is the same folder.
func TestShortNames(t *testing.T) {
	long := filepath.Join(realPath(t.TempDir()), "a folder with a long name")
	if err := os.MkdirAll(filepath.Join(long, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(long, "sub", "a.go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := syscall.UTF16PtrFromString(long)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, 1024)
	if n, err := syscall.GetShortPathName(in, &buf[0], uint32(len(buf))); err != nil || n == 0 {
		t.Fatal(err)
	}
	short := syscall.UTF16ToString(buf)
	if strings.EqualFold(short, long) {
		t.Skip("this drive has no short names")
	}
	want := filepath.Join("sub", "a.go")
	for _, c := range [][2]string{{long, short}, {short, long}, {long, long}} {
		if got, err := relPath(c[0], filepath.Join(c[1], want)); err != nil || got != want {
			t.Fatalf("%s in %s: %q %v", c[1], c[0], got, err)
		}
	}
	// a file that is gone already, and one that is really outside
	if got, _ := relPath(long, filepath.Join(short, "gone.go")); got != "gone.go" {
		t.Fatalf("deleted file: %q", got)
	}
	if got, err := relPath(filepath.Join(long, "sub"), filepath.Join(short, "b.go")); err == nil && !strings.HasPrefix(got, "..") {
		t.Fatalf("a file outside counts as inside: %q", got)
	}
}
