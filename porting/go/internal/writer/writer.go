// Package writer handles DOS 2.0 sector allocation, chain writing,
// VTOC updates, directory entry encoding, and image rebuild.
package writer

import (
	"fmt"
	"strings"

	"atrfs/internal/atr"
	"atrfs/internal/directory"
	"atrfs/internal/extractor"
	"atrfs/internal/fsmodel"
)

// ValidateName83 validates and normalizes an 8.3 filename to 11-char space-padded format.
func ValidateName83(name string) (string, error) {
	if name == "" || strings.TrimSpace(name) == "" {
		return "", fmt.Errorf("filename must not be empty")
	}
	parts := strings.SplitN(name, ".", 2)
	base := parts[0]
	ext := ""
	if len(parts) == 2 {
		ext = parts[1]
	}
	// Check for extra dots
	if strings.Count(name, ".") > 1 {
		return "", fmt.Errorf("filename has too many dots: %q", name)
	}
	if base == "" {
		return "", fmt.Errorf("filename has empty base: %q", name)
	}
	if len(base) > 8 {
		return "", fmt.Errorf("filename base too long (max 8): %q", base)
	}
	if len(ext) > 3 {
		return "", fmt.Errorf("filename extension too long (max 3): %q", ext)
	}
	for _, ch := range base + ext {
		if ch < 0x20 || ch > 0x7E {
			return "", fmt.Errorf("non-ASCII character in filename: %q", string(ch))
		}
	}
	padded := fmt.Sprintf("%-8s%-3s", strings.ToUpper(base), strings.ToUpper(ext))
	return padded, nil
}

// AllocateSector finds and allocates a free sector. Returns sector number.
// For LiteDOS, delegates to cluster-based allocation.
func AllocateSector(vtoc *directory.VtocInfo, img *atr.Image) (int, error) {
	if vtoc.DOSType == "litedos" {
		return allocateSectorLitedos(vtoc, img)
	}

	systemSectors := map[int]bool{
		0: true, 1: true, 2: true, 3: true,
		directory.VtocSector: true,
	}
	for i := 0; i < directory.DirSectors; i++ {
		systemSectors[directory.DirFirstSec+i] = true
	}
	if vtoc.DOSType == "dos25" {
		systemSectors[directory.Vtoc2Sector] = true
	}

	maxSector := img.SectorCount()
	if vtoc.BitmapSize < maxSector {
		maxSector = vtoc.BitmapSize
	}
	for sector := 1; sector < maxSector; sector++ {
		if systemSectors[sector] {
			continue
		}
		if directory.IsSectorFree(vtoc.Bitmap, sector) {
			directory.MarkSectorUsed(vtoc.Bitmap, sector)
			vtoc.FreeSectors--
			return sector, nil
		}
	}
	return 0, fmt.Errorf("no free sectors available on disk")
}

// allocateSectorLitedos allocates a sector from a LiteDOS image using cluster bitmap.
func allocateSectorLitedos(vtoc *directory.VtocInfo, img *atr.Image) (int, error) {
	cs := vtoc.ClusterSize

	// Check if we have sectors left in a partially-used cluster
	if len(vtoc.LitedosPartial) > 0 {
		sector := vtoc.LitedosPartial[0]
		vtoc.LitedosPartial = vtoc.LitedosPartial[1:]
		vtoc.FreeSectors--
		return sector, nil
	}

	// Find and allocate a new free cluster (start from cluster 2, skip system)
	totalClusters := vtoc.BitmapSize
	for cluster := 2; cluster < totalClusters; cluster++ {
		if directory.IsClusterFree(vtoc.Bitmap, cluster) {
			directory.MarkClusterUsed(vtoc.Bitmap, cluster)
			firstSector := cluster * cs
			var sectors []int
			for i := 0; i < cs; i++ {
				s := firstSector + i
				if s <= img.SectorCount() {
					sectors = append(sectors, s)
				}
			}
			if len(sectors) == 0 {
				continue
			}
			sector := sectors[0]
			vtoc.LitedosPartial = sectors[1:]
			vtoc.FreeSectors--
			return sector, nil
		}
	}
	return 0, fmt.Errorf("no free sectors available on disk")
}

// FreeSectorsChain frees all sectors in a file's chain.
// For LiteDOS, frees clusters when all sectors in a cluster are freed.
func FreeSectorsChain(model *fsmodel.Model, startSector int, entry *directory.DirEntry) {
	secSize := model.Image.SectorSize()
	linkOfs := secSize - 3
	isMyDOSLarge := entry.IsMyDOS() && model.Image.SectorCount() > 1023

	sector := startSector
	visited := map[int]bool{}
	for sector != 0 {
		if sector < 1 || sector > model.Image.SectorCount() {
			break
		}
		if visited[sector] {
			break
		}
		visited[sector] = true

		secData, err := model.Image.GetSector(sector)
		if err != nil {
			break
		}
		linkHi := int(secData[linkOfs])
		linkLo := int(secData[linkOfs+1])
		rawLink := (linkHi << 8) | linkLo
		var nextSector int
		if isMyDOSLarge {
			nextSector = rawLink
		} else {
			nextSector = rawLink & 0x3FF
		}

		// Clear sector
		model.Image.SetSector(sector, make([]byte, secSize))

		if model.Vtoc.DOSType == "litedos" {
			freeSectorLitedos(model, sector)
		} else {
			directory.MarkSectorFree(model.Vtoc.Bitmap, sector)
		}
		model.Vtoc.FreeSectors++
		sector = nextSector
	}
}

// freeSectorLitedos tracks a freed sector in LiteDOS cluster accounting.
// Frees the cluster in the bitmap when all sectors in the cluster have been freed.
func freeSectorLitedos(model *fsmodel.Model, sector int) {
	cs := model.Vtoc.ClusterSize
	cluster := directory.SectorToCluster(sector, cs)

	// Track freed sectors per cluster
	if model.Vtoc.LitedosFreed == nil {
		model.Vtoc.LitedosFreed = make(map[int]map[int]bool)
	}
	if model.Vtoc.LitedosFreed[cluster] == nil {
		model.Vtoc.LitedosFreed[cluster] = make(map[int]bool)
	}
	model.Vtoc.LitedosFreed[cluster][sector] = true

	// Check if all sectors in this cluster are now free
	firstSector := cluster * cs
	allFree := true
	for s := firstSector; s < firstSector+cs; s++ {
		if s > model.Image.SectorCount() {
			break
		}
		if !model.Vtoc.LitedosFreed[cluster][s] {
			secData, err := model.Image.GetSector(s)
			if err != nil {
				allFree = false
				break
			}
			// Check if sector has any non-zero data
			isEmpty := true
			for _, b := range secData {
				if b != 0 {
					isEmpty = false
					break
				}
			}
			if !isEmpty {
				allFree = false
				break
			}
		}
	}

	if allFree {
		directory.MarkClusterFree(model.Vtoc.Bitmap, cluster)
		delete(model.Vtoc.LitedosFreed, cluster)
	}
}

// WriteSectorChain writes file data as a linked sector chain.
// Returns (startSector, sectorCount).
func WriteSectorChain(model *fsmodel.Model, fileData []byte, entryIndex int) (int, int, error) {
	secSize := model.Image.SectorSize()
	dps := extractor.DataPerSector(secSize)
	use16bit := model.Vtoc.DOSType == "litedos" && model.Image.SectorCount() > 1024

	if len(fileData) == 0 {
		return 0, 0, nil
	}

	fullSectors := len(fileData) / dps
	remainder := len(fileData) % dps
	sectorsNeeded := fullSectors
	if remainder > 0 {
		sectorsNeeded++
	}

	// Allocate sectors
	allocated := make([]int, 0, sectorsNeeded)
	for i := 0; i < sectorsNeeded; i++ {
		sec, err := AllocateSector(model.Vtoc, model.Image)
		if err != nil {
			// Rollback
			if model.Vtoc.DOSType == "litedos" {
				rollbackLitedos(model, allocated)
			} else {
				for _, s := range allocated {
					directory.MarkSectorFree(model.Vtoc.Bitmap, s)
					model.Vtoc.FreeSectors++
				}
			}
			return 0, 0, err
		}
		allocated = append(allocated, sec)
	}

	// Write data
	dataPos := 0
	for i, sector := range allocated {
		nextSector := 0
		if i+1 < len(allocated) {
			nextSector = allocated[i+1]
		}

		chunkSize := dps
		if dataPos+chunkSize > len(fileData) {
			chunkSize = len(fileData) - dataPos
		}

		buf := make([]byte, secSize)
		copy(buf[:chunkSize], fileData[dataPos:dataPos+chunkSize])

		if use16bit {
			// LiteDOS 16-bit link (big-endian next sector)
			buf[secSize-3] = byte((nextSector >> 8) & 0xFF)
			buf[secSize-2] = byte(nextSector & 0xFF)
			buf[secSize-1] = byte(chunkSize)
		} else {
			// DOS 2.0 / LiteDOS 10-bit link
			linkHi := byte(((entryIndex & 0x3F) << 2) | ((nextSector >> 8) & 0x03))
			buf[secSize-3] = linkHi
			buf[secSize-2] = byte(nextSector & 0xFF)
			buf[secSize-1] = byte(chunkSize)
		}
		model.Image.SetSector(sector, buf)
		dataPos += chunkSize
	}

	return allocated[0], len(allocated), nil
}

// rollbackLitedos rolls back LiteDOS sector allocations.
func rollbackLitedos(model *fsmodel.Model, allocated []int) {
	cs := model.Vtoc.ClusterSize
	freedClusters := map[int]bool{}
	for _, s := range allocated {
		cluster := directory.SectorToCluster(s, cs)
		freedClusters[cluster] = true
		model.Vtoc.FreeSectors++
	}
	for cluster := range freedClusters {
		directory.MarkClusterFree(model.Vtoc.Bitmap, cluster)
	}
	// Clear partial allocation tracking
	model.Vtoc.LitedosPartial = nil
}

// EncodeDirEntry produces a 16-byte directory entry.
func EncodeDirEntry(flags byte, sectorCount, startSector int, name83 string) []byte {
	buf := make([]byte, directory.EntrySize)
	buf[0] = flags
	buf[1] = byte(sectorCount & 0xFF)
	buf[2] = byte(sectorCount >> 8)
	buf[3] = byte(startSector & 0xFF)
	buf[4] = byte(startSector >> 8)
	padded := name83
	for len(padded) < 11 {
		padded += " "
	}
	copy(buf[5:16], padded[:11])
	return buf
}

// FindFreeDirSlot finds a free directory entry slot.
func FindFreeDirSlot(model *fsmodel.Model) (int, error) {
	maxEntries := model.Vtoc.MaxDirEntries
	if maxEntries <= 0 {
		maxEntries = directory.MaxDirEntries
	}
	entriesPerSector := model.Image.SectorSize() / directory.EntrySize

	usedIndices := map[int]bool{}
	for _, e := range model.Entries {
		usedIndices[e.EntryIndex] = true
	}
	for idx := 0; idx < maxEntries; idx++ {
		if usedIndices[idx] {
			continue
		}
		dirSectorIdx := idx / entriesPerSector
		entryInSec := idx % entriesPerSector
		sectorNum := directory.DirFirstSec + dirSectorIdx
		if sectorNum > model.Image.SectorCount() {
			break
		}
		secData, err := model.Image.GetSector(sectorNum)
		if err != nil {
			continue
		}
		ofs := entryInSec * directory.EntrySize
		flags := secData[ofs]
		if flags == 0 || flags&directory.FlagDeleted != 0 {
			return idx, nil
		}
	}
	return 0, fmt.Errorf("directory is full (max %d entries)", maxEntries)
}

// WriteDirEntry writes a 16-byte entry at the given directory index.
func WriteDirEntry(model *fsmodel.Model, entryIndex int, entryData []byte) error {
	entriesPerSector := model.Image.SectorSize() / directory.EntrySize
	dirSectorIdx := entryIndex / entriesPerSector
	entryInSec := entryIndex % entriesPerSector
	sectorNum := directory.DirFirstSec + dirSectorIdx
	secData, err := model.Image.GetSector(sectorNum)
	if err != nil {
		return err
	}
	buf := make([]byte, model.Image.SectorSize())
	copy(buf, secData)
	ofs := entryInSec * directory.EntrySize
	copy(buf[ofs:ofs+directory.EntrySize], entryData)
	return model.Image.SetSector(sectorNum, buf)
}

// ClearDirEntry marks a directory entry as deleted.
func ClearDirEntry(model *fsmodel.Model, entryIndex int) error {
	entriesPerSector := model.Image.SectorSize() / directory.EntrySize
	dirSectorIdx := entryIndex / entriesPerSector
	entryInSec := entryIndex % entriesPerSector
	sectorNum := directory.DirFirstSec + dirSectorIdx
	secData, err := model.Image.GetSector(sectorNum)
	if err != nil {
		return err
	}
	buf := make([]byte, model.Image.SectorSize())
	copy(buf, secData)
	ofs := entryInSec * directory.EntrySize
	buf[ofs] |= directory.FlagDeleted
	return model.Image.SetSector(sectorNum, buf)
}

// UpdateVtoc writes the updated VTOC bitmap and free count back to the image.
func UpdateVtoc(model *fsmodel.Model) error {
	vtocData, err := model.Image.GetSector(directory.VtocSector)
	if err != nil {
		return err
	}
	buf := make([]byte, model.Image.SectorSize())
	copy(buf, vtocData)

	if model.Vtoc.DOSType == "litedos" {
		// LiteDOS VTOC: byte 0 = (01 << 6) | (cluster_size - 1)
		// Bytes 1-2: total sectors, bytes 3-4: free sectors
		// Bytes 10+: cluster bitmap
		buf[3] = byte(model.Vtoc.FreeSectors & 0xFF)
		buf[4] = byte(model.Vtoc.FreeSectors >> 8)

		bitmapStart := 10
		bitmapSpace := model.Image.SectorSize() - bitmapStart
		copyLen := bitmapSpace
		if copyLen > len(model.Vtoc.Bitmap) {
			copyLen = len(model.Vtoc.Bitmap)
		}
		copy(buf[bitmapStart:bitmapStart+copyLen], model.Vtoc.Bitmap[:copyLen])
		return model.Image.SetSector(directory.VtocSector, buf)
	}

	buf[3] = byte(model.Vtoc.FreeSectors & 0xFF)
	buf[4] = byte(model.Vtoc.FreeSectors >> 8)

	bitmapBytesInVtoc := 90
	if model.Image.SectorSize()-10 < bitmapBytesInVtoc {
		bitmapBytesInVtoc = model.Image.SectorSize() - 10
	}
	copyLen := bitmapBytesInVtoc
	if copyLen > len(model.Vtoc.Bitmap) {
		copyLen = len(model.Vtoc.Bitmap)
	}
	copy(buf[10:10+copyLen], model.Vtoc.Bitmap[:copyLen])
	if err := model.Image.SetSector(directory.VtocSector, buf); err != nil {
		return err
	}

	if model.Vtoc.DOSType == "dos25" && len(model.Vtoc.Bitmap) > bitmapBytesInVtoc &&
		model.Image.SectorCount() >= directory.Vtoc2Sector {
		vtoc2Data, err := model.Image.GetSector(directory.Vtoc2Sector)
		if err == nil {
			buf2 := make([]byte, model.Image.SectorSize())
			copy(buf2, vtoc2Data)
			extraStart := bitmapBytesInVtoc
			extraLen := len(model.Vtoc.Bitmap) - extraStart
			if extraLen > model.Image.SectorSize() {
				extraLen = model.Image.SectorSize()
			}
			copy(buf2[:extraLen], model.Vtoc.Bitmap[extraStart:extraStart+extraLen])
			model.Image.SetSector(directory.Vtoc2Sector, buf2)
		}
	}

	return nil
}

// RebuildImage finalizes the model and encodes as ATR image bytes.
func RebuildImage(model *fsmodel.Model) ([]byte, error) {
	if err := UpdateVtoc(model); err != nil {
		return nil, err
	}
	return atr.EncodeImage(model.Image), nil
}
