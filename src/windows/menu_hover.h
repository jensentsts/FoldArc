#pragma once
#include "extension_menu.h"
#include "controls.h"
#include <commctrl.h>
#pragma comment(lib, "comctl32.lib")

namespace foldarc::popup {
inline constexpr UINT_PTR fetchTimer = 54;
inline bool attr(const ui::MenuItem &item, const char *key) {
    for (const auto &a : item.attrs)
        if (a.first == key && a.second == "true")
            return true;
    return false;
}
inline std::wstring caption(const ui::MenuItem &item) {
    if (!attr(item, "data-toolbar"))
        return {};
    for (const auto &a : item.attrs)
        if (a.first == "title" && !a.second.empty()) {
            const auto &s = a.second;
            int n = MultiByteToWideChar(CP_UTF8, 0, s.data(), int(s.size()), nullptr, 0);
            std::wstring result(n, L' ');
            MultiByteToWideChar(CP_UTF8, 0, s.data(), int(s.size()), result.data(), n);
            return result;
        }
    return {};
}
struct Hint {
    HWND tip{};
    std::wstring title;
    void close() {
        if (tip)
            DestroyWindow(tip);
        tip = nullptr;
    }
    void show(HWND owner, const ui::MenuItem *item) {
        close();
        if (!item || (title = caption(*item)).empty())
            return;
        tip =
            CreateWindowExW(WS_EX_TOPMOST | WS_EX_NOACTIVATE | WS_EX_TRANSPARENT, TOOLTIPS_CLASSW, nullptr,
                            WS_POPUP | TTS_ALWAYSTIP | TTS_NOPREFIX, CW_USEDEFAULT, CW_USEDEFAULT,
                            CW_USEDEFAULT, CW_USEDEFAULT, owner, nullptr, GetModuleHandleW(nullptr), nullptr);
        if (!tip)
            return;
        TOOLINFOW t{sizeof(t)};
        t.hwnd = owner;
        t.uFlags = TTF_TRACK | TTF_TRANSPARENT;
        t.uId = 1;
        t.lpszText = title.data();
        SendMessageW(tip, TTM_ADDTOOLW, 0, reinterpret_cast<LPARAM>(&t));
        POINT p{};
        GetCursorPos(&p);
        SendMessageW(tip, TTM_TRACKPOSITION, 0,
                     MAKELPARAM(p.x, p.y + MulDiv(20, GetDpiForWindow(owner), 96)));
        SendMessageW(tip, TTM_TRACKACTIVATE, TRUE, reinterpret_cast<LPARAM>(&t));
    }
};
inline thread_local Hint hint;

// Called only on the overlay thread. Populate on the first actual expansion.
// Keep the complete native menu available while a slow handler initializes.
struct Fetch {
    HWND owner{};
    std::shared_ptr<extensions::Session> session;
    int index{};
    unsigned ticks{};
    void cancel(HWND hwnd) {
        if (owner != hwnd)
            return;
        KillTimer(owner, fetchTimer);
        session.reset();
        owner = nullptr;
    }
    void begin(HWND hwnd, int row) {
        if (owner)
            cancel(owner);
        session = extensions::start();
        if (!session)
            return;
        owner = hwnd;
        index = row;
        ticks = 0;
        SetTimer(owner, fetchTimer, 60, nullptr);
    }
    bool ready(HWND hwnd) {
        if (!session || owner != hwnd)
            return false;
        if (InterlockedCompareExchange(&session->data->state, 1, 1) == 1)
            return true;
        if (++ticks >= 75 || WaitForSingleObject(session->process, 0) == WAIT_OBJECT_0)
            cancel(hwnd);
        return false;
    }
};
inline thread_local Fetch fetch;

inline void populate(ui::ContextMenu &menu, const std::shared_ptr<extensions::Session> &source) {
    const auto &data = *source->data;
    const auto limit = (std::min)(extensions::slots, 13);
    auto labelFor = [](const std::wstring &title) {
        auto label = std::make_shared<ui::LabelWidget>(title);
        // Align names with the full-menu command's text and icon gutter.
        label->padL = 34;
        label->padR = 8;
        label->maxW = 310;
        return label;
    };
    auto *dest = &menu;
    ui::ContextMenuPtr more;
    for (int i = 0; i < data.count && i < extensions::slots; ++i) {
        if (i == limit) {
            more = std::make_shared<ui::ContextMenu>();
            menu.AddSubmenu(labelFor(L"其他扩展"), more);
            dest = more.get();
        }
        auto &row = data.rows[i];
        std::wstring title(row.title, wcsnlen_s(row.title, 160));
        auto pos = title.find(L'\t');
        if (pos != title.npos)
            title.resize(pos);
        // Shell labels may include accelerator hints, or && for a literal &.
        for (size_t k = 0; (k = title.find(L'&', k)) != title.npos;) {
            if (k && title[k - 1] == L'(' && k + 2 < title.size() && title[k + 2] == L')') {
                title.erase(--k, 4);
            } else {
                title.erase(k, 1);
                if (k < title.size() && title[k] == L'&')
                    ++k;
            }
        }
        if (row.nested)
            title += L"…";
        dest->AddItemContent(40000 + i, L"", labelFor(title));
        dest->SetLastItemAction([source, i] { source->invoke(i); });
    }
}
} // namespace foldarc::popup
