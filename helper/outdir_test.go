package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOutDir(t *testing.T) {
	own, docs := t.TempDir(), t.TempDir()
	if got := outDir(own, docs); got != own {
		t.Error(got)
	}
	other := filepath.Join(docs, "WitcherAccessSpeech")
	if _, err := os.Stat(other); err == nil {
		t.Error("made though not needed")
	}
	// a folder that can't be written in: one that isn't there
	shut := filepath.Join(own, "no")
	if got := outDir(shut, docs); got != other || !canWrite(other) {
		t.Error(got)
	}
	if left, _ := os.ReadDir(other); len(left) != 0 {
		t.Error("the test file stayed")
	}
	// nowhere at all
	file := filepath.Join(own, "file")
	os.WriteFile(file, nil, 0644)
	if got := outDir(shut, file); got != shut {
		t.Error(got)
	}
}
