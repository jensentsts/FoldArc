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
