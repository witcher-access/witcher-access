package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 993: how long a clip takes from take() to its first sound handed to the
// sound device: reading and decoding the Ogg, the volume, opening waveOut.
// It plays through the PC's speakers (all but silent: the narrator at 1 per
// cent), so it only runs when WA_LATENCY_CLIP names a 24 kHz mono Ogg, for
// example
//
//	WA_LATENCY_CLIP=C:\...\narr6.ogg go test -run TestCastLatency -v
//
// WA_LATENCY_WARM=1 makes the sound device ready first, as the helper does
// at its start (waveOutWarm).
func TestCastLatency(t *testing.T) {
	src := os.Getenv("WA_LATENCY_CLIP")
	if src == "" {
		t.Skip("WA_LATENCY_CLIP not set")
	}
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "narrator"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "narrator", "narrator_0badf00d.ogg"), b, 0644); err != nil {
		t.Fatal(err)
	}
	index := "narrator_0badf00d;narrator;0badf00d;6.0\r\n"
	if err := os.WriteFile(filepath.Join(dir, "index.txt"), []byte(index), 0644); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("WA_LATENCY_WARM") != "" { // as the helper does at its start
		t0 := time.Now()
		if err := waveOutWarm(); err != nil {
			t.Fatal(err)
		}
		t.Logf("waveOutWarm: %.1f ms", ms(time.Since(t0)))
	}
	w := &waveOut{}
	defer w.cut(0)
	c := newCaster(w, nil, dir, func(string) {})
	c.narrVol = 1 // the scaling measured too, and next to nothing heard
	for i := 0; i < 4; i++ {
		t0 := time.Now()
		c.setMark("narrator_0badf00d|0badf00d")
		cc := c.take()
		t1 := time.Now()
		if cc == nil {
			t.Fatal("no clip")
		}
		if err := c.play(cc); err != nil {
			t.Fatal(err)
		}
		t2 := time.Now()
		what := "first (decoded)"
		if i > 0 {
			what = "again (cached)"
		}
		t.Logf("%s: take %.1f ms, play (device open and first write) %.1f ms, together %.1f ms; clip %.2f s",
			what, ms(t1.Sub(t0)), ms(t2.Sub(t1)), ms(t2.Sub(t0)), cc.dur().Seconds())
		time.Sleep(150 * time.Millisecond)
		c.cut(cc)
	}
	// the decode alone, a few times
	for i := 0; i < 3; i++ {
		t0 := time.Now()
		if _, err := parseOgg(b); err != nil {
			t.Fatal(err)
		}
		t.Logf("parseOgg alone: %.1f ms", ms(time.Since(t0)))
	}
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
