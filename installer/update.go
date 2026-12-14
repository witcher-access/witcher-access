package main

// The installer's -update mode (598). The speech helper downloaded a signed
// update from GitHub into %LocalAppData%\WitcherAccess\update\<version>\, the
// player said yes when the game closed, and the helper started this
// installer's installed copy (the game's WitcherAccessSpeech\Update Witcher
// Access.exe, from every install since 598) with
//
//	-update -zip <the zip> -game <the game's folder>
//
// then closed. The helper's folder in LocalAppData is the player's own, so
// nothing in it is trusted: the zip must be on a fixed drive of this PC (not
// a network share, WebDAV, a mapped network drive or a removable drive); it
// is opened so nobody can change it (updsig.OpenLocked) and copied into a
// new folder of the installer's own (with Windows' permission: one only
// administrators and Windows itself can change), hashed while it is copied;
// the signature is checked against that hash with the key built into this
// program, and the payload is unpacked only from that copy, on the handle
// that wrote it. A version not newer than the installed one is refused, and
// so is an update when the installed version can't be read. Nothing is
// written into the player's LocalAppData folder (the helper tidies it at its
// next start), and while running with Windows' permission no DLL is loaded
// from a folder the player can change (voiceDirs). Everything else is the
// usual update: the same checks, copy, file check and key merge.
//
// -updatetest (passed by the helper when it was started with -updatetest,
// RELEASING.md): the zip must be signed with the update-test key over the
// test statement (updsig.TestPublicKey), and nothing else is taken; without
// the flag a test-signed zip is refused. Everything else is the same.
//
// -update without -zip is the fallback for a game folder without the
// installed updater: the helper starts the zip's own installer, unpacked,
// only where the game's folder needs no Windows permission; this installer
// then won't ask for that permission either.

import (
	"archive/zip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"witcheraccess/speech/updsig"
)

const (
	noUpdateFile = "noupdatecheck.txt"         // the helper's switch for update checks; kept over installs, removed on uninstall
	updaterExe   = "Update Witcher Access.exe" // this installer's copy in the game's WitcherAccessSpeech folder (in the manifest)
)

// updateKey: the public update key built in; tests may put their own in its
// place
var updateKey = func() ed25519.PublicKey { return updsig.Key() }

// updateTestKey: the update-test key built in (-updatetest only); tests may
// put their own in its place
var updateTestKey = func() ed25519.PublicKey { return updsig.TestKey() }

// reopenConsole: a program started with a new console by another program
// gets that program's standard handles (here, none), so the keyboard and the
// window's text are opened by name
func reopenConsole() {
	var mode uint32
	if windows.GetConsoleMode(windows.Handle(os.Stdin.Fd()), &mode) == nil {
		return
	}
	open := func(name string, std uint32) *os.File {
		h, err := windows.CreateFile(windows.StringToUTF16Ptr(name),
			windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
			nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			return nil
		}
		windows.SetStdHandle(std, h)
		return os.NewFile(uintptr(h), name)
	}
	if f := open("CONIN$", windows.STD_INPUT_HANDLE); f != nil {
		os.Stdin = f
	}
	if f := open("CONOUT$", windows.STD_OUTPUT_HANDLE); f != nil {
		os.Stdout = f
		os.Stderr = f
		windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(f.Fd()))
	}
}

// waitHelpers: the helpers still running from dir after up to wait. 598:
// each is waited for on its own handle, so it has really ended (its files
// are free only then), and so is one whose folder Windows won't say: it may
// be this folder's, part way through closing.
func waitHelpers(dir string, wait time.Duration) []proc {
	end := time.Now().Add(wait)
	for {
		var ws []proc
		for _, p := range processes(helperExe) {
			if p.path == "" || strings.EqualFold(filepath.Dir(p.path), filepath.Clean(dir)) {
				ws = append(ws, p)
			}
		}
		if len(ws) == 0 {
			return nil
		}
		if time.Now().After(end) {
			return helpersIn(dir)
		}
		for _, p := range ws {
			waitEnd(p.pid, time.Until(end))
		}
	}
}

// waitEnd: up to d for process pid to end (a short pause when it can't be
// opened: gone already, or not this user's)
func waitEnd(pid uint32, d time.Duration) {
	if d <= 0 {
		return
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		time.Sleep(min(d, 250*time.Millisecond))
		return
	}
	defer windows.CloseHandle(h)
	windows.WaitForSingleObject(h, uint32(d/time.Millisecond)+1)
}

// voiceDirs: where the NVDA DLL may be loaded from. Normally beside this
// program and in its payload. When updating, the game's own
// WitcherAccessSpeech folder's DLL: without Windows' permission a copy of
// it, in a folder of this run's own (598: loaded from the folder being
// updated, it couldn't be replaced); with Windows' permission the DLL
// itself, and only where Windows protects that folder (Program Files),
// never from a folder the player can change. Otherwise none (the Windows
// voice speaks).
func voiceDirs(payload string) []string {
	admin := isAdmin()
	if !admin && !*flagUpdate {
		return []string{exeDir(), filepath.Join(payload, helperDirRel)}
	}
	if *flagGame == "" {
		return nil
	}
	d := filepath.Join(*flagGame, helperDirRel)
	if !admin {
		if c := voiceCopy(d, os.TempDir()); c != "" {
			return []string{c}
		}
		return nil
	}
	if !inProgramFiles(d) {
		return nil
	}
	return []string{d}
}

const (
	nvdaDLL   = "nvdaControllerClient64.dll"
	voiceTemp = "WitcherAccess-voice-" // voiceCopy's folders in the temp folder
)

// voiceCopy: the NVDA DLL in dir copied into a new folder in tmp, or ""
// when there is none. Older such folders go first (one whose DLL is still
// loaded stays until a later run).
func voiceCopy(dir, tmp string) string {
	old, _ := filepath.Glob(filepath.Join(tmp, voiceTemp+"*"))
	for _, o := range old {
		os.RemoveAll(o)
	}
	if !exists(filepath.Join(dir, nvdaDLL)) {
		return ""
	}
	d, err := os.MkdirTemp(tmp, voiceTemp)
	if err != nil {
		return ""
	}
	if _, err := stageFile(filepath.Join(dir, nvdaDLL), filepath.Join(d, nvdaDLL)); err != nil {
		os.RemoveAll(d)
		return ""
	}
	return d
}

// inProgramFiles: p is inside Program Files (or its x86 twin), which only
// administrators can change
func inProgramFiles(p string) bool {
	p = strings.ToLower(filepath.Clean(p)) + `\`
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_ProgramFiles, windows.FOLDERID_ProgramFilesX86} {
		pf, err := windows.KnownFolderPath(id, 0)
		if err == nil && pf != "" && strings.HasPrefix(p, strings.ToLower(filepath.Clean(pf))+`\`) {
			return true
		}
	}
	return false
}

// updateVersion: the version the -zip's name says (checked against its
// signature in openUpdate), or ""
func updateVersion() string {
	v, _ := updsig.VersionOf(filepath.Base(*flagZip))
	return v
}

// readSmall: a small file whole, refusing one over max bytes
func readSmall(p string, max int64) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err == nil && int64(len(b)) > max {
		err = fmt.Errorf("%s is over %d bytes", p, max)
	}
	return b, err
}

const updateBadWords = "The update failed its safety check, so it may not be the real Witcher Access. Nothing was changed."

const updateMissingWords = "The update's files are missing, so nothing was changed."

// openUpdate: the -zip, which must be on a fixed drive of this PC, opened so
// nobody can change it and copied into a new folder of the installer's own,
// hashed while it is copied; the signature is checked against that hash
// with the key built in (with -updatetest, the update-test key), and the
// copy, still open on the handle that wrote it, is what is unpacked later.
// Returns -1 to go on, else an exit code.
func (in *inst) openUpdate() int {
	u := in.u
	z := *flagZip
	v, ok := updsig.VersionOf(filepath.Base(z))
	if !ok {
		u.note("update: " + z + " isn't a release zip's name")
		u.say(updateBadWords)
		return codeFailed
	}
	sig, err := readSmall(z+".sig", updsig.MaxSigBytes)
	if err != nil {
		u.note("update: the .sig: " + err.Error())
		u.say(updateMissingWords)
		return codeFailed
	}
	src, err := updsig.OpenLocked(z)
	if err != nil {
		u.note("update: " + err.Error())
		u.say(updateMissingWords)
		return codeFailed
	}
	defer src.Close()
	if err := onFixedDrive(src); err != nil {
		u.note("update: " + z + ": " + err.Error())
		u.say("The update isn't on a drive inside this PC, so it wasn't used. Nothing was changed.")
		return codeFailed
	}
	dir, err := stagingDir()
	if err != nil {
		u.note("update: the folder to copy it into: " + err.Error())
		u.say("The installer couldn't make a folder to unpack the update in. Nothing was changed.")
		return codeFailed
	}
	in.staging = dir
	f, size, sum, err := copyHashed(src, filepath.Join(dir, "update.zip"))
	if err != nil {
		u.note("update: copying " + z + ": " + err.Error())
		u.say(updateMissingWords)
		return codeFailed
	}
	in.zipF = f // closed by updateCleanUp, before the folder is removed
	test, key, which := *flagUpdateTest, updateKey(), "the installer's key"
	if test {
		key, which = updateTestKey(), "the installer's update-test key (-updatetest)"
	}
	if err := updsig.VerifyFor(test, key, v, size, sum, sig); err != nil {
		u.note("update: " + z + ": " + err.Error())
		u.say(updateBadWords)
		return codeFailed
	}
	zr, err := zip.NewReader(f, size)
	if err != nil {
		u.note("update: " + z + ": " + err.Error())
		u.say("The update couldn't be unpacked. Nothing was changed.")
		return codeFailed
	}
	in.zr, in.newVer = zr, v
	u.note(fmt.Sprintf("update: %s copied into %s (%d bytes) and checked against %s: version %s", z, dir, size, which, v))
	return -1
}

// copyHashed: src copied into a new file dst (which must not be there),
// hashed on the way; the copy stays open on the handle that wrote it,
// shared for reading only, so nobody can change it while it is used
func copyHashed(src *os.File, dst string) (*os.File, int64, []byte, error) {
	st, err := src.Stat()
	if err != nil {
		return nil, 0, nil, err
	}
	if st.Size() > updsig.MaxZipBytes {
		return nil, 0, nil, fmt.Errorf("the zip is %d bytes, more than %d", st.Size(), int64(updsig.MaxZipBytes))
	}
	p, err := windows.UTF16PtrFromString(dst)
	if err != nil {
		return nil, 0, nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ, nil,
		windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, 0, nil, &os.PathError{Op: "create", Path: dst, Err: err}
	}
	f := os.NewFile(uintptr(h), dst)
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, hash), io.LimitReader(src, updsig.MaxZipBytes+1))
	if err == nil && n != st.Size() {
		err = fmt.Errorf("the zip changed while it was copied (%d bytes, then %d)", st.Size(), n)
	}
	if err != nil {
		f.Close()
		return nil, 0, nil, err
	}
	return f, n, hash.Sum(nil), nil
}

const (
	volumeNameDOS  = 0x0 // GetFinalPathNameByHandle's flags
	volumeNameGUID = 0x1
)

// finalPath: where the handle's file really is, after every link and
// junction, as a DOS path or (guid) as \\?\Volume{...}\...
func finalPath(f *os.File, guid bool) (string, error) {
	flags := uint32(volumeNameDOS)
	if guid {
		flags = volumeNameGUID
	}
	buf := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(windows.Handle(f.Fd()), &buf[0], uint32(len(buf)), flags)
		if err != nil {
			return "", err
		}
		if int(n) < len(buf) {
			return windows.UTF16ToString(buf[:n]), nil
		}
		buf = make([]uint16, n+1)
	}
}

// onFixedDrive: the open file is on a fixed drive of this PC, not a network
// share (UNC or WebDAV), a mapped network drive or a removable drive;
// judged from the handle, after every link and junction
func onFixedDrive(f *os.File) error {
	dos, err := finalPath(f, false)
	if err != nil {
		return fmt.Errorf("where it is can't be read: %w", err)
	}
	low := strings.ToLower(dos)
	if strings.HasPrefix(low, `\\?\unc\`) || strings.HasPrefix(low, `\\`) && !strings.HasPrefix(low, `\\?\`) {
		return fmt.Errorf("it is on a network share (%s)", dos)
	}
	vol, err := finalPath(f, true)
	if err != nil {
		return fmt.Errorf("it isn't on a drive of this PC (%s): %w", dos, err)
	}
	// \\?\Volume{...}\ is the volume's root
	i := strings.Index(vol, `}\`)
	if !strings.HasPrefix(vol, `\\?\Volume{`) || i < 0 {
		return fmt.Errorf("it isn't on a drive of this PC (%s)", vol)
	}
	root, err := windows.UTF16PtrFromString(vol[:i+2])
	if err != nil {
		return err
	}
	if t := windows.GetDriveType(root); t != windows.DRIVE_FIXED {
		return fmt.Errorf("its drive isn't a fixed drive of this PC (type %d, %s)", t, dos)
	}
	return nil
}

// checkNewer: an update must be newer than the installed helper's version
// (its exe's file version). Returns -1 to go on, else an exit code.
func (in *inst) checkNewer() int {
	nv, ok := parseVersion(in.newVer)
	if !ok {
		in.u.say(updateBadWords)
		return codeFailed
	}
	cur, err := fileVersion(filepath.Join(in.game, helperDirRel, helperExe))
	if err != nil {
		in.u.note("update: the installed version can't be read: " + err.Error())
		in.u.say("The installer couldn't read which version of Witcher Access is installed, so it can't tell whether this update is newer. Nothing was changed.")
		return codeFailed
	}
	in.u.note("update: installed " + versionString(cur) + ", the update " + versionString(nv))
	if !before(cur, nv) {
		in.refused = true
		in.u.say("This update is Witcher Access " + in.newVer + ", but Witcher Access " + shortVersion(cur) + " is installed already, which is the same or newer. Nothing was changed.")
		return codeStopped
	}
	return -1
}

// shortVersion: "1.1" for 1.1.0.0, "1.0.2" for 1.0.2.0
func shortVersion(v [4]int) string {
	n := 4
	for n > 2 && v[n-1] == 0 {
		n--
	}
	s := make([]string, n)
	for i := range s {
		s[i] = fmt.Sprint(v[i])
	}
	return strings.Join(s, ".")
}

// unpackUpdate: the zip's payload, read from the checked copy, into the
// payload folder in the installer's own folder, which becomes the payload.
// Returns -1 to go on, else an exit code.
func (in *inst) unpackUpdate() int {
	u := in.u
	dir := filepath.Join(in.staging, "payload")
	if err := os.Mkdir(dir, 0o755); err != nil {
		u.note("update: the folder to unpack into: " + err.Error())
		u.say("The installer couldn't make a folder to unpack the update in. Nothing was changed.")
		return codeFailed
	}
	n, err := updsig.Unzip(in.zr, dir, "payload/", nil)
	if err != nil {
		u.note("update: unpacking: " + err.Error())
		u.say("The update couldn't be unpacked. Nothing was changed.")
		return codeFailed
	}
	u.noteFile(fmt.Sprintf("update: unpacked %d files into %s", n, dir))
	in.payload = dir
	return -1
}

// stagingDir: a new, empty folder to unpack into. With Windows' permission:
// in ProgramData, with an access list of its own that lets only
// administrators and Windows change it (it fails if the name is taken).
// Without: in the player's own temporary folder.
func stagingDir() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	name := "WitcherAccess-update-" + hex.EncodeToString(b[:])
	if !isAdmin() {
		return os.MkdirTemp("", name+"-")
	}
	pd, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		return "", err
	}
	p := filepath.Join(pd, name)
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return "", err
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	pp, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return "", err
	}
	if err := windows.CreateDirectory(pp, sa); err != nil {
		return "", &os.PathError{Op: "mkdir", Path: p, Err: err}
	}
	return p, nil
}

// selfAside: when this is the installed updater, which the update replaces,
// it moves aside to "Update Witcher Access.exe.old" first (Windows lets a
// running program be renamed, not replaced)
func (in *inst) selfAside() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	target := filepath.Join(in.game, helperDirRel, updaterExe)
	if !strings.EqualFold(filepath.Clean(exe), filepath.Clean(target)) {
		return
	}
	old := target + ".old"
	os.Remove(old) // the last update's
	if err := os.Rename(target, old); err != nil {
		in.u.note("update: the updater couldn't move aside: " + err.Error())
		return
	}
	in.selfOld = old
	if err := noteAside(in.game, []string{old}); err != nil {
		in.u.noteFile("update: the list of files moved aside couldn't be written: " + err.Error())
	}
}

// selfBack: the update failed before a new updater was copied: the old one
// goes back, so the next update can use it
func (in *inst) selfBack() {
	if in.selfOld == "" {
		return
	}
	target := strings.TrimSuffix(in.selfOld, ".old")
	if !exists(target) {
		if err := os.Rename(in.selfOld, target); err != nil {
			in.u.note("update: the updater couldn't go back: " + err.Error())
		}
	}
}

// updateCleanUp: the zip's handle closed, the unpacked copy removed
func (in *inst) updateCleanUp() {
	if in.zipF != nil {
		in.zipF.Close()
		in.zipF = nil
	}
	if in.staging != "" {
		if err := os.RemoveAll(in.staging); err != nil {
			in.u.noteFile("update: " + err.Error())
		}
		in.staging = ""
	}
}

// updateFailed: what the player can do when an update didn't finish
func (in *inst) updateFailed() {
	if in.refused {
		return
	}
	u := in.u
	if *flagUpdateTest {
		u.say("This was an update test. Nothing more is asked until the speech helper is started with update test again.")
		return
	}
	u.say("You'll be asked again the next time you close the game.")
	if *flagZip != "" {
		z := *flagZip
		u.sayAs("To install it by hand, unzip "+filepath.Base(z)+", in "+filepath.Dir(z)+", into a folder of its own, and run Install Witcher Access from that folder.",
			"To install it by hand, unzip "+filepath.Base(z)+", in "+spokenPath(filepath.Dir(z))+", into a folder of its own, and run Install Witcher Access from that folder.")
		return
	}
	d := exeDir()
	u.sayAs("To install it by hand, run Install Witcher Access in "+d+".",
		"To install it by hand, run Install Witcher Access in "+spokenPath(d)+".")
}

// noUpdatePermission: part of the game's folder can't be changed without
// Windows' permission, and this updater won't ask for it: -update without
// -zip runs from the player's own folder, and an installed updater in a
// folder the player can change could have been swapped (updaterHere).
// Running from such a folder without asking is fine: only asking from it
// isn't (598).
func (in *inst) noUpdatePermission() int {
	u := in.u
	in.refused = true // asked again, it would stop here again
	if *flagZip == "" {
		u.say("This update needs Windows' permission to go into the game's folder, which it won't ask for when it is started by Witcher Access.")
	} else {
		u.say("Part of the game's folder can only be changed with Windows' permission, which the updater won't ask for from where it is, as it can't be sure that it is the real one.")
	}
	if in.copying {
		return in.partUpdate()
	}
	u.say("Nothing was changed.")
	if *flagZip == "" {
		d := exeDir()
		u.sayAs("To install it, run Install Witcher Access in "+d+" yourself. It asks for the permission then.",
			"To install it, run Install Witcher Access in "+spokenPath(d)+" yourself. It asks for the permission then.")
	} else {
		in.sayByHand("To install it")
	}
	return codeFailed
}

// partUpdate: the update stopped after some of the game's files were
// replaced. Not "you'll be asked again": the player finishes it from the
// zip, before the speech helper runs again (it tidies the update folder).
func (in *inst) partUpdate() int {
	in.refused = true
	in.u.say("Some of Witcher Access's files were already replaced, so it may not work until the update is finished.")
	in.sayByHand("To finish it, before you start the game again")
	return codeFailed
}

var errNotUpdater = errors.New("not the installed updater")

// runningAsUpdater: this is the installed updater (Update Witcher
// Access.exe, or the .old it moves aside to), not a zip's installer
func runningAsUpdater() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	b := filepath.Base(exe)
	return strings.EqualFold(b, updaterExe) || strings.EqualFold(b, updaterExe+".old")
}

// updaterRefuses: the installed updater does only -update -zip (with
// -elevated and -updatetest, which it passes itself); never -payload, an
// install, an uninstall or a version check
func updaterRefuses() bool { return runningAsUpdater() && updaterModeWrong() }

// updaterModeWrong: anything but -update -zip
func updaterModeWrong() bool {
	return !*flagUpdate || *flagZip == "" || *flagPayload != "" || *flagCheckVer != "" || *flagUninstall
}

const updaterOnlyWords = "This is Witcher Access's updater. It only installs updates that Witcher Access has checked, when you close the game. To install, update or remove Witcher Access yourself, run Install Witcher Access from the Witcher Access zip. Nothing was changed."

// updaterHere: with -zip, Windows' permission is asked for only by the
// installed updater, in the game's own folder, and only when the player
// (without Windows' permission) can't change it or its folder: otherwise
// what Windows is asked to run with permission could be swapped first
func (in *inst) updaterHere() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if !strings.EqualFold(filepath.Dir(filepath.Clean(exe)), filepath.Join(filepath.Clean(in.game), helperDirRel)) {
		return errNotUpdater
	}
	return changeable(exe)
}

// what the player must not be allowed on the updater and on its folder
var (
	fileRights = []uint32{windows.FILE_WRITE_DATA, windows.FILE_APPEND_DATA, windows.WRITE_DAC, windows.WRITE_OWNER, windows.DELETE}
	dirRights  = []uint32{0x2 /* FILE_ADD_FILE */, 0x4 /* FILE_ADD_SUBDIRECTORY */, 0x40 /* FILE_DELETE_CHILD */, windows.WRITE_DAC, windows.WRITE_OWNER, windows.DELETE}
)

// changeable: nil when this process can neither change exe nor its folder,
// nor rename or remove any folder above it up to the drive's root (the
// game's folder moved aside and another put in its place would swap the
// updater too); each right is asked for on its own, and anything but
// "access denied" (even "in use", which comes after the access check)
// counts as allowed
func changeable(exe string) error {
	for _, c := range []struct {
		path   string
		rights []uint32
	}{{exe, fileRights}, {filepath.Dir(exe), dirRights}} {
		for _, r := range c.rights {
			if userMay(c.path, r) {
				return fmt.Errorf("%w: you can change %s (access 0x%x) without Windows' permission", errUpdaterChangeable, c.path, r)
			}
		}
	}
	// a folder is renamed with DELETE on it or FILE_DELETE_CHILD on the
	// folder it is in
	for d := filepath.Dir(exe); ; {
		up := filepath.Dir(d)
		if up == d {
			return nil // the drive's root: it can't be renamed
		}
		if userMay(d, windows.DELETE) {
			return fmt.Errorf("%w: you can rename %s without Windows' permission", errUpdaterChangeable, d)
		}
		if userMay(up, 0x40 /* FILE_DELETE_CHILD */) {
			return fmt.Errorf("%w: you can rename what is in %s without Windows' permission", errUpdaterChangeable, up)
		}
		d = up
	}
}

var errUpdaterChangeable = errors.New("the updater isn't protected")

// userMay: this process may open path with the access right
func userMay(path string, right uint32) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return true
	}
	h, err := windows.CreateFile(p, right, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err == nil {
		windows.CloseHandle(h)
		return true
	}
	return err != windows.ERROR_ACCESS_DENIED
}
