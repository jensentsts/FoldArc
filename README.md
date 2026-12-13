# 叠卷 · FoldArc

**0.4.2 预览版**　｜　[下载](https://github.com/jensentsts/FoldArc/releases/tag/v0.4.2)　·　[操作](#操作)　·　[预览](#预览)　·　[格式](#格式)　·　[连续看图](#连续看图)　·　[构建](#构建)　·　[MIT](LICENSE)

轻量的本地压缩工具。按文件夹浏览，单击即可预览，支持连续看图、框选拖出和智能解压。

![深色界面中的目录树、当前文件夹和 Markdown 预览](docs/archive.png)

| Windows x64 | Linux x64 / ARM64 | macOS Intel / Apple 芯片 |
| --- | --- | --- |
| Core UI 原生窗口 | 本机浏览器 | 本机浏览器 |
| 拖出多个文件或目录、复制到剪贴板 | 支持 DownloadURL 的 Chromium 可拖出单个文件 | 支持 DownloadURL 的 Chromium 可拖出单个文件 |

叠卷是独立开源项目，与 [Core UI](https://github.com/ghboke/core-ui/tree/v1.9.0) 团队无隶属关系。感谢各开源依赖的贡献者，完整版权声明见 [THIRD_PARTY.txt](THIRD_PARTY.txt)。

## 启动

- Windows 10 1709 及以上 / Windows 11 x64：将整个 ZIP 解压到一个目录，双击 FoldArc.exe。core-ui.dll 要与程序放在一起。无需安装，不写系统文件关联。支持拖入压缩包、图片或一组待压缩文件。
- Linux x64 / ARM64：解开 tar.gz，进入 FoldArc 目录并执行 ./foldarc。图形入口需要默认浏览器、xdg-open 以及 zenity 或 kdialog。无桌面时可直接使用命令行。
- macOS：按 Apple 芯片或 Intel 处理器选包，解压后启动 FoldArc.app。此构建未经 Apple 开发者签名或公证，系统可能阻止运行。命令行程序位于 FoldArc.app/Contents/MacOS/foldarc。
- Windows 使用 Core UI 1.9.0。Linux 和 macOS 使用本机浏览器展示界面，程序只监听 127.0.0.1 上的随机端口，不上传文件。请勿分享包含会话密钥的地址。点“退出”结束进程，关掉标签页后空闲约 4 分钟也会退出。桌面文件选择依赖系统对话框。

## 设置

右上角齿轮或 `Ctrl + ,` 打开设置，`Esc` 返回原界面。悬停图标可查看操作名。

| 分区 | 可用设置 |
| --- | --- |
| 外观 | 跟随系统（默认）、浅色、深色，紧凑行距，隐藏压缩后大小 |
| 压缩与解压 | 默认格式、压缩级别、解压后打开目录 |
| 看图 | 循环翻页、预读相邻图片、外部程序（Windows 当前会话） |
| 密码与缓存 | 使用密码打开、清理外部相册 |

太阳和月亮图标用于固定切换浅色或深色。在外观页选第一张预览卡可恢复跟随系统。右上角回转箭头可恢复默认设置。偏好即时保存，密码、看图程序路径和文件清单不写入设置。

| 系统 | 设置文件 |
| --- | --- |
| Windows | `%APPDATA%\FoldArc\settings.json` |
| Linux | `$XDG_CONFIG_HOME/FoldArc/settings.json`，未设置时位于 `~/.config/FoldArc/settings.json` |
| macOS | `~/Library/Application Support/FoldArc/settings.json` |

## 操作

| 操作 | 方法 |
| --- | --- |
| 打开、新建、查找 | `Ctrl+O`、`Ctrl+N`、`Ctrl+F`，输入关键词后回车 |
| 进入目录 | 双击文件夹、选中后按 `Enter`，或点击左侧目录树。小箭头可单独展开和收起分支 |
| 返回、前进、上一级 | 鼠标两枚侧键可后退、前进。路径栏提供后退、前进和上一级按钮，也可以直接点击路径中的任意一层 |
| 收起面板 | 工具栏两端的图标分别切换目录树和预览。预览也可用 `Alt+P` 切换 |
| 调整面板宽度 | 拖动目录树或预览栏的分隔线，松手时保存宽度。双击分隔线恢复默认 |
| 右键菜单 | 在列表或已选文件的预览区右击，也可按 `Shift+F10` 或菜单键 |
| 连续多选、逐项选择 | `Shift` 点击、`Ctrl` 点击或勾选行首方框 |
| 全选、反选、取消 | 表头方框或 `Ctrl+A`、`Ctrl+I`、`Esc` |
| 框选 | 从行内空白处或列表末尾拖动，按住 `Ctrl` 切换框内选择，`Shift` 追加 |
| 批量导出 | 右键选择「解压所选到…」，或使用工具栏。Windows 也可按 `Ctrl+E` |
| 拖出 | 选中后按住文件名拖向资源管理器，等系统出现复制光标后松手 |
| 复制文件 | Windows 按 `Ctrl+C`，准备完成后在目标目录按 `Ctrl+V` |
| 连续看图 | 选中图片后点击看图，Windows 可直接双击。方向键切换，滚轮缩放，`Esc` 返回 |

列表只显示当前目录的直接子项，连续滚动浏览。缺少目录记录时，按文件路径补全层级。搜索会列出当前目录及其子目录的匹配项并显示路径。全选覆盖当前列表的全部结果。切换目录或修改关键词会清除选择。底栏显示全包预计解压体积和所选内容大小，父子项同时选中只计算一次。

### 右键菜单

| 文件夹 | 图片 | 多选 |
| --- | --- | --- |
| ![打开文件夹](docs/menu-folder.png) | ![连续看图或使用外部软件](docs/menu-photo.png) | ![批量解压与复制](docs/menu-batch.png) |

右击已选中的一项会保留整组选区，右击其他项则只选中该项。普通文件可从菜单打开预览。右击列表空白处会清除选择，可解压或校验整包。「复制包内路径」每行复制一条相对路径。Windows 还可直接复制文件。

### 智能解压

在压缩包旁输出。已选择时只处理所选项及其子项，未选择时处理整包。遇到重名自动编号，保留已有文件。要指定其他位置，可使用「解压到」。

| 压缩包内容 | 智能解压结果 |
| --- | --- |
| 单个文件 `封面.png` | 直接写出 `封面.png` |
| 只有一个顶层目录 `相册/` | 保留 `相册/`，不再套一层目录 |
| 多个顶层文件或目录 | 归入以压缩包命名的新目录 |

**Windows 拖出与复制会暂存未加密副本**，目录为 `%LOCALAPPDATA%\FoldArc\transfers`。单次最多 10 万项、8 GiB。下一次暂存时清理超过 24 小时的已完成副本。可在「设置 → 密码与缓存」手动清理，先等资源管理器完成粘贴或复制。解压大文件时推荐直接使用「解压所选」。

## 预览

单击文件即可查看内容。快速切换时只显示最后一次选择。点击右侧的关闭按钮可收起面板，再次打开会恢复预览。面板状态随设置保存。

![浅色界面中的表格预览](docs/sheet.png)

| 内容 | 显示方式 |
| --- | --- |
| Markdown、纯文本、代码、JSON | 标题、列表、引用和简单表格，JSON 自动缩进。支持 UTF-8、带 BOM 的 UTF-16 及常见 GB18030 文本 |
| CSV、TSV、XLSX、ODS | 三列以内按表格显示。更宽的表格按记录分组，逐项显示列名和内容，最多预览 32 列 |
| DOCX、ODT、PPTX、ODP、EPUB | 正文、分张幻灯片文字或章节摘录，不还原完整排版。DOC、XLS、PPT 等旧格式尝试提取可读片段 |
| PDF | 可选安装 Poppler 并加入 PATH。优先使用 pdftoppm 生成首页图，失败时尝试 pdftotext 提取前四页文字 |
| 图片、SVG、嵌套 ZIP | 图片缩略图、静态矢量预览或包内条目列表 |
| 音频和视频 | 点击播放。Windows 依赖系统 Media Foundation，便携版依赖浏览器。能否播放取决于编码和已安装的解码器 |

预览按需读取，正文最多展示 96 行。普通文本读取开头 256 KiB，Office、EPUB 和 PDF 文件上限 32 MiB，SVG 上限 3 MiB，单个音视频文件上限 96 MiB。Windows 播放会生成临时明文媒体文件，切换预览或正常退出时尝试删除。无法解码的项目仍可查看文件信息和解压。

## 格式

| 能力 | 格式 |
| --- | --- |
| 创建与读取，多文件 | ZIP、CBZ、TAR、TAR.GZ、TAR.ZST、TAR.XZ、TAR.LZ4、TAR.BR |
| 创建与读取，单文件 | GZ、XZ、ZST、LZ4、BR |
| 另可读取 | 7Z、RAR、CB7、CBR、CBT、TAR.BZ2、TAR.LZMA、BZ2、LZMA、ZLIB 等 |
| 按 ZIP 结构浏览 | JAR、APK、EPUB、DOCX、XLSX、PPTX、ODT、WHL、VSIX 等 |

[支持清单](formats.go) 共含 66 个归档后缀，计入别名与兼容容器。直接打开文档包可浏览内部结构，选中归档里的文档可在右栏预览内容。单文件压缩流打开时会先解码统计大小。支持常见压缩方法，尚不支持创建 7Z / RAR、原地编辑归档或全部分卷、加密和特殊条目。

- ZIP / CBZ 可仅存储。创建加密包使用 AES-256 与默认 Deflate，文件名可见，单个源文件最多 120 MiB。打开加密包时在「设置 → 密码与缓存」输入密码并点击打开。
- 每包最多 100 万项，单次解压上限 64 GiB，外部相册 8 GiB，加密 ZIP 单条压缩后大小 128 MiB。解压限制越界路径，不还原可执行位、ACL、硬链接等系统元数据。取消操作时会尝试清理未完成的输出。

## 连续看图

打开图片或选择本地相册可直接浏览同目录的常见图片。打开压缩包时选中图片再点连续看图，或在 Windows 双击图片。包内跨子目录按完整路径自然排序，2 在 10 前。左右方向键切换，Esc 回列表，滚轮缩放。Windows 可拖动画布。支持 JPEG、PNG、GIF / APNG 首帧、BMP、WebP 静态图、TIFF、QOI 以及部分 ICO / CUR，具体以解码器为准。单图最多 128 MiB 或 4000 万像素。解码缓存最多 5 帧、约 160 MiB，另有解码和渲染占用。对流式 TAR 和固实压缩文件，远距离跳转可能需要从头读取。

外部看图按以下方式工作。

1. 在 Windows「设置 → 看图」中可为本次会话指定看图程序，其他情况使用系统默认应用。打开本地图片直接使用原文件。
2. 对压缩包，先将支持的图片按编号写入同一临时文件夹，再打开选中的那张。其余文件不展开。外部程序需要支持同目录翻页，建议按文件名升序。首次打开要等待相册准备，下次在同一个打开的包中可复用。
3. **外部看图会产生未加密副本**，保存在压缩包旁的 .FoldArc-cache 里。创建目录失败时尝试用户缓存目录 FoldArc/albums。关闭看图程序后，在原压缩包仍打开时点「设置 → 密码与缓存」的垃圾桶图标，可清理当前位置和用户缓存中的已完成相册。再次调用外部看图时会尝试清理这些位置中超过 24 小时的已完成相册。程序退出时保留相册，因此已打开的外部程序可以继续翻页。不要将自己的文件保存在这些缓存目录中。
4. 若图片敏感或所在目录共享，请使用内置看图。压缩文件夹时会跳过 .FoldArc-cache 目录。

## 命令行

以下示例中的 foldarc 在 Windows 上对应 FoldArc.exe。Windows 使用 GUI 子系统，脚本可重定向输出并等待退出。extract 和 album 的输出目录必须尚不存在。smart 可指定已有的父目录，省略时输出到压缩包旁。

```
foldarc pack photos.zip pictures notes.txt
foldarc list photos.zip
foldarc test photos.zip
foldarc smart photos.zip
foldarc extract photos.zip output
foldarc album photos.zip ordered-images
```

album 命令将图片导出到指定的新目录，不会自动清理。命令行只从 FOLDARC_PASSWORD 环境变量读取可选密码。不要在共享环境中长期保存密码。

## 构建

需要 Go 1.26 及以上。依赖固定在 go.mod 和 go.sum。建议使用独立的工作目录，构建脚本会在项目的**上一级**准备依赖、构建目录和发布目录。

```sh
go test -count=1 ./...
go vet ./...
go build -trimpath .
```

Linux 和 macOS 可以直接运行生成的程序。Windows 使用 x64 Native Tools 环境，首次构建需 Git、CMake、Ninja 和 MSVC。通过 PowerShell 执行下列命令。

```powershell
./build.ps1
./build.ps1 -ReleaseAll
```

脚本会拉取固定版本的 Core UI 和 QuickJS-NG，生成使用静态 CRT 的 core-ui.dll。第二条命令需要 Python 3.11+，打包五个平台构建及源码，刷新第三方声明。仓库包含已编译的 Windows x64 图标和版本资源。更新 assets/winres.json 或图标后，可用 `go run github.com/tc-hib/go-winres@v0.3.3 make --in assets/winres.json --arch amd64 --out foldarc` 重新生成。开发时可用 `go test -tags portable ./...` 验证便携版。可选的跨平台 CI 模板见 [tools/verify.yml](tools/verify.yml)。

已在 Windows 11 验证原生界面、选择手势、拖放数据和压缩往返。便携界面在 Windows 上做过本地服务和页面交互测试。Windows 10、Linux 和 macOS 尚未做本机桌面验证，资源管理器和各浏览器的实际拖放落点仍需人工验收。

[预览版发布流程](.github/workflows/preview.yml) 支持在 main 分支手动运行。若推送到 main 的变更包含 tools/release.py 且提交标题为 `Release preview v版本号`，也会启动对应预览版的测试、构建和发布。
