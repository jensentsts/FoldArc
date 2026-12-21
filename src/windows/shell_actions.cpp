// The share sheet belongs to the actual window. Explorer extensions, including
// their menu message loop, run in the short-lived Shell helper's STA.
#include <windows.h>
#include <shellapi.h>
#include <shlobj.h>
#include <shobjidl.h>
#include <winrt/Windows.ApplicationModel.DataTransfer.h>
#include <winrt/Windows.Foundation.Collections.h>
#include <winrt/Windows.Storage.h>
#include <winrt/Windows.System.Threading.h>
#include <memory>
#include <vector>
#pragma comment(lib, "windowsapp.lib")
namespace {
using namespace winrt;
using namespace Windows::ApplicationModel::DataTransfer;
using namespace Windows::Storage;
using Windows::System::Threading::ThreadPool;
using Paths = std::vector<hstring>;
struct Sheet {
    HWND owner{};
    DataTransferManager manager{nullptr};
    event_token token{};
    std::shared_ptr<Paths> pending;
    void attach(HWND hwnd, IDataTransferManagerInterop *interop) {
        if (owner == hwnd && manager)
            return;
        if (manager)
            manager.DataRequested(token);
        manager = nullptr;
        check_hresult(interop->GetForWindow(hwnd, guid_of<DataTransferManager>(), put_abi(manager)));
        token = manager.DataRequested([this](auto const &, DataRequestedEventArgs const &args) {
            auto files = std::move(pending);
            auto request = args.Request();
            if (!files || files->empty()) {
                request.FailWithDisplayText(L"请选择要分享的文件。");
                return;
            }
            auto done = request.GetDeferral();
            try {
                ThreadPool::RunAsync([files, request, done](auto const &) {
                    try {
                        auto items = single_threaded_vector<IStorageItem>();
                        for (auto const &path : *files) {
                            auto attr = GetFileAttributesW(path.c_str());
                            if (attr == INVALID_FILE_ATTRIBUTES)
                                throw_last_error();
                            if (attr & FILE_ATTRIBUTE_DIRECTORY)
                                items.Append(StorageFolder::GetFolderFromPathAsync(path).get());
                            else
                                items.Append(StorageFile::GetFileFromPathAsync(path).get());
                        }
                        auto data = request.Data();
                        data.Properties().Title(items.Size() == 1 ? items.GetAt(0).Name()
                                                                  : to_hstring(items.Size()) + L" 个项目");
                        data.SetStorageItems(items);
                    } catch (...) {
                        try {
                            request.FailWithDisplayText(L"无法读取分享项目，请检查文件是否仍可用。");
                        } catch (...) {
                        }
                    }
                    try {
                        done.Complete();
                    } catch (...) {
                    }
                });
            } catch (...) {
                done.Complete();
            }
        });
        owner = hwnd;
    }
};
thread_local Sheet sheet;
struct Host {
    com_ptr<IContextMenu3> third;
    com_ptr<IContextMenu2> second;
    HMENU popup{};
    HWND hwnd{};
    ~Host() {
        if (popup)
            DestroyMenu(popup);
        if (hwnd)
            DestroyWindow(hwnd);
    }
    static LRESULT CALLBACK proc(HWND w, UINT m, WPARAM wp, LPARAM lp) {
        if (m == WM_NCCREATE)
            SetWindowLongPtrW(
                w, GWLP_USERDATA,
                reinterpret_cast<LONG_PTR>(reinterpret_cast<CREATESTRUCTW *>(lp)->lpCreateParams));
        auto host = reinterpret_cast<Host *>(GetWindowLongPtrW(w, GWLP_USERDATA));
        if (host && (m == WM_INITMENUPOPUP || m == WM_MENUCHAR ||
                     (!wp && (m == WM_DRAWITEM || m == WM_MEASUREITEM)))) {
            LRESULT value = 0;
            if (host->third && host->third->HandleMenuMsg2(m, wp, lp, &value) == S_OK)
                return value;
            if (!host->third && host->second && m != WM_MENUCHAR &&
                host->second->HandleMenuMsg(m, wp, lp) == S_OK)
                return TRUE;
        }
        return DefWindowProcW(w, m, wp, lp);
    }
};
} // namespace
#define EXPORT extern "C" __declspec(dllexport)
EXPORT HRESULT ui_foldarc_share(HWND owner, const wchar_t *const *paths, unsigned count) noexcept {
    try {
        if (!count || !paths || !IsWindow(owner))
            return E_INVALIDARG;
        auto files = std::make_shared<Paths>();
        for (unsigned i = 0; i < count; ++i) {
            if (!paths[i] || !*paths[i])
                return E_INVALIDARG;
            files->emplace_back(paths[i]);
        }
        auto interop = get_activation_factory<DataTransferManager, IDataTransferManagerInterop>();
        sheet.attach(owner, interop.get());
        sheet.pending = std::move(files);
        auto result = interop->ShowShareUIForWindow(owner);
        if (FAILED(result))
            sheet.pending.reset();
        return result;
    } catch (...) {
        return to_hresult();
    }
}
static HRESULT prepare(Host &host, IContextMenu *menu, int x, int y) {
    if (!menu)
        return E_INVALIDARG;
    WNDCLASSW wc{};
    wc.lpszClassName = L"FoldArc.Shell.Owner";
    wc.lpfnWndProc = Host::proc;
    wc.hInstance = GetModuleHandleW(nullptr);
    if (!RegisterClassW(&wc) && GetLastError() != ERROR_CLASS_ALREADY_EXISTS)
        return HRESULT_FROM_WIN32(GetLastError());
    host.hwnd = CreateWindowExW(WS_EX_TOOLWINDOW | WS_EX_LAYERED, wc.lpszClassName, L"FoldArc", WS_POPUP, x,
                                y, 1, 1, nullptr, nullptr, wc.hInstance, &host);
    if (!host.hwnd)
        return HRESULT_FROM_WIN32(GetLastError());
    menu->QueryInterface(IID_PPV_ARGS(host.third.put()));
    if (!host.third)
        menu->QueryInterface(IID_PPV_ARGS(host.second.put()));
    host.popup = CreatePopupMenu();
    if (!host.popup)
        return E_OUTOFMEMORY;
    auto hr = menu->QueryContextMenu(host.popup, 0, 1, 0x7fff, CMF_NORMAL);
    if (FAILED(hr))
        return hr;
    if (GetMenuItemCount(host.popup) <= 0)
        return HRESULT_FROM_WIN32(ERROR_NOT_FOUND);
    return S_OK;
}
static HRESULT invoke(Host &host, IContextMenu *menu, int x, int y, HMENU popup, UINT id) {
    SetLayeredWindowAttributes(host.hwnd, 0, 0, LWA_ALPHA);
    ShowWindow(host.hwnd, SW_SHOWNORMAL);
    // Foreground permission and permission to display a menu are distinct.
    // A delayed handler can outlive the foreground grant. Let USER32 track
    // the menu on our own input queue even when activation is denied.
    if (!SetForegroundWindow(host.hwnd))
        SetActiveWindow(host.hwnd);
    SetLastError(0);
    if (!id)
        id =
            TrackPopupMenuEx(popup, TPM_RIGHTBUTTON | TPM_RETURNCMD | TPM_WORKAREA, x, y, host.hwnd, nullptr);
    if (!id)
        return HRESULT_FROM_WIN32(GetLastError());
    CMINVOKECOMMANDINFOEX info{};
    info.cbSize = sizeof(info);
    info.hwnd = host.hwnd;
    info.fMask = CMIC_MASK_UNICODE | CMIC_MASK_PTINVOKE | CMIC_MASK_NOASYNC;
    info.lpVerb = MAKEINTRESOURCEA(id - 1);
    info.lpVerbW = MAKEINTRESOURCEW(id - 1);
    info.ptInvoke = {x, y};
    info.nShow = SW_SHOWNORMAL;
    auto hr = menu->InvokeCommand(reinterpret_cast<CMINVOKECOMMANDINFO *>(&info));
    return hr == HRESULT_FROM_WIN32(ERROR_CANCELLED) ? S_OK : hr;
}
EXPORT HRESULT ui_foldarc_popup(IContextMenu *menu, int x, int y) noexcept {
    Host host;
    auto hr = prepare(host, menu, x, y);
    return FAILED(hr) ? hr : invoke(host, menu, x, y, host.popup, 0);
}

#include "extension_menu.h"
namespace ext = foldarc::extensions;
EXPORT void ui_foldarc_scope(const wchar_t *const *paths, unsigned count, int background) noexcept {
    ext::Scope next;
    next.background = background != 0;
    for (unsigned i = 0; i < count && paths && paths[i]; ++i) {
        next.names += paths[i];
        next.names += L'\0';
        if (next.names.size() >= ext::capacity) {
            next.names.clear();
            break;
        }
    }
    std::lock_guard<std::mutex> lock(ext::guard);
    ext::current = std::move(next);
}

namespace {
struct ShellPidlDeleter {
    // Keep the SDK's pointer type, including __unaligned on 64-bit non-strict builds.
    using pointer = PIDLIST_ABSOLUTE;
    void operator()(pointer id) const noexcept { ILFree(id); }
};
using unique_shell_pidl = std::unique_ptr<ITEMIDLIST_ABSOLUTE, ShellPidlDeleter>;
com_ptr<IContextMenu> bindShell(const ext::Exchange &payload) {
    com_ptr<IContextMenu> menu;
    auto last = payload.paths + ext::capacity;
    std::vector<com_ptr<IShellItem>> items;
    for (auto p = payload.paths; p < last && *p;) {
        auto end = std::find(p, last, L'\0');
        if (end == last)
            return {};
        com_ptr<IShellItem> item;
        check_hresult(SHCreateItemFromParsingName(p, nullptr, IID_PPV_ARGS(item.put())));
        items.push_back(std::move(item));
        p = end + 1;
    }
    if (items.empty())
        return {};
    if (payload.background) {
        com_ptr<IShellFolder> folder;
        check_hresult(items[0]->BindToHandler(nullptr, BHID_SFObject, IID_PPV_ARGS(folder.put())));
        check_hresult(folder->CreateViewObject(nullptr, IID_PPV_ARGS(menu.put())));
    } else {
        std::vector<unique_shell_pidl> ids;
        std::vector<PCIDLIST_ABSOLUTE> raw;
        ids.reserve(items.size());
        raw.reserve(items.size());
        for (const auto &item : items) {
            PIDLIST_ABSOLUTE id = nullptr;
            check_hresult(SHGetIDListFromObject(item.get(), &id));
            ids.emplace_back(id);
            raw.push_back(ids.back().get());
        }
        com_ptr<IShellItemArray> array;
        check_hresult(
            SHCreateShellItemArrayFromIDLists(static_cast<UINT>(raw.size()), raw.data(), array.put()));
        check_hresult(array->BindToHandler(nullptr, BHID_SFUIObject, IID_PPV_ARGS(menu.put())));
    }
    return menu;
}
bool builtIn(IContextMenu *menu, UINT id) {
    wchar_t verb[160]{};
    if (!id || id > 0x7fff ||
        FAILED(menu->GetCommandString(id - 1, GCS_VERBW, nullptr, reinterpret_cast<char *>(verb), 159)))
        return false;
    for (auto name : {L"open",          L"openas",
                      L"opennewwindow", L"opennewprocess",
                      L"cut",           L"copy",
                      L"paste",         L"pastelink",
                      L"rename",        L"delete",
                      L"properties",    L"refresh",
                      L"view",          L"sortby",
                      L"groupby",       L"new",
                      L"modernshare",   L"windows.modernshare",
                      L"copyaspath",    L"undo",
                      L"redo",          L"openwith"})
        if (!_wcsicmp(name, verb))
            return true;
    return false;
}
} // namespace
EXPORT int ui_foldarc_extension_host(UINT_PTR key) noexcept {
    try {
        ext::Mapping mapping;
        if (!mapping.map(reinterpret_cast<HANDLE>(key)))
            return 1;
        auto &data = *mapping.data;
        auto menu = bindShell(data);
        if (!menu)
            return 1;
        Host host;
        POINT pt{};
        GetCursorPos(&pt);
        check_hresult(prepare(host, menu.get(), pt.x, pt.y));
        int positions[ext::slots]{};
        int count = 0;
        for (int i = 0; i < GetMenuItemCount(host.popup) && count < ext::slots; ++i) {
            auto &row = data.rows[count];
            MENUITEMINFOW item{sizeof(item)};
            item.fMask = MIIM_STRING | MIIM_FTYPE | MIIM_STATE | MIIM_ID | MIIM_SUBMENU;
            item.dwTypeData = row.title;
            item.cch = 159;
            if (!GetMenuItemInfoW(host.popup, i, TRUE, &item) || (item.fType & MFT_SEPARATOR) ||
                (item.fState & MFS_DISABLED) || !item.cch || builtIn(menu.get(), item.wID))
                continue;
            row.title[159] = 0;
            row.nested = item.hSubMenu != nullptr;
            if (!row.nested && (!item.wID || item.wID > 0x7fff))
                continue;
            positions[count++] = i;
        }
        data.count = count;
        if (InterlockedCompareExchange(&data.state, 1, 0) != 0 || !count)
            return 0;
        const auto until = GetTickCount64() + 90000;
        while (GetTickCount64() < until) {
            LONG state = InterlockedCompareExchange(&data.state, 1, 1);
            if (state < 1)
                return 0;
            if (state >= 2) {
                if (state - 2 >= count)
                    return 1;
                int pos = positions[state - 2];
                GetCursorPos(&pt);
                auto sub = GetSubMenu(host.popup, pos);
                if (sub)
                    SendMessageW(host.hwnd, WM_INITMENUPOPUP, reinterpret_cast<WPARAM>(sub),
                                 MAKELPARAM(pos, FALSE));
                return FAILED(
                    invoke(host, menu.get(), pt.x, pt.y, sub, sub ? 0 : GetMenuItemID(host.popup, pos)));
            }
            MsgWaitForMultipleObjects(0, nullptr, FALSE, 50, QS_ALLINPUT);
            MSG msg;
            while (PeekMessageW(&msg, nullptr, 0, 0, PM_REMOVE)) {
                TranslateMessage(&msg);
                DispatchMessageW(&msg);
            }
        }
        return 0;
    } catch (...) {
        return 1;
    }
}
