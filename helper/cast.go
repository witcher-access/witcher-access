// Version 992: the characters' recorded voices (09c section C). The mod
// writes a pair to the game's log:
//
//	[WACast] mirela_07|3f9a1c0e
//	[WASpeechQ] Ah, the witcher. Good, my knees aren't what they were.
//
// The mark says the very next speech line ([WASpeechQ] or [WASpeech]) may
// be played as voices\<who>\mirela_07.ogg, when the voices are on
// ([WACastVol] above 0), the clip is in voices\index.txt with the same hash
// (the words it was recorded from) and it can be read. Otherwise the text is
// spoken: an old helper ignores the mark and speaks it too.
//
// The clip is an item in the speech queue (queue.go): it plays when its
// turn comes, later lines wait for it, a cut-in fades it out over 0.1 s, its
// text goes into the history. The game's sound dips a little under a clip,
// through the audio description's engine (ad.go, castDown), so only one
// thing ever sets the game's level and the audio description always wins.
//
// Build 993: the lessons' narrator comes the same way, vid narrator_<8 hex>, who
// narrator (voices\narrator\). Its clips stand in for the mod's own voice, so
// they are treated as that voice is: their own volume ([WANarrVol], 100
// until one is seen; 0 speaks the text; [WACastVol] no longer governs
// them), no dip of the game, no gap after them (the clip carries its own
// 0.15 s of quiet), and anything that cuts the mod's voice cuts them at once
// (a 15 ms fade, against a click). The once-a-run missing words fit both.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	castDipDB      = 6.0                     // the game lowered under a clip
	castDownTime   = 300 * time.Millisecond  // fading down
	castUpTime     = 1000 * time.Millisecond // and back up
	castDipMin     = 1500 * time.Millisecond // shorter clips: no dip
	castHold       = 1000 * time.Millisecond // the queue quiet this long: the game back up (held across clip, then instruction)
	castGap        = 250 * time.Millisecond  // after a clip, before the next line
	castReaderWait = 400 * time.Millisecond  // after an NVDA or JAWS line's guessed end, before a clip
	castCutTime    = 100 * time.Millisecond  // a clip cut by a key that speaks
	castNarrCut    = 15 * time.Millisecond   // 993: a narrator clip cut, as at once as the spoken voice
	castMarkAge    = 2 * time.Second         // a mark with no speech line this long after: dropped
	castADWaitMax  = 1500 * time.Millisecond // a clip waiting for an AD clip this long: its text is spoken
	castRefresh    = 20 * time.Second        // a long clip's dip asked for again this often
	castDipMax     = 60 * time.Second        // the engine: a cast dip not asked for again this long comes up
	castCacheMax   = 48                      // decoded clips kept (a repeated line costs nothing); 993: 16 to 48, the task key says a lesson's lines again
)

// 993: the lessons' narrator, its who in the index and its folder
const castNarrator = "narrator"

// spoken once a run, when a clip or the voices' folder is missing
// (993: worded for the narrator's clips too)
const castMissingWords = "The recorded voices are missing. Run the mod's installer again."

// castEntry: a line of voices\index.txt
type castEntry struct {
	who, hash string
	secs      float64
}

// castClip: a clip ready to play in a queue item
type castClip struct {
	vid, who string
	c        *wavClip
}

// narr (993): the lessons' narrator, not a character
func (c *castClip) narr() bool { return c != nil && c.who == castNarrator }

// dur: how long the clip plays
func (c *castClip) dur() time.Duration {
	if c == nil || c.c == nil || c.c.block() <= 0 || c.c.rate <= 0 {
		return 0
	}
	frames := len(c.c.data) / c.c.block()
	return time.Duration(float64(frames) / float64(c.c.rate) * float64(time.Second))
}

// castLevel: the game's dip and whether an AD clip plays (adrun.go's runner;
// a fake in the tests)
type castLevel interface {
	castDown() bool // false: not sent (try again)
	castUp() bool
	adBusy() bool
}

type caster struct {
	snd  adSound   // its own waveOut: the AD and the cues have theirs
	lvl  castLevel // nil: no dip
	dir  string    // voices\ next to the helper
	load func(string) (*wavClip, error)
	note func(string) // to speechqueue.txt
	now  func() time.Time

	index   map[string]castEntry // nil: no index read
	idxMod  time.Time            // index.txt as read
	idxSize int64

	vol     int    // 0 to 100, 0 off ([WACastVol]); 993: every who but the narrator
	narrVol int    // 993: the narrator's, 0 to 100, 0 spoken ([WANarrVol])
	mark    string // "vid|hash" waiting for its speech line
	markAt  time.Time

	missingSaid bool            // castMissingWords spoken this run
	tell        string          // to be said after the line (told)
	noted       map[string]bool // a vid's stale or missing clip noted once

	dipped  bool      // the game is (wanted) down
	downOK  bool      // the engine has had the castdown (a full channel: tried again)
	downAt  time.Time // when castdown was last sent
	idleAt  time.Time // the queue quiet since; zero: not quiet
	cache   map[string]*wavClip
	cacheIn []string // the cache's keys, oldest first
}

func newCaster(snd adSound, lvl castLevel, dir string, note func(string)) *caster {
	c := &caster{snd: snd, lvl: lvl, dir: dir, load: loadClip, note: note, now: time.Now, vol: 100, narrVol: 100,
		noted: map[string]bool{}}
	if !c.look() {
		note("cast: no voices index at " + filepath.Join(dir, "index.txt") + ": the characters' lines are spoken")
	}
	return c
}

// ---------------------------------------------------------------- the index

// parseCastIndex: "vid;who;hash;seconds" a line, lines starting # skipped;
// bad is how many lines couldn't be read
func parseCastIndex(b []byte) (m map[string]castEntry, bad int) {
	m = map[string]castEntry{}
	b = []byte(strings.TrimPrefix(string(b), "\xEF\xBB\xBF")) // a BOM
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, ";")
		if len(f) != 4 {
			bad++
			continue
		}
		for i := range f {
			f[i] = strings.TrimSpace(f[i])
		}
		secs, err := strconv.ParseFloat(f[3], 64)
		if !adName(f[0]) || !adName(f[1]) || !castHash(f[2]) || err != nil || secs < 0 {
			bad++
			continue
		}
		m[f[0]] = castEntry{who: f[1], hash: strings.ToLower(f[2]), secs: secs}
	}
	return m, bad
}

// castHash: 4 to 40 hex digits
func castHash(s string) bool {
	if len(s) < 4 || len(s) > 40 {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}

// look: index.txt read again when it has appeared or changed (one look at
// the file a recorded line); false when there is none
func (c *caster) look() bool {
	path := filepath.Join(c.dir, "index.txt")
	fi, err := os.Stat(path)
	if err != nil {
		if c.index != nil {
			c.note("cast: the voices index has gone: " + err.Error())
		}
		c.index = nil
		return false
	}
	if c.index != nil && fi.ModTime().Equal(c.idxMod) && fi.Size() == c.idxSize {
		return true
	}
	b, err := os.ReadFile(path)
	if err != nil {
		c.note("cast: the voices index can't be read: " + err.Error())
		c.index = nil
		return false
	}
	m, bad := parseCastIndex(b)
	c.index, c.idxMod, c.idxSize = m, fi.ModTime(), fi.Size()
	c.cache, c.cacheIn = nil, nil // the clips may have been made again
	c.note(fmt.Sprintf("cast: voices index read, %d clips, %d lines not understood", len(m), bad))
	return true
}

// ---------------------------------------------------------------- the log lines

// setVol: "[WACastVol] 75", 0 (off) to 100
func (c *caster) setVol(arg string) { c.readVol(arg, &c.vol, "volume") }

// setNarrVol (993): "[WANarrVol] 75", the narrator's, 0 (spoken) to 100
func (c *caster) setNarrVol(arg string) { c.readVol(arg, &c.narrVol, "narrator volume") }

func (c *caster) readVol(arg string, vol *int, what string) {
	n, err := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(arg), "%")))
	if err != nil || n < 0 || n > 100 {
		c.note(fmt.Sprintf("cast: can't read the %s line %q", what, arg))
		return
	}
	if n != *vol {
		*vol = n
		c.note(fmt.Sprintf("cast: %s %d%%", what, n))
	}
}

// volOf (993): the volume for a who
func (c *caster) volOf(who string) int {
	if who == castNarrator {
		return c.narrVol
	}
	return c.vol
}

// setMark: "[WACast] vid|hash", for the next speech line
func (c *caster) setMark(arg string) {
	c.drop()
	c.mark, c.markAt = strings.TrimSpace(arg), c.now()
}

// drop: a line that isn't the mark's speech line: the mark goes
func (c *caster) drop() {
	if c.mark != "" {
		c.note("cast: " + c.mark + " not followed by its speech line: dropped")
		c.mark = ""
	}
}

// take: the speech line after a mark: its clip, or nil to speak the text
func (c *caster) take() *castClip {
	m := c.mark
	c.mark = ""
	if m == "" {
		return nil
	}
	if age := c.now().Sub(c.markAt); age > castMarkAge {
		c.note(fmt.Sprintf("cast: %s came %.1f s before its line: spoken", m, age.Seconds()))
		return nil
	}
	f := strings.Split(m, "|")
	if len(f) != 2 || !adName(strings.TrimSpace(f[0])) || !castHash(strings.TrimSpace(f[1])) {
		c.note(fmt.Sprintf("cast: can't read the mark %q: spoken", m))
		return nil
	}
	vid, hash := strings.TrimSpace(f[0]), strings.ToLower(strings.TrimSpace(f[1]))
	// 993: before the index is read the narrator is known by its vid
	// (narrator_...), so a voice switched off never brings the missing words
	guess := ""
	if strings.HasPrefix(vid, "narrator_") {
		guess = castNarrator
	}
	if c.volOf(guess) <= 0 {
		return nil
	}
	if !c.look() {
		c.missing(vid, "no voices index")
		return nil
	}
	e, ok := c.index[vid]
	if !ok {
		// a line the voices don't have yet: noted, not a missing install
		if !c.noted[vid] {
			c.noted[vid] = true
			c.note("cast: " + vid + " is not in the voices index: spoken")
		}
		return nil
	}
	if e.hash != hash {
		if !c.noted[vid] {
			c.noted[vid] = true
			c.note("cast: " + vid + " was recorded from other words (index " + e.hash + ", the mod " + hash + "): spoken")
		}
		return nil
	}
	vol := c.volOf(e.who) // 993: the index's who decides
	if vol <= 0 {
		return nil
	}
	key := vid + "|" + hash
	w, err := c.cache[key], error(nil)
	if w == nil {
		w, err = c.load(filepath.Join(c.dir, e.who, vid))
		if err == nil {
			c.keep(key, w)
		}
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c.missing(vid, "its clip is missing ("+e.who+"\\"+vid+".ogg)")
		} else if !c.noted[vid] {
			c.noted[vid] = true
			c.note("cast: " + vid + " can't be read, spoken: " + err.Error())
		}
		return nil
	}
	if vol < 100 {
		w = scaleClip(w, float64(vol)/100)
	}
	return &castClip{vid: vid, who: e.who, c: w}
}

// keep: a decoded clip into the cache, the oldest out past castCacheMax
func (c *caster) keep(key string, w *wavClip) {
	if c.cache == nil {
		c.cache = map[string]*wavClip{}
	}
	if len(c.cacheIn) >= castCacheMax {
		delete(c.cache, c.cacheIn[0])
		c.cacheIn = c.cacheIn[1:]
	}
	c.cache[key] = w
	c.cacheIn = append(c.cacheIn, key)
}

// missing: noted once a vid; castMissingWords said once a run
func (c *caster) missing(vid, why string) {
	if !c.noted[vid] {
		c.noted[vid] = true
		c.note("cast: " + vid + ": " + why + ": spoken")
	}
	if !c.missingSaid {
		c.missingSaid = true
		c.tell = castMissingWords
	}
}

// told: words to say after the line (castMissingWords), once
func (c *caster) told() string {
	t := c.tell
	c.tell = ""
	return t
}

// ---------------------------------------------------------------- playing

func (c *caster) play(cc *castClip) error {
	if c.snd.playing() {
		c.snd.cut(0)
	}
	if err := c.snd.play(cc.c); err != nil {
		return err
	}
	c.idleAt = time.Time{}
	// 993: not under the narrator, who stands in for the mod's own voice
	// (which never dips the game)
	if cc.dur() >= castDipMin && c.lvl != nil && !cc.narr() {
		// sent at every long clip: the engine ignores it while dipped, and
		// dips again if the audio description had the level meanwhile
		c.dipped = true
		c.sendDown(c.now())
	}
	return nil
}

func (c *caster) sendDown(now time.Time) {
	c.downOK = c.lvl.castDown()
	c.downAt = now
}

func (c *caster) playing() bool { return c.snd.playing() }

// cut: the clip playing off, faded; 993: a narrator clip as at once as the
// spoken voice
func (c *caster) cut(cc *castClip) {
	if cc.narr() {
		c.snd.cut(castNarrCut)
		return
	}
	c.snd.cut(castCutTime)
}

func (c *caster) adBusy() bool { return c.lvl != nil && c.lvl.adBusy() }

// tick: every look at the queue; idle: nothing said and nothing waiting.
// The game comes back up once the queue has been quiet for castHold, so a
// clip and the instruction after it share one dip.
func (c *caster) tick(now time.Time, idle bool) {
	if !c.dipped {
		return
	}
	// not sent (a full channel): again; a long clip: asked for again, as the
	// engine lets a dip go after castDipMax with no word
	if !c.downOK || (c.snd.playing() && now.Sub(c.downAt) >= castRefresh) {
		c.sendDown(now)
	}
	if !idle {
		c.idleAt = time.Time{}
		return
	}
	if c.idleAt.IsZero() {
		c.idleAt = now
		return
	}
	if now.Sub(c.idleAt) >= castHold && c.lvl.castUp() { // not sent: again next time
		c.dipped, c.idleAt = false, time.Time{}
	}
}

// ---------------------------------------------------------------- the app

// castLine: [WACast], [WACastVol] and (993) [WANarrVol]; true when the line was one of them
func (a *app) castLine(line string) bool {
	if t, ok := tagged(line, "[WACast]"); ok {
		if a.cast != nil {
			a.cast.setMark(t)
		}
		return true
	}
	if t, ok := tagged(line, "[WACastVol]"); ok {
		if a.cast != nil {
			a.cast.setVol(t)
		}
		return true
	}
	if t, ok := tagged(line, "[WANarrVol]"); ok { // 993
		if a.cast != nil {
			a.cast.setNarrVol(t)
		}
		return true
	}
	return false
}
