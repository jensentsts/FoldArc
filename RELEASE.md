## 叠卷 Rust 1.7.1 · 原生桌面与文件操作

**1.7.1 是 Go 与 Rust 同步发布的最后一版。Go 版至此停止开发，源码和历史下载保留。从 1.7.2 起只更新 Rust 版。** 本页提供 Rust 版，也可下载[Go 最终版](https://github.com/jensentsts/FoldArc/releases/tag/v1.7.1)。

### 主要变化

- macOS 和 Linux 改用原生桌面窗口，窗口控制键与标签在同一行。支持分栏、跨窗口拖动标签、文件预览和插件管理。
- 把文件夹拖到标签栏即可新建标签。右键菜单顶排固定为剪切、复制、粘贴、重命名、分享和删除。新增打开方式和应用扩展，实际选项由系统提供。
- 分栏压缩会合并两栏选区。压缩后可定位结果、复制文件或路径。压缩和解压可分别设置是否打开输出目录、使用叠卷还是系统文件管理器。
- 在预览里查看文件与文件夹属性。快速查看保留标签栏。可用方向键选择上一级目录、滚动文本，按 Ctrl+Shift+P 打开命令面板，macOS 用 ⌘⇧P。

### 选择下载

| 系统 | 处理器 | 安装版 | 便携版 |
| --- | --- | --- | --- |
| Windows 10 / 11 | x64 | `-setup.exe` | `.zip` |
| macOS 14 及以上 | Apple Silicon 选 arm64，Intel 选 x64 | `.pkg` | `.zip` |
| Linux | x64、arm64 | `.deb` | `.tar.gz` |

- Windows 安装程序未签名。便携版请完整解压，再启动 `FoldArc.exe`。Go 与 Rust 版请使用不同目录。
- macOS 应用使用本地签名，未经 Apple 公证。便携版解压后打开应用。
- Linux 版在 Ubuntu 24.04 上构建，需要 glibc 2.39 或更高版本。便携版需要系统提供 Qt 6 Widgets、SVG、Network 和桌面平台插件。请将主程序和窗口程序放在同一目录。

[使用说明](https://github.com/jensentsts/FoldArc/blob/v1.7.1-rust/README.md) · [功能与快捷键](https://github.com/jensentsts/FoldArc/blob/v1.7.1-rust/docs/features.zh-CN.md)
