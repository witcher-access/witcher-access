// One copy only, and starting the game (0.5, S2 build 522).
package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const mutexName = `Local\WitcherAccessSpeech`

// held stays open for as long as the helper runs; Windows frees it when the
// helper closes
var held windows.Handle

// firstCopy: true when no other copy of the helper is running. The lock is
// a named mutex in this Windows session. If Windows can't make it at all,
// the helper carries on (two copies are better than none).
func firstCopy() (bool, error) {
	h, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(mutexName))
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if h != 0 {
			windows.CloseHandle(h)
		}
		return false, nil
	}
	if h == 0 {
		return true, err
	}
	held = h
	return true, nil
}

// hasArg: was the helper started with -name (or --name, /name)?
func hasArg(name string) bool {
	for _, a := range os.Args[1:] {
		if strings.EqualFold(strings.TrimLeft(a, "-/"), name) {
			return true
		}
	}
	return false
}

// gameExePath: the game's witcher3.exe. The ini's game= first; else the
// helper sits in the game's folder (<game>\WitcherAccessSpeech\), so
// <game>\bin\x64_dx12\witcher3.exe.
func gameExePath(cfg config) (string, bool) {
	var tries []string
	if cfg.game != "" {
		g := cfg.game
		if !strings.EqualFold(filepath.Ext(g), ".exe") {
			g = filepath.Join(g, "bin", "x64_dx12", gameExe)
		}
		tries = append(tries, g)
	}
	tries = append(tries, filepath.Join(filepath.Dir(exeDir()), "bin", "x64_dx12", gameExe))
	for _, p := range tries {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p, true
		}
	}
	return tries[len(tries)-1], false
}

// startGame starts witcher3.exe -debugscripts (the scripts write their log,
// and so the speech, only with -debugscripts). Returns its process id.
func startGame(exe string) (uint32, error) {
	cmd := exec.Command(exe, "-debugscripts")
	cmd.Dir = filepath.Dir(exe)
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := uint32(cmd.Process.Pid)
	cmd.Process.Release()
	return pid, nil
}

// startInstaller (598): the installed updater (the game's
// WitcherAccessSpeech\Update Witcher Access.exe) with -update -zip <zip>
// -game <game folder>, or where there is none, the update's own "Install
// Witcher Access.exe" -update -game <game folder>; in a console of its own
// (the helper closes as soon as it has started; the installer waits for
// that before copying)
func startInstaller(exe string, args []string) error {
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE}
	if err := cmd.Start(); err != nil {
		return err
	}
	cmd.Process.Release()
	return nil
}

// gameEnd (598): how the game ended, from its exit code. The handle is
// opened while the game runs (Windows keeps the code for as long as a
// handle is open), and read once it has gone.
type gameEnd struct {
	h   windows.Handle
	pid uint32
}

// look: pid is the game's process now (0: not running). ended: the game
// watched before has gone, with its exit code; ok: the code could be read.
func (g *gameEnd) look(pid uint32) (code uint32, ok, ended bool) {
	if pid == g.pid {
		return 0, false, false
	}
	if g.h != 0 {
		ended = pid == 0 || pid != g.pid
		ok = windows.GetExitCodeProcess(g.h, &code) == nil && code != 259 // 259: still running
		windows.CloseHandle(g.h)
		g.h = 0
	}
	g.pid = pid
	if pid != 0 {
		if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid); err == nil {
			g.h = h
		}
	}
	return code, ok, ended
}

// gamePid: the running witcher3.exe's process id (0 = not running)
func gamePid() uint32 {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), gameExe) {
			return e.ProcessID
		}
	}
	return 0
}
