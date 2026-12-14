// Install Witcher Access (build 526): a console installer for blind players.
//
// Every step is printed and spoken (NVDA, JAWS or the Windows voice, through
// the speech helper's voice code). Answers are single keys: Enter or Y for
// yes, Escape or N for no, R says the question again. No windows, no mouse.
//
// It finds the game (Steam, GOG, Epic, or the folder typed or pasted),
// checks its version and that it is closed, copies the payload (the folder
// next to the exe) into the game folder and checks every file against the
// manifest, merges the mod's keys into Documents\The Witcher 3\
// input.settings (backups first), and puts a "Witcher Access" shortcut on
// the desktop that starts the speech helper, which starts the game with
// -debugscripts. Run again over an install: update or uninstall. It never
// touches dx12user.settings (island progress) or general.ini.
//
// Hidden flags for tests (never shown to players):
//
//	-game DIR        the game folder (no search, no question)
//	-docs DIR        the Documents folder (holding "The Witcher 3")
//	-desktop DIR     where the shortcut goes
//	-nodesktop       no shortcut
//	-silent          print only, no speech
//	-payload DIR     the payload (default: "payload" next to the exe)
//	-gameversion V   pretend the game's version is V (a fake game folder)
//	-checkversion F  print an exe's file version and stop
//	-elevated        (set by the installer itself when Windows gave permission)
//	-uninstall       with -elevated: the first window chose uninstall and has
//	                 taken the keys away already
//
// With Windows' permission the installer changes only the game's folder.
// The first window, without permission, waits for that copy and then does
// what belongs to the player: the keys in input.settings (an uninstall
// takes them away before permission is asked), mods.settings, the desktop
// shortcut, the helper's files in Documents (the copy's exit
// code says what is left: codeUserInstall and the like). So nothing is
// written with permission into a folder the player chose or can change.
//
// And one the speech helper uses (598):
//
//	-update          an update the player said yes to when the game closed:
//	                 no first question and no install, update or uninstall
//	                 question (with -game, the game's folder); still checks the
//	                 folder, that the game is closed and its version, and asks
//	                 Windows' permission where needed
//	-zip FILE        with -update: the downloaded release zip (FILE.sig
//	                 beside it), on a fixed drive of this PC. It is copied
//	                 into a folder of the installer's own, hashed on the way,
//	                 its signature checked with the key built in, and its
//	                 payload unpacked from that copy (see update.go)
//	-updatetest      with -zip: an update test (RELEASING.md); only a zip
//	                 signed with the update-test key is taken
//
// Run as the installed updater (WitcherAccessSpeech\Update Witcher
// Access.exe), it does only -update -zip: every other mode, -payload too, is
// refused out loud.
package main

import (
	"archive/zip"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	ole "github.com/go-ole/go-ole"
	"witcheraccess/speech/voice"
)

// version: see version.go (made from tools/release/VERSION)

var (
	flagGame       = flag.String("game", "", "")
	flagDocs       = flag.String("docs", "", "")
	flagDesktop    = flag.String("desktop", "", "")
	flagNoDesktop  = flag.Bool("nodesktop", false, "")
	flagSilent     = flag.Bool("silent", false, "")
	flagPayload    = flag.String("payload", "", "")
	flagGameVer    = flag.String("gameversion", "", "")
	flagCheckVer   = flag.String("checkversion", "", "")
	flagElevated   = flag.Bool("elevated", false, "")
	flagUpdate     = flag.Bool("update", false, "")
	flagZip        = flag.String("zip", "", "")
	flagUpdateTest = flag.Bool("updatetest", false, "")
	flagUninstall  = flag.Bool("uninstall", false, "")
)

func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(exe)
}

// exit codes
const (
	codeDone    = 0
	codeFailed  = 1
	codeStopped = 2
	codeHanded  = 3 // a copy with Windows' permission carried on, and said how it ended

	// the copy with Windows' permission did the game's folder; the first
	// window does the player's own files (needPermission)
	codeUserInstall      = 10 // installed: the keys, mods.settings, the shortcut are left
	codeUserUpdate       = 11 // updated: the same
	codeUserUninstall    = 12 // removed, logs kept: the keys, the shortcut, the helper's files in Documents are left
	codeUserUninstallAll = 13 // removed, logs too: the same, the logs and reports in Documents too
)

// userPart: the copy with Windows' permission ended well and left the
// player's own files to the first window
func userPart(code int) bool { return code >= codeUserInstall && code <= codeUserUninstallAll }

type inst struct {
	u        *ui
	payload  string
	game     string
	docs     string // Documents
	desk     string // the desktop ("" = no shortcut)
	files    []entry
	keys     *keyList
	action   string // install, update, uninstall
	store    string // "Steam", "GOG", "Epic" or "" (not known)
	reported bool
	copying  bool // the copying has begun: "nothing was changed" isn't true any more

	// -update -zip (598, update.go)
	newVer  string      // the update's version, from its checked signature
	zipF    *os.File    // the zip, open so nobody can change it
	zr      *zip.Reader // read from zipF
	staging string      // the installer's own folder the payload is unpacked into
	refused bool        // not newer than the installed version, or already told what to do: no retry words
	selfOld string      // the installed updater, moved aside while it is replaced

	afterElevated bool // the first window, finishing after the copy with Windows' permission
	keysDone      bool // uninstall: the keys were taken away already (before asking for permission)
}

func main() {
	flag.Usage = func() { fmt.Println("Install Witcher Access", version) }
	flag.Parse()
	if *flagCheckVer != "" && !runningAsUpdater() { // the updater refuses it out loud (run)
		v, err := fileVersion(*flagCheckVer)
		if err != nil {
			fmt.Println("no version:", err)
			os.Exit(1)
		}
		fmt.Println(versionString(v))
		return
	}

	runtime.LockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED); err != nil {
		ole.CoInitialize(0)
	}
	defer ole.CoUninitialize()
	setTitle("Install Witcher Access")
	if *flagUpdate {
		reopenConsole() // started by the helper: its own window, but no keyboard yet
	}

	payload := *flagPayload
	if payload == "" {
		payload = filepath.Join(exeDir(), "payload")
	}
	var v *voice.Voice
	if !*flagSilent {
		v = voice.New(voiceDirs(payload), false, 0, 100)
	}
	in := &inst{u: newUI(v), payload: payload}
	code := in.run()
	if code != codeDone && !userPart(code) {
		in.selfBack()
	}
	in.updateCleanUp()
	if *flagUpdate && code != codeDone && code != codeHanded && !userPart(code) {
		in.updateFailed()
	}
	switch {
	case userPart(code):
		in.writeReport(code) // the first window carries on: no question here
	case code != codeHanded:
		in.writeReport(code)
		in.u.choose("Press Enter to close.", "")
	}
	os.Exit(code)
}

func (in *inst) run() int {
	u := in.u
	if updaterRefuses() {
		in.refused = true
		u.say(updaterOnlyWords)
		return codeFailed
	}
	if *flagElevated {
		u.say("Witcher Access installer, carrying on with Windows' permission.")
	} else if *flagUpdate && *flagZip != "" {
		u.say("Witcher Access installer. Updating Witcher Access to version " + orNone(updateVersion()) + ".")
	} else if *flagUpdate {
		u.say("Witcher Access installer, version " + version + ". Updating Witcher Access.")
	} else {
		u.say("Witcher Access installer, version " + version + ". It installs, updates or removes Witcher Access, which makes The Witcher 3 playable by ear. At any question, press R to hear it again.")
		if !u.ask("Press Enter to go on, or Escape to stop.") {
			return in.stopped()
		}
	}

	zipMode := *flagUpdate && *flagZip != ""
	if *flagZip != "" && !*flagUpdate {
		u.say("The zip is only for updates started by Witcher Access. Nothing was changed.")
		return codeFailed
	}
	if zipMode {
		// the update's zip first: checked before anything else is trusted
		if code := in.openUpdate(); code >= 0 {
			return code
		}
	} else if code := in.loadPayload(); code >= 0 {
		return code
	}

	// the game
	if code := in.findGame(); code >= 0 {
		return code
	}
	if zipMode {
		if code := in.checkNewer(); code >= 0 {
			return code
		}
	}
	var err error
	for gameRunning() {
		if !u.ask("The game is running. Close it, then press Enter. Escape stops.") {
			return in.stopped()
		}
	}

	// Documents and the desktop (found here, so a copy with Windows'
	// permission gets the player's own)
	in.docs = *flagDocs
	if in.docs == "" {
		if in.docs, err = documents(); err != nil {
			u.note(err.Error())
			u.say("Windows didn't say where your Documents folder is, so the installer can't go on.")
			return codeFailed
		}
	}
	u.note("Documents: " + in.docs)
	if !*flagNoDesktop {
		in.desk = *flagDesktop
		if in.desk == "" {
			if in.desk, err = desktop(); err != nil {
				u.note("no desktop folder: " + err.Error())
			}
		}
	}

	// what to do: asked here, in the first window, before any permission
	installed := exists(filepath.Join(in.game, modFolders[0])) || exists(filepath.Join(in.game, modFolders[2])) ||
		exists(filepath.Join(in.game, helperDirRel, helperExe))
	in.action = "install"
	switch {
	case *flagUninstall && *flagElevated && !*flagUpdate:
		in.action = "uninstall" // the first window chose it and took the keys away
	case installed && (*flagUpdate || *flagElevated):
		in.action = "update" // the player said yes in the helper's question, or the first window chose it
	case installed:
		switch u.choose("Witcher Access is installed. Enter to update, U to uninstall, Escape to stop.", "u") {
		case 'y':
			in.action = "update"
		case 'u':
			in.action = "uninstall"
		default:
			return in.stopped()
		}
	}
	// uninstall: the keys first, in this window, before asking for any
	// permission: if they can't be saved, nothing is removed
	if in.action == "uninstall" && !*flagElevated {
		if code := in.uninstallKeys(); code >= 0 {
			return code
		}
	}

	// can we write in the game folder?
	if code := in.checkWrite(); code >= 0 {
		return code
	}
	if zipMode {
		if code := in.unpackUpdate(); code >= 0 {
			return code
		}
		if code := in.loadPayload(); code >= 0 {
			return code
		}
	}
	if in.action == "uninstall" {
		return in.uninstall()
	}
	if code := in.checkVersion(); code >= 0 {
		return code
	}
	return in.install()
}

// loadPayload: the payload's manifest, its files checked against it, and its
// key list. Returns -1 to go on, else an exit code.
func (in *inst) loadPayload() int {
	u := in.u
	files, err := readManifest(filepath.Join(in.payload, manifestName))
	if err != nil {
		u.note(err.Error())
		u.say("The installer's files are missing. Unzip the whole of the Witcher Access zip into a folder first, then run Install Witcher Access from that folder.")
		return codeFailed
	}
	if bad := checkPayload(in.payload, files); len(bad) > 0 {
		for _, b := range bad {
			u.note(b)
		}
		u.say(fmt.Sprintf("%d of the installer's files are missing or damaged. Download the zip again and unzip all of it.", len(bad)))
		return codeFailed
	}
	in.files = files
	kf, err := os.Open(filepath.Join(in.payload, keyListName))
	if err == nil {
		in.keys, err = parseKeyList(kf)
		kf.Close()
	}
	if err != nil {
		u.note("key list: " + err.Error())
		u.say("The installer's key list is missing or damaged. Download the zip again and unzip all of it.")
		return codeFailed
	}
	return -1
}

func (in *inst) stopped() int {
	if in.copying && *flagUpdate {
		in.u.say("Stopped part way.")
		in.partUpdate()
	} else if in.copying {
		in.u.say("Stopped part way: some files are copied and some aren't, so Witcher Access won't work yet. Run the installer again to finish.")
	} else {
		in.u.say("Stopped. Nothing was changed.")
	}
	return codeStopped
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// ---------------------------------------------------------------- the game

// findGame returns -1 to go on, else an exit code
func (in *inst) findGame() int {
	u := in.u
	if *flagGame != "" {
		g, ok := gameFromTyped(*flagGame)
		if !ok {
			u.say("There's no game at " + *flagGame + ".")
			return codeFailed
		}
		in.game = g
		in.store = whereFrom(g)
		u.note("Game: " + g)
		in.noteStore()
		return -1
	}
	for _, f := range findGames() {
		u.sayAs("Found The Witcher 3 ("+f.where+"): "+f.dir,
			"Found The Witcher 3 from "+f.where+", in "+spokenPath(f.dir)+".")
		if u.ask("Is that right? Enter for yes, Escape for another folder.") {
			in.game = f.dir
			in.store = f.where
			in.noteStore()
			in.storeNote()
			return -1
		}
	}
	for {
		s := u.line("Type the game's folder, or paste it, then press Enter. To stop, press Enter on an empty line.")
		if s == "" {
			return in.stopped()
		}
		if g, ok := gameFromTyped(s); ok {
			in.game = g
			u.sayAs("Found the game: "+g, "Found the game in "+spokenPath(g)+".")
			in.store = whereFrom(g)
			in.noteStore()
			in.storeNote()
			return -1
		}
		u.say("That folder doesn't have the game: there's no witcher3.exe in its bin, x64_dx12 folder. Try again.")
	}
}

// whereFrom: the store of a typed folder, as far as its files and path tell
func whereFrom(dir string) string { return storeOf(dir) }

// noteStore: where the game was found, for the report (589: the first GOG
// player's report tells us what GOG's copy looks like)
func (in *inst) noteStore() {
	in.u.note("Found in: " + orNone(in.store) + ", " + in.game)
}

// storeNote: only the Steam version has been tried by us
func (in *inst) storeNote() {
	switch in.store {
	case "Steam":
	case "GOG":
		in.u.say("This is the GOG version. Witcher Access is new on GOG: if something doesn't work, use Report a problem in the Witcher Access menu.")
	case "Epic":
		in.u.say("This is the Epic version. Witcher Access is new on Epic: if something doesn't work, use Report a problem in the Witcher Access menu.")
	default:
		in.u.say("Witcher Access has been tried with the Steam version. If something doesn't work with your copy, use Report a problem in the Witcher Access menu.")
	}
}

// The exe of 5.0 and of 5.02 both say version 5.0, so the build numbers tell
// them apart (read from Steam's exe; GOG's and Epic's have not been seen:
// 589 searched gogdb.org, GOG's news and the mod sites, and found no exe
// numbers, so storeFit is kinder to those copies). The mod's scripts need 5.02.
var (
	lastOld  = [4]int{5, 0, 16, 41566} // Steam's 5.0, before 5.02: too old
	made502  = [4]int{5, 0, 17, 31492} // Steam's 5.02, which the mod is made for
	updateIt = "Let Steam, GOG or Epic update the game, then run this again."
)

type fit int

const (
	fitOld   fit = iota // the mod can't run on it
	fitMaybe            // between the two: can't tell
	fitGood
	fitNewer    // a later 5.0 update
	fitUnknown  // 5.1 or later
	fitCantTell // GOG or Epic: a 5.0 whose numbers we haven't seen; carry on
)

func before(a, b [4]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

func gameFit(v [4]int) fit {
	switch {
	case !before(lastOld, v):
		return fitOld
	case before(v, made502):
		return fitMaybe
	case v == made502:
		return fitGood
	case v[0] == 5 && v[1] == 0:
		return fitNewer
	}
	return fitUnknown
}

// storeFit: gameFit for the store the game came from. Steam's numbers are
// known; for GOG, Epic or a folder of unknown store, a 5.0 at or past
// Steam's 5.02 counts as good, and any other 5.0 as "can't tell": never
// stopped only because its numbers are new to us. Before 5.0 is too old
// for every store.
func storeFit(v [4]int, store string) fit {
	f := gameFit(v)
	if store == "Steam" || v[0] != 5 || v[1] != 0 {
		return f
	}
	switch f {
	case fitOld, fitMaybe:
		return fitCantTell
	case fitNewer:
		return fitGood
	}
	return f
}

func (in *inst) checkVersion() int {
	u := in.u
	var v [4]int
	var err error
	if *flagGameVer != "" {
		var ok bool
		if v, ok = parseVersion(*flagGameVer); !ok {
			err = fmt.Errorf("bad -gameversion")
		}
	} else {
		v, err = fileVersion(filepath.Join(in.game, gameExeRel))
	}
	if err != nil {
		u.note("version: " + err.Error())
		if !u.ask("The installer can't read the game's version. Witcher Access needs version 5.02, the free next-gen version. Check in Steam, GOG or Epic that the game is up to date. Press Enter to go on anyway, or Escape to stop.") {
			return in.stopped()
		}
		return -1
	}
	u.note("Game version: " + versionString(v) + " (" + orNone(in.store) + ")")
	switch storeFit(v, in.store) {
	case fitOld:
		u.say("Your game is too old. Witcher Access needs version 5.02, the free next-gen version. " + updateIt)
		return codeFailed
	case fitMaybe:
		if !u.ask("The installer doesn't know this version of the game. Witcher Access needs version 5.02, and won't run on an older one. Check in Steam, GOG or Epic that the game is up to date. Press Enter to go on anyway, or Escape to stop.") {
			return in.stopped()
		}
	case fitGood:
		u.say("Your game is version 5.02. Good.")
	case fitCantTell:
		u.say("The installer can't tell from this copy's numbers whether it is 5.02, so it carries on. Witcher Access needs 5.02: if your games app offers an update for The Witcher 3, take it.")
	case fitNewer:
		u.say("Your game is newer than 5.02, which Witcher Access was made for. If it doesn't speak, look for a new version of Witcher Access.")
	default:
		if !u.ask(fmt.Sprintf("Your game is version %d.%d. Witcher Access was made for 5.02, and may not work with this one. Look for a new version of Witcher Access first. Press Enter to go on anyway, or Escape to stop.", v[0], v[1])) {
			return in.stopped()
		}
	}
	return -1
}

// checkWrite: can the installer write in the game folder? If Windows says
// no, ask for its permission and start again with it.
func (in *inst) checkWrite() int {
	test := filepath.Join(in.game, "wa-write-test.tmp")
	err := os.WriteFile(test, []byte("test"), 0644)
	if err == nil {
		os.Remove(test)
		return -1
	}
	return in.needPermission(err)
}

func (in *inst) needPermission(err error) int {
	u := in.u
	u.note(err.Error())
	if !os.IsPermission(err) {
		u.say("The installer can't write in the game's folder. Check that the drive isn't full, restart your PC and run this again. The report next to the installer has the details.")
		return codeFailed
	}
	if *flagElevated || isAdmin() {
		u.say("Windows gave permission, but something still stops the installer writing in the game's folder. Close the game and the Witcher Access speech helper, then run this again. If it still fails, your antivirus program may be blocking it. The report next to the installer has the details.")
		return codeFailed
	}
	// an update asks for Windows' permission only from the installed
	// updater in the game's own folder, with the zip to check again (598)
	if *flagUpdate && *flagZip == "" {
		return in.noUpdatePermission()
	}
	if *flagUpdate {
		if err := in.updaterHere(); err != nil {
			u.note("update: no permission asked for: " + err.Error())
			return in.noUpdatePermission()
		}
	}
	q := "The game is in a folder that Windows protects, so the installer needs your permission to copy files there. Press Enter and Windows asks whether this app may make changes. Your screen reader may go quiet while it asks. Press Alt and Y for yes. If your account isn't an administrator, Windows asks for an administrator's password or PIN instead. To stop now, press Escape."
	if !u.ask(q) {
		return in.noPermission()
	}
	args := []string{"-elevated", "-game", in.game, "-docs", in.docs}
	if *flagUpdate {
		args = append(args, "-update", "-zip", *flagZip)
		if *flagUpdateTest {
			args = append(args, "-updatetest")
		}
	} else {
		args = append(args, "-payload", in.payload)
		if in.action == "uninstall" {
			args = append(args, "-uninstall")
		}
	}
	if in.desk == "" {
		args = append(args, "-nodesktop")
	} else {
		args = append(args, "-desktop", in.desk)
	}
	if *flagSilent {
		args = append(args, "-silent")
	}
	if *flagGameVer != "" {
		args = append(args, "-gameversion", *flagGameVer)
	}
	var code int
	for {
		var err error
		code, err = relaunchElevated(args) // waits for the copy with permission
		if err == nil {
			break
		}
		u.note(err.Error())
		if errors.Is(err, errLostCopy) {
			// it may be running: never a second copy, never "no yes"
			return in.lostCopy()
		}
		if !u.ask("Windows didn't get your yes. Press Enter to be asked again, then press Alt and Y. Press Escape to stop.") {
			return in.noPermission()
		}
	}
	u.note(fmt.Sprintf("the copy with Windows' permission ended (%d)", code))
	if !userPart(code) {
		return codeHanded // it said what happened, and asked for Enter
	}
	// the game's folder is done: now the player's own files, without
	// Windows' permission (no folder the player chose is written with it)
	frontConsole()
	in.afterElevated = true
	switch code {
	case codeUserUninstall, codeUserUninstallAll:
		in.action = "uninstall"
		u.say("Back in the first installer window, to finish.")
		return in.uninstallUser(code == codeUserUninstall, nil)
	case codeUserUpdate:
		in.action = "update"
	default:
		in.action = "install"
	}
	u.say("Back in the first installer window, to finish.")
	if in.keys == nil {
		if c := in.zipKeys(); c >= 0 {
			return c
		}
	}
	return in.finishInstall()
}

// lostCopy: Windows was asked for the copy with permission, but this window
// can't follow it (no process to wait for, or the wait failed): what
// happened and what to do, and nothing more is started
func (in *inst) lostCopy() int {
	u := in.u
	in.refused = true
	u.say("Windows was asked to carry on with permission, but this window can't follow that copy of the installer, so it stops here and starts nothing more. If another installer window is open, let it finish.")
	switch {
	case in.action == "uninstall":
		u.say("Your keys were taken away already. If Witcher Access's files are still in the game's folder afterwards, run this installer again.")
	case *flagUpdate:
		in.sayByHand("If your keys or the desktop shortcut aren't set afterwards, or the update didn't finish, install it by hand")
	default:
		u.say("If your keys or the desktop shortcut aren't set afterwards, run this installer again.")
	}
	return codeFailed
}

// sayByHand: lead, then how to run the update's own installer from its zip
// (an update can't be run again: the version check refuses it once the
// files are in)
func (in *inst) sayByHand(lead string) {
	if z := *flagZip; z != "" {
		in.u.sayAs(lead+": unzip "+filepath.Base(z)+", in "+filepath.Dir(z)+", into a folder of its own, and run Install Witcher Access from that folder.",
			lead+": unzip "+filepath.Base(z)+", in "+spokenPath(filepath.Dir(z))+", into a folder of its own, and run Install Witcher Access from that folder.")
		return
	}
	in.u.say(lead + ": download Witcher Access from its Nexus Mods page, unzip it into a folder of its own, and run Install Witcher Access from that folder.")
}

// zipKeys: the key list from the checked update zip (the first window
// hands over before unpacking it)
func (in *inst) zipKeys() int {
	var err error = fmt.Errorf("no %s in the update", keyListName)
	if in.zr != nil {
		for _, f := range in.zr.File {
			if f.Name != "payload/"+keyListName {
				continue
			}
			var r io.ReadCloser
			if r, err = f.Open(); err == nil {
				in.keys, err = parseKeyList(r)
				r.Close()
			}
			break
		}
	}
	if err != nil {
		in.u.note("key list: " + err.Error())
		in.u.say("The update's files are installed, but its key list couldn't be read, so your keys weren't changed.")
		in.refused = true
		in.sayByHand("To set them")
		return codeFailed
	}
	return -1
}

// noPermission: the player said no, or Windows did: what they can do
func (in *inst) noPermission() int {
	code := in.stopped()
	in.u.say("Without permission, Witcher Access can't go into this game folder. You can run the installer again, ask someone with an administrator account on this PC, or move the game out of Program Files: in Steam, under Properties, Installed Files, Move install folder.")
	return code
}

// closeHelper: the speech helper from this game's folder must be closed to
// replace or remove it
func (in *inst) closeHelper() bool {
	hs := helpersIn(filepath.Join(in.game, helperDirRel))
	if len(hs) == 0 {
		return true
	}
	if *flagUpdate {
		// the helper that started this closes by itself: wait for it,
		// then close what is left without a question (the player said yes)
		hs = waitHelpers(filepath.Join(in.game, helperDirRel), 15*time.Second)
		if len(hs) == 0 {
			return true
		}
		in.u.note(fmt.Sprintf("the speech helper is still running after 15 seconds: closing it (%d)", len(hs)))
	} else if !in.u.ask("The Witcher Access speech helper is running. Press Enter and the installer closes it, or Escape to stop.") {
		return false
	}
	for _, h := range hs {
		if err := stopProcess(h.pid); err != nil {
			in.u.note(fmt.Sprintf("couldn't close the helper (process %d): %v", h.pid, err))
		}
	}
	time.Sleep(300 * time.Millisecond)
	return true
}

// ---------------------------------------------------------------- install

func (in *inst) inputPath() string {
	return filepath.Join(in.docs, "The Witcher 3", "input.settings")
}

// how to start without the desktop shortcut
const noShortcut = "The desktop shortcut couldn't be made. Run this installer again to try once more. To start the game without it: in Steam, GOG or Epic, add -debugscripts to the game's launch options, once. Then every time, open WitcherAccessSpeech in the game's WitcherAccessSpeech folder first, and start the game after it."

func (in *inst) install() int {
	u := in.u
	if !exists(in.inputPath()) {
		u.note("no " + in.inputPath())
		u.say("The game hasn't made its key file yet. Start the game once, wait for the opening screen, quit, then run this installer again.")
		return codeFailed
	}
	if !in.closeHelper() {
		return in.stopped()
	}
	if *flagUpdate && *flagZip != "" {
		in.selfAside() // the running updater is replaced too
	}
	u.say("Copying. This takes a minute.")
	r, err := installPayload(in.payload, in.game, in.files, u)
	in.copying = r.copied > 0 // 598: nothing is put in place before every copy is ready
	if ns, ok := err.(errNoSpace); ok {
		u.note(ns.Error())
		u.say(fmt.Sprintf("There isn't enough free space on the drive with the game. Witcher Access needs about %d megabytes more. Nothing was copied. Free some space on that drive, then run the installer again.", (ns.need-ns.free)/(1<<20)+1))
		return codeFailed
	}
	if err != nil {
		return in.needPermission(err)
	}
	u.noteFile(fmt.Sprintf("copied %d files, %d were the same already", r.copied, r.same))
	if len(r.aside) > 0 {
		u.noteFile(fmt.Sprintf("%d files in use were moved aside to .old: the speech helper removes them when it next starts", len(r.aside)))
	}
	if r.iniKept > 0 {
		u.note("Kept your speech helper settings (WitcherAccessSpeech.ini).")
	}
	for _, s := range r.stale {
		u.noteFile("removed old file " + s)
	}
	if len(r.stale) > 0 {
		u.note(fmt.Sprintf("Removed %d old files from an earlier version.", len(r.stale)))
	}
	if len(r.failed) > 0 {
		for _, f := range r.failed {
			u.note(f)
		}
		if r.copied == 0 {
			u.say(fmt.Sprintf("%d of %d files couldn't be copied, so nothing was changed.", len(r.failed), len(in.files)))
			if !*flagUpdate { // an update says what to do after (updateFailed)
				u.say("Run the installer again. The report next to it names the files.")
			}
			return codeFailed
		}
		if *flagUpdate {
			u.say(fmt.Sprintf("%d of %d files didn't copy right.", len(r.failed), len(in.files)))
			return in.partUpdate()
		}
		u.say(fmt.Sprintf("%d of %d files didn't copy right, so Witcher Access isn't installed properly. Run the installer again. The report next to it names the files.", len(r.failed), len(in.files)))
		return codeFailed
	}
	u.say(fmt.Sprintf("All %d files checked.", len(in.files)))
	if *flagElevated {
		// the player's own files are the first window's (needPermission)
		in.copying = false
		done := "The game's files are done. This window closes, and the first installer window finishes with your keys and the shortcut."
		u.say(done)
		u.wait(done)
		if in.action == "update" {
			return codeUserUpdate
		}
		return codeUserInstall
	}
	return in.finishInstall()
}

// finishInstall: the player's own files after the copy: the keys,
// mods.settings, the desktop shortcut, then the last words
func (in *inst) finishInstall() int {
	u := in.u
	if code := in.keysRetry(false); code >= 0 {
		in.copying = false
		if *flagUpdate {
			// not "run the update again": its version check refuses it now
			in.refused = true
			nv := version
			if in.newVer != "" {
				nv = in.newVer
			}
			u.say("Witcher Access " + nv + "'s files are installed, but your keys weren't set.")
			in.sayByHand("To set them")
		} else {
			u.say("Witcher Access's files are installed, but your keys weren't set. Run this installer again to set them.")
		}
		return code
	}
	in.modsSettingsStep()

	shortcut := false
	if in.desk != "" {
		lnk := filepath.Join(in.desk, "Witcher Access.lnk")
		hdir := filepath.Join(in.game, helperDirRel)
		err := makeShortcut(lnk, filepath.Join(hdir, helperExe), "-startgame", hdir,
			filepath.Join(in.game, gameExeRel)+",0", "Starts Witcher Access speech, then The Witcher 3")
		if err != nil {
			u.note("shortcut: " + err.Error())
		} else {
			shortcut = true
			u.noteFile("shortcut: " + lnk)
		}
	}
	in.copying = false
	if *flagUpdate {
		nv := version
		if in.newVer != "" {
			nv = in.newVer
		}
		u.say("Witcher Access " + nv + " is installed. Start the game with the Witcher Access shortcut.")
		if !shortcut && !*flagNoDesktop {
			u.say(noShortcut)
		}
		return codeDone
	}
	if in.action == "update" {
		u.say("Done. Witcher Access is updated.")
	} else {
		u.say("Done. Witcher Access is installed.")
	}
	if shortcut {
		u.say("A shortcut called Witcher Access is on your desktop. Always start the game with the Witcher Access shortcut on your desktop, not from Steam or GOG Galaxy, or there will be no speech.")
	} else if !*flagNoDesktop {
		u.say(noShortcut)
	}
	return codeDone
}

// keysStep merges (or, for uninstall, takes away) the mod's keys. Returns
// -1 to go on, else an exit code.
func (in *inst) keysStep(uninstall bool) int {
	u := in.u
	path := in.inputPath()
	data, err := os.ReadFile(path)
	if err != nil {
		if uninstall && os.IsNotExist(err) {
			u.note("no key file to change: " + err.Error())
			return -1
		}
		u.note(err.Error())
		u.say("The installer can't read your key file, input.settings in Documents, The Witcher 3. The report next to the installer has the details.")
		return codeFailed
	}
	if err := backupKeys(path, data, u); err != nil {
		u.note("backup: " + err.Error())
		u.say("The installer couldn't back up your key file, input.settings in Documents, The Witcher 3, so it left your keys alone. The report next to the installer has the details.")
		return codeFailed
	}
	f := parseSettings(data)
	var r keyResult
	if uninstall {
		r = unmergeKeys(f, in.keys)
	} else {
		r = mergeKeys(f, in.keys)
	}
	if r.changed {
		if err := writeKeys(path, f.bytes()); err != nil {
			u.note(err.Error())
			u.say("The installer couldn't save your key file, input.settings in Documents, The Witcher 3. The report next to the installer has the details.")
			return codeFailed
		}
	}
	for _, k := range r.kept {
		u.noteFile(k)
	}
	for _, k := range r.moved {
		u.noteFile(k)
	}
	if uninstall {
		msg := fmt.Sprintf("Your keys: took away %d Witcher Access keys", r.removed)
		if r.restored > 0 {
			msg += fmt.Sprintf(" and put back %d of the game's own", r.restored)
		}
		u.say(msg + ".")
		return -1
	}
	switch {
	case r.added == 0 && r.removed == 0:
		u.say("Your keys: Witcher Access's keys were already there.")
	default:
		u.say(fmt.Sprintf("Your keys: added %d Witcher Access keys.", r.added))
	}
	if len(r.kept) > 0 {
		u.say(fmt.Sprintf("%d of your own keys were kept where Witcher Access wanted the same key. The report lists them; you can change keys in the game's key bindings menu.", len(r.kept)))
	}
	return -1
}

// keysRetry: keysStep until it works or the player stops: "Close the game,
// then press Enter to try again"; Escape returns keysStep's code (the
// caller says what that leaves)
func (in *inst) keysRetry(uninstall bool) int {
	for {
		code := in.keysStep(uninstall)
		if code < 0 {
			return code
		}
		if !in.u.ask("Close the game, then press Enter to try again. If it still fails, your antivirus program may be protecting Documents. Escape stops.") {
			return code
		}
	}
}

// uninstallKeys: an uninstall's keys taken away first; if that can't be
// done, nothing is removed. Returns -1 to go on, else an exit code.
func (in *inst) uninstallKeys() int {
	if in.keysDone {
		return -1
	}
	if code := in.keysRetry(true); code >= 0 {
		in.u.say("Nothing was removed: Witcher Access is still installed and its keys are still set. Run the installer again when you want to remove it.")
		return code
	}
	in.keysDone = true
	return -1
}

// backupKeys: input.settings.wa-original once (never overwritten), and
// input.settings.wa-YYYY-MM-DD-HHMM every run
func backupKeys(path string, data []byte, u *ui) error {
	orig := path + ".wa-original"
	if !exists(orig) {
		if err := os.WriteFile(orig, data, 0644); err != nil {
			return err
		}
		u.noteFile("key file backup (kept for good): " + orig)
	}
	stamp := path + ".wa-" + time.Now().Format("2006-01-02-1504")
	name := stamp
	for i := 2; exists(name); i++ {
		name = fmt.Sprintf("%s-%d", stamp, i)
	}
	if err := os.WriteFile(name, data, 0644); err != nil {
		return err
	}
	u.noteFile("key file backup: " + name)
	return nil
}

// writeKeys saves the key file through a new file, then swaps it in; a
// read-only key file stays read-only
func writeKeys(path string, data []byte) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	ro := st.Mode().Perm()&0200 == 0
	tmp := path + ".wa-new"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	if ro {
		os.Chmod(path, 0644)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	if ro {
		os.Chmod(path, 0444)
	}
	return nil
}

// ---------------------------------------------------------------- uninstall

func (in *inst) uninstall() int {
	u := in.u
	if !in.closeHelper() {
		return in.stopped()
	}
	// the keys first: if they can't be saved, the mod still counts as
	// installed, so running this again can finish (with Windows'
	// permission, the first window took them away before asking)
	if !*flagElevated {
		if code := in.uninstallKeys(); code >= 0 {
			return code
		}
	}
	var problems []string
	removeAll := func(rel string) {
		p := filepath.Join(in.game, rel)
		if !exists(p) {
			return
		}
		if err := os.RemoveAll(p); err != nil {
			problems = append(problems, rel+": "+err.Error())
		} else {
			u.noteFile("removed " + p)
		}
	}
	for _, mf := range append(modFolders, oldFolders...) {
		removeAll(mf)
	}
	removeAll(settingsXML)

	// the speech helper's folder
	hdir := filepath.Join(in.game, helperDirRel)
	keepLogs := true
	// where the helper can't write in the game's folder, its logs are here
	// (only read here; removed by uninstallUser)
	hdocs := filepath.Join(in.docs, "The Witcher 3", helperDirRel)
	// the problem reports the helper saved (566): kept or removed with the logs
	reports := filepath.Join(in.docs, "The Witcher 3", reportsDirName)
	hasLogs := exists(filepath.Join(hdir, "logs")) || exists(filepath.Join(hdocs, "logs"))
	switch {
	case hasLogs && exists(reports):
		keepLogs = u.ask("Keep the speech helper's logs, the record of your games, and the problem reports you saved? Enter keeps them, Escape removes them.")
	case hasLogs:
		keepLogs = u.ask("Keep the speech helper's logs, the record of your games? Enter keeps them, Escape removes them.")
	case exists(reports):
		keepLogs = u.ask("Keep the problem reports you saved? Enter keeps them, Escape removes them.")
	}
	for _, f := range []string{helperExe, "WitcherAccessSpeech.ini", "nvdaControllerClient64.dll", "NVDA licence.txt", "speechqueue.txt", "adlevel.txt", noUpdateFile, reportName, updaterExe, updaterExe + ".old"} {
		removeAll(filepath.Join(helperDirRel, f))
	}
	for _, n := range asideListed(hdir) { // 598: what an update moved aside, by its list
		removeAll(filepath.Join(helperDirRel, n))
	}
	removeAll(filepath.Join(helperDirRel, asideListName))
	if !keepLogs {
		removeAll(filepath.Join(helperDirRel, "logs"))
	}
	if *flagElevated {
		// the player's own files are the first window's (needPermission)
		if left, err := os.ReadDir(hdir); err == nil && len(left) == 0 {
			os.Remove(hdir)
		}
		if len(problems) > 0 {
			for _, p := range problems {
				u.note(p)
			}
			u.say(fmt.Sprintf("%d things couldn't be removed. The report next to the installer names them.", len(problems)))
			return codeFailed
		}
		done := "The game's files are removed. This window closes, and the first installer window finishes with the shortcut and the helper's files in Documents."
		u.say(done)
		u.wait(done)
		if keepLogs {
			return codeUserUninstall
		}
		return codeUserUninstallAll
	}
	return in.uninstallUser(keepLogs, problems)
}

// uninstallUser: the player's own files (the keys went first, before any
// permission was asked for): the shortcut, the helper's files in
// Documents; then the last words
func (in *inst) uninstallUser(keepLogs bool, problems []string) int {
	u := in.u
	// the shortcut, only if it is ours
	if in.desk != "" {
		lnk := filepath.Join(in.desk, "Witcher Access.lnk")
		if exists(lnk) {
			t, _, _, _ := shortcutTarget(lnk)
			if strings.Contains(strings.ToLower(t), strings.ToLower(helperDirRel)) {
				if err := os.Remove(lnk); err != nil {
					problems = append(problems, lnk+": "+err.Error())
				} else {
					u.noteFile("removed " + lnk)
				}
			}
		}
	}
	hdir := filepath.Join(in.game, helperDirRel)
	hdocs := filepath.Join(in.docs, "The Witcher 3", helperDirRel)
	reports := filepath.Join(in.docs, "The Witcher 3", reportsDirName)
	gone := []string{filepath.Join(hdocs, "speechqueue.txt"), filepath.Join(hdocs, "adlevel.txt"), filepath.Join(hdocs, noUpdateFile)} // 572: adlevel.txt, the audio description's note of the game's level; 598: the update switch
	if !keepLogs {
		gone = append(gone, filepath.Join(hdocs, "logs"), reports)
	}
	for _, p := range gone {
		if exists(p) {
			if err := os.RemoveAll(p); err != nil {
				problems = append(problems, p+": "+err.Error())
			} else {
				u.noteFile("removed " + p)
			}
		}
	}
	for _, d := range []string{hdir, hdocs} {
		if left, err := os.ReadDir(d); err == nil && len(left) == 0 {
			os.Remove(d)
		}
	}

	if len(problems) > 0 {
		for _, p := range problems {
			u.note(p)
		}
		u.say(fmt.Sprintf("%d things couldn't be removed. The report next to the installer names them.", len(problems)))
		return codeFailed
	}
	u.say("Done. Witcher Access is removed. Your island progress is kept in case you come back.")
	if keepLogs && exists(filepath.Join(hdir, "logs")) {
		u.sayAs("The speech helper's logs are kept in "+filepath.Join(hdir, "logs")+".",
			"The speech helper's logs are kept in the game's WitcherAccessSpeech folder.")
	}
	if keepLogs && exists(filepath.Join(hdocs, "logs")) {
		u.sayAs("The speech helper's logs are kept in "+filepath.Join(hdocs, "logs")+".",
			"The speech helper's logs are kept in Documents, The Witcher 3, WitcherAccessSpeech.")
	}
	if keepLogs && exists(reports) {
		u.sayAs("Your problem reports are kept in "+reports+".",
			"Your problem reports are kept in Documents, The Witcher 3, Witcher Access reports.")
	}
	if orig := in.inputPath() + ".wa-original"; exists(orig) {
		u.sayAs("Your key file from before Witcher Access is kept: "+orig,
			"Your key file from before Witcher Access is kept, as input.settings.wa-original in Documents, The Witcher 3.")
	}
	return codeDone
}

// ---------------------------------------------------------------- the report

const reportName = "Witcher Access report.txt"

var usersRe = regexp.MustCompile(`(?i)([\\/]users[\\/])[^\\/:*?"<>|;\r\n]+`)

// hideName takes the player's Windows name out of the report's paths: the
// folder after Users, and the account's and its folder's own name anywhere
// else in a path
func hideName(s, profile, user string) string {
	const you = "(your name)"
	s = usersRe.ReplaceAllString(s, "${1}"+you)
	for _, n := range []string{user, filepath.Base(profile)} {
		if strings.Trim(n, `\/. `) == "" || strings.EqualFold(n, "users") {
			continue
		}
		re := regexp.MustCompile(`(?i)([\\/])` + regexp.QuoteMeta(n) + `([\\/"',;)\r\n]|$)`)
		s = re.ReplaceAllString(s, "${1}"+you+"${2}")
	}
	return s
}

func (in *inst) writeReport(code int) {
	if in.reported {
		return
	}
	in.reported = true
	var b strings.Builder
	if in.afterElevated {
		// the copy with Windows' permission wrote its own report first
		b.WriteString("\r\n---- The first window, after the copy with Windows' permission ----\r\n")
	}
	fmt.Fprintf(&b, "Witcher Access installer %s, %s\r\n", version, time.Now().Format("2 January 2006, 15:04"))
	what := map[int]string{codeDone: "finished", codeFailed: "failed", codeStopped: "stopped"}[code]
	if userPart(code) {
		what = "the game's folder done with Windows' permission; the first window finishes"
	}
	fmt.Fprintf(&b, "Action: %s, %s\r\n", orNone(in.action), what)
	fmt.Fprintf(&b, "Game: %s\r\nStore: %s\r\nDocuments: %s\r\nDesktop: %s\r\nPayload: %s\r\n", orNone(in.game), orNone(in.store), orNone(in.docs), orNone(in.desk), in.payload)
	if in.game != "" {
		// the exe's four numbers, whatever the store (589: GOG's are unknown)
		if v, err := fileVersion(filepath.Join(in.game, gameExeRel)); err == nil {
			fmt.Fprintf(&b, "Game exe version: %s\r\n", versionString(v))
		} else {
			fmt.Fprintf(&b, "Game exe version: not read (%v)\r\n", err)
		}
	}
	if in.u.v != nil {
		fmt.Fprintf(&b, "Voice: %s\r\n", in.u.v.Which())
	}
	b.WriteString("\r\n")
	for _, l := range in.u.report {
		b.WriteString(l + "\r\n")
	}
	data := []byte(hideName(b.String(), os.Getenv("USERPROFILE"), os.Getenv("USERNAME")))
	places := []string{filepath.Join(exeDir(), reportName)}
	if in.game != "" && in.action != "uninstall" && exists(filepath.Join(in.game, helperDirRel)) {
		if p := filepath.Join(in.game, helperDirRel, reportName); !strings.EqualFold(p, places[0]) {
			places = append(places, p)
		}
	}
	for _, p := range places {
		if err := writeReportFile(p, data, in.afterElevated); err == nil {
			fmt.Println("  Report: " + p)
		}
	}
}

// writeReportFile: the report written, or (add) added to the end of the
// one there
func writeReportFile(p string, data []byte, add bool) error {
	if !add {
		return os.WriteFile(p, data, 0644)
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0644)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}
