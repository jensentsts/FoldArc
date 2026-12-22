# 叠卷 · FoldArc

像打开文件夹一样浏览、编辑压缩包。Windows、macOS 和 Linux 都使用原生桌面窗口。

**正式版 1.7.2**　·　[更新记录](CHANGELOG.md)　·　[参与开发](CONTRIBUTING.md)　·　[MITNC-1.0](LICENSE)

## 下载 1.7.2

| 平台 | 安装版 | 便携版 |
| --- | --- | --- |
| Windows x64 | [EXE](https://github.com/jensentsts/FoldArc/releases/download/v1.7.2/FoldArc-Rust-1.7.2-windows-x64-setup.exe) | [ZIP](https://github.com/jensentsts/FoldArc/releases/download/v1.7.2/FoldArc-Rust-1.7.2-windows-x64.zip) |
| macOS · Apple Silicon | [PKG](https://github.com/jensentsts/FoldArc/releases/download/v1.7.2/FoldArc-Rust-1.7.2-macOS-arm64.pkg) | [ZIP](https://github.com/jensentsts/FoldArc/releases/download/v1.7.2/FoldArc-Rust-1.7.2-macOS-arm64.zip) |
| macOS · Intel | [PKG](https://github.com/jensentsts/FoldArc/releases/download/v1.7.2/FoldArc-Rust-1.7.2-macOS-x64.pkg) | [ZIP](https://github.com/jensentsts/FoldArc/releases/download/v1.7.2/FoldArc-Rust-1.7.2-macOS-x64.zip) |
| Linux · x64 | [DEB](https://github.com/jensentsts/FoldArc/releases/download/v1.7.2/FoldArc-Rust-1.7.2-linux-x64.deb) | [TAR.GZ](https://github.com/jensentsts/FoldArc/releases/download/v1.7.2/FoldArc-Rust-1.7.2-linux-x64.tar.gz) |
| Linux · ARM64 | [DEB](https://github.com/jensentsts/FoldArc/releases/download/v1.7.2/FoldArc-Rust-1.7.2-linux-arm64.deb) | [TAR.GZ](https://github.com/jensentsts/FoldArc/releases/download/v1.7.2/FoldArc-Rust-1.7.2-linux-arm64.tar.gz) |

- **Windows 11 新版右键菜单**　安装时可勾选启用。便携版请先完整解压到固定目录，打开「设置 → 压缩与解压 → Win11 新版菜单 → 启用 / 修复」。同目录升级会刷新此前已启用的 Rust 菜单。移动便携版前请先在原目录移除菜单。若系统不允许注册未签名的菜单包，可单独启用经典菜单，在「显示更多选项」中使用。
- **macOS 14 及以上**　PKG 安装到「应用程序」，ZIP 解压后打开「FoldArc Rust」。应用采用本地签名，未经 Apple 公证。
- **Linux**　DEB 按 Ubuntu 24.04 环境构建。安装后从应用菜单启动或运行 `foldarc-rust`。TAR.GZ 解压后运行 `./FoldArc-Rust/foldarc`。便携版也需要系统的 Qt 6 Widgets、SVG、Network 和桌面平台插件。
- **桌面界面**　macOS 和 Linux 版使用 Qt 6 Widgets，详见[桌面构建](docs/native-desktop.zh-CN.md)。

[1.7.2 源码](https://github.com/jensentsts/FoldArc/tree/v1.7.2) · [SHA-256 校验清单](https://github.com/jensentsts/FoldArc/releases/download/v1.7.2/FoldArc-Rust-1.7.2-SHA256.txt) · [发行说明与全部附件](https://github.com/jensentsts/FoldArc/releases/tag/v1.7.2)

## 从 Go 版迁移

从 1.7.2 起，`main` 只维护 Rust 版。**Go 1.7.1（Legacy）** 为最终版，保留[源码归档](https://github.com/jensentsts/FoldArc/tree/legacy-go)、[许可修订版源码](https://github.com/jensentsts/FoldArc/tree/v1.7.1-go-mitnc)、[两种许可的下载](https://github.com/jensentsts/FoldArc/releases/tag/v1.7.1)和[旧版使用手册](https://github.com/jensentsts/FoldArc/blob/legacy-go/docs/guide.zh-CN.md)。使用 Git 检出 `legacy` 标签可复现 Go 最终版。

Windows 安装版使用独立的 FoldArc Rust 文件夹和开始菜单项，可与 Go 版并装。在 Windows「已安装的应用」里选择 FoldArc Rust 卸载。便携版请完整解压到独立目录。两版的用户数据分开保存，卸载时保留。资源管理器集成按需启用，同一时间只能选一个 ZIP 预览处理程序。安装程序未签名。

## 像打开文件夹一样处理压缩包

**叠卷 Rust 版** 把文件管理器、压缩包和临时收集的资料放在同一个工作台里。试试把几个项目的旧版压缩包一起打开，从中转站挑几项做一份新的交付包。切走时，草稿里的文件、格式、密码和保存位置会留在各自的标签里。

| 操作 | 当前实现 |
| --- | --- |
| 打开和切换 | Ctrl+O 打开文件或当前文件夹。批量打开时，根据目录结构把相近的包放在一起。可以拖动标签调整顺序。 |
| 编辑与保存 | 已有包默认只读。解锁后可增删、改名、创建文档、调整压缩级别。Ctrl+S 保存，Ctrl+Shift+S 另存为。 |
| 组合资料 | 文件中转站可选择引用或复制。剪切板历史默认关闭，启用后按日期、类型和内容查找。 |
| 看内容 | 浏览包内目录和嵌套包，预览文本、图片、Office 文档和工作表、部分 DXF、Gerber 和 KiCad 图元。 |
| 扩展 | [开发指南](docs/plugins.zh-CN.md) 提供手动收集和 WebAssembly 预览两种接口，还有可以直接安装的示例。 |

### Windows 文件搜索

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

### 文档、图片与外部编辑

- 在 Excel 预览底栏切换工作表，或用 Ctrl+Page Up / Page Down 跳到相邻工作表。点放大镜进入文字视图，可跨表查找、选中和复制。展开预览后也可按 Ctrl+F，按 F3 或 Shift+F3 跳到下一处或上一处，按 Esc 回到原页。
- 预览 Word 时，正文按段落重新分页。识别到内嵌的 Excel 工作簿后，其工作表接在正文后面。无需启动本机 Office。
- 在地址栏、搜索框、重命名框或可选文字上右键，也可按 Shift+F10 打开编辑菜单。只读内容可复制和全选，密码框不提供复制或剪切。
- 按空格展开快速查看。文件名、格式和大小排在顶栏同一行。工作表从预览区左上角开始显示，表名和翻页控件都在底栏。
- 在文件夹或压缩包中用图标视图浏览照片缩略图。启用内置看图后，按方向键切图、按 R 旋转、按 Esc 返回。GIF 支持暂停和定位。Markdown 可切换排版与原文。
- 同一个压缩包可跟踪多份外部编辑副本。右键选「检查全部修改」，确认后写入草稿，再决定是否保存压缩包。
- 左侧目录树可以分批展开同级目录。文件中转站可识别原文件在同一目录内的改名。
- 要复制旧版历史，在「设置 → 插件」中打开已启用的剪切板或文件中转站的设置，点「导入旧版记录」，分别选择可信的 `clipboard-v1` 或 `station-v1` 目录。只复制支持的文本、PNG 和已保存的普通文件副本。引用、目录和不兼容记录会跳过，原数据保持不变。

### 命令行

桌面版和命令行使用同一套 Rust 读写逻辑。支持 ZIP、7z、RAR、ISO、TAR 及多种压缩流。[格式表](rust/core/src/formats.rs) 和 [读写测试](rust/core/tests) 列出了具体覆盖范围。格式之间的写入、加密、单文件及多文件支持有差异。

```powershell
.\foldarc-cli.exe pack --volume 100M 交付.zip .\资料
.\foldarc-cli.exe list 交付.zip.001 --json
.\foldarc-cli.exe test 交付.zip.001
.\foldarc-cli.exe extract 交付.zip.001 .\验收
```

### 使用前请注意

- Windows x64 安装版和便携版使用原生桌面界面。重要归档在修改前请保留原件。在 macOS 和 Linux 上运行 `foldarc --desktop` 可启动原生界面，源码构建时也可使用 `foldarc-cli`。
- 配置与插件数据放在独立的 %LOCALAPPDATA%\FoldArc-Rust 目录，不自动导入 Go 版历史。剪切板历史在本机明文存储。不要在处理敏感信息时开启。
- 数字分卷为连续二进制流，编号从 .001 开始。传统 ZIP 分卷采用独立的分盘结构。读写时需要额外的整包临时空间。只读查看时也可能用到临时文件。暂不覆盖已有分卷。
- 内置文档预览最多读取 32 MiB，工作簿按非空区域分页，最多读取 10 万个单元格、4,096 个区域或 4 MiB 单元格文字。查找只覆盖已提取的内容。Word 支持手动分页和多个本地内嵌工作簿。Excel 优先显示已有结果，缺少缓存时可计算部分常用公式。PowerPoint 支持基础折线图和分组柱形图。预览不会执行宏。旧格式、复杂样式、图表和工程图可能只能显示部分内容。第三方预览插件仍只能读文件开头的 256 KiB。
- 可在插件设置中授权本机已有的 LibreOffice 或 KiCad 转换支持的文件。外部程序会读取临时副本，以当前用户权限运行。

## 原生桌面

macOS、Linux 使用 Qt 6 原生桌面窗口。首页、标签、分栏、路径和搜索框、浅色与深色主题使用叠卷的图标与布局。右键菜单支持快速压缩、定位文件和管理标签，保存后可直接复制文件或路径。构建步骤、平台差异及回归检查见[原生桌面开发与验收](docs/native-desktop.zh-CN.md)。

## 标签与分栏

- 在 Windows 上把目录标签拖出窗口，看到目录缩略图时松开，新窗口会落在鼠标所在的屏幕上。移入另一个叠卷窗口时，缩略图收起，松开即可合并。接收方确认打开后才移除原标签。按 Esc 取消拖动。
- 拖到文件区边缘可上下或左右分栏。分组只用浅底和细线连接，选中标签有底部强调线。点任意窗格会同步切换标签、路径和预览。
- 拖动两栏之间的分隔线，调整左右宽度或上下高度。每组标签在本次分栏期间保留各自的比例，双击分隔线恢复均分。
- 可从本地条目的右键菜单请求访达或 Linux 文件管理器定位。实际选中效果由文件管理器决定。
- Windows 设置页将底部空间用于正文。有进度的任务沿窗口底边绘制进度线，首页同样隐藏状态栏。

## 构建与测试

使用 Rust 1.93 或更高版本。在主分支根目录开发，运行 [桌面检查](docs/development-checklist.zh-CN.md)。构建过程无需 Go。

```powershell
cargo test --workspace --locked
cargo run --locked --bin foldarc-cli -- list rust --json
.\build.ps1 -CoreUiDll ..\build-staticcrt\core-ui.dll
.\dist\FoldArc\FoldArc.exe --check-ui .\ui-check
```

生成 Windows 安装包还需要 Inno Setup 6.5 或更高的 6.x 版本。完成上面的构建后，运行 `.\tools\setup.ps1`，安装程序将写入 `dist`。可用 -Payload 指定本次构建目录，用 -Compiler 指定 ISCC.exe。

打包需要 Windows SDK 的 x64 版 mt.exe 和 makeappx.exe。请配套使用本分支的 Core UI 渲染库，旧版 DLL 缺少输入框菜单接口。也可以在 Visual Studio 开发者终端中使用 CMake 和 Ninja 从源码构建渲染库。以下命令需要预先准备 Core UI 1.9.0 和 QuickJS NG 0.14.0 源码。

```powershell
.\build.ps1 -CoreUiSource ..\core-ui -QuickJsSource ..\quickjs
```

构建脚本默认输出到新的 dist/FoldArc 目录。可用 -OutDir 指定其他空路径。界面检查使用独立的新目录存放测试文件、截图和结果。

## 代码

[桌面交互约定与验收方法](docs/desktop.zh-CN.md)

- [rust/core](rust/core) 包含目录快照、排序、压缩包读写和路径校验。
- [rust/app](rust/app) 包含桌面入口、会话、后台任务和命令行。
- [src/ui](src/ui) 包含 Core UI 布局和图标资源。

### 构建有签名的 Windows 11 菜单

向 `build.ps1` 传入 `-MenuSigningThumbprint`，值为当前用户个人证书库中代码签名证书的 40 位指纹。构建脚本用该证书的主题同步包与激活程序的发布者，依次签名并验证扩展 DLL、激活程序和 MSIX。脚本不会导入证书。分发时应使用目标电脑信任的发布证书，不要分发本地测试密钥。省略该参数时生成未签名的开发包。

在解压目录运行 `FoldArc.exe --register-modern-menu` 注册，`FoldArc.exe --unregister-modern-menu` 移除。也可在「设置 → 压缩与解压」操作。注册后运行 `rust/winmenu/src/registered.rs` 开头说明的测试，验证系统代理、六种选区和实际压缩输出。

## 许可

从 1.7.1 许可修订版起，FoldArc 自有代码和文档采用源码可用许可 [MIT + NO CLAUDE（MITNC-1.0）](LICENSE)，标识为 `LicenseRef-MITNC-1.0`。

第 2 条不向 Anthropic 及该条列明的其他主体授权。独立用户可为自身的非 Anthropic 用途选择工具。再分发时须保留版权声明、许可声明及第 2 条，衍生作品同样受该条约束。完整条款以随包的 `LICENSE` 为准。

1.7.1 的 Go 与 Rust 许可修订包均在文件名中标明 MITNC。原发布包和原标签下的源码仍沿用随附的 MIT 许可。第三方组件适用[各自的许可](THIRD_PARTY.txt)。
