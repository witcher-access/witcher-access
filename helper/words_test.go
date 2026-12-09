package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPolish(t *testing.T) {
	for _, c := range [][2]string{
		{"GLYPH OF IGNI", "Glyph OF Igni"},
		{"THE WITCHER'S HOUSE", "The Witcher's House"},
		{"HUD size, 2 of 5", "HUD size, 2 of 5"},
		{"2/5", "2 of 5"},
		{"Quests: 2/5, done", "Quests: 2 of 5, done"},
		{"1/2 3/4", "1 of 2 3 of 4"},
		{"and/or, 1/2/3, 10.5/3, km/h", "and/or, 1/2/3, 10.5/3, km/h"},
		{"<font color='#FF0000'>Red</font> wine<br>White", "Red wine White"},
		{"a < b and c > d", "a < b and c > d"},
		{"<unknown> stays", "<unknown> stays"},
		{"Bread &amp; butter &quot;x&quot;&nbsp;y &#65;", `Bread & butter "x" y A`},
		{"AT&T", "AT&T"},
		{"• First • Second | Third", "First, Second, Third"},
		{"Sword, | 12", "Sword, 12"},
		{"Soft\u00adhy\u200bphen \ue010 icon", "Softhyphen, icon"},
		{"----- Map -----", "Map"},
		{"Well... no", "Well... no"},
		{"Radovid V, LOUIS XIV", "Radovid V, Louis XIV"},
		{"DID you see the CIVIC MIX", "Did you see the Civic Mix"},
		{"VIVID, MILD, CIVIL, IIII", "Vivid, Mild, Civil, Iiii"},
		{"MMXX, XCIX, XLIV, VIII", "MMXX, XCIX, XLIV, VIII"},
		{"open 24/7, 24/7", "open 24/7, 24/7"},
		{"Add 1/2 cup, 3/4 spoon or 1/3 of it", "Add 1/2 cup, 3/4 spoon or 1/3 of it"},
		{"2/3 chArges, 1/4 charges, 1/2 Pages, 2/5 pages, 0/3 found, 3/3 done", "2 of 3 chArges, 1 of 4 charges, 1 of 2 Pages, 2 of 5 pages, 0 of 3 found, 3 of 3 done"},
		{"Cards 1/3", "Cards 1 of 3"},
		{"Press F11, LB, RMB or WASD", "Press F11, LB, RMB or WASD"},
		{"ŻÓŁW ÉTÉ", "Żółw Été"},
		{"42 crowns - 3 left", "42 crowns - 3 left"},
		{"Map, . Quests, 0", "Map. Quests, 0"},
		{"-5", "-5"},
		{"***", "***"},
		{"<br>", "<br>"},
		{"", ""},
	} {
		got := polish(c[0])
		if got != c[1] {
			t.Errorf("%q: %q, wanted %q", c[0], got, c[1])
		}
		if polish(got) != got {
			t.Errorf("%q changes again: %q", got, polish(got))
		}
	}
}

// heard: a line's letters and numbers, in order, markup aside
func heard(s string) []string {
	return wordRe.FindAllString(strings.ToLower(s), -1)
}

// nothing lost: every word before is there after, in order
func lost(before, after string) string {
	clean := tagRe.ReplaceAllStringFunc(before, func(string) string { return " " })
	a := heard(after)
	i := 0
	for _, w := range heard(clean) {
		for i < len(a) && a[i] != w {
			i++
		}
		if i == len(a) {
			return w
		}
		i++
	}
	return ""
}

func TestNothingLost(t *testing.T) {
	for _, s := range []string{"GLYPH 2/5 • x", "a|b", "<b>One</b> two", "- 5 -"} {
		if w := lost(s, polish(s)); w != "" {
			t.Errorf("%q lost %q", s, w)
		}
	}
}

// with WA_LOGS_DIR: every line really said in the kept logs
func TestKeptLogs(t *testing.T) {
	dir := os.Getenv("WA_LOGS_DIR")
	if dir == "" {
		t.Skip("WA_LOGS_DIR not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.txt"))
	seen := map[string]bool{}
	changed := 0
	for _, f := range files {
		h, err := os.Open(f)
		if err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(h)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			l := sc.Text()
			if !strings.HasPrefix(l, "[WASpeech") {
				continue
			}
			_, s, _ := strings.Cut(l, "] ")
			s = strings.TrimSpace(s)
			if seen[s] {
				continue
			}
			seen[s] = true
			p := polish(s)
			if w := lost(s, p); w != "" {
				t.Errorf("lost %q: %q -> %q", w, s, p)
			}
			if p != spacesRe.ReplaceAllString(s, " ") {
				changed++
				t.Logf("%q -> %q", s, p)
			}
		}
		h.Close()
	}
	t.Logf("%d logs, %d different lines, %d changed", len(files), len(seen), changed)
}

func TestList(t *testing.T) {
	s := saying{list: readList(strings.NewReader("\ufeff; a note\r\nQuen = Kwen\r\n# note\r\nbad\r\nVesemir =\r\n= x\r\nYrden=Ear den\r\nGwynt = cost $1\r\n"))}
	if len(s.list) != 3 {
		t.Fatal(len(s.list))
	}
	for _, c := range [][2]string{
		{"Quen, quen Quen's Quenching", "Kwen, Kwen Kwen's Quenching"},
		{"Quen quen quen", "Kwen Kwen Kwen"},
		{"Yrden trap", "Ear den trap"},
		{"Vesemir", "Vesemir"},
		{"Gwynt", "cost $1"},
		{"2/5 GLYPH", "2/5 GLYPH"}, // the rules are off here
	} {
		if got := s.say(c[0]); got != c[1] {
			t.Errorf("%q: %q, wanted %q", c[0], got, c[1])
		}
	}
	var none *saying
	if none.say("GLYPH") != "GLYPH" {
		t.Error("no rules at all")
	}
	if got := (&saying{}).say("GLYPH 2/5"); got != "GLYPH 2/5" {
		t.Error(got)
	}
}

// the queue says the polished line and notes the original
func TestQueuePolishes(t *testing.T) {
	var notes strings.Builder
	r := newRig("Windows voice", 10)
	r.s.notes = &notes
	r.s.words = &saying{rules: true}
	r.s.add("GLYPH 2/5", 1, true)
	if got := r.last(); got != "Glyph 2 of 5" {
		t.Error(got)
	}
	if !strings.Contains(notes.String(), "GLYPH 2/5") {
		t.Error(notes.String())
	}
	if r.s.hist[0].text != "GLYPH 2/5" {
		t.Error(r.s.hist)
	}
}

func TestWordsConfig(t *testing.T) {
	cfg := defaultConfig()
	if !cfg.rules || !cfg.pron {
		t.Error("on by default")
	}
	parseConfig(strings.NewReader("speechrules=off\npronunciation=off\n"), &cfg, &strings.Builder{})
	if cfg.rules || cfg.pron {
		t.Error("off by a line in the ini")
	}
}
