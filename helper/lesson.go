// The lesson line (island build 994, ruling 60): a lesson's own lines, the
// narrator's clips and the characters' clips, are their own kind in the
// queue. The mod writes them as
//
//	[WASpeechI] text  -> the step's instruction: replaces an older instruction,
//	                     waiting or playing (the same words playing are left)
//	[WASpeechL] text  -> any other lesson line (story, result, hint, rescue)
//	[WALnPass] id     -> the step has passed: nothing is said again for it
//
// each after its [WACast] mark, as before. 997 (ruling 68, "the narrator
// always speaks first"): a lesson line
//   - starts at once: it cuts whatever the mod's voice is saying, a press's
//     line and the urgent ones included (no wait for quiet, no 6 seconds);
//   - is never cut by the mod's voice: while one plays or waits, every other
//     line the mod writes (levels 1 to 3, a press, [WASpeechC], the history)
//     is held, and only the newest held line is kept ("held while the
//     narrator speaks:", "held line dropped, a newer one:"). When she has
//     finished and no lesson line waits, the held line is said ("said after
//     the narrator, held N s:"); a dropped held line stays in the history;
//   - (997, the Gwent forfeit) the held line goes before the lesson lines
//     still waiting when it is newer than them or has waited 3 s, so the
//     mod's voice is late only by her clip, never by her queue; and a held
//     press's line isn't pushed out by a later line no press caused ("not
//     held, a press's line is:"), only by a newer press's line;
//   - (997d) a line the player's press caused, begun under 1 s before her
//     line came, is let finish ("lesson line waits for a press's line:"),
//     never past 3 s from its start, when she cuts it ("lesson line waited
//     N s for a press's line, cut:"); the lines held meanwhile go after her;
//   - (997f) a story line still waiting for that press's line when its step
//     passes is kept: it never had its turn;
//   - (997c) a menu position held alone ("1 of 8", the last line of a focus's
//     burst) is said with the burst's last short line, the item's name
//     ("Bears, 1 of 8"); with no name in the burst it is not said ("not said
//     after the narrator, a position alone:"), the name was said before her;
//   - waits behind a lesson line already playing, in order;
//   - is cut only by a newer instruction (not said again), the step's own
//     instruction asked for again while it plays is left to play;
//   - (996) once the step passed, its older lesson lines still waiting go
//     ("lesson line dropped, the step passed:"); lines in with the pass (the
//     step's result, sent just before it) stay;
//   - (996) the same words in again replace the older line, waiting or due to
//     be said again ("lesson line replaced by the same, newer:").
//
// The said-again path (60 d) stays for a cut that is not a newer instruction,
// which 997 leaves almost nowhere; a line is said again at most once.
//
// Every clip's start, end and cut (by what, how far in) goes to
// speechqueue.txt (60 e). With no lesson line about, the queue is as before
// (same993_test.go).
package main

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	lesRepWait  = 2500 * time.Millisecond // a cut lesson line again after this much quiet
	lesRepMax   = 1                       // 997: again at most once (never one line three times)
	lesPassOwn  = 250 * time.Millisecond  // 996: in this close before a pass, the pass's own line
	lesHeldMax  = 3 * time.Second         // 997: a held line waits no longer behind her queue (only her clip)
	heldBurst   = 60 * time.Millisecond   // 997c: held lines this close together are one menu focus (name, description, position)
	heldName    = 80                      // 997c: a held line this short (in bytes) may be the item's name
	lesPressNew = 1 * time.Second         // 997d: a press's line younger than this is let finish before her line
	lesPressMax = 5 * time.Second         // 997d (5 s in 997e): ... but no longer than this from its start
)

// 997c: a line that is only a menu position ("1 of 8")
var posOnly = regexp.MustCompile(`^\d+ of \d+\.?$`)

// addLesson: a lesson line from the log (clip nil: spoken)
func (s *speaker) addLesson(text string, instr bool, clip *castClip) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if s.repN == nil {
		s.repN = map[string]int{}
	}
	if s.curLes && s.curText == text && s.busy() {
		s.note("lesson line asked for again while it plays, left to play: " + text)
		return
	}
	if instr {
		keep := s.les[:0]
		for _, q := range s.les {
			if q.instr && q.text != text { // 996: the same words, below
				s.note("instruction replaced while waiting: " + q.text)
				continue
			}
			keep = append(keep, q)
		}
		s.les = keep
		if s.rep != nil && s.rep.instr {
			if s.rep.text != text {
				s.note("not said again, a newer instruction: " + s.rep.text)
				s.rep = nil
			}
		}
		if text != s.lastIns { // a new step: its own count of repeats
			s.lastIns, s.repN = text, map[string]int{}
		}
		s.passed = false
		if s.curLes && s.curInstr && s.busy() {
			s.stopBy("a newer instruction", false)
		}
	}
	// 996: the same words waiting or due to be said again: the newer replaces them
	keepL := s.les[:0]
	for _, q := range s.les {
		if q.text == text {
			s.note("lesson line replaced by the same, newer: " + q.text)
			s.forget(q.hn)
			continue
		}
		keepL = append(keepL, q)
	}
	s.les = keepL
	if s.rep != nil && s.rep.text == text {
		s.note("lesson line replaced by the same, newer: " + s.rep.text)
		s.rep = nil
	}
	// 997: the mod's lines waiting are held: the newest is kept, the older go
	keep := s.queue[:0]
	for _, q := range s.queue {
		if s.held == nil || (!q.at.Before(s.held.at) && (q.press || !s.held.press)) {
			if s.held != nil {
				s.note("dropped for a lesson line: " + s.held.text)
			}
			h := q
			s.held = &h
			s.heldTrack(h)
			s.noteFile("held while the narrator speaks: " + q.text)
			continue
		}
		s.note("dropped for a lesson line: " + q.text)
	}
	s.queue = keep
	// 997: she starts at once: the mod's voice is cut (never another lesson line)
	if !s.curLes && s.busy() {
		if s.pressWaits() {
			// 997d: the result of the player's own press is heard first
			if s.lesWaitTill.IsZero() {
				s.lesWaitTill = s.curAt.Add(lesPressMax)
				s.noteFile("lesson line waits for a press's line: " + s.curText)
			}
		} else {
			s.stopBy("a lesson line", false)
		}
	}
	hn := s.remember(text, 1)
	vid := "spoken"
	if clip != nil {
		vid = clip.vid
	}
	kind := "lesson line"
	if instr {
		kind = "instruction"
	}
	s.noteFile(fmt.Sprintf("%s in: %s: %s", kind, vid, text))
	s.les = append(s.les, qline{text: text, lvl: 1, at: s.now(), hn: hn, clip: clip, les: true, instr: instr})
	s.next()
}

// lessonPass: [WALnPass], the step has passed
func (s *speaker) lessonPass(id string) {
	s.passed = true
	s.noteFile("step passed " + strings.TrimSpace(id))
	if s.rep != nil {
		s.note("not said again, the step passed: " + s.rep.text)
		s.rep = nil
	}
	// 996: the step's older lesson lines still waiting are stale; a line in
	// with the pass (its result) stays
	now := s.now()
	keep := s.les[:0]
	for _, q := range s.les {
		if !q.instr && !s.lesWaitTill.IsZero() && now.Sub(q.at) <= lesPressMax {
			keep = append(keep, q) // 997f: it waits only for the answer to a press ("The smith thanks you, and lights his lamp.")
			continue
		}
		if now.Sub(q.at) > lesPassOwn {
			s.note("lesson line dropped, the step passed: " + q.text)
			s.forget(q.hn)
			continue
		}
		keep = append(keep, q)
	}
	s.les = keep
}

// pressWaits (997d): the mod's voice is saying a line the player's press
// caused, begun under lesPressNew ago (or already waited for, until
// lesPressMax from its start): her line waits for it
func (s *speaker) pressWaits() bool {
	if !s.curPress || s.curLes || s.curClip != nil {
		return false
	}
	if !s.lesWaitTill.IsZero() {
		return s.now().Before(s.lesWaitTill)
	}
	return s.now().Sub(s.curAt) < lesPressNew
}

// narrFirst (997): the narrator has the voice: a lesson line plays or waits.
// The mod's lines are held meanwhile.
func (s *speaker) narrFirst() bool {
	return len(s.les) > 0 || (s.curLes && s.busy())
}

// hold (997): the mod's line waits for her; only the newest is kept
func (s *speaker) hold(l qline) {
	if s.held != nil && s.held.press && !l.press {
		// 997 (the Gwent forfeit): what the player's press brought up isn't
		// pushed out by a later line that no press caused
		s.note("not held, a press's line is: " + l.text)
		return
	}
	if s.held != nil {
		s.note("held line dropped, a newer one: " + s.held.text)
	}
	s.held = &l
	s.heldTrack(l)
	s.noteFile("held while the narrator speaks: " + l.text)
}

// heldTrack (997c): a menu's focus comes as a burst of lines, name,
// description, position, and only the newest is held: keep the burst's last
// short line that isn't a position, to say with a position held alone
func (s *speaker) heldTrack(l qline) {
	if s.heldLast.IsZero() || l.at.Sub(s.heldLast) > heldBurst {
		s.heldName = ""
	}
	s.heldLast = l.at
	if len(l.text) <= heldName && !posOnly.MatchString(l.text) {
		s.heldName = l.text
	}
}

// unhold (997): she has finished: the held line goes to the queue to be said
// heldAhead (997, the Gwent forfeit): the held line goes before the lesson
// lines waiting when it is newer than them, or has waited lesHeldMax: the
// mod's voice never runs late behind her queue, only behind her clip
func (s *speaker) heldAhead(l qline) bool {
	return len(s.les) > 0 && (l.at.After(s.les[0].at) || s.now().Sub(l.at) >= lesHeldMax)
}

func (s *speaker) unhold() {
	if s.held == nil {
		return
	}
	l := *s.held
	s.held = nil
	name := s.heldName
	s.heldName = ""
	// 997c: a menu position held alone is said with the item's name from its
	// burst, or not at all (the name was said before her): "Bears, 1 of 8"
	if posOnly.MatchString(l.text) {
		if name == "" {
			s.note("not said after the narrator, a position alone: " + l.text)
			return
		}
		l.text = name + ", " + l.text
	}
	// 997 (the Gwent forfeit): a line newer than the lesson lines still
	// waiting doesn't wait behind them: it goes when her clip ends
	l.ahead = s.heldAhead(l)
	s.note(fmt.Sprintf("said after the narrator, held %.1f s: %s", s.now().Sub(l.at).Seconds(), l.text))
	l.at = s.now() // its wait was hers, not stale (the queue's age rules count from here)
	s.put(l)
}

// lesNext: the voice is free; true when a lesson line has started or waits
// a moment (a clip's gap, audio description)
func (s *speaker) lesNext(who string) bool {
	now := s.now()
	if s.lesWaited { // 997d: she waited for a press's line: she goes now, the held lines after her
		s.lesWaited = false
		if len(s.les) > 0 {
			l := s.les[0]
			if s.castWait(&l) {
				s.les[0] = l
				s.lesWaited = true
				return true
			}
			s.les = s.les[1:]
			s.startLes(l, who)
			return true
		}
	}
	if (s.held != nil && s.heldAhead(*s.held)) || (len(s.queue) > 0 && s.queue[0].ahead) {
		return false // 997: the held line goes first (unhold, firstFree), also after a clip's gap
	}
	if len(s.les) > 0 {
		l := s.les[0]
		if s.castWait(&l) {
			s.les[0] = l
			return true
		}
		s.les = s.les[1:]
		s.startLes(l, who)
		return true
	}
	if s.rep != nil && len(s.queue) == 0 && s.held == nil && now.Sub(s.freeAt) >= lesRepWait {
		l := *s.rep
		if s.castWait(&l) { // (the clip waits a moment for audio description)
			s.rep = &l
			return true
		}
		s.rep = nil
		s.repN[l.text]++
		s.note(fmt.Sprintf("said again (%d of %d), it was cut: %s", s.repN[l.text], lesRepMax, l.text))
		l.at = now
		s.startLes(l, who)
		return true
	}
	return false
}

// firstFree: the first waiting ordinary line that may start now, -1 none
// (997: none while the narrator has the voice)
func (s *speaker) firstFree() int {
	if len(s.queue) > 0 && s.queue[0].ahead {
		return 0
	}
	if len(s.queue) == 0 || len(s.les) > 0 {
		return -1
	}
	return 0
}

// startLes: a lesson line starts, its clip or spoken
func (s *speaker) startLes(l qline, who string) {
	if age := s.now().Sub(l.at); age > 300*time.Millisecond {
		s.note(fmt.Sprintf("lesson line started after waiting %.1f s: %s", age.Seconds(), l.text))
	}
	if l.clip != nil && s.cast != nil && s.startClip(l, who) {
		s.curLes, s.curInstr, s.curPress, s.curItem = true, l.instr, false, l
		return
	}
	said := s.words.say(l.text)
	s.noteFile("say lesson: " + l.text)
	s.v.say(said, who == "Windows voice")
	s.curLvl, s.curAt, s.curText, s.curWho, s.curClip = 1, s.now(), l.text, who, nil
	s.curEnd = s.curAt.Add(sayTime(said))
	s.curLes, s.curInstr, s.curPress, s.curItem = true, l.instr, false, l
}

// curLen: how long the line being said lasts (a clip's own length, a spoken
// line's guess)
func (s *speaker) curLen() time.Duration {
	if s.curClip != nil {
		return s.curClip.dur()
	}
	return s.curEnd.Sub(s.curAt)
}

// lesAbout: a lesson line is waiting, playing or due to be said again, or a
// line is held for her (995: without one, ordinary speech runs exactly as in
// 993)
func (s *speaker) lesAbout() bool {
	return len(s.les) > 0 || s.curLes || s.rep != nil || s.held != nil
}

// lesEnded: the clip being played came to its end (noted)
func (s *speaker) lesEnded() {
	if s.curClip != nil {
		s.noteFile(fmt.Sprintf("clip end: %s after %.1f s", s.curClip.vid, s.now().Sub(s.curAt).Seconds()))
	}
}

// stopBy: the line being said is cut by what (noted); a lesson line cut
// before four fifths is said again later (repeat false: a newer instruction)
func (s *speaker) stopBy(by string, repeat bool) {
	if s.curLvl == 0 {
		s.stop() // 995: as 993's stop(), nothing to note
		return
	}
	at, of := s.now().Sub(s.curAt), s.curLen()
	if s.curClip != nil {
		s.noteFile(fmt.Sprintf("clip cut: %s at %.1f of %.1f s by: %s", s.curClip.vid, at.Seconds(), of.Seconds(), by))
	} else if s.curLes {
		s.noteFile(fmt.Sprintf("lesson line cut at %.1f of %.1f s by: %s", at.Seconds(), of.Seconds(), by))
	}
	if s.curLes && repeat && at < of*4/5 {
		switch {
		case s.passed:
			s.note("cut, not said again: the step passed")
		case s.repN[s.curText] >= lesRepMax:
			s.note("cut, not said again: said again once already")
		default:
			l := s.curItem
			s.rep = &l
		}
	}
	s.stop()
	s.freeAt = s.now()
}
