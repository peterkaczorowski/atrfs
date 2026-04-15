package directory

import (
	"testing"

	"atrfs/internal/atr"
)

func makeEntry(flags byte, secCount, startSec int, name string) []byte {
	buf := make([]byte, EntrySize)
	buf[0] = flags
	buf[1] = byte(secCount & 0xFF)
	buf[2] = byte(secCount >> 8)
	buf[3] = byte(startSec & 0xFF)
	buf[4] = byte(startSec >> 8)
	padded := name
	for len(padded) < 11 {
		padded += " "
	}
	copy(buf[5:16], padded[:11])
	return buf
}

func TestParseEntryBasic(t *testing.T) {
	buf := makeEntry(FlagInUse|FlagDOS2, 5, 100, "HELLO   TXT")
	e, err := ParseEntry(buf, 0)
	if err != nil {
		t.Fatal(err)
	}
	if e.PrettyName() != "HELLO.TXT" {
		t.Errorf("PrettyName = %q, want HELLO.TXT", e.PrettyName())
	}
	if e.SectorCount != 5 {
		t.Errorf("SectorCount = %d, want 5", e.SectorCount)
	}
	if e.StartSector != 100 {
		t.Errorf("StartSector = %d, want 100", e.StartSector)
	}
	if !e.IsInUse() {
		t.Error("should be in use")
	}
	if e.IsLocked() {
		t.Error("should not be locked")
	}
}

func TestParseEntryLocked(t *testing.T) {
	buf := makeEntry(FlagInUse|FlagLocked|FlagDOS2, 1, 50, "CONFIG  SYS")
	e, _ := ParseEntry(buf, 0)
	if !e.IsLocked() {
		t.Error("should be locked")
	}
	if e.PrettyName() != "CONFIG.SYS" {
		t.Errorf("PrettyName = %q, want CONFIG.SYS", e.PrettyName())
	}
}

func TestParseEntryDeleted(t *testing.T) {
	buf := makeEntry(FlagDeleted|FlagInUse|FlagDOS2, 1, 50, "OLD     COM")
	e, _ := ParseEntry(buf, 0)
	if !e.IsDeleted() {
		t.Error("should be deleted")
	}
	if e.IsInUse() {
		t.Error("deleted entry should not be in use")
	}
}

func TestParseEntryEmpty(t *testing.T) {
	buf := make([]byte, EntrySize)
	e, _ := ParseEntry(buf, 0)
	if !e.IsDeleted() {
		t.Error("zero flags should be deleted")
	}
}

func TestBitmapOps(t *testing.T) {
	bitmap := make([]byte, 16)
	// Initially all zero (all used)
	if IsSectorFree(bitmap, 10) {
		t.Error("sector 10 should be used initially")
	}

	MarkSectorFree(bitmap, 10)
	if !IsSectorFree(bitmap, 10) {
		t.Error("sector 10 should be free after marking")
	}

	MarkSectorUsed(bitmap, 10)
	if IsSectorFree(bitmap, 10) {
		t.Error("sector 10 should be used after marking")
	}
}

func TestCountFreeSectors(t *testing.T) {
	bitmap := make([]byte, 16)
	MarkSectorFree(bitmap, 5)
	MarkSectorFree(bitmap, 10)
	MarkSectorFree(bitmap, 15)
	count := CountFreeSectors(bitmap, 20)
	if count != 3 {
		t.Errorf("count = %d, want 3", count)
	}
}

func blankSDImage(sectorCount int) *atr.Image {
	hdr := atr.EncodeHeader(128, sectorCount)
	data := make([]byte, sectorCount*128)
	raw := append(hdr, data...)
	img, _ := atr.LoadImageFromBytes(raw)
	return img
}

func TestParseVtocBlank(t *testing.T) {
	img := blankSDImage(720)

	// Write a minimal VTOC
	vtoc := make([]byte, 128)
	vtoc[0] = 2 // DOS 2.0 signature
	vtoc[1] = 0xB0
	vtoc[2] = 0x02 // total = 688
	vtoc[3] = 0xB0
	vtoc[4] = 0x02 // free = 688
	img.SetSector(VtocSector, vtoc)

	vi, err := ParseVtoc(img)
	if err != nil {
		t.Fatal(err)
	}
	if vi.DOSType != "dos2" {
		t.Errorf("DOSType = %q, want dos2", vi.DOSType)
	}
	if vi.TotalSecs != 688 {
		t.Errorf("TotalSecs = %d, want 688", vi.TotalSecs)
	}
}

func TestParseDirectoryEmpty(t *testing.T) {
	img := blankSDImage(720)

	// Write VTOC
	vtoc := make([]byte, 128)
	vtoc[0] = 2
	img.SetSector(VtocSector, vtoc)

	entries, err := ParseDirectory(img, MaxDirEntries)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("expected 0 entries, got %d", len(entries))
	}
}

func TestParseDirectoryWithFiles(t *testing.T) {
	img := blankSDImage(720)

	// Write VTOC
	vtoc := make([]byte, 128)
	vtoc[0] = 2
	img.SetSector(VtocSector, vtoc)

	// Write 2 entries in first dir sector
	dirSec := make([]byte, 128)
	e1 := makeEntry(FlagInUse|FlagDOS2, 3, 100, "HELLO   TXT")
	e2 := makeEntry(FlagInUse|FlagDOS2, 5, 200, "TEST    COM")
	copy(dirSec[0:EntrySize], e1)
	copy(dirSec[EntrySize:EntrySize*2], e2)
	img.SetSector(DirFirstSec, dirSec)

	entries, err := ParseDirectory(img, MaxDirEntries)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}
	if entries[0].PrettyName() != "HELLO.TXT" {
		t.Errorf("entry 0 name = %q", entries[0].PrettyName())
	}
	if entries[1].PrettyName() != "TEST.COM" {
		t.Errorf("entry 1 name = %q", entries[1].PrettyName())
	}
}
