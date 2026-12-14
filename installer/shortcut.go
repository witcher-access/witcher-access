// The desktop shortcut and asking Windows for permission (elevation).
package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"

	ole "github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	"golang.org/x/sys/windows"
)

// makeShortcut writes a .lnk through Windows' own shell object
func makeShortcut(lnk, target, args, workDir, icon, desc string) error {
	unk, err := oleutil.CreateObject("WScript.Shell")
	if err != nil {
		return err
	}
	defer unk.Release()
	sh, err := unk.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return err
	}
	defer sh.Release()
	v, err := oleutil.CallMethod(sh, "CreateShortcut", lnk)
	if err != nil {
		return err
	}
	sc := v.ToIDispatch()
	defer sc.Release()
	for _, p := range []struct {
		name string
		val  interface{}
	}{
		{"TargetPath", target}, {"Arguments", args}, {"WorkingDirectory", workDir},
		{"IconLocation", icon}, {"Description", desc}, {"WindowStyle", 1},
	} {
		if _, err := oleutil.PutProperty(sc, p.name, p.val); err != nil {
			return err
		}
	}
	_, err = oleutil.CallMethod(sc, "Save")
	return err
}

// shortcutTarget reads a .lnk's target and arguments (for the tests and the
// report)
func shortcutTarget(lnk string) (target, args, workDir string, err error) {
	unk, err := oleutil.CreateObject("WScript.Shell")
	if err != nil {
		return
	}
	defer unk.Release()
	sh, err := unk.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return
	}
	defer sh.Release()
	v, err := oleutil.CallMethod(sh, "CreateShortcut", lnk)
	if err != nil {
		return
	}
	sc := v.ToIDispatch()
	defer sc.Release()
	get := func(n string) string {
		if r, e := oleutil.GetProperty(sc, n); e == nil {
			return r.ToString()
		}
		return ""
	}
	return get("TargetPath"), get("Arguments"), get("WorkingDirectory"), nil
}

func isAdmin() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// shellExecuteInfo is Windows' SHELLEXECUTEINFOW (112 bytes on 64-bit)
type shellExecuteInfo struct {
	size        uint32
	mask        uint32
	hwnd        windows.Handle
	verb        *uint16
	file        *uint16
	params      *uint16
	dir         *uint16
	show        int32
	instApp     windows.Handle
	idList      uintptr
	class       *uint16
	keyClass    windows.Handle
	hotKey      uint32
	iconMonitor windows.Handle
	process     windows.Handle
}

const (
	seeMaskNoCloseProcess = 0x40
	seeMaskNoAsync        = 0x100
)

var procShellExecuteEx = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

// relaunchElevated starts this installer again with Windows' permission
// (the "Yes" box: Alt and Y), passing the folders found so far so the new
// copy doesn't look again (an administrator's Documents may differ), and
// waits for it: its exit code says what is left for this window (userPart)
func relaunchElevated(args []string) (int, error) {
	exe, err := os.Executable()
	if err != nil {
		return 0, err
	}
	var q []string
	for _, a := range args {
		q = append(q, syscall.EscapeArg(a))
	}
	cwd, _ := os.Getwd()
	sei := shellExecuteInfo{
		mask:   seeMaskNoCloseProcess | seeMaskNoAsync,
		verb:   windows.StringToUTF16Ptr("runas"),
		file:   windows.StringToUTF16Ptr(exe),
		params: windows.StringToUTF16Ptr(strings.Join(q, " ")),
		dir:    windows.StringToUTF16Ptr(cwd),
		show:   windows.SW_SHOWNORMAL,
	}
	sei.size = uint32(unsafe.Sizeof(sei))
	if r, _, e := procShellExecuteEx.Call(uintptr(unsafe.Pointer(&sei))); r == 0 {
		return 0, e
	}
	if sei.process == 0 {
		// maybe started, but nothing to wait for: never asked again (that
		// could start a second copy); the caller says so (lostCopy)
		return 0, fmt.Errorf("%w: Windows gave no process", errLostCopy)
	}
	defer windows.CloseHandle(sei.process)
	if ev, err := windows.WaitForSingleObject(sei.process, windows.INFINITE); err != nil || ev != windows.WAIT_OBJECT_0 {
		return 0, fmt.Errorf("%w: the wait ended (%d, %v)", errLostCopy, ev, err)
	}
	var code uint32
	if err := windows.GetExitCodeProcess(sei.process, &code); err != nil {
		return 0, fmt.Errorf("%w: no exit code: %v", errLostCopy, err)
	}
	return int(code), nil
}

// errLostCopy: the copy with Windows' permission was started (or may have
// been), but this window can't follow it: it must not ask again
var errLostCopy = errors.New("the copy with Windows' permission can't be followed")

// frontConsole: this window to the front again, for the keys, once the
// copy with Windows' permission has closed (Windows may refuse; then the
// player presses Alt and Tab)
func frontConsole() {
	if h := getConsoleWindow(); h != 0 {
		procSetForegroundWindow.Call(h)
	}
}

var (
	procGetConsoleWindow    = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleWindow")
	procSetForegroundWindow = windows.NewLazySystemDLL("user32.dll").NewProc("SetForegroundWindow")
)

func getConsoleWindow() uintptr {
	h, _, _ := procGetConsoleWindow.Call()
	return h
}
