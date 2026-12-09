// Windows bits (0.4): is the game running, is its window in front, the
// history key, and the pointer trial (P104).
package main

import (
	"path/filepath"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const gameExe = "witcher3.exe"

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	procGetAsyncKeyState = user32.NewProc("GetAsyncKeyState")
	procGetClientRect    = user32.NewProc("GetClientRect")
	procClientToScreen   = user32.NewProc("ClientToScreen")
	procSetCursorPos     = user32.NewProc("SetCursorPos")
)

// gameRunning: is The Witcher 3 running? ok is false when Windows couldn't
// say.
func gameRunning() (running, ok bool) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, false
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), gameExe) {
			return true, true
		}
	}
	return false, true
}

// front remembers whether the window in front is the game's (asked again
// only when another window comes to the front)
type front struct {
	hwnd windows.HWND
	game bool
}

func (f *front) gameWindow() (windows.HWND, bool) {
	h := windows.GetForegroundWindow()
	if h == 0 {
		return 0, false
	}
	if h != f.hwnd {
		f.hwnd, f.game = h, false
		var pid uint32
		windows.GetWindowThreadProcessId(h, &pid)
		if pid != 0 {
			if p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid); err == nil {
				buf := make([]uint16, 1024)
				n := uint32(len(buf))
				if windows.QueryFullProcessImageName(p, 0, &buf[0], &n) == nil {
					f.game = strings.EqualFold(filepath.Base(windows.UTF16ToString(buf[:n])), gameExe)
				}
				windows.CloseHandle(p)
			}
		}
	}
	return h, f.game
}

// ---------------------------------------------------------------- the history key

// parseKey reads a key name from the ini: F1 to F24, Pause or ScrollLock.
// Blank, "off" or "none" is no key (vk 0).
func parseKey(name string) (vk int, ok bool) {
	n := strings.ToLower(strings.TrimSpace(name))
	switch n {
	case "", "off", "none", "0":
		return 0, true
	case "pause":
		return 0x13, true
	case "scrolllock", "scroll lock":
		return 0x91, true
	}
	if len(n) >= 2 && n[0] == 'f' {
		if k, err := strconv.Atoi(n[1:]); err == nil && k >= 1 && k <= 24 {
			return 0x70 + k - 1, true
		}
	}
	return 0, false
}

// hotkey watches one key without taking it from the game: it is asked every
// 50 ms whether it is down, or was pressed since the last look (a quick tap)
type hotkey struct {
	vk  int
	was bool
}

func keyState(vk int) uint16 {
	r, _, _ := procGetAsyncKeyState.Call(uintptr(vk))
	return uint16(r)
}

// pressed: has the key gone down since the last look? (Asked every loop,
// wherever the player is, so a press made in another program isn't kept for
// later.)
func (k *hotkey) pressed() bool {
	if k.vk == 0 {
		return false
	}
	r := keyState(k.vk)
	down := r&0x8000 != 0
	tapped := r&1 != 0
	p := !k.was && (down || tapped)
	k.was = down
	return p
}

func shiftDown() bool {
	return keyState(0x10)&0x8000 != 0
}

// ---------------------------------------------------------------- the pointer (P104)

// parsePointer reads "x y" (or "x,y"): fractions of the game window's width
// and height from its top left corner, 0 to 1
func parsePointer(arg string) (fx, fy float64, ok bool) {
	f := strings.FieldsFunc(arg, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' })
	if len(f) != 2 {
		return 0, 0, false
	}
	x, err1 := strconv.ParseFloat(f[0], 64)
	y, err2 := strconv.ParseFloat(f[1], 64)
	if err1 != nil || err2 != nil || x < 0 || x > 1 || y < 0 || y > 1 {
		return 0, 0, false
	}
	return x, y, true
}

// movePointer puts the Windows pointer at that place in the window
func movePointer(h windows.HWND, fx, fy float64) (x, y int32, ok bool) {
	var r struct{ l, t, r, b int32 }
	if ret, _, _ := procGetClientRect.Call(uintptr(h), uintptr(unsafe.Pointer(&r))); ret == 0 {
		return 0, 0, false
	}
	p := struct{ x, y int32 }{int32(fx * float64(r.r-r.l)), int32(fy * float64(r.b-r.t))}
	if ret, _, _ := procClientToScreen.Call(uintptr(h), uintptr(unsafe.Pointer(&p))); ret == 0 {
		return 0, 0, false
	}
	if ret, _, _ := procSetCursorPos.Call(uintptr(p.x), uintptr(p.y)); ret == 0 {
		return 0, 0, false
	}
	return p.x, p.y, true
}
