# Windows 桌面对照清单 · Go 1.6.2 与 Rust

基线为 Go 工作区 `60785f6` 和 Rust 预览版 12（从 `23b6888` 迭代）。Go 路径相对 `src/foldarc/`，Rust 路径相对 `rust/app/src/`，表内 `core/` 代表 `rust/core/src/`。范围为桌面主流程，不含系统菜单注册与 ISO 专项。

**缺失**指沿默认入口检查到实现终点，未提供对应操作。**部分**指能完成其中一些步骤。**差异**指策略或边界不同。**待实测**指两端已有执行路径，仍需比较实际结果。本表以代码审计为主，未采集性能数据。复测请使用独立测试目录和可丢弃副本。

## 先核对可能影响文件的行为

| 状态 | 场景和证据 | 复测要点 |
| --- | --- | --- |
| 缺失 | **外部编辑与副本审阅**。Go `edits.go` 的 `openEditor → workingCopy → inspect → review` 跟踪改动并处理副本。Rust `session/nested.rs::member` 对允许外开的普通成员设置只读，再交给外部程序。日常缓存清理 `preferences.rs::clean` 会保留异常副本，没有编辑副本与源成员的写回流程。 | ZIP 内放 TXT，外开修改、占用时检查、关闭后检查，分别验证写回、另存和保留。包内直接改名不能代替此流程。 |
| 差异 | **原包覆盖范围**。Go `rewrite.go::formatForUpdate` 仅允许非嵌套、未加密、非分卷的 ZIP/CBZ 和支持的 TAR 系列。Rust `desktop/controls.rs::save` 根据目标、层级、分卷和确认判断，`core/pack.rs::Draft::save` 要求可写格式、同一原路径及格式、源未变化，未采用 Go 的窄名单。 | 分别对 7z、RAR、加密 ZIP 改名后保存，核对是否强制另存、密码与归档元数据是否保留。内层包需另存，不能据此推断可写回外层。 |
| 部分 | **传统 ZIP 分卷**。Go `workspace_save.go::repack` 可选 `packSpanned`，`spanned.go` 处理多盘偏移。Rust `desktop/shell.rs` 列出 *.z01，但 `core/volumes.rs::base` 仅接收规范数字后缀，`save_volumes` 将完整文件切为 .001、.002 等。 | 分开验证传统 .z01 + .zip 与 .zip.001 两套样本，分别从首卷和末卷打开、测试与解压，记录缺卷提示。 |
| 部分 | **RAR 输出**。Go `workspace_save.go::saveCommand` 有 rar-compress，`rar_external.go::findRAR/compressRAR` 依赖外部工具。Rust `core/pack.rs::Output::new` 进入 `core/rar.rs` 的 RAR 5 存储写入路径。 | 用高度重复的文本对比存储和压缩，Go 端先确认外部工具可用。不能用“能创建 RAR”证明压缩模式一致。 |
| 已补回归测试 | **刷新后恢复选择**。Go `directory_sync_windows.go::directorySnapshot.install` 同时比对名称及目录标识。Rust `desktop/mod.rs::refresh_tick → session.rs refresh → session/local.rs::reload` 按相对路径与类型恢复选中。 | 两窗口指向同一目录，选中一个文件，在另一个窗口把它换成同名目录。观察一次合并刷新后是否误选新对象，同时记录筛选、排序与滚动位置。 |
| 待实测 | **写入冲突与短暂占用**。Go `publish_windows.go::retryRename`，Rust `core/pack.rs::Draft::save` 在 Windows 错误 5、32、33 时等待 10/25/50/100/200 ms，每次再检查原包。 | 分别测试短占用后释放、持续占用、等待期间原包改变。后两种应检查原包内容和失败提示。 |

## 浏览、选择和拖放

| 状态 | 代码对照 | 复测要点 |
| --- | --- | --- |
| 部分 | **目录树**。Go `foldertree.go::walkSiblings` 与 `navigation.go` 支持同级分支及 moreDirs。本地分支每次增加 120 项。Rust `session/frame.rs` 的本地驱动器分支沿当前相对路径构造，包内 `book_tree` 每层先取 96 个目录并补当前路径，初始总预算 192、深度上限 40。 | 在本地和 ZIP 分别放 250 个同级目录，检查无需进入右侧列表能否展开其他分支、加载后续目录。树的限制不代表列表丢项。 |
| 待实测 | **本地操作**。Go `local_create.go`、`local_transfer_windows.go`、`deletion_windows.go`。Rust `session/local.rs::local_edit` 负责新建、重命名，`desktop/fileops.rs::run/transfer/restore` 处理复制、移动、删除和撤销。 | 同名冲突、跨卷剪切、取消、回收站撤销、快速删除和禁用删除键分别测。核对源文件及选中项。 |
| 待实测 | **视图与导航**。Go `columns.go::tablePreference`、`selection.go`、`history.go`。Rust `desktop/menus.rs::preference` 有四种模式和六列设置，`desktop/columns.rs::column_event`、`session/viewport.rs::box_select`、`session/navigation.rs::travel` 分别管理列、框选和历史。 | 四种模式下测试换列、隐藏、复位和重启，窄窗口切换缩放，跨屏框选后进入目录再返回，核对焦点、选中和视口。 |
| 待实测 | **跨窗口和外部拖放**。Go `drop_target_windows.go`、`folder_drop_windows.go::dropFolder`。Rust `desktop/ole.rs::Drop` 向 Shell 回报 COPY，实际复制或移动由 `desktop/pointer/drop_hint.rs::destination/route_drop` 和后续文件事务决定。 | 从名称、日期、行尾分别起拖，测试 Ctrl、Shift、无修饰键，停留驱动器和文件夹，原目录、自身、已选文件夹应取消。以源和目标实际内容判断移动。 |
| 待实测 | **拖入剪切板历史**。Go `shelf_drop.go` 支持按路径记录。Rust 预览版 12 在 `desktop/pointer/roots.rs` 和 `session/collections.rs` 已补上文件位置记录，隔离测试通过。 | 启用两插件，分别从资源管理器拖文件、从左侧拖已保存 ZIP 到剪切板行，核对记录能否出现及是否只存路径。自动监听系统剪切板是另一条路径。 |
| 待实测 | **标题栏切换和标签拖放**。Go `root_drag_windows.go::endTreeDrag`，Rust `desktop/pointer.rs::drag_navigation`、`desktop/pointer/roots.rs::root_target/root_event`。 | 停留切换工作台，离开再返回测试反向切换。把整包标签拖到插件行中央及上下边缘，分别核对中转站投递、排序及保存方式。 |

## 预览、插件和设置

| 状态 | 代码对照 | 复测要点 |
| --- | --- | --- |
| 缺失 | **内建 PDF 页视图**。Go `preview.go::loadContent` 尝试 pdfPages 和 pdftotext 回退。Rust `desktop/worker.rs::decode` 的默认路径仅分派插件、媒体、包目录、图像或文本，`desktop/providers.rs::ITEMS` 未提供 PDF 页面渲染。 | 用含文字与扫描页的 PDF 比较翻页、缩放、摘要和失败回退。允许双击外开 PDF 与应用内翻页分别验收。 |
| 部分 | **结构化文本**。Go `preview.go` 使用 CSV 解析器及 `plain(txt, markdown)`。Rust `session/frame.rs::Preview::bytes` 对普通文本读至 96 KiB，`desktop/worker.rs::decode` 解码后交给 `desktop/mod.rs` 的 text_area。 | 带引号逗号、嵌入换行的 CSV、TSV、Markdown 标题与代码块，比较分列、样式与截断。 |
| 部分 | **图片和动画**。Go `gif_timeline.go::buildAnimation/advance/control`、`gallery.go::readFrame`、`thumbnails.go::syncTiles`。Rust 默认 `desktop/worker.rs::decode` 解码单张位图，长边超过 1600 时缩小，`desktop/icons.rs::decorate` 提供 Shell 图标。 | 对比 GIF 时间轴与暂停、4K 图片放大细节、同扩展名不同图片的平铺缩略图。大图限制指默认侧栏解码路径。 |
| 部分 | **图库和预览偏好**。Go `settings.go::configure`、`app.go` 和 `navigation.go` 使用 InternalViewer、Loop、Prefetch。Rust `preferences.rs::defaults/read` 与 `desktop/menus.rs::preference` 未提供这三项控制。已有 `desktop/canvas.rs` 的 WheelZoom 与 Ctrl 反转、棋盘格和平滑缩放。 | 比较双击打开方式、首尾翻图、关闭预取，再验证示例图和实际预览的滚轮行为。 |
| 部分 | **Office、KiCad 与工程图**。Go `preview_providers.go::setPreviewTool/converterPath` 分别管理 LibreOffice 和 KiCad CLI。Rust `desktop/providers.rs::document/kicad/dxf/gerber` 提取正文或绘制支持的几何元素，`desktop/extensions.rs::plugin_action` 可独立启停，未提供外部转换器授权流程。 | 用多页排版文档、嵌图表格和复杂 PCB 检查正文、页面保真度与图层，独立关闭工程图后再测 KiCad。 |
| 待实测 | **快速查看与媒体**。Go `quicklook_windows.go::lookKey/restoreList`、`media_windows.go`，Rust `desktop/media.rs::media_command` 会按媒体源状态区分播放和展开预览，`desktop/archive_preview.rs::inspect` 另行读取包目录。 | 在音视频、普通文件和内层 ZIP 之间快速切换，检查空格、Esc、焦点恢复、进度条及旧画面残留。 |
| 待实测 | **.faplug**。Go `user_plugins.go::installPlugin/changeUserPlugin`、`preview_worker.go`，Rust `plugins/registry.rs::enable/reload`、`desktop/host.rs::child/render`、`desktop/worker.rs::decode` 已有授权、子进程及失败暂停路径。 | 用同一可信样例验证本地和包内输入、previewToggle 同步、更新后授权、故障暂停和卸载。 |
| 差异 | **配置与工作台数据隔离**。Go `settings.go::configPath`、`shelf_upgrade.go::adoptLegacyStation`。Rust `preferences.rs::profile` 默认使用 LOCALAPPDATA 下 FoldArc-Rust，可由 FOLDARC_CONFIG_DIR 指定，`desktop/extensions.rs::providers` 在此目录下建 shelves。 | 首次启动与重启分别核对语言、主题、列宽、侧栏、默认格式、缓存目录和插件状态。不能假设 Go 的历史和权限自动继承。 |
| 待实测 | **中转站和剪切板**。Go `station_ref.go::resolve`、`plugin_clip_windows.go::platformCapture/platformRestore`。Rust `shelf.rs::Reference::resolve/import`、`session/collections.rs::deposit`、`desktop/history.rs::collect/restore_history`。 | 本地引用同目录改名、原路径换文件、包内副本、纯文本、截图、文件路径、私密排除标志分别测。卸载重装后核对数据保留与开关默认值。 |

## 压缩格式和性能验收

- **创建格式**。Go `formats.go::createFormats/formatOrder` 和 Rust `core/formats.rs::CREATE/ORDER` 的 24 个 ID 和显示顺序一致。应逐项验证空目录、中文路径、长文件名、单文件流多选拒绝及异端解压哈希。选项顺序不能证明编解码兼容。
- **加密差异**。Go `workspace_save.go::saveCommand` 和 `archive.go` 仅对 ZIP/CBZ 传递密码。Rust `desktop/controls.rs::save` 仅当 self.format < 2 时读取密码，按 `desktop/layout.rs::EXT` 对应 ZIP 和 7z，选择 CBZ 时不传表单密码。`core/pack.rs::Output::new/append` 有 ZIP AES-256 和 7z AES 编码路径。应独立核对桌面密码控件、错误密码、空密码另存提示及第三方解压，不能由编码器推断文件名也加密。
- **保存性能差异**。Go `workspace_save.go::writeArchive` 满足条件时走快速更新，`rewrite.go` 用 OpenRaw/CreateRaw 复用 ZIP 压缩数据。Rust `core/pack.rs::Draft::save` 通过 visit 和 writer.append 重写原成员。对同一大 ZIP 只改一个文件名，比较耗时、峰值临时空间、未改成员的压缩方法和哈希。分卷另测完整中间包的空间开销。
- **列表和交互待实测**。Go 的 `list_windows.go`、`scroll_layer_windows.go` 与 Rust 的 `session/frame.rs::GlideSource::rows`、`desktop/virtual_list.rs::bind_slice` 和 `desktop/virtual_list/glide.rs` 采用不同更新路径。Rust 只生成指定范围行，仍需测排序、筛选及大选择集成本。
- **复用 Go 1.6.2 的测量口径**。参考 Go `docs/performance.md` 与 `CHANGELOG.md`，同机同 DPI、相同发布构建条件和同一根目录 12,080 项 ZIP，按相同顺序测单选、全选、名称排序、搜索、滚动和进退目录，各 8 次报中位数，计至窗口更新调用返回。另测 250 Hz 跨栏回放间隔、缩放窗口以及 2,048 项本地目录的分配量，分开记录 P95、最长间隔和峰值内存。界面呈现延迟单列，避免把 Go 历史数据当成 Rust 跑分。
