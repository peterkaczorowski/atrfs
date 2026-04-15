// Package testutil provides synthetic ATR image builders for tests.
package testutil

import (
	"strings"

	"atrfs/internal/atr"
	"atrfs/internal/directory"
	"atrfs/internal/extractor"
)

// BuildBlankSDImage creates a blank 128-byte/sector ATR image with initialized VTOC.
func BuildBlankSDImage(sectorCount int) *atr.Image {
	sectorSize := 128
	data := make([]byte, sectorCount*sectorSize)

	vtocOfs := (directory.VtocSector - 1) * sectorSize
	data[vtocOfs+0] = 2 // DOS 2.0 signature
	totalAlloc := sectorCount - 13
	data[vtocOfs+1] = byte(totalAlloc & 0xFF)
	data[vtocOfs+2] = byte(totalAlloc >> 8)
	data[vtocOfs+3] = byte(totalAlloc & 0xFF)
	data[vtocOfs+4] = byte(totalAlloc >> 8)

	// Initialize bitmap: all sectors free
	for s := 0; s < sectorCount; s++ {
		byteIdx := s >> 3
		bit := byte(128) >> uint(s&7)
		if vtocOfs+10+byteIdx < len(data) {
			data[vtocOfs+10+byteIdx] |= bit
		}
	}

	// Mark system sectors as used
	systemSectors := []int{0, 1, 2, 3, directory.VtocSector}
	for i := 0; i < directory.DirSectors; i++ {
		systemSectors = append(systemSectors, directory.DirFirstSec+i)
	}
	for _, s := range systemSectors {
		if s < sectorCount {
			byteIdx := s >> 3
			bit := byte(128) >> uint(s&7)
			if vtocOfs+10+byteIdx < len(data) {
				data[vtocOfs+10+byteIdx] &^= bit
			}
		}
	}

	header := atr.Header{
		SectorSize:    sectorSize,
		SectorCount:   sectorCount,
		ImageDataSize: sectorCount * sectorSize,
	}
	return &atr.Image{Path: "<synthetic>", Header: header, Data: data}
}

// AddFileToImage adds a file to a blank SD image (simple linear allocation).
func AddFileToImage(img *atr.Image, name string, fileData []byte) {
	sectorSize := img.SectorSize()
	dps := extractor.DataPerSector(sectorSize)
	vtocOfs := (directory.VtocSector - 1) * sectorSize

	// Find first free sector
	allocSector := func() int {
		for s := 4; s < img.SectorCount(); s++ {
			// Skip system sectors
			if s == directory.VtocSector {
				continue
			}
			if s >= directory.DirFirstSec && s < directory.DirFirstSec+directory.DirSectors {
				continue
			}
			byteIdx := s >> 3
			bit := byte(128) >> uint(s&7)
			if vtocOfs+10+byteIdx < len(img.Data) && img.Data[vtocOfs+10+byteIdx]&bit != 0 {
				// Mark used
				img.Data[vtocOfs+10+byteIdx] &^= bit
				return s
			}
		}
		return -1
	}

	// Allocate and write sectors
	var sectors []int
	pos := 0
	for pos < len(fileData) || len(sectors) == 0 {
		sec := allocSector()
		if sec < 0 {
			break
		}
		sectors = append(sectors, sec)

		chunk := dps
		if pos+chunk > len(fileData) {
			chunk = len(fileData) - pos
		}
		if chunk < 0 {
			chunk = 0
		}
		pos += chunk
		if chunk == 0 && len(fileData) == 0 {
			break
		}
	}

	// Write sector data with links
	pos = 0
	for i, sec := range sectors {
		chunk := dps
		if pos+chunk > len(fileData) {
			chunk = len(fileData) - pos
		}
		if chunk < 0 {
			chunk = 0
		}

		buf := make([]byte, sectorSize)
		if chunk > 0 {
			copy(buf[:chunk], fileData[pos:pos+chunk])
		}

		nextSec := 0
		if i+1 < len(sectors) {
			nextSec = sectors[i+1]
		}

		entryIdx := 0 // simplified
		buf[sectorSize-3] = byte((entryIdx << 2) | ((nextSec >> 8) & 0x03))
		buf[sectorSize-2] = byte(nextSec & 0xFF)
		buf[sectorSize-1] = byte(chunk)
		img.SetSector(sec, buf)
		pos += chunk
	}

	// Find free directory slot and write entry
	dirEntryCount := 0
	for d := 0; d < directory.DirSectors; d++ {
		secNum := directory.DirFirstSec + d
		secData, _ := img.GetSector(secNum)
		for i := 0; i < 8; i++ {
			ofs := i * directory.EntrySize
			if secData[ofs] == 0 {
				// Write entry here
				entry := make([]byte, directory.EntrySize)
				entry[0] = directory.FlagInUse | directory.FlagDOS2

				secCount := len(sectors)
				entry[1] = byte(secCount & 0xFF)
				entry[2] = byte(secCount >> 8)

				startSec := 0
				if len(sectors) > 0 {
					startSec = sectors[0]
				}
				entry[3] = byte(startSec & 0xFF)
				entry[4] = byte(startSec >> 8)

				name83 := FormatName83(name)
				copy(entry[5:16], name83)

				newSec := make([]byte, sectorSize)
				copy(newSec, secData)
				copy(newSec[ofs:ofs+directory.EntrySize], entry)
				img.SetSector(secNum, newSec)

				// Update VTOC free count
				freeCount := 0
				for s := 0; s < img.SectorCount(); s++ {
					byteIdx := s >> 3
					bit := byte(128) >> uint(s&7)
					if vtocOfs+10+byteIdx < len(img.Data) && img.Data[vtocOfs+10+byteIdx]&bit != 0 {
						freeCount++
					}
				}
				img.Data[vtocOfs+3] = byte(freeCount & 0xFF)
				img.Data[vtocOfs+4] = byte(freeCount >> 8)
				return
			}
			if secData[ofs]&directory.FlagDeleted != 0 || secData[ofs]&directory.FlagInUse == 0 {
				continue // skip deleted
			}
			dirEntryCount++
		}
	}
}

// FormatName83 converts "NAME.EXT" to 11-byte space-padded format.
func FormatName83(name string) []byte {
	parts := strings.SplitN(strings.ToUpper(name), ".", 2)
	base := parts[0]
	ext := ""
	if len(parts) > 1 {
		ext = parts[1]
	}
	for len(base) < 8 {
		base += " "
	}
	for len(ext) < 3 {
		ext += " "
	}
	return []byte(base[:8] + ext[:3])
}

// BuildSDImageWithFiles creates an SD image with the given files.
func BuildSDImageWithFiles(files []struct{ Name string; Data []byte }) *atr.Image {
	img := BuildBlankSDImage(720)
	for _, f := range files {
		AddFileToImage(img, f.Name, f.Data)
	}
	return img
}

// ImageToATRBytes encodes an image to ATR bytes.
func ImageToATRBytes(img *atr.Image) []byte {
	return atr.EncodeImage(img)
}

// BuildBlankLiteDOSImage creates a blank LiteDOS-SE ATR image with initialized VTOC.
func BuildBlankLiteDOSImage(sectorCount, sectorSize, clusterSize int) *atr.Image {
	data := make([]byte, sectorCount*sectorSize)

	vtocOfs := (directory.VtocSector - 1) * sectorSize

	// Byte 0: LiteDOS ID (bits 7-6 = 01) + cluster_size - 1 (bits 5-0)
	data[vtocOfs+0] = byte(0x40 | (clusterSize - 1))

	// Bytes 1-2: total sectors
	data[vtocOfs+1] = byte(sectorCount & 0xFF)
	data[vtocOfs+2] = byte(sectorCount >> 8)

	// Initialize cluster bitmap (bytes 10+): all free
	totalClusters := (sectorCount + clusterSize - 1) / clusterSize
	bitmapStart := vtocOfs + 10
	for c := 0; c < totalClusters; c++ {
		byteIdx := c >> 3
		bit := byte(128) >> uint(c&7)
		if bitmapStart+byteIdx < len(data) {
			data[bitmapStart+byteIdx] |= bit
		}
	}

	// Mark system clusters as used
	systemClusters := map[int]bool{}
	systemClusters[0] = true // boot sectors cluster
	for s := 1; s < 4; s++ {
		systemClusters[s/clusterSize] = true
	}
	systemClusters[directory.VtocSector/clusterSize] = true

	// Directory sectors: calculate based on max_files from scaling table
	entriesPerSector := sectorSize / directory.EntrySize
	maxFiles := 24 // default for cluster_size=2
	scalingTable := directory.LitedosScalingTable()
	if params, ok := scalingTable[clusterSize]; ok {
		maxFiles = params.MaxFiles
	}
	dirSectors := (maxFiles*directory.EntrySize + sectorSize - 1) / sectorSize
	for ds := 0; ds < dirSectors; ds++ {
		sec := directory.DirFirstSec + ds
		systemClusters[sec/clusterSize] = true
	}
	_ = entriesPerSector

	for c := range systemClusters {
		if c < totalClusters {
			byteIdx := c >> 3
			bit := byte(128) >> uint(c&7)
			if bitmapStart+byteIdx < len(data) {
				data[bitmapStart+byteIdx] &^= bit
			}
		}
	}

	// Calculate free sectors
	freeClusters := 0
	for c := 0; c < totalClusters; c++ {
		byteIdx := c >> 3
		bit := byte(128) >> uint(c&7)
		if bitmapStart+byteIdx < len(data) && data[bitmapStart+byteIdx]&bit != 0 {
			freeClusters++
		}
	}
	freeSectors := freeClusters * clusterSize

	// Bytes 3-4: free sectors
	data[vtocOfs+3] = byte(freeSectors & 0xFF)
	data[vtocOfs+4] = byte(freeSectors >> 8)

	header := atr.Header{
		SectorSize:    sectorSize,
		SectorCount:   sectorCount,
		ImageDataSize: sectorCount * sectorSize,
	}
	return &atr.Image{Path: "<synthetic-litedos>", Header: header, Data: data}
}
