// The speech queue (nav review B9, helper 0.3) and the speech history (P22,
// helper 0.4).
package main

import (
	"fmt"
	"io"
	"strings"
	"time"
)

type speaker struct {
	v     voice
	now   func() time.Time
	con   io.Writer // the console window
	notes io.Writer // speechqueue.txt next to the exe
	words *saying   // (1.0) how a line is said (words.go); nil: as it is

	// the queue (0.3)
	queue   []qline
	curLvl  int       // the level of the line being said, 0 none
	curAt   time.Time // when it was started
	curEnd  time.Time // NVDA and JAWS: when it should have been said
	curText string    // the line being said
	curWho  string    // the voice saying it

	// 992: the characters' recorded voices (cast.go); nil none
	cast      *caster
	curClip   *castClip     // the clip playing in the line's place; nil none
	endAt     time.Time     // when the last line or clip ended (NVDA and JAWS: its guess)
	endReader bool          // it was said by NVDA or JAWS
	endClip   bool          // it was a clip
	endNarr   bool          // 993: it was the narrator's clip (no gap after it)
	endGuess  time.Duration // an NVDA or JAWS line's guessed length
	adWaitAt  time.Time     // the next clip waiting for an AD clip since

	// 994: the lesson line (lesson.go, ruling 60)
	les      []qline        // lesson lines waiting, in order
	curLes   bool           // the line being said is a lesson line
	curInstr bool           // ... the step's instruction
	curPress bool           // the line being said came from the player's press
	curItem  qline          // the line being said, to say again
	freeAt   time.Time      // when the voice last fell quiet (an end or a cut)
	rep      *qline         // a lesson line cut early, to say again; nil none
	repN     map[string]int // how often each line has been said again this step
	lastIns  string         // the last instruction
	passed   bool           // the engine marked the step as passed
	held     *qline         // 997: the mod's newest line, held while the narrator speaks; nil none
	heldName string         // 997c: the last short line held in the held line's burst (a menu item's name)
	heldLast time.Time      // 997c: when the last held line came in
	lesWaitTill time.Time   // 997d: a lesson line waits for a press's line until then; zero none
	lesWaited   bool        // 997d: it waited: it starts before the lines held meanwhile

	// the speech history (0.4, P22): the last lines of levels 1 and 2, oldest
	// first, to hear again
	hist    []hline
	histMax int
	histSeq int       // the number given to the last line kept
	histCur int       // the line last heard again (its number), 0 none
	histAt  time.Time // when a history key was last pressed
}

type qline struct {
	text string
	lvl  int
	at   time.Time
	hn   int       // its number in the history, 0 none
	clip *castClip // 992: played in the text's place; nil none

	press bool // 994: it cut in ([WASpeech]): what the player's press caused
	ahead bool // 997: a held line newer than the lesson lines waiting: it goes before them
	les   bool // 994: a lesson line
	instr bool // 994: the step's instruction
}

type hline struct {
	n    int
	text string
}

// a history key pressed after this long starts again from the newest line
const histIdle = 15 * time.Second

func newSpeaker(v voice, con, notes io.Writer, histMax int) *speaker {
	if con == nil {
		con = io.Discard
	}
	return &speaker{v: v, now: time.Now, con: con, notes: notes, histMax: histMax, repN: map[string]int{}}
}

// how long a line takes to say, roughly (NVDA and JAWS don't tell): the
// mod's own 25 letters a second, at most 8 seconds
func sayTime(text string) time.Duration {
	d := 300*time.Millisecond + time.Duration(len(text))*40*time.Millisecond
	if d > 8*time.Second {
		d = 8 * time.Second
	}
	return d
}

// note: to the console and speechqueue.txt
func (s *speaker) note(msg string) {
	fmt.Fprintln(s.con, "  ("+msg+")")
	s.noteFile(msg)
}

// noteFile: to speechqueue.txt only
func (s *speaker) noteFile(msg string) {
	if s.notes != nil {
		fmt.Fprintf(s.notes, "%s %s\r\n", s.now().Format("15:04:05.000"), msg)
	}
}

// busy: the line being said is still being said
func (s *speaker) busy() bool {
	if s.curLvl == 0 {
		return false
	}
	if s.curClip != nil { // 992: until the clip ends
		return s.cast.playing() && s.now().Sub(s.curAt) < s.curClip.dur()+5*time.Second
	}
	// (review: a voice that never says it has finished holds nothing up for
	// long)
	if s.now().Sub(s.curAt) > 3*sayTime(s.curText)+2*time.Second {
		return false
	}
	if s.curWho == "Windows voice" && s.v.which() == "Windows voice" {
		if s.now().Sub(s.curAt) < 150*time.Millisecond {
			return true
		}
		if done, known := s.v.finished(); known {
			return !done
		}
	}
	return s.now().Before(s.curEnd)
}

// stop cuts off what is being said
func (s *speaker) stop() {
	if s.curClip != nil { // 992: a clip fades out over 0.1 s (993: the narrator's at once)
		s.cast.cut(s.curClip)
	} else {
		s.v.stop()
	}
	s.curLvl, s.curClip, s.endReader, s.endClip, s.endNarr = 0, nil, false, false, false
	s.curLes, s.curInstr, s.curPress = false, false, false
}

// put adds a line to the waiting lines after every one of its level or more
// important (review: details queued after a name stay before guidance)
func (s *speaker) put(l qline) {
	i := len(s.queue)
	for i > 0 && s.queue[i-1].lvl > l.lvl {
		i--
	}
	s.queue = append(s.queue, qline{})
	copy(s.queue[i+1:], s.queue[i:])
	s.queue[i] = l
}

// add takes a line from the log at its level; it goes into the history
func (s *speaker) add(text string, lvl int, interrupt bool) {
	s.addLine(text, lvl, interrupt, true)
}

func (s *speaker) addLine(text string, lvl int, interrupt, keep bool) {
	s.addItem(text, lvl, interrupt, keep, nil)
}

// addCast (992): a line that may be played as a character's clip (nil:
// spoken); its text goes into the history
func (s *speaker) addCast(text string, lvl int, interrupt bool, clip *castClip) {
	s.addItem(text, lvl, interrupt, true, clip)
}

func (s *speaker) addItem(text string, lvl int, interrupt, keep bool, clip *castClip) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	hn := 0
	if keep {
		hn = s.remember(text, lvl)
	}
	l := qline{text: text, lvl: lvl, at: s.now(), hn: hn, clip: clip, press: interrupt && lvl == 1}
	if s.narrFirst() { // 997: the narrator speaks first: the mod's line is held
		s.hold(l)
		s.next()
		return
	}
	if s.held != nil { // 997: she has just finished: the newer line goes instead
		s.note("held line dropped, a newer one: " + s.held.text)
		s.held = nil
		s.heldName = ""
	}
	busy := s.busy()
	if !interrupt {
		s.put(l)
	} else if busy && s.curLvl < lvl {
		// something more important is being said: this waits. Guidance
		// replaces guidance already waiting; up to two events wait
		keep := s.queue[:0]
		events := 0
		for _, q := range s.queue {
			if lvl == 3 && q.lvl == 3 {
				s.note("replaced while waiting: " + q.text)
				continue
			}
			if q.lvl == 2 {
				events++
			}
			keep = append(keep, q)
		}
		s.queue = keep
		if lvl == 2 && events >= 2 {
			s.dropFirst(2)
		}
		s.put(l)
		s.note(fmt.Sprintf("level %d waits behind level %d: %s", lvl, s.curLvl, text))
	} else {
		// it cuts in: waiting guidance goes; waiting events of a more
		// important level stay, after it (review: a key press doesn't wipe
		// "deadly drop ahead")
		keep := s.queue[:0]
		for _, q := range s.queue {
			if q.lvl == 3 || (q.lvl >= lvl && q.lvl != 2) {
				if q.lvl < 3 {
					s.note("cut: " + q.text)
				}
				continue
			}
			keep = append(keep, q)
		}
		s.queue = keep
		if lvl == 2 {
			s.dropFirst(2)
		}
		if busy {
			s.stopBy("a key line: "+text, true) // 994: noted; a lesson line is said again
		} else if s.curLvl != 0 && s.lesAbout() {
			s.ended() // 995: only with a lesson line about; otherwise as 993 (endAt and endGuess untouched)
		}
		s.curLvl, s.curClip, s.curLes = 0, nil, false
		s.put(l)
	}
	s.next()
}

// clearWaiting drops the lines waiting to be said without cutting off the
// one being said (0.4, nav review B9: Soundscape's third queue action, after
// "interrupt" and "queue"). Waiting events stay, as they do for a key press.
// The mod has taken the cleared lines back, so they leave the history too.
func (s *speaker) clearWaiting() {
	keep := s.queue[:0]
	for _, q := range s.queue {
		if q.lvl == 2 {
			keep = append(keep, q)
			continue
		}
		if q.lvl == 1 {
			s.note("cleared: " + q.text)
			s.forget(q.hn)
		}
	}
	s.queue = keep
	if s.held != nil { // 997: a held line is waiting too
		s.note("cleared: " + s.held.text)
		s.forget(s.held.hn)
		s.held = nil
		s.heldName = ""
	}
}

// cutClip: a recorded clip playing (narrator or character) is cut as [WASpeech]
// would cut it; the spoken voice is left alone ([WASpeechC], ruling 44)
func (s *speaker) cutClip() {
	if s.curLes && s.busy() { // 997: the mod's voice never cuts her
		s.note("not cut by a clear, the narrator speaks first: " + s.curText)
		return
	}
	if s.curClip != nil {
		s.note("clip cut by a clear: " + s.curText)
		s.stopBy("a clear", true)
	}
}

// dropFirst drops the oldest waiting line of this level
func (s *speaker) dropFirst(lvl int) {
	for i, q := range s.queue {
		if q.lvl == lvl {
			s.note("too many waiting, dropped: " + q.text)
			s.queue = append(s.queue[:i], s.queue[i+1:]...)
			return
		}
	}
}

// next starts the next waiting line once the voice is free
func (s *speaker) next() {
	s.nextLine()
	if s.cast != nil { // 992: the game's dip held until the queue is quiet
		s.cast.tick(s.now(), s.curLvl == 0 && len(s.queue) == 0 && len(s.les) == 0)
	}
}

func (s *speaker) nextLine() {
	who := s.v.which()
	if s.curLvl != 0 && s.curClip == nil && who != s.curWho {
		// the voice changed mid-line (review): the old one stops
		s.v.stopOld(s.curWho)
		s.curLvl = 0
	}
	// lines too old to say go now, not when the voice is next free (the log
	// then says how long they really waited)
	keep := s.queue[:0]
	for _, q := range s.queue {
		age := s.ageOf(q)
		if (q.lvl == 3 && age > 2*time.Second) || (q.lvl == 2 && age > 8*time.Second) {
			s.note(fmt.Sprintf("dropped, waited %.1f s: %s", age.Seconds(), q.text))
			continue
		}
		keep = append(keep, q)
	}
	s.queue = keep
	if !s.lesWaitTill.IsZero() { // 997d: a lesson line waits for a press's line
		if s.busy() && s.curPress && !s.curLes && len(s.les) > 0 {
			if s.now().Before(s.lesWaitTill) {
				return
			}
			s.noteFile(fmt.Sprintf("lesson line waited %.1f s for a press's line, cut: %s", s.now().Sub(s.curAt).Seconds(), s.curText))
			s.stopBy("a lesson line", false)
		} else if len(s.les) > 0 {
			s.noteFile(fmt.Sprintf("lesson line waited %.1f s for a press's line, said whole: %s", s.now().Sub(s.curAt).Seconds(), s.curText))
		}
		s.lesWaitTill = time.Time{}
		s.lesWaited = len(s.les) > 0
	}
	if s.busy() {
		return
	}
	if s.curLvl != 0 {
		s.ended() // 992
	}
	s.curLvl = 0
	if s.lesNext(who) { // 994: a lesson line's turn (997: at once)
		return
	}
	s.unhold() // 997: she has finished: the newest held line
	for {
		i := s.firstFree() // 994: with a lesson line waiting, only what may go first
		if i < 0 {
			return
		}
		l := s.queue[i]
		s.queue = append(s.queue[:i:i], s.queue[i+1:]...)
		age := s.ageOf(l)
		if (l.lvl == 3 && age > 2*time.Second) || (l.lvl == 2 && age > 8*time.Second) {
			s.note(fmt.Sprintf("dropped, waited %.1f s: %s", age.Seconds(), l.text))
			continue
		}
		if s.castWait(&l) { // 992
			s.queue = append(s.queue[:i:i], append([]qline{l}, s.queue[i:]...)...)
			return
		}
		if l.clip != nil && s.startClip(l, who) { // 992
			s.curPress = l.press
			return
		}
		if age > 300*time.Millisecond {
			s.note(fmt.Sprintf("said after waiting %.1f s: %s", age.Seconds(), l.text))
		}
		// (0.4) every line as it starts, with its time: lines that start
		// within a second of another can be counted (nav review B9's measure)
		s.noteFile(fmt.Sprintf("say L%d: %s", l.lvl, l.text))
		// the voice is free: nothing to cut off, and a screen reader's own
		// reading isn't cut by a line that only waited
		said := s.words.say(l.text)
		s.v.say(said, who == "Windows voice")
		s.curLvl = l.lvl
		s.curAt = s.now()
		s.curEnd = s.curAt.Add(sayTime(said))
		s.curText = l.text
		s.curWho = who
		s.curPress = l.press
		return
	}
}

// ---------------------------------------------------------------- 992: clips

// ended: the line or clip being said has come to its end
func (s *speaker) ended() {
	s.lesEnded() // 994
	s.endAt, s.endClip, s.endReader = s.now(), s.curClip != nil, false
	s.endNarr = s.curClip.narr() // 993
	if s.curClip == nil && s.curWho != "Windows voice" {
		s.endAt, s.endReader = s.curEnd, true // only guessed (sayTime)
		s.endGuess = s.curEnd.Sub(s.curAt)
	}
	s.curClip = nil
	s.freeAt, s.curLes, s.curInstr, s.curPress = s.endAt, false, false, false // 994
}

// castWait: the next item can't start yet. A clip after an NVDA or JAWS
// line waits the guess plus 0.4 s (the guess may be short), and waits for an
// audio description clip; anything after a clip waits 0.25 s, so the change
// of voice is clean. 993: not after the narrator's: its clip ends in 0.15 s
// of quiet of its own, and the mod's voice leaves no gap either.
func (s *speaker) castWait(l *qline) bool {
	now := s.now()
	if s.endClip && !s.endNarr && now.Before(s.endAt.Add(castGap)) {
		return true
	}
	if l.clip == nil || s.cast == nil {
		return false
	}
	if s.endReader && now.Before(s.endAt.Add(castReaderWait)) {
		return true
	}
	if !s.cast.adBusy() {
		s.adWaitAt = time.Time{}
		return false
	}
	if s.adWaitAt.IsZero() {
		s.adWaitAt = now
	}
	if now.Sub(s.adWaitAt) < castADWaitMax {
		return true
	}
	// the AD clip goes on: the line in the player's voice instead
	s.note("clip " + l.clip.vid + " waited 1.5 s for audio description, spoken instead")
	l.clip, s.adWaitAt = nil, time.Time{}
	return false
}

// ageOf: how long a line has waited, not counting a clip playing or the
// time before it ended (a warning behind a story clip isn't lost to it)
func (s *speaker) ageOf(q qline) time.Duration {
	if s.curClip != nil {
		return 0
	}
	from := q.at
	if s.endClip && s.endAt.After(from) {
		from = s.endAt
	}
	return s.now().Sub(from)
}

// startClip: the clip plays in the line's place; false (noted) when it
// can't, and the line is spoken instead
func (s *speaker) startClip(l qline, who string) bool {
	if age := s.now().Sub(l.at); age > 300*time.Millisecond {
		s.note(fmt.Sprintf("clip played after waiting %.1f s: %s", age.Seconds(), l.clip.vid))
	}
	if s.endReader && s.now().Before(s.endAt.Add(s.endGuess)) {
		// NVDA or JAWS may still be on the last line (only guessed): it
		// stops, as for a line that cuts in
		s.v.stop()
	}
	if err := s.cast.play(l.clip); err != nil {
		s.note("clip " + l.clip.vid + " couldn't play, spoken instead: " + err.Error())
		return false
	}
	s.noteFile(fmt.Sprintf("clip L%d: %s: %s", l.lvl, l.clip.vid, l.text))
	s.curLvl, s.curAt, s.curText, s.curWho, s.curClip = l.lvl, s.now(), l.text, who, l.clip
	s.curEnd = s.curAt.Add(l.clip.dur())
	return true
}

// ---------------------------------------------------------------- history

// remember keeps a line for the history: what the player asked for and
// events (levels 1 and 2), not guidance (level 3), which the guide says
// again anyway. A line the same as the one before isn't kept twice. It returns
// the line's number in the history, 0 when it wasn't kept.
func (s *speaker) remember(text string, lvl int) int {
	if s.histMax <= 0 || lvl > 2 {
		return 0
	}
	if k := len(s.hist); k > 0 && s.hist[k-1].text == text {
		return 0
	}
	s.histSeq++
	s.hist = append(s.hist, hline{s.histSeq, text})
	if over := len(s.hist) - s.histMax; over > 0 {
		s.hist = append(s.hist[:0], s.hist[over:]...)
	}
	return s.histSeq
}

// forget takes line number n out of the history
func (s *speaker) forget(n int) {
	if n == 0 {
		return
	}
	for i, h := range s.hist {
		if h.n == n {
			s.hist = append(s.hist[:i], s.hist[i+1:]...)
			return
		}
	}
}

// history says a line again (P22). cmd is "older", "newer" or "last".
//   - The first press (or one 15 seconds after the last) says the newest
//     line, "History 1 of 10"; each "older" goes one line further back.
//   - Past the oldest line it starts again at the newest ("Back to the
//     newest"), so one button is enough.
//   - "newer" comes forward again; at the newest it says "No newer lines".
//   - "last" says the newest line.
//
// New lines arriving meanwhile don't move the place; the count is from the
// newest line now.
func (s *speaker) history(cmd string) {
	switch strings.ToLower(strings.TrimSpace(cmd)) {
	case "older", "back", "previous", "prev", "earlier":
		cmd = "older"
	case "newer", "forward", "next", "later":
		cmd = "newer"
	case "last", "newest", "repeat", "again":
		cmd = "last"
	default:
		s.note("unknown history command: " + cmd)
		return
	}
	if s.histMax <= 0 {
		s.sayHist("The speech history is off")
		return
	}
	if len(s.hist) == 0 {
		s.sayHist("No speech history yet")
		return
	}
	now := s.now()
	fresh := s.histCur == 0 || now.Sub(s.histAt) > histIdle
	s.histAt = now
	newest := len(s.hist) - 1
	i := -1 // where the player is: the line last heard again
	if !fresh {
		for j, h := range s.hist {
			if h.n == s.histCur {
				i = j
			}
		}
	}
	lead := ""
	switch {
	case fresh || cmd == "last":
		i = newest
	case cmd == "older":
		if i <= 0 {
			// past the oldest line (or it has been pushed out)
			i = newest
			lead = "Back to the newest. "
		} else {
			i--
		}
	default: // newer
		if i == newest {
			s.sayHist("No newer lines")
			return
		}
		if i < 0 {
			i = newest
		} else {
			i++
		}
	}
	s.histCur = s.hist[i].n
	s.sayHist(fmt.Sprintf("%s%sHistory %d of %d", lead, sentence(s.hist[i].text), newest-i+1, len(s.hist)))
}

// sayHist says a history line: like a key press, it cuts in, and it doesn't
// go into the history itself
func (s *speaker) sayHist(text string) {
	fmt.Fprintln(s.con, "> history:", text)
	s.addLine(text, 1, true, false)
}

// sentence ends a line with a full stop (unless it has its own) and a space
func sentence(t string) string {
	t = strings.TrimSpace(t)
	if t == "" {
		return ""
	}
	switch t[len(t)-1] {
	case '.', '!', '?':
		return t + " "
	}
	return t + ". "
}
