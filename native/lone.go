package main

// lone.go: the window as a program of its own: one window for each Sketchback, its icon, and leaving without losing code
// that has not been saved.

import (
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	createMutex         = kernel32.NewProc("CreateMutexW")
	enumWindows         = user32.NewProc("EnumWindows")
	setProp             = user32.NewProc("SetPropW")
	getProp             = user32.NewProc("GetPropW")
	isIconic            = user32.NewProc("IsIconic")
	showWindow          = user32.NewProc("ShowWindow")
	setForegroundWindow = user32.NewProc("SetForegroundWindow")
	postMessage         = user32.NewProc("PostMessageW")
	sendMessage         = user32.NewProc("SendMessageW")
	loadImage           = user32.NewProc("LoadImageW")
	messageBox          = user32.NewProc("MessageBoxW")
)

const (
	wmClose     = 0x10
	wmSetIcon   = 0x80
	idYes       = 6
	errorExists = syscall.Errno(183)
)

// wide is the text as Windows reads it. Turn it into a uintptr only within the call: that keeps it alive.
func wide(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	return p
}

// lonely is false when a window of the Sketchback at base is open already. The answer holds until this program ends.
func lonely(base string) bool {
	_, _, err := createMutex.Call(0, 0, uintptr(unsafe.Pointer(wide(`Local\`+windowMark(base)))))
	return err != errorExists
}

// windowMark names the window of one Sketchback; a trial on another port has its own.
func windowMark(base string) string {
	port := ""
	if at, err := url.Parse(base); err == nil {
		port = at.Port()
	}
	return "SketchbackWindow-" + port
}

func markWindow(hwnd uintptr, base string) {
	setProp.Call(hwnd, uintptr(unsafe.Pointer(wide(windowMark(base)))), 1)
}

// bringForward shows the window that is open already; it may still be starting.
func bringForward(base string) bool {
	mark, found := windowMark(base), uintptr(0)
	each := syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		if has, _, _ := getProp.Call(hwnd, uintptr(unsafe.Pointer(wide(mark)))); has != 0 {
			found = hwnd
			return 0
		}
		return 1
	})
	for range 50 {
		if enumWindows.Call(each, 0); found != 0 {
			if small, _, _ := isIconic.Call(found); small != 0 {
				showWindow.Call(found, 9) // SW_RESTORE
			}
			setForegroundWindow.Call(found)
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

// dressWindow gives the window the icon of Sketchback, which the installation puts beside the program.
func dressWindow(hwnd uintptr) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	for _, dir := range []string{filepath.Dir(exe), filepath.Dir(filepath.Dir(exe))} {
		file := filepath.Join(dir, "sketchback.ico")
		if _, err := os.Stat(file); err != nil {
			continue
		}
		for kind, size := range []uintptr{16, 32} { // ICON_SMALL, ICON_BIG
			if icon, _, _ := loadImage.Call(0, uintptr(unsafe.Pointer(wide(file))), 1, size, size, 0x10); icon != 0 { // IMAGE_ICON, LR_LOADFROMFILE
				sendMessage.Call(hwnd, wmSetIcon, uintptr(kind), icon)
			}
		}
		return
	}
}

// unsaved are the files with changes that are only in this window.
func (u *ui) unsaved() (names []string) {
	for _, a := range u.areas {
		for _, t := range a.tabs {
			if t.dirty() {
				names = append(names, filepath.Base(t.path))
			}
		}
	}
	return
}

// mayClose answers Windows when the window is about to close. It runs on the thread of the window, so the question
// itself is asked elsewhere.
func (u *ui) mayClose() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	names := u.unsaved()
	if u.leaving || len(names) == 0 {
		return true
	}
	if u.asksLeave {
		return false
	}
	u.asksLeave = true
	go func() {
		yes := u.out.sure(u.hwnd, fmt.Sprintf(tr("There is code that is not saved: %s\n\nThese changes are lost if the window closes. Close it anyway?"), strings.Join(names, ", ")))
		u.mu.Lock()
		u.asksLeave, u.leaving = false, yes
		u.mu.Unlock()
		if yes {
			u.out.close(u.hwnd)
		}
	}()
	return false
}

// serverLeaves: Sketchback is being closed, and its window with it, unless there is code to save.
func (u *ui) serverLeaves() {
	if names := u.unsaved(); len(names) > 0 {
		u.say(tr("Sketchback is closing. The window stayed open for code that is not saved: ") + strings.Join(names, ", "))
		return
	}
	u.leaving = true
	go u.out.close(u.hwnd)
}

func closeWindow(hwnd uintptr) {
	if hwnd != 0 {
		postMessage.Call(hwnd, wmClose, 0, 0)
	}
}

func askYes(hwnd uintptr, question string) bool {
	r, _, _ := messageBox.Call(hwnd, uintptr(unsafe.Pointer(wide(question))), uintptr(unsafe.Pointer(wide(tr("Sketchback")))), 0x4|0x30|0x100) // yes or no, a warning, "no" first
	return r == idYes
}

// fail says why there is no window: the program has no console.
func fail(err error) {
	messageBox.Call(0, uintptr(unsafe.Pointer(wide(tr("The window of Sketchback could not be opened:\n")+err.Error()))), uintptr(unsafe.Pointer(wide(tr("Sketchback")))), 0x10)
	log.Fatal(err)
}

// keepLog writes errors and crashes to window.log beside the settings: the program has no console.
func keepLog() {
	dir, err := os.UserConfigDir()
	if err != nil {
		return
	}
	path := filepath.Join(dir, "Sketchback", "window.log")
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if st, err := os.Stat(path); err == nil && st.Size() > 1<<18 {
		flags |= os.O_TRUNC
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	f, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		return
	}
	fmt.Fprintf(f, "--- %s\n", time.Now().Format(time.DateTime))
	_ = debug.SetCrashOutput(f, debug.CrashOptions{})
	log.SetOutput(f)
}
