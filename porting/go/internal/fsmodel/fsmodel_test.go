package fsmodel

import (
	"testing"

	"atrfs/internal/testutil"
)

func TestLoadModel(t *testing.T) {
	img := testutil.BuildBlankSDImage(720)
	testutil.AddFileToImage(img, "HELLO.TXT", []byte("Hello World"))

	model, err := LoadModel(img)
	if err != nil {
		t.Fatal(err)
	}
	if len(model.Entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(model.Entries))
	}
	if model.Entries[0].PrettyName() != "HELLO.TXT" {
		t.Errorf("name = %q", model.Entries[0].PrettyName())
	}
}

func TestLoadModelDeepCopy(t *testing.T) {
	img := testutil.BuildBlankSDImage(720)
	testutil.AddFileToImage(img, "TEST.COM", []byte{0x00})

	model, err := LoadModel(img)
	if err != nil {
		t.Fatal(err)
	}
	// Modify model image
	model.Image.Data[0] = 0xFF
	// Original should be unchanged
	if img.Data[0] == 0xFF {
		t.Error("LoadModel should deep-copy image data")
	}
}
