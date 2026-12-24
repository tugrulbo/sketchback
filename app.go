package main

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Running as a program (-app): own window (native/, a separate program without a browser), tray icon, one instance,
// log file. install.go installs it.

const defaultAddr = "127.0.0.1:4321"

// windowExeName is the window: a program of its own (module native/), built separately and started by this one.
const windowExeName = "sketchback-window.exe"

// pageURL is the address the window connects to.
func pageURL(addr string) string {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		port = "4321"
	}
	return "http://localhost:" + port
}

// running says whether a Sketchback answers at this address.
func running(addr string) bool {
	c := http.Client{Timeout: time.Second}
	r, err := c.Get("http://" + addr + "/api/projects")
	if err != nil {
		return false
	}
	r.Body.Close()
	return r.StatusCode == http.StatusOK
}

// quitHeader marks a quit request: a browser cannot send it from another site without a preflight, and localOnly refuses the Origin.
const quitHeader = "X-Sketchback"

// quitRunning asks the running Sketchback to close and waits until it has (pending writes reach the disk).
func quitRunning(addr string) error {
	if !running(addr) {
		return nil
	}
	req, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/api/quit", nil)
	req.Header.Set(quitHeader, "quit")
	req.Header.Set("X-Shared-Canvas", "quit") // a version with the old name may be the one that is running
	c := http.Client{Timeout: 3 * time.Second}
	if r, err := c.Do(req); err == nil {
		r.Body.Close()
	}
	for range 50 {
		if ln, err := net.Listen("tcp", addr); err == nil {
			ln.Close()
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New(tr("Sketchback did not close; try Quit on the icon in the tray"))
}

// openWindow starts the window; if it is open already it comes to the front by itself (native/lone.go).
func openWindow(url string) {
	path, err := windowProgram(appDir())
	if err == nil {
		cmd := exec.Command(path, "-addr", url, "-lang", language())
		if err = cmd.Start(); err == nil {
			go func() {
				if err := cmd.Wait(); err != nil {
					log.Printf("the window closed with an error: %v", err)
				}
			}()
		}
	}
	if err != nil {
		log.Printf("the window could not be opened: %v", err)
		showError(tr("Sketchback is running but its window could not be opened:\n") + err.Error())
	}
}

// windowProgram finds the window beside the program (installed), or where it is built (development).
func windowProgram(dir string) (string, error) {
	for _, path := range []string{filepath.Join(dir, windowExeName), filepath.Join(dir, "native", windowExeName)} {
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			return path, nil
		}
	}
	return "", fmt.Errorf(tr("%s is missing; it is built in the native folder (see README.md)"), windowExeName)
}

// logToFile writes the program's log to data/server.log (without a window there is no console either). Over 1 MB the log becomes .old.
func logToFile(dir string) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	path := filepath.Join(dir, "server.log")
	if st, err := os.Stat(path); err == nil && st.Size() > 1<<20 {
		_ = os.Rename(path, path+".old")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	log.SetOutput(f)
	fmt.Fprintf(f, "\n--- %s ---\n", time.Now().Format(time.DateTime))
}
