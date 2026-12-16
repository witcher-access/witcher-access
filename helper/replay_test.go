package main

// The replay of a kept run (island build 994): the lines a run's game wrote,
// with the times tools/voices/replay_prep.py estimated, fed through the
// queue with a fake clock, a fake Windows voice and the real clips' lengths.
// It runs only when WA_REPLAY names the folder replay_prep.py wrote to:
//
//	WA_REPLAY=<folder> go test -run TestReplay -v
//
// "old" is the run as it was (the lesson lines as [WASpeechQ]); "new" has
// the lesson tags. Both are reported, so the new figures can be set against
// what the run's own log showed.

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

type replayLine struct {
	at   time.Duration
	line string
}

func readReplay(t *testing.T, path string) []replayLine {
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []replayLine
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		p := strings.SplitN(sc.Text(), "\t", 2)
		if len(p) != 2 {
			continue
		}
		n, _ := strconv.Atoi(p[0])
		out = append(out, replayLine{time.Duration(n) * time.Millisecond, p[1]})
	}
	return out
}

type replayResult struct {
	instrIn, instrStarted, instrReplaced, instrLeft int
	lesIn, lesStarted                               int
	clipCuts                                        int
	cutBy                                           map[string]int
	cutByText                                       map[string]int
	again                                           int
	longest                                         float64
	longestText                                     string
	droppedOrdinary                                 int
	passDropped, sameReplaced, passNoRep            int // 996
	held, heldSaid, heldDropped, modCuts            int // 997
	heldLongest                                     float64
	heldLongestText                                 string
	unsaid, unsaidNewer                             int // 997: instructions never started; of them replaced or the step passed
}

func replayRun(t *testing.T, dir, mode string, instr map[string]bool) replayResult {
	lines := readReplay(t, filepath.Join(dir, "replay-"+mode+".txt"))
	r := newCastRig(t, "Windows voice")
	// the real clips: the index and their lengths
	idx := os.Getenv("WA_REPLAY_INDEX")
	if idx == "" {
		idx = filepath.Join("..", "tools", "voices", "out", "ship", "voices", "index.txt")
	}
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
			s, _ := strconv.ParseFloat(f[3], 64)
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

	// the Windows voice: done when its guessed time is up
	start := r.rig.c.now()
	said, sayAt := 0, start
	watch := func() {
		if len(r.v.said) != said {
			said, sayAt = len(r.v.said), r.rig.c.now()
		}
		if said > 0 && !r.v.done && r.rig.c.now().Sub(sayAt) >= sayTime(r.v.said[said-1]) {
			r.v.done = true
		}
	}
	res := replayResult{cutBy: map[string]int{}, cutByText: map[string]int{}}
	inTexts := map[string]int{}
	for _, l := range lines {
		for r.rig.c.now().Sub(start) < l.at {
			r.rig.c.wait(50 * time.Millisecond)
			watch()
			r.s.next()
		}
		if m, ok := tagged(l.line, "[WASpeechQ]"); ok && instr[strings.TrimSpace(m)] && strings.HasPrefix(r.c.mark, "narrator_") {
			res.instrIn++
			inTexts[strings.TrimSpace(m)]++
		}
		r.a.handle(l.line)
		watch()
	}
	for i := 0; i < 400; i++ { // 20 s for what is left
		r.rig.c.wait(50 * time.Millisecond)
		watch()
		r.s.next()
	}
	_ = os.WriteFile(filepath.Join(dir, "notes-"+mode+".txt"), r.rig.notes.Bytes(), 0644) // what the queue did, to read
	res.clipCuts = len(r.snd.cuts)
	res.instrLeft = 0
	for _, q := range r.s.les {
		if q.instr {
			res.instrLeft++
		}
	}
	waitRe := regexp.MustCompile(`^\S+ (?:lesson line started|clip played) after waiting ([\d.]+) s: (.*)$`)
	cutRe := regexp.MustCompile(`^\S+ clip cut: \S+ at [\d.]+ of [\d.]+ s by: (.*)$`)
	started := map[string]int{}
	heldRe := regexp.MustCompile(`^\S+ said after the narrator, held ([\d.]+) s: (.*)$`)
	inRe := regexp.MustCompile(`^\S+ instruction in: \S+: (.*)$`)
	goneRe := regexp.MustCompile(`^\S+ (?:instruction replaced while waiting|lesson line dropped, the step passed|lesson line replaced by the same, newer): (.*)$`)
	instrNew, gone := map[string]int{}, map[string]int{}
	for _, n := range strings.Split(r.rig.notes.String(), "\r\n") {
		switch {
		case strings.Contains(n, " instruction in: "):
			res.instrIn++
		case strings.Contains(n, " lesson line in: "):
			res.lesIn++
		case strings.Contains(n, " instruction replaced while waiting: "):
			res.instrReplaced++
		case strings.Contains(n, " said again ("):
			res.again++
		case strings.Contains(n, " dropped for a lesson line: "):
			res.droppedOrdinary++
		case strings.Contains(n, " lesson line dropped, the step passed: "):
			res.passDropped++
		case strings.Contains(n, " lesson line replaced by the same, newer: "):
			res.sameReplaced++
		case strings.Contains(n, " not said again, the step passed: "):
			res.passNoRep++
		case strings.Contains(n, " held while the narrator speaks: "):
			res.held++
		case strings.Contains(n, " held line dropped, a newer one: "), strings.Contains(n, " dropped for a lesson line: "):
			res.heldDropped++
		}
		if m := heldRe.FindStringSubmatch(n); m != nil {
			res.heldSaid++
			w, _ := strconv.ParseFloat(m[1], 64)
			if w > res.heldLongest {
				res.heldLongest, res.heldLongestText = w, m[2]
			}
		}
		if m := inRe.FindStringSubmatch(n); m != nil {
			instrNew[m[1]]++
		}
		if m := goneRe.FindStringSubmatch(n); m != nil {
			gone[m[1]]++
		}
		if m := regexp.MustCompile(`^\S+ (?:clip L1: \S+: |say L1: |say lesson: )(.*)$`).FindStringSubmatch(n); m != nil {
			started[m[1]]++
		}
		if m := waitRe.FindStringSubmatch(n); m != nil {
			w, _ := strconv.ParseFloat(m[1], 64)
			isLes := strings.Contains(n, "lesson line started") || strings.HasPrefix(m[2], "narrator_")
			if isLes && w > res.longest {
				res.longest, res.longestText = w, m[2]
			}
		}
		if m := cutRe.FindStringSubmatch(n); m != nil {
			by := m[1]
			if strings.HasPrefix(by, "a key line: ") {
				res.cutByText[strings.TrimPrefix(by, "a key line: ")]++
				by = "a key line"
			}
			res.cutBy[by]++
			if by != "a newer instruction" {
				res.modCuts++
			}
		}
	}
	for txt := range instrNew {
		if started[txt] == 0 {
			res.unsaid++
			if gone[txt] > 0 {
				res.unsaidNewer++
			}
		}
	}
	// instructions that came and were never started
	for txt := range instr {
		if mode == "old" {
			if d := inTexts[txt] - started[txt]; d > 0 {
				res.instrStarted += 0
				res.instrLeft += d
			}
		}
	}
	return res
}

func TestReplayKeptRun(t *testing.T) {
	dir := os.Getenv("WA_REPLAY")
	if dir == "" {
		t.Skip("WA_REPLAY not set")
	}
	instr := map[string]bool{}
	for _, l := range readReplay(t, filepath.Join(dir, "replay-new.txt")) {
		if m, ok := tagged(l.line, "[WASpeechI]"); ok {
			instr[strings.TrimSpace(m)] = true
		}
	}
	for _, mode := range []string{"old", "new"} {
		res := replayRun(t, dir, mode, instr)
		t.Logf("%s: instructions in %d, never said %d, replaced by a newer one %d; other lesson lines in %d",
			mode, res.instrIn, res.instrLeft, res.instrReplaced, res.lesIn)
		t.Logf("%s: clips cut %d; by %v", mode, res.clipCuts, res.cutBy)
		t.Logf("%s: said again %d; longest wait for a lesson line %.1f s (%s); ordinary lines dropped for a lesson line %d",
			mode, res.again, res.longest, res.longestText, res.droppedOrdinary)
		t.Logf("%s: 996: lesson lines dropped at a pass %d; replaced by the same, newer %d; not said again at a pass %d",
			mode, res.passDropped, res.sameReplaced, res.passNoRep)
		t.Logf("%s: 997: instructions never started %d (replaced by a newer one or the step passed %d); her clips cut by the mod's voice %d; lines held %d, said after her %d, dropped for a newer %d; longest held %.1f s (%s)",
			mode, res.unsaid, res.unsaidNewer, res.modCuts, res.held, res.heldSaid, res.heldDropped, res.heldLongest, res.heldLongestText)
		type kv struct {
			k string
			v int
		}
		var top []kv
		for k, v := range res.cutByText {
			top = append(top, kv{k, v})
		}
		sort.Slice(top, func(i, j int) bool { return top[i].v > top[j].v })
		for i := 0; i < len(top) && i < 12; i++ {
			t.Logf("%s:   cut by %q x%d", mode, top[i].k, top[i].v)
		}
		if mode == "new" && res.instrLeft != 0 {
			t.Errorf("new: %d instructions never said", res.instrLeft)
		}
	}
}
