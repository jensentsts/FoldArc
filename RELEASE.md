### 文件管理器与嵌套压缩包

- 从首页右下角进入**文件管理器**，浏览本地目录、预览文件、连续看图，或直接压缩所选项目。
- 双击包内的压缩包即可进入。密码按层输入，内外层同名也能区分。密码相同时可选「使用上层密码」。取消输入会留在原处。
- 单击 `..` 逐级返回。内包回到外包，最外层回到磁盘上的所在文件夹，并自动选中刚离开的压缩包。
- 框选可从 `..` 行开始或拖过该行，跨屏滚动仍保留选区。返回行本身不会被选中。
- 修复大内包触发外部编辑的 512 MiB 限制，以及预览区误报 ZIP 损坏的问题。

内层编辑仅支持另存为独立的**未加密 ZIP**，原包保持不变。临时展开的内包可能含有明文，返回、取消或正常退出时会清理。

### English

Browse local folders from **File manager** and double-click nested archives to open them. Each level accepts its own password. Use `..` to return to the parent archive or the containing folder with the previous archive selected. Drag selection now works across the parent row and long lists. Save nested edits as a separate **unencrypted ZIP**.

### 日本語

ホームの「ファイルマネージャー」からローカルフォルダーを閲覧できます。アーカイブ内の別のアーカイブをダブルクリックで開き、階層ごとにパスワードを入力できます。`..` で戻ると、直前のアーカイブが選択されます。親フォルダー行をまたいだ範囲選択にも対応しました。内側の変更は別の**暗号化されていない ZIP** に保存できます。

---

Windows 安装程序提供简体中文、英语和日语，未进行代码签名。macOS 安装包未使用 Developer ID 签名，应用未经 Apple 公证。
