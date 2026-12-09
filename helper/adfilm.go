// Audio description of a film with no script timer (573): the new game's
// opening film plays as the loading video, so the mod can only say when it
// starts. The helper times the clips itself, from the same 20 ms tick as the
// rest of ad.go:
//
//	[WAADFilm] <name>     start the clock; play ad\<name>\NN.ogg (or .wav) at the times
//	    in ad\<name>\timing.txt, the game lowered as for a Play. A second one
//	    starts the clock again.
//	[WAADFilmEnd] <why>   the film ended or was skipped: cut over 0.1 s and
//	    bring the game back up over 1.5 s.
//
// With no end line, the film stops by itself at offset + length + 5 s. While
// it runs, Stop, Hold and Go leave it alone (a Stop comes at Geralt's spawn,
// during the film); a Play ends it first.
//
// timing.txt, UTF-8:
//
//	offset <s>             added to every clip's time; may be negative (clips
//	                       already due at the signal are skipped)
//	length <s>             the film's length
//	NN|seconds|dB|hold     one line per clip, in time order
//
// A comma may stand for the point. Blank lines are allowed; anything else odd
// makes the whole file unusable (noted, and spoken once).
package main

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	adFilmGrace   = 5 * time.Second // the safety stop, after offset + length
	adTimingMax   = 64 << 10        // timing.txt's size at most
	adOffsetMax   = 600.0           // seconds either way
	adLengthMax   = 3600.0
	adTimingName  = "timing.txt"
	adFilmMissing = "Audio description: the opening film's description is missing."
)

// adCue: one clip of a film
type adCue struct {
	clip string
	at   float64 // seconds into the film
	db   float64
	hold bool
}

type adTiming struct {
	offset, length float64
	cues           []adCue
}

// adNum: a finite number, with a point or one comma
func adNum(s string) (float64, error) {
	if strings.Count(s, ",") > 1 || strings.Contains(s, ",") && strings.Contains(s, ".") {
		return 0, errors.New("not a number: " + s)
	}
	v, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, errors.New("not a number: " + s)
	}
	return v, nil
}

// parseTiming: a film's timing.txt, strictly
func parseTiming(b []byte) (adTiming, error) {
	var t adTiming
	if len(b) > adTimingMax {
		return t, errors.New("too big")
	}
	if !utf8.Valid(b) {
		return t, errors.New("not UTF-8 text")
	}
	s := strings.TrimPrefix(string(b), "\ufeff")
	var lines []string
	var nums []int
	for i, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines, nums = append(lines, l), append(nums, i+1)
		}
	}
	if len(lines) < 3 {
		return t, errors.New("it needs an offset line, a length line and at least one clip")
	}
	head := func(i int, word string) (float64, error) {
		f := strings.Fields(lines[i])
		if len(f) != 2 || f[0] != word {
			return 0, fmt.Errorf("line %d: not %q and a number", nums[i], word+" <s>")
		}
		v, err := adNum(f[1])
		if err != nil {
			return 0, fmt.Errorf("line %d: %v", nums[i], err)
		}
		return v, nil
	}
	var err error
	if t.offset, err = head(0, "offset"); err != nil {
		return t, err
	}
	if math.Abs(t.offset) > adOffsetMax {
		return t, fmt.Errorf("line %d: the offset is over %g s", nums[0], adOffsetMax)
	}
	if t.length, err = head(1, "length"); err != nil {
		return t, err
	}
	if t.length <= 0 || t.length > adLengthMax {
		return t, fmt.Errorf("line %d: the length is not between 0 and %g s", nums[1], adLengthMax)
	}
	seen := map[string]bool{}
	for i := 2; i < len(lines); i++ {
		bad := func(why string) error { return fmt.Errorf("line %d: %s", nums[i], why) }
		f := strings.Split(lines[i], "|")
		if len(f) != 4 {
			return t, bad("not NN|seconds|dB|hold")
		}
		for j := range f {
			f[j] = strings.TrimSpace(f[j])
		}
		c := adCue{clip: f[0]}
		if !adName(c.clip) {
			return t, bad("an odd clip name: " + f[0])
		}
		if seen[strings.ToLower(c.clip)] {
			return t, bad("clip " + c.clip + " twice")
		}
		seen[strings.ToLower(c.clip)] = true
		if c.at, err = adNum(f[1]); err != nil {
			return t, bad(err.Error())
		}
		if c.at < 0 || c.at > t.length {
			return t, bad("the time is outside the film")
		}
		if n := len(t.cues); n > 0 && c.at <= t.cues[n-1].at {
			return t, bad("not after the clip before it")
		}
		if c.db, err = adNum(f[2]); err != nil {
			return t, bad(err.Error())
		}
		if c.db < 0 || c.db > adMaxDB {
			return t, bad("the dB is not between 0 and 40")
		}
		switch f[3] {
		case "0":
		case "1":
			c.hold = true
		default:
			return t, bad("hold is not 0 or 1")
		}
		t.cues = append(t.cues, c)
	}
	return t, nil
}

// adFilm: the film being described
type adFilm struct {
	name  string
	t     adTiming
	start time.Time // the signal
	next  int       // the next cue
}

// stamp: the PC's local time, to the ms, for setting the offset from a test
func stamp(now time.Time) string { return now.Format("15:04:05.000") }

func (f *adFilm) ms(now time.Time) int64 { return now.Sub(f.start).Milliseconds() }

// filmStart: [WAADFilm] <name>
func (e *adEngine) filmStart(arg string, now time.Time) {
	name := strings.TrimSpace(arg)
	again := ""
	if e.film != nil {
		again = " again: the clock starts afresh"
		e.film = nil
	}
	if e.clip != "" {
		e.snd.cut(adCutTime)
		e.clip = ""
	}
	e.paused, e.hold, e.holdTill, e.holdLeft = false, false, time.Time{}, 0
	at := " at " + stamp(now)
	t, err := e.timing(name)
	if err != nil {
		e.up(now)
		e.note("ad: film " + name + at + ": its description can't be used (" + err.Error() + "); the film plays undescribed")
		if !e.filmSaid {
			e.filmSaid = true
			e.say(adFilmMissing)
		}
		return
	}
	f := &adFilm{name: name, t: t, start: now}
	for f.next < len(t.cues) && t.offset+t.cues[f.next].at < 0 {
		f.next++
	}
	e.film = f
	e.note(fmt.Sprintf("ad: film %s%s%s, %d clips, offset %s s, length %s s, %d already due and skipped",
		name, at, again, len(t.cues), dbText(t.offset), dbText(t.length), f.next))
	e.filmTick(now) // a clip due at once
	if e.clip == "" {
		e.up(now) // lowered by a clip before the film: on its way back up
	}
}

// timing: ad\<name>\timing.txt read and checked
func (e *adEngine) timing(name string) (adTiming, error) {
	if !adName(name) {
		return adTiming{}, errors.New("an odd film name")
	}
	b, err := e.readFile(filepath.Join(e.dir, name, adTimingName))
	if err != nil {
		return adTiming{}, errors.New(adTimingName + " can't be read: " + err.Error())
	}
	t, err := parseTiming(b)
	if err != nil {
		return adTiming{}, errors.New(adTimingName + ", " + err.Error())
	}
	return t, nil
}

// filmTick: from tick: the clip due now; the safety stop
func (e *adEngine) filmTick(now time.Time) {
	f := e.film
	if f == nil {
		return
	}
	el := now.Sub(f.start).Seconds()
	if el >= f.t.offset+f.t.length+adFilmGrace.Seconds() {
		e.filmEnd("no end line by the film's end and 5 s", now)
		return
	}
	due := -1
	for f.next < len(f.t.cues) && f.t.offset+f.t.cues[f.next].at <= el {
		due = f.next
		f.next++
	}
	if due < 0 {
		return
	}
	c := f.t.cues[due]
	if played, down := e.playClip(adPlay{cut: f.name, clip: c.clip, db: c.db, hold: c.hold}, now); played {
		how := ", game down " + dbText(c.db) + " dB"
		if !down {
			how = ", not lowered"
		}
		e.note(fmt.Sprintf("ad: film %s %s at %d ms (%s)%s", f.name, c.clip, f.ms(now), stamp(now), how))
	}
}

// filmEnd: [WAADFilmEnd] <why>, a Play, or the safety stop
func (e *adEngine) filmEnd(why string, now time.Time) {
	if why = strings.TrimSpace(why); why == "" {
		why = "no reason given"
	}
	f := e.film
	if f == nil {
		e.note("ad: film end (" + why + ") at " + stamp(now) + ", no film running")
		return
	}
	e.film = nil
	if e.clip != "" {
		e.snd.cut(adCutTime)
		e.clip = ""
	}
	e.paused = false
	back := ""
	if e.lowered() {
		back = ", game back up"
	}
	e.up(now)
	e.note(fmt.Sprintf("ad: film %s end (%s) at %d ms (%s)%s", f.name, why, f.ms(now), stamp(now), back))
}
