// A page switch can hide a scroll view's parent without clearing the child's
// last layout. Click exactly on the old track through a real Core UI window.
#include <ui_core.h>

#include <cstdio>

static bool checkHiddenTrack(UiWindow window, int& clicks) {
    const auto root = ui_vbox();
    const auto page = ui_vbox();
    const auto scroll = ui_scroll_view();
    const auto content = ui_vbox();
    const auto action = ui_button(L"Apply");
    ui_widget_on_click(action, [](UiWidget, void* n) { ++*static_cast<int*>(n); }, &clicks);
    ui_widget_set_size(page, 200, 120);
    ui_widget_set_size(scroll, 200, 120);
    const auto row = ui_vbox();
    ui_widget_set_height(row, 900);
    ui_widget_add_child(content, row);
    ui_scroll_set_content(scroll, content);
    ui_widget_add_child(page, scroll);
    ui_widget_set_size(action, 320, 120);
    ui_widget_set_visible(action, 0);
    ui_widget_add_child(root, page);
    ui_widget_add_child(root, action);
    ui_window_set_root(window, root);
    ui_window_relayout(window);
    const auto track = ui_widget_get_rect(scroll);
    const float x = track.right - 4;
    const float y = track.top + (track.bottom - track.top) * 0.75f;
    // Verify a real track before switching pages. An empty ScrollView
    // cannot reproduce the failure even if its outer box is tall.
    const auto before = ui_widget_get_rect(row);
    ui_debug_click_at(window, x, y);
    if (ui_widget_get_rect(row).top >= before.top) {
        std::fputs("The visible scrollbar did not scroll.\n", stderr);
        return false;
    }
    ui_widget_set_visible(page, 0);
    ui_widget_set_visible(action, 1);
    ui_window_relayout(window);
    const auto button = ui_widget_get_rect(action);
    if (!(button.left < x && x < button.right && button.top < y && y < button.bottom)) return false;
    // First check a neutral point so a broken setup cannot mask the regression.
    ui_debug_click_at(window, button.left + 20, y);
    if (clicks != 1) return false;
    ui_debug_click_at(window, x, y);
    if (clicks != 2) std::fputs("A hidden scrollbar consumed the click.\n", stderr);
    return clicks == 2;
}

int main() {
    if (ui_init() != 0) return 1;
    UiWindowConfig config{};
    config.title = L"FoldArc input test";
    config.width = 400;
    config.height = 240;
    const auto window = ui_window_create(&config);
    int clicks = 0;
    const bool passed = window && checkHiddenTrack(window, clicks);
    if (window) ui_window_destroy(window);
    ui_shutdown();
    if (passed) std::puts("Hidden scrollbar input check passed");
    return passed ? 0 : 1;
}
