// Updates (build 598): the parts that need no network. online.go finds and
// downloads a release; this keeps the update folder tidy and says what
// happened. The signature, the locked handle and the safe unpacking are in
// updsig, shared with the installer and the sign tool.
//
// A release is installed only when its zip's signature checks against
// updsig.PublicKey: an Ed25519 signature over a labelled statement of the
// version, the zip's name, its size and its SHA-256 (updsig.Statement), made
// by tools/release/sign with the private key, which never leaves the
// maintainer's PC. A zip that fails is deleted and nothing is installed.
//
// The update folder: %LOCALAPPDATA%\WitcherAccess\update\<version>\, holding
// Witcher-Access-<version>.zip and its .sig. The helper starts the installed
// updater (the game's WitcherAccessSpeech\Update Witcher Access.exe, put
// there by every install from 598 on) with the zip's path: the updater
// checks the zip again itself, on a handle nobody can change, and unpacks
// it from that handle. Only where there is no updater yet (an install by
// hand without it) and the game's folder needs no Windows permission is the
// zip unpacked here (unpacked\) and its own installer started. At its start
// the helper removes the folders of its own version and older ones; a newer
// one is kept (a zip already downloaded and signed is not downloaded again).
//
// The hidden flag -updatetest <path to Witcher-Access-X.Y.zip> (never shown
// to players; RELEASING.md, "Testing an update on your own PC"): no GitHub
// check and no download. The zip and its .sig beside it are copied into the
// update folder as if downloaded, and from then on everything runs as for a
// release found on GitHub: the notice after the main menu, the question when
// the game closes, the installed updater (or the unpacked installer). Two
// things differ besides where the zip comes from: the signature must be the
// update-test key's over the test statement (updsig.TestPublicKey; a
// test-signed zip is refused by every normal update, and a real-signed one
// by the test), and the installer is passed -updatetest so it takes that
// signature too. A test zip that fails is refused and deleted, and nothing
// more is asked until the helper is started with -updatetest again.
package main

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"witcheraccess/speech/updsig"
)

const (
	maxUpdateBytes = updsig.MaxZipBytes // a release zip over 1 GB is refused before it is downloaded
	maxSigBytes    = updsig.MaxSigBytes
	unpackedDir    = "unpacked"
	installerExe   = "Install Witcher Access.exe"
	updaterExe     = "Update Witcher Access.exe" // the installer's copy in the game's WitcherAccessSpeech folder
)

// zipName: the release zip's name for a version
func zipName(v string) string { return updsig.ZipName(v) }

// publicKey: updsig.PublicKey, decoded; tests may put their own in its place
var publicKey = func() ed25519.PublicKey { return updsig.Key() }

// testPublicKey: updsig.TestPublicKey, the update test's key: only a
// -updatetest run takes a zip signed with it, and then nothing else
var testPublicKey = func() ed25519.PublicKey { return updsig.TestKey() }

// updateRoot: %LOCALAPPDATA%\WitcherAccess\update
func updateRoot() (string, error) {
	d, err := os.UserCacheDir() // %LocalAppData% on Windows
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "WitcherAccess", "update"), nil
}

// cleanUpdates: the folders of my version and older ones (an update is
// installed once the helper runs as its version). A newer one is kept;
// anything that isn't a version's folder is left alone. Returns what was
// removed.
func cleanUpdates(root, mine string) (gone []string, err error) {
	es, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range es {
		v := e.Name()
		if !e.IsDir() || !versionRe.MatchString(v) || !versionRe.MatchString(mine) || newerVersion(v, mine) {
			continue
		}
		if rerr := os.RemoveAll(filepath.Join(root, v)); rerr != nil {
			err = rerr
			continue
		}
		gone = append(gone, v)
	}
	return gone, err
}

// asideListName: the installer's list of the files it moved aside in the
// helper's folder because they were in use (598)
const asideListName = "moved-aside.txt"

// cleanAside: the files the installer's list names in dir (name.old,
// name.old-2 to -9, in dir itself), then the list; nothing else, and only
// in the helper's own WitcherAccessSpeech folder. A file still in use stays
// on the list until the next start. Returns what was removed.
func cleanAside(dir string) (gone []string, err error) {
	if !strings.EqualFold(filepath.Base(filepath.Clean(dir)), "WitcherAccessSpeech") {
		return nil, nil
	}
	list := filepath.Join(dir, asideListName)
	b, err := os.ReadFile(list)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var left []string
	for _, l := range strings.Split(string(b), "\n") {
		n := strings.TrimSpace(l)
		if n == "" || n != filepath.Base(n) || strings.ContainsAny(n, `/\:`) || !asideName(n) {
			continue // not one the installer writes
		}
		rerr := os.Remove(filepath.Join(dir, n))
		switch {
		case rerr == nil:
			gone = append(gone, n)
		case os.IsNotExist(rerr):
		default:
			err = rerr
			left = append(left, n)
		}
	}
	if len(left) == 0 {
		if rerr := os.Remove(list); rerr != nil && err == nil {
			err = rerr
		}
		return gone, err
	}
	if werr := os.WriteFile(list, []byte(strings.Join(left, "\r\n")+"\r\n"), 0o644); werr != nil && err == nil {
		err = werr
	}
	return gone, err
}

// asideName: a name the installer's moveAside gives
func asideName(n string) bool {
	l := strings.ToLower(n)
	if strings.HasSuffix(l, ".old") {
		return len(l) > len(".old")
	}
	i := strings.LastIndex(l, ".old-")
	return i > 0 && len(l) == i+len(".old-")+1 && l[i+5] >= '2' && l[i+5] <= '9'
}

// updateTestFlag: the zip after the hidden -updatetest flag, or ""
func updateTestFlag(args []string) string {
	for i, a := range args {
		if strings.EqualFold(strings.TrimLeft(a, "-/"), "updatetest") && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// testUpdate (-updatetest): src, which must be named Witcher-Access-<version>.zip
// with its .sig beside it, copied with the .sig into root\<version>\ as if
// downloaded; the release it stands for. Its signature isn't checked here:
// it is checked when the player says yes, as for a download.
func testUpdate(src, root string) (release, error) {
	v, ok := updsig.VersionOf(filepath.Base(src))
	if !ok {
		return release{}, fmt.Errorf("%q isn't a release zip's name (Witcher-Access-<version>.zip)", filepath.Base(src))
	}
	dir := filepath.Join(root, v)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return release{}, err
	}
	dst := filepath.Join(dir, zipName(v))
	zn, err := copySmall(src, dst, maxUpdateBytes)
	if err != nil {
		return release{}, fmt.Errorf("the zip: %w", err)
	}
	sn, err := copySmall(src+".sig", dst+".sig", maxSigBytes)
	if err != nil {
		os.Remove(dst)
		return release{}, fmt.Errorf("the .sig: %w", err)
	}
	return release{version: v, tag: "v" + v, zipSize: zn, sigSize: sn, test: true}, nil
}

// copySmall: src to dst (through dst.part), refusing an empty file or one
// over max bytes; the bytes copied. src and dst the same file: left as it is.
func copySmall(src, dst string, max int64) (int64, error) {
	si, err := os.Stat(src)
	if err != nil {
		return 0, err
	}
	if !si.Mode().IsRegular() || si.Size() <= 0 || si.Size() > max {
		return 0, fmt.Errorf("%s is %d bytes, not 1 to %d", src, si.Size(), max)
	}
	if di, err := os.Stat(dst); err == nil && os.SameFile(si, di) {
		return si.Size(), nil
	}
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	part := dst + ".part"
	out, err := os.Create(part)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, io.LimitReader(in, max+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && (n > max || n != si.Size()) {
		err = errors.New(src + " changed while it was copied")
	}
	if err == nil {
		err = os.Rename(part, dst)
	}
	if err != nil {
		os.Remove(part)
		return 0, err
	}
	return n, nil
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// gameDirOf: the game's folder from its witcher3.exe (<game>\bin\x64_dx12\)
func gameDirOf(exe string) string {
	return filepath.Dir(filepath.Dir(filepath.Dir(exe)))
}

// ---------------------------------------------------------------- the words

// readyWords: said once at the main menu when a newer release is out
func readyWords(v string) string {
	return "Witcher Access " + v + " is ready. When you close the game, you'll be asked to install it."
}

// askWords: the question when the game has closed
func askWords(v string) string {
	return "Witcher Access " + v + " is ready to install. Enter installs it now. Escape asks again next time. N stops these questions. F1 says this again. On a controller, A installs and B asks next time."
}

const (
	laterWords      = "Not now. You'll be asked again the next time you close the game."
	installingWords = "Installing. The installer speaks next."
	stoppedWords    = "Download stopped. Nothing was installed. You'll be asked again the next time you close the game."
	badSigWords     = "The download failed its safety check, so it may not be the real Witcher Access. It was deleted and nothing was installed. You'll be asked again the next time you close the game."
	tooBigWords     = "The update is far bigger than an update should be, so it wasn't downloaded. Nothing was installed. Download Witcher Access from its Nexus page instead."
	notFrontWords   = "The update question is open, but Windows kept another window in front. Press Alt and Tab to reach the window called Witcher Access update."
	checkingWords   = "Checking the update."
	startingWords   = "The installer is starting."
	gameOnWords     = "The update is downloaded. It installs when you close the game."
	gameStartWords  = "The update question closed because the game started. You'll be asked again the next time you close the game."
	offFailWords    = "The setting couldn't be saved, so you'll be asked again the next time you close the game."
)

// byHandWords: the update is checked and unpacked in dir, but there is no
// installed updater and the game's folder needs Windows' permission, which
// the helper doesn't ask for: the player runs the installer
func byHandWords(dir string) string {
	return "The update is downloaded and checked, but installing it needs Windows' permission. Nothing was installed yet. To install it, run Install Witcher Access in " + spokenFolder(dir) + "."
}

// brokeWords: the download or the unpacking failed part way
func brokeWords(why string) string {
	return "The download didn't finish: " + why + ". Nothing was installed. You'll be asked again the next time you close the game."
}

// testRefusedWords: -updatetest's zip was refused; no more questions until
// the helper is started with -updatetest again
func testRefusedWords(why string) string {
	return "The test update was refused: " + why + ". Nothing was installed. There are no more update questions until the helper is started with update test again."
}

// offWords: N was pressed; where says where noupdatecheck.txt went
func offWords(where string) string {
	return "No more update questions. To have them again, delete the file noupdatecheck.txt in " + where + ". The choice stays when you install a new version."
}

// startWords: the download begins
func startWords(v string, size int64) string {
	mb := (size + (1<<20 - 1)) >> 20
	return fmt.Sprintf("Downloading Witcher Access %s, %d megabytes. Escape, or B on a controller, stops it.", v, mb)
}

// noInstallerWords: the installer couldn't be started
const noInstallerWords = "The installer didn't start. Nothing was installed. You'll be asked again the next time you close the game."

// spokenFolder: a folder read in words ("drive C, Users, ...")
func spokenFolder(p string) string {
	p = strings.TrimRight(p, `\/`)
	parts := strings.FieldsFunc(p, func(r rune) bool { return r == '\\' || r == '/' })
	if len(parts) > 0 && len(parts[0]) == 2 && parts[0][1] == ':' {
		parts[0] = "drive " + strings.ToUpper(parts[0][:1])
	}
	return strings.Join(parts, ", ")
}
