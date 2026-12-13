### Windows 右键菜单与新建格式

- 资源管理器支持 ZIP、7Z 快速压缩、分别压缩、智能解压、校验和 ISO 挂载。在「设置 → 压缩与解压」中启用或移除。若 Windows 11 拒绝未签名的身份包，可使用「显示更多选项」。
- Windows 原生版可在确认后完整解压并启动包内的 EXE 或 MSI。输出目录会保留，方便程序继续读取依赖。请只运行可信程序。
- 新建 7Z、RAR5、ISO 9660 / Joliet。RAR5 内置仅存储模式，压缩模式需另装 RAR 命令行工具。
- 支持创建和打开传统 `.z01` / `.zip` 跨盘包，自动合并分卷 ISO 供挂载。新增 Deflate64、LZMA、PPMd 的 ZIP 读取支持。

### English

Create 7z, RAR5 and ISO images. RAR compression requires a separate RAR CLI. The built-in writer uses Store. Create and read traditional split ZIPs and mount split ISOs. Use Explorer actions on Windows and confirm before running an archived EXE or MSI. The classic menu remains available when Windows 11 refuses the unsigned identity package.

### 日本語

7z、RAR5、ISO の作成、分割 ZIP の読み書き、分割 ISO のマウントに対応しました。内蔵 RAR5 は無圧縮です。圧縮には別途 RAR CLI が必要です。Windows では右クリックメニューと、確認後の EXE・MSI の起動が利用できます。未署名のパッケージを登録できない場合は従来のメニューを使用してください。

Windows 安装程序提供简体中文、英语和日语，未进行代码签名。macOS 安装包未使用 Developer ID 签名，应用未经 Apple 公证。
