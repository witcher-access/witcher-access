// The payload: its manifest (each file's md5 and size), copying it into the
// game folder, checking every copy, and the mod's old files.
package main

import (
	"bufio"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
)

const (
	manifestName   = "manifest.txt"
	keyListName    = "wa-keys.txt"
	helperDirRel   = "WitcherAccessSpeech"
	reportsDirName = "Witcher Access reports" // the helper's saved problem reports, in Documents, The Witcher 3 (566)
	helperIniRel   = `WitcherAccessSpeech\WitcherAccessSpeech.ini`
	settingsXML    = `bin\config\r4game\user_config_matrix\pc\witcheraccess.xml`
)

// the mod's own folders: removed whole on uninstall; on update, files in
// them that the new version doesn't have are removed. Keep the first three
// where they are (main.go looks at [0] and [2]). Expansions: the Toussaint
// and Hearts of Stone people in our colours (570); the helper's ad folder:
// the audio description's clips (572).
var modFolders = []string{`mods\modWitcherAccess`, `mods\modWitcherAccessPics`, `dlc\dlcwitcheraccess`,
	`mods\modWitcherAccessExpansions`, `WitcherAccessSpeech\ad`}

// folders of test builds that the release replaced: removed whole on
// install, update and uninstall (modWitcherAccessToussaint was 569's probe,
// now inside modWitcherAccessExpansions; two copies would compete)
var oldFolders = []string{`mods\modWitcherAccessToussaint`}

type entry struct {
	md5  string
	size int64
	rel  string // relative to the game folder, with backslashes
}

// readManifest: lines "md5 size path" (the path may have spaces); ; notes
func readManifest(path string) ([]entry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []entry
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		n++
		l := strings.TrimSpace(sc.Text())
		if l == "" || strings.HasPrefix(l, ";") {
			continue
		}
		parts := strings.SplitN(l, " ", 3)
		if len(parts) != 3 || len(parts[0]) != 32 {
			return nil, fmt.Errorf("manifest line %d can't be read", n)
		}
		size, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("manifest line %d: bad size", n)
		}
		rel := filepath.Clean(strings.TrimSpace(parts[2]))
		if filepath.IsAbs(rel) || strings.HasPrefix(rel, "..") {
			return nil, fmt.Errorf("manifest line %d: bad path %q", n, rel)
		}
		out = append(out, entry{strings.ToLower(parts[0]), size, rel})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("the manifest lists no files")
	}
	return out, sc.Err()
}

func fileMD5(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := md5.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

// stageFile copies src to part, beside the file it will replace (folders
// made as needed), and returns the md5 of what it read
func stageFile(src, part string) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(part), 0755); err != nil {
		return "", err
	}
	// one left by an earlier run goes first (a link itself, never what it
	// points to); then a new file, never an existing one or a link
	if st, err := os.Lstat(part); err == nil {
		if st.Mode().IsRegular() && st.Mode().Perm()&0200 == 0 {
			os.Chmod(part, 0644) // read-only: Windows won't delete it
		}
		if err := os.Remove(part); err != nil {
			return "", err
		}
	}
	out, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return "", err
	}
	h := md5.New()
	_, err = io.Copy(io.MultiWriter(out, h), in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(part)
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// placeFile puts part in dst's place. Windows won't replace a file that is
// in use (a DLL something has loaded, a program still closing, the running
// updater) but lets it be renamed (598: the update test's NVDA DLL): it
// moves aside to name.old, the new one goes in, and the speech helper
// removes the .old at its next start. Returns the aside's path, "" when
// none was needed; on failure the old file is where it was.
func placeFile(part, dst string) (string, error) {
	if st, err := os.Lstat(dst); err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0200 == 0 {
		os.Chmod(dst, 0644) // read-only: make it writable first (never through a link)
	}
	err := os.Rename(part, dst)
	if err == nil || !exists(dst) {
		return "", err
	}
	aside, aerr := moveAside(dst)
	if aerr != nil {
		return "", fmt.Errorf("%v (and it couldn't be moved aside: %v)", err, aerr)
	}
	if err := os.Rename(part, dst); err != nil {
		os.Rename(aside, dst) // the old one back
		return "", err
	}
	return aside, nil
}

// moveAside renames p to p.old, or p.old-2 and on while an earlier .old is
// still in use
func moveAside(p string) (string, error) {
	err := fmt.Errorf("no free .old name")
	for i := 1; i <= 9; i++ {
		a := p + ".old"
		if i > 1 {
			a = fmt.Sprintf("%s.old-%d", p, i)
		}
		os.Remove(a) // an earlier update's, unless something still holds it
		if exists(a) {
			continue
		}
		if err = os.Rename(p, a); err == nil {
			return a, nil
		}
	}
	return "", err
}

// asideListName: in the helper's folder, the names of the files there that
// the installer moved aside (one per line); the helper deletes only those,
// then the list (598)
const asideListName = "moved-aside.txt"

// noteAside adds to the helper folder's list the files moved aside in it
// (the ones elsewhere are in the mod's folders, tidied as old files)
func noteAside(game string, asides []string) error {
	hdir := filepath.Join(game, helperDirRel)
	var b strings.Builder
	for _, a := range asides {
		if strings.EqualFold(filepath.Dir(a), hdir) {
			b.WriteString(filepath.Base(a) + "\r\n")
		}
	}
	if b.Len() == 0 {
		return nil
	}
	f, err := os.OpenFile(filepath.Join(hdir, asideListName), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(b.String())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// asideListed: the names in the helper folder's list that are a name
// moveAside gives, in that folder itself
func asideListed(hdir string) []string {
	b, err := os.ReadFile(filepath.Join(hdir, asideListName))
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		n := strings.TrimSpace(l)
		if n != "" && n == filepath.Base(n) && !strings.ContainsAny(n, `/\:`) && asideName(n) {
			out = append(out, n)
		}
	}
	return out
}

// asideRe: the names moveAside gives
var asideRe = regexp.MustCompile(`(?i)\.old(-[2-9])?$`)

// asideName: name is one moveAside gives (name.old, name.old-2 to -9); the
// helper's .bak and .wa-backup copies aren't
func asideName(name string) bool { return asideRe.MatchString(name) }

// folderWritable: a new file can be made in dir without Windows'
// permission. An access-denied on one file in such a folder is that file's
// own (in use, read-only), and asking for permission wouldn't help (598).
var folderWritable = func(dir string) bool {
	f, err := os.CreateTemp(dir, "wa-write-test-*.tmp")
	if err != nil {
		return false
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	return true
}

// sameAs: the file at p is already e (its size and md5)
func sameAs(p string, e entry) bool {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() || st.Size() != e.size {
		return false
	}
	sum, _, err := fileMD5(p)
	return err == nil && sum == e.md5
}

// freeSpace: the bytes free to this user on the drive holding dir
var freeSpace = func(dir string) (uint64, error) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	var free uint64
	err = windows.GetDiskFreeSpaceEx(p, &free, nil, nil)
	return free, err
}

// spaceMargin: kept free beyond the copy itself
const spaceMargin = 64 << 20

// errNoSpace: the drive is too full to copy; nothing was copied
type errNoSpace struct{ need, free uint64 }

func (e errNoSpace) Error() string {
	return fmt.Sprintf("not enough free space: %d bytes needed, %d free", e.need, e.free)
}

type copyResult struct {
	copied, same, iniKept int      // copied: files put in place (not 0: the game's folder was changed)
	aside                 []string // files in use, moved aside to .old
	badSource             []string // payload files that don't match the manifest
	failed                []string // copies that failed or don't match
	stale                 []string // old files removed from the mod's folders
}

// installPayload copies the payload into the game folder, then checks every
// file. 598: in two steps. Every file that differs is first copied beside
// its old one (name.part) and checked; only when all of them are there do
// they go into place, so a copy that fails (a full drive, a folder Windows
// protects, a damaged payload) changes nothing. Files that are already the
// same are left alone (an unchanged DLL that something has loaded is never
// touched). The error is errNoSpace, or a permission error when a folder
// itself can't be written without Windows' permission; nothing was changed
// then either.
func installPayload(payload, game string, files []entry, u *ui) (copyResult, error) {
	var r copyResult
	type job struct {
		e         entry
		dst, part string
	}
	var jobs []job
	need := uint64(spaceMargin)
	for _, e := range files {
		dst := filepath.Join(game, e.rel)
		if strings.EqualFold(e.rel, helperIniRel) && exists(dst) {
			r.iniKept++
			u.noteFile("kept your " + e.rel)
			continue
		}
		if sameAs(dst, e) {
			r.same++
			continue
		}
		jobs = append(jobs, job{e, dst, dst + ".part"})
		need += uint64(e.size)
	}
	// 572: the Expansions bundle alone is over 100 MB: look before copying
	// (598: every new copy sits beside its old one until the end)
	if free, err := freeSpace(game); err == nil && free < need {
		return r, errNoSpace{need, free}
	}
	unstage := func() {
		for _, j := range jobs {
			os.Remove(j.part)
		}
	}
	for _, j := range jobs {
		sum, err := stageFile(filepath.Join(payload, j.e.rel), j.part)
		if err != nil {
			if os.IsPermission(err) && !folderWritable(filepath.Dir(j.dst)) {
				unstage()
				return r, err
			}
			r.failed = append(r.failed, j.e.rel+": "+err.Error())
			continue
		}
		if sum != j.e.md5 {
			r.badSource = append(r.badSource, j.e.rel)
			r.failed = append(r.failed, j.e.rel+": the installer's own copy doesn't match its manifest")
		}
	}
	if len(r.failed) > 0 {
		unstage()
		return r, nil // nothing was changed
	}
	notPlaced := map[string]bool{}
	for _, j := range jobs {
		aside, err := placeFile(j.part, j.dst)
		if err != nil {
			os.Remove(j.part)
			r.failed = append(r.failed, j.e.rel+": "+err.Error())
			notPlaced[j.e.rel] = true
			continue
		}
		if aside != "" {
			r.aside = append(r.aside, aside)
			u.noteFile("in use, so moved aside: " + aside)
		}
		r.copied++
	}
	if err := noteAside(game, r.aside); err != nil {
		u.noteFile("the list of files moved aside couldn't be written: " + err.Error())
	}
	// the check: every file read back from the game folder
	for _, e := range files {
		if strings.EqualFold(e.rel, helperIniRel) || notPlaced[e.rel] {
			continue // the player's own settings may differ; a failure is listed once
		}
		sum, size, err := fileMD5(filepath.Join(game, e.rel))
		if err != nil {
			r.failed = append(r.failed, e.rel+": "+err.Error())
		} else if sum != e.md5 || size != e.size {
			r.failed = append(r.failed, e.rel+": doesn't match")
		}
	}
	// old folders, only once every copy is right (572: Toussaint goes only
	// when Expansions is in its place), then old files in the mod's own
	// folders (an older version's scripts would stop the game's scripts
	// compiling)
	if len(r.failed) == 0 && len(r.badSource) == 0 {
		for _, of := range oldFolders {
			p := filepath.Join(game, of)
			if _, err := os.Stat(p); err == nil && os.RemoveAll(p) == nil {
				r.stale = append(r.stale, of)
			}
		}
	}
	// 574: old files go only when every copy is right too, so a clip whose
	// new copy failed keeps its old one until the installer runs again
	if len(r.failed) > 0 || len(r.badSource) > 0 {
		return r, nil
	}
	want := map[string]bool{}
	for _, e := range files {
		want[strings.ToLower(e.rel)] = true
	}
	for _, mf := range modFolders {
		root := filepath.Join(game, mf)
		filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return nil
			}
			rel, _ := filepath.Rel(game, p)
			if !want[strings.ToLower(rel)] {
				if os.Remove(p) == nil {
					r.stale = append(r.stale, rel)
				}
			}
			return nil
		})
	}
	return r, nil
}

// checkPayload: is every file in the payload, the right size? (The md5 is
// checked while copying.)
func checkPayload(payload string, files []entry) []string {
	var bad []string
	for _, e := range files {
		st, err := os.Stat(filepath.Join(payload, e.rel))
		if err != nil {
			bad = append(bad, e.rel+": missing")
		} else if st.Size() != e.size {
			bad = append(bad, e.rel+": wrong size")
		}
	}
	return bad
}
