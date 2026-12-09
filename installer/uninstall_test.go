package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// uninstall: when the key file can't be saved, the mod stays installed, and
// running it again takes the keys and then the mod away
func TestUninstallKeysFirst(t *testing.T) {
	dir := t.TempDir()
	game, docs := filepath.Join(dir, "game"), filepath.Join(dir, "docs")
	put := func(p, s string) {
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0644); err != nil {
			t.Fatal(err)
		}
	}
	script := filepath.Join(game, modFolders[0], "content", "x.ws")
	put(script, "x")
	in := &inst{u: newUI(nil), game: game, docs: docs, keys: &keyList{}}
	put(in.inputPath(), "[Exploration]\r\nIK_F9=(Action=WA_Test)\r\nIK_E=(Action=Use)\r\n")
	block := in.inputPath() + ".wa-new" // the new key file can't be written
	put(filepath.Join(block, "x"), "x")

	if code := in.uninstall(); code != codeFailed {
		t.Fatal("first go:", code)
	}
	if !exists(script) {
		t.Fatal("the mod went though its keys stayed")
	}
	os.RemoveAll(block)
	if code := in.uninstall(); code != codeDone {
		t.Fatal("second go:", code)
	}
	b, _ := os.ReadFile(in.inputPath())
	if exists(script) || strings.Contains(string(b), "WA_") || !strings.Contains(string(b), "Action=Use") {
		t.Fatalf("left: %v %q", exists(script), b)
	}

	// no key file at all: the mod still goes
	put(script, "x")
	os.Remove(in.inputPath())
	if code := in.uninstall(); code != codeDone || exists(script) {
		t.Fatal("no key file:", code)
	}
}

// uninstall (566): the saved problem reports go with the helper's logs:
// Enter keeps them, Escape removes them
func TestUninstallReports(t *testing.T) {
	for _, keep := range []bool{true, false} {
		dir := t.TempDir()
		game, docs := filepath.Join(dir, "game"), filepath.Join(dir, "docs")
		script := filepath.Join(game, modFolders[0], "content", "x.ws")
		rep := filepath.Join(docs, "The Witcher 3", reportsDirName, "Witcher Access report 2026-12-07 15-30.zip")
		for _, p := range []string{script, rep} {
			if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("x"), 0644); err != nil {
				t.Fatal(err)
			}
		}
		in := &inst{u: newUI(nil), game: game, docs: docs, keys: &keyList{}}
		in.u.console = false
		answer := "\x1b"
		if keep {
			answer = "\r"
		}
		in.u.in = bufio.NewReader(strings.NewReader(answer))
		if code := in.uninstall(); code != codeDone {
			t.Fatal("keep", keep, "code", code)
		}
		if exists(rep) != keep {
			t.Fatalf("keep %v: the report is there: %v", keep, exists(rep))
		}
	}
}
