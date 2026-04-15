"""DOS 2.0/2.5/MyDOS/LiteDOS directory and VTOC parsing for ATR disk images."""
from __future__ import annotations

import logging
from dataclasses import dataclass, field
from typing import Optional

from src.atr import AtrImage

logger = logging.getLogger(__name__)

# Standard DOS 2.0/2.5 layout
VTOC_SECTOR = 360
DIR_FIRST_SECTOR = 361
DIR_SECTORS = 8
MAX_DIR_ENTRIES = 64
ENTRY_SIZE = 16

# DOS 2.5 extended VTOC
VTOC2_SECTOR = 1024

# Flag bits in directory entry byte 0
FLAG_OPEN_WRITE = 0x01
FLAG_DOS2 = 0x02
FLAG_MYDOS = 0x04
FLAG_DIRECTORY = 0x10  # MyDOS subdirectory
FLAG_LOCKED = 0x20
FLAG_IN_USE = 0x40
FLAG_DELETED = 0x80

# LiteDOS cluster scaling: (sectors_per_cluster, max_sectors, max_files, vtoc_start)
LITEDOS_SCALING = {
    1:  (1024, 8, 360),
    2:  (2048, 24, 360),
    4:  (4096, 56, 360),
    8:  (8192, 120, 352),
    16: (16384, 248, 352),
    32: (32768, 504, 320),
    64: (65535, 1016, 256),
}


@dataclass(frozen=True)
class DirEntry:
    """One 16-byte DOS 2.0/2.5/MyDOS directory entry."""

    flags: int
    sector_count: int       # number of sectors used by file
    start_sector: int       # first data sector
    name83: str             # 11 chars: 8-char name + 3-char ext, space-padded
    entry_index: int        # position in directory (0-63)

    @property
    def is_deleted(self) -> bool:
        return bool(self.flags & FLAG_DELETED) or self.flags == 0

    @property
    def is_in_use(self) -> bool:
        return bool(self.flags & FLAG_IN_USE) and not self.is_deleted

    @property
    def is_locked(self) -> bool:
        return bool(self.flags & FLAG_LOCKED)

    @property
    def is_directory(self) -> bool:
        return bool(self.flags & FLAG_DIRECTORY)

    @property
    def is_mydos(self) -> bool:
        return bool(self.flags & FLAG_MYDOS)

    @property
    def pretty_name(self) -> str:
        """Format as NAME.EXT, stripping trailing spaces."""
        name = self.name83[:8].rstrip()
        ext = self.name83[8:11].rstrip()
        if ext:
            return f"{name}.{ext}"
        return name


@dataclass
class VtocInfo:
    """Volume Table of Contents information."""

    dos_type: str          # "dos1", "dos2", "dos25", "mydos", "litedos"
    total_sectors: int     # total allocatable sectors (from VTOC)
    free_sectors: int      # free sectors available
    bitmap: bytearray      # sector allocation bitmap (extracted)
    bitmap_size: int       # number of valid bits in bitmap
    vtoc_sector: int = VTOC_SECTOR
    cluster_size: int = 1  # sectors per cluster (1 for DOS 2.x/MyDOS)
    max_dir_entries: int = MAX_DIR_ENTRIES  # max files in directory


def parse_entry(buf: bytes, index: int = 0) -> DirEntry:
    """Parse a single 16-byte directory entry.

    Args:
        buf: Exactly 16 bytes of directory entry data.
        index: Entry position in directory (0-63).
    """
    if len(buf) != ENTRY_SIZE:
        raise ValueError(
            f"Entry must be exactly {ENTRY_SIZE} bytes, got {len(buf)}"
        )

    flags = buf[0]
    sector_count = buf[1] | (buf[2] << 8)
    start_sector = buf[3] | (buf[4] << 8)
    name83 = buf[5:16].decode("ascii", errors="replace")

    return DirEntry(
        flags=flags,
        sector_count=sector_count,
        start_sector=start_sector,
        name83=name83,
        entry_index=index,
    )


def parse_vtoc(image: AtrImage) -> VtocInfo:
    """Parse the VTOC from sector 360.

    Detects DOS type (DOS 1, DOS 2.0, DOS 2.5, MyDOS, LiteDOS).
    Extracts the sector allocation bitmap.
    Raises ValueError if the VTOC is not valid.
    """
    if image.sector_count < VTOC_SECTOR:
        raise ValueError(
            f"Image too small for VTOC: {image.sector_count} sectors "
            f"(need at least {VTOC_SECTOR})"
        )

    vtoc_data = image.get_sector(VTOC_SECTOR)
    signature = vtoc_data[0]
    total_sectors = vtoc_data[1] | (vtoc_data[2] << 8)
    free_sectors = vtoc_data[3] | (vtoc_data[4] << 8)

    # LiteDOS: bits 7-6 of byte 0 == %01 (0x40-0x7F)
    if (signature & 0xC0) == 0x40:
        return _parse_litedos_vtoc(image, vtoc_data, signature,
                                   total_sectors, free_sectors)

    # Determine DOS type from signature
    if signature == 1:
        dos_type = "dos1"
    elif signature == 2:
        if image.sector_count > 943:
            dos_type = "dos25"
        else:
            dos_type = "dos2"
    elif signature > 2 and signature < 0x80:
        dos_type = "mydos"
    else:
        raise ValueError(
            f"Unrecognized VTOC signature: 0x{signature:02X}"
        )

    # Extract bitmap from VTOC
    # Standard DOS 2.0: bytes 10-99 = 90 bytes = 720 bits
    bitmap_start = 10
    bitmap_bytes_in_vtoc = min(90, image.sector_size - bitmap_start)
    bitmap = bytearray(vtoc_data[bitmap_start: bitmap_start + bitmap_bytes_in_vtoc])
    bitmap_size = bitmap_bytes_in_vtoc * 8

    # For DOS 2.5: extend bitmap from sector 1024
    if dos_type == "dos25" and image.sector_count >= VTOC2_SECTOR:
        try:
            vtoc2_data = image.get_sector(VTOC2_SECTOR)
            # DOS 2.5 extended VTOC: bitmap at bytes 0-99 for sectors 720-1023
            extra_bytes = min(48, image.sector_size)  # 48 bytes for 384 sectors
            bitmap.extend(vtoc2_data[0: extra_bytes])
            bitmap_size = (bitmap_bytes_in_vtoc + extra_bytes) * 8
        except ValueError:
            logger.warning(
                "Could not read DOS 2.5 extended VTOC at sector %d",
                VTOC2_SECTOR,
            )

    logger.info(
        "VTOC: %s, total=%d, free=%d, bitmap=%d bytes",
        dos_type, total_sectors, free_sectors, len(bitmap),
    )

    return VtocInfo(
        dos_type=dos_type,
        total_sectors=total_sectors,
        free_sectors=free_sectors,
        bitmap=bitmap,
        bitmap_size=bitmap_size,
    )


def _parse_litedos_vtoc(
    image: AtrImage,
    vtoc_data: bytes,
    signature: int,
    total_sectors: int,
    free_sectors: int,
) -> VtocInfo:
    """Parse LiteDOS-SE VTOC.

    LiteDOS VTOC byte 0: bits 7-6 = %01, bits 5-0 = cluster_size - 1.
    Bitmap at bytes 10+ is cluster-based (1 bit per cluster).
    """
    cluster_size = (signature & 0x3F) + 1

    # Validate cluster_size is a known power of 2
    if cluster_size not in LITEDOS_SCALING:
        logger.warning(
            "Unusual LiteDOS cluster size: %d (not in scaling table)",
            cluster_size,
        )

    # Get scaling parameters if available
    if cluster_size in LITEDOS_SCALING:
        _, max_files, vtoc_start = LITEDOS_SCALING[cluster_size]
    else:
        max_files = MAX_DIR_ENTRIES
        vtoc_start = VTOC_SECTOR

    # Extract cluster bitmap from VTOC bytes 10+
    bitmap_start = 10
    bitmap_bytes_in_vtoc = min(
        image.sector_size - bitmap_start,
        118,  # max bitmap area in VTOC sector
    )
    bitmap = bytearray(vtoc_data[bitmap_start: bitmap_start + bitmap_bytes_in_vtoc])

    # Bitmap size in bits = number of clusters
    total_clusters = (total_sectors + cluster_size - 1) // cluster_size
    bitmap_size = total_clusters

    logger.info(
        "VTOC: LiteDOS, cluster_size=%d, total=%d sectors (%d clusters), "
        "free=%d sectors, bitmap=%d bytes",
        cluster_size, total_sectors, total_clusters, free_sectors, len(bitmap),
    )

    return VtocInfo(
        dos_type="litedos",
        total_sectors=total_sectors,
        free_sectors=free_sectors,
        bitmap=bitmap,
        bitmap_size=bitmap_size,
        vtoc_sector=vtoc_start,
        cluster_size=cluster_size,
        max_dir_entries=max_files,
    )


def is_sector_free(bitmap: bytearray, sector: int) -> bool:
    """Check if a sector is free in the bitmap. Bit=1 means free."""
    byte_idx = sector >> 3
    if byte_idx >= len(bitmap):
        return False
    bit = 128 >> (sector & 7)
    return bool(bitmap[byte_idx] & bit)


def mark_sector_used(bitmap: bytearray, sector: int) -> None:
    """Mark a sector as allocated in the bitmap."""
    byte_idx = sector >> 3
    if byte_idx >= len(bitmap):
        raise ValueError(f"Sector {sector} outside bitmap range")
    bit = 128 >> (sector & 7)
    bitmap[byte_idx] &= ~bit


def mark_sector_free(bitmap: bytearray, sector: int) -> None:
    """Mark a sector as free in the bitmap."""
    byte_idx = sector >> 3
    if byte_idx >= len(bitmap):
        raise ValueError(f"Sector {sector} outside bitmap range")
    bit = 128 >> (sector & 7)
    bitmap[byte_idx] |= bit


def count_free_sectors(bitmap: bytearray, max_sector: int) -> int:
    """Count free sectors in the bitmap."""
    count = 0
    for s in range(max_sector + 1):
        if is_sector_free(bitmap, s):
            count += 1
    return count


# ---------------------------------------------------------------------------
# LiteDOS cluster bitmap helpers
# ---------------------------------------------------------------------------

def is_cluster_free(bitmap: bytearray, cluster: int) -> bool:
    """Check if a cluster is free in a LiteDOS bitmap. Bit=1 means free."""
    byte_idx = cluster >> 3
    if byte_idx >= len(bitmap):
        return False
    bit = 128 >> (cluster & 7)
    return bool(bitmap[byte_idx] & bit)


def mark_cluster_used(bitmap: bytearray, cluster: int) -> None:
    """Mark a cluster as allocated in a LiteDOS bitmap."""
    byte_idx = cluster >> 3
    if byte_idx >= len(bitmap):
        raise ValueError(f"Cluster {cluster} outside bitmap range")
    bit = 128 >> (cluster & 7)
    bitmap[byte_idx] &= ~bit


def mark_cluster_free(bitmap: bytearray, cluster: int) -> None:
    """Mark a cluster as free in a LiteDOS bitmap."""
    byte_idx = cluster >> 3
    if byte_idx >= len(bitmap):
        raise ValueError(f"Cluster {cluster} outside bitmap range")
    bit = 128 >> (cluster & 7)
    bitmap[byte_idx] |= bit


def sector_to_cluster(sector: int, cluster_size: int) -> int:
    """Convert a sector number to its cluster number."""
    return sector // cluster_size


def cluster_to_sector(cluster: int, cluster_size: int) -> int:
    """Convert a cluster number to its first sector number."""
    return cluster * cluster_size


def parse_directory(
    image: AtrImage, max_entries: int = MAX_DIR_ENTRIES,
) -> list[DirEntry]:
    """Parse the full directory (sectors 361+).

    Returns list of active (non-deleted, non-empty) entries.
    For LiteDOS, max_entries may be larger than 64 depending on cluster size.
    """
    entries: list[DirEntry] = []
    entries_per_sector = image.sector_size // ENTRY_SIZE
    dir_sectors_needed = (max_entries + entries_per_sector - 1) // entries_per_sector

    for dir_idx in range(dir_sectors_needed):
        sector_num = DIR_FIRST_SECTOR + dir_idx
        if sector_num > image.sector_count:
            break

        sector_data = image.get_sector(sector_num)

        for i in range(entries_per_sector):
            global_index = dir_idx * entries_per_sector + i
            if global_index >= max_entries:
                break

            entry_offset = i * ENTRY_SIZE
            entry_data = sector_data[entry_offset: entry_offset + ENTRY_SIZE]

            entry = parse_entry(entry_data, global_index)

            # Flags == 0 means end of directory
            if entry.flags == 0:
                return entries

            if entry.is_in_use and not entry.is_deleted:
                entries.append(entry)
            else:
                logger.debug(
                    "Skipping entry %d: flags=0x%02X name=%r",
                    global_index, entry.flags, entry.name83,
                )

    return entries


def detect_dos_type(image: AtrImage) -> Optional[str]:
    """Detect the DOS filesystem type on the image.

    Returns "dos1", "dos2", "dos25", "mydos", "litedos", or None.
    """
    if image.sector_count < VTOC_SECTOR:
        return None

    try:
        vtoc = parse_vtoc(image)
        return vtoc.dos_type
    except ValueError:
        return None
