package main

import (
	"log"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

// Tray icon: direct Win32 calls (no extra library). A click opens the window, the right-click menu has open · quit.

var (
	user32  = syscall.NewLazyDLL("user32.dll")
	shell32 = syscall.NewLazyDLL("shell32.dll")

	procRegisterClassEx          = user32.NewProc("RegisterClassExW")
	procCreateWindowEx           = user32.NewProc("CreateWindowExW")
	procDefWindowProc            = user32.NewProc("DefWindowProcW")
	procGetMessage               = user32.NewProc("GetMessageW")
	procTranslateMessage         = user32.NewProc("TranslateMessage")
	procDispatchMessage          = user32.NewProc("DispatchMessageW")
	procCreatePopupMenu          = user32.NewProc("CreatePopupMenu")
	procAppendMenu               = user32.NewProc("AppendMenuW")
	procTrackPopupMenu           = user32.NewProc("TrackPopupMenu")
	procDestroyMenu              = user32.NewProc("DestroyMenu")
	procGetCursorPos             = user32.NewProc("GetCursorPos")
	procSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	procPostMessage              = user32.NewProc("PostMessageW")
	procRegisterWindowMessage    = user32.NewProc("RegisterWindowMessageW")
	procCreateIconFromResourceEx = user32.NewProc("CreateIconFromResourceEx")
	procGetSystemMetrics         = user32.NewProc("GetSystemMetrics")
	procShellNotifyIcon          = shell32.NewProc("Shell_NotifyIconW")
	procGetModuleHandle          = syscall.NewLazyDLL("kernel32.dll").NewProc("GetModuleHandleW")
)

const (
	trayMessage     = 0x8000 + 1 // WM_APP + 1
	wmNull          = 0x0000
	wmLButtonUp     = 0x0202
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205
	wmContextMenu   = 0x007B
	nimAdd          = 0
	nimDelete       = 2
	nifMessage      = 1
	nifIcon         = 2
	nifTip          = 4
	mfSeparator     = 0x800
	tpmRightButton  = 0x2
	tpmNoNotify     = 0x80
	tpmReturnCmd    = 0x100
	smCxSmIcon      = 49
	menuOpen        = 1
	menuQuit        = 2
)

type wndClassEx struct {
	size, style                        uint32
	wndProc                            uintptr
	clsExtra, wndExtra                 int32
	instance, icon, cursor, background uintptr
	menuName, className                *uint16
	iconSm                             uintptr
}

type notifyIconData struct {
	size                       uint32
	wnd                        uintptr
	id, flags, callbackMessage uint32
	icon                       uintptr
	tip                        [128]uint16
	state, stateMask           uint32
	info                       [256]uint16
	version                    uint32
	infoTitle                  [64]uint16
	infoFlags                  uint32
	guid                       [16]byte
	balloonIcon                uintptr
}

type winMsg struct {
	wnd            uintptr
	message        uint32
	wParam, lParam uintptr
	time           uint32
	x, y           int32
	private        uint32
}

var (
	trayMu   sync.Mutex
	trayIcon *notifyIconData
)

func wide(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

// runTray puts the icon up and handles window messages; returns when the program closes (call it on its own thread).
func runTray(open, quit func()) {
	runtime.LockOSThread()
	instance, _, _ := procGetModuleHandle.Call(0)
	class := wide("SketchbackTray")
	taskbarCreated, _, _ := procRegisterWindowMessage.Call(uintptr(unsafe.Pointer(wide("TaskbarCreated"))))
	var nid notifyIconData
	add := func() { procShellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&nid))) }

	proc := syscall.NewCallback(func(wnd, message, wParam, lParam uintptr) uintptr {
		switch {
		case message == trayMessage:
			switch lParam & 0xffff {
			case wmLButtonUp, wmLButtonDblClk:
				go open()
			case wmRButtonUp, wmContextMenu:
				switch trayMenu(wnd) {
				case menuOpen:
					go open()
				case menuQuit:
					go quit()
				}
			}
			return 0
		case taskbarCreated != 0 && message == taskbarCreated: // Explorer restarted: put the icon up again
			add()
			return 0
		}
		r, _, _ := procDefWindowProc.Call(wnd, message, wParam, lParam)
		return r
	})
	wc := wndClassEx{wndProc: proc, instance: instance, className: class}
	wc.size = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		log.Printf("tray icon: %v", err)
		return
	}
	wnd, _, err := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, 0, instance, 0)
	if wnd == 0 {
		log.Printf("tray icon: %v", err)
		return
	}
	size, _, _ := procGetSystemMetrics.Call(smCxSmIcon)
	if size == 0 {
		size = 16
	}
	res := iconResource(int(size))
	icon, _, _ := procCreateIconFromResourceEx.Call(uintptr(unsafe.Pointer(&res[0])), uintptr(len(res)), 1, 0x00030000, size, size, 0)

	nid = notifyIconData{wnd: wnd, id: 1, flags: nifMessage | nifIcon | nifTip, callbackMessage: trayMessage, icon: icon}
	nid.size = uint32(unsafe.Sizeof(nid))
	tip, _ := syscall.UTF16FromString(tr("Sketchback"))
	copy(nid.tip[:len(nid.tip)-1], tip)
	add()
	trayMu.Lock()
	trayIcon = &nid
	trayMu.Unlock()

	var m winMsg
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// trayMenu opens the right-click menu at the mouse and returns the chosen command (0: none).
func trayMenu(wnd uintptr) uintptr {
	menu, _, _ := procCreatePopupMenu.Call()
	defer procDestroyMenu.Call(menu)
	procAppendMenu.Call(menu, 0, menuOpen, uintptr(unsafe.Pointer(wide(tr("Open Sketchback")))))
	procAppendMenu.Call(menu, mfSeparator, 0, 0)
	procAppendMenu.Call(menu, 0, menuQuit, uintptr(unsafe.Pointer(wide(tr("Quit")))))
	var pt struct{ x, y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(wnd) // otherwise it does not close on a click outside the menu
	cmd, _, _ := procTrackPopupMenu.Call(menu, tpmReturnCmd|tpmRightButton|tpmNoNotify, uintptr(pt.x), uintptr(pt.y), 0, wnd, 0)
	procPostMessage.Call(wnd, wmNull, 0, 0)
	return cmd
}

// showError tells the user what went wrong: the program has no console.
func showError(text string) { go tellError(text) }

// tellError waits until the user has closed the message: for when the program is about to end.
func tellError(text string) {
	user32.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(wide(text))), uintptr(unsafe.Pointer(wide(tr("Sketchback")))), 0x10)
}

// removeTray removes the icon (otherwise it stays after the program closed until the mouse passes over it).
func removeTray() {
	trayMu.Lock()
	defer trayMu.Unlock()
	if trayIcon != nil {
		procShellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(trayIcon)))
		trayIcon = nil
	}
}
