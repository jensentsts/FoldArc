# 平台宿主接入约定

## 一行顶栏

宿主把系统保留区、窗口控制键的实际位置和可执行的窗口操作提供给布局层。系统已经占用的部分只计算一次。标题或标签与常用操作共用剩余空间。平台可提供顶栏应用图标，未提供时不创建控件、不占位。保留系统窗口名称供任务切换和辅助功能使用。主窗口不再额外展示一条系统标题。

- Windows 保留 Core UI 的窗口控制。macOS 原生红黄绿按钮与首个标签之间只留标准间距，保留标签自身的位置图标。Linux 由桌面适配层提供同排按钮，系统执行窗口移动、调整大小、最小化和最大化。
- Android 和 HarmonyOS 的手机模式沿用单排应用顶栏，背景可延伸到系统状态区。交互内容避开状态栏、开孔、手势和系统控件。手机全屏不额外添加桌面窗口键。
- 平板、自由窗口、桌面模式按当前窗口能力处理。系统有标题按钮时优先与其共用一行，保留可拖动区域。系统强制独占装饰区时保留系统控制，应用不再绘制第二套。分屏、折叠、旋转、缩放与模式切换时重新读取可用区域，保留当前标签、选区和滚动位置。
- 上述移动端条目是后续宿主接入和验收要求。当前示例提供文件授权接入。

## 文件位置和搜索

桌面版把操作系统提供的入口放进现有列表。拿到可读目录，才能对目录执行搜索。一个入口可以只有名称和打开动作，显示它不需要打开它。

目录树、路径栏、标签页和预览共用位置显示名。macOS 从系统读取启动卷的本地化名称，Linux 使用“文件系统”。Qt 宿主通过首次状态请求的 locationNames 将路径与显示名的映射交给会话，供位置列表和搜索使用。名称只用于显示和匹配。跳转、输入、复制、选区与跨窗口传输使用原始路径，避免重名或改名改变目标。

## 接入一类新位置

1. 平台保管原始标识和权限。把显示名、可选的可见路径、类型、字节数、Unix 秒交给匹配器。显示名可以重复，选择和刷新按原始标识保存。不要用显示名、数组下标或翻译后的文字当持久标识。
2. Go 使用 `src/foldarc/location_entry.go` 的 `locationEntry.matchName`，Rust 使用 `foldarc_core::locations::Entry::match_name`。命中返回 UTF-16 的起点和长度，空数组表示属性命中，过滤掉的条目没有结果。未知大小和日期保持未知。不要把 Android 文档 ID、临时授权 URI、iOS 书签或 Shell GUID 拼到供检索的字符串里。
3. 宿主在后台逐项消费结果。每次换词或离开页面都让旧任务停止，接收端只接纳当前请求的结果。只对屏幕需要的名称绘制高亮。系统入口不作为全盘搜索根目录，不给它们显示写入、删除或压缩操作。
4. `name-cases.json` 是两版共用的用例。每项依次为查询、显示名、是否为目录、预期高亮或 null。增加语言或提供方时，同时跑两版测试。

## 各平台的边界

| 平台 | 入口及权限 | 本轮覆盖 |
| --- | --- | --- |
| Windows | [Shell 命名空间](https://learn.microsoft.com/en-us/windows/win32/shell/nse-junction)、盘符和 WPD 便携设备。只读枚举注册项和在线设备接口，只有用户明确打开时才交给系统。 | Go 和 Rust 的 Core UI 窗口。系统注册项可能只提供启动器，不能假定其支持本地文件操作。 |
| Linux | [XDG 用户目录](https://www.freedesktop.org/projects/xdg-user-dirs/)和 [mountinfo](https://man7.org/linux/man-pages/man5/proc_pid_mountinfo.5.html)。读取当前进程可见的常见媒体目录、挂载目录和 GVFS 根。 | 两版便携界面。只接入本地能够访问的挂载点，未连接的远程 URI 不做路径猜测。 |
| macOS | 便携界面读取用户目录和 /Volumes 下可见的卷目录，保留 Movies。原生宿主可使用 [FileManager 卷列表](https://developer.apple.com/documentation/foundation/filemanager/mountedvolumeurls%28includingresourcevaluesforkeys%3Aoptions%3A%29)。 | Go 和 Rust 便携入口。原生沙盒授权要由宿主处理。 |
| Android | [系统文档选择器](https://developer.android.com/training/data-storage/shared/documents-files)与 [DocumentsContract](https://developer.android.com/reference/android/provider/DocumentsContract)。按树 URI 读游标，支持取消。 | `android/FolderAccess.java` 提供选择、接收、枚举和释放。仅在用户要求记住且提供方允许时保留读取权限。 |
| iOS | [UIDocumentPicker 和安全作用域 URL](https://developer.apple.com/documentation/uikit/providing-access-to-directories)。在作用域内协调读取，结束时释放。 | `apple/FolderAccess.swift` 提供选择器与单层枚举。宿主需持有 delegate，权限失效时重新选择。 |
| HarmonyOS | [系统选择器和临时授权](https://developer.huawei.com/consumer/cn/doc/harmonyos-guides/file-persistpermission/)。先检查文件夹选择能力，不支持时只选文件。 | `harmony/FolderAccess.ets` 处理受权条目。仅用系统 FileUri 转换当前授权，不以路径字符串恢复失效权限。 |

桌面端可以直接运行。三个移动端目录是宿主适配源码，当前仓库没有相应的手机应用工程、跨语言绑定和安装包。原生宿主负责调用选择器、保存会话、绑定匹配器、处理权限取消或撤销、展示结果。选择文件夹不意味着后台可扫描整个设备。移动端交付前要对取消、拒绝、离线、授权过期、同名文档、外接设备拔出和快速切换查询做真机测试。
