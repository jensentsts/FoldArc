#pragma once
#include <windows.h>

// All pointer and landing coordinates are physical desktop pixels. Only widget
// rectangles cross the API in client DIPs, converted once against their owner.
namespace foldarc {
struct DropPoint {
    POINT screen{};
    HWND receiver{};
    bool outside{};
    bool detach() const { return outside && !receiver; }
};
DropPoint tabTarget(HWND host, LPARAM pos) noexcept;
void placeTabWindow(HWND host, POINT point) noexcept;
void endTabVisual(HWND host) noexcept;
}
