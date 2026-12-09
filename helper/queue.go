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
	hn   int // its number in the history, 0 none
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
	return &speaker{v: v, now: time.Now, con: con, notes: notes, histMax: histMax}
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
	s.v.stop()
	s.curLvl = 0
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
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	hn := 0
	if keep {
		hn = s.remember(text, lvl)
	}
	l := qline{text, lvl, s.now(), hn}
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
			s.stop()
		}
		s.curLvl = 0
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
	who := s.v.which()
	if s.curLvl != 0 && who != s.curWho {
		// the voice changed mid-line (review): the old one stops
		s.v.stopOld(s.curWho)
		s.curLvl = 0
	}
	// lines too old to say go now, not when the voice is next free (the log
	// then says how long they really waited)
	keep := s.queue[:0]
	for _, q := range s.queue {
		age := s.now().Sub(q.at)
		if (q.lvl == 3 && age > 2*time.Second) || (q.lvl == 2 && age > 8*time.Second) {
			s.note(fmt.Sprintf("dropped, waited %.1f s: %s", age.Seconds(), q.text))
			continue
		}
		keep = append(keep, q)
	}
	s.queue = keep
	if s.busy() {
		return
	}
	s.curLvl = 0
	for len(s.queue) > 0 {
		l := s.queue[0]
		s.queue = s.queue[1:]
		age := s.now().Sub(l.at)
		if (l.lvl == 3 && age > 2*time.Second) || (l.lvl == 2 && age > 8*time.Second) {
			s.note(fmt.Sprintf("dropped, waited %.1f s: %s", age.Seconds(), l.text))
			continue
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
		return
	}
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
