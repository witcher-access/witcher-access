package main

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const smallList = `; test list
[Exploration]
+IK_Minus=(Action=WA_Scan)
+IK_W=(Action=WA_MenuUp)
+IK_Up=(Action=WA_MenuUp)
+IK_Pad_LeftThumb=(Action=WA_Pad)
-IK_Pad_LeftThumb=(Action=SprintToggle)
-IK_Pad_LeftThumb=(Action=SpawnHorse)
=IK_W=(Action=GI_AxisLeftY,State=Axis,Value=1)

[EMPTY_CONTEXT]
+IK_L=(Action=WA_NgIsle)
`

const smallFile = "[Exploration]\r\nIK_W=(Action=GI_AxisLeftY,State=Axis,Value=1)\r\nIK_Pad_LeftThumb=(Action=SprintToggle)\r\nIK_Pad_LeftThumb=(Action=SpawnHorse)\r\nIK_E=(Action=Interact)\r\n\r\n[EMPTY_CONTEXT]\r\n\r\n[Other]\r\nIK_X=(Action=Y)\r\n\r\n"

func mustList(t *testing.T, s string) *keyList {
	kl, err := parseKeyList(strings.NewReader(s))
	if err != nil {
		t.Fatal(err)
	}
	return kl
}

// lines per section, sorted (the game's own order doesn't matter)
func lineSets(data []byte, filter func(string) bool) map[string][]string {
	out := map[string][]string{}
	for _, s := range parseSettings(data).secs {
		for _, l := range s.bindings() {
			if filter == nil || filter(l) {
				out[s.header] = append(out[s.header], l)
			}
		}
		sort.Strings(out[s.header])
	}
	return out
}

func diffSets(a, b map[string][]string) []string {
	var d []string
	ctxs := map[string]bool{}
	for k := range a {
		ctxs[k] = true
	}
	for k := range b {
		ctxs[k] = true
	}
	for c := range ctxs {
		ca := map[string]int{}
		for _, l := range a[c] {
			ca[l]++
		}
		for _, l := range b[c] {
			ca[l]--
		}
		for l, n := range ca {
			if n > 0 {
				d = append(d, c+" only in first: "+l)
			} else if n < 0 {
				d = append(d, c+" only in second: "+l)
			}
		}
	}
	sort.Strings(d)
	return d
}

func TestSmallMerge(t *testing.T) {
	kl := mustList(t, smallList)
	f := parseSettings([]byte(smallFile))
	r := mergeKeys(f, kl)
	if r.added != 5 || r.removed != 2 || len(r.kept) != 0 {
		t.Fatalf("first merge: %+v", r)
	}
	once := f.bytes()
	if bytes.Count(once, []byte("\n")) != bytes.Count(once, []byte("\r\n")) {
		t.Fatal("line ends mixed")
	}
	if bytes.Contains(once, []byte("SprintToggle")) {
		t.Fatal("the game line wasn't taken away")
	}
	// twice changes nothing
	f2 := parseSettings(once)
	r2 := mergeKeys(f2, kl)
	if r2.changed || !bytes.Equal(f2.bytes(), once) {
		t.Fatalf("second merge changed the file: %+v", r2)
	}
	// uninstall gives back the original lines
	f3 := parseSettings(once)
	r3 := unmergeKeys(f3, kl)
	if r3.removed != 5 || r3.restored != 2 {
		t.Fatalf("uninstall: %+v", r3)
	}
	if d := diffSets(lineSets([]byte(smallFile), nil), lineSets(f3.bytes(), nil)); len(d) > 0 {
		t.Fatalf("uninstall differs:\n%s", strings.Join(d, "\n"))
	}
	if !bytes.HasSuffix(f3.bytes(), []byte("\r\n")) {
		t.Fatal("final line end lost")
	}
}

func TestPlayerKeyKept(t *testing.T) {
	kl := mustList(t, smallList)
	// the player put Minus on something of their own, and moved our MenuUp
	// from Up to Home, and bound the left stick click to Map
	file := "[Exploration]\nIK_Minus=(Action=QuickSave)\nIK_Home=(Action=WA_MenuUp)\nIK_W=(Action=WA_MenuUp)\nIK_Pad_LeftThumb=(Action=Map)\nIK_Pad_LeftThumb=(Action=SprintToggle)\n"
	f := parseSettings([]byte(file))
	r := mergeKeys(f, kl)
	out := string(f.bytes())
	if strings.Contains(out, "WA_Scan") || strings.Contains(out, "IK_Up=") || strings.Contains(out, "WA_Pad)") {
		t.Fatalf("took a player's key:\n%s", out)
	}
	if !strings.Contains(out, "SprintToggle") {
		t.Fatal("took a game line off a key we didn't take")
	}
	if len(r.kept) != 2 || len(r.moved) != 1 {
		t.Fatalf("kept %v moved %v", r.kept, r.moved)
	}
	// the missing context is made
	if !strings.Contains(out, "[EMPTY_CONTEXT]\n\nIK_L=(Action=WA_NgIsle)") && !strings.Contains(out, "[EMPTY_CONTEXT]\nIK_L=(Action=WA_NgIsle)") {
		t.Fatalf("EMPTY_CONTEXT not made:\n%s", out)
	}
	// uninstall: Map stays on the stick, so the game lines don't go back
	f2 := parseSettings(f.bytes())
	r2 := unmergeKeys(f2, kl)
	if r2.restored != 0 || strings.Contains(string(f2.bytes()), "WA_") {
		t.Fatalf("uninstall: %+v\n%s", r2, f2.bytes())
	}
}

// The real test, on copies of Agon's key files: WA_KEYS_DIR holds
// current.settings (his input.settings) and backup.settings (his pre-mod
// input.settings.wa-backup).
func TestAgonsKeys(t *testing.T) {
	dir := os.Getenv("WA_KEYS_DIR")
	if dir == "" {
		t.Skip("WA_KEYS_DIR not set")
	}
	lf, err := os.Open(filepath.Join("..", "mod", "config", "wa-keys.txt"))
	if err != nil {
		t.Fatal(err)
	}
	kl, err := parseKeyList(lf)
	lf.Close()
	if err != nil {
		t.Fatal(err)
	}
	cur, _ := os.ReadFile(filepath.Join(dir, "current.settings"))
	bak, _ := os.ReadFile(filepath.Join(dir, "backup.settings"))
	if len(cur) == 0 || len(bak) == 0 {
		t.Fatal("copies missing")
	}
	adds, removes := kl.count()
	t.Logf("key list: %d to add, %d to take away", adds, removes)

	// 1. merge into the pre-mod backup
	f := parseSettings(bak)
	r := mergeKeys(f, kl)
	merged := f.bytes()
	os.WriteFile(filepath.Join(dir, "merged-backup.settings"), merged, 0644)
	t.Logf("merge into the backup: added %d, took away %d, kept %d, moved %d", r.added, r.removed, len(r.kept), len(r.moved))
	if r.added != adds || r.removed != removes || len(r.kept) != 0 {
		t.Errorf("expected all %d added and %d taken away: %+v", adds, removes, r)
	}
	// the same WA lines as Agon's file (plus the two lines 523 adds)
	wa := lineSets(merged, isWA)
	want := lineSets(cur, isWA)
	// the Lantern Isle key's lines (523 in EMPTY_CONTEXT, 527 in Exploration
	// too), whether or not Agon's file has them yet
	ngMissing := 0
	for _, cl := range [][2]string{{"[EMPTY_CONTEXT]", "IK_L=(Action=WA_NgIsle)"}, {"[EMPTY_CONTEXT]", "IK_Pad_LeftThumb=(Action=WA_NgIsle)"}, {"[Exploration]", "IK_L=(Action=WA_NgIsle)"}, {"[Exploration]", "IK_Pad_LeftThumb=(Action=WA_NgIsle)"}, {"[Exploration]", "IK_H=(Action=WA_CueHear)"}, {"[Exploration]", "IK_Pad_Y_TRIANGLE=(Action=WA_CueHear)"}} {
		has := false
		for _, l := range want[cl[0]] {
			if l == cl[1] {
				has = true
			}
		}
		if !has {
			want[cl[0]] = append(want[cl[0]], cl[1])
			sort.Strings(want[cl[0]])
			ngMissing++
		}
	}
	if d := diffSets(wa, want); len(d) > 0 {
		t.Errorf("WA lines differ from Agon's:\n%s", strings.Join(d, "\n"))
	} else {
		t.Logf("WA lines: the same as Agon's file, plus %d missing WA_NgIsle lines", ngMissing)
	}
	notWA := func(l string) bool { return !isWA(l) }
	if d := diffSets(lineSets(merged, notWA), lineSets(cur, notWA)); len(d) > 0 {
		t.Logf("game lines, merged backup against Agon's file (%d differences):\n%s", len(d), strings.Join(d, "\n"))
	}

	// 2. a second run changes nothing
	f2 := parseSettings(merged)
	r2 := mergeKeys(f2, kl)
	if r2.changed || !bytes.Equal(f2.bytes(), merged) {
		t.Errorf("second run changed something: %+v", r2)
	} else {
		t.Logf("second run: nothing changed (byte for byte)")
	}

	// 3. uninstall gives back the backup's game lines
	f3 := parseSettings(merged)
	r3 := unmergeKeys(f3, kl)
	t.Logf("uninstall of the merged backup: took away %d, put back %d", r3.removed, r3.restored)
	if d := diffSets(lineSets(f3.bytes(), nil), lineSets(bak, nil)); len(d) > 0 {
		t.Errorf("uninstall differs from the backup:\n%s", strings.Join(d, "\n"))
	} else {
		t.Logf("uninstall: every line of the backup is back, nothing else")
	}

	// 4. Agon's own file: merge adds only the 523 lines; uninstall
	f4 := parseSettings(cur)
	r4 := mergeKeys(f4, kl)
	t.Logf("merge into Agon's file: added %d, took away %d, kept %v", r4.added, r4.removed, r4.kept)
	if r4.added != ngMissing || r4.removed != 0 {
		t.Errorf("Agon's file should get only the %d missing WA_NgIsle lines: %+v", ngMissing, r4)
	}
	f5 := parseSettings(cur)
	r5 := unmergeKeys(f5, kl)
	t.Logf("uninstall from Agon's file: took away %d, put back %d", r5.removed, r5.restored)
	if d := diffSets(lineSets(f5.bytes(), nil), lineSets(bak, nil)); len(d) > 0 {
		t.Logf("Agon's file after uninstall against the backup (%d differences, the game's own tidying):\n%s", len(d), strings.Join(d, "\n"))
	}
	if bytes.Contains(f5.bytes(), []byte("WA_")) {
		t.Error("WA lines left after uninstall")
	}
}

func TestBits(t *testing.T) {
	if got := spokenPath(`E:\SteamLibrary\steamapps\common\The Witcher 3`); got != "drive E, SteamLibrary, steamapps, common, The Witcher 3" {
		t.Error(got)
	}
	vdf := "\"libraryfolders\"\n{\n\t\"0\"\n\t{\n\t\t\"path\"\t\t\"C:\\\\Program Files (x86)\\\\Steam\"\n\t}\n\t\"1\"\n\t{\n\t\t\"path\"\t\t\"E:\\\\SteamLibrary\"\n\t\t\"apps\"\n\t\t{\n\t\t\t\"292030\"\t\t\"123\"\n\t\t}\n\t}\n}\n"
	got := vdfValues(vdf, "path")
	if len(got) != 2 || got[1] != `E:\SteamLibrary` {
		t.Errorf("vdf: %q", got)
	}
	if v, ok := parseVersion("5.0.0.1090142"); !ok || v[0] != 5 || v[3] != 1090142 {
		t.Error("version")
	}
	if actionOf("IK_F=(Action=DrinkPotion2Hold,State=Duration,IdleTime=0.3)") != "DrinkPotion2Hold" {
		t.Error("actionOf")
	}
	if !isPad("IK_PS4_OPTIONS=(Action=WA_GwView)") || !isPad("IK_Pad_Back_Select=(Action=WA_GwView)") || isPad("IK_Slash=(Action=WA_Help)") {
		t.Error("isPad")
	}
}
