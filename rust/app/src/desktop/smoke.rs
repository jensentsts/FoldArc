//! Headless check of the shipping renderer, not a second mock UI.
//! Every write goes to a newly created directory. No global input injection.
use super::*;
use std::ffi::CStr;
use std::fs;
use std::os::windows::ffi::OsStrExt;
use std::path::Path;
use std::time::{Duration, Instant};

pub(super) fn check(out: &Path) -> Result<()> {
    let normalized = std::path::absolute(out)?;
    let out = normalized.as_path();
    fs::create_dir(out)?;
    let result = verify(out);
    let message = match &result {
        Ok(()) => "ok".to_string(),
        Err(e) => format!("{e}"),
    };
    fs::write(out.join("result.txt"), message)?;
    result
}

fn verify(out: &Path) -> Result<()> {
    drop(picker::Picker::new(false)?);
    drop(picker::Picker::new(true)?);
    let mut app = Window::new(false)?;
    app.profile = out.join("profile");
    app.registry = foldarc::plugins::Registry::load(app.profile.clone());
    unsafe {
        (app.ui.api.window_prepare_rt)(app.ui.win);
    }
    let place = out.join("Sample");
    fs::create_dir(&place)?;
    fs::create_dir(place.join("设计稿"))?;
    fs::write(place.join("Notes.txt"), "FoldArc\n叠卷 · 文件工作台\r\n")?;
    fs::write(
        place.join("图标.png"),
        include_bytes!("../../../../src/ui/assets/foldarc.png"),
    )?;
    if std::env::var_os("FOLDARC_SMOKE_FOCUS_ONLY").is_some() {
        return app.verify_workspace_focus(out, &place);
    }
    // Exercise only isolated fixtures on busy machines. Never start a drive
    // query or invoke a third-party provider in this mode.
    if std::env::var_os("FOLDARC_SMOKE_HISTORY_ONLY").is_some() {
        app.command(Command::new("settings"))?;
        return app.verify_releases(out);
    }
    if std::env::var_os("FOLDARC_SMOKE_MENU_ONLY").is_some() {
        app.command(Command::open(vec![place.clone()]))?;
        app.wait_ready()?;
        for (name, count) in [("folder-menu", 1), ("multi-menu", 3)] {
            if count > 1 {
                app.command(Command::new("all"))?;
                app.wait_ready()?;
            }
            app.ui.paint();
            unsafe {
                (app.ui.api.debug_set_menu_autoclose)(0);
            }
            let (x, y) = app.sample_folder_point()?;
            app.context(x, y)?;
            app.wait_ready()?;
            app.popup_shot(out, name)?;
            unsafe {
                (app.ui.api.menu_close)(app.ui.win);
            }
            if app.view["selected"] != count {
                return Err("菜单改变了选区".into());
            }
        }
        return Ok(());
    }
    if std::env::var_os("FOLDARC_SMOKE_DROP_ONLY").is_some() {
        app.command(Command::open(vec![place.clone()]))?;
        app.wait_ready()?;
        app.ui.paint();
        let target = ole::Registration::register(app.ui.hwnd)?;
        return app.verify_drop_hint(out, &target);
    }
    if std::env::var_os("FOLDARC_SMOKE_LAYOUT_ONLY").is_some() {
        app.verify_chrome(out, &place)?;
        return app.verify_search(out, &place);
    }
    if std::env::var_os("FOLDARC_SMOKE_SEARCH_ONLY").is_some() {
        return app.verify_search(out, &place);
    }
    app.shot(out, "home")?;
    events::verify_icons(&app.ui)?;
    app.click(c"explore", false)?;
    if !app.is("locationGrid") {
        return Err("首页跳转失败".into());
    }
    app.shot(out, "computer-first")?;
    if let Some(drive) = app.view["drives"].get(0).cloned() {
        app.command(Command::new("pickDrive"))?;
        if app.view["previewTitle"] != drive["title"]
            || app.view["fileIcon"] != app.view["drives"][0]["Thumb"]
        {
            return Err("驱动器图标与预览不一致".into());
        }
        app.shot(out, "computer-drive")?;
        // The first frame is already captured. Compare the settled icon
        // state separately, without adding latency to application startup.
        let until = Instant::now() + Duration::from_secs(1);
        while Instant::now() < until
            && app.view["drives"]
                .as_array()
                .is_some_and(|rows| rows.iter().any(|r| r["Thumb"] == "type-pending.png"))
        {
            app.wait_ready()?;
            std::thread::sleep(Duration::from_millis(10));
        }
        app.verify_location_marquee(out)?;
    }
    app.command(Command {
        value: "__foldarc_absent_drive__".into(),
        ..Command::new("liveSearch")
    })?;
    app.wait_ready()?;
    if !app.finder.active || app.finder.pane || app.finder.running {
        return Err("此电脑输入时意外启动了磁盘搜索".into());
    }
    if app.view["count"] != 0 || app.view["drives"].as_array().is_none_or(|d| !d.is_empty()) {
        return Err("驱动器筛选未生效".into());
    }
    app.command(Command::new("search"))?;
    app.wait_ready()?;
    app.command(Command::open(vec![place.clone()]))?;
    app.wait_ready()?;
    if app.view["count"] != 3 {
        return Err("示例目录读取失败".into());
    }
    let start = Instant::now();
    app.shot(out, "directory-first")?;
    while (app.view["rows"][0]["Thumb"].is_null()
        || app.view["rows"][0]["Thumb"] == "type-pending.png")
        && start.elapsed() < Duration::from_secs(2)
    {
        app.wait_ready()?;
        std::thread::sleep(Duration::from_millis(10));
    }
    app.shot(out, "directory")?;
    app.ui.focus(c"query");
    app.ui.set(c"query", &"图标")?;
    app.ui.set(c"query", &"ext:txt,png -图标")?;
    app.search_tick()?;
    app.wait_ready()?;
    if app.view["count"] != 1
        || app.view["rows"][0]["name"] != "Notes.txt"
        || app.view["previewSize"] != format!("{} B", fs::metadata(place.join("Notes.txt"))?.len())
        || app.ui.input(c"query") != "ext:txt,png -图标"
    {
        return Err("组合筛选未保留搜索文字或选错了行".into());
    }
    app.shot(out, "search-combined")?;
    app.command(Command::new("esc"))?;
    app.wait_ready()?;
    if app.view["count"] != 3 || !app.ui.input(c"query").is_empty() {
        return Err("Esc 未能退出搜索".into());
    }
    app.verify_search(out, &place)?;
    app.verify_row_density(out)?;
    app.verify_sidebar(out)?;
    app.verify_tree_pages(out)?;
    app.verify_dpi(out)?;
    app.verify_navigation(&place, out)?;
    app.verify_context(out)?;
    app.verify_picker(out)?;
    app.drag_grip("TreeWidth", 319)?;
    app.drag_grip("SideWidth", 380)?;
    app.ui.paint();
    if app.panel_sizes() != (319, 380) {
        return Err("侧栏拖动宽度没有更新".into());
    }
    app.shot(out, "panels")?;
    app.cfg["TreeWidth"] = serde_json::json!(0);
    app.cfg["SideWidth"] = serde_json::json!(0);
    app.layout()?;
    fs::write(place.join("Another window.txt"), "change")?;
    let limit = Instant::now() + Duration::from_secs(2);
    while !app.watch.as_ref().is_some_and(watch::Watch::changed) {
        if Instant::now() >= limit {
            return Err("未收到目录更改通知".into());
        }
        std::thread::yield_now();
    }
    app.command(Command::new("refresh"))?;
    app.wait_ready()?;
    if app.view["count"] != 4 {
        return Err("跨窗口目录刷新失败".into());
    }
    fs::remove_file(place.join("Another window.txt"))?;
    app.command(Command::new("refresh"))?;
    app.wait_ready()?;
    app.ui.paint();
    let (x, y) = app.sample_folder_point()?;
    if app
        .hit("rows", x, y, false)
        .is_none_or(|v| v["name"] != "设计稿")
    {
        return Err(format!("列表命中失败 ({x}, {y})").into());
    }
    let test_target = ole::Registration::register(app.ui.hwnd)?;
    test_target.verify_transfer()?;
    let _test_data = fileops::data(&[place.join("Notes.txt"), place.join("图标.png")])?;

    unsafe {
        (app.ui.api.debug_click_at)(app.ui.win, x, y);
    }
    app.wait_ready()?;
    if app.view["selected"] != 1 {
        return Err("单击目录失败".into());
    }
    unsafe {
        (app.ui.api.debug_double_click_at)(app.ui.win, x, y);
    }
    app.wait_ready()?;
    if app.view["count"] != 0 {
        return Err("双击目录失败".into());
    }
    app.shot(out, "empty")?;
    app.click(c"parent", true)?;
    if app.view["count"] != 3 {
        return Err("返回上一级失败".into());
    }
    app.verify_feedback(out, &place)?;
    app.verify_columns(out)?;
    app.verify_drop_hint(out, &test_target)?;
    app.verify_file_selection()?;
    app.verify_marquee(out)?;
    app.click(c"all", false)?;
    app.click(c"compress", false)?;
    if !app.is("archive") || !app.is("dirty") {
        return Err("创建草稿失败".into());
    }
    app.shot(out, "draft")?;
    app.click(c"readOnly", false)?;
    if app.dialog.is_none() {
        return Err("脏草稿没有锁定确认".into());
    }
    app.shot(out, "lock-choice")?;
    app.click(c"altChoice", false)?;
    if !app.is("locked") || !app.is("dirty") {
        return Err("仅锁定未保留草稿".into());
    }
    app.click(c"readOnly", false)?;
    app.click(c"newItem", false)?;
    app.command(Command::new("esc"))?;
    let draft = app.view["tab"].as_u64().unwrap() as usize;
    app.click(c"volume", false)?;
    app.click(c"vol1", false)?;
    app.click(c"zipSpan", false)?;
    app.shot(out, "zip-volume-options")?;
    app.click(c"applyVolume", false)?;
    if app.volume != 10 << 20 || !app.spanned || !app.panel.is_empty() {
        return Err("传统 ZIP 分卷选项未生效".into());
    }
    app.ui.set(c"destination", &"交付.zip")?;
    app.ui.set(c"secret", &"form-one")?;
    app.command(Command::new("new"))?;
    app.wait_ready()?;
    if !app.ui.input(c"secret").is_empty() || app.volume != 0 || app.spanned {
        return Err("其他草稿继承了密码".into());
    }
    app.command(Command {
        value: "图册".into(),
        ..Command::new("renameRoot")
    })?;
    app.wait_ready()?;
    if app.get("rootName") != "图册.zip" {
        return Err("草稿命名失败".into());
    }
    app.dispatch(Command {
        id: app.view["tab"].as_u64().unwrap() as usize,
        confirmed: true,
        ..Command::new("close")
    })?;
    app.wait_ready()?;
    if app.view["tab"] != draft
        || app.volume != 10 << 20
        || !app.spanned
        || app.ui.input(c"secret") != "form-one"
        || app.ui.input(c"destination") != "交付.zip"
    {
        return Err("草稿设置未恢复".into());
    }
    app.set_volume(0)?;
    app.ui.set(c"secret", &"")?;
    let target = out.join("Sample.zip");
    app.dispatch(Command {
        paths: vec![target.clone()],
        ..Command::new("save")
    })?;
    app.wait_ready()?;
    app.click(c"verify", false)?;
    app.shot(out, "archive")?;
    if app.get("status") != "校验通过" {
        return Err("测试压缩包失败".into());
    }
    app.preference(5, "column")?;
    app.shot(out, "savings")?;
    app.preference(5, "column")?;
    app.click(c"readOnly", false)?;
    if app.is("locked") {
        return Err("只读开关无效".into());
    }
    app.click(c"readOnly", false)?;
    app.command(Command::new("settings"))?;
    app.shot(out, "settings")?;
    app.verify_motion(out)?;
    app.verify_releases(out)?;
    app.verify_cache(out)?;
    app.click(c"tab7", false)?;
    app.shot(out, "delete-options")?;
    app.click(c"tab1", false)?;
    app.shot(out, "explorer-options")?;
    app.show_progress("updateMenu")?;
    app.update_progress(Some(43))?;
    app.capture_feedback(out, "explorer-progress")?;
    let fill = app.bounds(c"taskFill");
    if (fill.l - 8.).abs() > 1.
        || ((fill.r - fill.l) - (app.width as f32 - 16.) * 0.43).abs() > 2.
        || fill.b < app.height as f32 - 5.
    {
        return Err(format!("底部进度位置异常 {fill:?}").into());
    }
    app.busy = false;
    app.ui.set(c"busy", &false)?;
    // Exercise the registered state without writing to the user's registry.
    app.explorer_rows(true, "已注册", true)?;
    app.extension_rows("已注册", "已注册")?;
    app.shot(out, "explorer-registered")?;
    for (label, action) in [
        (c"associationState", c"defaults"),
        (c"modernState", c"modernOn"),
        (c"classicState", c"classicOn"),
        (c"zipState", c"zipOn"),
    ] {
        let state = app.bounds(label);
        let button = app.bounds(action);
        if state.r <= state.l
            || state.l < 0.
            || state.r > button.l
            || state.t < button.t
            || state.b > button.b
        {
            return Err(format!("注册状态未对齐对应操作 {label:?} {state:?}").into());
        }
    }
    app.explorer_status()?;
    app.click(c"tab0", false)?;
    app.click(c"lang1", false)?;
    app.shot(out, "english")?;
    app.click(c"lang2", false)?;
    app.shot(out, "japanese")?;
    app.click(c"lang0", false)?;
    app.click(c"tab2", false)?;
    app.shot(out, "images")?;
    for (id, field) in [
        (c"internalViewer", "InternalViewer"),
        (c"loopPics", "Loop"),
        (c"prefetch", "Prefetch"),
    ] {
        let original = app.cfg[field].clone();
        app.click(id, false)?;
        if app.cfg[field] == original {
            return Err(format!("看图开关 {field} 未响应").into());
        }
        app.click(id, false)?;
        if app.cfg[field] != original {
            return Err(format!("看图开关 {field} 未还原").into());
        }
    }
    app.click(c"tab4", false)?;
    app.shot(out, "preview-settings")?;
    let scale = || unsafe { (app.ui.api.gh_img_view_get_zoom)(app.ui.find(c"demoCanvas")) };
    let start = scale();
    app.click(c"demoLarger", false)?;
    if unsafe { (app.ui.api.gh_img_view_get_zoom)(app.ui.find(c"demoCanvas")) } <= start {
        return Err("缩放示例没有生效".into());
    }
    app.click(c"demoReset", false)?;
    app.verify_mouse_zoom(out)?;
    app.registry.add(include_bytes!(
        "../../../../docs/examples/hex-preview.faplug"
    ))?;
    app.registry.add(include_bytes!(
        "../../../../docs/examples/review-shelf.json"
    ))?;
    app.registry.enable("review-desk", true)?;
    app.registry.enable("hex-preview", true)?;
    let p = app.registry.renderer("test.bin").ok_or("插件未匹配")?;
    if !matches!(host::render(&p,vec![0,255],&Cancel::default())?,Some(Content::Text(s)) if s.to_lowercase().contains("ff"))
    {
        return Err("外部预览插件返回值错误".into());
    }
    app.click(c"tab5", false)?;
    app.shot(out, "plugins")?;
    app.verify_plugin_details(out)?;
    app.click(c"p2settings", false)?;
    app.shot(out, "station-options")?;
    app.verify_import(out)?;
    app.click(c"Storage1", false)?;
    if app.cfg["Storage"] != 1 {
        return Err("插件存放方式未保存".into());
    }

    app.click(c"pluginBack", false)?;
    app.click(c"settingsBack", false)?;
    app.click(c"closeTab", false)?;
    if !app.is("desk") {
        return Err("空工作台状态异常".into());
    }
    app.dropped(vec![target])?;
    app.wait_ready()?;
    if !app.is("archive") || !app.is("locked") {
        return Err("拖入压缩包失败".into());
    }
    app.click(c"station", false)?;
    app.command(Command {
        value: "station".into(),
        ..Command::new("shelf")
    })?;
    app.wait_ready()?;
    if !app.is("ShelfTop")
        || app.view["count"] != 2
        || !app.view["rows"].as_array().is_some_and(|rows| {
            ["交接单.txt", "Sample.zip"].iter().all(|name| {
                rows.iter()
                    .any(|r| r["name"].as_str().is_some_and(|s| s.contains(name)))
            })
        })
    {
        return Err(format!("导入后应同时保留旧记录和新增压缩包 {:?}", app.view["rows"]).into());
    }
    app.shot(out, "station")?;
    app.command(Command::new("all"))?;
    app.wait_ready()?;
    app.command(Command::new("deleteLocal"))?;
    app.shot(out, "station-remove")?;
    app.click(c"cancelChoice", false)?;
    if app.view["count"] != 2 || app.dialog.is_some() {
        return Err("取消移除记录失败".into());
    }
    app.command(Command {
        paths: vec![place.join("Notes.txt")],
        ..Command::new("new")
    })?;
    app.wait_ready()?;
    app.dispatch(Command {
        paths: vec![out.join("locked.zip")],
        password: "sample".into(),
        ..Command::new("save")
    })?;
    app.wait_ready()?;
    if !app.is("encrypted") {
        return Err("加密标志未设置".into());
    }
    app.click(c"enterKey", false)?;
    app.shot(out, "password")?;
    app.ui.set(c"keyText", &"sample")?;
    app.edit_popup(c"keyInput", false, 6107, Some((out, "secret-menu")))?;
    app.ui.set(c"keyText", &"")?;
    app.click(c"cancelKey", false)?;
    app.click(c"enterKey", false)?;
    app.ui.set(c"keyText", &"wrong")?;
    app.click(c"acceptKey", false)?;
    if app.challenge.is_none() {
        return Err("密码错误未保持窗口".into());
    }
    app.ui.set(c"keyText", &"sample")?;
    app.click(c"acceptKey", false)?;
    if app.challenge.is_some() || app.get("status") != "已验证密码" {
        return Err("密码重试失败".into());
    }
    let sketch = out.join("图纸");
    fs::create_dir(&sketch)?;
    fs::write(
        sketch.join("平面图.dxf"),
        "0\nCIRCLE\n10\n30\n20\n30\n40\n15\n0\nLINE\n10\n10\n20\n10\n11\n50\n21\n50\n0\nEOF\n",
    )?;
    app.command(Command::open(vec![sketch]))?;
    app.wait_ready()?;
    let id = app.view["rows"][0]["id"].as_u64().ok_or("无法查找图纸")? as usize;
    app.command(Command {
        id,
        ..Command::new("select")
    })?;
    app.wait_ready()?;
    let start = Instant::now();
    while !app.has_image {
        app.wait_ready()?;
        if start.elapsed() > Duration::from_secs(4) {
            return Err("工程图插件没有返回图像".into());
        }
        std::thread::sleep(Duration::from_millis(5));
    }
    app.shot(out, "engineering")?;
    app.enter_settings(4)?;
    app.shot(out, "preview-all-plugins")?;
    app.click_rebuilt_toggle(c"previewOptions", c"optionToggle-engineering")?;
    if providers::select("board.dxf", &app.cfg).is_some()
        || !providers::ITEMS[2].enabled(&app.cfg)
        || providers::select("board.dxf", &foldarc::preferences::read(&app.profile)).is_some()
    {
        return Err("关闭工程图预览影响了插件授权或未保存".into());
    }
    app.click_rebuilt_toggle(c"previewOptions", c"optionToggle-engineering")?;
    if providers::select("board.dxf", &app.cfg).is_none() {
        return Err("无法从原位恢复工程图预览".into());
    }
    app.click(c"tab5", false)?;
    app.click_rebuilt_toggle(c"pluginsScroll", c"previewToggle-kicad")?;
    app.shot(out, "disabled-kicad")?;
    if providers::ITEMS[1].enabled(&app.cfg) {
        return Err(format!(
            "KiCad 未停用，设置项 {:?}，页 {}",
            app.bounds(c"previewToggle-kicad"),
            app.section
        )
        .into());
    }
    app.click(c"tab4", false)?;
    app.shot(out, "preview-without-kicad")?;
    let stale = app.ui.find(c"optionToggle-kicad");
    if stale != 0 && unsafe { (app.ui.api.debug_widget_is_visible)(stale) } != 0 {
        return Err("已关闭的 KiCad 仍占用文件预览设置".into());
    }
    for op in ["pluginToggle", "previewOption"] {
        app.command(Command {
            value: "kicad".into(),
            id: 1,
            ..Command::new(op)
        })?;
    }
    if providers::ITEMS[1].enabled(&app.cfg)
        || providers::select("board.kicad_pcb", &app.cfg).is_some()
    {
        return Err("过期的开关事件重新启用了 KiCad".into());
    }
    app.click(c"previewPlugins", false)?;
    app.click_rebuilt_toggle(c"pluginsScroll", c"previewToggle-kicad")?;
    app.click(c"tab4", false)?;
    app.click(c"optionToggle-kicad", false)?;
    if !providers::ITEMS[1].enabled(&app.cfg)
        || providers::select("board.kicad_pcb", &app.cfg).is_some()
    {
        return Err("预览开关没有独立控制 KiCad 渲染".into());
    }
    app.shot(out, "preview-kicad-muted")?;
    app.click(c"tab5", false)?;
    app.click_rebuilt_toggle(c"pluginsScroll", c"previewToggle-kicad")?;
    app.click_rebuilt_toggle(c"pluginsScroll", c"previewToggle-kicad")?;
    app.shot(out, "plugin-kicad-muted")?;
    app.click_in(c"pluginsScroll", c"mutedPreview-kicad")?;
    if app.section != 4 || providers::select("board.kicad_pcb", &app.cfg).is_some() {
        return Err("重新启用时丢失了原来的预览偏好".into());
    }
    app.click(c"optionToggle-kicad", false)?;
    if providers::select("board.kicad_pcb", &app.cfg).is_none() {
        return Err("KiCad 重新启用后设置没有恢复".into());
    }
    // Reproduce the case where a toggle under the pointer is replaced
    // before the next mouse move. Exercise details as well as the shortcut.
    for (option, details, toggle, shortcut) in [
        (
            c"optionToggle-documents",
            c"previewSettings-documents",
            c"detailToggle-documents",
            c"mutedPreview-documents",
        ),
        (
            c"optionToggle-kicad",
            c"previewSettings-kicad",
            c"detailToggle-kicad",
            c"mutedPreview-kicad",
        ),
        (
            c"optionToggle-engineering",
            c"previewSettings-engineering",
            c"detailToggle-engineering",
            c"mutedPreview-engineering",
        ),
    ] {
        app.click_rebuilt_toggle(c"previewOptions", option)?;
        app.click(c"tab5", false)?;
        app.click_in(c"pluginsScroll", details)?;
        app.click_rebuilt_toggle(c"pluginPage", toggle)?;
        app.click_rebuilt_toggle(c"pluginPage", toggle)?;
        app.click_in(c"pluginPage", c"pluginBack")?;
        app.click_in(c"pluginsScroll", shortcut)?;
        app.click_rebuilt_toggle(c"previewOptions", option)?;
    }
    app.verify_preview_registration(out)?;
    app.click(c"settingsBack", false)?;
    app.verify_gallery(out)?;
    app.verify_markdown(out)?;
    app.verify_pdf_pages(out)?;
    app.verify_outline(out)?;
    app.verify_media(out)?;
    app.verify_virtual_list(out)?;
    app.verify_roots(out)?;
    app.verify_preview_head(out)?;
    let request = launch_request(vec!["--pack".into(), place.clone().into_os_string()])
        .ok_or("右键压缩入口无响应")?;
    app.command(request)?;
    app.wait_ready()?;
    if !app.is("archive") || !app.is("dirty") || app.view["count"] != 1 {
        return Err("右键压缩没有产生草稿".into());
    }
    app.shot(out, "explorer-pack")?;
    app.verify_editor_review(out)?;
    app.verify_batch_review(out)?;
    if let Some(source) = std::env::var_os("FOLDARC_VERIFY_OFFICE") {
        app.verify_office_samples(out, Path::new(&source))?;
    }
    app.ui.check()
}

impl Window {
    fn verify_pdf_pages(&mut self, out: &Path) -> Result<()> {
        let dir = out.join("pdf-sample");
        fs::create_dir(&dir)?;
        fs::write(dir.join("两页.pdf"), worker::test_pdf())?;
        self.command(Command::open(vec![dir]))?;
        self.wait_ready()?;
        let id = self.view["rows"][0]["id"]
            .as_u64()
            .ok_or("PDF 样本不可见")? as usize;
        self.command(Command {
            id,
            ..Command::new("select")
        })?;
        let wait_page = |w: &mut Window, n| -> Result<()> {
            let until = Instant::now() + Duration::from_secs(10);
            loop {
                w.wait_ready()?;
                if w.has_image
                    && w.pdf
                        .as_ref()
                        .is_some_and(|p| p.page == n && p.pages == 2 && !p.turning)
                {
                    return Ok(());
                }
                if Instant::now() >= until {
                    return Err(format!("PDF 第 {n} 页加载失败").into());
                }
                std::thread::sleep(Duration::from_millis(10));
            }
        };
        wait_page(self, 1)?;
        self.shot(out, "pdf-first")?;
        self.click(c"nextPreviewPage", false)?;
        wait_page(self, 2)?;
        self.shot(out, "pdf-last")?;
        self.click(c"prevPreviewPage", false)?;
        wait_page(self, 1)?;
        self.command(Command {
            value: "2".into(),
            ..Command::new("jumpPreview")
        })?;
        wait_page(self, 2)?;
        self.command(Command {
            value: "3".into(),
            ..Command::new("jumpPreview")
        })?;
        if self.pdf.as_ref().is_none_or(|p| p.page != 2 || p.turning) {
            return Err("PDF 越界跳转".into());
        }
        let dir = out.join("工作表");
        fs::create_dir(&dir)?;
        let mut book = zip::ZipWriter::new(fs::File::create(dir.join("年度计划.xlsx"))?);
        use std::io::Write;
        let options = zip::write::SimpleFileOptions::default();
        book.start_file("[Content_Types].xml", options)?;
        book.write_all(br#"<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
            <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
            <Default Extension="xml" ContentType="application/xml"/>
            <Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>
            <Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>
            <Override PartName="/xl/worksheets/sheet2.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>
        </Types>"#)?;
        book.start_file("_rels/.rels", options)?;
        book.write_all(br#"<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
            <Relationship Id="book" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>
        </Relationships>"#)?;
        book.start_file("xl/workbook.xml", options)?;
        book.write_all(r#"<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
            <sheets><sheet name="预算" sheetId="1" r:id="r1"/><sheet name="交付清单" sheetId="2" r:id="r2"/></sheets>
        </workbook>"#.as_bytes())?;
        book.start_file("xl/_rels/workbook.xml.rels", options)?;
        book.write_all(br#"<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
            <Relationship Id="r1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>
            <Relationship Id="r2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="/xl/worksheets/sheet2.xml"/>
        </Relationships>"#)?;
        for n in 1..=2 {
            book.start_file(
                format!("xl/worksheets/sheet{n}.xml"),
                zip::write::SimpleFileOptions::default(),
            )?;
            write!(
                book,
                r#"<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>项目</t></is></c><c r="B1" t="inlineStr"><is><t>第 {n} 季度</t></is></c></row>"#
            )?;
            for row in 2..12 {
                write!(
                    book,
                    r#"<row r="{row}"><c r="A{row}" t="inlineStr"><is><t>阶段 {row}</t></is></c><c r="B{row}"><v>{}</v></c></row>"#,
                    row * 100 * n
                )?;
            }
            book.write_all(b"</sheetData></worksheet>")?;
        }
        // A document with an embedded object exceeds the third-party plugin
        // input limit. The Office guest must still receive the central directory.
        book.start_file(
            "xl/embeddings/sample.bin",
            zip::write::SimpleFileOptions::default()
                .compression_method(zip::CompressionMethod::Stored),
        )?;
        book.write_all(&vec![0u8; 300 * 1024])?;
        drop(book.finish()?);
        let long_name = "超长文件名 - 年度数据对比以及后续的安排计划书 - 评审整理电子表格 2026-12 - 最终修订稿.xlsx";
        fs::copy(dir.join("年度计划.xlsx"), dir.join(long_name))?;
        self.command(Command::open(vec![dir]))?;
        self.wait_ready()?;
        let id = self.view["rows"][0]["id"].as_u64().ok_or("工作表不可见")? as usize;
        self.command(Command {
            id,
            ..Command::new("select")
        })?;
        wait_page(self, 1)?;
        let check_origin = |window: &Window| -> Result<()> {
            let doc = window.pdf.as_ref().ok_or("找不到工作表")?;
            let canvas = window.ui.find(c"picture");
            let r = window.bounds(c"picture");
            let mut x = 0.;
            let mut y = 0.;
            let z = unsafe {
                (window.ui.api.gh_img_view_get_pan)(canvas, &mut x, &mut y);
                (window.ui.api.gh_img_view_get_zoom)(canvas)
            };
            let left = x + (r.r - r.l - doc.width as f32 * z) / 2.;
            let top = y + (r.b - r.t - doc.height as f32 * z) / 2.;
            if left.abs() > 1. || top.abs() > 1. {
                return Err(format!("工作表原点偏移 {left},{top}").into());
            }
            Ok(())
        };
        check_origin(self)?;
        self.shot(out, "sheet-sidebar")?;
        self.command(Command::new("expandPeek"))?;
        check_origin(self)?;
        let width = self.bounds(c"picture");
        let scaled = unsafe { (self.ui.api.gh_img_view_get_zoom)(self.ui.find(c"picture")) }
            * self.pdf.as_ref().ok_or("未载入工作表")?.width as f32;
        if (scaled - (width.r - width.l)).abs() > 2. {
            return Err(format!("展开后未适应视口 {} / {}", scaled, width.r - width.l).into());
        }
        let title = self.bounds(c"lookName");
        let detail = self.bounds(c"lookDetail");
        let pager = self.bounds(c"previewPager");
        let bar = self.bounds(c"previewBar");
        if title.r <= title.l
            || detail.r <= detail.l
            || title.r >= detail.l
            || (title.t + title.b - detail.t - detail.b).abs() > 3.
            || (title.l + detail.r - bar.l - bar.r).abs() > 4.
            || (width.t - bar.b).abs() > 2.
            || (width.b - pager.t).abs() > 2.
            || pager.b - pager.t < 28.
        {
            return Err("展开预览的名称、详情、正文或底部页码错位".into());
        }
        self.shot(out, "sheet-first")?;
        self.click(c"nextPreviewPage", false)?;
        wait_page(self, 2)?;
        if self.pdf.as_ref().map(|p| p.sheet.as_str()) != Some("交付清单") {
            return Err("页码与工作表名称不同步".into());
        }
        check_origin(self)?;
        self.shot(out, "sheet-next")?;
        if self.pdf.as_ref().is_none_or(|p| p.book.is_none()) {
            return Err("工作表未建立索引".into());
        }
        self.click(c"previousSheet", false)?;
        wait_page(self, 1)?;
        self.click(c"followingSheet", false)?;
        wait_page(self, 2)?;
        self.click(c"findPreview", false)?;
        self.ui.set(c"readQuery", &"阶段")?;
        self.click(c"matchNext", false)?;
        if self.reading.is_none() {
            return Err("表格查找未开启".into());
        }
        self.shot(out, "sheet-find")?;
        self.edit_popup(c"readBody", false, 6107, Some((out, "sheet-copy")))?;
        self.click(c"closeFind", false)?;
        if self.reading.is_some() || self.pdf.as_ref().is_none_or(|p| p.page != 2) {
            return Err("关闭查找后页码丢失".into());
        }
        self.click(c"lookNext", false)?;
        wait_page(self, 1)?;
        let title = self.bounds(c"lookName");
        let detail = self.bounds(c"lookDetail");
        if self.get("name") != long_name
            || self.pdf.as_ref().map(|p| p.sheet.as_str()) != Some("预算")
            || title.l <= self.bounds(c"lookNext").r
            || title.r >= detail.l
            || detail.r >= self.bounds(c"itemProperties").l
            || (title.t + title.b - detail.t - detail.b).abs() > 3.
        {
            return Err("切换文档时表名未重置或长标题与按钮重叠".into());
        }
        check_origin(self)?;
        self.shot(out, "sheet-long-title")?;
        self.command(Command::new("collapsePeek"))?;
        check_origin(self)?;
        let xlsx = fs::read(out.join("工作表/年度计划.xlsx"))?;
        let archive = out.join("项目资料.zip");
        let mut outer = zip::ZipWriter::new(fs::File::create(&archive)?);
        outer.start_file("混合大小写.XLSX", options)?;
        outer.write_all(&xlsx)?;
        drop(outer.finish()?);
        self.command(Command::open(vec![archive]))?;
        self.wait_ready()?;
        let id = self.view["rows"][0]["id"]
            .as_u64()
            .ok_or("压缩包内的工作簿不可见")? as usize;
        self.command(Command {
            id,
            ..Command::new("select")
        })?;
        wait_page(self, 1)?;
        if self
            .pdf
            .as_ref()
            .is_none_or(|p| p.sheet != "预算" || p.book.is_none())
        {
            return Err("压缩包内工作表预览错误".into());
        }
        self.shot(out, "sheet-in-archive")?;
        self.click(c"closeTab", false)?;
        self.wait_ready()?;

        let dir = out.join("嵌入对象");
        fs::create_dir(&dir)?;
        let mut doc = zip::ZipWriter::new(fs::File::create(dir.join("项目说明.docx"))?);
        doc.start_file("word/document.xml", options)?;
        doc.write_all(r#"<w:document xmlns:w="urn:word" xmlns:o="urn:office" xmlns:r="urn:rels"><w:body>
        <w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>项目安排</w:t></w:r></w:p>
        <w:p><w:r><w:t>年度预算和交付清单见附表。</w:t></w:r></w:p>
        <w:p><w:r><w:object><o:OLEObject r:id="rId2" ProgID="Excel.Sheet.12"/></w:object></w:r></w:p>
        </w:body></w:document>"#.as_bytes())?;
        doc.start_file("word/_rels/document.xml.rels", options)?;
        doc.write_all(br#"<Relationships><Relationship Id="rId2" Target="embeddings/Book.xlsx"/></Relationships>"#)?;
        doc.start_file("word/embeddings/Book.xlsx", options)?;
        doc.write_all(&xlsx)?;
        drop(doc.finish()?);
        self.command(Command::open(vec![dir]))?;
        self.wait_ready()?;
        let id = self.view["rows"][0]["id"]
            .as_u64()
            .ok_or("嵌入对象样本不可见")? as usize;
        self.command(Command {
            id,
            ..Command::new("select")
        })?;
        let until = Instant::now() + Duration::from_secs(10);
        for i in [1, 2, 3] {
            if i > 1 {
                self.page_step(true, true)?;
            }
            loop {
                self.wait_ready()?;
                if self
                    .pdf
                    .as_ref()
                    .is_some_and(|p| p.page == i && p.pages == 3 && !p.turning)
                {
                    break;
                }
                if Instant::now() >= until {
                    return Err("正文和嵌入表格翻页失败".into());
                }
                std::thread::sleep(Duration::from_millis(10));
            }
            if i == 1 {
                self.shot(out, "word-body")?;
            }
        }
        let text = self
            .pdf
            .as_ref()
            .and_then(|p| p.book.as_ref())
            .ok_or("嵌入工作表未载入")?
            .text();
        if !text.contains("项目安排") || !text.contains("阶段") {
            return Err("文档正文或内嵌工作簿的内容丢失".into());
        }
        self.shot(out, "word-embedded")?;
        self.click(c"closeTab", false)?;
        self.wait_ready()?;
        Ok(())
    }

    // Optional private fixtures. Do not open a user's original directory or
    // persist file contents in a timing report. Include the first paint.
    fn verify_office_samples(&mut self, out: &Path, source: &Path) -> Result<()> {
        use std::fmt::Write;
        let mut report = String::new();
        for (file, target) in [("legacy.xls", 1), ("large.xlsx", 2), ("embedded.docx", 2)] {
            let dir = out.join(format!("check-{file}"));
            fs::create_dir(&dir)?;
            fs::copy(source.join(file), dir.join(file))?;
            self.command(Command::open(vec![dir]))?;
            self.wait_ready()?;
            let id = self.view["rows"][0]["id"].as_u64().ok_or("样本不可见")? as usize;
            for page in 1..=target {
                let start = Instant::now();
                if page == 1 {
                    self.command(Command {
                        id,
                        ..Command::new("select")
                    })?;
                } else {
                    self.page_step(true, false)?;
                }
                loop {
                    self.wait_ready()?;
                    if self.has_image
                        && self
                            .pdf
                            .as_ref()
                            .is_some_and(|p| p.page == page && p.book.is_some() && !p.turning)
                    {
                        break;
                    }
                    if start.elapsed() > Duration::from_secs(12) {
                        return Err(format!("无法预览 {file} 第 {page} 页").into());
                    }
                    std::thread::sleep(Duration::from_millis(2));
                }
                self.ui.paint();
                writeln!(
                    report,
                    "{file} {page} {:.1} ms",
                    start.elapsed().as_secs_f64() * 1000.
                )?;
                self.shot(out, &format!("office-{file}-{page}"))?;
            }
        }
        fs::write(out.join("office-timing.txt"), report)?;
        Ok(())
    }
    fn verify_editor_review(&mut self, out: &Path) -> Result<()> {
        use foldarc::session::Session;
        use foldarc_core::{
            catalog::Cancel,
            pack::{Draft, Save},
        };
        let cancel = Cancel::default();
        let source = out.join("审阅.txt");
        let archive = out.join("审阅.zip");
        fs::write(&source, b"before")?;
        let mut draft = Draft::default();
        draft.add("", &[source], &cancel)?;
        draft.save(&archive, Save::default(), &cancel)?;
        let mut session = Session::default();
        session.apply(Command::open(vec![archive]), &cancel)?;
        for op in ["select", "lock", "externalEdit"] {
            session.apply(Command::new(op), &cancel)?;
        }
        let mut frame = session.frame(&[]);
        // Consume the open request locally. A UI check must never launch an editor.
        let file = frame.external.take().ok_or("缺少编辑副本")?;
        layout::decorate(&mut frame.view);
        session.preview_summary(&mut frame.view);
        self.draw(frame, "externalEdit")?;
        fs::write(&file, b"after")?;
        self.editor.focus(true);
        let until = Instant::now() + Duration::from_secs(4);
        loop {
            if let Some(review) = self.editor.poll() {
                self.show_review(Some(review))?;
                break;
            }
            if Instant::now() >= until {
                return Err("未自动审阅编辑副本".into());
            }
            std::thread::sleep(Duration::from_millis(15));
        }
        self.shot(out, "edit-review")?;
        self.answer(&Command::new("esc"))?;
        self.editor.focus(false);
        self.editor.focus(true);
        for _ in 0..15 {
            if self.editor.poll().is_some() {
                return Err("重复提示同一份编辑副本".into());
            }
            std::thread::sleep(Duration::from_millis(12));
        }
        session.apply(Command::new("reviewEdit"), &cancel)?;
        session.apply(Command::new("applyEdit"), &cancel)?;
        if file.exists() {
            return Err("确认写入后编辑副本仍存在".into());
        }
        Ok(())
    }

    fn wait_finder(&mut self) -> Result<()> {
        let start = Instant::now();
        loop {
            self.wait_ready()?;
            if !self.finder.running {
                return Ok(());
            }
            if start.elapsed() > Duration::from_secs(8) {
                return Err("搜索未及时结束".into());
            }
            std::thread::sleep(Duration::from_millis(5));
        }
    }
    fn verify_chrome(&mut self, out: &Path, place: &Path) -> Result<()> {
        let check_bar = |app: &Self, step: &str| -> Result<()> {
            app.ui.paint();
            let status = app.ui.find(c"statusArea");
            if status == 0
                || (unsafe { (app.ui.api.debug_widget_is_visible)(status) } != 0)
                    == (app.settings || app.view["home"] == true)
            {
                return Err(format!("{step} 状态栏可见性异常").into());
            }
            if app.settings {
                let rail = app.bounds(c"settingsRail");
                if (rail.b - app.height as f32).abs() > 1. {
                    return Err(format!("{step} 设置页底部仍占位 {rail:?}").into());
                }
                return Ok(());
            }
            if app.view["home"] == true {
                return Ok(());
            }
            let bar = app.bounds(c"statusArea");
            if (bar.b - bar.t - 28.).abs() > 1. || (bar.b - app.height as f32).abs() > 1. {
                return Err(format!("{step} 状态栏位置异常 {bar:?}").into());
            }
            Ok(())
        };
        self.shot(out, "home")?;
        check_bar(self, "home")?;
        self.command(Command::open(vec![place.to_owned()]))?;
        self.shot(out, "folder")?;
        check_bar(self, "folder")?;
        let group = self.bounds(c"searchGroup");
        let field = self.bounds(c"searchBox");
        let button = self.bounds(c"find");
        let preview = self.bounds(c"peekSwitch");
        let tree = self.bounds(c"treeSwitch");
        let back = self.bounds(c"back");
        if field.l != group.l
            || field.r > preview.l
            || preview.r != group.r
            || button.l < field.l
            || button.r > field.r
            || tree.r > back.l
            || tree.t != back.t
        {
            return Err(format!(
                "地址栏错位 {group:?} {field:?} {button:?} {preview:?} {tree:?} {back:?}"
            )
            .into());
        }
        let key = |app: &Self, msg, vk, flags| unsafe {
            (app.ui.api.foldarc_keyboard)(app.ui.win, app.ui.page, msg, vk, 0, flags)
        };
        key(self, WM_SYSKEYDOWN, 18, 4);
        key(self, WM_SYSKEYUP, 18, 0);
        self.shot(out, "keyboard")?;
        key(self, WM_KEYDOWN, 27, 0);
        key(self, WM_KEYDOWN, 80, 3);
        self.shot(out, "commands")?;
        for ch in "快速".chars() {
            unsafe {
                SendMessageW(self.ui.hwnd, WM_CHAR, ch as usize, 0);
            }
        }
        self.shot(out, "filter")?;
        key(self, WM_KEYDOWN, 13, 0);
        self.wait_ready()?;
        if !self.expanded {
            return Err("命令面板没有执行快速查看".into());
        }
        self.click(c"dockPeek", false)?;
        key(self, WM_SYSKEYDOWN, 18, 4);
        key(self, WM_SYSKEYUP, 18, 0);
        key(self, WM_KEYDOWN, 84, 0);
        self.wait_ready()?;
        if !self.is("locationGrid") {
            return Err("新标签未打开此电脑".into());
        }
        self.shot(out, "new-computer")?;
        let original = self.view["panes"]["Items"][0]["ID"]
            .as_u64()
            .ok_or("标签缺失")? as usize;
        self.click(c"expandPeek", false)?;
        self.shot(out, "quick-look")?;
        if !self.expanded
            || !self.tab_strip_visible()
            || unsafe { (self.ui.api.debug_widget_is_visible)(self.ui.find(c"tabViewport")) } == 0
        {
            return Err("快速查看隐藏了标签栏".into());
        }
        self.command(Command::new("paneReverse"))?;
        self.wait_ready()?;
        if self.expanded || self.view["panes"]["Active"] != original {
            return Err("快速查看串到了前一个标签".into());
        }
        self.command(Command::new("paneCycle"))?;
        self.wait_ready()?;
        if !self.expanded {
            return Err("返回标签后丢失快速查看".into());
        }
        self.click(c"dockPeek", false)?;
        if self.expanded || !self.peek {
            return Err("收起后未保留预览栏".into());
        }
        self.click(c"expandPeek", false)?;
        self.click(c"hidePreview", false)?;
        if self.expanded || self.peek {
            return Err("关闭后仍显示预览栏".into());
        }
        self.command(Command::new("expandPeek"))?;
        self.command(Command::new("collapsePeek"))?;
        if self.peek {
            return Err("临时快速查看改变了预览栏偏好".into());
        }
        self.command(Command::new("preview"))?;
        // Same two models across both orientations. Pick only a mounted disk,
        // never launch a Shell provider during a smoke check.
        self.command(Command {
            id: original,
            value: "top".into(),
            ..Command::new("paneDock")
        })?;
        self.wait_ready()?;
        self.shot(out, "system-bottom")?;
        let y = self.bounds(c"splitTop").t;
        let top = self.bounds(c"paneArea").t;
        self.drag_grip("splitY", (y - top).round() as i32 + 55)?;
        self.ui.paint();
        let split_y = self.bounds(c"splitTop").t;
        if (split_y - y - 55.).abs() > 2. {
            return Err(format!("上下分栏尺寸未生效 {y}/{split_y}").into());
        }
        self.shot(out, "resized-y")?;
        let ratio = self.pointer.split_ratio.take().ok_or("缺少分栏比例")?;
        self.commit_split(ratio)?;
        self.wait_ready()?;
        self.click(c"peerRowTop0", false)?;
        self.shot(out, "folder-top")?;
        if (self.bounds(c"splitBottom").t - split_y).abs() > 2. {
            return Err("焦点切换改变了上下分栏比例".into());
        }
        if self.is("locationGrid")
            || self.view["panes"]["Active"] != original
            || self.view["panes"]["PeerView"]["locationGrid"] != true
            || self.view["selected"] != 1
        {
            return Err("上下分栏切换没有同步标签、选区和系统位置".into());
        }
        if self.view["panes"]["PeerView"]["drives"][0]["Virtual"] != true
            && self.view["panes"]["PeerView"]["drives"][0]["path"].is_string()
        {
            self.click(c"peerDriveBottom0", false)?;
            if !self.is("locationGrid")
                || self.view["driveCount"] != 1
                || self.view["panes"]["Active"] == original
            {
                return Err("点击磁盘没有恢复对应的标签和预览".into());
            }
            self.shot(out, "system-picked")?;
            let pair = self.child(c"folderTabs", "tabPair0");
            let first = self.child(c"folderTabs", "tabBody0");
            let second = self.child(c"folderTabs", "tabBody1");
            if (pair.l - first.l).abs() > 0.5
                || (pair.r - second.r).abs() > 0.5
                || (pair.t - first.t).abs() > 0.5
                || (pair.b - second.b).abs() > 0.5
            {
                return Err(
                    format!("分组底色与两个标签边缘未对齐 {pair:?} {first:?} {second:?}").into(),
                );
            }
            for slot in 0..2 {
                let body = self.child(c"folderTabs", &format!("tabBody{slot}"));
                let icon = self.child(c"folderTabs", &format!("tabIcon{slot}"));
                if (icon.l - body.l - 10.).abs() > 1. {
                    return Err(format!("分栏标签 {slot} 的图标位置有误 {body:?} {icon:?}").into());
                }
                // Exercise the native hover path without moving the system cursor.
                let scale = unsafe { (self.ui.api.window_dpi_scale)(self.ui.win) };
                let x = ((body.l + body.r) * 0.5 * scale).round() as isize;
                let y = ((body.t + body.b) * 0.5 * scale).round() as isize;
                unsafe { SendMessageW(self.ui.hwnd, WM_MOUSEMOVE, 0, x | (y << 16)) };
                self.capture_feedback(out, &format!("tab-hover-{slot}"))?;
            }
            self.click(c"peerTop_all", false)?;
            if self.view["panes"]["Active"] != original || !self.is("allSelected") {
                return Err("另一栏的表头没有切换标签并执行全选".into());
            }
            self.shot(out, "peer-select-all")?;
            self.click(c"all", false)?;
            self.command(Command::new("paneActivate"))?;
            self.wait_ready()?;
        }
        self.click(c"paneSplit", false)?;
        self.command(Command {
            id: original,
            ..Command::new("paneSelect")
        })?;
        self.wait_ready()?;
        self.ui.paint();
        self.click(c"paneSplit", false)?;
        self.shot(out, "split")?;
        if !self.split_visible() || self.view["panes"]["PeerLeft"] != false {
            return Err("未能打开右窗格".into());
        }
        let x = self.bounds(c"splitRight").l;
        let left = self.bounds(c"paneArea").l;
        self.drag_grip("splitX", (x - left).round() as i32 - 48)?;
        self.ui.paint();
        if (self.bounds(c"splitRight").l - x + 48.).abs() > 2. {
            return Err("左右分栏尺寸未生效".into());
        }
        self.shot(out, "resized-x")?;
        let ratio = self.pointer.split_ratio.take().ok_or("缺少分栏比例")?;
        self.commit_split(ratio)?;
        self.wait_ready()?;
        let divider = self.bounds(c"splitRight");
        let scale = self.pointer_scale();
        let x_px = ((divider.l - 3.) * scale).round() as isize;
        let y_px = ((divider.t + 60.) * scale).round() as isize;
        let dbl = MSG {
            hwnd: self.ui.hwnd,
            message: WM_LBUTTONDBLCLK,
            lParam: (x_px & 0xffff) | ((y_px & 0xffff) << 16),
            ..Default::default()
        };
        if !self.interaction(&dbl)? {
            return Err("双击未命中分隔线".into());
        }
        self.wait_ready()?;
        self.ui.paint();
        if (self.bounds(c"splitRight").l - x).abs() > 2. {
            return Err("分栏复位失败".into());
        }
        self.verify_tab_drag(out)?;
        self.verify_peer_drop(place)?;
        self.click(c"peerRowRight0", false)?;
        if self.view["panes"]["Items"][1]["Active"] != true {
            return Err("点击另一栏未激活对应标签".into());
        }
        self.shot(out, "left")?;
        if !self.split_visible() || self.view["panes"]["PeerLeft"] != true {
            return Err("切换活动窗格失败".into());
        }
        let before = self.view["panes"].clone();
        self.caption_click("settings")?;
        self.shot(out, "settings")?;
        check_bar(self, "settings")?;
        self.click(c"tab6", false)?;
        self.shot(out, "about")?;
        check_bar(self, "about")?;
        self.show_progress("updateMenu")?;
        self.update_progress(Some(43))?;
        self.capture_feedback(out, "progress")?;
        check_bar(self, "busy")?;
        let fill = self.bounds(c"taskFill");
        if (fill.b - self.height as f32).abs() > 1. || (fill.b - fill.t - 3.).abs() > 1. {
            return Err(format!("进度位置异常 {fill:?}").into());
        }
        self.busy = false;
        self.ui.set(c"busy", &false)?;
        self.show_release(foldarc::VERSION)?;
        self.caption_click("manager")?;
        if self.settings || self.view["panes"] != before || Path::new(self.get("target")) != place {
            return Err("未返回进入设置前的标签及目录".into());
        }
        self.click(c"paneSplit", false)?;
        if self.split_visible() || self.view["panes"]["Items"].as_array().map(Vec::len) != Some(3) {
            return Err("解除分栏应保留两个独立的标签".into());
        }
        // The extra tab opened above now points at the system root. Closing
        // the focused half selects its next neighbour in the strip.
        self.click(c"closeTab1", false)?;
        if !self.is("locationGrid") {
            return Err("关闭活动标签后没有选中相邻标签".into());
        }
        self.command(Command {
            id: original,
            ..Command::new("paneSelect")
        })?;
        self.wait_ready()?;
        self.ui.paint();
        self.caption_click("bench")?;
        self.caption_click("settings")?;
        self.shot(out, "bench-settings")?;
        self.caption_click("bench")?;
        check_bar(self, "workbench")?;
        if self.settings || !self.is("workspace") {
            return Err("未能返回工作台".into());
        }
        self.caption_click("manager")?;
        self.shot(out, "restored")?;
        self.click(c"paneSplit", false)?;
        let src = place.join("Notes.txt");
        let dest = place.join("设计稿");
        self.transfer_to(vec![src.clone()], dest.clone(), Some(false), true)?;
        self.wait_ready()?;
        if fs::read(&src)? != fs::read(dest.join("Notes.txt"))?
            || Path::new(self.get("target")) != dest
            || self.view["panes"]["PeerLeft"] != true
            || self.view["panes"]["PeerPath"].as_str().map(Path::new) != Some(place)
        {
            return Err("跨窗格复制结果异常".into());
        }
        self.click(c"peerPathLeft", false)?;
        self.click(c"paneSplit", false)?;
        Ok(())
    }
    fn verify_search(&mut self, out: &Path, place: &Path) -> Result<()> {
        let root = out.join("Lookup");
        for (parent, text) in [("销售", "销售部门"), ("开发", "试制样品")] {
            let folder = root.join(parent);
            fs::create_dir_all(&folder)?;
            fs::write(folder.join("年度计划.txt"), text)?;
        }
        fs::write(root.join("年度计划.txt"), "办公室")?;
        for n in 1..=52 {
            fs::write(root.join(format!("开发/文件{n}.log")), "sample")?;
        }
        self.command(Command::open(vec![root.clone()]))?;
        self.wait_ready()?;
        self.ui.focus(c"query");
        self.ui.set(c"query", &"ndjh")?;
        self.search_tick()?;
        self.wait_finder()?;
        if !self.finder.pane || self.finder.hits.len() != 3 {
            return Err(format!(
                "子目录搜索不完整 {} / {}",
                self.finder.pane,
                self.finder.hits.len()
            )
            .into());
        }
        self.shot(out, "search-deep")?;
        // Stop before the UI consumes the first batch, even on fast SSDs.
        self.finder_command(&Command::new("lookupRetry"))?;
        self.finder_command(&Command::new("lookupStop"))?;
        self.wait_ready()?;
        if self.finder.running || !self.finder.hits.is_empty() {
            return Err("停止后仍收到了旧结果".into());
        }
        self.shot(out, "search-stopped")?;
        self.click(c"lookupRetry", false)?;
        self.wait_finder()?;
        self.click(c"lookupHere", false)?;
        if self.finder.pane || self.view["count"] != 1 {
            return Err("当前文件夹范围未生效".into());
        }
        self.click(c"includeChildren", false)?;
        self.wait_finder()?;
        if self.finder.hits.len() != 3 {
            return Err("恢复子目录搜索失败".into());
        }
        self.ui.focus(c"query");
        self.ui.set(c"query", &"*.log")?;
        self.search_tick()?;
        self.wait_finder()?;
        self.click(c"lookupSortName", false)?;
        self.click(c"lookupNext", false)?;
        self.click(c"lookupName0", false)?;
        if !self
            .finder
            .selected_path()
            .is_some_and(|p| p.ends_with("文件41.log"))
        {
            return Err("排序翻页后选错文件".into());
        }
        self.shot(out, "search-sorted")?;
        self.ui.focus(c"query");
        self.ui.set(c"query", &"内容:试制 ext:txt")?;
        self.search_tick()?;
        self.wait_finder()?;
        let expected = root.join("开发").join("年度计划.txt");
        if self.finder.hits.len() != 1 || self.finder.hits[0].path != expected {
            return Err("正文筛选未能区分同名文件".into());
        }
        if self.finder.selected_path().is_some() {
            return Err("旧搜索的选中项未清除".into());
        }
        self.command(Command {
            id: 40,
            ..Command::new("lookupMove")
        })?;
        self.shot(out, "search-content")?;
        self.click(c"lookupLocate0", false)?;
        if self.finder.active
            || self.view["selected"] != 1
            || self.view["previewTitle"] != "年度计划.txt"
            || self.view["target"] != serde_json::json!(root.join("开发"))
            || !self.ui.input(c"query").is_empty()
        {
            return Err(format!(
                "定位结果错误 {} {} {}",
                self.view["target"], self.view["selected"], self.view["previewTitle"]
            )
            .into());
        }
        self.shot(out, "search-located")?;
        self.command(Command::open(vec![place.to_owned()]))?;
        self.wait_ready()
    }

    pub(super) fn wait_ready(&mut self) -> Result<()> {
        let start = Instant::now();
        loop {
            unsafe {
                (self.ui.api.debug_pump)();
            }
            self.pump()?;
            self.ui.check()?;
            if !self.notice.is_empty() {
                return Err(self.notice.clone().into());
            }
            if self.pending.is_none() && !self.viewport.coasting() {
                // The 85 ms glide deadline can pass while pump() paints icons.
                // Let the just-settled viewport request its final slice before
                // declaring the UI idle. The next jump must really cross a gap.
                self.update_viewport()?;
                if self.pending.is_none() && !self.viewport.coasting() {
                    return Ok(());
                }
            }
            if start.elapsed() > Duration::from_secs(15) {
                return Err("等待后台任务超时".into());
            }
            std::thread::sleep(Duration::from_millis(2));
        }
    }
    fn verify_preview_registration(&mut self, out: &Path) -> Result<()> {
        use std::io::{Cursor, Write};
        let visible = |app: &Self, id: &CStr| {
            let h = app.ui.find(id);
            h != 0 && unsafe { (app.ui.api.debug_widget_is_visible)(h) } != 0
        };
        if visible(self, c"optionToggle-hex-preview") {
            return Err("未声明预览设置的插件注册了选项".into());
        }
        // Repackage the shipped example with a different, explicitly opted-in
        // manifest. Install it in the isolated test profile, without a grant.
        let mut sample = zip::ZipArchive::new(Cursor::new(
            include_bytes!("../../../../docs/examples/hex-preview.faplug").as_slice(),
        ))?;
        let mut package = zip::ZipWriter::new(Cursor::new(Vec::new()));
        let opt = zip::write::SimpleFileOptions::default()
            .compression_method(zip::CompressionMethod::Stored);
        package.start_file("manifest.json", opt)?;
        package.write_all(br#"{"api":2,"name":"Hex Sample","id":"hex-sample","version":"1","extensions":["hexsample"],"output":"text","previewToggle":true}"#)?;
        package.start_file("preview.wasm", opt)?;
        std::io::copy(&mut sample.by_name("preview.wasm")?, &mut package)?;
        self.registry.add(&package.finish()?.into_inner())?;
        self.sync_plugins()?;
        self.ui.paint();
        if visible(self, c"optionToggle-hex-sample") {
            return Err("未授权的插件注册了选项".into());
        }
        self.registry.enable("hex-sample", true)?;
        self.sync_plugins()?;
        let mut rect = windows_sys::Win32::Foundation::RECT::default();
        if unsafe { GetWindowRect(self.ui.hwnd, &mut rect) } == 0 {
            return Err(std::io::Error::last_os_error().into());
        }
        let resize = |app: &mut Self, w, h| -> Result<()> {
            if unsafe {
                SetWindowPos(
                    app.ui.hwnd,
                    std::ptr::null_mut(),
                    0,
                    0,
                    w,
                    h,
                    SWP_NOACTIVATE | SWP_NOMOVE | SWP_NOZORDER,
                )
            } == 0
            {
                return Err(std::io::Error::last_os_error().into());
            }
            app.wait_ready()
        };
        let scale = unsafe { (self.ui.api.window_dpi_scale)(self.ui.win) };
        resize(self, (960. * scale) as i32, (600. * scale) as i32)?;
        self.click_rebuilt_toggle(c"previewOptions", c"optionToggle-hex-sample")?;
        let pkg = self.registry.get("hex-sample")?.clone();
        let ctrl = providers::PreviewControl::package(&pkg).ok_or("插件未声明设置")?;
        if !pkg.still_permitted(&self.profile)
            || ctrl.renders(&foldarc::preferences::read(&self.profile))
        {
            return Err("第三方预览开关改变了授权或没有阻止渲染".into());
        }
        // A shortcut from the plugin manager should reveal a row below the fold.
        unsafe {
            (self.ui.api.debug_scroll_set)(self.ui.find(c"previewOptions"), 0.);
        }
        self.click(c"tab5", false)?;
        self.click_in(c"pluginsScroll", c"mutedPreview-hex-sample")?;
        self.shot(out, "preview-external-muted")?;
        let list = self.bounds(c"previewOptions");
        let item = self.bounds(c"optionToggle-hex-sample");
        if self.section != 4 || item.t < list.t || item.b > list.b || item.b <= item.t {
            return Err("没有定位到第三方插件的预览开关".into());
        }
        if self.bounds(c"demoCanvas").b - self.bounds(c"demoCanvas").t < 72. {
            return Err("预览选项挤占了示例区".into());
        }
        resize(self, rect.right - rect.left, rect.bottom - rect.top)?;
        self.click_rebuilt_toggle(c"previewOptions", c"optionToggle-hex-sample")?;
        if !ctrl.renders(&self.cfg) {
            return Err("第三方预览没有重新启用".into());
        }
        pkg.pause();
        self.sync_plugins()?;
        self.ui.paint();
        if visible(self, c"optionToggle-hex-sample") {
            return Err("异常暂停后仍在显示插件选项".into());
        }
        self.registry.uninstall("hex-sample")?;
        // Simulate an edit made by another window while a click was queued.
        let mut saved = foldarc::preferences::read(&self.profile);
        for p in &providers::ITEMS {
            saved[p.option] = false.into();
        }
        foldarc::preferences::write(&self.profile, &saved)?;
        self.persist()?;
        self.command(Command {
            value: "engineering".into(),
            id: 1,
            ..Command::new("previewOption")
        })?;
        self.shot(out, "preview-no-plugins")?;
        if visible(self, c"previewOptions") || providers::ITEMS.iter().any(|p| p.enabled(&self.cfg))
        {
            return Err("没有可用插件时仍在显示插件区域".into());
        }
        for p in &providers::ITEMS {
            saved[p.option] = true.into();
        }
        foldarc::preferences::write(&self.profile, &saved)?;
        self.enter_settings(4)?;
        Ok(())
    }

    fn click_release(&mut self, id: &CStr) -> Result<()> {
        self.click_in(c"aboutScroll", id)
    }

    fn click_rebuilt_toggle(&mut self, parent: &CStr, id: &CStr) -> Result<()> {
        self.ui.paint();
        let old = self.ui.find(id);
        self.click_in(parent, id)?;
        self.ui.paint();
        let new = self.ui.find(id);
        // The on/off key creates a fresh row. A detached old handle must
        // no longer resolve, even if the allocator reused its address.
        let r = unsafe { (self.ui.api.widget_get_rect)(old) };
        if old == 0 || new == 0 || old == new || r.r > r.l || r.b > r.t {
            return Err(format!("插件行重建后控件句柄未正确更新 {id:?} ({old} -> {new})").into());
        }
        Ok(())
    }

    fn click_in(&mut self, parent: &CStr, id: &CStr) -> Result<()> {
        let scroll = self.ui.find(parent);
        unsafe {
            (self.ui.api.debug_scroll_set)(scroll, 0.);
        }
        self.ui.paint();
        let list = self.bounds(parent);
        let row = self.bounds(id);
        if row.b > list.b {
            let top = (row.t + row.b - list.t - list.b) * 0.5;
            unsafe {
                (self.ui.api.debug_scroll_set)(scroll, top);
            }
            self.ui.paint();
        }
        self.click(id, false)
    }

    pub(super) fn click(&mut self, id: &CStr, double: bool) -> Result<()> {
        self.ui.paint();
        let h = self.ui.find(id);
        let api = &self.ui.api;
        if h == 0 || unsafe { (api.debug_widget_is_visible)(h) } == 0 {
            return Err(format!("控件不可见 {id:?}").into());
        }
        let click = if double {
            api.debug_double_click
        } else {
            api.debug_click
        };
        unsafe {
            click(self.ui.win, h);
        }
        self.wait_ready().map_err(|e| format!("{id:?} {e}").into())
    }
    pub(super) fn shot(&mut self, out: &Path, stem: &str) -> Result<()> {
        self.wait_ready()?;
        self.capture_feedback(out, stem)
    }
    fn capture_feedback(&self, out: &Path, stem: &str) -> Result<()> {
        self.ui.paint();
        let path = out.join(format!("{stem}.png"));
        let wide: Vec<u16> = path.as_os_str().encode_wide().chain([0]).collect();
        if unsafe { (self.ui.api.debug_screenshot)(self.ui.win, wide.as_ptr()) } != 0 {
            return Err(format!("无法截图 {stem}").into());
        }
        Ok(())
    }
}

impl Window {
    // Drive the real renderer and the app's physical -> logical coordinate
    // conversion without changing any system display setting or cursor.
    fn verify_dpi(&mut self, out: &Path) -> Result<()> {
        use windows_sys::Win32::{
            Foundation::{POINT, RECT},
            Graphics::Gdi::ClientToScreen,
        };
        let hwnd = self.ui.hwnd;
        let mut saved = RECT::default();
        if unsafe { GetWindowRect(hwnd, &mut saved) } == 0 {
            return Err(std::io::Error::last_os_error().into());
        }
        let initial = unsafe { (self.ui.api.window_dpi_scale)(self.ui.win) };
        let native = (initial * 96.).round() as usize;
        for dpi in [96, 120, 144, 192, native] {
            let scale = dpi as f32 / 96.;
            let size = if dpi == native {
                saved
            } else {
                RECT {
                    left: saved.left,
                    top: saved.top,
                    right: saved.left + (1180. * scale).round() as i32,
                    bottom: saved.top + (726. * scale).round() as i32,
                }
            };
            unsafe {
                SendMessageW(
                    hwnd,
                    WM_DPICHANGED,
                    dpi | (dpi << 16),
                    (&size as *const RECT) as isize,
                );
            }
            self.wait_ready()?;
            self.ui.paint();
            let r = self.sample_folder()?;
            let mut pt = POINT {
                x: ((r.l + 64.) * scale).round() as i32,
                y: ((r.b + r.t) * 0.5 * scale).round() as i32,
            };
            if unsafe { ClientToScreen(hwnd, &mut pt) } == 0 {
                return Err(std::io::Error::last_os_error().into());
            }
            let (x, y) = self.local_xy(pt.x, pt.y);
            let actual = unsafe { (self.ui.api.window_dpi_scale)(self.ui.win) };
            if (scale - actual).abs() > 0.01
                || self
                    .hit("rows", x, y, false)
                    .is_none_or(|row| row["name"] != "设计稿")
            {
                return Err(
                    format!("DPI {dpi} 列表定位异常 {r:?} ({x},{y}) scale {actual}").into(),
                );
            }
            if dpi == 144 {
                self.shot(out, "directory-150")?;
            }
            self.verify_scaled_hover(out, dpi, (x, y))?;
            // Verify the rendered pixels too. A synthetic WM_DPICHANGED
            // updates layout but GetDpiForWindow still reports the physical
            // monitor's DPI. A stale D2D scale leaves blank edge strips.
            let png = image::open(out.join(format!("drop-copy-{dpi}.png")))?.into_rgb8();
            let (w, h) = png.dimensions();
            let mut client = RECT::default();
            if unsafe { GetClientRect(hwnd, &mut client) } == 0
                || (w, h) != (client.right as u32, client.bottom as u32)
                || w == 0
                || h == 0
            {
                return Err(format!("DPI {dpi}: unexpected client capture {w}x{h}").into());
            }
            for strip in [
                image::imageops::crop_imm(&png, 0, h - h / 16, w, h / 16),
                image::imageops::crop_imm(&png, w - w / 16, 0, w / 16, h),
            ] {
                use image::GenericImageView;
                let mut range = (255u8, 0u8);
                if !strip.pixels().any(|(_, _, p)| {
                    range = (range.0.min(p[1]), range.1.max(p[1]));
                    range.1 - range.0 > 24
                }) {
                    return Err(format!("DPI {dpi}: blank status or caption edge").into());
                }
            }
            self.verify_pointer_box(out, dpi, scale, y)?;
        }
        Ok(())
    }
    // Drive the same input handlers as the window loop. Drag upwards from
    // unoccupied space below the last file and check the live overlay before
    // releasing. This also exercises screen coordinates on scaled displays.
    fn verify_pointer_box(&mut self, out: &Path, dpi: usize, scale: f32, top: f32) -> Result<()> {
        use windows_sys::Win32::{Foundation::POINT, Graphics::Gdi::ClientToScreen};
        let clip = self.bounds(c"files");
        let end = (clip.l + 83., top);
        let start = (clip.r - 65., clip.b - 90.);
        for (message, (x, y)) in [
            (WM_LBUTTONDOWN, start),
            (WM_MOUSEMOVE, (start.0 - 36., start.1 - 35.)),
            (WM_MOUSEMOVE, end),
            (WM_LBUTTONUP, end),
        ] {
            let mut pt = POINT {
                x: (x * scale).round() as i32,
                y: (y * scale).round() as i32,
            };
            let mut msg = MSG {
                hwnd: self.ui.hwnd,
                message,
                wParam: usize::from(message != WM_LBUTTONUP),
                lParam: (pt.x as isize & 0xffff) | ((pt.y as isize & 0xffff) << 16),
                ..MSG::default()
            };
            if unsafe { ClientToScreen(msg.hwnd, &mut pt) } == 0 {
                return Err(std::io::Error::last_os_error().into());
            }
            msg.pt = pt;
            if self.interaction(&msg)? || self.motion_event(&msg)? || !self.pointer_event(&msg)? {
                return Err(format!("DPI {dpi} 框选事件未抵达文件列表 {message}").into());
            }
            self.wait_ready()?;
            self.ui.paint();
            let shown =
                unsafe { (self.ui.api.debug_widget_is_visible)(self.ui.find(c"marquee")) } != 0;
            if shown != (message == WM_MOUSEMOVE) {
                return Err(format!("DPI {dpi} 框选可见性异常 {message}").into());
            }
            if shown {
                let box_rect = self.bounds(c"marquee");
                if (box_rect.l - x).abs() > 1.
                    || (box_rect.t - y).abs() > 1.
                    || (box_rect.r - start.0).abs() > 1.
                    || (box_rect.b - start.1).abs() > 1.
                {
                    return Err(format!("DPI {dpi} 选框未跟随鼠标 {box_rect:?}").into());
                }
                if dpi == 144 && (y - top).abs() < 1. {
                    self.shot(out, "marquee-150")?;
                }
            }
        }
        if self.view["selected"] != 3 {
            return Err(format!("DPI {dpi} 松开后选中数量错误").into());
        }
        self.command(Command::new("none"))?;
        self.wait_ready()
    }

    fn caption_click(&mut self, op: &str) -> Result<()> {
        let i = events::BUTTONS
            .iter()
            .position(|e| e.0 == op)
            .ok_or("没有此标题栏按钮")?;
        self.ui.paint();
        let b = self.nav[i];
        if unsafe { (self.ui.api.debug_widget_is_visible)(b) } == 0 {
            return Err(format!("标题栏按钮 {op} 未显示").into());
        }
        unsafe {
            (self.ui.api.debug_click)(self.ui.win, b);
        }
        self.wait_ready()
    }
    fn verify_navigation(&mut self, place: &Path, out: &Path) -> Result<()> {
        self.caption_click("bench")?;
        if !self.is("desk") {
            return Err("没有进入空工作台".into());
        }
        self.shot(out, "workbench")?;
        self.caption_click("manager")?;
        if Path::new(self.get("target")) != place || self.is("workspace") {
            return Err("未能返回原目录".into());
        }
        for (button, expected) in [(1, true), (2, false)] {
            let mut msg = MSG {
                hwnd: self.ui.hwnd,
                message: WM_XBUTTONDOWN,
                wParam: button << 16,
                ..Default::default()
            };
            if !self.route_navigation(&msg)? || self.pending.is_some() {
                return Err("侧键按下重复触发".into());
            }
            msg.message = WM_XBUTTONUP;
            self.route_navigation(&msg)?;
            self.wait_ready()?;
            if self.is("desk") != expected {
                return Err("侧键导航失效".into());
            }
        }
        self.click(c"addressBlank", false)?;
        if !self.path_edit {
            return Err("无法进入地址编辑".into());
        }
        self.edit_popup(c"address", false, 6107, Some((out, "address-menu")))?;
        if !self.path_edit || self.ui.input(c"address") != self.get("address") {
            return Err("地址栏右键意外跳转".into());
        }
        self.ui.set(c"address", &"未提交")?;
        self.command(Command::new("esc"))?;
        if self.path_edit || self.ui.input(c"address") != self.get("address") {
            return Err("地址栏取消没有恢复原地址".into());
        }
        Ok(())
    }
    fn popup_shot(&self, out: &Path, name: &str) -> Result<()> {
        let path = out.join(format!("{name}.png"));
        let wide: Vec<u16> = path.as_os_str().encode_wide().chain([0]).collect();
        unsafe {
            if (self.ui.api.debug_menu_item_count)(self.ui.win) < 2
                || (self.ui.api.debug_screenshot_menu)(self.ui.win, wide.as_ptr()) != 0
            {
                return Err(format!("右键未弹出 {name}").into());
            }
        }
        Ok(())
    }
    // Exercise the production message router and popup callbacks. Never read
    // or replace the user's clipboard in --check-ui.
    fn edit_popup(
        &mut self,
        id: &CStr,
        keyboard: bool,
        action: i32,
        shot: Option<(&Path, &str)>,
    ) -> Result<()> {
        self.ui.paint();
        let rect = self.bounds(id);
        let dpi = unsafe { (self.ui.api.window_dpi_scale)(self.ui.win) };
        let x = ((rect.l + rect.r) * 0.5 * dpi).round() as isize;
        let y = ((rect.t + rect.b) * 0.5 * dpi).round() as isize;
        let msg = MSG {
            hwnd: self.ui.hwnd,
            message: if keyboard { WM_KEYDOWN } else { WM_RBUTTONUP },
            wParam: if keyboard { 0x5d } else { 0 },
            lParam: (x & 0xffff) | ((y & 0xffff) << 16),
            ..MSG::default()
        };
        unsafe {
            (self.ui.api.debug_set_menu_autoclose)(0);
        }
        if !self.interaction(&msg)? || self.text_target != self.ui.find(id) {
            return Err(format!("右键未定位输入框 {id:?}").into());
        }
        self.wait_ready()?;
        if let Some((out, name)) = shot {
            self.popup_shot(out, name)?;
        }
        if unsafe { (self.ui.api.debug_menu_click_id)(self.ui.win, action) } != 0 {
            return Err(format!("文本菜单操作失败 {id:?} {action}").into());
        }
        self.wait_ready()
    }

    fn verify_row_density(&mut self, out: &Path) -> Result<()> {
        for compact in [true, false] {
            self.command(Command::new("settings"))?;
            self.click(c"listDensity", false)?;
            self.click(c"settingsBack", false)?;
            self.ui.paint();
            let row = self.sample_folder()?;
            let tree = self.child(c"treeScroll", "nodeHit0");
            let header = self.bounds(c"tableHead");
            let body = if compact { 26. } else { 34. };
            let branch = if compact { 30. } else { 36. };
            let x = row.l + 64.;
            if self.cfg["Compact"] != compact
                || (row.b - row.t - body).abs() > 1.
                || (tree.b - tree.t - branch).abs() > 1.
                || (header.b - self.bounds(c"previewBar").b).abs() > 1.
                || self.hit("rows", x, row.b - 1., false).is_none()
                || self.hit("rows", x, row.b + 1., false).is_some()
            {
                return Err(
                    format!("行距或命中区域异常 compact={compact} {row:?} {tree:?}").into(),
                );
            }
            if compact {
                self.shot(out, "compact-directory")?;
            }
        }
        Ok(())
    }

    fn sample_folder(&self) -> Result<api::Rect> {
        let id = self.view["rows"]
            .as_array()
            .and_then(|rows| rows.iter().find(|r| r["name"] == "设计稿"))
            .and_then(|r| r["id"].as_u64())
            .ok_or("找不到示例目录")?;
        let r = self.child(c"files", &format!("hit{id}"));
        if r.r <= r.l + 64. || r.b <= r.t {
            return Err(format!("示例目录没有可用的点击区域 {r:?}").into());
        }
        Ok(r)
    }

    fn sample_folder_point(&self) -> Result<(f32, f32)> {
        let r = self.sample_folder()?;
        Ok((r.l + 64., (r.t + r.b) * 0.5))
    }

    fn verify_context(&mut self, out: &Path) -> Result<()> {
        self.ui.set(c"query", &"文本检索")?;
        self.edit_popup(c"query", false, 6107, Some((out, "search-menu")))?;
        self.edit_popup(c"query", false, 6106, None)?;
        if !self.ui.input(c"query").is_empty() || self.view["count"] != 3 {
            return Err("搜索框编辑触发了文件操作".into());
        }
        for menu in include_str!("../../../../src/ui/menus.uix")
            .lines()
            .filter_map(|l| l.strip_prefix("<menu id=\""))
        {
            let key = std::ffi::CString::new(menu.split('"').next().unwrap_or_default())?;
            if unsafe { (self.ui.api.page_menu)(self.ui.page, key.as_ptr()) } == 0 {
                return Err(format!("未注册菜单 {key:?}").into());
            }
        }
        unsafe {
            (self.ui.api.debug_set_menu_autoclose)(0);
        }
        let (x, y) = self.sample_folder_point()?;
        self.context(x, y)?;
        self.wait_ready()?;
        if self.view["selected"] != 1 || self.get("name") != "设计稿" {
            return Err(format!("右键选错文件 ({x}, {y}) {:?}", self.get("name")).into());
        }
        self.popup_shot(out, "folder-menu")?;
        if unsafe { (self.ui.api.debug_menu_click_id)(self.ui.win, 1107) } != 0 {
            return Err("无法通过菜单重命名".into());
        }
        self.shot(out, "rename")?;
        let old = self.ui.input(c"editName");
        self.edit_popup(c"editName", false, 6107, Some((out, "rename-menu")))?;
        for (action, expected) in [
            (6106, ""),
            (6101, old.as_str()),
            (6102, ""),
            (6101, old.as_str()),
        ] {
            self.edit_popup(c"editName", true, action, None)?;
            if old.is_empty()
                || self.ui.input(c"editName") != expected
                || self.get("name") != "设计稿"
            {
                return Err(format!("重命名框编辑异常 {action}").into());
            }
        }
        self.click(c"cancelEdit", false)?;
        self.command(Command::new("all"))?;
        self.wait_ready()?;
        unsafe {
            (self.ui.api.debug_set_menu_autoclose)(0);
        }
        let (x, y) = self.sample_folder_point()?;
        self.context(x, y)?;
        self.wait_ready()?;
        self.popup_shot(out, "multi-menu")?;
        unsafe {
            (self.ui.api.menu_close)(self.ui.win);
        }
        if self.view["selected"] != 3 {
            return Err("右键丢失多选".into());
        }
        unsafe {
            (self.ui.api.debug_set_menu_autoclose)(0);
        }
        self.context(414., 440.)?;
        self.wait_ready()?;
        self.popup_shot(out, "blank-menu")?;
        unsafe {
            (self.ui.api.menu_close)(self.ui.win);
        }
        if self.view["selected"] != 0 {
            return Err("空白右键未清空选择".into());
        }
        let id = self.view["rows"]
            .as_array()
            .and_then(|rows| rows.iter().find(|r| r["name"] == "Notes.txt"))
            .and_then(|r| r["id"].as_u64())
            .ok_or("缺少文本样本")? as usize;
        self.command(Command {
            id,
            ..Command::new("select")
        })?;
        let start = Instant::now();
        while self.last_text.is_empty() && start.elapsed() < Duration::from_secs(3) {
            self.wait_ready()?;
            std::thread::sleep(Duration::from_millis(10));
        }
        self.edit_popup(c"text", false, 6107, Some((out, "readonly-menu")))?;
        if self.last_text.is_empty()
            || unsafe {
                (self.ui.api.foldarc_text_command)(self.ui.win, self.ui.find(c"text"), 46, 0)
            } != 0
        {
            return Err("只读预览允许修改".into());
        }
        self.command(Command::new("none"))?;
        self.wait_ready()?;
        Ok(())
    }
}

impl Window {
    fn verify_feedback(&mut self, out: &Path, dir: &Path) -> Result<()> {
        let target = dir.join("Notes.txt");
        let original = fs::read(&target)?;
        self.ask_local_delete(0, vec![target.clone()], "Notes.txt".into())?;
        self.click(c"altChoice", false)?;
        if self.dialog.is_none() {
            return Err("跳过了永久删除确认".into());
        }
        self.shot(out, "delete-permanent")?;
        self.click(c"cancelChoice", false)?;
        if fs::read(&target)? != original {
            return Err("取消删除后文件变化".into());
        }
        let before = self.bounds(c"files");
        self.show_progress("deleteLocal")?;
        self.capture_feedback(out, "delete-progress")?;
        let after = self.bounds(c"files");
        if before.t != after.t || before.b != after.b || self.bounds(c"cancel").t < after.t {
            return Err(format!("进度提示挤压列表 {before:?} {after:?}").into());
        }
        self.busy = false;
        self.ui.set(c"busy", &false)?;
        self.verify_error_banner(out, "error")?;
        // Exercise the shell only on a fresh file inside this new test folder.
        let probe = dir.join("delete-check.txt");
        fs::OpenOptions::new()
            .create_new(true)
            .write(true)
            .open(&probe)?;
        self.command(Command::new("refresh"))?;
        self.wait_ready()?;
        let id = self.view["rows"]
            .as_array()
            .and_then(|r| r.iter().find(|v| v["name"] == "delete-check.txt"))
            .and_then(|v| v["id"].as_u64())
            .ok_or("缺少临时测试文件")? as usize;
        self.command(Command {
            id,
            ..Command::new("select")
        })?;
        self.wait_ready()?;
        if self.selected_paths() != [probe.clone()] {
            return Err("测试删除路径不匹配".into());
        }
        self.local_delete(true)?;
        self.click(c"primaryChoice", false)?;
        if probe.try_exists()? || fs::read(&target)? != original || self.view["count"] != 3 {
            return Err("测试删除或刷新失败".into());
        }
        self.notice("操作已取消")?;
        if !self.notice.is_empty() {
            return Err("取消产生假错误".into());
        }
        Ok(())
    }

    fn verify_error_banner(&mut self, out: &Path, name: &str) -> Result<()> {
        let body = format!(
            "E:\\资料\\{}\\演示文件.txt\nAccess is denied. (os error 5)",
            "较长的目录名称\\".repeat(54)
        );
        self.notice(&body)?;
        self.capture_feedback(out, name)?;
        let banner = self.bounds(c"errorBanner");
        if banner.l < 0.
            || banner.t < 36.
            || banner.r > self.width as f32
            || banner.b > self.height as f32
        {
            return Err(format!("错误提示超出窗口 {banner:?}").into());
        }
        let button = self.ui.find(c"showFailure");
        unsafe {
            (self.ui.api.debug_click)(self.ui.win, button);
            (self.ui.api.debug_pump)();
        }
        self.pump()?;
        if self.dialog.is_none() || self.notice != body {
            return Err("未展示完整错误详情".into());
        }
        self.capture_feedback(out, &format!("{name}-details"))?;
        self.click(c"primaryChoice", false)?;
        self.notice("无法移入回收站，已停止删除")?;
        self.click(c"dismissFailure", false)?;
        if self.dialog.is_some() || !self.notice.is_empty() {
            return Err("错误提示无法关闭".into());
        }
        Ok(())
    }

    fn copied_paths(&mut self) -> Result<Vec<PathBuf>> {
        // Read the worker result before the Windows clipboard is replaced.
        let files = loop {
            match self.workers.answers.recv_timeout(Duration::from_secs(10))? {
                Answer::Preview(..) => continue,
                Answer::Outbound(paths) => break paths,
                Answer::Error(e) => return Err(e.into()),
                _ => return Err("复制草稿意外改变了会话".into()),
            }
        };
        unsafe {
            KillTimer(self.ui.hwnd, TIMER);
        }
        self.pending = None;
        let decoded = fileops::round_trip_drop(&files)?;
        if decoded != files {
            return Err("Windows 剪贴板文件列表与复制结果不符".into());
        }
        Ok(decoded)
    }

    fn verify_workspace_focus(&mut self, out: &Path, place: &Path) -> Result<()> {
        self.click(c"explore", false)?;
        self.shot(out, "system-root")?;
        let prefix = self.bounds(c"statusKind");
        if self.get("kind").is_empty()
            || prefix.r <= prefix.l
            || self.bounds(c"statusSummary").l <= prefix.r
        {
            return Err("状态栏来源和计数未正确排布".into());
        }
        self.command(Command::new("bench"))?;
        self.shot(out, "workspace")?;
        self.command(Command::new("new"))?;
        self.shot(out, "empty-draft")?;
        self.click(c"rename", false)?;
        if !self.editing || self.ui.input(c"editName") != self.get("rootName") {
            return Err("工具栏未定位到新草稿".into());
        }
        self.ui.set(c"newName", &"交付")?;
        self.click(c"confirmEdit", false)?;
        self.command(Command {
            paths: vec![place.join("Notes.txt"), place.join("图标.png")],
            ..Command::new("add")
        })?;
        self.wait_ready()?;
        self.command(Command::new("select"))?;
        self.wait_ready()?;
        self.click(c"rename", false)?;
        if !self.editing || self.ui.input(c"editName") != self.get("name") {
            return Err("焦点回到文件后仍在重命名草稿".into());
        }
        self.command(Command::new("cancelEdit"))?;
        let id = self.view["tab"].as_u64().unwrap_or_default() as usize;
        let i = self.view["tree"]
            .as_array()
            .and_then(|nodes| nodes.iter().position(|n| n["tab"] == true && n["id"] == id))
            .ok_or("未找到草稿节点")?;
        self.click(&std::ffi::CString::new(format!("nameHit{i}"))?, false)?;
        self.shot(out, "selected-root")?;
        if self.view["selected"] != 1 || self.file_focus != FileFocus::Root(id) {
            return Err("左侧焦点与列表选区未分离".into());
        }

        unsafe {
            (self.ui.api.debug_click)(self.ui.win, self.ui.find(c"copyFiles"));
        }
        let Some(Event::Action(copy)) = events::pop() else {
            return Err("草稿复制按钮未启用".into());
        };
        self.command(*copy)?;
        let files = self.copied_paths()?;
        if files.len() != 1
            || !files[0].ends_with("交付.zip")
            || foldarc_core::catalog::Catalog::open(&files[0], "", &Cancel::default())?.len() != 2
            || !self.is("draft")
            || !self.is("dirty")
        {
            return Err(format!("草稿复制目标不正确 {files:?}").into());
        }
        let pasted = place.join("交付.zip");
        fs::copy(&files[0], &pasted)?;
        foldarc_core::catalog::Catalog::open(&pasted, "", &Cancel::default())?
            .verify("", &Cancel::default())?;

        // Right-clicking another root must not borrow the active draft's settings.
        self.ui.set(c"secret", &"draft-one")?;
        self.command(Command::new("new"))?;
        self.wait_ready()?;
        self.ui.set(c"secret", &"draft-two")?;
        self.command(Command {
            id,
            ..Command::new("copyWorkspaceRoot")
        })?;
        let background = self.copied_paths()?;
        let cancel = Cancel::default();
        if background.len() != 1
            || !background[0].ends_with("交付.zip")
            || self.view["tab"] == id
            || self.ui.input(c"secret") != "draft-two"
        {
            return Err("复制后台草稿影响了当前草稿".into());
        }
        let copy = foldarc_core::catalog::Catalog::open(&background[0], "draft-one", &cancel)?;
        if !copy.info(0).encrypted || copy.verify("draft-one", &cancel).is_err() {
            return Err("复制后台草稿未保留加密设置".into());
        }
        self.command(Command::new("remove"))?;
        self.wait_ready()?;
        self.command(Command {
            id,
            ..Command::new("switch")
        })?;
        self.wait_ready()?;
        self.click(c"remove", false)?;
        if !self.dialog.as_ref().is_some_and(|d| d.destructive) {
            return Err("放弃草稿没有提示".into());
        }
        self.shot(out, "discard-root")?;
        self.command(Command::new("esc"))?;
        self.command(Command::new("remove"))?;
        self.command(Command {
            id: 1,
            ..Command::new("answer")
        })?;
        self.wait_ready()?;
        if !self.is("desk") || !place.join("Notes.txt").exists() {
            return Err("移出工作台误操作了包内文件或源文件".into());
        }
        Ok(())
    }

    fn verify_releases(&mut self, out: &Path) -> Result<()> {
        self.click(c"tab6", false)?;
        self.shot(out, "release-list")?;
        for (i, entry) in crate::releases::entries().iter().enumerate() {
            let name = std::ffi::CString::new(format!("releaseRow{i}"))?;
            self.click_release(&name)?;
            if !self.release_detail {
                return Err(format!("版本记录未展开 {name:?}").into());
            }
            if i == 0 {
                self.shot(out, "release-current")?;
                self.command(Command::new("esc"))?;
            } else {
                if entry.has_builds() {
                    self.shot(out, "release-history")?;
                }
                self.click(c"releaseBack", false)?;
            }
            if self.release_detail || !self.settings || self.section != 6 {
                return Err("没有返回关于页".into());
            }
        }
        unsafe {
            (self.ui.api.debug_scroll_set)(self.ui.find(c"aboutScroll"), 0.);
        }
        self.verify_error_banner(out, "settings-error")?;
        self.click(c"tab0", false)?;
        Ok(())
    }
}
