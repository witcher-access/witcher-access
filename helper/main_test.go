package main

import (
	"bytes"
	"testing"
)

// The same checks as "WitcherAccessSpeech.exe -selftest".
func TestSelfTest(t *testing.T) {
	var out bytes.Buffer
	if selfTest(&out) != 0 {
		t.Fatal("\n" + out.String())
	}
	t.Log(out.String())
}
