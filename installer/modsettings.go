// The game's own list of switched-off mods (v607). Since the game's 5.02
// update (28 November 2026) it keeps Documents\The Witcher 3\mods.settings,
// and when a mod fails to load it writes Enabled=false under that mod's
// [section] and then skips the mod at every start without a word. An
// install or update runs with the game closed, so it puts Witcher Access
// back on, keeping the file as it was beside it.

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf16"
)

// the mod's sections in mods.settings: its mod folders' names in lower case
var modsSections = []string{"modwitcheraccess", "modwitcheraccesspics", "modwitcheraccessexpansions"}

func isModsSection(name string) bool {
	for _, s := range modsSections {
		if strings.EqualFold(name, s) {
			return true
		}
	}
	return false
}

var (
	sectionLine = regexp.MustCompile(`^[^\[]*\[(.+)\]\s*$`)
	enabledLine = regexp.MustCompile(`(?i)^(\s*enabled\s*=\s*)(\S*)(\s*)$`)
)

// enableMod turns Enabled=false (or 0) into Enabled=true under the mod's
// section, keeping every other line and the line endings as they are. changed
// says whether anything was switched back on. Wide text (UTF-16) stays wide:
// all that the speech helper counts as off (watch.go) is switched back on.
func enableMod(data []byte) (out []byte, changed bool) {
	if bytes.IndexByte(data, 0) < 0 || len(data) < 2 {
		return enableIn(data)
	}
	lo, hi := 0, 1 // which byte of a pair comes first
	if data[0] == 0 || (data[0] == 0xFE && data[1] == 0xFF) {
		lo, hi = 1, 0
	}
	n := len(data) / 2
	u := make([]uint16, n)
	for i := range u {
		u[i] = uint16(data[2*i+lo]) | uint16(data[2*i+hi])<<8
	}
	text, changed := enableIn([]byte(string(utf16.Decode(u))))
	if !changed {
		return data, false
	}
	u = utf16.Encode([]rune(string(text)))
	out = make([]byte, 2*len(u), 2*len(u)+1)
	for i, c := range u {
		out[2*i+lo], out[2*i+hi] = byte(c), byte(c>>8)
	}
	return append(out, data[2*n:]...), true
}

func enableIn(data []byte) (out []byte, changed bool) {
	lines := bytes.SplitAfter(data, []byte("\n"))
	inside := false
	for i, l := range lines {
		if m := sectionLine.FindSubmatch(bytes.TrimRight(l, "\r\n")); m != nil {
			inside = isModsSection(strings.TrimSpace(string(m[1])))
			continue
		}
		if !inside {
			continue
		}
		body := bytes.TrimRight(l, "\r\n")
		end := l[len(body):]
		if m := enabledLine.FindSubmatch(body); m != nil && (strings.EqualFold(string(m[2]), "false") || string(m[2]) == "0") {
			nl := append([]byte{}, m[1]...)
			nl = append(nl, "true"...)
			nl = append(nl, m[3]...)
			lines[i] = append(nl, end...)
			changed = true
		}
	}
	return bytes.Join(lines, nil), changed
}

// modsSettingsStep puts the mod back on in mods.settings if the game had
// switched it off. A missing file or section is fine: the game adds the mod
// at its next start. Never fails the install.
func (in *inst) modsSettingsStep() {
	u := in.u
	path := filepath.Join(in.docs, "The Witcher 3", "mods.settings")
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			u.note("mods.settings: " + err.Error())
		}
		return
	}
	out, changed := enableMod(data)
	if !changed {
		return
	}
	backup := path + ".wa-backup"
	if err := os.WriteFile(backup, data, 0644); err != nil {
		u.note("mods.settings backup: " + err.Error())
		u.say("The game had switched Witcher Access off after a failed start, and the installer couldn't switch it back on. In Documents, The Witcher 3, open mods.settings and, under each name that starts with modwitcheraccess, change Enabled=false to Enabled=true.")
		return
	}
	u.noteFile("mods.settings backup: " + backup)
	if err := writeKeys(path, out); err != nil {
		u.note("mods.settings: " + err.Error())
		u.say("The game had switched Witcher Access off after a failed start, and the installer couldn't switch it back on. In Documents, The Witcher 3, open mods.settings and, under each name that starts with modwitcheraccess, change Enabled=false to Enabled=true.")
		return
	}
	u.say("The game had switched Witcher Access off after a failed start. It's switched back on.")
}
