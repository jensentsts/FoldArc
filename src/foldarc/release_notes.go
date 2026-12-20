package main

// Keep the date-independent version with its notes. A version bump must add
// a new entry instead of relabeling the previous release. Only the selected
// language and expanded release go to the UI.
type releaseText [3]string // Chinese, English, Japanese

type releaseSection struct {
	Topic, Body releaseText
}

type releaseRecord struct {
	Version        string
	Title, Summary releaseText
	Sections       []releaseSection
}

var releaseHistory = []releaseRecord{
	{
		Version: "1.7.1",
		Title:   releaseText{"桌面操作与压缩结果", "Desktop actions and archive results", "デスクトップ操作と圧縮結果"},
		Summary: releaseText{"右键菜单集中常用操作，分栏选区可一起压缩。支持在叠卷中定位输出。", "Quick actions in menus, packing across panes and revealing output in FoldArc.", "右クリック操作、両ペインの一括圧縮、出力の表示を改善しました。"},
		Sections: []releaseSection{
			{Topic: releaseText{"文件管理器", "File manager", "ファイル管理"}, Body: releaseText{"把文件夹拖到标签栏或从右键菜单在新标签页中打开。分栏压缩会合并两边的选择。", "Drop a folder onto the tab strip or open it from its context menu. Pack both panes’ selections together.", "フォルダーをタブバーにドロップするか、右クリックで新しいタブに開けます。両ペインの選択をまとめて圧縮できます。"}},
			{Topic: releaseText{"完成后的操作", "After completion", "完了後の操作"}, Body: releaseText{"可分别设置压缩、解压后是否自动打开输出目录，并选择使用叠卷或系统文件管理器。", "Choose whether to show output after packing or extraction, in FoldArc or the system file manager.", "圧縮と展開の完了後に出力先を開くかどうかと、使用するファイル管理アプリを選択できます。"}},
			{Topic: releaseText{"原生桌面", "Desktop", "デスクトップ"}, Body: releaseText{"macOS 和 Linux 通过 Qt Widgets 打开桌面窗口。", "macOS and Linux use native Qt Widgets windows.", "macOS と Linux に Qt Widgets のデスクトップ画面を追加しました。"}},
		},
	},
	{
		Version: "1.7.0",
		Title:   releaseText{"多标签与并排浏览", "Tabs and side-by-side browsing", "タブと左右分割"},
		Summary: releaseText{"标签可分栏、跨窗口拖动。改进办公文档预览和系统文件管理器集成。", "Split tabs or drag them between windows. Improved Office previews and file manager integration.", "タブの分割と別ウィンドウへの移動、文書プレビューとファイル管理機能の改善。"},
		Sections: []releaseSection{
			{Topic: releaseText{"文件夹", "Folders", "フォルダー"}, Body: releaseText{"按 Ctrl+T 打开新标签，Ctrl+Tab 切换，Ctrl+W 关闭。点地址栏旁的分栏按钮，新建同目录标签并排查看，再点解除分栏并保留两个标签。拖动标签可选上下左右，按 F6 切换窗格。拖动分隔线调整大小，双击恢复均分。在 Windows 上，拖出标签可以独立开窗，也可以拖入已有窗口。", "Ctrl+T opens a new tab, Ctrl+Tab switches tabs and Ctrl+W closes a tab. Split opens a second tab in the same folder. Use it again to ungroup both tabs. Drag a tab to any edge to pair it with the current one. Press F6 to switch panes. Drag the divider to resize, or double-click to reset. On Windows, drag a tab out to create a window or drop it into another window.", "Ctrl+T でタブを追加、Ctrl+Tab で切り替え、Ctrl+W で閉じます。分割ボタンで同じフォルダーのタブを追加し、もう一度押すと両方のタブを残して分割を解除します。タブを上下左右にドラッグして配置し、F6 でペインを切り替えます。境界をドラッグしてサイズを変更し、ダブルクリックで均等に戻せます。Windows ではタブを外にドラッグして新しいウィンドウを開いたり、別のウィンドウに移したりできます。"}},
			{Topic: releaseText{"导航", "Navigation", "ナビゲーション"}, Body: releaseText{"目录和预览开关移到地址栏两端，放大镜收进搜索框。设置中可用标题栏的模式按钮返回原来的文件夹或工作台。设置页只在底边显示任务进度。", "The address row holds the tree and preview toggles and search includes its own button. Return from Settings using the mode button. Settings shows task progress along the bottom edge.", "アドレス行の両端でツリーとプレビューを切り替えます。検索ボタンは入力欄の中に移動しました。設定から元の画面に戻れます。設定では下端に進捗のみ表示します。"}},
			{Topic: releaseText{"办公预览", "Office previews", "文書プレビュー"}, Body: releaseText{"Word 支持手动分页和多个内嵌工作簿。Excel 在没有缓存结果时可计算部分常用公式。PowerPoint 可显示普通折线图和分组柱形图。", "Preview manual page breaks and multiple embedded workbooks in Word, common uncached Excel formulas and basic line and clustered column charts in PowerPoint.", "Word の改ページと複数の埋め込みブック、Excel の一部の数式、PowerPoint の折れ線グラフと集合縦棒グラフをプレビューできます。"}},
		},
	},
	{
		Version: "1.6.3",
		Title:   releaseText{"在压缩包里查表、读文档", "Read documents and search workbooks in archives", "書庫の中で文書を読み、表を検索"},
		Summary: releaseText{"切换工作表、跨表查找，查看 Word 内嵌表格。输入框支持右键菜单。", "Switch sheets, search across a workbook and read embedded sheets. Right-click to edit text.", "シート切り替えと横断検索、Word の埋め込み表、入力欄の右クリックに対応。"},
		Sections: []releaseSection{
			{Topic: releaseText{"工作表", "Worksheets", "ワークシート"}, Body: releaseText{
				"在底栏或用 Ctrl+Page Up / Page Down 切换工作表。展开预览后按 Ctrl+F 跨表查找，F3 和 Shift+F3 在结果间跳转，Esc 回到原页。",
				"Use the bottom bar or Ctrl+Page Up / Page Down to switch sheets. In expanded preview, use Ctrl+F to search, F3 or Shift+F3 to move between matches and Esc to return.",
				"下部のバーか Ctrl+Page Up / Page Down でシートを切り替えます。拡大プレビューでは Ctrl+F で検索、F3 と Shift+F3 で移動し、Esc で元のページに戻れます。",
			}},
			{Topic: releaseText{"文档", "Documents", "文書"}, Body: releaseText{
				"Word 正文按段落分页，支持的内嵌 Excel 工作簿紧随正文。改进大表格的识别和翻页，支持预览部分旧版 XLS。",
				"Word preview paginates paragraphs and shows supported embedded Excel sheets after the text. Improved large workbook detection and paging, with basic support for older XLS files.",
				"Word を段落ごとに改ページし、対応する埋め込み Excel シートを本文の後に表示します。大きな表の判定とページ送りを改善し、一部の旧形式 XLS にも対応しました。",
			}},
			{Topic: releaseText{"操作", "Controls", "操作"}, Body: releaseText{
				"输入框可右键或按 Shift+F10 呼出编辑菜单，密码框禁用复制和剪切。停用插件时移除对应的预览设置。注册结果显示在对应设置项。",
				"Right-click or press Shift+F10 for editing commands. Password fields block copy and cut. Disabled plugins withdraw their preview controls. Registration results stay in their settings rows.",
				"右クリックまたは Shift+F10 で編集メニューを開けます。パスワード欄ではコピーと切り取りを無効にしました。プラグイン停止時には対応する設定を隠し、登録結果は各項目に表示します。",
			}},
		},
	},
	{
		Version: "1.6.2",
		Title:   releaseText{"大目录与压缩包提速", "Faster browsing in large folders and archives", "大きなフォルダーと書庫の高速化"},
		Summary: releaseText{"加快选择、滚动和排序，改善跨栏响应。支持独立预览插件和跨栏拖放。", "Faster selection, scrolling and sorting, plus preview plugins and cross-pane dragging.", "選択・スクロール・並べ替えを高速化。プレビュー拡張とペイン間のドラッグにも対応。"},
		Sections: []releaseSection{
			{Topic: releaseText{"万项压缩包", "Large archives", "大きな書庫"}, Body: releaseText{
				"Windows 实测，ZIP 根目录有 12,080 项时，单选从 242 毫秒降至 2.32 毫秒，滚动从 243 毫秒降至 6.53 毫秒。数据为本轮优化前后各 8 次窗口更新耗时的中位数。",
				"In a Windows test with 12,080 ZIP root items, selection fell from 242 to 2.32 ms and scrolling from 243 to 6.53 ms. Each figure is the median of eight window updates before or after optimization.",
				"Windows で ZIP 直下に 12,080 項目を置き、最適化の前後で各 8 回計測しました。画面更新時間の中央値は単一選択で 242 から 2.32 ミリ秒、スクロールで 243 から 6.53 ミリ秒に短縮しました。"}},
			{Topic: releaseText{"界面与内存", "Interface and memory", "画面とメモリ"}, Body: releaseText{
				"鼠标在目录树和列表之间移动时，减少重复的样式计算和布局。复用未变化的行，按需构建菜单。批量读取目录，内存紧张时缩减图片缓存。",
				"Moving between the tree and list triggers fewer style and layout updates. FoldArc reuses unchanged rows, builds menus on demand, reads folders in batches and trims image caches under memory pressure.",
				"ツリーと一覧の間でポインターを動かす際の再計算を削減。変更のない行を再利用し、必要な時にメニューを作成します。フォルダーは一括で読み込み、メモリ不足時は画像キャッシュを縮小します。"}},
			{Topic: releaseText{"窗口与目录", "Windows and folders", "ウィンドウとフォルダー"}, Body: releaseText{
				"拖动窗口边框时复用绘图缓冲区，减少列表重复排版。两个窗口打开同一个本地目录时，新建、改名和删除文件后，另一边也会自动更新。",
				"Resizing reuses drawing buffers and avoids repeated layout. When two windows show the same local folder, creating, renaming or deleting a file updates both lists.",
				"ウィンドウのサイズ変更時に描画バッファーを再利用し、再配置を削減。同じローカルフォルダーを開いている別のウィンドウにも、作成・名前変更・削除が反映されます。"}},
			{Topic: releaseText{"插件", "Plugins", "プラグイン"}, Body: releaseText{
				"把 .faplug 拖入插件页，启用后即可预览对应格式。插件代码在独立进程中运行，异常时暂停。Office 和 KiCad 默认使用内置预览，可选用外部转换。",
				"Drop a .faplug file in Plugins and enable it for matching files. Preview code runs in a separate process and pauses on failure. Office and KiCad have built-in previews with optional external conversion.",
				"プラグイン画面に .faplug をドラッグし、有効化すると対応形式を表示できます。別プロセスで実行し、異常時は停止します。Office と KiCad は内蔵プレビューと外部変換を選べます。"}},
			{Topic: releaseText{"文件预览", "File preview", "ファイルプレビュー"}, Body: releaseText{
				"工程图预览开关与插件页同步，独立于 KiCad。可在示例图上练习缩放、滚动和平移。可将滚轮设为缩放，按住 Ctrl 暂时换成滚动。",
				"The drawing switch also appears in Plugins and works independently of KiCad. Try zooming, scrolling and panning on a sample image. Choose which wheel action to use by default and hold Ctrl for the other.",
				"図面プレビューのスイッチはプラグイン画面と連動し、KiCad とは別に設定できます。サンプル画像でズームやスクロール、移動を試せます。ホイールの動作を選び、Ctrl で一時的に切り替えます。"}},
			{Topic: releaseText{"文件工作台", "File workbench", "ファイル作業台"}, Body: releaseText{
				"把压缩包拖到中转站可收下整包，拖到 Windows 剪切板历史只记文件位置。也可以右击左侧包名。切换压缩包或取消打开时，文件列表保持可见。",
				"Drop an archive on the shelf to collect it or on Windows clipboard history to keep its path. You can also right-click its tab. The file list stays visible while switching or cancelling an open.",
				"書庫を一時保管にドラッグすると書庫全体を追加し、Windows のクリップボード履歴にはパスだけを記録します。タブの右クリックからも選べます。書庫の切り替えやキャンセル時も一覧を維持します。"}},
			{Topic: releaseText{"文件管理器", "File manager", "ファイル管理"}, Body: releaseText{
				"选中后可从整行起拖，多选时整组跟随。Windows 上从叠卷内外拖文件，悬停在标题栏按钮上可切换工作台和资源管理器。停在左侧目录上可预览，松手后选择复制或移动。",
				"Drag the selection from anywhere on a selected row. On Windows, hover over the title bar button during a drag from FoldArc or another app to switch between Workbench and File Manager. Hover over a folder to preview it, then drop to copy or move.",
				"選択行のどこからでもまとめてドラッグできます。Windows では叠卷の内外からファイルをドラッグし、タイトルバーのボタンに重ねると作業台とファイル管理を切り替えられます。左側のフォルダーに重ねて内容を確認し、コピーまたは移動できます。"}},
			{Topic: releaseText{"响应速度", "Responsiveness", "応答性"}, Body: releaseText{
				"切换预览时取消过期任务，减少图片和文档解码对文件操作的影响。打开剪切板和中转站不再自动展开系统存储路径。",
				"Changing previews cancels stale work. Decoding no longer holds up other file operations. Opening a shelf leaves its storage path collapsed.",
				"プレビュー切り替え時に古い処理を中止します。デコード中の待ち時間を減らし、シェルフの保存先を自動展開しないようにしました。"}},
		},
	},
	{
		Version: "1.6.1",
		Title: releaseText{
			"文件列表与操作反馈",
			"File lists and feedback",
			"ファイル一覧と操作のフィードバック",
		},
		Summary: releaseText{
			"自定义右键范围和排序，明确删除去向，改进设置侧栏和错误提示。",
			"Choose where to right-click, sort by column and see where deleted files go.",
			"右クリック範囲と並べ替えを選択。削除先やエラー表示も改善しました。",
		},
		Sections: []releaseSection{
			{Topic: releaseText{"右键范围", "Right-click targets", "右クリック範囲"}, Body: releaseText{
				"在「外观 → 文件列表」选择密铺或间隔。密铺时右击名称、图标或复选框可操作文件，右击大小、日期等位置打开空白菜单。间隔模式可直接右击项目之间的缝隙。",
				"In Appearance, choose Dense to right-click names, icons and checkboxes for file actions, or metadata for the folder menu. Choose Spaced to right-click gaps between items.",
				"外観で密集表示または間隔付き表示を選べます。密集表示では名前、アイコン、チェック欄を右クリックすると項目メニューが、サイズや日時を右クリックすると背景メニューが開きます。間隔付き表示では隙間も使えます。",
			}},
			{Topic: releaseText{"排序", "Sorting", "並べ替え"}, Body: releaseText{
				"在视图面板里分别选字段和升降序。压缩包可按压缩后大小或节省空间排序，草稿可按原位置或添加顺序排列。",
				"Choose a field and direction in the View panel. Sort archive entries by packed size or space saved, and drafts by source location or order added.",
				"表示パネルで項目と昇順・降順を個別に選べます。書庫では圧縮後のサイズや節約率、下書きでは元の場所や追加順でも並べ替えられます。",
			}},
			{Topic: releaseText{"删除确认", "Deletion", "削除の確認"}, Body: releaseText{
				"Windows 默认确认框可选移入回收站或继续确认永久删除。固定删除方式后，快捷删除置灰，仅在跟随系统时可用。",
				"The default Windows prompt offers recycling or a separate permanent deletion confirmation. Quick Delete is only available when following system settings.",
				"Windows の標準の確認画面で、ごみ箱に移すか、完全削除の確認に進むかを選べます。クイック削除はシステム設定に従う場合のみ有効です。",
			}},
			{Topic: releaseText{"错误提示", "Error details", "エラーの詳細"}, Body: releaseText{
				"找不到文件、没有访问权限等错误会显示在浮动提示里。点「详细信息」查看原始错误和完整路径。",
				"A dismissible message explains missing files and access errors. Open Details for the original error and full path.",
				"ファイルが見つからない場合やアクセス権がない場合は通知を表示します。詳細から元のエラーとフルパスを確認できます。",
			}},
			{Topic: releaseText{"点击响应", "Responsiveness", "応答性"}, Body: releaseText{
				"单击选中时复用已有的文件信息。Windows 双击打开本地文件夹时，减少对上一目录的重复绘制。",
				"Selecting an item reuses visible file information. On Windows, opening a folder skips a redundant redraw of the previous directory.",
				"選択時に表示中のファイル情報を再利用します。Windows でフォルダーを開くとき、元の一覧の余分な再描画を省きました。",
			}},
			{Topic: releaseText{"设置与关于", "Settings and About", "設定と概要"}, Body: releaseText{
				"Windows 设置侧栏改用通栏底色和细分隔线，悬停时整行高亮。滚动条与内容之间留出间隙。外观页的主题和文件列表卡片增加跟随光晕。点版本号可离线查看改动。关于页横幅的光晕从左到右渐强，连点三下标志可让流线与星星动起来。",
				"Windows settings now use a full-height sidebar with a fine divider and row highlights. Scrollbars have extra clearance. A glow follows the pointer across theme and file list cards. In About, select a version for offline notes. The glow gets stronger toward the right. Click the logo three times to animate the curves and stars.",
				"Windows の設定に細い区切り線と行全体の強調表示を追加しました。スクロールバーに余白を設け、テーマとファイル一覧のカードにポインターを追う光を加えました。概要でバージョンを選ぶと変更点をオフラインで読めます。右側ほど光が強くなり、ロゴを3回続けてクリックすると曲線と星が動き出します。",
			}},
		},
	},
	{
		Version: "1.6.0",
		Title: releaseText{
			"文件工作台",
			"File workspace",
			"ファイルワークスペース",
		},
		Summary: releaseText{
			"在多个压缩包、草稿和目录之间切换，用剪切板和中转站汇集资料。",
			"Switch between archives, drafts and folders. Collect items from Clipboard History and the File Shelf.",
			"複数の書庫、下書き、フォルダーを切り替え、クリップボード履歴や一時保管から資料を集められます。",
		},
		Sections: []releaseSection{
			{Topic: releaseText{"文件工作台", "File workspace", "ワークスペース"}, Body: releaseText{
				"新建、查看和编辑压缩包共用一个窗口。点左侧根节点切换压缩包、草稿和本地文件夹，拖动可调整顺序。关闭最后一个包后仍可留在工作台。",
				"Create, browse and edit in the same window. Switch archives, drafts and folders in the sidebar and drag to reorder them. The workspace stays open after the last archive closes.",
				"作成、閲覧、編集を一つの画面に統合しました。左側で書庫や下書き、フォルダーを切り替え、ドラッグで順序を変更できます。最後の書庫を閉じても作業を続けられます。",
			}},
			{Topic: releaseText{"批量打开", "Open several items", "一括で開く"}, Body: releaseText{
				"按 Ctrl+O 可打开文件夹、图片或压缩包。多选压缩包，或一起拖到首页，目录结构相似的包会排在相邻位置。悬停在已有包上可查看完整路径。",
				"Use Ctrl+O for folders, images and archives. Select multiple archives or drop them on Home to group similar folder layouts together. Hover over a saved archive for its full path.",
				"Ctrl+O でフォルダー、画像、書庫を開けます。複数の書庫を選択するかホームにドロップすると、構成が似た書庫を近くに配置します。保存済みの書庫にポインターを合わせるとフルパスが表示されます。",
			}},
			{Topic: releaseText{"只读保护", "Read-only mode", "読み取り専用"}, Body: releaseText{
				"已有包默认只读，交给外部程序的临时文档副本也设为只读。重新上锁时可保存、另存、仅锁定或取消，已有包还可放弃修改。仅锁定的草稿保留到本次会话结束。",
				"Existing archives and temporary copies sent to other apps start read-only. When locking again, save, save as, keep edits in memory or cancel. Existing archives also allow discarding changes.",
				"既存の書庫と外部アプリに渡す一時コピーは原則読み取り専用です。再ロック時に保存、別名保存、一時保持、キャンセルを選べます。既存の書庫では変更の破棄も可能です。",
			}},
			{Topic: releaseText{"保存与另存", "Save and Save As", "保存と別名保存"}, Body: releaseText{
				"在路径栏指定保存位置，调整格式、压缩级别、密码和分卷后按 Ctrl+S。每次解锁后首次覆盖原包都要确认。不支持覆盖的格式可另存为新包。",
				"Set the output path, format, compression, password and volume size, then press Ctrl+S. Confirm the first overwrite after each unlock. Save a new copy for formats that cannot be overwritten.",
				"パス欄で保存先を指定し、形式、圧縮率、パスワード、分割サイズを調整して Ctrl+S で保存します。ロック解除後の最初の上書きは確認が必要です。上書き非対応の形式は別名で保存できます。",
			}},
			{Topic: releaseText{"拖放与导航", "Drag and navigate", "ドラッグと移動"}, Body: releaseText{
				"向左侧目录树拖入单个文件夹或压缩包会打开它，拖入普通文件或多个项目会新建草稿。Windows 本地列表接收拖放时提供复制或移动，避免把 Office 文档误当成压缩包。",
				"Drop one folder or archive on the tree to open it. Other drops create a draft. In Windows local folders, dropping files offers Copy or Move so Office documents stay files.",
				"左のツリーにフォルダーや書庫を一つドロップすると開き、それ以外は新しい下書きになります。Windows のローカル一覧ではコピーか移動を選び、Office 文書を誤って書庫として開きません。",
			}},
			{Topic: releaseText{"新建与重命名", "Create and rename", "作成と名前変更"}, Body: releaseText{
				"从「新建」创建空 ZIP、独立草稿、文件夹、Office 文档或常用文本文件。按 F2 可改名，草稿内的名称与磁盘上的原件互不影响。",
				"Create empty ZIPs, separate drafts, folders, Office documents and text files from New. F2 renames items. Renaming a draft entry leaves the source untouched.",
				"新規メニューから空の ZIP、独立した下書き、フォルダー、Office 文書やテキストを作成できます。F2 で下書き内の名前を変えても元のファイル名は変わりません。",
			}},
			{Topic: releaseText{"剪切板历史", "Clipboard History", "クリップボード履歴"}, Body: releaseText{
				"Windows 插件默认关闭。启用后可按日期、类型和文本内容查找新记录，还原图片、文字、文件路径及部分应用格式。历史记录在本机明文保存。",
				"Off by default on Windows. Search new clips by date, type and text. Restore images, text, file paths and some app formats. History is stored locally without encryption.",
				"Windows 版では初期状態でオフです。有効にすると新しい履歴を日付、種類、本文で検索し、画像、文字、パスや一部のアプリ形式を復元できます。履歴は端末に暗号化せず保存します。",
			}},
			{Topic: releaseText{"文件中转站", "File Shelf", "一時保管"}, Body: releaseText{
				"主动放入文件或整个目录，可选智能、始终保存副本或仅引用。智能模式引用普通本地文件，复制临时资料和包内项目。使用前检查引用，副本模式会保留子目录。",
				"Add files and folders manually. Smart mode references local items and copies temporary and archived items. You can also keep full copies or only references. References are checked before use.",
				"ファイルやフォルダーを手動で追加します。自動モードでは通常の項目は参照、一時ファイルや書庫内の項目はコピーで保持します。常にコピー、参照のみも選べ、使用前に参照先を確認します。",
			}},
			{Topic: releaseText{"插件与存储", "Plugins and storage", "プラグインと保存先"}, Body: releaseText{
				"在插件页管理预览组件和工作台插件，拖入 JSON 添加收集区。异常清单会跳过。可调整保留期限、容量和临时目录，升级沿用已有数据。",
				"Manage preview and workspace plugins, or drop a JSON manifest to add a collection. Invalid manifests are skipped. Adjust retention, storage limits and temporary folders. Upgrades keep existing data.",
				"プレビューや作業用プラグインを管理し、JSON をドロップして収集場所を追加できます。不正な定義はスキップします。保存期間、容量、一時フォルダーを調整でき、更新時もデータを引き継ぎます。",
			}},
			{Topic: releaseText{"预览与取用", "Preview and copy", "プレビューとコピー"}, Body: releaseText{
				"纯文本随预览栏宽度换行，可选中复制或取用剪切板全文。Windows 按空格快速查看，方向键切换项目，Esc 回到列表。",
				"Text wraps to fit the preview. Copy a selection or retrieve a full clip. On Windows, press Space for Quick Look, use the arrow keys to browse and Esc to return.",
				"テキストは幅に合わせて折り返し、選択部分や履歴の全文をコピーできます。Windows ではスペースでクイック表示し、矢印キーで移動、Esc で一覧に戻ります。",
			}},
			{Topic: releaseText{"菜单与属性", "Menus and properties", "メニューとプロパティ"}, Body: releaseText{
				"右键菜单随文件、文件夹、磁盘、多选或空白区域变化。Windows 按 Alt+Enter 查看属性，Shift+F10 打开系统菜单。包内项目可直接查看属性和复制路径。",
				"Menus adapt to files, folders, drives, selections and empty space. Windows supports Alt+Enter for properties and Shift+F10 for the system menu. Inspect archive entries and copy their internal paths.",
				"対象や複数選択、余白に応じてメニューが切り替わります。Windows では Alt+Enter でプロパティ、Shift+F10 でシステムメニューを開けます。書庫内の項目の情報やパスも確認できます。",
			}},
			{Topic: releaseText{"删除与恢复", "Trash and undo", "削除と復元"}, Body: releaseText{
				"Windows 可选择跟随系统、移入回收站或永久删除。Ctrl+Z 可恢复本窗口最近一次回收的项目。macOS 和 Linux 使用系统废纸篓。",
				"Choose system defaults, recycling or permanent deletion on Windows. Ctrl+Z restores the last recycled batch in this window. macOS and Linux use the system trash.",
				"Windows ではシステム設定、ごみ箱、完全削除を選べます。Ctrl+Z でこのウィンドウから直前にごみ箱へ移した項目を復元できます。macOS と Linux はシステムのごみ箱を使います。",
			}},
			{Topic: releaseText{"路径与返回", "Paths and navigation", "パスと移動"}, Body: releaseText{
				"路径栏可直接打开压缩包或定位文件。单击列表首项只高亮，双击或按 Enter 返回上一级。修复首页「打开文件」无响应和空目录提示偏移。",
				"Open archives or locate files from the address bar. Click the parent row to focus it, then press Enter or double-click to go up. Fixed the Home file picker and centering of empty-folder hints.",
				"パス欄から書庫を開いたり、ファイルを選択したりできます。先頭の行はクリックで選択し、ダブルクリックまたは Enter で上に戻ります。ホームの「開く」と空フォルダー表示を修正しました。",
			}},
			{Topic: releaseText{"系统与外观", "System integration", "システムと外観"}, Body: releaseText{
				"支持中英日即时切换。Windows 显示系统磁盘图标、卷标和容量，控件圆角跟随系统风格。关于页可查看许可与开源组件，安装版提供卸载入口。",
				"Switch Chinese, English and Japanese instantly. Windows shows native drive icons, labels and capacity and follows system corner styling. About includes licenses and an uninstall shortcut for installed copies.",
				"中国語、英語、日本語をすぐに切り替えられます。Windows のドライブ表示や角の形状をシステムに合わせました。概要でライセンスを確認でき、インストール版にはアンインストールへの入口があります。",
			}},
			{Topic: releaseText{"性能与稳定性", "Performance", "性能と安定性"}, Body: releaseText{
				"减少快速滚动和大图预览的内存分配，优化视图面板流光。减少窗口还原时的闪烁，改进空压缩包切换、损坏数据和取消任务的处理。",
				"Reduced allocations during scrolling and large previews, and optimized the View animation. Improved window restoration, switching to empty archives, damaged data handling and cancellation.",
				"スクロール時や大きな画像のプレビュー時のメモリ割り当てを削減し、表示パネルのアニメーションを改善しました。ウィンドウ復元、空の書庫への切り替え、破損データや中断時の処理も改善しました。",
			}},
		},
	},
	{
		Version: "1.5.3",
		Title: releaseText{
			"浏览与制作",
			"Browsing and creation",
			"閲覧と作成",
		},
		Summary: releaseText{
			"在预览栏浏览包内目录、比较空间占用，制作清单与文件列表共用视图。",
			"Browse folders and compare sizes in the preview pane. Drafts share file views.",
			"プレビューで書庫のフォルダーと容量を確認。作成リストとファイル一覧の表示を共通化しました。",
		},
		Sections: []releaseSection{
			{Topic: releaseText{"制作清单", "Archive drafts", "作成リスト"}, Body: releaseText{
				"在目录间收集文件和文件夹，粘贴截图和文字。制作页支持目录树、预览、缩略图、框选和复选。",
				"Collect files from different folders or paste screenshots and text. Drafts support the folder tree, preview, thumbnails, marquee selection and checkboxes.",
				"複数の場所からファイルを集め、画像や文字を貼り付けられます。作成画面でもツリー、プレビュー、サムネイル、範囲選択や複数選択を利用できます。",
			}},
			{Topic: releaseText{"预览", "Preview", "プレビュー"}, Body: releaseText{
				"在右栏逐层查看压缩包内容，比较目录的占用比例。多页文档可输入页码跳转。",
				"Browse archive folders in the side pane, compare space usage and jump to a page in a document.",
				"右側で書庫をたどり、各フォルダーの使用容量を比較できます。文書のページ番号を入力して移動できます。",
			}},
			{Topic: releaseText{"Windows", "Windows", "Windows"}, Body: releaseText{
				"文件管理器从「此电脑」开始，按需读取实际图标。修正资源管理器多选压缩时建议文件名与实际文件名不一致的问题。",
				"File Manager starts at This PC and loads icons on demand. Fixed mismatched archive names when compressing a selection in Explorer.",
				"ファイル管理は PC から始まり、必要に応じてアイコンを読み込みます。エクスプローラーで複数の項目を圧縮する際の提案名と実際のファイル名のずれを修正しました。",
			}},
		},
	},
}
