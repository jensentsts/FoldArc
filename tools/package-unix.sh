#!/usr/bin/env bash
set -euo pipefail
arch=$1
version=$2
root=$PWD
cd source
test "$(awk -F '"' '/^version = /{print $2; exit}' Cargo.toml)" = "$version"
git rev-parse HEAD
case "$arch" in
    arm64) cpu=aarch64; deb=arm64; apple=arm64 ;;
    x64) cpu=x86_64; deb=amd64; apple=x86_64 ;;
    *) exit 2 ;;
esac
if [[ $(uname -m) != "$cpu" && $(uname -m) != "$apple" ]]; then
    echo "Build on a native $arch runner with Qt 6 Widgets" >&2
    exit 2
fi
case "$(uname)" in
    Darwin)
        os=macOS
        target=$cpu-apple-darwin
        # CMake reads the deployment target during the first configure.
        export MACOSX_DEPLOYMENT_TARGET=14.0
        ;;
    Linux)
        os=linux
        target=$cpu-unknown-linux-gnu
        ;;
    *) exit 2 ;;
esac
cmake -S src/native -B "$root/widgets" -DCMAKE_BUILD_TYPE=Release
cmake --build "$root/widgets" --parallel 2
host=$root/widgets/foldarc-desktop
rustup target add "$target"
cargo build --release --locked -p foldarc --bin foldarc --target "$target"
bin=$PWD/target/$target/release/foldarc
file "$bin"
bash tools/test-native.sh "$bin" "$root/native-test"
mkdir -p "$root/dist" "$root/stage"
dest=$root/dist/FoldArc-Rust-$version-$os-$arch
docs() { cp README.md LICENSE THIRD_PARTY.txt "$1/"; }
verify_licenses() {
    cmp LICENSE "$1/LICENSE"
    cmp THIRD_PARTY.txt "$1/THIRD_PARTY.txt"
}
if [[ $os == linux ]]; then
    pkg=$root/stage/deb
    portable=$root/stage/FoldArc-Rust
    mkdir -p "$pkg/DEBIAN" "$pkg/usr/share/applications" "$pkg/usr/share/doc/foldarc-rust" "$portable"
    install -Dm755 "$bin" "$pkg/usr/bin/foldarc-rust"
    install -Dm755 "$host" "$pkg/usr/bin/foldarc-rust-desktop"
    install -Dm644 src/ui/assets/foldarc.png "$pkg/usr/share/pixmaps/foldarc-rust.png"
    docs "$pkg/usr/share/doc/foldarc-rust"
    cp LICENSE "$pkg/usr/share/doc/foldarc-rust/copyright"
    cat > "$pkg/DEBIAN/control" <<EOF
Package: foldarc-rust
Version: $version
Architecture: $deb
Maintainer: FoldArc contributors <jensentsts@users.noreply.github.com>
Depends: libc6 (>= 2.39), libgcc-s1, xdg-utils, libqt6widgets6t64 | libqt6widgets6, libqt6svg6, libqt6network6t64 | libqt6network6, qt6-qpa-plugins
Recommends: fonts-noto-cjk, qt6-wayland
Description: FoldArc Rust archive manager and native Qt desktop
EOF
    cat > "$pkg/usr/share/applications/foldarc-rust.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=FoldArc Rust
Name[zh_CN]=叠卷 Rust
Exec=foldarc-rust --desktop %F
Icon=foldarc-rust
Terminal=false
Categories=Utility;Archiving;
MimeType=application/zip;application/x-7z-compressed;application/vnd.rar;application/x-tar;application/gzip;application/x-xz;application/zstd;
EOF
    dpkg-deb --root-owner-group --build "$pkg" "$dest.deb"
    test "$(dpkg-deb -f "$dest.deb" Architecture)" = "$deb"
    dpkg-deb -x "$dest.deb" "$root/check"
    cp "$bin" "$portable/foldarc"
    install -m755 "$host" "$portable/foldarc-desktop"
    docs "$portable"
    tar czf "$dest.tar.gz" -C "$root/stage" FoldArc-Rust
    tar xzf "$dest.tar.gz" -C "$root/check"
    exe=$root/check/FoldArc-Rust/foldarc
    cmp "$exe" "$root/check/usr/bin/foldarc-rust"
    cmp "$root/check/FoldArc-Rust/foldarc-desktop" "$root/check/usr/bin/foldarc-rust-desktop"
    verify_licenses "$root/check/FoldArc-Rust"
    verify_licenses "$root/check/usr/share/doc/foldarc-rust"
    cmp LICENSE "$root/check/usr/share/doc/foldarc-rust/copyright"
else
    app="$root/stage/FoldArc Rust.app"
    mac="$app/Contents/MacOS"
    res="$app/Contents/Resources"
    mkdir -p "$mac" "$res"
    docs "$res"
    cp src/ui/assets/foldarc.icns "$res/"
    cp "$bin" "$mac/foldarc"
    xcrun clang -arch "$apple" -mmacosx-version-min="$MACOSX_DEPLOYMENT_TARGET" -fobjc-arc -Os -framework AppKit -framework CoreServices tools/finder.m -o "$mac/FoldArcLauncher"
    python3 - "$app/Contents/Info.plist" "$version" <<'PY'
import os, plistlib, sys
with open(sys.argv[1], "wb") as f:
    plistlib.dump(dict(CFBundleIdentifier="local.foldarc.rust.desktop",
        CFBundleExecutable="FoldArcLauncher", CFBundleName="FoldArc Rust",
        CFBundleIconFile="foldarc.icns", CFBundlePackageType="APPL",
        CFBundleVersion=sys.argv[2], CFBundleShortVersionString=sys.argv[2],
        LSMinimumSystemVersion=os.environ["MACOSX_DEPLOYMENT_TARGET"], NSHighResolutionCapable=True,
        CFBundleDocumentTypes=[dict(CFBundleTypeName="Archive", CFBundleTypeRole="Viewer",
            LSHandlerRank="Alternate", CFBundleTypeExtensions="zip cbz 7z rar tar gz tgz xz zst bz2".split())]), f)
PY
    install -m755 "$host" "$mac/foldarc-desktop"
    macdeployqt "$app" -executable="$mac/foldarc-desktop" -always-overwrite
    plutil -lint "$app/Contents/Info.plist"
    programs=(foldarc FoldArcLauncher foldarc-desktop)
    for program in "${programs[@]}"; do
        tool="$mac/$program"
        test "$(lipo -archs "$tool")" = "$apple"
        minos=$(xcrun vtool -show-build "$tool" | awk '$1 == "minos" {print $2}')
        echo "$program ($apple) minimum macOS $minos"
        if [[ $minos != "$MACOSX_DEPLOYMENT_TARGET" && $minos != "$MACOSX_DEPLOYMENT_TARGET.0" ]]; then
            echo "Deployment target differs from Info.plist for $program" >&2
            exit 1
        fi
    done
    codesign --force --sign - "$mac/foldarc"
    codesign --force --deep --sign - "$app"
    codesign --verify --strict "$app"
    ditto -c -k --norsrc --keepParent "$app" "$dest.zip"
    ditto -x -k "$dest.zip" "$root/unpacked"
    pkgbuild --root "$root/stage" --install-location /Applications --identifier local.foldarc.rust.desktop --version "$version" "$dest.pkg"
    pkgutil --expand-full "$dest.pkg" "$root/check"
    exe="$root/unpacked/FoldArc Rust.app/Contents/MacOS/foldarc"
    for program in "${programs[@]}"; do
        cmp "$root/unpacked/FoldArc Rust.app/Contents/MacOS/$program" \
            "$root/check/Payload/FoldArc Rust.app/Contents/MacOS/$program"
    done
    verify_licenses "$root/unpacked/FoldArc Rust.app/Contents/Resources"
    verify_licenses "$root/check/Payload/FoldArc Rust.app/Contents/Resources"
    codesign --verify --strict "$root/unpacked/FoldArc Rust.app"
fi
cd "$root"
echo FoldArc > sample.txt
"$exe" pack sample.zip sample.txt
"$exe" test sample.zip
unzip -p sample.zip | cmp sample.txt -
