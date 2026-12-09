package main

import (
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseADPlay(t *testing.T) {
	p, err := parseADPlay("cs001_wake_up|03|11|1")
	if err != nil || p.cut != "cs001_wake_up" || p.clip != "03" || p.db != 11 || !p.hold {
		t.Fatalf("got %+v %v", p, err)
	}
	p, err = parseADPlay("cs002_griffin|12|9,5|0")
	if err != nil || p.db != 9.5 || p.hold {
		t.Fatalf("comma decimal: %+v %v", p, err)
	}
	if p, _ = parseADPlay("a|01|99|0"); p.db != adMaxDB {
		t.Errorf("dB not kept to %v: %v", adMaxDB, p.db)
	}
	if p, _ = parseADPlay("a|01|-3|0"); p.db != 0 {
		t.Errorf("negative dB: %v", p.db)
	}
	for _, bad := range []string{"", "a|01", "..|01|9|0", "a|../x|9|0", "a|01|loud|0", "a b|01|9|0", `a\b|01|9|0`, "a|01|NaN|1"} {
		if _, err := parseADPlay(bad); err == nil {
			t.Errorf("%q should not parse", bad)
		}
	}
}

func makeWav(rate, ch int, samples []int16) []byte {
	data := make([]byte, len(samples)*2)
	for i, s := range samples {
		binary.LittleEndian.PutUint16(data[i*2:], uint16(s))
	}
	b := []byte("RIFF\x00\x00\x00\x00WAVE")
	f := make([]byte, 16)
	binary.LittleEndian.PutUint16(f[0:], 1)
	binary.LittleEndian.PutUint16(f[2:], uint16(ch))
	binary.LittleEndian.PutUint32(f[4:], uint32(rate))
	binary.LittleEndian.PutUint32(f[8:], uint32(rate*ch*2))
	binary.LittleEndian.PutUint16(f[12:], uint16(ch*2))
	binary.LittleEndian.PutUint16(f[14:], 16)
	chunk := func(id string, body []byte) {
		h := make([]byte, 8)
		copy(h, id)
		binary.LittleEndian.PutUint32(h[4:], uint32(len(body)))
		b = append(b, h...)
		b = append(b, body...)
		if len(body)%2 == 1 {
			b = append(b, 0)
		}
	}
	chunk("fmt ", f)
	chunk("LIST", []byte("INFOISFT\x03\x00\x00\x00ab\x00")) // odd length, padded
	chunk("data", data)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	return b
}

func TestParseWav(t *testing.T) {
	c, err := parseWav(makeWav(24000, 1, []int16{1, -2, 3}))
	if err != nil || c.rate != 24000 || c.channels != 1 || c.bits != 16 || len(c.data) != 6 {
		t.Fatalf("got %+v %v", c, err)
	}
	if _, err := parseWav([]byte("RIFF....WAVEjunk")); err == nil {
		t.Error("no fmt chunk should fail")
	}
	if _, err := parseWav([]byte("hello")); err == nil {
		t.Error("not a WAV should fail")
	}
	// a real clip, when the audio description's folder is on this PC
	if m, _ := filepath.Glob(`C:\Mods\Witcher3-Access-ad\tools\ad\out\ship\ad\*\01.wav`); len(m) > 0 {
		c, err := loadWav(m[0])
		if err != nil || c.rate != 24000 || c.channels != 1 {
			t.Errorf("%s: %+v %v", m[0], c, err)
		}
	}
}

func TestFadeTail(t *testing.T) {
	data := make([]byte, 20) // 10 mono frames of 1000
	for i := 0; i < 10; i++ {
		binary.LittleEndian.PutUint16(data[i*2:], 1000)
	}
	out := fadeTail(data, 2, 4)
	if len(out) != 8 {
		t.Fatalf("length %d", len(out))
	}
	want := []int16{750, 500, 250, 0}
	for i, w := range want {
		if g := int16(binary.LittleEndian.Uint16(out[i*2:])); g != w {
			t.Errorf("frame %d: %d, want %d", i, g, w)
		}
	}
	if g := binary.LittleEndian.Uint16(data[0:]); g != 1000 {
		t.Error("the clip itself was changed")
	}
	if len(fadeTail(data, 2, 50)) != 20 {
		t.Error("a fade past the end should stop at the end")
	}
}

func TestFadeMaths(t *testing.T) {
	if f := dbFactor(20); math.Abs(f-0.1) > 1e-9 {
		t.Errorf("20 dB: %v", f)
	}
	if f := dbFactor(0); f != 1 {
		t.Errorf("0 dB: %v", f)
	}
	t0 := time.Unix(1000, 0)
	f := adFade{from: 0, to: 12, at: t0, dur: 600 * time.Millisecond}
	if v := f.level(t0.Add(300 * time.Millisecond)); math.Abs(v-6) > 1e-9 {
		t.Errorf("half way: %v", v)
	}
	if v := f.level(t0.Add(time.Second)); v != 12 || !f.over(t0.Add(time.Second)) {
		t.Errorf("after: %v", v)
	}
}

// ---------------------------------------------------------------- the engine with fakes

type fakeSound struct {
	on, paused bool
	played     int
	cuts       []time.Duration
}

func (s *fakeSound) play(c *wavClip) error { s.on, s.paused = true, false; s.played++; return nil }
func (s *fakeSound) pause()                { s.paused = true }
func (s *fakeSound) resume()               { s.paused = false }
func (s *fakeSound) cut(d time.Duration)   { s.cuts = append(s.cuts, d); s.on = false }
func (s *fakeSound) playing() bool         { return s.on }

// fakeVol: the game's sessions in the mixer: level is the first, more the
// others. After goStale, sessions opened before it can't be set (a headset
// dropped); ones opened afresh can.
type fakeVol struct {
	level    float32
	more     []float32
	open_    bool
	opens    int
	missing  bool
	gen, got int // the sessions' generation now, and of those open
	sets     int
}

func (v *fakeVol) open(pid uint32) ([]float32, error) {
	if v.missing {
		return nil, errors.New("no session")
	}
	v.open_, v.got = true, v.gen
	v.opens++
	return append([]float32{v.level}, v.more...), nil
}
func (v *fakeVol) set(l []float32) error {
	if !v.open_ {
		panic("set with nothing open")
	}
	if v.got != v.gen {
		return errors.New("the session is gone (0x88890004)")
	}
	v.sets++
	v.level = l[0]
	for i := range v.more {
		if i+1 < len(l) {
			v.more[i] = l[i+1]
		}
	}
	return nil
}
func (v *fakeVol) close()   { v.open_ = false }
func (v *fakeVol) goStale() { v.gen++ }

type fakeState struct {
	have bool
	l    []float32
}

func (s *fakeState) load() ([]float32, bool) { return s.l, s.have }
func (s *fakeState) save(l []float32)        { s.have, s.l = true, append([]float32(nil), l...) }
func (s *fakeState) clear()                  { s.have = false }

type adRig struct {
	e     *adEngine
	snd   *fakeSound
	vol   *fakeVol
	st    *fakeState
	now   time.Time
	pid   uint32
	notes []string
	says  []string
}

func newADRig(t *testing.T, st *fakeState) *adRig {
	r := &adRig{snd: &fakeSound{}, vol: &fakeVol{level: 0.8}, st: st, now: time.Unix(5000, 0), pid: 42}
	r.e = newADEngine(r.snd, r.vol, st, t.TempDir(), func(s string) { r.notes = append(r.notes, s) },
		func(s string) { r.says = append(r.says, s) })
	r.e.pid = func() uint32 { return r.pid }
	r.e.load = func(p string) (*wavClip, error) {
		if strings.Contains(p, "gone") {
			return nil, os.ErrNotExist
		}
		return &wavClip{rate: 24000, channels: 1, bits: 16, data: make([]byte, 100)}, nil
	}
	return r
}

// run: the clock on by d, in 20 ms ticks
func (r *adRig) run(d time.Duration) {
	for end := r.now.Add(d); r.now.Before(end); {
		r.now = r.now.Add(20 * time.Millisecond)
		r.e.tick(r.now)
	}
}

func (r *adRig) cmd(kind, arg string) { r.e.cmd(kind, arg, r.now) }

func (r *adRig) lastNote() string {
	if len(r.notes) == 0 {
		return ""
	}
	return r.notes[len(r.notes)-1]
}

func near(a, b float32) bool { return math.Abs(float64(a-b)) < 0.002 }

func TestADPlayDucksAndComesBack(t *testing.T) {
	r := newADRig(t, &fakeState{})
	r.cmd("play", "cs001_wake_up|03|20|0")
	if r.lastNote() != "ad: play cs001_wake_up 03, game down 20 dB" {
		t.Fatalf("note: %q", r.lastNote())
	}
	if !r.st.have || r.st.l[0] != 0.8 {
		t.Error("the level found wasn't kept in the state file")
	}
	r.run(300 * time.Millisecond)
	if !(r.vol.level < 0.8 && r.vol.level > 0.08) {
		t.Errorf("half way down: %v", r.vol.level)
	}
	r.run(400 * time.Millisecond)
	if !near(r.vol.level, 0.08) {
		t.Errorf("down 20 dB: %v, want 0.08", r.vol.level)
	}
	r.snd.on = false // the clip ends
	r.run(700 * time.Millisecond)
	if r.vol.level >= 0.8 || r.vol.level <= 0.08 {
		t.Errorf("on its way up: %v", r.vol.level)
	}
	r.run(1 * time.Second)
	if r.vol.level != 0.8 || r.vol.open_ || r.st.have {
		t.Errorf("not back as found: %v open %v state %v", r.vol.level, r.vol.open_, r.st.have)
	}
}

func TestADHoldRule(t *testing.T) {
	r := newADRig(t, &fakeState{})
	r.cmd("play", "c|01|10|1")
	r.run(time.Second)
	r.snd.on = false // clip ends, hold
	r.run(2 * time.Second)
	low := float32(0.8 * dbFactor(10))
	if !near(r.vol.level, low) {
		t.Fatalf("held: %v, want %v", r.vol.level, low)
	}
	// the next line comes within the hold: the game stays down
	r.cmd("play", "c|02|10|0")
	r.run(2 * time.Second)
	if !near(r.vol.level, low) {
		t.Errorf("second line: %v", r.vol.level)
	}
	if r.vol.opens != 1 {
		t.Errorf("sessions opened %d times, want 1 (the level found kept)", r.vol.opens)
	}
	r.snd.on = false
	r.run(2 * time.Second)
	if r.vol.level != 0.8 {
		t.Errorf("after no hold: %v", r.vol.level)
	}

	// a hold with no next line: up after 3 s
	r.cmd("play", "c|03|10|1")
	r.run(time.Second)
	r.snd.on = false
	r.run(2900 * time.Millisecond)
	if !near(r.vol.level, low) {
		t.Errorf("held 2.9 s: %v", r.vol.level)
	}
	r.run(200 * time.Millisecond)
	if !strings.Contains(strings.Join(r.notes, "\n"), "no next line within 3 s") {
		t.Error("the 3 s safety wasn't noted")
	}
	r.run(2 * time.Second)
	if r.vol.level != 0.8 {
		t.Errorf("after the 3 s: %v", r.vol.level)
	}
}

func TestADStop(t *testing.T) {
	r := newADRig(t, &fakeState{})
	r.cmd("stop", "spawn") // idle: nothing
	if len(r.notes) != 0 || len(r.snd.cuts) != 0 {
		t.Fatalf("idle stop did something: %v", r.notes)
	}
	r.cmd("play", "c|01|12|1")
	r.run(time.Second)
	r.cmd("stop", "skipped")
	if r.lastNote() != "ad: stop (skipped), game back up" {
		t.Errorf("note %q", r.lastNote())
	}
	if len(r.snd.cuts) != 1 || r.snd.cuts[0] != adCutTime {
		t.Errorf("cuts %v", r.snd.cuts)
	}
	r.run(1600 * time.Millisecond)
	if r.vol.level != 0.8 || r.st.have {
		t.Errorf("not back: %v", r.vol.level)
	}
	// a hold cleared by Stop
	r.cmd("play", "c|02|12|1")
	r.run(time.Second)
	r.snd.on = false
	r.run(500 * time.Millisecond)
	r.cmd("stop", "ended")
	r.run(1600 * time.Millisecond)
	if r.vol.level != 0.8 {
		t.Errorf("hold not cleared: %v", r.vol.level)
	}
}

func TestADReplace(t *testing.T) {
	r := newADRig(t, &fakeState{})
	r.cmd("play", "c|01|10|0")
	r.run(100 * time.Millisecond)
	r.cmd("play", "c|02|15|0")
	if r.snd.played != 2 || len(r.snd.cuts) != 1 || r.snd.cuts[0] != 0 {
		t.Errorf("not replaced: played %d cuts %v", r.snd.played, r.snd.cuts)
	}
	r.run(time.Second)
	if !near(r.vol.level, float32(0.8*dbFactor(15))) {
		t.Errorf("new dB: %v", r.vol.level)
	}
}

func TestADPause(t *testing.T) {
	r := newADRig(t, &fakeState{})
	r.cmd("hold", "") // nothing playing: nothing
	if len(r.notes) != 0 {
		t.Fatal("hold when idle did something")
	}
	r.cmd("play", "c|01|10|1")
	r.run(time.Second)
	r.cmd("hold", "the pause menu")
	if !r.snd.paused {
		t.Error("not paused")
	}
	r.run(10 * time.Second)
	low := float32(0.8 * dbFactor(10))
	if !near(r.vol.level, low) || r.e.clip == "" {
		t.Errorf("paused: level %v clip %q", r.vol.level, r.e.clip)
	}
	r.cmd("go", "")
	if r.snd.paused {
		t.Error("not resumed")
	}
	// the hold's 3 s stop while paused
	r.snd.on = false
	r.run(time.Second)
	r.cmd("hold", "")
	r.run(10 * time.Second)
	if !near(r.vol.level, low) {
		t.Errorf("paused hold: %v", r.vol.level)
	}
	r.cmd("go", "")
	r.run(1900 * time.Millisecond)
	if !near(r.vol.level, low) {
		t.Errorf("hold's time left: %v", r.vol.level)
	}
	r.run(3 * time.Second)
	if r.vol.level != 0.8 {
		t.Errorf("after: %v", r.vol.level)
	}
	// paused with no Go: Stop restores
	r.cmd("play", "c|02|10|0")
	r.run(time.Second)
	r.cmd("hold", "")
	r.cmd("stop", "loaded")
	r.run(2 * time.Second)
	if r.vol.level != 0.8 || r.e.paused {
		t.Errorf("stop while paused: %v", r.vol.level)
	}
}

func TestADMissingClip(t *testing.T) {
	r := newADRig(t, &fakeState{})
	r.cmd("play", "gone|01|10|0")
	if r.lastNote() != "ad: missing clip gone 01 (not there)" || r.snd.played != 0 || r.vol.opens != 0 {
		t.Errorf("missing: %q played %d", r.lastNote(), r.snd.played)
	}
	// missing while another is held: the game comes back up
	r.cmd("play", "c|01|10|1")
	r.run(time.Second)
	r.cmd("play", "gone|02|10|1")
	r.run(2 * time.Second)
	if r.vol.level != 0.8 {
		t.Errorf("after a missing clip: %v", r.vol.level)
	}
}

func TestADNoGame(t *testing.T) {
	r := newADRig(t, &fakeState{})
	r.pid = 0
	r.cmd("play", "c|01|10|0")
	if r.snd.played != 1 || r.vol.opens != 0 || !strings.Contains(r.lastNote(), "isn't running") {
		t.Errorf("no game: %q", r.lastNote())
	}
	r.pid = 42
	r.vol.missing = true
	r.cmd("play", "c|02|10|0")
	if !strings.Contains(r.lastNote(), "wasn't found") {
		t.Errorf("no session: %q", r.lastNote())
	}
	r.run(time.Second)
}

func TestADGameClosesWhileLowered(t *testing.T) {
	st := &fakeState{}
	r := newADRig(t, st)
	r.cmd("play", "c|01|20|1")
	r.run(time.Second)
	r.pid = 0 // the game closed; Windows keeps its lowered level
	r.run(1100 * time.Millisecond)
	if r.e.bases != nil || len(r.e.pending) != 1 || r.e.pending[0] != 0.8 || !st.have || r.snd.on {
		t.Fatalf("closed: bases %v pending %v state %v", r.e.bases, r.e.pending, st.have)
	}
	// the game starts again, at the lowered level Windows kept
	r.vol.level = 0.08
	r.pid = 77
	r.run(1100 * time.Millisecond)
	if r.vol.level != 0.8 || st.have || r.e.pending != nil {
		t.Errorf("not put back at the game's start: %v", r.vol.level)
	}
}

func TestADEarlierRunLeftItLowered(t *testing.T) {
	st := &fakeState{have: true, l: []float32{0.9}}
	r := newADRig(t, st)
	r.vol.level = 0.1
	if !strings.Contains(r.lastNote(), "earlier run") {
		t.Errorf("not noted: %q", r.lastNote())
	}
	r.run(1100 * time.Millisecond)
	if r.vol.level != 0.9 || st.have {
		t.Errorf("not put back at start: %v", r.vol.level)
	}

	// a Play before the level was put back: the kept level is the one found
	st = &fakeState{have: true, l: []float32{0.9}}
	r = newADRig(t, st)
	r.vol.level = 0.1
	r.cmd("play", "c|01|10|0")
	if r.e.bases[0] != 0.9 || st.l[0] != 0.9 {
		t.Errorf("base %v, want 0.9", r.e.bases[0])
	}
	r.snd.on = false
	r.run(3 * time.Second)
	if r.vol.level != 0.9 {
		t.Errorf("after: %v", r.vol.level)
	}
}

func TestADShutdown(t *testing.T) {
	st := &fakeState{}
	r := newADRig(t, st)
	r.cmd("play", "c|01|20|0")
	r.run(time.Second)
	r.e.shutdown("the helper is closing")
	if r.vol.level != 0.8 || r.vol.open_ || st.have || r.snd.on {
		t.Errorf("shutdown: %v open %v state %v", r.vol.level, r.vol.open_, st.have)
	}
}

func TestADFile(t *testing.T) {
	f := adFile{filepath.Join(t.TempDir(), "adlevel.txt")}
	if _, ok := f.load(); ok {
		t.Fatal("no file should load nothing")
	}
	f.save([]float32{0.75, 0.5})
	if l, ok := f.load(); !ok || len(l) != 2 || l[0] != 0.75 || l[1] != 0.5 {
		t.Errorf("load %v %v", l, ok)
	}
	f.clear()
	if _, ok := f.load(); ok {
		t.Error("not cleared")
	}
	os.WriteFile(f.path, []byte("rubbish"), 0644)
	if _, ok := f.load(); ok {
		t.Error("rubbish loaded")
	}
}

func TestADLineTags(t *testing.T) {
	a := &app{}
	a.adLine("[WAADPlay] x|01|9|0") // no runner: nothing, no crash
	r := &adRunner{cmds: make(chan adMsg, 8), notes: make(chan string, 8)}
	a.ad = r
	for _, l := range []string{"[WAADPlay] cs001_wake_up|03|11|1", "[WAADStop] skipped", "[WAADHold] the pause menu", "[WAADGo] the pause menu closed", "[WAAD] the record", "[WAADPlayer] no"} {
		a.adLine(l)
	}
	want := []string{"play cs001_wake_up|03|11|1", "stop skipped", "hold the pause menu", "go the pause menu closed"}
	if len(r.cmds) != len(want) {
		t.Fatalf("%d lines sent, want %d", len(r.cmds), len(want))
	}
	for _, w := range want {
		m := <-r.cmds
		if m.kind+" "+m.arg != w {
			t.Errorf("got %q, want %q", m.kind+" "+m.arg, w)
		}
	}
}

// ---------------------------------------------------------------- after review (572)

func (r *adRig) noted(part string) int {
	n := 0
	for _, s := range r.notes {
		if strings.Contains(s, part) {
			n++
		}
	}
	return n
}

// 1: the sessions held go stale (a headset dropped): the level goes back
// through sessions opened afresh
func TestADRestoreThroughFreshSessions(t *testing.T) {
	r := newADRig(t, &fakeState{})
	r.cmd("play", "c|01|20|0")
	r.run(time.Second)
	r.vol.goStale()
	r.snd.on = false
	r.run(3 * time.Second)
	if r.vol.level != 0.8 || r.st.have || r.e.pending != nil {
		t.Errorf("not back: %v state %v", r.vol.level, r.st.have)
	}
	if n := r.noted("couldn't be set"); n != 1 {
		t.Errorf("the failing fade noted %d times, want 1", n)
	}
}

// 1: no restore can be done: the levels found are kept (and the file), tried
// every second, noted at most every 30 s, and put back once it works
func TestADFailedRestoreKeepsTheLevel(t *testing.T) {
	r := newADRig(t, &fakeState{})
	r.cmd("play", "c|01|20|0")
	r.run(time.Second)
	r.vol.goStale()
	r.vol.missing = true
	r.snd.on = false
	r.run(65 * time.Second)
	if r.e.pending == nil || r.e.pending[0] != 0.8 || !r.st.have || r.st.l[0] != 0.8 {
		t.Fatalf("the level found was lost: pending %v state %v", r.e.pending, r.st.l)
	}
	if n := r.noted("put back") + r.noted("couldn't be set"); n < 2 || n > 4 {
		t.Errorf("failures noted %d times in 65 s: %v", n, r.notes)
	}
	r.vol.missing = false
	r.run(1100 * time.Millisecond)
	if r.vol.level != 0.8 || r.st.have || r.e.pending != nil {
		t.Errorf("not put back once it worked: %v", r.vol.level)
	}
}

// 1: the helper closes with the sessions stale: through fresh ones; with
// none, adlevel.txt keeps the level for the next start
func TestADShutdownFailing(t *testing.T) {
	r := newADRig(t, &fakeState{})
	r.cmd("play", "c|01|20|0")
	r.run(time.Second)
	r.vol.goStale()
	r.e.shutdown("the helper is closing")
	if r.vol.level != 0.8 || r.st.have {
		t.Errorf("stale: %v", r.vol.level)
	}
	r = newADRig(t, &fakeState{})
	r.cmd("play", "c|01|20|0")
	r.run(time.Second)
	r.vol.missing = true
	r.e.shutdown("the helper is closing")
	if !r.st.have || r.st.l[0] != 0.8 || !strings.Contains(r.lastNote(), "next start") {
		t.Errorf("the level found wasn't kept: %v %q", r.st.l, r.lastNote())
	}
}

// 2: one failed look at the running programs doesn't cut the clip; two do
func TestADOneMissIsNotGone(t *testing.T) {
	r := newADRig(t, &fakeState{})
	r.cmd("play", "c|01|20|1")
	r.run(1100 * time.Millisecond)
	r.pid = 0
	r.run(1000 * time.Millisecond) // one look
	r.pid = 42
	r.run(1000 * time.Millisecond)
	if !r.snd.on || r.e.bases == nil {
		t.Fatal("one miss cut the clip")
	}
	r.pid = 0
	r.run(2100 * time.Millisecond)
	if r.snd.on || r.e.bases != nil || r.e.pending == nil {
		t.Error("two misses didn't count the game gone")
	}
}

// 3: held by the pause menu with no Go: after 5 minutes, as a Stop
func TestADPauseCeiling(t *testing.T) {
	r := newADRig(t, &fakeState{})
	r.cmd("play", "c|01|11|1")
	r.run(time.Second)
	r.cmd("hold", "the pause menu")
	r.run(4 * time.Minute)
	if r.vol.level == 0.8 {
		t.Fatal("up before 5 minutes")
	}
	r.run(time.Minute + 2*time.Second)
	if r.vol.level != 0.8 || r.e.paused || r.e.clip != "" || r.noted("paused for 5 minutes") != 1 {
		t.Errorf("after 5 minutes: %v paused %v notes %v", r.vol.level, r.e.paused, r.notes)
	}
}

// 4: each session goes back to its own level
func TestADEachSessionItsOwnLevel(t *testing.T) {
	st := &fakeState{}
	r := newADRig(t, st)
	r.vol.more = []float32{0.5}
	r.cmd("play", "c|01|20|1")
	r.run(time.Second)
	if len(st.l) != 2 || st.l[1] != 0.5 {
		t.Fatalf("state %v", st.l)
	}
	r.pid = 0
	r.run(2100 * time.Millisecond)
	r.vol.level, r.vol.more[0] = 0.08, 0.05 // Windows kept them lowered
	r.pid = 77
	r.run(1100 * time.Millisecond)
	if r.vol.level != 0.8 || r.vol.more[0] != 0.5 {
		t.Errorf("put back to %v and %v, want 0.8 and 0.5", r.vol.level, r.vol.more[0])
	}
	// an earlier run's file with two levels
	st = &fakeState{have: true, l: []float32{0.7, 0.4}}
	r = newADRig(t, st)
	r.vol.level, r.vol.more = 0.1, []float32{0.1}
	r.run(1100 * time.Millisecond)
	if r.vol.level != 0.7 || r.vol.more[0] != 0.4 {
		t.Errorf("earlier run: %v and %v", r.vol.level, r.vol.more[0])
	}
}

// 5: a Play before the old level is back fades from where the game is, never
// up first
func TestADPlayFromWhereItIs(t *testing.T) {
	st := &fakeState{have: true, l: []float32{0.9}}
	r := newADRig(t, st)
	r.vol.level = 0.1
	r.cmd("play", "c|01|10|0")
	if r.vol.level > 0.1001 {
		t.Fatalf("jumped up to %v", r.vol.level)
	}
	low := float32(0.9 * dbFactor(10))
	r.run(300 * time.Millisecond)
	if !(r.vol.level > 0.1 && r.vol.level < low) {
		t.Errorf("half way: %v, want between 0.1 and %v", r.vol.level, low)
	}
	r.run(400 * time.Millisecond)
	if !near(r.vol.level, low) {
		t.Errorf("at 10 dB: %v", r.vol.level)
	}
}

// 7: the clips' folder missing: spoken once, at the first Play; a missing
// clip alone stays in the log
func TestADMissingFolderSpoken(t *testing.T) {
	r := newADRig(t, &fakeState{})
	r.cmd("play", "gone|01|10|0")
	if len(r.says) != 0 {
		t.Fatalf("a missing clip was spoken: %v", r.says)
	}
	r = newADRig(t, &fakeState{})
	r.e.dir = filepath.Join(t.TempDir(), "ad")
	r.cmd("play", "c|01|10|0")
	r.cmd("play", "c|02|10|0")
	if len(r.says) != 1 || r.says[0] != adMissingWords {
		t.Errorf("spoken %v", r.says)
	}
}

// 6: a fault: the level goes back, the engine starts once more; a second
// fault ends it, lines are dropped and closing doesn't wait
func TestADRunnerFaults(t *testing.T) {
	var lives int
	vol := &fakeVol{level: 0.8}
	r := startADWith(func(r *adRunner) *adEngine {
		lives++
		e := newADEngine(&fakeSound{}, vol, &fakeState{}, t.TempDir(), r.note, r.say)
		e.pid = func() uint32 { return 42 }
		e.load = func(p string) (*wavClip, error) {
			if strings.Contains(p, "boom") {
				panic("a test fault")
			}
			return &wavClip{rate: 24000, channels: 1, bits: 16, data: make([]byte, 100)}, nil
		}
		return e
	})
	r.send("play", "c|01|20|0")
	time.Sleep(300 * time.Millisecond)
	if vol.level == 0.8 {
		t.Fatal("not lowered")
	}
	r.send("play", "boom|01|20|0")
	time.Sleep(200 * time.Millisecond)
	if vol.level != 0.8 || lives != 2 || r.dead.Load() {
		t.Fatalf("after one fault: level %v lives %d dead %v", vol.level, lives, r.dead.Load())
	}
	r.send("play", "boom|02|20|0")
	select {
	case <-r.exited:
	case <-time.After(time.Second):
		t.Fatal("the thread didn't end after a second fault")
	}
	if !r.dead.Load() {
		t.Fatal("not marked dead")
	}
	for i := 0; i < 100; i++ {
		r.send("play", "c|01|20|0")
	}
	if len(r.cmds) != 0 {
		t.Errorf("%d lines queued after the end", len(r.cmds))
	}
	t0 := time.Now()
	r.close(2 * time.Second)
	if time.Since(t0) > 100*time.Millisecond {
		t.Error("closing waited")
	}
	var notes []string
	r.drain(func(s string) { notes = append(notes, s) }, nil)
	if j := strings.Join(notes, "\n"); !strings.Contains(j, "starting again") || !strings.Contains(j, "second fault") {
		t.Errorf("notes: %s", j)
	}
}
