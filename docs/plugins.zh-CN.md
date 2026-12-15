# 叠卷插件开发 · API 1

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

外部插件只允许手动收集。清单不能指定执行文件、脚本、DLL、网络地址或存储路径，也不能请求自动读取剪切板。自动历史仅由内置 Windows 适配器在用户启用后采集。LibreOffice 和 KiCad 是内置预览适配器，需要用户另行安装对应软件。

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
