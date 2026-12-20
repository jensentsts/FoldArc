// Read-only Windows namespace adapter shared by the desktop front ends.
// Never bind a shell extension or open a device while building the list.
#include <windows.h>
#include <cfgmgr32.h>
#include <shlobj.h>
#include <shlwapi.h>
#include <algorithm>
#include <string>
#include <vector>
#include <set>
#pragma comment(lib, "Cfgmgr32.lib")
#pragma comment(lib, "Shlwapi.lib")
#pragma comment(lib, "Advapi32.lib")
#pragma comment(lib, "Shell32.lib")
#pragma comment(lib, "Ole32.lib")

namespace {
using std::wstring;
const wstring computer = L"::{20D04FE0-3AEA-1069-A2D8-08002B30309D}";
const wstring space = L"Software\\Microsoft\\Windows\\CurrentVersion\\Explorer\\MyComputer\\NameSpace";
wstring value(HKEY key, const wstring& path, const wchar_t* field = nullptr) {
    wchar_t text[4096]{};
    DWORD size = sizeof(text);
    if (RegGetValueW(key, path.c_str(), field, RRF_RT_REG_SZ | RRF_RT_REG_EXPAND_SZ,
                     nullptr, text, &size) != ERROR_SUCCESS) return {};
    return text;
}
bool guid(const wstring& s) {
    GUID id{};
    // CLSIDFromString also accepts a ProgID. Only fixed GUIDs are valid here.
    return s.size() == 38 && s.front() == L'{' && s.back() == L'}'
        && SUCCEEDED(IIDFromString(s.c_str(), &id));
}
bool eq(const wstring& a, const wstring& b) { return _wcsicmp(a.c_str(), b.c_str()) == 0; }
bool starts(const wstring& s, const wstring& x) { return _wcsnicmp(s.c_str(), x.c_str(), x.size()) == 0; }
struct Item { wstring name, address; bool portable; };
std::vector<Item> enumerate() {
    std::vector<Item> items;
    std::set<wstring> seen;
    for (auto hive : {HKEY_CURRENT_USER, HKEY_LOCAL_MACHINE}) {
        HKEY root{};
        if (RegOpenKeyExW(hive, space.c_str(), 0, KEY_ENUMERATE_SUB_KEYS, &root)) continue;
        struct Close { HKEY key; ~Close() { RegCloseKey(key); } } guard{root};
        for (DWORD i = 0; i < 1024; ++i) {
            wchar_t node[256]{};
            DWORD len = ARRAYSIZE(node);
            auto err = RegEnumKeyExW(root, i, node, &len, nullptr, nullptr, nullptr, nullptr);
            if (err == ERROR_NO_MORE_ITEMS) break;
            if (err || !guid(node)) continue;
            CharUpperBuffW(node, len);
            if (!seen.emplace(node).second) continue;
            auto cls = wstring(L"CLSID\\") + node;
            if (eq(value(HKEY_CLASSES_ROOT, cls + L"\\Instance\\InitPropertyBag", L"ThisPCPolicy"), L"Hide")) continue;
            auto label = value(HKEY_CLASSES_ROOT, cls, L"LocalizedString");
            if (label.empty() || label[0] == L'@') label = value(HKEY_CLASSES_ROOT, cls);
            if (label.empty() || label[0] == L'@') label = value(hive, space + L"\\" + node);
            if (label.empty() || label[0] == L'@' || starts(label, L"CLSID_")
                || label.find_first_of(L"\t\r\n") != wstring::npos) continue;
            items.push_back({label, computer + L"\\::" + node, false});
        }
    }
    GUID wpd{0x6ac27878,0xa6fa,0x4155,{0xba,0x85,0xf9,0x8f,0x49,0x1d,0x4f,0x33}};
    ULONG count = 0;
    if (CM_Get_Device_Interface_List_SizeW(&count, &wpd, nullptr, CM_GET_DEVICE_INTERFACE_LIST_PRESENT) != CR_SUCCESS
        || count < 2 || count > 1024*1024) return items;
    std::vector<wchar_t> buf(count + 1);
    if (CM_Get_Device_Interface_ListW(&wpd, nullptr, buf.data(), count, CM_GET_DEVICE_INTERFACE_LIST_PRESENT) != CR_SUCCESS) return items;
    for (auto p = buf.data(); p < buf.data()+count && *p; p += wcslen(p)+1) {
        wstring path(p);
        auto end = path.rfind(L"#{");
        if (!starts(path, L"\\\\?\\") || end == wstring::npos || end <= 4) continue;
        auto device = path.substr(4, end - 4);
        std::replace(device.begin(), device.end(), L'#', L'\\');
        auto key = L"SYSTEM\\CurrentControlSet\\Enum\\" + device;
        auto label = value(HKEY_LOCAL_MACHINE, key, L"FriendlyName");
        if (label.empty()) {
            label = value(HKEY_LOCAL_MACHINE, key, L"DeviceDesc");
            label = label.substr(label.find_last_of(L';') + 1);
        }
        if (!label.empty() && seen.emplace(path).second) items.push_back({label,computer + L"\\" + path,true});
    }
    return items;
}
bool copyOut(const wstring& s, wchar_t* out, unsigned cap) {
    if (!out || s.size() >= cap) return false;
    std::copy_n(s.c_str(), s.size()+1, out);
    return true;
}
}

// Each record is three NUL-terminated UTF-16 strings. Return the number of
// code units needed, including separators, so a caller can retry on growth.
extern "C" __declspec(dllexport) unsigned ui_foldarc_locations(wchar_t* out, unsigned cap) noexcept {
    try {
        unsigned n = 0;
        for (const auto& item : enumerate()) {
            for (auto s : {item.name.c_str(),item.address.c_str(),item.portable ? L"device" : L"shell"}) {
                unsigned len = static_cast<unsigned>(wcslen(s))+1;
                if (out && n+len <= cap) std::copy_n(s, len, out+n);
                n += len;
            }
        }
        return n;
    } catch (...) { return 0; }
}

// Read an icon resource, never load the provider's COM class. The caller
// owns the returned HICON. Do not follow network paths or recall cloud data.
extern "C" __declspec(dllexport) HICON ui_foldarc_location_icon(const wchar_t* address) noexcept {
    try {
        if (!address) return nullptr;
        wstring s(address), prefix = computer + L"\\::";
        if (!starts(s,prefix)) return nullptr;
        auto id = s.substr(prefix.size());
        if (!guid(id)) return nullptr;
        auto file = value(HKEY_CLASSES_ROOT, L"CLSID\\" + id + L"\\DefaultIcon");
        if (file.empty()) return nullptr;
        int index = PathParseIconLocationW(file.data());
        file.resize(wcslen(file.c_str()));
        if (file.size()<4 || file[1]!=L':' || file[2]!=L'\\' ||
            GetDriveTypeW(file.substr(0,3).c_str()) != DRIVE_FIXED) return nullptr;
        auto attrs = GetFileAttributesW(file.c_str());
        if (attrs == INVALID_FILE_ATTRIBUTES || (attrs & (FILE_ATTRIBUTE_REPARSE_POINT | FILE_ATTRIBUTE_OFFLINE | 0x40000 | 0x400000))) return nullptr;
        HICON icon{};
        return PrivateExtractIconsW(file.c_str(), index, 48, 48, &icon, nullptr, 1, LR_DEFAULTCOLOR) == 1 ? icon : nullptr;
    } catch (...) { return nullptr; }
}

namespace {
// Accept display breadcrumbs, Explorer parsing names and file URLs.
// Return 1 for a local path, 2 for This PC and 3 only for an exact,
// currently registered namespace item. Never pass arbitrary text to ShellExecute.
int resolve(wstring s, wchar_t* out, unsigned cap) {
    if (s.size()>=32768) return 0;
    if (s.size()>=2 && s.front()==L'"' && s.back()==L'"') s=s.substr(1,s.size()-2);
    if (starts(s,L"file://")) {
        DWORD n = cap;
        return SUCCEEDED(PathCreateFromUrlW(s.c_str(),out,&n,0)) && !PathIsRelativeW(out) ? 1 : 0;
    }
    if (!s.empty() && s.front()==L'%') {
        auto n=ExpandEnvironmentStringsW(s.c_str(),out,cap);
        return n && n<=cap && !PathIsRelativeW(out) ? 1 : 0;
    }
    std::replace(s.begin(),s.end(),L'/',L'\\');
    if (starts(s,L"shell:::")) s.erase(0,6);
    auto cut=s.find(L'\\');
    auto first=s.substr(0,cut);
    bool pc=eq(first,computer)||eq(first,L"shell:MyComputerFolder")||eq(first,L"This PC")
        ||eq(first,L"此电脑")||eq(first,L"这台电脑")||eq(first,L"PC")||eq(first,L"この PC");
    if (pc) {
        if (cut==wstring::npos || cut+1==s.size()) return 2;
        s=s.substr(cut+1);
        cut=s.find(L'\\');
        first=s.substr(0,cut);
    }
    auto tail=cut==wstring::npos ? L"" : s.substr(cut);
    if (pc || starts(first,L"::")) {
        for (const auto& e : enumerate()) {
            if (eq(s,e.address.substr(computer.size()+1)) || (pc && eq(s,e.name)))
                return copyOut(e.address,out,cap) ? 3 : 0;
        }
    }
    auto n=first.size();
    if (n>=4 && first[n-4]==L'(' && iswalpha(first[n-3]) && first[n-2]==L':' && first.back()==L')')
        return copyOut(first.substr(n-3,2)+(tail.empty()?L"\\":tail),out,cap)?1:0;
    if (pc && n==2 && first[1]==L':') return copyOut(s,out,cap)?1:0;
    struct Known { const wchar_t* alias;const wchar_t* name;const KNOWNFOLDERID* id; };
    const Known folders[] = {
        {L"Downloads",L"下载",&FOLDERID_Downloads},{L"Desktop",L"桌面",&FOLDERID_Desktop},
        {L"Personal",L"文档",&FOLDERID_Documents},{L"My Pictures",L"图片",&FOLDERID_Pictures},
        {L"My Music",L"音乐",&FOLDERID_Music},{L"My Video",L"视频",&FOLDERID_Videos},
        {L"Profile",L"主目录",&FOLDERID_Profile},{L"AppData",L"AppData",&FOLDERID_RoamingAppData},
        {L"Local AppData",L"Local AppData",&FOLDERID_LocalAppData}};
    for (auto& f : folders) {
        if (eq(first,wstring(L"shell:")+f.alias) || (pc && (eq(first,f.alias)||eq(first,f.name)))) {
            PWSTR path = nullptr;
            if (FAILED(SHGetKnownFolderPath(*f.id,KF_FLAG_DONT_VERIFY,nullptr,&path))) return 0;
            wstring full(path);
            CoTaskMemFree(path);
            return copyOut(full+tail,out,cap)?1:0;
        }
    }
    return 0;
}
}
extern "C" __declspec(dllexport) int ui_foldarc_resolve(const wchar_t* s, wchar_t* out, unsigned cap) noexcept {
    try { return s && out && cap ? resolve(s,out,cap) : 0; }
    catch (...) { return 0; }
}

// Host the Windows namespace inside the active FoldArc window. A portable
// device has a PIDL, not a path that can be passed to filesystem APIs.
// This code runs on the owner STA, and only on an explicit Open action.
#include <commctrl.h>
#include <shobjidl.h>
#include <new>
#pragma comment(lib, "Comctl32.lib")
#pragma comment(lib, "Uuid.lib")

namespace {
constexpr UINT_PTR viewID = 0xFA50;
constexpr UINT WM_VIEW_LAYOUT = WM_APP + 0x52a;
constexpr wchar_t viewKey[] = L"FoldArc.ShellView";
struct ShellView final : IExplorerBrowserEvents {
    HWND parent{}, pane{}, title{}, buttons[5]{};
    IExplorerBrowser* browser{};
    PIDLIST_ABSOLUTE root = nullptr;
    HFONT font{};
    DWORD cookie{};
    ULONG refs = 1;
    bool advised{}, initialized{}, closing{}, atRoot = true;

    HRESULT STDMETHODCALLTYPE QueryInterface(REFIID riid, void** pp) override {
        if (!pp) return E_POINTER;
        *pp = nullptr;
        if (riid != IID_IUnknown && riid != IID_IExplorerBrowserEvents) return E_NOINTERFACE;
        *pp = static_cast<IExplorerBrowserEvents*>(this);
        AddRef();
        return S_OK;
    }
    ULONG STDMETHODCALLTYPE AddRef() override { return ++refs; }
    ULONG STDMETHODCALLTYPE Release() override {
        auto n = --refs;
        if (!n) delete this;
        return n;
    }
    ~ShellView() {
        CoTaskMemFree(root);
        if (font) DeleteObject(font);
    }
    HRESULT STDMETHODCALLTYPE OnNavigationPending(PCIDLIST_ABSOLUTE to) override {
        if (closing || !to) return E_ABORT;
        if (ILIsEqual(root,to) || ILIsParent(root,to,FALSE)) return S_OK;
        // Travelling above the device returns to the original FoldArc page.
        PostMessageW(pane,WM_CLOSE,0,0);
        return E_ABORT;
    }
    HRESULT STDMETHODCALLTYPE OnViewCreated(IShellView*) override { return S_OK; }
    HRESULT STDMETHODCALLTYPE OnNavigationComplete(PCIDLIST_ABSOLUTE to) override {
        if (!closing && to) {
            atRoot = ILIsEqual(root,to) != FALSE;
            PWSTR name = nullptr;
            if (SUCCEEDED(SHGetNameFromIDList(to,SIGDN_PARENTRELATIVEFORUI,&name))) {
                SetWindowTextW(title,name);
                CoTaskMemFree(name);
            }
            EnableWindow(buttons[2],!atRoot);
        }
        return S_OK;
    }
    HRESULT STDMETHODCALLTYPE OnNavigationFailed(PCIDLIST_ABSOLUTE) override {
        if (!closing) SetWindowTextW(title,L"无法访问，请检查连接和设备授权后重试");
        return S_OK;
    }
    int dip(int value) const { return MulDiv(value,GetDpiForWindow(parent),96); }
    void layout() {
        RECT r{};
        GetClientRect(parent,&r);
        int top = dip(36), bar = dip(42);
        int width = r.right, height = (std::max)(1L,r.bottom-top);
        SetWindowPos(pane,HWND_TOP,0,top,width,height,SWP_NOACTIVATE);
        int x = dip(8);
        for (int i=0;i<5;++i) {
            int w=dip(i==4 ? 100:36);
            MoveWindow(buttons[i],i==4 ? width-dip(108) : x,dip(5),w,dip(32),TRUE);
            if (i!=4) x+=w+dip(3);
        }
        MoveWindow(title,x+dip(6),0,(std::max)(0,width-x-dip(122)),bar,TRUE);
        RECT view{0,bar,width,(std::max)(height,bar+1)};
        if (initialized) browser->SetRect(nullptr,view);
    }
    void updateFont() {
        HFONT next=CreateFontW(-dip(14),0,0,0,FW_NORMAL,FALSE,FALSE,FALSE,
            DEFAULT_CHARSET,OUT_DEFAULT_PRECIS,CLIP_DEFAULT_PRECIS,CLEARTYPE_QUALITY,
            DEFAULT_PITCH,L"Segoe UI");
        if (!next) return;
        for (auto b:buttons) SendMessageW(b,WM_SETFONT,(WPARAM)next,TRUE);
        SendMessageW(title,WM_SETFONT,(WPARAM)next,TRUE);
        if (font) DeleteObject(font);
        font=next;
    }
    void navigate(unsigned cmd) {
        if (closing || !initialized) return;
        if (cmd==5 || (cmd==1 && atRoot)) { PostMessageW(pane,WM_CLOSE,0,0);return; }
        if (cmd==4) {
            IShellView* view{};
            if (SUCCEEDED(browser->GetCurrentView(IID_PPV_ARGS(&view)))) {
                view->Refresh(); view->Release();
            } else browser->BrowseToIDList(root,SBSP_ABSOLUTE);
        } else if (cmd>=1 && cmd<=3) {
            browser->BrowseToIDList(nullptr,cmd==1 ? SBSP_NAVIGATEBACK : cmd==2 ? SBSP_NAVIGATEFORWARD : SBSP_PARENT);
        }
    }
    static LRESULT CALLBACK ownerProc(HWND h, UINT m, WPARAM w, LPARAM l, UINT_PTR id, DWORD_PTR value) {
        auto p=reinterpret_cast<ShellView*>(value);
        if (m==WM_SIZE || m==WM_DPICHANGED)
            PostMessageW(p->pane,WM_VIEW_LAYOUT,m,0);
        if (m==WM_DESTROY) {
            RemoveWindowSubclass(h,ownerProc,id);
            DestroyWindow(p->pane);
        } else if (m==WM_LBUTTONDOWN || m==WM_XBUTTONUP) {
            // A click in the app's own title bar leaves the embedded view.
            if (m==WM_XBUTTONUP) {
                p->navigate(HIWORD(w)==XBUTTON1 ? 1:2);
                return TRUE;
            }
            DestroyWindow(p->pane);
        }
        return DefSubclassProc(h,m,w,l);
    }
    static LRESULT CALLBACK paneProc(HWND h,UINT m,WPARAM w,LPARAM l,UINT_PTR id,DWORD_PTR value) {
        auto p=reinterpret_cast<ShellView*>(value);
        if (m==WM_COMMAND && HIWORD(w)==BN_CLICKED && LOWORD(w)>=1 && LOWORD(w)<=5
            && HWND(l)==p->buttons[LOWORD(w)-1]) {
            p->navigate(LOWORD(w)); return 0;
        }
        if (m==WM_VIEW_LAYOUT && !p->closing) {
            if (w==WM_DPICHANGED) p->updateFont();
            p->layout();return 0;
        }
        if (m==WM_CLOSE) { DestroyWindow(h);return 0; }
        if (m==WM_DESTROY && !p->closing) {
            p->closing=true;
            RemoveWindowSubclass(p->parent,ownerProc,id);
            RemovePropW(p->parent,viewKey);
            if (p->advised) p->browser->Unadvise(p->cookie);
            if (p->initialized) p->browser->Destroy();
            p->browser->Release();
            InvalidateRect(p->parent,nullptr,FALSE);
        }
        if (m==WM_NCDESTROY) {
            RemoveWindowSubclass(h,paneProc,id);
            p->Release();
            OleUninitialize();
        }
        return DefSubclassProc(h,m,w,l);
    }
    HRESULT attach(HWND host,const wchar_t* name) {
        parent=host;
        HRESULT hr=CoCreateInstance(CLSID_ExplorerBrowser,nullptr,CLSCTX_INPROC_SERVER,IID_PPV_ARGS(&browser));
        if (FAILED(hr)) return hr;
        pane=CreateWindowExW(WS_EX_CONTROLPARENT,L"STATIC",L"",WS_CHILD|WS_CLIPCHILDREN|WS_CLIPSIBLINGS,
            0,0,1,1,parent,nullptr,GetModuleHandleW(nullptr),nullptr);
        if (!pane || !SetWindowSubclass(pane,paneProc,viewID,(DWORD_PTR)this)) {
            if (pane) DestroyWindow(pane);
            browser->Release();
            return E_FAIL;
        }
        AddRef(); // The subclass releases its reference on WM_NCDESTROY.
        OleInitialize(nullptr);
        if (!SetPropW(host,viewKey,pane) || !SetWindowSubclass(host,ownerProc,viewID,(DWORD_PTR)this)) {
            DestroyWindow(pane);return E_FAIL;
        }
        const wchar_t* captions[]={L"←",L"→",L"↑",L"↻",L"返回叠卷"};
        for (int i=0;i<5;++i) {
            buttons[i]=CreateWindowExW(0,L"BUTTON",captions[i],WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_PUSHBUTTON,
                0,0,1,1,pane,(HMENU)(INT_PTR)(i+1),GetModuleHandleW(nullptr),nullptr);
        }
        title=CreateWindowExW(0,L"STATIC",name,WS_CHILD|WS_VISIBLE|SS_CENTERIMAGE|SS_ENDELLIPSIS|SS_NOPREFIX,
            0,0,1,1,pane,nullptr,GetModuleHandleW(nullptr),nullptr);
        updateFont();
        layout();
        RECT r{};
        GetClientRect(pane,&r);
        r.top=dip(42);
        FOLDERSETTINGS fs{FVM_DETAILS,FWF_NOWEBVIEW|FWF_AUTOARRANGE};
        hr=browser->Initialize(pane,&r,&fs);
        if (SUCCEEDED(hr)) {
            initialized=true;
            browser->SetOptions(EBO_NOBORDER);
            hr=browser->Advise(this,&cookie);
            advised=SUCCEEDED(hr);
        }
        if (SUCCEEDED(hr)) hr=browser->BrowseToIDList(root,SBSP_ABSOLUTE);
        if (FAILED(hr) || closing) {
            if (!closing) DestroyWindow(pane);
            return FAILED(hr)?hr:E_ABORT;
        }
        ShowWindow(pane,SW_SHOWNA);
        return S_OK;
    }
};
}

// S_FALSE means an ordinary launch-only shell entry, never a failed device.
// The host keeps the original book, scroll position and selection alive.
extern "C" __declspec(dllexport) HRESULT ui_foldarc_browse(HWND host,const wchar_t* address) noexcept {
    if (!host || !address || GetWindowThreadProcessId(host,nullptr)!=GetCurrentThreadId()) return E_INVALIDARG;
    try {
        for (const auto& item:enumerate()) {
            if (!eq(item.address,address)) continue;
            if (!item.portable) {
                const auto key=L"CLSID\\"+item.address.substr(computer.size()+3)+L"\\ShellFolder";
                HKEY h{};
                if (RegOpenKeyExW(HKEY_CLASSES_ROOT,key.c_str(),0,KEY_READ,&h)!=ERROR_SUCCESS) return S_FALSE;
                RegCloseKey(h);
            }
            HRESULT hr=OleInitialize(nullptr);
            if (FAILED(hr)) return hr;
            auto p=new(std::nothrow) ShellView;
            if (!p) {OleUninitialize();return E_OUTOFMEMORY;}
            SFGAOF attrs{};
            hr=SHParseDisplayName(address,nullptr,&p->root,SFGAO_FOLDER,&attrs);
            if (SUCCEEDED(hr) && (attrs&SFGAO_FOLDER)) {
                if (auto old=GetPropW(host,viewKey)) DestroyWindow((HWND)old);
                hr=p->attach(host,item.name.c_str());
            } else if (!item.portable) hr=S_FALSE;
            else if (SUCCEEDED(hr)) hr=HRESULT_FROM_WIN32(ERROR_NOT_READY);
            p->Release();
            OleUninitialize();
            return hr;
        }
        return HRESULT_FROM_WIN32(ERROR_DEVICE_NOT_CONNECTED);
    } catch (...) {return E_FAIL;}
}
