// Report a problem (build 566): the mod's [WAReport] open line opens a small
// window (reportwin.go) where the player types what went wrong; Enter saves
// one zip in Documents, The Witcher 3, Witcher Access reports: the message,
// the versions, this game session's log and the helper's speech notes, with
// the Windows user name and the folders' own names taken out (575).
//
// Saving always comes first. Since 575 the box then offers to send the saved
// zip online (online.go, the helper's only network code); the player says
// yes or no, and the file stays on the PC either way.
package main

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unsafe"

	"golang.org/x/sys/windows"
)

// reportReq: what the mod's line says, and what the helper knows when it
// comes
type reportReq struct {
	mark    int    // the log mark's number, 0 none (the opening screen)
	mod     string // the mod's version
	voice   string // the voice in use
	logPath string // scriptslog.txt
	notes   string // speechqueue.txt, "" none
	game    string // witcher3.exe, "" unknown
	dir     string // where reports go
	gameWin windows.HWND
	pad     bool // the mod's last-used device was a controller
}

// padWords: the box's keys for a player who used the controller last, once
// the box knows whether it can read it (an Xbox pad, a DualShock 4 or a
// DualSense); the mod's words leave them to the helper
func padWords(read bool) string {
	if read {
		return "A saves your report with this game's log, B cancels. You can type a message on the keyboard first."
	}
	return "The controller can't be read in this box. Use the keyboard: Enter saves, Escape cancels."
}

// padOddWords: said after padWords(true) when the PlayStation pad's reports
// turn out to be ones the box can't read, putting that line right
const padOddWords = "Sorry, the controller can't be read in this box after all. Use the keyboard: Enter saves, Escape cancels."

// boxOpenWords: the helper's words when the box opens with no screen reader,
// for the device the player used last in the game, as one line
func boxOpenWords(pad, read bool) string {
	if pad {
		return "Text box open. " + padWords(read)
	}
	return "Text box open. What went wrong? F1 reads back what you typed."
}

var markRe = regexp.MustCompile(`\bmark (\d+)`)
var padRe = regexp.MustCompile(`\bpad 1\b`)

// reportPad: the mod's open line says the controller was used last
func reportPad(text string) bool { return padRe.MatchString(text) }

var modRe = regexp.MustCompile(`\bmod ([^\s,;]+)`)

// parseReportLine: the text after "[WAReport] ". Only "open..." opens the
// box; the mod's other WAReport lines are its log.
func parseReportLine(text string) (mark int, mod string, open bool) {
	if !strings.HasPrefix(text, "open") {
		return 0, "", false
	}
	if m := markRe.FindStringSubmatch(text); m != nil {
		mark, _ = strconv.Atoi(m[1])
	}
	if m := modRe.FindStringSubmatch(text); m != nil {
		mod = m[1]
	}
	return mark, mod, true
}

// ---------------------------------------------------------------- the player's name out

var reportUsersRe = regexp.MustCompile(`(?i)([\\/]users[\\/])[^\\/:*?"<>|;\r\n]+`)

// ordinaryFolders: names that are also everyday folders in the game's and
// Windows' paths. A Windows account called one of these is taken out only
// after Users or at a drive's top (D:\bin), never deeper in a path, so the
// log's paths stay readable (566 review).
var ordinaryFolders = map[string]bool{"bin": true, "content": true, "local": true, "scripts": true,
	"mods": true, "mod": true, "config": true, "game": true, "games": true, "steam": true, "user": true,
	"admin": true, "public": true, "default": true, "documents": true, "desktop": true, "windows": true,
	"dlc": true, "x64": true, "pc": true, "data": true, "logs": true, "temp": true, "test": true, "home": true}

// hideUser takes the player's Windows name out of the text: the folder after
// Users, and the account's and its folder's own name as a folder anywhere
// else in a path (the installer's hideName, the same rules), followed by a
// separator, a space, a quote, punctuation or the line's end
func hideUser(s, profile, user string) string {
	const you = "(your name)"
	s = reportUsersRe.ReplaceAllString(s, "${1}"+you)
	for _, n := range []string{user, filepath.Base(profile)} {
		if strings.Trim(n, `\/. `) == "" || strings.EqualFold(n, "users") {
			continue
		}
		before := `([\\/])`
		if ordinaryFolders[strings.ToLower(n)] {
			before = `(\b[A-Za-z]:[\\/])` // only at a drive's top
		}
		re := regexp.MustCompile(`(?i)` + before + regexp.QuoteMeta(n) + `([\\/"',;) \t\r\n]|$)`)
		s = re.ReplaceAllString(s, "${1}"+you+"${2}")
	}
	return s
}

// pathDirRe: a Windows path: its start, its folders and its last name.
// Five forms: C:\Folder\, the same with every backslash doubled (as a log
// escapes them), drive-relative C:Folder\ (backslashes only, so "Option
// A:Yes/No" isn't one), a network share \\PC\share\, and a path rooted with
// no drive, \Users\Name\ (after a line's start, a space, a quote, "=", "(",
// "[", a comma, a semicolon or a colon). A folder's name may have spaces
// when the separator after it is the path's own (the first one used); before
// the other separator it may not, so "x.exe A/B testing" ends the path at
// the file. A colon, a quote or a line's end stops a name.
//
// The last name (after the last separator) is a file when it ends in one of
// fileExts (it may have spaces: "Jo notes.txt"); otherwise it is the word up
// to a space or punctuation, so "C:\Users\Name" ends with the name.
const (
	pathSeg   = `[^\\/:*?"<>|\r\n]*`            // a folder's name, maybe empty, spaces allowed
	pathTight = `[^\\/:*?"<>|\r\n\s]*`          // a folder's name with no space
	pathFirst = `[^\\/:*?"<>|\r\n\s]` + pathSeg // a name that starts with no space
	pathBack  = `\\+(?:` + pathSeg + `\\+|` + pathTight + `/+)*`
	pathFwd   = `/+(?:` + pathSeg + `/+|` + pathTight + `\\+)*`
	fileExts  = `exe|dll|ws|xml|txt|log|json|settings|ini|cfg|zip|png|jpg|jpeg|bmp|dds|wav|ogg|mp3|wem|bnk|bundle|cache|csv|md|bat|cmd|ps1|go|py|redscripts|w2scene|w2ent|w2w|w2l|w2p|w2mesh|w2rig|w2anims|w2phase|xbm|buffer|srt|dat|bin|sav|lnk|db|mp4|bk2|usm|yml|yaml|toml|reg|pdf|html|htm|ttf|swf|redswf|w3strings`
	pathLast  = `(?:\(your name\)|[^\\/:*?"<>|\r\n]*?\.(?i:` + fileExts + `)\b|[^\\/:*?"<>|\r\n\s,;)\]'` + "`" + `]*)`
)

var pathDirRe = regexp.MustCompile(`(?m)` +
	`\b[A-Za-z]:(?:` + pathBack + `|` + pathFwd + `)` + pathLast + // C:\ and C:\\ (and C:/)
	`|\b[A-Za-z]:` + pathFirst + pathBack + pathLast + // C:Folder\
	`|\\{2,}` + pathFirst + pathBack + pathLast + // \\PC\share\
	`|(?:^|[\s"'=(\[,;:])\\` + pathFirst + pathBack + pathLast) // \Users\Name\

// fileNameRe: a last name that is a file, kept as it is
var fileNameRe = regexp.MustCompile(`(?i)\.(?:` + fileExts + `)$`)

// keptFolders: folder names that say nothing about the player and help us
// read a log: the game's, the mod's own (exactly these), Steam's, GOG's and
// Windows' own. Any other mod's folder is hidden like the rest.
var keptFolders = map[string]bool{"the witcher 3": true, "the witcher 3 wild hunt": true, "the witcher 3 wild hunt goty": true,
	"bin": true, "x64": true, "x64_dx12": true, "mods": true, "content": true, "scripts": true, "local": true,
	"dlc": true, "config": true, "r4game": true, "user_config_matrix": true, "pc": true, "documents": true,
	"onedrive": true, "users": true, "(your name)": true, "steam": true, "steamlibrary": true, "steamapps": true,
	"common": true, "program files": true, "program files (x86)": true, "gog games": true, "gog galaxy": true,
	"games": true, "epic games": true, "witcheraccessspeech": true, "witcher access reports": true, "logs": true,
	"ad": true, "appdata": true, "windows": true, "system32": true, "temp": true,
	"modwitcheraccess": true, "modwitcheraccessexpansions": true, "modwitcheraccesstoussaint": true,
	"modwitcheraccesspics": true, "modwitcheraccessother": true, "dlcwitcheraccess": true}

// hidePaths takes the folders' own names out of every Windows path in the
// text (575): a folder that isn't one of keptFolders becomes "(folder)", and
// a last name that is neither a file nor one of keptFolders "(name)".
// "D:\Jo's games\The Witcher 3\bin\witcher3.exe" becomes
// "D:\(folder)\The Witcher 3\bin\witcher3.exe"; "C:\Stuff\Jo" becomes
// "C:\(folder)\(name)"; a share's PC and share names go too. A game path
// such as "g://icons/a.png" (a letter, then "://") is left alone.
func hidePaths(s string) string {
	return pathDirRe.ReplaceAllStringFunc(s, func(m string) string {
		if len(m) >= 4 && m[1:4] == "://" {
			return m // "g://...": not a folder on the PC
		}
		var b strings.Builder
		rest := m
		switch {
		case len(m) >= 2 && m[1] == ':' && (m[0]|0x20) >= 'a' && (m[0]|0x20) <= 'z': // "C:": the drive stays
			b.WriteString(m[:2])
			rest = m[2:]
		case m[0] != '\\': // the character before a rooted path stays
			b.WriteByte(m[0])
			rest = m[1:]
		}
		seg := ""
		for _, r := range rest {
			if r != '\\' && r != '/' {
				seg += string(r)
				continue
			}
			if seg != "" {
				if keptFolders[strings.ToLower(seg)] {
					b.WriteString(seg)
				} else {
					b.WriteString("(folder)")
				}
				seg = ""
			}
			b.WriteRune(r)
		}
		switch {
		case seg == "" || keptFolders[strings.ToLower(seg)] || fileNameRe.MatchString(seg):
			b.WriteString(seg)
		default:
			b.WriteString("(name)")
		}
		return b.String()
	})
}

// ---------------------------------------------------------------- the file

// reportName: "Witcher Access report 2026-12-07 15-30.zip", or with " 2",
// " 3" when that name is taken
func reportName(dir string, t time.Time) string {
	base := "Witcher Access report " + t.Format("2006-01-02 15-04")
	p := filepath.Join(dir, base+".zip")
	for i := 2; i < 1000; i++ {
		if _, err := os.Stat(p); os.IsNotExist(err) {
			return p
		}
		p = filepath.Join(dir, fmt.Sprintf("%s %d.zip", base, i))
	}
	return p
}

// reportText: the first file in the zip, what the player typed and what we
// need to know
func reportText(r reportReq, msg, gameVer string, logLines int, t time.Time) string {
	var b strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&b, f+"\r\n", a...) }
	w("Witcher Access: a problem report")
	w("Saved: %s", t.Format("2 January 2006, 15:04:05"))
	w("")
	w("What went wrong (typed by the player):")
	if strings.TrimSpace(msg) == "" {
		w("(nothing typed: the log alone)")
	} else {
		w("%s", msg)
	}
	w("")
	w("The mod: %s", orUnknown(r.mod))
	w("The speech helper: %s", version)
	w("The game: %s", orUnknown(gameVer))
	w("Voice: %s", orUnknown(r.voice))
	if r.mark > 0 {
		w("Log mark: %d (search the log for \"MARK %d\")", r.mark, r.mark)
	} else {
		w("Log mark: none (chosen on the opening screen)")
	}
	w("The log: scriptslog.txt, this game session's log up to the save, %d lines", logLines)
	w("The speech: speechqueue.txt, what the helper said this time it ran")
	w("The Windows user name is taken out of both, as (your name), and folders' own names as (folder).")
	return b.String()
}

func orUnknown(s string) string {
	if strings.TrimSpace(s) == "" {
		return "not known"
	}
	return s
}

// saveReport writes the zip and returns its path. Nothing is written if any
// part fails (the box stays open, so the message isn't lost).
func saveReport(r reportReq, msg string, t time.Time) (string, error) {
	profile, user := os.Getenv("USERPROFILE"), os.Getenv("USERNAME")
	logData, err := os.ReadFile(r.logPath)
	if err != nil {
		return "", fmt.Errorf("the game's log can't be read: %w", err)
	}
	log := hidePaths(hideUser(string(logData), profile, user))
	notes := ""
	if r.notes != "" {
		if b, err := os.ReadFile(r.notes); err == nil {
			notes = hidePaths(hideUser(string(b), profile, user))
		}
	}
	gameVer := ""
	if r.game != "" {
		gameVer = fileVersion(r.game)
	}
	text := hideUser(reportText(r, msg, gameVer, strings.Count(log, "\n"), t), profile, user)

	if err := os.MkdirAll(r.dir, 0755); err != nil {
		return "", fmt.Errorf("the reports folder can't be made: %w", err)
	}
	path := reportName(r.dir, t)
	tmp := path + ".part"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return "", fmt.Errorf("the report can't be written: %w", err)
	}
	z := zip.NewWriter(f)
	for _, e := range []struct{ name, data string }{
		{"report.txt", text}, {"scriptslog.txt", log}, {"speechqueue.txt", notes},
	} {
		if e.data == "" && e.name == "speechqueue.txt" {
			continue
		}
		hw, err := z.CreateHeader(&zip.FileHeader{Name: e.name, Method: zip.Deflate, Modified: t})
		if err == nil {
			_, err = hw.Write([]byte(e.data))
		}
		if err != nil {
			z.Close()
			f.Close()
			os.Remove(tmp)
			return "", fmt.Errorf("the report can't be written: %w", err)
		}
	}
	err1, err2 := z.Close(), f.Close()
	if err1 == nil {
		err1 = err2
	}
	if err1 == nil {
		err1 = os.Rename(tmp, path)
	}
	if err1 != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("the report can't be written: %w", err1)
	}
	return path, nil
}

// reportsDir: Documents, The Witcher 3, Witcher Access reports
func reportsDir() string {
	docs, err := windows.KnownFolderPath(windows.FOLDERID_Documents, 0)
	if err != nil {
		docs = filepath.Join(os.Getenv("USERPROFILE"), "Documents")
	}
	return filepath.Join(docs, "The Witcher 3", "Witcher Access reports")
}

// whereSaid: the folder in words a player can follow
func whereSaid(dir string) string {
	docs, err := windows.KnownFolderPath(windows.FOLDERID_Documents, 0)
	if err == nil && strings.EqualFold(dir, filepath.Join(docs, "The Witcher 3", "Witcher Access reports")) {
		return "your Documents folder, in The Witcher 3, in Witcher Access reports"
	}
	return dir
}

// fileVersion: an exe's Windows version, such as 4.0.0.65, or ""
func fileVersion(path string) string {
	var zero windows.Handle
	n, err := windows.GetFileVersionInfoSize(path, &zero)
	if err != nil || n == 0 {
		return ""
	}
	buf := make([]byte, n)
	if windows.GetFileVersionInfo(path, 0, n, unsafe.Pointer(&buf[0])) != nil {
		return ""
	}
	var fi *windows.VS_FIXEDFILEINFO
	var l uint32
	if windows.VerQueryValue(unsafe.Pointer(&buf[0]), `\`, unsafe.Pointer(&fi), &l) != nil || fi == nil {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d.%d", fi.FileVersionMS>>16, fi.FileVersionMS&0xffff, fi.FileVersionLS>>16, fi.FileVersionLS&0xffff)
}

// runningGameExe: the running witcher3.exe's full path, or ""
func runningGameExe() string {
	pid := gamePid()
	if pid == 0 {
		return ""
	}
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(p)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(p, 0, &buf[0], &n) != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

// ---------------------------------------------------------------- the typing echo (Windows voice only)

func isBreak(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
}

// breakAt: does t[i] end a word? An apostrophe (straight or curly) after a
// letter doesn't: "don't" and "Geralt's" are one word each.
func breakAt(t []rune, i int) bool {
	if i < 0 || i >= len(t) {
		return true
	}
	if r := t[i]; (r == '\'' || r == '\u2019') && i > 0 && unicode.IsLetter(t[i-1]) {
		return false
	}
	return isBreak(t[i])
}

// wordBefore: the word that ends just before position at (the break the
// player has just typed is at at), "" when there is none
func wordBefore(t []rune, at int) string {
	if at > len(t) {
		at = len(t)
	}
	i := at
	for i > 0 && !breakAt(t, i-1) {
		i--
	}
	return string(t[i:at])
}

// wordStart: where the word before the caret begins, for Ctrl and Backspace
// (spaces before the caret go with it)
func wordStart(t []rune, caret int) int {
	if caret > len(t) {
		caret = len(t)
	}
	i := caret
	for i > 0 && unicode.IsSpace(t[i-1]) {
		i--
	}
	if i > 0 && breakAt(t, i-1) {
		return i - 1
	}
	for i > 0 && !breakAt(t, i-1) {
		i--
	}
	return i
}

// charName: one character as it should be said
func charName(r rune) string {
	switch r {
	case ' ':
		return "space"
	case '.':
		return "full stop"
	case ',':
		return "comma"
	case '?':
		return "question mark"
	case '!':
		return "exclamation mark"
	case '\'':
		return "apostrophe"
	case '-':
		return "dash"
	case ':':
		return "colon"
	case ';':
		return "semicolon"
	}
	if unicode.IsUpper(r) {
		return "capital " + string(r)
	}
	return string(r)
}

// textDiff: what one change to the message took out and put in (the
// longest common start and end are the same; the rest changed)
func textDiff(old, now []rune) (gone, put []rune) {
	p := 0
	for p < len(old) && p < len(now) && old[p] == now[p] {
		p++
	}
	s := 0
	for s < len(old)-p && s < len(now)-p && old[len(old)-1-s] == now[len(now)-1-s] {
		s++
	}
	return old[p : len(old)-s], now[p : len(now)-s]
}

// pastedSaid: what a paste (or an undo, how) put in: the whole message when
// it is short, else the pasted part's last word
func pastedSaid(how string, put, all []rune) string {
	if strings.TrimSpace(string(put)) == "" {
		return how + " spaces"
	}
	if len(all) <= 100 {
		return how + ". " + strings.TrimSpace(string(all))
	}
	f := strings.Fields(string(put))
	return how + ", ending with " + f[len(f)-1]
}

// deletedSaid: what Backspace removed, as it should be said
func deletedSaid(gone string) string {
	r := []rune(gone)
	if len(r) == 1 {
		return charName(r[0])
	}
	if strings.TrimSpace(gone) == "" {
		return "spaces"
	}
	return "deleted " + strings.TrimSpace(gone)
}
