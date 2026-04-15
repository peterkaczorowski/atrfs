// Package directory handles DOS 2.0/2.5/MyDOS/LiteDOS VTOC and directory parsing.
package directory

import (
	"fmt"
	"strings"

	"atrfs/internal/atr"
	"atrfs/internal/logutil"
)

// Standard DOS 2.0/2.5 layout constants.
const (
	VtocSector    = 360
	DirFirstSec   = 361
	DirSectors    = 8
	MaxDirEntries = 64
	EntrySize     = 16

	// DOS 2.5 extended VTOC
	Vtoc2Sector = 1024
)

// Flag bits in directory entry byte 0.
const (
	FlagOpenWrite = 0x01
	FlagDOS2      = 0x02
	FlagMyDOS     = 0x04
	FlagDirectory = 0x10 // MyDOS subdirectory
	FlagLocked    = 0x20
	FlagInUse     = 0x40
	FlagDeleted   = 0x80
)

// LitedosParams holds scaling parameters for a given LiteDOS cluster size.
type LitedosParams struct {
	MaxSectors int
	MaxFiles   int
	VtocStart  int
}

var litedosScaling = map[int]LitedosParams{
	1:  {1024, 8, 360},
	2:  {2048, 24, 360},
	4:  {4096, 56, 360},
	8:  {8192, 120, 352},
	16: {16384, 248, 352},
	32: {32768, 504, 320},
	64: {65535, 1016, 256},
}

// DirEntry is one 16-byte DOS 2.0/2.5/MyDOS directory entry.
type DirEntry struct {
	Flags       byte
	SectorCount int
	StartSector int
	Name83      string // 11 chars: 8-char name + 3-char ext, space-padded
	EntryIndex  int
}

// IsDeleted returns true if the entry is deleted or empty.
func (e *DirEntry) IsDeleted() bool {
	return e.Flags&FlagDeleted != 0 || e.Flags == 0
}

// IsInUse returns true if the entry is active and not deleted.
func (e *DirEntry) IsInUse() bool {
	return e.Flags&FlagInUse != 0 && !e.IsDeleted()
}

// IsLocked returns true if the entry is locked.
func (e *DirEntry) IsLocked() bool {
	return e.Flags&FlagLocked != 0
}

// IsDirectory returns true if the entry is a MyDOS subdirectory.
func (e *DirEntry) IsDirectory() bool {
	return e.Flags&FlagDirectory != 0
}

// IsMyDOS returns true if the entry has the MyDOS flag.
func (e *DirEntry) IsMyDOS() bool {
	return e.Flags&FlagMyDOS != 0
}

// PrettyName formats NAME83 as "NAME.EXT".
func (e *DirEntry) PrettyName() string {
	name := strings.TrimRight(e.Name83[:8], " ")
	ext := strings.TrimRight(e.Name83[8:11], " ")
	if ext != "" {
		return name + "." + ext
	}
	return name
}

// VtocInfo holds Volume Table of Contents information.
type VtocInfo struct {
	DOSType       string // "dos1", "dos2", "dos25", "mydos", "litedos"
	TotalSecs     int
	FreeSectors   int
	Bitmap        []byte
	BitmapSize    int // number of bits
	VtocSector    int
	ClusterSize   int // sectors per cluster (1 for DOS 2.x/MyDOS, 1-64 for LiteDOS)
	MaxDirEntries int // max files in directory

	// LiteDOS internal tracking for partial cluster allocation
	LitedosPartial []int
	// LiteDOS internal tracking for freed sectors per cluster
	LitedosFreed map[int]map[int]bool
}

// ParseEntry parses a single 16-byte directory entry.
func ParseEntry(buf []byte, index int) (DirEntry, error) {
	if len(buf) != EntrySize {
		return DirEntry{}, fmt.Errorf("entry must be exactly %d bytes, got %d", EntrySize, len(buf))
	}
	flags := buf[0]
	sectorCount := int(buf[1]) | (int(buf[2]) << 8)
	startSector := int(buf[3]) | (int(buf[4]) << 8)
	name83 := string(buf[5:16])
	return DirEntry{
		Flags: flags, SectorCount: sectorCount, StartSector: startSector,
		Name83: name83, EntryIndex: index,
	}, nil
}

// ParseVtoc parses the VTOC from sector 360. Detects DOS type.
func ParseVtoc(img *atr.Image) (*VtocInfo, error) {
	if img.SectorCount() < VtocSector {
		return nil, fmt.Errorf("image too small for VTOC: %d sectors", img.SectorCount())
	}

	vtocData, err := img.GetSector(VtocSector)
	if err != nil {
		return nil, err
	}

	signature := vtocData[0]
	totalSectors := int(vtocData[1]) | (int(vtocData[2]) << 8)
	freeSectors := int(vtocData[3]) | (int(vtocData[4]) << 8)

	// LiteDOS: bits 7-6 of byte 0 == %01 (0x40-0x7F)
	if (signature & 0xC0) == 0x40 {
		return parseLitedosVtoc(img, vtocData, signature, totalSectors, freeSectors)
	}

	var dosType string
	switch {
	case signature == 1:
		dosType = "dos1"
	case signature == 2:
		if img.SectorCount() > 943 {
			dosType = "dos25"
		} else {
			dosType = "dos2"
		}
	case signature > 2 && signature < 0x80:
		dosType = "mydos"
	default:
		return nil, fmt.Errorf("unrecognized VTOC signature: 0x%02X", signature)
	}

	bitmapStart := 10
	bitmapBytesInVtoc := 90
	if img.SectorSize()-bitmapStart < bitmapBytesInVtoc {
		bitmapBytesInVtoc = img.SectorSize() - bitmapStart
	}
	bitmap := make([]byte, bitmapBytesInVtoc)
	copy(bitmap, vtocData[bitmapStart:bitmapStart+bitmapBytesInVtoc])
	bitmapSize := bitmapBytesInVtoc * 8

	if dosType == "dos25" && img.SectorCount() >= Vtoc2Sector {
		vtoc2Data, err := img.GetSector(Vtoc2Sector)
		if err != nil {
			logutil.Warn("Could not read DOS 2.5 extended VTOC at sector %d", Vtoc2Sector)
		} else {
			extraBytes := 48
			if img.SectorSize() < extraBytes {
				extraBytes = img.SectorSize()
			}
			bitmap = append(bitmap, vtoc2Data[:extraBytes]...)
			bitmapSize = (bitmapBytesInVtoc + extraBytes) * 8
		}
	}

	return &VtocInfo{
		DOSType: dosType, TotalSecs: totalSectors, FreeSectors: freeSectors,
		Bitmap: bitmap, BitmapSize: bitmapSize, VtocSector: VtocSector,
		ClusterSize: 1, MaxDirEntries: MaxDirEntries,
	}, nil
}

// LitedosScalingTable returns the LiteDOS scaling table for use by other packages.
func LitedosScalingTable() map[int]LitedosParams {
	return litedosScaling
}

// parseLitedosVtoc parses a LiteDOS-SE VTOC.
// LiteDOS VTOC byte 0: bits 7-6 = %01, bits 5-0 = cluster_size - 1.
// Bitmap at bytes 10+ is cluster-based (1 bit per cluster).
func parseLitedosVtoc(img *atr.Image, vtocData []byte, signature byte, totalSectors, freeSectors int) (*VtocInfo, error) {
	clusterSize := int(signature&0x3F) + 1

	// Get scaling parameters if available
	maxFiles := MaxDirEntries
	vtocStart := VtocSector
	if params, ok := litedosScaling[clusterSize]; ok {
		maxFiles = params.MaxFiles
		vtocStart = params.VtocStart
	} else {
		logutil.Warn("Unusual LiteDOS cluster size: %d (not in scaling table)", clusterSize)
	}

	// Extract cluster bitmap from VTOC bytes 10+
	bitmapStart := 10
	bitmapBytesInVtoc := img.SectorSize() - bitmapStart
	if bitmapBytesInVtoc > 118 {
		bitmapBytesInVtoc = 118
	}
	bitmap := make([]byte, bitmapBytesInVtoc)
	copy(bitmap, vtocData[bitmapStart:bitmapStart+bitmapBytesInVtoc])

	// Bitmap size in bits = number of clusters
	totalClusters := (totalSectors + clusterSize - 1) / clusterSize

	return &VtocInfo{
		DOSType:       "litedos",
		TotalSecs:     totalSectors,
		FreeSectors:   freeSectors,
		Bitmap:        bitmap,
		BitmapSize:    totalClusters,
		VtocSector:    vtocStart,
		ClusterSize:   clusterSize,
		MaxDirEntries: maxFiles,
	}, nil
}

// IsClusterFree checks if a cluster is free in a LiteDOS bitmap. Bit=1 means free.
func IsClusterFree(bitmap []byte, cluster int) bool {
	byteIdx := cluster >> 3
	if byteIdx >= len(bitmap) {
		return false
	}
	bit := byte(128) >> uint(cluster&7)
	return bitmap[byteIdx]&bit != 0
}

// MarkClusterUsed clears a cluster's bit in the bitmap.
func MarkClusterUsed(bitmap []byte, cluster int) {
	byteIdx := cluster >> 3
	if byteIdx >= len(bitmap) {
		return
	}
	bit := byte(128) >> uint(cluster&7)
	bitmap[byteIdx] &^= bit
}

// MarkClusterFree sets a cluster's bit in the bitmap.
func MarkClusterFree(bitmap []byte, cluster int) {
	byteIdx := cluster >> 3
	if byteIdx >= len(bitmap) {
		return
	}
	bit := byte(128) >> uint(cluster&7)
	bitmap[byteIdx] |= bit
}

// SectorToCluster converts a sector number to its cluster number.
func SectorToCluster(sector, clusterSize int) int {
	return sector / clusterSize
}

// ClusterToSector converts a cluster number to its first sector number.
func ClusterToSector(cluster, clusterSize int) int {
	return cluster * clusterSize
}

// IsSectorFree checks if a sector is free in the bitmap. Bit=1 means free.
func IsSectorFree(bitmap []byte, sector int) bool {
	byteIdx := sector >> 3
	if byteIdx >= len(bitmap) {
		return false
	}
	bit := byte(128) >> uint(sector&7)
	return bitmap[byteIdx]&bit != 0
}

// MarkSectorUsed clears a sector's bit in the bitmap.
func MarkSectorUsed(bitmap []byte, sector int) {
	byteIdx := sector >> 3
	if byteIdx >= len(bitmap) {
		return
	}
	bit := byte(128) >> uint(sector&7)
	bitmap[byteIdx] &^= bit
}

// MarkSectorFree sets a sector's bit in the bitmap.
func MarkSectorFree(bitmap []byte, sector int) {
	byteIdx := sector >> 3
	if byteIdx >= len(bitmap) {
		return
	}
	bit := byte(128) >> uint(sector&7)
	bitmap[byteIdx] |= bit
}

// CountFreeSectors counts free sectors in the bitmap.
func CountFreeSectors(bitmap []byte, maxSector int) int {
	count := 0
	for s := 0; s <= maxSector; s++ {
		if IsSectorFree(bitmap, s) {
			count++
		}
	}
	return count
}

// ParseDirectory reads directory sectors and returns active entries.
// maxEntries controls how many entries to scan (64 for DOS 2.x/MyDOS,
// variable for LiteDOS depending on cluster size).
func ParseDirectory(img *atr.Image, maxEntries int) ([]DirEntry, error) {
	if maxEntries <= 0 {
		maxEntries = MaxDirEntries
	}
	entriesPerSec := img.SectorSize() / EntrySize
	dirSectorsNeeded := (maxEntries + entriesPerSec - 1) / entriesPerSec

	var entries []DirEntry
	for dirIdx := 0; dirIdx < dirSectorsNeeded; dirIdx++ {
		sectorNum := DirFirstSec + dirIdx
		if sectorNum > img.SectorCount() {
			break
		}
		sectorData, err := img.GetSector(sectorNum)
		if err != nil {
			return nil, err
		}
		for i := 0; i < entriesPerSec; i++ {
			globalIdx := dirIdx*entriesPerSec + i
			if globalIdx >= maxEntries {
				break
			}
			ofs := i * EntrySize
			entry, err := ParseEntry(sectorData[ofs:ofs+EntrySize], globalIdx)
			if err != nil {
				return nil, err
			}
			if entry.Flags == 0 {
				return entries, nil
			}
			if entry.IsInUse() && !entry.IsDeleted() {
				entries = append(entries, entry)
			}
		}
	}
	return entries, nil
}

// DetectDOSType returns the DOS type string ("dos1", "dos2", "dos25", "mydos", "litedos") or empty if not detectable.
func DetectDOSType(img *atr.Image) string {
	if img.SectorCount() < VtocSector {
		return ""
	}
	vtoc, err := ParseVtoc(img)
	if err != nil {
		return ""
	}
	return vtoc.DOSType
}
