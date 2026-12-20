# 原生桌面开发与验收

本页描述当前开发分支。已发布的 1.7.0 安装包不会随源码变化。

## 在 macOS 或 Linux 启动

准备对应架构的编译器、CMake 和 Qt 6.2 或更高版本的 Widgets 开发包。Ubuntu 可安装 `qt6-base-dev`，Wayland 会话还需 `qt6-wayland`。macOS 使用 Homebrew 的 Qt 时，可设置 `export CMAKE_PREFIX_PATH="$(brew --prefix qt)"`。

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
- 两个分支复用相同的 `src/native`。改动命令名、条目 ID 或帧结构时，同时更新两个后端并验证。当前原生宿主仍需补齐 Windows 的插件界面、高级预览和跨窗口标签接管。
- Windows 的菜单在 `src/windows/menu_toolbar.patch` 中扩展布局。连续的首组 `data-toolbar="true"` 项共享一行，图标、启用状态和点击事件仍由菜单项定义。打包时一并更新 core-ui.dll。
- “压缩所选”收集当前可见分栏的两份选区，按面板顺序去重。删除、剪切和重命名只使用当前操作目标。
- `foldarc --select 路径1 路径2` 定位同一父目录的项目。Windows 还可用 `/select,`，带空格的路径请加引号。压缩和解压后的查看方式由设置决定，不注册系统默认文件管理器。

## 验收

在临时目录准备一个子目录和一个小文件。用独立构建目录启用 `-DFOLDARC_UI_TEST=ON`，将后端与测试宿主放在一起，以 `QT_QPA_PLATFORM=offscreen ./foldarc 临时目录` 运行。测试宿主检查可见列表，选中首项、取消选择，输出 desktop.png 并退出。发布构建关闭该选项。

Windows 的 Rust 自检可设置 `FOLDARC_SMOKE_MENU_ONLY=1`，运行 `foldarc.exe --check-ui 新目录`，核对单选、多选截图与实际选区数。多选时不提供重命名。继续检查普通文件夹右键、新标签页、叠放和水平分栏、焦点交换、重复路径，以及压缩后重新打开 ZIP 的实际条目。
