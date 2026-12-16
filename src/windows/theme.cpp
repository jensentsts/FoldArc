// FoldArc extension for Core UI 1.9.0 (MIT). Let Core UI resolve each theme
// once, then animate only the paint properties that changed. No snapshots of
// documents, extra windows, layout passes or blocking loops.
#include "ui_core.h"
#include "ui_context.h"
#include "ui_window.h"
#include "theme.h"
#include <algorithm>
#include <chrono>
#include <cstring>
#include <type_traits>
#include <string>

// Never acquire an API handle for a repeated control. A virtual row may
// be rebound or destroyed on the next state update. This synchronous lookup
// is scoped to the mounted rows, and changes paint only, never layout.
extern "C" UI_API void ui_foldarc_row_hover(UiWidget rows, int64_t previous, int64_t current) {
    auto* root = ui::GetContext().handles.LookupRaw(rows);
    if (!root) return;
    const auto show = [root](int64_t id, float alpha) {
        if (id < 0) return;
        if (auto* tick = root->FindById("hoverTick" + std::to_string(id))) tick->opacity = alpha;
    };
    show(previous, 0.f);
    show(current, 1.f);
}

// The leading node of a virtual list is ephemeral too. Read its geometry
// without owning it, and without a search from the top of the window.
extern "C" UI_API UiRect ui_foldarc_child_rect(UiWidget parent, const char* id) {
    auto* root = ui::GetContext().handles.LookupRaw(parent);
    auto* w = root && id ? root->FindById(id) : nullptr;
    if (!w) return {};
    return {w->rect.left, w->rect.top, w->rect.right, w->rect.bottom};
}

namespace {
using Clock = std::chrono::steady_clock;

struct Paint {
    D2D1_COLOR_F background, text, border;
    static Paint read(const ui::Widget& w) {
        return {w.bgColor, w.css.fg, w.css.borderColor};
    }
    void apply(ui::Widget& w) const {
        w.bgColor = background;
        w.css.fg = text;
        w.css.borderColor = border;
    }
};

// Both Paint and the pinned theme::Colors consist of RGBA floats. Copy the
// representation instead of aliasing unrelated struct members as an array.
template<class T> T blend(const T& a, const T& b, float t) {
    static_assert(std::is_trivially_copyable_v<T> && sizeof(T) % sizeof(float) == 0);
    if (t >= 1) return b;
    float from[sizeof(T)/sizeof(float)], to[sizeof(T)/sizeof(float)];
    std::memcpy(from, &a, sizeof(T));
    std::memcpy(to, &b, sizeof(T));
    for (size_t i = 0; i < sizeof(T)/sizeof(float); ++i)
        from[i] += (to[i] - from[i]) * t;
    T out;
    std::memcpy(&out, from, sizeof(T));
    return out;
}

struct Change {
    std::weak_ptr<ui::Widget> widget;
    Paint from, to, last;
};

class ThemeFade final : public ui::Widget {
    std::vector<Change> changes;
    theme::Colors before{}, after{};
    Clock::time_point start;
    bool running = false;

    void collect(const ui::WidgetPtr& w) {
        if (!w->visible) return;
        changes.push_back({w, Paint::read(*w), {}, {}});
        for (const auto& c : w->Children()) collect(c);
    }

public:
    ThemeFade() { visible = false; hitTransparent = layoutPinned = true; }

    void begin(ui::UiWindowImpl& window, UiPage page, UiThemeMode mode) {
        // Restart from the colours that are actually on screen.
        running = false;
        changes.clear();
        before = theme::Current();
        collect(window.Root());
        ui_theme_set_mode(mode);
        ui_page_set_json(page, "night", mode == UI_THEME_DARK ? "true" : "false");
        after = theme::Current();
        changes.erase(std::remove_if(changes.begin(), changes.end(), [](Change& c) {
            auto w = c.widget.lock();
            if (!w) return true;
            c.last = c.to = Paint::read(*w);
            return std::memcmp(&c.from, &c.to, sizeof(Paint)) == 0;
        }), changes.end());
        start = Clock::now();
        running = true;
        TickAnimation();
        window.RegisterAnimatingWidget(this);
    }

    bool AnimationActive() const override { return running; }

    AnimTick TickAnimation() override {
        if (!running) return {false, false};
        const float x = std::min(1.f, std::chrono::duration<float>(Clock::now() - start).count() / .18f);
        const float t = x * x * (3.f - 2.f * x);
        theme::Current() = blend(before, after, t);
        for (auto& c : changes) {
            auto w = c.widget.lock();
            if (!w) continue;
            // A hover, selection or navigation may have changed the style.
            // A fresh style wins, even if the transition is still running.
            auto paint = Paint::read(*w);
            if (std::memcmp(&paint, &c.last, sizeof(Paint)) != 0) {
                c.widget.reset();
                continue;
            }
            c.last = blend(c.from, c.to, t);
            c.last.apply(*w);
        }
        running = x < 1.f;
        if (!running) changes.clear();
        return {true, running};
    }
};
}

extern "C" UI_API void ui_foldarc_theme_switch(UiWindow id, UiPage page, UiThemeMode mode) {
    auto window = ui::GetContext().GetWindow(id);
    if (!window || !window->Root()) return;
    for (const auto& child : window->Root()->Children()) {
        if (auto fade = dynamic_cast<ThemeFade*>(child.get())) {
            fade->begin(*window, page, mode);
            return;
        }
    }
    auto fade = std::make_shared<ThemeFade>();
    window->Root()->AddChild(fade);
    fade->begin(*window, page, mode);
}

extern "C" __declspec(dllexport) unsigned ui_foldarc_zoom(UiWidget w) {
    return unsigned(ui_gh_img_view_get_zoom(w) * 1000000.f + .5f);
}

// Thumbnail requests run in a short-lived child using memory streams.
// Interactive previews use a separate out-of-process COM server.
#include <winrt/Windows.Foundation.h>
#include <winrt/Windows.Storage.Streams.h>
#include <winrt/Windows.Data.Pdf.h>
#include <shlwapi.h>
#include <thumbcache.h>
#include <shlobj.h>
#include <cmath>
#include <lunasvg.h>
#include "preview_host.h"
#pragma comment(lib, "windowsapp.lib")
#pragma comment(lib, "shlwapi.lib")

extern "C" __declspec(dllexport) unsigned ui_foldarc_render(
    const wchar_t* ext, const uint8_t* data, uint32_t size, uint32_t index,
    uint32_t* info, uint8_t* out, uint32_t limit) try {
    // Reuse the renderer already linked by Core UI. Only the standalone
    // preview process receives the normalized, self-contained SVG document.
    if (ext && !wcscmp(ext, L".svg")) {
        auto doc = lunasvg::Document::loadFromData(reinterpret_cast<const char*>(data), size);
        if (!doc) return 0;
        double w = doc->width(), h = doc->height();
        if (!(w>0 && h>0 && w<=1e7 && h<=1e7)) return 0;
        double scale = (index ? 160.0 : 1920.0)/std::max(w,h);
        int width = std::max(1, int(std::round(w*scale)));
        int height = std::max(1, int(std::round(h*scale)));
        if (4ull*width*height > limit) return 0;
        auto image = doc->renderToBitmap(width, height);
        if (!image.data() || image.width()!=width || image.height()!=height) return 0;
        for (int y=0; y<height; ++y) {
            auto row = image.data()+y*image.stride();
            auto dst = out+y*width*4;
            for (int x=0; x<width*4; x+=4) {
                dst[x] = row[x+2]; dst[x+1] = row[x+1];
                dst[x+2] = row[x]; dst[x+3] = row[x+3];
            }
        }
        info[0]=1; info[1]=width; info[2]=height;
        return 4u*width*height;
    }
    winrt::init_apartment(winrt::apartment_type::multi_threaded);
    struct Apartment { ~Apartment(){ winrt::uninit_apartment(); } } apartment;
    if (ext) {
        wchar_t provider[80] = {};
        DWORD n = ARRAYSIZE(provider);
        CLSID cls{};
        if (FAILED(AssocQueryStringW(ASSOCF_NONE, ASSOCSTR_SHELLEXTENSION, ext,
            L"{e357fccd-a995-4576-b01f-234630154e96}", provider, &n)) ||
            FAILED(CLSIDFromString(provider, &cls))) return 0;
        winrt::com_ptr<IStream> stream;
        stream.attach(SHCreateMemStream(data, size));
        if (!stream) return 0;
        winrt::com_ptr<IInitializeWithStream> loader;
        if (FAILED(CoCreateInstance(cls, nullptr, CLSCTX_INPROC_SERVER | CLSCTX_LOCAL_SERVER,
            __uuidof(IInitializeWithStream), loader.put_void())) ||
            FAILED(loader->Initialize(stream.get(), STGM_READ))) return 0;
        auto thumbnail = loader.as<IThumbnailProvider>();
        HBITMAP bmp{};
        WTS_ALPHATYPE alpha{};
        if (FAILED(thumbnail->GetThumbnail(1600, &bmp, &alpha)) || !bmp) return 0;
        struct Bitmap { HBITMAP b; ~Bitmap(){ DeleteObject(b); } } cleanup{bmp};
        BITMAP b{};
        if (!GetObjectW(bmp, sizeof(b), &b) || b.bmWidth <= 0 || b.bmHeight <= 0 ||
            b.bmWidth > 4096 || b.bmHeight > 4096 || 4ull*b.bmWidth*b.bmHeight > limit) return 0;
        BITMAPINFO bi{};
        auto& h = bi.bmiHeader;
        h.biSize = sizeof(h); h.biWidth = b.bmWidth; h.biHeight = -b.bmHeight;
        h.biPlanes = 1; h.biBitCount = 32;
        auto dc = CreateCompatibleDC(nullptr);
        if (!dc) return 0;
        int rows = GetDIBits(dc, bmp, 0, b.bmHeight, out, &bi, DIB_RGB_COLORS);
        DeleteDC(dc);
        if (rows != b.bmHeight) return 0;
        info[0] = 1; info[1] = b.bmWidth; info[2] = b.bmHeight;
        auto bytes = 4 * b.bmWidth * b.bmHeight;
        for (int i=0; i<bytes; i+=4) {
            std::swap(out[i],out[i+2]);
            if (alpha != WTSAT_ARGB) out[i+3]=255;
        }
        return bytes;
    }
    using namespace winrt::Windows::Storage::Streams;
    using namespace winrt::Windows::Data::Pdf;
    InMemoryRandomAccessStream src, dst;
    DataWriter writer(src);
    writer.WriteBytes(winrt::array_view<const uint8_t>(data, data+size));
    writer.StoreAsync().get();
    writer.DetachStream();
    src.Seek(0);
    auto pdf = PdfDocument::LoadFromStreamAsync(src).get();
    info[0] = pdf.PageCount();
    if (index >= info[0]) return 0;
    auto page = pdf.GetPage(index);
    const auto sz = page.Size();
    if (!(sz.Width>0 && sz.Height>0 && std::isfinite(sz.Width) && std::isfinite(sz.Height))) return 0;
    const float scale = 2048.f / (std::max)(sz.Width,sz.Height);
    PdfPageRenderOptions opt;
    opt.DestinationWidth((std::max)(1u,unsigned(sz.Width*scale)));
    opt.DestinationHeight((std::max)(1u,unsigned(sz.Height*scale)));
    page.RenderToStreamAsync(dst, opt).get();
    page.Close();
    if (dst.Size()==0 || dst.Size()>limit) return 0;
    const auto bytes = uint32_t(dst.Size());
    dst.Seek(0);
    DataReader reader(dst);
    if (reader.LoadAsync(bytes).get()!=bytes) return 0;
    reader.ReadBytes(winrt::array_view<uint8_t>(out, out+bytes));
    return bytes;
} catch (...) { return 0; }
