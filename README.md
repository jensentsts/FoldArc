# <img src="src/ui/assets/mark-small.svg" width="40" height="40" align="absmiddle" alt=""> 叠卷 · FoldArc

[![Release](https://img.shields.io/github/v/release/jensentsts/FoldArc?color=2864d1&style=flat-square)](https://github.com/jensentsts/FoldArc/releases/latest) [![License](https://img.shields.io/github/license/jensentsts/FoldArc?color=397adc&style=flat-square)](https://github.com/jensentsts/FoldArc/blob/main/LICENSE) [![Stars](https://img.shields.io/github/stars/jensentsts/FoldArc?color=e3a008&logo=github&style=flat-square)](https://github.com/jensentsts/FoldArc/stargazers) [![Downloads](https://img.shields.io/github/downloads/jensentsts/FoldArc/total?color=8455ce&style=flat-square)](https://github.com/jensentsts/FoldArc/releases) [![Build](https://img.shields.io/github/actions/workflow/status/jensentsts/FoldArc/preview.yml?branch=main&label=build&style=flat-square)](https://github.com/jensentsts/FoldArc/actions/workflows/preview.yml) [![Windows UI · Core UI v1.9.0](https://img.shields.io/badge/Windows%20UI-Core%20UI%20v1.9.0-2563eb?style=flat-square)](https://github.com/ghboke/core-ui/tree/v1.9.0)

**简体中文**　·　[English](docs/README.en.md)　·　[日本語](docs/README.ja.md)

像浏览文件夹一样打开压缩包。单击预览，双击打开，还可以进入嵌套压缩包、拖出文件、连续看图。

**副本清理**　打开包内文档后，叠卷会在退出前检查文件是否仍被占用、内容有没有改动。保存并关闭文档后，可以写回、另存或清理工作副本。外部看图、复制和拖出留下的临时文件，可在「设置 → 密码与缓存」中集中清理。[查看清理范围](docs/guide.zh-CN.md#副本清理)

**1.6 本地测试版**　按 `Ctrl+O` 批量打开压缩包，按 `Ctrl+N` 在同一个窗口新建草稿。已有包默认只读，解锁后可修改，按 `Ctrl+S` 保存。[使用压缩包工作区](docs/guide.zh-CN.md#压缩包工作区)

**[下载 1.5.3](https://github.com/jensentsts/FoldArc/releases/tag/v1.5.3)**　·　[使用手册](docs/guide.zh-CN.md)　·　[格式支持](docs/guide.zh-CN.md#格式)　·　[命令行](docs/guide.zh-CN.md#命令行)　·　[参与开发](CONTRIBUTING.md)

![叠卷详细信息视图，右侧直接阅读压缩包内的多页 PDF](docs/foldarc-light.png)

## 下载与安装

| 系统 | 处理器 | 安装包 | 便携版 |
| --- | --- | --- | --- |
| Windows 10 / 11 | x64 | [SETUP.EXE](https://github.com/jensentsts/FoldArc/releases/download/v1.5.3/FoldArc-1.5.3-windows-x64-setup.exe) | [ZIP](https://github.com/jensentsts/FoldArc/releases/download/v1.5.3/FoldArc-1.5.3-windows-x64.zip) |
| macOS | Apple Silicon | [PKG](https://github.com/jensentsts/FoldArc/releases/download/v1.5.3/FoldArc-1.5.3-macOS-arm64.pkg) | [ZIP](https://github.com/jensentsts/FoldArc/releases/download/v1.5.3/FoldArc-1.5.3-macOS-arm64.zip) |
| macOS | Intel | [PKG](https://github.com/jensentsts/FoldArc/releases/download/v1.5.3/FoldArc-1.5.3-macOS-x64.pkg) | [ZIP](https://github.com/jensentsts/FoldArc/releases/download/v1.5.3/FoldArc-1.5.3-macOS-x64.zip) |
| Debian / Ubuntu | x64 | [DEB](https://github.com/jensentsts/FoldArc/releases/download/v1.5.3/FoldArc-1.5.3-linux-x64.deb) | [TAR.GZ](https://github.com/jensentsts/FoldArc/releases/download/v1.5.3/FoldArc-1.5.3-linux-x64.tar.gz) |
| Debian / Ubuntu | ARM64 | [DEB](https://github.com/jensentsts/FoldArc/releases/download/v1.5.3/FoldArc-1.5.3-linux-arm64.deb) | [TAR.GZ](https://github.com/jensentsts/FoldArc/releases/download/v1.5.3/FoldArc-1.5.3-linux-arm64.tar.gz) |

Windows 10 1709 及以上版本和 Windows 11 支持原生界面。安装向导提供简体中文、英语和日语。便携版需解压完整目录，Windows 11 右键菜单可在设置中单独启用。

macOS 和 Linux 版在默认浏览器中打开本地界面。文件在本机处理。Windows 安装程序未签名，macOS 版未使用 Developer ID 签名且未经 Apple 公证。[安装说明与依赖](docs/guide.zh-CN.md#下载与安装)

## 直接在压缩包里操作

| 想做什么 | 操作 |
| --- | --- |
| 找到文件 | 展开目录树，点击路径段，或按 `Ctrl+F` 搜索。鼠标侧键可前进、后退 |
| 调整文件列表 | 拖动列边界调宽，拖动标题换序。右击表头选择列，点击「类型」排序 |
| 看图和读文档 | 图标视图直接显示缩略图。双击默认使用外部看图，可在「设置 → 看图」切换。文档支持分页和缩放 |
| 离线网页 | 双击 HTML 在默认浏览器中打开，加载包内样式、脚本、字体和图片。浏览时保持压缩包打开 |
| 解压或编辑 | 智能解压自动判断是否创建外层目录。外部修改可选择写回、另存或保留副本 |
| [制作压缩包](docs/guide.zh-CN.md#新建压缩包的文件列表) | 点「＋」混选文件与文件夹，点「加入清单」返回。按 Ctrl+L 编辑保存路径和文件名，可随时前进、后退 |
| 从剪贴板新建 | Windows 新建压缩包页面按 Ctrl+V，直接添加文件、文件夹、截图或文字 |
| 创建与分卷 | 支持 ZIP、7Z、RAR、ISO、TAR 系列和单文件压缩流。[算法与分卷限制](docs/guide.zh-CN.md#格式) |

<details>
<summary>深色模式与图标视图</summary>

![深色界面下的图标视图](docs/foldarc-dark.png)

</details>

### 预览能力

单击 ZIP、7Z、RAR、ISO 或 TAR 等压缩包，可以在右栏逐层浏览目录、翻页和查看文件大小。Windows 资源管理器的 ZIP 目录树预览可在设置中单独启用。[ZIP 预览示例](docs/zip-preview.png) · [视图面板](docs/view-panel.png)

**占用视图**　点「占用」按解压后大小排序，查看文件夹和文件占当前目录的比例。[占用视图示例](docs/archive-usage.png)

右侧预览显示修改时间。SVG 和 SVGZ 支持文字、渐变、复用图形和缩放。Windows 版优先使用系统 PDF 渲染器。其他平台可安装 Poppler。内置简化预览支持 PPTX、XLSX、VSDX、ASCII DXF、KiCad 和 Gerber 的部分内容。**简图可能省略图层、标注或版式，核对工程细节请用原应用打开。** LibreOffice 与 KiCad 可按需启用，安装包不捆绑这两个程序。[预览范围](docs/guide.zh-CN.md#预览)

## 构建与贡献

从仓库根目录执行 `go test ./...` 和 `go vet ./...`。Windows 使用 `./build.ps1`，Linux 和 macOS 使用 `go build -trimpath ./src/foldarc`。工具链、项目结构和发布验证见[贡献指南](CONTRIBUTING.md)。

[问题反馈](https://github.com/jensentsts/FoldArc/issues)　·　[性能测试](docs/performance.md)　·　[安全反馈](SECURITY.md)　·　[版本记录](https://github.com/jensentsts/FoldArc/releases)

## 致谢与许可

叠卷以 [MIT 许可](LICENSE) 开源。Windows 版基于果核团队开源的 [Core UI v1.9.0](https://github.com/ghboke/core-ui/tree/v1.9.0)。感谢 [ghboke](https://github.com/ghboke) 和所有贡献者。叠卷独立维护，与果核团队无隶属关系。依赖的版权与许可见 [THIRD_PARTY.txt](THIRD_PARTY.txt)。
