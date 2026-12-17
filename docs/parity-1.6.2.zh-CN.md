# Windows 桌面对照清单 · Go 1.6.2 与 Rust

基线为 Go 工作区 `60785f6` 和 Rust 预览版 15（从 `cd6395c` 迭代）。Go 路径相对 `src/foldarc/`，Rust 路径相对 `rust/app/src/`，表内 `core/` 代表 `rust/core/src/`。范围为桌面主流程，不含系统菜单注册与 ISO 专项。

**缺失**指沿默认入口检查到实现终点，未提供对应操作。**部分**指能完成其中一些步骤。**差异**指策略或边界不同。**待实测**指两端已有执行路径，仍需比较实际结果。本表以代码审计为主，未采集性能数据。复测请使用独立测试目录和可丢弃副本。

## 先核对可能影响文件的行为

| 状态 | 场景和证据 | 复测要点 |
| --- | --- | --- |
| 已补回归测试 | **外部编辑与副本审阅**。`session/edits.rs` 和 `desktop/edits.rs` 支持在同一压缩包中跟踪多份可写副本。Ctrl+E 外开，回到窗口时检查，Ctrl+Shift+E 审阅单份。右键「检查全部修改」在写入草稿前集中核对冲突，保存压缩包仍需确认。已测重复打开、占用、批量审阅和冲突。真实 Office 应用保存与关闭的时机还要实测。 | ZIP 内放 TXT，外开修改、占用时检查、关闭后检查，分别验证写回、另存和保留。包内直接改名不能代替此流程。 |
| 已补回归测试 | **原包覆盖范围**。Rust `core/pack.rs::supports_update` 与桌面保存入口限制原位更新为非嵌套、非分卷、未加密的 ZIP/CBZ 和支持的 TAR。加密包只可另存，明文输出需确认。普通 ZIP 编辑的原始数据复用见下文。 | 分别对 7z、RAR、加密 ZIP 改名后保存，核对是否强制另存、密码与归档元数据是否保留。内层包需另存，不能据此推断可写回外层。 |
| 已补回归测试 | **传统 ZIP 分卷**。`core/spanned.rs` 处理多盘目录和成员偏移，支持从首卷、中间卷或尾卷打开。数字分卷由 `core/volumes.rs` 处理。实测 ZIP64 加密存储，两个文件合计 4,294,979,654 字节分为五卷，7-Zip 检测和 Rust 重开校验通过。另测 65,536 条目跨卷目录。大文件 Deflate 还需单测。 | 分开验证传统 .z01 + .zip 与 .zip.001 两套样本，分别从首卷和末卷打开、测试与解压，记录缺卷提示。 |
| 待实测 | **RAR 输出**。内置 RAR5 仅存储。`core/rar_external.rs` 可调用本地 RAR CLI，校验成员与内容后才发布。已测无工具、取消与结果检查，缺少真实 RAR 编码器验证。 | 用高度重复的文本对比存储和压缩，Go 端先确认外部工具可用。不能用“能创建 RAR”证明压缩模式一致。 |
| 已补回归测试 | **刷新后恢复选择**。Go `directory_sync_windows.go::directorySnapshot.install` 同时比对名称及目录标识。Rust `desktop/mod.rs::refresh_tick → session.rs refresh → session/local.rs::reload` 按相对路径与类型恢复选中。 | 两窗口指向同一目录，选中一个文件，在另一个窗口把它换成同名目录。观察一次合并刷新后是否误选新对象，同时记录筛选、排序与滚动位置。 |
| 待实测 | **写入冲突与短暂占用**。Go `publish_windows.go::retryRename`，Rust `core/pack.rs::Draft::save` 在 Windows 错误 5、32、33 时等待 10/25/50/100/200 ms，每次再检查原包。 | 分别测试短占用后释放、持续占用、等待期间原包改变。后两种应检查原包内容和失败提示。 |

## 浏览、选择和拖放

| 状态 | 代码对照 | 复测要点 |
| --- | --- | --- |
| 已补回归测试 | **目录树**。`session/tree.rs` 和 `session/frame.rs` 支持本地与包内的独立分支和同级分页，每批 120 项。保留当前路径。已测 250 个同级目录和 150 层嵌套。 | 在本地和 ZIP 分别放 250 个同级目录，检查无需进入右侧列表能否展开其他分支、加载后续目录。树的限制不代表列表丢项。 |
| 待实测 | **本地操作**。Go `local_create.go`、`local_transfer_windows.go`、`deletion_windows.go`。Rust `session/local.rs::local_edit` 负责新建、重命名，`desktop/fileops.rs::run/transfer/restore` 处理复制、移动、删除和撤销。 | 同名冲突、跨卷剪切、取消、回收站撤销、快速删除和禁用删除键分别测。核对源文件及选中项。 |
| 待实测 | **视图与导航**。Go `columns.go::tablePreference`、`selection.go`、`history.go`。Rust `desktop/menus.rs::preference` 有四种模式和六列设置，`desktop/columns.rs::column_event`、`session/viewport.rs::box_select`、`session/navigation.rs::travel` 分别管理列、框选和历史。 | 四种模式下测试换列、隐藏、复位和重启，窄窗口切换缩放，跨屏框选后进入目录再返回，核对焦点、选中和视口。 |
| 待实测 | **跨窗口和外部拖放**。`desktop/ole.rs::Drop` 向 Shell 回报 COPY，实际复制或移动由 `desktop/pointer/drop_hint.rs` 和文件事务决定。已测两进程测试窗口与不同 DPI 的坐标换算，真实异构多屏上的操作仍需核对。 | 从名称、日期、行尾分别起拖，测试 Ctrl、Shift、无修饰键，停留驱动器和文件夹，原目录、自身、已选文件夹应取消。以源和目标实际内容判断移动。 |
| 待实测 | **拖入剪切板历史**。Go `shelf_drop.go` 支持按路径记录。Rust 预览版 12 在 `desktop/pointer/roots.rs` 和 `session/collections.rs` 已补上文件位置记录，隔离测试通过。 | 启用两插件，分别从资源管理器拖文件、从左侧拖已保存 ZIP 到剪切板行，核对记录能否出现及是否只存路径。自动监听系统剪切板是另一条路径。 |
| 待实测 | **标题栏切换和标签拖放**。Go `root_drag_windows.go::endTreeDrag`，Rust `desktop/pointer.rs::drag_navigation`、`desktop/pointer/roots.rs::root_target/root_event`。 | 停留切换工作台，离开再返回测试反向切换。把整包标签拖到插件行中央及上下边缘，分别核对中转站投递、排序及保存方式。 |

## 预览、插件和设置

| 状态 | 代码对照 | 复测要点 |
| --- | --- | --- |
| 部分 | **内建 PDF 页视图**。`desktop/worker/pdf.rs` 在预览进程渲染当前页，文件限 32 MiB。已测两页内容、底栏翻页、跳页、边界、损坏输入和取消。文档初始位置与左上角对齐。尚未提供外部文字提取回退。 | 用含文字与扫描页的 PDF 比较翻页、缩放、摘要和失败回退。允许双击外开 PDF 与应用内翻页分别验收。 |
| 部分 | **结构化文本**。`desktop/worker/delimited.rs` 按列显示 CSV 和 TSV，处理引号及字段内换行。`desktop/markdown.rs` 支持标题、表格、代码块、原文切换与复制。独立表格交互仍需核对。 | 带引号逗号、嵌入换行的 CSV、TSV、Markdown 标题与代码块，比较分列、样式与截断。 |
| 已补回归测试 | **图片和动画**。`desktop/animation.rs` 支持 GIF 暂停、定位和重播，上限 600 帧。`desktop/icons/tiles.rs` 异步加载本地和包内的图标视图缩略图，失败回退到图标。用顺序反转的两组图片核验切换来源后画面。 | 对比 GIF 时间轴与暂停、4K 图片放大细节、同扩展名不同图片的平铺缩略图。大图限制指默认侧栏解码路径。 |
| 已补回归测试 | **图库和预览偏好**。`preferences.rs`、`desktop/gallery.rs` 和 `desktop/menus.rs` 支持内置看图、循环翻图和预取。跟随当前列表的排序和筛选，可旋转、翻图、退出恢复选中态。预取最多四张静态图，缓存上限 80 MiB。 | 比较双击打开方式、首尾翻图、关闭预取，再验证示例图和实际预览的滚轮行为。 |
| 部分 | **Office、KiCad 与工程图**。`desktop/providers/office.rs` 支持工作簿、幻灯片和 Visio 的简化分页，工作表名称读自工作簿，换页时同步更新底栏。内置表格一次解析、按页绘制，阅读视图保留原页和缩放。已在隐藏窗口核对独立和包内工作簿、Word 正文及内嵌表格、切表与查找。输入框右键菜单由桌面应用和 Core UI 私有补丁共同提供。`desktop/providers/converter.rs` 管理独立的 LibreOffice 和 KiCad CLI 授权，已用测试程序验证转换、撤销、替换和超时。完整排版和复杂图层仍需装有真实工具的机器验证。 | 用多页排版文档、嵌图表格和复杂 PCB 检查正文、页面保真度与图层，独立关闭工程图后再测 KiCad。 |
| 已补回归测试 | **快速查看与媒体**。`desktop/gallery.rs` 管理文件切换，`desktop/media.rs` 管理播放。展开预览时顶栏显示单行名称和灰色摘要，文档页码移到底栏。已测切换图片、旋转、Esc 返回、翻页与媒体播放。 | 在音视频、普通文件和内层 ZIP 之间快速切换，检查空格、Esc、焦点恢复、进度条及旧画面残留。 |
| 待实测 | **.faplug**。Go `user_plugins.go::installPlugin/changeUserPlugin`、`preview_worker.go`，Rust `plugins/registry.rs::enable/reload`、`desktop/host.rs::child/render`、`desktop/worker.rs::decode` 已有授权、子进程及失败暂停路径。 | 用同一可信样例验证本地和包内输入、previewToggle 同步、更新后授权、故障暂停和卸载。 |
| 差异 | **配置与工作台数据隔离**。`preferences.rs::profile` 使用 LOCALAPPDATA 下的 FoldArc-Rust，也可由 FOLDARC_CONFIG_DIR 指定。插件设置支持手动选取旧版 clipboard-v1 或 station-v1 目录，仅读取兼容记录，保留原数据。不会自动沿用权限。 | 首次启动与重启分别核对语言、主题、列宽、侧栏、默认格式、缓存目录和插件状态。不能假设 Go 的历史和权限自动继承。 |
| 部分 | **中转站和剪切板**。`shelf.rs`、`shelf/` 及 `session/collections.rs` 处理引用、独立副本和旧版导入。已测试同一目录内原文件改名、路径被占用、重复导入和损坏数据。旧版导入支持文本、PNG 和已保存的普通文件，跳过引用、目录及不兼容格式。 | 本地引用同目录改名、原路径换文件、包内副本、纯文本、截图、文件路径、私密排除标志分别测。卸载重装后核对数据保留与开关默认值。 |

## 压缩格式和性能验收

- **创建格式**。Go `formats.go::createFormats/formatOrder` 和 Rust `core/formats.rs::CREATE/ORDER` 的 24 个 ID 和显示顺序一致。应逐项验证空目录、中文路径、长文件名、单文件流多选拒绝及异端解压哈希。选项顺序不能证明编解码兼容。
- **加密差异**。Go `workspace_save.go::saveCommand` 和 `archive.go` 仅对 ZIP/CBZ 传递密码。Rust `desktop/controls.rs::save` 对 ZIP、7z 和 CBZ 传递密码，三种格式都已测读写及错误密码。`core/pack.rs::Output::new/append` 有 ZIP AES-256 和 7z AES 编码路径。应独立核对桌面密码控件、错误密码、空密码另存提示及第三方解压，不能由编码器推断文件名也加密。
- **保存性能差异**。Go `workspace_save.go::writeArchive` 满足条件时走快速更新，`rewrite.go` 用 OpenRaw/CreateRaw 复用 ZIP 压缩数据。Rust `core/pack/zip_update.rs` 在未加密、非分卷、同格式及原压缩级别的普通编辑中按原索引复用 Store、Deflate 数据，其他编码走解码重写。已逐字节比较改名后的压缩数据，另测改级别和加密保存。对同一大 ZIP 只改一个文件名，比较耗时、峰值临时空间、未改成员的压缩方法和哈希。分卷另测完整中间包的空间开销。
- **列表和交互待实测**。Go 的 `list_windows.go`、`scroll_layer_windows.go` 与 Rust 的 `session/frame.rs::GlideSource::rows`、`desktop/virtual_list.rs::bind_slice` 和 `desktop/virtual_list/glide.rs` 采用不同更新路径。Rust 只生成指定范围行，仍需测排序、筛选及大选择集成本。
- **复用 Go 1.6.2 的测量口径**。参考 Go `docs/performance.md` 与 `CHANGELOG.md`，同机同 DPI、相同发布构建条件和同一根目录 12,080 项 ZIP，按相同顺序测单选、全选、名称排序、搜索、滚动和进退目录，各 8 次报中位数，计至窗口更新调用返回。另测 250 Hz 跨栏回放间隔、缩放窗口以及 2,048 项本地目录的分配量，分开记录 P95、最长间隔和峰值内存。界面呈现延迟单列，避免把 Go 历史数据当成 Rust 跑分。
