"""ATR disk image header parsing, loading, and encoding."""
from __future__ import annotations

import logging
from dataclasses import dataclass
from pathlib import Path

logger = logging.getLogger(__name__)

ATR_MAGIC = bytes([0x96, 0x02])
ATR_HEADER_SIZE = 16


@dataclass(frozen=True)
class AtrHeader:
    """16-byte ATR disk image header."""

    sector_size: int       # 128 or 256
    sector_count: int      # total number of sectors
    image_data_size: int   # raw data size from header (bytes)


@dataclass
class AtrImage:
    """Loaded ATR disk image with normalized sector storage.

    Sectors are stored in a flat bytearray where sector N (1-based)
    occupies bytes [(N-1)*sector_size .. N*sector_size).
    Even for DD images where the first 3 sectors are 128 bytes in
    the ATR file, they are padded to sector_size in memory.
    """

    path: Path
    header: AtrHeader
    data: bytearray

    @property
    def sector_size(self) -> int:
        return self.header.sector_size

    @property
    def sector_count(self) -> int:
        return self.header.sector_count

    def get_sector(self, num: int) -> bytes:
        """Get sector data by 1-based sector number."""
        if num < 1 or num > self.sector_count:
            raise ValueError(
                f"Sector {num} out of range [1, {self.sector_count}]"
            )
        ofs = (num - 1) * self.sector_size
        return bytes(self.data[ofs: ofs + self.sector_size])

    def set_sector(self, num: int, sector_data: bytes) -> None:
        """Write sector data by 1-based sector number."""
        if num < 1 or num > self.sector_count:
            raise ValueError(
                f"Sector {num} out of range [1, {self.sector_count}]"
            )
        if len(sector_data) != self.sector_size:
            raise ValueError(
                f"Sector data must be {self.sector_size} bytes, "
                f"got {len(sector_data)}"
            )
        ofs = (num - 1) * self.sector_size
        self.data[ofs: ofs + self.sector_size] = sector_data

    def get_sector_mutable(self, num: int) -> memoryview:
        """Get a mutable view of sector data by 1-based sector number."""
        if num < 1 or num > self.sector_count:
            raise ValueError(
                f"Sector {num} out of range [1, {self.sector_count}]"
            )
        ofs = (num - 1) * self.sector_size
        return memoryview(self.data)[ofs: ofs + self.sector_size]


def parse_atr_header(data: bytes) -> AtrHeader:
    """Parse a 16-byte ATR header.

    Raises ValueError on invalid magic, sector size, or empty image.
    """
    if len(data) < ATR_HEADER_SIZE:
        raise ValueError(
            f"ATR header requires {ATR_HEADER_SIZE} bytes, got {len(data)}"
        )
    if data[0:2] != ATR_MAGIC:
        raise ValueError(
            f"Bad ATR magic: 0x{data[0]:02X} 0x{data[1]:02X} "
            "(expected 0x96 0x02)"
        )

    sector_size = data[4] | (data[5] << 8)
    if sector_size not in (128, 256):
        raise ValueError(f"Unsupported ATR sector size: {sector_size}")

    # Image data size: stored as 16-byte paragraphs across 3 bytes
    image_data_size = (data[2] << 4) | (data[3] << 12) | (data[6] << 20)

    if image_data_size == 0:
        raise ValueError("ATR image data size is zero")

    # Calculate sector count.
    # For DD (256 byte sectors), the first 3 sectors are stored as 128 bytes
    # in the ATR file, so the image data size doesn't divide evenly by 256.
    if sector_size == 256:
        remainder = image_data_size % sector_size
        if remainder == 0:
            # Some images store first 3 sectors at full 256 bytes
            sector_count = image_data_size // sector_size
        else:
            # Standard: first 3 sectors at 128 bytes
            pad_size = 3 * (256 - 128)
            sector_count = (image_data_size + pad_size) // sector_size
    else:
        sector_count = image_data_size // sector_size

    if sector_count == 0:
        raise ValueError("ATR image has no sectors")

    logger.info(
        "ATR header: %d sectors x %d bytes, data size=%d",
        sector_count, sector_size, image_data_size,
    )
    return AtrHeader(
        sector_size=sector_size,
        sector_count=sector_count,
        image_data_size=image_data_size,
    )


def encode_atr_header(sector_size: int, sector_count: int) -> bytes:
    """Encode a 16-byte ATR header for the given geometry."""
    if sector_size == 256 and sector_count > 3:
        image_data_size = 3 * 128 + (sector_count - 3) * 256
    elif sector_size == 256:
        image_data_size = sector_count * 128
    else:
        image_data_size = sector_count * sector_size

    hdr = bytearray(ATR_HEADER_SIZE)
    hdr[0] = 0x96
    hdr[1] = 0x02
    hdr[2] = (image_data_size >> 4) & 0xFF
    hdr[3] = (image_data_size >> 12) & 0xFF
    hdr[4] = sector_size & 0xFF
    hdr[5] = (sector_size >> 8) & 0xFF
    hdr[6] = (image_data_size >> 20) & 0xFF
    return bytes(hdr)


def load_image(path: str | Path) -> AtrImage:
    """Load an ATR disk image from file.

    Normalizes sector storage: all sectors stored at sector_size bytes
    in memory, even though first 3 sectors in DD images are 128 bytes
    in the ATR file.

    Raises ValueError on invalid or corrupt images.
    """
    p = Path(path)
    raw = p.read_bytes()
    if len(raw) < ATR_HEADER_SIZE:
        raise ValueError(f"File too small for ATR header: {len(raw)} bytes")

    header = parse_atr_header(raw[:ATR_HEADER_SIZE])
    file_data = raw[ATR_HEADER_SIZE:]

    # Normalize: read sectors into uniform sector_size blocks
    data = bytearray(header.sector_count * header.sector_size)
    file_pos = 0

    for i in range(header.sector_count):
        # First 3 sectors are always 128 bytes in the ATR file for DD images
        if i < 3 and header.sector_size == 256:
            read_size = 128
        else:
            read_size = header.sector_size

        if file_pos + read_size > len(file_data):
            logger.warning("ATR file truncated at sector %d", i + 1)
            break

        ofs = i * header.sector_size
        data[ofs: ofs + read_size] = file_data[file_pos: file_pos + read_size]
        file_pos += read_size

    img = AtrImage(path=p, header=header, data=data)
    logger.info(
        "Loaded ATR: %d sectors x %d bytes",
        header.sector_count, header.sector_size,
    )
    return img


def encode_image(image: AtrImage) -> bytes:
    """Encode ATR image to bytes (header + sector data).

    Converts normalized in-memory representation back to ATR file format
    where first 3 sectors are always 128 bytes for DD images.
    """
    header_bytes = encode_atr_header(image.sector_size, image.sector_count)
    parts = [header_bytes]

    for i in range(image.sector_count):
        ofs = i * image.sector_size
        if i < 3 and image.sector_size == 256:
            # First 3 sectors: write only 128 bytes
            parts.append(bytes(image.data[ofs: ofs + 128]))
        else:
            parts.append(bytes(image.data[ofs: ofs + image.sector_size]))

    return b"".join(parts)
