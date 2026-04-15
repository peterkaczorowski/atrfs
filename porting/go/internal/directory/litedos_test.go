package directory

import (
	"os"
	"path/filepath"
	"testing"

	"atrfs/internal/atr"
)

// findFixture looks for test fixtures relative to the project root.
func findFixture(name string) string {
	candidates := []string{
		filepath.Join("..", "..", "..", "..", "tests", name),
		filepath.Join("tests", name),
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

func buildBlankLiteDOSImage(sectorCount, sectorSize, clusterSize int) *atr.Image {
	data := make([]byte, sectorCount*sectorSize)

	vtocOfs := (VtocSector - 1) * sectorSize
	data[vtocOfs+0] = byte(0x40 | (clusterSize - 1))
	data[vtocOfs+1] = byte(sectorCount & 0xFF)
	data[vtocOfs+2] = byte(sectorCount >> 8)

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
	systemClusters := map[int]bool{0: true}
	for s := 1; s < 4; s++ {
		systemClusters[s/clusterSize] = true
	}
	systemClusters[VtocSector/clusterSize] = true

	maxFiles := 24
	if params, ok := litedosScaling[clusterSize]; ok {
		maxFiles = params.MaxFiles
	}
	dirSectors := (maxFiles*EntrySize + sectorSize - 1) / sectorSize
	for ds := 0; ds < dirSectors; ds++ {
		sec := DirFirstSec + ds
		systemClusters[sec/clusterSize] = true
	}

	for c := range systemClusters {
		if c < totalClusters {
			byteIdx := c >> 3
			bit := byte(128) >> uint(c&7)
			if bitmapStart+byteIdx < len(data) {
				data[bitmapStart+byteIdx] &^= bit
			}
		}
	}

	freeClusters := 0
	for c := 0; c < totalClusters; c++ {
		byteIdx := c >> 3
		bit := byte(128) >> uint(c&7)
		if bitmapStart+byteIdx < len(data) && data[bitmapStart+byteIdx]&bit != 0 {
			freeClusters++
		}
	}
	freeSectors := freeClusters * clusterSize

	data[vtocOfs+3] = byte(freeSectors & 0xFF)
	data[vtocOfs+4] = byte(freeSectors >> 8)

	header := atr.Header{
		SectorSize:    sectorSize,
		SectorCount:   sectorCount,
		ImageDataSize: sectorCount * sectorSize,
	}
	return &atr.Image{Path: "<synthetic-litedos>", Header: header, Data: data}
}

// --- Detection tests ---

func TestDetectLiteDOSSynthetic(t *testing.T) {
	img := buildBlankLiteDOSImage(720, 128, 2)
	dtype := DetectDOSType(img)
	if dtype != "litedos" {
		t.Errorf("expected litedos, got %q", dtype)
	}
}

func TestDetectLiteDOSReal(t *testing.T) {
	path := findFixture("litedos_example.atr")
	if path == "" {
		t.Skip("litedos_example.atr not found")
	}
	img, err := atr.LoadImage(path)
	if err != nil {
		t.Fatal(err)
	}
	dtype := DetectDOSType(img)
	if dtype != "litedos" {
		t.Errorf("expected litedos, got %q", dtype)
	}
}

func TestDos2NotLiteDOS(t *testing.T) {
	path := findFixture("dos2_example.atr")
	if path == "" {
		t.Skip("dos2_example.atr not found")
	}
	img, err := atr.LoadImage(path)
	if err != nil {
		t.Fatal(err)
	}
	dtype := DetectDOSType(img)
	if dtype == "litedos" {
		t.Error("dos2_example should not be litedos")
	}
	if dtype != "dos2" && dtype != "dos25" {
		t.Errorf("expected dos2/dos25, got %q", dtype)
	}
}

func TestMydosNotLiteDOS(t *testing.T) {
	path := findFixture("mydos_example.atr")
	if path == "" {
		t.Skip("mydos_example.atr not found")
	}
	img, err := atr.LoadImage(path)
	if err != nil {
		t.Fatal(err)
	}
	dtype := DetectDOSType(img)
	if dtype != "mydos" {
		t.Errorf("expected mydos, got %q", dtype)
	}
}

// --- VTOC tests ---

func TestVtocClusterSize(t *testing.T) {
	img := buildBlankLiteDOSImage(720, 128, 2)
	vtoc, err := ParseVtoc(img)
	if err != nil {
		t.Fatal(err)
	}
	if vtoc.DOSType != "litedos" {
		t.Errorf("DOSType = %q, want litedos", vtoc.DOSType)
	}
	if vtoc.ClusterSize != 2 {
		t.Errorf("ClusterSize = %d, want 2", vtoc.ClusterSize)
	}
	if vtoc.MaxDirEntries != 24 {
		t.Errorf("MaxDirEntries = %d, want 24", vtoc.MaxDirEntries)
	}
}

func TestVtocRealImage(t *testing.T) {
	path := findFixture("litedos_example.atr")
	if path == "" {
		t.Skip("litedos_example.atr not found")
	}
	img, err := atr.LoadImage(path)
	if err != nil {
		t.Fatal(err)
	}
	vtoc, err := ParseVtoc(img)
	if err != nil {
		t.Fatal(err)
	}
	if vtoc.DOSType != "litedos" {
		t.Errorf("DOSType = %q, want litedos", vtoc.DOSType)
	}
	if vtoc.ClusterSize != 2 {
		t.Errorf("ClusterSize = %d, want 2", vtoc.ClusterSize)
	}
	if vtoc.TotalSecs != 720 {
		t.Errorf("TotalSecs = %d, want 720", vtoc.TotalSecs)
	}
	if vtoc.FreeSectors != 252 {
		t.Errorf("FreeSectors = %d, want 252", vtoc.FreeSectors)
	}
}

func TestClusterBitmapOps(t *testing.T) {
	bitmap := make([]byte, 16)
	// Initially all zero (all used)
	if IsClusterFree(bitmap, 0) {
		t.Error("cluster 0 should be used initially")
	}

	// Mark cluster 5 free
	MarkClusterFree(bitmap, 5)
	if !IsClusterFree(bitmap, 5) {
		t.Error("cluster 5 should be free after marking")
	}
	if IsClusterFree(bitmap, 4) {
		t.Error("cluster 4 should still be used")
	}

	// Mark cluster 5 used again
	MarkClusterUsed(bitmap, 5)
	if IsClusterFree(bitmap, 5) {
		t.Error("cluster 5 should be used after marking")
	}
}

func TestSectorToCluster(t *testing.T) {
	cases := []struct {
		sector, cs, want int
	}{
		{0, 2, 0},
		{1, 2, 0},
		{2, 2, 1},
		{3, 2, 1},
		{360, 2, 180},
		{720, 4, 180},
	}
	for _, tc := range cases {
		got := SectorToCluster(tc.sector, tc.cs)
		if got != tc.want {
			t.Errorf("SectorToCluster(%d, %d) = %d, want %d", tc.sector, tc.cs, got, tc.want)
		}
	}
}

// --- Read tests (real fixture) ---

func TestListFilesReal(t *testing.T) {
	path := findFixture("litedos_example.atr")
	if path == "" {
		t.Skip("litedos_example.atr not found")
	}
	img, err := atr.LoadImage(path)
	if err != nil {
		t.Fatal(err)
	}
	vtoc, err := ParseVtoc(img)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := ParseDirectory(img, vtoc.MaxDirEntries)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 16 {
		t.Errorf("expected 16 entries, got %d", len(entries))
	}
	names := make(map[string]bool)
	for _, e := range entries {
		names[e.PrettyName()] = true
	}
	if !names["LiteDOS.DUP"] {
		t.Error("LiteDOS.DUP not found")
	}
	if !names["LITEBAS.XEX"] {
		t.Error("LITEBAS.XEX not found")
	}
}

// --- ParseDirectory with variable maxEntries ---

func TestParseDirectoryLiteDOS(t *testing.T) {
	img := buildBlankLiteDOSImage(720, 128, 2)
	vtoc, err := ParseVtoc(img)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := ParseDirectory(img, vtoc.MaxDirEntries)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("expected 0 entries in blank image, got %d", len(entries))
	}
}

// --- Various cluster sizes ---

func TestLiteDOSClusterSizes(t *testing.T) {
	cases := []struct {
		cs       int
		maxFiles int
	}{
		{1, 8},
		{2, 24},
		{4, 56},
		{8, 120},
	}
	for _, tc := range cases {
		img := buildBlankLiteDOSImage(tc.cs*512, 128, tc.cs)
		vtoc, err := ParseVtoc(img)
		if err != nil {
			t.Errorf("cluster_size=%d: %v", tc.cs, err)
			continue
		}
		if vtoc.ClusterSize != tc.cs {
			t.Errorf("cluster_size=%d: got ClusterSize=%d", tc.cs, vtoc.ClusterSize)
		}
		if vtoc.MaxDirEntries != tc.maxFiles {
			t.Errorf("cluster_size=%d: MaxDirEntries=%d, want %d", tc.cs, vtoc.MaxDirEntries, tc.maxFiles)
		}
	}
}
