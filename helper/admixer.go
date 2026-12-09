// Audio description (572): the game's own level. Each active output device's
// sound sessions (IMMDeviceEnumerator, IAudioSessionManager2) are looked at,
// and those of witcher3.exe's process are set by ISimpleAudioVolume: the
// level the volume mixer shows for the game. Never the master volume, never
// another program. Raw COM calls through the vtables, no new modules.
package main

import (
	"errors"
	"fmt"
	"math"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procCoCreateInstance = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")

	clsidMMDeviceEnumerator = windows.GUID{Data1: 0xBCDE0395, Data2: 0xE52F, Data3: 0x467C, Data4: [8]byte{0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E}}
	iidIMMDeviceEnumerator  = windows.GUID{Data1: 0xA95664D2, Data2: 0x9614, Data3: 0x4F35, Data4: [8]byte{0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6}}
	iidIAudioSessionMgr2    = windows.GUID{Data1: 0x77AA99A0, Data2: 0x1BD6, Data3: 0x484F, Data4: [8]byte{0x8B, 0xC7, 0x2C, 0x65, 0x4C, 0x9A, 0x9B, 0x6F}}
	iidIAudioSessionCtl2    = windows.GUID{Data1: 0xBFB7FF88, Data2: 0x7239, Data3: 0x4FC9, Data4: [8]byte{0x8F, 0xA2, 0x07, 0xC9, 0x50, 0xBE, 0x9C, 0x6D}}
	iidISimpleAudioVolume   = windows.GUID{Data1: 0x87CE5498, Data2: 0x68D6, Data3: 0x44E5, Data4: [8]byte{0x92, 0x15, 0x6D, 0xA4, 0x7E, 0xF8, 0x83, 0xD8}}
)

const (
	clsctxAll         = 0x17
	eRender           = 0
	deviceStateActive = 0x1
)

// the vtable slots used (IUnknown is 0 to 2)
const (
	vQueryInterface       = 0
	vRelease              = 2
	vEnumAudioEndpoints   = 3 // IMMDeviceEnumerator
	vCollGetCount         = 3 // IMMDeviceCollection
	vCollItem             = 4
	vDeviceActivate       = 3 // IMMDevice
	vGetSessionEnumerator = 5 // IAudioSessionManager2
	vSessEnumGetCount     = 3 // IAudioSessionEnumerator
	vSessEnumGetSession   = 4
	vCtl2GetProcessId     = 14 // IAudioSessionControl2
	vVolSetMasterVolume   = 3  // ISimpleAudioVolume
	vVolGetMasterVolume   = 4
)

// comObj: a COM interface pointer; its first word is the vtable
type comObj struct{ vtbl *[32]uintptr }

func (o *comObj) call(slot int, args ...uintptr) uintptr {
	a := append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)
	r, _, _ := syscall.SyscallN(o.vtbl[slot], a...)
	return r
}

func (o *comObj) release() {
	if o != nil {
		o.call(vRelease)
	}
}

func (o *comObj) query(iid *windows.GUID) *comObj {
	var p *comObj
	if failed(o.call(vQueryInterface, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&p)))) {
		return nil
	}
	return p
}

func failed(hr uintptr) bool { return int32(uint32(hr)) < 0 }

func hrErr(what string, hr uintptr) error {
	return fmt.Errorf("%s: 0x%08X", what, uint32(hr))
}

// gameMixer: the game's sessions, open while it is lowered. Its calls come
// from one thread, which has COM started (adrun.go).
type gameMixer struct{ vols []*comObj }

func (m *gameMixer) open(pid uint32) ([]float32, error) {
	m.close()
	var en *comObj
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)), 0, clsctxAll,
		uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)), uintptr(unsafe.Pointer(&en)))
	if failed(hr) || en == nil {
		return nil, hrErr("the device list", hr)
	}
	defer en.release()
	var coll *comObj
	if hr := en.call(vEnumAudioEndpoints, eRender, deviceStateActive, uintptr(unsafe.Pointer(&coll))); failed(hr) || coll == nil {
		return nil, hrErr("the output devices", hr)
	}
	defer coll.release()
	var nDev uint32
	coll.call(vCollGetCount, uintptr(unsafe.Pointer(&nDev)))
	var levels []float32
	for d := uint32(0); d < nDev; d++ {
		var dev *comObj
		if failed(coll.call(vCollItem, uintptr(d), uintptr(unsafe.Pointer(&dev)))) || dev == nil {
			continue
		}
		var mgr *comObj
		hr := dev.call(vDeviceActivate, uintptr(unsafe.Pointer(&iidIAudioSessionMgr2)), clsctxAll, 0, uintptr(unsafe.Pointer(&mgr)))
		dev.release()
		if failed(hr) || mgr == nil {
			continue
		}
		var se *comObj
		hr = mgr.call(vGetSessionEnumerator, uintptr(unsafe.Pointer(&se)))
		mgr.release()
		if failed(hr) || se == nil {
			continue
		}
		var n int32
		se.call(vSessEnumGetCount, uintptr(unsafe.Pointer(&n)))
		for i := int32(0); i < n; i++ {
			var ctl *comObj
			if failed(se.call(vSessEnumGetSession, uintptr(i), uintptr(unsafe.Pointer(&ctl)))) || ctl == nil {
				continue
			}
			if c2 := ctl.query(&iidIAudioSessionCtl2); c2 != nil {
				var p uint32
				hr := c2.call(vCtl2GetProcessId, uintptr(unsafe.Pointer(&p)))
				c2.release()
				if !failed(hr) && p == pid {
					if v := ctl.query(&iidISimpleAudioVolume); v != nil {
						var l float32
						if !failed(v.call(vVolGetMasterVolume, uintptr(unsafe.Pointer(&l)))) {
							m.vols = append(m.vols, v)
							levels = append(levels, l)
						} else {
							v.release()
						}
					}
				}
			}
			ctl.release()
		}
		se.release()
	}
	if len(m.vols) == 0 {
		return nil, errors.New("no sound session of the game's process")
	}
	return levels, nil
}

func (m *gameMixer) set(levels []float32) error {
	var err error
	for i, v := range m.vols {
		if i >= len(levels) {
			break
		}
		l := float32(math.Max(0, math.Min(1, float64(levels[i]))))
		// the float goes in the second register: Go puts each of the first
		// four arguments in XMM0 to XMM3 as well
		if hr := v.call(vVolSetMasterVolume, uintptr(math.Float32bits(l)), 0); failed(hr) && err == nil {
			err = hrErr("SetMasterVolume", hr)
		}
	}
	return err
}

func (m *gameMixer) close() {
	for _, v := range m.vols {
		v.release()
	}
	m.vols = nil
}
