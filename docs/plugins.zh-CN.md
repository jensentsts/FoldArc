# 官方插件开发与验证

叠卷 1.6 本地预览使用编译进程序的提供程序。两个官方清单和图标随主程序分发。在「设置 → 插件」里卸载时，宿主注销提供程序并停止采集。离线重装会恢复注册，需手动启用。用户可单独清空数据。升级主程序即可更新内置插件。

当前 API 面向源码贡献者。宿主没有加载任意 DLL、脚本、外部清单或联网插件市场的入口。查看[安装、使用与数据保留](guide.zh-CN.md#官方插件)。

## 五分钟检查一份清单

1. 将 [station.json](../src/plugins/station.json) 复制到自己的开发目录，修改 `id` 和 `name`。`id` 使用小写英文字母开头，长度不超过 32 个字符，其余字符允许数字和连字符。
2. 在编辑器中关联 [manifest.schema.json](../src/plugins/manifest.schema.json)。全部字段必填，文件最大 8192 字节。`capabilities` 按示例中的顺序给出。
3. 在仓库根目录运行以下命令，最后一个路径可改为你的清单。

```sh
go run ./tools/plugincheck src/plugins/clipboard.json src/plugins/station.json
go test ./src/plugins
go test -run 'Shelf|Station|HistoryOpt|ClipExclusions|NativeMixed' ./src/foldarc
go test -tags portable ./...
```

`plugincheck` 每份清单输出一行 JSON。`ok` 为 `false` 时读取 `error`。成功退出码为 0，校验失败为 1，缺少参数为 2。重复字段、陌生字段、相同 ID、来源与能力不一致都会被拒绝。该命令只做校验。新增提供程序需要代码审查、宿主注册和重新构建。

| 来源 | 能力 | 触发条件 |
| --- | --- | --- |
| `manual` | `files.import`、`paste.user`、`store.temporary` | 选择文件、拖放、主动粘贴、从工作区放入 |
| `clipboard` | `history.read`、`clipboard.restore`、`store.private` | 启用后监听新变化，用户手动还原 |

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
