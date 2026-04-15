"""Optional ATASCII-to-Unix text conversion.

ATASCII is the Atari 8-bit character encoding. Key mappings for text files:
  0x9B -> newline ('\\n')
  0x7F -> tab ('\\t')

This conversion is intentionally minimal and optional.
Raw extraction remains byte-exact; this module provides a post-processing layer.
"""
from __future__ import annotations


def atascii_to_unix(data: bytes) -> str:
    """Convert ATASCII bytes to Unix text.

    Applies minimal mapping:
      0x9B (ATASCII EOL) -> '\\n'
      0x7F (ATASCII TAB) -> '\\t'

    Other bytes are decoded as Latin-1 (passthrough for 0x00-0xFF).
    """
    out = []
    for b in data:
        if b == 0x9B:
            out.append("\n")
        elif b == 0x7F:
            out.append("\t")
        else:
            out.append(chr(b))
    return "".join(out)
