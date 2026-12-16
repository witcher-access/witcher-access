// Audio description (572): the engine (ad.go) runs on a thread of its own,
// with COM started for the audio sessions, so the clip's fades and the game's
// level move every 20 ms whatever the speech is doing. The main loop hands it
// the log's lines and writes its notes to speechqueue.txt.
package main

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"
)

type adMsg struct {
	kind, arg string
	done      chan struct{} // "quit": closed once the game's level is back
}

type adRunner struct {
	cmds   chan adMsg
	notes  chan string
	says   chan string   // spoken by the main loop
	exited chan struct{} // closed when the thread has ended
	dead   atomic.Bool   // stopped by a second fault: lines are dropped
	clipOn atomic.Bool   // 992: an AD clip is playing (a character's clip waits)
	quit   sync.Once
}

// startAD: dir is the clips' folder, stateFile adlevel.txt
func startAD(dir, stateFile string) *adRunner {
	return startADWith(func(r *adRunner) *adEngine {
		return newADEngine(&waveOut{}, &gameMixer{}, adFile{stateFile}, dir, r.note, r.say)
	})
}

// startADWith: the runner with its engine made by mk (fakes in the tests)
func startADWith(mk func(r *adRunner) *adEngine) *adRunner {
	r := &adRunner{cmds: make(chan adMsg, 64), notes: make(chan string, 256), says: make(chan string, 4),
		exited: make(chan struct{})}
	ready := make(chan struct{})
	go r.run(mk, ready)
	<-ready
	return r
}

func (r *adRunner) note(s string) {
	select {
	case r.notes <- s:
	default: // the main loop is behind: dropped rather than held up
	}
}

func (r *adRunner) say(s string) {
	select {
	case r.says <- s:
	default:
	}
}

// run: the engine; after a fault the game's level goes back and the engine
// starts once more; a second fault ends it, and audio description is off
// until the helper starts again
func (r *adRunner) run(mk func(r *adRunner) *adEngine, ready chan struct{}) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(r.exited)
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil {
		r.note("ad: COM didn't start on the audio description's thread: " + err.Error())
	}
	for life := 1; ; life++ {
		e := mk(r)
		if life == 1 {
			close(ready)
		}
		fault := r.serve(e)
		if fault == nil {
			return // quit
		}
		r.note(fmt.Sprintf("ad: stopped by a fault (%v)", fault))
		func() {
			defer func() { recover() }()
			e.shutdown("after the fault")
		}()
		if life >= 2 {
			r.dead.Store(true)
			r.note("ad: a second fault: audio description is off until the helper starts again")
			return
		}
		r.note("ad: starting again after the fault")
	}
}

// serve: lines and ticks until "quit" (nil) or a fault (what it was)
func (r *adRunner) serve(e *adEngine) (fault any) {
	defer func() {
		if p := recover(); p != nil {
			fault = p
		}
	}()
	t := time.NewTicker(20 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case m := <-r.cmds:
			if m.kind == "quit" {
				e.shutdown("the helper is closing")
				close(m.done)
				return nil
			}
			e.cmd(m.kind, m.arg, time.Now())
		case <-t.C:
			e.tick(time.Now())
		}
		r.clipOn.Store(e.clip != "" && !e.paused) // 992
	}
}

// send: a line from the log; never waits
func (r *adRunner) send(kind, arg string) { r.trySend(kind, arg) }

// trySend: as send; false when it was dropped (992: the cast tries again).
// A dead engine counts as sent: there is nothing to dip.
func (r *adRunner) trySend(kind, arg string) bool {
	if r.dead.Load() {
		return true
	}
	select {
	case r.cmds <- adMsg{kind: kind, arg: arg}:
		return true
	default:
		r.note("ad: too many lines at once, one dropped: " + kind + " " + arg)
		return false
	}
}

// 992: the character voices' dip (cast.go) and whether an AD clip plays.
// The dip goes through the AD's own engine, so one owner sets the game's
// level and the AD always wins (ad.go, castDown).
func (r *adRunner) castDown() bool { return r.trySend("castdown", "") }
func (r *adRunner) castUp() bool   { return r.trySend("castup", "") }
func (r *adRunner) adBusy() bool {
	return r != nil && !r.dead.Load() && r.clipOn.Load()
}

// close: the clip off and the game's level back, waiting up to wait; at once
// when the thread has already ended
func (r *adRunner) close(wait time.Duration) {
	r.quit.Do(func() {
		if r.dead.Load() {
			return
		}
		done := make(chan struct{})
		select {
		case r.cmds <- adMsg{kind: "quit", done: done}:
			select {
			case <-done:
			case <-r.exited:
			case <-time.After(wait):
			}
		case <-r.exited:
		case <-time.After(wait):
		}
	})
}

// drain: the engine's notes, for speechqueue.txt, and its spoken lines
// (speak may be nil: then they go to the notes)
func (r *adRunner) drain(write, speak func(string)) {
	for {
		select {
		case s := <-r.notes:
			write(s)
		case s := <-r.says:
			if speak != nil {
				speak(s)
			} else {
				write("ad: not spoken: " + s)
			}
		default:
			return
		}
	}
}

// onConsoleClose: the helper's window closed, Ctrl and C, logging off or
// shutting down: the game's level goes back first. Returning 0 lets Windows
// (and Go) carry on closing.
var procSetConsoleCtrlHandler = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler")

func onConsoleClose(f func()) {
	cb := windows.NewCallback(func(ctrlType uint32) uintptr {
		f()
		return 0
	})
	procSetConsoleCtrlHandler.Call(cb, 1)
}
