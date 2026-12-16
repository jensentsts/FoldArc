# 叠卷 · FoldArc | Rust 开发分支

从 [v1.6.2](https://github.com/jensentsts/FoldArc/releases/tag/v1.6.2) 开始迁移。日常使用请下载该正式版。此分支可独立构建，应用入口、界面控制、文件操作和命令行由 Rust 实现，沿用 Core UI 和原有 UIX 资源。构建和运行均无需 Go。

## 现在可以试什么

- 在 Windows 打开目录、进入子目录、返回上一级、切换工作台和查看文件预览。
- 打开已有压缩包，默认只读。新建草稿，添加文件，保存压缩包。
- 在命令行列出目录、读取内容、测试压缩包、打包和解压。内核覆盖 ZIP、7z、TAR 和 TAR.GZ，读写能力因格式而异。

迁移仍在进行。插件、剪切板历史、中转站、系统菜单、拖放、部分文件操作和设置尚未完整对齐。请用测试文件验证，保留原件。Windows 桌面端使用同目录的 core-ui.dll，其他平台目前验证内核和命令行。

## 构建与测试

```powershell
cargo test --workspace --locked
cargo run --locked --bin foldarc-cli -- list rust --json
.\build.ps1 -CoreUiDll ..\build-staticcrt\core-ui.dll
.\dist\FoldArc\FoldArc.exe --check-ui .\ui-check
```

使用叠卷 1.6.2 随附的 Core UI 渲染库。也可以在 Visual Studio 开发者终端中使用 CMake 和 Ninja 从源码构建渲染库。以下命令需要预先准备 Core UI 1.9.0 和 QuickJS NG 0.14.0 源码。

```powershell
.\build.ps1 -CoreUiSource ..\core-ui -QuickJsSource ..\quickjs
```

构建脚本默认输出到新的 dist/FoldArc 目录。可用 -OutDir 指定其他空路径。界面检查使用独立的新目录存放测试文件、截图和结果。

## 代码

- [rust/core](rust/core) 包含目录快照、排序、压缩包读写和路径校验。
- [rust/app](rust/app) 包含桌面入口、会话、后台任务和命令行。
- [src/ui](src/ui) 包含 Core UI 布局和图标资源。

[MIT License](LICENSE) · [第三方许可](THIRD_PARTY.txt)
