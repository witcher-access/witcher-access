package main

import (
	"testing"
	"time"
	"unsafe"
)

// rep: a report of n bytes with its number first and one byte set
func rep(id byte, n, at int, v byte) []byte {
	r := make([]byte, n)
	r[0] = id
	if at < n {
		r[at] = v
	}
	return r
}

func TestPsKindOf(t *testing.T) {
	for _, c := range []struct {
		v, p uint32
		k    psKind
	}{
		{0x054C, 0x05C4, psDS4}, {0x054C, 0x09CC, psDS4}, {0x054C, 0x0BA0, psDS4},
		{0x054C, 0x0CE6, psDualSense}, {0x054C, 0x0DF2, psDualSense},
		{0x054C, 0x0268, psNone}, // a PlayStation 3 pad: another layout
		{0x045E, 0x0CE6, psNone}, // not Sony
	} {
		if k := psKindOf(c.v, c.p); k != c.k {
			t.Errorf("%04x:%04x = %v, want %v", c.v, c.p, k, c.k)
		}
	}
}

func TestPsButtons(t *testing.T) {
	// 0x08: d-pad untouched; 0x28 cross; 0x48 circle; 0x68 both; 0x98 square and triangle
	for _, c := range []struct {
		name string
		k    psKind
		bt   bool
		r    []byte
		want uint16
		ok   bool
	}{
		{"DS4 cable, cross", psDS4, false, rep(0x01, 64, 5, 0x28), padA, true},
		{"DS4 cable, circle", psDS4, false, rep(0x01, 64, 5, 0x48), padB, true},
		{"DS4 cable, both", psDS4, false, rep(0x01, 64, 5, 0x68), padA | padB, true},
		{"DS4 cable, square and triangle", psDS4, false, rep(0x01, 64, 5, 0x98), 0, true},
		{"DS4 cable, d-pad left with cross", psDS4, false, rep(0x01, 64, 5, 0x26), padA, true},
		{"DS4 Bluetooth short, cross", psDS4, true, rep(0x01, 10, 5, 0x28), padA, true},
		{"DS4 Bluetooth full, cross", psDS4, true, rep(0x11, 78, 7, 0x28), padA, true},
		{"DS4 Bluetooth full, circle", psDS4, true, rep(0x11, 78, 7, 0x48), padB, true},
		{"DS4 Bluetooth full, cross only at byte 5", psDS4, true, append(rep(0x11, 78, 5, 0x28)[:7:7], append([]byte{0x08}, make([]byte, 70)...)...), 0, true},
		{"DualSense cable, cross", psDualSense, false, rep(0x01, 64, 8, 0x28), padA, true},
		{"DualSense cable, circle", psDualSense, false, rep(0x01, 64, 8, 0x48), padB, true},
		{"DualSense Bluetooth short, cross", psDualSense, true, rep(0x01, 10, 5, 0x28), padA, true},
		{"DualSense Bluetooth full, cross", psDualSense, true, rep(0x31, 78, 9, 0x28), padA, true},
		{"DualSense Bluetooth full, circle", psDualSense, true, rep(0x31, 78, 9, 0x48), padB, true},
		// Raw Input pads every report to the pad's longest one (568's review):
		// the short Bluetooth report as 78 bytes, L2's value (none) at byte 8
		{"DS4 Bluetooth short, padded, cross", psDS4, true, rep(0x01, 78, 5, 0x28), padA, true},
		{"DualSense Bluetooth short, padded, cross", psDualSense, true, rep(0x01, 78, 5, 0x28), padA, true},
		{"DualSense Bluetooth short, padded, circle", psDualSense, true, rep(0x01, 78, 5, 0x48), padB, true},
		{"DualSense cable, L2 at byte 5 is no cross", psDualSense, false, append(rep(0x01, 64, 5, 0x28)[:8:8], append([]byte{0x08}, make([]byte, 55)...)...), 0, true},
		{"another report number", psDS4, false, rep(0x05, 32, 5, 0x28), 0, false},
		{"DualSense's full report sent by a DS4", psDS4, false, rep(0x31, 78, 9, 0x28), 0, false},
		{"too short", psDS4, false, rep(0x11, 7, 6, 0x28), 0, false},
		{"empty", psDS4, false, nil, 0, false},
		{"not a d-pad (0x0F)", psDS4, false, rep(0x01, 64, 5, 0x2F), 0, false},
		{"not a PlayStation pad", psNone, false, rep(0x01, 64, 5, 0x28), 0, false},
	} {
		got, ok := psButtons(c.k, c.bt, c.r)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: %04x %v, want %04x %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestSplitReports(t *testing.T) {
	hid := []byte{3, 0, 0, 0, 2, 0, 0, 0, 1, 2, 3, 4, 5, 6}
	r := splitReports(hid)
	if len(r) != 2 || string(r[0]) != "\x01\x02\x03" || string(r[1]) != "\x04\x05\x06" {
		t.Errorf("two reports: %v", r)
	}
	for _, bad := range [][]byte{
		nil,
		{3, 0, 0, 0},                        // no count
		{3, 0, 0, 0, 3, 0, 0, 0, 1, 2, 3},   // says three, has one
		{0, 0, 0, 0, 1, 0, 0, 0, 1},         // reports of no size
		{3, 0, 0, 0, 0, 0, 0, 0, 1, 2, 3},   // none
		{1, 0, 0, 0, 255, 0, 0, 0, 1, 2, 3}, // far too many
	} {
		if r := splitReports(bad); r != nil {
			t.Errorf("%v: %v, want nil", bad, r)
		}
	}
}

func ds4(v byte) []byte { return rep(0x01, 64, 5, v) }

func TestPsPads(t *testing.T) {
	var notes []string
	t0 := time.Now()
	s := psPads{
		info: func(dev uintptr) (psKind, bool) {
			if dev == 1 {
				return psDS4, false
			}
			return psNone, false
		},
		note:      func(n string) { notes = append(notes, n) },
		baseUntil: t0.Add(psBaseWait),
	}
	at := t0.Add(10 * time.Millisecond)
	// cross held as the first report comes (the A that chose the row): not a press
	s.report(1, ds4(0x28), at)
	if s.takeRise() != 0 || s.held() != padA {
		t.Fatalf("held at the start: rise %04x held %04x", s.rise, s.held())
	}
	s.report(1, ds4(0x08), at)
	s.report(1, ds4(0x28), at)
	if r := s.takeRise(); r != padA {
		t.Errorf("cross pressed: rise %04x", r)
	}
	if r := s.takeRise(); r != 0 {
		t.Errorf("taken twice: %04x", r)
	}
	// a quick tap: down and up between two polls still rises
	s.report(1, ds4(0x08), at)
	s.report(1, ds4(0x48), at)
	s.report(1, ds4(0x08), at)
	if r := s.takeRise(); r != padB || s.held() != 0 {
		t.Errorf("quick circle: rise %04x held %04x", r, s.held())
	}
	// a report this doesn't know changes nothing
	s.report(1, rep(0x05, 32, 5, 0x28), at)
	if s.takeRise() != 0 || s.held() != 0 {
		t.Error("an unknown report changed something")
	}
	// another device (an Xbox pad's HID side) is never read
	s.report(2, ds4(0x08), at)
	s.report(2, ds4(0x28), at)
	if s.takeRise() != 0 || s.held() != 0 {
		t.Error("a pad that isn't a PlayStation one counted")
	}
	// out of the front and back: what is held then is not a press
	s.report(1, ds4(0x08), at)
	s.rebase(at)
	s.report(1, ds4(0x28), at)
	if s.takeRise() != 0 {
		t.Error("held as the box came back to the front counted as a press")
	}
	if len(notes) != 2 || notes[0] != "report: reading a DualShock 4, by cable" {
		t.Errorf("notes: %q", notes)
	}
}

func TestPadStep(t *testing.T) {
	// A held as the box opens: its release is not a press
	p := padWatch{buttons: padA}
	if a, _ := p.step(0, 0); a {
		t.Error("the A held at the start counted")
	}
	// pressed, then let go: once, as it comes up
	if a, b := p.step(padA, 0); a || b {
		t.Error("counted while held")
	}
	if a, _ := p.step(0, 0); !a {
		t.Error("A let go: not counted")
	}
	if a, _ := p.step(0, 0); a {
		t.Error("counted twice")
	}
	// a quick tap of B between two steps
	if _, b := p.step(0, padB); !b {
		t.Error("quick B: not counted")
	}
	// A held from the start, let go and pressed again between two steps,
	// then let go
	p = padWatch{buttons: padA}
	if a, _ := p.step(padA, padA); a {
		t.Error("counted while held again")
	}
	if a, _ := p.step(0, 0); !a {
		t.Error("A pressed again and let go: not counted")
	}
	// other buttons never count
	p = padWatch{}
	if a, b := p.step(0x0010, 0x0010); a || b {
		t.Error("another button counted")
	}
}

func TestBoxKey(t *testing.T) {
	var down uint32
	// the Enter that chose the row in the game comes up in the box: nothing
	if boxKey(&down, wmKeyUp, vkReturn, false) {
		t.Error("a key-up with no key-down acted")
	}
	// Escape down and up in the box: acts once, on the way up
	if boxKey(&down, wmKeyDown, vkEscape, false) {
		t.Error("acted on the way down")
	}
	boxKey(&down, wmKeyDown, vkEscape, false) // the key's repeat
	if !boxKey(&down, wmKeyUp, vkEscape, false) {
		t.Error("Escape up: no act")
	}
	if boxKey(&down, wmKeyUp, vkEscape, false) {
		t.Error("a second key-up acted")
	}
	// Enter down, then A saves first (closing), then Enter comes up: nothing more
	boxKey(&down, wmKeyDown, vkReturn, false)
	if boxKey(&down, wmKeyUp, vkReturn, true) {
		t.Error("acted while closing")
	}
	if down != 0 {
		t.Errorf("left down: %x", down)
	}
	// a key going down while closing is never remembered
	boxKey(&down, wmKeyDown, vkReturn, true)
	if down != 0 || boxKey(&down, wmKeyUp, vkReturn, false) {
		t.Error("a key pressed while closing acted later")
	}
}

func TestPadWords(t *testing.T) {
	if w := boxOpenWords(true, true); w != "Text box open. A saves your report with this game's log, B cancels. You can type a message on the keyboard first." {
		t.Error(w)
	}
	if w := boxOpenWords(true, false); w != "Text box open. The controller can't be read in this box. Use the keyboard: Enter saves, Escape cancels." {
		t.Error(w)
	}
	if w := boxOpenWords(false, false); w != "Text box open. What went wrong? F1 reads back what you typed." {
		t.Error(w)
	}
	if padOddWords != "Sorry, the controller can't be read in this box after all. Use the keyboard: Enter saves, Escape cancels." {
		t.Error(padOddWords)
	}
}

// TestPsBase: a pad that sends only on a change (568's review)
func TestPsBase(t *testing.T) {
	t0 := time.Now()
	info := func(uintptr) (psKind, bool) { return psDualSense, true }
	short := func(v byte) []byte { return rep(0x01, 78, 5, v) } // padded, as Raw Input gives it
	// the first report comes after the window: it is the press itself
	s := psPads{info: info, baseUntil: t0.Add(psBaseWait)}
	s.report(3, short(0x28), t0.Add(2*time.Second))
	if r := s.takeRise(); r != padA {
		t.Errorf("first cross in the box: rise %04x, want A", r)
	}
	// the first report inside the window, cross held from the row: not a press
	s = psPads{info: info, baseUntil: t0.Add(psBaseWait)}
	s.report(3, short(0x28), t0.Add(20*time.Millisecond))
	if r := s.takeRise(); r != 0 || s.held() != padA {
		t.Errorf("held from the row: rise %04x held %04x", r, s.held())
	}
	// cross held from the row, sent only as it is let go, after the window:
	// nothing goes down, so nothing counts
	s = psPads{info: info, baseUntil: t0.Add(psBaseWait)}
	s.report(3, short(0x08), t0.Add(time.Second))
	if r := s.takeRise(); r != 0 || s.held() != 0 {
		t.Errorf("let go after the window: rise %04x held %04x", r, s.held())
	}
	// back to the front: a fresh window from then
	s.rebase(t0.Add(5 * time.Second))
	s.report(3, short(0x48), t0.Add(5*time.Second+50*time.Millisecond))
	if r := s.takeRise(); r != 0 {
		t.Errorf("held as the box came back: rise %04x", r)
	}
}

// TestPadMask: one circle tap seen by Raw Input and again, a little later,
// on a copy of the pad that XInput shows (568's review)
func TestPadMask(t *testing.T) {
	t0 := time.Now()
	ms := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Millisecond) }
	p := padWatch{ps: psPads{info: func(uintptr) (psKind, bool) { return psDS4, false }, baseUntil: ms(150)}}
	p.ps.report(1, ds4(0x08), ms(100)) // the base: nothing held
	p.combine(0, ms(120))
	p.ps.report(1, ds4(0x48), ms(1000)) // circle down
	p.ps.report(1, ds4(0x08), ms(1030)) // and up
	acts := 0
	for i, x := range []uint16{0, padB, padB, 0, 0} { // XInput's copy, 30 ms late
		if _, b := p.combine(x, ms(1050+50*i)); b {
			acts++
		}
	}
	if acts != 1 {
		t.Errorf("one tap counted %d times, want once", acts)
	}
	// with no PlayStation edge for a while, XInput counts as before
	acts = 0
	for i, x := range []uint16{padB, 0} {
		if _, b := p.combine(x, ms(3000+50*i)); b {
			acts++
		}
	}
	if acts != 1 {
		t.Errorf("an Xbox pad's B counted %d times, want once", acts)
	}
	// XInput held when the PlayStation edge comes stays held, and counts once
	p = padWatch{ps: psPads{info: func(uintptr) (psKind, bool) { return psDS4, false }, baseUntil: ms(150)}}
	p.ps.report(1, ds4(0x08), ms(100))
	acts = 0
	p.combine(padB, ms(990))            // XInput's copy first this time
	p.ps.report(1, ds4(0x48), ms(1000)) // circle down
	steps := []struct {
		up bool // the PlayStation report letting go comes before this poll
		x  uint16
		at int
	}{{false, padB, 1040}, {true, padB, 1090}, {false, 0, 1140}, {false, 0, 1190}}
	for _, st := range steps {
		if st.up {
			p.ps.report(1, ds4(0x08), ms(st.at-10))
		}
		if _, b := p.combine(st.x, ms(st.at)); b {
			acts++
		}
	}
	if acts != 1 {
		t.Errorf("held on both: counted %d times, want once", acts)
	}
}

func TestRawSizes(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("sizes checked for 64-bit Windows")
	}
	for _, c := range []struct {
		name      string
		got, want uintptr
	}{
		{"RAWINPUTDEVICE", unsafe.Sizeof(rawInputDevice{}), 16},
		{"RAWINPUTHEADER", unsafe.Sizeof(rawInputHeader{}), 24},
		{"RAWINPUTDEVICELIST", unsafe.Sizeof(rawInputDeviceList{}), 16},
		{"RID_DEVICE_INFO", unsafe.Sizeof(ridDeviceInfoHID{}), 32},
	} {
		if c.got != c.want {
			t.Errorf("%s: %d bytes, Windows has %d", c.name, c.got, c.want)
		}
	}
}

// TestRawPadsPresent: Windows' device list can be read (it only lists; the
// pads found depend on the PC)
func TestRawPadsPresent(t *testing.T) {
	t.Logf("PlayStation pads now: %q", rawPadsPresent())
}

func TestPsOdd(t *testing.T) {
	odd := 0
	at := time.Now()
	s := psPads{info: func(uintptr) (psKind, bool) { return psDualSense, false }, odd: func() { odd++ }}
	s.report(7, rep(0x02, 48, 8, 0x28), at) // a report number this doesn't know
	s.report(7, rep(0x02, 48, 8, 0x28), at)
	if odd != 1 {
		t.Errorf("told %d times, want once", odd)
	}
	s = psPads{info: func(uintptr) (psKind, bool) { return psDualSense, true }, odd: func() { odd++ }}
	s.report(7, rep(0x31, 78, 9, 0x08), at)
	if odd != 1 {
		t.Error("a report it knows was called odd")
	}
}
