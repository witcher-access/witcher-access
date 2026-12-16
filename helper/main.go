// Witcher Access Speech
//
// Watches The Witcher 3's scriptslog.txt and speaks every line the mod
// writes on the WASpeech channels. Uses NVDA or JAWS when one is running,
// otherwise the Windows voice (SAPI).
//
// What the mod can write (LogChannel('<channel>', text) writes "[<channel>] text"):
//
//	[WASpeech] text    -> level 1 (what the player asked for): speak now,
//	                      cutting off whatever is being said
//	[WASpeechQ] text   -> level 1, after the current speech (queued)
//	[WASpeechE] text   -> level 2 (an event): cuts off level 2 and 3; waits
//	                      behind level 1
//	[WASpeechG] text   -> level 3 (guidance): cuts off only level 3; behind
//	                      anything else it waits (only the newest), and is
//	                      dropped after waiting 2 seconds
//	[WASpeechI] text   -> (994) the step's instruction, a lesson line (lesson.go)
//	[WASpeechL] text   -> (994) any other lesson line, kept in order
//	[WALnPass] id	  -> (994) the step has passed: a cut line isn't said again
//	[WASpeechC] text   -> (0.4) level 1: drops what is waiting (levels 1 and
//	                      3; waiting events stay) without cutting off what is
//	                      being said, then says text after it. With no text,
//	                      only drops what is waiting
//	[WASpeechH] older  -> (0.4) the speech history: "older" (the first press
//	                      says the newest line, then each press one further
//	                      back), "newer", or "last" (the newest again)
//	[WAPointer] x y    -> (0.4, a trial, pointer=on only) moves the Windows
//	                      pointer to x y: fractions, 0 to 1, of the game
//	                      window's width and height from its top left
//
// Settings (optional) in WitcherAccessSpeech.ini next to the exe:
//
//	voice=auto        auto | windows   (windows = always use the Windows voice)
//	rate=0            Windows voice speed, -10 to 10
//	volume=100        Windows voice volume, 0 to 100
//	log=              full path to scriptslog.txt (blank = find it automatically)
//	keeplogs=20       how many game sessions' logs to keep in the logs folder
//	                  next to the exe (0 = keep none). Where the helper can't
//	                  write there (Program Files): in WitcherAccessSpeech beside
//	                  the game's log, in Documents, The Witcher 3
//	gamestart=on      (0.4) "The Witcher 3 is starting" when the game starts
//	history=10        (0.4) how many lines the speech history keeps (0 = off)
//	historykey=F11    (0.4) the history's own key while the game is in front:
//	                  older lines; with Shift, newer. F1 to F24, Pause,
//	                  ScrollLock, or off. The key still reaches the game too
//	speechrules=on    (1.0) words in capitals, left-over markup and "2/5" are
//	                  said as they should be (words.go)
//	pronunciation=on  (1.0) read pronunciation.txt next to the exe, if there
//	                  is one: "Quen = Kwen", one word per line
//	pointer=off       (0.4) the pointer trial (P104): on lets [WAPointer] move
//	                  the Windows pointer while the game is in front
//	game=             (0.5) the game's folder or its witcher3.exe, for
//	                  -startgame (blank = the folder above the helper's)
//
// Version 0.2 (28 October 2026): the game starts scriptslog.txt afresh each
// time it runs, so the helper copies every session's log, byte for byte, to
// logs\scriptslog <date> <time>.txt next to the exe and keeps the last 20.
// Restarting the helper during a game carries on the same copy.
//
// Version 0.3 (3 November 2026): the speech queue (nav review B9). With the
// Windows voice the helper keeps its own queue and asks the voice when a line
// has finished; with NVDA or JAWS the end of a line is estimated from its
// length. What it held back or dropped goes to speechqueue.txt next to the exe.
//
// Version 0.4 (12 November 2026): "The Witcher 3 is starting. This takes a
// minute." as the game starts (island review P1): when witcher3.exe appears,
// or, failing that, when its log restarts. The speech history (P22): the last
// 10 lines of levels 1 and 2, on the mod's [WASpeechH] lines and the
// helper's own key. [WASpeechC], clear what's waiting without cutting off
// (nav review B9). speechqueue.txt also gets every line as it starts ("say
// L1: ..."), with its time. The pointer trial (P104), off by default.
// "-selftest" checks the queue and the history with a pretend voice.
//
// Version 0.5 (23 November 2026, S2 build 522): one copy only (a named
// mutex, Local\WitcherAccessSpeech): a second copy says nothing and closes.
// "-startgame" starts witcher3.exe -debugscripts, then carries on as the
// helper (what the start shortcut runs); a second copy started with it only
// starts the game. speechqueue.txt says whether the game that runs is the
// one the helper started, or one Steam started again.
//
// Build 598: updates (update.go, online.go, updatewin.go). The hidden flag
// "-updatetest <path to Witcher-Access-X.Y.zip>" (for the maintainer only,
// never shown to players; tools/release/RELEASING.md, "Testing an update on
// your own PC") takes that zip and its .sig as release X.Y instead of asking
// GitHub: no check, no download; the rest is the normal path, the signature
// checked with the built-in update-test key (only), and the installer told
// -updatetest.
package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unsafe"

	ole "github.com/go-ole/go-ole"
	"golang.org/x/sys/windows"
)

// version: see version.go (made from tools/release/VERSION)

type config struct {
	voice     string
	rate      int
	volume    int
	log       string
	keep      int
	gameStart bool
	history   int
	histKey   int
	histName  string
	pointer   bool
	rules     bool
	pron      bool
	game      string
}

var setTitle = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetConsoleTitleW")

func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(exe)
}

// ---------------------------------------------------------------- config

func defaultConfig() config {
	return config{voice: "auto", rate: 0, volume: 100, keep: 20,
		gameStart: true, history: 10, histKey: 0x7A, histName: "F11",
		rules: true, pron: true}
}

func loadConfig() config {
	cfg := defaultConfig()
	if f, err := os.Open(filepath.Join(exeDir(), "WitcherAccessSpeech.ini")); err == nil {
		parseConfig(f, &cfg, os.Stdout)
		f.Close()
	}
	for _, a := range os.Args[1:] {
		switch strings.ToLower(a) {
		case "-windows", "--windows", "/windows":
			cfg.voice = "windows"
		}
	}
	return cfg
}

func parseConfig(r io.Reader, cfg *config, con io.Writer) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == ';' || line[0] == '#' || line[0] == '[' {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		switch k {
		case "voice":
			cfg.voice = strings.ToLower(v)
		case "rate":
			if n, err := strconv.Atoi(v); err == nil {
				cfg.rate = clamp(n, -10, 10)
			}
		case "volume":
			if n, err := strconv.Atoi(v); err == nil {
				cfg.volume = clamp(n, 0, 100)
			}
		case "log":
			cfg.log = v
		case "keeplogs":
			if n, err := strconv.Atoi(v); err == nil {
				cfg.keep = clamp(n, 0, 1000)
			}
		case "gamestart":
			if b, ok := onOff(v); ok {
				cfg.gameStart = b
			}
		case "history":
			if n, err := strconv.Atoi(v); err == nil {
				cfg.history = clamp(n, 0, 100)
			}
		case "historykey":
			if vk, ok := parseKey(v); ok {
				cfg.histKey, cfg.histName = vk, v
			} else {
				fmt.Fprintln(con, "Note: historykey="+v+" isn't a key the helper knows (F1 to F24, Pause, ScrollLock or off); the history's own key is off.")
				cfg.histKey, cfg.histName = 0, ""
			}
		case "pointer":
			if b, ok := onOff(v); ok {
				cfg.pointer = b
			}
		case "speechrules":
			if b, ok := onOff(v); ok {
				cfg.rules = b
			}
		case "pronunciation":
			if b, ok := onOff(v); ok {
				cfg.pron = b
			}
		case "game":
			cfg.game = strings.Trim(v, `"`)
		}
	}
}

func onOff(v string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "on", "yes", "true", "1":
		return true, true
	case "off", "no", "false", "0":
		return false, true
	}
	return false, false
}

func clamp(n, lo, hi int) int {
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}

func findLog(cfg config) string {
	if cfg.log != "" {
		return cfg.log
	}
	docs, err := windows.KnownFolderPath(windows.FOLDERID_Documents, 0)
	if err != nil {
		docs = filepath.Join(os.Getenv("USERPROFILE"), "Documents")
	}
	return filepath.Join(docs, "The Witcher 3", "scriptslog.txt")
}

// ---------------------------------------------------------------- session copies

// copier keeps a byte-for-byte copy of the current game session's log.
type copier struct {
	dir  string
	keep int
	f    *os.File
	name string
	at   int64 // how much of scriptslog.txt the copy holds
}

const copyPrefix = "scriptslog "

// sameSession: is the copy at path the start of the log at logPath?
// Compares the copy's first and last 4 KB with the log at the same places.
func sameSession(path, logPath string) (int64, bool) {
	ci, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	li, err := os.Stat(logPath)
	if err != nil || ci.Size() == 0 || ci.Size() > li.Size() {
		return 0, false
	}
	c, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer c.Close()
	l, err := os.Open(logPath)
	if err != nil {
		return 0, false
	}
	defer l.Close()
	n := ci.Size()
	chunk := int64(4096)
	if chunk > n {
		chunk = n
	}
	for _, at := range []int64{0, n - chunk} {
		a := make([]byte, chunk)
		b := make([]byte, chunk)
		if _, err := c.ReadAt(a, at); err != nil {
			return 0, false
		}
		if _, err := l.ReadAt(b, at); err != nil {
			return 0, false
		}
		if !bytes.Equal(a, b) {
			return 0, false
		}
	}
	return n, true
}

func (c *copier) copies() []string {
	m, _ := filepath.Glob(filepath.Join(c.dir, copyPrefix+"*.txt"))
	sort.Strings(m) // names are dates and times, so oldest first
	return m
}

func (c *copier) close() {
	if c.f != nil {
		c.f.Close()
		c.f = nil
	}
}

// start begins (or, when the helper restarts mid-game, carries on) the copy
// of the log at logPath. It returns how much of the log is already copied.
func (c *copier) start(logPath string, resume bool) int64 {
	c.close()
	if c.keep <= 0 {
		return 0
	}
	if err := os.MkdirAll(c.dir, 0755); err != nil {
		fmt.Println("Can't make the logs folder:", err)
		return 0
	}
	if resume {
		if m := c.copies(); len(m) > 0 {
			last := m[len(m)-1]
			if n, ok := sameSession(last, logPath); ok {
				if f, err := os.OpenFile(last, os.O_WRONLY|os.O_APPEND, 0644); err == nil {
					c.f, c.name, c.at = f, last, n
					fmt.Println("Carrying on this session's log copy:", filepath.Base(last))
					return n
				}
			}
		}
	}
	name := filepath.Join(c.dir, copyPrefix+time.Now().Format("2006-01-02 15-04-05")+".txt")
	for i := 2; ; i++ {
		if _, err := os.Stat(name); os.IsNotExist(err) {
			break
		}
		name = filepath.Join(c.dir, fmt.Sprintf("%s%s %d.txt", copyPrefix, time.Now().Format("2006-01-02 15-04-05"), i))
	}
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		fmt.Println("Can't save this session's log:", err)
		return 0
	}
	c.f, c.name, c.at = f, name, 0
	fmt.Println("Saving this session's log to:", name)
	// keep the newest c.keep copies
	m := c.copies()
	for len(m) > c.keep {
		if m[0] != name {
			os.Remove(m[0])
		}
		m = m[1:]
	}
	return 0
}

// catchUp copies the log from c.at up to upto (used when the helper starts
// part way through a game: the earlier lines are copied but not spoken).
func (c *copier) catchUp(logPath string, upto int64) {
	if c.f == nil || upto <= c.at {
		return
	}
	l, err := os.Open(logPath)
	if err != nil {
		return
	}
	defer l.Close()
	l.Seek(c.at, io.SeekStart)
	n, _ := io.CopyN(c.f, l, upto-c.at)
	c.at += n
}

func (c *copier) write(b []byte) {
	if c.f == nil || len(b) == 0 {
		return
	}
	if _, err := c.f.Write(b); err != nil {
		fmt.Println("Can't write the log copy:", err)
		c.close()
		return
	}
	c.at += int64(len(b))
}

func canWrite(dir string) bool {
	f, err := os.CreateTemp(dir, "wa-write-*.tmp")
	if err != nil {
		return false
	}
	f.Close()
	os.Remove(f.Name())
	return true
}

// outDir: where the helper writes its logs. Its own folder, or, where it
// can't write there (the game in Program Files), one beside the game's log.
func outDir(own, gameDocs string) string {
	if canWrite(own) {
		return own
	}
	other := filepath.Join(gameDocs, "WitcherAccessSpeech")
	if os.MkdirAll(other, 0755) == nil && canWrite(other) {
		return other
	}
	return own
}

// ---------------------------------------------------------------- the game starting (P1)

const startLine = "The Witcher 3 is starting. This takes a minute."

// starter decides when to say that the game is starting: when witcher3.exe
// appears (not when it was already running as the helper started), or when
// the game's log restarts, unless witcher3.exe was seen appearing in the 3
// minutes before (the log restarts a little after the game starts).
type starter struct {
	known   bool // the first look at the running programs is done
	running bool
	procAt  time.Time // when witcher3.exe was last seen appearing
}

// process: is the game running now? true = say it's starting
func (st *starter) process(running bool, now time.Time) bool {
	if !st.known {
		st.known, st.running = true, running
		return false
	}
	was := st.running
	st.running = running
	if running && !was {
		st.procAt = now
		return true
	}
	return false
}

// logRestarted: the game began a fresh log. true = say it's starting
func (st *starter) logRestarted(now time.Time) bool {
	return st.procAt.IsZero() || now.Sub(st.procAt) >= 3*time.Minute
}

// ---------------------------------------------------------------- the lines

// splitter cuts what's read from the log into whole lines, keeping an
// unfinished last line for next time
type splitter struct {
	partial string
}

func (p *splitter) push(data string) []string {
	lines := strings.Split(p.partial+data, "\n")
	p.partial = lines[len(lines)-1]
	out := lines[:len(lines)-1]
	for i, l := range out {
		out[i] = strings.TrimRight(l, "\r")
	}
	return out
}

func (p *splitter) reset() { p.partial = "" }

// app hands each line of the log to the speech queue, the history or the
// pointer
type app struct {
	sp      *speaker
	cfg     config
	con     io.Writer
	lastWho string

	gameWindow  func() (windows.HWND, bool)
	movePointer func(windows.HWND, float64, float64) (int32, int32, bool)
	pointerSaid bool

	// report a problem (566, report.go and reportwin.go)
	logPath   string
	notesPath string
	repWait   *reportReq // the box waits until the mod's words are said
	repWaitAt time.Time
	repSay    string // said once the keyboard is back with the game
	repSayAt  time.Time
	repPad    bool // the box's player used a controller last
	repKeep   bool // repSay goes into the speech history (575: the reference code)

	upd *updater // the update notice (575, online.go; 598: GitHub)

	// the update question when the game closes (598, updatewin.go)
	updSay   string // said once a screen reader has said the box's title
	updSayAt time.Time
	updGame  string  // the game's witcher3.exe, as last seen running
	updDir   string  // the game's folder, for the installer
	gameEnd  gameEnd // 598: how the game ended (its exit code), for speechqueue.txt

	ad *adRunner // audio description of cutscenes (572, ad.go)

	cue *cuePlayer // 591: a cue heard in the mod's settings (cue.go)

	cast *caster // 992: the characters' recorded voices (cast.go)
}

// tagged: the text after "[tag] " (or nothing, for a bare "[tag]")
func tagged(line, tag string) (string, bool) {
	if line == tag {
		return "", true
	}
	if strings.HasPrefix(line, tag+" ") {
		return line[len(tag)+1:], true
	}
	return "", false
}

func (a *app) handle(line string) {
	if a.castLine(line) { // 992: [WACast] and [WACastVol]
		return
	}
	// 992: a [WACast] mark is for the next speech line, if it is [WASpeech]
	// or [WASpeechQ]; another speech line drops it (other scripts' lines
	// between are left alone; an old mark goes by castMarkAge)
	var clip *castClip
	if a.cast != nil {
		_, cut := tagged(line, "[WASpeech]")
		_, queued := tagged(line, "[WASpeechQ]")
		_, instr := tagged(line, "[WASpeechI]")
		_, les := tagged(line, "[WASpeechL]")
		if cut || queued || instr || les {
			clip = a.cast.take()
		} else if strings.HasPrefix(line, "[WASpeech") {
			a.cast.drop()
		}
	}
	var text string
	interrupt := true
	lvl := 1
	if t, ok := tagged(line, "[WASpeech]"); ok {
		text = t
	} else if t, ok := tagged(line, "[WASpeechQ]"); ok {
		text = t
		interrupt = false
	} else if t, ok := tagged(line, "[WASpeechE]"); ok {
		text = t
		lvl = 2
	} else if t, ok := tagged(line, "[WASpeechG]"); ok {
		text = t
		lvl = 3
	} else if t, ok := tagged(line, "[WASpeechI]"); ok {
		// 994: the step's instruction, a lesson line (lesson.go, ruling 60)
		a.voiceCheck()
		fmt.Fprintln(a.con, "> lesson, instruction:", t)
		a.sp.addLesson(t, true, clip)
		return
	} else if t, ok := tagged(line, "[WASpeechL]"); ok {
		a.voiceCheck()
		fmt.Fprintln(a.con, "> lesson:", t)
		a.sp.addLesson(t, false, clip)
		return
	} else if t, ok := tagged(line, "[WALnPass]"); ok {
		a.sp.lessonPass(t)
		return
	} else if t, ok := tagged(line, "[WASpeechC]"); ok {
		a.voiceCheck()
		fmt.Fprintln(a.con, "> clear,", t)
		a.sp.clearWaiting()
		a.sp.cutClip() // 993: a clip playing is cut too (ruling 44); the spoken voice is not
		a.sp.add(t, 1, false)
		return
	} else if t, ok := tagged(line, "[WASpeechH]"); ok {
		a.voiceCheck()
		a.sp.history(t)
		return
	} else if t, ok := tagged(line, "[WAPointer]"); ok {
		a.pointer(t)
		return
	} else if t, ok := tagged(line, "[WAReport]"); ok {
		a.report(t)
		return
	} else if strings.HasPrefix(line, "[WAAD") {
		a.adLine(line)
		return
	} else if t, ok := tagged(line, "[WACueHear]"); ok {
		a.cueHear(t)
		return
	} else if t, ok := tagged(line, "[WAVoice]"); ok {
		a.voiceTune(t) // 591: the Screen reader rows (voicetune.go)
		return
	} else {
		return
	}
	a.voiceCheck()
	fmt.Fprintln(a.con, ">", lvl, text)
	a.sp.addCast(text, lvl, interrupt, clip) // 992: clip nil: spoken, as add
	if a.cast != nil {
		if w := a.cast.told(); w != "" {
			a.sp.add(w, 1, false) // the voices missing, once a run
		}
	}
	if a.upd != nil {
		a.upd.menuSpoke(text, time.Now())
	}
}

// adLine: audio description's lines (572, ad.go); its record lines
// ([WAAD] ...) are left alone
func (a *app) adLine(line string) {
	if a.ad == nil {
		return
	}
	for _, c := range []struct{ tag, kind string }{
		{"[WAADPlay]", "play"}, {"[WAADStop]", "stop"}, {"[WAADHold]", "hold"}, {"[WAADGo]", "go"},
		{"[WAADFilm]", "film"}, {"[WAADFilmEnd]", "filmend"}, // 573
		{"[WAADVol]", "vol"}, // 591: the clips' volume, per cent
	} {
		if t, ok := tagged(line, c.tag); ok {
			a.ad.send(c.kind, t)
			return
		}
	}
}

func (a *app) voiceCheck() {
	if w := a.sp.v.which(); w != a.lastWho {
		fmt.Fprintln(a.con, "Now speaking with:", w)
		a.lastWho = w
	}
}

// pointer: the trial (P104). Only with pointer=on, and only while the game
// is in front.
func (a *app) pointer(arg string) {
	if !a.cfg.pointer {
		if !a.pointerSaid {
			a.sp.note("pointer lines ignored: pointer=off in the ini")
			a.pointerSaid = true
		}
		return
	}
	fx, fy, ok := parsePointer(arg)
	if !ok {
		a.sp.note("pointer: can't read \"" + arg + "\" (two numbers, 0 to 1)")
		return
	}
	h, game := a.gameWindow()
	if !game {
		a.sp.noteFile(fmt.Sprintf("pointer %.3f %.3f: the game isn't in front, not moved", fx, fy))
		return
	}
	x, y, ok := a.movePointer(h, fx, fy)
	a.sp.noteFile(fmt.Sprintf("pointer %.3f %.3f: to %d,%d on the screen, %v", fx, fy, x, y, ok))
}

// ---------------------------------------------------------------- main

func main() {
	if hasArg("selftest") {
		os.Exit(selfTest(os.Stdout))
	}

	// one copy only (0.5): a second copy says nothing; with -startgame it
	// starts the game (if it isn't running) and closes
	wantGame := hasArg("startgame")
	first, lockErr := firstCopy()
	if !first {
		fmt.Println("Witcher Access Speech is already running; this copy closes.")
		if wantGame && gamePid() == 0 {
			if exe, ok := gameExePath(loadConfig()); ok {
				if _, err := startGame(exe); err != nil {
					fmt.Println("The game didn't start:", err)
				}
			} else {
				fmt.Println("Can't find the game at", exe)
			}
		}
		return
	}

	runtime.LockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED); err != nil {
		ole.CoInitialize(0)
	}
	defer ole.CoUninitialize()

	cfg := loadConfig()
	v := newRealVoice(cfg)
	logPath := findLog(cfg)

	setTitle.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Witcher Access Speech"))))
	fmt.Println("Witcher Access Speech", version)
	fmt.Println("Watching:", logPath)
	who := v.which()
	fmt.Println("Speaking with:", who)
	fmt.Println("Leave this window open while you play. Close it to stop.")
	out := outDir(exeDir(), filepath.Dir(logPath))
	if out != exeDir() {
		fmt.Println("Windows doesn't let the helper write in its own folder. Its logs go to:", out)
	}
	var notes io.Writer
	if f, err := os.OpenFile(filepath.Join(out, "speechqueue.txt"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644); err == nil {
		notes = f
		defer f.Close()
	}
	sp := newSpeaker(v, os.Stdout, notes, cfg.history)
	sp.words = &saying{rules: cfg.rules}
	if cfg.pron {
		if f, err := os.Open(filepath.Join(exeDir(), "pronunciation.txt")); err == nil {
			sp.words.list = readList(f)
			f.Close()
			fmt.Println("Pronunciation list:", len(sp.words.list), "words.")
		}
	}
	if cfg.history > 0 {
		if cfg.histKey != 0 {
			fmt.Println("Speech history: the last", cfg.history, "lines;", cfg.histName, "in the game for older lines, Shift and", cfg.histName, "for newer.")
		} else {
			fmt.Println("Speech history: the last", cfg.history, "lines, on the mod's history key.")
		}
	}
	sp.add("Witcher Access speech "+version+" ready, using "+who, 1, true)

	fr := &front{}
	a := &app{sp: sp, cfg: cfg, con: os.Stdout, lastWho: who,
		gameWindow: fr.gameWindow, movePointer: movePointer, logPath: logPath,
		upd: &updater{dirs: []string{exeDir(), out}, api: releasesAPI}}
	if notes != nil {
		a.notesPath = filepath.Join(out, "speechqueue.txt")
	}
	// 598: the files an update moved aside because they were in use
	if gone, err := cleanAside(exeDir()); len(gone) > 0 || err != nil {
		if len(gone) > 0 {
			sp.noteFile("update: removed what the last update moved aside: " + strings.Join(gone, ", "))
		}
		if err != nil {
			sp.noteFile("update: not all of what the last update moved aside could be removed: " + err.Error())
		}
	}
	// 598: the update folder's older versions, and this one once installed
	if root, err := updateRoot(); err == nil {
		gone, err := cleanUpdates(root, version)
		if len(gone) > 0 {
			sp.noteFile("update: removed from " + root + ": " + strings.Join(gone, ", "))
		}
		if err != nil {
			sp.noteFile("update: the update folder couldn't all be tidied: " + err.Error())
		}
		if src := updateTestFlag(os.Args[1:]); src != "" {
			if rel, err := testUpdate(src, root); err != nil {
				sp.noteFile("update test: " + src + " can't be used: " + err.Error())
				sp.add("The update test couldn't start. Its reason is in the speech queue file.", 1, false)
			} else {
				a.upd.test = &rel
				sp.noteFile(fmt.Sprintf("update test: %s (%d bytes) and its .sig copied into %s as release %s; no GitHub check",
					src, rel.zipSize, filepath.Join(root, rel.version), rel.version))
			}
		}
	} else if updateTestFlag(os.Args[1:]) != "" {
		sp.noteFile("update test: no update folder: " + err.Error())
	}
	// audio description of cutscenes (572): its clips in ad\ next to the
	// helper; the game's level found is kept in adlevel.txt while it is lowered
	adDir := filepath.Join(exeDir(), "ad")
	if fi, err := os.Stat(adDir); err != nil || !fi.IsDir() {
		sp.noteFile("ad: no ad folder next to the helper: cutscenes can't be described")
	}
	a.ad = startAD(adDir, filepath.Join(out, "adlevel.txt"))
	// 591: the mod's sounds, heard in its settings (cue.go): cues\ next to the helper
	a.cue = newCuePlayer(&waveOut{}, filepath.Join(exeDir(), "cues"), sp.noteFile)
	// 992: the characters' recorded voices: voices\ next to the helper, their
	// own waveOut, the game's dip through the AD's engine
	a.cast = newCaster(&waveOut{}, a.ad, filepath.Join(exeDir(), "voices"), sp.noteFile)
	sp.cast = a.cast
	// 993: the sound device made ready now, not at the first clip
	if err := waveOutWarm(); err != nil {
		sp.noteFile("cast: the sound device couldn't be opened to make it ready: " + err.Error())
	}
	adSpeak := func(t string) { sp.add(t, 1, false) }
	a.ad.drain(sp.noteFile, adSpeak)
	onConsoleClose(func() {
		a.ad.close(2 * time.Second)
		a.ad.drain(sp.noteFile, nil)
	})
	defer a.ad.close(2 * time.Second)

	st := &starter{}
	var lastLook time.Time
	key := &hotkey{vk: cfg.histKey}
	if cfg.history <= 0 {
		key.vk = 0
	}
	sayStart := func(why string) {
		fmt.Println("The game is starting (" + why + ").")
		sp.add(startLine, 1, false)
	}
	if lockErr != nil {
		sp.note("the one-copy lock couldn't be made: " + lockErr.Error())
	}

	// did the mod load? (1.0, watch.go)
	watch := &modWatch{}
	var lastWatch time.Time
	modsFile := filepath.Join(filepath.Dir(logPath), "mods.settings")
	switchedOff := func() bool {
		data, err := os.ReadFile(modsFile)
		return err == nil && modSwitchedOff(data)
	}
	tellOff := func() {
		if watch.offSaid {
			return
		}
		data, err := os.ReadFile(modsFile)
		switch {
		case err != nil:
		case modSwitchedOff(data):
			watch.offSaid = true
			sp.note("mods.settings has the mod switched off")
			sp.add(saySwitchedOff, 1, false)
		case modPartOff(data):
			// 589: the pictures or the expansions' add-on off, the scripts on
			watch.offSaid = true
			sp.note("mods.settings has part of the mod switched off (pictures or expansions)")
			sp.add(sayPartOff, 1, false)
		}
	}
	tellOff()

	// -startgame (0.5): start the game ourselves
	var ourPid uint32 // the witcher3.exe the helper started
	var startedAt time.Time
	pidSaid := false
	if wantGame {
		if pid := gamePid(); pid != 0 {
			sp.note(fmt.Sprintf("-startgame: the game is already running (process %d)", pid))
		} else if exe, ok := gameExePath(cfg); !ok {
			sp.note("-startgame: no game at " + exe)
			sp.add("Witcher Access can't find the game. Put game= and the game's folder in WitcherAccessSpeech.ini, next to the helper.", 1, false)
		} else if pid, err := startGame(exe); err != nil {
			sp.note("-startgame: " + exe + " didn't start: " + err.Error())
			sp.add("The game didn't start. "+err.Error(), 1, false)
		} else {
			ourPid, startedAt = pid, time.Now()
			sp.note(fmt.Sprintf("-startgame: started %s -debugscripts, process %d", exe, pid))
			st.known, st.running, st.procAt = true, true, startedAt
			watch.helperStarted()
			if cfg.gameStart {
				sayStart("the helper started it")
			}
		}
	}

	var offset int64 = -1 // -1 = first look: skip anything already in the file
	missing := false      // the log wasn't there at the last look
	var lines splitter
	logs := &copier{dir: filepath.Join(out, "logs"), keep: cfg.keep}
	if cfg.keep > 0 {
		fmt.Println("Keeping the last", cfg.keep, "game sessions' logs in:", logs.dir)
	}

	for {
		time.Sleep(50 * time.Millisecond)
		sp.next()
		now := time.Now()
		a.reportTick(now)
		a.ad.drain(sp.noteFile, adSpeak)
		if a.repSay != "" {
			a.upd.hold(now.Add(updAfterBox)) // the box's words, waiting for a screen reader
		}
		a.upd.tick(sp, now)
		if a.updTick(now) {
			return // 598: the installer has started; it needs the helper closed
		}

		// the game starting (P1): a look at the running programs once a second
		if cfg.gameStart && now.Sub(lastLook) >= time.Second {
			lastLook = now
			if running, ok := gameRunning(); ok && st.process(running, now) {
				if !startedAt.IsZero() && now.Sub(startedAt) < time.Minute {
					// already said: the helper started it a moment ago
					sp.noteFile("witcher3.exe appeared again (started again through Steam?)")
				} else {
					sayStart("witcher3.exe appeared")
				}
			}
		}

		// did the mod load?
		if now.Sub(lastWatch) >= time.Second {
			lastWatch = now
			pid := gamePid()
			if watch.process(pid, startFlag, now) {
				tellOff()
			}
			// 598: the update question comes once the game has closed, and
			// closes if the game starts again before it is answered
			a.upd.game(pid != 0, now)
			if pid != 0 && theUpd.running.Load() {
				theUpd.gameStarted()
			}
			if code, ok, ended := a.gameEnd.look(pid); ended {
				switch {
				case !ok:
					sp.note("the game has ended (its exit code couldn't be read)")
				case code == 0:
					sp.note("the game has ended normally (exit code 0)")
				default:
					sp.note(fmt.Sprintf("the game has ended with exit code %d (0x%X): not a normal close", code, code))
				}
			}
			if pid != 0 && a.upd.rel != nil && a.updGame == "" {
				a.updGame = runningGameExe()
			}
			// the update check (575): once, after the game's window is found
			if !a.upd.started && findGameWindow() != 0 {
				a.upd.start(sp.noteFile)
			}
			_, inFront := fr.gameWindow()
			if s := watch.check(now, inFront, switchedOff); s != "" {
				sp.note("the mod didn't load, or the game writes no log: told")
				sp.add(s, 1, false)
			}
		}

		// -startgame: 30 seconds on, is the game the one we started? (S2's
		// tiny test 3: a game Steam starts again may lose -debugscripts)
		if ourPid != 0 && !pidSaid && now.Sub(startedAt) >= 30*time.Second {
			pidSaid = true
			switch pid := gamePid(); {
			case pid == ourPid:
				sp.noteFile(fmt.Sprintf("-startgame: 30 seconds on, the game is the one the helper started (process %d)", pid))
			case pid == 0:
				sp.noteFile("-startgame: 30 seconds on, the game isn't running")
			default:
				sp.noteFile(fmt.Sprintf("-startgame: 30 seconds on, the game is process %d, not the helper's %d: something (Steam?) started it again", pid, ourPid))
			}
		}

		// the history's own key (P22), only while the game is in front
		if key.pressed() {
			if _, game := fr.gameWindow(); game {
				if shiftDown() {
					sp.history("newer")
				} else {
					sp.history("older")
				}
			}
		}

		fi, err := os.Stat(logPath)
		if err != nil {
			if offset != 0 {
				logs.close()
			}
			if os.IsNotExist(err) {
				missing = true
			}
			offset = 0 // file not there yet; read it all once it appears
			lines.reset()
			continue
		}
		restarted := false
		if missing {
			missing = false
			restarted = true // the log appeared
		}
		size := fi.Size()
		if offset < 0 { // the helper has just started
			offset = size
			if size > 0 {
				logs.start(logPath, true)
				logs.catchUp(logPath, size)
				// the mod's lines from before, if any
				if b, err := os.ReadFile(logPath); err == nil && ourPid == 0 {
					for _, l := range strings.Split(string(b), "\n") {
						watch.old(l)
					}
				}
			}
		}
		if size < offset { // game restarted and began a fresh log
			offset = 0
			lines.reset()
			restarted = true
		}
		if restarted {
			watch.session(now)
		}
		if restarted && cfg.gameStart && st.logRestarted(now) {
			sayStart("its log restarted")
		}
		if size == offset {
			continue
		}
		if offset == 0 && (logs.f == nil || logs.at != 0) {
			logs.start(logPath, false) // a new session
		}

		f, err := os.Open(logPath)
		if err != nil {
			continue
		}
		f.Seek(offset, io.SeekStart)
		buf := make([]byte, size-offset)
		n, _ := io.ReadFull(f, buf)
		f.Close()
		offset += int64(n)
		logs.write(buf[:n])

		for _, line := range lines.push(string(buf[:n])) {
			watch.line(line)
			a.handle(line)
		}
	}
}

// ---------------------------------------------------------------- report a problem (566)

// report: a [WAReport] line. "open ..." asks for the box; it opens once the
// mod's words before it are said (a screen reader's own words for the box
// would cut them off).
func (a *app) report(text string) {
	mark, mod, open := parseReportLine(text)
	if !open {
		return
	}
	a.sp.note(fmt.Sprintf("report: the mod asked for the box (mark %d, mod %s)", mark, orUnknown(mod)))
	if a.repWait != nil {
		a.sp.note("report: a box is on its way already")
		return
	}
	if theBox.running.Load() {
		a.sp.note("report: a box is open already: brought to the front")
		theBox.front()
		return
	}
	r := reportReq{mark: mark, mod: mod, voice: a.sp.v.which(), logPath: a.logPath,
		notes: a.notesPath, dir: reportsDir(), pad: reportPad(text)}
	if r.game = runningGameExe(); r.game == "" {
		if exe, ok := gameExePath(a.cfg); ok {
			r.game = exe
		}
	}
	if a.gameWindow != nil {
		if h, game := a.gameWindow(); game {
			r.gameWin = h
		}
	}
	a.repWait, a.repWaitAt = &r, time.Now()
}

// reportTick: every loop. Opens a waiting box, says what the box asks.
func (a *app) reportTick(now time.Time) {
	// the box opens once the mod's words are said (busy() has its own limit
	// for each line); 30 s only if the speech never goes quiet. 566 had 10 s,
	// which cut a long line in sitting 6.
	if a.repWait != nil && ((!a.sp.busy() && len(a.sp.queue) == 0) || now.Sub(a.repWaitAt) > 30*time.Second) {
		r := *a.repWait
		a.repWait = nil
		a.sp.note("report: opening the box (game window known: " + strconv.FormatBool(r.gameWin != 0) + ", controller last: " + strconv.FormatBool(r.pad) + ")")
		a.repPad = r.pad
		theBox.open(r)
	}
	if a.repSay != "" && !now.Before(a.repSayAt) {
		a.sp.addLine(a.repSay, 1, false, a.repKeep)
		a.repSay, a.repKeep = "", false
	}
	for {
		var e reportEv
		select {
		case e = <-theBox.ev:
		default:
			return
		}
		a.voiceCheck()
		// a screen reader (NVDA, JAWS, Narrator...) reads the box and echoes
		// typing itself, even when the ini makes the helper speak with the
		// Windows voice: the helper's own echo and box words only without one
		own := !a.sp.v.reader()
		switch e.kind {
		case "note":
			a.sp.note(e.text)
		case "say":
			a.sp.addLine(e.text, 1, true, false)
		case "padodd":
			a.sp.note("report: the PlayStation controller's reports can't be read; the keyboard's keys are said")
			if a.repSay != "" {
				// the controller's line is still waiting for a screen
				// reader: never said, so the keyboard's keys instead
				a.repSay = padWords(false)
			} else {
				// "A saves" was said or is queued: put it right, after it
				a.sp.addLine(padOddWords, 1, false, false)
			}
		case "echo":
			if own {
				a.sp.addLine(e.text, 1, true, false)
			}
		case "front":
			a.sp.note(fmt.Sprintf("report: the box is open; it has the keyboard: %v; a screen reader: %v", e.ok, !own))
			switch {
			case !e.ok:
				a.sp.addLine("The report box is open, but Windows kept the game in front. Press Alt and Tab to reach the box called Witcher Access: report a problem.", 1, false, false)
				if a.repPad {
					a.sp.addLine(padWords(e.text != "nopad"), 1, false, false)
				}
			case e.text == "again":
				if own {
					a.sp.addLine("The report box is still open. What went wrong?", 1, true, false)
				}
			case own:
				// one line, queued: nothing of it is cut (568)
				a.sp.addLine(boxOpenWords(a.repPad, e.text != "nopad"), 1, false, false)
			case a.repPad:
				// a screen reader says the box itself; the controller's keys
				// after it, as the mod's words leave them to the helper
				a.repSay, a.repSayAt = padWords(e.text != "nopad"), now.Add(1500*time.Millisecond)
			}
		case "closed":
			say := e.text
			if !e.ok && strings.HasSuffix(say, "Back in the game.") {
				say = strings.TrimSuffix(say, "Back in the game.") + "Press Alt and Tab to go back to the game."
			}
			a.sp.note(fmt.Sprintf("report: the box is closed; the game has the keyboard again: %v", e.ok))
			a.upd.hold(now.Add(updAfterBox)) // the update notice never comes before these words
			if own {
				// at once, cutting a warning still being said: the press is
				// answered, so a player never presses again for want of an
				// answer (568: in sitting 6 the line waited 2.1 s and an
				// Escape went on to the game's menu)
				a.repSay = ""
				a.sp.addLine(say, 1, true, e.hist)
			} else {
				// after the screen reader's own words for the game's window
				a.repSay, a.repSayAt, a.repKeep = say, now.Add(700*time.Millisecond), e.hist
			}
		}
	}
}
