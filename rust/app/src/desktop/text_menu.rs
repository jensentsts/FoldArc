//! Text controls take precedence over list, dialog and gallery commands.
use super::Window;
use foldarc_core::catalog::Result;
use serde_json::json;
use windows_sys::Win32::UI::{
    Input::KeyboardAndMouse::{GetKeyState, VK_APPS, VK_F10, VK_SHIFT},
    WindowsAndMessaging::{MSG, WM_KEYDOWN, WM_RBUTTONUP},
};

/// Matches FoldArcTextState in src/windows/text_context.cpp.
#[repr(C)]
#[derive(Default)]
pub(super) struct State {
    x: f32,
    y: f32,
    read_only: i32,
    secret: i32,
    undo: i32,
    redo: i32,
    selected: i32,
    paste: i32,
    has_text: i32,
}

impl Window {
    pub(super) fn text_context(&mut self, msg: &MSG) -> Result<bool> {
        let keyboard = match msg.message {
            WM_RBUTTONUP => false,
            WM_KEYDOWN if msg.wParam as u16 == VK_APPS => true,
            WM_KEYDOWN
                if msg.wParam as u16 == VK_F10 && unsafe { GetKeyState(VK_SHIFT.into()) < 0 } =>
            {
                true
            }
            _ => return Ok(false),
        };
        let (x, y) = self.pointer_xy(msg);
        let mut state = State {
            x,
            y,
            ..State::default()
        };
        self.text_target = unsafe {
            (self.ui.api.foldarc_text_target)(self.ui.win, &mut state, keyboard.into(), 0)
        };
        if self.text_target == 0 {
            return Ok(false);
        }
        self.context_target = None;
        self.ui.set(
            c"editMenu",
            &json!({
                "writable":state.read_only == 0, "copy":state.secret == 0,
                "cut":state.read_only == 0 && state.secret == 0,
                "undo":state.undo != 0, "redo":state.redo != 0, "selected":state.selected != 0,
                "paste":state.paste != 0, "hasText":state.has_text != 0
            }),
        )?;
        unsafe {
            let menu = (self.ui.api.page_menu)(self.ui.page, c"editPopup".as_ptr());
            if menu == 0 {
                return Err("未加载文本菜单".into());
            }
            (self.ui.api.menu_show)(self.ui.win, menu, state.x, state.y);
        }
        Ok(true)
    }

    pub(super) fn apply_text_edit(&mut self, key: usize) {
        let target = std::mem::take(&mut self.text_target);
        if target != 0
            && let Ok(key) = i32::try_from(key)
        {
            unsafe {
                (self.ui.api.foldarc_text_command)(self.ui.win, target, key, 0);
            }
        }
    }
}
