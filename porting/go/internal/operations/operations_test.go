package operations

import (
	"strings"
	"testing"

	"atrfs/internal/extractor"
	"atrfs/internal/fsmodel"
	"atrfs/internal/testutil"
	"atrfs/internal/writer"
)

func TestAddFile(t *testing.T) {
	img := testutil.BuildBlankSDImage(720)
	model, err := fsmodel.LoadModel(img)
	if err != nil {
		t.Fatal(err)
	}

	err = AddFile(model, []byte("Hello World"), "HELLO.TXT")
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

func TestAddMultiple(t *testing.T) {
	img := testutil.BuildBlankSDImage(720)
	model, err := fsmodel.LoadModel(img)
	if err != nil {
		t.Fatal(err)
	}

	AddFile(model, []byte("aaa"), "A.TXT")
	AddFile(model, []byte("bbb"), "B.TXT")
	AddFile(model, []byte("ccc"), "C.TXT")

	if len(model.Entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(model.Entries))
	}
}

func TestAddDuplicateFails(t *testing.T) {
	img := testutil.BuildBlankSDImage(720)
	model, _ := fsmodel.LoadModel(img)

	AddFile(model, []byte("data"), "TEST.COM")
	err := AddFile(model, []byte("data2"), "TEST.COM")
	if err == nil {
		t.Error("expected error for duplicate file")
	}
}

func TestRemoveFile(t *testing.T) {
	img := testutil.BuildBlankSDImage(720)
	model, _ := fsmodel.LoadModel(img)

	AddFile(model, []byte("Hello"), "HELLO.TXT")
	AddFile(model, []byte("Test"), "TEST.COM")

	err := RemoveFile(model, "TEST.COM")
	if err != nil {
		t.Fatal(err)
	}

	if len(model.Entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(model.Entries))
	}
	if model.Entries[0].PrettyName() != "HELLO.TXT" {
		t.Error("wrong file remaining")
	}
}

func TestRemoveNonexistent(t *testing.T) {
	img := testutil.BuildBlankSDImage(720)
	model, _ := fsmodel.LoadModel(img)

	err := RemoveFile(model, "NOPE.TXT")
	if err == nil {
		t.Error("expected error for nonexistent file")
	}
}

func TestUpdateFile(t *testing.T) {
	img := testutil.BuildBlankSDImage(720)
	model, _ := fsmodel.LoadModel(img)

	AddFile(model, []byte("old data"), "HELLO.TXT")
	err := UpdateFile(model, []byte("new data"), "HELLO.TXT")
	if err != nil {
		t.Fatal(err)
	}

	if len(model.Entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(model.Entries))
	}

	data, err := extractor.ExtractFile(model.Image, &model.Entries[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new data" {
		t.Errorf("got %q", data)
	}
}

func TestUpdateNonexistent(t *testing.T) {
	img := testutil.BuildBlankSDImage(720)
	model, _ := fsmodel.LoadModel(img)

	err := UpdateFile(model, []byte("data"), "NOPE.TXT")
	if err == nil {
		t.Error("expected error for nonexistent file")
	}
}

func TestRebuildRoundtrip(t *testing.T) {
	img := testutil.BuildBlankSDImage(720)
	model, _ := fsmodel.LoadModel(img)

	AddFile(model, []byte("Hello World"), "HELLO.TXT")

	data, err := writer.RebuildImage(model)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		t.Error("rebuilt image is empty")
	}

	// Verify name is in the rebuilt data
	if !strings.Contains(string(data), "HELLO") {
		t.Error("rebuilt image doesn't contain HELLO")
	}
}
