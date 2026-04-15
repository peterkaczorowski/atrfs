package spartawrite

import (
	"strings"
	"testing"

	"atrfs/internal/atr"
	"atrfs/internal/spartados"
)

// buildSpartaImage creates a minimal writable SpartaDOS SD image.
func buildSpartaImage() *atr.Image {
	sectorSize := 128
	sectorCount := 720
	hdr := atr.EncodeHeader(sectorSize, sectorCount)
	data := make([]byte, sectorCount*sectorSize)
	raw := append(hdr, data...)
	img, _ := atr.LoadImageFromBytes(raw)

	// Boot sector
	boot := make([]byte, sectorSize)
	boot[7] = 0x80
	boot[9] = 5  // root map
	boot[11] = byte(sectorCount & 0xFF)
	boot[12] = byte(sectorCount >> 8)
	boot[16] = 3 // bitmap sector
	boot[31] = 0x80
	copy(boot[22:30], []byte("TESTDISK"))
	img.SetSector(1, boot)

	// Bitmap (sector 3-4): all free, except sectors 1-8 used
	bmp := make([]byte, sectorSize)
	for i := range bmp {
		bmp[i] = 0xFF
	}
	for s := 0; s <= 8; s++ {
		byteIdx := s >> 3
		bit := byte(128) >> uint(s&7)
		bmp[byteIdx] &^= bit
	}
	img.SetSector(3, bmp)

	bmp2 := make([]byte, sectorSize)
	for i := range bmp2 {
		bmp2[i] = 0xFF
	}
	img.SetSector(4, bmp2)

	// Root map (sector 5): points to data sector 6
	rootMap := make([]byte, sectorSize)
	rootMap[4] = 6
	img.SetSector(5, rootMap)

	// Root directory data (sector 6): one file entry
	dirData := make([]byte, sectorSize)
	pos := spartados.EntrySize
	dirData[pos] = spartados.FlagInUse
	dirData[pos+1] = 7 // map sector
	dirData[pos+3] = 11 // file size
	copy(dirData[pos+6:pos+17], []byte("TEST    COM"))
	img.SetSector(6, dirData)

	// File map (sector 7): points to data sector 8
	fileMap := make([]byte, sectorSize)
	fileMap[4] = 8
	img.SetSector(7, fileMap)

	// File data (sector 8)
	fileData := make([]byte, sectorSize)
	copy(fileData[:11], []byte("Hello World"))
	img.SetSector(8, fileData)

	return img
}

func TestLoadModel(t *testing.T) {
	img := buildSpartaImage()
	model, err := LoadModel(img)
	if err != nil {
		t.Fatal(err)
	}
	if len(model.Entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(model.Entries))
	}
	if model.Entries[0].PrettyName() != "TEST.COM" {
		t.Errorf("name = %q", model.Entries[0].PrettyName())
	}
}

func TestAddFile(t *testing.T) {
	img := buildSpartaImage()
	model, _ := LoadModel(img)

	err := AddFile(model, []byte("New file data"), "NEW.TXT")
	if err != nil {
		t.Fatal(err)
	}

	names := entryNames(model)
	if !contains(names, "TEST.COM") {
		t.Error("TEST.COM missing after add")
	}
	if !contains(names, "NEW.TXT") {
		t.Error("NEW.TXT missing after add")
	}
}

func TestAddDuplicateFails(t *testing.T) {
	img := buildSpartaImage()
	model, _ := LoadModel(img)

	err := AddFile(model, []byte("data"), "TEST.COM")
	if err == nil {
		t.Error("expected error for duplicate")
	}
}

func TestRemoveFile(t *testing.T) {
	img := buildSpartaImage()
	model, _ := LoadModel(img)

	AddFile(model, []byte("extra"), "EXTRA.TXT")
	err := RemoveFile(model, "EXTRA.TXT")
	if err != nil {
		t.Fatal(err)
	}

	names := entryNames(model)
	if contains(names, "EXTRA.TXT") {
		t.Error("EXTRA.TXT still present after remove")
	}
	if !contains(names, "TEST.COM") {
		t.Error("TEST.COM missing after remove")
	}
}

func TestRemoveNotFound(t *testing.T) {
	img := buildSpartaImage()
	model, _ := LoadModel(img)

	err := RemoveFile(model, "NOPE.TXT")
	if err == nil {
		t.Error("expected error for nonexistent file")
	}
}

func TestUpdateFile(t *testing.T) {
	img := buildSpartaImage()
	model, _ := LoadModel(img)

	err := UpdateFile(model, []byte("Updated content"), "TEST.COM")
	if err != nil {
		t.Fatal(err)
	}

	names := entryNames(model)
	if !contains(names, "TEST.COM") {
		t.Error("TEST.COM missing after update")
	}

	// Verify content
	var found *spartados.Entry
	for i := range model.Entries {
		if model.Entries[i].PrettyName() == "TEST.COM" {
			found = &model.Entries[i]
			break
		}
	}
	if found == nil {
		t.Fatal("TEST.COM not found")
	}
	data, err := spartados.ExtractFile(model.Image, found)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "Updated content" {
		t.Errorf("data = %q", data)
	}
}

func TestRebuildImage(t *testing.T) {
	img := buildSpartaImage()
	model, _ := LoadModel(img)

	AddFile(model, []byte("test data"), "NEW.TXT")

	result := RebuildImage(model)
	if len(result) == 0 {
		t.Error("rebuilt image is empty")
	}

	// Verify we can reload it
	img2, err := atr.LoadImageFromBytes(result)
	if err != nil {
		t.Fatal(err)
	}
	if !spartados.IsSpartaDOS(img2) {
		t.Error("rebuilt image is not SpartaDOS")
	}
	entries, _ := spartados.ParseDirectory(img2, model.Superblock.RootMap)
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.PrettyName()
	}
	if !contains(names, "TEST.COM") || !contains(names, "NEW.TXT") {
		t.Errorf("rebuilt entries = %v", names)
	}
}

func entryNames(model *Model) []string {
	var names []string
	for _, e := range model.Entries {
		names = append(names, e.PrettyName())
	}
	return names
}

func contains(ss []string, s string) bool {
	for _, v := range ss {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}
