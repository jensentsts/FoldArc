#!/usr/bin/env bash
# Isolated executable pair. The release host never runs in test mode.
set -euo pipefail
src=$(cd "$(dirname "$0")/.." && pwd)
out=$2
mkdir -p "$out/sample/Dir" "$out/profile"
printf 'FoldArc\n' > "$out/sample/example.txt"
cp "$1" "$out/foldarc"
cmake -S "$src/src/native" -B "$out" -DFOLDARC_UI_TEST=ON -DCMAKE_BUILD_TYPE=Release
cmake --build "$out" --parallel 2
cd "$out"
export HOME="$PWD/profile" XDG_CONFIG_HOME="$PWD/profile" QT_QPA_PLATFORM=offscreen
python3 - <<'PY'
from pathlib import Path
import subprocess, zipfile
subprocess.run(["./foldarc", str(Path("sample").resolve())], check=True, timeout=25)
for image in ["desktop", "menu", "multi-menu", "split", "packed"]:
    assert Path(image+".png").stat().st_size > 0
with zipfile.ZipFile("sample/example.zip") as z:
    assert z.namelist() == ["example.txt"]
    assert z.read("example.txt") == Path("sample/example.txt").read_bytes()
PY
