package main

// voice.go: reads text aloud with a voice of the user's language that is installed in Windows (SAPI). Nothing leaves the
// computer: only local voices are listed in the registry. Without such a voice the button says how to add one.

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var coCreateInstance = ole32.NewProc("CoCreateInstance")

type guid struct {
	a    uint32
	b, c uint16
	d    [8]byte
}

var (
	classVoice = guid{0x96749377, 0x3391, 0x11D2, [8]byte{0x9E, 0xE3, 0x00, 0xC0, 0x4F, 0x79, 0x73, 0x96}}
	asVoice    = guid{0x6C44DF74, 0x72B9, 0x4992, [8]byte{0xA1, 0xEC, 0xEF, 0x99, 0x6E, 0x04, 0x22, 0xD4}}
	classToken = guid{0xEF411752, 0x3736, 0x4CB4, [8]byte{0x9C, 0x8C, 0x8E, 0xF4, 0xCC, 0xB5, 0x8E, 0xFE}}
	asToken    = guid{0x14056589, 0xE16C, 0x11D2, [8]byte{0xBB, 0x90, 0x00, 0xC0, 0x4F, 0x8E, 0xE6, 0xC0}}
)

// places of the calls we need in the tables of the two interfaces (sapi.h)
const (
	comRelease     = 2
	tokenSetID     = 15
	voiceSetVoice  = 18
	voiceSpeak     = 20
	voiceSetVolume = 30
	voiceWait      = 32
)

type comObject struct{ table *[40]uintptr }

func (o *comObject) call(n int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(o.table[n], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return r
}

func newCOM(class, as *guid) *comObject {
	var o *comObject
	if r, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(class)), 0, 23, uintptr(unsafe.Pointer(as)), uintptr(unsafe.Pointer(&o))); int32(r) < 0 {
		return nil
	}
	return o
}

// voiceNamed finds an installed voice; language as in the names of the voices: trtr, enus.
func voiceNamed(language string) string {
	for _, path := range []string{`SOFTWARE\Microsoft\Speech_OneCore\Voices\Tokens`, `SOFTWARE\Microsoft\Speech\Voices\Tokens`} {
		p, _ := syscall.UTF16PtrFromString(path)
		var k syscall.Handle
		if syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, p, 0, syscall.KEY_READ, &k) != nil {
			continue
		}
		for i := uint32(0); ; i++ {
			b := make([]uint16, 256)
			n := uint32(len(b))
			if syscall.RegEnumKeyEx(k, i, &b[0], &n, nil, nil, nil, nil) != nil {
				break
			}
			name := syscall.UTF16ToString(b[:n])
			if strings.Contains(strings.ToLower(strings.ReplaceAll(name, "-", "")), language) {
				_ = syscall.RegCloseKey(k)
				return `HKEY_LOCAL_MACHINE\` + path + `\` + name
			}
		}
		_ = syscall.RegCloseKey(k)
	}
	return ""
}

type voice struct {
	mu     sync.Mutex
	looked bool
	id     string
	turn   int // of what is being said; another number: be silent
	volume uintptr
}

// forget looks for a voice again: the language changed.
func (v *voice) forget() {
	v.mu.Lock()
	v.looked = false
	v.mu.Unlock()
}

// ready tells whether there is a voice for the language.
func (v *voice) ready() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.looked {
		v.looked, v.id, v.volume = true, "", 100
		names := []string{"enus", "engb", "_en"}
		if inTurkish() {
			names = []string{"trtr"}
		}
		for _, name := range names {
			if v.id = voiceNamed(name); v.id != "" {
				break
			}
		}
	}
	return v.id != ""
}

func (v *voice) stop() {
	v.mu.Lock()
	v.turn++
	v.mu.Unlock()
}

func (v *voice) current(turn int) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.turn == turn
}

// say speaks in the background; done runs when the text was read to its end or could not be read (a computer without a sound
// device), not when it was stopped.
func (v *voice) say(text string, done func(spoken bool)) {
	v.mu.Lock()
	v.turn++
	turn, id, volume := v.turn, v.id, v.volume
	v.mu.Unlock()
	go func() {
		err := speakText(id, text, volume, func() bool { return v.current(turn) })
		if v.current(turn) {
			done(err == nil)
		}
	}()
}

func speakText(id, text string, volume uintptr, goOn func() bool) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	coInitialize.Call(0, 0)
	defer coUninitialize.Call()
	speaker := newCOM(&classVoice, &asVoice)
	token := newCOM(&classToken, &asToken)
	if speaker == nil || token == nil {
		return errors.New("no speech in this Windows")
	}
	defer speaker.call(comRelease)
	defer token.call(comRelease)
	name, err := syscall.UTF16PtrFromString(id)
	words, err2 := syscall.UTF16PtrFromString(text)
	if err := errors.Join(err, err2); err != nil {
		return err
	}
	if r := token.call(tokenSetID, 0, uintptr(unsafe.Pointer(name)), 0); int32(r) < 0 {
		return fmt.Errorf("no such voice: %#x", uint32(r))
	}
	if r := speaker.call(voiceSetVoice, uintptr(unsafe.Pointer(token))); int32(r) < 0 {
		return fmt.Errorf("the voice cannot be used: %#x", uint32(r))
	}
	speaker.call(voiceSetVolume, volume)
	const async, purge, plain = 1, 2, 16
	if r := speaker.call(voiceSpeak, uintptr(unsafe.Pointer(words)), async|plain, 0); int32(r) < 0 {
		return fmt.Errorf("it cannot speak: %#x", uint32(r))
	}
	for speaker.call(voiceWait, 60) == 1 { // still speaking
		if !goOn() {
			speaker.call(voiceSpeak, 0, async|purge, 0)
			return nil
		}
	}
	runtime.KeepAlive(name)
	runtime.KeepAlive(words)
	return nil
}
