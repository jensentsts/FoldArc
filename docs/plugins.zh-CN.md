# 为叠卷 Rust 版开发插件

想在左侧加一个独立的文件集合，可从 [评审资料](examples/review-shelf.json) 开始。想让右侧预览栏认识新的文件类型，可直接试用 [十六进制预览](examples/hex-preview.faplug)。两份样例都在 Rust 桌面端的窗口自检中加载。

## 先试一次

1. 打开「设置 → 插件」，把样例拖入页面，或点「添加插件」。安装后需要手动启用。
2. 启用「评审资料」，打开文件工作台，向这个根节点放入一份测试文件。
3. 启用 Hex View，在文件列表选中一个小型 .bin 文件。右侧应该显示十六进制文本。
4. 停用后再选择同一文件，确认不再调用该插件。更换包内容后需要重新授权。卸载文件集合会保留已存的数据。

## API 1 · 手动收集文件

提交一个不超过 8 KiB 的 UTF-8 JSON 文件。可修改示例的 id、name、version、quotaMiB 和 days。id 以小写英文字母开头，长度不超过 32 个字符，只用小写字母、数字和连字符。不要使用已有插件的名称和标识。

| 字段 | 支持值 |
| --- | --- |
| api | 1 |
| source | manual |
| icon | station |
| quotaMiB | 32、128、512、2048 |
| days | 1、7、30 |
| capabilities | 按示例顺序填写 files.import、paste.user、store.temporary |

此接口接受用户主动导入和粘贴的文件。没有后台监听剪切板、执行命令、直接读取任意目录的权限。设置由宿主管理，导入时检查容量与保留期限。

## API 2 · WebAssembly 文件预览

源文件包括 [manifest.json](examples/hex-preview/manifest.json) 和 [preview.wat](examples/hex-preview/preview.wat)。在已有 WABT 和 Python 的开发环境里，可在样例目录运行以下命令。叠卷用户只需要最终的插件包。

```sh
wat2wasm preview.wat -o preview.wasm
python -m zipfile -c example.faplug manifest.json preview.wasm
```

包是一个不超过 256 KiB 的 ZIP。根目录只放 manifest.json 和 preview.wasm，禁止加密或链接。清单最多 8 KiB。extensions 为 1 至 16 个互不重复的小写后缀，省略点号。宿主会拒绝已保留的格式。output 选 text 或 rgba。

### 在文件预览页注册开关

在清单中加入 `"previewToggle": true`，再由用户在「设置 → 插件」启用插件。只有声明了这个字段且正在启用的预览插件，才会在「设置 → 文件预览」显示开关。省略字段或设为 `false` 时，不显示此项。查看设置不会运行 WebAssembly。

- 在「文件预览」关闭开关，只暂停该插件的预览。在原处可重新打开，插件授权不变。
- 在「插件」停用或卸载插件，或者插件因异常暂停时，整行消失。用户无法从旧的设置项重新授权。
- 停用后重新启用会保留预览偏好。卸载会清除这份偏好，重新安装后仍需手动启用。

模块只声明一个普通 32 位线性内存，导出 memory 和 `preview(i32, i32) -> i64`。禁止导入、启动函数、表和共享内存。初始页数上限 124，需允许宿主再追加四页，最大总共 128 页。不要链接需要 WASI 的标准输出或文件接口。

- 宿主在新增内存中写入文件开头至多 256 KiB。两个入参依次是首地址和实际字节数。插件收不到文件路径。
- 返回 0 表示不处理。其他返回值的高 32 位是输出首地址，低 32 位是字节长度。
- text 使用 UTF-8，最多 128 KiB，不能含 NUL 字节。
- rgba 前八个字节依次是宽、高，均为小端 u32。接着是按行排列的非预乘 RGBA8。宽高各为 1 至 2048，像素数据合计不超过 1 MiB。

## 发布前检查

至少测试空输入、截断输入、损坏数据和大文件。运行时有 8 MiB 线性内存限额、指令预算及约 2.5 秒的独立进程超时。返回越界、解码异常或超时会暂停插件。可以在插件页刷新后重试。宿主根据已授权包的 SHA-256 值检查文件是否被替换，这不能证明作者身份。

审核实现可参阅 [清单检查与执行](../rust/app/src/plugins.rs)、[授权存储](../rust/app/src/plugins/registry.rs) 和 [预览进程](../rust/app/src/desktop/host.rs)。第三方清单不能通过声明同名 ID 获得内置能力。WebAssembly 插件只能使用本文列出的接口，拿不到文件系统路径、外部程序或进程句柄。

## Windows 本地预览

内置 Office 分页由宿主在单独的预览进程中完成，输入不超过 256 KiB，输出长边不超过 1600 像素。表格预览使用简化网格，表名由宿主显示在翻页栏中。

用户可以单独授权本机的 LibreOffice 或 KiCad CLI。宿主只把支持格式的临时副本交给指定程序，输入上限 32 MiB，等待上限 15 秒。程序路径或文件标识发生变化后要重新授权。Windows 作业对象限制运行时间和资源，外部程序仍有当前用户的访问权限。仅授权可信的本机程序。实现见 [外部转换](../rust/app/src/desktop/providers/converter.rs)。
