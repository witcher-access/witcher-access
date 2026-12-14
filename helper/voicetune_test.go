package main

import (
	"strings"
	"testing"
)

func TestParseVoiceTune(t *testing.T) {
	good := map[string][2]any{"rate 4": {"rate", 4}, "rate -6": {"rate", -6}, " vol 50 ": {"vol", 50}, "vol 0": {"vol", 0}, "rate 10": {"rate", 10}}
	for in, want := range good {
		k, n, ok := parseVoiceTune(in)
		if !ok || k != want[0] || n != want[1] {
			t.Errorf("%q: got %q %d %v", in, k, n, ok)
		}
	}
	for _, bad := range []string{"", "rate", "rate x", "rate 11", "rate -11", "vol 101", "vol -1", "speed 3", "vol 5 6"} {
		if _, _, ok := parseVoiceTune(bad); ok {
			t.Errorf("%q should not be understood", bad)
		}
	}
}

func TestVoiceTuneSets(t *testing.T) {
	r := newRig("Windows voice", 50)
	a := &app{sp: r.s}
	a.voiceTune("rate 4")
	a.voiceTune("vol 60")
	if r.v.rate != 4 || r.v.volume != 60 {
		t.Errorf("rate %d volume %d", r.v.rate, r.v.volume)
	}
	if !strings.Contains(r.notes.String(), "voice: volume 60%") {
		t.Errorf("notes: %q", r.notes.String())
	}
	a.voiceTune("vol loud")
	if r.v.volume != 60 || !strings.Contains(r.notes.String(), "not understood") {
		t.Errorf("bad line changed the volume or was not noted")
	}
	n := newRig("NVDA", 50)
	b := &app{sp: n.s}
	b.voiceTune("rate -2")
	if !strings.Contains(n.notes.String(), "NVDA keeps its own") {
		t.Errorf("NVDA note: %q", n.notes.String())
	}
}
