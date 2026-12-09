// The clips as Ogg Vorbis (574): about ten times smaller than WAV. Each one is
// decoded in full when it is loaded, to the same 16-bit PCM wavClip as a WAV,
// so everything after loading (waveOut, the fades, pause, hold, cut, the film
// clock) is unchanged. The decoder is github.com/jfreymuth/oggvorbis v1.0.6
// (MIT, pure Go, vendored in helper/vendor).
//
// A clip is looked for as NN.ogg first, then NN.wav, so the WAV clips already
// installed keep working.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"os"

	"github.com/jfreymuth/oggvorbis"
)

const (
	adOggRate     = 24000
	adOggMaxBytes = 16 << 20            // a clip file's size at most
	adOggMaxFrame = 10 * 60 * adOggRate // ten minutes of sound at most
)

// parseOgg: an Ogg Vorbis clip, mono at 24 kHz only, as 16-bit PCM. A bad
// file is an error, never a panic.
func parseOgg(b []byte) (c *wavClip, err error) {
	defer func() {
		if r := recover(); r != nil {
			c, err = nil, fmt.Errorf("a bad Ogg file (%v)", r)
		}
	}()
	if len(b) < 4 || string(b[:4]) != "OggS" {
		return nil, errors.New("not an Ogg file")
	}
	if len(b) > adOggMaxBytes {
		return nil, errors.New("too big")
	}
	r, err := oggvorbis.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, errors.New("a bad Ogg file: " + err.Error())
	}
	if r.Channels() != 1 || r.SampleRate() != adOggRate {
		return nil, fmt.Errorf("not mono at 24000 Hz (%d channels, %d Hz)", r.Channels(), r.SampleRate())
	}
	if r.Length() > adOggMaxFrame {
		return nil, errors.New("over ten minutes long")
	}
	n := r.Length()
	if n <= 0 {
		n = int64(len(b)) * 8 // a guess; grows as needed
	}
	data := make([]byte, 0, n*2)
	buf := make([]float32, 4096)
	for {
		k, rerr := r.Read(buf)
		for _, v := range buf[:k] {
			s := int16(math.Round(float64(v) * 32767)) // Read keeps v within -1 to 1
			data = append(data, byte(s), byte(uint16(s)>>8))
		}
		if len(data) > adOggMaxFrame*2 {
			return nil, errors.New("over ten minutes long")
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, errors.New("a bad Ogg file: " + rerr.Error())
		}
		if k == 0 {
			return nil, errors.New("a bad Ogg file: no sound")
		}
	}
	if len(data) == 0 {
		return nil, errors.New("a bad Ogg file: no sound")
	}
	return &wavClip{rate: adOggRate, channels: 1, bits: 16, data: data}, nil
}

func loadOgg(path string) (*wavClip, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseOgg(b)
}

// loadClip: base (ad\<cut>\NN, no extension) as .ogg, else .wav. A broken
// .ogg is an error, not a reason to play the .wav.
func loadClip(base string) (*wavClip, error) {
	c, err := loadOgg(base + ".ogg")
	if errors.Is(err, os.ErrNotExist) {
		return loadWav(base + ".wav")
	}
	return c, err
}
