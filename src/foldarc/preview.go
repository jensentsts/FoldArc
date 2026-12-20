package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	graphics "foldarc/src/internal/preview"
	"foldarc/src/plugins"
	"image"
	"io"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/image/draw"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

type previewLine struct{ Kind, Text, Right, Third string }
type preview struct {
	Outline                           *outlineView `json:",omitempty"`
	FileIcon                          string       `json:",omitempty"`
	FrameEnds                         []int64      `json:",omitempty"`
	Animated                          bool
	Page, Pages                       int
	Turning                           bool
	columns                           []string
	Title, Info, Kind, Note, Modified string
	SheetName                         string
	Lines                             []previewLine
	Plain                             string `json:",omitempty"`
	Selectable, Partial               bool
	Serial                            uint64
}
type previewData struct {
	drawPages           bool
	failedModule        *previewModule
	catalog             *outlineCatalog
	provider, localFile string
	input               []byte
	animation           *gifTimeline
	source              pageSet
	readingText         func() string
	options             preferences
	reverse             bool
	preview
	frame     *frame
	media     []byte
	mime, ext string
}

// A quick look may be opened while the persistent preview pane is hidden.
// This flag never goes into preferences or navigation history.
func (a *app) previewHidden() bool { return a.cfg.HidePreview && !a.peek.temporary }

type previewState struct {
	temporary bool
	serial    uint64
	stop      context.CancelFunc
	data      *previewData
}

const maxLines = 96

func shorten(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	i := 0
	for off := range s {
		if i == limit {
			return s[:off] + "…"
		}
		i++
	}
	return s
}
func (p *preview) add(k, txt string) {
	if len(p.Lines) >= maxLines {
		p.Note = "预览已截取"
		return
	}
	txt = strings.TrimRight(txt, " \t\r\n")
	if txt == "" {
		return
	}
	p.Lines = append(p.Lines, previewLine{Kind: k, Text: shorten(txt, 340)})
}
func (p *preview) pair(k, v string) {
	if len(p.Lines) < maxLines {
		p.Lines = append(p.Lines, previewLine{Kind: "pair", Text: k, Right: v})
	}
}
func (p *preview) table(c []string, header bool) {
	if len(c) == 0 {
		return
	}
	if len(p.Lines) >= maxLines {
		p.Note = "预览已截取"
		return
	}
	if header {
		p.columns = nil
		if len(c) > 3 {
			for _, h := range c[:min(32, len(c))] {
				p.columns = append(p.columns, shorten(strings.TrimSpace(h), 28))
			}
			// Retain headings even if the sheet contains no data rows.
			p.add("columns", strings.Join(p.columns, " · "))
			return
		}
	}
	if len(p.columns) > 0 {
		// A narrow inspector cannot display a wide spreadsheet legibly. Keep
		// each field beside its own heading, one record at a time.
		first := true
		for i, value := range c[:min(len(c), 32)] {
			if strings.TrimSpace(value) == "" {
				continue
			}
			key := fmt.Sprintf("列 %d", i+1)
			if i < len(p.columns) && p.columns[i] != "" {
				key = p.columns[i]
			}
			kind := "field"
			if first {
				if n := len(p.Lines); n > 0 && p.Lines[n-1].Kind == "columns" {
					p.Lines = p.Lines[:n-1]
				}
				first = false
				kind = "record"
			}
			p.add(kind, key+"   "+value)
			if len(p.Lines) >= maxLines {
				p.Note = "预览已截取"
				break
			}
		}
		return
	}
	l := previewLine{Kind: "cell", Text: shorten(c[0], 60)}
	if header {
		l.Kind = "head"
	}
	if len(c) > 1 {
		l.Right = shorten(c[1], 60)
	}
	if len(c) > 2 {
		l.Third = shorten(strings.Join(c[2:], " · "), 85)
	}
	p.Lines = append(p.Lines, l)
}
func (a *app) cancelPreview() {
	if a.peek.stop != nil {
		a.peek.stop()
		a.peek.stop = nil
	}
	a.peek.serial++
	a.peek.data = nil
	a.v.Preview = preview{Serial: a.peek.serial}
}
func (a *app) refreshPreview() {
	a.cancelPreview()
	if !a.v.listing() || a.b == nil || a.previewHidden() || a.v.Busy {
		return
	}
	b := a.b
	id := a.nav.dir
	p := preview{Serial: a.peek.serial, Title: a.v.Title, Kind: "summary"}
	if a.v.Vacant {
		p.Info = "选择左侧项目或打开压缩包"
		a.v.Preview = p
		return
	}
	if describeLocation(b.file).collection() {
		a.describeDrives(&p)
		a.v.Preview = p
		return
	}
	if len(a.selection) > 1 {
		p.Title = fmt.Sprintf("已选 %d 项", len(a.selection))
		p.Info = "批量选择"
		if b.local {
			if n := a.localSelectionSize(); n >= 0 {
				p.pair("大小", size(n))
			}
		} else {
			p.pair("解压后", size(a.selectedSize()))
		}
		for _, j := range a.order {
			if a.selection[j] {
				p.add("text", path.Base(b.items[j].name))
				if len(p.Lines) > 18 {
					break
				}
			}
		}
		a.v.Preview = p
		return
	}
	for selected := range a.selection {
		id = selected
	}
	if id >= 0 {
		p.Title = path.Base(b.items[id].name)
		if mod := b.items[id].mod; !mod.IsZero() {
			p.Modified = mod.Format("2006-01-02 15:04:05")
		}
	}
	if id >= 0 && b.shelf != nil {
		if r := b.reference(b.items[id].name); r != nil {
			if r.Directory || b.shelf.unresolved[b.items[id].name] {
				p.Info = "引用"
				p.Note = "双击打开原文件夹"
				if b.shelf.unresolved[b.items[id].name] {
					p.Note = "原路径不可用，打开时尝试查找改名后的原件"
				}
				p.add("text", r.Path)
				a.v.Preview = p
				return
			}
		}
	}
	if d := b.tree.dirs[id]; d != nil {
		p.Info = "文件夹"
		if id == rootID {
			p.Info = a.v.Kind + "  ·  " + a.v.Description
			if a.v.ShelfTop {
				if b.shelf != nil && len(a.order) != len(b.items) {
					d = &b.shelf.visible
				}
				if a.v.Shelf == clipID {
					p.Info = "按日期、类型或内容查找"
					p.Note = "单选后按 Ctrl+C 还原"
				} else {
					p.Info = a.v.ShelfUsage
					p.Note = "拖入文件或按 Ctrl+V 放入"
				}
			}
		}
		if len(a.selection) == 0 && a.query != "" {
			d = &a.nav.matches
			p.Info = a.v.Summary
		}
		p.pair("文件", fmt.Sprint(d.files))
		p.pair("文件夹", fmt.Sprint(d.folders))
		if b.local || b.sources {
			if !b.sources {
				p.pair("大小", size(d.bytes))
			}
		} else {
			p.pair("解压后", size(d.bytes))
		}
		if d.packed >= 0 && b.kind != "folder" {
			p.pair("压缩后", size(d.packed))
			if d.bytes > 0 && d.packed <= d.bytes {
				p.pair("节省空间", fmt.Sprintf("%.1f%%", 100-100*float64(d.packed)/float64(d.bytes)))
			}
		}
		if id != rootID && len(a.selection) == 1 {
			p.Note = "双击打开文件夹"
		}
		if (b.local || b.sources) && id >= 0 && (a.query == "" || len(a.selection) != 0) {
			p.Lines = nil
			if b.shelf != nil {
				p.pair("大小", size(d.bytes))
			}
		}
		if id == rootID && b.kind != "folder" && a.query == "" {
			p.add("section", "智能解压")
			if len(d.children) == 1 {
				i := d.children[0]
				p.add("text", path.Base(b.items[i].name))
				if b.items[i].dir {
					p.Note = "保留单层目录"
				} else {
					p.Note = "直接解出文件"
				}
			} else {
				p.add("text", stem(b.file))
				p.Note = "归入同名文件夹"
			}
		}
		a.v.Preview = p
		return
	}
	e := b.items[id]
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(e.name), "."))
	p.Info = strings.ToUpper(shorten(ext, 12)) + "  ·  " + size(e.size)
	delay := 85 * time.Millisecond
	if a.v.Shelf == clipID && b.shelf != nil {
		if rec := b.shelf.records[e.name]; rec != nil && rec.Kind == "文本" {
			delay = 0
			if !rec.Named {
				p.Title = "剪切板文本"
			}
			p.Info = size(e.size)
		}
	}
	if nestedArchive(e.name) && (outlineKind(e.name) == "" || (!b.local && e.size > 32<<20)) {
		p.Kind = "info"
		p.Note = "双击打开压缩包"
		if e.packed >= 0 {
			p.pair("压缩后", size(e.packed))
		}
		a.v.Preview = p
		return
	}
	// Metadata-only selections do not compete for a reader. Keep the
	// current thumbnail queue alive while clicking and extending a range.
	a.stopTiles()
	p.Kind = "loading"
	a.v.Preview = p
	opts := a.cfg
	drawPages := a.drawPages
	ctx, cancel := context.WithCancel(opts.TempRoot.context(context.Background()))
	a.peek.stop = cancel
	wake := a.wake
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		if !a.worker.acquire(ctx) {
			return
		}
		release := sync.OnceFunc(a.worker.Unlock)
		defer release()
		if ctx.Err() != nil {
			return
		}
		data := &previewData{preview: p, ext: ext, options: opts, drawPages: drawPages}
		err := data.loadContent(ctx, b, id, release)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			data.Kind = "info"
			data.Note = err.Error()
			if errors.Is(err, zip.ErrChecksum) && b.recoverableVideo(id) {
				data.Note = "视频校验失败，双击可尝试用默认播放器打开"
			}
			if nestedArchive(e.name) {
				data.Note = "双击打开压缩包"
			}
			if (b.local || b.sources) && oneOf(ext, "exe dll msi") {
				data.Note = ""
				data.add("section", "详细信息")
				data.pair("类型", strings.ToUpper(ext))
				data.pair("大小", size(e.size))
				if !b.sources {
					data.pair("文件位置", b.file)
				}
				if data.Modified != "" {
					data.pair("修改时间", data.Modified)
				}
			}
		}
		select {
		case a.update <- func() {
			if ctx.Err() != nil || p.Serial != a.peek.serial {
				return
			}
			if data.failedModule != nil {
				a.pauseModule(data)
				data.Note = "插件异常，已暂停此插件"
			}
			a.peek.data = data
			a.v.Preview = data.preview
		}:
			if wake != nil {
				wake()
			}
		case <-ctx.Done():
		}
	}()
}

var mediaTypes = map[string]string{
	"mp3": "audio/mpeg", "wav": "audio/wav", "aac": "audio/aac", "ogg": "audio/ogg", "oga": "audio/ogg", "m4a": "audio/mp4", "wma": "audio/x-ms-wma", "flac": "audio/flac", "opus": "audio/ogg", "aiff": "audio/aiff",
	"mp4": "video/mp4", "m4v": "video/mp4", "webm": "video/webm", "mkv": "video/x-matroska", "mov": "video/quicktime", "avi": "video/x-msvideo", "wmv": "video/x-ms-wmv", "mpg": "video/mpeg", "mpeg": "video/mpeg", "ogv": "video/ogg",
}

func oneOf(v, set string) bool { return v != "" && strings.Contains(" "+set+" ", " "+v+" ") }
func (d *previewData) load(ctx context.Context, b *book, id int) error {
	return d.loadContent(ctx, b, id, nil)
}

// Avoid holding the archive reader lock during conversion or plugin execution.
// At most two detached renderers can be unwinding after rapid navigation.
var renderSlots = make(chan struct{}, 2)

func (d *previewData) loadContent(ctx context.Context, b *book, id int, release func()) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("无法读取该文件的预览")
		}
	}()
	e := b.items[id]
	ext := d.ext
	d.Kind = "content"
	if e.picture {
		raw, x := b.pictureBytes(ctx, id)
		if x != nil {
			return x
		}
		if release != nil {
			// Decoding now owns all input bytes. A slow decoder should not
			// block a folder change, a save, or reading the next selection.
			release()
			select {
			case renderSlots <- struct{}{}:
				defer func() { <-renderSlots }()
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if ext == "gif" && e.size <= 16<<20 {
			if g := buildAnimation(ctx, raw); g != nil && len(g.frames) > 0 {
				d.animation = g
				d.Animated = true
				for _, end := range g.ends {
					d.FrameEnds = append(d.FrameEnds, end.Milliseconds())
				}
				d.frame = g.frames[0]
				d.Kind = "image"
				d.Info = fmt.Sprintf("GIF · %d 帧 · %s", len(g.frames), size(e.size))
				return nil
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if isVector(e.name) {
			f, err := vectorFrame(ctx, raw, false)
			if err != nil {
				return err
			}
			d.Info = strings.ToUpper(ext) + "   ·   " + size(e.size)
			d.frame = f
		} else {
			im, err := decodePhoto(raw)
			if err != nil {
				return err
			}
			if err = ctx.Err(); err != nil {
				return err
			}
			d.Info = fmt.Sprintf("%d × %d   ·   %s", im.Bounds().Dx(), im.Bounds().Dy(), size(e.size))
			d.frame = takeDecodedPreview(im)
		}
		d.Kind = "image"
		return nil
	}
	outline := outlineKind(e.name)
	if (b.local || b.sources) && outline != "" && (e.open != nil || e.disk) {
		src, x := b.openMember(e)
		if x != nil {
			return x
		}
		defer src.Close()
		if r, ok := src.(io.ReaderAt); ok {
			return d.archiveDirectory(ctx, r, e.size, outline)
		}
	}
	slot, module := d.options.moduleFor(ext)
	if module != nil && e.size > plugins.MaxInput {
		d.Partial = true
	}
	engineering := oneOf(ext, graphics.EngineeringExtensions)
	cad := oneOf(ext, cadFormats)
	blockedDrawing := cad && !d.options.mayPreview(kicadID) || engineering && !cad && !d.options.mayPreview(drawingID)
	office := oneOf(ext, "vsdx vsdm docx docm dotx pptx pptm ppsx potx xlsx xlsm xltx xltm xlsb odt ods odp epub")
	legacy := oneOf(ext, "doc ppt pps xls vsd")
	var disabled error
	if blockedDrawing {
		disabled = errors.New("工程图预览已关闭")
	} else if (office && ext != "epub" || legacy) && !d.options.mayPreview(officeID) {
		disabled = errors.New("Office 文档预览已关闭")
	}
	if disabled != nil && module == nil {
		return disabled
	}
	limit := int64(256 << 10)
	d.mime = mediaTypes[ext]
	if outline == "" && !d.options.DisableSystemPreview && d.mime == "" && !webDocument(e.name) &&
		!oneOf(ext, "zip cbz jar apk pdf txt md markdown xml json csv tsv") &&
		module == nil && !oneOf(ext, "xlsx xlsm xltx xltm xlsb docx docm dotx xls") {
		d.provider, d.localFile = previewProvider(b, e, ext)
	}
	switch {
	case webDocument(e.name):
		limit = 256 << 10
	case d.mime != "":
		limit = 96 << 20
	case module != nil && (disabled != nil || e.size > 32<<20 || !(office || legacy || engineering)):
		limit = plugins.MaxInput
	case office || legacy || engineering || ext == "pdf" || outline != "":
		limit = 32 << 20
	case d.provider != "" || (!d.options.DisableSystemPreview && e.size <= 32<<20 && hasThumbnail(ext)):
		limit = 32 << 20
	case oneOf(ext, "exe dll so bin dat 7z rar gz xz zst iso"):
		return errors.New("二进制文件 · 仅显示属性")
	}
	if e.size > limit && limit > 256<<10 {
		return fmt.Errorf("此类预览上限 %s", size(limit))
	}
	var raw []byte
	cut := errors.New("preview prefix")
	err = b.each(ctx, map[int]bool{id: true}, func(_ int, _ entry, r io.Reader) error {
		var x error
		if e.size <= limit {
			raw, x = readSized(ctx, r, e.size)
		} else {
			raw, x = readSized(ctx, io.LimitReader(r, limit), limit)
		}
		if x != nil {
			return x
		}
		if int64(len(raw)) != min(e.size, limit) {
			return io.ErrUnexpectedEOF
		}
		if e.size > limit {
			return cut
		}
		return errFrameDone
	})
	if err == cut {
		d.Note = "仅预览开头内容"
	} else if err != errFrameDone {
		if err == nil {
			return io.ErrUnexpectedEOF
		}
		return err
	}
	if len(raw) == 0 {
		return errors.New("空文件")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if d.provider != "" && !b.local && err != cut {
		d.input = raw
	}
	if release != nil {
		release()
		select {
		case renderSlots <- struct{}{}:
			defer func() { <-renderSlots }()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if module != nil {
		if ctx.Err() == nil && module.mayRender(slot) && d.renderModule(ctx, module, raw) {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	if disabled != nil {
		return disabled
	}
	// A plug-in may decline a prefix. Do not pass an incomplete document
	// to a converter, or copy just its first bytes to a local application.
	if err == cut && (office || legacy || engineering) {
		return fmt.Errorf("此类预览上限 %s", size(32<<20))
	}
	switch {
	case webDocument(e.name):
		d.webSummary(raw)
	case d.mime != "":
		d.Kind = strings.Split(d.mime, "/")[0]
		d.media = raw
	case ext == "pdf":
		if d.pdfPages(ctx, raw) {
			return nil
		}
		txt, x := convertPDF(ctx, raw, "pdftotext", "-f", "1", "-l", "4", "-enc", "UTF-8", "-", "-")
		if x != nil {
			return errors.New("PDF 预览需要 Poppler")
		}
		d.plain(string(txt), false)
		d.Note = "PDF  ·  前 4 页文字"
	case engineering || office || legacy:
		if d.convertDocument(ctx, raw) {
			d.provider, d.input, d.localFile = "", nil, ""
			name := "LibreOffice"
			if cad {
				name = "KiCad CLI"
			}
			d.Info += "  ·  " + name
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if engineering {
			if d.officePages(ctx, raw) {
				d.provider, d.input, d.localFile = "", nil, ""
				if cad {
					d.Info += "  ·  KiCad"
				}
				return nil
			}
			if d.systemThumbnail(ctx, raw) {
				return nil
			}
			return errors.New("请用默认应用打开")
		}
		if ext == "xls" {
			d.provider, d.input, d.localFile = "", nil, ""
			if d.officePages(ctx, raw) {
				return nil
			}
			return errors.New("无法读取旧版工作簿，请启用 LibreOffice 转换或另存为 XLSX")
		}
		if (legacy || ext == "vsdx" || ext == "vsdm") && d.systemThumbnail(ctx, raw) {
			return nil
		}
		if office {
			// Keep the workbook in the preview worker. A Shell handler can
			// involve launching Excel, and extracting the text first used to
			// inflate every member twice before the first page appeared.
			if ext == "xlsb" {
				return errors.New("请启用 LibreOffice 转换或另存为 XLSX")
			}
			if oneOf(ext, "xlsx xlsm xltx xltm docx docm dotx") {
				d.provider, d.input, d.localFile = "", nil, ""
				if d.officePages(ctx, raw) {
					return nil
				}
				return errors.New("无法读取文档，可能已加密或格式不受支持。请用默认应用打开")
			}
			textErr := d.document(raw)
			if d.officePages(ctx, raw) || (!oneOf(ext, "vsdx vsdm") && d.systemThumbnail(ctx, raw)) {
				return nil
			}
			return textErr
		}
		return d.legacyDocument(raw)
	case outline != "":
		return d.archiveDirectory(ctx, bytes.NewReader(raw), int64(len(raw)), outline)
	default:
		if err != cut && !oneOf(ext, "txt md markdown mdx csv tsv json xml yaml yml toml ini log conf rst tex srt ass go rs java c cpp cc h hpp py js css html") && d.systemThumbnail(ctx, raw) {
			return nil
		}
		if err == cut && !utf8.Valid(raw) {
			// A UTF-8 prefix may end in the middle of a character. Do
			// not decode the entire prefix as a different encoding.
			for i := 1; i < utf8.UTFMax && i < len(raw); i++ {
				if !utf8.FullRune(raw[len(raw)-i:]) && utf8.Valid(raw[:len(raw)-i]) {
					raw = raw[:len(raw)-i]
					break
				}
			}
		}
		txt, ok := decodeText(raw)
		if !ok {
			return errors.New("二进制文件 · 仅显示属性")
		}
		switch ext {
		case "csv", "tsv":
			r := csv.NewReader(strings.NewReader(txt))
			r.FieldsPerRecord = -1
			r.LazyQuotes = true
			if ext == "tsv" {
				r.Comma = '\t'
			}
			for i := 0; i < maxLines; i++ {
				cells, x := r.Read()
				if x != nil {
					break
				}
				d.table(cells, i == 0)
			}
		case "json", "geojson", "ipynb":
			var buf bytes.Buffer
			if json.Indent(&buf, bytes.TrimSpace([]byte(txt)), "", "  ") == nil {
				txt = buf.String()
			}
			d.plain(txt, false)
		default:
			markdown := oneOf(ext, "md markdown mdx")
			note := d.Note
			d.plain(txt, markdown)
			if !markdown && txt != "" {
				// Use the decoded source, not the whitespace-normalized line
				// summary. The preview never needs the whole of a large file.
				const bound = 256 << 10
				d.Note = note
				d.Partial = err == cut || len(txt) > bound
				if len(txt) > bound {
					txt = txt[:bound]
				}
				if d.Partial {
					for len(txt) > 0 {
						if _, n := utf8.DecodeLastRuneInString(txt); n != 1 || txt[len(txt)-1] < utf8.RuneSelf {
							break
						}
						txt = txt[:len(txt)-1]
					}
					d.Note = "仅预览开头内容"
				}
				d.Plain = txt
				d.Selectable = txt != "" && !strings.ContainsRune(txt, 0)
			}
		}
	}
	return nil
}
func decodeText(raw []byte) (string, bool) {
	if bytes.HasPrefix(raw, []byte{0xff, 0xfe}) || bytes.HasPrefix(raw, []byte{0xfe, 0xff}) {
		s, e := unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM).NewDecoder().Bytes(raw)
		return string(s), e == nil
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		return "", false
	}
	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	if !utf8.Valid(raw) {
		b, x := simplifiedchinese.GB18030.NewDecoder().Bytes(raw)
		if x != nil || bytes.Count(b, []byte("�")) > len(b)/20+1 {
			return "", false
		}
		raw = b
	}
	return string(raw), true
}
func (p *preview) plain(txt string, md bool) {
	code := false
	table := false
	for _, l := range strings.Split(strings.ReplaceAll(txt, "\r\n", "\n"), "\n") {
		if len(p.Lines) >= maxLines {
			p.Note = "预览已截取"
			break
		}
		k := "text"
		if md {
			l = strings.TrimSpace(l)
			if strings.HasPrefix(l, strings.Repeat(string(rune(96)), 3)) || strings.HasPrefix(l, "~~~") {
				code = !code
				continue
			}
			if code {
				k = "mono"
			} else {
				if strings.HasPrefix(l, "|") {
					if strings.Trim(l, " |:-") == "" {
						continue
					}
					cells := strings.Split(strings.TrimSuffix(strings.TrimPrefix(l, "|"), "|"), "|")
					for i := range cells {
						cells[i] = strings.TrimSpace(cells[i])
					}
					p.table(cells, !table)
					table = true
					continue
				}
				table = false
				if strings.HasPrefix(l, "#") {
					k = "section"
					l = strings.TrimSpace(strings.TrimLeft(l, "#"))
				}
				if strings.HasPrefix(l, "- ") || strings.HasPrefix(l, "* ") {
					l = "• " + l[2:]
				}
				if strings.HasPrefix(l, "> ") {
					k = "quote"
					l = l[2:]
				}
				l = strings.ReplaceAll(l, "**", "")
			}
		}
		p.add(k, strings.ReplaceAll(l, "\t", "  "))
	}
}

const previewEdge = 2048

// Only use these consuming helpers when the decoder handed us exclusive
// ownership. Shared GIF canvases and document pages still use previewImage.
func takeDecodedPreview(src image.Image) *frame {
	if max(src.Bounds().Dx(), src.Bounds().Dy()) > previewEdge {
		return previewImage(src)
	}
	return takeDecodedFrame(src)
}

func takeDecodedFrame(src image.Image) *frame {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	switch im := src.(type) {
	case *image.RGBA:
		if im.Stride == 4*w && len(im.Pix) == 4*w*h {
			return displayFrame(im)
		}
	case *image.NRGBA:
		if im.Stride == 4*w && len(im.Pix) == 4*w*h {
			// Use the same premultiplication and rounding as image/draw.Src.
			// Convert the channel order in the same pass on Windows.
			for i := 0; i < len(im.Pix); i += 4 {
				p := im.Pix[i : i+4 : i+4]
				if p[3] != 255 {
					a := uint32(p[3]) * 0x101
					p[0] = byte(uint32(p[0]) * a / 255 >> 8)
					p[1] = byte(uint32(p[1]) * a / 255 >> 8)
					p[2] = byte(uint32(p[2]) * a / 255 >> 8)
				}
				if useBGRA {
					p[0], p[2] = p[2], p[0]
				}
			}
			return &frame{w: w, h: h, pixels: im.Pix}
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return displayFrame(dst)
}

// Downsample directly from the decoder. GIF canvases can change again,
// so a published preview always has its own, bounded backing store.
func previewImage(src image.Image) *frame {
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if edge := max(w, h); edge > previewEdge {
		w, h = max(1, w*previewEdge/edge), max(1, h*previewEdge/edge)
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, bounds, draw.Src, nil)
		return displayFrame(dst)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), src, bounds.Min, draw.Src)
	return displayFrame(dst)
}
func displayFrame(img *image.RGBA) *frame {
	if useBGRA {
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+2] = img.Pix[i+2], img.Pix[i]
		}
	}
	return &frame{w: img.Rect.Dx(), h: img.Rect.Dy(), pixels: img.Pix}
}
func convertPDF(ctx context.Context, raw []byte, tool string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	bin, err := exec.LookPath(tool)
	if err != nil || !filepath.IsAbs(bin) {
		return nil, errors.New("缺少 PDF 组件")
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	hideHelper(cmd)
	cmd.Stdin = bytes.NewReader(raw)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	limit := int64(8 << 20)
	if len(args) > 0 && args[0] == "--preview-render" {
		limit = 17 << 20
	}
	data, err := io.ReadAll(io.LimitReader(out, limit))
	if int64(len(data)) >= limit {
		cancel()
	}
	if x := cmd.Wait(); x != nil {
		return nil, x
	}
	return data, err
}

// Convert a platform-neutral document page to the current surface pixel layout.
func (d *previewData) officePages(ctx context.Context, raw []byte) bool {
	doc := graphics.Open(ctx, d.ext, raw)
	if doc == nil {
		return false
	}
	if doc.Pages == 0 {
		d.frame = previewImage(doc.Image)
		d.Kind = "image"
	} else if !d.usePages(ctx, doc.Pages, func(c context.Context, i int) (*frame, error) {
		if d.drawPages {
			if page, err := doc.PageDrawing(c, i); err == nil {
				data, err := json.Marshal(page)
				if err != nil {
					return nil, err
				}
				return &frame{drawing: data, w: page.Width, h: page.Height}, nil
			}
			if c.Err() != nil {
				return nil, c.Err()
			}
		}
		img, err := doc.Page(c, i)
		if err != nil {
			return nil, err
		}
		return previewImage(img), nil
	}) {
		return false
	}
	if len(doc.SheetNames) > 0 && len(doc.SheetNames) == d.Pages {
		d.source.sheets = doc.SheetNames
		d.SheetName = doc.SheetNames[0]
	}
	d.readingText = doc.ReadingText
	d.Note = doc.Note
	return true
}
