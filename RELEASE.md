## 叠卷 1.6.3 · 在压缩包里查表、读文档

打开一份项目资料包，选中 Excel 文件，在底栏切到「预算」工作表。展开预览，按 Ctrl+F 查找供应商，按 F3 跳到下一处，复制需要的内容后按 Esc 回到原来的页面。整个过程可以在叠卷里完成。

### 办公文档预览

- 工作表名称和翻页控件移到底栏，文件名、格式与大小在顶栏同行显示。表格从预览区左上角开始绘制。
- 用 Ctrl+Page Up / Page Down 切换工作表。查找覆盖已提取的工作表内容，Shift+F3 可往回找。
- Word 正文按段落分页。支持的内嵌 Excel 工作簿会接在正文后，直接切到工作表即可查看。
- 改进大工作簿和包内文档的识别、翻页与缓存。增加部分旧版 XLS 的内置预览。预览不会执行宏，也不会重新计算公式。复杂排版、图表和旧格式可能只显示部分内容。

### Windows 操作

- 在地址栏、搜索框、重命名框和可选文字上右键，或按 Shift+F10 打开编辑菜单。密码框禁用剪切和复制。
- 停用预览插件后，「文件预览」里对应的开关随即消失。重新启用插件时保留之前的预览偏好。
- 资源管理器注册结果显示在对应的设置项，清理缓存和安装插件的提示也留在操作所在的页面。

### 下载

Windows x64 可选择安装版或便携 ZIP。macOS 提供 Apple Silicon 和 Intel 的 PKG 与 ZIP，Linux 提供 x64 和 arm64 的 DEB 与 TAR.GZ。Windows 安装包未签名，macOS 版未经 Apple 公证。

[使用手册](https://github.com/jensentsts/FoldArc/blob/v1.6.3/docs/guide.zh-CN.md) · [插件开发](https://github.com/jensentsts/FoldArc/blob/v1.6.3/docs/plugins.zh-CN.md) · [Windows Rust 版](https://github.com/jensentsts/FoldArc/releases/tag/v1.6.3-rust)
