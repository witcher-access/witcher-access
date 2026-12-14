// Package voice speaks through NVDA or JAWS when one is running, otherwise
// the Windows voice (SAPI). Shared by the speech helper and the installer
// (build 526), so there is one voice code, tested once.
//
// The caller must have called ole.CoInitializeEx on the thread that makes
// and uses a Voice (and keep to that thread: runtime.LockOSThread).
package voice

import (
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	ole "github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	"golang.org/x/sys/windows"
)

// The names Which gives
const (
	NVDA    = "NVDA"
	JAWS    = "JAWS"
	Windows = "Windows voice"
	Nothing = "nothing"
)

// Voice is the real voice: NVDA, JAWS or the Windows voice
type Voice struct {
	forceSAPI bool

	nvdaDLL    *windows.DLL
	nvdaTest   *windows.Proc
	nvdaSpeak  *windows.Proc
	nvdaCancel *windows.Proc

	jaws *ole.IDispatch
	sapi *ole.IDispatch

	// Notes: what went wrong while setting up (no NVDA client, no SAPI);
	// the caller prints them if it wants
	Notes []string
}

var findWindow = windows.NewLazySystemDLL("user32.dll").NewProc("FindWindowW")
var sysParamsInfo = windows.NewLazySystemDLL("user32.dll").NewProc("SystemParametersInfoW")

// New sets up the voices. dllDirs: folders to look in for
// nvdaControllerClient64.dll, in order. forceSAPI: always use the Windows
// voice. rate (-10 to 10) and volume (0 to 100) are the Windows voice's.
func New(dllDirs []string, forceSAPI bool, rate, volume int) *Voice {
	v := &Voice{forceSAPI: forceSAPI}

	for _, dir := range dllDirs {
		if dll, err := windows.LoadDLL(filepath.Join(dir, "nvdaControllerClient64.dll")); err == nil {
			v.nvdaDLL = dll
			v.nvdaTest, _ = dll.FindProc("nvdaController_testIfRunning")
			v.nvdaSpeak, _ = dll.FindProc("nvdaController_speakText")
			v.nvdaCancel, _ = dll.FindProc("nvdaController_cancelSpeech")
			break
		}
	}
	if v.nvdaDLL == nil {
		v.Notes = append(v.Notes, "Note: nvdaControllerClient64.dll not found, NVDA support off.")
	}

	if unk, err := oleutil.CreateObject("SAPI.SpVoice"); err == nil {
		if d, err := unk.QueryInterface(ole.IID_IDispatch); err == nil {
			v.sapi = d
			oleutil.PutProperty(d, "Rate", rate)
			oleutil.PutProperty(d, "Volume", volume)
		}
		unk.Release()
	} else {
		v.Notes = append(v.Notes, "Warning: Windows voice (SAPI) not available: "+err.Error())
	}
	return v
}

// SetRate changes the Windows voice's speed (-10 to 10) at once, from the
// next line on (591: the game's Screen reader rows). NVDA and JAWS keep
// their own. False when there is no Windows voice.
func (v *Voice) SetRate(rate int) bool {
	if v.sapi == nil {
		return false
	}
	_, err := oleutil.PutProperty(v.sapi, "Rate", clamp(rate, -10, 10))
	return err == nil
}

// SetVolume changes the Windows voice's volume (0 to 100) at once (591)
func (v *Voice) SetVolume(volume int) bool {
	if v.sapi == nil {
		return false
	}
	_, err := oleutil.PutProperty(v.sapi, "Volume", clamp(volume, 0, 100))
	return err == nil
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

func (v *Voice) nvdaRunning() bool {
	if v.nvdaTest == nil || v.nvdaSpeak == nil {
		return false
	}
	r, _, _ := v.nvdaTest.Call()
	return r == 0
}

func (v *Voice) jawsRunning() bool {
	cls, _ := syscall.UTF16PtrFromString("JFWUI2")
	h, _, _ := findWindow.Call(uintptr(unsafe.Pointer(cls)), 0)
	if h == 0 {
		if v.jaws != nil {
			v.jaws.Release()
			v.jaws = nil
		}
		return false
	}
	if v.jaws == nil {
		unk, err := oleutil.CreateObject("FreedomSci.JawsApi")
		if err != nil {
			return false
		}
		d, err := unk.QueryInterface(ole.IID_IDispatch)
		unk.Release()
		if err != nil {
			return false
		}
		v.jaws = d
	}
	return true
}

// ScreenReader: is a screen reader running, whatever voice is in use? NVDA
// or JAWS as found above, or any that tells Windows it is there (Narrator
// and most others set Windows' screen reader flag, SPI_GETSCREENREADER).
// With the ini forcing the Windows voice, NVDA still counts.
func (v *Voice) ScreenReader() bool {
	if v.nvdaRunning() || v.jawsRunning() {
		return true
	}
	var on int32
	r, _, _ := sysParamsInfo.Call(0x0046, 0, uintptr(unsafe.Pointer(&on)), 0) // SPI_GETSCREENREADER
	return r != 0 && on != 0
}

// Which reports the voice that will be used right now
func (v *Voice) Which() string {
	if !v.forceSAPI {
		if v.nvdaRunning() {
			return NVDA
		}
		if v.jawsRunning() {
			return JAWS
		}
	}
	if v.sapi != nil {
		return Windows
	}
	return Nothing
}

// Say speaks a line, cutting off what is being said when interrupt
func (v *Voice) Say(text string, interrupt bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		if v.sapi != nil && v.Which() == Windows {
			oleutil.CallMethod(v.sapi, "Speak", "", 1|2)
		}
		return
	}
	switch v.Which() {
	case NVDA:
		p, _ := syscall.UTF16PtrFromString(text)
		if interrupt && v.nvdaCancel != nil {
			v.nvdaCancel.Call()
		}
		v.nvdaSpeak.Call(uintptr(unsafe.Pointer(p)))
	case JAWS:
		if _, err := oleutil.CallMethod(v.jaws, "SayString", text, interrupt); err != nil {
			v.jaws.Release()
			v.jaws = nil
		}
	case Windows:
		// SVSFlagsAsync=1, SVSFPurgeBeforeSpeak=2, SVSFIsNotXML=16
		flags := 1 | 16
		if interrupt {
			flags |= 2
		}
		oleutil.CallMethod(v.sapi, "Speak", text, flags)
	}
}

// Stop cuts off what is being said
func (v *Voice) Stop() {
	switch v.Which() {
	case NVDA:
		if v.nvdaCancel != nil {
			v.nvdaCancel.Call()
		}
	case JAWS:
		oleutil.CallMethod(v.jaws, "StopString")
	case Windows:
		oleutil.CallMethod(v.sapi, "Speak", "", 1|2)
	}
}

// StopOld stops a voice that is no longer the one in use (the voice changed
// mid-line)
func (v *Voice) StopOld(who string) {
	if who == Windows && v.sapi != nil {
		oleutil.CallMethod(v.sapi, "Speak", "", 1|2)
	}
}

// Finished asks the Windows voice whether the line has finished
// (WaitUntilDone with no wait returns true once it has; tested in helper
// 0.3). known is false when the voice can't tell (NVDA and JAWS).
func (v *Voice) Finished() (done, known bool) {
	if v.Which() != Windows {
		return false, false
	}
	if r, err := oleutil.CallMethod(v.sapi, "WaitUntilDone", 0); err == nil {
		if done, ok := r.Value().(bool); ok {
			return done, true
		}
	}
	return false, false
}

// Wait waits until what was said has finished, at most max: the Windows
// voice says when; for NVDA and JAWS the time is estimated from the length
// of the text, as the helper's queue does (sayTime in helper/queue.go).
func (v *Voice) Wait(text string, max time.Duration) {
	start := time.Now()
	if v.Which() == Windows {
		for time.Since(start) < max {
			if done, known := v.Finished(); !known || done {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		return
	}
	if v.Which() == Nothing {
		return
	}
	d := 300*time.Millisecond + time.Duration(len(text))*40*time.Millisecond
	if d > max {
		d = max
	}
	time.Sleep(d)
}
