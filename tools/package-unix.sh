#!/usr/bin/env bash
set -euo pipefail
VERSION=$2
python3 tools/release.py
bash tools/test-native.sh "../build-foldarc/$(go env GOOS)-$(go env GOARCH)/foldarc" "$RUNNER_TEMP/native-test"
mkdir dist
arch="$1"
if [[ "$RUNNER_OS" == macOS ]]; then
  cp "../releases/FoldArc-$VERSION-macOS-$arch.zip" dist/
  file="FoldArc-$VERSION-macOS-$arch"
  mkdir -p "$arch/root"
  ditto -x -k "dist/$file.zip" "$arch/unpacked"
  cp -R "$arch/unpacked/FoldArc.app" "$arch/root/"
  app="$arch/root/FoldArc.app"
  cp "$arch/unpacked/"{README.md,CHANGELOG.md,LICENSE,THIRD_PARTY.txt} "$app/Contents/Resources/"
  chmod +x "$app/Contents/MacOS/foldarc"
  cpu="$arch"
  if [[ "$arch" == x64 ]]; then cpu=x86_64; fi
  xcrun clang -arch "$cpu" -mmacosx-version-min=14.0 -fobjc-arc -Os -framework AppKit -framework CoreServices src/macos/finder.m -o "$app/Contents/MacOS/FoldArcLauncher"
  plutil -replace CFBundleExecutable -string FoldArcLauncher "$app/Contents/Info.plist"
  codesign --force --sign - "$app/Contents/MacOS/foldarc"
  macdeployqt "$app" -executable="$app/Contents/MacOS/foldarc-desktop" -always-overwrite
  codesign --force --deep --sign - "$app"
  codesign --verify --strict "$app"
  mkdir -p dist/finder
  ditto -c -k --norsrc --keepParent "$app" "dist/finder/$file.zip"
  test -x "$app/Contents/MacOS/FoldArcLauncher"
  pkgbuild --root "$arch/root" --install-location /Applications --identifier local.foldarc.desktop --version "$VERSION" "dist/$file.pkg"
  pkgutil --expand-full "dist/$file.pkg" "$arch/check"
  test -x "$arch/check/Payload/FoldArc.app/Contents/MacOS/foldarc"
  test -s "$arch/check/Payload/FoldArc.app/Contents/Resources/THIRD_PARTY.txt"
  cmp LICENSE "$arch/check/Payload/FoldArc.app/Contents/Resources/LICENSE"
  unzip -p "dist/finder/$file.zip" FoldArc.app/Contents/Resources/LICENSE | cmp LICENSE -
  mv "dist/finder/$file.zip" "dist/$file.zip"
else
  cp "../releases/FoldArc-$VERSION-linux-$arch".{deb,tar.gz} dist/
  dpkg-deb -x "dist/FoldArc-$VERSION-linux-$arch.deb" check
  tar xzf "dist/FoldArc-$VERSION-linux-$arch.tar.gz"
  cmp FoldArc/foldarc-desktop check/usr/bin/foldarc-desktop
  test -x FoldArc/foldarc-desktop
  cmp LICENSE FoldArc/LICENSE
  cmp -n "$(wc -c < LICENSE)" LICENSE check/usr/share/doc/foldarc/copyright
fi
