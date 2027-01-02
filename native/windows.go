package main

// windows.go: what the window needs from Windows itself: pictures and files on the clipboard, files dropped on the
// window, and the dialog to choose files. Gio offers only text.

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/image/bmp"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	comdlg32 = syscall.NewLazyDLL("comdlg32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")

	openClipboard    = user32.NewProc("OpenClipboard")
	closeClipboard   = user32.NewProc("CloseClipboard")
	emptyClipboard   = user32.NewProc("EmptyClipboard")
	getClipboardData = user32.NewProc("GetClipboardData")
	setClipboardData = user32.NewProc("SetClipboardData")
	registerFormat   = user32.NewProc("RegisterClipboardFormatW")
	setWindowText    = user32.NewProc("SetWindowTextW")
	getWindowLong    = user32.NewProc("GetWindowLongPtrW")
	setWindowLong    = user32.NewProc("SetWindowLongPtrW")
	callWindowProc   = user32.NewProc("CallWindowProcW")
	globalAlloc      = kernel32.NewProc("GlobalAlloc")
	globalLock       = kernel32.NewProc("GlobalLock")
	globalUnlock     = kernel32.NewProc("GlobalUnlock")
	globalSize       = kernel32.NewProc("GlobalSize")
	moveMemory       = kernel32.NewProc("RtlMoveMemory")
	dragAcceptFiles  = shell32.NewProc("DragAcceptFiles")
	dragQueryFile    = shell32.NewProc("DragQueryFileW")
	dragQueryPoint   = shell32.NewProc("DragQueryPoint")
	dragFinish       = shell32.NewProc("DragFinish")
	shellExecute     = shell32.NewProc("ShellExecuteW")
	getSaveFileName  = comdlg32.NewProc("GetSaveFileNameW")
	getOpenFileName  = comdlg32.NewProc("GetOpenFileNameW")
	coInitialize     = ole32.NewProc("CoInitializeEx")
	coUninitialize   = ole32.NewProc("CoUninitialize")
)

const (
	cfDIB         = 8
	cfUnicodeText = 13
	cfHDrop       = 15
	wmDropFiles   = 0x233
)

// setTitle leaves size and style of the window alone, unlike the option of Gio.
func setTitle(hwnd uintptr, s string) {
	if p, err := syscall.UTF16PtrFromString(s); err == nil {
		setWindowText.Call(hwnd, uintptr(unsafe.Pointer(p)))
	}
}

type clipData struct {
	text  string
	img   image.Image
	files []string
}

// withClipboard runs f while this thread owns the clipboard; another program may hold it for a moment.
func withClipboard(f func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for range 10 {
		if ok, _, _ := openClipboard.Call(0); ok != 0 {
			defer closeClipboard.Call()
			f()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// copyOut reads a memory block of Windows.
func copyOut(h uintptr) []byte {
	n, _, _ := globalSize.Call(h)
	p, _, _ := globalLock.Call(h)
	if n == 0 || p == 0 || n > 1<<30 {
		return nil
	}
	defer globalUnlock.Call(h)
	b := make([]byte, n)
	moveMemory.Call(uintptr(unsafe.Pointer(&b[0])), p, n)
	return b
}

func readClipboard() (c clipData) {
	withClipboard(func() {
		get := func(format uintptr) uintptr {
			h, _, _ := getClipboardData.Call(format)
			return h
		}
		if h := get(cfHDrop); h != 0 {
			c.files = dropNames(h)
			return
		}
		name, _ := syscall.UTF16PtrFromString("PNG")
		format, _, _ := registerFormat.Call(uintptr(unsafe.Pointer(name)))
		if h := get(format); h != 0 {
			c.img, _, _ = image.Decode(bytes.NewReader(copyOut(h)))
		}
		if h := get(cfDIB); c.img == nil && h != 0 {
			c.img = decodeDIB(copyOut(h))
		}
		if h := get(cfUnicodeText); h != 0 {
			b := copyOut(h)
			u := make([]uint16, 0, len(b)/2)
			for i := 0; i+1 < len(b) && (b[i] != 0 || b[i+1] != 0); i += 2 {
				u = append(u, binary.LittleEndian.Uint16(b[i:]))
			}
			c.text = string(utf16.Decode(u))
		}
	})
	return
}

func writeClipboard(s string) {
	u, err := syscall.UTF16FromString(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n"))
	if err != nil {
		return
	}
	withClipboard(func() {
		emptyClipboard.Call()
		putClipboard(cfUnicodeText, unsafe.Pointer(&u[0]), 2*len(u))
	})
}

func putClipboard(format uintptr, from unsafe.Pointer, n int) {
	h, _, _ := globalAlloc.Call(2, uintptr(n)) // movable, as the clipboard wants it
	p, _, _ := globalLock.Call(h)
	if p == 0 {
		return
	}
	moveMemory.Call(p, uintptr(from), uintptr(n))
	globalUnlock.Call(h)
	setClipboardData.Call(format, h)
}

// writePicture puts a picture on the clipboard: as PNG, and as the bitmap that every program takes.
func writePicture(img image.Image) {
	var b bytes.Buffer
	if png.Encode(&b, img) != nil {
		return
	}
	dib := encodeDIB(img)
	name, _ := syscall.UTF16PtrFromString("PNG")
	format, _, _ := registerFormat.Call(uintptr(unsafe.Pointer(name)))
	withClipboard(func() {
		emptyClipboard.Call()
		putClipboard(format, unsafe.Pointer(&b.Bytes()[0]), b.Len())
		putClipboard(cfDIB, unsafe.Pointer(&dib[0]), len(dib))
	})
}

func encodeDIB(img image.Image) []byte {
	r := img.Bounds()
	w, h := r.Dx(), r.Dy()
	b := make([]byte, 40+4*w*h)
	binary.LittleEndian.PutUint32(b, 40)
	binary.LittleEndian.PutUint32(b[4:], uint32(w))
	binary.LittleEndian.PutUint32(b[8:], uint32(h))
	binary.LittleEndian.PutUint16(b[12:], 1)
	binary.LittleEndian.PutUint16(b[14:], 32)
	for y := range h {
		for x := range w {
			c := color.NRGBAModel.Convert(img.At(r.Min.X+x, r.Min.Y+y)).(color.NRGBA)
			copy(b[40+4*((h-1-y)*w+x):], []byte{c.B, c.G, c.R, 255})
		}
	}
	return b
}

// openLink opens a page in the program that the user has for it.
func openLink(address string) {
	verb, _ := syscall.UTF16PtrFromString("open")
	if p, err := syscall.UTF16PtrFromString(address); err == nil {
		shellExecute.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(p)), 0, 0, 1)
	}
}

// saveDialog asks where to save; empty when cancelled. Windows asks before it overwrites.
func saveDialog(owner uintptr, name, ext, kind string) string {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	coInitialize.Call(0, 2)
	defer coUninitialize.Call()
	filter := utf16.Encode([]rune(kind + "\x00*." + ext + "\x00\x00"))
	buf := make([]uint16, 1<<12)
	copy(buf[:len(buf)-1], utf16.Encode([]rune(name+"."+ext)))
	add, _ := syscall.UTF16PtrFromString(ext)
	f := openFileName{owner: owner, filter: &filter[0], file: &buf[0], maxFile: uint32(len(buf)), defExt: add, flags: 0x80000 | 0x800 | 0x8 | 0x4 | 0x2}
	f.size = uint32(unsafe.Sizeof(f))
	if ok, _, _ := getSaveFileName.Call(uintptr(unsafe.Pointer(&f))); ok == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

// decodeDIB reads a screenshot: a bitmap file without its file header.
func decodeDIB(b []byte) image.Image {
	if len(b) < 40 {
		return nil
	}
	size, bits, kind, used := binary.LittleEndian.Uint32(b), binary.LittleEndian.Uint16(b[14:]), binary.LittleEndian.Uint32(b[16:]), binary.LittleEndian.Uint32(b[32:])
	if bits == 32 || bits == 24 {
		return plainDIB(b, int(size), int(bits), kind)
	}
	if bits <= 8 && used == 0 {
		used = 1 << bits
	}
	head := make([]byte, 14)
	copy(head, "BM")
	binary.LittleEndian.PutUint32(head[2:], uint32(14+len(b)))
	binary.LittleEndian.PutUint32(head[10:], 14+size+4*used)
	img, err := bmp.Decode(bytes.NewReader(append(head, b...)))
	if err != nil {
		return nil
	}
	return img
}

// plainDIB reads blue, green, red (and an unused byte), as screenshots have them; the decoder of x/image refuses masks.
func plainDIB(b []byte, head, bits int, kind uint32) image.Image {
	w, h := int(int32(binary.LittleEndian.Uint32(b[4:]))), int(int32(binary.LittleEndian.Uint32(b[8:])))
	if kind == 3 && head == 40 { // three masks follow the header
		head += 12
	}
	up := h > 0
	if !up {
		h = -h
	}
	step := bits / 8
	line := (w*step + 3) / 4 * 4
	if w <= 0 || h <= 0 || w > 1<<15 || h > 1<<15 || kind != 0 && kind != 3 || head+line*h > len(b) {
		return nil
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		row := b[head+y*line:]
		if up {
			row = b[head+(h-1-y)*line:]
		}
		for x := range w {
			o := img.PixOffset(x, y)
			img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = row[x*step+2], row[x*step+1], row[x*step], 255
		}
	}
	return img
}

func dropNames(h uintptr) (out []string) {
	n, _, _ := dragQueryFile.Call(h, 0xffffffff, 0, 0)
	for i := range min(n, 100) {
		l, _, _ := dragQueryFile.Call(h, i, 0, 0)
		b := make([]uint16, l+1)
		dragQueryFile.Call(h, i, uintptr(unsafe.Pointer(&b[0])), l+1)
		out = append(out, syscall.UTF16ToString(b))
	}
	return
}

var drops struct {
	sync.Mutex
	old  map[uintptr]uintptr // window → its own handler
	take func(paths []string, x, y int)
	call uintptr

	leave func() bool // may the window close?
}

// acceptDrops makes the window take files; everything else goes on to Gio. Windows answers these calls on the thread of
// the window, so no lock may be held during them.
func acceptDrops(hwnd uintptr, take func(paths []string, x, y int), leave func() bool) {
	const handler = ^uintptr(3) // GWLP_WNDPROC (-4)
	drops.Lock()
	if drops.old == nil {
		drops.old = map[uintptr]uintptr{}
		drops.call = syscall.NewCallback(windowMessage)
	}
	drops.take, drops.leave = take, leave
	_, done := drops.old[hwnd]
	drops.Unlock()
	if done {
		return
	}
	old, _, _ := getWindowLong.Call(hwnd, handler)
	drops.Lock()
	drops.old[hwnd] = old
	drops.Unlock()
	setWindowLong.Call(hwnd, handler, drops.call)
	dragAcceptFiles.Call(hwnd, 1)
}

func windowMessage(hwnd, msg, w, l uintptr) uintptr {
	drops.Lock()
	old, take, leave := drops.old[hwnd], drops.take, drops.leave
	drops.Unlock()
	if msg == wmClose && !leave() {
		return 0
	}
	if msg == wmDropFiles {
		var at [2]int32
		dragQueryPoint.Call(w, uintptr(unsafe.Pointer(&at)))
		names := dropNames(w)
		dragFinish.Call(w)
		take(names, int(at[0]), int(at[1]))
		return 0
	}
	r, _, _ := callWindowProc.Call(old, hwnd, msg, w, l)
	return r
}

type openFileName struct {
	size        uint32
	owner, inst uintptr
	filter      *uint16
	custom      *uint16
	maxCustom   uint32
	filterIndex uint32
	file        *uint16
	maxFile     uint32
	title       *uint16
	maxTitle    uint32
	dir         *uint16
	caption     *uint16
	flags       uint32
	offset, ext uint16
	defExt      *uint16
	data, hook  uintptr
	template    *uint16
	reserved    uintptr
	reserved2   uint32
	flagsEx     uint32
}

// openOne lets the user choose one file; empty when cancelled.
func openOne(owner uintptr, title, kind, ext string) string {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	coInitialize.Call(0, 2)
	defer coUninitialize.Call()
	filter := utf16.Encode([]rune(kind + "\x00*." + ext + "\x00\x00"))
	caption, _ := syscall.UTF16PtrFromString(title)
	buf := make([]uint16, 1<<12)
	f := openFileName{owner: owner, filter: &filter[0], file: &buf[0], maxFile: uint32(len(buf)), caption: caption,
		flags: 0x80000 | 0x1000 | 0x8 | 0x4} // explorer, must exist, keep the folder, no "read-only"
	f.size = uint32(unsafe.Sizeof(f))
	if ok, _, _ := getOpenFileName.Call(uintptr(unsafe.Pointer(&f))); ok == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

// openDialog lets the user choose pictures and models; empty when cancelled.
func openDialog(owner uintptr) (out []string) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	coInitialize.Call(0, 2)
	defer coUninitialize.Call()
	filter := utf16.Encode([]rune(tr("Picture and 3D model")))
	title, _ := syscall.UTF16PtrFromString(tr("Add a picture or a 3D model to the board"))
	buf := make([]uint16, 1<<15)
	f := openFileName{owner: owner, filter: &filter[0], file: &buf[0], maxFile: uint32(len(buf)), caption: title,
		flags: 0x80000 | 0x200 | 0x1000 | 0x8 | 0x4} // explorer, several, must exist, keep the folder, no "read-only"
	f.size = uint32(unsafe.Sizeof(f))
	if ok, _, _ := getOpenFileName.Call(uintptr(unsafe.Pointer(&f))); ok == 0 {
		return nil
	}
	var parts []string // one full path, or the folder and then the names
	for i := 0; i < len(buf) && buf[i] != 0; {
		s := syscall.UTF16ToString(buf[i:])
		parts = append(parts, s)
		i += len(utf16.Encode([]rune(s))) + 1
	}
	if len(parts) < 2 {
		return parts
	}
	for _, n := range parts[1:] {
		out = append(out, strings.TrimSuffix(parts[0], `\`)+`\`+n)
	}
	return
}
