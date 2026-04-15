package preview

import "testing"

func TestAlwaysTextByExtension(t *testing.T) {
	for _, name := range []string{"FOO.TXT", "bar.asm", "CONFIG.SYS", "test.BAT"} {
		if !IsAlwaysTextFilename(name) {
			t.Errorf("%s should be always-text", name)
		}
	}
}

func TestNotAlwaysText(t *testing.T) {
	for _, name := range []string{"game.com", "data.bin", "image.xex"} {
		if IsAlwaysTextFilename(name) {
			t.Errorf("%s should not be always-text", name)
		}
	}
}

func TestHeuristicTextASCII(t *testing.T) {
	if !HeuristicIsText([]byte("Hello, world!\n")) {
		t.Error("plain ASCII should be text")
	}
}

func TestHeuristicTextATASCII(t *testing.T) {
	if !HeuristicIsText([]byte{0x48, 0x49, 0x9B, 0x42, 0x59, 0x45, 0x9B}) {
		t.Error("ATASCII text should pass")
	}
}

func TestHeuristicBinaryNuls(t *testing.T) {
	data := make([]byte, 100)
	data[10] = 0x00
	data[20] = 0x00
	data[30] = 0x00
	for i := range data {
		if data[i] == 0 && i != 10 && i != 20 && i != 30 {
			data[i] = 'A'
		}
	}
	if HeuristicIsText(data) {
		t.Error("3+ NULs should be binary")
	}
}

func TestHeuristicBinaryHighBytes(t *testing.T) {
	data := make([]byte, 100)
	for i := range data {
		data[i] = 0xFF // non-text byte
	}
	if HeuristicIsText(data) {
		t.Error("all 0xFF should be binary")
	}
}

func TestHeuristicEmpty(t *testing.T) {
	if !HeuristicIsText(nil) {
		t.Error("empty should be text")
	}
}

func TestIsProbablyTextFilenameOverride(t *testing.T) {
	// Binary-looking data but text filename should pass
	data := make([]byte, 100)
	for i := range data {
		data[i] = 0xFF
	}
	if !IsProbablyAtasciiText(data, "FOO.TXT") {
		t.Error(".TXT should override heuristic")
	}
}

func TestIsProbablyTextNoFilename(t *testing.T) {
	if !IsProbablyAtasciiText([]byte("Hello"), "") {
		t.Error("ASCII text with no filename should pass")
	}
}
