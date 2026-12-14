package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestModSwitchedOff(t *testing.T) {
	wide := ""
	for _, r := range "[modwitcheraccess]\r\nEnabled=false" {
		wide += string(r) + "\x00"
	}
	for _, c := range []struct {
		data string
		want bool
	}{
		{"", false},
		{"[modwitcheraccess]\r\nEnabled=false\r\n", true},
		{"[modWitcherAccess]\r\n enabled = FALSE \r\n", true},
		{"[modwitcheraccess]\r\nEnabled=true\r\n", false},
		{"[modwitcheraccess]\r\nPriority=1\r\nEnabled=0\r\n", true},
		{"[modother]\r\nEnabled=false\r\n[modwitcheraccess]\r\nEnabled=true\r\n", false},
		{"[modwitcheraccess]\r\n[modother]\r\nEnabled=false\r\n", false},
		{"[modwitcheraccesspics]\r\nEnabled=false\r\n", false},
		{"\xef\xbb\xbf[modwitcheraccess]\nEnabled=false", true},
		{"\xff\xfe" + wide, true},
	} {
		if got := modSwitchedOff([]byte(c.data)); got != c.want {
			t.Errorf("%q: %v", c.data, got)
		}
	}
}

// 589: the pictures or the expansions' add-on off, the scripts on
func TestModPartOff(t *testing.T) {
	for _, c := range []struct {
		data string
		want bool
	}{
		{"", false},
		{"[modwitcheraccesspics]\r\nEnabled=false\r\n", true},
		{"[modWitcherAccessExpansions]\r\nEnabled=0\r\n", true},
		{"[modwitcheraccess]\r\nEnabled=true\r\n[modwitcheraccessexpansions]\r\nEnabled=false\r\n", true},
		{"[modwitcheraccesspics]\r\nEnabled=true\r\n[modwitcheraccessexpansions]\r\nEnabled=true\r\n", false},
		// the scripts off: the stronger line (modSwitchedOff) is said instead
		{"[modwitcheraccess]\r\nEnabled=false\r\n[modwitcheraccesspics]\r\nEnabled=false\r\n", false},
		{"[modother]\r\nEnabled=false\r\n", false},
	} {
		if got := modPartOff([]byte(c.data)); got != c.want {
			t.Errorf("%q: %v", c.data, got)
		}
	}
}

// bench runs a watch second by second
type bench struct {
	w   modWatch
	now time.Time
	off bool
}

func newBench() *bench { return &bench{now: time.Unix(1_000_000, 0)} }

func (b *bench) proc(pid uint32, flag int) {
	b.w.process(pid, func(uint32) int { return flag }, b.now)
}

// run: seconds go by; the lines said
func (b *bench) run(sec int, front bool) (said []string) {
	for i := 0; i < sec*4; i++ {
		b.now = b.now.Add(250 * time.Millisecond)
		if s := b.w.check(b.now, front, func() bool { return b.off }); s != "" {
			said = append(said, s)
		}
	}
	return
}

func want(t *testing.T, got []string, w ...string) {
	t.Helper()
	if strings.Join(got, "|") != strings.Join(w, "|") {
		t.Fatalf("said %q, wanted %q", got, w)
	}
}

// the failed start of 29 November 2026
func TestFailedLoad(t *testing.T) {
	b := newBench()
	b.proc(0, 0)
	b.proc(7, flagThere)
	want(t, b.run(8, true))
	b.w.session(b.now)
	b.w.line("[Script] Debugging scripts for 5.0.1145604")
	b.w.line("[asd] RAND 1")
	b.w.line("[MOVIES] OnVideoStarted")
	want(t, b.run(19, true))
	want(t, b.run(60, true), sayNotLoaded)
	want(t, b.run(600, true))
	// the next start: it's switched off now
	b.off = true
	b.proc(0, 0)
	b.run(5, false)
	b.proc(8, flagThere)
	b.w.session(b.now)
	b.w.line("[MOVIES] OnVideoStarted")
	want(t, b.run(60, true), sayLoadedOff)
	// told at the start: not told twice
	b.proc(0, 0)
	b.proc(9, flagThere)
	b.w.offSaid = true
	b.w.session(b.now)
	b.w.line("[MOVIES] OnVideoStarted")
	want(t, b.run(60, true))
}

func TestHealthy(t *testing.T) {
	b := newBench()
	b.proc(0, 0)
	b.proc(7, flagThere)
	want(t, b.run(200, true)) // a slow compile
	b.w.session(b.now)
	b.w.line("[Script] Debugging scripts for 5.0.1145604")
	b.w.line("[asd] RAND 1")
	want(t, b.run(100, true)) // a slow PC
	b.w.line("[WAHover] frames 1, game ticks 2, screen StartupMoviesMenu")
	b.w.line("[MOVIES] OnVideoStarted")
	want(t, b.run(3600, true))
}

func TestNoMovies(t *testing.T) {
	b := newBench()
	b.proc(0, 0)
	b.proc(7, flagThere)
	b.w.session(b.now)
	b.w.line("[Script] Debugging scripts for 5.0.1145604")
	want(t, b.run(118, true))
	want(t, b.run(5, true), sayNotLoaded)
}

// away from the game, or the PC asleep: nothing
func TestAwayAndAsleep(t *testing.T) {
	b := newBench()
	b.proc(0, 0)
	b.proc(7, flagThere)
	b.w.session(b.now)
	b.w.line("[MOVIES] OnVideoStarted")
	want(t, b.run(600, false))
	b.now = b.now.Add(8 * time.Hour)
	want(t, b.run(10, true))
}

func TestNoFlag(t *testing.T) {
	b := newBench()
	b.w.old("[WASpeech] an older session")
	b.proc(0, 0)
	b.proc(7, flagMissing)
	want(t, b.run(18, true))
	want(t, b.run(60, true), sayNoFlag)
	// the game is already running when the helper starts, whichever comes first:
	// the look at the running programs, or the old log's lines
	for _, oldFirst := range []bool{true, false} {
		b = newBench()
		if oldFirst {
			b.w.old("[WASpeech] an older session")
		}
		b.proc(7, flagMissing)
		if !oldFirst {
			b.w.old("[WASpeech] an older session")
		}
		want(t, b.run(18, true))
		want(t, b.run(60, true), sayNoFlag)
	}
	// Steam starts it again, with the flag lost
	b = newBench()
	b.proc(0, 0)
	b.proc(7, flagThere)
	b.run(3, true)
	b.proc(8, flagMissing)
	want(t, b.run(60, true), sayNoFlag)
}

func TestNothingWritten(t *testing.T) {
	for _, f := range []int{flagUnknown, flagThere} {
		b := newBench()
		b.proc(0, 0)
		b.proc(7, f)
		want(t, b.run(298, true))
		want(t, b.run(600, true), sayNothing)
	}
}

// the helper started in the middle of a game that speaks
func TestHelperLate(t *testing.T) {
	b := newBench()
	b.w.old("[WASpeech] Main menu")
	b.proc(7, flagThere)
	want(t, b.run(3600, true))
	// ... but its own start of the game isn't taken in by the old log
	b = newBench()
	b.w.old("[WASpeech] Main menu")
	b.w.helperStarted()
	b.proc(7, flagThere)
	b.w.session(b.now)
	b.w.line("[MOVIES] OnVideoStarted")
	want(t, b.run(60, true), sayNotLoaded)
	// the game runs and its log has no mod line: no 5 minutes' wait
	for _, oldFirst := range []bool{true, false} {
		b = newBench()
		if !oldFirst {
			b.proc(7, flagThere)
		}
		b.w.old("[Script] Debugging scripts for 5.0.1145604")
		b.w.old("[MOVIES] OnVideoStarted")
		b.w.old("")
		if oldFirst {
			b.proc(7, flagThere)
		}
		want(t, b.run(118, true))
		want(t, b.run(600, true), sayNotLoaded)
	}
	// that log is the game's before this one
	b = newBench()
	b.w.old("[Script] Debugging scripts for 5.0.1145604")
	b.proc(0, 0)
	b.proc(7, flagThere)
	want(t, b.run(250, true))
	b.w.session(b.now)
	b.w.line("[WAHover] frames 1")
	want(t, b.run(600, true))
	// no game at all
	b = newBench()
	b.w.old("[Script] x")
	b.proc(0, 0)
	want(t, b.run(3600, true))
}

// the log seen starting just before the process: kept
func TestLogFirst(t *testing.T) {
	b := newBench()
	b.proc(0, 0)
	b.w.session(b.now)
	b.w.line("[WAHover] frames 1")
	b.now = b.now.Add(time.Second)
	b.proc(7, flagThere)
	want(t, b.run(3600, true))
}

func TestStartFlag(t *testing.T) {
	if f := flagIn(`"C:\x\witcher3.exe" -debugscripts`); f != flagThere {
		t.Error(f)
	}
	if f := flagIn(`"C:\x\witcher3.exe" -net`); f != flagMissing {
		t.Error(f)
	}
	if f := flagIn(" "); f != flagUnknown {
		t.Error(f)
	}
	// a real process: this test, which has no such argument
	if f := startFlag(uint32(os.Getpid())); f != flagMissing {
		t.Error("this test's own command line wasn't read:", f)
	}
	if f := startFlag(0); f != flagUnknown {
		t.Error(f)
	}
}
