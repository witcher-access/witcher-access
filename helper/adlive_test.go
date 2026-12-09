package main

import (
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// TestADLive: the real Windows calls, with silence and only this test's own
// sound session (WA_AD_LIVE=1). Plays one second of silence through waveOut,
// finds the session by this process's id, lowers it by half and puts it back.
func TestADLive(t *testing.T) {
	if os.Getenv("WA_AD_LIVE") != "1" {
		t.Skip("set WA_AD_LIVE=1 to run")
	}
	windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED)
	w := &waveOut{}
	c := &wavClip{rate: 24000, channels: 1, bits: 16, data: make([]byte, 48000)}
	if err := w.play(c); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if !w.playing() {
		t.Fatal("not playing")
	}
	w.pause()
	time.Sleep(100 * time.Millisecond)
	w.resume()
	m := &gameMixer{}
	lv, err := m.open(uint32(os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("own sessions: %d, level %v", len(lv), lv)
	half := []float32{lv[0] / 2}
	if err := m.set(half); err != nil {
		t.Fatal(err)
	}
	m.close()
	lv2, err := m.open(uint32(os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("after setting half: %v", lv2)
	if d := lv2[0] - half[0]; d > 0.01 || d < -0.01 {
		t.Errorf("set didn't take: %v, want %v", lv2[0], half[0])
	}
	m.set(lv)
	m.close()
	w.cut(100 * time.Millisecond)
	time.Sleep(300 * time.Millisecond)
	if w.playing() {
		t.Error("still playing after the cut")
	}
	if _, err := m.open(999999); err == nil {
		t.Error("found a session for no process")
	}
}
