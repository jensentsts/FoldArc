// Native Explorer-compatible preview hosted inside the inspector.
// All provider calls go through an out-of-process COM server. The UI thread
// owns the placeholder window only and can abandon a slow provider.
#pragma once
#include <propsys.h>
#include <wrl/implements.h>
#pragma comment(lib, "shell32.lib")

namespace {
using Microsoft::WRL::ClassicCom;
using Microsoft::WRL::RuntimeClass;
using Microsoft::WRL::RuntimeClassFlags;

class PreviewFrame final : public RuntimeClass<RuntimeClassFlags<ClassicCom>, IPreviewHandlerFrame> {
public:
    HRESULT STDMETHODCALLTYPE GetWindowContext(PREVIEWHANDLERFRAMEINFO* info) override {
        if (!info) return E_POINTER;
        *info = {};
        return S_OK;
    }
    HRESULT STDMETHODCALLTYPE TranslateAccelerator(MSG*) override { return S_FALSE; }
};

bool initializePreview(IPreviewHandler* handler, const wchar_t* file, const BYTE* bytes, UINT size) {
    winrt::com_ptr<IInitializeWithStream> streamInit;
    if (SUCCEEDED(handler->QueryInterface(IID_PPV_ARGS(streamInit.put())))) {
        winrt::com_ptr<IStream> stream;
        if (file) {
            if (FAILED(SHCreateStreamOnFileEx(file, STGM_READ | STGM_SHARE_DENY_NONE,
                FILE_ATTRIBUTE_NORMAL, FALSE, nullptr, stream.put()))) return false;
        } else if (bytes && size) {
            // An archive member is never materialized as a file for this path.
            stream.attach(SHCreateMemStream(bytes, size));
        }
        return stream && SUCCEEDED(streamInit->Initialize(stream.get(), STGM_READ));
    }
    if (!file) return false;
    winrt::com_ptr<IInitializeWithFile> fileInit;
    if (SUCCEEDED(handler->QueryInterface(IID_PPV_ARGS(fileInit.put()))))
        return SUCCEEDED(fileInit->Initialize(file, STGM_READ));
    winrt::com_ptr<IInitializeWithItem> itemInit;
    winrt::com_ptr<IShellItem> item;
    return SUCCEEDED(handler->QueryInterface(IID_PPV_ARGS(itemInit.put()))) &&
        SUCCEEDED(SHCreateItemFromParsingName(file, nullptr, IID_PPV_ARGS(item.put()))) &&
        SUCCEEDED(itemInit->Initialize(item.get(), STGM_READ));
}
}

extern "C" __declspec(dllexport) void ui_foldarc_host_preview(
    HWND host, HANDLE token, const wchar_t* classId, const wchar_t* file,
    const BYTE* bytes, UINT size, int dark) try {
    auto current = [=]() { return GetPropW(host, L"FoldArc.Preview") == token; };
    CLSID cls{};
    if (!current() || FAILED(CLSIDFromString(classId, &cls))) return;
    winrt::init_apartment(winrt::apartment_type::single_threaded);
    struct Apartment { ~Apartment(){ winrt::uninit_apartment(); } } apartment;
    winrt::com_ptr<IPreviewHandler> handler;
    if (FAILED(CoCreateInstance(cls, nullptr, CLSCTX_LOCAL_SERVER,
        __uuidof(IPreviewHandler), handler.put_void())) || !current()) return;
    auto site = handler.try_as<IObjectWithSite>();
    auto frame = Microsoft::WRL::Make<PreviewFrame>();
    if (site && frame) site->SetSite(frame.Get());
    struct Cleanup {
        IPreviewHandler* handler;
        IObjectWithSite* site;
        ~Cleanup(){ handler->Unload(); if (site) site->SetSite(nullptr); }
    } cleanup{handler.get(), site.get()};
    if (!initializePreview(handler.get(), file, bytes, size) || !current()) return;
    if (auto style = handler.try_as<IPreviewHandlerVisuals>()) {
        style->SetBackgroundColor(dark ? RGB(25,25,25) : RGB(255,255,255));
        style->SetTextColor(dark ? RGB(241,241,241) : RGB(25,25,25));
    }
    RECT area{};
    if (!GetClientRect(host, &area) || FAILED(handler->SetWindow(host, &area)) ||
        !current() || FAILED(handler->DoPreview()) || !current()) return;

    // Pump STA callbacks while this selection is active. Keep the built-in
    // renderer visible until the provider has actually created its window.
    bool ready = false;
    while (current()) {
        MSG msg;
        while (PeekMessageW(&msg, nullptr, 0, 0, PM_REMOVE)) {
            if (msg.message == WM_QUIT) return;
            TranslateMessage(&msg);
            DispatchMessageW(&msg);
        }
        HWND child = GetWindow(host, GW_CHILD);
        if (!ready && child) {
            SetPropW(host, L"FoldArc.Ready", token);
            ready = true;
        } else if (ready && !child) {
            return;
        }
        RECT r{};
        if (!GetClientRect(host, &r)) break;
        if (!EqualRect(&r, &area)) {
            if (FAILED(handler->SetRect(&r))) break;
            area = r;
        }
        MsgWaitForMultipleObjectsEx(0, nullptr, 80, QS_ALLINPUT, MWMO_INPUTAVAILABLE);
    }
} catch (...) { /* Unsupported provider, keep the ordinary preview. */ }
