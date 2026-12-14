// The self-test (0.4): "WitcherAccessSpeech.exe -selftest", and "go test".
// It feeds lines to the speech queue, the history and the line reader with a
// pretend voice and a pretend clock, and checks what would be said, in what
// order. Nothing is spoken and no file is touched.
package main

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// fakeVoice: a voice that only writes down what it is asked to say
type fakeVoice struct {
	name  string
	done  bool
	said  []string
	stops int
	// 591: the Windows voice's speed and volume as last set
	rate, volume int
}

func (f *fakeVoice) which() string                { return f.name }
func (f *fakeVoice) reader() bool                 { return f.name == "NVDA" || f.name == "JAWS" }
func (f *fakeVoice) say(text string, _ bool)      { f.said = append(f.said, text); f.done = false }
func (f *fakeVoice) stop()                        { f.stops++; f.done = true }
func (f *fakeVoice) stopOld(string)               {}
func (f *fakeVoice) finished() (done, known bool) { return f.done, f.name == "Windows voice" }
func (f *fakeVoice) setRate(n int) bool           { f.rate = n; return true }
func (f *fakeVoice) setVolume(n int) bool         { f.volume = n; return true }

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time       { return c.t }
func (c *fakeClock) wait(d time.Duration) { c.t = c.t.Add(d) }

type rig struct {
	v     *fakeVoice
	c     *fakeClock
	s     *speaker
	notes *bytes.Buffer
}

func newRig(voiceName string, hist int) *rig {
	r := &rig{v: &fakeVoice{name: voiceName}, c: &fakeClock{time.Date(2026, 11, 12, 1, 0, 0, 0, time.UTC)}, notes: &bytes.Buffer{}}
	r.s = newSpeaker(r.v, io.Discard, r.notes, hist)
	r.s.now = r.c.now
	return r
}

// finish: the line being said comes to its end
func (r *rig) finish() {
	if r.v.name == "Windows voice" {
		r.c.wait(200 * time.Millisecond)
		r.v.done = true
	} else {
		r.c.wait(sayTime(r.s.curText) + 10*time.Millisecond)
	}
	r.s.next()
}

func (r *rig) last() string {
	if len(r.v.said) == 0 {
		return ""
	}
	return r.v.said[len(r.v.said)-1]
}

func (r *rig) waiting() []string {
	var w []string
	for _, q := range r.s.queue {
		w = append(w, q.text)
	}
	return w
}

func (r *rig) kept() []string {
	var h []string
	for _, l := range r.s.hist {
		h = append(h, l.text)
	}
	return h
}

type checker struct {
	out   io.Writer
	n     int
	fails int
	part  string
}

func (c *checker) eq(what string, got, want interface{}) {
	c.n++
	g, w := fmt.Sprintf("%#v", got), fmt.Sprintf("%#v", want)
	if g != w {
		c.fails++
		fmt.Fprintf(c.out, "FAIL %s: %s\n  got:  %s\n  want: %s\n", c.part, what, g, w)
	}
}

func (c *checker) yes(what string, ok bool) { c.eq(what, ok, true) }

// all: the values with a space between each
func all(v ...interface{}) string {
	s := make([]string, len(v))
	for i, x := range v {
		s[i] = fmt.Sprintf("%v", x)
	}
	return strings.Join(s, " ")
}

// selfTest runs every check; it returns 0 when all pass
func selfTest(out io.Writer) int {
	c := &checker{out: out}
	queueChecks(c)
	historyChecks(c)
	startChecks(c)
	lineChecks(c)
	settingChecks(c)
	if c.fails > 0 {
		fmt.Fprintf(out, "Self-test: %d of %d checks failed.\n", c.fails, c.n)
		return 1
	}
	fmt.Fprintf(out, "Self-test: all %d checks passed (helper %s).\n", c.n, version)
	return 0
}

func queueChecks(c *checker) {
	c.part = "queue"
	for _, name := range []string{"Windows voice", "NVDA"} {
		r := newRig(name, 10)
		r.s.add("A", 1, true)
		r.s.add("B", 1, true)
		c.eq(name+": a key press cuts off a key press", r.v.said, []string{"A", "B"})
		c.eq(name+": and the voice was stopped", r.v.stops, 1)

		r = newRig(name, 10)
		r.s.add("A", 1, true)
		r.s.add("B", 1, false)
		c.eq(name+": a queued line waits", r.v.said, []string{"A"})
		r.c.wait(50 * time.Millisecond)
		r.s.next()
		c.eq(name+": still waits while A is said", r.v.said, []string{"A"})
		r.finish()
		c.eq(name+": then follows", r.v.said, []string{"A", "B"})
		c.eq(name+": nothing cut", r.v.stops, 0)
	}

	r := newRig("Windows voice", 10)
	r.s.add("A", 1, true)
	r.s.add("G1", 3, true)
	r.s.add("G2", 3, true)
	c.eq("guidance waits behind a key press, only the newest", r.waiting(), []string{"G2"})
	r.c.wait(2100 * time.Millisecond)
	r.s.next()
	c.eq("waiting guidance dropped after 2 s", r.waiting(), []string(nil))
	c.yes("the drop is noted", strings.Contains(r.notes.String(), "dropped, waited 2.1 s: G2"))
	r.finish()
	c.eq("so it is never said", r.v.said, []string{"A"})

	r = newRig("Windows voice", 10)
	r.s.add("A", 1, true)
	r.s.add("E", 2, true)
	c.eq("an event waits behind a key press", r.waiting(), []string{"E"})
	r.s.add("B", 1, true)
	c.eq("a key press cuts in", r.v.said, []string{"A", "B"})
	c.eq("but keeps the waiting event", r.waiting(), []string{"E"})
	r.finish()
	c.eq("which is said next", r.v.said, []string{"A", "B", "E"})

	r = newRig("Windows voice", 10)
	r.s.add("A", 1, true)
	r.s.add("E1", 2, true)
	r.s.add("E2", 2, true)
	r.s.add("E3", 2, true)
	c.eq("at most two events wait", r.waiting(), []string{"E2", "E3"})

	r = newRig("Windows voice", 10)
	r.s.add("A", 1, true)
	r.s.add("E", 2, true)
	r.c.wait(8100 * time.Millisecond)
	r.s.next()
	c.eq("a waiting event is dropped after 8 s", r.waiting(), []string(nil))

	r = newRig("Windows voice", 10)
	r.s.add("G", 3, true)
	r.s.add("E", 2, true)
	c.eq("an event cuts off guidance", r.v.said, []string{"G", "E"})
	r.s.add("G2", 3, true)
	c.eq("guidance doesn't cut off an event", r.v.said, []string{"G", "E"})
	c.eq("it waits", r.waiting(), []string{"G2"})

	r = newRig("Windows voice", 10)
	r.s.add("A", 1, true)
	r.s.add("B", 1, false)
	r.s.add("G", 3, true)
	r.s.add("E", 2, true)
	c.eq("before the clear: B, E and G wait", r.waiting(), []string{"B", "E", "G"})
	r.s.clearWaiting()
	r.s.add("C", 1, false)
	c.eq("[WASpeechC]: what's waiting goes, events stay, C after the line being said", r.waiting(), []string{"C", "E"})
	c.eq("[WASpeechC]: the line being said isn't cut off", r.v.stops, 0)
	r.finish()
	r.finish()
	c.eq("[WASpeechC]: then C, then the event", r.v.said, []string{"A", "C", "E"})
	c.yes("the cleared line is noted", strings.Contains(r.notes.String(), "cleared: B"))
	c.eq("[WASpeechC]: the cleared line leaves the history", r.kept(), []string{"A", "E", "C"})
	c.yes("each line is noted as it starts", strings.Contains(r.notes.String(), "say L1: C\r\n") && strings.Contains(r.notes.String(), "say L2: E\r\n"))
}

func historyChecks(c *checker) {
	c.part = "history"
	r := newRig("Windows voice", 10)
	r.s.history("older")
	c.eq("nothing yet", r.last(), "No speech history yet")
	r.s.add("one", 1, true)
	r.s.add("two", 2, true)
	r.s.add("bend left", 3, true)
	r.s.add("two", 2, true)
	r.s.add("three", 1, false)
	c.eq("keeps levels 1 and 2, not guidance or a repeat", r.kept(), []string{"one", "two", "three"})

	r = newRig("Windows voice", 10)
	for _, t := range []string{"one", "two", "three"} {
		r.s.add(t, 1, true)
	}
	steps := []struct{ cmd, want string }{
		{"older", "three. History 1 of 3"},
		{"older", "two. History 2 of 3"},
		{"older", "one. History 3 of 3"},
		{"older", "Back to the newest. three. History 1 of 3"},
		{"newer", "No newer lines"},
		{"older", "two. History 2 of 3"},
		{"newer", "three. History 1 of 3"},
		{"back", "two. History 2 of 3"},
		{"last", "three. History 1 of 3"},
	}
	for i, st := range steps {
		r.c.wait(time.Second)
		r.s.history(st.cmd)
		c.eq(fmt.Sprintf("press %d (%s)", i+1, st.cmd), r.last(), st.want)
	}
	c.eq("what the history says isn't kept in it", r.kept(), []string{"one", "two", "three"})

	r = newRig("Windows voice", 10)
	for _, t := range []string{"one", "two", "three"} {
		r.s.add(t, 1, true)
	}
	r.s.history("older")
	r.s.history("older")
	r.s.add("four", 2, true)
	r.s.history("older")
	c.eq("a new line doesn't move the place", r.last(), "one. History 4 of 4")

	r = newRig("Windows voice", 10)
	r.s.add("one", 1, true)
	r.s.add("two", 1, true)
	r.s.history("older")
	r.s.history("older")
	r.c.wait(16 * time.Second)
	r.s.history("older")
	c.eq("15 s after the last press it starts again at the newest", r.last(), "two. History 1 of 2")
	r.c.wait(16 * time.Second)
	r.s.history("newer")
	c.eq("newer, after a pause, says the newest", r.last(), "two. History 1 of 2")

	r = newRig("Windows voice", 10)
	for i := 1; i <= 12; i++ {
		r.s.add(fmt.Sprintf("L%d", i), 1, true)
	}
	c.eq("keeps the last 10", len(r.s.hist), 10)
	c.eq("the oldest kept", r.s.hist[0].text, "L3")
	r.s.history("older")
	c.eq("the newest first", r.last(), "L12. History 1 of 10")

	r = newRig("Windows voice", 0)
	r.s.add("one", 1, true)
	r.s.history("older")
	c.eq("history=0: off", r.last(), "The speech history is off")
	c.eq("history=0: nothing kept", len(r.s.hist), 0)

	r = newRig("Windows voice", 10)
	r.s.add("Done.", 1, true)
	r.s.history("older")
	c.eq("a line with its own full stop", r.last(), "Done. History 1 of 1")
	r.s.add("Ready?", 1, true)
	r.s.history("last")
	c.eq("a question", r.last(), "Ready? History 1 of 2")
	n := len(r.v.said)
	r.s.history("sideways")
	c.eq("an unknown command says nothing", len(r.v.said), n)
	c.yes("but is noted", strings.Contains(r.notes.String(), "unknown history command: sideways"))

	r = newRig("Windows voice", 10)
	r.s.add("A long line being said", 1, true)
	r.s.add("E", 2, true)
	r.s.history("older")
	// a line is kept as it arrives, so one cut off or dropped can be heard
	// again: the waiting event is already the newest
	c.eq("a history press cuts in like a key press", r.v.said, []string{"A long line being said", "E. History 1 of 2"})
	c.eq("and keeps the waiting event", r.waiting(), []string{"E"})
}

func startChecks(c *checker) {
	c.part = "the game starting"
	t := time.Date(2026, 11, 12, 1, 0, 0, 0, time.UTC)
	st := &starter{}
	c.eq("running as the helper starts: not said", st.process(true, t), false)
	c.eq("still running", st.process(true, t.Add(time.Second)), false)
	c.eq("closed", st.process(false, t.Add(2*time.Second)), false)
	c.eq("started again: said", st.process(true, t.Add(3*time.Second)), true)
	c.eq("its log restarts 20 s later: not said again", st.logRestarted(t.Add(23*time.Second)), false)
	c.eq("a log restart 4 minutes later: said", st.logRestarted(t.Add(4*time.Minute)), true)

	st = &starter{}
	c.eq("not running as the helper starts", st.process(false, t), false)
	c.eq("then running: said", st.process(true, t.Add(time.Second)), true)

	st = &starter{}
	c.eq("the game never seen (no look at programs): the log restart says it", st.logRestarted(t), true)
	c.eq("and the next restart too", st.logRestarted(t.Add(time.Minute)), true)
}

func lineChecks(c *checker) {
	c.part = "lines"
	var p splitter
	got := p.push("[WASpeech] one\r\n[WASpeechQ] two\r\n[WASpee")
	c.eq("whole lines, without \\r", got, []string{"[WASpeech] one", "[WASpeechQ] two"})
	got = p.push("chE] three\n")
	c.eq("an unfinished line kept for next time", got, []string{"[WASpeechE] three"})

	r := newRig("Windows voice", 10)
	moved := ""
	inFront := true
	cfg := defaultConfig()
	a := &app{sp: r.s, cfg: cfg, con: io.Discard, lastWho: "Windows voice",
		gameWindow: func() (windows.HWND, bool) { return 1, inFront },
		movePointer: func(_ windows.HWND, x, y float64) (int32, int32, bool) {
			moved = fmt.Sprintf("%.2f %.2f", x, y)
			return 0, 0, true
		}}
	a.handle("[WASpeech] Main menu. Continue, 1 of 9")
	a.handle("[WASpeechX] not ours")
	a.handle("WASpeech no brackets")
	a.handle("[WASpeech]")
	a.handle("[Script] something else")
	c.eq("only the mod's lines are said", r.v.said, []string{"Main menu. Continue, 1 of 9"})
	a.handle("[WASpeechQ] New game, 2 of 9")
	r.finish()
	c.eq("[WASpeechQ] after", r.last(), "New game, 2 of 9")
	r.finish()
	a.handle("[WASpeechE] Arrived")
	c.eq("[WASpeechE] said", r.last(), "Arrived")
	a.handle("[WASpeechG] Bend left ahead")
	c.eq("[WASpeechG] waits behind the event", r.waiting(), []string{"Bend left ahead"})
	r.finish()
	c.eq("then said", r.last(), "Bend left ahead")
	a.handle("[WASpeechH] older")
	c.eq("[WASpeechH] older", r.last(), "Arrived. History 1 of 3")
	a.handle("[WASpeechH] older")
	c.eq("[WASpeechH] older again", r.last(), "New game, 2 of 9. History 2 of 3")
	a.handle("[WASpeechQ] one")
	a.handle("[WASpeechQ] two")
	a.handle("[WASpeechC] three")
	c.eq("[WASpeechC] drops what waits, adds its own", r.waiting(), []string{"three"})
	c.eq("the dropped lines leave the history", r.kept(), []string{"Main menu. Continue, 1 of 9", "New game, 2 of 9", "Arrived", "three"})
	a.handle("[WASpeechC]")
	c.eq("bare [WASpeechC] only drops", r.waiting(), []string(nil))

	a.handle("[WAPointer] 0.5 0.25")
	c.eq("pointer=off: the pointer isn't moved", moved, "")
	a.cfg.pointer = true
	a.handle("[WAPointer] 0.5 0.25")
	c.eq("pointer=on: moved", moved, "0.50 0.25")
	moved = ""
	a.handle("[WAPointer] 2 0")
	c.eq("pointer=on: a place off the window is refused", moved, "")
	inFront = false
	a.handle("[WAPointer] 0.1 0.1")
	c.eq("pointer=on: not moved when the game isn't in front", moved, "")
}

func settingChecks(c *checker) {
	c.part = "settings"
	d := defaultConfig()
	c.eq("defaults", all(d.gameStart, d.history, d.histKey, d.histName, d.pointer), "true 10 122 F11 false")

	cfg := defaultConfig()
	parseConfig(strings.NewReader("; a comment\nvoice=windows\nrate=4\nkeeplogs=200\ngamestart=off\nhistory=5\nhistorykey=F9\npointer=on\n"), &cfg, io.Discard)
	c.eq("read from the ini", all(cfg.voice, cfg.rate, cfg.keep, cfg.gameStart, cfg.history, cfg.histKey, cfg.pointer), "windows 4 200 false 5 120 true")

	cfg = defaultConfig()
	parseConfig(strings.NewReader("voice=auto\nrate=4\nvolume=100\nlog=\nkeeplogs=200\n"), &cfg, io.Discard)
	c.eq("today's ini (no new keys): the new settings at their defaults", all(cfg.gameStart, cfg.history, cfg.histKey, cfg.pointer), "true 10 122 false")

	cfg = defaultConfig()
	parseConfig(strings.NewReader("history=500\nhistorykey=Q\ngamestart=maybe\n"), &cfg, io.Discard)
	c.eq("out of range, unknown key, unclear switch", all(cfg.history, cfg.histKey, cfg.gameStart), "100 0 true")

	cfg = defaultConfig()
	parseConfig(strings.NewReader("historykey=off\n"), &cfg, io.Discard)
	c.eq("historykey=off", cfg.histKey, 0)

	for _, k := range []struct {
		in string
		vk int
		ok bool
	}{{"F11", 0x7A, true}, {"f1", 0x70, true}, {"F24", 0x87, true}, {"Pause", 0x13, true}, {"", 0, true}, {"F25", 0, false}, {"Q", 0, false}, {"F", 0, false}} {
		vk, ok := parseKey(k.in)
		c.eq("key "+k.in, all(vk, ok), all(k.vk, k.ok))
	}
	for _, p := range []struct {
		in string
		ok bool
	}{{"0.5 0.25", true}, {"0.5,0.25", true}, {"0 1", true}, {"1.5 0", false}, {"-0.1 0", false}, {"a b", false}, {"0.5", false}, {"", false}} {
		_, _, ok := parsePointer(p.in)
		c.eq("pointer \""+p.in+"\"", ok, p.ok)
	}
}
