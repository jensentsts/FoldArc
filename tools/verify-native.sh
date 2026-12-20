#!/usr/bin/env bash
set -euo pipefail
artifacts="$RUNNER_TEMP/native-test"
if [[ -f go.mod ]]; then
    backend=./foldarc
else
    backend=target/debug/foldarc
fi
if [[ "$GITHUB_REF_NAME" != qa/desktop-* ]]; then
    exec bash tools/test-native.sh "$backend" "$artifacts"
fi
case "$(uname -m)" in
  arm64|aarch64) arch=arm64 ;;
  x86_64) arch=x64 ;;
  *) exit 2 ;;
esac
if [[ -f go.mod ]]; then
    version=$(python3 -c "import tools.release as rel; print(rel.VER)")
    bash tools/package-unix.sh "$arch" "$version"
else
    version=$(awk -F '"' '/^version = /{print $2; exit}' rust/app/Cargo.toml)
    work=$(mktemp -d "$RUNNER_TEMP/package.XXXXXX")
    ln -s "$PWD" "$work/source"
    cd "$work"
    bash source/tools/package-unix.sh "$arch" "$version" || {
        if [[ -d native-test ]]; then cp -R native-test "$artifacts"; fi
        exit 1
    }
    cp -R native-test "$artifacts"
fi
python3 - "$artifacts" <<'PY'
import json
from pathlib import Path
import sys
suffixes = (".pkg", ".zip") if sys.platform == "darwin" else (".deb", ".tar.gz")
sizes = {}
for suffix in suffixes:
    file, = Path("dist").glob("*"+suffix)
    assert file.stat().st_size
    sizes[file.name] = file.stat().st_size
print("Verified archives", sizes)
out = Path(sys.argv[1]) / "metrics.json"
stats = json.loads(out.read_text())
stats.update(build="release backend + instrumented desktop smoke host", packages=sizes)
out.write_text(json.dumps(stats, indent=2)+"\n")
PY
