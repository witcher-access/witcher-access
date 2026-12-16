package main

import (
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseCastIndex(t *testing.T) {
	b := []byte("# vid;who;hash;seconds (Witcher Access voices, 09c)\r\n" +
		"mirela_07;mirela;3f9a1c0e;4.20\r\n" +
		"\r\n" +
		"keeper_01;keeper;ABCDEF12;1.00\r\n" +
		"bad line\r\n" +
		"x;../up;3f9a1c0e;1.0\r\n" +
		"y;who;nothex!;1.0\r\n" +
		"z;who;3f9a1c0e;long\r\n" +
		"last;keeper;12345678;0.5") // no line end
	m, bad := parseCastIndex(append([]byte("\xEF\xBB\xBF"), b...)) // with a BOM
	if bad != 4 || len(m) != 3 {
		t.Fatalf("%d clips, %d bad: %v", len(m), bad, m)
	}
	if e := m["mirela_07"]; e.who != "mirela" || e.hash != "3f9a1c0e" || e.secs != 4.2 {
		t.Errorf("mirela_07: %+v", e)
	}
	if m["keeper_01"].hash != "abcdef12" {
		t.Errorf("hash not lower case: %q", m["keeper_01"].hash)
	}
}

// castSound: a clip that ends on the pretend clock
type castSound struct {
	clk    *fakeClock
	until  time.Time
	on     bool
	played []*wavClip
	cuts   []time.Duration
}

func (s *castSound) play(c *wavClip) error {
	s.on, s.played = true, append(s.played, c)
	s.until = s.clk.now().Add((&castClip{c: c}).dur())
	return nil
}
func (s *castSound) pause()              {}
func (s *castSound) resume()             {}
func (s *castSound) cut(d time.Duration) { s.cuts = append(s.cuts, d); s.on = false }
func (s *castSound) playing() bool       { return s.on && s.clk.now().Before(s.until) }

type fakeLevel struct {
	downs, ups int
	busy, full bool // full: the channel is full, nothing sent
}

func (l *fakeLevel) castDown() bool {
	if l.full {
		return false
	}
	l.downs++
	return true
}
func (l *fakeLevel) castUp() bool {
	if l.full {
		return false
	}
	l.ups++
	return true
}
func (l *fakeLevel) adBusy() bool { return l.busy }

type castRig struct {
	*rig
	a     *app
	c     *caster
	snd   *castSound
	lvl   *fakeLevel
	notes []string
}

// clips: vid and its seconds; the index has them all, "gone" has no file
func newCastRig(t *testing.T, voiceName string) *castRig {
	r := &castRig{rig: newRig(voiceName, 10), lvl: &fakeLevel{}}
	r.snd = &castSound{clk: r.rig.c}
	dir := t.TempDir()
	index := "# vid;who;hash;seconds\r\nlong_01;mirela;3f9a1c0e;3.00\r\nshort_01;keeper;11112222;1.00\r\ngone_01;keeper;33334444;2.00\r\n" +
		"narrator_0badf00d;narrator;0badf00d;3.00\r\nnarrator_00000000;narrator;00000000;1.00\r\n" // 993: the narrator; the second has no file
	if err := os.WriteFile(filepath.Join(dir, "index.txt"), []byte(index), 0644); err != nil {
		t.Fatal(err)
	}
	r.c = newCaster(r.snd, r.lvl, dir, func(s string) { r.notes = append(r.notes, s) })
	r.c.now = r.rig.c.now
	r.c.load = func(p string) (*wavClip, error) {
		secs := map[string]float64{"long_01": 3, "short_01": 1, "narrator_0badf00d": 3}[filepath.Base(p)]
		if secs == 0 {
			return nil, os.ErrNotExist
		}
		return &wavClip{rate: 24000, channels: 1, bits: 16, data: make([]byte, int(secs*48000))}, nil
	}
	r.s.cast = r.c
	r.a = &app{sp: r.s, con: io.Discard, cast: r.c}
	return r
}

// run: the clock on by d, the queue looked at every 50 ms
func (r *castRig) run(d time.Duration) {
	for end := r.rig.c.now().Add(d); r.rig.c.now().Before(end); {
		r.rig.c.wait(50 * time.Millisecond)
		r.s.next()
	}
}

func (r *castRig) noted(part string) int {
	n := 0
	for _, s := range r.notes {
		if strings.Contains(s, part) {
			n++
		}
	}
	return n
}

func TestCastPairing(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle("[WACast] long_01|3F9A1C0E")
	r.a.handle("[WASpeechQ] Ah, the witcher.")
	if r.s.curClip == nil || r.s.curClip.vid != "long_01" || len(r.v.said) != 0 || len(r.snd.played) != 1 {
		t.Fatalf("not played as a clip: clip %v said %v", r.s.curClip, r.v.said)
	}
	if h := r.kept(); len(h) != 1 || h[0] != "Ah, the witcher." {
		t.Errorf("history %v", h)
	}

	// a stale hash: spoken, noted once
	r = newCastRig(t, "Windows voice")
	for i := 0; i < 2; i++ {
		r.a.handle("[WACast] long_01|deadbeef")
		r.a.handle("[WASpeech] Changed words.")
	}
	if len(r.snd.played) != 0 || r.last() != "Changed words." || r.noted("other words") != 1 {
		t.Errorf("stale: played %d said %v notes %v", len(r.snd.played), r.v.said, r.notes)
	}

	// not in the index: spoken, noted, no missing words; a missing file:
	// the missing words once, after the line
	r = newCastRig(t, "Windows voice")
	r.a.handle("[WACast] nobody_09|3f9a1c0e")
	r.a.handle("[WASpeechQ] One.")
	if r.last() != "One." || len(r.waiting()) != 0 || r.noted("not in the voices index") != 1 {
		t.Errorf("vid not in the index: said %v waiting %v", r.v.said, r.waiting())
	}
	r.a.handle("[WACast] gone_01|33334444")
	r.a.handle("[WASpeechQ] Two.")
	r.a.handle("[WACast] gone_01|33334444")
	r.a.handle("[WASpeechQ] Three.")
	if w := strings.Join(r.waiting(), "|"); w != "Two.|"+castMissingWords+"|Three." {
		t.Errorf("missing words not said once: waiting %q", w)
	}

	// volume 0: spoken; back on: played, scaled
	r = newCastRig(t, "Windows voice")
	r.a.handle("[WACastVol] 0")
	r.a.handle("[WACast] long_01|3f9a1c0e")
	r.a.handle("[WASpeechQ] Off.")
	if len(r.snd.played) != 0 || r.last() != "Off." {
		t.Errorf("volume 0: played %d", len(r.snd.played))
	}
	r.a.handle("[WACastVol] 50")
	r.a.handle("[WACast] long_01|3f9a1c0e")
	r.a.handle("[WASpeech] Half.")
	if len(r.snd.played) != 1 || r.c.vol != 50 {
		t.Errorf("volume 50: played %d vol %d", len(r.snd.played), r.c.vol)
	}

	// another script's line between: the mark stays
	for _, other := range []string{"[Script] something", "[WAADVol] 80", ""} {
		r = newCastRig(t, "Windows voice")
		r.a.handle("[WACast] long_01|3f9a1c0e")
		r.a.handle(other)
		r.a.handle("[WASpeechQ] Kept.")
		if len(r.snd.played) != 1 {
			t.Errorf("%q dropped the mark", other)
		}
	}
	// another speech line between: dropped
	for _, other := range []string{"[WASpeechE] Arrived", "[WASpeechG] Bend left", "[WASpeechC] Cleared"} {
		r = newCastRig(t, "Windows voice")
		r.a.handle("[WACast] long_01|3f9a1c0e")
		r.a.handle(other)
		r.a.handle("[WASpeechQ] Plain.")
		if len(r.snd.played) != 0 || r.noted("dropped") != 1 {
			t.Errorf("%s: played %d notes %v", other, len(r.snd.played), r.notes)
		}
	}
	// an old mark
	r = newCastRig(t, "Windows voice")
	r.a.handle("[WACast] long_01|3f9a1c0e")
	r.rig.c.wait(3 * time.Second)
	r.a.handle("[WASpeechQ] Late.")
	if len(r.snd.played) != 0 || r.last() != "Late." {
		t.Errorf("old mark played")
	}
}

func TestCastMissingFolder(t *testing.T) {
	var notes []string
	c := newCaster(&castSound{clk: &fakeClock{}}, nil, filepath.Join(t.TempDir(), "voices"), func(s string) { notes = append(notes, s) })
	c.now = func() time.Time { return time.Unix(100, 0) }
	c.setMark("long_01|3f9a1c0e")
	if c.take() != nil || c.told() != castMissingWords || c.told() != "" {
		t.Error("the missing words not told once")
	}
	if len(notes) == 0 || !strings.Contains(notes[0], "no voices index") {
		t.Errorf("notes %v", notes)
	}
}

func TestCastQueueOrder(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle("[WACast] long_01|3f9a1c0e")
	r.a.handle("[WASpeechQ] Help me in the garden?")
	r.a.handle("[WASpeechQ] Walk to the gate.")
	r.run(2 * time.Second)
	if len(r.v.said) != 0 || len(r.waiting()) != 1 {
		t.Fatalf("the instruction didn't wait for the clip: said %v", r.v.said)
	}
	r.run(1050 * time.Millisecond) // the clip ends at 3 s
	if len(r.v.said) != 0 {
		t.Fatalf("no gap after the clip: said %v", r.v.said)
	}
	r.run(300 * time.Millisecond)
	if r.last() != "Walk to the gate." {
		t.Fatalf("instruction not said after the gap: %v", r.v.said)
	}
	if h := r.kept(); len(h) != 2 || h[0] != "Help me in the garden?" {
		t.Errorf("history %v", h)
	}
}

func TestCastCutIn(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle("[WACast] long_01|3f9a1c0e")
	r.a.handle("[WASpeechQ] A story.")
	r.a.handle("[WASpeechQ] The instruction.")
	r.run(500 * time.Millisecond)
	r.a.handle("[WASpeech] Status: full health")
	if len(r.snd.cuts) != 1 || r.snd.cuts[0] != castCutTime || r.last() != "Status: full health" || r.s.curClip != nil {
		t.Fatalf("not cut: cuts %v said %v", r.snd.cuts, r.v.said)
	}
	if r.v.stops != 0 {
		t.Error("the voice was stopped for a clip")
	}
	// a cut-in clip cuts a spoken line
	r.a.handle("[WACast] short_01|11112222")
	r.a.handle("[WASpeech] Down you go.")
	if r.v.stops != 1 || r.s.curClip == nil || r.s.curClip.vid != "short_01" {
		t.Errorf("a cut-in clip didn't cut the line: stops %d clip %v", r.v.stops, r.s.curClip)
	}
}

func TestCastAfterReader(t *testing.T) {
	r := newCastRig(t, "NVDA")
	r.a.handle("[WASpeechQ] A line read by NVDA.")
	r.a.handle("[WACast] short_01|11112222")
	r.a.handle("[WASpeechQ] Down you go.")
	guess := sayTime("A line read by NVDA.")
	r.run(guess + 300*time.Millisecond)
	if len(r.snd.played) != 0 {
		t.Fatal("the clip didn't wait the guess plus 0.4 s")
	}
	r.run(200 * time.Millisecond)
	if len(r.snd.played) != 1 {
		t.Fatal("the clip didn't start after the wait")
	}
}

func TestCastWaitsForAD(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.lvl.busy = true
	r.a.handle("[WACast] long_01|3f9a1c0e")
	r.a.handle("[WASpeechQ] Story.")
	r.run(time.Second)
	if len(r.snd.played) != 0 {
		t.Fatal("played over an AD clip")
	}
	r.lvl.busy = false
	r.run(100 * time.Millisecond)
	if len(r.snd.played) != 1 {
		t.Fatal("didn't play once the AD clip ended")
	}
}

func TestCastDipRules(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle("[WACast] short_01|11112222")
	r.a.handle("[WASpeechQ] Down you go.")
	r.run(3 * time.Second)
	if r.lvl.downs != 0 {
		t.Error("a clip under 1.5 s dipped the game")
	}

	r = newCastRig(t, "Windows voice")
	r.a.handle("[WACast] long_01|3f9a1c0e")
	r.a.handle("[WASpeechQ] Story.")
	r.a.handle("[WASpeechQ] Instruction.")
	if r.lvl.downs != 1 {
		t.Fatalf("downs %d", r.lvl.downs)
	}
	r.run(3300 * time.Millisecond) // the clip, the gap, the instruction starts
	if r.last() != "Instruction." || r.lvl.ups != 0 {
		t.Fatalf("said %v ups %d", r.v.said, r.lvl.ups)
	}
	r.run(500 * time.Millisecond)
	r.v.done = true // the instruction ends
	r.run(800 * time.Millisecond)
	if r.lvl.ups != 0 {
		t.Fatal("back up before the hold")
	}
	r.run(400 * time.Millisecond)
	if r.lvl.ups != 1 {
		t.Fatalf("not back up after the hold: ups %d", r.lvl.ups)
	}
	r.run(2 * time.Second)
	if r.lvl.ups != 1 {
		t.Errorf("up sent again: %d", r.lvl.ups)
	}
}

// the engine's side: 6 dB over 0.3 s, up over 1 s; the AD always wins
func TestCastDipInTheEngine(t *testing.T) {
	r := newADRig(t, &fakeState{})
	r.cmd("castdown", "")
	r.run(140 * time.Millisecond)
	want := float32(0.8 * math.Pow(10, -castDipDB/20))
	if !(r.vol.level < 0.8 && r.vol.level > want) {
		t.Errorf("half way down: %v", r.vol.level)
	}
	r.run(200 * time.Millisecond)
	if !near(r.vol.level, want) || !r.st.have {
		t.Fatalf("down 6 dB: %v, want %v; state kept %v", r.vol.level, want, r.st.have)
	}
	r.cmd("stop", "a load") // the AD's Stop leaves a cast dip alone
	r.run(500 * time.Millisecond)
	if !near(r.vol.level, want) {
		t.Errorf("a Stop brought a cast dip up: %v", r.vol.level)
	}
	r.cmd("castup", "")
	r.run(500 * time.Millisecond)
	if !(r.vol.level > want && r.vol.level < 0.8) {
		t.Errorf("half way up: %v", r.vol.level)
	}
	r.run(600 * time.Millisecond)
	if r.vol.level != 0.8 || r.vol.open_ || r.st.have {
		t.Errorf("not back as found: %v open %v state %v", r.vol.level, r.vol.open_, r.st.have)
	}

	// an AD clip has the level: castdown is left alone
	r = newADRig(t, &fakeState{})
	r.cmd("play", "c|01|20|0")
	r.run(time.Second)
	r.cmd("castdown", "")
	r.run(500 * time.Millisecond)
	if !near(r.vol.level, 0.08) || r.e.castDip {
		t.Errorf("a cast dip took the AD's level: %v", r.vol.level)
	}

	// an AD Play during a cast dip takes over; the cast's up is ignored
	r = newADRig(t, &fakeState{})
	r.cmd("castdown", "")
	r.run(400 * time.Millisecond)
	r.cmd("play", "c|01|20|0")
	r.cmd("castup", "")
	r.run(time.Second)
	if !near(r.vol.level, 0.08) {
		t.Errorf("the AD's level after a castup: %v", r.vol.level)
	}
	r.snd.on = false
	r.run(2 * time.Second)
	if r.vol.level != 0.8 || r.vol.open_ {
		t.Errorf("not back after the AD clip: %v", r.vol.level)
	}
}

func TestCastCache(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	loads := 0
	inner := r.c.load
	r.c.load = func(p string) (*wavClip, error) { loads++; return inner(p) }
	for i := 0; i < 3; i++ {
		r.a.handle("[WACast] short_01|11112222")
		r.a.handle("[WASpeech] Down you go.")
	}
	if loads != 1 || len(r.snd.played) != 3 {
		t.Errorf("loads %d played %d", loads, len(r.snd.played))
	}
	for i := 0; i < castCacheMax+5; i++ {
		r.c.keep(string(rune('a'+i)), &wavClip{})
	}
	if len(r.c.cache) != castCacheMax || len(r.c.cacheIn) != castCacheMax {
		t.Errorf("cache %d", len(r.c.cache))
	}
}

func TestCastADWaitCapped(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.lvl.busy = true
	r.a.handle("[WACast] long_01|3f9a1c0e")
	r.a.handle("[WASpeechQ] Story.")
	r.run(1400 * time.Millisecond)
	if len(r.v.said) != 0 {
		t.Fatal("spoken too soon")
	}
	r.run(200 * time.Millisecond)
	if len(r.snd.played) != 0 || r.last() != "Story." {
		t.Errorf("not spoken after 1.5 s: said %v", r.v.said)
	}
}

func TestCastSendRetried(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.lvl.full = true
	r.a.handle("[WACast] long_01|3f9a1c0e")
	r.a.handle("[WASpeechQ] Story.")
	r.run(100 * time.Millisecond)
	r.lvl.full = false
	r.run(100 * time.Millisecond)
	if r.lvl.downs != 1 {
		t.Fatalf("castdown not tried again: %d", r.lvl.downs)
	}
	r.run(3 * time.Second) // the clip ends
	r.lvl.full = true
	r.run(2 * time.Second)
	if r.lvl.ups != 0 || !r.c.dipped {
		t.Fatal("dipped dropped while castup couldn't be sent")
	}
	r.lvl.full = false
	r.run(100 * time.Millisecond)
	if r.lvl.ups != 1 || r.c.dipped {
		t.Errorf("castup not tried again: %d", r.lvl.ups)
	}
}

func TestCastDipSafety(t *testing.T) {
	r := newADRig(t, &fakeState{})
	r.cmd("castdown", "")
	r.run(50 * time.Second)
	r.cmd("castdown", "") // refreshed
	r.run(50 * time.Second)
	if !r.e.castDip {
		t.Fatal("a refreshed dip came up")
	}
	r.run(12 * time.Second)
	if r.e.castDip || r.vol.level != 0.8 {
		t.Errorf("a dip with no word for 60 s stayed: %v", r.vol.level)
	}
}

func TestCastWarningBehindClip(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.c.load = func(p string) (*wavClip, error) { // a 10 s clip
		return &wavClip{rate: 24000, channels: 1, bits: 16, data: make([]byte, 480000)}, nil
	}
	r.a.handle("[WACast] long_01|3f9a1c0e")
	r.a.handle("[WASpeechQ] A long story.")
	r.run(time.Second)
	r.a.handle("[WASpeechE] Deadly drop ahead")
	r.run(9300 * time.Millisecond)
	if r.last() != "Deadly drop ahead" {
		t.Errorf("the warning was lost behind the clip: said %v", r.v.said)
	}
}

func TestCastStopsReader(t *testing.T) {
	r := newCastRig(t, "NVDA")
	r.a.handle("[WASpeechQ] A line read by NVDA.")
	r.a.handle("[WACast] short_01|11112222")
	r.a.handle("[WASpeechQ] Down you go.")
	r.run(sayTime("A line read by NVDA.") + 500*time.Millisecond)
	if len(r.snd.played) != 1 || r.v.stops != 1 {
		t.Errorf("played %d, reader stops %d", len(r.snd.played), r.v.stops)
	}
}
