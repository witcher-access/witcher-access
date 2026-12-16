package main

// 995: ordinary speech must run exactly as in helper 993 when no lesson line
// is about. This test drives the queue with only 993's tags (random streams of
// cut-in, queued, event and guidance lines, clears, character, narrator and
// unknown clips, audio description busy and free, with the Windows voice and
// NVDA) and, when WA_REPLAY is set, the kept island run as 993 heard it, and
// writes a trace of everything the player would hear and when: each line said,
// each clip played or cut, each stop and each dip of the game's sound.
//
// The same file runs at 993's commit, so the two traces can be compared:
//
//	WA_TRACE=<file> go test -run TestSame993 -v
//
// With WA_TRACE_WANT=<993's file> it fails at the first difference.

import (
	"crypto/sha1"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const same993Hash = "a7dc90a6393d4dd215dd2b7bf5de2cd90c9a7c22"

func TestSame993(t *testing.T) {
	var out strings.Builder
	for _, voice := range []string{"Windows voice", "NVDA"} {
		for seed := int64(1); seed <= 300; seed++ {
			fmt.Fprintf(&out, "== %s seed %d\n", voice, seed)
			same993Run(t, &out, voice, same993Stream(seed), false)
		}
	}
	// 993's own trace of the random streams (run at e79b099b, 16 December 2026)
	if got := fmt.Sprintf("%x", sha1.Sum([]byte(out.String()))); got != same993Hash {
		t.Errorf("the random streams' trace is %s, 993's is %s: ordinary speech no longer runs as in 993 (WA_TRACE writes it, to compare)", got, same993Hash)
	}
	if dir := os.Getenv("WA_REPLAY"); dir != "" {
		var lines []replayLine993
		for _, l := range readReplay993(t, filepath.Join(dir, "replay-old.txt")) {
			lines = append(lines, l)
		}
		fmt.Fprintf(&out, "== the kept run\n")
		same993Run(t, &out, "Windows voice", lines, true)
	}
	trace := out.String()
	t.Logf("trace: %d lines, sha1 %x", strings.Count(trace, "\n"), sha1.Sum([]byte(trace)))
	if p := os.Getenv("WA_TRACE"); p != "" {
		if err := os.WriteFile(p, []byte(trace), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if p := os.Getenv("WA_TRACE_WANT"); p != "" {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		want, got := strings.Split(string(b), "\n"), strings.Split(trace, "\n")
		for i := 0; i < len(want) || i < len(got); i++ {
			var w, g string
			if i < len(want) {
				w = want[i]
			}
			if i < len(got) {
				g = got[i]
			}
			if w != g {
				t.Fatalf("line %d differs from 993:\n want %q\n got  %q", i+1, w, g)
			}
		}
		t.Logf("the same as 993, line for line (%d lines)", len(got))
	}
}

type replayLine993 struct {
	at   time.Duration
	line string
}

func readReplay993(t *testing.T, path string) []replayLine993 {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []replayLine993
	for _, l := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
		p := strings.SplitN(l, "\t", 2)
		if len(p) != 2 {
			continue
		}
		var ms int
		fmt.Sscan(p[0], &ms)
		out = append(out, replayLine993{time.Duration(ms) * time.Millisecond, p[1]})
	}
	return out
}

// a random stretch of a main-game session: only 993's tags
func same993Stream(seed int64) []replayLine993 {
	r := rand.New(rand.NewSource(seed))
	words := []string{"Ah, the witcher.", "Drop ahead", "Turn left", "Inventory", "Sword, 3 of 12",
		"Arrived.", "Bought, 20 crowns left", "Danger behind you", "Nekker, 5 metres", "Saved."}
	clips := []string{"long_01|3F9A1C0E", "short_01|11112222", "narrator_0badf00d|0BADF00D", "gone_01|33334444", "long_01|deadbeef"}
	tags := []string{"[WASpeech]", "[WASpeechQ]", "[WASpeechE]", "[WASpeechG]", "[WASpeechC]"}
	var out []replayLine993
	at := time.Duration(0)
	for i := 0; i < 60; i++ {
		at += time.Duration(r.Intn(3000)) * time.Millisecond
		switch k := r.Intn(20); {
		case k < 3:
			out = append(out, replayLine993{at, "[WACast] " + clips[r.Intn(len(clips))]})
			tag := "[WASpeechQ]"
			if r.Intn(2) == 0 {
				tag = "[WASpeech]"
			}
			out = append(out, replayLine993{at, tag + " " + words[r.Intn(len(words))]})
		case k == 3:
			out = append(out, replayLine993{at, "#adbusy"})
		case k == 4:
			out = append(out, replayLine993{at, "#adfree"})
		case k == 5:
			out = append(out, replayLine993{at, "[WASpeechC]"})
		default:
			out = append(out, replayLine993{at, tags[r.Intn(len(tags))] + " " + words[r.Intn(len(words))]})
		}
	}
	return out
}

func same993Run(t *testing.T, out *strings.Builder, voice string, lines []replayLine993, realClips bool) {
	r := newCastRig(t, voice)
	if realClips { // the shipped index and the clips' real lengths
		idx := os.Getenv("WA_REPLAY_INDEX")
		b, err := os.ReadFile(idx)
		if err != nil {
			t.Fatal(err)
		}
		vdir := t.TempDir()
		if err := os.WriteFile(filepath.Join(vdir, "index.txt"), b, 0644); err != nil {
			t.Fatal(err)
		}
		secs := map[string]float64{}
		for _, l := range strings.Split(string(b), "\n") {
			f := strings.Split(strings.TrimSpace(l), ";")
			if len(f) == 4 {
				var s float64
				fmt.Sscan(f[3], &s)
				secs[f[0]] = s
			}
		}
		r.c = newCaster(r.snd, r.lvl, vdir, func(string) {})
		r.c.now = r.rig.c.now
		r.c.load = func(p string) (*wavClip, error) {
			s := secs[strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))]
			if s == 0 {
				s = secs[filepath.Base(p)]
			}
			if s == 0 {
				return nil, os.ErrNotExist
			}
			return &wavClip{rate: 24000, channels: 1, bits: 16, data: make([]byte, int(s*48000))}, nil
		}
		r.s.cast = r.c
		r.a.cast = r.c
	}
	start := r.rig.c.now()
	said, sayAt := 0, start
	type state struct {
		said, stops, played, cuts, downs, ups int
		lvl                                   int
	}
	var last state
	look := func() {
		if len(r.v.said) != said {
			said, sayAt = len(r.v.said), r.rig.c.now()
		}
		if voice == "Windows voice" && said > 0 && !r.v.done && r.rig.c.now().Sub(sayAt) >= sayTime(r.v.said[said-1]) {
			r.v.done = true
		}
		now := state{len(r.v.said), r.v.stops, len(r.snd.played), len(r.snd.cuts), r.lvl.downs, r.lvl.ups, r.s.curLvl}
		if now == last {
			return
		}
		ms := r.rig.c.now().Sub(start).Milliseconds()
		if now.said != last.said {
			fmt.Fprintf(out, "%d say %q\n", ms, r.v.said[len(r.v.said)-1])
		}
		if now.played != last.played {
			fmt.Fprintf(out, "%d clip %d\n", ms, len(r.snd.played[len(r.snd.played)-1].data))
		}
		if now.cuts != last.cuts {
			fmt.Fprintf(out, "%d cut %v\n", ms, r.snd.cuts[len(r.snd.cuts)-1])
		}
		if now.stops != last.stops || now.downs != last.downs || now.ups != last.ups || now.lvl != last.lvl {
			fmt.Fprintf(out, "%d stops %d dip %d/%d level %d\n", ms, now.stops, now.downs, now.ups, now.lvl)
		}
		last = now
	}
	for _, l := range lines {
		for r.rig.c.now().Sub(start) < l.at {
			r.rig.c.wait(50 * time.Millisecond)
			look()
			if r.rig.c.now().Sub(start) >= l.at {
				break // the game's line comes before the queue's next look: what ended may not be closed yet
			}
			r.s.next()
			look()
		}
		switch l.line {
		case "#adbusy":
			r.lvl.busy = true
		case "#adfree":
			r.lvl.busy = false
		default:
			r.a.handle(l.line)
		}
		look()
	}
	for i := 0; i < 400; i++ {
		r.rig.c.wait(50 * time.Millisecond)
		look()
		r.s.next()
		look()
	}
}
