#!/usr/bin/env bash
# Use the same universal Qt distribution for the Intel and Apple Silicon runners.
set -euo pipefail
root="$RUNNER_TEMP/qt"
python3 -m venv "$RUNNER_TEMP/qt-installer"
"$RUNNER_TEMP/qt-installer/bin/pip" install --disable-pip-version-check -q aqtinstall==3.3.0
"$RUNNER_TEMP/qt-installer/bin/aqt" install-qt mac desktop 6.8.3 clang_64 -O "$root" --archives qtbase qtsvg qttools
prefix="$root/6.8.3/macos"
test -f "$prefix/lib/cmake/Qt6/Qt6Config.cmake"
test -x "$prefix/bin/macdeployqt"
echo "$prefix/bin" >> "$GITHUB_PATH"
echo "CMAKE_PREFIX_PATH=$prefix" >> "$GITHUB_ENV"
