// Version 591: a cue heard in the mod's settings (Y, Triangle or H on a
// sound row). The game's own sound can't be heard there: the pause menu holds
// the game's sounds, and the mod's sounds are placed in the world. So the game
// writes "[WACueHear] wa_bell_2_l" and the helper plays cues\wa_bell_2_l.wav
// (the mod's own sounds, copied next to the helper) through its own waveOut,
// one at a time: a new one cuts the last.
package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

type cuePlayer struct {
	snd  adSound
	dir  string // the cues' folder
	load func(string) (*wavClip, error)
	note func(string) // to speechqueue.txt
	said bool         // the missing folder noted once
}

func newCuePlayer(snd adSound, dir string, note func(string)) *cuePlayer {
	return &cuePlayer{snd: snd, dir: dir, load: loadWav, note: note}
}

// cueName: a sound's name as the mod writes it (wa_bell_2_l), nothing that
// leaves the cues folder
func cueName(s string) bool {
	if len(s) < 4 || len(s) > 64 || !strings.HasPrefix(s, "wa_") {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

// play: the cue named; false (and a note) when it can't be played
func (p *cuePlayer) play(name string) bool {
	name = strings.TrimSpace(name)
	if !cueName(name) {
		p.note("cue: an odd name: " + name)
		return false
	}
	c, err := p.load(filepath.Join(p.dir, name+".wav"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if fi, e := os.Stat(p.dir); e != nil || !fi.IsDir() {
				if !p.said {
					p.said = true
					p.note("cue: no cues folder next to the helper: " + p.dir)
				}
				return false
			}
			p.note("cue: missing " + name + ".wav")
			return false
		}
		p.note("cue: " + name + ".wav can't be read: " + err.Error())
		return false
	}
	if p.snd.playing() {
		p.snd.cut(0)
	}
	if err := p.snd.play(c); err != nil {
		p.note("cue: " + name + " couldn't play: " + err.Error())
		return false
	}
	p.note("cue: played " + name)
	return true
}

// cueHear: the game's "[WACueHear] name" line. Never silent (591's review):
// a sound that can't be played says so, after the row's words
func (a *app) cueHear(name string) {
	if a.cue != nil && a.cue.play(name) {
		return
	}
	if a.sp != nil {
		a.sp.add(cueMissing, 1, false)
	}
}

// cueMissing: said when a cue can't be played (the note says why)
const cueMissing = "That sound can't be played. Its file next to the speech helper is missing or won't open."
