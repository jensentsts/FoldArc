# 参与 FoldArc 开发

## 源码导览

| 路径 | 职责 |
| --- | --- |
| [src/foldarc](src/foldarc) | 主程序、归档格式、文件操作、窗口交互、命令行及对应 Go 测试 |
| [src/internal/preview](src/internal/preview) | Office、Visio 和工程文件的只读渲染器与样例测试 |
| [src/ui](src/ui) | Core UI 布局、浏览器界面、共用图标与资源 |
| [src/windows](src/windows) | Core UI 扩展、Windows PDF 渲染、独立右键菜单组件 |
| [src/macos](src/macos) | Finder 启动器 |
| [tools](tools) | 安装脚本、图标生成、发布打包与集成检查 |
| [docs](docs) | 使用手册、实测界面和性能记录 |

## 构建与测试

在仓库根目录用 Go 1.26 或更高版本运行以下命令。

```sh
go test -count=1 ./...
go test -tags portable -count=1 ./...
go vet ./...
```

Linux 和 macOS 可用 `go build -trimpath ./src/foldarc`。Windows 在 x64 Native Tools 的 PowerShell 中运行 `./build.ps1`。构建脚本准备固定版本的 Core UI 和 QuickJS-NG，输出到仓库上一级的构建目录。发布包与资源重建见[构建说明](docs/guide.zh-CN.md#构建)。

涉及目录、预览、排序或窗口输入时，请参照[浏览性能与回归检查](docs/performance.md)保留改动前后的样本。多视图行为有一份[跨语言测试数据](src/foldarc/testdata/directory_views.json)。

## 提交变更

修复问题时，请附上触发条件和可重复的检查步骤。归档、路径和预览问题适合使用临时目录内生成的最小样例。界面变更建议验证深浅色、窄窗口、键盘导航及中英日文标签。

[验证流程](.github/workflows/verify.yml)检查拉取请求和开发分支。[发布流程](.github/workflows/preview.yml)负责平台打包、安装和卸载、菜单及镜像验证。测试菜单组件请优先使用隔离环境，不需要在日常桌面注册扩展。

## 桌面界面约定

相同的交互共用组件。输入框、分隔线和尾部按钮使用 `src/ui/text_action.uix`，设置项沿用 `.option`。用滚动容器处理可用高度不足。组件只负责布局，调用者提供内容和动作。

目录、卷和系统位置经过同一个浏览器工具栏。平台适配层提供位置图标、枚举结果和操作能力。选中状态决定命令是否可用。切换位置时保留按钮及其顺序，不可用的命令置灰。访问设备或启动外部提供程序需要用户实际打开该入口。

修改共享控件时，验证普通目录、系统位置、编辑态、窄窗口和分栏的布局及操作，并覆盖相应的键盘入口。新增例外要说明平台要求或交互原因，并留下回归用例。

### Windows 输入回归

在已配置 FoldArc 的 Core UI 构建目录中运行下列命令。多配置生成器请从对应配置的输出目录启动测试程序。

~~~powershell
cmake --build . --target foldarc-input-test
.\foldarc-input-test.exe
~~~

测试先滚动一个可见列表，再隐藏它的父页面，在原滚动条的位置点击另一页的按钮。窗口不显示，测试不移动系统鼠标。修改原生输入分发时，也要保留失焦清理和动画收尾。
