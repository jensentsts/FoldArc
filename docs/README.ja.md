# <img src="../src/ui/assets/mark-small.svg" width="40" height="40" align="absmiddle" alt=""> FoldArc

[![Release](https://img.shields.io/github/v/release/jensentsts/FoldArc?color=007f70&style=flat-square)](https://github.com/jensentsts/FoldArc/releases/latest) [![License](https://img.shields.io/github/license/jensentsts/FoldArc?color=397adc&style=flat-square)](https://github.com/jensentsts/FoldArc/blob/main/LICENSE) [![Stars](https://img.shields.io/github/stars/jensentsts/FoldArc?color=e3a008&logo=github&style=flat-square)](https://github.com/jensentsts/FoldArc/stargazers) [![Downloads](https://img.shields.io/github/downloads/jensentsts/FoldArc/total?color=8455ce&style=flat-square)](https://github.com/jensentsts/FoldArc/releases) [![Build](https://img.shields.io/github/actions/workflow/status/jensentsts/FoldArc/preview.yml?branch=main&label=build&style=flat-square)](https://github.com/jensentsts/FoldArc/actions/workflows/preview.yml) [![Windows UI · Core UI v1.9.0](https://img.shields.io/badge/Windows%20UI-Core%20UI%20v1.9.0-2563eb?style=flat-square)](https://github.com/ghboke/core-ui/tree/v1.9.0)

[简体中文](../README.md)　·　[English](README.en.md)　·　**日本語**

**アーカイブをフォルダーのように開けます。** ZIP の中の 7Z を開き、PDF のページをめくって、必要な図面だけをデスクトップにドラッグできます。ファイルはすべて端末内で処理します。

**一時コピーの整理**　編集した文書を保存して閉じると、FoldArc で使用状況と変更の有無を確認できます。形式に応じて、書き戻し、別名保存、作業コピーの保持を選べます。転送が終わったら「設定 → パスワードとキャッシュ」で外部ビューアー用のアルバムや転送用の一時ファイルをまとめて削除できます。元のアーカイブと貼り付け先のファイルは残ります。

**容量の大きいフォルダーを探す**　アーカイブを選び、プレビューで[使用量](archive-usage.png)を表示すると、展開後のサイズと割合がわかります。フォルダーを開くたびに、その中の項目の割合を再計算します。

Windows 版のネイティブ UI には、果核（Guohe）が公開している [Core UI](https://github.com/ghboke/core-ui) を採用しています。macOS 版と Linux 版では、端末内のローカルサーバーを通じてブラウザーに画面を表示します。

**[ファイルワークスペース](guide.zh-CN.md#文件工作台)**　タイトルバーの「ファイルワークスペース」から、アーカイブを開かずにフォルダーやプラグインを利用できます。`Ctrl+O` で複数のアーカイブを開き、`Ctrl+N` で下書きを作成できます。左側のツリーにローカルフォルダーを追加し、アーカイブと切り替えられます。`Ctrl+L` でアーカイブのパスを入力して開けます。「新規作成」からテキストや Word、Excel、PowerPoint の文書も作成できます。既存のアーカイブは読み取り専用で開きます。対応形式ではロックを解除して編集し、`Ctrl+S` で保存できます。変更が残ったままロックすると、保存・破棄・キャンセルを選べます。下書きは終了まで保持したままロックできます。

**資料を集めて一つの ZIP に。** 書庫内の必要な項目を一時保管へ送り、ローカルの文書や画像を追加してまとめて圧縮できます。自動モードは通常のファイルを参照し、一時項目はコピーします。元の項目を削除する予定がある場合は先に「常にコピー」を選択してください。Windows のクリップボード履歴は選択制で、暗号化されません。[プラグイン開発](plugins.zh-CN.md) · [サンプル](examples/review-shelf.json)

**更新履歴**　「設定 → アプリ情報」でバージョンを選ぶと、日本語、英語、中国語の更新内容をオフラインで読めます。[変更点の一覧（中国語）](../CHANGELOG.md)

## 1.7.0 をダウンロード

| OS | CPU | インストーラ | ポータブル版 |
| --- | --- | --- | --- |
| Windows 10 / 11 | x64 | [SETUP.EXE](https://github.com/jensentsts/FoldArc/releases/download/v1.7.0/FoldArc-1.7.0-windows-x64-setup.exe) | [ZIP](https://github.com/jensentsts/FoldArc/releases/download/v1.7.0/FoldArc-1.7.0-windows-x64.zip) |
| macOS | Apple Silicon | [PKG](https://github.com/jensentsts/FoldArc/releases/download/v1.7.0/FoldArc-1.7.0-macOS-arm64.pkg) | [ZIP](https://github.com/jensentsts/FoldArc/releases/download/v1.7.0/FoldArc-1.7.0-macOS-arm64.zip) |
| macOS | Intel | [PKG](https://github.com/jensentsts/FoldArc/releases/download/v1.7.0/FoldArc-1.7.0-macOS-x64.pkg) | [ZIP](https://github.com/jensentsts/FoldArc/releases/download/v1.7.0/FoldArc-1.7.0-macOS-x64.zip) |
| Debian / Ubuntu | x64 | [DEB](https://github.com/jensentsts/FoldArc/releases/download/v1.7.0/FoldArc-1.7.0-linux-x64.deb) | [TAR.GZ](https://github.com/jensentsts/FoldArc/releases/download/v1.7.0/FoldArc-1.7.0-linux-x64.tar.gz) |
| Debian / Ubuntu | ARM64 | [DEB](https://github.com/jensentsts/FoldArc/releases/download/v1.7.0/FoldArc-1.7.0-linux-arm64.deb) | [TAR.GZ](https://github.com/jensentsts/FoldArc/releases/download/v1.7.0/FoldArc-1.7.0-linux-arm64.tar.gz) |

- **Windows 10（1709 以降）・11**　インストーラは簡体字中国語、英語、日本語に対応します。既定の言語は Windows の表示言語に従います。更新時にも選び直すことができ、アンインストール時には選んだ言語が使われます。現在のユーザー用にインストールされます。ポータブル版は ZIP 全体を展開し、`FoldArc.exe`、`core-ui.dll` とバージョン番号付きの `FoldArcShell-*` 3 ファイルを同じ場所に置いてください。複数の項目をエクスプローラーにドラッグできます。
- **macOS**　お使いの Mac に合わせて Apple Silicon 版か Intel 版を選びます。PKG 版は「アプリケーション」に入ります。ZIP 版は展開後に `FoldArc.app` を開きます。コマンドライン版は `FoldArc.app/Contents/MacOS/foldarc` にあります。
- **Linux**　Debian と Ubuntu では、CPU に合ったファイルを指定して `sudo apt install ./FoldArc-1.7.0-linux-x64.deb` を実行します。他の環境では TAR.GZ を展開して `./FoldArc/foldarc` を実行します。画面の表示にはブラウザー、`xdg-open`、`zenity` または `kdialog` が必要です。ファイルのコピーには Wayland で `wl-copy`、X11 で `xclip` を使います。

Windows インストーラは未署名です。macOS 版には Developer ID による署名と Apple の公証がないため、OS が警告を表示したり起動を制限したりすることがあります。

macOS と Linux では `127.0.0.1` の空きポートを使い、既定のブラウザーに画面を表示します。処理はすべて端末内で行います。セッションの URL は共有しないでください。編集中のファイルがある場合は、画面の「終了」から変更を確認してください。タブを閉じるだけではブラウザーの警告しか表示できません。操作がない状態が約 4 分続くとサービスは終了します。

## 基本操作

![初回起動時の言語設定画面](language.png)

歯車 → 最初のタブ（外观）→ **日本語** を選んで再起動します。ライト、ダーク、システムに合わせる設定も選べます。テーマの切り替え時には色が滑らかに変化します。システムでアニメーションを減らす設定にすると、すぐに切り替わります。

### アドレスバー

フォルダー名でその階層に戻ります。`…` または下向き矢印で親フォルダーを一覧表示できます。現在のフォルダー名またはアドレスバーの余白をクリックしてパスを編集し、`Enter` で移動、`Esc` でキャンセルします。右端のコピーボタンで `D:\資料.zip!/2026/写真.7z!/表紙` のようなパスをコピーし、叠卷に貼り付けて移動できます。暗号化された階層では個別にパスワードを求めます。

Windows では `Ctrl+L`、`Alt+D`、`F4` で編集、`Ctrl+Shift+C` でコピーできます。macOS と Linux ではブラウザーのショートカットが優先される場合があります。

### ファイルマネージャーと入れ子のアーカイブ

ホーム右下の「ファイルマネージャー」でローカルフォルダーを開けます。アーカイブ内の別のアーカイブもダブルクリックで開けます。最上位で `..` をクリックすると、外側のアーカイブまたは保存先フォルダーに戻り、直前のアーカイブが選択されます。`..` の行からドラッグしても、選択されるのはファイルとフォルダーだけです。

パスワードは階層ごとに入力します。同じ場合は「親と同じパスワードを使う」を選びます。キャンセルすると元の場所に戻ります。入れ子は 16 階層まで、一時ファイルは合計 64 GiB までです。一時ファイルには平文が含まれることがあり、戻るとき、キャンセル時、正常終了時に削除されます。内側の変更は別の**暗号化されていない ZIP** に保存できます。

### プレビューと一時ファイル

境界線をドラッグして幅を調整できます。拡大ボタンでファイル領域全体に表示し、`Esc` で元の幅に戻します。画像はホイールで拡大・縮小、ドラッグで移動できます。音声と動画は 96 MiB まで対応し、スペースキーで再生・一時停止、バーで再生位置や音量を調整できます。ミュートも可能です。対応コーデックは OS やブラウザーに依存します。

「設定 → パスワードとキャッシュ」で一時展開先を選ぶと、その中の `FoldArc-Temp` に入れ子のアーカイブや編集用コピー、転送ファイル、アルバムなどを保存します。復号したファイルが含まれる場合があります。既存のファイルや通常の展開先は変更されません。目のアイコンで表示したパスワードは、別のウィンドウに切り替えたときや再試行時に隠れます。

### ショートカット

| 操作 | 使い方 |
| --- | --- |
| 開く・新規作成・検索 | `Ctrl+O`、`Ctrl+N`、`Ctrl+F` |
| 移動 | フォルダーをダブルクリックするかツリーを選択。マウスのサイドボタンで戻る・進む |
| パネル | 境界線をドラッグして幅を変更。ダブルクリックで初期化。`Alt+P` でプレビューを切り替え |
| 選択 | チェックボックス、範囲ドラッグ、Shift、Ctrl に対応。`Ctrl+A` ですべて選択、`Ctrl+I` で反転 |
| コピー | `Ctrl+C` でファイルをコピーし、ファイルマネージャーに貼り付け。Windows では `Ctrl+V` で確認後にアーカイブへ追加 |
| 画像 | 右クリックから内蔵ビューアーを開き、矢印キーで移動。Esc で一覧に戻る |
| 自動展開 | 元のファイルの隣に展開。最上位に複数の項目がある場合だけ新しいフォルダーにまとめます。同名ファイルは上書きしません |

HTML をダブルクリックすると、既定のブラウザーでアーカイブ内の CSS、スクリプト、フォント、画像を読み込みます。閲覧中はアーカイブを開いたままにしてください。選択するだけならスクリプトは実行されません。SVG と SVGZ の文字、グラデーション、図形の再利用にも対応しています。

アイコン表示では画像のサムネイル、プレビューには更新日時が表示されます。既定では文書や画像をダブルクリックすると関連付けられたアプリで開きます。画像の開き方は「設定 → 画像」で切り替えられます。関連付けがない場合はアプリを選択できます。内蔵ビューアーは画像の右クリックから開けます。ホイールでスクロール、`Ctrl + ホイール` で拡大・縮小します。列見出しをドラッグすると順番、境界をドラッグすると幅が変わります。見出しの右クリックで列を選べます。詳細、一覧、中・大アイコンの表示に対応しています。

PDF の複数ページ表示には Windows 標準の機能、または Poppler を使用します。PPTX、XLSX、VSDX、ASCII DXF、KiCad、Gerber は簡易表示に対応します。図層や注記、書式の確認には元のアプリをお使いください。LibreOffice と KiCad による変換は別途インストールが必要で、既定では無効です。

![一覧と PDF プレビュー](foldarc-light.png)

## 分割圧縮、ディスクイメージ、関連付け

- 新規作成で分割サイズを選ぶか、MiB 単位で整数を指定します。全巻を同じフォルダーに置き、`.001` を開きます。連続データを最大 999,999 個に分割できます。従来の分割 ZIP を作成する場合は、ZIP で「.z01 · .zip」を選択します。最終巻の ZIP と各分割ファイルのどちらからでも開けます。作成中は ZIP 一つ分の一時領域が必要です。編集内容は新しい ZIP に保存できます。
- ISO 9660、Joliet、AR（DEB を含む）、CPIO（newc / crc）を閲覧できます。ISO や `.iso.001` を読み取り専用でマウントできます。分割イメージは自動で結合し、アプリ内で取り出すと一時ファイルを削除します。UDF はマウントして開きます。Linux では UDisks 2 が必要です。
- 「設定 → 圧縮と展開 → 既定に設定」を選びます。Windows ではシステム設定で FoldArc と対象の形式を選択してください。
- 親フォルダーに戻るには、一覧の先頭の項目を ダブルクリックします。プレビュー画像や拡大画像の右クリックでコピーと展開ができます。関連付けられたアプリの名前とアイコンも取得できる場合に表示します。確認画面の背後には一覧とプレビューが残ります。

## 作成と起動

- LZMA2 の 7z、RAR5、ISO 9660 と Joliet のデータディスクを作成できます。内蔵の RAR5 は無圧縮です。「圧縮 · RAR CLI」は別途インストールした RAR を使います。Joliet 名は UTF-16 で 64 単位以内です。セミコロンや末尾のピリオドは使えません。
- ZIP は Deflate64、LZMA、PPMd にも対応します。暗号化との組み合わせや独自方式には一部制限があります。
- Windows では、書庫の変更を保存して FoldArc を終了し、エクスプローラーを開いたまま上書きインストールできます。1.4.1 以降は既存のメニュー設定を維持し、新規インストール時は無効です。「設定 → 圧縮と展開 → エクスプローラー」で新旧のメニューを個別に有効化・更新・削除できます。Windows 11 では右クリックメニューまたは「アプリ拡張機能」に表示されます。対応する環境ではメニューのカスタマイズで位置を変更できます。未署名のパッケージの登録が拒否された場合は従来のメニューを有効にし、「その他のオプションを表示」または `Shift+F10` を使ってください。
- ZIP・7z への圧縮と個別 ZIP の作成はすぐに始まります。短時間で済む場合はウィンドウが開きません。成功すると今回の処理だけが終了し、エラーやキャンセル時には画面が残ります。「その他の圧縮オプション…」では選択した項目を新規アーカイブに追加し、開始操作を待ちます。展開、テスト、マウントも可能です。
- Windows ネイティブ版では、書庫内の `.exe` または `.msi` をダブルクリックできます。「展開して実行」を選ぶと、元の書庫と同じ場所に新規フォルダーを作り、全体を展開してから起動します。信頼できるプログラムのみ実行してください。

## アーカイブの編集

ファイルやフォルダーの追加、名前の変更（`F2`）、置換、削除（`Delete`）に対応します。保存前に元のファイルを更新するか、別名で保存するか、操作を取り消すかを選べます。一時ファイルを作って項目を確認してから置き換えるため、十分な空き容量が必要です。

| 形式 | 対応する操作 |
| --- | --- |
| 暗号化されていない ZIP、CBZ、TAR、TAR.GZ、TAR.XZ、TAR.ZST、TAR.LZ4、TAR.BR、TAR.BZ2、TAR.LZMA、TAR.ZLIB、TAR.SZ | 作成、閲覧、更新 |
| GZ、XZ、ZST、LZ4、BR、BZ2、LZMA、ZLIB、SZ | 単一ファイルの圧縮、展開 |
| 読み込み可能な 7Z、RAR、暗号化されたアーカイブ、その他の読み取り専用形式 | 展開または**暗号化されていない新しい ZIP** に保存 |

[対応する拡張子](../src/foldarc/formats.go)には別名も含まれます。ZIP と CBZ の新規作成では AES-256 を選択できます。ファイル名は暗号化されません。

### 外部アプリで文書を編集する

右クリックして「別のアプリを選択…」を選ぶと、別のアプリで開けます。関連付けのないファイルにはアプリの選択画面が表示されます。`.py`、`.pyw`、`.pyi` をダブルクリックすると、認識されたエディターで開きます。既定のアプリが Python インタープリターの場合は、スクリプトの実行を避けるため、アプリの選択画面が表示されます。

対応する文書（最大 512 MiB）をダブルクリックし、編集後に外部アプリで保存して閉じます。FoldArc で「変更を確認」を押すと、使用状況、Office のロックファイル、保存済みの内容を確認します。別のアーカイブを開くときや終了時にも確認します。未保存の変更は検出できません。

![外部アプリで保存した変更を確認する画面](editor.ja.png)

「別名で保存」は新しいアーカイブを作成します。既定では「コピーを保持」は暗号化されていない作業ファイルをユーザーキャッシュ内の `FoldArc/edits` に残します。保存場所は Windows の `%LOCALAPPDATA%`、macOS の `~/Library/Caches`、Linux の `$XDG_CACHE_HOME`（既定は `~/.cache`）です。必要なファイルはキャッシュの外に移してください。クリップボードへのコピーや外部画像ビューアでも `FoldArc/transfers`、`.FoldArc-cache` または `FoldArc/albums` に平文のコピーが作成されます。

## コマンドラインとビルド

```sh
foldarc pack photos.zip pictures notes.txt
foldarc pack --volume 100M photos.zip pictures
foldarc test photos.zip.001
foldarc pack --split-zip 100M photos.zip pictures
foldarc pack photos.7z pictures
foldarc pack backup.rar pictures
foldarc pack --rar-compress smaller.rar pictures
foldarc pack disc.iso pictures
foldarc list photos.zip
foldarc test photos.zip
foldarc smart photos.zip
foldarc extract photos.zip output
foldarc album photos.zip ordered-images
```

`extract` と `album` の出力先に新しいディレクトリ名を指定します。パスワードは環境変数 `FOLDARC_PASSWORD` から読み込みます。Windows では `FoldArc.exe` を使います。

Go 1.26 以降を使用します。Linux と macOS では `go test ./...`、`go vet ./...`、`go build -trimpath ./src/foldarc` を実行します。Windows では Git、MSVC、CMake、Ninja を用意し、x64 Native Tools 環境で `./build.ps1` を実行します。Python 3.11 以降と `-ReleaseAll` オプションでポータブル版、DEB、ソース一式を生成します。インストーラの作成手順は[リリース用ワークフロー](../.github/workflows/preview.yml)を参照してください。

## 謝辞とライセンス

[果核（ghboke）](https://github.com/ghboke) と Core UI の開発に携わる皆さまに感謝します。Windows 版では [Core UI v1.9.0](https://github.com/ghboke/core-ui/tree/v1.9.0)（[MIT ライセンス](https://github.com/ghboke/core-ui/blob/v1.9.0/LICENSE)）を使用しています。画面のレイアウトや操作の定義は [main.uix](../src/ui/main.uix) をご覧ください。

FoldArc は果核チームから独立した [MIT ライセンス](../LICENSE) のオープンソースプロジェクトです。各ライブラリの著作権とライセンスは [THIRD_PARTY.txt](../THIRD_PARTY.txt) に記載しています。
