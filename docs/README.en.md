# <img src="../src/ui/assets/mark-small.svg" width="40" height="40" align="absmiddle" alt=""> FoldArc

[![Release](https://img.shields.io/github/v/release/jensentsts/FoldArc?color=007f70&style=flat-square)](https://github.com/jensentsts/FoldArc/releases/latest) [![License](https://img.shields.io/github/license/jensentsts/FoldArc?color=397adc&style=flat-square)](https://github.com/jensentsts/FoldArc/blob/main/LICENSE) [![Stars](https://img.shields.io/github/stars/jensentsts/FoldArc?color=e3a008&logo=github&style=flat-square)](https://github.com/jensentsts/FoldArc/stargazers) [![Downloads](https://img.shields.io/github/downloads/jensentsts/FoldArc/total?color=8455ce&style=flat-square)](https://github.com/jensentsts/FoldArc/releases) [![Build](https://img.shields.io/github/actions/workflow/status/jensentsts/FoldArc/preview.yml?branch=main&label=build&style=flat-square)](https://github.com/jensentsts/FoldArc/actions/workflows/preview.yml) [![Windows UI · Core UI v1.9.0](https://img.shields.io/badge/Windows%20UI-Core%20UI%20v1.9.0-2563eb?style=flat-square)](https://github.com/ghboke/core-ui/tree/v1.9.0)

[简体中文](../README.md)　·　**English**　·　[日本語](README.ja.md)

**Browse an archive like a folder.** Open a 7Z inside a ZIP, flip through a PDF and drag out just the drawing you need. FoldArc processes your files locally.

**Clean up temporary copies.** Save and close your document in its editor. FoldArc checks for saved changes and files still in use. Depending on the format, you can update the archive, save a new one or keep the working copy. Once transfers finish, use **Settings → Privacy** to clear temporary albums and staged files. Your original archive and the files you pasted stay in place.

**Find the largest folder.** Select an archive and choose [Usage](archive-usage.png) in the preview pane. The percentages reflect unpacked sizes and update as you open each folder.

The native Windows interface uses [Core UI](https://github.com/ghboke/core-ui) by Guohe (果核). On macOS and Linux, the interface runs locally in your browser.

**[File workspace](guide.zh-CN.md#文件工作台)** · Choose **File workspace** in the title bar to use folders and plugins even when no archive is open. Open several archives with `Ctrl+O` and start a draft with `Ctrl+N`. Use the folder button beside the directory tree to keep local folders alongside archives. Press `Ctrl+L` and enter an archive path to open it. The New panel creates text files and blank Word, Excel and PowerPoint documents. Existing archives open read-only. Unlock a supported archive to edit it and press `Ctrl+S` to save. When you lock an edited archive, you can save your changes, discard them or cancel. A draft can stay locked in memory until you exit.

**From old archives to a new delivery.** Send selected files from an archive to the file shelf, add local documents and a screenshot, then pack the selection. Smart mode links ordinary local files and copies temporary items. Choose Always copy before removing the originals. Clipboard history is opt-in on Windows and stored unencrypted. [Plugin development](plugins.zh-CN.md) · [Example manifest](examples/review-shelf.json)

**Version history** · Open **Settings → About** and choose a version for offline release notes in English, Chinese or Japanese. [Full changelog in Chinese](../CHANGELOG.md)

## Download 1.6.3

| Platform | CPU | Installer | Portable |
| --- | --- | --- | --- |
| Windows 10 / 11 | x64 | [SETUP.EXE](https://github.com/jensentsts/FoldArc/releases/download/v1.6.3/FoldArc-1.6.3-windows-x64-setup.exe) | [ZIP](https://github.com/jensentsts/FoldArc/releases/download/v1.6.3/FoldArc-1.6.3-windows-x64.zip) |
| macOS | Apple Silicon | [PKG](https://github.com/jensentsts/FoldArc/releases/download/v1.6.3/FoldArc-1.6.3-macOS-arm64.pkg) | [ZIP](https://github.com/jensentsts/FoldArc/releases/download/v1.6.3/FoldArc-1.6.3-macOS-arm64.zip) |
| macOS | Intel | [PKG](https://github.com/jensentsts/FoldArc/releases/download/v1.6.3/FoldArc-1.6.3-macOS-x64.pkg) | [ZIP](https://github.com/jensentsts/FoldArc/releases/download/v1.6.3/FoldArc-1.6.3-macOS-x64.zip) |
| Debian / Ubuntu | x64 | [DEB](https://github.com/jensentsts/FoldArc/releases/download/v1.6.3/FoldArc-1.6.3-linux-x64.deb) | [TAR.GZ](https://github.com/jensentsts/FoldArc/releases/download/v1.6.3/FoldArc-1.6.3-linux-x64.tar.gz) |
| Debian / Ubuntu | ARM64 | [DEB](https://github.com/jensentsts/FoldArc/releases/download/v1.6.3/FoldArc-1.6.3-linux-arm64.deb) | [TAR.GZ](https://github.com/jensentsts/FoldArc/releases/download/v1.6.3/FoldArc-1.6.3-linux-arm64.tar.gz) |

- **Windows 10 (1709+) and 11** · The installer offers Simplified Chinese, English and Japanese on every run, with the Windows display language preselected when available. The uninstaller uses the chosen language. Run the per-user installer or unpack the entire ZIP and keep `core-ui.dll` and all three versioned `FoldArcShell-*` files next to `FoldArc.exe`. The native window supports dragging multiple files and folders into Explorer.
- **macOS** · Pick Apple Silicon or Intel. The PKG installs to Applications. For the ZIP, unpack and launch `FoldArc.app`. The command-line tool lives in `FoldArc.app/Contents/MacOS/foldarc`.
- **Linux** · On Debian or Ubuntu run `sudo apt install ./FoldArc-1.6.3-linux-x64.deb` with the file for your CPU. Otherwise unpack the TAR.GZ and run `./FoldArc/foldarc`. The desktop interface uses a browser, `xdg-open` and either `zenity` or `kdialog`. File copy requires `wl-copy` on Wayland or `xclip` on X11.

The Windows installer is unsigned. The macOS package has no Developer ID signature or Apple notarization. Your system may warn you or block startup.

On macOS and Linux the interface runs in your browser at a random local port on `127.0.0.1`. Files stay on your computer. Keep the session URL private and use **Quit** to review edits before closing. Closing the tab can only trigger the browser’s standard warning. The service exits after about four minutes of inactivity.

## Getting started

![Where to select English on first launch](language.png)

Select the gear → first tab (外观) → **English**, then restart FoldArc. You can also choose a light or dark theme or follow the system. Theme changes fade smoothly unless you prefer reduced motion.

### Address bar

Select a folder to go back to it. The ellipsis and down arrow reveal all parent folders. Click the current folder or the blank space in the address bar to edit. Press `Enter` to navigate or `Esc` to cancel. The copy button saves the full location, such as `D:\books.zip!/2026/images.7z!/covers`. Paste it back into FoldArc to revisit nested archives. Each encrypted level prompts separately.

Windows shortcuts include `Ctrl+L`, `Alt+D` or `F4` to edit and `Ctrl+Shift+C` to copy. Browser shortcuts may take precedence on macOS and Linux.

### File manager and nested archives

Select **File manager** at the bottom right of Home to browse local folders. Double-click an archive to enter it, including one inside another archive. At the root, `..` returns to the parent archive or the containing folder and selects the archive you just left. You can start or finish a drag selection on `..`. Only files and folders are selected.

Passwords apply to one level. Choose **Use parent password** to reuse it, or cancel to stay in the parent. You can open up to 16 nested levels. Temporary copies may contain plaintext and are limited to 64 GiB in total. FoldArc removes them when you leave that level, cancel or quit normally. Edits inside a nested archive can only be saved as a separate **unencrypted ZIP**.

### Preview and temporary files

Drag the divider to resize the preview. Use the expand icon to fill the file area and `Esc` to restore your layout. Zoom images with the wheel, drag to pan or choose Fit or 1∶1. For audio and video up to 96 MiB, use Space to play or pause, drag the timeline to seek and adjust volume or mute. Codec support depends on the system or browser.

In **Settings → Privacy**, choose a folder for temporary extraction. FoldArc creates `FoldArc-Temp` there for new tasks, including nested archives, editing, transfers and albums. It can contain decrypted files. Changing this setting leaves current files and normal extraction destinations in place. The eye icon reveals a password until you hide it, switch windows or retry.

### Shortcuts

| Action | How |
| --- | --- |
| Open / create / search | `Ctrl+O` / `Ctrl+N` / `Ctrl+F` |
| Browse | Double-click a folder or click a tree node. Use the mouse side buttons for back and forward. |
| Adjust the panes | Drag either divider. Double-click to reset. Toggle preview with `Alt+P`. |
| Select | Check items, drag a rectangle or use Shift and Ctrl. Select all with `Ctrl+A`, invert with `Ctrl+I`. |
| Copy | `Ctrl+C` copies files to the system clipboard. Paste into a file manager. On Windows, `Ctrl+V` adds files to the archive after confirmation. |
| View images | Icon views show thumbnails. Choose a double-click action in **Settings → Images** or use the context menu. The preview shows modification time. |
| Smart extract | Extract next to the archive. A single file or top-level folder stands alone. Multiple roots go into a new folder named after the archive. Existing files are preserved. |

Double-click an HTML file to open a local site in the default browser. Keep the archive open to load bundled stylesheets, scripts, fonts and images. Selecting a page previews its text without running scripts. SVG and SVGZ previews support text, gradients and reusable shapes.

By default, double-clicking a document or image opens it in the associated app. Files without an association use the system chooser. Right-click a photo to use the built-in gallery. Scroll with the wheel and zoom with `Ctrl+wheel`. Drag a header to reorder it, drag its edge to resize it, or right-click to choose columns. Switch between details, list and two icon sizes.

Windows renders PDF pages with the system reader. Other platforms can use Poppler. FoldArc includes simplified views for PPTX, XLSX, VSDX, ASCII DXF, KiCad and Gerber. Layers, annotations and layout may be incomplete. For full detail, use the original application. LibreOffice and KiCad converters are optional, disabled by default and installed separately.

![File list and PDF preview](foldarc-light.png)

## Volumes, images and file associations

- In **New archive**, choose **Volume size** or enter a whole number of MiB. Keep all parts together and open `.001`. Use up to 999,999 consecutive parts. For traditional split ZIP, choose **.z01 · .zip** and open any part, including the final ZIP. Creation uses temporary disk space for a full ZIP. Save edits to split archives as a new ZIP.
- Browse ISO 9660 and Joliet, AR (including DEB) and newc / crc CPIO. Choose **Mount ISO** for a single image or `.iso.001`. FoldArc joins the parts temporarily and deletes the copy when you eject it in the app. You can also mount UDF, then **Eject ISO** when finished. Linux requires UDisks 2.
- Open **Settings → Archives → Set as default**. On Windows, select FoldArc and confirm the formats in Default Apps. Document and photo associations stay unchanged.
- To go up, double-click the first entry. Right-click the preview or full-size image for copy and extract actions. File menus show the associated app name and icon when available. Confirmation dialogs keep the folder and preview visible.

## Create and open

- Create LZMA2 7z, RAR5 and ISO 9660 with Joliet. The built-in RAR writer stores files without compression. **Compress · RAR CLI** uses a separately installed RAR command-line tool. Joliet names allow 64 UTF-16 units, with no semicolons or trailing dots.
- ZIP reading includes Deflate64, LZMA and PPMd. Some encrypted or proprietary combinations remain unsupported.
- On Windows, save your archive edits and exit FoldArc before upgrading. Leave Explorer running and install over the old version. Starting with 1.4.1, setup leaves existing menu registrations alone. New installs start with the menu off. Under **Settings → Archives → File Explorer**, enable, repair or remove each menu independently. The **Windows 11 menu** can appear at the top level or under **App extensions**. Choose its placement in **Customize menu** where available. If Windows declines the unsigned identity package, enable the **Classic menu** and use **Show more options** or `Shift+F10`.
- **Compress to ZIP**, **Compress to 7z** and **Compress to separate ZIPs** start immediately. Short jobs skip the window. Success closes only that task. Errors and cancellations leave the window open. **More compression options…** puts your selection into **New archive** and waits for you to choose settings and start. You can also open, extract, test and mount supported archives from Explorer.
- Double-click an archived `.exe` or `.msi` in the native Windows app. **Extract and run** keeps the whole archive in a new folder next to the source and launches the selected program after confirmation. Run only programs you trust.

## Editing an archive

Add files or folders, rename (`F2`), replace or delete (`Delete`) from the toolbar or context menu. Review the change before updating the original, saving a copy or cancelling. FoldArc writes a temporary archive and checks its directory before replacement. Leave enough free space and save a separate copy for important data.

| Format | Available actions |
| --- | --- |
| Plain ZIP, CBZ, TAR, TAR.GZ, TAR.XZ, TAR.ZST, TAR.LZ4, TAR.BR, TAR.BZ2, TAR.LZMA, TAR.ZLIB, TAR.SZ | Create, read and update |
| GZ, XZ, ZST, LZ4, BR, BZ2, LZMA, ZLIB, SZ | Create and read a single compressed file |
| Readable 7Z, RAR, encrypted archives and other read-only formats | Extract or save edits as a new **unencrypted ZIP** |

See [supported formats](../src/foldarc/formats.go) for extensions and aliases. ZIP and CBZ creation also support AES-256. File names remain visible.

### Editing a document in another app

Right-click and select **Choose another app…** to open a file with a different program. For files without an association, FoldArc asks you to pick an app. Double-clicking `.py`, `.pyw` or `.pyi` opens a recognized editor. If the default is a Python interpreter, FoldArc asks you to pick an app to avoid running the script.

Double-click a supported document (up to 512 MiB). Save and close it in your editor, then select **Review edits**. FoldArc also checks for open handles, Office lock files and saved content changes when you switch archives or quit. It cannot see unsaved edits. If a document is busy, close it and check again or keep the files.

![Reviewing a change made in an external editor](editor.en.png)

**Save a copy** creates another archive. By default, **Keep files** leaves the unencrypted working files in your user cache, under `FoldArc/edits` in `%LOCALAPPDATA%`, `~/Library/Caches` or `$XDG_CACHE_HOME` (default `~/.cache`). Move any files you need to keep to a permanent location. File transfers and external image viewing also create plaintext copies in `FoldArc/transfers` and `.FoldArc-cache` or `FoldArc/albums`.

## Command line and build

```sh
foldarc pack photos.zip pictures notes.txt
foldarc pack --volume 100M photos.zip pictures
foldarc test photos.zip.001
foldarc pack --split-zip 100M photos.zip pictures
foldarc pack photos.7z pictures
foldarc pack backup.rar pictures
foldarc pack --rar-compress smaller.rar pictures
foldarc pack disc.iso pictures
foldarc list photos.zip
foldarc test photos.zip
foldarc smart photos.zip
foldarc extract photos.zip output
foldarc album photos.zip ordered-images
```

Use new directories for `extract` and `album`. The CLI reads the optional password from `FOLDARC_PASSWORD`. On Windows use `FoldArc.exe`.

Use Go 1.26 or later. Run `go test ./...`, `go vet ./...` and `go build -trimpath ./src/foldarc` on Linux or macOS. Windows builds use `./build.ps1` from an x64 Native Tools shell with Git, MSVC, CMake and Ninja. Add `-ReleaseAll` with Python 3.11+ for portable packages, DEBs and source. See the [release workflow](../.github/workflows/preview.yml) for native installers.

## Acknowledgments and licenses

Thanks to [Guohe (ghboke)](https://github.com/ghboke) and everyone who contributes to [Core UI v1.9.0](https://github.com/ghboke/core-ui/tree/v1.9.0). The framework is [MIT-licensed](https://github.com/ghboke/core-ui/blob/v1.9.0/LICENSE). See [main.uix](../src/ui/main.uix) for the Windows layout and interactions.

FoldArc is an independent [MIT-licensed](../LICENSE) project with no affiliation to Guohe. See [third-party notices](../THIRD_PARTY.txt) for dependency credits and licenses.
