# 叠卷桌面开发清单 · 1.7.2

[功能清单](features.zh-CN.md) · [构建原生窗口](native-desktop.zh-CN.md)

## 生成与检查

在 Rust 主分支 main 的项目根目录运行。主程序、菜单与 ZIP 预览继承根 Cargo.toml 的工作区版本。生成器只写当前检出目录中的桌面布局、Windows 资源与 Shell 版本字段。

~~~sh
python tools/desktop.py
python tools/desktop.py --check
git diff --check
~~~

更新记录维护在 [releases.json](../rust/app/src/releases.json)。每个正式版本只有一条记录。预览构建放在所属版本的 builds 数组内，保留日期和提交。Windows 与 Qt 宿主都使用 [Rust 中的同一份解释逻辑](../rust/app/src/releases.rs)。测试覆盖排序、三语详情和 1.6.2 的 15 个原始版本。更新版本时同时维护 [CHANGELOG](../CHANGELOG.md) 和发布说明。

| 改动 | 修改入口 | 需要验证的联动 |
| --- | --- | --- |
| 字体、尺寸、主题 | `src/ui/desktop.json`，Windows 样式模板 `src/ui/desktop.uix.in` | 自动生成 `src/native/design.h` 和 `src/ui/main.uix` 指定区块。检查深浅色、窄窗口、放大与悬停。标题动作 46 × 36，标签最大宽 196，输入框高 34，表头高 38 |
| 新组件与视觉反馈 | `src/native/appearance.h`、`layout.h`、`desktop.qss`、`src/ui/icons.json` | 复用输入框、图标、焦点和禁用状态。窗口三键、标签、应用动作共用一行。标题空白区拖窗口，标签区拖标签，窗口键仅触发窗口命令。系统已有按钮时复用并避让 |
| 命令与状态 | Rust `rust/app/src/portable.rs`，窗口 `src/native/main.cpp` | 共用操作名和帧字段，标明所有者、忙碌、取消、失败和无数据行为。用稳定的标签与条目 ID 定位，显示文本不充当标识 |
| 文档与插件 | `src/native/reader.h`、`settings.h`，Rust 解析器和插件注册表 | 文档页用有界的填充、线段、正文与图片命令。检查中文、空页、表格、分页、关闭预览和快速切换，过期结果不得覆盖当前项 |
| 跨窗 | `src/native/tab_transfer.h` 与Rust 标签快照 | 拖动只携带短期随机票据。通过当前用户本地连接接收快照。核对回执、超时、上限、同目录两栏的独立状态 |
| 平台能力 | `src/native/platform.h`、`mac.mm`、`linux.cpp` 和 Windows 系统适配 | 由宿主提供控制键位置、安全区、缩放、打开方式和分享。平台依赖放在适配层，菜单根据能力和选区决定状态 |

共用布局、资源和原生窗口代码不会自动实现新的后端能力。业务行为在 Rust 统一实现，按宿主运行协议与交互回归。Windows 保留原生 Core UI，macOS 与 Linux 共用一个 Qt Widgets 宿主。

## 顶栏与窗口模式

1. [宿主接入约定](../src/platform/README.md)约束窗口控制区和系统保留区域。标题、标签、顶栏动作共用一排。避免额外系统标题行、重复窗口键和重复安全区留白。
2. 检查首页、单标签、多标签、窄窗口、深浅主题、缩放和全屏进出。检查图标、标签、窗口操作的点击区。拖动空白处、拖动标签、边缘调整大小应互不干扰。窗口关闭须经过忙碌和未保存检查。
3. Android 与 HarmonyOS 接入时，分别验收手机竖横屏、分屏、平板自由窗口、系统状态栏与挖孔、手势导航和软键盘。切换窗口模式后重新测量可用区域。移动端目前仅有接入示例。

## 接入键盘操作与预览

- 新增命令时，先让鼠标、菜单和快捷键共用同一个动作及可用条件。Windows 在 UIX 使用现有按钮角色，定制按钮用 `class="command"`、可读标题和点击动作。Qt 使用带名称的 QAction 绑定 QToolButton。插件通过宿主提供的按钮接入。不要给按键提示另写一套业务回调。
- `src/native/access_keys.h` 按稳定标识分配按键，Qt 可通过 `accessKey` 属性指定标识。保留 Y 前缀处理冲突。Windows 的 `src/windows/keyboard.cpp` 和 Qt 的 `src/native/keyboard.h` 从当时可见、可用的按钮构建提示与命令面板，执行前再次检查目标。新增区域要明确 Tab 顺序、方向键边界、Esc 返回点和文字输入优先级。
- 快速查看属于标签，侧栏可见性属于窗口配置。用标签 ID 关联，避免同目录、重排和分栏时串状态。跨窗口传递只携带必要的会话字段。旧数据缺少快速查看字段时按收起处理。收起、关闭侧栏和取消临时查看分别验收。
- Windows 先重新构建 core-ui.dll。Rust 在独立测试目录设置 `FOLDARC_SMOKE_LAYOUT_ONLY=1`，执行 `foldarc --check-ui <截图目录>`。若测试机装有 Shell 菜单扩展，可额外设置 `FOLDARC_TEST_PROVIDERS=1`，检查目录空白区的扩展是否按需展示并截图。测试结束后清除测试用环境变量。
- Linux 和 macOS 使用 `tools/test-native.sh <后端程序> <空测试目录>`，检查 quick-look、keyboard、commands 和 transferred 截图。验收标签切换、F6 切栏、跨窗口接收、侧栏收起和关闭。补做人机交互检查，覆盖中文输入法候选、Option 组合字符、AltGr、系统窗口快捷键、弹窗、长文滚动与插件控件。

## 合并前

- [ ] 更新功能清单、操作定义和状态边界。运行 python tools/desktop.py --check。检查 Git 差异，避免提交样本、产物和本机路径。
- [ ] Rust 执行 `cargo test --locked --workspace --all-targets`、`cargo clippy --locked --workspace --all-targets -- -D warnings`。
- [ ] 按原生验收说明运行 `tools/test-native.sh`。查看窗口外框、浅色和深色、分栏、菜单、插件、原始文档页、接收窗口与压缩结果，核对 ZIP 文件内容。
- [ ] 记录资源数据。`tools/native_metrics.py` 在隔离目录中只采后端和原生窗口进程，记录短时空闲 CPU、启动后 RSS 与文档阶段 RSS。比较相同系统、架构、构建类型和样本，注意进程 RSS 相加会重复计入共享页。采样峰值可能漏掉瞬时分配。
- [ ] 验证分支 `qa/desktop-*-rust` 触发三个系统的检查。Unix 验证任务使用正式后端，另编带自检的窗口并演练两种打包。对照提交、截图、实际包尺寸与日志。仅验证不会创建 Release。

## 文件操作回归

1. 用临时目录验证空白区、单个文件、目录、多选和分栏。六个图标占位、顺序和热区一致，禁用项仍可辨认。分别核对粘贴目的地、复制路径、打开方式与扩展菜单。收起菜单或取消选择不应启动程序。
2. Windows 的 Shell 扩展只在展开时加载。用临时文件核对系统菜单、应用子菜单和分享面板，取消后主窗口仍可操作。macOS 验证系统服务与其他应用，Linux 分别检查有无 GIO、桌面门户时的状态。自动化测试不发送文件。
3. 检查长文本滚动、首项与返回行、视图面板的排序选项、输入框的 Home 以及 Alt+Home。给文件夹加入一层子目录，再快速切换选区，核对数量、大小和截断提示。不要在界面线程同步扫描目录。

## 归档与回退

Go 1.7.1 是最终版。legacy-go 分支与 legacy 标签均指向 v1.7.1。rust 分支保留旧版应用内的源码链接，基线为 v1.7.1-rust。新功能、修复及拉取请求统一进入 main。历史安装目录与用户数据保留，切换 ZIP 预览处理程序需要用户确认。

## 发布前

- [ ] 从主分支选定同一提交。正式标签从 v1.7.2 起使用 v主版本.次版本.修订号。验证分支 qa/desktop-package-*-rust 只生成测试产物。三平台工作流不自动公开发行。
- [ ] Windows 使用 FOLDARC_SMOKE_HISTORY_ONLY=1 运行 --check-ui，点击每个版本、验证返回和滚动。macOS、Linux 在原生验收里检查更新记录与设置页切换。确认 1.6.2 的首尾预览详情可读。
- [ ] Windows x64、macOS 与 Linux 的 x64 和 arm64 均按[发布计划](features.zh-CN.md)构建 Rust 安装版、便携版。勿以 x64 验证代替 arm64。Windows 更新匹配的 Core UI 与系统扩展，Linux 核对 Qt 和桌面依赖，macOS 核对启动器、部署库、签名和公证状态。
- [ ] 在干净环境安装、启动、打开、压缩、定位、解压、更新和卸载。便携包解开后移到带空格与中文的新目录再启动。单独核对跨屏、真实拖放及系统弹窗。
- [ ] 核实版本、提交、清单、许可、包类型与校验结果后再发布。记录失败和未覆盖范围，保留正式可回退版本。
