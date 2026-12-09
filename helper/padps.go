// PlayStation controllers in the report box (build 568): a DualShock 4 or a
// DualSense, by cable or by Bluetooth, read through Windows' Raw Input (the
// pad's own HID reports, user32 only: no cgo, nothing to download). XInput
// sees only Xbox-style pads; the game reads a PlayStation pad itself, and
// Steam Input shows it as an Xbox pad to the game alone, never to the helper.
// Raw Input is registered for the box's window without RIDEV_INPUTSINK, so
// Windows sends the reports only while the box is in front: a press in the
// game never reaches the box.
package main

import (
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procRegisterRawInputDevices = user32.NewProc("RegisterRawInputDevices")
	procGetRawInputData         = user32.NewProc("GetRawInputData")
	procGetRawInputDeviceList   = user32.NewProc("GetRawInputDeviceList")
	procGetRawInputDeviceInfoW  = user32.NewProc("GetRawInputDeviceInfoW")
)

const (
	wmInput         = 0x00FF
	ridInput        = 0x10000003
	ridiDeviceName  = 0x20000007
	ridiDeviceInfo  = 0x2000000b
	rimTypeHID      = 2
	ridevRemove     = 0x00000001
	hidUsagePageGen = 0x01
	hidUsageJoy     = 0x04
	hidUsagePad     = 0x05
	sonyVendor      = 0x054C
)

// psKind: which report layout a pad sends
type psKind int

const (
	psNone psKind = iota
	psDS4
	psDualSense
)

func (k psKind) String() string {
	switch k {
	case psDS4:
		return "DualShock 4"
	case psDualSense:
		return "DualSense"
	}
	return "unknown"
}

// psKindOf: the layout for a vendor and product, psNone for any other pad
func psKindOf(vendor, product uint32) psKind {
	if vendor != sonyVendor {
		return psNone
	}
	switch product {
	case 0x05C4, 0x09CC, 0x0BA0: // DualShock 4, its second model, the USB wireless adapter
		return psDS4
	case 0x0CE6, 0x0DF2: // DualSense, DualSense Edge
		return psDualSense
	}
	return psNone
}

// psButtons: A (cross) and B (circle) as padA and padB, from one input
// report (its first byte the report's number); bt: the pad is joined by
// Bluetooth. ok is false for a report this doesn't know, which then changes
// nothing.
//
//	DualShock 4, report 1 (cable, or Bluetooth before the full reports start): byte 5
//	DualShock 4, report 17 (Bluetooth, full): byte 7
//	DualSense, report 1 by cable: byte 8
//	DualSense, report 1 by Bluetooth (the short one): byte 5
//	DualSense, report 49 (Bluetooth, full): byte 9
//
// The DualSense's two reports 1 are told apart by the connection, never by
// length: Raw Input gives every report at the length of the pad's longest
// one, so the short Bluetooth report comes padded to 78 bytes (568's review).
// The DualShock 4's report 1 has its buttons at byte 5 either way.
//
// In that byte the low half is the d-pad (0 to 7, 8 for none), then square
// 0x10, cross 0x20, circle 0x40, triangle 0x80.
func psButtons(k psKind, bt bool, rep []byte) (uint16, bool) {
	if len(rep) == 0 {
		return 0, false
	}
	at := -1
	switch {
	case k == psDS4 && rep[0] == 0x01:
		at = 5
	case k == psDS4 && rep[0] == 0x11:
		at = 7
	case k == psDualSense && rep[0] == 0x01 && bt:
		at = 5
	case k == psDualSense && rep[0] == 0x01:
		at = 8
	case k == psDualSense && rep[0] == 0x31:
		at = 9
	}
	if at < 0 || at >= len(rep) {
		return 0, false
	}
	b := rep[at]
	if b&0x0F > 8 { // not a d-pad: not the layout we think
		return 0, false
	}
	var btn uint16
	if b&0x20 != 0 {
		btn |= padA
	}
	if b&0x40 != 0 {
		btn |= padB
	}
	return btn, true
}

// psPad: one PlayStation pad seen in the box
type psPad struct {
	kind  psKind
	bt    bool // joined by Bluetooth
	held  uint16
	based bool // a report seen since the box came to the front: the next one is compared with it
	told  bool // its first report is in the notes
}

// psPads: every PlayStation pad's A and B, kept on the box's thread
type psPads struct {
	pads map[uintptr]*psPad
	rise uint16                           // went down since the last poll, even if let go again
	info func(dev uintptr) (psKind, bool) // the device's layout and whether it is joined by Bluetooth (rawPadInfo; tests swap it)
	note func(string)
	odd  func() // a PlayStation pad's first report isn't one this knows: its A and B can't be read
	// baseUntil: a pad's first report before this (just after registering,
	// or as the box comes back to the front) tells what was held already;
	// a first report after it is compared with nothing held, as a pad that
	// sends only on a change sends nothing until a button moves
	baseUntil time.Time
	edgeAt    time.Time // a PlayStation button last went down or up
}

// psBaseWait: how long after registering, or coming back to the front, a
// pad's first report is taken as what was held already. A pad that sends
// all the time sends within a few milliseconds.
const psBaseWait = 150 * time.Millisecond

// psWord: how a pad is joined, for the notes
func psWord(bt bool) string {
	if bt {
		return ", by Bluetooth"
	}
	return ", by cable"
}

// report: one input report from a device, arriving at at
func (s *psPads) report(dev uintptr, rep []byte, at time.Time) {
	if s.pads == nil {
		s.pads = map[uintptr]*psPad{}
	}
	p := s.pads[dev]
	if p == nil {
		k, bt := psNone, false
		if s.info != nil {
			k, bt = s.info(dev)
		}
		p = &psPad{kind: k, bt: bt}
		s.pads[dev] = p
		if k != psNone && s.note != nil {
			s.note("report: reading a " + k.String() + psWord(bt))
		}
	}
	if p.kind == psNone {
		return
	}
	btn, ok := psButtons(p.kind, p.bt, rep)
	if !p.told {
		p.told = true
		if s.note != nil {
			id := "none"
			if len(rep) > 0 {
				id = strconv.Itoa(int(rep[0]))
			}
			s.note("report: the " + p.kind.String() + "'s first report: number " + id + ", " + strconv.Itoa(len(rep)) + " bytes, understood: " + strconv.FormatBool(ok))
		}
		if !ok && s.odd != nil {
			s.odd()
		}
	}
	if !ok {
		return
	}
	if !p.based {
		p.based = true
		if at.Before(s.baseUntil) {
			// sent as the box came to the front: what is held now was
			// pressed before (the A that chose the row), not in the box
			p.held = btn
			return
		}
		// a first report later on: a pad that sends only on a change, and
		// this is that change (a cross pressed in the box)
		p.held = 0
	}
	if btn != p.held {
		s.edgeAt = at
	}
	s.rise |= btn &^ p.held
	p.held = btn
}

// held: A and B held now on any PlayStation pad
func (s *psPads) held() uint16 {
	var h uint16
	for _, p := range s.pads {
		if p.based {
			h |= p.held
		}
	}
	return h
}

// takeRise: what went down since the last call
func (s *psPads) takeRise() uint16 {
	r := s.rise
	s.rise = 0
	return r
}

// rebase: the box is not in front at now; Windows sends nothing meanwhile,
// so the next report starts afresh
func (s *psPads) rebase(now time.Time) {
	s.rise = 0
	s.baseUntil = now.Add(psBaseWait)
	for _, p := range s.pads {
		p.based, p.held = false, 0
	}
}

// ---------------------------------------------------------------- Windows' side

type rawInputDevice struct {
	usagePage uint16
	usage     uint16
	flags     uint32
	target    windows.HWND
}

type rawInputHeader struct {
	typ    uint32
	size   uint32
	device uintptr
	wParam uintptr
}

type rawInputDeviceList struct {
	device uintptr
	typ    uint32
}

// ridDeviceInfoHID: RID_DEVICE_INFO with its HID part (the union is 24 bytes)
type ridDeviceInfoHID struct {
	size      uint32
	typ       uint32
	vendor    uint32
	product   uint32
	version   uint32
	usagePage uint16
	usage     uint16
	_         [8]byte
}

// rawRegister: the box's window gets game pads' reports while it is in
// front; hwnd 0 takes that away again
func rawRegister(hwnd windows.HWND) error {
	var flags uint32
	if hwnd == 0 {
		flags = ridevRemove
	}
	devs := []rawInputDevice{
		{hidUsagePageGen, hidUsagePad, flags, hwnd},
		{hidUsagePageGen, hidUsageJoy, flags, hwnd},
	}
	r, _, err := procRegisterRawInputDevices.Call(uintptr(unsafe.Pointer(&devs[0])), uintptr(len(devs)), unsafe.Sizeof(devs[0]))
	if r == 0 {
		return err
	}
	return nil
}

// rawPadInfo: a device's PlayStation layout, and whether it is joined by
// Bluetooth
func rawPadInfo(dev uintptr) (psKind, bool) {
	var di ridDeviceInfoHID
	di.size = uint32(unsafe.Sizeof(di))
	n := di.size
	if r, _, _ := procGetRawInputDeviceInfoW.Call(dev, ridiDeviceInfo, uintptr(unsafe.Pointer(&di)), uintptr(unsafe.Pointer(&n))); int32(r) <= 0 || di.typ != rimTypeHID {
		return psNone, false
	}
	if di.usagePage != hidUsagePageGen || (di.usage != hidUsagePad && di.usage != hidUsageJoy) {
		return psNone, false // a pad's other parts (its sound, its touchpad's vendor pages)
	}
	k := psKindOf(di.vendor, di.product)
	if k == psNone {
		return psNone, false
	}
	bt := false
	var buf [512]uint16
	sz := uint32(len(buf))
	if r, _, _ := procGetRawInputDeviceInfoW.Call(dev, ridiDeviceName, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&sz))); int32(r) > 0 {
		// Bluetooth's HID service: {00001124-0000-1000-8000-00805f9b34fb}
		if strings.Contains(strings.ToLower(windows.UTF16ToString(buf[:])), "00001124-0000-1000-8000-00805f9b34fb") {
			bt = true
		}
	}
	return k, bt
}

// rawPadsPresent: the PlayStation pads Windows has now, for the box's first
// words ("DualSense by Bluetooth"); empty when none
func rawPadsPresent() []string {
	var n uint32
	sz := unsafe.Sizeof(rawInputDeviceList{})
	if r, _, _ := procGetRawInputDeviceList.Call(0, uintptr(unsafe.Pointer(&n)), sz); int32(r) < 0 || n == 0 {
		return nil
	}
	list := make([]rawInputDeviceList, n+4) // room for one joined meanwhile
	n = uint32(len(list))
	r, _, _ := procGetRawInputDeviceList.Call(uintptr(unsafe.Pointer(&list[0])), uintptr(unsafe.Pointer(&n)), sz)
	if int32(r) < 0 {
		return nil
	}
	var found []string
	for _, d := range list[:r] {
		if d.typ != rimTypeHID {
			continue
		}
		if k, bt := rawPadInfo(d.device); k != psNone {
			found = append(found, k.String()+psWord(bt))
		}
	}
	return found
}

// rawReport: the HID reports in one WM_INPUT (lParam), with their device;
// buf is reused
func rawReport(lParam uintptr, buf *[]byte) (dev uintptr, reps [][]byte) {
	hdr := uint32(unsafe.Sizeof(rawInputHeader{}))
	var size uint32
	if r, _, _ := procGetRawInputData.Call(lParam, ridInput, 0, uintptr(unsafe.Pointer(&size)), uintptr(hdr)); int32(r) != 0 || size < hdr+8 {
		return 0, nil
	}
	if uint32(len(*buf)) < size {
		*buf = make([]byte, size+64)
	}
	b := *buf
	// what Windows wrote is the count it returns, not the size it asked for
	r, _, _ := procGetRawInputData.Call(lParam, ridInput, uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&size)), uintptr(hdr))
	n := uint32(r)
	if int32(r) <= 0 || n < hdr+8 || n > uint32(len(b)) {
		return 0, nil
	}
	h := (*rawInputHeader)(unsafe.Pointer(&b[0]))
	if h.typ != rimTypeHID {
		return 0, nil
	}
	return h.device, splitReports(b[hdr:n])
}

// splitReports: RAWHID (the size of one report, how many, then the reports)
// into its reports; nil when the sizes don't fit
func splitReports(hid []byte) [][]byte {
	if len(hid) < 8 {
		return nil
	}
	each := int(uint32(hid[0]) | uint32(hid[1])<<8 | uint32(hid[2])<<16 | uint32(hid[3])<<24)
	count := int(uint32(hid[4]) | uint32(hid[5])<<8 | uint32(hid[6])<<16 | uint32(hid[7])<<24)
	data := hid[8:]
	if each <= 0 || count <= 0 || count > 64 || each*count > len(data) {
		return nil
	}
	reps := make([][]byte, count)
	for i := range reps {
		reps[i] = data[i*each : (i+1)*each]
	}
	return reps
}
