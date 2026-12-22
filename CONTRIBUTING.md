# 参与 FoldArc 开发

在 Rust 主分支 main 上创建开发分支，合并请求以 main 为目标。Go 最终版保留在 [legacy-go](https://github.com/jensentsts/FoldArc/tree/legacy-go) 和 legacy 标签。旧分支 rust 保留 1.7.1 的源码链接。日常修改无需同步多个工作树。

先阅读[开发清单](docs/development-checklist.zh-CN.md)。版本号取自工作区 Cargo.toml，更新记录只维护 [releases.json](rust/app/src/releases.json) 一份桌面数据。

提交前请确认你有权按项目的 [MIT + NO CLAUDE（MITNC-1.0）许可](LICENSE)提供改动。新增 Rust 工作区成员用 `license-file.workspace = true` 继承根目录的许可。引入第三方代码时保留原许可与版权声明，并更新 [THIRD_PARTY.txt](THIRD_PARTY.txt)。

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
