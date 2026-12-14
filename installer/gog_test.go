package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 589: a fake game folder (bin\x64_dx12\witcher3.exe) under dir
func fakeGame(t *testing.T, dir string) string {
	t.Helper()
	exe := filepath.Join(dir, gameExeRel)
	if err := os.MkdirAll(filepath.Dir(exe), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// GOG's registry entries: picked by id or by name; a path, or only an exe
func TestGOGPick(t *testing.T) {
	root := t.TempDir()
	goty := fakeGame(t, filepath.Join(root, "The Witcher 3 Wild Hunt GOTY"))
	plain := fakeGame(t, filepath.Join(root, "The Witcher 3 Wild Hunt"))
	exeOnly := fakeGame(t, filepath.Join(root, "W3 elsewhere"))
	got := gogPick([]gogEntry{
		{id: "1495134320", name: "The Witcher 3: Wild Hunt - Game of the Year Edition", path: goty},
		{id: "1207664643", name: "", path: plain + `\`}, // by id alone, a trailing slash
		{id: "1", name: "The Witcher 3: Wild Hunt", exe: filepath.Join(exeOnly, gameExeRel)},
		{id: "2", name: "Cyberpunk 2077", path: filepath.Join(root, "cp")},
		{id: "1207664643", name: "The Witcher 3", path: ""}, // nothing to go on
	})
	if len(got) != 3 || got[0] != goty || filepath.Clean(got[1]) != plain || got[2] != exeOnly {
		t.Fatalf("%q", got)
	}
}

// GOG's usual folders on a drive: the offline installer's and Galaxy's
func TestGOGFolders(t *testing.T) {
	root := t.TempDir()
	a := fakeGame(t, filepath.Join(root, "GOG Games", "The Witcher 3 Wild Hunt GOTY"))
	b := fakeGame(t, filepath.Join(root, "Program Files (x86)", "GOG Galaxy", "Games", "The Witcher 3 Wild Hunt"))
	os.MkdirAll(filepath.Join(root, "GOG Games", "Gwent"), 0755)
	got := gogFolders([]string{root})
	if len(got) != 2 || got[0] != a || got[1] != b {
		t.Fatalf("%q", got)
	}
}

// the store of a typed folder, by the files the store leaves in it
func TestStoreOf(t *testing.T) {
	root := t.TempDir()
	put := func(p string) {
		os.MkdirAll(filepath.Dir(p), 0755)
		os.WriteFile(p, []byte("{}"), 0644)
	}
	gog := fakeGame(t, filepath.Join(root, "gog"))
	put(filepath.Join(gog, "goggame-1495134320.info"))
	oldGog := fakeGame(t, filepath.Join(root, "oldgog"))
	put(filepath.Join(oldGog, "goglog.ini"))
	epic := fakeGame(t, filepath.Join(root, "epic"))
	put(filepath.Join(epic, ".egstore", "x.manifest"))
	steam := fakeGame(t, filepath.Join(root, "steamapps", "common", "The Witcher 3"))
	other := fakeGame(t, filepath.Join(root, "Games", "Witcher"))
	for dir, want := range map[string]string{gog: "GOG", oldGog: "GOG", epic: "Epic", steam: "Steam", other: ""} {
		if got := whereFrom(dir); got != want {
			t.Errorf("%s: %q, wanted %q", dir, got, want)
		}
	}
}

// GOG's and Epic's 5.0 numbers are unknown: never stopped for them
func TestStoreFit(t *testing.T) {
	for _, c := range []struct {
		ver, store string
		want       fit
	}{
		{"5.0.16.41566", "Steam", fitOld},
		{"5.0.16.41566", "GOG", fitCantTell},
		{"5.0.1.0", "GOG", fitCantTell},
		{"5.0.17.31000", "Epic", fitCantTell},
		{"5.0.17.31000", "", fitCantTell},
		{"5.0.17.31492", "GOG", fitGood},
		{"5.0.17.40000", "GOG", fitGood},
		{"5.0.18.0", "Steam", fitNewer},
		{"4.4.0.1", "GOG", fitOld},
		{"5.1.0.0", "GOG", fitUnknown},
	} {
		v, _ := parseVersion(c.ver)
		if got := storeFit(v, c.store); got != c.want {
			t.Errorf("%s %s: %d, wanted %d", c.ver, c.store, got, c.want)
		}
	}
}

// the GOG line is the friendly one, and the report says where the game is
func TestGOGNoteAndReport(t *testing.T) {
	in := &inst{u: newUI(nil), game: `D:\GOG Games\The Witcher 3 Wild Hunt GOTY`, store: "GOG"}
	in.noteStore()
	in.storeNote()
	all := strings.Join(in.u.report, "\n")
	if !strings.Contains(all, "Found in: GOG, D:\\GOG Games") || !strings.Contains(all, "This is the GOG version. Witcher Access is new on GOG") {
		t.Fatal(all)
	}
	if strings.Contains(all, "may not work") {
		t.Fatal("frightening words:", all)
	}
}
