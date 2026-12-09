// The report box (build 566): an ordinary Windows window with one edit box,
// on its own thread with its own message loop. It never speaks itself: it
// sends what is to be said to the main loop (reportEv), which owns the
// voices. report.go holds the rest.
package main

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	gdi32                   = windows.NewLazySystemDLL("gdi32.dll")
	procCreateFontW         = gdi32.NewProc("CreateFontW")
	procDeleteObject        = gdi32.NewProc("DeleteObject")
	procRegisterClassExW    = user32.NewProc("RegisterClassExW")
	procCreateWindowExW     = user32.NewProc("CreateWindowExW")
	procDefWindowProcW      = user32.NewProc("DefWindowProcW")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
	procGetMessageW         = user32.NewProc("GetMessageW")
	procTranslateMessage    = user32.NewProc("TranslateMessage")
	procDispatchMessageW    = user32.NewProc("DispatchMessageW")
	procPostQuitMessage     = user32.NewProc("PostQuitMessage")
	procPostMessageW        = user32.NewProc("PostMessageW")
	procSendMessageW        = user32.NewProc("SendMessageW")
	procShowWindow          = user32.NewProc("ShowWindow")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procBringWindowToTop    = user32.NewProc("BringWindowToTop")
	procSetFocus            = user32.NewProc("SetFocus")
	procAttachThreadInput   = user32.NewProc("AttachThreadInput")
	procGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	procIsIconic            = user32.NewProc("IsIconic")
	procIsWindow            = user32.NewProc("IsWindow")
	procGetWindowTextW      = user32.NewProc("GetWindowTextW")
	procGetWindowTextLength = user32.NewProc("GetWindowTextLengthW")
	procLoadCursorW         = user32.NewProc("LoadCursorW")
	procIsWindowVisible     = user32.NewProc("IsWindowVisible")
	procSetTimer            = user32.NewProc("SetTimer")
	procSetWindowTextW      = user32.NewProc("SetWindowTextW")
)

const (
	wmDestroy     = 0x0002
	wmSetFocus    = 0x0007
	wmClose       = 0x0010
	wmSetFont     = 0x0030
	wmKeyDown     = 0x0100
	wmKeyUp       = 0x0101
	wmChar        = 0x0102
	wmTimer       = 0x0113
	wmApp         = 0x8000
	wmAppFront    = wmApp + 1
	wmAppClose    = wmApp + 2
	wmAppSent     = wmApp + 3 // 575: the send is over (sentCh has how it went)
	emGetSel      = 0x00B0
	emSetSel      = 0x00B1
	emReplaceSel  = 0x00C2
	emLimitText   = 0x00C5
	vkBack        = 0x08
	vkReturn      = 0x0D
	vkEscape      = 0x1B
	vkF1          = 0x70
	vkControl     = 0x11
	vkMenu        = 0x12 // Alt
	vkF4          = 0x73
	vkInsert      = 0x2D
	wsOverlapped  = 0x00000000
	wsCaption     = 0x00C00000
	wsSysMenu     = 0x00080000
	wsChild       = 0x40000000
	wsVisible     = 0x10000000
	wsBorder      = 0x00800000
	wsTabStop     = 0x00010000
	esAutoHScroll = 0x0080
	wsExDlgFrame  = 0x00000001
	swShow        = 5
	swRestore     = 9
	reportClass   = "WitcherAccessReport"
	reportTitle   = "Witcher Access: report a problem"
	reportLabel   = "What went wrong?"
	reportHint    = "Enter saves your report with this game's log. F1 reads back what you typed. Escape cancels. On a controller, A saves and B cancels."
	reportAskHint = "Report saved. Enter sends it online to the mod's author. Escape keeps it on your PC only. F1 says the question again. On a controller, A sends and B keeps it."
	reportLimit   = 4000
	askSettle     = 300 * time.Millisecond // 575: the question ignores keys this long, and until all are let go
	askSettleMax  = 3 * time.Second        // ...but no longer than this (a pad that reads A or B as always held)
	sendTick      = 5 * time.Second        // 575: "Still sending." this often while it sends
)

// reportEv: from the box to the main loop
type reportEv struct {
	kind string // "say": always said, at once; "padodd": the PlayStation
	// pad found as the box opened sends reports this can't read, so the
	// controller's words already said or waiting are put right; "echo": said
	// only with no screen reader; "note": only written down; "front": the
	// box is open (ok: it has the keyboard; text "again": brought to the
	// front again, "nopad": the controller can't be read); "closed": the box
	// is gone (text: said once the keyboard is back with the game)
	text string
	ok   bool
	hist bool // "closed": the words go into the speech history (575: the reference code)
}

type msgT struct {
	hwnd    windows.HWND
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
	private uint32
}

type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   windows.Handle
	icon       windows.Handle
	cursor     windows.Handle
	background windows.Handle
	menuName   *uint16
	className  *uint16
	iconSm     windows.Handle
}

// reportBox: the one box (at most one at a time)
type reportBox struct {
	ev      chan reportEv
	hwnd    atomic.Uintptr
	running atomic.Bool
}

var (
	theBox       = &reportBox{ev: make(chan reportEv, 256)}
	boxClassOnce sync.Once
	boxClassErr  error
	boxProc      = windows.NewCallback(boxWndProc)
	boxEdit      windows.HWND // only touched on the box's own thread
)

func (b *reportBox) send(e reportEv) {
	select {
	case b.ev <- e:
	default: // never hold the box up
	}
}

func boxWndProc(h windows.HWND, m uint32, w, l uintptr) uintptr {
	switch m {
	case wmSetFocus:
		if boxEdit != 0 {
			procSetFocus.Call(uintptr(boxEdit))
		}
		return 0
	case wmClose:
		// Alt and F4, or the close button: through the message loop, where
		// it gets the same check as Escape
		procPostMessageW.Call(uintptr(h), wmAppClose, 0, 0)
		return 0
	case wmAppFront:
		ok := toFront(h)
		procSetFocus.Call(uintptr(boxEdit))
		theBox.send(reportEv{kind: "front", ok: ok, text: "again"})
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(uintptr(h), uintptr(m), w, l)
	return r
}

func utf16(s string) uintptr { return uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(s))) }

func registerBoxClass() error {
	boxClassOnce.Do(func() {
		inst, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
		cur, _, _ := procLoadCursorW.Call(0, 32512) // the arrow
		wc := wndClassEx{wndProc: boxProc, instance: windows.Handle(inst), cursor: windows.Handle(cur),
			background: windows.Handle(15 + 1), // the dialog colour, as the labels have
			className:  windows.StringToUTF16Ptr(reportClass)}
		wc.size = uint32(unsafe.Sizeof(wc))
		if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
			boxClassErr = err
		}
	})
	return boxClassErr
}

// toFront: give the box the keyboard. Windows lets a program in the
// background take the front only in some cases; joining the input of the
// window in front (the game) for a moment is the usual way. true = it has it.
func toFront(h windows.HWND) bool {
	fg := windows.GetForegroundWindow()
	me := windows.GetCurrentThreadId()
	var other uint32
	if fg != 0 && fg != h {
		var pid uint32
		other, _ = windows.GetWindowThreadProcessId(fg, &pid)
	}
	if other != 0 && other != me {
		procAttachThreadInput.Call(uintptr(me), uintptr(other), 1)
	}
	procShowWindow.Call(uintptr(h), swShow)
	procBringWindowToTop.Call(uintptr(h))
	procSetForegroundWindow.Call(uintptr(h))
	if other != 0 && other != me {
		procAttachThreadInput.Call(uintptr(me), uintptr(other), 0)
	}
	return windows.GetForegroundWindow() == h
}

func editText(e windows.HWND) []rune {
	n, _, _ := procGetWindowTextLength.Call(uintptr(e))
	buf := make([]uint16, n+1)
	procGetWindowTextW.Call(uintptr(e), uintptr(unsafe.Pointer(&buf[0])), n+1)
	return []rune(windows.UTF16ToString(buf))
}

// editSel: the selection's start and end, in characters (UTF-16 units: the
// same as runes for the letters a message is typed in)
func editSel(e windows.HWND) (int, int) {
	var s, en uint32
	procSendMessageW.Call(uintptr(e), emGetSel, uintptr(unsafe.Pointer(&s)), uintptr(unsafe.Pointer(&en)))
	return int(s), int(en)
}

// open starts the box on its own thread. false: one is open already (it is
// brought to the front instead).
func (b *reportBox) open(r reportReq) bool {
	if !b.running.CompareAndSwap(false, true) {
		b.front()
		return false
	}
	go b.run(r)
	return true
}

// front: the open box to the front again
func (b *reportBox) front() {
	if h := b.hwnd.Load(); h != 0 {
		procPostMessageW.Call(h, wmAppFront, 0, 0)
	}
}

func (b *reportBox) cancelled(h windows.HWND, why string) {
	b.send(reportEv{kind: "note", text: "report: cancelled (" + why + ")"})
	b.close(h, "Report cancelled. Nothing was saved. Back in the game.")
}

// close gives the keyboard back to the game, then closes the box
func (b *reportBox) close(h windows.HWND, say string) { b.closeHist(h, say, false) }

// closeHist: close, with the words kept in the speech history when hist
func (b *reportBox) closeHist(h windows.HWND, say string, hist bool) {
	g := b.gameWin()
	if g != 0 {
		if r, _, _ := procIsIconic.Call(uintptr(g)); r != 0 {
			procShowWindow.Call(uintptr(g), swRestore)
		}
		procSetForegroundWindow.Call(uintptr(g))
	}
	procDestroyWindow.Call(uintptr(h))
	b.send(reportEv{kind: "closed", text: say, ok: g != 0 && windows.GetForegroundWindow() == g, hist: hist})
}

var boxGame atomic.Uintptr

func (b *reportBox) gameWin() windows.HWND {
	g := windows.HWND(boxGame.Load())
	if g != 0 {
		if r, _, _ := procIsWindow.Call(uintptr(g)); r != 0 {
			return g
		}
	}
	return findGameWindow()
}

func (b *reportBox) run(r reportReq) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer b.running.Store(false)
	defer b.hwnd.Store(0)
	boxGame.Store(uintptr(r.gameWin))

	if err := registerBoxClass(); err != nil {
		b.send(reportEv{kind: "note", text: "report: the window class can't be made: " + err.Error()})
		b.send(reportEv{kind: "closed", text: "The report box couldn't open. The log is marked, so you can still send us this game's log."})
		return
	}
	sw, _, _ := procGetSystemMetrics.Call(0)
	sh, _, _ := procGetSystemMetrics.Call(1)
	const ww, wh = 760, 230
	x, y := (int(sw)-ww)/2, (int(sh)-wh)/3
	h, _, err := procCreateWindowExW.Call(wsExDlgFrame, utf16(reportClass), utf16(reportTitle),
		wsOverlapped|wsCaption|wsSysMenu, uintptr(x), uintptr(y), ww, wh, 0, 0, 0, 0)
	if h == 0 {
		b.send(reportEv{kind: "note", text: "report: the window can't be made: " + err.Error()})
		b.send(reportEv{kind: "closed", text: "The report box couldn't open. The log is marked, so you can still send us this game's log."})
		return
	}
	hw := windows.HWND(h)
	b.hwnd.Store(h)
	// big, plain text for low vision; the label comes just before the edit
	// box, so screen readers take it as the box's name
	font, _, _ := procCreateFontW.Call(^uintptr(27), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, utf16("Segoe UI"))
	label, _, _ := procCreateWindowExW.Call(0, utf16("STATIC"), utf16(reportLabel), wsChild|wsVisible,
		16, 12, ww-48, 34, h, 0, 0, 0)
	edit, _, _ := procCreateWindowExW.Call(0x200, utf16("EDIT"), 0, wsChild|wsVisible|wsBorder|wsTabStop|esAutoHScroll,
		16, 50, ww-48, 40, h, 0, 0, 0)
	hint, _, _ := procCreateWindowExW.Call(0, utf16("STATIC"), utf16(reportHint), wsChild|wsVisible,
		16, 100, ww-48, 80, h, 0, 0, 0)
	for _, c := range []uintptr{label, edit, hint} {
		if c != 0 && font != 0 {
			procSendMessageW.Call(c, wmSetFont, font, 1)
		}
	}
	if font != 0 {
		defer procDeleteObject.Call(font)
	}
	boxEdit = windows.HWND(edit)
	procSendMessageW.Call(edit, emLimitText, reportLimit, 0)

	ok := toFront(hw)
	procSetFocus.Call(edit)
	if !ok { // once more, a moment later
		time.Sleep(200 * time.Millisecond)
		ok = toFront(hw)
		procSetFocus.Call(edit)
	}
	vis, _, _ := procIsWindowVisible.Call(h)
	pad := &padWatch{ps: psPads{info: rawPadInfo, note: func(s string) { b.send(reportEv{kind: "note", text: s}) }}}
	pad.ps.odd = func() {
		// found, but its reports aren't ones this knows: the words said
		// "A saves", so say the keyboard's keys after them, once
		if r.pad && !(pad.on[0] || pad.on[1] || pad.on[2] || pad.on[3]) {
			b.send(reportEv{kind: "padodd"})
			r.pad = false
		}
	}
	padOK, found := pad.start(hw)
	defer pad.stop()
	front := ""
	if r.pad && !padOK {
		front = "nopad"
	}
	b.send(reportEv{kind: "note", text: "report: controllers this box can read: " + found})
	b.send(reportEv{kind: "front", ok: ok && vis != 0, text: front})
	// every 50 ms: the controller, and a close waiting for keys to be let go
	procSetTimer.Call(h, 1, 50, 0)

	var (
		m        msgT
		armed    bool   // a cancel was asked once with text in the box
		down     uint32 // Enter or Escape went down in the box (acted on as it comes up)
		pend     func() // a close waiting until Alt, F4, Enter, Escape, A and B are let go
		pendAt   time.Time
		last     = editText(boxEdit)
		quitting bool
		asking   bool      // 575: saved; the question send it or keep it is open
		gate     askGate   // the question counts no key or button until it settles
		saved    string    // the saved zip
		offer    string    // the question, for F1
		sending  bool      // the send is under way
		tickAt   time.Time // the last "Still sending."
		sentCh   = make(chan sendResult, 1)
	)
	// the keys and buttons that must be up before the game gets the keyboard
	// back, so none of them reaches the game's menu
	free := func() bool {
		for _, k := range []int{vkReturn, vkEscape, vkMenu, vkF4} {
			if keyState(k)&0x8000 != 0 {
				return false
			}
		}
		return pad.buttons&(padA|padB) == 0
	}
	later := func(f func()) {
		quitting = true
		if free() {
			f()
		} else {
			pend, pendAt = f, time.Now()
		}
	}
	save := func(how string) {
		msg := string(editText(boxEdit))
		b.send(reportEv{kind: "say", text: "Saving."})
		path, err := saveReport(r, msg, time.Now())
		if err != nil {
			b.send(reportEv{kind: "note", text: "report: not saved (" + how + "): " + err.Error()})
			b.send(reportEv{kind: "say", text: "The report couldn't be saved: " + err.Error() + ". Your message is still in the box. Press " + how + " to try again, or Escape twice to cancel."})
			return
		}
		b.send(reportEv{kind: "note", text: "report: saved (" + how + ") " + path + " (" + strconv.Itoa(len([]rune(msg))) + " characters typed)"})
		if !onlineReady(onlineBase) {
			// 575: this copy has no report service address: say so, as before
			b.send(reportEv{kind: "note", text: "report: sending not offered: the report service address isn't set in this copy"})
			say := "Report saved. "
			if isBlank(msg) {
				say = "Report saved, with no message: the log alone still helps. "
			}
			say += "It is the newest file in " + whereSaid(r.dir) + ". Sending online isn't set up in this copy of the helper, so send that file as the Nexus page says. Back in the game."
			later(func() { b.close(hw, say) })
			return
		}
		// 575: saved first; now the one question, send it or keep it
		asking, saved = true, path
		// the press that saved never also sends or keeps: A on a controller
		// can come with Steam's Enter, in either order. Nothing counts until
		// all is let go and askSettle has gone by (the timer below).
		gate.open(time.Now())
		down, pad.seen = 0, 0
		offer = offerWords(isBlank(msg), how == "A")
		procSetWindowTextW.Call(hint, utf16(reportAskHint))
		b.send(reportEv{kind: "say", text: offer})
	}
	// sendIt: Enter or A while asking. One POST on its own goroutine; the
	// box stays (quiet) until it is over, then closes with how it went.
	sendIt := func(how string) {
		asking, sending, tickAt = false, true, time.Now()
		down, pad.seen = 0, 0 // the other half of the same press says nothing
		b.send(reportEv{kind: "note", text: "report: sending (" + how + ") " + saved})
		b.send(reportEv{kind: "say", text: "Sending."})
		go func(path string) {
			res, trimmed := sendSaved(onlineBase, path)
			if trimmed {
				res.detail = strings.TrimSpace(res.detail + " (the log's start was cut to fit 4 MB)")
			}
			sentCh <- res
			procPostMessageW.Call(uintptr(hw), wmAppSent, 0, 0)
		}(saved)
	}
	// stillSending: Escape, B, Alt and F4 or the close button while it sends
	stillSending := func(how string) {
		b.send(reportEv{kind: "note", text: "report: still sending (" + how + ")"})
		b.send(reportEv{kind: "say", text: "Still sending, please wait."})
	}
	// sent: the send is over: how it went, said and kept in the speech
	// history, then the box closes
	sent := func(res sendResult) {
		sending = false
		line := "report: send " + res.kind
		if res.ref != "" {
			line += ", reference " + res.ref
		}
		if res.detail != "" {
			line += ": " + res.detail
		}
		b.send(reportEv{kind: "note", text: line})
		if res.kind == "sent" && res.ref != "" {
			// the reference goes in the file's name, so it can be found again
			if np := sentPath(saved, res.ref); os.Rename(saved, np) == nil {
				b.send(reportEv{kind: "note", text: "report: renamed to " + np})
			}
		}
		say := sendWords(res, whereSaid(r.dir))
		later(func() { b.closeHist(hw, say, true) })
	}
	// keepIt: Escape, B, Alt and F4 or the close button while asking
	keepIt := func(how string) {
		asking = false
		b.send(reportEv{kind: "note", text: "report: kept on the PC only (" + how + ")"})
		say := "Report kept on your PC only, in " + whereSaid(r.dir) + ". You can send that file as the Nexus page says. Back in the game."
		later(func() { b.close(hw, say) })
	}
	// cancel: Escape, B, Alt and F4 or the close button. With text typed,
	// the first asks and the second throws it away.
	cancel := func(how, again, keep string) {
		if !armed && !isBlank(string(editText(boxEdit))) {
			armed = true
			b.send(reportEv{kind: "say", text: again + " throws your message away. " + keep + " saves it."})
			return
		}
		later(func() { b.cancelled(hw, how) })
	}
	for {
		r1, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r1) <= 0 {
			break
		}
		if m.hwnd == hw {
			switch m.message {
			case wmTimer:
				if pend != nil {
					if windows.GetForegroundWindow() != hw {
						// no reports come while another window is in front:
						// a held A or B would hold the close to its 3 s
						pad.ps.rebase(time.Now())
					}
					pad.poll() // keeps pad.buttons current
					// a key stuck down (or a broken controller) holds it 3 s at most
					if free() || time.Since(pendAt) > 3*time.Second {
						f := pend
						pend = nil
						f()
					}
					continue
				}
				if quitting {
					continue
				}
				if sending {
					// PostMessageW can fail: the answer is looked for here too
					select {
					case res := <-sentCh:
						sent(res)
						continue
					default:
					}
					a, bb := pad.poll()
					if windows.GetForegroundWindow() != hw {
						pad.seen = 0
						pad.ps.rebase(time.Now())
					} else if a || bb {
						stillSending(map[bool]string{true: "A", false: "B"}[a])
					}
					if time.Since(tickAt) >= sendTick {
						tickAt = time.Now()
						b.send(reportEv{kind: "say", text: "Still sending."})
					}
					continue
				}
				if asking && !gate.settled {
					pad.poll()
					down, pad.seen = 0, 0
					if f := free(); gate.step(f, time.Now()) {
						line := "report: the question is ready for a key"
						if !f {
							line += " (a key or button still reads as held: ready after 3 s anyway)"
						}
						b.send(reportEv{kind: "note", text: line})
					}
					continue
				}
				// the controller counts only while the box is in front: A
				// pressed in the game's own menu must not save the report
				a, bb := pad.poll()
				if windows.GetForegroundWindow() != hw {
					pad.seen = 0 // a press in another window never counts here
					pad.ps.rebase(time.Now())
				} else if a && asking {
					sendIt("A")
				} else if bb && asking {
					keepIt("B")
				} else if a {
					save("A")
				} else if bb {
					cancel("B", "B again", "A")
				}
				continue
			case wmAppSent:
				select { // the timer may have taken it already
				case res := <-sentCh:
					if sending {
						sent(res)
					}
				default:
				}
				continue
			case wmInput:
				if m.wParam&0xFF == 0 { // RIM_INPUT: the box is in front
					dev, reps := rawReport(m.lParam, &pad.raw)
					now := time.Now()
					for _, rep := range reps {
						pad.ps.report(dev, rep, now)
					}
				}
				// on to DefWindowProc, which frees the input as Windows asks;
				// nothing in the box changed, so nothing more to look at
				procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
				continue
			case wmAppClose:
				if !quitting && sending {
					if keyState(vkF4)&0x8000 != 0 {
						stillSending("Alt and F4")
					} else {
						stillSending("the window was closed")
					}
				} else if !quitting && asking {
					// before the question settled too: a close is never left
					// unanswered (the report is saved; it stays)
					if keyState(vkF4)&0x8000 != 0 {
						keepIt("Alt and F4")
					} else {
						keepIt("the window was closed")
					}
				} else if !quitting {
					if keyState(vkF4)&0x8000 != 0 {
						cancel("Alt and F4", "Alt and F4 again", "Enter")
					} else {
						cancel("the window was closed", "Closing it again", "Enter")
					}
				}
				continue
			}
		}
		if quitting && m.hwnd == boxEdit && (m.message == wmKeyDown || m.message == wmChar) {
			continue // the box is closing: nothing more is typed
		}
		if (asking || sending) && m.hwnd == boxEdit && (m.message == wmKeyDown || m.message == wmChar) {
			// 575: saved, the question open or the send under way: Enter and
			// Escape (on key-up, as below) and F1; nothing more goes into the
			// message. A key that went down before the question settled
			// never counts.
			if m.message == wmKeyDown {
				switch m.wParam {
				case vkReturn, vkEscape:
					if sending || gate.settled {
						boxKey(&down, wmKeyDown, m.wParam, quitting)
					}
				case vkF1:
					if sending {
						b.send(reportEv{kind: "say", text: "Still sending, please wait."})
					} else {
						b.send(reportEv{kind: "say", text: offer})
					}
				}
			}
			continue
		}
		var paste string
		if m.hwnd == boxEdit && m.message == wmKeyDown {
			switch m.wParam {
			case vkReturn, vkEscape:
				// acted on as the key comes up, so the key-up and a held
				// key's repeats never reach the game
				boxKey(&down, wmKeyDown, m.wParam, quitting)
				continue
			case vkF1:
				t := string(editText(boxEdit))
				if isBlank(t) {
					b.send(reportEv{kind: "say", text: "Nothing typed yet."})
				} else {
					b.send(reportEv{kind: "say", text: t})
				}
				continue
			case vkBack:
				t := editText(boxEdit)
				s, e := editSel(boxEdit)
				if s > len(t) {
					s = len(t)
				}
				if e > len(t) {
					e = len(t)
				}
				if keyState(vkControl)&0x8000 != 0 && s == e {
					// Ctrl and Backspace: the word before the caret (the
					// edit box doesn't do this itself)
					ws := wordStart(t, s)
					if ws < s {
						gone := string(t[ws:s])
						procSendMessageW.Call(edit, emSetSel, uintptr(ws), uintptr(s))
						procSendMessageW.Call(edit, emReplaceSel, 1, utf16(""))
						b.send(reportEv{kind: "echo", text: deletedSaid(gone) + emptyAfter(edit)})
						armed = false
						last = editText(boxEdit)
					}
					continue
				}
			case vkInsert:
				paste = "Pasted" // Shift and Insert
			}
		}
		if m.hwnd == boxEdit && m.message == wmKeyUp && (m.wParam == vkReturn || m.wParam == vkEscape) {
			if boxKey(&down, wmKeyUp, m.wParam, quitting) {
				if sending {
					stillSending(map[bool]string{true: "Enter", false: "Escape"}[m.wParam == vkReturn])
				} else if asking && m.wParam == vkReturn { // settled: down stays clear until then
					sendIt("Enter")
				} else if asking {
					keepIt("Escape")
				} else if m.wParam == vkReturn {
					save("Enter")
				} else {
					cancel("Escape", "Escape again", "Enter")
				}
			}
			continue
		}
		if m.hwnd == boxEdit && m.message == wmChar {
			switch m.wParam {
			case 0x16:
				paste = "Pasted" // Ctrl and V
			case 0x1A:
				paste = "Undone" // Ctrl and Z
			}
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		if boxEdit == 0 {
			continue
		}
		// whatever changed the message (typing, Backspace, Delete, a paste
		// by key or by the mouse's menu), say what changed
		now := editText(boxEdit)
		if string(now) == string(last) {
			continue
		}
		armed = false
		gone, put := textDiff(last, now)
		last = now
		switch {
		case len(put) == 0:
			b.send(reportEv{kind: "echo", text: deletedSaid(string(gone)) + emptyAfter(edit)})
		case len(put) == 1 && paste == "":
			// a letter or a word's end typed: the word, when one ends here
			if s, _ := editSel(boxEdit); s > 0 && s <= len(now) && breakAt(now, s-1) {
				if w := wordBefore(now, s-1); w != "" {
					b.send(reportEv{kind: "echo", text: w})
				}
			}
		default:
			if paste == "" {
				paste = "Added" // the mouse's menu, or a word from another keyboard language's input
			}
			b.send(reportEv{kind: "echo", text: pastedSaid(paste, put, now)})
		}
	}
	boxEdit = 0
}

// ---------------------------------------------------------------- the controller (XInput, and PlayStation pads in padps.go)

const (
	padA = 0x1000
	padB = 0x2000
)

type xinputState struct {
	packet  uint32
	buttons uint16
	lt, rt  uint8
	lx, ly  int16
	rx, ry  int16
}

var (
	xinputOnce sync.Once
	xinputGet  *windows.LazyProc
)

// xinputProc: XInputGetState from Windows' own XInput (xinput1_4 is part of
// Windows 8 and later, xinput9_1_0 of every Windows since Vista), or nil
func xinputProc() *windows.LazyProc {
	xinputOnce.Do(func() {
		for _, n := range []string{"xinput1_4.dll", "xinput9_1_0.dll"} {
			p := windows.NewLazySystemDLL(n).NewProc("XInputGetState")
			if p.Find() == nil {
				xinputGet = p
				return
			}
		}
	})
	return xinputGet
}

// padWatch: A and B on any connected controller, counted when let go after
// a press seen while the box is open (a button held as the box opens counts
// only once it is pressed again)
type padWatch struct {
	on      [4]bool // connected
	tick    int
	buttons uint16 // held now
	seen    uint16 // went down while the box was open
	xHeld   uint16 // A and B held on XInput at the last poll, as counted
	ps      psPads // PlayStation pads, by Raw Input
	raw     []byte // WM_INPUT's buffer
	rawOn   bool
}

// start: the first look. ok is false when no controller can be read; found
// says what can be ("XInput 1, DualSense, by Bluetooth"), for the notes.
func (p *padWatch) start(h windows.HWND) (ok bool, found string) {
	var parts []string
	p.tick = 0
	if xinputProc() != nil {
		p.buttons = p.read(true) & (padA | padB) // held as the box opens: not a press
		p.xHeld = p.buttons
		for i, on := range p.on {
			if on {
				parts = append(parts, "XInput "+strconv.Itoa(i+1))
			}
		}
	} else {
		parts = append(parts, "(no XInput in Windows)")
	}
	var ps []string
	if err := rawRegister(h); err != nil {
		parts = append(parts, "(Raw Input refused: "+err.Error()+")")
	} else {
		p.rawOn = true
		p.ps.baseUntil = time.Now().Add(psBaseWait)
		ps = rawPadsPresent()
		parts = append(parts, ps...)
	}
	ok = p.on[0] || p.on[1] || p.on[2] || p.on[3] || len(ps) > 0
	if !ok {
		parts = append(parts, "none")
	}
	return ok, strings.Join(parts, ", ")
}

// stop: Raw Input back as it was
func (p *padWatch) stop() {
	if p.rawOn {
		rawRegister(0)
		p.rawOn = false
	}
}

// read: the buttons held on every connected controller. Looking at an
// empty slot is slow in XInput, so those are tried once a second.
func (p *padWatch) read(all bool) uint16 {
	get := xinputProc()
	if get == nil {
		return 0
	}
	var held uint16
	for i := 0; i < 4; i++ {
		if !p.on[i] && !all {
			continue
		}
		var st xinputState
		r, _, _ := get.Call(uintptr(i), uintptr(unsafe.Pointer(&st)))
		p.on[i] = r == 0
		if p.on[i] {
			held |= st.buttons
		}
	}
	return held
}

// poll: every timer tick; a and b are true once, as the button is let go
func (p *padWatch) poll() (a, b bool) {
	p.tick++
	return p.combine(p.read(p.tick%20 == 0), time.Now())
}

// psMask: after a PlayStation button goes down or up, how long XInput's new
// presses are left out. A tool that shows a copy of the PlayStation pad as
// an Xbox one (DS4Windows without HidHide, Steam) gives the same tap again a
// little later on XInput: one circle would warn and then cancel.
const psMask = 150 * time.Millisecond

// combine: XInput's buttons x with the PlayStation pads', at now
func (p *padWatch) combine(x uint16, now time.Time) (a, b bool) {
	x &= padA | padB
	if !p.ps.edgeAt.IsZero() && now.Sub(p.ps.edgeAt) < psMask {
		x &= p.xHeld // what XInput held already stays held; nothing new goes down
	}
	p.xHeld = x
	return p.step(x|p.ps.held(), p.ps.takeRise())
}

// step: held is what is held now, rise what went down since the last step
// (a PlayStation pad's quick tap between two steps is in rise alone)
func (p *padWatch) step(held, rise uint16) (a, b bool) {
	held &= padA | padB
	rise &= padA | padB
	p.seen |= held&^p.buttons | rise
	up := (p.buttons | rise) &^ held & p.seen
	p.seen &^= up
	p.buttons = held
	return up&padA != 0, up&padB != 0
}

// askGate (575): the question send it or keep it opens on the press that
// saved, and A on a controller can come with Steam's Enter for the same
// press, in either order. No key or button counts until everything has been
// seen let go at least once and askSettle has gone by.
type askGate struct {
	at      time.Time
	settled bool
}

func (g *askGate) open(now time.Time) { g.at, g.settled = now, false }

// step: every timer tick before it settles; free says every key and button
// is up now. true once, as it settles.
// After askSettleMax it settles whatever is held: a pad that reads A or B as
// held for good (a fault, a resting thumb) never locks the question; the
// held button still counts only once it is let go and pressed again.
func (g *askGate) step(free bool, now time.Time) bool {
	if g.settled || now.Sub(g.at) < askSettle || (!free && now.Sub(g.at) < askSettleMax) {
		return false
	}
	g.settled = true
	return true
}

// boxKey: Enter or Escape going down or up in the box. Neither ever goes on
// to the game. The act comes as the key comes up (true), and only for a key
// that went down in the box while it wasn't closing: the Enter that chose the
// row in the game comes up here with no down of its own, and once the box is
// saving or closing (A, or Steam's own Enter for the same press) a key-up
// does nothing more.
func boxKey(down *uint32, msg uint32, vk uintptr, quitting bool) bool {
	bit := uint32(1) << (vk & 31)
	switch msg {
	case wmKeyDown:
		if !quitting {
			*down |= bit
		}
	case wmKeyUp:
		act := *down&bit != 0 && !quitting
		*down &^= bit
		return act
	}
	return false
}

func emptyAfter(edit uintptr) string {
	if n, _, _ := procGetWindowTextLength.Call(edit); n == 0 {
		return ". Empty"
	}
	return ""
}

func isBlank(s string) bool {
	for _, r := range s {
		if r != ' ' && r != '\t' {
			return false
		}
	}
	return true
}

// findGameWindow: the game's visible top window, or 0
var (
	findPid  uint32
	findWin  windows.HWND
	findOnce sync.Mutex
	findProc = windows.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
		var pid uint32
		windows.GetWindowThreadProcessId(h, &pid)
		if pid == findPid {
			if v, _, _ := procIsWindowVisible.Call(uintptr(h)); v != 0 {
				findWin = h
				return 0
			}
		}
		return 1
	})
)

func findGameWindow() windows.HWND {
	pid := gamePid()
	if pid == 0 {
		return 0
	}
	findOnce.Lock()
	defer findOnce.Unlock()
	findPid, findWin = pid, 0
	windows.EnumWindows(findProc, nil)
	return findWin
}
