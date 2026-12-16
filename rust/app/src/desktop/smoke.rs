//! Headless check of the shipping renderer, not a second mock UI.
//! Every write goes to a newly created directory. No global input injection.
use super::*;
use std::ffi::CStr;
use std::fs;
use std::os::windows::ffi::OsStrExt;
use std::path::Path;
use std::time::{Duration, Instant};

pub(super) fn check(out: &Path) -> Result<()> {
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
    app.shot(out, "home")?;
    app.click(c"explore", false)?;
    if !app.is("computer") {
        return Err("首页跳转失败".into());
    }
    app.command(Command::open(vec![place.clone()]))?;
    app.wait_ready()?;
    if app.view["count"] != 3 {
        return Err("示例目录读取失败".into());
    }
    app.shot(out, "directory")?;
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
    if app
        .hit("rows", 314.0, 200.0, false)
        .is_none_or(|v| v["name"] != "设计稿")
    {
        return Err(format!("列表命中失败 {:?}", app.child(c"files", "hit0")).into());
    }
    let _test_target = ole::Registration::register(app.ui.hwnd)?;
    let _test_data = fileops::data(&[place.join("Notes.txt"), place.join("图标.png")])?;

    unsafe {
        (app.ui.api.debug_click_at)(app.ui.win, 314.0, 200.0);
    }
    app.wait_ready()?;
    if app.view["selected"] != 1 {
        return Err("单击目录失败".into());
    }
    unsafe {
        (app.ui.api.debug_double_click_at)(app.ui.win, 314.0, 200.0);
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
    app.click(c"all", false)?;
    app.click(c"compress", false)?;
    if !app.is("archive") || !app.is("dirty") {
        return Err("创建草稿失败".into());
    }
    app.shot(out, "draft")?;
    let draft = app.view["tab"].as_u64().unwrap() as usize;
    app.command(Command {
        value: "10M".into(),
        ..Command::new("setVolume")
    })?;
    app.ui.set(c"destination", &"交付.zip")?;
    app.ui.set(c"secret", &"form-one")?;
    app.command(Command::new("new"))?;
    app.wait_ready()?;
    if !app.ui.input(c"secret").is_empty() || app.volume != 0 {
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
    app.click(c"readOnly", false)?;
    if app.is("locked") {
        return Err("只读开关无效".into());
    }
    app.click(c"readOnly", false)?;
    app.command(Command::new("settings"))?;
    app.shot(out, "settings")?;
    app.click(c"lang1", false)?;
    app.shot(out, "english")?;
    app.click(c"lang2", false)?;
    app.shot(out, "japanese")?;
    app.click(c"lang0", false)?;
    app.click(c"tab2", false)?;
    app.shot(out, "images")?;
    app.click(c"tab4", false)?;
    app.shot(out, "preview-settings")?;
    let scale = || unsafe { (app.ui.api.gh_img_view_get_zoom)(app.ui.find(c"demoCanvas")) };
    let start = scale();
    app.click(c"demoLarger", false)?;
    if unsafe { (app.ui.api.gh_img_view_get_zoom)(app.ui.find(c"demoCanvas")) } <= start {
        return Err("缩放示例没有生效".into());
    }
    app.click(c"demoReset", false)?;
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
    app.click(c"p2settings", false)?;
    app.shot(out, "station-options")?;
    app.click(c"Storage1", false)?;
    if app.cfg["Storage"] != 1 {
        return Err("插件存放方式未保存".into());
    }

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
    if !app.is("ShelfTop") || app.view["count"] != 1 {
        return Err("压缩包未放入中转站".into());
    }
    app.shot(out, "station")?;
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
    app.command(Command {
        value: "engineering".into(),
        ..Command::new("pluginToggle")
    })?;
    if providers::select("board.dxf", &app.cfg).is_some() {
        return Err("文件预览开关未停用工程图".into());
    }
    app.click(c"tab5", false)?;
    app.command(Command {
        value: "engineering".into(),
        ..Command::new("pluginToggle")
    })?;
    if providers::select("board.dxf", &app.cfg).is_none() {
        return Err("插件开关未启用工程图".into());
    }
    app.ui.check()
}

impl Window {
    fn wait_ready(&mut self) -> Result<()> {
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
            if self.pending.is_none() {
                return Ok(());
            }
            if start.elapsed() > Duration::from_secs(15) {
                return Err("等待后台任务超时".into());
            }
            std::thread::sleep(Duration::from_millis(2));
        }
    }
    fn click(&mut self, id: &CStr, double: bool) -> Result<()> {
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
    fn shot(&mut self, out: &Path, stem: &str) -> Result<()> {
        self.wait_ready()?;
        self.ui.paint();
        let path = out.join(format!("{stem}.png"));
        let wide: Vec<u16> = path.as_os_str().encode_wide().chain([0]).collect();
        if unsafe { (self.ui.api.debug_screenshot)(self.ui.win, wide.as_ptr()) } != 0 {
            return Err(format!("无法截图 {stem}").into());
        }
        Ok(())
    }
}
