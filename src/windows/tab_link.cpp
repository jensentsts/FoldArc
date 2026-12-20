// Windows transport for one outstanding directory-tab transfer per main window.
// A receiver gets a read-only snapshot. Only the sender may retire its tab,
// after the destination has opened the directory and confirmed the ticket.
#include "tab_visual.h"
#include <cwchar>
#include <windows.h>
#include <windowsx.h>
#include <bcrypt.h>
#include <cstdint>
#include <cstring>
#pragma comment(lib, "bcrypt.lib")

namespace {
constexpr wchar_t endpoint[] = L"FoldArc.BrowserTabs.2";
constexpr wchar_t pending[] = L"FoldArc.BrowserTabs.Offer";
constexpr UINT offer = WM_APP + 0x65a;
constexpr UINT accepted = offer + 1;
constexpr DWORD lifetime = 30000;
constexpr DWORD capacity = 1024 * 1024;
struct Snapshot {
    DWORD senderPid;
    DWORD nonce;
    ULONGLONG started;
    HWND receiver;
    DWORD units;
    wchar_t payload[capacity];
};

// Keep Snapshot as the wire-compatible prefix for older running windows.
struct Transfer {
    Snapshot snapshot;
    POINT landing;
    DWORD marker;
};
constexpr DWORD placed = 0x46544136;

struct Outbound {
    HWND sender{};
    DWORD nonce{};
    HWND receiver{};
    HANDLE map{};
    DWORD child{};
    void clear() {
        if (map)
            CloseHandle(map);
        if (sender)
            KillTimer(sender, nonce);
        if (sender && GetPropW(sender, pending) == ULongToHandle(nonce))
            RemovePropW(sender, pending);
        *this = {};
    }
};
thread_local Outbound sent;
void nameOf(wchar_t (&name)[96], HWND source, DWORD key) {
    swprintf_s(name, L"Local\\FoldArc.Tab.2.%p.%08lx", source, key);
}
bool registered(HWND w) {
    DWORD pid{};
    return w && GetWindowThreadProcessId(w, &pid) && GetPropW(w, endpoint) == ULongToHandle(pid);
}
void CALLBACK expire(HWND w, UINT, UINT_PTR id, DWORD) {
    KillTimer(w, id);
    if (sent.sender == w && sent.nonce == id)
        sent.clear();
}
} // namespace

foldarc::DropPoint foldarc::tabTarget(HWND host, LPARAM pos) noexcept {
    DropPoint drop;
    POINT p{GET_X_LPARAM(pos), GET_Y_LPARAM(pos)};
    RECT bounds{};
    if (!GetClientRect(host, &bounds)) return drop;
    bool inside = PtInRect(&bounds, p) != 0;
    if (!ClientToScreen(host, &p)) return drop;
    drop.screen = p;
    if (inside) return drop;
    HWND target = GetAncestor(WindowFromPoint(p), GA_ROOT);
    drop.outside = target != host;
    if (drop.outside && registered(target)) drop.receiver = target;
    return drop;
}

#define EXPORT extern "C" __declspec(dllexport)
EXPORT int ui_foldarc_tab_attach(HWND host, int enable) noexcept {
    if (enable)
        return SetPropW(host, endpoint, ULongToHandle(GetCurrentProcessId()));
    foldarc::endTabVisual(host);
    RemovePropW(host, endpoint);
    if (sent.sender == host)
        sent.clear();
    return 1;
}

// Physical client coordinates, including negative values on secondary monitors.
// 0 stays in this window, 1 was delivered, >1 starts another host with the ticket.
EXPORT DWORD ui_foldarc_tab_offer(HWND host, LPARAM pos, const wchar_t* payload) noexcept {
    const auto drop = foldarc::tabTarget(host, pos);
    if (!registered(host) || !payload || !*payload || !drop.outside) return 0;
    HWND target = drop.receiver;
    DWORD key{};
    if (BCryptGenRandom(nullptr, reinterpret_cast<PUCHAR>(&key), sizeof(key),
                        BCRYPT_USE_SYSTEM_PREFERRED_RNG) < 0)
        return 0;
    // Keep timer identifiers out of the framework's low range.
    key |= 0x40000000u;
    wchar_t name[96];
    nameOf(name, host, key);
    HANDLE map = CreateFileMappingW(INVALID_HANDLE_VALUE, nullptr, PAGE_READWRITE, 0,
                                    sizeof(Transfer), name);
    if (!map)
        return 0;
    if (GetLastError() == ERROR_ALREADY_EXISTS) {
        CloseHandle(map);
        return 0;
    }
    auto* transfer = static_cast<Transfer*>(MapViewOfFile(map, FILE_MAP_WRITE, 0, 0, sizeof(Transfer)));
    auto* data = transfer ? &transfer->snapshot : nullptr;
    const size_t n = wcsnlen_s(payload, capacity);
    if (!data || n >= capacity) {
        if (data)
            UnmapViewOfFile(data);
        CloseHandle(map);
        return 0;
    }
    transfer->marker = placed;
    transfer->landing = drop.screen;
    data->senderPid = GetCurrentProcessId();
    data->nonce = key;
    data->started = GetTickCount64();
    data->receiver = target;
    data->units = static_cast<DWORD>(n + 1);
    memcpy(data->payload, payload, data->units * sizeof(wchar_t));
    UnmapViewOfFile(data);
    sent.clear();
    sent = {host, key, target, map};
    if (!SetPropW(host, pending, ULongToHandle(key)) || !SetTimer(host, key, lifetime, expire)) {
        sent.clear();
        return 0;
    }
    if (!target)
        return key;
    if (PostMessageW(target, offer, reinterpret_cast<WPARAM>(host), key))
        return 1;
    sent.clear();
    return 0;
}

EXPORT void ui_foldarc_tab_child(HWND host, DWORD pid) noexcept {
    if (sent.sender != host || sent.receiver)
        return;
    if (pid)
        sent.child = pid;
    else
        sent.clear();
}

EXPORT int ui_foldarc_tab_take(HWND host, HWND source, DWORD key, wchar_t* output,
                               DWORD cap) noexcept {
    if (!output || !cap || host == source || !registered(source) || !registered(host) ||
        GetPropW(source, pending) != ULongToHandle(key))
        return 0;
    wchar_t name[96];
    nameOf(name, source, key);
    HANDLE map = OpenFileMappingW(FILE_MAP_READ, FALSE, name);
    if (!map)
        return 0;
    auto* transfer = static_cast<const Transfer*>(MapViewOfFile(map, FILE_MAP_READ, 0, 0, sizeof(Transfer)));
    auto* data = transfer ? &transfer->snapshot :
        static_cast<const Snapshot*>(MapViewOfFile(map, FILE_MAP_READ, 0, 0, sizeof(Snapshot)));
    CloseHandle(map);
    if (!data)
        return 0;
    DWORD pid{};
    GetWindowThreadProcessId(source, &pid);
    bool ok = pid == data->senderPid && data->nonce == key &&
              (!data->receiver || data->receiver == host) &&
              GetTickCount64() - data->started <= lifetime;
    // Return the required UTF-16 size, including NUL. An undersized buffer is
    // never given a partial document. Keep the bound local to this read.
    const DWORD units = data->units;
    ok = ok && units > 1 && units <= capacity;
    if (ok && units <= cap) {
        memcpy(output, data->payload, units * sizeof(wchar_t));
        ok = wcsnlen_s(output, units) == units - 1;
        if (ok && !data->receiver && transfer && transfer->marker == placed)
            foldarc::placeTabWindow(host, transfer->landing);
    }
    UnmapViewOfFile(data);
    return ok ? static_cast<int>(units) : 0;
}

EXPORT int ui_foldarc_tab_reply(HWND host, HWND source, DWORD key) noexcept {
    if (GetPropW(source, pending) != ULongToHandle(key) || !registered(source))
        return 0;
    return PostMessageW(source, accepted, reinterpret_cast<WPARAM>(host), key);
}

EXPORT int ui_foldarc_tab_confirm(HWND host, HWND target, DWORD key) noexcept {
    if (!sent.map || sent.sender != host || sent.nonce != key ||
        (sent.receiver && sent.receiver != target) || !registered(target))
        return 0;
    DWORD pid{};
    GetWindowThreadProcessId(target, &pid);
    if (!sent.receiver && (!sent.child || sent.child != pid))
        return 0;
    sent.clear();
    return 1;
}
