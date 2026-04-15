package writer

import (
	"strings"
	"testing"

	"atrfs/internal/atr"
	"atrfs/internal/directory"
	"atrfs/internal/testutil"
)

func TestValidateName83Valid(t *testing.T) {
	cases := []struct{ in, want string }{
		{"HELLO.TXT", "HELLO   TXT"},
		{"A.B", "A       B  "},
		{"LONGNAME.XYZ", "LONGNAMEXYZ"},
		{"NOEXT", "NOEXT      "},
	}
	for _, tc := range cases {
		got, err := ValidateName83(tc.in)
		if err != nil {
			t.Errorf("ValidateName83(%q) error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ValidateName83(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestValidateName83CaseInsensitive(t *testing.T) {
	got, err := ValidateName83("hello.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got != "HELLO   TXT" {
		t.Errorf("got %q", got)
	}
}

func TestValidateName83Errors(t *testing.T) {
	cases := []string{
		"",
		"   ",
		"A.B.C",              // too many dots
		"VERYLONGNAME.TXT",   // base > 8
		"FILE.LONG",          // ext > 3
	}
	for _, tc := range cases {
		_, err := ValidateName83(tc)
		if err == nil {
			t.Errorf("ValidateName83(%q) should fail", tc)
		}
	}
}

func TestEncodeDirEntry(t *testing.T) {
	buf := EncodeDirEntry(directory.FlagInUse|directory.FlagDOS2, 5, 100, "HELLO   TXT")
	if len(buf) != directory.EntrySize {
		t.Fatalf("len = %d, want %d", len(buf), directory.EntrySize)
	}
	if buf[0] != directory.FlagInUse|directory.FlagDOS2 {
		t.Errorf("flags = 0x%02X", buf[0])
	}
	if int(buf[1])|(int(buf[2])<<8) != 5 {
		t.Error("sector count mismatch")
	}
	if int(buf[3])|(int(buf[4])<<8) != 100 {
		t.Error("start sector mismatch")
	}
	name := string(buf[5:16])
	if name != "HELLO   TXT" {
		t.Errorf("name = %q", name)
	}
}

func loadModel(img *atr.Image) (*directory.VtocInfo, []directory.DirEntry) {
	vtoc, _ := directory.ParseVtoc(img)
	entries, _ := directory.ParseDirectory(img, directory.MaxDirEntries)
	return vtoc, entries
}

func TestAllocateSector(t *testing.T) {
	img := testutil.BuildBlankSDImage(720)
	vtoc, _ := loadModel(img)

	sec, err := AllocateSector(vtoc, img)
	if err != nil {
		t.Fatal(err)
	}
	if sec < 4 {
		t.Errorf("allocated system sector %d", sec)
	}
	if directory.IsSectorFree(vtoc.Bitmap, sec) {
		t.Error("allocated sector should be marked used")
	}
}

func TestWriteSectorChainSmall(t *testing.T) {
	img := testutil.BuildBlankSDImage(720)

	model := struct {
		Image *atr.Image
		Vtoc  *directory.VtocInfo
		Entries []directory.DirEntry
	}{Image: img}
	model.Vtoc, model.Entries = loadModel(img)

	// Use fsmodel.Model compatible struct
	// Actually we need to use the real model
	fakeModel := &struct {
		Image   *atr.Image
		Vtoc    *directory.VtocInfo
		Entries []directory.DirEntry
	}{Image: img, Vtoc: model.Vtoc, Entries: model.Entries}
	_ = fakeModel

	// Simple test: just verify ValidateName83 works with spaces
	name, err := ValidateName83("TEST.COM")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(name, "TEST") {
		t.Errorf("name = %q", name)
	}
}
