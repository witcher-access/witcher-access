// The voices: NVDA or JAWS when one is running, otherwise the Windows voice
// (SAPI). The voice code itself is in the voice package (helper/voice),
// shared with the installer (build 526). The speech queue (queue.go) talks
// to it only through the voice interface, so the self-tests can use a
// pretend voice.
package main

import (
	"fmt"

	shared "witcheraccess/speech/voice"
)

type voice interface {
	// which reports the voice that will be used right now
	which() string
	// reader: is a screen reader running (it echoes typing and reads focus
	// itself), whatever voice the helper speaks with
	reader() bool
	// say speaks a line, cutting off what is being said when interrupt
	say(text string, interrupt bool)
	// stop cuts off what is being said
	stop()
	// stopOld stops a voice that is no longer the one in use (the voice
	// changed mid-line)
	stopOld(who string)
	// finished: has the line finished? known is false when the voice can't
	// tell (NVDA and JAWS)
	finished() (done, known bool)
	// setRate and setVolume: the Windows voice's speed (-10 to 10) and
	// volume (0 to 100), at once (591); false with no Windows voice
	setRate(rate int) bool
	setVolume(volume int) bool
}

// realVoice: the shared voice, under the names the queue uses
type realVoice struct{ v *shared.Voice }

func newRealVoice(cfg config) *realVoice {
	v := shared.New([]string{exeDir()}, cfg.voice == "windows", cfg.rate, cfg.volume)
	for _, n := range v.Notes {
		fmt.Println(n)
	}
	return &realVoice{v}
}

func (r *realVoice) which() string                   { return r.v.Which() }
func (r *realVoice) reader() bool                    { return r.v.ScreenReader() }
func (r *realVoice) say(text string, interrupt bool) { r.v.Say(text, interrupt) }
func (r *realVoice) stop()                           { r.v.Stop() }
func (r *realVoice) stopOld(who string)              { r.v.StopOld(who) }
func (r *realVoice) finished() (bool, bool)          { return r.v.Finished() }
func (r *realVoice) setRate(n int) bool              { return r.v.SetRate(n) }
func (r *realVoice) setVolume(n int) bool            { return r.v.SetVolume(n) }
