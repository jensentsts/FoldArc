# <img src="src/ui/assets/mark-small.svg" width="40" height="40" align="absmiddle" alt=""> 叠卷 · FoldArc

[![Release](https://img.shields.io/github/v/release/jensentsts/FoldArc?color=2864d1&style=flat-square)](https://github.com/jensentsts/FoldArc/releases/latest) [![License](https://img.shields.io/badge/license-MITNC--1.0-397adc?style=flat-square)](LICENSE) [![Stars](https://img.shields.io/github/stars/jensentsts/FoldArc?color=e3a008&logo=github&style=flat-square)](https://github.com/jensentsts/FoldArc/stargazers) [![Downloads](https://img.shields.io/github/downloads/jensentsts/FoldArc/total?color=8455ce&style=flat-square)](https://github.com/jensentsts/FoldArc/releases) [![Build](https://img.shields.io/github/actions/workflow/status/jensentsts/FoldArc/preview.yml?branch=main&label=build&style=flat-square)](https://github.com/jensentsts/FoldArc/actions/workflows/preview.yml) [![Windows UI · Core UI v1.9.0](https://img.shields.io/badge/Windows%20UI-Core%20UI%20v1.9.0-2563eb?style=flat-square)](https://github.com/ghboke/core-ui/tree/v1.9.0)

**[1.7.1 许可修订版下载](https://github.com/jensentsts/FoldArc/releases/tag/v1.7.1)**　带 MITNC 标识的安装包、便携包和本次修订的源码采用 [MIT + NO CLAUDE（MITNC-1.0）](LICENSE)。原始发行包、原标签下的源码和第三方组件仍沿用各自随附的许可。

**简体中文**　·　[English](docs/README.en.md)　·　[日本語](docs/README.ja.md)

**从旧包挑资料，把刚复制的截图加进去，再交付一个新包。** 叠卷把本地文件夹、压缩包、剪切板和中转站放进同一棵目录树。中途切到别处，回来还能接着整理。

**[下载正式版](#下载与安装)**　·　[更新记录](CHANGELOG.md)　·　[使用手册](docs/guide.zh-CN.md)　·　[文件工作台](#文件工作台)　·　[插件开发](docs/plugins.zh-CN.md)　·　[格式](docs/guide.zh-CN.md#格式)　·　[命令行](docs/guide.zh-CN.md#命令行)

![评审资料从三个来源汇入文件中转站，核对后另存为 ZIP。外部编辑的工作副本可以检查修改，再决定保留或清理。](docs/workflow.svg)

**[副本清理](docs/guide.zh-CN.md#副本清理)**　从包里打开一份文档，改完关掉 Word，文件究竟存在哪里？回到叠卷点「检查修改」，能看到哪些副本还被占用、哪些有改动。根据格式，你可以写回、另存新包或保留工作副本。即使内容没变，清理前也会先询问。

### 三处资料，一次交付

1. **从包里挑。** 打开项目 ZIP，点进内层压缩包，预览图纸，只把需要的目录放入中转站。
2. **把漏掉的补上。** 从本地文件夹添入报告。Windows 上还可以从剪切板历史找回刚才的截图，或直接在中转站按 `Ctrl+V`。
3. **核对后保存。** 选中所需项目点「压缩所选」，在草稿里调整名称和保存位置，按 `Ctrl+S`。原包默认只读。

压缩工具如 [7-Zip](https://www.7-zip.org/) 擅长管理压缩包，[Dropover](https://dropoverapp.com/) 让你跨窗口暂存文件、整理成 ZIP，[CopyQ](https://hluk.github.io/CopyQ/) 方便检索和编辑剪切板历史。**叠卷把这几步接在同一个文件列表里**，从包内预览、跨来源收集到编辑后检查副本，都能沿用熟悉的选择、拖放和返回操作。

工作台插件按需启用。Windows 的剪切板历史默认关闭，仅在叠卷运行时记录新复制的内容，历史未加密。[了解存储方式和保留期限](docs/guide.zh-CN.md#官方插件)

## 下载与安装

[Go 正式版 1.7.1](https://github.com/jensentsts/FoldArc/releases/tag/v1.7.1) · 文件在本机处理。完整包大小请看发布页。

**1.7.1 是 Go 与 Rust 同步发布的最后一版。Go 版至此停止开发，源码和历史下载保留。从 1.7.2 起只更新 Rust 版。** Windows、macOS 和 Linux 均可下载 [Rust 1.7.1](https://github.com/jensentsts/FoldArc/releases/tag/v1.7.1-rust)。下表为 Go 版。

| 系统 | 处理器 | 安装包 | 便携版 |
| --- | --- | --- | --- |
| Windows 10 / 11 | x64 | [SETUP.EXE](https://github.com/jensentsts/FoldArc/releases/download/v1.7.1/FoldArc-1.7.1-windows-x64-setup.exe) | [ZIP](https://github.com/jensentsts/FoldArc/releases/download/v1.7.1/FoldArc-1.7.1-windows-x64.zip) |
| macOS | Apple Silicon | [PKG](https://github.com/jensentsts/FoldArc/releases/download/v1.7.1/FoldArc-1.7.1-macOS-arm64.pkg) | [ZIP](https://github.com/jensentsts/FoldArc/releases/download/v1.7.1/FoldArc-1.7.1-macOS-arm64.zip) |
| macOS | Intel | [PKG](https://github.com/jensentsts/FoldArc/releases/download/v1.7.1/FoldArc-1.7.1-macOS-x64.pkg) | [ZIP](https://github.com/jensentsts/FoldArc/releases/download/v1.7.1/FoldArc-1.7.1-macOS-x64.zip) |
| Debian / Ubuntu | x64 | [DEB](https://github.com/jensentsts/FoldArc/releases/download/v1.7.1/FoldArc-1.7.1-linux-x64.deb) | [TAR.GZ](https://github.com/jensentsts/FoldArc/releases/download/v1.7.1/FoldArc-1.7.1-linux-x64.tar.gz) |
| Debian / Ubuntu | ARM64 | [DEB](https://github.com/jensentsts/FoldArc/releases/download/v1.7.1/FoldArc-1.7.1-linux-arm64.deb) | [TAR.GZ](https://github.com/jensentsts/FoldArc/releases/download/v1.7.1/FoldArc-1.7.1-linux-arm64.tar.gz) |

Windows 10 1709 及以上和 Windows 11 使用原生界面。便携版请完整解压后启动 `FoldArc.exe`。Windows 安装程序未签名。

macOS 14 及以上和 Linux 版使用 Qt 6 Widgets 原生窗口，详见[桌面构建](docs/native-desktop.zh-CN.md)。macOS 版未使用 Developer ID 签名，也未经 Apple 公证。[安装说明与依赖](docs/guide.zh-CN.md#下载与安装)

## 1.7.1 的新功能

macOS、Linux 使用 Qt 6 原生桌面窗口。首页、标签、分栏、路径和搜索框、浅色与深色主题使用叠卷的图标与布局。右键菜单支持快速压缩、定位文件和管理标签，保存后可直接复制文件或路径。构建步骤、平台差异及回归检查见[原生桌面开发与验收](docs/native-desktop.zh-CN.md)。

## 标签与分栏

- 在 Windows 上把目录标签拖出窗口，看到目录缩略图时松开，新窗口会落在鼠标所在的屏幕上。移入另一个叠卷窗口时，缩略图收起，松开即可合并。接收方确认打开后才移除原标签。按 Esc 取消拖动。
- 拖到文件区边缘可上下或左右分栏。分组只用浅底和细线连接，选中标签有底部强调线。点任意窗格会同步切换标签、路径和预览。
- 拖动两栏之间的分隔线，调整左右宽度或上下高度。每组标签在本次分栏期间保留各自的比例，双击分隔线恢复均分。
- 可从本地条目的右键菜单请求访达或 Linux 文件管理器定位。实际选中效果由文件管理器决定。
- Windows 设置页将底部空间用于正文。有进度的任务沿窗口底边绘制进度线，首页同样隐藏状态栏。

## Windows 文件搜索

在文件列表按 `Ctrl+F`。普通文件夹默认连同子目录一起搜索，输入后稍停即可看到结果，也可切到「当前文件夹」。在「此电脑」输入时先筛选驱动器，按 `Enter` 或点击放大镜才会搜索本机固定磁盘。搜索框中按 `Esc` 清空并返回原列表。

跨目录结果会显示所在目录。选中一项可复制完整路径，点「定位」打开它所在的文件夹并选中原件。搜索时可以随时停止，改词后只显示新查询的结果。

| 输入 | 查找结果 |
| --- | --- |
| `ndjh` 或 `niandujihua` | 名称含“年度计划”的文件或文件夹，支持首字母和全拼 |
| `路径:资料/北区 大小:1MB..20MB 日期:7天` | 路径含“资料/北区”、大小在 1 到 20 MiB 之间、最近 7 天修改过的文件 |
| `内容:"项目计划" ext:txt,md` | 正文含“项目计划”的 TXT 或 Markdown 文件 |
| `年报 ext:pdf,xlsx -草稿` | 名称含“年报”的 PDF 和 Excel 文件，排除“草稿” |
| `"年度 计划"` | 连同中间的空格一起匹配 |
| `类型:文件夹 资料` | 名称含“资料”的文件夹 |
| `预算-??.xlsx` | 如“预算-01.xlsx”，每个 `?` 代表一个字符 |
| `材料/2026/*.pdf` | 压缩包内匹配该路径的 PDF，`*` 可以匹配多个字符 |

多个条件用空格分隔，按任意顺序组合。也可以用 `扩展名:pdf,xlsx`、`type:folder` 和 `type:file`。 文件名的拼音匹配默认从两个字母开始，双引号可以保留字面拼写。仅在指定 `内容:` 时查找正文，范围限于本地常见纯文本文件，每个文件最多 4 MiB。

## 在包里找文件

![在示例项目.zip 中查看图纸与说明.zip 的目录占比](docs/archive-usage.png)

图中的「施工图」占内层包解压后大小的 **48.3%**。点进这个目录，占比会按当前目录重新计算。

| 要做的事 | 在叠卷里怎么做 |
| --- | --- |
| 找回深藏在内层包里的文件 | 双击逐层进入，最多支持 16 层嵌套。复制 `D:\项目.zip!/资料.7z!/图纸` 这样的路径，下次粘贴到叠卷地址栏就能回到原处。[嵌套浏览](docs/guide.zh-CN.md#文件管理器与嵌套压缩包) |
| 解压前看空间占用 | 单击 ZIP、7Z、RAR、ISO 或 TAR 等压缩包，在右侧点「占用」，按解压后的大小查看文件和目录。只读取了部分目录时，占比也只统计已读项 |
| 从一批图片或文档中挑选 | 用缩略图浏览图片，拖动 GIF 进度条，输入页码跳转到 PDF 指定页。按住 `Ctrl` 滚动鼠标可缩放列表或预览。[视图与列](docs/guide.zh-CN.md#文件视图与列) |
| 打开带图片和样式的离线网页 | 双击 HTML，默认浏览器会加载包内的 CSS、脚本、字体和图片。只打开来源可信的网页，浏览期间保持压缩包打开。[网页资源](docs/guide.zh-CN.md#浏览包内网页) |

<details>
<summary>查看多页 PDF、图片缩略图和工程文件的预览范围</summary>

![在浅色界面中预览包内的多页 PDF](docs/foldarc-light.png)

![在深色界面中用图标视图浏览图片](docs/foldarc-dark.png)

Windows 优先使用系统 PDF 渲染器，其他平台可安装 Poppler。SVG、SVGZ 支持文字、渐变和复用图形。PPTX、XLSX、VSDX、ASCII DXF、KiCad 和 Gerber 提供部分预览，图层、标注和版式请用原应用核对。可选用本机的 LibreOffice 或 KiCad。[预览说明](docs/guide.zh-CN.md#预览) · [视图面板](docs/view-panel.png)

</details>

## 解压和打包

- **[智能解压](docs/guide.zh-CN.md#智能解压)**　`相册.zip` 里已经有一个顶层 `相册/` 时，直接保留这个目录。若顶层散落着多张照片，叠卷会建一个 `相册/` 收好它们。遇到重名自动编号。
- **[从剪贴板打包](docs/guide.zh-CN.md#粘贴到压缩包)**　在 Windows 新建压缩包时按 `Ctrl+V`，把截图、文字、文件和文件夹加入同一份清单。在路径栏中编辑保存位置和文件名。
- **[资源管理器集成](docs/guide.zh-CN.md#windows-资源管理器)**　在 Windows 版叠卷的「设置 → 压缩与解压」中按需启用[ZIP 目录预览](docs/zip-preview.png)和右键压缩。若 Windows 拒绝注册未签名的新版菜单包，可启用经典右键菜单。

可创建 ZIP、7Z、RAR、ISO、TAR 系列等格式。7Z 使用 LZMA2。内置 RAR5 仅支持存储，要压缩 RAR 需另装 RAR 命令行工具。ZIP / CBZ 加密使用 AES-256，文件名仍可见，单个源文件上限为 120 MiB。[格式与算法](docs/guide.zh-CN.md#格式) · [分卷与镜像](docs/guide.zh-CN.md#分卷镜像与文件关联)

## 文件工作台

在 Windows 上，选中文件后从这一行的任意位置拖到标题栏的「文件工作台」，稍停就能带着它们切换视图。从其他程序拖进来也一样。想回去，移开再拖回同一位置。叠卷会尽量恢复上次浏览的目录和选择。

同一个 ZIP，拖到工作台目录树的空白处就能打开，拖到「文件中转站」就能收下整包，拖到「剪切板」可把文件位置记入历史。已经打开的压缩包也能直接拖动左侧包名。[查看操作说明](docs/guide.zh-CN.md#文件工作台)

在 Windows 上，选中文件按 `空格` 就能快速查看，方向键连续翻看，`Esc` 回到列表。右侧预览栏收起来也能用。`Alt+Enter` 查看属性，选中本地文件、文件夹或磁盘时会打开 Windows 属性页，选中包内文件时会显示包内位置和压缩前后的大小。需要系统扩展时按 `Shift+F10`。

右击本地文件可直接操作，选中多项后用「整理」批量复制或移动，用「压缩」合并打包或分别生成 ZIP。在 Windows 上误删了文件，可以按 `Ctrl+Z` 还原当前窗口最近一次移入回收站的项目。[删除与回收站](docs/guide.zh-CN.md#删除与回收站)

点标题栏的「文件工作台」，可以直接使用剪切板和中转站，不用先创建压缩包。把一个文件夹或压缩包拖到左侧目录树，直接打开。把几份资料一起拖过去，叠卷会新建一份草稿。拖动左侧入口可以调整顺序。

在本地资源管理器中，把几份文件拖到左侧目标文件夹，稍停即可在右侧查看里面的内容。确认位置后松手，选择复制或移动。

按 `Ctrl+O` 一次打开多个压缩包，再按 `Ctrl+N` 建一份草稿。每个包都在左侧目录树里有自己的入口，目录结构相似的包会排在一起。切到另一个包查资料，再切回来，刚才浏览的目录和待保存的修改都还在。

按 `Ctrl+L` 粘贴 `D:\资料.zip\图纸`，直接进入包内的「图纸」目录。点「目录」旁的文件夹加号，可以把本地项目文件夹和压缩包并排放在左侧。切回文件夹，仍停在刚才浏览的位置。

工具栏的「新建」可以在本地目录、草稿和已解锁的压缩包里创建文件夹、空 ZIP、文本、Markdown 和 Office 文档，也可以另起一份独立草稿。Windows 上，把 Office 文档拖进本地目录时选择复制或移动。想查看文档内部的 XML 和图片时，右击选择「以压缩包打开」。

已有包默认只读。解锁后可以增删、重命名和替换文件，按 `Ctrl+S` 保存。首次覆盖原包时会询问，也可以另存为。切回只读时，叠卷会询问如何处理未保存的修改。内层包保持只读，临时保留的草稿请在退出前保存。

### 复制过的内容和散落在不同目录的文件，也能直接打包

在 **设置 → 插件** 分别启用。两个官方插件都随程序提供，可以离线重装，默认关闭。

- **剪切板**　在 Windows 桌面版中，按日期、类型、文字片段或应用格式查找最近复制的内容。选中一项按 `Ctrl+C` 可以还原。文字直接显示摘要，预览里能选几句复制，也能一键取用全文。可选保留原始二进制格式。历史保存在本机，未加密。
- **文件中转站**　从本地文件夹或打开的压缩包选取文件放入，也可以拖入、按 `Ctrl+V` 粘贴。智能模式引用稳定的本地原件，包内文件和截图保存副本。原件可能被删除时，请先选「始终保存副本」。更新程序沿用原记录，保留期限和容量限制仍生效。选好后直接「压缩所选」，也可加入已有草稿。

![叠卷设置中的工作台插件、已添加的评审资料与预览插件](docs/plugins.png)

**自定义文件预览**　从 1.6.2 起，可在「设置 → 插件」安装 [Hex View](docs/examples/hex-preview.faplug)。启用后，选中本地或压缩包内的 `.bin` 文件就能读取开头的十六进制数据。[示例源码与插件接口](docs/plugins.zh-CN.md)

还需要独立存放的一组文件？下载[评审资料示例](docs/examples/review-shelf.json)，把 JSON 拖进「设置 → 插件」并启用，就会多一个独立入口。

[查看保留期限与清理方式](docs/guide.zh-CN.md#官方插件) · [开发接口与清单校验](docs/plugins.zh-CN.md)

## 构建与贡献

从仓库根目录执行 `go test ./...` 和 `go vet ./...`。Windows 使用 `./build.ps1`，Linux 和 macOS 还要[编译 Qt 窗口](docs/native-desktop.zh-CN.md)。工具链、项目结构和发布验证见[贡献指南](CONTRIBUTING.md)。

[问题反馈](https://github.com/jensentsts/FoldArc/issues)　·　[性能测试](docs/performance.md)　·　[安全反馈](SECURITY.md)　·　[版本记录](https://github.com/jensentsts/FoldArc/releases)

## 致谢与许可

叠卷采用 [MIT + NO CLAUDE（MITNC-1.0）](LICENSE)。Windows 版基于果核团队开源的 [Core UI v1.9.0](https://github.com/ghboke/core-ui/tree/v1.9.0)。感谢 [ghboke](https://github.com/ghboke) 和所有贡献者。叠卷独立维护，与果核团队无隶属关系。依赖的版权与许可见 [THIRD_PARTY.txt](THIRD_PARTY.txt)。
