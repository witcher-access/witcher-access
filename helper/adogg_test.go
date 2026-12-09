package main

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

// testdata/tone.ogg: 0.5 s of 440 Hz at 1/16 level, mono 24 kHz, quality 0
// (made with ffmpeg's libvorbis)
func TestParseOggGood(t *testing.T) {
	b, err := os.ReadFile("testdata/tone.ogg")
	if err != nil {
		t.Fatal(err)
	}
	c, err := parseOgg(b)
	if err != nil {
		t.Fatal(err)
	}
	if c.rate != 24000 || c.channels != 1 || c.bits != 16 {
		t.Fatalf("layout %d Hz %d channels %d bits", c.rate, c.channels, c.bits)
	}
	if n := len(c.data) / 2; n != 12000 {
		t.Errorf("%d frames, want 12000 (0.5 s)", n)
	}
	var peak, sum float64
	for i := 0; i+1 < len(c.data); i += 2 {
		v := float64(int16(binary.LittleEndian.Uint16(c.data[i:]))) / 32767
		peak = math.Max(peak, math.Abs(v))
		sum += v * v
	}
	rms := math.Sqrt(sum / float64(len(c.data)/2))
	// ffmpeg's sine is at 1/8, halved: peak 0.0625, rms 0.0442; the codec
	// moves it a little
	if peak < 0.055 || peak > 0.07 || rms < 0.039 || rms > 0.049 {
		t.Errorf("peak %.3f rms %.3f: not the tone", peak, rms)
	}
}

func TestParseOggBad(t *testing.T) {
	good, err := os.ReadFile("testdata/tone.ogg")
	if err != nil {
		t.Fatal(err)
	}
	stereo, err := os.ReadFile("testdata/stereo44.ogg")
	if err != nil {
		t.Fatal(err)
	}
	wav := make([]byte, 44)
	copy(wav, "RIFF....WAVEfmt ")
	cases := map[string][]byte{
		"empty":          nil,
		"not ogg":        []byte("hello there"),
		"a wav":          wav,
		"capture only":   []byte("OggS"),
		"stereo 44.1k":   stereo,
		"cut at 60":      good[:60],
		"cut in half":    good[:len(good)/2],
		"cut at the end": good[:len(good)-1],
	}
	for name, b := range cases {
		if c, err := parseOgg(b); err == nil {
			t.Errorf("%s: no error (%d bytes of sound)", name, len(c.data))
		}
	}
	// damaged anywhere: an error or a clip, never a panic (parseOgg's recover
	// turns one into an error; the checksum catches most)
	for i := 0; i < len(good); i += 7 {
		b := append([]byte(nil), good...)
		b[i] ^= 0x5A
		parseOgg(b)
	}
}

// a clip as NN.ogg, else NN.wav; a broken .ogg does not fall back
func TestLoadClipFallback(t *testing.T) {
	dir := t.TempDir()
	ogg, _ := os.ReadFile("testdata/tone.ogg")
	wav := make([]byte, 0, 64)
	wav = append(wav, "RIFF\x00\x00\x00\x00WAVEfmt "...)
	wav = binary.LittleEndian.AppendUint32(wav, 16)
	wav = binary.LittleEndian.AppendUint16(wav, 1)
	wav = binary.LittleEndian.AppendUint16(wav, 1)
	wav = binary.LittleEndian.AppendUint32(wav, 24000)
	wav = binary.LittleEndian.AppendUint32(wav, 48000)
	wav = binary.LittleEndian.AppendUint16(wav, 2)
	wav = binary.LittleEndian.AppendUint16(wav, 16)
	wav = append(wav, "data"...)
	wav = binary.LittleEndian.AppendUint32(wav, 8)
	wav = append(wav, 1, 0, 2, 0, 3, 0, 4, 0)
	put := func(name string, b []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("01.wav", wav)
	put("02.ogg", ogg)
	put("02.wav", wav)
	put("03.ogg", ogg[:40])
	put("03.wav", wav)

	if c, err := loadClip(filepath.Join(dir, "01")); err != nil || len(c.data) != 8 {
		t.Errorf("01: only a wav: %v", err)
	}
	if c, err := loadClip(filepath.Join(dir, "02")); err != nil || len(c.data) != 24000 {
		t.Errorf("02: the ogg should win: %v", err)
	}
	if _, err := loadClip(filepath.Join(dir, "03")); err == nil || os.IsNotExist(err) {
		t.Errorf("03: a broken ogg should be an error, not the wav: %v", err)
	}
	if _, err := loadClip(filepath.Join(dir, "04")); !os.IsNotExist(err) {
		t.Errorf("04: neither: want not there, got %v", err)
	}
}

// the engine plays an .ogg clip through its real loader, on its own thread
func TestADPlaysOgg(t *testing.T) {
	r := newADRig(t, &fakeState{})
	r.e.load = loadClip
	ogg, _ := os.ReadFile("testdata/tone.ogg")
	if err := os.MkdirAll(filepath.Join(r.e.dir, "cs1"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(r.e.dir, "cs1", "01.ogg"), ogg, 0o644)
	r.cmd("play", "cs1|01|20|0")
	if r.snd.played != 1 || r.e.clip == "" {
		t.Fatalf("not played: %v", r.notes)
	}
	r.cmd("play", "cs1|02|20|0")
	if r.snd.played != 1 || r.lastNote() != "ad: missing clip cs1 02 (not there)" {
		t.Errorf("a missing clip: %v", r.notes)
	}
}

// how long the longest real clips take to load, on the engine's thread: it
// ticks every 20 ms. Runs when the scratch copy of the clips as Ogg is on
// this PC (WA_AD_OGG=<folder of <cut>\NN.ogg>).
func TestADOggLoadTime(t *testing.T) {
	dir := os.Getenv("WA_AD_OGG")
	if dir == "" {
		t.Skip("WA_AD_OGG not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*", "*.ogg"))
	if len(files) == 0 {
		t.Fatal("no clips in " + dir)
	}
	sort.Slice(files, func(i, j int) bool {
		a, _ := os.Stat(files[i])
		b, _ := os.Stat(files[j])
		return a.Size() > b.Size()
	})
	var worst time.Duration
	bad := 0
	for i, f := range files {
		start := time.Now()
		c, err := loadClip(f[:len(f)-4])
		d := time.Since(start)
		if err != nil {
			bad++
			t.Errorf("%s: %v", f, err)
			continue
		}
		if d > worst {
			worst = d
		}
		if i < 3 {
			t.Logf("%s: %.1f s of sound, loaded in %v", f, float64(len(c.data)/2)/24000, d)
		}
	}
	t.Logf("%d clips, %d bad, the slowest load %v", len(files), bad, worst)
}

// the film clock through the real files: 01 as .ogg, 02 as .wav, 03 missing
func TestADFilmOgg(t *testing.T) {
	r := newADRig(t, &fakeState{})
	r.e.load = loadClip
	d := filepath.Join(r.e.dir, "intro")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	ogg, _ := os.ReadFile("testdata/tone.ogg")
	wav := append([]byte("RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\xc0\x5d\x00\x00\x80\xbb\x00\x00\x02\x00\x10\x00data\x04\x00\x00\x00"), 1, 0, 2, 0)
	os.WriteFile(filepath.Join(d, "timing.txt"), []byte("offset 0\nlength 10\n01|1|10|0\n02|2|10|0\n03|3|10|0\n"), 0o644)
	os.WriteFile(filepath.Join(d, "01.ogg"), ogg, 0o644)
	os.WriteFile(filepath.Join(d, "02.wav"), wav, 0o644)
	r.cmd("film", "intro")
	if r.e.film == nil {
		t.Fatalf("not started: %v", r.notes)
	}
	r.run(1000 * time.Millisecond)
	if r.snd.played != 1 || r.noted("film intro 01 at 1000 ms") != 1 {
		t.Fatalf("01.ogg: %d %v", r.snd.played, r.notes)
	}
	r.snd.on = false
	r.run(time.Second)
	if r.snd.played != 2 || r.noted("film intro 02 at 2000 ms") != 1 {
		t.Fatalf("02.wav: %d %v", r.snd.played, r.notes)
	}
	r.snd.on = false
	r.run(time.Second)
	if r.snd.played != 2 || r.noted("missing clip intro 03 (not there)") != 1 {
		t.Errorf("03: %d %v", r.snd.played, r.notes)
	}
}
