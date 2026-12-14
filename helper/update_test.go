package main

// Tests for update.go (598): finding the installer, the update folder's
// tidying, the words. The signature, the lock and the safe unzip are tested
// in updsig; the downloads in online_test.go.

import (
	"bytes"
	"crypto/ed25519"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"witcheraccess/speech/updsig"
)

// the helper's own key is a real one (make_release.py checks the same)
func TestPublicKeyBuiltIn(t *testing.T) {
	k := publicKey()
	if len(k) != ed25519.PublicKeySize || bytes.Equal(k, make([]byte, ed25519.PublicKeySize)) {
		t.Fatalf("the built-in update key isn't a key: %q", updsig.PublicKey)
	}
}

func TestFindInstaller(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "top"), 0o755)
	os.WriteFile(filepath.Join(root, "top", installerExe), []byte("MZ"), 0o644)
	if findInstaller(filepath.Join(root, "top")) != filepath.Join(root, "top", installerExe) {
		t.Error("the installer at the top not found")
	}
	// the installer in the zip's one folder is found too
	d := filepath.Join(root, "nested")
	os.MkdirAll(filepath.Join(d, "Witcher Access 9.9"), 0o755)
	os.WriteFile(filepath.Join(d, "Witcher Access 9.9", installerExe), []byte("MZ"), 0o644)
	if findInstaller(d) != filepath.Join(d, "Witcher Access 9.9", installerExe) {
		t.Error("the installer in the zip's folder not found")
	}
	if findInstaller(filepath.Join(root, "link")) != "" {
		t.Error("an installer found where there is none")
	}
}

func TestCleanUpdates(t *testing.T) {
	root := t.TempDir()
	for _, v := range []string{"0.9", "1.0", "1.1", "2.0"} {
		os.MkdirAll(filepath.Join(root, v, unpackedDir), 0o755)
	}
	os.MkdirAll(filepath.Join(root, "notes"), 0o755)
	os.WriteFile(filepath.Join(root, "1.0.txt"), nil, 0o644)
	gone, err := cleanUpdates(root, "1.0")
	if err != nil {
		t.Fatal(err)
	}
	// older ones and its own (the helper runs as 1.0, so 1.0 is installed)
	if strings.Join(gone, ",") != "0.9,1.0" {
		t.Errorf("removed %v", gone)
	}
	for _, keep := range []string{"1.1", "2.0", "notes", "1.0.txt"} {
		if !exists(filepath.Join(root, keep)) {
			t.Errorf("%s removed", keep)
		}
	}
	// "1.0.0" is the same release as "1.0"
	os.MkdirAll(filepath.Join(root, "1.0.0"), 0o755)
	if gone, _ := cleanUpdates(root, "1.0"); strings.Join(gone, ",") != "1.0.0" {
		t.Errorf("1.0.0: removed %v", gone)
	}
	if gone, err := cleanUpdates(filepath.Join(root, "missing"), "1.0"); err != nil || len(gone) != 0 {
		t.Errorf("no folder: %v %v", gone, err)
	}
}

func TestUpdateWords(t *testing.T) {
	if got := readyWords("1.1"); got != "Witcher Access 1.1 is ready. When you close the game, you'll be asked to install it." {
		t.Error(got)
	}
	if got := askWords("1.1"); got != "Witcher Access 1.1 is ready to install. Enter installs it now. Escape asks again next time. N stops these questions. F1 says this again. On a controller, A installs and B asks next time." {
		t.Error(got)
	}
	if got := startWords("1.1", 200<<20+1); !strings.Contains(got, "201 megabytes") {
		t.Error(got)
	}
	if got := spokenFolder(`C:\Users\Jo\AppData\Local\WitcherAccess\update\1.1\unpacked\`); got != "drive C, Users, Jo, AppData, Local, WitcherAccess, update, 1.1, unpacked" {
		t.Error(got)
	}
	if got := gameDirOf(`D:\Games\The Witcher 3\bin\x64_dx12\witcher3.exe`); got != `D:\Games\The Witcher 3` {
		t.Error(got)
	}
	if zipName("1.1") != "Witcher-Access-1.1.zip" {
		t.Error(zipName("1.1"))
	}
	for _, v := range []string{"1.0", "1.0.1", "10.20.30.40"} {
		if !versionRe.MatchString(v) {
			t.Errorf("%q isn't a version", v)
		}
	}
	for _, v := range []string{"1", "v1.0", "1.0-beta", "1..0", "1.0.0.0.0", "", "1.0\n"} {
		if versionRe.MatchString(v) {
			t.Errorf("%q is a version", v)
		}
	}
	// nothing the player hears is a raw error or a path with backslashes
	for _, w := range []string{laterWords, installingWords, stoppedWords, badSigWords, tooBigWords, notFrontWords, checkingWords,
		startingWords, gameOnWords, gameStartWords, offFailWords, noInstallerWords, byHandWords(`C:\Users\Jo\AppData\Local\WitcherAccess\update\1.1\unpacked`)} {
		if strings.Contains(w, `\`) || strings.Contains(strings.ToLower(w), "error") {
			t.Errorf("technical words: %q", w)
		}
	}
}

// 598: what the installer listed as moved aside goes at the next start,
// then the list; nothing unlisted, nothing outside the folder, and nothing
// in a folder not named WitcherAccessSpeech
func TestCleanAside(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "WitcherAccessSpeech")
	os.Mkdir(dir, 0o755)
	listed := []string{"nvdaControllerClient64.dll.old", "WitcherAccessSpeech.exe.old-2", "Update Witcher Access.exe.old"}
	kept := []string{"WitcherAccessSpeech.exe", "WitcherAccessSpeech.exe.bak-20261201", "WitcherAccessSpeech.ini.wa-backup-1", "notes.old", "x.old-1"}
	for _, n := range append(append([]string{}, listed...), kept...) {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(filepath.Dir(dir), "outside.dll.old")
	os.WriteFile(outside, []byte("x"), 0o644)
	list := strings.Join(listed, "\r\n") + "\r\nx.old-1\r\nWitcherAccessSpeech.exe\r\n..\\outside.dll.old\r\ngone.dll.old\r\n"
	os.WriteFile(filepath.Join(dir, asideListName), []byte(list), 0o644)

	// the same in a folder with another name: nothing
	other := filepath.Join(t.TempDir(), "helper")
	os.Mkdir(other, 0o755)
	os.WriteFile(filepath.Join(other, "a.dll.old"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(other, asideListName), []byte("a.dll.old\r\n"), 0o644)
	if got, err := cleanAside(other); got != nil || err != nil {
		t.Fatal(got, err)
	}
	if _, err := os.Stat(filepath.Join(other, "a.dll.old")); err != nil {
		t.Fatal("removed outside WitcherAccessSpeech")
	}

	got, err := cleanAside(dir)
	if err != nil || len(got) != len(listed) {
		t.Fatal(got, err)
	}
	for _, n := range append(listed, asideListName) {
		if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
			t.Error("left:", n)
		}
	}
	for _, p := range append([]string{outside}, kept...) {
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		if _, err := os.Stat(p); err != nil {
			t.Error("removed:", p)
		}
	}
	if got, err := cleanAside(dir); got != nil || err != nil { // no list: nothing
		t.Fatal(got, err)
	}
}
