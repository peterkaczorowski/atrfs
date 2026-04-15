// Package spartawrite handles SpartaDOS filesystem write operations.
//
// Provides bitmap management, map chain creation/freeing, and
// directory entry manipulation for add/remove/update on SpartaDOS images.
package spartawrite

import (
	"fmt"
	"strings"

	"atrfs/internal/atr"
	"atrfs/internal/spartados"
	"atrfs/internal/writer"
)

// Model is a mutable SpartaDOS filesystem model.
type Model struct {
	Image      *atr.Image
	Superblock *spartados.Superblock
	Bitmap     []byte
	Entries    []spartados.Entry
}

func write16(buf []byte, offset, value int) {
	buf[offset] = byte(value & 0xFF)
	buf[offset+1] = byte((value >> 8) & 0xFF)
}

func write24(buf []byte, offset, value int) {
	buf[offset] = byte(value & 0xFF)
	buf[offset+1] = byte((value >> 8) & 0xFF)
	buf[offset+2] = byte((value >> 16) & 0xFF)
}

func read16(data []byte, offset int) int {
	return int(data[offset]) | (int(data[offset+1]) << 8)
}

// --- Bitmap operations ---

func readBitmap(img *atr.Image, sb *spartados.Superblock) []byte {
	nbmpBytes := (sb.TotalSectors + 7) / 8
	nbmpSectors := (nbmpBytes + img.SectorSize() - 1) / img.SectorSize()
	var bitmap []byte
	for i := 0; i < nbmpSectors; i++ {
		sec, err := img.GetSector(sb.BitmapSector + i)
		if err != nil {
			break
		}
		bitmap = append(bitmap, sec...)
	}
	return bitmap
}

func writeBitmap(img *atr.Image, sb *spartados.Superblock, bitmap []byte) {
	nbmpBytes := (sb.TotalSectors + 7) / 8
	nbmpSectors := (nbmpBytes + img.SectorSize() - 1) / img.SectorSize()
	for i := 0; i < nbmpSectors; i++ {
		start := i * img.SectorSize()
		end := start + img.SectorSize()
		chunk := make([]byte, img.SectorSize())
		if end <= len(bitmap) {
			copy(chunk, bitmap[start:end])
		} else if start < len(bitmap) {
			copy(chunk, bitmap[start:])
		}
		img.SetSector(sb.BitmapSector+i, chunk)
	}
}

func isFree(bitmap []byte, sector int) bool {
	byteIdx := sector >> 3
	if byteIdx >= len(bitmap) {
		return false
	}
	return bitmap[byteIdx]&(128>>uint(sector&7)) != 0
}

func allocSector(bitmap []byte, totalSectors int) (int, error) {
	for sec := 2; sec <= totalSectors; sec++ {
		if isFree(bitmap, sec) {
			byteIdx := sec >> 3
			bitmap[byteIdx] &^= 128 >> uint(sec&7)
			return sec, nil
		}
	}
	return 0, fmt.Errorf("no free sectors available on disk")
}

func freeSector(bitmap []byte, sector int) {
	byteIdx := sector >> 3
	if byteIdx < len(bitmap) {
		bitmap[byteIdx] |= 128 >> uint(sector&7)
	}
}

// --- Map chain operations ---

func freeMapChain(img *atr.Image, bitmap []byte, mapSector int) {
	visited := map[int]bool{}
	for mapSector != 0 {
		if visited[mapSector] || mapSector < 1 || mapSector > img.SectorCount() {
			break
		}
		visited[mapSector] = true
		m, err := img.GetSector(mapSector)
		if err != nil {
			break
		}
		for s := 4; s < img.SectorSize(); s += 2 {
			sec := read16(m, s)
			if sec == 0 {
				break
			}
			if sec >= 1 && sec <= img.SectorCount() {
				freeSector(bitmap, sec)
			}
		}
		nextMap := read16(m, 0)
		freeSector(bitmap, mapSector)
		img.SetSector(mapSector, make([]byte, img.SectorSize()))
		mapSector = nextMap
	}
}

func writeNewMapChain(img *atr.Image, bitmap []byte, totalSectors int, data []byte) (int, error) {
	secSize := img.SectorSize()
	maxDataRefs := (secSize - 4) / 2

	// Split data into sector-sized chunks
	var chunks [][]byte
	for i := 0; i < len(data) || len(chunks) == 0; i += secSize {
		end := i + secSize
		if end > len(data) {
			end = len(data)
		}
		if i >= len(data) {
			chunks = append(chunks, nil)
			break
		}
		chunks = append(chunks, data[i:end])
	}

	firstMap := 0
	prevMapSector := 0
	chunkIdx := 0

	for chunkIdx < len(chunks) {
		mapSec, err := allocSector(bitmap, totalSectors)
		if err != nil {
			return 0, err
		}
		mapData := make([]byte, secSize)
		write16(mapData, 0, 0)
		write16(mapData, 2, prevMapSector)

		if prevMapSector != 0 {
			prevData, _ := img.GetSector(prevMapSector)
			buf := make([]byte, secSize)
			copy(buf, prevData)
			write16(buf, 0, mapSec)
			img.SetSector(prevMapSector, buf)
		}

		if firstMap == 0 {
			firstMap = mapSec
		}

		slot := 4
		refs := 0
		for chunkIdx < len(chunks) && refs < maxDataRefs {
			dataSec, err := allocSector(bitmap, totalSectors)
			if err != nil {
				return 0, err
			}
			secBuf := make([]byte, secSize)
			if chunks[chunkIdx] != nil {
				copy(secBuf, chunks[chunkIdx])
			}
			img.SetSector(dataSec, secBuf)

			write16(mapData, slot, dataSec)
			slot += 2
			refs++
			chunkIdx++
		}

		img.SetSector(mapSec, mapData)
		prevMapSector = mapSec
	}

	return firstMap, nil
}

// --- Directory helpers ---

func getMapDataSectors(img *atr.Image, mapSector int) []int {
	var sectors []int
	visited := map[int]bool{}
	for mapSector != 0 {
		if visited[mapSector] || mapSector < 1 {
			break
		}
		visited[mapSector] = true
		m, err := img.GetSector(mapSector)
		if err != nil {
			break
		}
		for s := 4; s < img.SectorSize(); s += 2 {
			sec := read16(m, s)
			if sec == 0 {
				break
			}
			sectors = append(sectors, sec)
		}
		mapSector = read16(m, 0)
	}
	return sectors
}

func writeDirDataBack(img *atr.Image, rootMap int, dirData []byte) {
	dataSectors := getMapDataSectors(img, rootMap)
	secSize := img.SectorSize()
	pos := 0
	for _, sec := range dataSectors {
		chunk := make([]byte, secSize)
		end := pos + secSize
		if end > len(dirData) {
			end = len(dirData)
		}
		if pos < end {
			copy(chunk, dirData[pos:end])
		}
		img.SetSector(sec, chunk)
		pos += secSize
		if pos >= len(dirData) {
			break
		}
	}
}

func encodeName83(name string) []byte {
	parts := strings.SplitN(strings.ToUpper(name), ".", 2)
	base := parts[0]
	ext := ""
	if len(parts) > 1 {
		ext = parts[1]
	}
	if len(base) > 8 {
		base = base[:8]
	}
	if len(ext) > 3 {
		ext = ext[:3]
	}
	padded := fmt.Sprintf("%-8s%-3s", base, ext)
	return []byte(padded)
}

// --- Model loading ---

// LoadModel creates a deep-copy mutable SpartaDOS model.
func LoadModel(img *atr.Image) (*Model, error) {
	clone := img.Clone()
	sb, err := spartados.ParseSuperblock(clone)
	if err != nil {
		return nil, err
	}
	bitmap := readBitmap(clone, sb)
	entries, err := spartados.ParseDirectory(clone, sb.RootMap)
	if err != nil {
		return nil, err
	}
	return &Model{Image: clone, Superblock: sb, Bitmap: bitmap, Entries: entries}, nil
}

// --- High-level operations ---

// AddFile adds a new file to the root directory.
func AddFile(model *Model, hostData []byte, name string) error {
	if _, err := writer.ValidateName83(name); err != nil {
		return err
	}
	name83Bytes := encodeName83(name)

	for _, e := range model.Entries {
		if strings.ToUpper(e.PrettyName()) == strings.ToUpper(name) {
			return fmt.Errorf("file already exists: %s", e.PrettyName())
		}
	}

	fileMap, err := writeNewMapChain(model.Image, model.Bitmap, model.Superblock.TotalSectors, hostData)
	if err != nil {
		return err
	}

	dirData, err := spartados.ReadMapData(model.Image, model.Superblock.RootMap)
	if err != nil {
		return err
	}
	dirBuf := make([]byte, len(dirData))
	copy(dirBuf, dirData)

	// Find insertion point (after last active entry)
	pos := spartados.EntrySize // skip header
	for pos+spartados.EntrySize <= len(dirBuf) {
		flags := dirBuf[pos]
		if flags == 0 {
			break
		}
		pos += spartados.EntrySize
	}

	// Check capacity
	dataSectors := getMapDataSectors(model.Image, model.Superblock.RootMap)
	capacity := len(dataSectors) * model.Image.SectorSize()
	needed := pos + spartados.EntrySize
	if needed > capacity {
		return fmt.Errorf("root directory is full")
	}

	// Extend if needed
	for len(dirBuf) < pos+spartados.EntrySize {
		dirBuf = append(dirBuf, make([]byte, spartados.EntrySize)...)
	}

	// Write entry
	dirBuf[pos] = spartados.FlagInUse
	write16(dirBuf, pos+1, fileMap)
	write24(dirBuf, pos+3, len(hostData))
	copy(dirBuf[pos+6:pos+17], name83Bytes)

	// Zero-terminate
	if pos+2*spartados.EntrySize <= len(dirBuf) {
		dirBuf[pos+spartados.EntrySize] = 0
	}

	writeDirDataBack(model.Image, model.Superblock.RootMap, dirBuf)

	entries, err := spartados.ParseDirectory(model.Image, model.Superblock.RootMap)
	if err != nil {
		return err
	}
	model.Entries = entries
	return nil
}

// RemoveFile removes a file from the root directory by name.
func RemoveFile(model *Model, name string) error {
	nameUpper := strings.ToUpper(name)
	var found *spartados.Entry
	for i := range model.Entries {
		if strings.ToUpper(model.Entries[i].PrettyName()) == nameUpper {
			found = &model.Entries[i]
			break
		}
	}
	if found == nil {
		return fmt.Errorf("file not found: %s", name)
	}

	freeMapChain(model.Image, model.Bitmap, found.MapSector)

	dirData, err := spartados.ReadMapData(model.Image, model.Superblock.RootMap)
	if err != nil {
		return err
	}
	dirBuf := make([]byte, len(dirData))
	copy(dirBuf, dirData)

	pos := spartados.EntrySize
	for pos+spartados.EntrySize <= len(dirBuf) {
		flags := dirBuf[pos]
		if flags == 0 {
			break
		}
		fmap := read16(dirBuf, pos+1)
		if fmap == found.MapSector {
			dirBuf[pos] = (dirBuf[pos] | spartados.FlagDeleted) &^ spartados.FlagInUse
			break
		}
		pos += spartados.EntrySize
	}

	writeDirDataBack(model.Image, model.Superblock.RootMap, dirBuf)

	entries, err := spartados.ParseDirectory(model.Image, model.Superblock.RootMap)
	if err != nil {
		return err
	}
	model.Entries = entries
	return nil
}

// UpdateFile replaces an existing file's content.
func UpdateFile(model *Model, hostData []byte, name string) error {
	nameUpper := strings.ToUpper(name)
	var found *spartados.Entry
	for i := range model.Entries {
		if strings.ToUpper(model.Entries[i].PrettyName()) == nameUpper {
			found = &model.Entries[i]
			break
		}
	}
	if found == nil {
		return fmt.Errorf("file not found: %s", name)
	}

	originalName := found.PrettyName()
	if err := RemoveFile(model, name); err != nil {
		return err
	}
	return AddFile(model, hostData, originalName)
}

// RebuildImage finalizes the model and encodes as ATR image bytes.
func RebuildImage(model *Model) []byte {
	writeBitmap(model.Image, model.Superblock, model.Bitmap)
	return atr.EncodeImage(model.Image)
}
