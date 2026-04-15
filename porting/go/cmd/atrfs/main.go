// Command atrfs lists and manages files in Atari 8-bit ATR disk images.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"atrfs/internal/atr"
	"atrfs/internal/atascii"
	"atrfs/internal/directory"
	"atrfs/internal/extractor"
	"atrfs/internal/fsmodel"
	"atrfs/internal/logutil"
	"atrfs/internal/operations"
	"atrfs/internal/preview"
	"atrfs/internal/spartados"
	"atrfs/internal/spartawrite"
	"atrfs/internal/writer"
)

func main() {
	os.Exit(run(os.Args[1:], os.Args[0]))
}

// run is the CLI entry point. Returns exit code.
func run(args []string, progName string) int {
	baseName := filepath.Base(progName)

	// argv[0] dispatch: if invoked as "atrrom", enter extfs mode
	if baseName == "atrrom" {
		return runExtfs(args)
	}

	if len(args) == 0 {
		printUsage()
		return 1
	}

	// Check for explicit "extfs" subcommand
	if args[0] == "extfs" {
		return runExtfs(args[1:])
	}

	// Check for "preview" subcommand
	if args[0] == "preview" {
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "Usage: atrfs preview FILE")
			return 1
		}
		return cmdPreview(args[1])
	}

	// Parse global flags before subcommand
	cmd := args[0]
	rest := args[1:]

	// Extract verbosity flags from rest
	verbose := 0
	var filtered []string
	for _, a := range rest {
		if a == "-v" {
			verbose++
		} else if a == "-vv" {
			verbose += 2
		} else {
			filtered = append(filtered, a)
		}
	}
	logutil.Level = verbose

	// Also check if -v is before subcommand
	if cmd == "-v" || cmd == "-vv" {
		if cmd == "-vv" {
			verbose += 2
		} else {
			verbose++
		}
		logutil.Level = verbose
		if len(filtered) == 0 {
			printUsage()
			return 1
		}
		cmd = filtered[0]
		filtered = filtered[1:]
	}

	rest = preprocessIfOf(filtered)

	switch cmd {
	case "info":
		return cmdInfo(rest)
	case "list":
		return cmdList(rest)
	case "cat":
		return cmdCat(rest)
	case "extract":
		return cmdExtract(rest)
	case "extract-all":
		return cmdExtractAll(rest)
	case "add":
		return cmdAdd(rest)
	case "remove":
		return cmdRemove(rest)
	case "update":
		return cmdUpdate(rest)
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n", cmd)
		printUsage()
		return 1
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, `Usage: atrfs [-v|-vv] COMMAND [args...]

Commands:
  info       Show image information
  list       List files in ATR image
  cat        Print file contents to stdout
  extract    Extract files matching a pattern
  extract-all Extract all files
  add        Add a file to the ATR image
  remove     Remove a file from the ATR image
  update     Update a file in the ATR image
  extfs      Midnight Commander VFS helper
  preview    Preview a file with ATASCII conversion`)
}

// preprocessIfOf converts if=X and of=X to --if X and --of X for flag parsing.
func preprocessIfOf(args []string) []string {
	var result []string
	for _, a := range args {
		if strings.HasPrefix(a, "if=") {
			result = append(result, "--if", a[3:])
		} else if strings.HasPrefix(a, "of=") {
			result = append(result, "--of", a[3:])
		} else {
			result = append(result, a)
		}
	}
	return result
}

// flagsFirst reorders args so all flags come before positional args.
// This works around Go's flag package stopping at the first non-flag argument.
func flagsFirst(args []string) []string {
	var flags, positional []string

	// Known boolean flags (no value following)
	boolFlags := map[string]bool{
		"--json": true, "--verbose": true, "--raw": true,
		"--overwrite": true, "--text": true,
	}

	i := 0
	for i < len(args) {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			if boolFlags[a] {
				flags = append(flags, a)
				i++
			} else {
				// Flag with value (e.g. --if, --of, --name)
				flags = append(flags, a)
				i++
				if i < len(args) {
					flags = append(flags, args[i])
					i++
				}
			}
		} else {
			positional = append(positional, a)
			i++
		}
	}
	return append(flags, positional...)
}

// loadImage loads an ATR image and returns it.
func loadImage(path string) (*atr.Image, error) {
	return atr.LoadImage(path)
}

// --- Formatting helpers ---

type entryDict struct {
	Name        string `json:"name"`
	Name83      string `json:"name83"`
	Size        int    `json:"size"`
	SectorCount int    `json:"sector_count"`
	StartSector int    `json:"start_sector"`
	Flags       int    `json:"flags"`
	Locked      bool   `json:"locked"`
	Directory   bool   `json:"directory"`
	EntryIndex  int    `json:"entry_index"`
}

// --- Commands ---

func cmdInfo(args []string) int {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "Usage: atrfs info IMAGE")
		return 1
	}
	imagePath := args[0]
	img, err := loadImage(imagePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	if spartados.IsSpartaDOS(img) {
		return cmdInfoSparta(img)
	}

	vtoc, err := directory.ParseVtoc(img)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	entries, err := directory.ParseDirectory(img, vtoc.MaxDirEntries)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	fmt.Println("Format: ATR disk image")
	fmt.Printf("Sector size: %d bytes\n", img.SectorSize())
	fmt.Printf("Sectors: %d\n", img.SectorCount())
	sizeKB := float64(img.SectorCount()*img.SectorSize()) / 1024.0
	fmt.Printf("Image size: %d bytes (%.0f KB)\n", img.SectorCount()*img.SectorSize(), sizeKB)
	fsName := strings.ToUpper(vtoc.DOSType)
	if vtoc.DOSType == "litedos" {
		fsName = "LiteDOS-SE"
	}
	fmt.Printf("Filesystem: %s\n", fsName)
	fmt.Printf("VTOC: sector %d\n", vtoc.VtocSector)
	if vtoc.DOSType == "litedos" {
		fmt.Printf("Cluster size: %d sectors\n", vtoc.ClusterSize)
	}
	fmt.Printf("Free sectors: %d of %d\n", vtoc.FreeSectors, vtoc.TotalSecs)
	fmt.Printf("Files: %d\n", len(entries))
	return 0
}

func cmdInfoSparta(img *atr.Image) int {
	sb, err := spartados.ParseSuperblock(img)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	entries, err := spartados.ParseDirectory(img, sb.RootMap)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	fmt.Println("Format: ATR disk image")
	fmt.Printf("Sector size: %d bytes\n", img.SectorSize())
	fmt.Printf("Sectors: %d\n", img.SectorCount())
	sizeKB := float64(img.SectorCount()*img.SectorSize()) / 1024.0
	fmt.Printf("Image size: %d bytes (%.0f KB)\n", img.SectorCount()*img.SectorSize(), sizeKB)
	fmt.Println("Filesystem: SpartaDOS")
	fmt.Printf("Volume: %s\n", sb.VolName)
	dirs := 0
	for _, e := range entries {
		if e.IsDirectory() {
			dirs++
		}
	}
	fmt.Printf("Files: %d, Directories: %d\n", len(entries)-dirs, dirs)
	return 0
}

func cmdList(args []string) int {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	useJSON := fs.Bool("json", false, "Output as JSON")
	verbose := fs.Bool("verbose", false, "Show extra fields")
	if err := fs.Parse(flagsFirst(args)); err != nil {
		return 1
	}
	if fs.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "Usage: atrfs list IMAGE [--json] [--verbose]")
		return 1
	}
	img, err := loadImage(fs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	if spartados.IsSpartaDOS(img) {
		return cmdListSparta(img, *useJSON, *verbose)
	}

	vtoc, err := directory.ParseVtoc(img)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	entries, err := directory.ParseDirectory(img, vtoc.MaxDirEntries)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	if *useJSON {
		var data []entryDict
		for _, e := range entries {
			size, _ := extractor.FileSize(img, &e)
			data = append(data, entryDict{
				Name: e.PrettyName(), Name83: e.Name83, Size: size,
				SectorCount: e.SectorCount, StartSector: e.StartSector,
				Flags: int(e.Flags), Locked: e.IsLocked(),
				Directory: e.IsDirectory(), EntryIndex: e.EntryIndex,
			})
		}
		enc, _ := json.MarshalIndent(data, "", "  ")
		fmt.Println(string(enc))
		return 0
	}

	header := fmt.Sprintf("%-12s  %6s  %8s  %10s  FL", "NAME", "SIZE", "SECTORS", "START")
	if *verbose {
		header += fmt.Sprintf("  %7s  %4s", "FLAGS", "IDX")
	}
	fmt.Println(header)
	fmt.Println(strings.Repeat("-", len(header)))
	for _, e := range entries {
		size, _ := extractor.FileSize(img, &e)
		flagsStr := " "
		if e.IsLocked() {
			flagsStr = "L"
		}
		flagsStr += " "
		if e.IsDirectory() {
			flagsStr = flagsStr[:1] + "D"
		}
		line := fmt.Sprintf("%-12s  %6d  sec=%4d  start=%5d  %s",
			e.PrettyName(), size, e.SectorCount, e.StartSector, flagsStr)
		if *verbose {
			line += fmt.Sprintf("  fl=0x%02X  idx=%2d", e.Flags, e.EntryIndex)
		}
		fmt.Println(line)
	}
	return 0
}

func cmdListSparta(img *atr.Image, useJSON, verbose bool) int {
	sb, err := spartados.ParseSuperblock(img)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	entries, err := spartados.ParseDirectory(img, sb.RootMap)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	if useJSON {
		var data []entryDict
		for _, e := range entries {
			data = append(data, entryDict{
				Name: e.PrettyName(), Name83: e.Name83, Size: e.FileSize,
				SectorCount: e.SectorCount(), StartSector: e.StartSector(),
				Flags: int(e.Flags), Locked: e.IsLocked(),
				Directory: e.IsDirectory(), EntryIndex: e.EntryIndex,
			})
		}
		enc, _ := json.MarshalIndent(data, "", "  ")
		fmt.Println(string(enc))
		return 0
	}

	header := fmt.Sprintf("%-30s  %6s  %8s  %10s  FL", "NAME", "SIZE", "SECTORS", "START")
	if verbose {
		header += fmt.Sprintf("  %7s  %4s", "FLAGS", "IDX")
	}
	fmt.Println(header)
	fmt.Println(strings.Repeat("-", len(header)))
	for _, e := range entries {
		name := e.PrettyName()
		if e.IsDirectory() {
			name += "/"
		}
		flagsStr := " "
		if e.IsLocked() {
			flagsStr = "L"
		}
		flagsStr += " "
		if e.IsDirectory() {
			flagsStr = flagsStr[:1] + "D"
		}
		line := fmt.Sprintf("%-30s  %6d  sec=%4d  start=%5d  %s",
			name, e.FileSize, e.SectorCount(), e.StartSector(), flagsStr)
		if verbose {
			line += fmt.Sprintf("  fl=0x%02X  idx=%2d", e.Flags, e.EntryIndex)
		}
		fmt.Println(line)
	}
	return 0
}

func cmdCat(args []string) int {
	fs := flag.NewFlagSet("cat", flag.ContinueOnError)
	imagePath := fs.String("if", "", "Input ATR image")
	raw := fs.Bool("raw", false, "Output raw bytes")
	if err := fs.Parse(flagsFirst(args)); err != nil {
		return 1
	}
	if *imagePath == "" || fs.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "Usage: atrfs cat NAME if=IMAGE [--raw]")
		return 1
	}
	name := fs.Arg(0)
	img, err := loadImage(*imagePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	if spartados.IsSpartaDOS(img) {
		return cmdCatSparta(img, name, *raw)
	}

	vtoc, err := directory.ParseVtoc(img)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	entries, err := directory.ParseDirectory(img, vtoc.MaxDirEntries)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	var matched *directory.DirEntry
	for i := range entries {
		if strings.EqualFold(entries[i].PrettyName(), name) {
			matched = &entries[i]
			break
		}
	}
	if matched == nil {
		fmt.Fprintf(os.Stderr, "File not found: %s\n", name)
		return 1
	}

	data, err := extractor.ExtractFile(img, matched)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error reading %s: %v\n", matched.PrettyName(), err)
		return 1
	}

	if *raw {
		os.Stdout.Write(data)
	} else {
		fmt.Print(atascii.ToUnix(data))
	}
	return 0
}

func cmdCatSparta(img *atr.Image, name string, raw bool) int {
	sb, err := spartados.ParseSuperblock(img)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	entries, err := spartados.ParseDirectory(img, sb.RootMap)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	var matched *spartados.Entry
	for i := range entries {
		if strings.EqualFold(entries[i].PrettyName(), name) {
			matched = &entries[i]
			break
		}
	}
	if matched == nil {
		fmt.Fprintf(os.Stderr, "File not found: %s\n", name)
		return 1
	}

	data, err := spartados.ExtractFile(img, matched)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error reading %s: %v\n", matched.PrettyName(), err)
		return 1
	}

	if raw {
		os.Stdout.Write(data)
	} else {
		fmt.Print(atascii.ToUnix(data))
	}
	return 0
}

func cmdExtract(args []string) int {
	fs := flag.NewFlagSet("extract", flag.ContinueOnError)
	imagePath := fs.String("if", "", "Input ATR image")
	outDir := fs.String("of", ".", "Output directory")
	overwrite := fs.Bool("overwrite", false, "Overwrite existing files")
	text := fs.Bool("text", false, "Convert ATASCII to Unix text")
	if err := fs.Parse(flagsFirst(args)); err != nil {
		return 1
	}
	if *imagePath == "" || fs.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "Usage: atrfs extract PATTERN if=IMAGE [of=DIR]")
		return 1
	}
	pattern := fs.Arg(0)
	return doExtract(*imagePath, pattern, *outDir, *overwrite, *text)
}

func cmdExtractAll(args []string) int {
	fs := flag.NewFlagSet("extract-all", flag.ContinueOnError)
	imagePath := fs.String("if", "", "Input ATR image")
	outDir := fs.String("of", ".", "Output directory")
	overwrite := fs.Bool("overwrite", false, "Overwrite existing files")
	text := fs.Bool("text", false, "Convert ATASCII to Unix text")
	if err := fs.Parse(flagsFirst(args)); err != nil {
		return 1
	}
	if *imagePath == "" {
		fmt.Fprintln(os.Stderr, "Usage: atrfs extract-all if=IMAGE [of=DIR]")
		return 1
	}
	return doExtract(*imagePath, "*", *outDir, *overwrite, *text)
}

func doExtract(imagePath, pattern, outDir string, overwrite, text bool) int {
	img, err := loadImage(imagePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	if spartados.IsSpartaDOS(img) {
		return doExtractSparta(img, pattern, outDir, overwrite, text)
	}

	vtoc, err := directory.ParseVtoc(img)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	entries, err := directory.ParseDirectory(img, vtoc.MaxDirEntries)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	var matched []directory.DirEntry
	for _, e := range entries {
		if pattern == "*" || matchGlob(strings.ToUpper(pattern), strings.ToUpper(e.PrettyName())) {
			matched = append(matched, e)
		}
	}
	if len(matched) == 0 {
		fmt.Fprintf(os.Stderr, "No files matching pattern: %s\n", pattern)
		return 1
	}

	os.MkdirAll(outDir, 0755)
	errors := 0
	for _, e := range matched {
		dest := filepath.Join(outDir, e.PrettyName())
		if _, err := os.Stat(dest); err == nil && !overwrite {
			fmt.Fprintf(os.Stderr, "SKIP %s (exists, use --overwrite)\n", e.PrettyName())
			errors++
			continue
		}
		data, err := extractor.ExtractFile(img, &e)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR extracting %s: %v\n", e.PrettyName(), err)
			errors++
			continue
		}
		if text {
			os.WriteFile(dest, []byte(atascii.ToUnix(data)), 0644)
		} else {
			os.WriteFile(dest, data, 0644)
		}
		fmt.Printf("  %-12s  %6d bytes\n", e.PrettyName(), len(data))
	}
	if errors > 0 {
		return 1
	}
	return 0
}

func doExtractSparta(img *atr.Image, pattern, outDir string, overwrite, text bool) int {
	sb, err := spartados.ParseSuperblock(img)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	entries, err := spartados.ParseDirectory(img, sb.RootMap)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	var matched []spartados.Entry
	for _, e := range entries {
		if e.IsDirectory() {
			continue
		}
		if pattern == "*" || matchGlob(strings.ToUpper(pattern), strings.ToUpper(e.PrettyName())) {
			matched = append(matched, e)
		}
	}
	if len(matched) == 0 {
		fmt.Fprintf(os.Stderr, "No files matching pattern: %s\n", pattern)
		return 1
	}

	os.MkdirAll(outDir, 0755)
	errors := 0
	for _, e := range matched {
		dest := filepath.Join(outDir, e.PrettyName())
		os.MkdirAll(filepath.Dir(dest), 0755)
		if _, err := os.Stat(dest); err == nil && !overwrite {
			fmt.Fprintf(os.Stderr, "SKIP %s (exists, use --overwrite)\n", e.PrettyName())
			errors++
			continue
		}
		data, err := spartados.ExtractFile(img, &e)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR extracting %s: %v\n", e.PrettyName(), err)
			errors++
			continue
		}
		if text {
			os.WriteFile(dest, []byte(atascii.ToUnix(data)), 0644)
		} else {
			os.WriteFile(dest, data, 0644)
		}
		fmt.Printf("  %-30s  %6d bytes\n", e.PrettyName(), len(data))
	}
	if errors > 0 {
		return 1
	}
	return 0
}

// --- Write commands ---

func cmdAdd(args []string) int {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	imagePath := fs.String("if", "", "Input ATR image")
	outPath := fs.String("of", "", "Output ATR image")
	nameOverride := fs.String("name", "", "Override ATR filename (8.3)")
	if err := fs.Parse(flagsFirst(args)); err != nil {
		return 1
	}
	if *imagePath == "" || *outPath == "" || fs.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "Usage: atrfs add HOST_FILE if=IMAGE of=NEW_IMAGE [--name NAME83]")
		return 1
	}
	hostFile := fs.Arg(0)
	hostData, err := os.ReadFile(hostFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	name := *nameOverride
	if name == "" {
		name = filepath.Base(hostFile)
	}

	img, err := loadImage(*imagePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	if spartados.IsSpartaDOS(img) {
		return cmdSpartaWrite(img, "add", name, hostData, *outPath)
	}

	model, err := fsmodel.LoadModel(img)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	if err := operations.AddFile(model, hostData, name); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	fmt.Printf("Adding %s (%d bytes)\n", name, len(hostData))
	return writeOutput(model, *outPath)
}

func cmdRemove(args []string) int {
	fs := flag.NewFlagSet("remove", flag.ContinueOnError)
	imagePath := fs.String("if", "", "Input ATR image")
	outPath := fs.String("of", "", "Output ATR image")
	if err := fs.Parse(flagsFirst(args)); err != nil {
		return 1
	}
	if *imagePath == "" || *outPath == "" || fs.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "Usage: atrfs remove NAME if=IMAGE of=NEW_IMAGE")
		return 1
	}
	name := fs.Arg(0)

	img, err := loadImage(*imagePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	if spartados.IsSpartaDOS(img) {
		return cmdSpartaWrite(img, "remove", name, nil, *outPath)
	}

	model, err := fsmodel.LoadModel(img)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	if err := operations.RemoveFile(model, name); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	fmt.Printf("Removing %s\n", name)
	return writeOutput(model, *outPath)
}

func cmdUpdate(args []string) int {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	imagePath := fs.String("if", "", "Input ATR image")
	outPath := fs.String("of", "", "Output ATR image")
	nameOverride := fs.String("name", "", "Override ATR filename (8.3)")
	if err := fs.Parse(flagsFirst(args)); err != nil {
		return 1
	}
	if *imagePath == "" || *outPath == "" || fs.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "Usage: atrfs update HOST_FILE if=IMAGE of=NEW_IMAGE [--name NAME83]")
		return 1
	}
	hostFile := fs.Arg(0)
	hostData, err := os.ReadFile(hostFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	name := *nameOverride
	if name == "" {
		name = filepath.Base(hostFile)
	}

	img, err := loadImage(*imagePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	if spartados.IsSpartaDOS(img) {
		return cmdSpartaWrite(img, "update", name, hostData, *outPath)
	}

	if _, err := writer.ValidateName83(name); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	model, err := fsmodel.LoadModel(img)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	if err := operations.UpdateFile(model, hostData, name); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	fmt.Printf("Updating %s (%d bytes)\n", name, len(hostData))
	return writeOutput(model, *outPath)
}

func writeOutput(model *fsmodel.Model, outPath string) int {
	data, err := writer.RebuildImage(model)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	if err := os.WriteFile(outPath, data, 0644); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	fmt.Printf("Written: %s (%d bytes)\n", outPath, len(data))
	return 0
}

func cmdSpartaWrite(img *atr.Image, op, name string, hostData []byte, outPath string) int {
	model, err := spartawrite.LoadModel(img)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	switch op {
	case "add":
		if err := spartawrite.AddFile(model, hostData, name); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		fmt.Printf("Adding %s (%d bytes)\n", name, len(hostData))
	case "remove":
		if err := spartawrite.RemoveFile(model, name); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		fmt.Printf("Removing %s\n", name)
	case "update":
		if _, err := writer.ValidateName83(name); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		if err := spartawrite.UpdateFile(model, hostData, name); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		fmt.Printf("Updating %s (%d bytes)\n", name, len(hostData))
	}

	data := spartawrite.RebuildImage(model)
	if err := os.WriteFile(outPath, data, 0644); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	fmt.Printf("Written: %s (%d bytes)\n", outPath, len(data))
	return 0
}

// --- Preview ---

func cmdPreview(filePath string) int {
	data, err := os.ReadFile(filePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	filename := filepath.Base(filePath)
	if preview.IsProbablyAtasciiText(data, filename) {
		fmt.Print(atascii.ToUnix(data))
	} else {
		fmt.Println(preview.BinaryMessage)
	}
	return 0
}

// --- Extfs (Midnight Commander) ---

func runExtfs(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "Usage: atrfs extfs {list|copyout|copyin|rm} ARCHIVE [...]")
		return 1
	}

	op := args[0]
	opArgs := args[1:]

	switch op {
	case "list":
		if len(opArgs) < 1 {
			fmt.Fprintln(os.Stderr, "Usage: atrfs extfs list ARCHIVE")
			return 1
		}
		return extfsList(opArgs[0])
	case "copyout":
		if len(opArgs) < 3 {
			fmt.Fprintln(os.Stderr, "Usage: atrfs extfs copyout ARCHIVE STOREDFILENAME DEST")
			return 1
		}
		return extfsCopyout(opArgs[0], opArgs[1], opArgs[2])
	case "copyin":
		if len(opArgs) < 3 {
			fmt.Fprintln(os.Stderr, "Usage: atrfs extfs copyin ARCHIVE STOREDFILENAME SOURCEFILE")
			return 1
		}
		return extfsCopyin(opArgs[0], opArgs[1], opArgs[2])
	case "rm":
		if len(opArgs) < 2 {
			fmt.Fprintln(os.Stderr, "Usage: atrfs extfs rm ARCHIVE STOREDFILENAME")
			return 1
		}
		return extfsRm(opArgs[0], opArgs[1])
	case "mkdir", "rmdir":
		fmt.Fprintln(os.Stderr, "DOS 2.0 directories are not user-modifiable")
		return 1
	default:
		fmt.Fprintf(os.Stderr, "Unknown extfs operation: %s\n", op)
		return 1
	}
}

func validateFlatName(name string) error {
	if strings.ContainsAny(name, "/\\") {
		return fmt.Errorf("directory separators not supported in filename: %q", name)
	}
	return nil
}

func extfsList(archive string) int {
	img, err := loadImage(archive)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	if spartados.IsSpartaDOS(img) {
		sb, err := spartados.ParseSuperblock(img)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		entries, err := spartados.ParseDirectory(img, sb.RootMap)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		for _, e := range entries {
			perm := "rw-r--r--"
			if e.IsLocked() {
				perm = "r--r--r--"
			}
			kind := "-"
			name := e.PrettyName()
			if e.IsDirectory() {
				kind = "d"
				name += "/"
			}
			fmt.Printf("%s%s 1 0 0 %d Jan 01 2000 %s\n", kind, perm, e.FileSize, name)
		}
		return 0
	}

	vtoc, err := directory.ParseVtoc(img)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	entries, err := directory.ParseDirectory(img, vtoc.MaxDirEntries)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	for _, e := range entries {
		size, _ := extractor.FileSize(img, &e)
		perm := "rw-r--r--"
		if e.IsLocked() {
			perm = "r--r--r--"
		}
		fmt.Printf("-%s 1 0 0 %d Jan 01 2000 %s\n", perm, size, e.PrettyName())
	}
	return 0
}

func extfsCopyout(archive, storedName, dest string) int {
	img, err := loadImage(archive)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	if spartados.IsSpartaDOS(img) {
		sb, err := spartados.ParseSuperblock(img)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		entries, err := spartados.ParseDirectory(img, sb.RootMap)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		for i := range entries {
			if strings.EqualFold(entries[i].PrettyName(), storedName) {
				data, err := spartados.ExtractFile(img, &entries[i])
				if err != nil {
					fmt.Fprintf(os.Stderr, "Error: %v\n", err)
					return 1
				}
				return writeFileSafe(dest, data)
			}
		}
		fmt.Fprintf(os.Stderr, "File not found: %s\n", storedName)
		return 1
	}

	if err := validateFlatName(storedName); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	vtoc, err := directory.ParseVtoc(img)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	entries, err := directory.ParseDirectory(img, vtoc.MaxDirEntries)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	for i := range entries {
		if strings.EqualFold(entries[i].PrettyName(), storedName) {
			data, err := extractor.ExtractFile(img, &entries[i])
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				return 1
			}
			return writeFileSafe(dest, data)
		}
	}
	fmt.Fprintf(os.Stderr, "File not found: %s\n", storedName)
	return 1
}

func extfsCopyin(archive, storedName, sourceFile string) int {
	if err := validateFlatName(storedName); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	if _, err := writer.ValidateName83(storedName); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	hostData, err := os.ReadFile(sourceFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	img, err := loadImage(archive)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	if spartados.IsSpartaDOS(img) {
		model, err := spartawrite.LoadModel(img)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		exists := false
		for _, e := range model.Entries {
			if strings.EqualFold(e.PrettyName(), storedName) {
				exists = true
				break
			}
		}
		if exists {
			spartawrite.UpdateFile(model, hostData, storedName)
		} else {
			spartawrite.AddFile(model, hostData, storedName)
		}
		data := spartawrite.RebuildImage(model)
		return atomicWrite(archive, data)
	}

	model, err := fsmodel.LoadModel(img)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	exists := false
	for _, e := range model.Entries {
		if strings.EqualFold(e.PrettyName(), storedName) {
			exists = true
			break
		}
	}
	if exists {
		operations.UpdateFile(model, hostData, storedName)
	} else {
		operations.AddFile(model, hostData, storedName)
	}
	data, err := writer.RebuildImage(model)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	return atomicWrite(archive, data)
}

func extfsRm(archive, storedName string) int {
	if err := validateFlatName(storedName); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	img, err := loadImage(archive)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}

	if spartados.IsSpartaDOS(img) {
		model, err := spartawrite.LoadModel(img)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		if err := spartawrite.RemoveFile(model, storedName); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			return 1
		}
		data := spartawrite.RebuildImage(model)
		return atomicWrite(archive, data)
	}

	model, err := fsmodel.LoadModel(img)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	if err := operations.RemoveFile(model, storedName); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	data, err := writer.RebuildImage(model)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	return atomicWrite(archive, data)
}

// atomicWrite writes data to path atomically (temp + fsync + rename).
func atomicWrite(path string, data []byte) int {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".atrfs_tmp_")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	tmpPath := f.Name()
	defer func() {
		f.Close()
		os.Remove(tmpPath)
	}()

	if _, err := f.Write(data); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	if err := f.Sync(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	f.Close()
	if err := os.Rename(tmpPath, path); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	return 0
}

func writeFileSafe(path string, data []byte) int {
	if err := os.WriteFile(path, data, 0644); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		return 1
	}
	return 0
}

// matchGlob provides simple glob matching with * and ? wildcards.
func matchGlob(pattern, s string) bool {
	for len(pattern) > 0 {
		switch pattern[0] {
		case '*':
			// Skip consecutive *
			for len(pattern) > 0 && pattern[0] == '*' {
				pattern = pattern[1:]
			}
			if len(pattern) == 0 {
				return true
			}
			for i := 0; i <= len(s); i++ {
				if matchGlob(pattern, s[i:]) {
					return true
				}
			}
			return false
		case '?':
			if len(s) == 0 {
				return false
			}
			pattern = pattern[1:]
			s = s[1:]
		default:
			if len(s) == 0 || pattern[0] != s[0] {
				return false
			}
			pattern = pattern[1:]
			s = s[1:]
		}
	}
	return len(s) == 0
}
