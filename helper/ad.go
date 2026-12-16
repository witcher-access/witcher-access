// Audio description of cutscenes (572): the helper's part. The mod
// (witcheraccess_ad.ws, version 702 on) writes to the game's log:
//
//	[WAADPlay] <cutscene>|<NN>|<dB>|<hold>  play ad\<cutscene>\<NN>.ogg (or .wav) with
//	    the game lowered by dB (down over 0.6 s); after the clip the game comes
//	    back up over 1.5 s, unless hold is 1: then it stays down until the next
//	    Play, 3 s at most. A new Play replaces the clip playing.
//	[WAADStop] <why>   the described cutscene is over: cut the clip (0.1 s)
//	    and bring the game back up. Nothing playing: nothing (one comes at
//	    every spawn and load).
//	[WAADHold] / [WAADGo]  the pause menu: pause the clip / carry on from
//	    where it stopped; the game stays lowered meanwhile.
//	[WAADFilm] <name> / [WAADFilmEnd] <why>  a film with no script timer
//	    (573, adfilm.go): the helper times ad\<name>\timing.txt itself.
//
// Only witcher3.exe's own sound sessions are lowered: never the Windows
// master volume, never the helper's own speech or any other program. The
// level found is always put back: at Stop, at the helper's close, when the
// game closes (at its next start, as Windows keeps a program's level), and at
// the helper's start if an earlier run was closed with the game lowered
// (adlevel.txt holds each session's level found while the game is down). A
// restore that fails (a session gone stale when a headset drops) keeps those
// levels and tries again every second through sessions opened afresh.
//
// This file is the part without Windows calls (tested in ad_test.go); the
// sound is adaudio.go (waveOut) and the game's level admixer.go (the Windows
// audio sessions).
package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	adDownTime = 600 * time.Millisecond  // the game fading down
	adUpTime   = 1500 * time.Millisecond // and back up
	adCutTime  = 100 * time.Millisecond  // a clip cut by Stop
	adHoldMax  = 3 * time.Second         // a hold with no next line
	adLookTime = time.Second             // is the game still running?
	adMaxDB    = 40.0
	adPauseMax = 5 * time.Minute  // held by the pause menu with no Go
	adNoteGap  = 30 * time.Second // a failing level: noted at most this often
)

// spoken once, at the first Play of a run, when the clips' folder is missing
const adMissingWords = "Audio description: the recordings are missing. Run the mod's installer again."

// ---------------------------------------------------------------- parsing

type adPlay struct {
	cut, clip string
	db        float64
	hold      bool
}

// adName: a cutscene's folder or a clip's number, nothing that leaves the
// ad folder
func adName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

// parseADPlay: "cs001_wake_up|03|11|1". dB may have a comma for its point
// ("9,5"); it is kept between 0 and 40.
func parseADPlay(s string) (adPlay, error) {
	f := strings.Split(strings.TrimSpace(s), "|")
	if len(f) < 3 {
		return adPlay{}, errors.New("not cutscene|clip|dB|hold")
	}
	for i := range f {
		f[i] = strings.TrimSpace(f[i])
	}
	p := adPlay{cut: f[0], clip: f[1]}
	if !adName(p.cut) || !adName(p.clip) {
		return adPlay{}, errors.New("an odd cutscene or clip name")
	}
	db, err := strconv.ParseFloat(strings.Replace(f[2], ",", ".", 1), 64)
	if err != nil || math.IsNaN(db) || math.IsInf(db, 0) {
		return adPlay{}, errors.New("an odd dB: " + f[2])
	}
	p.db = math.Max(0, math.Min(adMaxDB, db))
	if len(f) > 3 {
		p.hold = f[3] == "1" || strings.EqualFold(f[3], "true")
	}
	return p, nil
}

// ---------------------------------------------------------------- the clips

// wavClip: a PCM WAV file's sound
type wavClip struct {
	rate, channels, bits int
	data                 []byte
}

func (c *wavClip) block() int { return c.channels * c.bits / 8 }

// parseWav: 16-bit PCM (plain or WAVE_FORMAT_EXTENSIBLE), any rate and
// channels (the clips are 24 kHz mono)
func parseWav(b []byte) (*wavClip, error) {
	if len(b) < 12 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, errors.New("not a WAV file")
	}
	var c wavClip
	haveFmt := false
	for p := 12; p+8 <= len(b); {
		id := string(b[p : p+4])
		n := int(binary.LittleEndian.Uint32(b[p+4 : p+8]))
		body := b[p+8:]
		if n > len(body) {
			n = len(body) // a cut-short file: what there is
		}
		body = body[:n]
		switch id {
		case "fmt ":
			if n < 16 {
				return nil, errors.New("a short fmt chunk")
			}
			tag := binary.LittleEndian.Uint16(body[0:2])
			c.channels = int(binary.LittleEndian.Uint16(body[2:4]))
			c.rate = int(binary.LittleEndian.Uint32(body[4:8]))
			c.bits = int(binary.LittleEndian.Uint16(body[14:16]))
			if tag != 1 && tag != 0xFFFE {
				return nil, fmt.Errorf("not PCM (format %d)", tag)
			}
			haveFmt = true
		case "data":
			c.data = body
		}
		p += 8 + n + n&1
	}
	switch {
	case !haveFmt:
		return nil, errors.New("no fmt chunk")
	case c.bits != 16 || c.channels < 1 || c.channels > 2 || c.rate < 8000 || c.rate > 192000:
		return nil, fmt.Errorf("not 16-bit mono or stereo (%d bits, %d channels, %d Hz)", c.bits, c.channels, c.rate)
	case c.data == nil:
		return nil, errors.New("no data chunk")
	}
	c.data = c.data[:len(c.data)/c.block()*c.block()]
	return &c, nil
}

func loadWav(path string) (*wavClip, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseWav(b)
}

// parseADVol: "75" (per cent, from the game's Audio description volume row)
// as a level, 0.25 to 1
func parseADVol(s string) (float64, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "%")))
	if err != nil || n < 1 || n > 100 {
		return 0, false
	}
	if n < 25 {
		n = 25
	}
	return float64(n) / 100, true
}

// setLevel: the next clips' volume (591). Noted only when it changes: the
// game sends it before every clip
func (e *adEngine) setLevel(arg string) {
	l, ok := parseADVol(arg)
	if !ok {
		e.note(fmt.Sprintf("ad: can't read the volume line %q", arg))
		return
	}
	if l != e.level {
		e.level = l
		e.note(fmt.Sprintf("ad: volume %d%%", pct(float32(l))))
	}
}

// scaleClip: a copy of the clip at level (0 to 1) of its loudness
func scaleClip(c *wavClip, level float64) *wavClip {
	out := &wavClip{rate: c.rate, channels: c.channels, bits: c.bits, data: make([]byte, len(c.data))}
	copy(out.data, c.data)
	for j := 0; j+1 < len(out.data); j += 2 {
		s := int16(binary.LittleEndian.Uint16(out.data[j:]))
		binary.LittleEndian.PutUint16(out.data[j:], uint16(int16(math.Round(float64(s)*level))))
	}
	return out
}

// fadeTail: the next n frames of 16-bit sound from data, fading to silence
func fadeTail(data []byte, block, frames int) []byte {
	if block <= 0 || frames <= 0 {
		return nil
	}
	if max := len(data) / block; frames > max {
		frames = max
	}
	out := make([]byte, frames*block)
	copy(out, data[:frames*block])
	for i := 0; i < frames; i++ {
		g := 1 - float64(i+1)/float64(frames)
		for j := i * block; j+1 < (i+1)*block; j += 2 {
			s := int16(binary.LittleEndian.Uint16(out[j:]))
			binary.LittleEndian.PutUint16(out[j:], uint16(int16(math.Round(float64(s)*g))))
		}
	}
	return out
}

// ---------------------------------------------------------------- the level

// dbFactor: how much of the level is left lowered by db
func dbFactor(db float64) float64 { return math.Pow(10, -db/20) }

// adFade: a fade in dB, straight in time
type adFade struct {
	from, to float64
	at       time.Time
	dur      time.Duration
}

func (f adFade) level(now time.Time) float64 {
	if f.dur <= 0 || !now.Before(f.at.Add(f.dur)) {
		return f.to
	}
	if now.Before(f.at) {
		return f.from
	}
	k := float64(now.Sub(f.at)) / float64(f.dur)
	return f.from + (f.to-f.from)*k
}

func (f adFade) over(now time.Time) bool { return f.dur <= 0 || !now.Before(f.at.Add(f.dur)) }

// ---------------------------------------------------------------- the engine

// adSound: the clip's playing (adaudio.go on Windows; a fake in the tests)
type adSound interface {
	play(c *wavClip) error
	pause()
	resume()
	cut(fade time.Duration) // 0: at once
	playing() bool          // the clip, or its fade, still sounds
}

// adVolume: the game's own sound sessions (admixer.go; a fake in the tests)
type adVolume interface {
	open(pid uint32) ([]float32, error) // each session's level now
	set(levels []float32) error         // the open sessions to these levels
	close()
}

// adState: adlevel.txt, each session's level to put back if the helper
// closes with the game lowered
type adState interface {
	load() ([]float32, bool)
	save(levels []float32)
	clear()
}

type adEngine struct {
	snd   adSound
	vol   adVolume
	state adState
	dir   string // the clips' folder
	load  func(string) (*wavClip, error)
	pid   func() uint32
	note  func(string) // to speechqueue.txt
	say   func(string) // spoken

	clip     string // "cutscene NN" playing; "" none
	paused   bool
	pausedAt time.Time
	hold     bool          // after this clip, stay down
	holdTill time.Time     // the hold's end; zero: no hold running
	holdLeft time.Duration // a hold's time left, while paused

	bases   []float32 // each session's level found; non-nil: the game's sessions are open
	gamePid uint32
	misses  int // looks in a row that didn't find the game
	fade    adFade
	lastSet float64   // the dB last set
	touched bool      // a lowered level was set: the level found must be put back
	pending []float32 // levels to put back when the game is there; nil none

	lastLook   time.Time
	failAt     time.Time // the last note of a failing level
	dirChecked bool      // the clips' folder looked for (at the first Play)

	level float64 // 591: the clips' volume, 0.25 to 1 (the game's Audio description volume row)

	castDip bool      // 992: the game is down only for a character's voice (cast.go)
	castAt  time.Time // its last castdown (a dip not asked for in castDipMax comes up)

	film     *adFilm                      // a film being described (adfilm.go); nil none
	filmSaid bool                         // its missing description spoken (once a run)
	readFile func(string) ([]byte, error) // timing.txt
}

func newADEngine(snd adSound, vol adVolume, st adState, dir string, note, say func(string)) *adEngine {
	e := &adEngine{snd: snd, vol: vol, state: st, dir: dir, load: loadClip, pid: gamePid, note: note, say: say, readFile: os.ReadFile, level: 1}
	if l, ok := st.load(); ok {
		e.pending = l
		note(fmt.Sprintf("ad: an earlier run left the game lowered; its level (%d%%) goes back once the game is found", pct(l[0])))
	}
	return e
}

func pct(l float32) int { return int(math.Round(float64(l) * 100)) }

func dbText(db float64) string { return strconv.FormatFloat(db, 'f', -1, 64) }

// fitLevels: the sessions open now (cur) set to want, one by one; sessions
// beyond want keep their own level
func fitLevels(cur, want []float32) []float32 {
	out := append([]float32(nil), cur...)
	for i := range out {
		if i < len(want) {
			out[i] = want[i]
		}
	}
	return out
}

// downNow: how many dB below the levels found the sessions are now
func downNow(bases, cur []float32) float64 {
	for i, b := range bases {
		if i >= len(cur) || b <= 0 {
			continue
		}
		if cur[i] >= b {
			return 0
		}
		if cur[i] <= 0 {
			return adMaxDB
		}
		return math.Min(adMaxDB, -20*math.Log10(float64(cur[i])/float64(b)))
	}
	return 0
}

// failNote: a failing level is noted the first time, then at most every 30 s
func (e *adEngine) failNote(now time.Time, s string) {
	if e.failAt.IsZero() || now.Sub(e.failAt) >= adNoteGap {
		e.failAt = now
		e.note("ad: " + s)
	}
}

// lowered: the game's sessions are open and not on their way back to the level found
func (e *adEngine) lowered() bool { return e.bases != nil && e.fade.to != 0 }

func (e *adEngine) startFade(to float64, d time.Duration, now time.Time) {
	e.fade = adFade{from: e.fade.level(now), to: to, at: now, dur: d}
}

// up: the game back up over 1.5 s; any hold ends. 992: not while the game is
// down only for a character's voice: that dip ends with its own castup
func (e *adEngine) up(now time.Time) {
	e.hold, e.holdTill, e.holdLeft = false, time.Time{}, 0
	if e.lowered() && !e.castDip {
		e.startFade(0, adUpTime, now)
	}
}

func (e *adEngine) cmd(kind, arg string, now time.Time) {
	if e.film != nil {
		switch kind {
		case "stop", "hold", "go":
			// the film runs on (a Stop comes at Geralt's spawn, during it)
			e.note("ad: " + kind + " " + strings.TrimSpace(arg) + ", during the film: left alone")
			e.apply(now)
			return
		case "play":
			e.filmEnd("a cutscene's line", now)
		}
	}
	switch kind {
	case "play":
		e.play(arg, now)
	case "stop":
		e.stop(arg, now)
	case "hold":
		e.pauseCmd(now)
	case "go":
		e.goCmd(now)
	case "film":
		e.filmStart(arg, now)
	case "filmend":
		e.filmEnd(arg, now)
	case "vol":
		e.setLevel(arg)
	case "castdown": // 992
		e.castDown(now)
	case "castup":
		e.castUp(now)
	}
	e.apply(now)
}

func (e *adEngine) play(arg string, now time.Time) {
	if !e.dirChecked {
		e.dirChecked = true
		if fi, err := os.Stat(e.dir); err != nil || !fi.IsDir() {
			e.note("ad: the clips' folder is missing: " + e.dir)
			e.say(adMissingWords)
		}
	}
	p, err := parseADPlay(arg)
	if err != nil {
		e.note(fmt.Sprintf("ad: can't read the play line %q: %v", arg, err))
		return
	}
	if _, down := e.playClip(p, now); down {
		e.note("ad: play " + p.cut + " " + p.clip + ", game down " + dbText(p.db) + " dB")
	}
}

// playClip: the clip on and the game going down. played: the clip plays;
// down: the game is going down (not: the game not found, noted here).
func (e *adEngine) playClip(p adPlay, now time.Time) (played, down bool) {
	name := p.cut + " " + p.clip
	c, err := e.load(filepath.Join(e.dir, p.cut, p.clip)) // NN.ogg, else NN.wav
	if err != nil {
		why := "not there"
		if !errors.Is(err, os.ErrNotExist) {
			why = err.Error()
		}
		e.note("ad: missing clip " + name + " (" + why + ")")
		e.endClip(now)
		return false, false
	}
	if e.level > 0 && e.level < 1 {
		c = scaleClip(c, e.level)
	}
	if e.clip != "" || e.snd.playing() {
		e.snd.cut(0) // replaced
	}
	e.clip, e.paused, e.hold, e.holdTill, e.holdLeft = "", false, false, time.Time{}, 0
	if err := e.snd.play(c); err != nil {
		e.note("ad: clip " + name + " couldn't play: " + err.Error())
		e.up(now)
		return false, false
	}
	e.clip, e.hold = name, p.hold
	e.castDip = false // 992: the audio description takes the level over, from where it is
	if e.bases == nil && !e.openGame("play "+name) {
		return true, false
	}
	e.startFade(p.db, adDownTime, now)
	return true, true
}

// openGame: the game's sessions opened and the levels found kept (and in
// adlevel.txt); false when the game or its sound isn't there (noted)
func (e *adEngine) openGame(what string) bool {
	pid := e.pid()
	if pid == 0 {
		e.note("ad: " + what + ", the game isn't running: not lowered")
		return false
	}
	levels, err := e.vol.open(pid)
	if err != nil {
		e.note("ad: " + what + ", the game's sound wasn't found, not lowered: " + err.Error())
		return false
	}
	e.bases, e.gamePid, e.misses, e.lastSet, e.touched = levels, pid, 0, 0, false
	e.fade = adFade{}
	if e.pending != nil {
		// a closed game, an earlier run or a failed restore left it
		// lowered: the levels found then are the ones to go back to,
		// and the fade starts from where the game is now
		e.bases = fitLevels(levels, e.pending)
		db := downNow(e.bases, levels)
		e.fade, e.lastSet, e.touched = adFade{from: db, to: db}, db, true
		e.pending = nil
	}
	e.state.save(e.bases)
	return true
}

// castDown (992): a character's clip (cast.go) asks for the game a little
// lower. The audio description always wins: while it has a clip, a hold, a
// film or a pause, or has the game lowered, the level is left to it. A Play
// during a cast dip takes over from where the level is (playClip), and its
// own fade brings the game back; the cast's castup is then ignored.
func (e *adEngine) castDown(now time.Time) {
	if e.castDip {
		e.castAt = now // asked for again
		return
	}
	if e.clip != "" || e.film != nil || e.paused || !e.holdTill.IsZero() || e.lowered() {
		e.note("ad: a character's voice: the audio description has the game's level, left to it")
		return
	}
	if e.bases == nil && !e.openGame("a character's voice") {
		return
	}
	e.castDip, e.castAt = true, now
	e.startFade(castDipDB, castDownTime, now)
	e.note("ad: a character's voice, game down " + dbText(castDipDB) + " dB")
}

// castUp (992): the cast's voices are over: the game back up over 1 s
func (e *adEngine) castUp(now time.Time) {
	if !e.castDip {
		return
	}
	e.castDip = false
	e.startFade(0, castUpTime, now)
}

// endClip: a missing clip: as if the clip had ended, with no hold
func (e *adEngine) endClip(now time.Time) {
	if e.clip != "" {
		e.snd.cut(adCutTime)
		e.clip, e.paused = "", false
	}
	e.up(now)
}

func (e *adEngine) stop(why string, now time.Time) {
	if e.clip == "" && (!e.lowered() || e.castDip) { // 992: a cast dip isn't the AD's
		e.paused = false
		return // idle (one comes at every spawn and load)
	}
	if e.clip != "" {
		e.snd.cut(adCutTime)
		e.clip = ""
	}
	e.paused = false
	if why = strings.TrimSpace(why); why == "" {
		why = "no reason given"
	}
	if e.lowered() {
		e.up(now)
		e.note("ad: stop (" + why + "), game back up")
	} else {
		e.up(now)
		e.note("ad: stop (" + why + ")")
	}
}

func (e *adEngine) pauseCmd(now time.Time) {
	if e.paused || (e.clip == "" && e.holdTill.IsZero()) {
		return
	}
	e.paused, e.pausedAt = true, now
	if e.clip != "" {
		e.snd.pause()
	}
	if !e.holdTill.IsZero() {
		e.holdLeft, e.holdTill = e.holdTill.Sub(now), time.Time{}
	}
	e.note("ad: paused (the pause menu), the game stays down")
}

func (e *adEngine) goCmd(now time.Time) {
	if !e.paused {
		return
	}
	e.paused = false
	if e.clip != "" {
		e.snd.resume()
	}
	if e.holdLeft > 0 {
		e.holdTill, e.holdLeft = now.Add(e.holdLeft), 0
	}
	e.note("ad: carries on")
}

// tick: every 20 ms
func (e *adEngine) tick(now time.Time) {
	if e.paused && now.Sub(e.pausedAt) >= adPauseMax {
		// the pause menu, then the main menu: no Go will come
		e.stop("paused for 5 minutes with no word to carry on", now)
	}
	e.filmTick(now)
	if e.castDip && now.Sub(e.castAt) >= castDipMax { // 992: the helper's cast went quiet
		e.castUp(now)
		e.note("ad: a character's voice dip not asked for in 60 s, game back up")
	}
	if e.clip != "" && !e.paused && !e.snd.playing() {
		e.clip = ""
		if e.hold && e.lowered() {
			e.holdTill = now.Add(adHoldMax)
		} else {
			e.up(now)
		}
	}
	if !e.holdTill.IsZero() && !e.paused && !now.Before(e.holdTill) {
		e.up(now)
		e.note("ad: no next line within 3 s of a hold, game back up")
	}
	if now.Sub(e.lastLook) >= adLookTime {
		e.lastLook = now
		e.look(now)
	}
	e.apply(now)
}

// release: the held sessions closed; what was found, and whether it must go back
func (e *adEngine) release() (bases []float32, touched bool, pid uint32) {
	bases, touched, pid = e.bases, e.touched, e.gamePid
	e.vol.close()
	e.bases, e.touched, e.lastSet, e.fade, e.misses = nil, false, 0, adFade{}, 0
	e.castDip = false // 992
	return
}

// restore: the levels put back through the game's sessions opened afresh
// (one held since the Play may have gone stale)
func (e *adEngine) restore(pid uint32, levels []float32) error {
	if pid == 0 {
		return errors.New("the game isn't running")
	}
	cur, err := e.vol.open(pid)
	if err != nil {
		return err
	}
	err = e.vol.set(fitLevels(cur, levels))
	e.vol.close()
	return err
}

// keep: a restore failed: the levels found are kept, here and in
// adlevel.txt, and look tries again every second
func (e *adEngine) keep(levels []float32, now time.Time, err error) {
	e.pending = levels
	e.state.save(levels)
	e.failNote(now, "the game's level couldn't be put back ("+err.Error()+"); it is tried again every second")
}

// look: once a second, has the game closed while lowered? is there a level
// to put back?
func (e *adEngine) look(now time.Time) {
	if e.bases == nil && e.pending == nil {
		return
	}
	pid := e.pid()
	if e.bases != nil {
		if pid == e.gamePid {
			e.misses = 0
			return
		}
		if pid == 0 {
			// a look at the running programs can fail for a moment: the
			// game counts as gone only after two misses in a row
			if e.misses++; e.misses < 2 {
				return
			}
		}
		// the game closed (or restarted) with its level lowered: Windows
		// keeps a program's level, so it goes back at the game's next start
		e.snd.cut(0)
		e.clip, e.paused, e.hold, e.holdTill, e.holdLeft = "", false, false, time.Time{}, 0
		e.film = nil
		bases, touched, _ := e.release()
		if touched {
			e.pending = bases
			e.state.save(bases)
			e.note(fmt.Sprintf("ad: the game closed while lowered; its level (%d%%) goes back at its next start", pct(bases[0])))
		} else {
			e.state.clear()
		}
		return
	}
	if pid == 0 {
		return
	}
	if err := e.restore(pid, e.pending); err != nil {
		// the game hasn't made its sound yet, or the device is changing
		e.failNote(now, "the game's level couldn't be put back yet ("+err.Error()+"); trying every second")
		return
	}
	e.note(fmt.Sprintf("ad: the game's level put back to %d%%, as found before it was lowered", pct(e.pending[0])))
	e.pending, e.failAt = nil, time.Time{}
	e.state.clear()
}

// apply: the game's sessions to the fade's level now; once back up with no
// clip, the levels found are put back exactly and the sessions closed
func (e *adEngine) apply(now time.Time) {
	if e.bases == nil {
		return
	}
	db := e.fade.level(now)
	done := e.fade.to == 0 && e.fade.over(now)
	if done && e.clip == "" {
		bases, touched, pid := e.release()
		if touched {
			if err := e.restore(pid, bases); err != nil {
				e.keep(bases, now, err)
				return
			}
		}
		e.failAt = time.Time{}
		e.state.clear()
		e.note("ad: the game's level is back as found")
		return
	}
	if math.Abs(db-e.lastSet) >= 0.05 || (done && e.lastSet != 0) {
		lv := make([]float32, len(e.bases))
		k := dbFactor(db)
		for i, b := range e.bases {
			lv[i] = float32(float64(b) * k)
			if done {
				lv[i] = b // exactly what was found
			}
		}
		if err := e.vol.set(lv); err != nil {
			e.failNote(now, "the game's level couldn't be set: "+err.Error())
		}
		e.lastSet = db
		if db != 0 {
			e.touched = true
		}
	}
}

// shutdown: the helper is closing (or its thread faulted): the clip off, the
// game's level back at once. If it can't go back, adlevel.txt keeps it for
// the helper's next start.
func (e *adEngine) shutdown(why string) {
	e.snd.cut(0)
	e.clip, e.paused, e.film = "", false, nil
	if e.bases != nil {
		bases, touched, pid := e.release()
		if !touched {
			e.state.clear()
			return
		}
		if err := e.restore(pid, bases); err != nil {
			e.pending = bases
			e.state.save(bases)
			e.note("ad: " + why + ", and the game's level couldn't be put back (" + err.Error() + "); it goes back at the helper's next start")
			return
		}
		e.state.clear()
		e.note("ad: " + why + ": the game's level put back")
		return
	}
	if e.pending != nil {
		if err := e.restore(e.pid(), e.pending); err == nil {
			e.pending = nil
			e.state.clear()
			e.note("ad: " + why + ": the game's level put back")
		}
	}
}

// ---------------------------------------------------------------- adlevel.txt

// adFile: each session's level found, on one line
type adFile struct{ path string }

func (f adFile) load() ([]float32, bool) {
	b, err := os.ReadFile(f.path)
	if err != nil {
		return nil, false
	}
	var out []float32
	for _, w := range strings.Fields(string(b)) {
		v, err := strconv.ParseFloat(w, 32)
		if err != nil || v < 0 || v > 1 {
			os.Remove(f.path)
			return nil, false
		}
		out = append(out, float32(v))
	}
	if len(out) == 0 {
		os.Remove(f.path)
		return nil, false
	}
	return out, true
}

func (f adFile) save(levels []float32) {
	w := make([]string, len(levels))
	for i, l := range levels {
		w[i] = strconv.FormatFloat(float64(l), 'f', 4, 32)
	}
	os.WriteFile(f.path, []byte(strings.Join(w, " ")+"\r\n"), 0644)
}

func (f adFile) clear() { os.Remove(f.path) }
