package spartados

import (
	"testing"

	"atrfs/internal/atr"
)

// buildSpartaImage creates a minimal SpartaDOS SD image.
func buildSpartaImage() *atr.Image {
	sectorSize := 128
	sectorCount := 720
	hdr := atr.EncodeHeader(sectorSize, sectorCount)
	data := make([]byte, sectorCount*sectorSize)
	raw := append(hdr, data...)
	img, _ := atr.LoadImageFromBytes(raw)

	// Set up boot sector with SpartaDOS signature
	boot := make([]byte, sectorSize)
	boot[7] = 0x80 // SpartaDOS signature

	// Root map at sector 5
	boot[9] = 5
	boot[10] = 0

	// Total sectors
	boot[11] = byte(sectorCount & 0xFF)
	boot[12] = byte(sectorCount >> 8)

	// Bitmap at sector 3
	boot[16] = 3
	boot[17] = 0

	// Sector size (128 = 0x80)
	boot[31] = 0x80

	// Volume name
	copy(boot[22:30], []byte("TESTDISK"))

	img.SetSector(1, boot)

	// Set up bitmap (sector 3) - all free
	bitmap := make([]byte, sectorSize)
	for i := range bitmap {
		bitmap[i] = 0xFF
	}
	// Mark sectors 1-5 as used (boot, bitmap, root map)
	for s := 0; s <= 5; s++ {
		byteIdx := s >> 3
		bit := byte(128) >> uint(s&7)
		bitmap[byteIdx] &^= bit
	}
	img.SetSector(3, bitmap)

	// Set up root directory map sector (sector 5)
	// Map: [next:2, prev:2, data_sectors...]
	rootMap := make([]byte, sectorSize)
	// next = 0 (no more maps)
	// prev = 0
	// Data sector 6 (root directory data)
	rootMap[4] = 6
	rootMap[5] = 0
	img.SetSector(5, rootMap)

	// Root directory data (sector 6)
	// First 23 bytes = parent entry (header), then file entries
	dirData := make([]byte, sectorSize)
	// Skip first 23 bytes (parent entry)
	// Add one file entry at byte 23
	pos := EntrySize
	dirData[pos] = FlagInUse // flags
	// Map sector = 7
	dirData[pos+1] = 7
	dirData[pos+2] = 0
	// File size = 11 (3 bytes LE)
	dirData[pos+3] = 11
	dirData[pos+4] = 0
	dirData[pos+5] = 0
	// Name: "TEST    COM"
	copy(dirData[pos+6:pos+17], []byte("TEST    COM"))
	img.SetSector(6, dirData)

	// File map sector (sector 7)
	fileMap := make([]byte, sectorSize)
	// Data sector = 8
	fileMap[4] = 8
	fileMap[5] = 0
	img.SetSector(7, fileMap)

	// File data (sector 8)
	fileDataSec := make([]byte, sectorSize)
	copy(fileDataSec[:11], []byte("Hello World"))
	img.SetSector(8, fileDataSec)

	return img
}

func TestIsSpartaDOS(t *testing.T) {
	img := buildSpartaImage()
	if !IsSpartaDOS(img) {
		t.Error("should detect SpartaDOS")
	}
}

func TestIsSpartaDOSNegative(t *testing.T) {
	hdr := atr.EncodeHeader(128, 720)
	data := make([]byte, 720*128)
	raw := append(hdr, data...)
	img, _ := atr.LoadImageFromBytes(raw)
	if IsSpartaDOS(img) {
		t.Error("blank image should not be SpartaDOS")
	}
}

func TestParseSuperblock(t *testing.T) {
	img := buildSpartaImage()
	sb, err := ParseSuperblock(img)
	if err != nil {
		t.Fatal(err)
	}
	if sb.VolName != "TESTDISK" {
		t.Errorf("VolName = %q", sb.VolName)
	}
	if sb.RootMap != 5 {
		t.Errorf("RootMap = %d, want 5", sb.RootMap)
	}
	if sb.TotalSectors != 720 {
		t.Errorf("TotalSectors = %d, want 720", sb.TotalSectors)
	}
	if sb.SectorSize != 128 {
		t.Errorf("SectorSize = %d, want 128", sb.SectorSize)
	}
}

func TestParseDirectory(t *testing.T) {
	img := buildSpartaImage()
	sb, _ := ParseSuperblock(img)
	entries, err := ParseDirectory(img, sb.RootMap)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].PrettyName() != "TEST.COM" {
		t.Errorf("name = %q", entries[0].PrettyName())
	}
	if entries[0].FileSize != 11 {
		t.Errorf("size = %d, want 11", entries[0].FileSize)
	}
}

func TestExtractFile(t *testing.T) {
	img := buildSpartaImage()
	sb, _ := ParseSuperblock(img)
	entries, _ := ParseDirectory(img, sb.RootMap)

	data, err := ExtractFile(img, &entries[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "Hello World" {
		t.Errorf("data = %q", data)
	}
}

func TestFormatName(t *testing.T) {
	cases := []struct {
		input    string
		expected string
	}{
		{"HELLO   TXT", "HELLO.TXT"},
		{"CONFIG  SYS", "CONFIG.SYS"},
		{"NOEXT      ", "NOEXT"},
		{"DOS        ", "DOS"},
	}
	for _, tc := range cases {
		got := FormatName([]byte(tc.input))
		if got != tc.expected {
			t.Errorf("FormatName(%q) = %q, want %q", tc.input, got, tc.expected)
		}
	}
}
