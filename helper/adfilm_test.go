package main

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestParseTiming(t *testing.T) {
	good := "\xef\xbb\xbfoffset -1,5\r\nlength 198.67\r\n\r\n01|0|10|0\r\n02 | 12,25 | 9.5 | 1\r\n03|198.67|40|0\r\n"
	tm, err := parseTiming([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	if tm.offset != -1.5 || tm.length != 198.67 || len(tm.cues) != 3 {
		t.Fatalf("%+v", tm)
	}
	if c := tm.cues[1]; c.clip != "02" || c.at != 12.25 || c.db != 9.5 || !c.hold {
		t.Errorf("cue 2: %+v", c)
	}
	head := "offset 0\nlength 10\n"
	bad := map[string]string{
		"empty":            "",
		"no clips":         head,
		"no offset":        "length 10\n01|1|10|0\n",
		"swapped":          "length 10\noffset 0\n01|1|10|0\n",
		"offset word":      "Offset 0\nlength 10\n01|1|10|0\n",
		"offset extra":     "offset 0 s\nlength 10\n01|1|10|0\n",
		"offset odd":       "offset x\nlength 10\n01|1|10|0\n",
		"offset huge":      "offset 700\nlength 10\n01|1|10|0\n",
		"length zero":      "offset 0\nlength 0\n01|0|10|0\n",
		"length NaN":       "offset 0\nlength NaN\n01|1|10|0\n",
		"length Inf":       "offset 0\nlength Inf\n01|1|10|0\n",
		"three fields":     head + "01|1|10\n",
		"five fields":      head + "01|1|10|0|x\n",
		"odd name":         head + "..|1|10|0\n",
		"name with slash":  head + "a/b|1|10|0\n",
		"twice":            head + "01|1|10|0\n01|2|10|0\n",
		"twice by case":    head + "ab|1|10|0\nAB|2|10|0\n",
		"out of order":     head + "01|2|10|0\n02|1|10|0\n",
		"same time":        head + "01|2|10|0\n02|2|10|0\n",
		"negative time":    head + "01|-1|10|0\n",
		"after the end":    head + "01|11|10|0\n",
		"odd time":         head + "01|1s|10|0\n",
		"two commas":       head + "01|1,2,3|10|0\n",
		"comma and point":  head + "01|1,2.3|10|0\n",
		"dB too big":       head + "01|1|41|0\n",
		"dB negative":      head + "01|1|-1|0\n",
		"hold word":        head + "01|1|10|true\n",
		"hold empty":       head + "01|1|10|\n",
		"not UTF-8":        head + "01|1|10|0\n\xff\n",
		"a stray line":     head + "01|1|10|0\nhello\n",
		"too big":          head + strings.Repeat(" ", adTimingMax),
		"head with a pipe": "offset|0\nlength 10\n01|1|10|0\n",
	}
	for name, s := range bad {
		if _, err := parseTiming([]byte(s)); err == nil {
			t.Errorf("%s: read without an error", name)
		}
	}
}

const filmTiming = "offset 0.5\nlength 20\n01|1|10|0\n02|5|12|1\n03|9|10|0\n"

// a rig whose ad folder has intro\timing.txt
func newFilmRig(t *testing.T, timing string) *adRig {
	r := newADRig(t, &fakeState{})
	r.e.readFile = func(p string) ([]byte, error) {
		if !strings.HasSuffix(p, `intro\timing.txt`) && !strings.HasSuffix(p, "intro/timing.txt") {
			return nil, os.ErrNotExist
		}
		if timing == "" {
			return nil, os.ErrNotExist
		}
		return []byte(timing), nil
	}
	return r
}

// start and timing: each clip at offset + its time, noted with the ms since
// the signal and the local time
func TestADFilmTiming(t *testing.T) {
	r := newFilmRig(t, filmTiming)
	r.cmd("film", "intro")
	if r.e.film == nil || r.noted("ad: film intro at ") != 1 || r.noted("3 clips, offset 0.5 s, length 20 s, 0 already due") != 1 {
		t.Fatalf("not started: %v", r.notes)
	}
	r.run(1480 * time.Millisecond)
	if r.snd.played != 0 {
		t.Fatal("a clip before its time")
	}
	r.run(20 * time.Millisecond)
	if r.snd.played != 1 || r.e.clip != "intro 01" {
		t.Fatalf("clip 1 not at 1.5 s: %d", r.snd.played)
	}
	if !strings.HasPrefix(r.lastNote(), "ad: film intro 01 at 1500 ms (") || !strings.HasSuffix(r.lastNote(), "), game down 10 dB") {
		t.Errorf("note %q", r.lastNote())
	}
	r.run(time.Second)
	if !near(r.vol.level, float32(0.8*dbFactor(10))) {
		t.Errorf("not down 10 dB: %v", r.vol.level)
	}
	r.snd.on = false // clip 1 ends: up, then down again for clip 2
	r.run(2980 * time.Millisecond)
	if r.snd.played != 1 || r.vol.level != 0.8 {
		t.Fatalf("between clips: played %d level %v", r.snd.played, r.vol.level)
	}
	r.run(20 * time.Millisecond) // 5.5 s
	if r.snd.played != 2 || r.e.clip != "intro 02" || r.noted("film intro 02 at 5500 ms") != 1 {
		t.Fatalf("clip 2: %d %v", r.snd.played, r.notes)
	}
	r.snd.on = false // clip 2 holds: still down until clip 3
	r.run(2 * time.Second)
	if r.vol.level == 0.8 {
		t.Error("the hold didn't keep it down")
	}
	r.run(2 * time.Second) // 9.5 s
	if r.snd.played != 3 || r.e.clip != "intro 03" {
		t.Fatalf("clip 3: %d", r.snd.played)
	}
}

// Stop, Hold and Go leave the film alone; FilmEnd ends it
func TestADFilmEnd(t *testing.T) {
	r := newFilmRig(t, filmTiming)
	r.cmd("film", "intro")
	r.run(2 * time.Second)
	for _, k := range []string{"stop", "hold", "go"} {
		r.cmd(k, "Geralt's spawn")
	}
	if r.e.film == nil || !r.snd.on || r.snd.paused || len(r.snd.cuts) != 0 || r.noted("during the film: left alone") != 3 {
		t.Fatalf("the film was touched: %v", r.notes)
	}
	r.cmd("filmend", "skipped")
	if r.e.film != nil || r.snd.on || r.snd.cuts[0] != adCutTime {
		t.Fatal("not cut")
	}
	if !strings.HasPrefix(r.lastNote(), "ad: film intro end (skipped) at 2000 ms (") || !strings.HasSuffix(r.lastNote(), "game back up") {
		t.Errorf("note %q", r.lastNote())
	}
	r.run(1600 * time.Millisecond)
	if r.vol.level != 0.8 || r.st.have {
		t.Errorf("not back up: %v", r.vol.level)
	}
	r.run(10 * time.Second)
	if r.snd.played != 1 {
		t.Error("a clip after the end")
	}
	r.cmd("filmend", "again")
	if !strings.Contains(r.lastNote(), "no film running") {
		t.Errorf("note %q", r.lastNote())
	}
	r.cmd("stop", "after") // the film over: Stop as before (idle: nothing)
}

// no end line: the film stops by itself at offset + length + 5 s
func TestADFilmSafetyStop(t *testing.T) {
	r := newFilmRig(t, "offset 1\nlength 10\n01|9|10|0\n")
	r.cmd("film", "intro")
	r.run(15980 * time.Millisecond)
	if r.e.film == nil || !r.snd.on {
		t.Fatal("stopped before 16 s")
	}
	r.run(20 * time.Millisecond)
	if r.e.film != nil || r.snd.on || r.noted("film intro end (no end line by the film's end and 5 s) at 16000 ms") != 1 {
		t.Fatalf("not stopped at 16 s: %v", r.notes)
	}
	r.run(1600 * time.Millisecond)
	if r.vol.level != 0.8 {
		t.Error("not back up")
	}
}

// a Play ends the film first, then plays as before
func TestADFilmPlayPreempts(t *testing.T) {
	r := newFilmRig(t, filmTiming)
	r.cmd("film", "intro")
	r.run(2 * time.Second)
	r.cmd("play", "cs001_wake_up|01|11|0")
	if r.e.film != nil || r.e.clip != "cs001_wake_up 01" || r.noted("film intro end (a cutscene's line)") != 1 {
		t.Fatalf("film %v clip %q", r.e.film, r.e.clip)
	}
	if r.lastNote() != "ad: play cs001_wake_up 01, game down 11 dB" {
		t.Errorf("note %q", r.lastNote())
	}
	r.run(10 * time.Second)
	if r.snd.played != 2 {
		t.Errorf("the film's clips carried on: %d", r.snd.played)
	}
	r.cmd("stop", "the cutscene ended") // Stop works again
	if r.e.clip != "" {
		t.Error("Stop ignored after the film")
	}
}

// a second film line starts the clock again
func TestADFilmAgain(t *testing.T) {
	r := newFilmRig(t, filmTiming)
	r.cmd("film", "intro")
	r.run(1200 * time.Millisecond)
	r.cmd("film", "intro")
	if r.noted("again: the clock starts afresh") != 1 {
		t.Fatal(r.notes)
	}
	r.run(1480 * time.Millisecond)
	if r.snd.played != 0 {
		t.Fatal("the old clock played clip 1")
	}
	r.run(20 * time.Millisecond)
	if r.snd.played != 1 {
		t.Fatal("clip 1 not 1.5 s after the second signal")
	}
}

// a negative offset: clips already due are skipped, the rest moved earlier
func TestADFilmNegativeOffset(t *testing.T) {
	r := newFilmRig(t, "offset -2\nlength 10\n01|1|10|0\n02|2|10|0\n03|3|10|0\n")
	r.cmd("film", "intro")
	if r.noted("1 already due and skipped") != 1 {
		t.Fatal(r.notes)
	}
	// 02 is due at 0: at once
	if r.snd.played != 1 || r.e.clip != "intro 02" || r.noted("film intro 02 at 0 ms") != 1 {
		t.Fatalf("clip 2 not at once: %q %v", r.e.clip, r.notes)
	}
	r.run(time.Second)
	if r.e.clip != "intro 03" {
		t.Errorf("clip 3 not at 1 s: %q", r.e.clip)
	}
}

// a missing or bad timing.txt: noted, spoken once, the film undescribed
func TestADFilmBadFile(t *testing.T) {
	r := newFilmRig(t, "offset 0\nlength 10\n01|1|10|maybe\n")
	r.cmd("film", "intro")
	if r.e.film != nil || len(r.says) != 1 || r.says[0] != adFilmMissing {
		t.Fatalf("film %v says %v", r.e.film, r.says)
	}
	if !strings.Contains(r.lastNote(), "line 3: hold is not 0 or 1") || !strings.Contains(r.lastNote(), "plays undescribed") {
		t.Errorf("note %q", r.lastNote())
	}
	r.run(5 * time.Second)
	if r.snd.played != 0 || r.vol.opens != 0 {
		t.Error("something played")
	}
	r.cmd("film", "intro")
	r.cmd("film", "other") // not there
	r.cmd("film", "../x")  // an odd name
	if len(r.says) != 1 {
		t.Errorf("spoken %d times", len(r.says))
	}
	if r.noted("can't be read") != 1 || r.noted("an odd film name") != 1 {
		t.Errorf("notes %v", r.notes)
	}
	r = newFilmRig(t, "")
	r.e.readFile = func(string) ([]byte, error) { return nil, errors.New("access denied") }
	r.cmd("film", "intro")
	if len(r.says) != 1 || !strings.Contains(r.lastNote(), "access denied") {
		t.Errorf("%v %q", r.says, r.lastNote())
	}
}

// a cutscene clip playing when the film's signal comes: cut, the film starts
func TestADFilmAfterAClip(t *testing.T) {
	r := newFilmRig(t, filmTiming)
	r.cmd("play", "cs001_wake_up|01|11|1")
	r.run(time.Second)
	r.cmd("film", "intro")
	if r.e.clip != "" || r.snd.on || r.e.film == nil {
		t.Fatal("the clip went on")
	}
	if r.e.fade.to != 0 {
		t.Error("not on its way up")
	}
	r.run(1500 * time.Millisecond)
	if r.snd.played != 2 || r.vol.level <= float32(0.8*dbFactor(11)) {
		t.Errorf("the film's first clip: played %d, level %v", r.snd.played, r.vol.level)
	}
}

// the game closing during the film ends it
func TestADFilmGameGone(t *testing.T) {
	r := newFilmRig(t, filmTiming)
	r.cmd("film", "intro")
	r.run(2 * time.Second)
	r.pid = 0
	r.run(3 * time.Second)
	if r.e.film != nil || r.snd.on {
		t.Error("the film went on with the game gone")
	}
}

func TestADFilmLineTags(t *testing.T) {
	a := &app{}
	r := &adRunner{cmds: make(chan adMsg, 8), notes: make(chan string, 8)}
	a.ad = r
	for _, l := range []string{"[WAADFilm] intro", "[WAADFilmEnd] skipped", "[WAADFilmX] no"} {
		a.adLine(l)
	}
	for _, w := range []string{"film intro", "filmend skipped"} {
		m := <-r.cmds
		if m.kind+" "+m.arg != w {
			t.Errorf("got %q, want %q", m.kind+" "+m.arg, w)
		}
	}
	if len(r.cmds) != 0 {
		t.Error("an odd line was sent")
	}
}

// a real timing.txt: WA_AD_TIMING=<path> go test -run RealTiming
func TestADRealTiming(t *testing.T) {
	p := os.Getenv("WA_AD_TIMING")
	if p == "" {
		t.Skip("WA_AD_TIMING not set")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	tm, err := parseTiming(b)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d clips, offset %v, length %v", len(tm.cues), tm.offset, tm.length)
}
