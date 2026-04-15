package atr

import (
	"bytes"
	"testing"
)

func TestParseHeaderSD(t *testing.T) {
	// 720 sectors * 128 bytes = 92160 bytes = 5760 paragraphs
	hdr := EncodeHeader(128, 720)
	h, err := ParseHeader(hdr)
	if err != nil {
		t.Fatal(err)
	}
	if h.SectorSize != 128 {
		t.Errorf("SectorSize = %d, want 128", h.SectorSize)
	}
	if h.SectorCount != 720 {
		t.Errorf("SectorCount = %d, want 720", h.SectorCount)
	}
}

func TestParseHeaderDD(t *testing.T) {
	hdr := EncodeHeader(256, 720)
	h, err := ParseHeader(hdr)
	if err != nil {
		t.Fatal(err)
	}
	if h.SectorSize != 256 {
		t.Errorf("SectorSize = %d, want 256", h.SectorSize)
	}
	if h.SectorCount != 720 {
		t.Errorf("SectorCount = %d, want 720", h.SectorCount)
	}
}

func TestParseHeaderBadMagic(t *testing.T) {
	hdr := make([]byte, HeaderSize)
	hdr[0] = 0xFF
	hdr[1] = 0xFF
	_, err := ParseHeader(hdr)
	if err == nil {
		t.Error("expected error for bad magic")
	}
}

func TestParseHeaderTooShort(t *testing.T) {
	_, err := ParseHeader([]byte{0x96, 0x02})
	if err == nil {
		t.Error("expected error for too-short header")
	}
}

func TestParseHeaderBadSectorSize(t *testing.T) {
	hdr := EncodeHeader(128, 720)
	hdr[4] = 64 // change sector size to 64
	hdr[5] = 0
	_, err := ParseHeader(hdr)
	if err == nil {
		t.Error("expected error for bad sector size")
	}
}

func TestEncodeHeaderSDRoundtrip(t *testing.T) {
	hdr := EncodeHeader(128, 720)
	h, err := ParseHeader(hdr)
	if err != nil {
		t.Fatal(err)
	}
	hdr2 := EncodeHeader(h.SectorSize, h.SectorCount)
	if !bytes.Equal(hdr, hdr2) {
		t.Error("SD header roundtrip mismatch")
	}
}

func TestEncodeHeaderDDRoundtrip(t *testing.T) {
	hdr := EncodeHeader(256, 720)
	h, err := ParseHeader(hdr)
	if err != nil {
		t.Fatal(err)
	}
	hdr2 := EncodeHeader(h.SectorSize, h.SectorCount)
	if !bytes.Equal(hdr, hdr2) {
		t.Error("DD header roundtrip mismatch")
	}
}

func TestLoadSyntheticImage(t *testing.T) {
	// Build a minimal 720-sector SD image
	hdr := EncodeHeader(128, 720)
	data := make([]byte, 720*128)
	data[0] = 0xAA // mark first sector
	raw := append(hdr, data...)

	img, err := LoadImageFromBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	if img.SectorSize() != 128 {
		t.Errorf("SectorSize = %d, want 128", img.SectorSize())
	}
	if img.SectorCount() != 720 {
		t.Errorf("SectorCount = %d, want 720", img.SectorCount())
	}
}

func TestSectorAccess(t *testing.T) {
	hdr := EncodeHeader(128, 720)
	data := make([]byte, 720*128)
	for i := range data[:128] {
		data[i] = byte(i)
	}
	raw := append(hdr, data...)

	img, err := LoadImageFromBytes(raw)
	if err != nil {
		t.Fatal(err)
	}

	sec, err := img.GetSector(1)
	if err != nil {
		t.Fatal(err)
	}
	if sec[0] != 0 || sec[127] != 127 {
		t.Error("sector 1 data mismatch")
	}

	// Out of range
	_, err = img.GetSector(0)
	if err == nil {
		t.Error("expected error for sector 0")
	}
	_, err = img.GetSector(721)
	if err == nil {
		t.Error("expected error for sector 721")
	}
}

func TestSetSector(t *testing.T) {
	hdr := EncodeHeader(128, 720)
	data := make([]byte, 720*128)
	raw := append(hdr, data...)
	img, err := LoadImageFromBytes(raw)
	if err != nil {
		t.Fatal(err)
	}

	newData := make([]byte, 128)
	newData[0] = 0xFF
	if err := img.SetSector(1, newData); err != nil {
		t.Fatal(err)
	}

	sec, _ := img.GetSector(1)
	if sec[0] != 0xFF {
		t.Error("SetSector did not write data")
	}
}

func TestEncodeImageRoundtrip(t *testing.T) {
	hdr := EncodeHeader(128, 720)
	data := make([]byte, 720*128)
	data[42] = 0xBE
	raw := append(hdr, data...)

	img, err := LoadImageFromBytes(raw)
	if err != nil {
		t.Fatal(err)
	}

	encoded := EncodeImage(img)
	if !bytes.Equal(raw, encoded) {
		t.Error("SD encode roundtrip mismatch")
	}
}

func TestEncodeImageDDRoundtrip(t *testing.T) {
	// DD: first 3 sectors as 128 bytes, rest as 256
	hdr := EncodeHeader(256, 10)
	fileData := make([]byte, 3*128+7*256) // 3 boot sectors + 7 full sectors
	fileData[0] = 0xAA
	raw := append(hdr, fileData...)

	img, err := LoadImageFromBytes(raw)
	if err != nil {
		t.Fatal(err)
	}

	encoded := EncodeImage(img)
	if !bytes.Equal(raw, encoded) {
		t.Error("DD encode roundtrip mismatch")
	}
}

func TestClone(t *testing.T) {
	hdr := EncodeHeader(128, 10)
	data := make([]byte, 10*128)
	data[0] = 0x42
	raw := append(hdr, data...)

	img, _ := LoadImageFromBytes(raw)
	clone := img.Clone()

	// Modify original
	img.Data[0] = 0xFF
	if clone.Data[0] != 0x42 {
		t.Error("Clone shares data with original")
	}
}
