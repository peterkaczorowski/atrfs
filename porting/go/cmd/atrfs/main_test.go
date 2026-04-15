package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"atrfs/internal/atr"
	"atrfs/internal/directory"
	"atrfs/internal/extractor"
	"atrfs/internal/fsmodel"
	"atrfs/internal/logutil"
	"atrfs/internal/operations"
	"atrfs/internal/spartados"
	"atrfs/internal/testutil"
	"atrfs/internal/writer"
)

func init() {
	logutil.Level = 0
}

// captureStdout runs fn and returns what was written to os.Stdout.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	fn()
	w.Close()
	os.Stdout = old
	var buf bytes.Buffer
	buf.ReadFrom(r)
	return buf.String()
}

// captureStderr runs fn and returns what was written to os.Stderr.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	fn()
	w.Close()
	os.Stderr = old
	var buf bytes.Buffer
	buf.ReadFrom(r)
	return buf.String()
}

// writeSampleATR creates a sample DOS 2.0 SD ATR in tmpDir and returns its path.
func writeSampleATR(t *testing.T, tmpDir string) string {
	t.Helper()
	img := testutil.BuildBlankSDImage(720)
	testutil.AddFileToImage(img, "HELLO.TXT", []byte("Hello World"))
	testutil.AddFileToImage(img, "TEST.COM", bytes.Repeat([]byte{0x00}, 200))
	testutil.AddFileToImage(img, "CONFIG.SYS", []byte("DEVICE RAMDISK.SYS"))

	p := filepath.Join(tmpDir, "sample.atr")
	raw := atr.EncodeImage(img)
	os.WriteFile(p, raw, 0644)
	return p
}

// --- Info tests ---

func TestCmdInfo(t *testing.T) {
	dir := t.TempDir()
	atrPath := writeSampleATR(t, dir)

	out := captureStdout(t, func() {
		rc := run([]string{"info", atrPath}, "atrfs")
		if rc != 0 {
			t.Errorf("info returned %d", rc)
		}
	})
	if !strings.Contains(out, "ATR disk image") {
		t.Error("missing 'ATR disk image'")
	}
	if !strings.Contains(out, "128") {
		t.Error("missing sector size")
	}
	if !strings.Contains(out, "720") {
		t.Error("missing sector count")
	}
	if !strings.Contains(out, "Files: 3") {
		t.Error("missing file count")
	}
}

// --- List tests ---

func TestCmdList(t *testing.T) {
	dir := t.TempDir()
	atrPath := writeSampleATR(t, dir)

	out := captureStdout(t, func() {
		rc := run([]string{"list", atrPath}, "atrfs")
		if rc != 0 {
			t.Errorf("list returned %d", rc)
		}
	})
	if !strings.Contains(out, "HELLO.TXT") {
		t.Error("missing HELLO.TXT")
	}
	if !strings.Contains(out, "TEST.COM") {
		t.Error("missing TEST.COM")
	}
	if !strings.Contains(out, "CONFIG.SYS") {
		t.Error("missing CONFIG.SYS")
	}
}

func TestCmdListJSON(t *testing.T) {
	dir := t.TempDir()
	atrPath := writeSampleATR(t, dir)

	out := captureStdout(t, func() {
		rc := run([]string{"list", "--json", atrPath}, "atrfs")
		if rc != 0 {
			t.Errorf("list --json returned %d", rc)
		}
	})
	var data []entryDict
	if err := json.Unmarshal([]byte(out), &data); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if len(data) != 3 {
		t.Errorf("expected 3 entries, got %d", len(data))
	}
}

func TestCmdListVerbose(t *testing.T) {
	dir := t.TempDir()
	atrPath := writeSampleATR(t, dir)

	out := captureStdout(t, func() {
		run([]string{"list", "--verbose", atrPath}, "atrfs")
	})
	if !strings.Contains(out, "fl=0x") {
		t.Error("missing verbose flags output")
	}
}

// --- Cat tests ---

func TestCmdCat(t *testing.T) {
	dir := t.TempDir()
	atrPath := writeSampleATR(t, dir)

	out := captureStdout(t, func() {
		rc := run([]string{"cat", "HELLO.TXT", "if=" + atrPath}, "atrfs")
		if rc != 0 {
			t.Errorf("cat returned %d", rc)
		}
	})
	if !strings.Contains(out, "Hello World") {
		t.Errorf("expected 'Hello World', got %q", out)
	}
}

func TestCmdCatNotFound(t *testing.T) {
	dir := t.TempDir()
	atrPath := writeSampleATR(t, dir)

	var errOut string
	var rc int
	captureStdout(t, func() {
		errOut = captureStderr(t, func() {
			rc = run([]string{"cat", "NOPE.TXT", "if=" + atrPath}, "atrfs")
		})
	})
	if rc != 1 {
		t.Errorf("expected rc=1, got %d", rc)
	}
	if !strings.Contains(strings.ToLower(errOut), "not found") {
		t.Errorf("expected 'not found' in stderr, got %q", errOut)
	}
}

// --- Extract tests ---

func TestCmdExtract(t *testing.T) {
	dir := t.TempDir()
	atrPath := writeSampleATR(t, dir)
	outDir := filepath.Join(dir, "out")

	captureStdout(t, func() {
		rc := run([]string{"extract", "*.TXT", "if=" + atrPath, "of=" + outDir}, "atrfs")
		if rc != 0 {
			t.Errorf("extract returned %d", rc)
		}
	})
	if _, err := os.Stat(filepath.Join(outDir, "HELLO.TXT")); err != nil {
		t.Error("HELLO.TXT not extracted")
	}
}

func TestCmdExtractAll(t *testing.T) {
	dir := t.TempDir()
	atrPath := writeSampleATR(t, dir)
	outDir := filepath.Join(dir, "out")

	captureStdout(t, func() {
		rc := run([]string{"extract-all", "if=" + atrPath, "of=" + outDir}, "atrfs")
		if rc != 0 {
			t.Errorf("extract-all returned %d", rc)
		}
	})
	for _, name := range []string{"HELLO.TXT", "TEST.COM", "CONFIG.SYS"} {
		if _, err := os.Stat(filepath.Join(outDir, name)); err != nil {
			t.Errorf("%s not extracted", name)
		}
	}
}

// --- Write tests ---

func TestCmdAdd(t *testing.T) {
	dir := t.TempDir()
	atrPath := writeSampleATR(t, dir)

	hostFile := filepath.Join(dir, "NEW.TXT")
	os.WriteFile(hostFile, []byte("New file data"), 0644)
	outATR := filepath.Join(dir, "out.atr")

	captureStdout(t, func() {
		rc := run([]string{"add", hostFile, "if=" + atrPath, "of=" + outATR}, "atrfs")
		if rc != 0 {
			t.Errorf("add returned %d", rc)
		}
	})

	img, err := atr.LoadImage(outATR)
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := directory.ParseDirectory(img, directory.MaxDirEntries)
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.PrettyName()
	}
	if !contains(names, "NEW.TXT") {
		t.Errorf("NEW.TXT not found in %v", names)
	}
}

func TestCmdRemove(t *testing.T) {
	dir := t.TempDir()
	atrPath := writeSampleATR(t, dir)
	outATR := filepath.Join(dir, "out.atr")

	captureStdout(t, func() {
		rc := run([]string{"remove", "TEST.COM", "if=" + atrPath, "of=" + outATR}, "atrfs")
		if rc != 0 {
			t.Errorf("remove returned %d", rc)
		}
	})

	img, _ := atr.LoadImage(outATR)
	entries, _ := directory.ParseDirectory(img, directory.MaxDirEntries)
	for _, e := range entries {
		if e.PrettyName() == "TEST.COM" {
			t.Error("TEST.COM should be removed")
		}
	}
}

func TestCmdUpdate(t *testing.T) {
	dir := t.TempDir()
	atrPath := writeSampleATR(t, dir)

	hostFile := filepath.Join(dir, "HELLO.TXT")
	os.WriteFile(hostFile, []byte("Updated content"), 0644)
	outATR := filepath.Join(dir, "out.atr")

	captureStdout(t, func() {
		rc := run([]string{"update", hostFile, "if=" + atrPath, "of=" + outATR}, "atrfs")
		if rc != 0 {
			t.Errorf("update returned %d", rc)
		}
	})

	img, _ := atr.LoadImage(outATR)
	entries, _ := directory.ParseDirectory(img, directory.MaxDirEntries)
	for i := range entries {
		if entries[i].PrettyName() == "HELLO.TXT" {
			data, _ := extractor.ExtractFile(img, &entries[i])
			if string(data) != "Updated content" {
				t.Errorf("data = %q", data)
			}
			return
		}
	}
	t.Error("HELLO.TXT not found after update")
}

func TestCmdAddWithName(t *testing.T) {
	dir := t.TempDir()
	atrPath := writeSampleATR(t, dir)

	hostFile := filepath.Join(dir, "longfilename.txt")
	os.WriteFile(hostFile, []byte("data"), 0644)
	outATR := filepath.Join(dir, "out.atr")

	captureStdout(t, func() {
		rc := run([]string{"add", hostFile, "if=" + atrPath, "of=" + outATR, "--name", "SHORT.TXT"}, "atrfs")
		if rc != 0 {
			t.Errorf("add --name returned %d", rc)
		}
	})

	img, _ := atr.LoadImage(outATR)
	entries, _ := directory.ParseDirectory(img, directory.MaxDirEntries)
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.PrettyName()
	}
	if !contains(names, "SHORT.TXT") {
		t.Errorf("SHORT.TXT not found in %v", names)
	}
}

// --- Extfs tests ---

func TestExtfsList(t *testing.T) {
	dir := t.TempDir()
	atrPath := writeSampleATR(t, dir)

	out := captureStdout(t, func() {
		rc := run([]string{"extfs", "list", atrPath}, "atrfs")
		if rc != 0 {
			t.Errorf("extfs list returned %d", rc)
		}
	})
	if !strings.Contains(out, "HELLO.TXT") {
		t.Error("missing HELLO.TXT in extfs list")
	}
	if !strings.Contains(out, "-rw") {
		t.Error("missing permissions in extfs list")
	}
}

func TestExtfsCopyout(t *testing.T) {
	dir := t.TempDir()
	atrPath := writeSampleATR(t, dir)
	dest := filepath.Join(dir, "extracted")

	captureStdout(t, func() {
		rc := run([]string{"extfs", "copyout", atrPath, "HELLO.TXT", dest}, "atrfs")
		if rc != 0 {
			t.Errorf("extfs copyout returned %d", rc)
		}
	})

	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "Hello World" {
		t.Errorf("data = %q", data)
	}
}

func TestExtfsCopyin(t *testing.T) {
	dir := t.TempDir()
	atrPath := writeSampleATR(t, dir)

	src := filepath.Join(dir, "NEW.DAT")
	os.WriteFile(src, []byte("New file via copyin"), 0644)

	captureStdout(t, func() {
		rc := run([]string{"extfs", "copyin", atrPath, "NEW.DAT", src}, "atrfs")
		if rc != 0 {
			t.Errorf("extfs copyin returned %d", rc)
		}
	})

	img, _ := atr.LoadImage(atrPath)
	entries, _ := directory.ParseDirectory(img, directory.MaxDirEntries)
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.PrettyName()
	}
	if !contains(names, "NEW.DAT") {
		t.Errorf("NEW.DAT not found in %v", names)
	}
}

func TestExtfsRm(t *testing.T) {
	dir := t.TempDir()
	atrPath := writeSampleATR(t, dir)

	captureStdout(t, func() {
		rc := run([]string{"extfs", "rm", atrPath, "TEST.COM"}, "atrfs")
		if rc != 0 {
			t.Errorf("extfs rm returned %d", rc)
		}
	})

	img, _ := atr.LoadImage(atrPath)
	entries, _ := directory.ParseDirectory(img, directory.MaxDirEntries)
	for _, e := range entries {
		if e.PrettyName() == "TEST.COM" {
			t.Error("TEST.COM should be removed")
		}
	}
}

func TestExtfsMkdirFails(t *testing.T) {
	dir := t.TempDir()
	atrPath := writeSampleATR(t, dir)

	var rc int
	captureStdout(t, func() {
		captureStderr(t, func() {
			rc = run([]string{"extfs", "mkdir", atrPath}, "atrfs")
		})
	})
	if rc != 1 {
		t.Errorf("mkdir should fail, got rc=%d", rc)
	}
}

func TestAtrromDispatch(t *testing.T) {
	dir := t.TempDir()
	atrPath := writeSampleATR(t, dir)

	out := captureStdout(t, func() {
		rc := run([]string{"list", atrPath}, "atrrom")
		if rc != 0 {
			t.Errorf("atrrom dispatch returned %d", rc)
		}
	})
	if !strings.Contains(out, "HELLO.TXT") {
		t.Error("atrrom dispatch should list files")
	}
}

// --- Preview tests ---

func TestCmdPreview(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "test.txt")
	os.WriteFile(f, []byte{0x48, 0x49, 0x9B}, 0644) // "HI" + ATASCII EOL

	out := captureStdout(t, func() {
		rc := run([]string{"preview", f}, "atrfs")
		if rc != 0 {
			t.Errorf("preview returned %d", rc)
		}
	})
	if !strings.Contains(out, "HI\n") {
		t.Errorf("preview output = %q", out)
	}
}

// --- Glob matching tests ---

func TestMatchGlob(t *testing.T) {
	cases := []struct {
		pattern, s string
		want       bool
	}{
		{"*", "anything", true},
		{"*.TXT", "HELLO.TXT", true},
		{"*.TXT", "HELLO.COM", false},
		{"HELLO.*", "HELLO.TXT", true},
		{"H?LLO.*", "HELLO.TXT", true},
		{"H?LLO.*", "HXLLO.COM", true},
		{"*.*", "A.B", true},
		{"A", "A", true},
		{"A", "B", false},
	}
	for _, tc := range cases {
		got := matchGlob(tc.pattern, tc.s)
		if got != tc.want {
			t.Errorf("matchGlob(%q, %q) = %v, want %v", tc.pattern, tc.s, got, tc.want)
		}
	}
}

// --- Real fixture tests (skip if missing) ---

func findFixture(name string) string {
	// Look for fixtures relative to the project root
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

func TestRealBwdosList(t *testing.T) {
	path := findFixture("BW-DOS_1.5.atr")
	if path == "" {
		t.Skip("BW-DOS_1.5.atr fixture not found")
	}

	out := captureStdout(t, func() {
		rc := run([]string{"list", path}, "atrfs")
		if rc != 0 {
			t.Errorf("list returned %d", rc)
		}
	})
	if !strings.Contains(out, "CONFIG.BAT") {
		t.Error("missing CONFIG.BAT")
	}
	if !strings.Contains(out, "DOS/") {
		t.Error("missing DOS/ directory")
	}
}

func TestRealBwdosInfo(t *testing.T) {
	path := findFixture("BW-DOS_1.5.atr")
	if path == "" {
		t.Skip("BW-DOS_1.5.atr fixture not found")
	}

	out := captureStdout(t, func() {
		rc := run([]string{"info", path}, "atrfs")
		if rc != 0 {
			t.Errorf("info returned %d", rc)
		}
	})
	if !strings.Contains(out, "SpartaDOS") {
		t.Error("missing SpartaDOS")
	}
	if !strings.Contains(out, "BWDOS15") {
		t.Error("missing BWDOS15")
	}
}

func TestRealActionAdd(t *testing.T) {
	actionPath := findFixture("action.atr")
	typePath := findFixture("TYPE.COM")
	if actionPath == "" || typePath == "" {
		t.Skip("action.atr or TYPE.COM fixture not found")
	}

	dir := t.TempDir()
	outATR := filepath.Join(dir, "action2.atr")

	captureStdout(t, func() {
		rc := run([]string{"add", typePath, "if=" + actionPath, "of=" + outATR}, "atrfs")
		if rc != 0 {
			t.Errorf("add returned %d", rc)
		}
	})

	img, err := atr.LoadImage(outATR)
	if err != nil {
		t.Fatal(err)
	}
	if !spartados.IsSpartaDOS(img) {
		t.Fatal("output should be SpartaDOS")
	}
	sb, _ := spartados.ParseSuperblock(img)
	entries, _ := spartados.ParseDirectory(img, sb.RootMap)
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.PrettyName()
	}
	if !contains(names, "ACTION.XEX") {
		t.Error("ACTION.XEX missing after add")
	}
	if !contains(names, "TYPE.COM") {
		t.Error("TYPE.COM missing after add")
	}
}

func TestRealActionRemove(t *testing.T) {
	actionPath := findFixture("action.atr")
	typePath := findFixture("TYPE.COM")
	if actionPath == "" || typePath == "" {
		t.Skip("fixtures not found")
	}

	dir := t.TempDir()
	step1 := filepath.Join(dir, "step1.atr")
	step2 := filepath.Join(dir, "step2.atr")

	captureStdout(t, func() {
		run([]string{"add", typePath, "if=" + actionPath, "of=" + step1}, "atrfs")
		rc := run([]string{"remove", "TYPE.COM", "if=" + step1, "of=" + step2}, "atrfs")
		if rc != 0 {
			t.Errorf("remove returned %d", rc)
		}
	})

	img, _ := atr.LoadImage(step2)
	sb, _ := spartados.ParseSuperblock(img)
	entries, _ := spartados.ParseDirectory(img, sb.RootMap)
	for _, e := range entries {
		if e.PrettyName() == "TYPE.COM" {
			t.Error("TYPE.COM should be removed")
		}
	}
}

func TestRealActionUpdate(t *testing.T) {
	actionPath := findFixture("action.atr")
	typePath := findFixture("TYPE.COM")
	if actionPath == "" || typePath == "" {
		t.Skip("fixtures not found")
	}

	dir := t.TempDir()
	outATR := filepath.Join(dir, "out.atr")

	captureStdout(t, func() {
		rc := run([]string{"update", typePath, "if=" + actionPath, "of=" + outATR, "--name", "ACTION.XEX"}, "atrfs")
		if rc != 0 {
			t.Errorf("update returned %d", rc)
		}
	})

	img, _ := atr.LoadImage(outATR)
	sb, _ := spartados.ParseSuperblock(img)
	entries, _ := spartados.ParseDirectory(img, sb.RootMap)
	for i := range entries {
		if entries[i].PrettyName() == "ACTION.XEX" {
			data, _ := spartados.ExtractFile(img, &entries[i])
			typeData, _ := os.ReadFile(typePath)
			if !bytes.Equal(data, typeData) {
				t.Error("updated ACTION.XEX content mismatch")
			}
			return
		}
	}
	t.Error("ACTION.XEX not found after update")
}

func contains(ss []string, s string) bool {
	for _, v := range ss {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

// --- LiteDOS CLI tests ---

func litedosImageWithFiles(t *testing.T) string {
	t.Helper()
	img := testutil.BuildBlankLiteDOSImage(720, 128, 2)
	model, err := fsmodel.LoadModel(img)
	if err != nil {
		t.Fatal(err)
	}
	operations.AddFile(model, []byte("Hello LiteDOS World!"), "HELLO.TXT")
	operations.AddFile(model, make([]byte, 200), "TEST.COM")
	operations.AddFile(model, []byte("Config data here"), "CONFIG.SYS")
	data, _ := writer.RebuildImage(model)
	dir := t.TempDir()
	p := filepath.Join(dir, "litedos_files.atr")
	os.WriteFile(p, data, 0644)
	return p
}

func TestLiteDOSInfoCli(t *testing.T) {
	atrPath := litedosImageWithFiles(t)
	out := captureStdout(t, func() {
		rc := run([]string{"info", atrPath}, "atrfs")
		if rc != 0 {
			t.Error("info returned non-zero")
		}
	})
	if !strings.Contains(out, "LiteDOS-SE") {
		t.Error("expected LiteDOS-SE in output")
	}
	if !strings.Contains(out, "Cluster size: 2") {
		t.Error("expected cluster size in output")
	}
	if !strings.Contains(out, "Files: 3") {
		t.Error("expected Files: 3")
	}
}

func TestLiteDOSListCli(t *testing.T) {
	atrPath := litedosImageWithFiles(t)
	out := captureStdout(t, func() {
		run([]string{"list", atrPath}, "atrfs")
	})
	if !strings.Contains(out, "HELLO.TXT") {
		t.Error("HELLO.TXT not in list")
	}
	if !strings.Contains(out, "TEST.COM") {
		t.Error("TEST.COM not in list")
	}
	if !strings.Contains(out, "CONFIG.SYS") {
		t.Error("CONFIG.SYS not in list")
	}
}

func TestLiteDOSListJsonCli(t *testing.T) {
	atrPath := litedosImageWithFiles(t)
	out := captureStdout(t, func() {
		run([]string{"list", "--json", atrPath}, "atrfs")
	})
	var data []map[string]interface{}
	if err := json.Unmarshal([]byte(out), &data); err != nil {
		t.Fatalf("JSON parse error: %v", err)
	}
	if len(data) != 3 {
		t.Errorf("expected 3 entries, got %d", len(data))
	}
}

func TestLiteDOSCatCli(t *testing.T) {
	atrPath := litedosImageWithFiles(t)
	out := captureStdout(t, func() {
		rc := run([]string{"cat", "HELLO.TXT", "if=" + atrPath}, "atrfs")
		if rc != 0 {
			t.Error("cat returned non-zero")
		}
	})
	if !strings.Contains(out, "Hello LiteDOS World!") {
		t.Error("expected file content in output")
	}
}

func TestLiteDOSExtractCli(t *testing.T) {
	atrPath := litedosImageWithFiles(t)
	outDir := t.TempDir()
	rc := run([]string{"extract", "*.TXT", "if=" + atrPath, "of=" + outDir}, "atrfs")
	if rc != 0 {
		t.Error("extract returned non-zero")
	}
	if _, err := os.Stat(filepath.Join(outDir, "HELLO.TXT")); os.IsNotExist(err) {
		t.Error("HELLO.TXT not extracted")
	}
}

func TestLiteDOSExtractAllCli(t *testing.T) {
	atrPath := litedosImageWithFiles(t)
	outDir := t.TempDir()
	rc := run([]string{"extract-all", "if=" + atrPath, "of=" + outDir}, "atrfs")
	if rc != 0 {
		t.Error("extract-all returned non-zero")
	}
	for _, name := range []string{"HELLO.TXT", "TEST.COM", "CONFIG.SYS"} {
		if _, err := os.Stat(filepath.Join(outDir, name)); os.IsNotExist(err) {
			t.Errorf("%s not extracted", name)
		}
	}
}

func TestLiteDOSAddCli(t *testing.T) {
	atrPath := litedosImageWithFiles(t)
	dir := t.TempDir()
	hostFile := filepath.Join(dir, "NEW.TXT")
	os.WriteFile(hostFile, []byte("New file data"), 0644)
	outATR := filepath.Join(dir, "out.atr")

	rc := run([]string{"add", hostFile, "if=" + atrPath, "of=" + outATR}, "atrfs")
	if rc != 0 {
		t.Fatal("add returned non-zero")
	}
	img, _ := atr.LoadImage(outATR)
	vtoc, _ := directory.ParseVtoc(img)
	entries, _ := directory.ParseDirectory(img, vtoc.MaxDirEntries)
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.PrettyName()
	}
	if !contains(names, "NEW.TXT") {
		t.Error("NEW.TXT not found after add")
	}
}

func TestLiteDOSRemoveCli(t *testing.T) {
	atrPath := litedosImageWithFiles(t)
	dir := t.TempDir()
	outATR := filepath.Join(dir, "out.atr")

	rc := run([]string{"remove", "TEST.COM", "if=" + atrPath, "of=" + outATR}, "atrfs")
	if rc != 0 {
		t.Fatal("remove returned non-zero")
	}
	img, _ := atr.LoadImage(outATR)
	vtoc, _ := directory.ParseVtoc(img)
	entries, _ := directory.ParseDirectory(img, vtoc.MaxDirEntries)
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.PrettyName()
	}
	if contains(names, "TEST.COM") {
		t.Error("TEST.COM should have been removed")
	}
	if !contains(names, "HELLO.TXT") {
		t.Error("HELLO.TXT should still exist")
	}
}

func TestLiteDOSUpdateCli(t *testing.T) {
	atrPath := litedosImageWithFiles(t)
	dir := t.TempDir()
	hostFile := filepath.Join(dir, "HELLO.TXT")
	os.WriteFile(hostFile, []byte("Updated content"), 0644)
	outATR := filepath.Join(dir, "out.atr")

	rc := run([]string{"update", hostFile, "if=" + atrPath, "of=" + outATR}, "atrfs")
	if rc != 0 {
		t.Fatal("update returned non-zero")
	}
	img, _ := atr.LoadImage(outATR)
	vtoc, _ := directory.ParseVtoc(img)
	entries, _ := directory.ParseDirectory(img, vtoc.MaxDirEntries)
	for i := range entries {
		if entries[i].PrettyName() == "HELLO.TXT" {
			data, _ := extractor.ExtractFile(img, &entries[i])
			if string(data) != "Updated content" {
				t.Errorf("data = %q", string(data))
			}
			return
		}
	}
	t.Error("HELLO.TXT not found after update")
}

// --- extfs tests ---

func TestLiteDOSExtfsList(t *testing.T) {
	atrPath := litedosImageWithFiles(t)
	out := captureStdout(t, func() {
		rc := run([]string{"list", atrPath}, "atrrom")
		if rc != 0 {
			t.Error("extfs list returned non-zero")
		}
	})
	if !strings.Contains(out, "HELLO.TXT") {
		t.Error("HELLO.TXT not in extfs list")
	}
	if !strings.Contains(out, "rw") {
		t.Error("expected rw permissions")
	}
}

func TestLiteDOSExtfsCopyout(t *testing.T) {
	atrPath := litedosImageWithFiles(t)
	dir := t.TempDir()
	dest := filepath.Join(dir, "extracted")
	rc := run([]string{"copyout", atrPath, "HELLO.TXT", dest}, "atrrom")
	if rc != 0 {
		t.Fatal("copyout returned non-zero")
	}
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "Hello LiteDOS World!" {
		t.Errorf("data = %q", string(data))
	}
}

func TestLiteDOSExtfsCopyin(t *testing.T) {
	atrPath := litedosImageWithFiles(t)
	dir := t.TempDir()
	srcFile := filepath.Join(dir, "NEW.DAT")
	os.WriteFile(srcFile, []byte("New file via copyin"), 0644)
	rc := run([]string{"copyin", atrPath, "NEW.DAT", srcFile}, "atrrom")
	if rc != 0 {
		t.Fatal("copyin returned non-zero")
	}
	img, _ := atr.LoadImage(atrPath)
	vtoc, _ := directory.ParseVtoc(img)
	entries, _ := directory.ParseDirectory(img, vtoc.MaxDirEntries)
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.PrettyName()
	}
	if !contains(names, "NEW.DAT") {
		t.Error("NEW.DAT not found after copyin")
	}
}

func TestLiteDOSExtfsRm(t *testing.T) {
	atrPath := litedosImageWithFiles(t)
	rc := run([]string{"rm", atrPath, "TEST.COM"}, "atrrom")
	if rc != 0 {
		t.Fatal("rm returned non-zero")
	}
	img, _ := atr.LoadImage(atrPath)
	vtoc, _ := directory.ParseVtoc(img)
	entries, _ := directory.ParseDirectory(img, vtoc.MaxDirEntries)
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.PrettyName()
	}
	if contains(names, "TEST.COM") {
		t.Error("TEST.COM should have been removed")
	}
}

// --- Real fixture tests ---

func TestLiteDOSInfoReal(t *testing.T) {
	path := findFixture("litedos_example.atr")
	if path == "" {
		t.Skip("litedos_example.atr not found")
	}
	out := captureStdout(t, func() {
		rc := run([]string{"info", path}, "atrfs")
		if rc != 0 {
			t.Error("info returned non-zero")
		}
	})
	if !strings.Contains(out, "LiteDOS-SE") {
		t.Error("expected LiteDOS-SE")
	}
	if !strings.Contains(out, "720") {
		t.Error("expected 720 in output")
	}
	if !strings.Contains(out, "Files: 16") {
		t.Error("expected Files: 16")
	}
}

func TestLiteDOSListReal(t *testing.T) {
	path := findFixture("litedos_example.atr")
	if path == "" {
		t.Skip("litedos_example.atr not found")
	}
	out := captureStdout(t, func() {
		run([]string{"list", path}, "atrfs")
	})
	if !strings.Contains(out, "LiteDOS.DUP") {
		t.Error("LiteDOS.DUP not in list")
	}
	if !strings.Contains(out, "LITEBAS.XEX") {
		t.Error("LITEBAS.XEX not in list")
	}
}

func TestLiteDOSExtractReal(t *testing.T) {
	path := findFixture("litedos_example.atr")
	if path == "" {
		t.Skip("litedos_example.atr not found")
	}
	outDir := t.TempDir()
	rc := run([]string{"extract", "LITEBAS.XEX", "if=" + path, "of=" + outDir}, "atrfs")
	if rc != 0 {
		t.Fatal("extract returned non-zero")
	}
	data, err := os.ReadFile(filepath.Join(outDir, "LITEBAS.XEX"))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 119 {
		t.Errorf("LITEBAS.XEX size = %d, want 119", len(data))
	}
}

// --- Regression tests: other FS types still work ---

func TestDos2InfoRegression(t *testing.T) {
	path := findFixture("dos2_example.atr")
	if path == "" {
		t.Skip("dos2_example.atr not found")
	}
	out := captureStdout(t, func() {
		rc := run([]string{"info", path}, "atrfs")
		if rc != 0 {
			t.Error("info returned non-zero")
		}
	})
	if !strings.Contains(out, "ATR disk image") {
		t.Error("expected ATR disk image in output")
	}
	if strings.Contains(out, "LiteDOS") {
		t.Error("DOS 2 image should not show LiteDOS")
	}
}

func TestMydosInfoRegression(t *testing.T) {
	path := findFixture("mydos_example.atr")
	if path == "" {
		t.Skip("mydos_example.atr not found")
	}
	out := captureStdout(t, func() {
		rc := run([]string{"info", path}, "atrfs")
		if rc != 0 {
			t.Error("info returned non-zero")
		}
	})
	if !strings.Contains(out, "MYDOS") {
		t.Error("expected MYDOS in output")
	}
	if strings.Contains(out, "LiteDOS") {
		t.Error("MyDOS image should not show LiteDOS")
	}
}

func TestDos2ListRegression(t *testing.T) {
	path := findFixture("dos2_example.atr")
	if path == "" {
		t.Skip("dos2_example.atr not found")
	}
	rc := run([]string{"list", path}, "atrfs")
	if rc != 0 {
		t.Error("list returned non-zero")
	}
}

func TestMydosListRegression(t *testing.T) {
	path := findFixture("mydos_example.atr")
	if path == "" {
		t.Skip("mydos_example.atr not found")
	}
	rc := run([]string{"list", path}, "atrfs")
	if rc != 0 {
		t.Error("list returned non-zero")
	}
}
