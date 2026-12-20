# 叠卷插件开发

要给一种文件增加预览，选 API 2。要在工作台里建立独立的文件收集区，选 API 1。两者都可从「设置 → 插件」添加，也可以把文件拖进插件页。安装只对当前用户生效。

## 文件预览 · API 2

从 1.6.2 开始，叠卷可以加载本地 WebAssembly 预览插件。下面的 Hex View 示例会把文件开头的 512 字节转成可选中、可复制的十六进制文本。

1. 下载 [hex-preview.faplug](examples/hex-preview.faplug)，选择原始文件下载。添加后手动启用 **Hex View**。
2. 在文件列表中选一个 `.bin`、`.dat` 或 `.rom` 文件。也可以在 ZIP 中选中该文件。右侧会显示插件名称和解码结果。
3. 关闭开关，再选中文件即可对比默认预览。需要更换版本时，先卸载旧插件，再安装新包。卸载插件不删除被预览的文件。

### 从源码打包

示例目录中有 [清单](examples/hex-preview/manifest.json) 和 [WAT 源码](examples/hex-preview/preview.wat)。安装 WABT 后在仓库根目录执行以下命令。已有 `preview.wasm` 时，打包器会直接使用它，跳过编译。可以用 `--wat2wasm` 指定编译器路径。

```sh
python tools/pack_preview.py docs/examples/hex-preview hex-preview.faplug
go run ./tools/plugincheck hex-preview.faplug
```

`.faplug` 是一个不超过 256 KiB 的 ZIP，根目录只放两个普通文件。`manifest.json` 使用 UTF-8，限 8 KiB。`preview.wasm` 解压后限 256 KiB。

```json
{
  "api": 2,
  "id": "hex-preview",
  "name": "Hex View",
  "version": "1.0.0",
  "extensions": ["bin", "dat", "rom"],
  "output": "text"
}
```

| 字段 | 约束 |
| --- | --- |
| `id` | 正则 `^[a-z][a-z0-9-]{0,31}$`。ID 和名称须避开已有插件 |
| `name`、`version` | 非空可打印文本，首尾无空白。名称不超过 32 个字符，版本不超过 24 字节 |
| `extensions` | 1 至 16 项，互不重复，不带点，匹配 `^[a-z0-9][a-z0-9_-]{0,23}$`。系统保留部分图像、媒体、归档、文档和程序类型。同一扩展名只能启用一个外部解码器 |
| `output` | `text` 或 `rgba`，对应下表的返回格式 |
| `previewToggle` | 可选布尔值，默认 `false`。设为 `true` 且插件已启用时，在「设置 → 文件预览」注册独立的预览开关 |

### 在文件预览页展示开关

以 Hex View 为例，给上面的清单增加 `"previewToggle": true`，重新打包后安装。页面以插件名作为标题，扩展名作为说明。开关由叠卷绘制，只在插件已启用且运行正常时显示。查看设置不会运行 WebAssembly。

- 在「文件预览」关闭开关，只暂停该插件的预览。在原处可重新打开，插件授权不变。
- 在「插件」停用或卸载插件，或者插件因异常暂停时，整行消失。用户无法从旧的设置项重新授权。
- 停用后重新启用会保留预览偏好。卸载会清除这份偏好，重新安装后仍需手动启用。

「工程图预览」使用同一机制。它控制 DXF、Gerber 等工程图，KiCad 有独立开关。插件只能声明是否展示自己的启用开关。标题和格式说明来自已校验的清单，宿主分配标识、绘制界面并处理开关。清单不能指定目标设置、回调或执行路径。宿主会拒绝重复字段、未知字段和非布尔值。

### 内存与调用约定

模块需要导出线性内存 `memory` 和函数 `preview(i32, i32) -> i64`。宿主限制为 128 个 64 KiB 内存页，初始最多 124 页。声明最大页数时，至少为宿主留出 4 页增长空间。模块不能使用导入、WASI、表、元素段或 start 段。

每次调用创建独立实例。宿主扩展内存，把最多 256 KiB 的文件前缀写在新页，依次传递偏移和实际字节数。不要假设数据以零结尾或包含完整文件。返回 0 表示无法处理，交还默认预览。否则高 32 位是输出偏移，低 32 位是输出字节数，结果必须位于模块内存中。

| 格式 | 输出缓冲区 |
| --- | --- |
| `text` | 有效 UTF-8，非空、无 NUL，最多 128 KiB |
| `rgba` | 两个小端 `uint32` 分别表示宽、高，随后按行存放每像素 4 字节的非预乘 RGBA。每边 1 至 2048 像素，像素数据总计不超过 1 MiB |

宿主通过独立进程传入插件包和文件数据。模块没有文件路径、网络或剪切板接口。执行预算 600 毫秒，子进程总超时 2.5 秒。用户切换文件可以取消旧任务。输出无效、运行错误或超时时，叠卷暂停本次会话中的故障插件并尝试默认预览。建议用空文件、截断文件、二进制数据和错误的输出长度测试。仅安装可信来源的包。

独立预览插件最多安装 16 个，存放在配置目录的 `previews-v2` 下。启动时按项读取记录，渲染时才运行模块。参见[包校验和执行](../src/plugins/preview.go)、[预览进程](../src/foldarc/preview_worker.go)和[安装管理](../src/foldarc/preview_modules.go)。

## 工作台收集区 · API 1

**目标**　给「文件工作台」增加一个有独立名称、容量和保留期的收集区。你负责一份 JSON 清单，叠卷负责文件列表、预览、拖放、打包和过期清理。用户不需要编译工具。

![在插件设置中启用评审资料](plugins.png)

## 两分钟安装一个例子

1. 将 [review-shelf.json](examples/review-shelf.json) 保存为 UTF-8 文件。打开「设置 → 插件」，点「添加插件」选择文件，也可以直接拖入。一次只装一份。
2. 在「已添加」中启用「评审资料」，点「打开」。向这个入口放入一个测试目录，展开它并核对其中的文件。选中文件后可以直接打包。
3. 重启叠卷，确认入口、开关和数据都还在。卸载会移除注册，保留数据。再次导入同一 ID 并启用可接续原目录，过期清理仍然生效。切勿将临时收集区用作唯一备份。

```json
{
  "api": 1, "id": "review-desk", "name": "评审资料", "version": "1.0",
  "source": "manual", "icon": "station", "quotaMiB": 128, "days": 7,
  "capabilities": ["files.import", "paste.user", "store.temporary"]
}
```

## 编写和校验

复制示例，换一个独立的 `id` 和 `name`。编辑器可关联 [JSON Schema](../src/plugins/manifest.schema.json)，不要把 `$schema` 字段写入清单。字段名区分大小写，九项全部必填，不允许额外字段或重复键。

| 字段 | 外部清单约束 |
| --- | --- |
| `api`、`source`、`icon` | 依次为 `1`、`manual`、`station` |
| `id` | `^[a-z][a-z0-9-]{0,31}$`。更新时保持不变 |
| `name`、`version` | 名称 1 至 32 个字符，首尾无空白。版本是 1 至 24 字节的字符串，两者使用可打印字符 |
| `quotaMiB`、`days` | 32、128、512、2048 MiB 任选一个。期限可选 1、7、30 天 |
| `capabilities` | 按示例顺序声明三项手动收集权限 |

清单最多 8,192 字节，最多安装 16 个外部插件。插件名与 ID 都要避开现有插件。API 1 保存手动放入的独立副本，单个收集区最多保留 512 项。文件存放在当前工作数据目录的 `FoldArc-Temp/module-<id>-v1` 下。配置目录中的 `plugins-v1` 单独保存各个插件的注册状态。

### 开发者在仓库根目录运行

```sh
go run ./tools/plugincheck docs/examples/review-shelf.json
go test ./src/plugins
go test -run 'Plugin|Shelf|Station' ./src/foldarc
go test -tags portable ./...
```

`plugincheck` 逐份输出 JSON，`ok` 为 `false` 时查看 `error`。它校验通用清单，也接受内置插件格式。宿主在安装时另行检查来源、保留名称、安装数量和重复项。

### 权限与异常处理

随应用提供的插件也受启用状态和权限范围约束。安装、显示开关和允许访问数据分别判断。重新安装后需要手动开启。卸载工作台插件会保留已存数据，后台清理会在执行前复核启用状态及保留策略。

| 功能 | 宿主允许的操作 |
| --- | --- |
| 剪切板 | 用户开启后，Windows 适配器才能采集新内容。`history.paths` 允许主动放入文件位置，仅写入路径清单。还原到系统剪切板需要用户主动选择 |
| 中转站及 API 1 手动收集插件 | 接收用户放入或主动粘贴的内容，各自保存。不能监听剪切板或请求历史记录 |
| 工程图预览 | 查看 DXF、Gerber 等格式。此开关不改变 KiCad、Office 或系统预览 |
| Office 文档与 KiCad | 默认使用内置预览。展开已启用插件的设置时才检测本机程序。选择外部转换后只对相应格式使用已确认的路径，停用或更换路径会撤销授权 |
| API 2 预览插件 | 启用后，独立进程将匹配文件开头至多 256 KiB 交给 WebAssembly。执行前复核安装记录和包内容 |

API 1 清单不能指定执行文件、脚本、DLL、网络地址或存储路径。内置渲染器和系统适配器由宿主代码实现。上述开关约束宿主的调用路径。独立进程与 WebAssembly 运行限制适用于 `.faplug`，不涵盖内置 Go 代码或用户另行授权的本机转换程序。

启动时逐项校验注册文件，损坏项会被跳过，其他项继续加载。安装失败时先看插件页提示，核实编码、版本和 ID。运行时采集或维护发生异常时，宿主暂停出错的提供程序，保留磁盘数据。检查资料后再启用。不要在真实剪切板或唯一副本上做故障测试。

- [安装与独立注册](../src/foldarc/user_plugins.go) · [故障和数据保留测试](../src/foldarc/station_ref_test.go)
- [内置插件与保留期限](guide.zh-CN.md#官方插件) · [文件引用](../src/foldarc/station_ref.go)

## 接口和数据流

- [catalog.go](../src/plugins/catalog.go) 负责内嵌和验证清单。[plugins.go](../src/foldarc/plugins.go) 负责安装状态、工作区根节点与存储位置。注册新来源时需同时检查默认关闭、独立停用、卸载重装、能力提示和设置持久化。
- [adapter.go](../src/plugins/adapter.go) 定义 `Clipboard`、`Item` 和 `Representation`。`Sequence` 只提供变化标识。`Capture` 在工作线程返回自有字节或用户主动选择的来源。`Restore` 仅响应用户操作。平台句柄只在适配层短暂有效，持久化只存字节和名称。
- [plugin_runtime.go](../src/foldarc/plugin_runtime.go) 管理采集时机。启动和重新启用时先建立基线，不回读旧内容。自动采集前复核最新授权。宿主通过 `a.update` 在主线程提交视图更新。
- [shelf_store.go](../src/foldarc/shelf_store.go) 负责暂存、同名处理、去重、限额、回收和占用保护。`files` 是可浏览副本，`records` 是收据与额外格式。记录名由可见文件名的 SHA-256 生成，额外格式只用数字编号。未登记的文件不会被清理。摘要只用于完整性检查，数据没有加密。
- [shelf_upgrade.go](../src/foldarc/shelf_upgrade.go) 负责识别和接续旧版默认中转站。`-v1` 表示存储结构版本，与应用版本无关。保留插件 ID 和存储位置，升级时不能按新版本号重建空库。
- [shelf_rename.go](../src/foldarc/shelf_rename.go) 在写锁内同步改名、移动记录目录并更新清单。`Named` 标记用户命名，避免列表摘要遮住新名称。改名保留采集时间、原始格式和内容校验值。
- [shelf_view.go](../src/foldarc/shelf_view.go) 复用文件列表、缩略图、预览、选择、筛选和压缩草稿。存入文件中转站采用复制语义。剪切板自动读取文件列表时不主动遍历源目录。
- 接口测试使用 [fakeDevice](../src/foldarc/shelf_test.go)，不需要读写用户剪切板。Windows 的 [原生测试](../src/foldarc/plugin_clip_windows_test.go) 分别验证内存块、图像转换及可选的独立窗口站。不能分配独立窗口站时，系统往返用例跳过。

## Windows 与其他平台

Windows 适配器只在开启后检查[剪切板序号](https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-getclipboardsequencenumber)。自动收集时遵循[微软的历史排除标记](https://learn.microsoft.com/en-us/windows/win32/dataxchg/clipboard-formats)。对象需能以可读取的全局内存块提供，恢复时按格式名重新注册。格式的应用语义由接收软件解释。没有反序列化或运行内嵌程序的步骤。

浏览器版只处理用户手动授予的粘贴、拖放和选择。未来适配鸿蒙 PC 和移动端时，可沿用清单、状态、配额与数据模型。平台层分别实现文件授权、私有存储、手动粘贴和允许的历史采集。在平台不提供持续观测时隐藏自动采集能力。对于内容 URI，先通过系统授予的读取接口取得输入流，在应用私有目录完成暂存。触屏入口应支持分享、长按和多选。当前没有鸿蒙构建或设备验证。

## 交给 AI 的开发任务模板

```text
阅读 src/plugins/adapter.go、manifest.schema.json 和现有两个清单。
描述入口、数据来源、是否需要自动读取、单条和总容量、卸载时的数据保留方式。
仅声明必要能力。新能力先扩展 schema 和 Parse 的测试，再修改宿主操作。
用隔离临时目录、合成字节和假的 Clipboard 设备测试。
覆盖拒绝授权、暂停、重启、重复数据、超限、并发、占用中、损坏记录及取消。
验证现有包和源文件不被改写，路径和正文不进入调试日志。
输出变更文件、校验命令、测试结果、跳过项和不支持的平台。
```

## API 1 集合筛选栏

Windows 桌面宿主读取清单里的可选字段 `filterBar`。剪切板和文件中转站均声明 `"filterBar": "status"`。第三方收集区可复用同一组日期和类型筛选器。

| 值 | 布局 |
| --- | --- |
| `status` 或省略 | 底部状态栏，右侧显示用量 |
| `toolbar` | 路径栏下方独立一行 |
| `none` | 隐藏筛选器 |

宿主只接受以上三种布局，字段不能包含脚本或任意命令。筛选项位于集合根目录，进入普通子目录后隐藏。管理入口在「设置 → 插件」。
