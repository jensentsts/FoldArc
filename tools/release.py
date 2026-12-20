"""Build local release archives from the project root. No signing or publishing."""
import json, os, plistlib, subprocess, sys, tarfile, zipfile
from pathlib import Path

ROOT=Path(__file__).resolve().parents[1]
os.chdir(ROOT)
VER='1.7.1'
OUT=ROOT.parent/'releases'
BUILD=ROOT.parent/'build-foldarc'
def native_target():
    if sys.platform == "win32":
        return "windows-amd64"
    if sys.platform not in ("linux", "darwin"):
        raise RuntimeError("Unsupported release platform")
    machine = os.uname().machine
    arch = {"aarch64": "arm64", "arm64": "arm64", "x86_64": "amd64"}[machine]
    return sys.platform + "-" + arch


BASE='FoldArc-'+VER
def build(platform):
    system,arch=platform.split('-')
    dest=BUILD/platform
    dest.mkdir(parents=True,exist_ok=True)
    if system != 'windows':
        subprocess.run(['cmake','-S','src/native','-B',dest,'-DCMAKE_BUILD_TYPE=Release'],check=True)
        subprocess.run(['cmake','--build',dest,'--parallel','2'],check=True)
    filename='FoldArc.exe' if system=='windows' else 'foldarc'
    params='-s -w'+(' -H=windowsgui' if system=='windows' else '')
    env=dict(os.environ,GOOS=system,GOARCH=arch,CGO_ENABLED='0',GOMAXPROCS='5')
    subprocess.run(['go','build','-trimpath','-buildvcs=false','-ldflags',params,'-o',dest/filename,'./src/foldarc'],check=True,env=env)
    if system=='windows':
        subprocess.run(['mt.exe','-nologo','-manifest','src/windows/shell/FoldArc.manifest',f'-outputresource:{dest/filename};#1'],check=True)
        # The unpackaged EXE must also start before Explorer registration.
        subprocess.run([str(dest/filename),'--help'],check=True,stdout=subprocess.DEVNULL,timeout=15)
    print(platform, (dest/filename).stat().st_size,flush=True)

def license_text():
    """Collect notices for all targets. Keep the source and binary distributions in sync."""
    parts = [
        "FoldArc | Third-party software\n"
        "FoldArc is an independent project. Thanks to the Core UI contributors for\n"
        "the Windows desktop framework, and to the authors of the components below.\n"
        "Windows builds include Core UI. macOS and Linux use Qt 6 Widgets (https://www.qt.io/).\n"
        "The original licenses of third-party code remain in effect.\n"
    ]

    def include(name, body):
        body = "\n".join(line.rstrip() for line in body.splitlines())
        parts.append(name + "\n" + "-" * 65 + "\n" + body.strip("\n") + "\n")

    def read(path):
        return path.read_text(encoding="utf-8")

    ui = ROOT.parent / "core-ui"
    qjs = Path(os.environ.get("QUICKJS_DIR", ROOT.parent / "build-release/_deps/quickjs-src"))
    luna = ui / "third_party/lunasvg"
    pluto = luna / "plutovg"
    include("Inno Setup | https://jrsoftware.org/\n"
            "Simplified Chinese installer translation by Zhenghan Yang (Kira)\n"
            "https://github.com/jrsoftware/issrc/blob/dc47b555e51186bc4652ca88bbba6dfc04435b43/Files/Languages/ChineseSimplified.isl",
            read(ROOT / "tools/INNO-LICENSE.txt"))
    include("Core UI 1.9.0 | https://github.com/ghboke/core-ui/tree/v1.9.0", read(ui / "LICENSE"))
    include("QuickJS-NG v0.14.0 | https://github.com/quickjs-ng/quickjs", read(qjs / "LICENSE"))
    include("LunaSVG | https://github.com/sammycage/lunasvg", read(luna / "LICENSE"))
    include("PlutoVG | https://github.com/sammycage/plutovg", read(pluto / "LICENSE"))
    include("FreeType code in PlutoVG",
            "Portions of this software are copyright © 1996-2020 The FreeType Project\n"
            "(www.freetype.org). All rights reserved.\n\n" + read(pluto / "source/FTL.TXT").replace("�", "©"))
    stb = read(pluto / "source/plutovg-stb-image.h")
    mit = stb[stb.index("ALTERNATIVE A - MIT License"):stb.index("ALTERNATIVE B - Public Domain")]
    include("stb_image, stb_image_write, stb_truetype in PlutoVG", mit.rstrip("\n- "))

    def go(*args):
        return subprocess.check_output(["go", *args], encoding="utf-8").strip()

    include("Go | https://go.dev", read(Path(go("env", "GOROOT")) / "LICENSE"))
    modules = json.loads(go("mod", "edit", "-json"))["Require"]
    for module in sorted(modules, key=lambda m: m["Path"]):
        path, version = module["Path"], module["Version"]
        directory = go("list", "-m", "-f", "{{.Dir}}", path)
        if not directory:
            raise RuntimeError(f"Missing {path} module. Run go mod download first.")
        root = Path(directory)
        main = next((root / f for f in ("LICENSE", "LICENSE.txt", "LICENSE.md", "COPYING")
                     if (root / f).is_file()), None)
        if not main:
            raise RuntimeError(f"Missing license for {path}")
        label = f"{path} {version}"
        body = read(main)
        if path == "github.com/hashicorp/golang-lru/v2":
            body = (
                "The unmodified MPL-2.0 source for this library is available at\n"
                f"https://github.com/hashicorp/golang-lru/tree/{version}\n"
                f"https://proxy.golang.org/{path}/@v/{version}.zip\n\n" + body
            )
        include(label, body)
        for extra in ("NOTICE", "NOTICE.txt", "simplelru/LICENSE_list", "flate/LICENSE",
                      "internal/snapref/LICENSE", "zstd/internal/xxhash/LICENSE.txt"):
            if (root / extra).is_file():
                include(f"{label} / {extra}", read(root / extra))
    include("Pinyin lookup data | pypinyin 0.55.0 and pinyin-data", read(ROOT / "src/phonetic/NOTICE.txt"))
    return "\n".join(parts).encode("utf-8")


def write_notices():
    content = license_text()
    destination = ROOT / "THIRD_PARTY.txt"
    if not destination.is_file() or content != destination.read_bytes():
        destination.write_bytes(content)
    return content


def zipfile_with_mode(z,filename,data,mode=0o644):
    item=zipfile.ZipInfo(filename)
    item.create_system=3
    item.external_attr=(0o100000|mode)<<16
    z.writestr(item,data,compress_type=zipfile.ZIP_DEFLATED,compresslevel=9)
def debian(package_path, arch, binary, notices):
    """Portable ar writer so a Windows build also produces Debian packages."""
    import io
    desktop = """[Desktop Entry]
Type=Application
Name=FoldArc
Name[zh_CN]=叠卷
GenericName=Archive Manager
Exec=foldarc %f
Icon=foldarc
Terminal=false
Categories=Utility;Archiving;
MimeType=application/zip;application/x-7z-compressed;application/vnd.rar;application/x-rar;application/x-tar;application/gzip;application/x-compressed-tar;application/x-bzip;application/x-bzip-compressed-tar;application/x-xz;application/x-xz-compressed-tar;application/zstd;application/x-zstd-compressed-tar;application/x-lzma;application/x-lz4;application/x-cpio;application/vnd.comicbook+zip;application/vnd.comicbook-rar;
"""
    files = [
        ('usr/bin/foldarc', binary.read_bytes(), 0o755),
        ('usr/bin/foldarc-desktop', binary.with_name('foldarc-desktop').read_bytes(), 0o755),
        ('usr/share/applications/foldarc.desktop', desktop.encode(), 0o644),
        ('usr/share/pixmaps/foldarc.png', (ROOT/'src/ui/assets/foldarc.png').read_bytes(), 0o644),
        ('usr/share/icons/hicolor/scalable/apps/foldarc.svg', (ROOT/'src/ui/assets/mark.svg').read_bytes(), 0o644),
        ('usr/share/doc/foldarc/copyright', (ROOT/'LICENSE').read_bytes()+b'\n'+notices, 0o644),
        ('usr/share/doc/foldarc/README.md', (ROOT/'README.md').read_bytes(), 0o644),
        ('usr/share/doc/foldarc/CHANGELOG.md', (ROOT/'CHANGELOG.md').read_bytes(), 0o644),
    ]
    control = f"""Package: foldarc
Version: {VER}
Section: utils
Priority: optional
Architecture: {arch}
Maintainer: FoldArc contributors <jensentsts@users.noreply.github.com>
Homepage: https://github.com/jensentsts/FoldArc
Installed-Size: {sum((len(data)+1023)//1024 for _,data,_ in files)}
Depends: libc6 (>= 2.39), libqt6widgets6t64 | libqt6widgets6, libqt6svg6, libqt6network6t64 | libqt6network6, qt6-qpa-plugins
Recommends: fonts-noto-cjk, qt6-wayland, xdg-utils, zenity | kdialog, wl-clipboard | xclip
Description: Local archive manager and image viewer
 Browse, edit, create and extract archives. Includes a native Qt desktop.
"""
    def payload(entries):
        buf=io.BytesIO()
        with tarfile.open(fileobj=buf, mode="w:gz", compresslevel=9, format=tarfile.GNU_FORMAT) as t:
            for name, data, mode in entries:
                f=tarfile.TarInfo('./'+name)
                f.size=len(data)
                f.mode=mode
                f.uname=f.gname="root"
                t.addfile(f, io.BytesIO(data))
        return buf.getvalue()
    with package_path.open('wb') as out:
        out.write(b"!<arch>\n")
        for name, data in [('debian-binary',b'2.0\n'), ('control.tar.gz',payload([('control',control.encode(),0o644)])), ('data.tar.gz',payload(files))]:
            header=f"{name:<16}{0:<12}{0:<6}{0:<6}{'100644':<8}{len(data):<10}`\n".encode('ascii')
            assert len(header)==60
            out.write(header+data)
            if len(data)%2:
                out.write(b'\n')

def package(platform,notices):
    tag=BASE+'-'+platform.replace('darwin','macOS').replace('amd64','x64')
    d=BUILD/platform
    (d/'THIRD_PARTY.txt').write_bytes(notices)
    if platform.startswith('linux'):
        debian(OUT/(tag+'.deb'),platform.split('-')[1],d/'foldarc',notices)
        with tarfile.open(OUT/(tag+'.tar.gz'),'w:gz',compresslevel=9) as tar:
            for f in [d/'foldarc',d/'foldarc-desktop',ROOT/'README.md',ROOT/'CHANGELOG.md',ROOT/'LICENSE',d/'THIRD_PARTY.txt',ROOT/'src/ui/assets/foldarc.png',ROOT/'src/ui/assets/mark.svg']:
                info=tar.gettarinfo(str(f),arcname='FoldArc/'+f.name)
                info.mode=0o755 if f.name in ('foldarc','foldarc-desktop') else 0o644
                info.uid=info.gid=0
                info.uname=info.gname=''
                with f.open('rb') as s: tar.addfile(info,s)
        return
    with zipfile.ZipFile(OUT/(tag+'.zip'),'w',compression=zipfile.ZIP_DEFLATED,compresslevel=9) as z:
        if platform.startswith('windows'):
            ui=Path(os.environ.get('CORE_UI_DLL',ROOT.parent/'build-staticcrt/core-ui.dll'))
            z.write(d/'FoldArc.exe','FoldArc/FoldArc.exe')
            z.write(ui,'FoldArc/core-ui.dll')
            for component in (f'FoldArcShell-{VER}.dll', f'FoldArcShell-{VER}.exe', f'FoldArcShell-{VER}.msix'):
                z.write(d/component,'FoldArc/'+component)
            prefix='FoldArc/'
        else:
            app='FoldArc.app/Contents/'
            plist=dict(CFBundleDisplayName='叠卷',CFBundleExecutable='foldarc',CFBundleName='FoldArc',
                       CFBundleIdentifier='local.foldarc.desktop',CFBundleShortVersionString=VER,
                       CFBundleVersion=VER,CFBundlePackageType='APPL',CFBundleIconFile='foldarc.icns',
                       LSMinimumSystemVersion='14.0',NSHighResolutionCapable=True,
                       CFBundleDocumentTypes=[dict(CFBundleTypeName="Archive",CFBundleTypeRole="Viewer",
                            LSHandlerRank="Alternate",CFBundleTypeExtensions="zip zipx 7z rar tar gz tgz gzip bz2 bzip2 tbz tbz2 xz txz lzma tlz zst zstd tzst lz4 tlz4 br tbr zlib sz cpio cbz cbr cb7 cbt".split())])
            zipfile_with_mode(z,app+'Info.plist',plistlib.dumps(plist))
            zipfile_with_mode(z,app+'MacOS/foldarc',(d/'foldarc').read_bytes(),0o755)
            zipfile_with_mode(z,app+'MacOS/foldarc-desktop',(d/'foldarc-desktop').read_bytes(),0o755)
            zipfile_with_mode(z,app+'Resources/foldarc.icns',(ROOT/'src/ui/assets/foldarc.icns').read_bytes())
            prefix=''
        z.write(ROOT/'LICENSE',prefix+'LICENSE')
        z.write(ROOT/'README.md',prefix+'README.md')
        z.write(ROOT/'CHANGELOG.md',prefix+'CHANGELOG.md')
        z.write(d/'THIRD_PARTY.txt',prefix+'THIRD_PARTY.txt')

def source():
    # Include only build inputs, project documents and assets.
    patterns = (
        "LICENSE", "THIRD_PARTY.txt", "README.md", "CHANGELOG.md", "RELEASE.md", ".gitignore", ".gitattributes",
        "notices.go", "src/**/*.go", "src/plugins/*.json", "src/foldarc/testdata/*.json",
        "src/platform/*.json", "src/platform/*.md", "src/platform/android/*.java", "src/platform/apple/*.swift", "src/platform/harmony/*.ets", "docs/examples/*.json", "docs/examples/*.faplug", "docs/examples/hex-preview/*.wat", "docs/examples/hex-preview/*.json", "docs/*.svg", "go.mod", "go.sum", "src/foldarc/*.syso", "src/ui/*.uix", "src/ui/*.uix.in", "src/ui/*.json", "src/ui/*.html", "build.ps1",
        "src/phonetic/han.bin", "src/phonetic/NOTICE.txt", "src/phonetic/generate.py", "src/phonetic/queries.json",
        "src/windows/*.cmake", "src/windows/*.cpp", "src/windows/*.h", "src/windows/*.patch", "src/macos/*.m", "CONTRIBUTING.md", "SECURITY.md",
        "src/native/*", "src/macos/*", "src/windows/shell/*", "tools/*.sh", "tools/*.iss", "tools/*.isl", "tools/INNO-LICENSE.txt", "tools/*.py", "tools/**/*.go", "tools/*.yml", "src/ui/assets/*.png", "src/ui/assets/*.ico", "src/ui/assets/*.icns",
        "src/ui/assets/*.json", "src/ui/assets/*.svg", "docs/*.md", "docs/*.png", ".github/workflows/*.yml",
    )
    files = {f for pattern in patterns for f in ROOT.glob(pattern) if f.is_file() and not f.is_symlink()}
    with zipfile.ZipFile(OUT / (BASE + "-source.zip"), "w", compression=zipfile.ZIP_DEFLATED,
                         compresslevel=9) as archive:
        for path in sorted(files):
            archive.write(path, "FoldArc/" + path.relative_to(ROOT).as_posix())


if __name__ == "__main__":
    if "--notices-only" in sys.argv:
        write_notices()
        sys.exit(0)
    if "--package-only" not in sys.argv:
        build(native_target())
    if "--build-only" not in sys.argv:
        OUT.mkdir(exist_ok=True)
        # Only the Windows build has the private Core UI and QuickJS sources.
        notices = write_notices() if sys.platform == 'win32' else (ROOT/'THIRD_PARTY.txt').read_bytes()
        package(native_target(), notices)
        source()
