# 原生桌面开发与验收

本页描述 1.7.1 的原生桌面构建。1.7.1 是 Go 版的最后一个版本。请先看[功能清单](features.zh-CN.md)和[开发清单](development-checklist.zh-CN.md)。

## 在 macOS 或 Linux 启动

准备对应架构的编译器、CMake 和 Qt 6.2 或更高版本的 Widgets、SVG 开发包。Ubuntu 可安装 `qt6-base-dev qt6-svg-dev`，Wayland 会话还需 `qt6-wayland`。macOS 使用 Homebrew 的 Qt 时，可设置 `export CMAKE_PREFIX_PATH="$(brew --prefix qt)"`。

```sh
cmake -S src/native -B build/native -DCMAKE_BUILD_TYPE=Release
cmake --build build/native --parallel 2
cargo build --locked -p foldarc --bin foldarc
cp target/debug/foldarc build/native/
build/native/foldarc
```

主程序以私有管道启动同目录的 `foldarc-desktop`。Linux 上 Rust 的 DEB 统一使用 `foldarc-rust` 和 `foldarc-rust-desktop`，两版可同时安装。便携版要保留两个程序。Linux 便携包依赖系统 Qt 运行库。macOS 打包任务通过 macdeployqt 收集依赖，保留 Finder 启动器，采用临时签名。

## 组件边界

- 业务会话维护目录、标签、分栏、选区、压缩任务与偏好。原生窗口按顺序发送每行一个 JSON 命令，收到一帧后才发送下一条。标准输出仅写协议数据。
- 两个分支复用相同的 `src/native`。改动命令名、条目 ID 或帧结构时，同时更新两个后端并验证。原生窗口共用 `settings.h` 插件管理、`reader.h` 分页预览和 `tab_transfer.h` 标签交接。打开两个工作树时，从改动源运行 `python tools/desktop.py --sync`。
- Windows 的菜单在 `src/windows/menu_toolbar.patch` 中扩展布局。连续的首组 `data-toolbar="true"` 项共享一行，图标、启用状态和点击事件仍由菜单项定义。打包时一并更新 core-ui.dll。
- “压缩所选”收集当前可见分栏的两份选区，按面板顺序去重。删除、剪切和重命名只使用当前操作目标。
- `foldarc --select 路径1 路径2` 定位同一父目录的项目。Windows 还可用 `/select,`，带空格的路径请加引号。压缩和解压后的查看方式由设置决定，不注册系统默认文件管理器。

## 1.7.1 的交互约定

- 两个后端共用 `src/native`、`src/ui/icons.json` 和应用图标。桌面程序把这些资源直接编入可执行文件。主题颜色和共有尺寸集中在 `src/ui/desktop.json`，控件样式在 `desktop.qss` 和 `desktop.uix.in`。尺寸使用 Qt 逻辑像素，绘制由 Qt 根据屏幕缩放换算。
- 标题区高 36，标题按钮为 46 × 36，标签槽最宽 196。导航行高 43，命令行高 46。窗口控制键、标签和标题动作放在同一行，窗口名称保留给系统任务切换。路径和搜索框共用 Field，路径框获得焦点时将复制切换为转到。分栏按钮独立占位。首页不显示底栏。
- `caption.h` 只接管顶栏空白区的窗口拖动和双击，平台代码处理双击行为与窗口键。macOS 使用 AppKit 全尺寸内容区，透明标题栏保留原生三键，用按钮的实际边界让出左侧空间。Linux 使用客户端装饰，读取 KDE 或 GTK 的按键布局，缺省靠右。移动和边缘缩放分别调用 `startSystemMove` 和 `startSystemResize`，关闭调用主窗口已有的检查逻辑。
- 文件右键菜单顶排依次为剪切、复制、重命名、共享、移入回收站，每个位置 52 × 38。多选时重命名置灰。树节点和文件夹支持在新标签页、新窗口打开。空白位置提供新建文件夹、粘贴、选择、排序及面板开关。压缩包菜单提供解压、校验和编辑操作。
- macOS 通过 AppKit 提供打开方式与共享，Linux 通过桌面门户和邮件撰写程序提供系统操作。可用性受桌面会话影响。业务会话不绑定某个文件管理器。
- 选择文件后可以快速压缩为 ZIP 或 7Z，也可先建立清单再保存。新包完成后，可直接定位、拖出、复制文件、复制路径或打开更多操作。快速压缩和普通保存都应给出实际生成的文件名。定位同一目录的新文件时须在选中前更新目录内容。
- 添加到现有包时先点击编辑，再添加、另存并校验。文件菜单只移除包内条目。磁盘上的源文件仍保留。

## 验收

运行 `bash tools/test-native.sh 后端可执行文件 空的临时构建目录`。脚本通过 CMake 单独构建带 `FOLDARC_UI_TEST` 的宿主，配置和样本放在临时目录内。发布宿主不启用此选项。

检查目录预览的文件数、文件夹数和大小，以及目录行的类型与日期、单选与多选菜单、键盘勾选和取消、分栏与关闭其他标签、ZIP 快速压缩、定位输出、重新打开、解锁、添加、另存和校验。脚本另用 Python 读取两个 ZIP，核对原包未变及另存包的内容。还需检查 DOCX 的中文原始画面和表格、插件停用再启用、新进程接管标签后的选区、标题栏系统按键及资源采样。截图包含浅色、深色、菜单、分栏、压缩结果与首页。检查按钮尺寸时要同时检查所在父控件是否完整容纳它。

GitHub Actions 在 macOS 上调用 Finder 显示临时文件，在 Linux 用独立 D-Bus 会话检查 FileManager1。离屏窗口测试不能验证真实桌面拖动、原生分享弹窗、物理屏幕缩放和窗口管理器的动画。

Windows Rust 自检可设置 `FOLDARC_SMOKE_MENU_ONLY=1`，运行 `foldarc.exe --check-ui 新目录` 核对单选、多选菜单。Windows 打包须带上应用了菜单补丁的 core-ui.dll。
