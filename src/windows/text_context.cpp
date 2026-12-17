// Private bridge to the pinned Core UI editor. No text, clipboard contents or
// raw widget pointers cross the ABI. The menu and keyboard share EditKey.
#include "ui_core.h"
#include "ui_context.h"
#include "ui_window.h"
#include "controls.h"
#include "measure_context.h"
#include <algorithm>

namespace ui {
struct FoldArcTextState {
    float x, y; // client DIPs in, menu anchor out
    int readOnly, secret, undo, redo, selected, paste, hasText;
};

struct FoldArcTextActions {
    // Match the renderer scope used during keyboard and pointer dispatch.
    MeasureContext measure;
    MeasureContext* previous = g_activeMeasureContext;
    explicit FoldArcTextActions(UiWindowImpl* win) {
        measure.BindRenderer(&win->GetRenderer());
        g_activeMeasureContext = &measure;
    }
    ~FoldArcTextActions() { g_activeMeasureContext = previous; }

    static bool active(UiWindowImpl* win, Widget* w) {
        if (!w || w != win->FocusedWidget()) return false;
        for (auto* p = w; p; p = p->Parent()) {
            if (!p->visible || !p->enabled) return false;
            if (p == win->Root().get()) return true;
        }
        return false;
    }
    static bool secret(TextInputWidget& t, bool secretDialog) {
        // A temporary reveal does not make a password exportable.
        return t.password || t.id == "pwd" || t.id == "secret" || t.id == "keyInput" ||
               (secretDialog && t.id == "editInput");
    }
    static bool secret(TextAreaWidget&, bool) { return false; }
    int position(TextInputWidget& t, float x, float) { return t.CharIndexFromX(measure, x); }
    int position(TextAreaWidget& t, float x, float y) { return t.HitTestPosFromXY(x, y); }

    template<class T>
    UiWidget target(UiWindowImpl* win, T& t, FoldArcTextState& s, bool keyboard, bool dialog) {
        if (!t.enabled) return 0;
        auto keep = t.shared_from_this();
        if (!keyboard && win->FocusedWidget() != &t) win->FocusWidget(&t);
        if (!active(win, &t)) return 0;
        if (keyboard) {
            D2D1_RECT_F caret{};
            if (!t.GetCaretRect(&caret)) caret = t.rect;
            s.x = (std::clamp)(caret.left, t.rect.left, t.rect.right);
            s.y = (std::clamp)(caret.bottom, t.rect.top, t.rect.bottom);
        } else if (!t.HasSelection()) {
            t.ClearSelection();
            t.cursorPos_ = position(t, s.x, s.y);
            t.ResetCaretBlink();
            win->Invalidate();
        }
        s.readOnly = t.readOnly;
        s.secret = secret(t, dialog);
        s.undo = !s.readOnly && t.undo_.UndoCount() != 0;
        s.redo = !s.readOnly && t.undo_.RedoCount() != 0;
        s.selected = t.HasSelection();
        s.paste = !s.readOnly && IsClipboardFormatAvailable(CF_UNICODETEXT);
        s.hasText = !t.Text().empty();
        auto& handles = GetContext().handles;
        auto h = handles.FindHandle(&t);
        return h ? h : handles.Insert(keep);
    }

    template<class T>
    bool apply(T& t, int key, bool dialog) {
        // A menu click can arrive after focus, selection or permissions changed.
        switch (key) {
        case 'Z': if (t.readOnly || !t.undo_.UndoCount()) return false; break;
        case 'Y': if (t.readOnly || !t.undo_.RedoCount()) return false; break;
        case 'V': if (t.readOnly || !IsClipboardFormatAvailable(CF_UNICODETEXT)) return false; break;
        case 'X': if (t.readOnly) return false; [[fallthrough]];
        case 'C': if (!t.HasSelection() || secret(t, dialog)) return false; break;
        case VK_DELETE: if (t.readOnly || !t.HasSelection()) return false; break;
        case 'A': if (t.Text().empty()) return false; break;
        default: return false;
        }
        return t.EditKey(key, key != VK_DELETE, false);
    }
};
} // namespace ui

extern "C" UI_API UiWidget ui_foldarc_text_target(
    UiWindow id, ui::FoldArcTextState* state, int keyboard, int secretDialog) {
    auto* win = ui::GetContext().GetWindow(id);
    if (!win || !win->Root() || !state) return 0;
    auto* hit = keyboard ? win->FocusedWidget() : win->Root()->HitTest(state->x, state->y);
    if (auto* t = dynamic_cast<ui::TextInputWidget*>(hit))
        return ui::FoldArcTextActions(win).target(win, *t, *state, keyboard, secretDialog);
    if (auto* t = dynamic_cast<ui::TextAreaWidget*>(hit))
        return ui::FoldArcTextActions(win).target(win, *t, *state, keyboard, secretDialog);
    return 0;
}

extern "C" UI_API int ui_foldarc_text_command(
    UiWindow id, UiWidget expected, int key, int secretDialog) {
    auto* win = ui::GetContext().GetWindow(id);
    auto widget = ui::GetContext().handles.Lookup(expected);
    if (!win || !ui::FoldArcTextActions::active(win, widget.get())) return 0;
    ui::FoldArcTextActions actions(win);
    bool ok = false;
    if (auto* t = dynamic_cast<ui::TextInputWidget*>(widget.get()))
        ok = actions.apply(*t, key, secretDialog);
    if (auto* t = dynamic_cast<ui::TextAreaWidget*>(widget.get()))
        ok = actions.apply(*t, key, secretDialog);
    if (ok) win->Invalidate();
    return ok;
}
