# atrfs

Atari ATR disk image filesystem tool.

Reads, writes, and modifies files stored in Atari 8-bit floppy disk images
in ATR format. The filesystem type is detected automatically from the image
contents.

## Supported filesystems

| Filesystem | Read | Write | Notes |
|---|---|---|---|
| DOS 2.0 | Yes | Yes | 10-bit sector links, up to 1023 sectors |
| DOS 2.5 | Yes | Yes | Extended VTOC for enhanced-density images |
| MyDOS | Yes | Partial | 16-bit sector links; write produces DOS 2.0 output |
| LiteDOS-SE | Yes | Yes | Cluster-based allocation, variable directory sizes |
| SpartaDOS | Yes | Yes | Root directory only for writes |
| BW-DOS | Yes | Yes | Root directory only for writes |

Supported image densities: single density (SD, 128 bytes/sector),
enhanced density (ED, 128 bytes/sector, 1040 sectors),
and double density (DD, 256 bytes/sector).

## Installation

### Pre-built binaries

Download a binary for your platform from the
[Releases](bin) page.

| Platform | Binary |
|---|---|
| Linux amd64 | `atrfs-linux-amd64` |
| Linux arm64 | `atrfs-linux-arm64` |
| macOS amd64 | `atrfs-darwin-amd64` |
| macOS arm64 | `atrfs-darwin-arm64` |
| FreeBSD amd64 | `atrfs-freebsd-amd64` |
| FreeBSD 386 | `atrfs-freebsd-386` |
| Windows amd64 | `atrfs-windows-amd64.exe` |
| Windows arm64 | `atrfs-windows-arm64.exe` |

Non-Windows packages also include an `atrrom` symlink for Midnight Commander
integration.

## Usage

```
atrfs [-v | -vv] command [args...]
```

### Show image information

```sh
atrfs info game.atr
```

Displays image geometry, filesystem type, VTOC location, free-sector count,
and file count. For LiteDOS-SE images the cluster size is also shown.
For SpartaDOS images the volume name is displayed.

### List files

```sh
atrfs list game.atr
atrfs list game.atr --json
atrfs list game.atr --verbose
```

### Print a file to the terminal

```sh
atrfs cat README.TXT if=game.atr
```

By default, ATASCII end-of-line bytes (0x9B) are converted to Unix newlines.
Use `--raw` for byte-exact output:

```sh
atrfs cat GAME.XEX if=game.atr --raw > game.xex
```

### Extract files

```sh
atrfs extract "*.COM" if=game.atr of=out/
atrfs extract "*.TXT" if=game.atr of=out/ --text
atrfs extract-all if=game.atr of=out/ --overwrite
```

Without `of=`, files are extracted to the current directory.
Use `--text` for ATASCII-to-Unix conversion; without it, extraction is
byte-exact. Use `--overwrite` to replace existing files.

### Add a file

```sh
atrfs add player.xex if=game.atr of=new.atr
atrfs add player.xex if=game.atr of=new.atr --name PLAYER.XEX
```

The host file's basename is used as the ATR filename unless `--name` is given.
Filenames are validated as 8.3 format.

### Remove a file

```sh
atrfs remove OLD.DAT if=game.atr of=new.atr
```

### Update an existing file

```sh
atrfs update config.sys if=game.atr of=new.atr
```

Replaces the contents of an existing file. The original directory-entry name
casing is preserved unless `--name` is given.

### Verbose logging

```sh
atrfs -v list game.atr
atrfs -vv info game.atr
```

Add `-v` or `-vv` before the subcommand for info/debug logging to stderr.

## Options

| Option | Commands | Description |
|---|---|---|
| `-v` | all | Informational log messages |
| `-vv` | all | Debug-level log messages |
| `--json` | list | Output as JSON array |
| `--verbose` | list | Show raw flags and entry index |
| `--raw` | cat | Byte-exact output, no ATASCII conversion |
| `--overwrite` | extract, extract-all | Overwrite existing host files |
| `--text` | extract, extract-all | Apply ATASCII-to-Unix conversion |
| `--name NAME83` | add, update | Override the ATR filename (8.3 format) |
| `if=IMAGE` | cat, extract, extract-all, add, remove, update | Input ATR image |
| `of=DEST` | extract, extract-all, add, remove, update | Output file or directory |

Write commands (`add`, `remove`, `update`) never modify the input image
in place. The result is always written to `of=NEW_IMAGE`.

## Midnight Commander integration

atrfs implements the Midnight Commander extfs protocol. When invoked as
`atrrom` (argv\[0\] dispatch), it enters extfs mode automatically.

### Setup

1. Install the binary:
   ```sh
   cp atrfs /usr/local/bin/atrfs
   ```

2. Create the extfs symlink:
   ```sh
   ln -s /usr/local/bin/atrfs /usr/local/share/mc/extfs.d/atrrom
   ```

3. Add to `~/.config/mc/mc.ext.ini` (see [`docs/mc.ext.ini`](docs/mc.ext.ini)
   for a complete example):
   ```ini
   [atr]
   Shell=.atr
   Open=%cd %p/atrrom://
   View=%view{ascii} /usr/local/bin/atrfs extfs list %f
   ```

### extfs operations

```sh
atrfs extfs list game.atr
atrfs extfs copyout game.atr HELLO.TXT /tmp/hello.txt
atrfs extfs copyin game.atr NEW.TXT /tmp/new.txt
atrfs extfs rm game.atr OLD.DAT
```

Writes (`copyin`, `rm`) are atomic: temporary file, fsync, rename.

### Preview (F3 viewer)

The `preview` command detects ATASCII text and prints the Unix-converted
version. Add to `mc.ext.ini`:

```ini
[atrrom-preview]
Directory=atrrom://
View=%view{ascii} /usr/local/bin/atrfs preview %f
```

## Filesystem details

### DOS 2.0 / DOS 2.5

The standard Atari DOS filesystem. VTOC at sector 360; directory at sectors
361-368 with up to 64 entries. DOS 2.0 uses 10-bit sector links (max 1023
sectors). DOS 2.5 adds an extended VTOC at sector 1024 to support
enhanced-density images (up to 1040 sectors).

### MyDOS

Compatible with DOS 2.0 but extends sector links to 16 bits, allowing images
larger than 1023 sectors. Subdirectories are detected but not traversed;
atrfs presents a flat listing of the root directory only.

### LiteDOS-SE

A lightweight DOS identified by VTOC byte 0 having bits 7-6 set to `01`.
Uses cluster-based allocation: the bitmap tracks clusters rather than
individual sectors. Cluster sizes range from 1 to 64 sectors, determining
the maximum number of directory entries (8 to 1016) and the VTOC start
sector. Sector linking is identical to DOS 2.0 (10-bit) on disks with up to
1024 sectors and switches to 16-bit links on larger disks.

### SpartaDOS / BW-DOS

Detected via boot-sector signature (byte 7 = 0x80). Uses a superblock,
sector map chains, and 23-byte directory entries with timestamps.
Subdirectories are supported for reading. Write operations are limited to the
root directory.

## Limitations

- SpartaDOS write operations work on the root directory only.
- MyDOS subdirectories are detected but not traversed.
- MyDOS images larger than 1023 sectors can be read, but write operations
  produce DOS 2.0 format output.
- LiteDOS-SE with large cluster sizes (8 sectors and above) has not been
  extensively validated against real large-partition images.
- DOS 2.0 and LiteDOS-SE directory entries do not contain timestamps.
  Dates shown in extfs listings are synthetic.
- In DD images the first three boot sectors are stored as 128-byte records
  in the ATR file.

## See also

- [ATR disk image format](https://www.atarimax.com/jindroush.atari.org/afmtatr.html)
- [`atrfs.1`](atrfs.1) - Unix manual page (`man ./atrfs.1`)
