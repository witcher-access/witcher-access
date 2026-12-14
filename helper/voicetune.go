// The game's Screen reader rows (591): the Windows voice's speed and volume,
// set at once from the game's log.
//
//	[WAVoice] rate N  -> the speed, -10 to 10 (0 the voice's usual speed)
//	[WAVoice] vol N   -> the volume, 0 to 100 per cent
//
// The game sends both when it loads and when a row changes, so they replace
// the ini's rate and volume from then on. NVDA and JAWS keep their own: a
// player using one changes speed and volume with its own commands.
package main

import (
	"fmt"
	"strconv"
	"strings"

	shared "witcheraccess/speech/voice"
)

// parseVoiceTune reads "rate N" or "vol N"
func parseVoiceTune(t string) (kind string, n int, ok bool) {
	f := strings.Fields(t)
	if len(f) != 2 || (f[0] != "rate" && f[0] != "vol") {
		return "", 0, false
	}
	n, err := strconv.Atoi(f[1])
	if err != nil {
		return "", 0, false
	}
	if f[0] == "rate" && (n < -10 || n > 10) {
		return "", 0, false
	}
	if f[0] == "vol" && (n < 0 || n > 100) {
		return "", 0, false
	}
	return f[0], n, true
}

// voiceTune: a [WAVoice] line
func (a *app) voiceTune(t string) {
	kind, n, ok := parseVoiceTune(t)
	if !ok {
		a.sp.note("voice: not understood: " + t)
		return
	}
	var set bool
	var msg string
	if kind == "rate" {
		set = a.sp.v.setRate(n)
		msg = fmt.Sprintf("voice: speed %d", n)
	} else {
		set = a.sp.v.setVolume(n)
		msg = fmt.Sprintf("voice: volume %d%%", n)
	}
	if !set {
		a.sp.note(msg + " not set: no Windows voice")
		return
	}
	if who := a.sp.v.which(); who != shared.Windows {
		msg += " (the Windows voice's; " + who + " keeps its own)"
	}
	a.sp.note(msg)
}
