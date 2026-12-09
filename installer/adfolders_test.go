package main

import (
	"os"
	"path/filepath"
	"testing"
)

// 572: an update removes clips the new version doesn't have and the old
// Toussaint probe folder; uninstall takes the clips and Expansions away
func TestADAndExpansionsFolders(t *testing.T) {
	dir := t.TempDir()
	game, payload, docs := filepath.Join(dir, "game"), filepath.Join(dir, "payload"), filepath.Join(dir, "docs")
	put := func(p, s string) {
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0644); err != nil {
			t.Fatal(err)
		}
	}
	clip := `WitcherAccessSpeech\ad\cs001_wake_up\01.wav`
	exp := `mods\modWitcherAccessExpansions\content\blob0.bundle`
	put(filepath.Join(payload, clip), "x")
	timing := `WitcherAccessSpeech\ad\intro\timing.txt` // 573: copied like the clips
	put(filepath.Join(payload, timing), "x")
	put(filepath.Join(payload, exp), "x")
	x := "9dd4e461268c8034f5c8564e155c67a6" // md5 of "x"
	files := []entry{{x, 1, clip}, {x, 1, exp}, {x, 1, timing}}
	oldClip := filepath.Join(game, `WitcherAccessSpeech\ad\cs001_gone\01.wav`)
	probe := filepath.Join(game, `mods\modWitcherAccessToussaint\content\blob0.bundle`)
	put(oldClip, "old")
	put(probe, "old")

	in := &inst{u: newUI(nil), game: game, docs: docs, keys: &keyList{}}
	r, err := installPayload(payload, game, files, in.u)
	if err != nil || len(r.failed) > 0 || len(r.badSource) > 0 {
		t.Fatal(err, r.failed, r.badSource)
	}
	if exists(oldClip) || exists(probe) || !exists(filepath.Join(game, clip)) || !exists(filepath.Join(game, exp)) || !exists(filepath.Join(game, timing)) {
		t.Fatalf("after the update: old clip %v, probe %v", exists(oldClip), exists(probe))
	}

	put(probe, "old")
	adlevel := []string{filepath.Join(game, helperDirRel, "adlevel.txt"), filepath.Join(docs, "The Witcher 3", helperDirRel, "adlevel.txt")}
	for _, p := range adlevel {
		put(p, "0.8\r\n")
	}
	if code := in.uninstall(); code != codeDone {
		t.Fatal("uninstall:", code)
	}
	for _, p := range []string{clip, exp, timing} {
		if exists(filepath.Join(game, p)) {
			t.Fatal("left after uninstall:", p)
		}
	}
	if exists(probe) {
		t.Fatal("the probe folder was left")
	}
	for _, p := range adlevel {
		if exists(p) {
			t.Fatal("left after uninstall:", p)
		}
	}
}

// 572: a copy that fails keeps the old Toussaint folder; no .part is left
func TestToussaintKeptWhenCopyFails(t *testing.T) {
	dir := t.TempDir()
	game, payload := filepath.Join(dir, "game"), filepath.Join(dir, "payload")
	exp := `mods\modWitcherAccessExpansions\content\blob0.bundle`
	probe := filepath.Join(game, `mods\modWitcherAccessToussaint\content\blob0.bundle`)
	for p, s := range map[string]string{filepath.Join(payload, exp): "y", probe: "old"} {
		os.MkdirAll(filepath.Dir(p), 0755)
		os.WriteFile(p, []byte(s), 0644)
	}
	files := []entry{{"9dd4e461268c8034f5c8564e155c67a6", 1, exp}} // "x": the payload doesn't match
	r, err := installPayload(payload, game, files, newUI(nil))
	if err != nil || len(r.failed) == 0 {
		t.Fatal(err, r.failed)
	}
	if !exists(probe) {
		t.Fatal("the Toussaint folder went though Expansions isn't right")
	}
	if exists(filepath.Join(game, exp+".part")) {
		t.Fatal("a .part file was left")
	}
}

// 572: the drive too full: nothing copied, the error says by how much
func TestNoSpace(t *testing.T) {
	dir := t.TempDir()
	game, payload := filepath.Join(dir, "game"), filepath.Join(dir, "payload")
	exp := `mods\modWitcherAccessExpansions\content\blob0.bundle`
	os.MkdirAll(filepath.Dir(filepath.Join(payload, exp)), 0755)
	os.WriteFile(filepath.Join(payload, exp), []byte("x"), 0644)
	was := freeSpace
	defer func() { freeSpace = was }()
	freeSpace = func(string) (uint64, error) { return 1 << 20, nil }
	_, err := installPayload(payload, game, []entry{{"9dd4e461268c8034f5c8564e155c67a6", 100 << 20, exp}}, newUI(nil))
	ns, ok := err.(errNoSpace)
	if !ok || ns.need < 100<<20 {
		t.Fatalf("err %v", err)
	}
	if exists(filepath.Join(game, exp)) {
		t.Fatal("copied anyway")
	}
	if free, err := was(dir); err != nil || free == 0 {
		t.Errorf("the real free space: %d %v", free, err)
	}
}

// 574: the clips become .ogg: an update over a WAV install removes each old
// NN.wav that the new manifest has as NN.ogg, keeps a .wav it still lists,
// and uninstall takes the .ogg clips away
func TestADOggReplacesWav(t *testing.T) {
	dir := t.TempDir()
	game, payload, docs := filepath.Join(dir, "game"), filepath.Join(dir, "payload"), filepath.Join(dir, "docs")
	put := func(p, s string) {
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0644); err != nil {
			t.Fatal(err)
		}
	}
	ogg := `WitcherAccessSpeech\ad\cs001_wake_up\01.ogg`
	wav := `WitcherAccessSpeech\ad\cs001_wake_up\02.wav` // still a WAV in the new version
	film := `WitcherAccessSpeech\ad\intro\01.ogg`
	x := "9dd4e461268c8034f5c8564e155c67a6" // md5 of "x"
	files := []entry{{x, 1, ogg}, {x, 1, wav}, {x, 1, film}}
	for _, e := range files {
		put(filepath.Join(payload, e.rel), "x")
	}
	oldWav := []string{`WitcherAccessSpeech\ad\cs001_wake_up\01.wav`, `WitcherAccessSpeech\ad\intro\01.wav`}
	for _, p := range oldWav {
		put(filepath.Join(game, p), "old")
	}
	put(filepath.Join(game, wav), "old")

	in := &inst{u: newUI(nil), game: game, docs: docs, keys: &keyList{}}
	r, err := installPayload(payload, game, files, in.u)
	if err != nil || len(r.failed) > 0 || len(r.badSource) > 0 {
		t.Fatal(err, r.failed, r.badSource)
	}
	for _, p := range oldWav {
		if exists(filepath.Join(game, p)) {
			t.Error("the old WAV was left beside its .ogg:", p)
		}
	}
	for _, e := range files {
		if b, err := os.ReadFile(filepath.Join(game, e.rel)); err != nil || string(b) != "x" {
			t.Error("not installed:", e.rel, err)
		}
	}
	if len(r.stale) != 2 {
		t.Errorf("stale %v, want the two old WAVs", r.stale)
	}
	if code := in.uninstall(); code != codeDone {
		t.Fatal("uninstall:", code)
	}
	for _, e := range files {
		if exists(filepath.Join(game, e.rel)) {
			t.Error("left after uninstall:", e.rel)
		}
	}
}
