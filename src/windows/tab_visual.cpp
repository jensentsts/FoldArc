// A tab is lifted from its own rendered surface. No desktop capture, file
// reads, shell icon resolution or UI layout work is needed on pointer moves.
#include "tab_visual.h"
#include <shellscalingapi.h>
#include <algorithm>
#include <array>
#include <cmath>
#include <cstdint>
#pragma comment(lib, "Shcore.lib")

namespace {
struct Box { float left, top, right, bottom; };
int px(int dips, UINT dpi) { return MulDiv(dips, dpi, 96); }
RECT pixels(const Box& box, UINT dpi) {
    auto at = [dpi](float v) { return LONG(std::lround(v * dpi / 96.f)); };
    return {at(box.left), at(box.top), at(box.right), at(box.bottom)};
}
struct Display {
    UINT dpi = 96;
    RECT work{};
    explicit Display(POINT p) {
        HMONITOR monitor = MonitorFromPoint(p, MONITOR_DEFAULTTONEAREST);
        MONITORINFO info{sizeof(info)};
        if (GetMonitorInfoW(monitor, &info)) work = info.rcWork;
        UINT dx{}, dy{};
        if (SUCCEEDED(GetDpiForMonitor(monitor, MDT_EFFECTIVE_DPI, &dx, &dy)) && dx)
            dpi = dx;
    }
};

struct Image {
    HDC dc{};
    HBITMAP dib{};
    HGDIOBJ previous{};
    DWORD* bits{};
    int width{}, height{};
    Image() = default;
    Image(const Image&) = delete;
    Image& operator=(const Image&) = delete;
    ~Image() { clear(); }
    void clear() {
        if (previous) SelectObject(dc, previous);
        if (dib) DeleteObject(dib);
        if (dc) DeleteDC(dc);
        dc = nullptr; dib = nullptr; previous = nullptr; bits = nullptr;
        width = height = 0;
    }
    bool create(int w, int h) {
        clear();
        if (w <= 0 || h <= 0 || int64_t(w) * h > 24 * 1024 * 1024) return false;
        BITMAPINFO info{};
        auto& b = info.bmiHeader;
        b.biSize = sizeof(b); b.biWidth = w; b.biHeight = -h;
        b.biPlanes = 1; b.biBitCount = 32; b.biCompression = BI_RGB;
        dc = CreateCompatibleDC(nullptr);
        if (!dc) return false;
        dib = CreateDIBSection(dc, &info, DIB_RGB_COLORS, reinterpret_cast<void**>(&bits), nullptr, 0);
        if (!dib) { clear(); return false; }
        previous = SelectObject(dc, dib);
        if (!previous) { clear(); return false; }
        width = w; height = h;
        SetStretchBltMode(dc, HALFTONE);
        SetBrushOrgEx(dc, 0, 0, nullptr);
        return true;
    }
    bool capture(HWND host) {
        RECT r{};
        return GetClientRect(host, &r) && create(r.right, r.bottom) &&
               PrintWindow(host, dc, PW_CLIENTONLY | PW_RENDERFULLCONTENT);
    }
    bool extract(const Image& from, RECT r, int limit) {
        RECT valid{0, 0, from.width, from.height};
        if (!IntersectRect(&r, &valid, &r)) return false;
        int w = r.right - r.left, h = r.bottom - r.top;
        int dest = (std::min)(limit, w);
        if (!create(dest, MulDiv(h, dest, w))) return false;
        return StretchBlt(dc, 0, 0, width, height, from.dc, r.left, r.top, w, h, SRCCOPY);
    }
    void draw(const Image& img, int x, int y, int w, int h) {
        if (img.dc) StretchBlt(dc, x, y, w, h, img.dc, 0, 0, img.width, img.height, SRCCOPY);
    }
    void roundEdges(int radius) {
        GdiFlush();
        for (int y = 0; y < height; ++y) {
            for (int x = 0; x < width; ++x) {
                int dx = (std::max)(0, radius - (std::min)(x, width - 1 - x));
                int dy = (std::max)(0, radius - (std::min)(y, height - 1 - y));
                auto& pixel = bits[y * width + x];
                pixel = dx * dx + dy * dy > radius * radius ? 0 : (pixel | 0xff000000u);
            }
        }
    }
};

// Bound the cost of hidden tabs. Never substitute the currently active
// directory for an unrelated tab. No pixels are written to disk.
struct Sample { UINT_PTR id{}; Image content; };
struct Visual {
    HWND host{}, window{};
    UINT_PTR id{};
    UINT sourceDpi{}, drawnDpi{};
    bool expanded{};
    Image header;
    std::array<Sample, 8> cached{};
    size_t next{};
    Sample& sample(UINT_PTR key) {
        for (auto& entry : cached)
            if (entry.id == key) return entry;
        auto& entry = cached[next++ % cached.size()];
        entry.id = key; entry.content.clear();
        return entry;
    }
    void close() {
        if (window) DestroyWindow(window);
        window = nullptr; id = 0; drawnDpi = 0;
        header.clear();
    }
    void reset() {
        close();
        for (auto& item : cached) { item.id = 0; item.content.clear(); }
        host = nullptr;
    }
    void prepare(HWND owner) {
        if (host != owner) { reset(); host = owner; }
        sourceDpi = GetDpiForWindow(host);
    }
    void remember(const Image& frame, UINT_PTR key, const Box& body) {
        RECT r = pixels(body, sourceDpi);
        r.bottom = (std::min)(r.bottom, r.top + (r.right - r.left) * 2 / 3);
        if (r.right > r.left && r.bottom > r.top)
            sample(key).content.extract(frame, r, 360);
    }
    bool begin(UINT_PTR key, const Box& tab, const Box* body) {
        close();
        Image frame;
        if (!frame.capture(host) || !header.extract(frame, pixels(tab, sourceDpi), 1024))
            return false;
        if (body) remember(frame, key, *body);
        window = CreateWindowExW(WS_EX_TOOLWINDOW | WS_EX_TOPMOST | WS_EX_LAYERED |
                                 WS_EX_TRANSPARENT | WS_EX_NOACTIVATE,
                                 L"STATIC", L"", WS_POPUP | SS_BITMAP, 0, 0, 1, 1,
                                 host, nullptr, GetModuleHandleW(nullptr), nullptr);
        if (!window) return false;
        id = key;
        SetPropW(window, L"FoldArc.TabPreview", host);
        return true;
    }
    void move(const foldarc::DropPoint& point) {
        Display dest(point.screen);
        const bool large = point.detach();
        const auto& content = sample(id).content;
        const auto dpi = dest.dpi;
        const int edge = (std::max)(1, px(1, dpi));
        int tabW = MulDiv(header.width, dpi, sourceDpi);
        int tabH = MulDiv(header.height, dpi, sourceDpi);
        int w = large ? (std::max)(tabW, px(206, dpi)) : tabW;
        int h = large && content.width ? std::clamp(MulDiv(w, content.height, content.width),
                                                   px(48, dpi), px(134, dpi)) : 0;
        SIZE size{w + edge * 2, tabH + h + edge * 2};
        int pad = px(14, dpi);
        auto offset = [pad](LONG cursor, LONG start, LONG end, LONG extent) {
            LONG at = cursor + pad;
            if (at + extent > end) at = cursor - extent - pad;
            return (std::max)(start, (std::min)(at, end - extent));
        };
        POINT origin{offset(point.screen.x, dest.work.left, dest.work.right, size.cx),
                     offset(point.screen.y, dest.work.top, dest.work.bottom, size.cy)};
        if (drawnDpi == dpi && expanded == large) {
            SetWindowPos(window, HWND_TOPMOST, origin.x, origin.y, 0, 0,
                         SWP_NOSIZE | SWP_NOACTIVATE | SWP_NOSENDCHANGING);
            return;
        }
        Image card;
        if (!card.create(size.cx, size.cy)) return;
        COLORREF bg = GetPixel(header.dc, header.width / 2, 1);
        int light = GetRValue(bg) * 3 + GetGValue(bg) * 6 + GetBValue(bg);
        RECT all{0, 0, size.cx, size.cy};
        auto fill = [&](RECT rect, COLORREF color) {
            HBRUSH brush = CreateSolidBrush(color);
            FillRect(card.dc, &rect, brush); DeleteObject(brush);
        };
        fill(all, light < 1280 ? RGB(100, 108, 118) : RGB(163, 176, 192));
        fill({edge, edge, edge + w, edge + tabH}, bg);
        card.draw(header, edge, edge, tabW, tabH);
        if (h) card.draw(content, edge, edge + tabH, w, h);
        card.roundEdges(px(7, dpi));
        POINT zero{};
        BLENDFUNCTION blend{AC_SRC_OVER, 0, 245, AC_SRC_ALPHA};
        if (UpdateLayeredWindow(window, nullptr, &origin, &size, card.dc, &zero, 0, &blend, ULW_ALPHA)) {
            drawnDpi = dpi; expanded = large;
            ShowWindow(window, SW_SHOWNOACTIVATE);
        }
    }
};
thread_local Visual visual;
} // namespace

namespace foldarc {
void endTabVisual(HWND host) noexcept {
    if (visual.host == host) visual.reset();
}

void placeTabWindow(HWND host, POINT point) noexcept {
    Display target(point);
    RECT r{};
    UINT old = GetDpiForWindow(host);
    if (!old || !GetWindowRect(host, &r)) return;
    auto area = target.work;
    int w = (std::min)(int(area.right - area.left), MulDiv(r.right - r.left, target.dpi, old));
    int h = (std::min)(int(area.bottom - area.top), MulDiv(r.bottom - r.top, target.dpi, old));
    if (w <= 0 || h <= 0) return;
    LONG x = std::clamp(point.x - px(78, target.dpi), area.left, area.right - w);
    LONG y = std::clamp(point.y - px(18, target.dpi), area.top, area.bottom - h);
    // Moving the HWND across displays synchronously invokes WM_DPICHANGED.
    // Let the framework scale the old rectangle once before constraining the
    // result to rcWork. Supplying the scaled dimensions on that move doubles it.
    constexpr UINT flags = SWP_NOZORDER | SWP_NOACTIVATE;
    if (old != target.dpi)
        SetWindowPos(host, nullptr, x, y, 0, 0, flags | SWP_NOSIZE);
    SetWindowPos(host, nullptr, x, y, w, h, flags);
}
} // namespace foldarc

extern "C" __declspec(dllexport) void ui_foldarc_tab_preview(
    HWND host, LPARAM pos, UINT_PTR key, const Box* tab, const Box* body) noexcept {
    if (!tab) {
        if (visual.host == host) visual.close();
        return;
    }
    visual.prepare(host);
    if (visual.id != key || !visual.window) {
        if (!visual.begin(key, *tab, body)) return;
    }
    visual.move(foldarc::tabTarget(host, pos));
}

extern "C" __declspec(dllexport) void ui_foldarc_tab_remember(
    HWND host, UINT_PTR key, const Box* body) noexcept {
    if (!body || !IsWindowVisible(host) || IsIconic(host)) return;
    visual.prepare(host);
    Image frame;
    if (frame.capture(host)) visual.remember(frame, key, *body);
}
