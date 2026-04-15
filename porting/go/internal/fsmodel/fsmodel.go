// Package fsmodel provides a mutable DOS 2.0/2.5/MyDOS filesystem model.
package fsmodel

import (
	"atrfs/internal/atr"
	"atrfs/internal/directory"
)

// Model is a mutable filesystem model for write operations.
type Model struct {
	Image   *atr.Image
	Vtoc    *directory.VtocInfo
	Entries []directory.DirEntry
}

// LoadModel creates a deep-copy mutable model from an ATR image.
func LoadModel(img *atr.Image) (*Model, error) {
	clone := img.Clone()
	vtoc, err := directory.ParseVtoc(clone)
	if err != nil {
		return nil, err
	}
	entries, err := directory.ParseDirectory(clone, vtoc.MaxDirEntries)
	if err != nil {
		return nil, err
	}
	return &Model{Image: clone, Vtoc: vtoc, Entries: entries}, nil
}
