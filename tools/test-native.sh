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
import zipfile
Path('documents').mkdir(exist_ok=True)
with zipfile.ZipFile('documents/report.docx','w') as z:
    z.writestr("word/document.xml",'''<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>
    <w:p><w:r><w:t>FoldArc</w:t></w:r></w:p>
    <w:p><w:r><w:t>文档预览与表格</w:t></w:r></w:p>
    <w:tbl><w:tr><w:tc><w:p><w:r><w:t>名称</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>数量</w:t></w:r></w:p></w:tc></w:tr>
    <w:tr><w:tc><w:p><w:r><w:t>Sample</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>12</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
    </w:body></w:document>''')
PY
python3 "$src/tools/native_metrics.py"
python3 - <<'PY'
from pathlib import Path
import zipfile
for image in ["desktop", "volume", "quick-look", "keyboard", "commands", "caption-compact", "document", "document-page", "plugins", "release-history", "transferred", "menu", "multi-menu", "split", "packed", "dark", "home", "home-dark"]:
    assert Path(image+".png").stat().st_size > 0
with zipfile.ZipFile("sample/example.zip") as z:
    assert z.namelist() == ["example.txt"]
    assert z.read("example.txt") == Path("sample/example.txt").read_bytes()
with zipfile.ZipFile("edited.zip") as z:
    assert sorted(z.namelist()) == ["additional.txt", "example.txt"]
    assert z.read("additional.txt") == b"extra"
    assert z.read("example.txt") == Path("sample/example.txt").read_bytes()
PY

# Confirm that the window controls and tabs share one row in a real desktop session.
if [[ "$(uname)" == Darwin ]]; then
  QT_QPA_PLATFORM=cocoa FOLDARC_VERIFY_FRAME=1 ./foldarc "$PWD/sample"
elif command -v openbox >/dev/null && command -v xvfb-run >/dev/null; then
  QT_QPA_PLATFORM=xcb FOLDARC_VERIFY_FRAME=1 xvfb-run -a -s "-screen 0 1440x900x24" bash -ec '
    openbox --sm-disable >/dev/null 2>&1 &
    wm=$!
    sleep 1
    trap "kill $wm 2>/dev/null || true" EXIT
    ./foldarc "$PWD/sample"'
elif [[ -n "${CI:-}" ]]; then
  echo 'Missing window manager for decoration test' >&2
  exit 1
fi
