package logutil

import (
	"bytes"
	"fmt"
	"os"
	"testing"
)

func captureStderr(fn func()) string {
	old := os.Stderr
	r, w, _ := os.Pipe()
	os.Stderr = w
	fn()
	w.Close()
	os.Stderr = old
	var buf bytes.Buffer
	buf.ReadFrom(r)
	return buf.String()
}

func TestWarnAlwaysPrints(t *testing.T) {
	Level = 0
	out := captureStderr(func() { Warn("test %d", 42) })
	if out == "" {
		t.Error("Warn should always print")
	}
}

func TestInfoRespectsLevel(t *testing.T) {
	Level = 0
	out := captureStderr(func() { Info("hidden") })
	if out != "" {
		t.Error("Info should be silent at level 0")
	}
	Level = 1
	out = captureStderr(func() { Info("visible") })
	if out == "" {
		t.Error("Info should print at level 1")
	}
}

func TestDebugRespectsLevel(t *testing.T) {
	Level = 1
	out := captureStderr(func() { Debug("hidden") })
	if out != "" {
		t.Error("Debug should be silent at level 1")
	}
	Level = 2
	out = captureStderr(func() { Debug("visible") })
	if out == "" {
		t.Error("Debug should print at level 2")
	}
	_ = fmt.Sprintf("suppress unused import")
}
