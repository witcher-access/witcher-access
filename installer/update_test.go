package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"witcheraccess/speech/updsig"
)

const (
	newScript = `mods\modWitcherAccess\content\scripts\new.ws`
	oldScript = `mods\modWitcherAccess\content\scripts\old.ws`
)

// a fake game folder and Documents, as the -update run sees them
func updGame(t *testing.T) (game, docs string) {
	t.Helper()
	dir := t.TempDir()
	game, docs = filepath.Join(dir, "game"), filepath.Join(dir, "docs")
	put(t, filepath.Join(game, gameExeRel), "not really the game")
	put(t, filepath.Join(game, oldScript), "old")                                  // installed: an update
	put(t, filepath.Join(game, helperDirRel, noUpdateFile), "the player's choice") // kept over an update
	put(t, filepath.Join(docs, "The Witcher 3", "input.settings"), "[Exploration]\r\nIK_E=(Action=Interact)\r\n")
	return
}

func put(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

// the payload's files by their path inside it
func payloadFiles() map[string]string {
	body := "new script"
	sum := md5.Sum([]byte(body))
	return map[string]string{
		newScript:    body,
		manifestName: fmt.Sprintf("%s %d %s\r\n", hex.EncodeToString(sum[:]), len(body), newScript),
		keyListName:  "[Exploration]\r\n+IK_F9=(Action=WA_Test)\r\n",
	}
}

// a fake game folder, a payload and Documents
func fakeUpdate(t *testing.T) (game, docs, payload string) {
	t.Helper()
	game, docs = updGame(t)
	payload = filepath.Join(t.TempDir(), "payload")
	for rel, s := range payloadFiles() {
		put(t, filepath.Join(payload, rel), s)
	}
	return
}

// setFlags sets the hidden flags for one run and puts them back after
func setFlags(t *testing.T, game, docs, payload, zipPath string, update bool) {
	t.Helper()
	oldGame, oldDocs, oldND, oldVer, oldUpd, oldPay, oldZip, oldTest := *flagGame, *flagDocs, *flagNoDesktop, *flagGameVer, *flagUpdate, *flagPayload, *flagZip, *flagUpdateTest
	t.Cleanup(func() {
		*flagGame, *flagDocs, *flagNoDesktop, *flagGameVer, *flagUpdate, *flagPayload, *flagZip, *flagUpdateTest = oldGame, oldDocs, oldND, oldVer, oldUpd, oldPay, oldZip, oldTest
	})
	*flagGame, *flagDocs, *flagNoDesktop, *flagGameVer, *flagUpdate, *flagPayload, *flagZip, *flagUpdateTest = game, docs, true, "5.0.17.31492", update, payload, zipPath, false
}

// a quiet installer that reads no keys (a question would stop it)
func quietInst(payload string) *inst {
	in := &inst{u: newUI(nil), payload: payload}
	in.u.console = false
	in.u.in = bufio.NewReader(strings.NewReader(""))
	return in
}

// 598: -update asks nothing (any question here would read Escape and
// stop), copies, checks, merges the keys and says the version is installed
func TestUpdateMode(t *testing.T) {
	if gameRunning() {
		t.Skip("the game is running on this PC")
	}
	game, docs, payload := fakeUpdate(t)
	setFlags(t, game, docs, payload, "", true)
	in := quietInst(payload)
	if code := in.run(); code != codeDone {
		t.Fatalf("code %d, said:\n%s", code, strings.Join(in.u.report, "\n"))
	}
	if in.action != "update" {
		t.Fatal("action", in.action)
	}
	said := strings.Join(in.u.report, "\n")
	for _, w := range []string{"version " + version + ". Updating Witcher Access.", "Witcher Access " + version + " is installed. Start the game with the Witcher Access shortcut."} {
		if !strings.Contains(said, w) {
			t.Fatalf("not said: %q\nsaid:\n%s", w, said)
		}
	}
	if strings.Contains(said, "Enter to update") || strings.Contains(said, "Press Enter to go on") {
		t.Fatal("asked a question:", said)
	}
	if !exists(filepath.Join(game, newScript)) || exists(filepath.Join(game, oldScript)) {
		t.Fatal("the files weren't updated")
	}
	if !exists(filepath.Join(game, helperDirRel, noUpdateFile)) {
		t.Fatal("the update took the player's no-update-check choice away")
	}
	b, _ := os.ReadFile(filepath.Join(docs, "The Witcher 3", "input.settings"))
	if !strings.Contains(string(b), "WA_Test") || !strings.Contains(string(b), "Action=Interact") {
		t.Fatalf("keys: %q", b)
	}

	// the same folder without -update asks first (and Escape stops)
	game, docs, payload = fakeUpdate(t)
	setFlags(t, game, docs, payload, "", false)
	in = quietInst(payload)
	if code := in.run(); code != codeStopped {
		t.Fatal("without -update:", code)
	}
}

// 598: -update with a folder that isn't the game fails out loud, and says
// first that the player will be asked again, then what to run by hand
func TestUpdateModeNoGame(t *testing.T) {
	game, docs, payload := fakeUpdate(t)
	os.Remove(filepath.Join(game, gameExeRel))
	setFlags(t, game, docs, payload, "", true)
	in := quietInst(payload)
	if code := in.run(); code != codeFailed {
		t.Fatal(code)
	}
	in.updateFailed()
	said := strings.Join(in.u.report, "\n")
	again := strings.Index(said, "You'll be asked again the next time you close the game.")
	byHand := strings.Index(said, "To install it by hand, run Install Witcher Access in")
	if !strings.Contains(said, "There's no game at") || again < 0 || byHand < again {
		t.Fatal(said)
	}
}

// a release zip like make_release's: payload\ and the installer beside it,
// signed for version v with priv (nil: a fresh key's, which won't verify)
func signedZip(t *testing.T, dir, v string, signAs string, priv ed25519.PrivateKey) string {
	t.Helper()
	return signedZipFor(t, false, dir, v, signAs, priv)
}

// signedZipFor: the same, signed as an update test when test is set
func signedZipFor(t *testing.T, test bool, dir, v string, signAs string, priv ed25519.PrivateKey) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, body string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, body)
	}
	add("Install Witcher Access.exe", "the installer")
	for rel, s := range payloadFiles() {
		add("payload/"+filepath.ToSlash(rel), s)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	z := filepath.Join(dir, updsig.ZipName(v))
	if err := os.WriteFile(z, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, n, err := updsig.Digest(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	sig, err := updsig.SignFor(test, priv, signAs, n, sum)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(z+".sig", []byte(sig), 0o644); err != nil {
		t.Fatal(err)
	}
	return z
}

// testKey puts a test key in the built-in one's place for one test
func testKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	old := updateKey
	updateKey = func() ed25519.PublicKey { return pub }
	t.Cleanup(func() { updateKey = old })
	return priv
}

// fakeHelper: this test program as the installed helper, so the installed
// version reads as the installer's own (1.0.0.0, from its .syso)
func fakeHelper(t *testing.T, game string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(game, helperDirRel, helperExe), b, 0o755); err != nil {
		t.Fatal(err)
	}
	if v, err := fileVersion(filepath.Join(game, helperDirRel, helperExe)); err != nil || versionString(v) != "1.0.0.0" {
		t.Skip("the test program has no 1.0.0.0 version to stand in for the helper's:", v, err)
	}
}

// 598: -update -zip checks the zip's signature with the key built in, on a
// handle nobody can change the zip through, unpacks from it into a folder of
// its own, installs, and tidies up; nothing goes into the zip's folder
func TestUpdateZip(t *testing.T) {
	if gameRunning() {
		t.Skip("the game is running on this PC")
	}
	priv := testKey(t)
	game, docs := updGame(t)
	fakeHelper(t, game)
	zdir := filepath.Join(t.TempDir(), "WitcherAccess", "update", "9.9")
	z := signedZip(t, zdir, "9.9", "9.9", priv)
	setFlags(t, game, docs, "", z, true)
	in := quietInst("")
	code := in.run()
	said := strings.Join(in.u.report, "\n")
	if code != codeDone {
		t.Fatalf("code %d, said:\n%s", code, said)
	}
	for _, w := range []string{"Updating Witcher Access to version 9.9.", "Witcher Access 9.9 is installed."} {
		if !strings.Contains(said, w) {
			t.Fatalf("not said: %q\nsaid:\n%s", w, said)
		}
	}
	if !exists(filepath.Join(game, newScript)) || exists(filepath.Join(game, oldScript)) {
		t.Fatal("the files weren't updated")
	}
	// the zip was copied into the protected staging folder, checked there and
	// unpacked from that copy, which can't be removed while it is open
	staging := in.staging
	if staging == "" || !exists(staging) || strings.HasPrefix(strings.ToLower(staging), strings.ToLower(zdir)) {
		t.Fatal("staging:", staging)
	}
	copied := filepath.Join(staging, "update.zip")
	if !exists(copied) || !exists(filepath.Join(staging, "payload")) {
		t.Fatal("no copy or payload in", staging)
	}
	if err := os.Remove(copied); err == nil {
		t.Fatal("the checked copy could be removed while the installer had it open")
	}
	in.updateCleanUp()
	if exists(staging) || in.zipF != nil {
		t.Fatal("not tidied:", staging)
	}
	left, _ := os.ReadDir(zdir)
	if len(left) != 2 {
		t.Fatal("the zip's folder changed:", left)
	}
}

// 598: a version not newer than the installed one is refused, plainly, with
// nothing changed and nothing to retry
func TestUpdateZipNotNewer(t *testing.T) {
	priv := testKey(t)
	game, docs := updGame(t)
	fakeHelper(t, game)
	z := signedZip(t, t.TempDir(), "1.0", "1.0", priv)
	setFlags(t, game, docs, "", z, true)
	in := quietInst("")
	code := in.run()
	in.updateCleanUp()
	said := strings.Join(in.u.report, "\n")
	if code != codeStopped || !in.refused || !strings.Contains(said, "This update is Witcher Access 1.0, but Witcher Access 1.0 is installed already") {
		t.Fatalf("code %d, said:\n%s", code, said)
	}
	in.updateFailed()
	if strings.Contains(strings.Join(in.u.report, "\n"), "asked again") {
		t.Fatal("a refused update offered a retry")
	}
	if !exists(filepath.Join(game, oldScript)) || exists(filepath.Join(game, newScript)) {
		t.Fatal("something changed")
	}
}

// 598: a zip signed with another key, or for another version, changes
// nothing; the words are plain, then the retry and the by-hand steps
func TestUpdateZipBadSignature(t *testing.T) {
	testKey(t)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	for name, signAs := range map[string]string{"other key": "9.9", "other version": "9.8"} {
		priv := other
		if name == "other version" {
			priv = testKey(t)
		}
		game, docs := updGame(t)
		z := signedZip(t, t.TempDir(), "9.9", signAs, priv)
		setFlags(t, game, docs, "", z, true)
		in := quietInst("")
		code := in.run()
		in.updateCleanUp()
		in.updateFailed()
		said := strings.Join(in.u.report, "\n")
		if code != codeFailed || !strings.Contains(said, updateBadWords) || !strings.Contains(said, "You'll be asked again") || !strings.Contains(said, "To install it by hand, unzip "+filepath.Base(z)) {
			t.Fatalf("%s: code %d, said:\n%s", name, code, said)
		}
		if !exists(filepath.Join(game, oldScript)) || exists(filepath.Join(game, newScript)) {
			t.Fatal(name, ": something changed")
		}
		if strings.Contains(said, "ed25519") || strings.Contains(said, "signature:") {
			t.Fatal(name, ": technical words said:", said)
		}
	}
}

// 598: an update never asks for Windows' permission except from the
// installed updater in the game's folder (this test program isn't it)
func TestUpdateNoPermission(t *testing.T) {
	if isAdmin() {
		t.Skip("running with Windows' permission already")
	}
	game, docs := updGame(t)
	for _, z := range []string{"", filepath.Join(t.TempDir(), "Witcher-Access-9.9.zip")} {
		setFlags(t, game, docs, "", z, true)
		in := quietInst("")
		in.game = game
		code := in.needPermission(&os.PathError{Op: "open", Path: game, Err: os.ErrPermission})
		said := strings.Join(in.u.report, "\n")
		if code != codeFailed || !strings.Contains(said, "won't ask for") || !strings.Contains(said, "Nothing was changed.") || !strings.Contains(said, "To install it") || strings.Contains(said, "Alt and Y") {
			t.Fatalf("zip %q: code %d, said:\n%s", z, code, said)
		}
	}
}

func TestVoiceDirs(t *testing.T) {
	if isAdmin() {
		t.Skip("running with Windows' permission")
	}
	game, docs := updGame(t)
	setFlags(t, game, docs, "", "", false)
	if d := voiceDirs(`C:\p`); len(d) != 2 || d[0] != exeDir() {
		t.Fatal(d)
	}
	// 598: updating, never from the folder being updated: a copy of its
	// DLL in a folder of the run's own, the last run's removed
	setFlags(t, game, docs, "", `C:\x\Witcher-Access-9.9.zip`, true)
	tmp := t.TempDir()
	t.Setenv("TMP", tmp)
	if d := voiceDirs(`C:\p`); d != nil {
		t.Fatal("no DLL in the game, yet", d)
	}
	put(t, filepath.Join(game, helperDirRel, nvdaDLL), "the dll")
	d := voiceDirs(`C:\p`)
	if len(d) != 1 || !strings.HasPrefix(d[0], filepath.Join(tmp, voiceTemp)) {
		t.Fatal(d)
	}
	if b, err := os.ReadFile(filepath.Join(d[0], nvdaDLL)); err != nil || string(b) != "the dll" {
		t.Fatal(string(b), err)
	}
	if d2 := voiceDirs(`C:\p`); len(d2) != 1 || d2[0] == d[0] || exists(d[0]) {
		t.Fatal("the last copy:", d, d2)
	}
	if inProgramFiles(game) {
		t.Fatal("a temporary folder in Program Files?", game)
	}
	if pf := os.Getenv("ProgramFiles"); pf != "" && !inProgramFiles(filepath.Join(pf, "Steam", "x")) {
		t.Fatal("Program Files not known")
	}
}

func TestStagingDir(t *testing.T) {
	d, err := stagingDir()
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(d)
	e, err := os.ReadDir(d)
	if err != nil || len(e) != 0 {
		t.Fatal(e, err)
	}
	if !strings.Contains(filepath.Base(d), "WitcherAccess-update-") {
		t.Fatal(d)
	}
}

func TestShortVersion(t *testing.T) {
	for v, want := range map[[4]int]string{{1, 1, 0, 0}: "1.1", {1, 0, 2, 0}: "1.0.2", {2, 0, 0, 1}: "2.0.0.1", {1, 0, 0, 0}: "1.0"} {
		if got := shortVersion(v); got != want {
			t.Errorf("%v: %q", v, got)
		}
	}
}

// 598: the update-test key and statement are taken only with -updatetest; a
// normal update refuses a test-signed zip, and a test refuses a real one
func TestUpdateZipTestKey(t *testing.T) {
	if gameRunning() {
		t.Skip("the game is running on this PC")
	}
	rpriv := testKey(t)
	tpub, tpriv, _ := ed25519.GenerateKey(rand.Reader)
	old := updateTestKey
	updateTestKey = func() ed25519.PublicKey { return tpub }
	t.Cleanup(func() { updateTestKey = old })
	for _, c := range []struct {
		name       string
		signTest   bool
		priv       ed25519.PrivateKey
		flagTest   bool
		wantPassed bool
	}{
		{"test-signed, normal update", true, tpriv, false, false},
		{"test key, release statement, normal update", false, tpriv, false, false},
		{"real-signed, test mode", false, rpriv, true, false},
		{"real key, test statement, test mode", true, rpriv, true, false},
		{"test-signed, test mode", true, tpriv, true, true},
		{"real-signed, normal update", false, rpriv, false, true},
	} {
		game, docs := updGame(t)
		fakeHelper(t, game)
		z := signedZipFor(t, c.signTest, t.TempDir(), "9.9", "9.9", c.priv)
		setFlags(t, game, docs, "", z, true)
		*flagUpdateTest = c.flagTest
		in := quietInst("")
		code := in.run()
		in.updateCleanUp()
		if code != codeDone {
			in.updateFailed()
		}
		said := strings.Join(in.u.report, "\n")
		installed := exists(filepath.Join(game, newScript))
		if c.wantPassed != (code == codeDone) || c.wantPassed != installed {
			t.Fatalf("%s: code %d, installed %v, said:\n%s", c.name, code, installed, said)
		}
		if !c.wantPassed && !strings.Contains(said, updateBadWords) {
			t.Fatalf("%s: said:\n%s", c.name, said)
		}
		if !c.wantPassed && c.flagTest && (strings.Contains(said, "asked again") || !strings.Contains(said, "This was an update test")) {
			t.Fatalf("%s: a refused test offered a retry:\n%s", c.name, said)
		}
	}
}

// 598: when the installed helper's version can't be read, nothing is
// installed: it can't be told whether the update is newer
func TestUpdateZipUnreadableVersion(t *testing.T) {
	priv := testKey(t)
	game, docs := updGame(t) // no helper: its version can't be read
	z := signedZip(t, t.TempDir(), "9.9", "9.9", priv)
	setFlags(t, game, docs, "", z, true)
	in := quietInst("")
	code := in.run()
	in.updateCleanUp()
	said := strings.Join(in.u.report, "\n")
	if code != codeFailed || !strings.Contains(said, "couldn't read which version of Witcher Access is installed") {
		t.Fatalf("code %d, said:\n%s", code, said)
	}
	if !exists(filepath.Join(game, oldScript)) || exists(filepath.Join(game, newScript)) {
		t.Fatal("something changed")
	}
}

// 598: the updater asks for Windows' permission only when the player can't
// change it or its folder
func TestUpdaterChangeable(t *testing.T) {
	if isAdmin() {
		t.Skip("running with Windows' permission")
	}
	mine := filepath.Join(t.TempDir(), "updater.exe")
	put(t, mine, "x")
	if err := changeable(mine); !errors.Is(err, errUpdaterChangeable) {
		t.Fatal("a file of the player's own passed:", err)
	}
	sys := filepath.Join(os.Getenv("SystemRoot"), "System32", "notepad.exe")
	if !exists(sys) {
		t.Skip("no", sys)
	}
	if err := changeable(sys); err != nil {
		t.Fatal("a protected file was taken as changeable:", err)
	}
}

// 598: the installed updater does -update -zip only, never -payload, an
// install, an uninstall or a version check
func TestUpdaterModes(t *testing.T) {
	game, docs := updGame(t)
	if runningAsUpdater() {
		t.Fatal("the test program taken for the updater")
	}
	z := `C:\x\Witcher-Access-9.9.zip`
	for _, c := range []struct {
		name  string
		set   func()
		wrong bool
	}{
		{"update with a zip", func() {}, false},
		{"update test", func() { *flagUpdateTest = true }, false},
		{"elevated", func() { *flagElevated = true }, false},
		{"no zip", func() { *flagZip = "" }, true},
		{"no update", func() { *flagUpdate = false }, true},
		{"a payload", func() { *flagPayload = `C:\p` }, true},
		{"a version check", func() { *flagCheckVer = `C:\x.exe` }, true},
		{"uninstall", func() { *flagUninstall = true }, true},
	} {
		setFlags(t, game, docs, "", z, true)
		oldE, oldC, oldU := *flagElevated, *flagCheckVer, *flagUninstall
		c.set()
		if got := updaterModeWrong(); got != c.wrong {
			t.Errorf("%s: wrong %v", c.name, got)
		}
		*flagElevated, *flagCheckVer, *flagUninstall = oldE, oldC, oldU
	}
}

// 598: after an update, keys that can't be saved are asked about again
// ("Close the game, then press Enter to try again"); stopping says the
// files are in and how to set the keys from the zip, never "run the update
// again" or "asked again"
func TestUpdateZipKeysUnsaved(t *testing.T) {
	if gameRunning() {
		t.Skip("the game is running on this PC")
	}
	priv := testKey(t)
	game, docs := updGame(t)
	fakeHelper(t, game)
	put(t, filepath.Join(docs, "The Witcher 3", "input.settings.wa-new", "x"), "x") // the new key file can't be written
	z := signedZip(t, t.TempDir(), "9.9", "9.9", priv)
	setFlags(t, game, docs, "", z, true)
	in := quietInst("")
	code := in.run()
	in.updateCleanUp()
	if code != codeDone {
		in.updateFailed()
	}
	said := strings.Join(in.u.report, "\n")
	if code != codeFailed || !exists(filepath.Join(game, newScript)) {
		t.Fatalf("code %d, said:\n%s", code, said)
	}
	for _, w := range []string{"Close the game, then press Enter to try again", "Witcher Access 9.9's files are installed, but your keys weren't set.", "To set them: unzip " + filepath.Base(z)} {
		if !strings.Contains(said, w) {
			t.Fatalf("not said: %q\nsaid:\n%s", w, said)
		}
	}
	for _, w := range []string{"asked again", "run this again", "Run the update again"} {
		if strings.Contains(said, w) {
			t.Fatalf("said %q:\n%s", w, said)
		}
	}
}

// 598: when the copy with Windows' permission can't be followed, this
// window says so and what to do, and asks nothing more
func TestLostCopy(t *testing.T) {
	game, docs := updGame(t)
	for _, c := range []struct {
		action, zip, want string
	}{
		{"uninstall", "", "Your keys were taken away already."},
		{"update", `C:\x\Witcher-Access-9.9.zip`, "install it by hand: unzip Witcher-Access-9.9.zip"},
		{"install", "", "run this installer again"},
	} {
		setFlags(t, game, docs, "", c.zip, c.zip != "")
		in := quietInst("")
		in.action = c.action
		code := in.lostCopy()
		said := strings.Join(in.u.report, "\n")
		if code != codeFailed || !in.refused || !strings.Contains(said, "starts nothing more") || !strings.Contains(said, c.want) {
			t.Fatalf("%s: code %d, said:\n%s", c.action, code, said)
		}
	}
}
