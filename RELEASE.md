### 路径栏、大目录性能与深浅色界面

- 路径栏保留根目录与当前位置。点击省略号查看全部上级目录，点击空白处编辑，右侧按钮复制完整路径。支持粘贴嵌套包路径并逐层输入密码。
- Windows 支持 `Ctrl+L`、`Alt+D`、`F4` 编辑路径，`Enter` 跳转，`Esc` 取消，`Ctrl+Shift+C` 复制当前位置。
- 新的深浅配色区分目录树、选中行和预览。窄窗口自动精简列，浏览器小窗口将预览移到文件列表下方。
- 减少 ZIP 索引和搜索的内存分配。回访大目录可复用名称排序，滚动时保留选中统计，只更新新出现的条目。[基准测试](https://github.com/jensentsts/FoldArc/blob/v1.4.0/docs/performance.md)

### English

The address bar now supports editing, copying and revisiting nested locations. Open the ellipsis to see hidden folders. Large directories reuse their last default sort order, scrolling avoids recounting the selection and ZIP indexing uses less memory. Light and dark themes now distinguish the file list, tree and preview more clearly.

### 日本語

アドレスバーからパスを編集、コピーし、入れ子の書庫に移動できます。`…` で省略された階層を表示します。大きなフォルダーの再表示、検索、スクロールを高速化し、ZIP の読み込み時のメモリ割り当てを削減しました。ライト・ダーク両テーマの配色を更新しました。

Windows 安装程序提供简体中文、英语和日语，未进行代码签名。macOS 安装包未使用 Developer ID 签名，应用未经 Apple 公证。
