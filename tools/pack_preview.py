"""Build an API 2 FoldArc plugin from manifest.json and preview.wasm (or WAT)."""
import argparse
import pathlib
import subprocess
import tempfile
import zipfile

p = argparse.ArgumentParser()
p.add_argument("folder", type=pathlib.Path)
p.add_argument("package", type=pathlib.Path)
p.add_argument("--wat2wasm", default="wat2wasm")
args = p.parse_args()
with tempfile.TemporaryDirectory() as tmp:
    wasm = args.folder / "preview.wasm"
    if not wasm.is_file():
        wasm = pathlib.Path(tmp) / "preview.wasm"
        subprocess.run([args.wat2wasm, args.folder / "preview.wat", "-o", wasm], check=True)
    with zipfile.ZipFile(args.package, "w") as z:
        for src in (args.folder / "manifest.json", wasm):
            z.writestr(zipfile.ZipInfo(src.name), src.read_bytes(), compress_type=zipfile.ZIP_DEFLATED)
