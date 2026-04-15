"""High-level ATR filesystem operations: add, remove, update."""
from __future__ import annotations

from src.directory import DirEntry, FLAG_DOS2, FLAG_IN_USE, FLAG_MYDOS, parse_directory
from src.extractor import data_per_sector
from src.fsmodel import AtrFsModel
from src.writer import (
    clear_dir_entry,
    encode_dir_entry,
    find_free_dir_slot,
    free_sectors_chain,
    validate_name83,
    write_dir_entry,
    write_sector_chain,
)

# Default flags for new files: in-use + DOS 2.0 format
DEFAULT_FILE_FLAGS = FLAG_IN_USE | FLAG_DOS2  # 0x42


def _file_flags(model: AtrFsModel) -> int:
    """Determine the correct file status flags for the filesystem.

    LiteDOS/DOS 2.0: 0x42 (10-bit links) for <= 1024 sectors.
    LiteDOS: 0x46 (16-bit links) for > 1024 sectors.
    """
    if model.vtoc.dos_type == "litedos" and model.image.sector_count > 1024:
        return FLAG_IN_USE | FLAG_MYDOS | FLAG_DOS2  # 0x46
    return DEFAULT_FILE_FLAGS  # 0x42


def add_file(model: AtrFsModel, host_data: bytes, name: str) -> None:
    """Add a new file to the ATR image.

    Args:
        model: Mutable filesystem model.
        host_data: Raw file bytes from host filesystem.
        name: Filename in 8.3 format (e.g. "TEST.TXT").

    Raises:
        ValueError: If name is invalid, file is too large, name exists,
                    or no free space/dir slots.
    """
    name83 = validate_name83(name)
    sec_size = model.image.sector_size
    dps = data_per_sector(sec_size)
    max_file_size = model.vtoc.free_sectors * dps

    if len(host_data) > max_file_size:
        raise ValueError(
            f"File too large: {len(host_data)} bytes "
            f"(available space: ~{max_file_size} bytes, "
            f"{model.vtoc.free_sectors} free sectors)"
        )

    # Check for duplicate name (case-insensitive)
    for e in model.entries:
        if e.name83.upper() == name83.upper():
            raise ValueError(f"File already exists: {e.pretty_name}")

    # Find free directory slot
    slot = find_free_dir_slot(model)

    # Write file data as sector chain
    start_sector, sector_count = write_sector_chain(model, host_data, slot)

    # Write directory entry with correct flags for filesystem type
    entry_data = encode_dir_entry(
        flags=_file_flags(model),
        sector_count=sector_count,
        start_sector=start_sector,
        name83=name83,
    )
    write_dir_entry(model, slot, entry_data)

    # Update model's entry list
    model.entries = parse_directory(
        model.image, model.vtoc.max_dir_entries,
    )


def remove_file(model: AtrFsModel, name: str) -> None:
    """Remove a file from the ATR image by name.

    Frees all sectors used by the file and marks the directory entry
    as deleted.

    Raises ValueError if the file does not exist.
    """
    name_upper = name.upper()
    found: DirEntry | None = None
    for e in model.entries:
        if e.pretty_name.upper() == name_upper:
            found = e
            break

    if found is None:
        raise ValueError(f"File not found: {name}")

    # Free all sectors in the file's chain
    if found.start_sector > 0:
        free_sectors_chain(model, found.start_sector, found)

    # Mark directory entry as deleted
    clear_dir_entry(model, found.entry_index)

    # Update model's entry list
    model.entries = parse_directory(
        model.image, model.vtoc.max_dir_entries,
    )


def update_file(model: AtrFsModel, host_data: bytes, name: str) -> None:
    """Update an existing file: remove old version, add new version.

    Raises ValueError if the file does not exist or new data too large.
    """
    name_upper = name.upper()
    found: DirEntry | None = None
    for e in model.entries:
        if e.pretty_name.upper() == name_upper:
            found = e
            break

    if found is None:
        raise ValueError(f"File not found: {name}")

    original_name83 = found.name83

    # Remove old version
    remove_file(model, name)

    # Add new version (using original name83 for exact casing)
    name83 = original_name83

    sec_size = model.image.sector_size
    dps = data_per_sector(sec_size)
    max_file_size = model.vtoc.free_sectors * dps

    if len(host_data) > max_file_size:
        raise ValueError(
            f"File too large: {len(host_data)} bytes "
            f"(available space: ~{max_file_size} bytes)"
        )

    slot = find_free_dir_slot(model)
    start_sector, sector_count = write_sector_chain(model, host_data, slot)

    entry_data = encode_dir_entry(
        flags=_file_flags(model),
        sector_count=sector_count,
        start_sector=start_sector,
        name83=name83,
    )
    write_dir_entry(model, slot, entry_data)

    model.entries = parse_directory(
        model.image, model.vtoc.max_dir_entries,
    )
