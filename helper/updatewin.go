// The update question (build 598): a plain Windows window, opened once the
// game has closed when a newer release is out, on its own thread with its
// own message loop like the report box (reportwin.go). It never speaks
// itself: what is to be said goes to the main loop (updEv), which owns the
// voices.
//
// Enter (A) downloads and checks the release (fetchUpdate), then asks the
// main loop to start the installed updater with it; Escape (B, or closing
// the window) asks again the next time the game closes; N writes
// noupdatecheck.txt; F1 says the question again, or how far the download is.
// If the game starts again while the question is open (and nothing is being
// downloaded), the question closes and comes again when the game closes; if
// it is running when the download is done, the update waits for the game to
// close (the zip is kept and used again).
package main

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"witcheraccess/speech/updsig"
)

const (
	updClass    = "WitcherAccessUpdate"
	updTitle    = "Witcher Access update"
	vkN         = 0x4E
	wmAppDone   = wmApp + 10 // the download is over (the box's done channel has how)
	wmAppFinish = wmApp + 11 // the main loop started the installer, or couldn't: close
	wmAppGame   = wmApp + 12 // the game is running: close, unless a download is under way
)

// updEv: from the box to the main loop
type updEv struct {
	kind string // "say": said at once; "queue": said after what is being said;
	// "note": only written down; "front": the box is open (ok: it has the
	// keyboard); "closed": the box is gone (text: said; how: "later",
	// "never", "failed", "stopped"); "install": the release is downloaded
	// and checked (text: the installer's exe; args: its arguments)
	text string
	ok   bool
	how  string
	args []string
}

// updReq: what the box needs
type updReq struct {
	rel     release
	dir     string   // %LOCALAPPDATA%\WitcherAccess\update\<version>
	game    string   // the game's folder
	offDirs []string // where noupdatecheck.txt may go, first choice first
}

type updBox struct {
	ev      chan updEv
	hwnd    atomic.Uintptr
	running atomic.Bool
}

var (
	theUpd       = &updBox{ev: make(chan updEv, 256)}
	updClassOnce sync.Once
	updClassErr  error
	updProc      = windows.NewCallback(updWndProc)
)

func (b *updBox) send(e updEv) {
	select {
	case b.ev <- e:
	default: // never hold the box up
	}
}

func updWndProc(h windows.HWND, m uint32, w, l uintptr) uintptr {
	switch m {
	case wmClose:
		// Alt and F4, or the close button: through the message loop
		procPostMessageW.Call(uintptr(h), wmAppClose, 0, 0)
		return 0
	case wmAppFront:
		ok := toFront(h)
		procSetFocus.Call(uintptr(h))
		theUpd.send(updEv{kind: "front", ok: ok, how: "again"})
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(uintptr(h), uintptr(m), w, l)
	return r
}

func registerUpdClass() error {
	updClassOnce.Do(func() {
		inst, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
		cur, _, _ := procLoadCursorW.Call(0, 32512)
		wc := wndClassEx{wndProc: updProc, instance: windows.Handle(inst), cursor: windows.Handle(cur),
			background: windows.Handle(15 + 1), className: windows.StringToUTF16Ptr(updClass)}
		wc.size = uint32(unsafe.Sizeof(wc))
		if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
			updClassErr = err
		}
	})
	return updClassErr
}

// open starts the box on its own thread. false: one is open already.
func (b *updBox) open(r updReq) bool {
	if !b.running.CompareAndSwap(false, true) {
		if h := b.hwnd.Load(); h != 0 {
			procPostMessageW.Call(h, wmAppFront, 0, 0)
		}
		return false
	}
	go b.run(r)
	return true
}

// finish: the main loop is done with the box (the installer started, or
// couldn't be)
func (b *updBox) finish() {
	if h := b.hwnd.Load(); h != 0 {
		procPostMessageW.Call(h, wmAppFinish, 0, 0)
	}
}

// gameStarted: the game is running again: the box closes unless it is
// downloading (then the main loop waits for the game to close)
func (b *updBox) gameStarted() {
	if h := b.hwnd.Load(); h != 0 {
		procPostMessageW.Call(h, wmAppGame, 0, 0)
	}
}

// dlResult: how fetchUpdate went
type dlResult struct {
	exe   string   // the installer, ready
	args  []string // its arguments
	words string   // what to say when it failed
	how   string   // "failed" or "stopped"
}

func (b *updBox) run(r updReq) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer b.running.Store(false)
	defer b.hwnd.Store(0)

	fail := func(what string, err error) {
		b.send(updEv{kind: "note", text: "update: the " + what + " can't be made: " + err.Error()})
		b.send(updEv{kind: "closed", how: "failed", text: "The update question couldn't open. You'll be asked again the next time you close the game."})
	}
	if err := registerUpdClass(); err != nil {
		fail("window class", err)
		return
	}
	ask := askWords(r.rel.version)
	sw, _, _ := procGetSystemMetrics.Call(0)
	sh, _, _ := procGetSystemMetrics.Call(1)
	const ww, wh = 760, 260
	x, y := (int(sw)-ww)/2, (int(sh)-wh)/3
	h, _, err := procCreateWindowExW.Call(wsExDlgFrame, utf16(updClass), utf16(updTitle),
		wsOverlapped|wsCaption|wsSysMenu, uintptr(x), uintptr(y), ww, wh, 0, 0, 0, 0)
	if h == 0 {
		fail("window", err)
		return
	}
	hw := windows.HWND(h)
	b.hwnd.Store(h)
	font, _, _ := procCreateFontW.Call(^uintptr(27), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, utf16("Segoe UI"))
	text, _, _ := procCreateWindowExW.Call(0, utf16("STATIC"), utf16(ask), wsChild|wsVisible,
		16, 12, ww-48, wh-60, h, 0, 0, 0)
	if text != 0 && font != 0 {
		procSendMessageW.Call(text, wmSetFont, font, 1)
	}
	if font != 0 {
		defer procDeleteObject.Call(font)
	}
	ok := toFront(hw)
	procSetFocus.Call(h)
	if !ok {
		time.Sleep(200 * time.Millisecond)
		ok = toFront(hw)
		procSetFocus.Call(h)
	}
	vis, _, _ := procIsWindowVisible.Call(h)
	pad := &padWatch{ps: psPads{info: rawPadInfo, note: func(s string) { b.send(updEv{kind: "note", text: s}) }}}
	_, found := pad.start(hw)
	defer pad.stop()
	b.send(updEv{kind: "note", text: "update: controllers the question can read: " + found})
	b.send(updEv{kind: "front", ok: ok && vis != 0, text: ask})
	procSetTimer.Call(h, 1, 50, 0)

	var (
		m        msgT
		down     uint32
		quitting bool
		loading  bool // the download is under way
		stopping bool // the player stopped it: whatever comes back, nothing is installed
		ready    bool // checked; the main loop starts the installer
		cancel   context.CancelFunc
		done     = make(chan dlResult, 1)
		pct      atomic.Int64 // the download, in percent
	)
	closeWith := func(how, say string) {
		quitting = true
		procDestroyWindow.Call(uintptr(hw))
		b.send(updEv{kind: "closed", how: how, text: say})
	}
	later := func(why string) {
		b.send(updEv{kind: "note", text: "update: not now (" + why + ")"})
		closeWith("later", laterWords)
	}
	never := func() {
		where, err := writeOffFile(r.offDirs)
		if err != nil {
			b.send(updEv{kind: "note", text: "update: noupdatecheck.txt can't be written: " + err.Error()})
			closeWith("later", offFailWords)
			return
		}
		b.send(updEv{kind: "note", text: "update: N: wrote " + where})
		closeWith("never", offWords(offWhere(filepath.Dir(where))))
	}
	start := func(how string) {
		loading = true
		down, pad.seen = 0, 0
		b.send(updEv{kind: "note", text: "update: yes (" + how + "): " + r.rel.version + " into " + r.dir})
		var ctx context.Context
		ctx, cancel = context.WithCancel(context.Background())
		go func() {
			exe, args, words, how, err := fetchUpdate(ctx, r.rel, r.dir, r.game,
				func(s string) { b.send(updEv{kind: "queue", text: s}) },
				func(s string) { b.send(updEv{kind: "note", text: "update: " + s}) },
				func(p int64) { pct.Store(p) })
			if err != nil {
				b.send(updEv{kind: "note", text: "update: " + how + ": " + err.Error()})
			}
			done <- dlResult{exe, args, words, how}
			procPostMessageW.Call(uintptr(hw), wmAppDone, 0, 0)
		}()
	}
	stop := func(why string) {
		if !stopping {
			b.send(updEv{kind: "note", text: "update: stopping the download (" + why + ")"})
		}
		stopping = true
		b.send(updEv{kind: "say", text: "Stopping."})
		if cancel != nil {
			cancel()
		}
	}
	finished := func(res dlResult) {
		loading = false
		if stopping && res.exe != "" {
			// it finished just as the player stopped it: the stop wins
			b.send(updEv{kind: "note", text: "update: ready, but the player had stopped it: not installed"})
			res = dlResult{words: stoppedWords, how: "stopped"}
		}
		if res.exe == "" {
			closeWith(res.how, res.words)
			return
		}
		ready = true
		b.send(updEv{kind: "install", text: res.exe, args: res.args})
	}
	for {
		r1, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r1) <= 0 {
			break
		}
		if m.hwnd == hw {
			switch m.message {
			case wmTimer:
				if quitting {
					continue
				}
				if loading {
					select { // PostMessageW can fail: looked for here too
					case res := <-done:
						finished(res)
						continue
					default:
					}
				}
				a, bb := pad.poll()
				if windows.GetForegroundWindow() != hw {
					pad.seen = 0 // a press in another window never counts here
					pad.ps.rebase(time.Now())
					continue
				}
				switch {
				case ready && (a || bb):
					b.send(updEv{kind: "say", text: startingWords})
				case ready:
				case loading && bb:
					stop("B")
				case loading && a:
					b.send(updEv{kind: "say", text: fmt.Sprintf("Still downloading, %d percent.", pct.Load())})
				case loading:
				case a:
					start("A")
				case bb:
					later("B")
				}
				continue
			case wmAppDone:
				select {
				case res := <-done:
					if loading {
						finished(res)
					}
				default:
				}
				continue
			case wmAppGame:
				if !quitting && !loading && !ready {
					b.send(updEv{kind: "note", text: "update: the game started while the question was open: asked again when it closes"})
					closeWith("later", gameStartWords)
				}
				continue
			case wmAppFinish:
				if !quitting {
					quitting = true
					procDestroyWindow.Call(uintptr(hw))
				}
				continue
			case wmAppClose:
				switch {
				case quitting, ready:
				case loading:
					stop("the window was closed")
				default:
					later("the window was closed")
				}
				continue
			case wmInput:
				if m.wParam&0xFF == 0 {
					dev, reps := rawReport(m.lParam, &pad.raw)
					now := time.Now()
					for _, rep := range reps {
						pad.ps.report(dev, rep, now)
					}
				}
				procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
				continue
			case wmKeyDown, wmSysKeyDown:
				switch m.wParam {
				case vkReturn, vkEscape, vkN:
					boxKey(&down, wmKeyDown, m.wParam, quitting)
					continue
				case vkF1:
					switch {
					case ready:
						b.send(updEv{kind: "say", text: startingWords})
					case loading:
						b.send(updEv{kind: "say", text: fmt.Sprintf("Downloading, %d percent. Escape stops it.", pct.Load())})
					default:
						b.send(updEv{kind: "say", text: ask})
					}
					continue
				}
			case wmKeyUp:
				if m.wParam == vkReturn || m.wParam == vkEscape || m.wParam == vkN {
					if boxKey(&down, wmKeyUp, m.wParam, quitting) {
						switch {
						case ready:
							b.send(updEv{kind: "say", text: startingWords})
						case loading && m.wParam == vkEscape:
							stop("Escape")
						case loading:
							b.send(updEv{kind: "say", text: fmt.Sprintf("Still downloading, %d percent.", pct.Load())})
						case m.wParam == vkReturn:
							start("Enter")
						case m.wParam == vkEscape:
							later("Escape")
						default:
							never()
						}
					}
					continue
				}
			}
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	if cancel != nil {
		cancel()
	}
}

const wmSysKeyDown = 0x0104

// ---------------------------------------------------------------- the download (no window: tested in update_test.go)

// fetchUpdate: the release's .sig, then its zip (one already there is used
// again when its signature checks), checked on a handle nobody can change.
// exe and args: what to start, normally the installed updater in the game's
// folder with -update -zip <the zip> -game <game> (it checks the zip again
// itself, on its own locked handle). Without an updater, the zip is
// unpacked into dir\unpacked and its own installer is started, but only
// where the game's folder needs no Windows permission; otherwise the player
// is told to run it. When exe is "", words is what to tell the player and
// how is "failed" or "stopped".
func fetchUpdate(ctx context.Context, rel release, dir, game string, say, note func(string), pct func(int64)) (exe string, args []string, words, how string, err error) {
	how = "failed"
	stopped := func() bool { return ctx.Err() != nil } // the player stopped it
	broke := brokeWords
	if rel.test {
		broke = testRefusedWords // never "asked again": the test zip is gone
	}
	if rel.zipSize > maxUpdateBytes {
		return "", nil, tooBigWords, how, errUpdateTooBig
	}
	if err = os.MkdirAll(dir, 0o755); err != nil {
		return "", nil, broke("the update folder can't be made"), how, err
	}
	zpath := filepath.Join(dir, zipName(rel.version))
	var sig []byte
	if rel.test {
		// -updatetest: the .sig was copied in beside the zip (update.go)
		if sig, err = os.ReadFile(zpath + ".sig"); err == nil && (len(sig) == 0 || len(sig) > maxSigBytes) {
			err = fmt.Errorf("%d bytes", len(sig))
		}
		if err != nil {
			return "", nil, broke("its signature file can't be read"), how, fmt.Errorf("the .sig: %w", err)
		}
	} else {
		if sig, err = fetchSmall(ctx, rel.sigURL, maxSigBytes); err != nil {
			if stopped() {
				return "", nil, stoppedWords, "stopped", err
			}
			return "", nil, brokeWords("GitHub couldn't be reached"), how, fmt.Errorf("the .sig: %w", err)
		}
		os.WriteFile(zpath+".sig", sig, 0o644) // kept beside the zip, for the curious
	}
	var (
		f  *os.File
		zr *zip.Reader
	)
	if fi, serr := os.Stat(zpath); serr == nil && fi.Size() == rel.zipSize {
		say(checkingWords)
		if f, zr, err = openChecked(zpath, rel.version, sig, rel.test); err != nil {
			note("the zip downloaded before doesn't check (" + err.Error() + "): downloading it again")
		} else {
			note("the zip downloaded before checks: used again")
		}
	}
	if zr == nil && rel.test {
		// -updatetest never downloads: a test zip that doesn't check is refused
		os.Remove(zpath)
		os.Remove(zpath + ".sig")
		if err == nil {
			err = fmt.Errorf("the test zip isn't in %s at %d bytes", dir, rel.zipSize)
		}
		if errors.Is(err, updsig.ErrBadSig) || errors.Is(err, updsig.ErrNoKey) {
			return "", nil, broke("it failed its safety check against the test key, so it was deleted"), how, err
		}
		return "", nil, broke("the test zip couldn't be read"), how, err
	}
	if zr == nil {
		os.Remove(zpath)
		say(startWords(rel.version, rel.zipSize))
		next := int64(25)
		err = download(ctx, rel.zipURL, zpath, rel.zipSize, func(got int64) {
			p := got * 100 / rel.zipSize
			pct(p)
			for next < 100 && p >= next {
				say(fmt.Sprintf("Downloading, %d percent.", next))
				next += 25
			}
		})
		switch {
		case err == nil:
			note(fmt.Sprintf("downloaded %s (%d bytes)", zpath, rel.zipSize))
		case stopped():
			return "", nil, stoppedWords, "stopped", err
		case errors.Is(err, errUpdateTooBig):
			return "", nil, tooBigWords, how, err
		case errors.Is(err, errStalled):
			return "", nil, brokeWords("no data came for a minute"), how, err
		default:
			return "", nil, brokeWords("the connection failed"), how, err
		}
		say("Downloaded. Checking it.")
		if f, zr, err = openChecked(zpath, rel.version, sig, rel.test); err != nil {
			os.Remove(zpath)
			os.Remove(zpath + ".sig")
			if errors.Is(err, updsig.ErrBadSig) || errors.Is(err, updsig.ErrNoKey) {
				return "", nil, badSigWords, how, err
			}
			return "", nil, brokeWords("the download couldn't be read"), how, err
		}
	}
	defer f.Close()
	testArg := []string{}
	if rel.test {
		note("the signature checks against the helper's update-test key")
		testArg = []string{"-updatetest"} // the installer takes only a test-signed zip, and only with this
	} else {
		note("the signature checks against the helper's key")
	}
	if stopped() {
		return "", nil, stoppedWords, "stopped", ctx.Err()
	}
	upd := filepath.Join(game, "WitcherAccessSpeech", updaterExe)
	if exists(upd) {
		note("the installed updater installs it: " + upd)
		return upd, append([]string{"-update", "-zip", zpath, "-game", game}, testArg...), "", "", nil
	}
	note("no updater in the game's folder (" + upd + "): unpacking the zip for its own installer")
	un := filepath.Join(dir, unpackedDir)
	os.RemoveAll(un)
	if err = os.MkdirAll(un, 0o755); err == nil {
		_, err = updsig.Unzip(zr, un, "", stopped)
	}
	if err == nil && stopped() {
		err = ctx.Err()
	}
	if err != nil {
		os.RemoveAll(un)
		if stopped() || errors.Is(err, updsig.ErrStopped) {
			return "", nil, stoppedWords, "stopped", err
		}
		return "", nil, broke("the download couldn't be unpacked"), how, err
	}
	exe = findInstaller(un)
	if exe == "" {
		return "", nil, broke("there's no installer in it"), how, errors.New("no " + installerExe + " in " + un)
	}
	if game == "" || !canWrite(game) {
		note("the game's folder needs Windows' permission: the player runs " + exe)
		return "", nil, byHandWords(filepath.Dir(exe)), how, errors.New("no installed updater, and the game's folder needs Windows' permission")
	}
	note("unpacked; the installer is " + exe)
	return exe, append([]string{"-update", "-game", game}, testArg...), "", "", nil
}

// openChecked: the zip, opened so nobody can change it, and checked against
// its .sig (with test, against the update-test key and statement, and
// nothing else); the zip is read from the same handle
func openChecked(zpath, v string, sig []byte, test bool) (*os.File, *zip.Reader, error) {
	f, err := updsig.OpenLocked(zpath)
	if err != nil {
		return nil, nil, err
	}
	key := publicKey()
	if test {
		key = testPublicKey()
	}
	zr, err := updsig.CheckFor(test, f, v, sig, key)
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, zr, nil
}

// findInstaller: the installer in the unpacked zip, at its top or in its
// one folder
func findInstaller(un string) string {
	if p := filepath.Join(un, installerExe); exists(p) {
		return p
	}
	es, err := os.ReadDir(un)
	if err != nil || len(es) != 1 || !es[0].IsDir() {
		return ""
	}
	if p := filepath.Join(un, es[0].Name(), installerExe); exists(p) {
		return p
	}
	return ""
}

// writeOffFile: noupdatecheck.txt in the first of dirs it can be written in
func writeOffFile(dirs []string) (string, error) {
	var last error = errors.New("no folder to write it in")
	for _, d := range dirs {
		if d == "" {
			continue
		}
		p := filepath.Join(d, noUpdateFile)
		body := "Witcher Access doesn't check for updates while this file is here. Delete it to have them again.\r\n"
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			last = err
			continue
		}
		return p, nil
	}
	return "", last
}

// offWhere: the folder noupdatecheck.txt went in, in words
func offWhere(dir string) string {
	if strings.EqualFold(filepath.Clean(dir), filepath.Clean(exeDir())) && exists(filepath.Join(filepath.Dir(dir), "bin", "x64_dx12", gameExe)) {
		return "the WitcherAccessSpeech folder in the game's folder"
	}
	if docs, err := windows.KnownFolderPath(windows.FOLDERID_Documents, 0); err == nil &&
		strings.EqualFold(filepath.Clean(dir), filepath.Join(docs, "The Witcher 3", "WitcherAccessSpeech")) {
		return "your Documents folder, in The Witcher 3, in WitcherAccessSpeech"
	}
	return spokenFolder(dir)
}

// ---------------------------------------------------------------- the main loop's side

// boxClosed: the question closed (how: "later", "never", "stopped",
// "failed"). N: no more questions in this run. A -updatetest zip that
// failed was refused and deleted: no more questions either, until the
// helper is started with -updatetest again (nothing is written to a file).
func (u *updater) boxClosed(how string) {
	if how == "never" || how == "failed" && u.rel != nil && u.rel.test {
		u.off = true
	}
}

// updTick: every loop. Opens the question once the game has closed, says
// what the box asks, and starts the installer: true = it has started and
// the helper must close now.
func (a *app) updTick(now time.Time) bool {
	u := a.upd
	if a.updSay != "" && !now.Before(a.updSayAt) {
		a.sp.addLine(a.updSay, 1, false, true)
		a.updSay = ""
	}
	if u.askDue(now) && !theBox.running.Load() && a.repWait == nil {
		u.asked = true
		exe, ok := a.updGame, a.updGame != ""
		if !ok {
			exe, ok = gameExePath(a.cfg)
		}
		root, err := updateRoot()
		switch {
		case !ok:
			a.sp.note("update: the game has closed, but its folder isn't known (" + exe + "): not asked")
		case err != nil:
			a.sp.note("update: the game has closed, but there's no folder for updates: " + err.Error() + ": not asked")
		default:
			a.updDir = gameDirOf(exe)
			a.sp.note("update: the game has closed: asking about " + u.rel.version + " (game folder " + a.updDir + ")")
			theUpd.open(updReq{rel: *u.rel, dir: filepath.Join(root, u.rel.version), game: a.updDir, offDirs: u.dirs})
		}
	}
	for {
		var e updEv
		select {
		case e = <-theUpd.ev:
		default:
			return false
		}
		a.voiceCheck()
		own := !a.sp.v.reader()
		switch e.kind {
		case "note":
			a.sp.note(e.text)
		case "say":
			a.sp.addLine(e.text, 1, true, false)
		case "queue":
			a.sp.addLine(e.text, 1, false, false)
		case "front":
			a.sp.note(fmt.Sprintf("update: the question is open; it has the keyboard: %v; a screen reader: %v", e.ok, !own))
			ask := askWords(u.rel.version)
			switch {
			case !e.ok:
				a.sp.addLine(notFrontWords, 1, true, false)
				a.sp.addLine(ask, 1, false, true)
			case e.how == "again":
				a.sp.addLine(ask, 1, true, true)
			case own:
				a.sp.addLine(ask, 1, true, true)
			default:
				// after the screen reader's own words for the window
				a.updSay, a.updSayAt = ask, now.Add(1500*time.Millisecond)
			}
		case "closed":
			a.updSay = ""
			u.boxClosed(e.how)
			a.sp.note("update: the question is closed (" + e.how + ")")
			if e.text != "" {
				a.sp.addLine(e.text, 1, true, true)
			}
		case "install":
			a.updSay = ""
			if gamePid() != 0 {
				// the player started the game again during the download: the
				// zip is kept, checked again and used when the game closes
				a.sp.note("update: ready, but the game is running: it installs when the game closes")
				theUpd.finish()
				a.sp.addLine(gameOnWords, 1, true, true)
				continue
			}
			a.sp.addLine(installingWords, 1, true, true)
			// the words said before the helper goes (8 s at most)
			for end := time.Now().Add(8 * time.Second); time.Now().Before(end) && (a.sp.busy() || len(a.sp.queue) > 0); {
				time.Sleep(50 * time.Millisecond)
				a.sp.next()
			}
			if err := startInstaller(e.text, e.args); err != nil {
				a.sp.note("update: the installer didn't start: " + err.Error())
				a.sp.addLine(noInstallerWords, 1, true, true)
				theUpd.finish()
				continue
			}
			a.sp.note("update: started " + e.text + " " + strings.Join(e.args, " ") + "; the helper closes")
			return true
		}
	}
}
