package extractor

import (
	"testing"

	"atrfs/internal/atr"
	"atrfs/internal/directory"
)

func TestDataPerSector(t *testing.T) {
	if DataPerSector(128) != 125 {
		t.Errorf("SD: got %d, want 125", DataPerSector(128))
	}
	if DataPerSector(256) != 253 {
		t.Errorf("DD: got %d, want 253", DataPerSector(256))
	}
}

// buildChainImage creates an SD image with a single file using a sector chain.
func buildChainImage(data []byte) (*atr.Image, *directory.DirEntry) {
	sectorSize := 128
	sectorCount := 720
	dps := sectorSize - 3
	hdr := atr.EncodeHeader(sectorSize, sectorCount)
	imgData := make([]byte, sectorCount*sectorSize)
	raw := append(hdr, imgData...)
	img, _ := atr.LoadImageFromBytes(raw)

	// Write data as chained sectors starting at sector 4
	startSec := 4
	secCount := 0
	pos := 0
	prevSec := 0
	sectors := []int{}

	for pos < len(data) || secCount == 0 {
		sec := startSec + secCount
		secCount++
		sectors = append(sectors, sec)

		chunk := dps
		if pos+chunk > len(data) {
			chunk = len(data) - pos
		}

		buf := make([]byte, sectorSize)
		if chunk > 0 {
			copy(buf[:chunk], data[pos:pos+chunk])
		}

		nextSec := 0
		if pos+chunk < len(data) {
			nextSec = sec + 1
		}

		// Link bytes: [file_idx<<2 | next>>8, next&0xFF, byteCount]
		buf[sectorSize-3] = byte((0 << 2) | ((nextSec >> 8) & 0x03))
		buf[sectorSize-2] = byte(nextSec & 0xFF)
		buf[sectorSize-1] = byte(chunk)
		img.SetSector(sec, buf)

		pos += chunk
		prevSec = sec
		if chunk == 0 {
			break
		}
	}
	_ = prevSec

	entry := &directory.DirEntry{
		Flags:       directory.FlagInUse | directory.FlagDOS2,
		SectorCount: secCount,
		StartSector: startSec,
		Name83:      "TEST    COM",
		EntryIndex:  0,
	}
	return img, entry
}

func TestExtractSmallFile(t *testing.T) {
	img, entry := buildChainImage([]byte("Hello World"))
	data, err := ExtractFile(img, entry)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "Hello World" {
		t.Errorf("got %q", data)
	}
}

func TestExtractMultiSector(t *testing.T) {
	bigData := make([]byte, 300) // > 125 bytes = 3 sectors
	for i := range bigData {
		bigData[i] = byte(i % 256)
	}
	img, entry := buildChainImage(bigData)
	data, err := ExtractFile(img, entry)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 300 {
		t.Fatalf("len = %d, want 300", len(data))
	}
	for i := range data {
		if data[i] != byte(i%256) {
			t.Fatalf("mismatch at byte %d", i)
		}
	}
}

func TestExtractExactSector(t *testing.T) {
	data := make([]byte, 125) // exactly one sector of data
	for i := range data {
		data[i] = byte(i)
	}
	img, entry := buildChainImage(data)
	out, err := ExtractFile(img, entry)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 125 {
		t.Errorf("len = %d, want 125", len(out))
	}
}

func TestExtractEmpty(t *testing.T) {
	entry := &directory.DirEntry{StartSector: 0}
	hdr := atr.EncodeHeader(128, 720)
	imgData := make([]byte, 720*128)
	raw := append(hdr, imgData...)
	img, _ := atr.LoadImageFromBytes(raw)

	data, err := ExtractFile(img, entry)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 0 {
		t.Errorf("expected empty, got %d bytes", len(data))
	}
}

func TestFileSize(t *testing.T) {
	img, entry := buildChainImage([]byte("Hello World"))
	size, err := FileSize(img, entry)
	if err != nil {
		t.Fatal(err)
	}
	if size != 11 {
		t.Errorf("size = %d, want 11", size)
	}
}

func TestGetSectorChain(t *testing.T) {
	img, entry := buildChainImage(make([]byte, 300))
	chain, err := GetSectorChain(img, entry)
	if err != nil {
		t.Fatal(err)
	}
	if len(chain) != 3 {
		t.Errorf("chain length = %d, want 3", len(chain))
	}
}
