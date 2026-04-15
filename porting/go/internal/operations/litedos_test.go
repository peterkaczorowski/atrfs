package operations

import (
	"testing"

	"atrfs/internal/atr"
	"atrfs/internal/directory"
	"atrfs/internal/extractor"
	"atrfs/internal/fsmodel"
	"atrfs/internal/testutil"
	"atrfs/internal/writer"
)

func litedosModel() *fsmodel.Model {
	img := testutil.BuildBlankLiteDOSImage(720, 128, 2)
	model, _ := fsmodel.LoadModel(img)
	return model
}

func TestLiteDOSAddFile(t *testing.T) {
	model := litedosModel()
	initialFree := model.Vtoc.FreeSectors
	if err := AddFile(model, []byte("Hello!"), "HELLO.TXT"); err != nil {
		t.Fatal(err)
	}
	if len(model.Entries) != 1 {
		t.Errorf("entries = %d, want 1", len(model.Entries))
	}
	if model.Entries[0].PrettyName() != "HELLO.TXT" {
		t.Errorf("name = %q", model.Entries[0].PrettyName())
	}
	if model.Vtoc.FreeSectors >= initialFree {
		t.Error("free sectors should decrease")
	}
	// Verify roundtrip
	data, err := extractor.ExtractFile(model.Image, &model.Entries[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "Hello!" {
		t.Errorf("data = %q", string(data))
	}
}

func TestLiteDOSAddMultipleFiles(t *testing.T) {
	model := litedosModel()
	AddFile(model, []byte("File one"), "FILE1.TXT")
	AddFile(model, []byte("File two"), "FILE2.TXT")
	AddFile(model, []byte("File three"), "FILE3.TXT")
	if len(model.Entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(model.Entries))
	}
	names := map[string]bool{}
	for _, e := range model.Entries {
		names[e.PrettyName()] = true
	}
	for _, n := range []string{"FILE1.TXT", "FILE2.TXT", "FILE3.TXT"} {
		if !names[n] {
			t.Errorf("%s not found", n)
		}
	}
}

func TestLiteDOSAddDuplicateFails(t *testing.T) {
	model := litedosModel()
	AddFile(model, []byte("First"), "TEST.TXT")
	err := AddFile(model, []byte("Second"), "TEST.TXT")
	if err == nil {
		t.Error("expected error for duplicate file")
	}
}

func TestLiteDOSAddLargeFile(t *testing.T) {
	model := litedosModel()
	content := make([]byte, 1024)
	for i := range content {
		content[i] = byte(i % 256)
	}
	if err := AddFile(model, content, "BIG.DAT"); err != nil {
		t.Fatal(err)
	}
	data, _ := extractor.ExtractFile(model.Image, &model.Entries[0])
	if len(data) != len(content) {
		t.Errorf("size = %d, want %d", len(data), len(content))
	}
	for i := range data {
		if data[i] != content[i] {
			t.Errorf("mismatch at byte %d", i)
			break
		}
	}
}

func TestLiteDOSRemoveFile(t *testing.T) {
	model := litedosModel()
	AddFile(model, []byte("Keep me"), "KEEP.TXT")
	AddFile(model, []byte("Remove me"), "TEMP.TXT")
	initialFree := model.Vtoc.FreeSectors
	if err := RemoveFile(model, "TEMP.TXT"); err != nil {
		t.Fatal(err)
	}
	if len(model.Entries) != 1 {
		t.Errorf("entries = %d, want 1", len(model.Entries))
	}
	if model.Entries[0].PrettyName() != "KEEP.TXT" {
		t.Errorf("name = %q", model.Entries[0].PrettyName())
	}
	if model.Vtoc.FreeSectors <= initialFree {
		t.Error("free sectors should increase")
	}
}

func TestLiteDOSRemoveNonexistent(t *testing.T) {
	model := litedosModel()
	err := RemoveFile(model, "NOPE.TXT")
	if err == nil {
		t.Error("expected error for nonexistent file")
	}
}

func TestLiteDOSUpdateFile(t *testing.T) {
	model := litedosModel()
	AddFile(model, []byte("Original"), "TEST.TXT")
	if err := UpdateFile(model, []byte("Updated content here"), "TEST.TXT"); err != nil {
		t.Fatal(err)
	}
	if len(model.Entries) != 1 {
		t.Errorf("entries = %d, want 1", len(model.Entries))
	}
	data, _ := extractor.ExtractFile(model.Image, &model.Entries[0])
	if string(data) != "Updated content here" {
		t.Errorf("data = %q", string(data))
	}
}

func TestLiteDOSUpdateNonexistent(t *testing.T) {
	model := litedosModel()
	err := UpdateFile(model, []byte("data"), "NOPE.TXT")
	if err == nil {
		t.Error("expected error for nonexistent file")
	}
}

func TestLiteDOSRebuildRoundtrip(t *testing.T) {
	model := litedosModel()
	AddFile(model, []byte("Test file content"), "TEST.TXT")
	atrBytes, err := writer.RebuildImage(model)
	if err != nil {
		t.Fatal(err)
	}

	img, err := atr.LoadImageFromBytes(atrBytes)
	if err != nil {
		t.Fatal(err)
	}
	vtoc, err := directory.ParseVtoc(img)
	if err != nil {
		t.Fatal(err)
	}
	if vtoc.DOSType != "litedos" {
		t.Errorf("DOSType = %q", vtoc.DOSType)
	}
	if vtoc.ClusterSize != 2 {
		t.Errorf("ClusterSize = %d", vtoc.ClusterSize)
	}
	entries, _ := directory.ParseDirectory(img, vtoc.MaxDirEntries)
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	if entries[0].PrettyName() != "TEST.TXT" {
		t.Errorf("name = %q", entries[0].PrettyName())
	}
	data, _ := extractor.ExtractFile(img, &entries[0])
	if string(data) != "Test file content" {
		t.Errorf("data = %q", string(data))
	}
}

func TestLiteDOSAddRemoveRebuild(t *testing.T) {
	model := litedosModel()
	AddFile(model, []byte("Keep this"), "KEEP.TXT")
	AddFile(model, []byte("Remove this"), "TEMP.TXT")
	RemoveFile(model, "TEMP.TXT")

	atrBytes, _ := writer.RebuildImage(model)
	img, _ := atr.LoadImageFromBytes(atrBytes)
	vtoc, _ := directory.ParseVtoc(img)
	entries, _ := directory.ParseDirectory(img, vtoc.MaxDirEntries)
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	if entries[0].PrettyName() != "KEEP.TXT" {
		t.Errorf("name = %q", entries[0].PrettyName())
	}
}

func TestLiteDOSFlags10bit(t *testing.T) {
	model := litedosModel()
	AddFile(model, []byte("test"), "TEST.TXT")
	if model.Entries[0].Flags != 0x42 {
		t.Errorf("flags = 0x%02X, want 0x42", model.Entries[0].Flags)
	}
}
