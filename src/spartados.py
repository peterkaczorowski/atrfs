"""SpartaDOS filesystem reading for ATR disk images.

Supports reading SpartaDOS / BW-DOS / compatible filesystems.
Detection via boot sector signature (byte 7 == 0x80).
Directory entries are 23 bytes (vs 16 for DOS 2.0).
Files use sector map chains instead of linked sector lists.

Reference: mkatr/src/lssfs.c
"""
from __future__ import annotations

import logging
from dataclasses import dataclass
from typing import Optional

from src.atr import AtrImage

logger = logging.getLogger(__name__)

# SpartaDOS directory entry flags
SPARTA_IN_USE = 0x08
SPARTA_DELETED = 0x10
SPARTA_DIRECTORY = 0x20
SPARTA_LOCKED = 0x04

SPARTA_ENTRY_SIZE = 23


@dataclass(frozen=True)
class SpartaSuperblock:
    """SpartaDOS superblock from boot sector."""

    vol_name: str
    root_map: int
    total_sectors: int
    bitmap_sector: int
    sector_size: int


@dataclass(frozen=True)
class SpartaEntry:
    """One SpartaDOS directory entry.

    Provides the same property interface as DirEntry so CLI formatting
    functions work without changes.
    """

    flags: int
    map_sector: int
    file_size: int       # from directory entry (bytes)
    name83: str          # 11 chars: 8-char name + 3-char ext
    path: str            # full path like "DOS/BOOT.COM"
    entry_index: int
    _sector_size: int = 128  # for sector_count estimate

    @property
    def pretty_name(self) -> str:
        return self.path

    @property
    def is_directory(self) -> bool:
        return bool(self.flags & SPARTA_DIRECTORY)

    @property
    def is_locked(self) -> bool:
        return bool(self.flags & SPARTA_LOCKED)

    @property
    def is_deleted(self) -> bool:
        return bool(self.flags & SPARTA_DELETED)

    @property
    def is_in_use(self) -> bool:
        return bool(self.flags & SPARTA_IN_USE) and not self.is_deleted

    @property
    def start_sector(self) -> int:
        return self.map_sector

    @property
    def sector_count(self) -> int:
        if self.file_size == 0:
            return 0
        return (self.file_size + self._sector_size - 1) // self._sector_size


def _read16(data: bytes, offset: int) -> int:
    return data[offset] | (data[offset + 1] << 8)


def _read24(data: bytes, offset: int) -> int:
    return data[offset] | (data[offset + 1] << 8) | (data[offset + 2] << 16)


def is_spartados(image: AtrImage) -> bool:
    """Check if image has a SpartaDOS filesystem (boot sector byte 7 == 0x80)."""
    if image.sector_count < 6:
        return False
    boot = image.get_sector(1)
    return boot[7] == 0x80


def parse_superblock(image: AtrImage) -> SpartaSuperblock:
    """Parse SpartaDOS superblock from boot sector."""
    boot = image.get_sector(1)
    if boot[7] != 0x80:
        raise ValueError("Not a SpartaDOS filesystem (signature mismatch)")

    root_map = _read16(boot, 9)
    total_sectors = _read16(boot, 11)
    bitmap_sector = _read16(boot, 16)
    sector_size = boot[31] if boot[31] else 256

    # Volume name: 8 bytes at offset 22, space-padded
    vol_raw = boot[22:30]
    vol_name = bytes(
        b for b in vol_raw if 32 <= b < 127
    ).decode("ascii").rstrip()

    if sector_size != image.sector_size:
        raise ValueError(
            f"SpartaDOS sector size mismatch: "
            f"superblock={sector_size}, image={image.sector_size}"
        )
    if root_map < 2 or root_map > image.sector_count:
        raise ValueError(
            f"Invalid root directory map sector: {root_map}"
        )

    return SpartaSuperblock(
        vol_name=vol_name,
        root_map=root_map,
        total_sectors=total_sectors,
        bitmap_sector=bitmap_sector,
        sector_size=sector_size,
    )


def _read_map_data(image: AtrImage, map_sector: int) -> bytes:
    """Read all data from a sector map chain.

    A map sector layout:
      bytes 0-1: next map sector (0 = last)
      bytes 2-3: reserved
      bytes 4+:  pairs of 2-byte sector numbers (data sectors)

    Data sectors are read in order and concatenated.
    """
    result = bytearray()
    visited = set()

    while map_sector:
        if map_sector in visited:
            logger.warning("Circular map chain at sector %d", map_sector)
            break
        visited.add(map_sector)

        if map_sector < 1 or map_sector > image.sector_count:
            logger.warning("Invalid map sector %d", map_sector)
            break

        m = image.get_sector(map_sector)

        for s in range(4, image.sector_size, 2):
            sec = _read16(m, s)
            if sec == 0:
                break
            if sec < 1 or sec > image.sector_count:
                logger.warning("Invalid data sector %d in map %d", sec, map_sector)
                break
            result.extend(image.get_sector(sec))

        map_sector = _read16(m, 0)

    return bytes(result)


def _format_name(name_bytes: bytes) -> Optional[str]:
    """Format 11-byte SpartaDOS name as NAME.EXT.

    Returns None if name is empty/invalid.
    """
    # Filter to printable ASCII
    cleaned = []
    for b in name_bytes:
        if 33 <= b < 127:
            cleaned.append(chr(b))
        elif b == 32:
            cleaned.append(" ")
        else:
            cleaned.append("_")

    raw = "".join(cleaned)
    base = raw[:8].rstrip()
    ext = raw[8:11].rstrip()

    if not base:
        return None
    if ext:
        return f"{base}.{ext}"
    return base


def parse_directory(
    image: AtrImage,
    map_sector: int,
    prefix: str = "",
    counter: Optional[list[int]] = None,
) -> list[SpartaEntry]:
    """Parse a SpartaDOS directory recursively.

    Returns a flat list of all entries (files and directories)
    with full paths.
    """
    if counter is None:
        counter = [0]

    data = _read_map_data(image, map_sector)
    entries: list[SpartaEntry] = []

    # Entries start at byte 23 (first 23 bytes = parent directory reference)
    for i in range(SPARTA_ENTRY_SIZE, len(data), SPARTA_ENTRY_SIZE):
        if i + SPARTA_ENTRY_SIZE > len(data):
            break

        flags = data[i]
        if flags == 0:
            break
        if not (flags & SPARTA_IN_USE):
            continue
        if flags & SPARTA_DELETED:
            continue

        is_dir = bool(flags & SPARTA_DIRECTORY)
        fmap = _read16(data, i + 1)
        fsize = _read24(data, i + 3)
        name_bytes = data[i + 6: i + 17]
        name83 = name_bytes.decode("ascii", errors="replace")

        name = _format_name(name_bytes)
        if not name:
            continue

        path = f"{prefix}/{name}" if prefix else name

        entry = SpartaEntry(
            flags=flags,
            map_sector=fmap,
            file_size=fsize,
            name83=name83,
            path=path,
            entry_index=counter[0],
            _sector_size=image.sector_size,
        )
        counter[0] += 1
        entries.append(entry)

        if is_dir:
            sub = parse_directory(image, fmap, path, counter)
            entries.extend(sub)

    return entries


def extract_file(image: AtrImage, entry: SpartaEntry) -> bytes:
    """Extract file data via its sector map chain."""
    if entry.is_directory:
        return b""
    data = _read_map_data(image, entry.map_sector)
    # Trim to actual file size
    return data[: entry.file_size]
