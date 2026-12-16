# 叠卷 · FoldArc | Rust 开发分支

从 [v1.6.2](https://github.com/jensentsts/FoldArc/releases/tag/v1.6.2) 开始迁移。日常使用请下载该正式版。此分支可独立构建，应用入口、界面控制、文件操作和命令行由 Rust 实现，沿用 Core UI 和原有 UIX 资源。构建和运行均无需 Go。

## 像打开文件夹一样处理压缩包

**Rust 预览版 4** 把文件管理器、压缩包和临时收集的资料放在同一个工作台里。试试把几个项目的旧版压缩包一起打开，把常用文件夹加到左栏，再从中转站挑几项做一份新的交付包。切走时，草稿里的文件、格式、密码和保存位置会留在各自的标签里。

| 操作 | 当前实现 |
| --- | --- |
| 打开和切换 | Ctrl+O 打开文件或当前文件夹。批量打开时，根据目录结构把相近的包放在一起。可以拖动标签调整顺序。 |
| 编辑与保存 | 已有包默认只读。解锁后可增删、改名、创建文档、调整压缩级别。Ctrl+S 保存，Ctrl+Shift+S 另存为。 |
| 组合资料 | 文件中转站可选择引用或复制。剪切板历史默认关闭，启用后按日期、类型和内容查找。 |
| 看内容 | 浏览包内目录和嵌套包，预览文本、图片、Office 正文、部分 DXF、Gerber 和 KiCad 图元。 |
| 扩展 | [开发指南](docs/plugins.zh-CN.md) 提供手动收集和 WebAssembly 预览两种接口，还有可以直接安装的示例。 |

### 预览版 4 新增

- 拖文件到另一个叠卷窗口时通过 Windows OLE 交接。悬停目录可查看目标，悬停标题栏的工作台或资源管理器按钮可以切换。拖回原处会取消。
- 在「设置 → 密码与缓存」使用一次性密码打开压缩包、选择临时目录、查看占用。手动清理只处理本次运行创建且符合清理条件的副本，保留剪切板、中转站和正在使用的嵌套包。
- 单击音视频文件后可在预览栏播放、暂停、拖动进度和调节音量。可播放格式取决于 Windows 解码器。本地文件预览上限 96 MiB，读取包内等非本地媒体时上限 32 MiB。
- 「设置 → 压缩与解压」可将预览版加入 Windows 默认应用候选，或在经典右键菜单启用单个文件、文件夹的「用叠卷压缩」。两项均由你手动开启，最终的默认应用由 Windows 设置选择。移动便携目录之前，请先在同页移除已启用的集成。

### 这版可以这样试

- 在文件管理器里单击 ZIP，直接在右侧浏览目录，按占用找大文件。双击压缩包进入工作台，点标题栏「首页」旁的分栏图标就能回到原目录。
- 用鼠标侧键或 Alt + 左右方向键前进后退。Ctrl + L 编辑路径，输入文件夹或压缩包地址即可跳转，输入普通文件路径可定位该文件。
- 右键点文件夹、多选项和空白处，菜单会跟着对象变化。试试「整理」里的复制路径，也可以在空白处切换排序和视图。
- 新建压缩包后切到只读，可以暂时锁定草稿。移除中转站记录时，确认框会说明原文件是否保留。
- 将光标移到首页卡片或设置里的主题选项上。在「关于叠卷」里点三下图标，还有一个小彩蛋。

### 命令行

桌面版和命令行使用同一套 Rust 读写逻辑。支持 ZIP、7z、RAR、ISO、TAR 及多种压缩流。[格式表](rust/core/src/formats.rs) 和 [读写测试](rust/core/tests) 列出了具体覆盖范围。格式之间的写入、加密、单文件及多文件支持有差异。

```powershell
.\foldarc-cli.exe pack --volume 100M 交付.zip .\资料
.\foldarc-cli.exe list 交付.zip.001 --json
.\foldarc-cli.exe test 交付.zip.001
.\foldarc-cli.exe extract 交付.zip.001 .\验收
```

### 试用前请注意

- 此分支仍在移植。请使用测试文件并保留原件。桌面端仅支持 Windows，macOS 和 Linux 通过命令行使用内核。
- 配置与插件数据放在独立的 %LOCALAPPDATA%\FoldArc-Rust 目录，不自动导入正式版历史。剪切板历史在本机明文存储。不要在处理敏感信息时开启。
- 分卷为连续二进制流，编号从 .001 开始。读写时需要额外的整包临时空间。只读查看时也可能用到临时文件。暂不覆盖已有分卷。
- 工程图只显示部分几何元素，文档预览提取正文，预览输入上限为 256 KiB。完整排版、安装器、Windows 11 新版菜单与资源管理器 ZIP 预览扩展仍在迁移。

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
