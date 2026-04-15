"""File extraction from DOS 2.0/2.5/MyDOS ATR images.

Follows sector chains using the link bytes at the end of each sector
to reconstruct file contents byte-exactly.
"""
from __future__ import annotations

import logging

from src.atr import AtrImage
from src.directory import DirEntry

logger = logging.getLogger(__name__)


def data_per_sector(sector_size: int) -> int:
    """Usable data bytes per sector (last 3 bytes are link info)."""
    return sector_size - 3


def extract_file(image: AtrImage, entry: DirEntry) -> bytes:
    """Extract file data by following the sector chain.

    Each sector's last 3 bytes contain:
      byte[sec_size-3]: (file_index << 2) | (next_sector >> 8)  [DOS 2.0]
                        or (next_sector >> 8)  [MyDOS large]
      byte[sec_size-2]: next_sector & 0xFF
      byte[sec_size-1]: number of data bytes in this sector

    Returns the exact file contents.
    """
    if entry.start_sector < 1:
        return b""

    sec_size = image.sector_size
    link_ofs = sec_size - 3  # offset of link bytes within sector
    is_mydos_large = entry.is_mydos and image.sector_count > 1023

    out = bytearray()
    sector = entry.start_sector
    visited: set[int] = set()

    while sector != 0:
        if sector < 1 or sector > image.sector_count:
            logger.warning(
                "File %s: invalid sector link %d",
                entry.pretty_name, sector,
            )
            break

        if sector in visited:
            logger.warning(
                "File %s: circular sector chain at sector %d",
                entry.pretty_name, sector,
            )
            break
        visited.add(sector)

        sec_data = image.get_sector(sector)

        # Parse link bytes
        link_hi = sec_data[link_ofs]
        link_lo = sec_data[link_ofs + 1]
        byte_count = sec_data[link_ofs + 2]

        # Next sector from link bytes
        raw_link = (link_hi << 8) | link_lo
        if is_mydos_large:
            next_sector = raw_link
        else:
            next_sector = raw_link & 0x3FF  # 10-bit sector number

        # Read data bytes from this sector
        if byte_count > link_ofs:
            byte_count = link_ofs  # sanity: can't exceed data area
        out.extend(sec_data[:byte_count])

        logger.debug(
            "  sector %d: %d bytes, next=%d",
            sector, byte_count, next_sector,
        )

        sector = next_sector

    return bytes(out)


def file_size(image: AtrImage, entry: DirEntry) -> int:
    """Get exact file size by following the sector chain.

    This is a lightweight version of extract_file that only counts bytes.
    """
    if entry.start_sector < 1:
        return 0

    sec_size = image.sector_size
    link_ofs = sec_size - 3
    is_mydos_large = entry.is_mydos and image.sector_count > 1023

    total = 0
    sector = entry.start_sector
    visited: set[int] = set()

    while sector != 0:
        if sector < 1 or sector > image.sector_count:
            break
        if sector in visited:
            break
        visited.add(sector)

        sec_data = image.get_sector(sector)
        link_hi = sec_data[link_ofs]
        link_lo = sec_data[link_ofs + 1]
        byte_count = sec_data[link_ofs + 2]

        raw_link = (link_hi << 8) | link_lo
        if is_mydos_large:
            next_sector = raw_link
        else:
            next_sector = raw_link & 0x3FF

        if byte_count > link_ofs:
            byte_count = link_ofs
        total += byte_count
        sector = next_sector

    return total


def get_sector_chain(image: AtrImage, entry: DirEntry) -> list[int]:
    """Get the list of sectors used by a file."""
    if entry.start_sector < 1:
        return []

    sec_size = image.sector_size
    link_ofs = sec_size - 3
    is_mydos_large = entry.is_mydos and image.sector_count > 1023

    chain: list[int] = []
    sector = entry.start_sector
    visited: set[int] = set()

    while sector != 0:
        if sector < 1 or sector > image.sector_count:
            break
        if sector in visited:
            break
        visited.add(sector)
        chain.append(sector)

        sec_data = image.get_sector(sector)
        link_hi = sec_data[link_ofs]
        link_lo = sec_data[link_ofs + 1]

        raw_link = (link_hi << 8) | link_lo
        if is_mydos_large:
            next_sector = raw_link
        else:
            next_sector = raw_link & 0x3FF

        sector = next_sector

    return chain
