"""Logical filesystem model for ATR image modification."""
from __future__ import annotations

from dataclasses import dataclass, field

from src.atr import AtrImage
from src.directory import (
    DirEntry,
    VtocInfo,
    parse_directory,
    parse_vtoc,
)


@dataclass
class AtrFsModel:
    """Mutable model of a DOS 2.0/2.5 ATR filesystem.

    The model holds a mutable copy of the image data along with
    parsed metadata (VTOC, directory entries). Operations modify
    the image data in-place through the model.
    """

    image: AtrImage        # mutable image (data is bytearray)
    vtoc: VtocInfo         # VTOC info with mutable bitmap
    entries: list[DirEntry]  # active directory entries


def load_model(image: AtrImage) -> AtrFsModel:
    """Load a mutable filesystem model from an ATR image.

    Creates a deep copy of the image data so modifications
    don't affect the original.
    """
    # Deep copy image data for safe mutation
    img_copy = AtrImage(
        path=image.path,
        header=image.header,
        data=bytearray(image.data),
    )

    vtoc = parse_vtoc(img_copy)
    entries = parse_directory(img_copy, vtoc.max_dir_entries)

    return AtrFsModel(
        image=img_copy,
        vtoc=vtoc,
        entries=entries,
    )
