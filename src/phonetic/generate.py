"""Regenerate han.bin only when updating the dictionary (pypinyin 0.55.0).

Both desktop builds read this compact, offline table directly. No Python or
dictionary package is needed to build or run FoldArc. See NOTICE.txt.
"""
from pathlib import Path
from struct import pack

from pypinyin.contrib.tone_convert import to_normal
from pypinyin.pinyin_dict import pinyin_dict

# u16 little-endian offsets from the start of the syllable pool. Offset zero
# is unknown. Each syllable is ASCII, NUL terminated, with ü written as v.
pool = bytearray(b"\0")
offsets = {"": 0}
index = bytearray()
for code in range(0x3400, 0xA000):
    sound = to_normal(pinyin_dict.get(code, "").split(",")[0]).replace("ü", "v")
    if sound not in offsets:
        assert sound.isascii() and sound.isalpha()
        offsets[sound] = len(pool)
        pool.extend(sound.encode("ascii") + b"\0")
    index.extend(pack("<H", offsets[sound]))
Path(__file__).with_name("han.bin").write_bytes(index + pool)
