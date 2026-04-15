"""Command-line interface for atrfs."""
from __future__ import annotations

import argparse
import fnmatch
import json
import logging
import os
import sys
import tempfile
from pathlib import Path
from typing import Optional

from src.atascii import atascii_to_unix
from src.atr import AtrImage, encode_image, load_image
from src.directory import (
    DirEntry,
    VtocInfo,
    detect_dos_type,
    parse_directory,
    parse_vtoc,
)
from src.extractor import extract_file, file_size
from src.fsmodel import AtrFsModel, load_model
from src.operations import add_file, remove_file, update_file
from src.preview import BINARY_MESSAGE, is_probably_atascii_text
from src.spartados import (
    SpartaEntry,
    is_spartados,
    parse_superblock,
    parse_directory as sparta_parse_directory,
    extract_file as sparta_extract_file,
)
from src.sparta_write import (
    load_sparta_model,
    rebuild_sparta_image,
    sparta_add_file,
    sparta_remove_file,
    sparta_update_file,
)
from src.writer import rebuild_image, validate_name83


def _format_entry_line(
    entry: DirEntry, size: int, verbose: bool = False,
) -> str:
    """Format a directory entry as a text line."""
    flags_str = ""
    if entry.is_locked:
        flags_str += "L"
    else:
        flags_str += " "
    if entry.is_directory:
        flags_str += "D"
    else:
        flags_str += " "

    line = (
        f"{entry.pretty_name:12s}  {size:6d}  "
        f"sec={entry.sector_count:4d}  "
        f"start={entry.start_sector:5d}  {flags_str}"
    )
    if verbose:
        line += f"  fl=0x{entry.flags:02X}  idx={entry.entry_index:2d}"
    return line


def _entry_to_dict(entry: DirEntry, size: int) -> dict:
    """Convert entry to a JSON-serializable dict."""
    return {
        "name": entry.pretty_name,
        "name83": entry.name83,
        "size": size,
        "sector_count": entry.sector_count,
        "start_sector": entry.start_sector,
        "flags": entry.flags,
        "locked": entry.is_locked,
        "directory": entry.is_directory,
        "entry_index": entry.entry_index,
    }


def cmd_info(
    img: AtrImage, vtoc: VtocInfo, entries: list[DirEntry],
) -> int:
    """Print image info."""
    print(f"Format: ATR disk image")
    print(f"Sector size: {img.sector_size} bytes")
    print(f"Sectors: {img.sector_count}")
    size_kb = img.sector_count * img.sector_size / 1024
    print(f"Image size: {img.sector_count * img.sector_size} bytes ({size_kb:.0f} KB)")
    fs_label = vtoc.dos_type.upper()
    if vtoc.dos_type == "litedos":
        fs_label = "LiteDOS-SE"
    print(f"Filesystem: {fs_label}")
    if vtoc.dos_type == "litedos" and vtoc.cluster_size > 1:
        print(f"Cluster size: {vtoc.cluster_size} sectors/cluster")
    print(f"VTOC: sector {vtoc.vtoc_sector}")
    print(f"Free sectors: {vtoc.free_sectors} of {vtoc.total_sectors}")
    print(f"Files: {len(entries)}")
    return 0


def cmd_list(
    img: AtrImage,
    entries: list[DirEntry],
    use_json: bool = False,
    verbose: bool = False,
) -> int:
    """List files in the directory."""
    sizes = {}
    for entry in entries:
        sizes[entry.entry_index] = file_size(img, entry)

    if use_json:
        data = [_entry_to_dict(e, sizes[e.entry_index]) for e in entries]
        print(json.dumps(data, indent=2))
    else:
        header = f"{'NAME':12s}  {'SIZE':>6s}  {'SECTORS':>8s}  {'START':>10s}  FL"
        if verbose:
            header += f"  {'FLAGS':>7s}  {'IDX':>4s}"
        print(header)
        print("-" * len(header))
        for entry in entries:
            print(_format_entry_line(
                entry, sizes[entry.entry_index], verbose=verbose,
            ))
    return 0


def cmd_cat(
    img: AtrImage,
    entries: list[DirEntry],
    name: str,
    raw: bool = False,
) -> int:
    """Print file contents to stdout."""
    matched = [e for e in entries if e.pretty_name.upper() == name.upper()]
    if not matched:
        print(f"File not found: {name}", file=sys.stderr)
        return 1

    entry = matched[0]
    try:
        data = extract_file(img, entry)
    except (ValueError, EOFError) as e:
        print(f"Error reading {entry.pretty_name}: {e}", file=sys.stderr)
        return 1

    if raw:
        sys.stdout.buffer.write(data)
    else:
        sys.stdout.write(atascii_to_unix(data))

    return 0


def cmd_extract(
    img: AtrImage,
    entries: list[DirEntry],
    pattern: str,
    out_dir: Path,
    overwrite: bool = False,
    text: bool = False,
) -> int:
    """Extract files matching a glob pattern."""
    matched = [
        e for e in entries
        if fnmatch.fnmatch(e.pretty_name.upper(), pattern.upper())
    ]
    if not matched:
        print(f"No files matching pattern: {pattern}", file=sys.stderr)
        return 1
    return _do_extract(img, matched, out_dir, overwrite, text)


def cmd_extract_all(
    img: AtrImage,
    entries: list[DirEntry],
    out_dir: Path,
    overwrite: bool = False,
    text: bool = False,
) -> int:
    """Extract all files."""
    return _do_extract(img, entries, out_dir, overwrite, text)


def _do_extract(
    img: AtrImage,
    entries: list[DirEntry],
    out_dir: Path,
    overwrite: bool,
    text: bool = False,
) -> int:
    """Extract a list of entries to out_dir."""
    out_dir.mkdir(parents=True, exist_ok=True)
    errors = 0

    for entry in entries:
        dest = out_dir / entry.pretty_name
        if dest.exists() and not overwrite:
            print(
                f"SKIP {entry.pretty_name} (exists, use --overwrite)",
                file=sys.stderr,
            )
            errors += 1
            continue

        try:
            data = extract_file(img, entry)
            if text:
                dest.write_text(atascii_to_unix(data), encoding="utf-8")
            else:
                dest.write_bytes(data)
            print(f"  {entry.pretty_name:12s}  {len(data):6d} bytes")
        except (ValueError, EOFError) as e:
            print(
                f"ERROR extracting {entry.pretty_name}: {e}",
                file=sys.stderr,
            )
            errors += 1

    return 1 if errors else 0


def _preprocess_if_of(argv: Optional[list[str]]) -> Optional[list[str]]:
    """Convert if=X and of=X arguments to --if X and --of X for argparse."""
    if argv is None:
        argv = sys.argv[1:]
    result: list[str] = []
    for arg in argv:
        if arg.startswith("if="):
            result.extend(["--if", arg[3:]])
        elif arg.startswith("of="):
            result.extend(["--of", arg[3:]])
        else:
            result.append(arg)
    return result


# ---------------------------------------------------------------------------
# Atomic write helper
# ---------------------------------------------------------------------------

def _atomic_write(path: Path, data: bytes) -> None:
    """Write data to path atomically: temp file + fsync + rename."""
    dir_path = str(path.parent)
    fd = -1
    tmp_path = None
    try:
        fd, tmp_path = tempfile.mkstemp(dir=dir_path, prefix=".atrfs_tmp_")
        os.write(fd, data)
        os.fsync(fd)
        os.close(fd)
        fd = -1
        os.rename(tmp_path, str(path))
        tmp_path = None
    finally:
        if fd >= 0:
            os.close(fd)
        if tmp_path is not None:
            try:
                os.unlink(tmp_path)
            except OSError:
                pass


# ---------------------------------------------------------------------------
# extfs (Midnight Commander) mode
# ---------------------------------------------------------------------------

def _validate_flat_name(stored_name: str) -> str:
    """Validate that a stored filename is flat (no directory separators)."""
    if "/" in stored_name or "\\" in stored_name:
        raise ValueError(
            f"Directory separators not supported in filename: {stored_name!r}"
        )
    return stored_name


def _extfs_list(archive: str) -> int:
    """List files in extfs format: one line per file, ls -l style."""
    try:
        img = load_image(archive)
    except (ValueError, FileNotFoundError, OSError) as e:
        print(f"Error: {e}", file=sys.stderr)
        return 1

    if is_spartados(img):
        try:
            sb = parse_superblock(img)
            entries = sparta_parse_directory(img, sb.root_map)
        except (ValueError, OSError) as e:
            print(f"Error: {e}", file=sys.stderr)
            return 1
        for entry in entries:
            locked = "r--r--r--" if entry.is_locked else "rw-r--r--"
            kind = "d" if entry.is_directory else "-"
            name = entry.pretty_name
            if entry.is_directory:
                name += "/"
            print(f"{kind}{locked} 1 0 0 {entry.file_size} Jan 01 2000 {name}")
        return 0

    try:
        vtoc = parse_vtoc(img)
        entries = parse_directory(img, vtoc.max_dir_entries)
    except (ValueError, OSError) as e:
        print(f"Error: {e}", file=sys.stderr)
        return 1
    for entry in entries:
        size = file_size(img, entry)
        locked = "r--r--r--" if entry.is_locked else "rw-r--r--"
        print(f"-{locked} 1 0 0 {size} Jan 01 2000 {entry.pretty_name}")
    return 0


def _extfs_copyout(archive: str, stored_name: str, dest: str) -> int:
    """Extract a single file from archive to dest (byte-exact)."""
    try:
        img = load_image(archive)
    except (ValueError, FileNotFoundError, OSError) as e:
        print(f"Error: {e}", file=sys.stderr)
        return 1

    if is_spartados(img):
        try:
            sb = parse_superblock(img)
            entries = sparta_parse_directory(img, sb.root_map)
        except (ValueError, OSError) as e:
            print(f"Error: {e}", file=sys.stderr)
            return 1
        matched = [e for e in entries if e.pretty_name.upper() == stored_name.upper()]
        if not matched:
            print(f"File not found: {stored_name}", file=sys.stderr)
            return 1
        try:
            data = sparta_extract_file(img, matched[0])
            Path(dest).write_bytes(data)
        except (ValueError, EOFError, OSError) as e:
            print(f"Error: {e}", file=sys.stderr)
            return 1
        return 0

    try:
        _validate_flat_name(stored_name)
        vtoc = parse_vtoc(img)
        entries = parse_directory(img, vtoc.max_dir_entries)
    except (ValueError, OSError) as e:
        print(f"Error: {e}", file=sys.stderr)
        return 1

    matched = [
        e for e in entries
        if e.pretty_name.upper() == stored_name.upper()
    ]
    if not matched:
        print(f"File not found: {stored_name}", file=sys.stderr)
        return 1

    try:
        data = extract_file(img, matched[0])
        Path(dest).write_bytes(data)
    except (ValueError, EOFError, OSError) as e:
        print(f"Error: {e}", file=sys.stderr)
        return 1
    return 0


def _extfs_copyin(archive: str, stored_name: str, source_file: str) -> int:
    """Copy a file into the archive. Update if exists, add if new."""
    try:
        _validate_flat_name(stored_name)
        validate_name83(stored_name)
        host_data = Path(source_file).read_bytes()
        img = load_image(archive)
    except (ValueError, FileNotFoundError, OSError) as e:
        print(f"Error: {e}", file=sys.stderr)
        return 1

    try:
        if is_spartados(img):
            model = load_sparta_model(img)
            exists = any(
                f.pretty_name.upper() == stored_name.upper()
                for f in model.entries
            )
            if exists:
                sparta_update_file(model, host_data, stored_name)
            else:
                sparta_add_file(model, host_data, stored_name)
            out_data = rebuild_sparta_image(model)
        else:
            model = load_model(img)
            exists = any(
                f.pretty_name.upper() == stored_name.upper()
                for f in model.entries
            )
            if exists:
                update_file(model, host_data, stored_name)
            else:
                add_file(model, host_data, stored_name)
            out_data = rebuild_image(model)

        _atomic_write(Path(archive), out_data)
    except (ValueError, OSError) as e:
        print(f"Error: {e}", file=sys.stderr)
        return 1
    return 0


def _extfs_rm(archive: str, stored_name: str) -> int:
    """Remove a file from the archive."""
    try:
        _validate_flat_name(stored_name)
        img = load_image(archive)
    except (ValueError, FileNotFoundError, OSError) as e:
        print(f"Error: {e}", file=sys.stderr)
        return 1

    try:
        if is_spartados(img):
            model = load_sparta_model(img)
            sparta_remove_file(model, stored_name)
            out_data = rebuild_sparta_image(model)
        else:
            model = load_model(img)
            remove_file(model, stored_name)
            out_data = rebuild_image(model)

        _atomic_write(Path(archive), out_data)
    except (ValueError, OSError) as e:
        print(f"Error: {e}", file=sys.stderr)
        return 1
    return 0


def _extfs_main(args: list[str]) -> int:
    """Handle extfs mode (Midnight Commander VFS helper).

    Usage:
        atrfs extfs list ARCHIVE
        atrfs extfs copyout ARCHIVE STOREDFILENAME DEST
        atrfs extfs copyin ARCHIVE STOREDFILENAME SOURCEFILE
        atrfs extfs rm ARCHIVE STOREDFILENAME
    Or via symlink (argv[0] == "atrrom"):
        atrrom list ARCHIVE
        ...
    """
    if not args:
        print(
            "Usage: atrfs extfs {list|copyout|copyin|rm} ARCHIVE [...]",
            file=sys.stderr,
        )
        return 1

    op = args[0]
    op_args = args[1:]

    if op == "list":
        if len(op_args) < 1:
            print("Usage: atrfs extfs list ARCHIVE", file=sys.stderr)
            return 1
        return _extfs_list(op_args[0])

    elif op == "copyout":
        if len(op_args) < 3:
            print(
                "Usage: atrfs extfs copyout ARCHIVE STOREDFILENAME DEST",
                file=sys.stderr,
            )
            return 1
        return _extfs_copyout(op_args[0], op_args[1], op_args[2])

    elif op == "copyin":
        if len(op_args) < 3:
            print(
                "Usage: atrfs extfs copyin ARCHIVE STOREDFILENAME SOURCEFILE",
                file=sys.stderr,
            )
            return 1
        return _extfs_copyin(op_args[0], op_args[1], op_args[2])

    elif op == "rm":
        if len(op_args) < 2:
            print(
                "Usage: atrfs extfs rm ARCHIVE STOREDFILENAME",
                file=sys.stderr,
            )
            return 1
        return _extfs_rm(op_args[0], op_args[1])

    elif op in ("mkdir", "rmdir"):
        print(
            "DOS 2.0 directories are not user-modifiable",
            file=sys.stderr,
        )
        return 1

    else:
        print(f"Unknown extfs operation: {op}", file=sys.stderr)
        return 1


# ---------------------------------------------------------------------------
# Preview command
# ---------------------------------------------------------------------------

def _cmd_preview(file_path: str) -> int:
    """Preview a file with ATASCII-to-Unix conversion if it looks like text."""
    try:
        data = Path(file_path).read_bytes()
    except (FileNotFoundError, OSError) as e:
        print(f"Error: {e}", file=sys.stderr)
        return 1

    filename = os.path.basename(file_path)
    if is_probably_atascii_text(data, filename):
        sys.stdout.write(atascii_to_unix(data))
    else:
        print(BINARY_MESSAGE)
    return 0


# ---------------------------------------------------------------------------
# Main entry point
# ---------------------------------------------------------------------------

def main(argv: Optional[list[str]] = None, prog_name: Optional[str] = None) -> int:
    """CLI entry point.

    If prog_name (or sys.argv[0]) basename is "atrrom", enters extfs mode
    automatically. Otherwise, "extfs" subcommand triggers extfs mode.
    """
    if prog_name is None:
        prog_name = sys.argv[0] if sys.argv else "atrfs"
    base_name = os.path.basename(prog_name)

    if argv is None:
        argv = sys.argv[1:]

    # argv[0] dispatch: if invoked as "atrrom", enter extfs mode
    if base_name == "atrrom":
        return _extfs_main(argv)

    # Check for explicit "extfs" subcommand (before argparse)
    if argv and argv[0] == "extfs":
        return _extfs_main(argv[1:])

    # Check for "preview" subcommand (before argparse)
    if argv and argv[0] == "preview":
        if len(argv) < 2:
            print("Usage: atrfs preview FILE", file=sys.stderr)
            return 1
        return _cmd_preview(argv[1])

    ap = argparse.ArgumentParser(
        prog="atrfs",
        description=(
            "List and extract files from Atari 8-bit ATR disk images "
            "(DOS 2.0/2.5/MyDOS/LiteDOS-SE)."
        ),
    )
    ap.add_argument(
        "-v", "--verbose",
        action="count",
        default=0,
        help="Increase verbosity (-v for info, -vv for debug)",
    )

    sub = ap.add_subparsers(dest="command")

    # info
    p_info = sub.add_parser("info", help="Show image information")
    p_info.add_argument("image", help="ATR disk image file")
    p_info.add_argument(
        "--fs", choices=["auto", "dos2"], default="auto",
        help="Filesystem type (default: auto-detect)",
    )

    # list
    p_list = sub.add_parser("list", help="List files in ATR image")
    p_list.add_argument("image", help="ATR disk image file")
    p_list.add_argument(
        "--fs", choices=["auto", "dos2"], default="auto",
    )
    p_list.add_argument("--json", action="store_true", help="Output as JSON")
    p_list.add_argument(
        "--verbose", action="store_true", help="Show extra fields",
    )

    # cat
    p_cat = sub.add_parser(
        "cat", help="Print file contents to stdout",
        usage="atrfs cat NAME if=IMAGE [--fs {auto,dos2}] [--raw]",
    )
    p_cat.add_argument("name", help="Exact filename (e.g. 'CONFIG.SYS')")
    p_cat.add_argument(
        "--if", dest="image", required=True, metavar="IMAGE",
        help="Input ATR image (if=IMAGE)",
    )
    p_cat.add_argument(
        "--fs", choices=["auto", "dos2"], default="auto",
    )
    p_cat.add_argument(
        "--raw", action="store_true",
        help="Output raw bytes without ATASCII conversion",
    )

    # extract
    p_ext = sub.add_parser(
        "extract", help="Extract files matching a pattern",
        usage=(
            "atrfs extract PATTERN if=IMAGE [of=DIR] "
            "[--fs {auto,dos2}] [--overwrite] [--text]"
        ),
    )
    p_ext.add_argument(
        "pattern", help="Filename or glob pattern (e.g. '*.COM')",
    )
    p_ext.add_argument(
        "--if", dest="image", required=True, metavar="IMAGE",
        help="Input ATR image (if=IMAGE)",
    )
    p_ext.add_argument(
        "--of", dest="out", default=".", metavar="DIR",
        help="Output directory (of=DIR, default: current directory)",
    )
    p_ext.add_argument(
        "--fs", choices=["auto", "dos2"], default="auto",
    )
    p_ext.add_argument(
        "--overwrite", action="store_true",
        help="Overwrite existing files",
    )
    p_ext.add_argument(
        "--text", action="store_true",
        help="Convert ATASCII to Unix text (0x9B->LF, 0x7F->TAB)",
    )

    # extract-all
    p_all = sub.add_parser(
        "extract-all", help="Extract all files",
        usage=(
            "atrfs extract-all if=IMAGE [of=DIR] "
            "[--fs {auto,dos2}] [--overwrite] [--text]"
        ),
    )
    p_all.add_argument(
        "--if", dest="image", required=True, metavar="IMAGE",
        help="Input ATR image (if=IMAGE)",
    )
    p_all.add_argument(
        "--of", dest="out", default=".", metavar="DIR",
        help="Output directory (of=DIR, default: current directory)",
    )
    p_all.add_argument(
        "--fs", choices=["auto", "dos2"], default="auto",
    )
    p_all.add_argument(
        "--overwrite", action="store_true",
        help="Overwrite existing files",
    )
    p_all.add_argument(
        "--text", action="store_true",
        help="Convert ATASCII to Unix text (0x9B->LF, 0x7F->TAB)",
    )

    # add
    p_add = sub.add_parser(
        "add", help="Add a file to the ATR image",
        usage=(
            "atrfs add HOST_FILE if=IMAGE of=NEW_IMAGE "
            "[--fs {auto,dos2}] [--name NAME83]"
        ),
    )
    p_add.add_argument(
        "host_file",
        help="File on host filesystem to add (basename used as ATR name)",
    )
    p_add.add_argument(
        "--if", dest="image", required=True, metavar="IMAGE",
        help="Input ATR image (if=IMAGE)",
    )
    p_add.add_argument(
        "--of", dest="out", required=True, metavar="NEW_IMAGE",
        help="Output image file (of=NEW_IMAGE)",
    )
    p_add.add_argument(
        "--fs", choices=["auto", "dos2"], default="auto",
    )
    p_add.add_argument(
        "--name", default=None, metavar="NAME83",
        help="Override ATR filename (8.3 format)",
    )

    # remove
    p_rm = sub.add_parser(
        "remove", help="Remove a file from the ATR image",
        usage=(
            "atrfs remove NAME if=IMAGE of=NEW_IMAGE "
            "[--fs {auto,dos2}]"
        ),
    )
    p_rm.add_argument(
        "name", help="Exact 8.3 filename to remove (e.g. 'CONFIG.SYS')",
    )
    p_rm.add_argument(
        "--if", dest="image", required=True, metavar="IMAGE",
        help="Input ATR image (if=IMAGE)",
    )
    p_rm.add_argument(
        "--of", dest="out", required=True, metavar="NEW_IMAGE",
        help="Output image file (of=NEW_IMAGE)",
    )
    p_rm.add_argument(
        "--fs", choices=["auto", "dos2"], default="auto",
    )

    # update
    p_upd = sub.add_parser(
        "update", help="Update a file in the ATR image",
        usage=(
            "atrfs update FILE if=IMAGE of=NEW_IMAGE "
            "[--fs {auto,dos2}] [--name NAME83]"
        ),
    )
    p_upd.add_argument(
        "host_file",
        help="Replacement file on host filesystem",
    )
    p_upd.add_argument(
        "--if", dest="image", required=True, metavar="IMAGE",
        help="Input ATR image (if=IMAGE)",
    )
    p_upd.add_argument(
        "--of", dest="out", required=True, metavar="NEW_IMAGE",
        help="Output image file (of=NEW_IMAGE)",
    )
    p_upd.add_argument(
        "--fs", choices=["auto", "dos2"], default="auto",
    )
    p_upd.add_argument(
        "--name", default=None, metavar="NAME83",
        help="Override ATR filename (8.3 format)",
    )

    args = ap.parse_args(_preprocess_if_of(argv))

    if not args.command:
        ap.print_help()
        return 1

    # Configure logging
    level = logging.WARNING
    if args.verbose >= 2:
        level = logging.DEBUG
    elif args.verbose >= 1:
        level = logging.INFO
    logging.basicConfig(level=level, format="%(name)s: %(message)s")

    try:
        img = load_image(args.image)
    except (ValueError, FileNotFoundError, OSError) as e:
        print(f"Error: {e}", file=sys.stderr)
        return 1

    # SpartaDOS dispatch (BW-DOS, SpartaDOS X, etc.)
    if is_spartados(img):
        return _main_spartados(args, img)

    try:
        vtoc = parse_vtoc(img)
        entries = parse_directory(img, vtoc.max_dir_entries)
    except (ValueError, OSError) as e:
        print(f"Error: {e}", file=sys.stderr)
        return 1

    if args.command == "info":
        return cmd_info(img, vtoc, entries)
    elif args.command == "list":
        return cmd_list(img, entries, use_json=args.json, verbose=args.verbose)
    elif args.command == "cat":
        return cmd_cat(img, entries, args.name, raw=args.raw)
    elif args.command == "extract":
        return cmd_extract(
            img, entries, args.pattern, Path(args.out),
            args.overwrite, args.text,
        )
    elif args.command == "extract-all":
        return cmd_extract_all(
            img, entries, Path(args.out), args.overwrite, args.text,
        )
    elif args.command in ("add", "remove", "update"):
        return _cmd_write(args, img)
    else:
        ap.print_help()
        return 1


def _main_spartados(args: argparse.Namespace, img: AtrImage) -> int:
    """Handle all commands for SpartaDOS filesystem images."""
    try:
        sb = parse_superblock(img)
        entries = sparta_parse_directory(img, sb.root_map)
    except (ValueError, OSError) as e:
        print(f"Error: {e}", file=sys.stderr)
        return 1

    if args.command == "info":
        print("Format: ATR disk image")
        print(f"Sector size: {img.sector_size} bytes")
        print(f"Sectors: {img.sector_count}")
        size_kb = img.sector_count * img.sector_size / 1024
        print(f"Image size: {img.sector_count * img.sector_size} bytes ({size_kb:.0f} KB)")
        print(f"Filesystem: SpartaDOS")
        print(f"Volume: {sb.vol_name}")
        dirs = sum(1 for e in entries if e.is_directory)
        files = len(entries) - dirs
        print(f"Files: {files}, Directories: {dirs}")
        return 0

    elif args.command == "list":
        sizes = {e.entry_index: e.file_size for e in entries}
        use_json = getattr(args, "json", False)
        verbose = getattr(args, "verbose", False)
        if use_json:
            data = [_entry_to_dict(e, sizes[e.entry_index]) for e in entries]
            print(json.dumps(data, indent=2))
        else:
            header = f"{'NAME':30s}  {'SIZE':>6s}  {'SECTORS':>8s}  {'START':>10s}  FL"
            if verbose:
                header += f"  {'FLAGS':>7s}  {'IDX':>4s}"
            print(header)
            print("-" * len(header))
            for entry in entries:
                name = entry.pretty_name
                if entry.is_directory:
                    name += "/"
                flags_str = "L" if entry.is_locked else " "
                flags_str += "D" if entry.is_directory else " "
                line = (
                    f"{name:30s}  {sizes[entry.entry_index]:6d}  "
                    f"sec={entry.sector_count:4d}  "
                    f"start={entry.start_sector:5d}  {flags_str}"
                )
                if verbose:
                    line += f"  fl=0x{entry.flags:02X}  idx={entry.entry_index:2d}"
                print(line)
        return 0

    elif args.command == "cat":
        name = args.name
        matched = [e for e in entries if e.pretty_name.upper() == name.upper()]
        if not matched:
            print(f"File not found: {name}", file=sys.stderr)
            return 1
        try:
            data = sparta_extract_file(img, matched[0])
        except (ValueError, EOFError) as e:
            print(f"Error reading {matched[0].pretty_name}: {e}", file=sys.stderr)
            return 1
        if args.raw:
            sys.stdout.buffer.write(data)
        else:
            sys.stdout.write(atascii_to_unix(data))
        return 0

    elif args.command in ("extract", "extract-all"):
        if args.command == "extract":
            pattern = args.pattern
            matched = [
                e for e in entries
                if not e.is_directory
                and fnmatch.fnmatch(e.pretty_name.upper(), pattern.upper())
            ]
            if not matched:
                print(f"No files matching pattern: {pattern}", file=sys.stderr)
                return 1
        else:
            matched = [e for e in entries if not e.is_directory]

        out_dir = Path(args.out)
        out_dir.mkdir(parents=True, exist_ok=True)
        errors = 0
        for entry in matched:
            dest = out_dir / entry.pretty_name
            dest.parent.mkdir(parents=True, exist_ok=True)
            if dest.exists() and not args.overwrite:
                print(f"SKIP {entry.pretty_name} (exists, use --overwrite)", file=sys.stderr)
                errors += 1
                continue
            try:
                data = sparta_extract_file(img, entry)
                if args.text:
                    dest.write_text(atascii_to_unix(data), encoding="utf-8")
                else:
                    dest.write_bytes(data)
                print(f"  {entry.pretty_name:30s}  {len(data):6d} bytes")
            except (ValueError, EOFError) as e:
                print(f"ERROR extracting {entry.pretty_name}: {e}", file=sys.stderr)
                errors += 1
        return 1 if errors else 0

    elif args.command in ("add", "remove", "update"):
        return _cmd_sparta_write(args, img)

    return 1


def _cmd_sparta_write(args: argparse.Namespace, img: AtrImage) -> int:
    """Handle add/remove/update for SpartaDOS images."""
    try:
        model = load_sparta_model(img)

        if args.command == "add":
            host_path = Path(args.host_file)
            host_data = host_path.read_bytes()
            name = args.name if args.name else host_path.name
            sparta_add_file(model, host_data, name)
            print(f"Adding {name} ({len(host_data)} bytes)")
        elif args.command == "remove":
            sparta_remove_file(model, args.name)
            print(f"Removing {args.name}")
        elif args.command == "update":
            host_path = Path(args.host_file)
            host_data = host_path.read_bytes()
            name = args.name if args.name else host_path.name
            validate_name83(name)
            sparta_update_file(model, host_data, name)
            print(f"Updating {name} ({len(host_data)} bytes)")

        out_data = rebuild_sparta_image(model)
        out_path = Path(args.out)
        out_path.write_bytes(out_data)
        print(f"Written: {out_path} ({len(out_data)} bytes)")
        return 0

    except (ValueError, FileNotFoundError, OSError) as e:
        print(f"Error: {e}", file=sys.stderr)
        return 1


def _cmd_write(args: argparse.Namespace, img: AtrImage) -> int:
    """Handle add/remove/update commands (write-path)."""
    try:
        model = load_model(img)

        if args.command == "add":
            host_path = Path(args.host_file)
            host_data = host_path.read_bytes()
            name = args.name if args.name else host_path.name
            add_file(model, host_data, name)
            print(f"Adding {name} ({len(host_data)} bytes)")
        elif args.command == "remove":
            remove_file(model, args.name)
            print(f"Removing {args.name}")
        elif args.command == "update":
            host_path = Path(args.host_file)
            host_data = host_path.read_bytes()
            name = args.name if args.name else host_path.name
            validate_name83(name)
            update_file(model, host_data, name)
            print(f"Updating {name} ({len(host_data)} bytes)")

        out_data = rebuild_image(model)
        out_path = Path(args.out)
        out_path.write_bytes(out_data)
        print(f"Written: {out_path} ({len(out_data)} bytes)")
        return 0

    except (ValueError, FileNotFoundError, OSError) as e:
        print(f"Error: {e}", file=sys.stderr)
        return 1
