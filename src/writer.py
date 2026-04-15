"""ATR image writer: sector allocation, chain writing, VTOC/directory updates.

Handles the low-level operations needed for add/remove/update:
- Sector allocation from VTOC bitmap
- Writing file data as linked sector chains
- Encoding directory entries
- Updating VTOC sector with new bitmap and free count
- Name validation
"""
from __future__ import annotations

import logging

from src.atr import AtrImage, encode_image
from src.directory import (
    DIR_FIRST_SECTOR,
    DIR_SECTORS,
    ENTRY_SIZE,
    FLAG_DELETED,
    FLAG_DOS2,
    FLAG_IN_USE,
    MAX_DIR_ENTRIES,
    VTOC_SECTOR,
    VTOC2_SECTOR,
    DirEntry,
    VtocInfo,
    count_free_sectors,
    is_cluster_free,
    is_sector_free,
    mark_cluster_free,
    mark_cluster_used,
    mark_sector_free,
    mark_sector_used,
    sector_to_cluster,
)
from src.extractor import data_per_sector
from src.fsmodel import AtrFsModel

logger = logging.getLogger(__name__)


# ---------------------------------------------------------------------------
# Name validation
# ---------------------------------------------------------------------------

def validate_name83(name: str) -> str:
    """Validate and normalize an 8.3 filename to 11-char space-padded format.

    Accepts "NAME.EXT" or "NAME" (no extension). Returns 11-char padded string.
    Raises ValueError on invalid input.
    """
    if not name or not name.strip():
        raise ValueError("Filename must not be empty")

    parts = name.split(".")
    if len(parts) > 2:
        raise ValueError(f"Filename has too many dots: {name!r}")
    base = parts[0]
    ext = parts[1] if len(parts) == 2 else ""

    if not base:
        raise ValueError(f"Filename has empty base: {name!r}")
    if len(base) > 8:
        raise ValueError(f"Filename base too long (max 8): {base!r}")
    if len(ext) > 3:
        raise ValueError(f"Filename extension too long (max 3): {ext!r}")

    for ch in base + ext:
        if ord(ch) < 0x20 or ord(ch) > 0x7E:
            raise ValueError(f"Non-ASCII character in filename: {ch!r}")

    return base.upper().ljust(8) + ext.upper().ljust(3)


# ---------------------------------------------------------------------------
# Sector allocation
# ---------------------------------------------------------------------------

def allocate_sector(vtoc: VtocInfo, image: AtrImage) -> int:
    """Find and allocate a free sector. Returns sector number.

    For LiteDOS, delegates to cluster-based allocation.
    For DOS 2.x/MyDOS, searches sector bitmap from sector 1 upward.
    Raises ValueError if no free sectors available.
    """
    if vtoc.dos_type == "litedos":
        return _allocate_sector_litedos(vtoc, image)

    # System sectors that cannot be allocated for file data
    system_sectors = set()
    system_sectors.add(0)  # doesn't exist
    system_sectors.update(range(1, 4))  # boot sectors
    system_sectors.add(VTOC_SECTOR)  # VTOC
    for i in range(DIR_SECTORS):
        system_sectors.add(DIR_FIRST_SECTOR + i)  # directory
    if vtoc.dos_type == "dos25":
        system_sectors.add(VTOC2_SECTOR)

    max_sector = min(image.sector_count, vtoc.bitmap_size)

    for sector in range(1, max_sector):
        if sector in system_sectors:
            continue
        if is_sector_free(vtoc.bitmap, sector):
            mark_sector_used(vtoc.bitmap, sector)
            vtoc.free_sectors -= 1
            return sector

    raise ValueError("No free sectors available on disk")


def _allocate_sector_litedos(vtoc: VtocInfo, image: AtrImage) -> int:
    """Allocate a sector from a LiteDOS image using cluster bitmap.

    LiteDOS allocates whole clusters at a time. When a free cluster is found,
    all its sectors become available. This function tracks partially-used
    clusters via the _litedos_partial attribute on the vtoc.

    Returns a free sector number.
    """
    cs = vtoc.cluster_size

    # Check if we have sectors left in a partially-used cluster
    partial = getattr(vtoc, '_litedos_partial', [])
    if partial:
        sector = partial.pop(0)
        vtoc.free_sectors -= 1
        return sector

    # Find and allocate a new free cluster (start from cluster 2, skip system)
    total_clusters = vtoc.bitmap_size
    for cluster in range(2, total_clusters):
        if is_cluster_free(vtoc.bitmap, cluster):
            mark_cluster_used(vtoc.bitmap, cluster)
            # All sectors in this cluster are now available
            first_sector = cluster * cs
            sectors = [
                first_sector + i
                for i in range(cs)
                if first_sector + i <= image.sector_count
            ]
            if not sectors:
                continue
            # Return first sector, save rest as partial
            sector = sectors[0]
            vtoc._litedos_partial = sectors[1:]  # type: ignore[attr-defined]
            vtoc.free_sectors -= 1
            return sector

    raise ValueError("No free sectors available on disk")


def free_sectors_chain(
    model: AtrFsModel, start_sector: int, entry: DirEntry,
) -> None:
    """Free all sectors in a file's chain.

    Follows the sector chain and marks each sector as free in the bitmap.
    For LiteDOS, frees clusters when all sectors in a cluster are freed.
    """
    sec_size = model.image.sector_size
    link_ofs = sec_size - 3
    is_mydos_large = entry.is_mydos and model.image.sector_count > 1023

    sector = start_sector
    visited: set[int] = set()

    while sector != 0:
        if sector < 1 or sector > model.image.sector_count:
            break
        if sector in visited:
            break
        visited.add(sector)

        # Get next sector before freeing
        sec_data = model.image.get_sector(sector)
        link_hi = sec_data[link_ofs]
        link_lo = sec_data[link_ofs + 1]
        raw_link = (link_hi << 8) | link_lo
        if is_mydos_large:
            next_sector = raw_link
        else:
            next_sector = raw_link & 0x3FF

        # Clear sector data
        model.image.set_sector(sector, bytes(sec_size))

        if model.vtoc.dos_type == "litedos":
            # For LiteDOS, track freed sectors and free cluster when complete
            _free_sector_litedos(model, sector)
        else:
            mark_sector_free(model.vtoc.bitmap, sector)
        model.vtoc.free_sectors += 1

        sector = next_sector


def _free_sector_litedos(model: AtrFsModel, sector: int) -> None:
    """Track a freed sector in LiteDOS cluster accounting.

    Frees the cluster in the bitmap when all sectors in the cluster
    have been freed.
    """
    cs = model.vtoc.cluster_size
    cluster = sector_to_cluster(sector, cs)

    # Track freed sectors per cluster
    freed = getattr(model.vtoc, '_litedos_freed', {})
    freed.setdefault(cluster, set())
    freed[cluster].add(sector)
    model.vtoc._litedos_freed = freed  # type: ignore[attr-defined]

    # Check if all sectors in this cluster are now free
    # (either freed in this chain or not used by any other file)
    first_sector = cluster * cs
    all_free = True
    for s in range(first_sector, first_sector + cs):
        if s > model.image.sector_count:
            break
        if s not in freed[cluster]:
            # Check if sector is used by looking at link bytes
            sec_data = model.image.get_sector(s)
            if sec_data != bytes(model.image.sector_size):
                all_free = False
                break

    if all_free:
        mark_cluster_free(model.vtoc.bitmap, cluster)
        # Clean up tracking
        del freed[cluster]


# ---------------------------------------------------------------------------
# Sector chain writing
# ---------------------------------------------------------------------------

def write_sector_chain(
    model: AtrFsModel, file_data: bytes, entry_index: int,
) -> tuple[int, int]:
    """Write file data as a linked sector chain.

    Returns (start_sector, sector_count).
    Raises ValueError if not enough free space.
    """
    sec_size = model.image.sector_size
    dps = data_per_sector(sec_size)
    use_16bit = (model.vtoc.dos_type == "litedos" and
                 model.image.sector_count > 1024)

    if len(file_data) == 0:
        return (0, 0)

    # Calculate how many sectors we need
    full_sectors = len(file_data) // dps
    remainder = len(file_data) % dps
    sectors_needed = full_sectors + (1 if remainder else 0)

    # Allocate all sectors first
    allocated: list[int] = []
    try:
        for _ in range(sectors_needed):
            allocated.append(allocate_sector(model.vtoc, model.image))
    except ValueError:
        # Roll back allocations
        if model.vtoc.dos_type == "litedos":
            _rollback_litedos(model, allocated)
        else:
            for s in allocated:
                mark_sector_free(model.vtoc.bitmap, s)
                model.vtoc.free_sectors += 1
        raise

    # Write data to sectors with link bytes
    data_pos = 0
    for i, sector in enumerate(allocated):
        next_sector = allocated[i + 1] if i + 1 < len(allocated) else 0
        chunk_size = min(dps, len(file_data) - data_pos)

        sec_buf = bytearray(sec_size)

        # Copy data bytes
        sec_buf[:chunk_size] = file_data[data_pos: data_pos + chunk_size]

        if use_16bit:
            # LiteDOS 16-bit link (big-endian next sector)
            sec_buf[sec_size - 3] = (next_sector >> 8) & 0xFF
            sec_buf[sec_size - 2] = next_sector & 0xFF
            sec_buf[sec_size - 1] = chunk_size
        else:
            # DOS 2.0 / LiteDOS 10-bit link:
            # byte[sec_size-3] = (entry_index << 2) | ((next_sector >> 8) & 0x03)
            # byte[sec_size-2] = next_sector & 0xFF
            # byte[sec_size-1] = data byte count
            link_hi = ((entry_index & 0x3F) << 2) | ((next_sector >> 8) & 0x03)
            sec_buf[sec_size - 3] = link_hi
            sec_buf[sec_size - 2] = next_sector & 0xFF
            sec_buf[sec_size - 1] = chunk_size

        model.image.set_sector(sector, bytes(sec_buf))
        data_pos += chunk_size

    return (allocated[0], len(allocated))


def _rollback_litedos(model: AtrFsModel, allocated: list[int]) -> None:
    """Roll back LiteDOS sector allocations."""
    cs = model.vtoc.cluster_size
    freed_clusters: set[int] = set()
    for s in allocated:
        cluster = sector_to_cluster(s, cs)
        freed_clusters.add(cluster)
        model.vtoc.free_sectors += 1
    for cluster in freed_clusters:
        mark_cluster_free(model.vtoc.bitmap, cluster)
    # Clear partial allocation tracking
    if hasattr(model.vtoc, '_litedos_partial'):
        model.vtoc._litedos_partial = []  # type: ignore[attr-defined]


# ---------------------------------------------------------------------------
# Directory entry encoding
# ---------------------------------------------------------------------------

def encode_dir_entry(
    flags: int,
    sector_count: int,
    start_sector: int,
    name83: str,
) -> bytes:
    """Encode a 16-byte directory entry."""
    buf = bytearray(ENTRY_SIZE)
    buf[0] = flags
    buf[1] = sector_count & 0xFF
    buf[2] = (sector_count >> 8) & 0xFF
    buf[3] = start_sector & 0xFF
    buf[4] = (start_sector >> 8) & 0xFF
    buf[5:16] = name83.encode("ascii")[:11].ljust(11, b" ")
    return bytes(buf)


def find_free_dir_slot(model: AtrFsModel) -> int:
    """Find a free directory entry slot.

    Returns the global entry index.
    Raises ValueError if directory is full.
    """
    max_entries = model.vtoc.max_dir_entries
    entries_per_sector = model.image.sector_size // ENTRY_SIZE
    used_indices = {e.entry_index for e in model.entries}

    for idx in range(max_entries):
        if idx in used_indices:
            continue

        # Check if the slot is actually free (flags == 0 or deleted)
        dir_sector_idx = idx // entries_per_sector
        entry_in_sector = idx % entries_per_sector
        sector_num = DIR_FIRST_SECTOR + dir_sector_idx

        if sector_num > model.image.sector_count:
            break

        sec_data = model.image.get_sector(sector_num)
        entry_offset = entry_in_sector * ENTRY_SIZE
        flags = sec_data[entry_offset]

        if flags == 0 or (flags & FLAG_DELETED):
            return idx

    raise ValueError(f"Directory is full (max {max_entries} entries)")


def write_dir_entry(model: AtrFsModel, entry_index: int, entry_data: bytes) -> None:
    """Write a 16-byte directory entry at the given index."""
    entries_per_sector = model.image.sector_size // ENTRY_SIZE
    dir_sector_idx = entry_index // entries_per_sector
    entry_in_sector = entry_index % entries_per_sector
    sector_num = DIR_FIRST_SECTOR + dir_sector_idx

    sec_data = bytearray(model.image.get_sector(sector_num))
    entry_offset = entry_in_sector * ENTRY_SIZE
    sec_data[entry_offset: entry_offset + ENTRY_SIZE] = entry_data
    model.image.set_sector(sector_num, bytes(sec_data))


def clear_dir_entry(model: AtrFsModel, entry_index: int) -> None:
    """Mark a directory entry as deleted."""
    entries_per_sector = model.image.sector_size // ENTRY_SIZE
    dir_sector_idx = entry_index // entries_per_sector
    entry_in_sector = entry_index % entries_per_sector
    sector_num = DIR_FIRST_SECTOR + dir_sector_idx

    sec_data = bytearray(model.image.get_sector(sector_num))
    entry_offset = entry_in_sector * ENTRY_SIZE
    # Set deleted flag
    sec_data[entry_offset] = sec_data[entry_offset] | FLAG_DELETED
    model.image.set_sector(sector_num, bytes(sec_data))


# ---------------------------------------------------------------------------
# VTOC update
# ---------------------------------------------------------------------------

def update_vtoc(model: AtrFsModel) -> None:
    """Write the updated VTOC bitmap and free sector count back to the image."""
    vtoc_data = bytearray(model.image.get_sector(VTOC_SECTOR))

    if model.vtoc.dos_type == "litedos":
        # LiteDOS VTOC: byte 0 = (01 << 6) | (cluster_size - 1)
        # Bytes 1-2: total sectors, bytes 3-4: free sectors
        # Bytes 10+: cluster bitmap
        vtoc_data[3] = model.vtoc.free_sectors & 0xFF
        vtoc_data[4] = (model.vtoc.free_sectors >> 8) & 0xFF

        bitmap_start = 10
        bitmap_space = model.image.sector_size - bitmap_start
        copy_len = min(bitmap_space, len(model.vtoc.bitmap))
        vtoc_data[bitmap_start: bitmap_start + copy_len] = model.vtoc.bitmap[:copy_len]

        model.image.set_sector(VTOC_SECTOR, bytes(vtoc_data))
        return

    # Update free sector count
    vtoc_data[3] = model.vtoc.free_sectors & 0xFF
    vtoc_data[4] = (model.vtoc.free_sectors >> 8) & 0xFF

    # Update bitmap (bytes 10-99)
    bitmap_bytes_in_vtoc = min(90, model.image.sector_size - 10)
    copy_len = min(bitmap_bytes_in_vtoc, len(model.vtoc.bitmap))
    vtoc_data[10: 10 + copy_len] = model.vtoc.bitmap[:copy_len]

    model.image.set_sector(VTOC_SECTOR, bytes(vtoc_data))

    # For DOS 2.5, update extended VTOC at sector 1024
    if (model.vtoc.dos_type == "dos25" and
            len(model.vtoc.bitmap) > bitmap_bytes_in_vtoc and
            model.image.sector_count >= VTOC2_SECTOR):
        vtoc2_data = bytearray(model.image.get_sector(VTOC2_SECTOR))
        extra_start = bitmap_bytes_in_vtoc
        extra_len = min(len(model.vtoc.bitmap) - extra_start, model.image.sector_size)
        vtoc2_data[:extra_len] = model.vtoc.bitmap[extra_start: extra_start + extra_len]
        model.image.set_sector(VTOC2_SECTOR, bytes(vtoc2_data))


# ---------------------------------------------------------------------------
# Image rebuild / encoding
# ---------------------------------------------------------------------------

def rebuild_image(model: AtrFsModel) -> bytes:
    """Finalize the model and encode as ATR image bytes.

    Updates VTOC on disk, then encodes the full image.
    """
    update_vtoc(model)
    return encode_image(model.image)
