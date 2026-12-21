package main

import (
	"sort"
	"strings"
	"sync"
)

// Only localize application strings. Never run a replacer over serialized
// state: archive paths, user text and document contents must be lossless.
var languages [2]*strings.Replacer
var labels = map[string][2]string{}
var initLanguages sync.Once

func buildLanguages() {
	var keys []string
	for _, line := range strings.Split(strings.TrimSpace(catalog), "\n") {
		f := strings.Split(line, "|")
		if len(f) != 3 {
			panic("bad translation: " + line)
		}
		keys = append(keys, f[0])
		labels[f[0]] = [2]string{f[1], f[2]}
	}
	sort.SliceStable(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	for i := range languages {
		var pairs []string
		for _, key := range keys {
			pairs = append(pairs, key, labels[key][i])
		}
		languages[i] = strings.NewReplacer(pairs...)
	}
}
func (a *app) translate(s string) string {
	if a.lang <= 0 || a.lang > len(languages) {
		return s
	}
	initLanguages.Do(buildLanguages)
	if translated, ok := labels[s]; ok {
		return translated[a.lang-1]
	}
	// Every source phrase contains a Han character. Skip formatting for
	// numeric fields, file extensions and UI values already in English.
	for _, r := range s {
		if r >= 0x3400 && r <= 0x9fff {
			return languages[a.lang-1].Replace(s)
		}
	}
	return s
}

// A presented view starts as a shallow snapshot. Copy each slice only once
// on its first write, even if thumbnails, localization and Shell icons all
// touch the same rows. The model stays reusable across language switches.
func writableSlice[T any](data, original []T) []T {
	if len(data) != 0 && len(original) != 0 && &data[0] == &original[0] {
		return append([]T(nil), data...)
	}
	return data
}

// The output field, tab and title must agree, even after switching
// languages. The destination is a filename once a draft has one.
func (a *app) displayTitle(title string) string {
	if a.v.Screen == "home" || a.v.Collection || a.v.ShelfTop || a.v.Draft && title == "新建压缩包" && a.activeTab() == nil {
		return a.translate(title)
	}
	return title
}

func (a *app) present() view {
	v := a.v
	v.Actions = a.browserCommands()
	v.Published = len(a.publishedFiles()) > 0
	v.RootPreference = a.translate(rootPreference)
	v.CanStoreFiles = a.cfg.permitsShelf(stationID, "files.import")
	v.CanRecordPaths = a.cfg.permitsShelf(clipID, "history.paths")
	v.SendArchive = a.canSendArchive()
	if v.Settings == 5 {
		v.PreviewToggles = a.previewSettings()
	}
	if v.Settings == 6 && v.Plugins != nil {
		panel := *v.Plugins
		panel.Previews = a.previewRows(&panel)
		panel.Diagnostic = a.translate(panel.Diagnostic)
		v.Plugins = &panel
	}
	if v.Settings == aboutTab+1 {
		v.About = a.aboutPage()
	}
	v.EmptyArchive = v.listing() && !v.MountOnly && v.Query == "" && v.Dir == rootID && (v.Draft || v.HasArchive) && len(v.Rows) == 0
	if d := a.history.draft; d != nil && v.Screen != "home" {
		v.DraftID = d.id
	}
	a.tileView(&v)
	v.Across = max(1, a.tileCols)
	if len(v.Places) > 0 {
		v.Tree = append(append([]nodeView(nil), v.Places...), v.Tree...)
		v.Places = nil
	}
	if v.ShelfTop && a.b != nil && a.b.shelf != nil && len(a.selection) == 1 && historyAvailable {
		for id := range a.selection {
			if id < 0 || id >= len(a.b.items) {
				continue
			}
			r := a.b.shelf.records[a.b.items[id].name]
			v.Restorable = r != nil && r.Key != ""
			v.TextClip = v.Restorable && v.Shelf == clipID && r.Kind == "文本"
		}
	}
	if a.b != nil && (v.listing() || v.Screen == "gallery") {
		if sel := a.actionSelection(); len(sel) == 1 {
			for id := range sel {
				if id < 0 || id >= len(a.b.items) {
					continue
				}
				e := a.b.items[id]
				v.Current = &row{ID: id, Archive: !e.dir && nestedArchive(e.name), Mark: "✓", Picture: e.picture, CanOpen: !e.dir && (canChooseEditor(e.name) || a.b.local && localProgram(e.name))}
				if e.dir {
					v.Current.Icon = "dir"
				}
			}
		}
	}
	v.Editing = len(a.edit.copies)
	v.HasUnsaved = a.unsavedCount() > 0
	v.CanEdit = v.HasArchive && !v.ReadOnly
	v.Exit = a.edit.exit
	if v.Failed {
		v.FailureTitle = a.translate("文件操作失败")
		v.FailureMessage = a.translate(v.Status)
		if reason, detail, ok := strings.Cut(v.Status, "  "); ok && a.failureDetail != "" {
			v.FailureTitle = a.translate(reason)
			v.FailureMessage = detail
		}
		v.FailureMessage = strings.Join(strings.Fields(v.FailureMessage), " ")
	}

	if a.lang == 0 {
		return v
	}
	tr := a.translate
	if a.cfg.hasShelves() {
		for i, n := range v.Tree {
			if n.TabID > shelfBase {
				v.Tree = writableSlice(v.Tree, a.v.Tree)
				v.Tree[i].Name = tr(n.Name)
			}
		}
		if v.Shelf != 0 && len(v.Crumbs) > 0 {
			v.Crumbs = append([]nodeView(nil), v.Crumbs...)
			v.Crumbs[0].Name = tr(v.Crumbs[0].Name)
		}
		if v.ShelfTop {
			v.ShelfUsage = tr(v.ShelfUsage)
		}
	}
	v.Title = a.displayTitle(v.Title)
	if v.Draft && v.Title != a.v.Title {
		for i, n := range v.Tree {
			if n.ID == rootID && n.Name == a.v.Title {
				v.Tree = writableSlice(v.Tree, a.v.Tree)
				v.Tree[i].Name = v.Title
				break
			}
		}
	}
	v.Kind = tr(v.Kind)
	v.Description = tr(v.Description)
	v.Estimate = tr(v.Estimate)
	v.Summary = tr(v.Summary)
	if before, after, ok := strings.Cut(v.Status, "  "); ok {
		v.Status = tr(before) + "  " + after
	} else {
		v.Status = tr(v.Status)
	}
	for i := range v.Rows {
		kind := v.Rows[i].Type
		if kind == "目录" || kind == "文件" || kind == "文件位置" || v.Draft {
			if translated := tr(kind); translated != kind {
				v.Rows = writableSlice(v.Rows, a.v.Rows)
				v.Rows[i].Type = translated
			}
		}
	}
	if v.Preview.Kind == "summary" {
		v.Preview.Info = tr(v.Preview.Info)
		if v.Selected > 1 {
			v.Preview.Title = tr(v.Preview.Title)
		} else if v.Selected == 0 && v.Dir == rootID && v.Preview.Title == a.v.Title {
			v.Preview.Title = v.Title
		}
	}
	v.Preview.Note = tr(v.Preview.Note)
	for i, l := range v.Preview.Lines {
		if l.Kind == "pair" {
			v.Preview.Lines = writableSlice(v.Preview.Lines, a.v.Preview.Lines)
			v.Preview.Lines[i].Text = tr(l.Text)
		}
	}
	if v.Dialog != nil {
		d := *v.Dialog
		if strings.HasPrefix(d.Title, "删除所选的") && v.Selected > 1 {
			d.Detail = tr(d.Detail)
		}
		if d.Title == "文件被占用或无法检查" {
			for _, s := range []string{"文件仍被占用", "文档仍在编辑", "文件仍在修改，请保存后重试", "编辑副本丢失、过大或不可读"} {
				d.Detail = strings.ReplaceAll(d.Detail, " · "+s, " · "+tr(s))
			}
		}
		if d.Title == "运行压缩包内的程序？" {
			for _, action := range []string{"仅解压", "解压并运行"} {
				d.Detail = strings.Replace(d.Detail, "\n"+action+"  ", "\n"+tr(action)+"  ", 1)
			}
		}
		if d.Title != "添加到压缩包" {
			if before, after, ok := strings.Cut(d.Note, "  ·  "); ok {
				d.Note = tr(before) + "  ·  " + after
			} else {
				d.Note = tr(d.Note)
			}
		}
		if before, after, ok := strings.Cut(d.Detail, "  →  "); ok && (d.Title == "添加到压缩包" || d.Title == "替换同名文件？") {
			d.Detail = tr(before) + "  →  " + after
		}
		d.Title = tr(d.Title)
		d.Primary = tr(d.Primary)
		d.Secondary = tr(d.Secondary)
		d.Other = tr(d.Other)
		v.Dialog = &d
	}
	return v
}

const catalog = `
文件删除|File deletion|ファイルの削除
已移入回收站|Moved to Trash|ごみ箱に移動しました
未能全部移入回收站，请检查列表|Some items could not be moved to Trash. Check the list.|一部の項目をごみ箱に移動できませんでした。一覧を確認してください
快捷删除跳过叠卷的确认。无法回收时停止。|Quick delete skips confirmation. If Trash is unavailable, deletion stops.|クイック削除では確認を省略します。ごみ箱が使えない場合は停止します。
删除方式|Delete mode|削除方法
移入回收站|Recycle|ごみ箱に移動
永久删除|Delete permanently|完全に削除
删除设置|Deletion settings|削除設定
删除快捷键|Delete shortcuts|削除キー
快捷删除|Quick delete|クイック削除
Del 删除 · Shift+Del 永久删除|Del to delete · Shift+Del to skip the bin|Del で削除 · Shift+Del で完全に削除
Ctrl+Z 撤销上一次回收|Ctrl+Z to undo deletion|Ctrl+Z で削除を元に戻す
仅适用于本地文件和文件夹。压缩包、剪切板和中转站单独管理。|Local files and folders only. Archives, clipboard history and the file shelf are managed separately.|ローカル項目のみが対象です。書庫、クリップボード履歴、一時保管は個別に管理します。
优先回收，无法回收时不会静默删除。|Stop if the item cannot be recycled.|ごみ箱に移動できない場合は停止します。
跳过叠卷的回收确认，保留系统提示|Skip the FoldArc prompt. Keep Windows warnings.|叠卷の確認を省略し、Windows の警告は表示します
跳过回收站。每次都需确认，无法撤销。|Skip the bin and always confirm. This cannot be undone.|毎回確認して、ごみ箱を経由せずに削除します。元に戻せません。
遵循 Windows 对各驱动器的回收设置。|Use the Windows setting for each drive.|ドライブごとの Windows の設定に従います。
从压缩包移除…|Remove from archive…|書庫から削除…
分别压缩为 ZIP|Create separate ZIPs|個別に ZIP に圧縮
删除所选项目？|Delete the selection?|選択項目を削除しますか？
升序|Ascending|昇順
降序|Descending|降順
压缩|Compress|圧縮
原位置已有同名项目，请在回收站中还原|Name conflict. Restore from the Recycle Bin instead.|同名の項目があります。ごみ箱で復元してください
可从 Windows 回收站还原。|You can restore these items from the Windows Recycle Bin.|Windows のごみ箱から復元できます。
回收站|Recycle Bin|ごみ箱
回收站属性|Recycle Bin properties|ごみ箱のプロパティ
在新窗口中打开|Open in new window|新しいウィンドウで開く
复制文件夹|Copy folder|フォルダーをコピー
将跳过回收站，无法撤销。|Skip the Recycle Bin. This cannot be undone.|ごみ箱を経由しません。元に戻せません。
已创建  |Created  |作成しました
已删除|Deleted|削除しました
已移入回收站  ·  Ctrl+Z 撤销删除|Recycled  ·  Ctrl+Z to undo|ごみ箱に移動しました  ·  Ctrl+Z で元に戻す
已还原到原位置|Restored to original location|元の場所に復元しました
已选 %d 项|%d selected|%d 項目を選択中
快捷方式没有可用的本地目标|Shortcut target unavailable|ショートカットのリンク先が見つかりません
快速压缩为 ZIP|Quick ZIP|ZIP に圧縮
打开回收站|Open Recycle Bin|ごみ箱を開く
打开快捷方式|Open shortcut|ショートカットを開く
打开文件或文件夹…|Open file or folder…|ファイルかフォルダーを開く…
打开目标位置|Open target location|リンク先を表示
按 Windows 设置处理。永久删除前由系统确认。|Windows controls recycling and confirms permanent deletion.|Windows の設定に従います。完全に削除する前にはシステムが確認します。
排序|Sort by|並べ替え
撤销删除|Undo delete|削除を元に戻す
操作完成  ·  |Completed  ·  |完了  ·
放入文件或文件夹…|Add files or folders…|ファイルかフォルダーを追加…
复制路径或文件名|Copy path or name|パスまたはファイル名をコピー
文件已变动，请刷新后重试|The selection changed. Refresh and try again.|項目が変更されました。更新して再試行してください
新建…|New…|新規作成…
无法移入回收站，已停止删除|Cannot recycle. Deletion stopped.|ごみ箱に移動できないため削除を停止しました
无法还原，请在回收站中查看|Cannot undo. Check the Recycle Bin.|復元できません。ごみ箱を確認してください
更多|More|その他
查看|View|表示
正在删除…|Deleting…|削除中…
正在压缩…|Compressing…|圧縮中…
正在打开回收站…|Opening Recycle Bin…|ごみ箱を開いています…
正在读取目录…|Reading folder…|フォルダーを読み込み中…
正在还原…|Restoring…|復元中…
永久删除…|Delete permanently…|完全に削除…
永久删除所选项目？|Permanently delete the selection?|選択項目を完全に削除しますか？
添加文件或文件夹…|Add files or folders…|ファイルかフォルダーを追加…
清空回收站…|Empty Recycle Bin…|ごみ箱を空にする…
移入回收站？|Move to Recycle Bin?|ごみ箱に移動しますか？
移除记录…|Remove entry…|履歴から削除…
粘贴到此文件夹|Paste into folder|ここに貼り付け
系统菜单|System menu|システムメニュー
视图…|View…|表示…
解压到…|Extract to…|展開先を指定…
解锁编辑|Unlock to edit|ロックを解除して編集
请选择文件或文件夹|Select a file or folder|ファイルかフォルダーを選択してください
中转站随临时目录切换，旧文件保留在原位。清理仅移除已完成的相册和拖出副本。|The file shelf follows the temporary folder. Existing files stay in place. Cleanup removes only finished album and drag copies.|一時保管の場所は一時フォルダーに従います。元のファイルは残り、完了したアルバムとドラッグ用のコピーのみ削除されます。
管理插件|Manage plugins|プラグインの管理
保留时间|Keep for|保存期間
打开存储目录|Open storage folder|保存先を開く
随叠卷提供 · 离线重装 · 卸载保留数据|Included with FoldArc · Reinstall offline · Uninstalling keeps data|標準付属 · オフラインで再インストール可能 · 削除後もデータを保持
自动记录仅限 Windows 桌面版。此版本仅响应主动粘贴。|Automatic history is available on Windows desktop. Paste manually in this version.|自動記録は Windows デスクトップ版のみです。この版では手動で貼り付けます。
主动放入文件、图片或文字。中转副本随容量和期限清理，重要内容请另存。|Add files, images or text. Save important items elsewhere before the shelf reaches its size or time limit.|ファイル、画像、テキストを追加できます。容量や期限により削除されるので重要な内容は別途保存してください。
每个插件最多 512 项。|Up to 512 items per plugin.|各プラグインは最大 512 件です。
页码|Page number|ページ番号
播放或暂停|Play or pause|再生または一時停止
缩小|Zoom out|縮小
放大|Zoom in|拡大
拖到左侧目录|Drag to the tree|左のツリーにドラッグ
粘贴|Paste|貼り付け
移除所选记录|Remove selected entries|選択した記録を削除
删除所选项目|Delete selection|選択した項目を削除
请使用 Ctrl+V 粘贴|Use Ctrl+V to paste|Ctrl+V で貼り付けてください
拖入失败，请使用打开文件或文件夹|Drop failed. Use Open file or folder.|ドロップに失敗しました。ファイルまたはフォルダーを開いてください。
请用放入按钮选择文件夹|Use Add to select a folder|追加ボタンでフォルダーを選択してください
此压缩包为只读，请先解锁|This archive is read-only. Unlock it first.|読み取り専用です。先にロックを解除してください。
关于叠卷|About|アプリ情報
叠卷 · FoldArc|FoldArc|FoldArc
作者|Author|作者
更新记录|Release notes|更新履歴
所有版本|All releases|すべてのリリース
许可与致谢|Licenses & credits|ライセンスと謝辞
叠卷源代码|Application source|アプリのソースコード
Windows 界面框架 · 果核团队|Windows UI framework · ghboke|Windows UI フレームワーク · ghboke
7z 读取库 · Matt Dainty|7z reader · Matt Dainty|7z 読み込み · Matt Dainty
全部第三方声明|Third-party notices|サードパーティの声明
组件、版权与许可原文|Components and full licenses|コンポーネントとライセンス原文
项目主页|Project page|プロジェクトページ
返回插件|Back to plugins|プラグインに戻る
启用插件|Enable plugin|プラグインを有効化
返回关于页|Back to About|概要に戻る
无法打开链接|Unable to open link|リンクを開けません
按日期、类型或内容查找|Search by date, type or content|日付・種類・内容で検索
单选后按 Ctrl+C 还原|Select one item and press Ctrl+C|項目を選択して Ctrl+C で復元
已保存在临时目录|Stored in the temporary folder|一時フォルダーに保存済み
拖入 JSON 清单即可添加|Drop a JSON manifest here|JSON マニフェストをドロップ
拖入 .faplug 或 JSON 文件|Drop a .faplug or JSON file|.faplug または JSON ファイルをドロップ
预览已关闭|Previews off|プレビューはオフです
停用后隐藏对应的预览设置|Disabling a plugin hides its preview settings|無効にすると対応するプレビュー設定が非表示になります
选择程序|Choose program|プログラムを選択
自动检测|Auto-detect|自動検出
轻量预览|Basic preview|簡易プレビュー
内置绘图引擎|Built-in renderer|内蔵描画エンジン
工程图|Drawings|図面
已卸载|Uninstalled|アンインストール済み
正在检测…|Detecting…|検出中…
未找到 LibreOffice|LibreOffice not found|LibreOffice が見つかりません
未找到 KiCad CLI|KiCad CLI not found|KiCad CLI が見つかりません
仅读取文件开头 256 KiB|Reads the first 256 KiB only|先頭 256 KiB のみ読み込み
预览插件接口无效|Invalid preview plugin interface|プレビューのインターフェースが無効です
请选择对应的预览程序|Select the matching program|対応するプログラムを選択してください
已添加预览插件，启用后生效|Plugin installed. Enable to use.|追加しました。有効にすると利用できます
请先停用相同扩展名的插件|Disable the conflicting plugin first|先に同じ拡張子のプラグインを無効にしてください
此扩展名由系统或内置查看器处理|Reserved file type|予約済みの拡張子です
滚轮操作|Mouse wheel|ホイール操作
滚轮缩放 · Ctrl + 滚轮滚动|Wheel to zoom · Ctrl + wheel to scroll|ホイールで拡大縮小 · Ctrl + ホイールでスクロール
滚动|Scroll|スクロール
缩放|Zoom|ズーム
重置|Reset|リセット
操作示例|Try it out|操作例
试试滚轮和拖动|Use the wheel or drag to pan|ホイールやドラッグで操作
无法加载预览示例|Could not load the example|サンプルを表示できません
工程图预览|Drawing previews|図面プレビュー
Office 文档|Office documents|Office 文書
Office 文档预览已关闭|Office document previews are off|Office 文書のプレビューは無効です
指定路径|Set path|パスを指定
内置预览|Built-in preview|内蔵プレビュー
按 Windows 设置处理|Use Windows settings|Windows の設定に従う
目标文件夹|Destination folder|保存先
请从工作台打开此插件|Open this plugin in the workspace|ワークスペースからこのプラグインを開いてください
正在接收文件…|Receiving files…|ファイルを受信中…
请拖到具体的文件夹或驱动器|Drop onto a folder or drive|フォルダーまたはドライブにドロップしてください
不能将文件夹放入自身或其子目录|A folder cannot contain itself|フォルダー自身やその中には移動できません
添加插件|Add plugin|プラグインを追加
工作台插件|Workspace plugins|ワークスペース
运行时记录新复制的内容，历史未加密。|Records new copies while running. History is unencrypted.|起動中のコピーを暗号化せずに保存します。
跨文件夹收集文件，随时拖出或打包。|Collect from folders, then drag out or archive.|各フォルダーから集めてドラッグや圧縮。
存放方式|Storage|保存方法
智能|Smart|自動
始终保存副本|Always copy|常にコピー
仅引用|Link only|参照のみ
仅影响新放入的项目|New items only|新規項目のみ
本地文件使用引用，临时文件、包内文件和图文保存副本。原件丢失会使引用失效。|Links local files, copies temporary items. Lost originals break links.|ローカルは参照、一時項目はコピー。元のファイルが消えると参照は無効になります。
保留放入时的完整内容，原件改名或删除不影响副本。|Keep a snapshot even if the original is renamed or deleted.|元のファイルを改名・削除してもコピーを保持します。
仅接收有原路径的文件和目录。使用前核对原件，失效时请重新放入。|Only files and folders with a source path. Re-add broken links.|パスのある項目のみ。参照が無効な場合は再度追加してください。
预览插件|Preview plugins|プレビュープラグイン
需在本机安装对应软件|Requires a local installation|対応ソフトのインストールが必要です
Office 文档与 Visio 图表|Office documents and Visio diagrams|Office 文書と Visio 図面
PCB 电路板与原理图|PCB layouts and schematics|基板と回路図
已添加|Added|追加済み
选择 JSON 插件清单|Choose a JSON manifest|JSON マニフェストを選択
剪切板设置|Clipboard settings|クリップボードの設定
中转站设置|Shelf settings|一時保管の設定
无效的插件清单|Invalid plugin manifest|無効なマニフェストです
插件异常，已暂停此插件|Plugin error. This plugin is paused.|エラーが発生したためプラグインを一時停止しました
请一次添加一个 JSON 插件清单|Add one JSON manifest at a time|JSON ファイルを 1 つずつ追加してください
已添加，启用后显示在文件工作台|Added. Enable to show in the workspace.|追加しました。有効にするとワークスペースに表示されます
请先切换到其他目录|Switch to a different folder first|他のフォルダーに切り替えてください
插件数量已达上限|No more plugin slots available|プラグイン数の上限です
插件已安装或名称重复|Duplicate plugin ID or name|ID または名前が重複しています
插件与内置插件重名|Name reserved for a built-in plugin|内蔵プラグインと同じ名前です
外部插件仅支持手动放入，不允许读取剪切板历史|Third-party plugins only accept manual input and cannot read history.|外部プラグインは手動追加のみで、履歴を読み取れません
插件已更改，请重新打开叠卷|Plugin changed. Reopen FoldArc.|プラグインが変更されました。再起動してください
引用已失效，请重新放入原文件或文件夹|Broken link. Add the original file or folder again.|参照が無効です。元の項目を再度追加してください
此内容没有持久路径，请切换为智能或副本模式|No source path. Choose Smart or Always copy.|元のパスがありません。自動またはコピーを選択してください
不能引用中转站自身或其上级目录|Cannot link the shelf or its parent folders|一時保管とその親フォルダーを参照できません
主动收集文件、文件夹和剪切板内容，整理好后直接打包。|Gather files and clipboard items into one archive.|ファイルやコピーした項目をまとめて圧縮できます。
官方插件|Official plugins|公式プラグイン
插件设置|Plugin settings|プラグイン設定
管理插件数据|Manage plugins|データ管理
插件|Plugins|プラグイン
随叠卷提供 · 可离线重装 · 卸载保留数据|Bundled · Offline reinstall · Data kept on removal|内蔵・オフラインで再インストール可能・削除時にデータを保持
剪切板|Clipboard|クリップボード
文件中转站|File shelf|一時保管
放入中转站|Send to shelf|一時保管へ
整包放入中转站|Store whole archive|書庫全体を一時保管
加入剪切板历史|Add to clipboard history|クリップボード履歴に追加
正在记录文件位置…|Recording file locations…|ファイルの場所を記録中…
已加入剪切板历史 · 仅记录位置|Added to clipboard history · Paths only|履歴に追加しました · 場所のみ
请先保存压缩包|Save the archive first|先に書庫を保存してください
使用上次保存的版本？|Use the last saved version?|前回保存したバージョンを使いますか？
未保存的更改不会包含在内。|Unsaved changes will be excluded.|未保存の変更は含まれません。
使用已保存版本|Use saved version|保存済みのバージョンを使う
临时文件请先保存到本地，再加入剪切板历史|Save temporary files locally before adding them to history|一時ファイルを保存してから履歴に追加してください
文件位置|File paths|ファイルの場所
放入原文件？|Send original files to the shelf?|元のファイルを一時保管しますか？
按中转站设置保存原文件，也可以只保留路径清单。|Use the shelf storage setting or keep just the path list.|一時保管の設定に従うか、パスの一覧のみを保存します。
放入原文件|Send files|元のファイル
仅保存路径清单|Paths only|パスのみ
正在读取文件位置…|Reading file paths…|ファイルの場所を読み込み中…
已放入 %d 项|Added %d items|%d 項目を追加しました
文件数量过多|Too many files|ファイル数が多すぎます
无效的文件路径|Invalid file path|ファイルのパスが無効です
中转站|Shelf|一時保管
启用历史|Enable history|履歴を有効化
卸载应用|Uninstall app|アプリのアンインストール
卸载|Remove|削除
重新安装|Reinstall|再インストール
停用|Disable|無効化
启用|Enable|有効化
上限 MiB|MiB|上限 MiB
保留|Keep|保持
启用后，仅在叠卷运行时记录新复制的图文和文件路径。历史未加密，可能包含敏感信息。|While running, logs new text, images and paths. Sensitive data may be saved unencrypted.|起動中のコピーを暗号化せずに保存します。機密情報にご注意ください。
保留应用原始格式|Keep app formats|元の形式を保持
含可读取的二进制对象 · 单次最多 96 MiB|Includes readable binary objects · 96 MiB per item|バイナリを含む・1 回 96 MiB まで
仅接收主动添加、拖入或粘贴的内容。副本存入临时目录，原文件不受影响。|Only files you add, drop or paste. Copies are temporary. Originals stay in place.|追加・ドロップ・貼り付けた項目だけを一時保存します。元のファイルは変更しません。
每个插件最多保留 512 项，启用期间按时间和容量从最早的记录开始清理。重要内容请另存。|Up to 512 items per plugin. Oldest items expire first. Save important files elsewhere.|最大 512 件。容量と期限に従い、古い項目から削除します。重要なファイルは別途保存してください。
还原到剪切板|Restore|復元
清空|Clear|消去
放入|Add|追加
所有日期|Any date|全期間
今天|Today|今日
退出搜索|Exit search|検索を終了
含子目录|Include subfolders|サブフォルダーを含む
返回驱动器|Back to drives|ドライブに戻る
正在搜索|Searching|検索中
已停止|Stopped|停止しました
结果已达上限，请缩小范围|Limit reached. Narrow your search.|上限に達しました。条件を絞ってください
请检查筛选条件|Check your filters|検索条件を確認してください
项结果|results|件
已检查|Checked|確認済み
已跳过|Skipped|スキップ
停止搜索|Stop|停止
重新搜索|Search again|再検索
正则表达式 · 匹配文件名|Regular expression · File name|正規表現 · ファイル名
请检查搜索表达式|Check the search expression|検索式を確認してください
搜索  Enter|Search  Enter|検索  Enter
所在目录|Location|場所
定位|Locate|表示
近 7 天|7 days|7 日間
全部|All|すべて
文本|Text|テキスト
文件工作台|File workspace|ファイルワークスペース
拖入文件或打开压缩包|Drop files or open an archive|ファイルをドロップするか書庫を開く
选择左侧项目或打开压缩包|Select an item on the left or open an archive|左側の項目を選択するか書庫を開く
复制全文|Copy all text|全文をコピー
复制选区，无选区时复制预览全文|Copy selection or all preview text|選択範囲またはプレビュー全文をコピー
剪切板文本|Clipboard text|クリップボードのテキスト
已复制文本|Text copied|テキストをコピーしました
对象|Object|オブジェクト
天|d|日
临时文件与副本|Temporary files and copies|一時ファイルとコピー
拖出与复制缓存|Drag and copy cache|転送キャッシュ
编辑副本|Working copies|編集中のコピー
其他工作文件|Other work files|他の作業ファイル
刷新用量|Refresh usage|使用量を更新
保留未写回的修改|Unsaved edits are kept|未保存の変更を保持
清理缓存|Clear cache|キャッシュを消去
清理仅移除已完成的外部相册与拖出副本。剪切板和中转站独立管理。|Clears finished albums and transfers only. Manage plugin data separately.|完了済みアルバムと転送のみ削除します。プラグインは別に管理します。
新任务与中转站使用此位置。切换后旧文件保留在原位，切回原目录可再次查看。|New jobs and the shelf use this path. Switch back to access earlier copies.|新しい作業と一時保管の場所です。以前のコピーは元の場所に残ります。
没有匹配的记录|No matching items|該当なし
复制的内容将显示在这里|Your next copies appear here|次にコピーした内容がここに表示されます
拖入文件或按 Ctrl+V 放入副本|Drop files or press Ctrl+V to add copies|ファイルをドロップするか Ctrl+V で貼り付け
清理完成|Cleanup complete|削除完了
已还原到系统剪切板|Restored to clipboard|クリップボードに復元しました
原位置|Original location|元の場所
设备和驱动器|Devices and drives|デバイスとドライブ
驱动器|Drive|ドライブ
可移动磁盘|Removable Disk|リムーバブル ディスク
网络驱动器|Network Drive|ネットワーク ドライブ
光盘驱动器|Optical Drive|光学ドライブ
内存盘|RAM Disk|RAM ディスク
%s 可用，共 %s|%s free of %s|空き %s / %s
%s 可用|%s free|空き %s
位置|Location|場所
文件系统|File system|ファイル システム
容量|Capacity|容量
已用空间|Used space|使用領域
可用空间|Free space|空き領域
双击打开驱动器|Double-click to open the drive|ダブルクリックでドライブを開く
资源管理器 ZIP 预览|Explorer ZIP preview|エクスプローラーの ZIP プレビュー
个驱动器|drives|ドライブ
仅显示部分目录，双击打开压缩包|Partial listing. Double-click to open.|一部のみ表示。ダブルクリックで開きます
网页路径无效|Invalid site path|Web ページのパスが無効です
网页资源路径重复|Duplicate web resource path|Web リソースのパスが重複しています
网页资源过多或过大，请先解压后打开|Site exceeds the resource limit. Extract it first.|リソースが多いか大きすぎます。先に展開してください
正在准备网页…|Preparing site…|Web ページを準備中…
已在浏览器打开，关闭压缩包后停止提供网页资源|Opened in browser. Keep the archive open to load resources.|ブラウザーで開きました。アーカイブを閉じると配信が停止します
在浏览器中打开网页？|Open in your browser?|ブラウザーで開きますか？
浏览器可读取同一站点的已解密资源并运行网页脚本。|The browser can read decrypted site resources and run scripts.|ブラウザーが復号したサイトのデータを読み取り、スクリプトを実行します。
打开网页|Open site|Web ページを開く
双击在浏览器中打开完整网页|Double-click to open the full page in your browser|ダブルクリックでブラウザーにページ全体を表示
SVG 格式或尺寸无效|Invalid SVG or dimensions|SVG の形式または寸法が無効です
显示 / 隐藏密码|Show / hide password|パスワードの表示・非表示
显示密码|Show password|パスワードを表示
隐藏密码|Hide password|パスワードを隠す
搜索文件和文件夹|Search files and folders|ファイルとフォルダーを検索
选择临时解压根目录|Choose temporary extraction folder|一時展開先を選択
临时解压根目录|Temporary extraction folder|一時展開先
恢复系统默认目录|Use system defaults|既定の場所に戻す
打开临时目录|Open temporary folder|一時フォルダーを開く
自定义位置下将创建 FoldArc-Temp，可能包含解密后的文件。|FoldArc-Temp will be created in the chosen folder and may contain decrypted files.|選択した場所に FoldArc-Temp が作成され、復号したファイルが保存される場合があります。
临时目录必须为普通文件夹|Use a regular folder for temporary files|通常のフォルダーを選択してください
请选择本地绝对路径|Choose an absolute local path|ローカルの絶対パスを選択してください
请选择临时目录之外的位置|Choose a location outside the temporary folder|一時フォルダーの外を選択してください
临时目录不可用|Temporary folder unavailable|一時フォルダーを利用できません
FoldArc-Temp 已有其他文件，请选择不同目录|FoldArc-Temp already contains other files. Choose another folder.|FoldArc-Temp に別のファイルがあります。他の場所を選択してください
放大 / 还原预览|Expand / restore preview|プレビューの拡大・復元
放大预览|Expand preview|プレビューを拡大
还原预览|Restore preview|プレビューを元に戻す
预览原始比例|Preview at 100%|プレビューを等倍で表示
播放进度|Seek|再生位置
音量|Volume|音量
静音 / 取消静音|Mute / unmute|ミュート・解除
取消静音|Unmute|ミュートを解除
静音|Mute|ミュート
无法暂停此媒体|Cannot pause this media|一時停止できません
无法播放此媒体|Cannot play this media|このメディアを再生できません
此媒体暂不支持定位|Seeking is unavailable|再生位置を変更できません
当前系统未安装媒体功能|Media features are not installed|メディア機能がインストールされていません
无法创建播放窗口|Cannot create playback window|再生ウィンドウを作成できません
系统解码器无法播放此媒体|The system decoder cannot play this media|システムのデコーダーで再生できません
资源管理器右键菜单|File Explorer menu|右クリックメニュー
资源管理器|File Explorer|エクスプローラー
Win11 新版菜单|Windows 11 menu|Windows 11 メニュー
Win11 新版菜单 · 可在「自定义菜单」调整位置|Windows 11 menu · Choose placement in Customize menu|Windows 11 メニュー · メニューのカスタマイズで位置を選択
经典右键菜单|Classic menu|従来のメニュー
未启用|Off|無効
已注册|Registered|登録済み
待更新|Update available|更新あり
其他副本|Another copy|別のコピー
未能确认|Unknown|不明
此选项需要 Windows 11|Requires Windows 11|Windows 11 が必要です
请先在原目录移除新版菜单|Remove the modern menu from the original copy first|元のコピーで新しいメニューを先に削除してください
Win11 菜单更新失败|Windows 11 menu update failed|Windows 11 メニューの更新に失敗しました
Windows 尚未完成菜单更新|Windows is still updating the menu|Windows がメニューを更新中です
已注册新版菜单，可在「自定义菜单」调整位置|Registered. Choose its location in Customize menu, if available.|登録しました。対応する環境ではメニューのカスタマイズで位置を変更できます。
启用 / 修复|Enable / repair|有効化・修復
运行压缩包内的程序？|Run a program from this archive?|書庫内のプログラムを実行しますか？
解压并运行…|Extract and run…|展開して実行…
解压并运行|Extract and run|展開して実行
仅解压|Extract only|展開のみ
将完整解压到新目录并保留依赖。请仅运行来源可信的程序。|All files will be kept in a new folder. Run only programs you trust.|依存ファイルを含めて新しいフォルダーに展開します。信頼できるプログラムのみ実行してください。
文件来源信息异常|Invalid file origin data|ファイルの出所情報が無効です
已请求系统打开|Sent to Windows|Windows で開きました
程序文件不可用|Program file unavailable|プログラムを利用できません
已解压  |Extracted to  |展開先
请选择一个压缩包|Select one archive|書庫を一つ選択してください
请选择同一目录中的文件|Select items in the same folder|同じフォルダー内の項目を選んでください
正在更新右键菜单…|Updating Explorer menu…|右クリックメニューを更新中…
正在更新 ZIP 预览…|Updating ZIP preview…|ZIP プレビューを更新中…
此副本未注册右键菜单|This copy has no Explorer menu|このコピーのメニューは登録されていません
请保留 FoldArc.exe 原文件名|Keep the executable name FoldArc.exe|FoldArc.exe のファイル名を変更しないでください
缺少当前版本的右键菜单组件，请重新解压完整安装包|Missing menu components. Extract the complete package for this version.|このバージョンのメニュー用ファイルがありません。パッケージ全体を展開してください。
经典菜单已移除，未能确认新版菜单移除结果|Classic menu removed. Modern menu removal could not be confirmed.|従来のメニューを削除しました。新しいメニューの削除を確認できません。
已移除资源管理器右键菜单|Explorer menu removed|右クリックメニューを削除しました
经典菜单已启用，Win11 注册未成功。请使用「显示更多选项」。|Classic menu enabled. Windows 11 registration failed. Use Show more options.|従来のメニューを有効にしました。Windows 11 の登録に失敗しました。「その他のオプションを表示」をお使いください。
已启用资源管理器右键菜单|Explorer menu enabled|右クリックメニューを有効にしました
压缩 · RAR CLI|Compress · RAR CLI|圧縮 · RAR CLI
未找到 RAR 命令行工具，请选择内置的仅存储模式或安装 RAR|RAR CLI not found. Choose Store or install RAR.|RAR が見つかりません。無圧縮を選ぶか RAR をインストールしてください。
RAR 压缩失败，请检查工具版本和可用空间|RAR failed. Check the tool version and free space.|RAR 圧縮に失敗しました。バージョンと空き容量を確認してください。
RAR 输出与所选文件不一致|RAR output differs from the selection|RAR の内容が選択項目と一致しません
RAR 输出缺少所选文件|Files missing from RAR output|RAR に保存されなかった項目があります
源文件在压缩时发生变化|An input file changed during compression|圧縮中に元のファイルが変更されました
目录记录过长，请增大分卷大小|Directory entry too long. Increase the volume size.|ディレクトリ項目が長すぎます。分割サイズを大きくしてください。
传统 ZIP 分卷需要指定 ZIP 格式和分卷大小|Choose ZIP and a volume size for split ZIP|分割 ZIP を作成するには形式と分割サイズを選んでください
ISO 目录层级过深|ISO directory nesting too deep|ISO フォルダー階層が深すぎます
ISO 目录数量超出限制|Too many ISO folders|ISO のフォルダー数が上限を超えています
ISO 目录过大|ISO directory too large|ISO のフォルダーが大きすぎます
ISO 总大小超过 8 TiB|ISO exceeds 8 TiB|ISO が 8 TiB を超えています
Joliet 文件名须在 64 个字符内且不含分号或末尾句点|Joliet names allow 64 UTF-16 units, no semicolons or trailing dots|Joliet 名は 64 文字以内で、セミコロンや末尾のピリオドは使えません
主目录|Home|ホーム
桌面|Desktop|デスクトップ
下载|Downloads|ダウンロード
文档|Documents|書類
图片|Pictures|画像
文件管理器|File manager|ファイルマネージャー
返回资源管理器|Back to file manager|ファイルマネージャーに戻る
浏览本地文件和压缩包|Browse local files and archives|ローカルファイルとアーカイブを表示
选择文件夹|Choose folder|フォルダーを選択
本地文件|Local files|ローカルファイル
搜索当前目录|Search this folder|このフォルダーを検索
当前目录|Current folder|現在のフォルダー
个文件夹|folders|フォルダー
刷新|Refresh|更新
压缩所选…|Compress selection…|選択項目を圧縮…
压缩所选|Compress|圧縮
在系统文件管理器中打开|Show in system file manager|システムのファイルマネージャーで開く
请在系统文件管理器中打开此文件|Open this file in the system file manager|システムのファイルマネージャーで開いてください
打开压缩包|Open archive|アーカイブを開く
双击打开压缩包|Double-click to open this archive|ダブルクリックでアーカイブを開く
返回外层压缩包|Return to parent archive|外側のアーカイブに戻る
返回所在文件夹|Show in containing folder|保存先フォルダーに戻る
正在打开内层压缩包…|Opening nested archive…|内側のアーカイブを開いています…
正在返回外层压缩包…|Returning to parent archive…|外側のアーカイブに戻っています…
密码不正确，请重试|Incorrect password. Try again.|パスワードが違います。もう一度入力してください
输入压缩包密码|Enter archive password|パスワードを入力
第 %d 层|Level %d|第 %d 階層
密码仅用于当前层，不会保存到设置。|This password applies to this level only. It is never saved in settings.|この階層だけに使用し、設定には保存しません。
使用上层密码|Use parent password|親と同じパスワードを使う
需要压缩包密码|An archive password is required|パスワードが必要です
内层修改仅另存副本，外层压缩包保持不变。|Save changes as a separate copy. The parent archive stays unchanged.|変更は別のコピーに保存します。外側のアーカイブは変更されません。
嵌套过深，请先解压当前层|Nesting limit reached. Extract this level first.|階層が深すぎます。先に展開してください
无效的内层压缩包文件名|Invalid nested archive name|内側のアーカイブ名が無効です
内层压缩包临时空间超过 64 GiB|Nested archives need more than 64 GiB of temporary storage|一時ファイルの合計が 64 GiB を超えます
请先解压镜像再挂载|Extract the disc image before mounting|マウントする前にイメージを展開してください
叠卷|FoldArc|FoldArc
就绪|Ready|準備完了
系统默认|System default|システム既定
设置|Settings|設定
外观|Appearance|外観
压缩与解压|Archives|圧縮と展開
看图|Images|画像
密码与缓存|Privacy|パスワードとキャッシュ
主题|Theme|テーマ
跟随系统|System|システム
浅色|Light|ライト
深色|Dark|ダーク
界面语言|Language|表示言語
文件列表|File list|ファイル一覧
密铺|Dense|密に配置
间隔|Spaced|間隔あり
右键文件名或图标|Right-click names or icons|名前かアイコンを右クリック
右键间隙打开空白菜单|Right-click a gap|隙間で背景メニュー
删除时可选择是否回收|Choose when deleting|削除時に選択
无法回收时停止删除|Stop if unavailable|移せない場合は中止
跳过回收站，无法撤销|Cannot be undone|元に戻せません
跳过叠卷确认，交由 Windows 处理|Leave confirmation to Windows|Windows の確認のみ
仅跟随系统时可用|Only with system defaults|システム設定時のみ
添加顺序|Added order|追加順
紧凑行距|Compact rows|行間を狭くする
新标签页打开「位置」|Open Locations in new tabs|新しいタブで「場所」を開く
新标签页打开「此电脑」|Open This PC in new tabs|新しいタブで「PC」を開く
分栏 / 解除分栏|Split or ungroup|分割または分割解除
隐藏「压缩后」列|Hide packed size|圧縮後のサイズを隠す
新建压缩包|New archive|新規アーカイブ
新建文件夹|New folder|新しいフォルダー
文本文档|Text document|テキスト文書
Markdown 文档|Markdown document|Markdown 文書
Word 文档|Word document|Word 文書
Excel 工作簿|Excel workbook|Excel ブック
PowerPoint 演示文稿|PowerPoint presentation|PowerPoint プレゼンテーション
CSV 表格|CSV table|CSV 表
JSON 文件|JSON file|JSON ファイル
HTML 网页|HTML page|HTML ページ
其他文件…|Other file…|その他のファイル…
新建文件|New file|新しいファイル
新建|New|新規
自定义扩展名|Any extension|任意の拡張子
创建|Create|作成
正在创建…|Creating…|作成中…
请输入有效的名称|Enter a valid name|有効な名前を入力してください
已存在同名项目，请换一个名称|This name is already in use. Choose another name.|同じ名前が既に存在します。別の名前を入力してください
默认格式|Default format|既定の形式
压缩级别|Compression|圧縮レベル
均衡|Balanced|標準
快速|Fast|高速
高压缩|Maximum|高圧縮
仅存储|Store|無圧縮
解压|Extract|展開
完成后的操作|After completion|完了後の動作
压缩后打开压缩包所在目录|Show the archive in its folder after compression|圧縮後に保存先を開く
解压后打开输出目录|Open the output folder after extraction|展開後に出力先を開く
使用叠卷查看上述目录|Open these folders in FoldArc|これらのフォルダーを FoldArc で開く
双击使用内置看图|Open images in FoldArc on double-click|ダブルクリックで内蔵ビューアを使用
内置看图|Built-in viewer|内蔵ビューア
连续看图|Image viewer|画像ビューア
循环翻页|Wrap around|繰り返し表示
预读相邻图片|Preload adjacent images|前後の画像を先読み
外部看图|External viewer|外部ビューア
当前会话|This session|今回のみ
压缩包密码|Archive password|パスワード
仅本次打开|Once only|今回のみ
打开|Open|開く
缓存|Cache|キャッシュ
外部相册与拖出文件|Albums and transfers|外部アルバムと転送
未加密副本|Unencrypted copies|暗号化されていないコピー
把文件拖到这里|Drop files here|ファイルをドロップ
打开文件|Open file|ファイルを開く
图片文件夹|Image folder|画像フォルダー
选择图片文件夹|Choose image folder|画像フォルダーを選択
解压所选|Extract|選択を展開
解压到|Extract to|展開先
智能解压|Smart extract|自動展開
搜索当前目录及子目录|Search folders|フォルダーを検索
浏览添加|Browse|参照して追加
加入清单|Add to draft|リストに追加
返回清单|Back to draft|リストに戻る
在文件管理器中继续选取|Select more items in the file manager|ファイルマネージャーで追加する
回到正在制作的压缩包，加入所选文件|Return to the draft and add selected items|選択項目を追加してリストに戻る
添加文件|Add files|ファイルを追加
保存压缩包|Save archive|保存
只读|Read only|読取専用
切换为只读|Switch to read-only|読み取り専用に切り替え
保存|Save|保存
仅锁定|Lock only|ロックのみ
未保存|Unsaved|未保存
正在准备工作区…|Preparing workspace…|ワークスペースを準備中…
拖到此处新建压缩包|Drop to create an archive|ここにドロップして書庫を作成
拖到此处打开|Drop to open|ここにドロップして開く
剪切板快照需保留原扩展名|Keep the original clipboard file extension|元の拡張子を維持してください
修改保留至退出，解锁可继续|Keep changes until exit. Unlock to continue.|変更は終了まで保持されます
已锁定 · 未保存的更改保留至本次退出|Locked · Unsaved changes stay until exit|ロック中 · 未保存の変更は終了まで保持
另存为请选择其他文件名|Choose a different name for the copy|別のファイル名を選択してください
放弃修改|Discard|変更を破棄
已保存并切换为只读|Saved and locked|保存してロックしました
已放弃修改并切换为只读|Changes discarded and archive locked|変更を破棄してロックしました
请重新输入密码后再保存|Re-enter the password before saving|パスワードを再入力してください
正在恢复压缩包…|Restoring archive…|アーカイブを復元中…
命名压缩包…|Name archive…|書庫名の変更…
关闭压缩包|Close archive|書庫を閉じる
切换到此压缩包|Switch to archive|書庫を切り替える
批量打开压缩包|Open archives|書庫をまとめて開く
首次覆盖|First overwrite|初回の上書き
更改尚未保存|Unsaved changes|未保存の変更
确认覆盖|Overwrite|上書き
另存为…|Save as…|名前を付けて保存…
保存到原压缩包？|Save to the original archive?|元の書庫に保存しますか？
应用更改|Apply changes|変更を適用
开始压缩|Create|圧縮開始
可选密码|Password|パスワード
文件名可见|Names visible|名前は公開
单文件压缩|Single-file compression|単一ファイル圧縮
单文件|Per file|ファイルごと
检查修改|Review edits|変更を確認
包含子目录|Including subfolders|サブフォルダーを含む
目录|Folder|フォルダー
显示更多目录|More folders|もっと表示
名称|Name|名前
类型|Type|種類
大小|Size|サイズ
压缩后|Packed|圧縮後
修改时间|Modified|更新日時
待压缩的文件与目录|Files and folders to archive|圧縮するファイルとフォルダー
拖入文件或文件夹，或按 Ctrl+V 粘贴文件、图片或文字|Drop files or folders, or press Ctrl+V to paste files, images or text|ファイルやフォルダーをドロップ、または Ctrl+V でファイル・画像・テキストを貼り付け
粘贴文件、图片或文字|Paste files, images or text|ファイル・画像・テキストを貼り付け
剪贴板中没有可添加的内容|No supported clipboard content|貼り付ける内容がありません
剪贴板图片无效或尺寸过大|Invalid or oversized clipboard image|クリップボード画像が無効または大きすぎます
剪贴板文件名无效|Invalid clipboard file name|クリップボードのファイル名が無効です
粘贴失败，请检查内容大小|Paste failed. Check the size.|貼り付けに失敗しました。サイズを確認してください
剪贴板内容过大|Clipboard content too large|クリップボードの内容が大きすぎます
正在粘贴…|Pasting…|貼り付けています…
剪贴板|Clipboard|クリップボード
拖入文件或文件夹|Drop files or folders|ファイルやフォルダーをドロップ
没有匹配的条目|No matches|一致する項目はありません
空文件夹|Empty folder|空のフォルダー
空压缩包请使用无密码、不分卷的 ZIP|Use ZIP without a password or split volumes for an empty archive|空のアーカイブにはパスワードや分割のない ZIP を使用してください
打开文件夹…|Open folder…|フォルダーを開く…
将当前文件夹加入工作区|Add current folder to workspace|現在のフォルダーを追加
打开文件夹根目录|Open folder root|フォルダーのルートを開く
保存成功后将切换为只读。|The archive will lock after a successful save.|保存に成功すると読み取り専用になります。
当前格式不支持密码，请更换格式或清空密码|Choose a format with encryption or clear the password|暗号化に対応する形式を選択するかパスワードを消去してください
从工作区移除|Remove from workspace|ワークスペースから外す
独立压缩包|Separate archive|独立したアーカイブ
目录树新根节点|New root|新しいルート
当前文件夹|Current folder|現在のフォルダー
当前压缩包|Current archive|現在のアーカイブ
草稿根目录|Draft root|下書きのルート
请选择目标文件夹|Select a destination folder|保存先フォルダーを選択
空压缩包|Empty archive|空のアーカイブ
搜索命令|Search commands|コマンドを検索
快速查看|Quick Look|クイックルック
打开驱动器|Open drive|ドライブを開く
收起快速查看|Collapse Quick Look|クイックルックを縮小
关闭预览栏|Close preview pane|プレビューパネルを閉じる
上一项|Previous item|前の項目
下一项|Next item|次の項目
预览|Preview|プレビュー
暂停|Pause|一時停止
播放|Play|再生
正在读取|Reading|読み込み中
已保存|Saved|保存しました
查看压缩包|View archive|アーカイブを開く
取消|Cancel|キャンセル
正在连接|Connecting|接続中
格式|Format|形式
返回|Back|戻る
恢复默认设置|Restore defaults|初期設定に戻す
适应窗口|Fit to window|画面に合わせる
原始大小|Actual size|原寸大
旋转|Rotate|回転
首页|Home|ホーム
浅色模式|Light mode|ライトモード
深色模式|Dark mode|ダークモード
退出|Quit|終了
外部相册|External album|外部アルバム
清理外部相册|Clear external albums|外部アルバムを削除
文件|File|ファイル
返回文件列表|Back to list|一覧に戻る
打开压缩包或图片|Open archive or image|アーカイブか画像を開く
打开文件或文件夹|Open file or folder|ファイルまたはフォルダーを開く
打开文件夹、图片或压缩包|Open a folder, image or archive|フォルダー、画像、アーカイブを開く
打开当前文件夹|Open current folder|現在のフォルダーを開く
打开所选文件夹|Open selected folder|選択したフォルダーを開く
压缩包和图片|Archives and images|アーカイブと画像
压缩包和文档包|Archives and document packages|アーカイブと文書パッケージ
已复制包内路径|Archive paths copied|パスをコピーしました
未能写入剪贴板|Clipboard unavailable|コピーに失敗しました
拖动调整宽度|Drag to resize|ドラッグで幅を変更
双击恢复默认|Double-click to reset|ダブルクリックでリセット
后退|Back|戻る
前进|Forward|進む
上一级|Up|上へ
折叠全部|Collapse all|すべて折りたたむ
折叠|Collapse|折りたたむ
展开|Expand|展開
图片预览|Image preview|画像プレビュー
收起预览|Hide preview|プレビューを閉じる
浏览器不支持此编码|Unsupported codec|非対応のコーデック
预览失败|Preview failed|プレビュー失敗
取消任务|Cancel task|処理の中止
打开目录|Open folder|フォルダーを開く
上一张|Previous|前へ
下一张|Next|次へ
添加目录|Add folder|フォルダーを追加
仅单个文件|One file only|単一ファイルのみ
压缩任务异常中止，请检查文件后重试|Archive task stopped unexpectedly. Check the files and try again.|処理が中断されました。ファイルを確認して再試行してください。
无法解码图片|Cannot decode the image|画像をデコードできません
无效的预览大小|Invalid preview size|プレビューサイズが無効です
文件大于目录记录|The file is larger than its archive entry|ファイルがアーカイブの記録より大きくなっています
目录树|Tree|ツリー
测试压缩包|Test archive|アーカイブをテスト
添加文件夹|Add folder|フォルダーを追加
删除所选|Delete selection|選択を削除
复制文件|Copy files|ファイルをコピー
搜索|Search|検索
空格组合关键词，双引号匹配短语。示例：报告 ext:pdf,xlsx -草稿 或 *.zip|Combine terms with spaces, quote phrases. Try report ext:pdf,xlsx -draft or *.zip|空白で複数語、引用符でフレーズを検索。例：報告 ext:pdf,xlsx -下書き または *.zip
预览窗格|Preview pane|プレビュー欄
取消选择|Deselect|選択解除
全选搜索结果|Select all matches|検索結果をすべて選択
待压缩文件与目录|Files and folders|ファイルとフォルダー
待压缩文件|Draft contents|圧縮するファイル
待压缩|Draft|圧縮待ち
移除|Remove|除外
选择|Select|選択
拖出单个文件|Drag out one file|ファイルをドラッグ
添加文件或目录|Add files or folders|ファイルやフォルダーを追加
反选|Invert selection|選択を反転
上一页|Previous page|前のページ
下一页|Next page|次のページ
已退出叠卷|FoldArc has closed|FoldArc を終了しました
请重新启动叠卷|Restart FoldArc|FoldArc を再起動してください
请使用「解压所选」|Use Extract|「選択を展開」を使用してください
粘贴文件|Paste files|ファイルを貼り付け
拖动调整目录宽度|Resize tree|ツリー幅を変更
拖动调整预览宽度|Resize preview|プレビュー幅を変更
智能解压到压缩包旁|Smart extract beside archive|同じ場所に自動展開
单文件直接解出，单目录不套娃，重名自动编号|Avoid extra folders and overwrites|余分な階層と上書きを回避
显示|Show|表示
隐藏目录树|Hide tree|ツリーを隠す
隐藏预览|Hide preview|プレビューを隠す
鼠标侧键|Mouse button|マウスボタン
从头播放|Restart playback|最初から再生
选择目标位置|Choose destination|展開先を選択
复制为文件|Copy files|ファイルをコピー
清空搜索|Clear search|検索を消去
就地解压|Extract here|ここに展開
撤销|Undo|元に戻す
重做|Redo|やり直す
请启用 LibreOffice 转换或另存为 XLSX|Enable LibreOffice conversion or save as XLSX|LibreOffice 変換を有効にするか XLSX 形式で保存してください
无法读取旧版工作簿，请启用 LibreOffice 转换或另存为 XLSX|Cannot read the legacy workbook. Enable LibreOffice conversion or save as XLSX.|旧形式のブックを読み込めません。LibreOffice 変換を有効にするか XLSX 形式で保存してください
查找文字|Find text|テキストを検索
查找与复制文字|Find and copy text|テキストの検索とコピー
上一处|Previous match|前の一致
下一处|Next match|次の一致
关闭查找|Close find|検索を閉じる
上一工作表|Previous sheet|前のシート
下一工作表|Next sheet|次のシート
文档预览上限为 32 MiB|Document preview is limited to 32 MiB|文書のプレビューは 32 MiB までです
无法读取文档，可能已加密或格式不受支持。请用默认应用打开|Unable to read this document. It may be encrypted or unsupported. Open it in the default app.|暗号化されているか、未対応の文書です。既定のアプリで開いてください
仅显示部分单元格|Some cells are not shown|一部のセルのみ表示しています
文档读取不完整，请重新打开|Incomplete document. Reopen the file.|文書の読み込みが不完全です。開き直してください
全选|Select all|すべて選択
顺时针旋转|Rotate clockwise|右に回転
已清理外部相册与拖出缓存|Albums and transfers cleared|アルバムと転送キャッシュを消去しました
清理外部相册和拖出缓存|Clear albums and transfers|アルバムと転送キャッシュを消去
选择看图软件|Choose viewer|ビューアを選択
紧凑列表|Compact rows|コンパクト表示
隐藏压缩后大小|Hide packed size|圧縮後のサイズを隠す
使用密码打开|Open with password|パスワードで開く
用默认程序打开|Open in default app|既定のアプリで開く
选择应用打开…|Open with…|アプリを選択して開く…
选择其他应用…|Choose another app…|別のアプリを選択…
没有可用的默认应用|No default app available|既定のアプリがありません
无法打开应用选择器，请先解压后打开|App chooser unavailable. Extract the file to open it.|アプリを選択できません。展開してから開いてください。
重命名|Rename|名前を変更
重命名压缩包…|Rename archive…|書庫の名前を変更…
正在重命名…|Renaming…|名前を変更中…
只更改包内名称，原文件保持不变。|Changes the name in the archive only. Source files are kept intact.|書庫内の名前のみを変更します。元のファイルは変更されません。
只更改历史记录的名称，保留原始内容。|Only the name of this history item will change.|履歴内の名前のみを変更します。
只更改中转副本的名称，保留原件。|Only the temporary copy will be renamed.|一時コピーの名前のみを変更します。
此项正在使用，请先关闭压缩包或从草稿移除。|This item is in use. Close its archive or remove it from the draft first.|使用中です。書庫を閉じるか、下書きから削除してください。
项目已变化，请刷新后重试|The item has changed. Refresh and try again.|項目が変更されました。更新してから再試行してください。
未填写扩展名时保留|If omitted, keep extension|省略時に維持する拡張子
单文件流无法保存自定义名称，请改用 ZIP 或 TAR|Use ZIP or TAR to store custom names.|名前を保存するには ZIP または TAR を選択してください。
替换文件|Replace file|ファイルを置換
删除|Delete|削除
打开文件夹|Open folder|フォルダーを開く
预览文件|Preview|プレビュー
打开图片|Open image|画像を開く
用外部看图软件打开|Open in viewer|外部ビューアで開く
解压所选到|Extract selection|選択を展開
全部解压到|Extract all|すべて展開
校验压缩包|Test archive|アーカイブをテスト
属性|Properties|プロパティ
系统属性|System properties|システムのプロパティ
显示更多选项|Show more options|その他のオプションを表示
在文件资源管理器中打开|Open in File Explorer|エクスプローラーで開く
在文件资源管理器中显示|Show in File Explorer|エクスプローラーで表示
无法在文件资源管理器中显示|Cannot show in File Explorer|エクスプローラーで表示できません
加入文件工作台|Add to workspace|ワークスペースに追加
已加入文件工作台|Added to workspace|ワークスペースに追加しました
包内位置|Path in archive|書庫内の場所
无法显示系统菜单|Could not show the system menu|システムメニューを表示できません
无法打开属性|Could not show properties|プロパティを表示できません
在新标签页中打开|Open in new tab|新しいタブで開く
新建标签页|New tab|新しいタブ
复制标签页|Duplicate tab|タブを複製
关闭标签页|Close tab|タブを閉じる
复制路径|Copy path|パスをコピー
已复制路径|Path copied|パスをコピーしました
复制包内路径|Copy archive paths|パスをコピー
浏览图片文件夹|Choose image folder|画像フォルダーを選択
选择解压位置，将自动创建子目录|Choose destination folder|展開先を選択
选择本次会话使用的看图软件|Choose viewer for this session|今回使うビューアを選択
选择替换文件|Choose replacement|置換するファイルを選択
创建压缩包|Create archive|アーカイブを作成
所有文件|All files|すべてのファイル
应用程序|Programs|アプリ
另存为 ZIP|Save as ZIP|ZIP で保存
原包保持不变，新 ZIP 不加密。|The original stays intact. The new ZIP is unencrypted.|元のファイルは変わりません。新しい ZIP は暗号化されません。
另存副本|Save a copy|別名で保存
另存副本需要使用新文件名|Choose a different filename.|別の名前を指定してください。
正在保存压缩包|Saving archive|保存中
已保存压缩包|Archive saved|保存しました
正在检查添加内容|Checking files|ファイルを確認中
添加到压缩包|Add to archive|アーカイブに追加
确认添加|Add|追加する
替换同名文件？|Replace existing files?|同名ファイルを置換しますか？
添加并替换|Add and replace|追加して置換
个同名文件将被替换|files will be replaced|個のファイルを置換
请先选择文件或目录|Select files or folders first.|先に項目を選択してください。
删除所选的|Delete|削除
项？|items?|項目ですか？
含子目录共|Including subfolders|サブフォルダーを含む
写回原包后无法撤销。|Updating the original cannot be undone.|元のアーカイブを更新すると元に戻せません。
确认删除|Delete|削除する
请只选择一项|Select a single item.|1 項目を選択してください。
下一步|Next|次へ
确认重命名？|Rename this item?|名前を変更しますか？
确认重命名|Rename|変更する
请选择其他普通文件|Choose another regular file.|他の通常ファイルを選択してください。
替换文件内容？|Replace this file?|置換しますか？
确认替换|Replace|置換する
此类型请先解压后打开|Extract this file before opening it.|この種類は展開後に開いてください。
外部编辑文件上限为|External editing limit|外部編集の上限
外部编辑中，保存并关闭文档后点击「检查修改」|Save and close the document, then choose Review edits.|保存して文書を閉じてから「変更を確認」を選択してください。
编辑副本不可用，请检查修改|Working copy unavailable. Review edits.|作業コピーがありません。変更を確認してください。
正在准备编辑副本|Preparing working copy|作業コピーを準備中
编辑副本会以明文存入临时目录。|An unencrypted working copy will be stored in the temporary folder.|一時フォルダーに暗号化されていないコピーを保存します。
无法检查原压缩包|Cannot identify the original archive|元のアーカイブを確認できません
打开明文副本？|Open an unencrypted copy?|暗号化されていないコピーを開きますか？
打开副本|Open copy|コピーを開く
编辑副本丢失、过大或不可读|Copy missing, too large or unreadable|コピーがないか、大きすぎるか、読み取れません
文件仍被占用|Still in use|使用中
文档仍在编辑|Still being edited|編集中
文件仍在修改，请保存后重试|File changed again. Save it and retry.|保存して再度実行してください。
编辑副本已保留|Working copies retained|作業コピーを保持しました
正在检查外部修改|Checking external edits|外部の変更を確認中
外部文件已关闭？|Finished editing?|文書は閉じましたか？
尚未发现内容改动。请先保存并关闭外部程序，再清理副本。|No changes detected. Save and close the document before removing the working copy.|変更は検出されませんでした。保存して閉じてからコピーを削除してください。
已关闭，清理副本|Remove copies|コピーを削除
保留副本|Keep files|コピーを保持
文件被占用或无法检查|Files are in use or unavailable|ファイルが使用中か確認できません
请保存并关闭外部程序后重试。保留副本不会写回压缩包。|Save and close the editor, then retry. Keep files leaves the archive unchanged.|保存してエディターを閉じてください。コピーを保持すると元のファイルは変わりません。
重新检查|Check again|再確認
另有|Also|ほかに
项已修改|more changes|件の変更
检测到|Changed files ·|変更を検出
个文件已修改|to review|件
请确认已关闭所有外部文档。保留副本不会写回压缩包。|Close all documents first. Keep files saves the working copies only.|文書を閉じてください。コピーを保持するとアーカイブは更新されません。
写回原包|Update archive|元のファイルを更新
已清理编辑副本|Working copies removed|作業コピーを消去しました
已取消|Cancelled|キャンセルしました
正在读取目录|Reading archive|一覧を読み込み中
本地相册|Local album|ローカルアルバム
全包|Archive|全体
张图片|images|枚
添加|Add|追加
共|Total|合計
个来源|sources|件
当前|Folder|現在
匹配|Matches|一致
预计解压后|Unpacked|展開後
已选|Selected|選択
正在读取图片|Loading image|画像を読み込み中
已剪切|Cut|切り取りました
复制|Copy|コピー
移动|Move|移動
以压缩包打开|Open as archive|アーカイブとして開く
正在移动…|Moving…|移動中…
没有访问权限|Access denied|アクセス権がありません
找不到文件或文件夹|File or folder not found|ファイルまたはフォルダーが見つかりません
同名文件或文件夹已存在|A file or folder with this name already exists|同名のファイルまたはフォルダーがあります
文件操作失败|File operation failed|ファイル操作に失敗しました
请选择有效的文件或文件夹|Select valid files or folders|有効なファイルまたはフォルダーを選択してください
目标位于源目录内|The destination is inside the source folder|移動先が元のフォルダー内にあります
请在系统文件管理器中操作|Use the system file manager|システムのファイルマネージャーを使用してください
如何处理拖入的文件？|What would you like to do?|操作を選んでください
单独打开|Open separately|別に開く
正在取消|Cancelling|中止中
正在压缩|Compressing|圧縮中
已创建|Created|作成済み
准备外部相册|Preparing album|アルバムを準備中
已交给外部看图软件，按文件名排序可连续翻页|Album opened. Sort by name to browse images.|ファイル名順で閲覧できます。
正在校验|Verifying|テスト中
正在解压|Extracting|展開中
全部条目读取通过|All entries verified|すべての項目を確認しました
已解压到|Extracted to|展開先
原压缩包已被替换或修改，请重新打开|Archive changed. Please reopen it.|元のアーカイブが変更されました。開き直してください。
请输入有效的新名称|Enter a valid name.|有効な名前を入力してください。
名称没有变化|Name unchanged|名前に変更はありません
目标名称已存在，请换一个名称|This name is already taken.|同じ名前が存在します。
条目过多|Too many entries|項目数が多すぎます
没有需要添加的文件|No files to add|追加できるファイルはありません
来源已更改|Source changed|元ファイルが変更されました
目标文件已存在，请换一个名称|Destination exists. Choose a different name.|別の名前を指定してください。
批量选择|Multiple items|複数選択
文件夹|Folder|フォルダー
解压后|Unpacked|展開後
节省空间|Savings|削減率
双击打开文件夹|Double-click to open|ダブルクリックで開く
保留单层目录|Keep single folder|単一階層を保持
直接解出文件|Extract directly|直接展開
归入同名文件夹|Group in a folder|同名フォルダーにまとめる
预览已截取|Partial preview|一部のみ表示
正在复制|Copying|コピー中
已复制|Copied|コピー済み
已拖出|Exported|転送しました
项，按 Ctrl+V 粘贴|items. Press Ctrl+V to paste|項目。Ctrl+V で貼り付け
项|items|項目
路径无效|Invalid path|無効なパスです
找不到包内目录|Folder not found in archive|書庫内にフォルダーが見つかりません
编辑路径|Edit path|パスを編集
复制当前路径|Copy current path|現在のパスをコピー
上级目录列表|Parent folders|親フォルダーの一覧
转到路径|Go to path|パスに移動
剪贴板没有文件|No files on clipboard|クリップボードにファイルはありません
需要密码，请在「设置 → 密码与缓存」中打开|Password required. Use Settings → Privacy.|パスワードが必要です。設定から開いてください。
无法识别压缩格式|Unknown archive format|不明な形式
已选择|Selected|選択済み
请选择要打开的文件|Select a file to open|開くファイルを選択
工作表|Sheet|シート
幻灯片|Slide|スライド
正在准备|Preparing|準備中
压缩包|Archive|アーカイブ
返回上一级目录|Go to parent folder|親フォルダーに戻る
分卷大小|Volume size|分割サイズ
确定|OK|確定
选择保存位置和文件名|Choose output file|保存先とファイル名を選択
保存位置和文件名|Output path and filename|保存先とファイル名
保存位置已有同名文件，请更换文件名|File already exists. Choose another name.|同名のファイルが存在します。別の名前を指定してください。
请检查压缩包文件名|Check the archive name|アーカイブ名を確認してください
保存目录不存在，请重新选择|Choose an existing destination folder|保存先のフォルダーを選択してください
请输入完整保存路径，或点击右侧文件夹选择位置|Enter an absolute output path or choose one using the folder button|絶対パスを入力するか、右のボタンで保存先を選択してください
分卷命名|Part names|分割名
压缩格式|Archive format|圧縮形式
添加所选项目|Add selected items|選択した項目を追加
添加当前文件夹|Add current folder|現在のフォルダーを追加
点「＋」添加文件或文件夹，或按 Ctrl+V 粘贴|Click + to add files or folders, or paste with Ctrl+V|ファイルやフォルダーを追加するか Ctrl+V で貼り付け
添加文件或文件夹|Add files or folders|ファイルやフォルダーを追加
从清单移除所选来源，保留原文件|Remove from draft and keep originals|元のファイルを残してリストから削除
请在清单根目录移除来源，文件夹内的原件会保留|Remove sources from the root of the draft|リストのルートで削除してください
请选择要从清单移除的文件或文件夹|Select files or folders to remove from the draft|リストから削除する項目を選択してください
不分卷|No split|分割しない
自定义|Custom|カスタム
文件关联|File associations|ファイルの関連付け
用叠卷打开压缩包|Open archives with FoldArc|FoldArc でアーカイブを開く
设为默认程序？|Set FoldArc as the default app?|既定のアプリにしますか？
设为默认程序|Set as default|既定に設定
在系统设置中选择 FoldArc 和要关联的格式|Choose FoldArc and the formats in System Settings|システム設定で FoldArc と対象の形式を選択
使用叠卷打开常见压缩包，不更改文档、图片和镜像的关联。|Open common archives in FoldArc. Document, image and disc associations stay unchanged.|主なアーカイブを FoldArc で開きます。文書、画像、ディスクイメージの関連付けは変更しません。
正在设置文件关联…|Updating file associations…|関連付けを更新中…
已更新文件关联|File associations updated|関連付けを更新しました
请在访达的显示简介中选择打开方式并点击全部更改|In Finder, use Get Info → Open with → Change All.|Finder の「情報を見る」→「このアプリケーションで開く」→「すべてを変更」を選択してください。
使用 %s 打开|Open with %s|%s で開く
复制文件名|Copy file names|ファイル名をコピー
已复制文件名|File names copied|ファイル名をコピーしました
复制文本|Copy as text|テキストとしてコピー
选择项目|Select items|項目を選択
实际大小|Actual size|実際のサイズ
挂载镜像|Mount ISO|マウント
弹出镜像|Eject ISO|取り出す
正在挂载镜像…|Mounting disc image…|マウント中…
正在弹出镜像…|Ejecting disc image…|取り出し中…
已挂载镜像|Disc image mounted|マウントしました
已弹出镜像|Disc image ejected|取り出しました
此镜像请挂载后浏览|Mount this image to browse its contents|マウントして内容を表示
无法识别镜像设备|Could not identify the mounted device|デバイスを確認できません
镜像设备已更改|The mounted device changed|マウント先が変わりました
无法识别 ISO 镜像|Unrecognized ISO image|認識できない ISO イメージです
分卷大小应为 64 KiB 至 1 TiB，如 100M 或 2G|Choose a volume size from 64 KiB to 1 TiB, e.g. 100M or 2G.|分割サイズは 64 KiB から 1 TiB までです（例 100M、2G）。
分卷过多，请增大分卷大小|Too many volumes. Use a larger volume size.|分割サイズを大きくしてください。
分卷大小超出范围|Volume size out of range|分割サイズが範囲外です
缺少分卷|Missing volume|不足している分割ファイル
目标分卷已存在，请换一个名称|Volumes already exist. Choose another name.|分割ファイルが存在します。別の名前を指定してください。
分卷已更改，请重新打开|Volumes changed. Reopen the archive.|分割ファイルが変更されました。開き直してください。
分卷大小或类型异常|Invalid volume size or type|分割ファイルのサイズまたは種類が無効です
 卷| volumes| 巻
CPIO 校验失败|CPIO checksum mismatch|CPIO チェックサムが一致しません
仅支持 CPIO newc 和 crc|Only newc and crc CPIO are supported|CPIO は newc と crc のみ対応
ISO 目录异常|Invalid ISO directory|ISO ディレクトリが不正です
ISO 多段文件不完整|Incomplete ISO extent chain|ISO のファイルが不完全です
无效的 AR 文件|Invalid AR archive|無効な AR アーカイブ
AR 文件头损坏|Damaged AR header|AR ヘッダーが壊れています
详细信息|Details|詳細
列表视图|List|一覧
中等图标|Medium icons|中アイコン
大图标|Large icons|大アイコン
视图与列设置|View and columns|表示と列
视图|View|表示
显示列|Columns|表示する列
压缩包根目录|Archive root|書庫のルート
按解压后大小查看占用|Show space by unpacked size|展開後のサイズ順に表示
占用|Usage|使用量
此文件夹为空。|This folder is empty.|このフォルダーは空です。
按类型排序|Sort by type|種類で並べ替え
还原默认列|Reset columns|列をリセット
重置缩放|Reset zoom|ズームをリセット
文件预览|File previews|ファイルのプレビュー
工程图与电路板|Drawings and circuit boards|図面とプリント基板
关闭工程图预览|Disable drawing previews|図面のプレビューを無効にする
工程图预览已关闭|Drawing previews are off|図面のプレビューは無効です
系统预览、缩略图与 PDF|System previews, thumbnails and PDF|システムプレビュー・サムネイル・PDF
系统缩略图|System thumbnail|システムのサムネイル
可选组件 · 需在本机安装|Optional components · install locally|オプション · 別途インストール
滚轮滚动 · Ctrl + 滚轮缩放|Wheel to scroll · Ctrl + wheel to zoom|ホイールでスクロール · Ctrl + ホイールで拡大縮小
简图 · 部分图层与标注已省略|Sketch · some layers and annotations omitted|簡易図 · 一部のレイヤーと注記を省略
简化预览 · 用默认应用查看原版|Simplified preview · open in the default app for full detail|簡易表示 · 詳細は既定のアプリで確認
请用默认应用打开|Open with the default app|既定のアプリで開いてください
剪切（暂不可用）|Cut (unavailable)|切り取り（利用不可）
删除（暂不可用）|Delete (unavailable)|削除（利用不可）
剪切|Cut|切り取り
在叠卷中看图|View in FoldArc|FoldArc で画像を表示
音乐|Music|ミュージック
视频|Videos|ビデオ
此电脑|This PC|PC
本地磁盘|Local Disk|ローカル ディスク
`
