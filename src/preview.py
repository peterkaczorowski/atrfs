"""Preview support: ATASCII text detection and conversion for MC viewer.

This module provides:
- Filename-based always-text rules (*.I, *.MAE, *.INI, etc.)
- Content-based heuristic text detection
- A combined detection function for use by the preview CLI command

Preview is a presentation-only layer. It never modifies archive data.
"""
from __future__ import annotations

import os

# Extensions that are always treated as ATASCII text (case-insensitive).
_ALWAYS_TEXT_EXTENSIONS = frozenset({
    ".i", ".mae", ".ini", ".txt", ".man", ".bat", ".asm",
})

# Full filenames that are always treated as ATASCII text (case-insensitive).
_ALWAYS_TEXT_NAMES = frozenset({
    "config.sys",
    "autorun.sys",
})

# Message shown for binary files in MC viewer.
BINARY_MESSAGE = "Binary file or unsupported text encoding. Press F8 for raw view."

# Bytes considered safe in ATASCII text files.
_TEXT_SAFE_BYTES = frozenset(
    set(range(0x20, 0x7F))  # printable ASCII (space through ~)
    | {0x09}                 # ASCII TAB
    | {0x0A}                 # LF (may appear)
    | {0x0D}                 # CR (may appear)
    | {0x7F}                 # ATASCII TAB
    | {0x9B}                 # ATASCII EOL
)


def is_always_text_filename(filename: str) -> bool:
    """Return True if the filename matches the always-text rules."""
    lower = filename.lower()
    if lower in _ALWAYS_TEXT_NAMES:
        return True
    _, ext = os.path.splitext(lower)
    return ext in _ALWAYS_TEXT_EXTENSIONS


def heuristic_is_text(data: bytes) -> bool:
    """Return True if data looks like ATASCII text based on content analysis.

    Conservative: uncertain content is classified as binary.
    """
    if not data:
        return True

    total = len(data)
    nul_count = 0
    non_text_count = 0

    for b in data:
        if b == 0x00:
            nul_count += 1
        elif b not in _TEXT_SAFE_BYTES:
            non_text_count += 1

    if nul_count > 2 or (total > 0 and nul_count / total > 0.005):
        return False

    if (non_text_count + nul_count) / total > 0.05:
        return False

    return True


def is_probably_atascii_text(data: bytes, filename: str = "") -> bool:
    """Return True if the file is probably ATASCII text."""
    if filename and is_always_text_filename(filename):
        return True
    return heuristic_is_text(data)
