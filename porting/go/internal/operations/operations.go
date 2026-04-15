// Package operations provides high-level add/remove/update for DOS 2.0 ATR images.
package operations

import (
	"fmt"
	"strings"

	"atrfs/internal/directory"
	"atrfs/internal/extractor"
	"atrfs/internal/fsmodel"
	"atrfs/internal/writer"
)

const defaultFileFlags = directory.FlagInUse | directory.FlagDOS2 // 0x42

// fileFlags returns the correct file status flags for the filesystem.
// LiteDOS/DOS 2.0: 0x42 (10-bit links) for <= 1024 sectors.
// LiteDOS: 0x46 (16-bit links) for > 1024 sectors.
func fileFlags(model *fsmodel.Model) byte {
	if model.Vtoc.DOSType == "litedos" && model.Image.SectorCount() > 1024 {
		return directory.FlagInUse | directory.FlagMyDOS | directory.FlagDOS2 // 0x46
	}
	return defaultFileFlags // 0x42
}

// AddFile adds a new file to the ATR image.
func AddFile(model *fsmodel.Model, hostData []byte, name string) error {
	name83, err := writer.ValidateName83(name)
	if err != nil {
		return err
	}

	dps := extractor.DataPerSector(model.Image.SectorSize())
	maxSize := model.Vtoc.FreeSectors * dps
	if len(hostData) > maxSize {
		return fmt.Errorf("file too large: %d bytes (max %d)", len(hostData), maxSize)
	}

	for _, e := range model.Entries {
		if strings.ToUpper(e.Name83) == strings.ToUpper(name83) {
			return fmt.Errorf("file already exists: %s", e.PrettyName())
		}
	}

	slot, err := writer.FindFreeDirSlot(model)
	if err != nil {
		return err
	}

	startSector, sectorCount, err := writer.WriteSectorChain(model, hostData, slot)
	if err != nil {
		return err
	}

	entryData := writer.EncodeDirEntry(fileFlags(model), sectorCount, startSector, name83)
	if err := writer.WriteDirEntry(model, slot, entryData); err != nil {
		return err
	}

	entries, err := directory.ParseDirectory(model.Image, model.Vtoc.MaxDirEntries)
	if err != nil {
		return err
	}
	model.Entries = entries
	return nil
}

// RemoveFile removes a file from the ATR image by name.
func RemoveFile(model *fsmodel.Model, name string) error {
	nameUpper := strings.ToUpper(name)
	var found *directory.DirEntry
	for i := range model.Entries {
		if strings.ToUpper(model.Entries[i].PrettyName()) == nameUpper {
			found = &model.Entries[i]
			break
		}
	}
	if found == nil {
		return fmt.Errorf("file not found: %s", name)
	}

	if found.StartSector > 0 {
		writer.FreeSectorsChain(model, found.StartSector, found)
	}
	if err := writer.ClearDirEntry(model, found.EntryIndex); err != nil {
		return err
	}

	entries, err := directory.ParseDirectory(model.Image, model.Vtoc.MaxDirEntries)
	if err != nil {
		return err
	}
	model.Entries = entries
	return nil
}

// UpdateFile replaces an existing file's content.
func UpdateFile(model *fsmodel.Model, hostData []byte, name string) error {
	nameUpper := strings.ToUpper(name)
	var found *directory.DirEntry
	for i := range model.Entries {
		if strings.ToUpper(model.Entries[i].PrettyName()) == nameUpper {
			found = &model.Entries[i]
			break
		}
	}
	if found == nil {
		return fmt.Errorf("file not found: %s", name)
	}

	originalName83 := found.Name83
	if err := RemoveFile(model, name); err != nil {
		return err
	}

	dps := extractor.DataPerSector(model.Image.SectorSize())
	maxSize := model.Vtoc.FreeSectors * dps
	if len(hostData) > maxSize {
		return fmt.Errorf("file too large: %d bytes (max %d)", len(hostData), maxSize)
	}

	slot, err := writer.FindFreeDirSlot(model)
	if err != nil {
		return err
	}

	startSector, sectorCount, err := writer.WriteSectorChain(model, hostData, slot)
	if err != nil {
		return err
	}

	entryData := writer.EncodeDirEntry(fileFlags(model), sectorCount, startSector, originalName83)
	if err := writer.WriteDirEntry(model, slot, entryData); err != nil {
		return err
	}

	entries, err := directory.ParseDirectory(model.Image, model.Vtoc.MaxDirEntries)
	if err != nil {
		return err
	}
	model.Entries = entries
	return nil
}
