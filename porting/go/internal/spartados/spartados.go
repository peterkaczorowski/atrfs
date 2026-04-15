// Package spartados handles SpartaDOS/BW-DOS filesystem reading for ATR images.
//
// Detection via boot sector byte 7 == 0x80.
// Directory entries are 23 bytes. Files use sector map chains.
package spartados

import (
	"fmt"
	"strings"

	"atrfs/internal/atr"
	"atrfs/internal/logutil"
)

// Directory entry flags.
const (
	FlagInUse    = 0x08
	FlagDeleted  = 0x10
	FlagDir      = 0x20
	FlagLocked   = 0x04
	EntrySize    = 23
)

// Superblock holds SpartaDOS boot sector metadata.
type Superblock struct {
	VolName      string
	RootMap      int
	TotalSectors int
	BitmapSector int
	SectorSize   int
}

// Entry is one SpartaDOS directory entry.
type Entry struct {
	Flags      byte
	MapSector  int
	FileSize   int
	Name83     string // 11 chars raw
	Path       string // full path like "DOS/BOOT.COM"
	EntryIndex int
	SectorSz   int // for sector count estimate
}

// PrettyName returns the full path.
func (e *Entry) PrettyName() string { return e.Path }

// IsDirectory returns true if this is a directory entry.
func (e *Entry) IsDirectory() bool { return e.Flags&FlagDir != 0 }

// IsLocked returns true if the entry is locked.
func (e *Entry) IsLocked() bool { return e.Flags&FlagLocked != 0 }

// IsDeleted returns true if the entry is deleted.
func (e *Entry) IsDeleted() bool { return e.Flags&FlagDeleted != 0 }

// IsInUse returns true if in use and not deleted.
func (e *Entry) IsInUse() bool {
	return e.Flags&FlagInUse != 0 && !e.IsDeleted()
}

// StartSector returns the map sector.
func (e *Entry) StartSector() int { return e.MapSector }

// SectorCount estimates the number of data sectors.
func (e *Entry) SectorCount() int {
	if e.FileSize == 0 {
		return 0
	}
	ss := e.SectorSz
	if ss == 0 {
		ss = 128
	}
	return (e.FileSize + ss - 1) / ss
}

func read16(data []byte, offset int) int {
	return int(data[offset]) | (int(data[offset+1]) << 8)
}

func read24(data []byte, offset int) int {
	return int(data[offset]) | (int(data[offset+1]) << 8) | (int(data[offset+2]) << 16)
}

// IsSpartaDOS checks if an image has a SpartaDOS filesystem.
func IsSpartaDOS(img *atr.Image) bool {
	if img.SectorCount() < 6 {
		return false
	}
	boot, err := img.GetSector(1)
	if err != nil {
		return false
	}
	return boot[7] == 0x80
}

// ParseSuperblock parses the SpartaDOS superblock from the boot sector.
func ParseSuperblock(img *atr.Image) (*Superblock, error) {
	boot, err := img.GetSector(1)
	if err != nil {
		return nil, err
	}
	if boot[7] != 0x80 {
		return nil, fmt.Errorf("not a SpartaDOS filesystem (signature mismatch)")
	}

	rootMap := read16(boot, 9)
	totalSectors := read16(boot, 11)
	bitmapSector := read16(boot, 16)
	sectorSize := int(boot[31])
	if sectorSize == 0 {
		sectorSize = 256
	}

	// Volume name: 8 bytes at offset 22
	var volName []byte
	for _, b := range boot[22:30] {
		if b >= 32 && b < 127 {
			volName = append(volName, b)
		}
	}
	volStr := strings.TrimRight(string(volName), " ")

	if sectorSize != img.SectorSize() {
		return nil, fmt.Errorf("SpartaDOS sector size mismatch: superblock=%d, image=%d",
			sectorSize, img.SectorSize())
	}
	if rootMap < 2 || rootMap > img.SectorCount() {
		return nil, fmt.Errorf("invalid root directory map sector: %d", rootMap)
	}

	return &Superblock{
		VolName: volStr, RootMap: rootMap, TotalSectors: totalSectors,
		BitmapSector: bitmapSector, SectorSize: sectorSize,
	}, nil
}

// ReadMapData reads all data from a sector map chain.
func ReadMapData(img *atr.Image, mapSector int) ([]byte, error) {
	var result []byte
	visited := map[int]bool{}

	for mapSector != 0 {
		if visited[mapSector] {
			logutil.Warn("circular map chain at sector %d", mapSector)
			break
		}
		visited[mapSector] = true

		if mapSector < 1 || mapSector > img.SectorCount() {
			logutil.Warn("invalid map sector %d", mapSector)
			break
		}

		m, err := img.GetSector(mapSector)
		if err != nil {
			break
		}

		for s := 4; s < img.SectorSize(); s += 2 {
			sec := read16(m, s)
			if sec == 0 {
				break
			}
			if sec < 1 || sec > img.SectorCount() {
				logutil.Warn("invalid data sector %d in map %d", sec, mapSector)
				break
			}
			secData, err := img.GetSector(sec)
			if err != nil {
				break
			}
			result = append(result, secData...)
		}

		mapSector = read16(m, 0)
	}
	return result, nil
}

// FormatName formats 11-byte SpartaDOS name as "NAME.EXT".
func FormatName(nameBytes []byte) string {
	if len(nameBytes) < 11 {
		return ""
	}
	var cleaned []byte
	for _, b := range nameBytes {
		if b >= 33 && b < 127 {
			cleaned = append(cleaned, b)
		} else if b == 32 {
			cleaned = append(cleaned, ' ')
		} else {
			cleaned = append(cleaned, '_')
		}
	}
	raw := string(cleaned)
	for len(raw) < 11 {
		raw += " "
	}
	base := strings.TrimRight(raw[:8], " ")
	ext := strings.TrimRight(raw[8:11], " ")
	if base == "" {
		return ""
	}
	if ext != "" {
		return base + "." + ext
	}
	return base
}

// ParseDirectory parses a SpartaDOS directory recursively.
func ParseDirectory(img *atr.Image, mapSector int) ([]Entry, error) {
	counter := 0
	return parseDirectoryRecursive(img, mapSector, "", &counter)
}

func parseDirectoryRecursive(img *atr.Image, mapSector int, prefix string, counter *int) ([]Entry, error) {
	data, err := ReadMapData(img, mapSector)
	if err != nil {
		return nil, err
	}

	var entries []Entry
	for i := EntrySize; i+EntrySize <= len(data); i += EntrySize {
		flags := data[i]
		if flags == 0 {
			break
		}
		if flags&FlagInUse == 0 {
			continue
		}
		if flags&FlagDeleted != 0 {
			continue
		}

		isDir := flags&FlagDir != 0
		fmap := read16(data, i+1)
		fsize := read24(data, i+3)
		nameBytes := data[i+6 : i+17]
		name83 := string(nameBytes)
		name := FormatName(nameBytes)
		if name == "" {
			continue
		}

		path := name
		if prefix != "" {
			path = prefix + "/" + name
		}

		entry := Entry{
			Flags: flags, MapSector: fmap, FileSize: fsize,
			Name83: name83, Path: path, EntryIndex: *counter,
			SectorSz: img.SectorSize(),
		}
		*counter++
		entries = append(entries, entry)

		if isDir {
			sub, err := parseDirectoryRecursive(img, fmap, path, counter)
			if err != nil {
				continue
			}
			entries = append(entries, sub...)
		}
	}
	return entries, nil
}

// ExtractFile extracts file data via its sector map chain.
func ExtractFile(img *atr.Image, entry *Entry) ([]byte, error) {
	if entry.IsDirectory() {
		return nil, nil
	}
	data, err := ReadMapData(img, entry.MapSector)
	if err != nil {
		return nil, err
	}
	if len(data) > entry.FileSize {
		data = data[:entry.FileSize]
	}
	return data, nil
}
