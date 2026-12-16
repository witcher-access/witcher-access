// Audio description (572): a clip through the default output device, by
// waveOut (winmm.dll), so in the helper's own sound session, which is never
// lowered. The clip's bytes and its header stay referenced here while Windows
// plays them (Go's heap doesn't move).
package main

import (
	"errors"
	"fmt"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winmm                  = windows.NewLazySystemDLL("winmm.dll")
	procWaveOutOpen        = winmm.NewProc("waveOutOpen")
	procWaveOutClose       = winmm.NewProc("waveOutClose")
	procWaveOutPrepare     = winmm.NewProc("waveOutPrepareHeader")
	procWaveOutUnprepare   = winmm.NewProc("waveOutUnprepareHeader")
	procWaveOutWrite       = winmm.NewProc("waveOutWrite")
	procWaveOutPause       = winmm.NewProc("waveOutPause")
	procWaveOutRestart     = winmm.NewProc("waveOutRestart")
	procWaveOutReset       = winmm.NewProc("waveOutReset")
	procWaveOutGetPosition = winmm.NewProc("waveOutGetPosition")
)

const (
	waveMapper  = 0xFFFFFFFF
	whdrDone    = 0x1
	timeSamples = 0x2
)

type waveFormatEx struct {
	formatTag      uint16
	channels       uint16
	samplesPerSec  uint32
	avgBytesPerSec uint32
	blockAlign     uint16
	bitsPerSample  uint16
	cbSize         uint16
}

type waveHdr struct {
	data          *byte
	bufferLength  uint32
	bytesRecorded uint32
	user          uintptr
	flags         uint32
	loops         uint32
	next          uintptr
	reserved      uintptr
}

type mmTime struct {
	wType uint32
	u     [2]uint32
}

// waveOut: one clip at a time
type waveOut struct {
	h      uintptr
	hdr    *waveHdr
	buf    []byte   // what the header points at
	clip   *wavClip // the clip playing
	start  int      // where buf starts in the clip's data
	paused bool
}

func mmErr(what string, r uintptr) error {
	if r == 0 {
		return nil
	}
	return fmt.Errorf("%s: error %d", what, r)
}

func (w *waveOut) play(c *wavClip) error {
	w.cut(0)
	if len(c.data) == 0 {
		return errors.New("an empty clip")
	}
	f := waveFormatEx{formatTag: 1, channels: uint16(c.channels), samplesPerSec: uint32(c.rate),
		avgBytesPerSec: uint32(c.rate * c.block()), blockAlign: uint16(c.block()), bitsPerSample: uint16(c.bits)}
	var h uintptr
	r, _, _ := procWaveOutOpen.Call(uintptr(unsafe.Pointer(&h)), waveMapper, uintptr(unsafe.Pointer(&f)), 0, 0, 0)
	if err := mmErr("waveOutOpen", r); err != nil {
		return err
	}
	w.h, w.clip, w.paused = h, c, false
	if err := w.write(c.data, 0); err != nil {
		w.closeDev()
		return err
	}
	return nil
}

// waveOutWarm (993): the sound device opened and closed once as the helper
// starts. The first waveOutOpen of a run took about 55 ms on Agon's PC (winmm
// loaded, the device made ready), later ones 9 to 19 ms; so the first clip
// of a run no longer waits for it.
func waveOutWarm() error {
	f := waveFormatEx{formatTag: 1, channels: 1, samplesPerSec: adOggRate,
		avgBytesPerSec: adOggRate * 2, blockAlign: 2, bitsPerSample: 16}
	var h uintptr
	r, _, _ := procWaveOutOpen.Call(uintptr(unsafe.Pointer(&h)), waveMapper, uintptr(unsafe.Pointer(&f)), 0, 0, 0)
	if err := mmErr("waveOutOpen", r); err != nil {
		return err
	}
	procWaveOutClose.Call(h)
	return nil
}

// write: buf (part of the clip from start) to the device
func (w *waveOut) write(buf []byte, start int) error {
	w.buf, w.start = buf, start
	w.hdr = &waveHdr{data: &buf[0], bufferLength: uint32(len(buf))}
	sz := unsafe.Sizeof(*w.hdr)
	r, _, _ := procWaveOutPrepare.Call(w.h, uintptr(unsafe.Pointer(w.hdr)), sz)
	if err := mmErr("waveOutPrepareHeader", r); err != nil {
		w.hdr, w.buf = nil, nil
		return err
	}
	r, _, _ = procWaveOutWrite.Call(w.h, uintptr(unsafe.Pointer(w.hdr)), sz)
	if err := mmErr("waveOutWrite", r); err != nil {
		w.unprepare()
		return err
	}
	return nil
}

func (w *waveOut) unprepare() {
	if w.hdr != nil {
		procWaveOutUnprepare.Call(w.h, uintptr(unsafe.Pointer(w.hdr)), unsafe.Sizeof(*w.hdr))
	}
	w.hdr, w.buf = nil, nil
}

func (w *waveOut) closeDev() {
	if w.h == 0 {
		return
	}
	procWaveOutReset.Call(w.h)
	w.unprepare()
	procWaveOutClose.Call(w.h)
	w.h, w.clip, w.paused = 0, nil, false
}

func (w *waveOut) pause() {
	if w.h != 0 && !w.paused {
		procWaveOutPause.Call(w.h)
		w.paused = true
	}
}

func (w *waveOut) resume() {
	if w.h != 0 && w.paused {
		procWaveOutRestart.Call(w.h)
		w.paused = false
	}
}

// playing: the clip (or its fade) still sounds; a finished one is closed
func (w *waveOut) playing() bool {
	if w.h == 0 {
		return false
	}
	if w.hdr != nil && atomic.LoadUint32(&w.hdr.flags)&whdrDone == 0 {
		return true
	}
	w.closeDev()
	return false
}

// cut: the clip off, at once or fading over fade from where it is
func (w *waveOut) cut(fade time.Duration) {
	if w.h == 0 {
		return
	}
	if fade <= 0 || w.paused || w.hdr == nil || w.clip == nil {
		w.closeDev()
		return
	}
	t := mmTime{wType: timeSamples}
	r, _, _ := procWaveOutGetPosition.Call(w.h, uintptr(unsafe.Pointer(&t)), unsafe.Sizeof(t))
	if r != 0 || t.wType != timeSamples {
		w.closeDev()
		return
	}
	c := w.clip
	at := w.start + int(t.u[0])*c.block()
	procWaveOutReset.Call(w.h)
	w.unprepare()
	if at >= len(c.data) {
		w.closeDev()
		return
	}
	tail := fadeTail(c.data[at:], c.block(), int(fade.Seconds()*float64(c.rate)))
	if len(tail) == 0 || w.write(tail, at) != nil {
		w.closeDev()
		return
	}
	w.clip = nil // the tail is the last of it
}
