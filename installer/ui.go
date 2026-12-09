// The console: every line printed and spoken (NVDA, JAWS or the Windows
// voice, through the helper's voice code), answers by single keys.
package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"
	"unsafe"

	"golang.org/x/sys/windows"
	"witcheraccess/speech/voice"
)

// keys the installer listens for
const (
	keyEnter  = '\r'
	keyEscape = 0x1b
)

var (
	kernel32              = windows.NewLazySystemDLL("kernel32.dll")
	procReadConsoleInput  = kernel32.NewProc("ReadConsoleInputW")
	procFlushConsoleInput = kernel32.NewProc("FlushConsoleInputBuffer")
	procSetConsoleTitle   = kernel32.NewProc("SetConsoleTitleW")
)

// inputRecord is Windows' INPUT_RECORD, read as a key event (20 bytes)
type inputRecord struct {
	eventType uint16
	_         uint16
	keyDown   int32
	repeat    uint16
	vk        uint16
	scan      uint16
	char      uint16
	ctrl      uint32
}

type ui struct {
	v       *voice.Voice // nil when -silent
	in      *bufio.Reader
	console bool // stdin is a console (else keys are read as bytes, for tests)
	hIn     windows.Handle
	report  []string // everything said and done, for the report file
	last    string   // the last question, for R
}

func newUI(v *voice.Voice) *ui {
	u := &ui{v: v, in: bufio.NewReader(os.Stdin)}
	u.hIn = windows.Handle(os.Stdin.Fd())
	var mode uint32
	u.console = windows.GetConsoleMode(u.hIn, &mode) == nil
	return u
}

func setTitle(t string) {
	procSetConsoleTitle.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(t))))
}

// say prints a line and speaks it (after what is being said)
func (u *ui) say(text string) { u.sayAs(text, text) }

// sayAs prints one text and speaks another (a path read in words)
func (u *ui) sayAs(printed, spoken string) {
	fmt.Println(printed)
	u.report = append(u.report, printed)
	if u.v != nil {
		u.v.Say(spoken, false)
	}
}

// note goes to the screen and the report, not the voice (details)
func (u *ui) note(text string) {
	fmt.Println("  " + text)
	u.report = append(u.report, "  "+text)
}

// noteFile goes to the report only
func (u *ui) noteFile(text string) {
	u.report = append(u.report, "  "+text)
}

func (u *ui) stopSpeech() {
	if u.v != nil {
		u.v.Stop()
	}
}

// wait lets the last line finish before the program closes
func (u *ui) wait(text string) {
	if u.v != nil {
		u.v.Wait(text, 15*time.Second)
	}
}

func (u *ui) flush() {
	if u.console {
		procFlushConsoleInput.Call(uintptr(u.hIn))
	}
}

// readKey waits for a key: keyEnter, keyEscape or a lower-case letter
func (u *ui) readKey() rune {
	if !u.console {
		for {
			b, err := u.in.ReadByte()
			if err != nil {
				return keyEscape // nothing more to read: stop
			}
			switch b {
			case '\r':
				if n, err := u.in.Peek(1); err == nil && n[0] == '\n' {
					u.in.ReadByte()
				}
				return keyEnter
			case '\n':
				return keyEnter
			case 0x1b:
				return keyEscape
			case ' ', '\t':
				continue
			}
			return unicode.ToLower(rune(b))
		}
	}
	for {
		var rec inputRecord
		var n uint32
		r, _, _ := procReadConsoleInput.Call(uintptr(u.hIn), uintptr(unsafe.Pointer(&rec)), 1, uintptr(unsafe.Pointer(&n)))
		if r == 0 {
			return keyEscape
		}
		if n == 0 || rec.eventType != 1 || rec.keyDown == 0 {
			continue
		}
		switch rec.vk {
		case 0x0D:
			return keyEnter
		case 0x1B:
			return keyEscape
		}
		if rec.char != 0 && unicode.IsLetter(rune(rec.char)) {
			return unicode.ToLower(rune(rec.char))
		}
	}
}

// ask: Enter or Y is yes, Escape or N is no; R says the question again
func (u *ui) ask(question string) bool {
	k := u.choose(question, "yn")
	return k == 'y'
}

// choose says the question and waits for Enter (yes), Escape (no) or one of
// the letters in extra. Returns 'y' for Enter or Y, 'n' for Escape or N,
// else the letter.
func (u *ui) choose(question, extra string) rune {
	u.last = question
	u.say(question)
	u.flush()
	for {
		k := u.readKey()
		switch {
		case k == keyEnter:
			k = 'y'
		case k == keyEscape:
			k = 'n'
		}
		if k == 'r' && !strings.ContainsRune(extra, 'r') {
			u.stopSpeech()
			if u.v != nil {
				u.v.Say(u.last, true)
			}
			fmt.Println(u.last)
			continue
		}
		if k == 'y' || k == 'n' || strings.ContainsRune(extra, k) {
			u.stopSpeech()
			u.noteFile("answer: " + keyName(k))
			return k
		}
	}
}

func keyName(k rune) string {
	switch k {
	case 'y':
		return "Enter (yes)"
	case 'n':
		return "Escape (no)"
	}
	return strings.ToUpper(string(k))
}

// line asks for a line of text (a folder): typed or pasted, then Enter
func (u *ui) line(prompt string) string {
	u.last = prompt
	u.say(prompt)
	u.flush()
	s, _ := u.in.ReadString('\n')
	u.stopSpeech()
	s = strings.TrimSpace(s)
	u.noteFile("typed: " + s)
	return s
}

// spokenPath reads a folder in words: "drive E, SteamLibrary, steamapps"
func spokenPath(p string) string {
	p = strings.TrimRight(p, `\/`)
	parts := strings.FieldsFunc(p, func(r rune) bool { return r == '\\' || r == '/' })
	if len(parts) > 0 && len(parts[0]) == 2 && parts[0][1] == ':' {
		parts[0] = "drive " + strings.ToUpper(parts[0][:1])
	}
	return strings.Join(parts, ", ")
}
