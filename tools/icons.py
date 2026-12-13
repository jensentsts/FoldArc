"""Build FoldArc's platform icons from the SVG masters with resvg-py 0.5.0."""
from pathlib import Path
import struct

import resvg_py

assets = Path(__file__).resolve().parents[1] / "assets"
mark = (assets / "mark.svg").read_text(encoding="utf-8")
small = (assets / "mark-small.svg").read_text(encoding="utf-8")
windows = (16, 20, 24, 28, 32, 40, 48, 64, 96, 128, 256)
mac = {
    "icp4": 16, "icp5": 32, "icp6": 64, "ic07": 128, "ic08": 256,
    "ic09": 512, "ic10": 1024, "ic11": 32, "ic12": 64, "ic13": 256, "ic14": 512,
}
images = {
    n: resvg_py.svg_to_bytes(svg_string=small if n <= 32 else mark,
                             width=n, height=n, skip_system_fonts=True)
    for n in set(windows).union(mac.values())
}

index = struct.pack("<HHH", 0, 1, len(windows))
offset = len(index) + len(windows) * 16
for n in windows:
    index += struct.pack("<BBBBHHII", n % 256, n % 256, 0, 0, 1, 32, len(images[n]), offset)
    offset += len(images[n])
(assets / "foldarc.ico").write_bytes(index + b"".join(images[n] for n in windows))

chunks = b"".join(
    tag.encode("ascii") + struct.pack(">I", len(images[n]) + 8) + images[n]
    for tag, n in mac.items()
)
(assets / "foldarc.icns").write_bytes(b"icns" + struct.pack(">I", len(chunks) + 8) + chunks)
(assets / "foldarc.png").write_bytes(images[256])
