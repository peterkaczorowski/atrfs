// Package preview provides ATASCII text detection for MC viewer integration.
package preview

import (
	"path/filepath"
	"strings"
)

// BinaryMessage is shown for non-text files in the MC viewer.
const BinaryMessage = "Binary file or unsupported text encoding. Press F8 for raw view."

var alwaysTextExt = map[string]bool{
	".i": true, ".mae": true, ".ini": true, ".txt": true,
	".man": true, ".bat": true, ".asm": true, ".sys": true,
}

var alwaysTextName = map[string]bool{
	"config.sys": true, "autorun.sys": true,
}

// textSafe contains bytes considered "text-safe" for heuristic detection.
func isTextSafe(b byte) bool {
	if b >= 0x20 && b < 0x7F {
		return true // printable ASCII
	}
	switch b {
	case 0x09, 0x0A, 0x0D, 0x7F, 0x9B:
		return true // TAB, LF, CR, ATASCII TAB, ATASCII EOL
	}
	return false
}

// IsAlwaysTextFilename returns true if the filename or extension always indicates text.
func IsAlwaysTextFilename(filename string) bool {
	lower := strings.ToLower(filename)
	if alwaysTextName[lower] {
		return true
	}
	ext := strings.ToLower(filepath.Ext(lower))
	return alwaysTextExt[ext]
}

// HeuristicIsText returns true if the data looks like ATASCII text.
// Conservative: uncertain content classified as binary.
func HeuristicIsText(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	total := len(data)
	nulCount := 0
	nonTextCount := 0
	for _, b := range data {
		if b == 0x00 {
			nulCount++
		} else if !isTextSafe(b) {
			nonTextCount++
		}
	}
	if nulCount > 2 || (total > 0 && float64(nulCount)/float64(total) > 0.005) {
		return false
	}
	if float64(nonTextCount+nulCount)/float64(total) > 0.05 {
		return false
	}
	return true
}

// IsProbablyAtasciiText checks filename rules then content heuristic.
func IsProbablyAtasciiText(data []byte, filename string) bool {
	if filename != "" && IsAlwaysTextFilename(filename) {
		return true
	}
	return HeuristicIsText(data)
}
