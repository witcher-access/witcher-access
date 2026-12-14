// Did the mod load? (1.0) The mod cannot say that it is missing, so the
// helper does: it looks for the mod's own lines in the game's log, at the
// game's list of switched-off mods (mods.settings, read only) and at how the
// game was started (-debugscripts).
//
// The waiting times, from 167 kept session logs: in all 166 sessions with the
// mod, its first line came before the game's first [MOVIES] line (the log's
// third to seventh line). In the one where it failed to load, the movies came
// and no mod line ever did. So:
//
//   - once the game has written a [MOVIES] line, 20 seconds more
//   - without one, 2 minutes after the session's first lines
//   - nothing in the log at all: 20 seconds when the game was plainly started
//     without -debugscripts, else 5 minutes (the first start may be compiling
//     the scripts)
//
// Only time with the game in front counts, a second at most per look, so a
// player who switches away, or a PC that slept, never sets it off. The log's
// first line comes after the scripts are compiled, so a slow compile is not
// counted either.
package main

import (
	"bytes"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	afterMovie  = 20 * time.Second
	afterLines  = 2 * time.Minute
	noFlagWait  = 20 * time.Second
	nothingWait = 5 * time.Minute

	saySwitchedOff = "The game has switched Witcher Access off, so it won't speak in the game. Close the game if it's open, with Alt and F4, then run the Witcher Access installer again. That switches it back on."
	sayNotLoaded   = "Witcher Access did not load, so the game won't speak. Close the game with Alt and F4, and check that the game is up to date. Then run the Witcher Access installer again: it puts right what it can. The read me that came with the installer says more, under If something goes wrong."
	sayPartOff     = "The game has switched off part of Witcher Access, so some of it won't work. Close the game if it's open, with Alt and F4, then run the Witcher Access installer again. That switches it back on."
	sayLoadedOff   = "Witcher Access did not load, and the game has switched it off. Close the game with Alt and F4, then run the Witcher Access installer again. That switches it back on. If it happens again, look for a new version of Witcher Access, or remove other mods."
	sayNoFlag      = "The game was started without Witcher Access, so it won't speak. Close the game with Alt and F4, then start it with the Witcher Access shortcut on your desktop."
	sayNothing     = "Nothing has come from the game for 5 minutes. It may be showing an error box. If it's still loading, wait. If not, close the game with Alt and F4, then start it with the Witcher Access shortcut on your desktop. If that doesn't help, run the Witcher Access installer again."
)

// how the game was started
const (
	flagUnknown = iota
	flagThere
	flagMissing
)

// modLine: a line the mod wrote
func modLine(l string) bool {
	return strings.HasPrefix(l, "[WA") || strings.HasPrefix(l, "[WitcherAccess]")
}

// the mod's other folders, which the game can switch off on their own (589;
// the installer switches all three back on, modsettings.go)
var modParts = []string{"modwitcheraccesspics", "modwitcheraccessexpansions"}

// offIn: does mods.settings have Enabled=false under the section of this
// mod folder (its name, in any case)?
func offIn(data []byte, section string) bool {
	data = bytes.ReplaceAll(data, []byte{0}, nil) // a UTF-16 file
	inside := false
	for l := range strings.SplitSeq(string(data), "\n") {
		l = strings.TrimSpace(l)
		if i := strings.IndexByte(l, '['); i >= 0 && strings.HasSuffix(l, "]") {
			inside = strings.EqualFold(strings.TrimSpace(l[i+1:len(l)-1]), section)
			continue
		}
		if !inside {
			continue
		}
		if k, v, ok := strings.Cut(l, "="); ok && strings.EqualFold(strings.TrimSpace(k), "enabled") {
			v = strings.TrimSpace(v)
			return strings.EqualFold(v, "false") || v == "0"
		}
	}
	return false
}

// modSwitchedOff: is the mod itself (modWitcherAccess, the scripts) off?
func modSwitchedOff(data []byte) bool { return offIn(data, "modwitcheraccess") }

// modPartOff: is one of the mod's other folders (the pictures, the
// expansions' add-on) off while the scripts are on? (572's follow-up: the
// warning was for the scripts' folder alone)
func modPartOff(data []byte) bool {
	if modSwitchedOff(data) {
		return false
	}
	for _, p := range modParts {
		if offIn(data, p) {
			return true
		}
	}
	return false
}

// modWatch decides when to say that the mod isn't there. It speaks once for
// each time the game runs.
type modWatch struct {
	known bool   // the first look at the running programs is done
	pid   uint32 // the game's process, 0 not running
	flag  int

	loaded  bool      // a mod line came in this session
	lines   int       // lines of this session
	movie   bool      // the game's movies menu has written
	freshAt time.Time // when the log last restarted
	said    bool
	offSaid bool // told, since the game last closed, that it's switched off

	front time.Duration // time in front since the game appeared
	since time.Duration // ... since the session's first line, or its movie
	last  time.Time
}

// session: a new session of the game begins (its log restarted)
func (w *modWatch) session(now time.Time) {
	w.loaded, w.movie, w.lines, w.since = false, false, 0, 0
	w.freshAt = now
}

// helperStarted: the helper itself is starting the game: what is in the log
// is an older session's
func (w *modWatch) helperStarted() { w.known, w.loaded = true, false }

// old: what was in the log before the helper started. A game started without
// -debugscripts writes no log, so then it is an older session's.
func (w *modWatch) old(l string) {
	if w.pid != 0 && w.flag == flagMissing {
		return
	}
	if modLine(l) {
		w.loaded = true
	}
	if strings.TrimSpace(l) != "" {
		// counts as the session's lines, so "nothing has come" isn't said. A
		// movie doesn't count: with the longer wait, a log that the game is
		// about to start afresh isn't taken for this session's
		w.lines++
	}
}

func (w *modWatch) line(l string) {
	if modLine(l) {
		w.loaded = true
	}
	if l == "" {
		return
	}
	w.lines++
	if !w.movie && strings.HasPrefix(l, "[MOVIES]") {
		w.movie, w.since = true, 0
	}
}

// process: the running game's process (0 none); flagOf says how it was
// started. True when the game has just appeared.
func (w *modWatch) process(pid uint32, flagOf func(uint32) int, now time.Time) bool {
	first := !w.known
	w.known = true
	if pid == w.pid {
		return false
	}
	was := w.pid
	w.pid = pid
	if pid == 0 {
		w.offSaid = false
		return false
	}
	w.flag = flagOf(pid)
	if was != 0 {
		return false // Steam started it again
	}
	w.said, w.front = false, 0
	if (!first || w.flag == flagMissing) && (w.freshAt.IsZero() || now.Sub(w.freshAt) > 15*time.Second) {
		// the log still holds the session before
		w.loaded, w.movie, w.lines, w.since = false, false, 0, 0
	}
	return true
}

// check: what to say now, or nothing. switchedOff reads mods.settings.
func (w *modWatch) check(now time.Time, inFront bool, switchedOff func() bool) string {
	step := now.Sub(w.last)
	w.last = now
	step = min(max(step, 0), time.Second)
	if w.pid == 0 || w.said || w.loaded || !inFront {
		return ""
	}
	w.front += step
	if w.lines > 0 {
		w.since += step
		need := afterLines
		if w.movie {
			need = afterMovie
		}
		if w.since < need {
			return ""
		}
		w.said = true
		if switchedOff() {
			if w.offSaid {
				return ""
			}
			return sayLoadedOff
		}
		return sayNotLoaded
	}
	switch {
	case w.flag == flagMissing && w.front >= noFlagWait:
		w.said = true
		return sayNoFlag
	case w.flag != flagMissing && w.front >= nothingWait:
		w.said = true
		return sayNothing
	}
	return ""
}

// startFlag: was the process started with -debugscripts? Reads its command
// line and nothing else.
func startFlag(pid uint32) int {
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return flagUnknown
	}
	defer windows.CloseHandle(p)
	// the answer is a UNICODE_STRING with its text after it
	buf := make([]uint64, 8200)
	size := uint32(len(buf) * 8)
	var got uint32
	if err := windows.NtQueryInformationProcess(p, windows.ProcessCommandLineInformation, unsafe.Pointer(&buf[0]), size, &got); err != nil {
		return flagUnknown
	}
	u := (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0]))
	return flagIn(u.String())
}

func flagIn(cmd string) int {
	if strings.TrimSpace(cmd) == "" {
		return flagUnknown
	}
	if strings.Contains(strings.ToLower(cmd), "-debugscripts") {
		return flagThere
	}
	return flagMissing
}
