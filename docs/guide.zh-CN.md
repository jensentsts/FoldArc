# 叠卷使用手册

[项目首页](../README.md)　·　[English](README.en.md)　·　[日本語](README.ja.md)

## 副本清理

| 副本来自哪里 | 何时清理 |
| --- | --- |
| 打开包内文档 | 在编辑器保存并关闭文档，回到叠卷点「检查修改」。确认无须保留后再清理。未保存到磁盘的改动无法检测 |
| 外部看图 | 关闭看图程序，保持原压缩包打开，在「设置 → 密码与缓存」点垃圾桶，清理已完成的相册 |
| 复制、拖出 | 等粘贴或复制完成后再点同一垃圾桶。原压缩包和已粘贴到目标目录的文件都会保留 |

清理范围随临时根目录而变。自定义根目录后，旧目录里的副本仍在原处。清理编辑副本会单独询问。

## 下载与安装

| 系统 | 处理器 | 安装包 | 便携版 |
| --- | --- | --- | --- |
| Windows 10 / 11 | x64 | [SETUP.EXE](https://github.com/jensentsts/FoldArc/releases/download/v1.5.1/FoldArc-1.5.1-windows-x64-setup.exe) | [ZIP](https://github.com/jensentsts/FoldArc/releases/download/v1.5.1/FoldArc-1.5.1-windows-x64.zip) |
| macOS | Apple Silicon | [PKG](https://github.com/jensentsts/FoldArc/releases/download/v1.5.1/FoldArc-1.5.1-macOS-arm64.pkg) | [ZIP](https://github.com/jensentsts/FoldArc/releases/download/v1.5.1/FoldArc-1.5.1-macOS-arm64.zip) |
| macOS | Intel | [PKG](https://github.com/jensentsts/FoldArc/releases/download/v1.5.1/FoldArc-1.5.1-macOS-x64.pkg) | [ZIP](https://github.com/jensentsts/FoldArc/releases/download/v1.5.1/FoldArc-1.5.1-macOS-x64.zip) |
| Debian / Ubuntu | x64 | [DEB](https://github.com/jensentsts/FoldArc/releases/download/v1.5.1/FoldArc-1.5.1-linux-x64.deb) | [TAR.GZ](https://github.com/jensentsts/FoldArc/releases/download/v1.5.1/FoldArc-1.5.1-linux-x64.tar.gz) |
| Debian / Ubuntu | ARM64 | [DEB](https://github.com/jensentsts/FoldArc/releases/download/v1.5.1/FoldArc-1.5.1-linux-arm64.deb) | [TAR.GZ](https://github.com/jensentsts/FoldArc/releases/download/v1.5.1/FoldArc-1.5.1-linux-arm64.tar.gz) |

- **Windows 10 1709 及以上、Windows 11**　安装向导支持简体中文、English 和日本語，默认跟随 Windows 显示语言。升级时也可重新选择，卸载程序沿用安装时的语言。仅为当前用户安装。便携版请完整解压，保留 `FoldArc.exe`、`core-ui.dll` 和三个带版本号的 `FoldArcShell-*` 文件。原生窗口支持将多个文件或文件夹拖到资源管理器。
- **macOS**　按处理器选择安装包，安装到「应用程序」。也可解开 ZIP 启动 `FoldArc.app`。命令行入口在 `FoldArc.app/Contents/MacOS/foldarc`。
- **Linux**　在下载目录执行 `sudo apt install ./FoldArc-1.5.1-linux-x64.deb`，ARM64 换用对应文件。其他发行版可解开 TAR.GZ，执行 `./FoldArc/foldarc`。图形界面需要浏览器、`xdg-open` 和 `zenity` 或 `kdialog`。复制文件需要 Wayland 的 `wl-copy` 或 X11 的 `xclip`。

Windows 安装程序未签名。macOS 安装包未使用 Developer ID 签名，应用未经 Apple 公证，系统可能显示警告或阻止启动。

Linux 与 macOS 在默认浏览器中打开本地界面，仅监听 `127.0.0.1` 的随机端口。文件在本机处理，请勿分享含会话密钥的地址。支持 DownloadURL 的 Chromium 浏览器可拖出单个文件。完成编辑后请使用界面里的「退出」，直接关闭标签页只能显示浏览器的离开提示，空闲约 4 分钟后服务自动退出。

## 设置

右上角齿轮或 `Ctrl + ,` 打开设置，`Esc` 返回原界面。悬停图标可查看操作名。

![在设置中选择界面语言和主题](language.png)

| 分区 | 可用设置 |
| --- | --- |
| 外观 | 界面语言（简体中文、English、日本語，重启后生效）、跟随系统、浅色、深色，紧凑行距，隐藏压缩后大小 |
| 压缩与解压 | 默认格式、压缩级别、文件关联、解压后打开目录 |
| 看图 | 循环翻页、预读相邻图片、外部程序（Windows 当前会话） |
| 密码与缓存 | 显示或隐藏密码、选择临时解压根目录、清理相册和拖出缓存 |

太阳和月亮图标用于固定切换浅色或深色。在外观页选第一张预览卡可恢复跟随系统。切换主题时颜色平滑过渡，开启系统的“减少动画”后会直接切换。右上角回转箭头可恢复默认设置。偏好即时保存，密码、看图程序路径和文件清单不写入设置。

| 系统 | 设置文件 |
| --- | --- |
| Windows | `%APPDATA%\FoldArc\settings.json` |
| Linux | `$XDG_CONFIG_HOME/FoldArc/settings.json`，未设置时位于 `~/.config/FoldArc/settings.json` |
| macOS | `~/Library/Application Support/FoldArc/settings.json` |

### 临时解压根目录

在「设置 → 密码与缓存」点击文件夹图标，选择有足够空间的位置。叠卷会在里面创建 `FoldArc-Temp`，用于嵌套解压、外部编辑、看图、复制与拖出、分卷镜像合并和 Windows 媒体播放等。这里可能含解密后的文件，请选择私有目录。

- 更换位置只影响新任务。点击打开图标可查看当前自定义目录，回转箭头恢复系统默认。
- 常规解压仍写入你选择的目标。清理按钮仅处理当前设置下已完成的相册和拖出缓存，保留编辑副本和解压运行的程序。
- 打开压缩包、输入内层密码和创建加密包时，可点眼睛图标临时查看密码。切换窗口或重试时会重新隐藏。

## 操作

### 路径栏

![深层目录、可点击的路径栏和 Markdown 预览](address.png)

| 操作 | 方法 |
| --- | --- |
| 返回任意上级 | 单击目录名。点击 `…` 或右侧下拉箭头查看完整的上级目录列表 |
| 编辑路径 | 点击当前目录名、空白处或铅笔图标。Windows 还支持 `Ctrl+L`、`Alt+D` 和 `F4` |
| 跳转或取消 | `Enter` 确认，`Esc` 取消。包内可输入 `/图片/原图`、`../文档` |
| 复制当前位置 | 点击右端复制图标，Windows 可按 `Ctrl+Shift+C` |

完整路径用 `!/` 分隔压缩包层级，例如 `D:\资料.zip!/往期/图集.7z!/封面`。可粘贴到叠卷路径栏重新定位。加密包仍按层询问密码。

[大目录性能对比与复现方法](performance.md)

### 文件管理器与嵌套压缩包

首页右下角的「文件管理器」可直接浏览磁盘。双击本地图片会按「设置 → 看图」中的偏好打开，选中文件或文件夹后点「压缩所选」可新建压缩包。`F5` 刷新当前文件夹。

| 当前位置 | 单击 `..` |
| --- | --- |
| 文件夹 | 返回上一级目录 |
| 内层压缩包根目录 | 回到外层，选中刚打开的内层压缩包 |
| 最外层压缩包根目录 | 回到磁盘上的所在文件夹，选中该压缩包 |
| 搜索结果 | 清空搜索，回到当前目录 |

双击包内的 ZIP、7Z 等可直接进入。密码框会标出文件名和层级，只有点击「使用上层密码」才会复用。取消输入会留在原位置。内层修改只可另存为独立的**未加密 ZIP**，外层保持不变。

最多向内打开 16 层。ZIP 中直接存储的未加密条目可按需读取。需要临时展开时，只写入选中的内包及所需分卷，累计上限为 64 GiB。临时副本可能含明文，返回、取消或正常退出时会清理。

### 文件视图与列

搜索框旁的视图菜单可切换详细信息、列表、中等图标和大图标。双击列边界可恢复自动宽度，右击表头可选显示项。名称列始终保留。狭窄窗口会收起部分自动列。列宽、顺序、可见性、视图与列表缩放会保存。

`Ctrl + 滚轮` 调整指针所在区域的缩放。滚轮默认上下滚动。目录树中，点小箭头展开分支，点文件夹名称进入目录。底部一行显示项目数、所选大小和预计解压大小。执行任务时，进度线沿底部直边展开。顶栏剪切和删除为灰色占位，删除仍可从右键菜单操作。

![深色图标视图](foldarc-dark.png)

### 常用操作

| 操作 | 方法 |
| --- | --- |
| 打开、新建、查找 | `Ctrl+O`、`Ctrl+N`、`Ctrl+F`，输入关键词后回车 |
| 进入目录 | 双击文件夹、选中后按 `Enter`，或点击左侧目录树。小箭头可单独展开和收起分支 |
| 返回、前进、上一级 | 单击列表顶部的 `.. 返回上一级目录`。鼠标两枚侧键可后退、前进。路径栏提供后退、前进和上一级按钮，也可以直接点击路径中的任意一层 |
| 收起面板 | 工具栏两端的图标分别切换目录树和预览。预览也可用 `Alt+P` 切换 |
| 调整面板宽度 | 指针移到分隔线上变成左右箭头时，拖动调整目录树或预览栏宽度，松手时保存宽度。双击分隔线恢复默认 |
| 右键菜单 | 在列表或已选文件的预览区右击，也可按 `Shift+F10` 或菜单键 |
| 连续多选、逐项选择 | `Shift` 点击、`Ctrl` 点击或勾选行首方框 |
| 全选、反选、取消 | 表头方框或 `Ctrl+A`、`Ctrl+I`、`Esc` |
| 框选 | 可从 `..` 行起框或拖过该行，松手只选中文件和文件夹。按住 `Ctrl` 切换框内选择，`Shift` 追加 |
| 批量导出 | 右键选择「解压所选到…」，或使用工具栏。Windows 也可按 `Ctrl+E` |
| 拖出 | 选中后按住文件名拖向资源管理器，等系统出现复制光标后松手 |
| 复制文件 | 按 `Ctrl+C` 将文件或目录放进系统剪贴板，在文件管理器粘贴。Windows 可反向按 `Ctrl+V` 添加剪贴板里的文件 |
| 连续看图 | 右键选择「在叠卷中看图」。方向键切换，Ctrl + 滚轮缩放，`Esc` 返回 |

列表只显示当前目录的直接子项，连续滚动浏览。缺少目录记录时，按文件路径补全层级。包内搜索包括子目录，文件管理器只搜索当前文件夹。全选覆盖当前列表的全部结果。切换目录或修改关键词会清除选择。底栏显示全包预计解压体积和所选内容大小，父子项同时选中只计算一次。

### 右键菜单

文件右键菜单优先显示系统关联程序的名称和图标。右击预览中的图片或大图，可复制、解压或交给外部程序。大图翻页后，操作对象随当前图片更新。

右击已选中的一项会保留整组选区，右击其他项则只选中该项。普通文件可从菜单打开预览。按 `F2` 重命名，`Delete` 删除。右击列表空白处会清除选择，可解压或校验整包。「复制文本」可复制文件名或包内路径，后者每行复制一条相对路径。「复制文件」可将文件本身粘贴到系统文件管理器。

### 智能解压

在压缩包旁输出。已选择时只处理所选项及其子项，未选择时处理整包。遇到重名自动编号，保留已有文件。要指定其他位置，可使用「解压到」。

| 压缩包内容 | 智能解压结果 |
| --- | --- |
| 单个文件 `封面.png` | 直接写出 `封面.png` |
| 只有一个顶层目录 `相册/` | 保留 `相册/`，不再套一层目录 |
| 多个顶层文件或目录 | 归入以压缩包命名的新目录 |

**复制或拖出包内文件会暂存未加密副本**，默认位于用户缓存的 `FoldArc/transfers`。单次最多 10 万项、8 GiB。下一次暂存时清理超过 24 小时的已完成副本。可在「设置 → 密码与缓存」手动清理，先等资源管理器完成粘贴或复制。解压大文件时推荐直接使用「解压所选」。

## 编辑压缩包

选中文件或目录后右击，可添加文件、添加目录、重命名、替换文件或删除所选项。保存前可确认写回、另存副本或取消。遇到同名文件时会在原界面上方提示替换。取消后保留目录、选择和预览。另存需要新文件名。

| 原包 | 可保存到 |
| --- | --- |
| 普通 ZIP、CBZ | 原包或同格式副本 |
| TAR、TAR.GZ、TAR.XZ、TAR.ZST、TAR.LZ4、TAR.BR、TAR.BZ2、TAR.LZMA、TAR.ZLIB、TAR.SZ | 原包或同格式副本 |
| 可解码的 7Z、RAR、加密包和其他只读格式 | 新建的**未加密 ZIP**，原包不变 |

叠卷先在目标目录写入临时包，重新打开并核对目录后再替换原包。请预留新包所需的空间。写回后不能撤销，重要文件建议另存副本。

### 在 Word、记事本等程序中修改

右键菜单显示默认应用的名称和图标。点「选择其他应用…」可临时换一个。没有关联的普通文件会弹出系统应用选择框。双击 `.py`、`.pyw`、`.pyi` 可用已识别的代码编辑器打开。若关联的是 Python 解释器，叠卷会让你选择应用，避免直接运行脚本。

1. 双击受支持的文档或从右键菜单打开，叠卷会生成独立的工作副本。单文件上限为 512 MiB。
2. 在外部程序中保存并关闭文件，回到叠卷点「检查修改」。切换压缩包、回首页和正常退出时也会检查。
3. 叠卷会检查文件占用、Office 锁文件和已保存的实际内容。若仍在占用，可重新检查或保留工作副本。尚未写入磁盘的内容无法检测，即使文件没有变化，清理前也会询问。

![检测到外部修改时的写回与保留选项](editor.png)

「另存副本」生成新压缩包。「保留副本」只保留明文工作文件，不更新原包。需要长期保留的文件请移出缓存目录。

| 系统 | 默认工作副本目录 |
| --- | --- |
| Windows | `%LOCALAPPDATA%\FoldArc\edits` |
| macOS | `~/Library/Caches/FoldArc/edits` |
| Linux | `$XDG_CACHE_HOME/FoldArc/edits`，默认 `~/.cache/FoldArc/edits` |

## 预览

单击文件即可查看内容。快速切换时只显示最后一次选择。拖动分隔线调整预览宽度，双击恢复默认。点预览栏右上角的放大图标可铺满文件区，按 `Esc` 还原。点击关闭图标可收起面板，按 `Alt+P` 重新打开。

![在压缩包内暂停音频，调整进度、音量和静音](preview-media.png)

| 内容 | 显示方式 |
| --- | --- |
| Markdown、纯文本、代码、JSON | 标题、列表、引用和简单表格，JSON 自动缩进。支持 UTF-8、带 BOM 的 UTF-16 及常见 GB18030 文本 |
| CSV、TSV、ODS | 三列以内按表格显示。更宽的表格按记录分组，逐项显示列名和内容，最多预览 32 列 |
| DOCX、ODT、ODP、EPUB | 正文、分张幻灯片文字或章节摘录，不还原完整排版。DOC、XLS、PPT 等旧格式尝试提取可读片段 |
| PDF | Windows 自带渲染器逐页显示。其他平台安装 Poppler，并把 `pdfinfo`、`pdftoppm` 放入 PATH。渲染失败时尝试 `pdftotext` |
| PPTX、XLSX、VSDX | 分页绘制幻灯片文本和图形、工作表单元格区域、Visio 形状及连线。内置视图不完整复现母版、计算、图表或复杂连接 |
| 工程图和 PCB | ASCII DXF 的线段、圆弧、圆和轻量多段线，KiCad 的部分走线、板框与过孔，Gerber 的部分绘制命令。DWG 等格式依赖已注册的系统缩略图或默认应用 |
| HTML、HTM、XHTML | 单击预览标题、段落和列表。双击在默认浏览器中打开站点 |
| 图片、SVG、SVGZ | 图片可用 Ctrl + 滚轮缩放、拖动，支持适应窗口和 1∶1 预览。超大图片按预览分辨率显示 |
| 嵌套 ZIP | 包内条目列表 |
| 音频和视频 | 按空格播放或暂停，拖动进度条定位，支持从头播放、调整音量和静音。Windows 使用 Media Foundation，其他平台使用浏览器解码 |

图标视图会按需加载图片缩略图，最多缓存 256 项。文件列表中的复选框在鼠标悬停或选中时显示。右侧预览显示条目记录的修改时间。SVG 支持文字、样式、渐变、复用图形和部分嵌入图片。预览会跳过脚本、动画和外部引用，复杂滤镜与字体效果可能有差异。

### 浏览包内网页

双击 HTML，叠卷会通过本机回环地址临时提供只读网页，加载同一站点的 CSS、JavaScript 模块、图片、字体和音视频。单击仅提取文字，不运行脚本。右键「选择应用打开」仍可用编辑器修改单个网页。

只打开来源可信的网页。浏览器会执行其中的脚本。请保持压缩包打开，关闭压缩包、打开另一个站点或退出叠卷都会停止提供资源。网页不会生成待检查的编辑副本。每个站点最多 4096 个资源，单个不超过 48 MiB，合计不超过 128 MiB。超过限制请先解压。依赖远程接口、外部脚本、后台服务或未支持资源类型的页面可能无法完整运行。

### 预览选项

「设置 → 文件预览」可禁用工程图预览。Windows 还可关闭系统缩略图和系统 PDF 渲染。滚到页面边缘后继续滚动可翻页，也可点击页码两侧的箭头。拖动预览分隔线会按宽度适配，并尽量保持阅读位置。单击只请求预览，双击或点右上角箭头用默认应用打开。

如需更完整的文档版式，可自行安装 [LibreOffice](https://www.libreoffice.org/download/) 或 [KiCad](https://www.kicad.org/download/)，并在文件预览设置中启用相应选项。转换器默认关闭。启用后会把文件副本交给本机程序尝试生成 PDF，失败时回退至简化预览。仅对可信文件启用外部转换。未安装对应程序时可直接使用内置能力。

预览按需读取，正文最多展示 96 行。普通文本读取开头 256 KiB，Office、EPUB 和 PDF 文件上限 32 MiB，SVG 和 SVGZ 展开后上限 8 MiB，单个音视频文件上限 96 MiB。Windows 播放会生成临时明文媒体文件，切换预览或正常退出时尝试删除。无法解码的项目仍可查看文件信息和解压。

## Windows 资源管理器

| 选中后右键 → 叠卷 | 可用操作 |
| --- | --- |
| 一个文件或文件夹 | 压缩为同名 ZIP 或 7Z、更多压缩选项… |
| 多个项目 | 合并为 ZIP 或 7Z、分别压缩为 ZIP、更多压缩选项… |
| 单个压缩包 | 打开、智能解压、解压到同名文件夹、校验 |
| ISO | 挂载镜像 |

- **压缩为“文件名.zip” / “文件名.7z”** 和 **分别压缩为 ZIP** 会直接开始。小文件通常不会弹窗。全部成功后，本次快捷任务自动退出，已打开的叠卷窗口保持不变。遇到同名文件会自动编号。出错或点取消后，窗口会保留。
- **更多压缩选项…** 将所选文件和文件夹放进「新建压缩包」。可以增删来源、设置格式、密码和分卷，确认后再开始压缩。

进入 **设置 → 压缩与解压 → 资源管理器**，可以分别查看、启用、更新或移除两个菜单。

| 入口 | 在哪里找 |
| --- | --- |
| Win11 新版菜单 | 右键菜单或「应用扩展」里的叠卷。支持「自定义菜单」的系统可在该处调整位置。 |
| 经典右键菜单 | Windows 10 的右键菜单，或 Windows 11 的「显示更多选项」及 `Shift+F10`。 |

从 1.4.1 起，新安装默认关闭右键菜单，升级保留已有设置。更新菜单名称和图标时，在相应一行点「启用 / 修复」。Win11 新版菜单使用未签名的应用身份包。若 Windows 拒绝注册，可单独启用经典菜单。安装器和叠卷均不会重启资源管理器。

升级前请保存压缩包内的修改，退出叠卷。可以直接覆盖安装，无需关闭资源管理器或先卸载旧版。菜单组件按版本分别保存，旧版仍在使用时请保留对应文件。

在 Windows 原生版双击包内的 `.exe` 或 `.msi`，也可以右键选「解压并运行」。确认框显示文件、大小和输出目录。选择「仅解压」或「解压并运行」。整包会留在压缩包旁的新目录，便于继续使用依赖文件。请只运行来源可信的程序。预览不会执行文件。

## 分卷、镜像与文件关联

| 要做的事 | 操作 |
| --- | --- |
| 分卷压缩 | 新建压缩包时选择「分卷大小」，或自定义整数 MiB。按顺序生成 `photos.zip.001`、`photos.zip.002` 等文件 |
| 传统 ZIP 跨盘 | 选择 ZIP 和分卷大小，再选 `.z01 · .zip`。同目录保留全部分卷，可以打开末卷 `.zip` 或任一 `.zNN`。单卷能装下时只生成 `.zip` |
| 打开分卷 | 把所有分卷放在同一目录，打开 `.001`。RAR 分卷从 `.part1.rar` 等首卷打开。编辑分卷时可另存为单个 ZIP |
| 浏览镜像 | 打开 ISO 9660 或 Joliet 可直接查看和提取。纯 UDF 请挂载后浏览 |
| 挂载与弹出 | 打开 ISO 或 `.iso.001`，点「挂载镜像」以只读方式挂载。用完点「弹出镜像」。Linux 需要 UDisks 2 和相应的桌面权限 |
| 关联压缩包 | 打开「设置 → 压缩与解压 → 设为默认程序」。Windows 在系统设置中选择 FoldArc 和要关联的格式，安装时保留现有默认程序 |

- `.001` 模式按连续字节切分，最多 999,999 卷，可按编号拼回原包。
- `.z01` 模式按 ZIP 跨盘规范记录各卷偏移，最多 65,535 卷。请用支持跨盘 ZIP 的工具打开。创建时需额外容纳一份 ZIP 的临时空间。
- 挂载分卷 ISO 时自动生成临时完整镜像。请在叠卷内弹出以清理这份副本。

## 格式

| 能力 | 格式 |
| --- | --- |
| 创建与读取，多文件 | 7Z、RAR、ISO、ZIP、CBZ、TAR、TAR.GZ、TAR.ZST、TAR.XZ、TAR.LZ4、TAR.BR、TAR.BZ2、TAR.LZMA、TAR.ZLIB、TAR.SZ |
| 创建与读取，单文件 | GZ、XZ、ZST、LZ4、BR、BZ2、LZMA、ZLIB、SZ |
| 另可读取 | CB7、CBR、CBT、AR（含 DEB）、CPIO（newc / crc） |
| 按 ZIP 结构浏览 | JAR、APK、EPUB、DOCX、XLSX、PPTX、ODT、WHL、VSIX 等 |

[支持清单](../src/foldarc/formats.go) 共含 151 个归档后缀，计入别名与兼容容器。直接打开文档包可浏览内部结构，选中归档里的文档可在右栏预览内容。单文件压缩流打开时会先解码统计大小。
- **7Z** 采用 LZMA2 分块压缩，支持快速、均衡和高压缩。
- **RAR** 内置 RAR5 仅存储模式。选择「压缩 · RAR CLI」可调用本机的 RAR 命令行工具进行压缩。Windows 会查找 WinRAR 安装目录，各平台也会查找 PATH。叠卷不附带 RAR 工具。
- **ISO** 创建 ISO 9660 数据镜像，用 Joliet 保存中文名。每个名称最多 64 个 UTF-16 代码单元，不含分号或末尾句点。
- **ZIP 读取** 支持 Store、Deflate、Deflate64、BZip2、LZMA、Zstandard、XZ、PPMd。加密条目的算法组合、专有 ZIPX 方法及特殊文件仍有限制。

- ZIP / CBZ 可仅存储。创建加密包使用 AES-256 与默认 Deflate，文件名可见，单个源文件最多 120 MiB。打开加密包时按提示输入本层密码。
- 每包最多 100 万项，单次解压上限 64 GiB，外部相册 8 GiB。解压限制越界路径，不还原可执行位、ACL、硬链接等系统元数据。取消操作时会尝试清理未完成的输出。

## 连续看图

双击图片默认交给外部应用，包内图片会准备有序相册。打开「设置 → 看图 → 双击使用内置看图」，本地和包内图片都会优先在叠卷中打开。右击图片选「在叠卷中看图」使用内置看图模式。包内跨子目录按完整路径自然排序，2 在 10 前。左右方向键切换，Esc 回列表，Ctrl + 滚轮缩放。Windows 可拖动画布。支持 JPEG、PNG、GIF / APNG 首帧、BMP、WebP 静态图、TIFF、QOI 以及部分 ICO / CUR，具体以解码器为准。单图最多 128 MiB 或 4000 万像素。解码缓存最多 5 帧、约 160 MiB，另有解码和渲染占用。对流式 TAR 和固实压缩文件，远距离跳转可能需要从头读取。

外部看图按以下方式工作。

1. 在 Windows「设置 → 看图」中可为本次会话指定看图程序，其他情况使用系统默认应用。打开本地图片直接使用原文件。
2. 对压缩包，先将支持的图片按编号写入同一临时文件夹，再打开选中的那张。其余文件不展开。外部程序需要支持同目录翻页，建议按文件名升序。首次打开要等待相册准备，下次在同一个打开的包中可复用。
3. **外部看图会产生未加密副本**，默认保存在压缩包旁的 .FoldArc-cache 里。创建目录失败时尝试用户缓存目录 FoldArc/albums。关闭看图程序后，在原压缩包仍打开时点「设置 → 密码与缓存」的垃圾桶图标，可清理当前位置和用户缓存中的已完成相册。再次调用外部看图时会尝试清理这些位置中超过 24 小时的已完成相册。程序退出时保留相册，因此已打开的外部程序可以继续翻页。不要将自己的文件保存在这些缓存目录中。
4. 若图片敏感或所在目录共享，请使用内置看图。压缩文件夹时会跳过 .FoldArc-cache 目录。

## 命令行

以下示例中的 foldarc 在 Windows 上对应 FoldArc.exe。Windows 使用 GUI 子系统，脚本可重定向输出并等待退出。extract 和 album 的输出目录必须尚不存在。smart 可指定已有的父目录，省略时输出到压缩包旁。

```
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

album 命令将图片导出到指定的新目录，不会自动清理。命令行只从 FOLDARC_PASSWORD 环境变量读取可选密码。不要在共享环境中长期保存密码。

## 构建

需要 Go 1.26 及以上。依赖固定在 go.mod 和 go.sum。建议使用独立的工作目录，构建脚本会在项目的**上一级**准备依赖、构建目录和发布目录。

```sh
go test -count=1 ./...
go vet ./...
go build -trimpath ./src/foldarc
```

Linux 和 macOS 可以直接运行生成的程序。Windows 使用 x64 Native Tools 环境，首次构建需 Git、CMake、Ninja 和 MSVC。通过 PowerShell 执行下列命令。

```powershell
./build.ps1
./build.ps1 -ReleaseAll
```

脚本会拉取固定版本的 Core UI 和 QuickJS-NG，生成使用静态 CRT 的 core-ui.dll。第二条命令需要 Python 3.11+，打包五种便携版、两个 DEB 安装包及源码，刷新第三方声明。仓库包含已编译的 Windows x64 图标和版本资源。

[矢量图标](../src/ui/assets/mark.svg)和[小尺寸版](../src/ui/assets/mark-small.svg)可用 `python -m pip install resvg-py==0.5.0 pyoxipng==9.1.1`、`python tools/icons.py --optimize` 导出 PNG、ICO、ICNS。更新 src/ui/assets/winres.json 或图标后，可用 `go run github.com/tc-hib/go-winres@v0.3.3 make --in src/ui/assets/winres.json --arch amd64 --out src/foldarc/foldarc` 重新生成。开发时可用 `go test -tags portable ./...` 验证便携版。跨平台持续集成见 [verify.yml](../.github/workflows/verify.yml)。

[正式版构建流程](../.github/workflows/preview.yml) 在 Windows 上使用 [Inno Setup 脚本](../tools/setup.iss) 生成安装程序，并验证安装和卸载。macOS 使用 `pkgbuild` 制作 PKG，Linux 检查 DEB 内容并用 x64 程序压缩和测试示例文件。发布流程可在 main 手动运行，也可由包含 `tools/release.py` 变更且标题为 `Release v版本号` 的提交触发。

## 致谢与许可

感谢 [果核（ghboke）](https://github.com/ghboke) 和所有 Core UI 贡献者。叠卷的 Windows 版使用 [Core UI v1.9.0](https://github.com/ghboke/core-ui/tree/v1.9.0)（[MIT 许可](https://github.com/ghboke/core-ui/blob/v1.9.0/LICENSE)），窗口布局和交互定义见 [main.uix](../src/ui/main.uix)。

叠卷是采用 [MIT 许可](../LICENSE) 的独立开源项目，与果核团队无隶属关系。各依赖的版权、许可及来源见 [THIRD_PARTY.txt](../THIRD_PARTY.txt)。
