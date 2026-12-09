package main

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseReportLine(t *testing.T) {
	m, mod, open := parseReportLine("open: mark 3, mod 566")
	if !open || m != 3 || mod != "566" {
		t.Errorf("got %d %q %v", m, mod, open)
	}
	if _, _, open := parseReportLine("chosen in the menu: the log marked (mark 3)"); open {
		t.Error("a log line opened the box")
	}
	if m, mod, open := parseReportLine("open: mark 0, mod 566"); !open || m != 0 || mod != "566" {
		t.Errorf("opening screen: %d %q %v", m, mod, open)
	}
}

func TestHideUser(t *testing.T) {
	in := `C:\Users\Jo Bloggs\OneDrive\Documents\The Witcher 3\scriptslog.txt and D:\Games\Jo Bloggs\x`
	got := hideUser(in, `C:\Users\Jo Bloggs`, "Jo Bloggs")
	if strings.Contains(got, "Jo Bloggs") {
		t.Errorf("the name is still there: %q", got)
	}
	if !strings.Contains(got, `C:\Users\(your name)\OneDrive`) {
		t.Errorf("%q", got)
	}
}

func TestEcho(t *testing.T) {
	r := []rune("the drowner  hit me.")
	// the player has just typed the space after "drowner" (at 11)
	if w := wordBefore(r, 11); w != "drowner" {
		t.Errorf("wordBefore %q", w)
	}
	if w := wordBefore(r, 12); w != "" {
		t.Errorf("two spaces: %q", w)
	}
	if w := wordBefore(r, 19); w != "me" {
		t.Errorf("full stop: %q", w)
	}
	if s := wordStart(r, 11); s != 4 {
		t.Errorf("wordStart %d", s)
	}
	if s := wordStart(r, 13); s != 4 {
		t.Errorf("wordStart after spaces %d", s)
	}
	if s := wordStart(r, 20); s != 19 {
		t.Errorf("wordStart after a full stop %d", s)
	}
	for in, want := range map[string]string{" ": "space", "D": "capital D", "x": "x", "hit ": "deleted hit", "  ": "spaces", ".": "full stop"} {
		if got := deletedSaid(in); got != want {
			t.Errorf("deletedSaid(%q) = %q, wanted %q", in, got, want)
		}
	}
}

func TestSaveReport(t *testing.T) {
	dir := t.TempDir()
	logp := filepath.Join(dir, "scriptslog.txt")
	prof := os.Getenv("USERPROFILE")
	os.WriteFile(logp, []byte("[WAMark] MARK 2, here\r\nlog at "+prof+`\Documents`+"\r\n"), 0644)
	r := reportReq{mark: 2, mod: "566", voice: "Windows voice", logPath: logp, dir: filepath.Join(dir, "out")}
	at := time.Date(2026, 12, 7, 15, 30, 0, 0, time.Local)
	p, err := saveReport(r, "the drowner went quiet", at)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(p) != "Witcher Access report 2026-12-07 15-30.zip" {
		t.Errorf("name %q", filepath.Base(p))
	}
	p2, err := saveReport(r, "", at)
	if err != nil || filepath.Base(p2) != "Witcher Access report 2026-12-07 15-30 2.zip" {
		t.Errorf("second name %q, %v", filepath.Base(p2), err)
	}
	z, err := zip.OpenReader(p)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	got := map[string]string{}
	for _, f := range z.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		got[f.Name] = string(b)
	}
	if !strings.Contains(got["report.txt"], "the drowner went quiet") || !strings.Contains(got["report.txt"], "Log mark: 2") {
		t.Errorf("report.txt: %q", got["report.txt"])
	}
	if !strings.Contains(got["scriptslog.txt"], "MARK 2") || (prof != "" && strings.Contains(got["scriptslog.txt"], prof)) {
		t.Errorf("scriptslog.txt: %q", got["scriptslog.txt"])
	}
	if _, ok := got["speechqueue.txt"]; ok {
		t.Error("an empty speechqueue.txt was added")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "out", "*.part")); len(left) > 0 {
		t.Errorf("left over: %v", left)
	}
	// a log that can't be read: nothing written
	r.logPath = filepath.Join(dir, "none.txt")
	if _, err := saveReport(r, "x", at.Add(time.Minute)); err == nil {
		t.Error("saved without a log")
	}
}

// the 566 review's fixes: apostrophes, paste, Delete, the controller's line,
// a Windows name that is also a folder's, a name followed by a space
func TestReviewFixes(t *testing.T) {
	for _, c := range []struct {
		text string
		at   int
		want string
	}{
		{"I don't ", 7, "don't"},
		{"Geralt’s ", 8, "Geralt’s"},
		{"the 'door' ", 10, "door'"},
	} {
		if w := wordBefore([]rune(c.text), c.at); w != c.want {
			t.Errorf("wordBefore(%q, %d) = %q, wanted %q", c.text, c.at, w, c.want)
		}
	}
	if breakAt([]rune("don'"), 3) {
		t.Error("an apostrophe after a letter ends the word")
	}
	if !breakAt([]rune(" '"), 1) {
		t.Error("an apostrophe after a space doesn't end the word")
	}
	if s := wordStart([]rune("I don't"), 7); s != 2 {
		t.Errorf("wordStart over an apostrophe: %d", s)
	}

	for _, c := range []struct{ old, now, gone, put string }{
		{"the door", "the dor", "o", ""},         // Backspace or Delete
		{"the door", "he door", "t", ""},         // Delete at the start
		{"the door", "the big door", "", "big "}, // a paste
		{"the door", "the doors", "", "s"},       // typed
		{"hello", "helo", "l", ""},
	} {
		g, p := textDiff([]rune(c.old), []rune(c.now))
		if string(g) != c.gone || string(p) != c.put {
			t.Errorf("textDiff(%q, %q) = %q, %q", c.old, c.now, string(g), string(p))
		}
	}
	if got := pastedSaid("Pasted", []rune("big "), []rune("the big door")); got != "Pasted. the big door" {
		t.Errorf("short paste: %q", got)
	}
	long := []rune(strings.Repeat("a long message ", 10) + "ends here")
	if got := pastedSaid("Pasted", long, long); got != "Pasted, ending with here" {
		t.Errorf("long paste: %q", got)
	}

	if !reportPad("open: mark 3, mod 566, pad 1") || reportPad("open: mark 3, mod 566, pad 0") || reportPad("open: mark 3, mod 566") {
		t.Error("reportPad")
	}
	if m, mod, open := parseReportLine("open: mark 3, mod 566, pad 1"); !open || m != 3 || mod != "566" {
		t.Errorf("with pad: %d %q %v", m, mod, open)
	}

	// a Windows name that is also an everyday folder: only after Users or at a drive's top
	got := hideUser(`E:\Steam\The Witcher 3\content\content0 and D:\content\x and C:\Users\content\y`, `C:\Users\content`, "content")
	if want := `E:\Steam\The Witcher 3\content\content0 and D:\(your name)\x and C:\Users\(your name)\y`; got != want {
		t.Errorf("ordinary folder name:\n got %q\nwant %q", got, want)
	}
	// a name followed by a space
	got = hideUser(`can't open D:\Agon for the log`, `C:\Users\Agon`, "Agon")
	if strings.Contains(got, "Agon") {
		t.Errorf("name before a space: %q", got)
	}
}
