package main

import (
	"strings"
	"testing"
	"time"
)

const narrMark = "[WACast] narrator_0badf00d|0badf00d" // a 3 s narrator clip

func (r *castRig) qnotes(part string) int {
	return strings.Count(r.rig.notes.String(), part)
}

func (r *castRig) saidN(text string) int {
	n := 0
	for _, s := range r.v.said {
		if s == text {
			n++
		}
	}
	return n
}

// 997 (68.1): a lesson line starts at once and cuts the mod's voice: a
// press's line and an urgent one alike
func TestLessonCutsAtOnce(t *testing.T) {
	for _, first := range []string{"[WASpeech] Status: a long answer to the press.", "[WASpeechQ] A long reading.", "[WASpeechE] Enemy behind you."} {
		r := newCastRig(t, "Windows voice")
		r.a.handle(first)
		if first[:10] == "[WASpeech]" {
			r.run(1100 * time.Millisecond) // 997d: a press's line over 1 s old is cut as before
		}
		r.a.handle(narrMark)
		r.a.handle("[WASpeechI] Open the map.")
		if r.s.curClip == nil || !r.s.curLes {
			t.Fatalf("%s: she didn't start at once", first)
		}
		if r.v.stops == 0 {
			t.Fatalf("%s: the mod's voice wasn't cut", first)
		}
	}
}

// 997 (68.2): while she plays, the mod's voice never cuts her; it is held,
// only the newest held line is said when she has finished
func TestLessonHoldsMod(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechI] Open the map.")
	r.run(500 * time.Millisecond)
	r.a.handle("[WASpeech] Status.")
	r.a.handle("[WASpeechE] Enemy ahead.")
	r.a.handle("[WASpeechH] older")
	r.a.handle("[WASpeech] Inventory.")
	if len(r.snd.cuts) != 0 {
		t.Fatal("the mod's voice cut her")
	}
	if r.s.held == nil || r.s.held.text != "Inventory." {
		t.Fatalf("held: %v", r.s.held)
	}
	if r.qnotes("held line dropped, a newer one") != 2 || r.qnotes("not held, a press's line is") != 1 {
		t.Fatal("the older held lines weren't dropped (a press's line kept over the others)")
	}
	r.v.done = true
	r.run(2700 * time.Millisecond) // the clip ends at 3.0 s
	if r.s.curClip != nil || r.last() != "Inventory." {
		t.Fatalf("the held line wasn't said after her: %v", r.v.said)
	}
	if r.saidN("Status.") != 0 || r.saidN("Enemy ahead.") != 0 || r.qnotes("said after the narrator, held 2.") != 1 {
		t.Fatalf("said: %v", r.v.said)
	}
	r.run(5 * time.Second)
	if r.qnotes("said again") != 0 || r.saidN("Inventory.") != 1 {
		t.Fatalf("said again: %v", r.v.said)
	}
	// a dropped held line stays in the history
	found := false
	for _, h := range r.s.hist {
		found = found || h.text == "Status."
	}
	if !found {
		t.Fatal("a held line left the history")
	}
}

// 997: lines waiting when she comes are held (the newest), not said before her
func TestLessonQueueHeld(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle("[WASpeechQ] One.")
	r.a.handle("[WASpeechQ] Two.")
	r.a.handle("[WASpeechE] Three.")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechL] The keeper waves.")
	if len(r.s.queue) != 0 || r.s.held == nil || r.s.held.text != "Three." {
		t.Fatalf("waiting %v, held %v", r.waiting(), r.s.held)
	}
	r.v.done = true
	r.run(3200 * time.Millisecond)
	if r.last() != "Three." || r.saidN("Two.") != 0 {
		t.Fatalf("%v", r.v.said)
	}
}

// 997: a lesson line waits behind one playing; the mod's lines are held
// through both
func TestLessonBehindLesson(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechL] The keeper waves.")
	r.run(500 * time.Millisecond)
	r.a.handle("[WASpeech] Status.")
	r.run(500 * time.Millisecond)
	r.a.handle(narrMark)
	r.a.handle("[WASpeechI] Open the map.") // newer than Status., which has waited under 3 s
	if len(r.s.les) != 1 || len(r.snd.cuts) != 0 {
		t.Fatalf("waiting %v, cuts %d", r.s.les, len(r.snd.cuts))
	}
	r.v.done = true
	r.run(2200 * time.Millisecond)
	if r.s.curClip == nil || r.s.curText != "Open the map." || r.saidN("Status.") != 0 {
		t.Fatalf("the second didn't follow the first: %v %v", r.s.curText, r.v.said)
	}
	r.run(3 * time.Second)
	if r.last() != "Status." {
		t.Fatalf("%v", r.v.said)
	}
}

// 60 c: a newer instruction replaces the older, waiting or playing; the same
// asked again while it plays is left to play
func TestLessonNewerInstruction(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechI] Open the map.")
	r.run(500 * time.Millisecond)
	r.a.handle(narrMark)
	r.a.handle("[WASpeechI] Open the map.")
	if len(r.snd.cuts) != 0 || len(r.s.les) != 0 {
		t.Fatal("the same instruction cut itself or waits twice")
	}
	r.a.handle("[WASpeechI] Close the map.")
	if len(r.snd.cuts) != 1 {
		t.Fatal("the older instruction wasn't cut")
	}
	r.run(500 * time.Millisecond)
	if r.last() != "Close the map." {
		t.Fatalf("the newer one wasn't said: %v", r.v.said)
	}
	r.v.done = true
	r.run(5 * time.Second)
	if r.qnotes("said again") != 0 {
		t.Fatal("the replaced instruction was said again")
	}
	// waiting: replaced
	r.a.handle(narrMark)
	r.a.handle("[WASpeechL] Story.")
	r.a.handle("[WASpeechI] First.")
	r.a.handle("[WASpeechI] Second.")
	if len(r.s.les) != 1 || r.s.les[0].text != "Second." {
		t.Fatalf("waiting instruction not replaced: %v", r.s.les)
	}
}

// 997: [WASpeechC] doesn't cut her either; its line is held
func TestLessonClearHeld(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechI] Open the map.")
	r.run(500 * time.Millisecond)
	r.a.handle("[WASpeech] Status.")
	r.a.handle("[WASpeechC] Map.")
	if len(r.snd.cuts) != 0 || r.qnotes("not cut by a clear") != 1 {
		t.Fatal("a clear cut her")
	}
	if r.s.held == nil || r.s.held.text != "Map." || r.qnotes("cleared: Status.") != 1 {
		t.Fatalf("held %v", r.s.held)
	}
}

// 60 e: start, end and cut in speechqueue.txt
func TestLessonNotes(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechI] Open the map.")
	r.run(3200 * time.Millisecond)
	r.a.handle(narrMark)
	r.a.handle("[WASpeechI] Close the map.")
	r.run(1 * time.Second)
	r.a.handle(narrMark)
	r.a.handle("[WASpeechI] Draw your sword.")
	r.a.handle("[WASpeech] Status.")
	n := r.rig.notes.String()
	for _, want := range []string{"instruction in: narrator_0badf00d", "clip L1: narrator_0badf00d", "clip end: narrator_0badf00d after 3.0 s", "clip cut: narrator_0badf00d at ", " of 3.0 s by: a newer instruction", "held while the narrator speaks: Status."} {
		if !strings.Contains(n, want) {
			t.Errorf("not noted: %q", want)
		}
	}
}

// with NVDA the spoken lesson line cuts in at once and takes its guessed length
func TestLessonReader(t *testing.T) {
	r := newCastRig(t, "NVDA")
	r.a.handle("[WASpeechQ] Hello.")
	r.a.handle("[WASpeechI] Open the map.") // no clip: spoken
	if r.last() != "Open the map." {
		t.Fatalf("not said at once: %v", r.v.said)
	}
	r.a.handle("[WASpeechQ] After.")
	r.run(sayTime("Open the map.") - 100*time.Millisecond)
	if r.last() == "After." {
		t.Fatal("the mod's line went before her guessed end")
	}
	r.run(300 * time.Millisecond)
	if r.last() != "After." {
		t.Fatalf("not said after her: %v", r.v.said)
	}
}

// 996: once the step passed, its older lesson lines still waiting go; the
// line in with the pass (its result) stays
func TestLessonPassDropsStale(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechL] That's the chapel.")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechL] The chapel bell rings at noon.")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechI] The inn is in the Buildings list.")
	r.run(1 * time.Second)
	r.a.handle(narrMark)
	r.a.handle("[WASpeechL] The inn is chosen.")
	r.a.handle("[WALnPass] 43.2")
	if len(r.s.les) != 1 || r.s.les[0].text != "The inn is chosen." {
		t.Fatalf("waiting after the pass: %v", r.s.les)
	}
	if r.qnotes("lesson line dropped, the step passed") != 2 {
		t.Fatal("the drops weren't noted")
	}
	r.a.handle(narrMark)
	r.a.handle("[WASpeechI] Let the guide lead you.")
	if len(r.s.les) != 2 {
		t.Fatalf("the next step's instruction: %v", r.s.les)
	}
}

// 996: the same words in again replace the older line waiting, rather than
// standing behind it
func TestLessonSameReplaces(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechL] Busy.")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechL] Not sure what's next? The 0 key says it.")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechL] Which bell?")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechL] Not sure what's next? The 0 key says it.")
	if len(r.s.les) != 2 || r.s.les[1].text != "Not sure what's next? The 0 key says it." {
		t.Fatalf("waiting: %v", r.s.les)
	}
	if r.qnotes("lesson line replaced by the same, newer") != 1 {
		t.Fatal("the replacement wasn't noted")
	}
}

// 997: with no lesson line about, a key line cuts as before and nothing is held
func TestLessonGoneNothingHeld(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechI] Open the map.")
	r.v.done = true
	r.run(3200 * time.Millisecond)
	r.a.handle("[WASpeech] One.")
	r.a.handle("[WASpeech] Two.")
	if r.s.held != nil || r.last() != "Two." {
		t.Fatalf("held %v, said %v", r.s.held, r.v.said)
	}
}

// 997 (the Gwent forfeit): a press's line held behind her clip goes before
// the older lesson lines still waiting; one newer than it goes first
func TestLessonHeldAhead(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechL] The keeper waves.")
	r.run(500 * time.Millisecond)
	r.a.handle(narrMark)
	r.a.handle("[WASpeechL] 4, Buy cards.")
	r.run(500 * time.Millisecond)
	r.a.handle("[WASpeech] Forfeit game? A: OK. B: Back")
	r.v.done = true
	r.run(2200 * time.Millisecond)
	if r.last() != "Forfeit game? A: OK. B: Back" || r.s.curClip != nil {
		t.Fatalf("the press waited behind the older lesson line: %v %v", r.s.curText, r.v.said)
	}
	r.v.done = true
	r.run(500 * time.Millisecond)
	if r.s.curText != "4, Buy cards." {
		t.Fatalf("the lesson line didn't follow: %v", r.s.curText)
	}
	// a lesson line newer than the held one goes first
	r = newCastRig(t, "Windows voice")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechL] The keeper waves.")
	r.run(500 * time.Millisecond)
	r.a.handle("[WASpeech] Forfeit game? A: OK. B: Back")
	r.run(500 * time.Millisecond)
	r.a.handle(narrMark)
	r.a.handle("[WASpeechL] Leaving ends the match.")
	r.v.done = true
	r.run(2200 * time.Millisecond)
	if r.s.curText != "Leaving ends the match." || r.saidN("Forfeit game? A: OK. B: Back") != 0 {
		t.Fatalf("the newer lesson line didn't go first: %v %v", r.s.curText, r.v.said)
	}
	r.run(3 * time.Second)
	if r.last() != "Forfeit game? A: OK. B: Back" {
		t.Fatalf("%v", r.v.said)
	}
}

// 997 (the Gwent forfeit): a held press's line isn't pushed out by a later
// line no press caused; a newer press's line replaces it
func TestLessonHeldPressKept(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechL] The keeper waves.")
	r.a.handle("[WASpeech] Forfeit game? A: OK. B: Back")
	r.a.handle("[WASpeechQ] Opponent played a card.")
	if r.s.held == nil || r.s.held.text != "Forfeit game? A: OK. B: Back" {
		t.Fatalf("held %v", r.s.held)
	}
	r.a.handle("[WASpeech] Back. Resume")
	if r.s.held == nil || r.s.held.text != "Back. Resume" {
		t.Fatalf("held %v", r.s.held)
	}
}

// 997c: a menu focus held as a burst (name, description, position) is said
// after her as the name with its position; a position alone is not said
func TestLessonHeldPosition(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechI] Find the nekker.")
	r.run(500 * time.Millisecond)
	r.a.handle("[WASpeech] Beasts, expanded")
	r.a.handle("[WASpeech] Bears")
	r.a.handle("[WASpeech] " + strings.Repeat("Bears are omnivores. ", 8))
	r.a.handle("[WASpeech] 1 of 8")
	r.v.done = true
	r.run(2700 * time.Millisecond)
	if r.last() != "Bears, 1 of 8" {
		t.Fatalf("said: %v", r.v.said)
	}
	r.a.handle(narrMark)
	r.a.handle("[WASpeechI] Close the menus.")
	r.run(500 * time.Millisecond)
	r.a.handle("[WASpeech] " + strings.Repeat("Nekkers live in colonies. ", 8))
	r.a.handle("[WASpeech] 7 of 9")
	r.v.done = true
	r.run(3500 * time.Millisecond) // 997d: she let "Bears, 1 of 8" (a press's line) finish first
	if r.saidN("7 of 9") != 0 || r.qnotes("not said after the narrator, a position alone: 7 of 9") != 1 {
		t.Fatalf("said: %v", r.v.said)
	}
}

// 997d: the result of the player's own press is heard: her line waits for a
// press's line begun under 1 s ago, but cuts it at 3 s from its start
func TestLessonWaitsForPress(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle("[WASpeech] Koviri cutlass, repaired for 40 crowns. 260 crowns left")
	r.a.handle("[WASpeechQ] E: Repair")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechI] Go to Dismantle.")
	if r.s.curLes || r.v.stops != 0 {
		t.Fatal("she cut the press's line")
	}
	r.a.handle("[WASpeech] Dismantle")
	r.v.done = true
	r.run(300 * time.Millisecond)
	if !r.s.curLes || r.qnotes("said whole") != 1 {
		t.Fatal("she didn't start when the press's line ended")
	}
	if r.saidN("Dismantle") != 0 {
		t.Fatal("a held line went before her")
	}
	// a press's line that doesn't end: cut at 5 s from its start (997e)
	r = newCastRig(t, "Windows voice")
	r.a.handle("[WASpeech] " + strings.Repeat("A very long answer to the press. ", 10))
	r.a.handle(narrMark)
	r.a.handle("[WASpeechI] Go to Dismantle.")
	r.run(4800 * time.Millisecond)
	if r.s.curLes {
		t.Fatal("she started before 5 s")
	}
	r.run(400 * time.Millisecond)
	if !r.s.curLes || r.qnotes("for a press's line, cut") != 1 {
		t.Fatal("she didn't cut it at 5 s")
	}
}

// 997f (the sixth run of 16 December): a story line waiting for the answer to
// a press isn't stale when its step passes meanwhile; an instruction is
func TestLessonPassKeepsWaiting(t *testing.T) {
	r := newCastRig(t, "Windows voice")
	r.a.handle("[WASpeech] Alchemy paste, bought for 72 crowns. 159 crowns left")
	r.a.handle("[WASpeechQ] Price 143. Used in alchemy.")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechL] The smith thanks you, and lights his lamp.")
	if r.s.curLes {
		t.Fatal("she cut the press's line")
	}
	r.run(1500 * time.Millisecond)
	r.a.handle("[WALnPass] 83.24")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechL] The smithy's lamp is lit.")
	if len(r.s.les) != 2 || r.s.les[0].text != "The smith thanks you, and lights his lamp." {
		t.Fatalf("waiting after the pass: %v", r.s.les)
	}
	r.v.done = true
	r.run(300 * time.Millisecond)
	if !r.s.curLes || r.saidN("Price 143. Used in alchemy.") != 0 {
		t.Fatal("her line didn't come straight after the press's")
	}
	r = newCastRig(t, "Windows voice")
	r.a.handle("[WASpeech] Dismantle")
	r.a.handle(narrMark)
	r.a.handle("[WASpeechI] Go to Dismantle.")
	r.run(500 * time.Millisecond)
	r.a.handle("[WALnPass] 83.14")
	if len(r.s.les) != 0 {
		t.Fatalf("an old instruction was kept: %v", r.s.les)
	}
}
