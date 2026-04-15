"""SpartaDOS filesystem write operations for ATR disk images.

Handles add, remove, update for SpartaDOS / BW-DOS compatible filesystems.
Uses sector map chains and 23-byte directory entries.

Reference: mkatr/src/spartafs.c (build_spartafs, sfs_add_data)
"""
from __future__ import annotations

import logging
from dataclasses import dataclass

from src.atr import AtrImage, encode_image
from src.spartados import (
    SPARTA_DELETED,
    SPARTA_ENTRY_SIZE,
    SPARTA_IN_USE,
    SpartaEntry,
    SpartaSuperblock,
    _format_name,
    _read16,
    _read_map_data,
    parse_directory,
    parse_superblock,
)
from src.writer import validate_name83

logger = logging.getLogger(__name__)


@dataclass
class SpartaFsModel:
    """Mutable model of a SpartaDOS ATR filesystem."""

    image: AtrImage           # mutable image (data is bytearray)
    superblock: SpartaSuperblock
    bitmap: bytearray         # sector allocation bitmap
    entries: list[SpartaEntry]


def _write16(buf: bytearray, offset: int, value: int) -> None:
    buf[offset] = value & 0xFF
    buf[offset + 1] = (value >> 8) & 0xFF


def _write24(buf: bytearray, offset: int, value: int) -> None:
    buf[offset] = value & 0xFF
    buf[offset + 1] = (value >> 8) & 0xFF
    buf[offset + 2] = (value >> 16) & 0xFF


# ---------------------------------------------------------------------------
# Bitmap operations
# ---------------------------------------------------------------------------

def _read_bitmap(image: AtrImage, sb: SpartaSuperblock) -> bytearray:
    """Read the full allocation bitmap from bitmap sectors."""
    nbmp_bytes = (sb.total_sectors + 7) // 8
    nbmp_sectors = (nbmp_bytes + image.sector_size - 1) // image.sector_size
    bitmap = bytearray()
    for i in range(nbmp_sectors):
        bitmap.extend(image.get_sector(sb.bitmap_sector + i))
    return bitmap


def _write_bitmap(image: AtrImage, sb: SpartaSuperblock, bitmap: bytearray) -> None:
    """Write bitmap back to bitmap sectors."""
    nbmp_bytes = (sb.total_sectors + 7) // 8
    nbmp_sectors = (nbmp_bytes + image.sector_size - 1) // image.sector_size
    for i in range(nbmp_sectors):
        start = i * image.sector_size
        end = start + image.sector_size
        chunk = bytearray(bitmap[start:end])
        if len(chunk) < image.sector_size:
            chunk.extend(bytes(image.sector_size - len(chunk)))
        image.set_sector(sb.bitmap_sector + i, bytes(chunk))


def _is_free(bitmap: bytearray, sector: int) -> bool:
    return bool(bitmap[sector >> 3] & (128 >> (sector & 7)))


def _alloc_sector(bitmap: bytearray, total_sectors: int) -> int:
    """Allocate a free sector. Returns sector number."""
    for sec in range(2, total_sectors + 1):
        if _is_free(bitmap, sec):
            bitmap[sec >> 3] &= ~(128 >> (sec & 7))
            return sec
    raise ValueError("No free sectors available on disk")


def _free_sector(bitmap: bytearray, sector: int) -> None:
    """Mark a sector as free in the bitmap."""
    bitmap[sector >> 3] |= (128 >> (sector & 7))


# ---------------------------------------------------------------------------
# Map chain operations
# ---------------------------------------------------------------------------

def _free_map_chain(image: AtrImage, bitmap: bytearray, map_sector: int) -> None:
    """Free all sectors in a map chain (map sectors + data sectors)."""
    visited: set[int] = set()
    while map_sector:
        if map_sector in visited or map_sector < 1 or map_sector > image.sector_count:
            break
        visited.add(map_sector)
        m = image.get_sector(map_sector)
        # Free data sectors
        for s in range(4, image.sector_size, 2):
            sec = _read16(m, s)
            if sec == 0:
                break
            if 1 <= sec <= image.sector_count:
                _free_sector(bitmap, sec)
        next_map = _read16(m, 0)
        # Free the map sector itself
        _free_sector(bitmap, map_sector)
        # Clear the sector data
        image.set_sector(map_sector, bytes(image.sector_size))
        map_sector = next_map


def _write_new_map_chain(
    image: AtrImage,
    bitmap: bytearray,
    total_sectors: int,
    data: bytes,
) -> int:
    """Write data as a new map chain. Returns the first map sector.

    Allocates map sector(s) and data sectors, writes data.
    """
    sec_size = image.sector_size
    max_data_refs = (sec_size - 4) // 2

    # Split data into sector-sized chunks
    chunks: list[bytes] = []
    for i in range(0, max(1, len(data)), sec_size):
        chunk = data[i:i + sec_size]
        chunks.append(chunk)

    if len(data) == 0:
        chunks = [b""]

    first_map = 0
    prev_map_sector = 0
    chunk_idx = 0

    while chunk_idx < len(chunks):
        map_sec = _alloc_sector(bitmap, total_sectors)
        map_data = bytearray(sec_size)

        # Link: next=0 (filled later if needed), prev=previous map
        _write16(map_data, 0, 0)
        _write16(map_data, 2, prev_map_sector)

        if prev_map_sector:
            # Update previous map's "next" pointer
            prev_data = bytearray(image.get_sector(prev_map_sector))
            _write16(prev_data, 0, map_sec)
            image.set_sector(prev_map_sector, bytes(prev_data))

        if first_map == 0:
            first_map = map_sec

        # Write data sectors
        slot = 4
        refs = 0
        while chunk_idx < len(chunks) and refs < max_data_refs:
            data_sec = _alloc_sector(bitmap, total_sectors)
            chunk = chunks[chunk_idx]
            sec_buf = bytearray(sec_size)
            sec_buf[:len(chunk)] = chunk
            image.set_sector(data_sec, bytes(sec_buf))

            _write16(map_data, slot, data_sec)
            slot += 2
            refs += 1
            chunk_idx += 1

        image.set_sector(map_sec, bytes(map_data))
        prev_map_sector = map_sec

    return first_map


# ---------------------------------------------------------------------------
# Directory manipulation
# ---------------------------------------------------------------------------

def _get_map_data_sectors(image: AtrImage, map_sector: int) -> list[int]:
    """Get the ordered list of data sectors in a map chain."""
    sectors: list[int] = []
    visited: set[int] = set()
    while map_sector:
        if map_sector in visited or map_sector < 1:
            break
        visited.add(map_sector)
        m = image.get_sector(map_sector)
        for s in range(4, image.sector_size, 2):
            sec = _read16(m, s)
            if sec == 0:
                break
            sectors.append(sec)
        map_sector = _read16(m, 0)
    return sectors


def _write_dir_data_back(
    image: AtrImage,
    root_map: int,
    dir_data: bytearray,
) -> None:
    """Write directory data back to existing data sectors in the map chain."""
    data_sectors = _get_map_data_sectors(image, root_map)
    sec_size = image.sector_size
    pos = 0
    for sec in data_sectors:
        chunk = dir_data[pos:pos + sec_size]
        if len(chunk) < sec_size:
            buf = bytearray(sec_size)
            buf[:len(chunk)] = chunk
            chunk = bytes(buf)
        image.set_sector(sec, bytes(chunk))
        pos += sec_size
        if pos >= len(dir_data):
            break


def _encode_name83(name: str) -> bytes:
    """Convert 'NAME.EXT' to 11-byte space-padded SpartaDOS name."""
    parts = name.upper().split(".")
    base = parts[0][:8]
    ext = parts[1][:3] if len(parts) > 1 else ""
    return (base.ljust(8) + ext.ljust(3)).encode("ascii")


# ---------------------------------------------------------------------------
# Model loading
# ---------------------------------------------------------------------------

def load_sparta_model(image: AtrImage) -> SpartaFsModel:
    """Load a mutable SpartaDOS filesystem model from an ATR image."""
    img_copy = AtrImage(
        path=image.path,
        header=image.header,
        data=bytearray(image.data),
    )
    sb = parse_superblock(img_copy)
    bitmap = _read_bitmap(img_copy, sb)
    entries = parse_directory(img_copy, sb.root_map)

    return SpartaFsModel(
        image=img_copy,
        superblock=sb,
        bitmap=bitmap,
        entries=entries,
    )


# ---------------------------------------------------------------------------
# High-level operations
# ---------------------------------------------------------------------------

def sparta_add_file(model: SpartaFsModel, host_data: bytes, name: str) -> None:
    """Add a new file to the root directory of a SpartaDOS image."""
    validate_name83(name)
    name83_bytes = _encode_name83(name)

    # Check for duplicate (root-level only)
    for e in model.entries:
        if e.pretty_name.upper() == name.upper():
            raise ValueError(f"File already exists: {e.pretty_name}")

    # Write file data as new map chain
    file_map = _write_new_map_chain(
        model.image, model.bitmap, model.superblock.total_sectors, host_data,
    )

    # Read root directory data and add entry
    dir_data = bytearray(_read_map_data(model.image, model.superblock.root_map))

    # Find insertion point (after last active entry)
    pos = SPARTA_ENTRY_SIZE  # skip header
    while pos + SPARTA_ENTRY_SIZE <= len(dir_data):
        flags = dir_data[pos]
        if flags == 0:
            break
        pos += SPARTA_ENTRY_SIZE

    # Check if there's room in existing directory sectors
    data_sectors = _get_map_data_sectors(model.image, model.superblock.root_map)
    capacity = len(data_sectors) * model.image.sector_size
    needed = pos + SPARTA_ENTRY_SIZE
    if needed > capacity:
        raise ValueError(
            "Root directory is full (extending directory not yet supported)"
        )

    # Ensure dir_data is large enough
    while len(dir_data) < pos + SPARTA_ENTRY_SIZE:
        dir_data.extend(bytes(SPARTA_ENTRY_SIZE))

    # Write entry
    dir_data[pos] = SPARTA_IN_USE
    _write16(dir_data, pos + 1, file_map)
    _write24(dir_data, pos + 3, len(host_data))
    dir_data[pos + 6:pos + 17] = name83_bytes

    # Zero-terminate (next entry flags = 0)
    if pos + 2 * SPARTA_ENTRY_SIZE <= len(dir_data):
        dir_data[pos + SPARTA_ENTRY_SIZE] = 0

    # Write directory data back
    _write_dir_data_back(model.image, model.superblock.root_map, dir_data)

    # Refresh entries
    model.entries = parse_directory(model.image, model.superblock.root_map)


def sparta_remove_file(model: SpartaFsModel, name: str) -> None:
    """Remove a file from the root directory by name."""
    name_upper = name.upper()
    found: SpartaEntry | None = None
    for e in model.entries:
        if e.pretty_name.upper() == name_upper:
            found = e
            break

    if found is None:
        raise ValueError(f"File not found: {name}")

    # Free file's map chain (map + data sectors)
    _free_map_chain(model.image, model.bitmap, found.map_sector)

    # Mark directory entry as deleted
    dir_data = bytearray(_read_map_data(model.image, model.superblock.root_map))
    pos = SPARTA_ENTRY_SIZE  # skip header
    while pos + SPARTA_ENTRY_SIZE <= len(dir_data):
        flags = dir_data[pos]
        if flags == 0:
            break
        fmap = _read16(dir_data, pos + 1)
        if fmap == found.map_sector:
            dir_data[pos] = (dir_data[pos] | SPARTA_DELETED) & ~SPARTA_IN_USE
            break
        pos += SPARTA_ENTRY_SIZE

    _write_dir_data_back(model.image, model.superblock.root_map, dir_data)

    # Refresh entries
    model.entries = parse_directory(model.image, model.superblock.root_map)


def sparta_update_file(model: SpartaFsModel, host_data: bytes, name: str) -> None:
    """Update an existing file: remove old version, add new version."""
    name_upper = name.upper()
    found: SpartaEntry | None = None
    for e in model.entries:
        if e.pretty_name.upper() == name_upper:
            found = e
            break

    if found is None:
        raise ValueError(f"File not found: {name}")

    original_name = found.pretty_name
    sparta_remove_file(model, name)
    sparta_add_file(model, host_data, original_name)


def rebuild_sparta_image(model: SpartaFsModel) -> bytes:
    """Finalize the model and encode as ATR image bytes."""
    _write_bitmap(model.image, model.superblock, model.bitmap)
    return encode_image(model.image)
