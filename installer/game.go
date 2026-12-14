// Finding the game (Steam, GOG, Epic, or typed), its version, and whether
// it or the speech helper is running.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	steamAppID = "292030"
	gameExeRel = `bin\x64_dx12\witcher3.exe`
	helperExe  = "WitcherAccessSpeech.exe"
)

type found struct {
	dir   string
	where string // "Steam", "GOG", "Epic"
}

func isGame(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, gameExeRel))
	return err == nil && !st.IsDir()
}

// findGames lists the game folders found, Steam first
func findGames() []found {
	var out []found
	seen := map[string]bool{}
	add := func(dir, where string) {
		dir = filepath.Clean(dir)
		k := strings.ToLower(dir)
		if !seen[k] && isGame(dir) {
			seen[k] = true
			out = append(out, found{dir, where})
		}
	}
	for _, d := range steamGames() {
		add(d, "Steam")
	}
	for _, d := range gogGames() {
		add(d, "GOG")
	}
	for _, d := range epicGames() {
		add(d, "Epic")
	}
	return out
}

var vdfString = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"`)

func unescapeVDF(s string) string {
	return strings.NewReplacer(`\\`, `\`, `\"`, `"`).Replace(s)
}

// vdfValues: every value that follows the key name in a Valve text file
func vdfValues(data, key string) []string {
	var out []string
	toks := vdfString.FindAllStringSubmatch(data, -1)
	for i := 0; i+1 < len(toks); i++ {
		if strings.EqualFold(toks[i][1], key) {
			out = append(out, unescapeVDF(toks[i+1][1]))
			i++
		}
	}
	return out
}

func steamGames() []string {
	var roots []string
	if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Valve\Steam`, registry.QUERY_VALUE); err == nil {
		if s, _, err := k.GetStringValue("SteamPath"); err == nil && s != "" {
			roots = append(roots, filepath.FromSlash(s))
		}
		k.Close()
	}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Valve\Steam`, registry.QUERY_VALUE); err == nil {
		if s, _, err := k.GetStringValue("InstallPath"); err == nil && s != "" {
			roots = append(roots, s)
		}
		k.Close()
	}
	libs := append([]string{}, roots...)
	for _, r := range roots {
		if b, err := os.ReadFile(filepath.Join(r, "steamapps", "libraryfolders.vdf")); err == nil {
			libs = append(libs, vdfValues(string(b), "path")...)
		}
	}
	var out []string
	for _, lib := range libs {
		b, err := os.ReadFile(filepath.Join(lib, "steamapps", "appmanifest_"+steamAppID+".acf"))
		if err != nil {
			continue
		}
		if dirs := vdfValues(string(b), "installdir"); len(dirs) > 0 {
			out = append(out, filepath.Join(lib, "steamapps", "common", dirs[0]))
		}
	}
	return out
}

// GOG (589; untried with a real GOG copy). GOG Galaxy and GOG's offline
// installer both write a key per game under HKLM\SOFTWARE\WOW6432Node\
// GOG.com\Games\<product id>, with the values "path" (the game folder),
// "exe" and "gameName". The Witcher 3's ids: 1207664643 (the game) and
// 1495134320 (Game of the Year edition); both now carry 5.02 ("Remastered").
// Sources: gogdb.org product pages; game-scanner and GameFinder (both read
// gameName and path); the 589 report has the links.
var gogIDs = map[string]bool{"1207664643": true, "1495134320": true}

type gogEntry struct{ id, name, path, exe string }

// gogPick: the game folders among GOG's registry entries, by id or by name
func gogPick(entries []gogEntry) []string {
	var out []string
	for _, e := range entries {
		if !gogIDs[e.id] && !strings.Contains(strings.ToLower(e.name), "witcher 3") {
			continue
		}
		dir := strings.TrimSpace(e.path)
		if dir == "" && e.exe != "" {
			// only the exe: bin\x64_dx12\witcher3.exe or witcher3.exe in the folder
			if g, ok := gameFromTyped(e.exe); ok {
				dir = g
			}
		}
		if dir != "" {
			out = append(out, dir)
		}
	}
	return out
}

func gogRegistry() []gogEntry {
	var out []gogEntry
	for _, root := range []string{`SOFTWARE\WOW6432Node\GOG.com\Games`, `SOFTWARE\GOG.com\Games`} {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, root, registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			continue
		}
		names, _ := k.ReadSubKeyNames(-1)
		for _, n := range names {
			sk, err := registry.OpenKey(k, n, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			e := gogEntry{id: n}
			e.name, _, _ = sk.GetStringValue("gameName")
			e.path, _, _ = sk.GetStringValue("path")
			e.exe, _, _ = sk.GetStringValue("exe")
			sk.Close()
			out = append(out, e)
		}
		k.Close()
	}
	return out
}

// gogFolderPatterns: GOG's usual folders under one drive's root (the
// offline installer's GOG Games, Galaxy's own library)
func gogFolderPatterns(root string) []string {
	return []string{
		filepath.Join(root, "GOG Games", "The Witcher 3*"),
		filepath.Join(root, "Program Files (x86)", "GOG Galaxy", "Games", "The Witcher 3*"),
		filepath.Join(root, "Program Files", "GOG Galaxy", "Games", "The Witcher 3*"),
		filepath.Join(root, "GOG Galaxy", "Games", "The Witcher 3*"),
	}
}

// gogFolders: game folders in GOG's usual places on the given drive roots
func gogFolders(roots []string) []string {
	var out []string
	for _, r := range roots {
		for _, p := range gogFolderPatterns(r) {
			m, _ := filepath.Glob(p)
			out = append(out, m...)
		}
	}
	return out
}

// fixedDrives: the roots of the PC's fixed drives (C:\, D:\ ...), so no
// card reader or empty DVD drive is asked
func fixedDrives() []string {
	var out []string
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return []string{`C:\`}
	}
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		if windows.GetDriveType(windows.StringToUTF16Ptr(root)) == windows.DRIVE_FIXED {
			out = append(out, root)
		}
	}
	return out
}

func gogGames() []string {
	return append(gogPick(gogRegistry()), gogFolders(fixedDrives())...)
}

// storeOf: the store a game folder came from, by the files the store leaves
// in it: GOG's goggame-<id>.info (Galaxy and the offline installer) or the
// old offline installer's goglog.ini; Epic's .egstore folder; Steam's
// steamapps path
func storeOf(dir string) string {
	if m, _ := filepath.Glob(filepath.Join(dir, "goggame-*.info")); len(m) > 0 {
		return "GOG"
	}
	if exists(filepath.Join(dir, "goglog.ini")) {
		return "GOG"
	}
	if exists(filepath.Join(dir, ".egstore")) {
		return "Epic"
	}
	if strings.Contains(strings.ToLower(filepath.ToSlash(dir)), "/steamapps/common/") {
		return "Steam"
	}
	return ""
}

// Epic: untested (none on Agon's PC); the launcher's manifests, by name
func epicGames() []string {
	pd := os.Getenv("ProgramData")
	if pd == "" {
		pd = `C:\ProgramData`
	}
	files, _ := filepath.Glob(filepath.Join(pd, `Epic\EpicGamesLauncher\Data\Manifests\*.item`))
	var out []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var m struct{ DisplayName, InstallLocation string }
		if json.Unmarshal(b, &m) == nil && strings.Contains(strings.ToLower(m.DisplayName), "witcher 3") && m.InstallLocation != "" {
			out = append(out, m.InstallLocation)
		}
	}
	return out
}

// gameFromTyped: the game folder from what the player typed or pasted (the
// folder, its bin\x64_dx12, or witcher3.exe; quotes taken off)
func gameFromTyped(s string) (string, bool) {
	s = strings.Trim(strings.TrimSpace(s), `"'`)
	if s == "" {
		return "", false
	}
	s = filepath.Clean(s)
	if strings.EqualFold(filepath.Base(s), "witcher3.exe") {
		s = filepath.Dir(s)
	}
	for i := 0; i < 3; i++ {
		if isGame(s) {
			return s, true
		}
		s = filepath.Dir(s)
	}
	return "", false
}

// fileVersion reads an exe's file version, as four numbers
func fileVersion(path string) ([4]int, error) {
	var v [4]int
	size, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil {
		return v, err
	}
	buf := make([]byte, size)
	if err := windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&buf[0])); err != nil {
		return v, err
	}
	var fixed *windows.VS_FIXEDFILEINFO
	var n uint32
	if err := windows.VerQueryValue(unsafe.Pointer(&buf[0]), `\`, unsafe.Pointer(&fixed), &n); err != nil {
		return v, err
	}
	if fixed == nil || n == 0 {
		return v, fmt.Errorf("no version")
	}
	v[0] = int(fixed.FileVersionMS >> 16)
	v[1] = int(fixed.FileVersionMS & 0xffff)
	v[2] = int(fixed.FileVersionLS >> 16)
	v[3] = int(fixed.FileVersionLS & 0xffff)
	return v, nil
}

func versionString(v [4]int) string {
	return fmt.Sprintf("%d.%d.%d.%d", v[0], v[1], v[2], v[3])
}

func parseVersion(s string) ([4]int, bool) {
	var v [4]int
	parts := strings.Split(s, ".")
	if len(parts) == 0 || len(parts) > 4 {
		return v, false
	}
	for i, p := range parts {
		if _, err := fmt.Sscanf(p, "%d", &v[i]); err != nil {
			return v, false
		}
	}
	return v, true
}

type proc struct {
	pid  uint32
	path string // full path, "" when Windows wouldn't say
}

// processes named exe (any folder)
func processes(exe string) []proc {
	var out []proc
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if !strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), exe) {
			continue
		}
		p := proc{pid: e.ProcessID}
		if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, e.ProcessID); err == nil {
			buf := make([]uint16, 1024)
			n := uint32(len(buf))
			if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) == nil {
				p.path = windows.UTF16ToString(buf[:n])
			}
			windows.CloseHandle(h)
		}
		out = append(out, p)
	}
	return out
}

func gameRunning() bool { return len(processes("witcher3.exe")) > 0 }

// helpersIn: speech helpers running from this game's helper folder (never
// one from another folder, such as a test copy)
func helpersIn(helperDir string) []proc {
	var out []proc
	for _, p := range processes(helperExe) {
		if p.path != "" && strings.EqualFold(filepath.Dir(p.path), filepath.Clean(helperDir)) {
			out = append(out, p)
		}
	}
	return out
}

func stopProcess(pid uint32) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if err := windows.TerminateProcess(h, 0); err != nil {
		return err
	}
	windows.WaitForSingleObject(h, 5000)
	return nil
}

// documents: Windows' own Documents folder (it may be in OneDrive)
func documents() (string, error) {
	return windows.KnownFolderPath(windows.FOLDERID_Documents, 0)
}

func desktop() (string, error) {
	return windows.KnownFolderPath(windows.FOLDERID_Desktop, 0)
}
