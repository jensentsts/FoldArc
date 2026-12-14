### Windows 安装与升级修复

- 安装器不再请求 Windows 关闭占用文件的程序。若叠卷正在运行，请先保存压缩包的修改并退出叠卷。资源管理器可以保持打开。
- 右键菜单组件按版本分别存放，升级、修复安装都不会覆盖正在使用的菜单 DLL。新安装默认关闭右键菜单，升级保留已有设置。需要启用或更新时，在「设置 → 压缩与解压 → 资源管理器右键菜单」点「启用 / 修复」。
- 减少资源管理器在双击文件和显示菜单时的同步查询。可直接覆盖安装旧版，无需先卸载。

### English

Windows Setup no longer asks Restart Manager to close applications. Save your edits, exit FoldArc and install over the current version. Keep File Explorer open. Menu components now use versioned filenames. Setup preserves existing menu registrations and leaves the menu off on new installations. Enable or update it under **Settings → Archives → File Explorer menu**.

### 日本語

Windows 版のインストーラーは他のアプリの終了を要求しません。書庫の変更を保存し、FoldArc を終了して上書きインストールしてください。エクスプローラーは開いたままで構いません。右クリックメニューのファイルはバージョン別に保存されます。既存の設定は維持され、新規インストール時は無効です。有効化や更新は「設定 → 圧縮と展開」で行えます。

Windows 安装程序提供简体中文、英语和日语，未进行代码签名。macOS 安装包未使用 Developer ID 签名，应用未经 Apple 公证。
