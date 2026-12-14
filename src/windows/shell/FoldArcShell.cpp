// FoldArc Explorer extension. No archive decoding, file enumeration, or
// language runtime is loaded into Explorer. Send the selection to FoldArc.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <shellapi.h>
#include <shlobj.h>
#include <shlwapi.h>
#include <propkey.h>
#include <propvarutil.h>
#include <wrl/client.h>
#include <atomic>
#include <string>
#include <string_view>
#include <new>
#include <algorithm>
#include <vector>
#include <iterator>
#include <memory>

using Microsoft::WRL::ComPtr;
using std::wstring;
using std::vector;
static HMODULE module;
static std::atomic<long> active;
static constexpr CLSID clsid = {0xf64fd138,0xdca7,0x4964,{0x94,0xe1,0x58,0xae,0xae,0xb0,0x23,0x71}};

// Keep the packaged surrogate's identity separate from InprocServer32.
static constexpr CLSID modern = {0x7e2713ef,0xbd3a,0x490a,{0x92,0xb0,0x60,0xc2,0xcf,0xe4,0x8a,0xba}};
struct Item {const wchar_t *op,*zh,*en,*ja;};
static const Item items[]={
 {L"",L"叠卷 · FoldArc",L"FoldArc",L"FoldArc"},
 {L"open",L"用叠卷打开",L"Open with FoldArc",L"FoldArc で開く"},
 {L"smart",L"智能解压",L"Smart extract",L"スマート展開"},
 {L"quick",L"解压到同名文件夹",L"Extract to named folder",L"同名のフォルダーに展開"},
 {L"test",L"校验压缩包",L"Test archive",L"書庫をテスト"},
 {L"mount",L"挂载镜像",L"Mount image",L"イメージをマウント"},
 {L"zip",L"压缩为 ZIP",L"Compress to ZIP",L"ZIP に圧縮"},
 {L"7z",L"压缩为 7Z",L"Compress to 7z",L"7z に圧縮"},
 {L"separate",L"分别压缩为 ZIP",L"Compress to separate ZIPs",L"個別の ZIP に圧縮"},
 {L"create",L"更多压缩选项…",L"More compression options…",L"その他の圧縮オプション…"},
};
static wstring exe(){
 wchar_t file[32768];
 DWORD n=GetModuleFileNameW(module,file,DWORD(std::size(file)));
 if(!n||n>=std::size(file)) return {};
 wstring dir(file,n);
 return dir.substr(0,dir.find_last_of(L'\\')+1)+L"FoldArc.exe";
}
static HRESULT pathOf(IShellItemArray* a,DWORD i,wstring& path){
 ComPtr<IShellItem> f;
 HRESULT hr=a->GetItemAt(i,&f);if(FAILED(hr))return hr;
 PWSTR p=nullptr;
 hr=f->GetDisplayName(SIGDN_FILESYSPATH,&p);if(FAILED(hr))return hr;
 std::unique_ptr<wchar_t,decltype(&CoTaskMemFree)> freePath(p,CoTaskMemFree);
 path=p;
 return S_OK;
}
static bool suffix(const wstring& name,const wchar_t* end){
 size_t n=wcslen(end);
 return name.size()>=n&&!_wcsicmp(name.c_str()+name.size()-n,end);
}
struct Selection{
 DWORD count=0;
 bool archive=false,iso=false;
 wstring stem;
 // Match shellName in the app: multi-selection uses the physical parent
 // of the first file, never Explorer's localized desktop.ini alias.
 static wstring parentStem(const wstring& path){
  if(!PathIsUNCW(path.c_str())&&
     (path.size()<3||path[1]!=L':'||path[2]!=L'\\'))return {};
  auto parent=std::wstring_view(path).substr(0,path.rfind(L'\\'));
  auto slash=parent.rfind(L'\\');
  if(slash==wstring::npos)return L"FoldArc"; // files at a drive root
  return wstring(parent.substr(slash+1));
 }
 // GetTitle can run on Explorer's UI thread. Use only cached properties
 // from the first item. Providers without them get a plain format label.
 static Selection cached(IShellItemArray* a){
  Selection s(nullptr);
  if(!a||FAILED(a->GetCount(&s.count))||!s.count)return s;
  ComPtr<IShellItem> first;
  ComPtr<IShellItem2> item;
  ComPtr<IPropertyStore> props;
  if(FAILED(a->GetItemAt(0,&first))||FAILED(first.As(&item))||
     FAILED(item->GetPropertyStore(GPS_FASTPROPERTIESONLY,IID_PPV_ARGS(&props))))return s;
  PROPVARIANT v={};
  if(SUCCEEDED(props->GetValue(s.count>1?PKEY_ParsingPath:PKEY_FileName,&v))&&
     v.vt==VT_LPWSTR&&v.pwszVal)s.stem=v.pwszVal;
  PropVariantClear(&v);
  if(s.count>1){
   s.stem=parentStem(s.stem);
  }else{
   auto dot=s.stem.rfind(L'.');
   if(dot!=wstring::npos&&dot){
    if(FAILED(props->GetValue(PKEY_FileAttributes,&v))||v.vt!=VT_UI4)s.stem.clear();
    else if(!(v.ulVal&FILE_ATTRIBUTE_DIRECTORY))s.stem.resize(dot);
    PropVariantClear(&v);
   }
  }
  return s;
 }
 explicit Selection(IShellItemArray* a){
  if(!a||FAILED(a->GetCount(&count))||count==0)return;
  wstring p;
  if(FAILED(pathOf(a,0,p))){count=0;return;}
  if(count>1){
   stem=parentStem(p);
   return;
  }
  stem=p.substr(p.find_last_of(L'\\')+1);
  size_t dot=stem.rfind(L'.');if(dot==wstring::npos)return;
  SFGAOF attr=0;
  if(SUCCEEDED(a->GetAttributes(SIATTRIBFLAGS_AND,SFGAO_FOLDER|SFGAO_STREAM,&attr))&&
     (attr&SFGAO_FOLDER)&&!(attr&SFGAO_STREAM))return;
  wstring ext=stem.substr(dot+1);
  if(dot)stem.resize(dot);
  for(auto& c:ext)if(c>=L'A'&&c<=L'Z')c+=32;
  iso=ext==L"iso"||(ext==L"001"&&suffix(stem,L".iso"));
  static const wstring supported=L" zip zipx 7z rar gz tgz tar xz txz zst tzst br tbr lzma tlz lz4 tlz4 bz2 bzip2 tbz tbz2 gzip zlib sz cpio ar deb cbz cbr cbt cb7 apk jar iso 001 ";
  archive=(!ext.empty()&&ext.find(L' ')==wstring::npos&&supported.find(L" "+ext+L" ")!=wstring::npos)||
    (ext.size()>=3&&ext.size()<=6&&ext[0]==L'z'&&ext.find_first_not_of(L"0123456789",1)==wstring::npos);
 }
 bool show(unsigned i)const{
  if(!count)return false;
  if(i>=1&&i<=4)return archive;
  if(i==5)return iso;
  return i!=8||count>1;
 }
 wstring title(unsigned i)const{
  WORD lang=PRIMARYLANGID(GetUserDefaultUILanguage());
  const auto& item=items[i];
  if((i==6||i==7)&&!stem.empty()&&stem.size()<48){
   auto dest=stem+(i==6?L".zip":L".7z");
   if(lang==LANG_CHINESE)return L"压缩为“"+dest+L"”";
   if(lang==LANG_JAPANESE)return L"「"+dest+L"」に圧縮";
   return L"Compress to “"+dest+L"”";
  }
  return lang==LANG_CHINESE?item.zh:lang==LANG_JAPANESE?item.ja:item.en;
 }
};

static HRESULT launch(unsigned i,IShellItemArray* files){
 if(!i||i>=std::size(items)||!files)return E_INVALIDARG;
 auto program=exe();if(program.empty())return E_FAIL;
 wstring cmd=L"\""+program+L"\" --shell "+items[i].op;
 DWORD count=0;if(FAILED(files->GetCount(&count))||!count)return E_INVALIDARG;
 for(DWORD j=0;j<count;j++){
  wstring path;
  HRESULT hr=pathOf(files,j,path);if(FAILED(hr))return hr;
  if(path.empty()||path.find(L'"')!=wstring::npos||path.back()==L'\\')return E_INVALIDARG;
  cmd+=L" \""+path+L"\"";
  if(cmd.size()>=32767)return HRESULT_FROM_WIN32(ERROR_FILENAME_EXCED_RANGE);
 }
 STARTUPINFOW si={sizeof(si)};PROCESS_INFORMATION pi={};
 if(!CreateProcessW(program.c_str(),cmd.data(),nullptr,nullptr,FALSE,0,nullptr,nullptr,&si,&pi))
  return HRESULT_FROM_WIN32(GetLastError());
 CloseHandle(pi.hThread);CloseHandle(pi.hProcess);
 return S_OK;
}

struct Lifetime{
 std::atomic<long> refs{1};
 Lifetime(){++active;}
 virtual ~Lifetime(){--active;}
};
#define REF_COUNT \
 ULONG STDMETHODCALLTYPE AddRef() override {return ++refs;} \
 ULONG STDMETHODCALLTYPE Release() override {auto n=--refs;if(!n)delete this;return n;}
#define COM_TRY try
#define COM_CATCH catch(...){return E_OUTOFMEMORY;}

class Command final:public IExplorerCommand,public IShellExtInit,public IContextMenu,public Lifetime{
 const unsigned id;
 ComPtr<IDataObject> pending;
 ComPtr<IShellItemArray> selection;
 vector<unsigned> actions;
 HBITMAP bitmap=nullptr;
public:
 explicit Command(unsigned i=0):id(i){}
 ~Command(){if(bitmap)DeleteObject(bitmap);}
 REF_COUNT
 HRESULT STDMETHODCALLTYPE QueryInterface(REFIID iid,void** result)override{
  if(!result)return E_POINTER;
  *result=nullptr;
  if(iid==IID_IUnknown||iid==IID_IExplorerCommand)*result=static_cast<IExplorerCommand*>(this);
  else if(iid==IID_IShellExtInit&&!id)*result=static_cast<IShellExtInit*>(this);
  else if(iid==IID_IContextMenu&&!id)*result=static_cast<IContextMenu*>(this);
  else return E_NOINTERFACE;
  AddRef();return S_OK;
 }
 HRESULT STDMETHODCALLTYPE GetTitle(IShellItemArray* a,PWSTR* out)override COM_TRY{
  if(!out)return E_POINTER;
  auto s=(id==6||id==7)?Selection::cached(a):Selection(nullptr);
  return SHStrDupW(s.title(id).c_str(),out);
 }COM_CATCH
 HRESULT STDMETHODCALLTYPE GetIcon(IShellItemArray*,PWSTR* out)override COM_TRY{
  if(!out)return E_POINTER;
  return SHStrDupW((exe()+L",0").c_str(),out);
 }COM_CATCH
 HRESULT STDMETHODCALLTYPE GetToolTip(IShellItemArray*,PWSTR* out)override{*out=nullptr;return E_NOTIMPL;}
 HRESULT STDMETHODCALLTYPE GetCanonicalName(GUID* out)override{*out=modern;out->Data1+=id;return S_OK;}
 HRESULT STDMETHODCALLTYPE GetState(IShellItemArray* a,BOOL allowSlow,EXPCMDSTATE* state)override COM_TRY{
  if(!state)return E_POINTER;
  *state=ECS_HIDDEN;
  DWORD count=0;
  if(!a||FAILED(a->GetCount(&count))||!count)return S_OK;
  if(id>=1&&id<=5){
   if(count!=1)return S_OK;
   // Avoid path resolution and provider attribute queries on Explorer's UI thread.
   if(!allowSlow)return E_PENDING;
   if(!Selection(a).show(id))return S_OK;
  }
  if(id!=8||count>1)*state=ECS_ENABLED;
  return S_OK;
 }COM_CATCH
 HRESULT STDMETHODCALLTYPE Invoke(IShellItemArray* a,IBindCtx*)override COM_TRY{return launch(id,a);}COM_CATCH
 HRESULT STDMETHODCALLTYPE GetFlags(EXPCMDFLAGS* flags)override{*flags=!id?ECF_HASSUBCOMMANDS:id==9?ECF_SEPARATORBEFORE:ECF_DEFAULT;return S_OK;}
 HRESULT STDMETHODCALLTYPE EnumSubCommands(IEnumExplorerCommand**)override;

 HRESULT STDMETHODCALLTYPE Initialize(PCIDLIST_ABSOLUTE,IDataObject* data,HKEY)override{
  selection.Reset();
  actions.clear();
  pending=data;
  return data?S_OK:E_INVALIDARG;
 }
 HRESULT STDMETHODCALLTYPE QueryContextMenu(HMENU menu,UINT pos,UINT first,UINT last,UINT flags)override COM_TRY{
  // A double-click / default-verb probe does not need an item array.
  if(flags&(CMF_DEFAULTONLY|CMF_NOVERBS))return S_OK;
  if(!selection&&pending){
   HRESULT hr=SHCreateShellItemArrayFromDataObject(pending.Get(),IID_PPV_ARGS(&selection));
   pending.Reset();
   if(FAILED(hr))return S_OK;
  }
  if(!selection)return S_OK;
  Selection s(selection.Get());actions.clear();
  if(!s.count)return S_OK;
  HMENU sub=CreatePopupMenu();if(!sub)return E_FAIL;
  for(unsigned i=1;i<std::size(items)&&first+actions.size()<=last;i++){
   if(!s.show(i))continue;
   if((i==6||i==9)&&!actions.empty())AppendMenuW(sub,MF_SEPARATOR,0,nullptr);
   auto label=s.title(i);
   for(size_t p=0;(p=label.find(L'&',p))!=wstring::npos;p+=2)label.insert(p,1,L'&');
   if(AppendMenuW(sub,MF_STRING,first+actions.size(),label.c_str()))actions.push_back(i);
  }
  if(actions.empty()||!InsertMenuW(menu,pos,MF_BYPOSITION|MF_POPUP,UINT_PTR(sub),s.title(0).c_str())){
   DestroyMenu(sub);return S_OK;
  }
  if(!bitmap){
   HICON icon=nullptr;
   if(ExtractIconExW(exe().c_str(),0,nullptr,&icon,1)&&icon){
    int n=GetSystemMetrics(SM_CXSMICON);
    BITMAPINFO b={};b.bmiHeader={sizeof(BITMAPINFOHEADER),n,-n,1,32,BI_RGB};
    HDC dc=CreateCompatibleDC(nullptr);void *bits=nullptr;
    bitmap=CreateDIBSection(dc,&b,DIB_RGB_COLORS,&bits,nullptr,0);
    if(dc&&bitmap){
     auto prev=SelectObject(dc,bitmap);DrawIconEx(dc,0,0,icon,n,n,0,nullptr,DI_NORMAL);SelectObject(dc,prev);
    }
    DeleteDC(dc);DestroyIcon(icon);
   }
  }
  if(bitmap){MENUITEMINFOW m={sizeof(m)};m.fMask=MIIM_BITMAP;m.hbmpItem=bitmap;SetMenuItemInfoW(menu,pos,TRUE,&m);}
  return MAKE_HRESULT(SEVERITY_SUCCESS,0,WORD(actions.size()));
 }COM_CATCH
 HRESULT STDMETHODCALLTYPE InvokeCommand(CMINVOKECOMMANDINFO* info)override COM_TRY{
  if(!info||HIWORD(info->lpVerb)||LOWORD(info->lpVerb)>=actions.size())return E_INVALIDARG;
  return launch(actions[LOWORD(info->lpVerb)],selection.Get());
 }COM_CATCH
 HRESULT STDMETHODCALLTYPE GetCommandString(UINT_PTR,UINT,UINT*,CHAR*,UINT)override{return E_NOTIMPL;}
};

class Enumerator final:public IEnumExplorerCommand,public Lifetime{
 ULONG cursor=1;
public:
 REF_COUNT
 HRESULT STDMETHODCALLTYPE QueryInterface(REFIID iid,void** out)override{
  if(!out)return E_POINTER;
  *out=nullptr;if(iid!=IID_IUnknown&&iid!=IID_IEnumExplorerCommand)return E_NOINTERFACE;
  *out=static_cast<IEnumExplorerCommand*>(this);AddRef();return S_OK;
 }
 HRESULT STDMETHODCALLTYPE Next(ULONG count,IExplorerCommand** out,ULONG* fetched)override{
  if(!out||(!fetched&&count!=1))return E_POINTER;
  ULONG n=0;
  if(fetched)*fetched=0;
  while(n<count&&cursor<std::size(items)){
   auto c=new(std::nothrow)Command(cursor);
   if(!c){while(n)out[--n]->Release();return E_OUTOFMEMORY;}
   out[n++]=c;cursor++;
  }
  if(fetched)*fetched=n;
  return n==count?S_OK:S_FALSE;
 }
 HRESULT STDMETHODCALLTYPE Skip(ULONG n)override{
  auto k=std::min<ULONG>(n,ULONG(std::size(items))-cursor);cursor+=k;return n==k?S_OK:S_FALSE;
 }
 HRESULT STDMETHODCALLTYPE Reset()override{cursor=1;return S_OK;}
 HRESULT STDMETHODCALLTYPE Clone(IEnumExplorerCommand** out)override{
  auto copy=new(std::nothrow)Enumerator();if(!copy)return E_OUTOFMEMORY;
  copy->cursor=cursor;*out=copy;return S_OK;
 }
};

HRESULT Command::EnumSubCommands(IEnumExplorerCommand** out){
 *out=nullptr;if(id)return E_NOTIMPL;
 *out=new(std::nothrow)Enumerator();
 return *out?S_OK:E_OUTOFMEMORY;
}
#include "ZipPreview.h"
class Factory final:public IClassFactory,public Lifetime{
public:
 bool preview=false;
 REF_COUNT
 HRESULT STDMETHODCALLTYPE QueryInterface(REFIID iid,void** out)override{
  *out=nullptr;if(iid!=IID_IUnknown&&iid!=IID_IClassFactory)return E_NOINTERFACE;
  *out=static_cast<IClassFactory*>(this);AddRef();return S_OK;
 }
 HRESULT STDMETHODCALLTYPE CreateInstance(IUnknown* parent,REFIID iid,void** out)override{
  if(parent)return CLASS_E_NOAGGREGATION;
  if(preview){auto p=new(std::nothrow)ZipPreview();if(!p)return E_OUTOFMEMORY;auto hr=p->QueryInterface(iid,out);p->Release();return hr;}
  auto c=new(std::nothrow)Command();if(!c)return E_OUTOFMEMORY;
  HRESULT hr=c->QueryInterface(iid,out);c->Release();return hr;
 }
 HRESULT STDMETHODCALLTYPE LockServer(BOOL lock)override{active+=lock?1:-1;return S_OK;}
};
STDAPI DllGetClassObject(REFCLSID id,REFIID iid,void** out){
 if(id!=clsid&&id!=modern&&id!=zipPreview)return CLASS_E_CLASSNOTAVAILABLE;
 auto f=new(std::nothrow)Factory();if(!f)return E_OUTOFMEMORY;
 f->preview=id==zipPreview;
 HRESULT hr=f->QueryInterface(iid,out);f->Release();return hr;
}
STDAPI DllCanUnloadNow(){return active?S_FALSE:S_OK;}
BOOL WINAPI DllMain(HINSTANCE h,DWORD reason,void*){
 if(reason==DLL_PROCESS_ATTACH)module=h;
 return TRUE;
}
