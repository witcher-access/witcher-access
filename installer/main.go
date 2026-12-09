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
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	ole "github.com/go-ole/go-ole"
	"witcheraccess/speech/voice"
)

const version = "1.0"

var (
	flagGame      = flag.String("game", "", "")
	flagDocs      = flag.String("docs", "", "")
	flagDesktop   = flag.String("desktop", "", "")
	flagNoDesktop = flag.Bool("nodesktop", false, "")
	flagSilent    = flag.Bool("silent", false, "")
	flagPayload   = flag.String("payload", "", "")
	flagGameVer   = flag.String("gameversion", "", "")
	flagCheckVer  = flag.String("checkversion", "", "")
	flagElevated  = flag.Bool("elevated", false, "")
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
	codeHanded  = 3 // a copy with Windows' permission carries on
)

type inst struct {
	u        *ui
	payload  string
	game     string
	docs     string // Documents
	desk     string // the desktop ("" = no shortcut)
	files    []entry
	keys     *keyList
	action   string // install, update, uninstall
	reported bool
	copying  bool // the copying has begun: "nothing was changed" isn't true any more
}

func main() {
	flag.Usage = func() { fmt.Println("Install Witcher Access", version) }
	flag.Parse()
	if *flagCheckVer != "" {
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

	payload := *flagPayload
	if payload == "" {
		payload = filepath.Join(exeDir(), "payload")
	}
	var v *voice.Voice
	if !*flagSilent {
		v = voice.New([]string{exeDir(), filepath.Join(payload, helperDirRel)}, false, 0, 100)
	}
	in := &inst{u: newUI(v), payload: payload}
	code := in.run()
	if code != codeHanded {
		in.writeReport(code)
		in.u.choose("Press Enter to close.", "")
	}
	os.Exit(code)
}

func (in *inst) run() int {
	u := in.u
	if !*flagElevated {
		u.say("Witcher Access installer, version " + version + ". It installs, updates or removes Witcher Access, which makes The Witcher 3 playable by ear. At any question, press R to hear it again.")
		if !u.ask("Press Enter to go on, or Escape to stop.") {
			return in.stopped()
		}
	} else {
		u.say("Witcher Access installer, carrying on with Windows' permission.")
	}

	// the payload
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

	// the game
	if code := in.findGame(); code >= 0 {
		return code
	}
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

	// can we write in the game folder?
	if code := in.checkWrite(); code >= 0 {
		return code
	}

	installed := exists(filepath.Join(in.game, modFolders[0])) || exists(filepath.Join(in.game, modFolders[2])) ||
		exists(filepath.Join(in.game, helperDirRel, helperExe))
	in.action = "install"
	if installed {
		switch u.choose("Witcher Access is installed. Enter to update, U to uninstall, Escape to stop.", "u") {
		case 'y':
			in.action = "update"
		case 'u':
			in.action = "uninstall"
		default:
			return in.stopped()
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

func (in *inst) stopped() int {
	if in.copying {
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
		u.note("Game: " + g)
		return -1
	}
	for _, f := range findGames() {
		u.sayAs("Found The Witcher 3 ("+f.where+"): "+f.dir,
			"Found The Witcher 3 from "+f.where+", in "+spokenPath(f.dir)+".")
		if u.ask("Is that right? Enter for yes, Escape for another folder.") {
			in.game = f.dir
			in.storeNote(f.where)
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
			in.storeNote(whereFrom(g))
			return -1
		}
		u.say("That folder doesn't have the game: there's no witcher3.exe in its bin, x64_dx12 folder. Try again.")
	}
}

// whereFrom: the store of a typed folder, as far as its path tells
func whereFrom(dir string) string {
	if strings.Contains(strings.ToLower(filepath.ToSlash(dir)), "/steamapps/common/") {
		return "Steam"
	}
	return ""
}

// storeNote: only the Steam version has been tried
func (in *inst) storeNote(where string) {
	if where != "Steam" {
		in.u.say("Witcher Access has only been tried with the Steam version of the game. The GOG and Epic versions have not been tried, and may not work.")
	}
}

// The exe of 5.0 and of 5.02 both say version 5.0, so the build numbers tell
// them apart (read from Steam's exe; GOG's and Epic's have not been seen).
// The mod's scripts need 5.02.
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
	fitNewer   // a later 5.0 update
	fitUnknown // 5.1 or later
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
	u.note("Game version: " + versionString(v))
	switch gameFit(v) {
	case fitOld:
		u.say("Your game is too old. Witcher Access needs version 5.02, the free next-gen version. " + updateIt)
		return codeFailed
	case fitMaybe:
		if !u.ask("The installer doesn't know this version of the game. Witcher Access needs version 5.02, and won't run on an older one. Check in Steam, GOG or Epic that the game is up to date. Press Enter to go on anyway, or Escape to stop.") {
			return in.stopped()
		}
	case fitGood:
		u.say("Your game is version 5.02. Good.")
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
	q := "The game is in a folder that Windows protects, so the installer needs your permission to copy files there. Press Enter and Windows asks whether this app may make changes. Your screen reader may go quiet while it asks. Press Alt and Y for yes. If your account isn't an administrator, Windows asks for an administrator's password or PIN instead. To stop now, press Escape."
	if !u.ask(q) {
		return in.noPermission()
	}
	args := []string{"-elevated", "-game", in.game, "-docs", in.docs, "-payload", in.payload}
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
	for {
		err := relaunchElevated(args)
		if err == nil {
			break
		}
		u.note(err.Error())
		if !u.ask("Windows didn't get your yes. Press Enter to be asked again, then press Alt and Y. Press Escape to stop.") {
			return in.noPermission()
		}
	}
	done := "Permission given. A new installer window carries on, and this one closes."
	u.say(done)
	u.wait(done)
	return codeHanded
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
	if !in.u.ask("The Witcher Access speech helper is running. Press Enter and the installer closes it, or Escape to stop.") {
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
	u.say("Copying. This takes a minute.")
	in.copying = true
	r, err := installPayload(in.payload, in.game, in.files, u)
	if ns, ok := err.(errNoSpace); ok {
		u.note(ns.Error())
		in.copying = false
		u.say(fmt.Sprintf("There isn't enough free space on the drive with the game. Witcher Access needs about %d megabytes more. Nothing was copied. Free some space on that drive, then run the installer again.", (ns.need-ns.free)/(1<<20)+1))
		return codeFailed
	}
	if err != nil {
		return in.needPermission(err)
	}
	u.noteFile(fmt.Sprintf("copied %d files", r.copied))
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
		u.say(fmt.Sprintf("%d of %d files didn't copy right, so Witcher Access isn't installed properly. Run the installer again. The report next to it names the files.", len(r.failed), len(in.files)))
		return codeFailed
	}
	u.say(fmt.Sprintf("All %d files checked.", len(in.files)))

	if code := in.keysStep(false); code >= 0 {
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
	if in.action == "update" {
		u.say("Done. Witcher Access is updated.")
	} else {
		u.say("Done. Witcher Access is installed.")
	}
	if shortcut {
		u.say("A shortcut called Witcher Access is on your desktop. Always start the game with it: it starts the speech first, then the game.")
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
		u.say("The installer can't read your key file, input.settings in Documents, The Witcher 3. Close the game, then run this again. The report next to the installer has the details.")
		return codeFailed
	}
	if err := backupKeys(path, data, u); err != nil {
		u.note("backup: " + err.Error())
		u.say("The installer couldn't back up your key file, so it left your keys alone. Run this again. If it still fails, your antivirus program may be protecting Documents. The report next to the installer has the details.")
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
			u.say("The installer couldn't save your key file, input.settings in Documents, The Witcher 3. Close the game, then run this again. If it still fails, your antivirus program may be protecting Documents. The report next to the installer has the details.")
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
	// installed, so running this again can finish
	if code := in.keysStep(true); code >= 0 {
		u.say("Nothing was removed yet.")
		return code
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

	// the speech helper's folder
	hdir := filepath.Join(in.game, helperDirRel)
	keepLogs := true
	// where the helper can't write in the game's folder, its logs are here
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
	for _, f := range []string{helperExe, "WitcherAccessSpeech.ini", "nvdaControllerClient64.dll", "NVDA licence.txt", "speechqueue.txt", "adlevel.txt", reportName} {
		removeAll(filepath.Join(helperDirRel, f))
	}
	if !keepLogs {
		removeAll(filepath.Join(helperDirRel, "logs"))
	}
	gone := []string{filepath.Join(hdocs, "speechqueue.txt"), filepath.Join(hdocs, "adlevel.txt")} // 572: adlevel.txt, the audio description's note of the game's level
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
	fmt.Fprintf(&b, "Witcher Access installer %s, %s\r\n", version, time.Now().Format("2 January 2006, 15:04"))
	what := map[int]string{codeDone: "finished", codeFailed: "failed", codeStopped: "stopped"}[code]
	fmt.Fprintf(&b, "Action: %s, %s\r\n", orNone(in.action), what)
	fmt.Fprintf(&b, "Game: %s\r\nDocuments: %s\r\nDesktop: %s\r\nPayload: %s\r\n", orNone(in.game), orNone(in.docs), orNone(in.desk), in.payload)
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
		places = append(places, filepath.Join(in.game, helperDirRel, reportName))
	}
	for _, p := range places {
		if err := os.WriteFile(p, data, 0644); err == nil {
			fmt.Println("  Report: " + p)
		}
	}
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}
