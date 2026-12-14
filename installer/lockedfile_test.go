package main

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// 598, the update test on the PC: the game's folder is the player's own (no
// Windows permission needed), and the NVDA DLL in it is loaded (by the
// updater or the helper still closing): Windows won't replace it, but lets
// it be renamed. These fake that with a copy of this test program mapped as
// a DLL is, and a file held open the way a running program's is.

// loadedDLL puts a copy of this test program at p and maps it as an image,
// as a loaded DLL is; the returned func unloads it
func loadedDLL(t *testing.T, p string) func() {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	put(t, p, string(b))
	h, err := windows.LoadLibraryEx(p, 0, windows.LOAD_LIBRARY_AS_IMAGE_RESOURCE)
	if err != nil {
		t.Fatal(err)
	}
	done := false
	free := func() {
		if !done {
			done = true
			windows.FreeLibrary(h)
		}
	}
	t.Cleanup(free)
	return free
}

// heldOpen opens p sharing reads and, if del, renames (a running program's
// file), never writes; closed at the end of the test
func heldOpen(t *testing.T, p string, del bool) {
	t.Helper()
	share := uint32(windows.FILE_SHARE_READ)
	if del {
		share |= windows.FILE_SHARE_DELETE
	}
	h, err := windows.CreateFile(windows.StringToUTF16Ptr(p), windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CloseHandle(h) })
}

// withFiles: a payload of these files (path: contents) with its manifest
// and key list, in order
func withFiles(t *testing.T, payload string, files [][2]string) {
	t.Helper()
	var m strings.Builder
	for _, f := range files {
		put(t, filepath.Join(payload, f[0]), f[1])
		sum := md5.Sum([]byte(f[1]))
		fmt.Fprintf(&m, "%s %d %s\r\n", hex.EncodeToString(sum[:]), len(f[1]), f[0])
	}
	put(t, filepath.Join(payload, manifestName), m.String())
	put(t, filepath.Join(payload, keyListName), "[Exploration]\r\n+IK_F9=(Action=WA_Test)\r\n")
}

var (
	dllRel     = helperDirRel + `\` + nvdaDLL
	helperRel  = helperDirRel + `\` + helperExe
	cueRel     = helperDirRel + `\cues\wa_step.wav`
	contentRel = `mods\modWitcherAccess\content\blob0.bundle`
)

// the whole -update run in a folder the player can change, with the DLL
// loaded and the helper's program held open: it updates, moves both aside,
// asks for no permission, and leaves an unchanged file alone
func TestUpdateLockedFiles(t *testing.T) {
	if gameRunning() {
		t.Skip("the game is running on this PC")
	}
	game, docs := updGame(t)
	payload := filepath.Join(t.TempDir(), "payload")
	withFiles(t, payload, [][2]string{{contentRel, "new bundle"}, {cueRel, "same cue"}, {dllRel, "new dll"}, {helperRel, "new helper"}, {newScript, "new script"}})
	put(t, filepath.Join(game, cueRel), "same cue")
	unload := loadedDLL(t, filepath.Join(game, dllRel))
	put(t, filepath.Join(game, helperRel), "old helper")
	heldOpen(t, filepath.Join(game, helperRel), true)
	if !folderWritable(filepath.Join(game, helperDirRel)) {
		t.Fatal("the test's game folder can't be written")
	}

	setFlags(t, game, docs, payload, "", true)
	in := quietInst(payload)
	code := in.run()
	said := strings.Join(in.u.report, "\n")
	if code != codeDone {
		t.Fatalf("code %d, said:\n%s", code, said)
	}
	for _, w := range []string{"permission", "Alt and Y", "Nothing was changed", "didn't copy"} {
		if strings.Contains(said, w) {
			t.Fatalf("said %q:\n%s", w, said)
		}
	}
	for rel, want := range map[string]string{dllRel: "new dll", helperRel: "new helper", contentRel: "new bundle", cueRel: "same cue"} {
		if b, err := os.ReadFile(filepath.Join(game, rel)); err != nil || string(b) != want {
			t.Errorf("%s: %q %v", rel, b, err)
		}
	}
	for _, rel := range []string{dllRel, helperRel} {
		if !exists(filepath.Join(game, rel+".old")) {
			t.Error("not moved aside:", rel)
		}
	}
	if exists(filepath.Join(game, contentRel+".old")) || exists(filepath.Join(game, cueRel+".old")) {
		t.Error("a file not in use was moved aside")
	}
	if !strings.Contains(said, "2 files in use were moved aside") || !strings.Contains(said, "were the same already") {
		t.Errorf("the report:\n%s", said)
	}
	if l := asideListed(filepath.Join(game, helperDirRel)); len(l) != 2 || l[0] != nvdaDLL+".old" || l[1] != helperExe+".old" {
		t.Errorf("the list: %q", l)
	}
	unload()
	// the next update: the last .old is free now, and goes
	if a, err := moveAside(filepath.Join(game, dllRel)); err != nil || a != filepath.Join(game, dllRel+".old") {
		t.Fatal(a, err)
	}
}

// installPayload: a file that differs is never touched when another file's
// copy fails first (nothing was changed); the unchanged one isn't counted
func TestCopyFailsChangesNothing(t *testing.T) {
	dir := t.TempDir()
	game, payload := filepath.Join(dir, "game"), filepath.Join(dir, "payload")
	put(t, filepath.Join(game, contentRel), "old bundle")
	put(t, filepath.Join(payload, contentRel), "new bundle")
	put(t, filepath.Join(payload, cueRel), "damaged")
	sum := func(s string) string { h := md5.Sum([]byte(s)); return hex.EncodeToString(h[:]) }
	files := []entry{{sum("new bundle"), 10, contentRel}, {sum("cue"), 3, cueRel}}
	r, err := installPayload(payload, game, files, newUI(nil))
	if err != nil || len(r.failed) != 1 || r.copied != 0 || len(r.badSource) != 1 {
		t.Fatal(err, r)
	}
	if b, _ := os.ReadFile(filepath.Join(game, contentRel)); string(b) != "old bundle" {
		t.Fatalf("changed: %q", b)
	}
	if exists(filepath.Join(game, contentRel+".part")) || exists(filepath.Join(game, cueRel+".part")) {
		t.Fatal("a .part was left")
	}
}

// the -update run when a file can't even be moved aside (held without
// letting it be renamed) after others went in: honest words, the zip to
// finish it, no "asked again", no "nothing was changed", no permission
func TestUpdateHalfDone(t *testing.T) {
	if gameRunning() {
		t.Skip("the game is running on this PC")
	}
	game, docs := updGame(t)
	payload := filepath.Join(t.TempDir(), "payload")
	withFiles(t, payload, [][2]string{{contentRel, "new bundle"}, {helperRel, "new helper"}, {newScript, "new script"}})
	put(t, filepath.Join(game, helperRel), "old helper")
	heldOpen(t, filepath.Join(game, helperRel), false)

	z := filepath.Join(t.TempDir(), "Witcher-Access-9.9.zip")
	setFlags(t, game, docs, payload, "", true)
	*flagZip = z // the by-hand words name it (install doesn't read it)
	in := quietInst(payload)
	in.action = "update"
	in.game, in.docs = game, docs
	if code := in.loadPayload(); code >= 0 {
		t.Fatalf("payload: %d %s", code, strings.Join(in.u.report, "\n"))
	}
	code := in.install()
	if code != codeFailed || !in.refused {
		t.Fatalf("code %d refused %v", code, in.refused)
	}
	in.updateFailed() // says nothing more now
	said := strings.Join(in.u.report, "\n")
	for _, w := range []string{"1 of 3 files didn't copy right.", "Some of Witcher Access's files were already replaced", "To finish it, before you start the game again: unzip Witcher-Access-9.9.zip"} {
		if !strings.Contains(said, w) {
			t.Fatalf("not said %q:\n%s", w, said)
		}
	}
	for _, w := range []string{"Nothing was changed", "asked again", "Alt and Y", "permission"} {
		if strings.Contains(said, w) {
			t.Fatalf("said %q:\n%s", w, said)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(game, helperRel)); string(b) != "old helper" {
		t.Fatalf("the held file: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(game, contentRel)); string(b) != "new bundle" {
		t.Fatalf("the other file: %q", b)
	}
	if exists(filepath.Join(game, helperRel+".part")) {
		t.Fatal("a .part was left")
	}
}

func TestAsideName(t *testing.T) {
	for n, want := range map[string]bool{
		"nvdaControllerClient64.dll.old": true, "WitcherAccessSpeech.exe.old-2": true, "Update Witcher Access.exe.OLD": true,
		"WitcherAccessSpeech.exe.bak-20261201": false, "WitcherAccessSpeech.exe.wa-backup-1": false, "x.old-1": false, "x.old-10": false, "x.older": false,
	} {
		if asideName(n) != want {
			t.Error(n, !want)
		}
	}
}

// uninstall removes the files on the list, then the list; an .old it
// didn't move aside stays
func TestUninstallAsideListed(t *testing.T) {
	dir := t.TempDir()
	game, docs := filepath.Join(dir, "game"), filepath.Join(dir, "docs")
	hdir := filepath.Join(game, helperDirRel)
	put(t, filepath.Join(hdir, "a.dll.old"), "x")
	put(t, filepath.Join(hdir, "mine.dll.old"), "the player's")
	if err := noteAside(game, []string{filepath.Join(hdir, "a.dll.old"), filepath.Join(game, contentRel+".old")}); err != nil {
		t.Fatal(err)
	}
	if l := asideListed(hdir); len(l) != 1 || l[0] != "a.dll.old" {
		t.Fatalf("the list: %q", l)
	}
	in := &inst{u: newUI(nil), game: game, docs: docs, keys: &keyList{}}
	if code := in.uninstall(); code != codeDone {
		t.Fatal("uninstall:", code)
	}
	if exists(filepath.Join(hdir, "a.dll.old")) || exists(filepath.Join(hdir, asideListName)) {
		t.Fatal("the listed file or the list was left")
	}
	if !exists(filepath.Join(hdir, "mine.dll.old")) {
		t.Fatal("an unlisted .old was removed")
	}
}

// stageFile: a .part left by an earlier run (read-only, or a link, hard or
// symbolic) goes
// first and a new file is made; what a link pointed to is never written
func TestStageFileOldPart(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	put(t, src, "new")
	part := filepath.Join(dir, "game", "a.dll.part")
	put(t, part, "left")
	os.Chmod(part, 0o444)
	if _, err := stageFile(src, part); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(part); string(b) != "new" {
		t.Fatalf("%q", b)
	}
	target := filepath.Join(dir, "elsewhere.txt")
	put(t, target, "keep")
	os.Remove(part)
	if err := os.Symlink(target, part); err != nil {
		// symbolic links need a privilege: a hard link, which needs none
		if err := os.Link(target, part); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := stageFile(src, part); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "keep" {
		t.Fatalf("written through the link: %q", b)
	}
	if st, err := os.Lstat(part); err != nil || !st.Mode().IsRegular() {
		t.Fatal("not a new file", err)
	}
}
