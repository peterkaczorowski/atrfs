package atascii

import "testing"

func TestEOL(t *testing.T) {
	got := ToUnix([]byte{0x48, 0x49, 0x9B})
	if got != "HI\n" {
		t.Errorf("got %q, want %q", got, "HI\n")
	}
}

func TestTab(t *testing.T) {
	got := ToUnix([]byte{0x41, 0x7F, 0x42})
	if got != "A\tB" {
		t.Errorf("got %q, want %q", got, "A\tB")
	}
}

func TestPassthrough(t *testing.T) {
	got := ToUnix([]byte("Hello"))
	if got != "Hello" {
		t.Errorf("got %q, want %q", got, "Hello")
	}
}

func TestEmpty(t *testing.T) {
	got := ToUnix(nil)
	if got != "" {
		t.Errorf("got %q, want empty", got)
	}
}

func TestMixed(t *testing.T) {
	got := ToUnix([]byte{0x4C, 0x31, 0x9B, 0x4C, 0x32, 0x9B})
	if got != "L1\nL2\n" {
		t.Errorf("got %q, want %q", got, "L1\nL2\n")
	}
}
