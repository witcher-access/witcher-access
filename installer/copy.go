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

// copyFile copies src to dst (folders made as needed) and returns the md5
// of what it read
func copyFile(src, dst string) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return "", err
	}
	if st, err := os.Stat(dst); err == nil && st.Mode().Perm()&0200 == 0 {
		os.Chmod(dst, 0644) // read-only: make it writable first
	}
	// 572: written beside it, then renamed over it, so a copy cut short
	// (a full drive, the PC off) never leaves half a file in its place
	part := dst + ".part"
	out, err := os.Create(part)
	if err != nil {
		return "", err
	}
	h := md5.New()
	_, err = io.Copy(io.MultiWriter(out, h), in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(part, dst)
	}
	if err != nil {
		os.Remove(part)
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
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

// spaceNeeded: what the copy takes on the drive at most: each file's growth
// over the copy it replaces, plus the biggest file (its .part sits beside
// the old one until the rename), plus a margin
func spaceNeeded(game string, files []entry) uint64 {
	var grow, big int64
	for _, e := range files {
		old := int64(0)
		if st, err := os.Stat(filepath.Join(game, e.rel)); err == nil {
			old = st.Size()
		}
		if e.size > old {
			grow += e.size - old
		}
		if e.size > big {
			big = e.size
		}
	}
	return uint64(grow+big) + spaceMargin
}

type copyResult struct {
	copied, same, iniKept int
	badSource             []string // payload files that don't match the manifest
	failed                []string // copies that failed or don't match
	stale                 []string // old files removed from the mod's folders
}

// install copies the payload into the game folder, then checks every file
func installPayload(payload, game string, files []entry, u *ui) (copyResult, error) {
	var r copyResult
	// 572: the Expansions bundle alone is over 100 MB: look before copying
	need := spaceNeeded(game, files)
	if free, err := freeSpace(game); err == nil && free < need {
		return r, errNoSpace{need, free}
	}
	for _, e := range files {
		src := filepath.Join(payload, e.rel)
		dst := filepath.Join(game, e.rel)
		if strings.EqualFold(e.rel, helperIniRel) {
			if _, err := os.Stat(dst); err == nil {
				r.iniKept++
				u.noteFile("kept your " + e.rel)
				continue
			}
		}
		sum, err := copyFile(src, dst)
		if err != nil {
			if os.IsPermission(err) {
				return r, err
			}
			r.failed = append(r.failed, e.rel+": "+err.Error())
			continue
		}
		if sum != e.md5 {
			r.badSource = append(r.badSource, e.rel)
		}
		r.copied++
	}
	// the check: every file read back from the game folder
	for _, e := range files {
		if strings.EqualFold(e.rel, helperIniRel) {
			continue // the player's own settings may differ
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
