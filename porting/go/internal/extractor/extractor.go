// Package extractor handles file extraction from DOS 2.0/2.5/MyDOS ATR images
// by following linked sector chains.
package extractor

import (
	"atrfs/internal/atr"
	"atrfs/internal/directory"
)

// DataPerSector returns usable data bytes per sector (last 3 bytes are link info).
func DataPerSector(sectorSize int) int {
	return sectorSize - 3
}

// ExtractFile extracts file data by following the sector chain.
func ExtractFile(img *atr.Image, entry *directory.DirEntry) ([]byte, error) {
	if entry.StartSector < 1 {
		return nil, nil
	}

	secSize := img.SectorSize()
	linkOfs := secSize - 3
	isMyDOSLarge := entry.IsMyDOS() && img.SectorCount() > 1023

	var out []byte
	sector := entry.StartSector
	visited := map[int]bool{}

	for sector != 0 {
		if sector < 1 || sector > img.SectorCount() {
			break
		}
		if visited[sector] {
			break
		}
		visited[sector] = true

		secData, err := img.GetSector(sector)
		if err != nil {
			return nil, err
		}

		linkHi := int(secData[linkOfs])
		linkLo := int(secData[linkOfs+1])
		byteCount := int(secData[linkOfs+2])

		rawLink := (linkHi << 8) | linkLo
		var nextSector int
		if isMyDOSLarge {
			nextSector = rawLink
		} else {
			nextSector = rawLink & 0x3FF // 10-bit
		}

		if byteCount > linkOfs {
			byteCount = linkOfs
		}
		out = append(out, secData[:byteCount]...)
		sector = nextSector
	}

	return out, nil
}

// FileSize returns exact file size by following the sector chain.
func FileSize(img *atr.Image, entry *directory.DirEntry) (int, error) {
	if entry.StartSector < 1 {
		return 0, nil
	}

	secSize := img.SectorSize()
	linkOfs := secSize - 3
	isMyDOSLarge := entry.IsMyDOS() && img.SectorCount() > 1023

	total := 0
	sector := entry.StartSector
	visited := map[int]bool{}

	for sector != 0 {
		if sector < 1 || sector > img.SectorCount() {
			break
		}
		if visited[sector] {
			break
		}
		visited[sector] = true

		secData, err := img.GetSector(sector)
		if err != nil {
			return 0, err
		}

		linkHi := int(secData[linkOfs])
		linkLo := int(secData[linkOfs+1])
		byteCount := int(secData[linkOfs+2])

		rawLink := (linkHi << 8) | linkLo
		var nextSector int
		if isMyDOSLarge {
			nextSector = rawLink
		} else {
			nextSector = rawLink & 0x3FF
		}

		if byteCount > linkOfs {
			byteCount = linkOfs
		}
		total += byteCount
		sector = nextSector
	}

	return total, nil
}

// GetSectorChain returns the list of sectors used by a file.
func GetSectorChain(img *atr.Image, entry *directory.DirEntry) ([]int, error) {
	if entry.StartSector < 1 {
		return nil, nil
	}

	secSize := img.SectorSize()
	linkOfs := secSize - 3
	isMyDOSLarge := entry.IsMyDOS() && img.SectorCount() > 1023

	var chain []int
	sector := entry.StartSector
	visited := map[int]bool{}

	for sector != 0 {
		if sector < 1 || sector > img.SectorCount() {
			break
		}
		if visited[sector] {
			break
		}
		visited[sector] = true
		chain = append(chain, sector)

		secData, err := img.GetSector(sector)
		if err != nil {
			return nil, err
		}

		linkHi := int(secData[linkOfs])
		linkLo := int(secData[linkOfs+1])
		rawLink := (linkHi << 8) | linkLo
		if isMyDOSLarge {
			sector = rawLink
		} else {
			sector = rawLink & 0x3FF
		}
	}

	return chain, nil
}
