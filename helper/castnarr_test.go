package main

import (
	"strings"
	"path/filepath"
	"testing"
	"time"
)

// 993: the lessons' narrator, through the same [WACast] pairing

func TestNarrVolume(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	if r.c.narrVol != 100 {
		t.Fatalf("narrator volume %d before any line, want 100", r.c.narrVol)
	}
	// the characters off: the narrator still plays
	r.a.handle("[WACastVol] 0")
	r.a.handle("[WACast] narrator_0badf00d|0badf00d")
	r.a.handle("[WASpeech] Walk to the gate.")
	if len(r.snd.played) != 1 || r.s.curClip == nil || !r.s.curClip.narr() {
		t.Fatalf("[WACastVol] 0 silenced the narrator: played %d", len(r.snd.played))
	}
	r.a.handle("[WACast] long_01|3f9a1c0e")
	r.a.handle("[WASpeech] A story.")
	if len(r.snd.played) != 1 || r.last() != "A story." {
		t.Fatalf("a character played at [WACastVol] 0: played %d said %v", len(r.snd.played), r.v.said)
	}
	// the narrator off: spoken; the characters on again: played
	r.a.handle("[WACastVol] 100")
	r.a.handle("[WANarrVol] 0")
	r.a.handle("[WACast] narrator_0badf00d|0badf00d")
	r.a.handle("[WASpeech] Open the map.")
	if len(r.snd.played) != 1 || r.last() != "Open the map." || r.c.tell != "" {
		t.Fatalf("[WANarrVol] 0 didn't speak the text: played %d said %v", len(r.snd.played), r.v.said)
	}
	r.a.handle("[WACast] long_01|3f9a1c0e")
	r.a.handle("[WASpeech] A story.")
	if len(r.snd.played) != 2 || r.s.curClip == nil || r.s.curClip.narr() {
		t.Fatalf("[WANarrVol] 0 silenced a character: played %d", len(r.snd.played))
	}
	// at 50: played, scaled; a bad line noted, the volume kept
	r.a.handle("[WANarrVol] 50%")
	r.a.handle("[WANarrVol] loud")
	r.a.handle("[WACast] narrator_0badf00d|0badf00d")
	r.a.handle("[WASpeech] Open the map.")
	if r.c.narrVol != 50 || r.c.vol != 100 || len(r.snd.played) != 3 || r.noted("narrator volume line") != 1 {
		t.Errorf("narrator volume %d cast %d played %d notes %v", r.c.narrVol, r.c.vol, len(r.snd.played), r.notes)
	}
}

// the narrator switched off with no voices installed: no missing words
func TestNarrOffNoWarning(t *testing.T) {
	c := newCaster(&castSound{clk: &fakeClock{}}, nil, filepath.Join(t.TempDir(), "voices"), func(string) {})
	c.now = func() time.Time { return time.Unix(100, 0) }
	c.setNarrVol("0")
	c.setMark("narrator_0badf00d|0badf00d")
	if c.take() != nil || c.told() != "" {
		t.Error("the missing words with the narrator off")
	}
	c.setNarrVol("100")
	c.setMark("narrator_0badf00d|0badf00d")
	if c.take() != nil || c.told() != castMissingWords {
		t.Error("the missing words not said for the narrator")
	}
}

func TestNarrMissingClip(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle("[WASpeechQ] Before.")
	r.a.handle("[WACast] narrator_00000000|00000000")
	r.a.handle("[WASpeechQ] No file.")
	if len(r.snd.played) != 0 || len(r.waiting()) != 2 || r.waiting()[1] != castMissingWords {
		t.Errorf("waiting %v", r.waiting())
	}
}

func TestNarrNoDip(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle("[WACast] narrator_0badf00d|0badf00d")
	r.a.handle("[WASpeechQ] A long instruction.")
	r.run(5 * time.Second)
	if len(r.snd.played) != 1 || r.lvl.downs != 0 || r.c.dipped {
		t.Errorf("a narrator clip dipped the game: played %d downs %d", len(r.snd.played), r.lvl.downs)
	}
}

// no gap after a narrator clip; a character's keeps its 0.25 s
// (TestCastQueueOrder)
func TestNarrNoGap(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle("[WACast] narrator_0badf00d|0badf00d")
	r.a.handle("[WASpeechQ] First part.")
	r.a.handle("[WASpeechQ] Second part.")
	r.run(2950 * time.Millisecond)
	if len(r.v.said) != 0 {
		t.Fatalf("said during the clip: %v", r.v.said)
	}
	r.run(50 * time.Millisecond) // the clip ends at 3 s: the next line at that look
	if r.last() != "Second part." {
		t.Fatalf("a gap after the narrator: said %v", r.v.said)
	}
	// a narrator clip straight after another
	r = newCastRig(t, "Windows voice")
	r.a.handle("[WACast] narrator_0badf00d|0badf00d")
	r.a.handle("[WASpeechQ] One.")
	r.a.handle("[WACast] narrator_0badf00d|0badf00d")
	r.a.handle("[WASpeechQ] Two.")
	r.run(3 * time.Second)
	if len(r.snd.played) != 2 {
		t.Errorf("a gap between narrator clips: played %d", len(r.snd.played))
	}
}

// every way the mod's spoken voice is cut cuts a narrator clip at once and a
// character's clip faded, and what doesn't cut the voice doesn't cut a clip
func TestCastCutPaths(t *testing.T) {
	type start func(r *castRig)
	spoken := func(r *castRig) { r.a.handle("[WASpeechQ] A spoken line, long enough.") }
	narr := func(r *castRig) {
		r.a.handle("[WACast] narrator_0badf00d|0badf00d")
		r.a.handle("[WASpeechQ] Walk to the gate.")
	}
	char := func(r *castRig) {
		r.a.handle("[WACast] long_01|3f9a1c0e")
		r.a.handle("[WASpeechQ] A story.")
	}
	cuts := []struct {
		name string
		cut  bool // the voice is cut by it
		do   func(r *castRig)
	}{
		{"[WASpeech]", true, func(r *castRig) { r.a.handle("[WASpeech] Status: full health") }},
		{"[WASpeech] with a clip", true, func(r *castRig) {
			r.a.handle("[WACast] short_01|11112222")
			r.a.handle("[WASpeech] Down you go.")
		}},
		{"[WASpeechH]", true, func(r *castRig) { r.a.handle("[WASpeechH] older") }},
		{"the history key", true, func(r *castRig) { r.s.history("older") }},
		{"the helper's own words", true, func(r *castRig) { r.s.addLine("The report box is open.", 1, true, false) }},
		{"[WASpeechC]", false, func(r *castRig) { r.a.handle("[WASpeechC] ") }},
		{"[WASpeechC] with words", false, func(r *castRig) { r.a.handle("[WASpeechC] After it.") }},
		{"[WASpeechE]", false, func(r *castRig) { r.a.handle("[WASpeechE] Arrived") }},
		{"[WASpeechG]", false, func(r *castRig) { r.a.handle("[WASpeechG] Bend left") }},
		{"[WASpeechQ]", false, func(r *castRig) { r.a.handle("[WASpeechQ] Later.") }},
	}
	for _, k := range cuts {
		// the spoken voice first: what the clips must match
		r := newCastRig(t, "Windows voice")
		spoken(r)
		r.run(500 * time.Millisecond)
		k.do(r)
		if got := r.v.stops == 1; got != k.cut {
			t.Fatalf("%s: the spoken voice cut %v, the test thinks %v", k.name, got, k.cut)
		}
		for _, c := range []struct {
			who  string
			play start
			fade time.Duration
		}{{"narrator", narr, castNarrCut}, {"character", char, castCutTime}} {
			r := newCastRig(t, "Windows voice")
			c.play(r)
			r.run(500 * time.Millisecond)
			first := r.s.curClip
			k.do(r)
			// 993: [WASpeechC] cuts a clip playing, not the spoken voice (ruling 44)
			clipCut := k.cut || strings.HasPrefix(k.name, "[WASpeechC]")
			if !clipCut {
				if len(r.snd.cuts) != 0 || r.s.curClip != first {
					t.Errorf("%s cut a %s clip: cuts %v", k.name, c.who, r.snd.cuts)
				}
				continue
			}
			if len(r.snd.cuts) != 1 || r.snd.cuts[0] != c.fade || r.s.curClip == first || r.v.stops != 0 {
				t.Errorf("%s: a %s clip not cut over %v: cuts %v, clip %v, voice stops %d",
					k.name, c.who, c.fade, r.snd.cuts, r.s.curClip, r.v.stops)
			}
		}
	}
	if castNarrCut > 20*time.Millisecond {
		t.Errorf("a narrator clip fades over %v, more than 20 ms", castNarrCut)
	}
}

// [WASpeechC] drops a narrator clip waiting, as it drops a waiting line
func TestNarrClearedWaiting(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle("[WASpeechQ] Now.")
	r.a.handle("[WACast] narrator_0badf00d|0badf00d")
	r.a.handle("[WASpeechQ] Waiting.")
	r.a.handle("[WASpeechC] ")
	r.v.done = true
	r.run(time.Second)
	if len(r.snd.played) != 0 || len(r.waiting()) != 0 {
		t.Errorf("a waiting narrator clip not cleared: played %d waiting %v", len(r.snd.played), r.waiting())
	}
}
