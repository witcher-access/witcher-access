package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// keepSound: fakeSound that keeps the clip it was given
type keepSound struct {
	fakeSound
	last *wavClip
}

func (s *keepSound) play(c *wavClip) error { s.last = c; return s.fakeSound.play(c) }

func TestCueName(t *testing.T) {
	for _, ok := range []string{"wa_bell_2", "wa_bell_2_l", "wa_nav_course_3_q", "wa_cb_parry_1"} {
		if !cueName(ok) {
			t.Errorf("%q should be a cue", ok)
		}
	}
	for _, bad := range []string{"", "wa_", "bell_2", "wa_..\\x", "wa_bell/2", "WA_BELL", "wa_bell 2", "wa_" + strings.Repeat("a", 70)} {
		if cueName(bad) {
			t.Errorf("%q should not be a cue", bad)
		}
	}
}

func TestCuePlays(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "wa_bell_2_l.wav"), makeWav(48000, 1, []int16{1, 2, 3, 4}), 0o644); err != nil {
		t.Fatal(err)
	}
	var notes []string
	snd := &keepSound{}
	p := newCuePlayer(snd, dir, func(s string) { notes = append(notes, s) })
	if !p.play("wa_bell_2_l") || snd.played != 1 || snd.last == nil || snd.last.rate != 48000 {
		t.Fatalf("not played: %v %v", snd.played, notes)
	}
	// a second cuts the first
	if !p.play(" wa_bell_2_l ") || snd.played != 2 || len(snd.cuts) != 1 {
		t.Errorf("second: played %d cuts %v", snd.played, snd.cuts)
	}
	if p.play("wa_nope") || notes[len(notes)-1] != "cue: missing wa_nope.wav" {
		t.Errorf("missing: %v", notes)
	}
	if p.play("..\\wa_x") || !strings.HasPrefix(notes[len(notes)-1], "cue: an odd name") {
		t.Errorf("odd: %v", notes)
	}
}

func TestCueNoFolder(t *testing.T) {
	var notes []string
	p := newCuePlayer(&keepSound{}, filepath.Join(t.TempDir(), "cues"), func(s string) { notes = append(notes, s) })
	p.play("wa_bell_2")
	p.play("wa_bell_2")
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "cue: no cues folder") {
		t.Errorf("notes: %v", notes)
	}
}

func TestCueHearLine(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "wa_clue_1.wav"), makeWav(48000, 1, []int16{5, 6}), 0o644)
	snd := &keepSound{}
	a := &app{cue: newCuePlayer(snd, dir, func(string) {})}
	a.handle("[WACueHear] wa_clue_1")
	if snd.played != 1 {
		t.Errorf("the line didn't play the cue")
	}
	(&app{}).handle("[WACueHear] wa_clue_1") // no player: nothing, no panic
}

func TestParseADVol(t *testing.T) {
	for in, want := range map[string]float64{"100": 1, "75": 0.75, " 50 ": 0.5, "25": 0.25, "10": 0.25, "60%": 0.6} {
		if l, ok := parseADVol(in); !ok || l != want {
			t.Errorf("%q: %v %v, want %v", in, l, ok, want)
		}
	}
	for _, bad := range []string{"", "0", "101", "loud", "-5"} {
		if _, ok := parseADVol(bad); ok {
			t.Errorf("%q should not parse", bad)
		}
	}
}

func TestADVolumeScalesClips(t *testing.T) {
	r := newADRig(t, &fakeState{})
	snd := &keepSound{}
	r.e.snd = snd
	r.e.load = func(string) (*wavClip, error) {
		d := make([]byte, 4)
		binary.LittleEndian.PutUint16(d, uint16(int16(1000)))
		v := int16(-1000)
		binary.LittleEndian.PutUint16(d[2:], uint16(v))
		return &wavClip{rate: 24000, channels: 1, bits: 16, data: d}, nil
	}
	r.cmd("play", "c|01|10|0")
	if s := int16(binary.LittleEndian.Uint16(snd.last.data)); s != 1000 {
		t.Fatalf("full volume: %d", s)
	}
	r.cmd("vol", "50")
	if r.lastNote() != "ad: volume 50%" {
		t.Errorf("note: %q", r.lastNote())
	}
	n := len(r.notes)
	r.cmd("vol", "50") // the same again: no note
	if len(r.notes) != n {
		t.Errorf("a repeated volume was noted")
	}
	r.cmd("play", "c|02|10|0")
	a := int16(binary.LittleEndian.Uint16(snd.last.data))
	b := int16(binary.LittleEndian.Uint16(snd.last.data[2:]))
	if a != 500 || b != -500 {
		t.Errorf("half volume: %d %d", a, b)
	}
	r.cmd("vol", "loud")
	if !strings.Contains(r.lastNote(), "can't read the volume") || r.e.level != 0.5 {
		t.Errorf("a bad line changed the volume: %v %q", r.e.level, r.lastNote())
	}
}

// every sound in audio/sounds is one the helper can play (591: cues.py ships
// them with only their fmt and data chunks)
func TestCueSoundsParse(t *testing.T) {
	names, _ := filepath.Glob(filepath.Join("..", "audio", "sounds", "wa_*.wav"))
	if len(names) == 0 {
		t.Skip("no audio/sounds here")
	}
	for _, n := range names {
		b, err := os.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		if c, err := parseWav(b); err != nil || len(c.data) == 0 {
			t.Errorf("%s: %v", filepath.Base(n), err)
		}
	}
}

func TestCueHearNeverSilent(t *testing.T) {
	r := newRig("Windows voice", 50)
	a := &app{sp: r.s, cue: newCuePlayer(&keepSound{}, t.TempDir(), func(string) {})}
	a.cueHear("wa_nope")
	if r.last() != cueMissing {
		t.Errorf("said %q", r.last())
	}
}
