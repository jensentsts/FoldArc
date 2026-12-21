#include "ui_core.h"
#include "ui_context.h"
#include "ui_window.h"
#include "../native/file_details.h"

namespace {
using namespace foldarc::facts;
struct Inspector {
    UiWindow window{};
    UiPage page{};
    std::weak_ptr<ui::Widget> root;
    Reader reader;
    UINT_PTR timer{};
    void stop() {
        if (timer)
            KillTimer(nullptr, timer);
        timer = 0;
    }
    ~Inspector() { stop(); }
};
thread_local Inspector inspector;
void append(std::string &out, const std::string &value) {
    out += '"';
    for (unsigned char ch : value) {
        if (ch == '"' || ch == '\\')
            out += '\\';
        if (ch >= 32)
            out += char(ch);
    }
    out += '"';
}
void CALLBACK poll(HWND, UINT, UINT_PTR timer, DWORD) {
    auto &p = inspector;
    if (!timer || p.timer != timer)
        return;
    auto rows = p.reader.take();
    if (!rows)
        return;
    p.stop();
    auto *win = ui::GetContext().GetWindow(p.window);
    if (!win || !win->Root() || win->Root() != p.root.lock())
        return;
    std::string out = "[";
    for (auto &row : *rows) {
        if (out.size() > 1)
            out += ',';
        out += "{\"label\":";
        append(out, row.first);
        out += ",\"value\":";
        append(out, row.second);
        out += '}';
    }
    out += ']';
    ui_page_set_json(p.page, "fileFacts", out.c_str());
    ui_window_relayout(p.window);
    ui_window_invalidate(p.window);
}
} // namespace
extern "C" UI_API void ui_foldarc_details(UiWindow id, UiPage page, const wchar_t *path) noexcept {
    auto &p = inspector;
    try {
        auto *win = ui::GetContext().GetWindow(id);
        if (!win || !win->Root())
            return;
        bool changed = win->Root() != p.root.lock();
        if (changed)
            p.reader.request({});
        if (!p.reader.request(path ? path : L"") && !changed)
            return;
        p.stop();
        p.window = id;
        p.page = page;
        p.root = win->Root();
        ui_page_set_json(page, "fileFacts", "[]");
        if (path && *path)
            p.timer = SetTimer(nullptr, 0, 60, poll);
    } catch (...) {
        p.stop();
    }
}
