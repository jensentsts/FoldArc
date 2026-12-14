// Read only directory metadata. Never unpack files or invoke their programs.
#pragma once
#include <propsys.h>
#include <commctrl.h>
#include <map>
#pragma comment(lib,"comctl32.lib")

static constexpr CLSID zipPreview={0xd80222e5,0x73ef,0x44b8,{0x9e,0x45,0xa8,0xef,0xd7,0x11,0x60,0x43}};
class ZipPreview final : public IPreviewHandler, public IInitializeWithStream,
 public IObjectWithSite, public IPreviewHandlerVisuals, public IOleWindow, public Lifetime {
 ComPtr<IStream> src;
 ComPtr<IUnknown> site;
 HWND parent=nullptr,child=nullptr;
 RECT area{};
 COLORREF background=GetSysColor(COLOR_WINDOW),foreground=GetSysColor(COLOR_WINDOWTEXT);
 bool readAt(ULONGLONG offset,void* p,ULONG n){
  LARGE_INTEGER where{};where.QuadPart=offset;ULONG got=0;
  return SUCCEEDED(src->Seek(where,STREAM_SEEK_SET,nullptr))&&SUCCEEDED(src->Read(p,n,&got))&&got==n;
 }
 static unsigned u16(const BYTE*p){return unsigned(p[0])|(unsigned(p[1])<<8);}
 static unsigned u32(const BYTE*p){return u16(p)|(u16(p+2)<<16);}
 static ULONGLONG u64(const BYTE*p){return u32(p)|(ULONGLONG(u32(p+4))<<32);}
 // Refuse spanned archives. For a large central directory read only its
 // prefix in one call, avoiding a cross-process round trip per name.
 bool directory(vector<BYTE>& data,ULONGLONG& count){
  STATSTG st{};
  if(FAILED(src->Stat(&st,STATFLAG_NONAME))||st.cbSize.QuadPart<22)return false;
  const auto end=st.cbSize.QuadPart;
  const int n=int(std::min<ULONGLONG>(65557,end));
  vector<BYTE> tail(n);
  if(!readAt(end-n,tail.data(),n))return false;
  for(int i=n-22;i>=0;--i){
   auto e=tail.data()+i;
   if(u32(e)!=0x06054b50||i+22+u16(e+20)!=n)continue;
   if(u32(e+4)||u16(e+8)!=u16(e+10))return false;
   count=u16(e+10);
   ULONGLONG offset=u32(e+16),length=u32(e+12),stop=end-n+i;
   if(count==65535||length==0xffffffff||offset==0xffffffff){
    BYTE locator[20],record[56];
    if(stop<20||!readAt(stop-20,locator,20)||u32(locator)!=0x07064b50||
       u32(locator+4)!=0||u32(locator+16)!=1||u64(locator+8)>stop-20)return false;
    stop=u64(locator+8);
    if(!readAt(stop,record,56)||u32(record)!=0x06064b50||u64(record+4)<44||
       u64(record+16)||u64(record+24)!=u64(record+32))return false;
    count=u64(record+32);length=u64(record+40);offset=u64(record+48);
   }
   if(offset>stop||length>stop-offset||count>length/46)return false;
   data.resize(size_t(std::min<ULONGLONG>(length,4u<<20)));
   return data.empty()||readAt(offset,data.data(),ULONG(data.size()));
  }
  return false;
 }
 void colors(){
  if(child){TreeView_SetBkColor(child,background);TreeView_SetTextColor(child,foreground);}
 }
 bool populate(){
  vector<BYTE> bytes;
  ULONGLONG count=0;
  if(!directory(bytes,count))return false;
  SHFILEINFOW info{};
  auto icons=[&](const wchar_t* name,DWORD attr){
   return SHGetFileInfoW(name,attr,&info,sizeof info,SHGFI_USEFILEATTRIBUTES|SHGFI_SYSICONINDEX|SHGFI_SMALLICON);
  };
  auto images=reinterpret_cast<HIMAGELIST>(icons(L"folder",FILE_ATTRIBUTE_DIRECTORY));
  if(images)TreeView_SetImageList(child,images,TVSIL_NORMAL);
  const int folder=info.iIcon;
  icons(L"file",FILE_ATTRIBUTE_NORMAL);const int file=info.iIcon;
  icons(L"file.zip",FILE_ATTRIBUTE_NORMAL);
  auto add=[&](HTREEITEM parent,wstring text,int icon){
   TVINSERTSTRUCTW item{};
   item.hParent=parent;item.hInsertAfter=TVI_LAST;
   item.item.mask=TVIF_TEXT|TVIF_IMAGE|TVIF_SELECTEDIMAGE;
   item.item.pszText=text.data();item.item.iImage=item.item.iSelectedImage=icon;
   return TreeView_InsertItem(child,&item);
  };
  const auto root=add(TVI_ROOT,L"ZIP    ·    "+std::to_wstring(count),info.iIcon);
  if(!root)return false;
  std::map<std::pair<HTREEITEM,wstring>,HTREEITEM> dirs;
  std::map<wstring,int> cache;
  size_t pos=0;
  unsigned added=0;
  bool limited=false;
  for(ULONGLONG j=0;j<count;++j){
   if(j>=4096||added>=4096||pos+46>bytes.size()){limited=true;break;}
   auto h=bytes.data()+pos;
   if(u32(h)!=0x02014b50)return false;
   const auto len=u16(h+28);
   pos+=46+len+u16(h+30)+u16(h+32);
   if(pos>bytes.size()){limited=true;break;}
   if(!len||len>4096){limited=true;continue;}
   auto raw=reinterpret_cast<const char*>(h+46);
   wstring name(len,0);
   int k=MultiByteToWideChar(CP_UTF8,MB_ERR_INVALID_CHARS,raw,len,name.data(),len);
   if(!k)k=MultiByteToWideChar(CP_ACP,0,raw,len,name.data(),len);
   name.resize(k);
   for(auto& c:name){
    if(c==L'\\')c=L'/';
    else if(c<32||(c>=0x202a&&c<=0x202e)||(c>=0x2066&&c<=0x2069))c=L'�';
   }
   auto parent=root;
   size_t start=0;
   for(unsigned depth=0;start<name.size();++depth){
    if(depth>=64||added>=4096){limited=true;break;}
    size_t end=name.find(L'/',start);
    wstring part=name.substr(start,end-start);
    if(part==L".."){limited=true;break;}
    if(end!=wstring::npos){
     start=end+1;
     if(part.empty()||part==L".")continue;
     auto& dir=dirs[{parent,part}];
     if(!dir){dir=add(parent,part,folder);if(!dir)return false;++added;}
     parent=dir;
    }else{
     // Use only an alphanumeric suffix for a generic type icon, never a path.
     int icon=file;
     auto dot=part.find_last_of(L'.');
     if(dot!=wstring::npos&&part.size()-dot<=12&&
        part.find_first_not_of(L"0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ",dot+1)==wstring::npos){
      auto ext=part.substr(dot);
      if(!cache.count(ext)&&cache.size()<64&&icons((L"file"+ext).c_str(),FILE_ATTRIBUTE_NORMAL))cache[ext]=info.iIcon;
      if(cache.count(ext))icon=cache[ext];
     }
     wchar_t label[48]{};
     if(u32(h+24)!=0xffffffff&&StrFormatByteSizeW(u32(h+24),label,48))part+=wstring(L"     ")+label;
     if(!add(parent,part,icon))return false;
     ++added;break;
    }
   }
  }
  if(limited)add(root,L"…",file);
  TreeView_Expand(child,root,TVE_EXPAND);
  TreeView_SelectItem(child,root);
  return true;
 }
public:
 REF_COUNT
 ~ZipPreview(){Unload();}
 HRESULT STDMETHODCALLTYPE QueryInterface(REFIID iid,void** out)override{
  if(!out)return E_POINTER;*out=nullptr;
  if(iid==IID_IUnknown||iid==__uuidof(IPreviewHandler))*out=static_cast<IPreviewHandler*>(this);
  else if(iid==__uuidof(IInitializeWithStream))*out=static_cast<IInitializeWithStream*>(this);
  else if(iid==IID_IObjectWithSite)*out=static_cast<IObjectWithSite*>(this);
  else if(iid==__uuidof(IPreviewHandlerVisuals))*out=static_cast<IPreviewHandlerVisuals*>(this);
  else if(iid==IID_IOleWindow)*out=static_cast<IOleWindow*>(this);
  else return E_NOINTERFACE;
  AddRef();return S_OK;
 }
 HRESULT STDMETHODCALLTYPE SetBackgroundColor(COLORREF c)override{background=c;colors();return S_OK;}
 HRESULT STDMETHODCALLTYPE SetTextColor(COLORREF c)override{foreground=c;colors();return S_OK;}
 HRESULT STDMETHODCALLTYPE SetFont(const LOGFONTW*)override{return E_NOTIMPL;}
 HRESULT STDMETHODCALLTYPE GetWindow(HWND* out)override{if(!out)return E_POINTER;*out=child;return child?S_OK:E_FAIL;}
 HRESULT STDMETHODCALLTYPE ContextSensitiveHelp(BOOL)override{return E_NOTIMPL;}
 HRESULT STDMETHODCALLTYPE SetSite(IUnknown*s)override{site=s;return S_OK;}
 HRESULT STDMETHODCALLTYPE GetSite(REFIID iid,void**out)override{return site?site->QueryInterface(iid,out):E_FAIL;}
 HRESULT STDMETHODCALLTYPE Initialize(IStream*s,DWORD)override{if(!s||src)return E_INVALIDARG;src=s;return S_OK;}
 HRESULT STDMETHODCALLTYPE SetWindow(HWND w,const RECT*r)override{parent=w;if(child)SetParent(child,w);return SetRect(r);}
 HRESULT STDMETHODCALLTYPE SetRect(const RECT*r)override{
  if(!r)return E_POINTER;area=*r;
  if(child)MoveWindow(child,r->left,r->top,r->right-r->left,r->bottom-r->top,TRUE);
  return S_OK;
 }
 HRESULT STDMETHODCALLTYPE DoPreview()override COM_TRY {
  if(!src||!parent||child)return E_UNEXPECTED;
  INITCOMMONCONTROLSEX init{sizeof(init),ICC_TREEVIEW_CLASSES};
  if(!InitCommonControlsEx(&init))return E_FAIL;
  child=CreateWindowExW(0,WC_TREEVIEWW,L"",WS_CHILD|WS_TABSTOP|TVS_HASBUTTONS|TVS_HASLINES|
    TVS_LINESATROOT|TVS_SHOWSELALWAYS|TVS_FULLROWSELECT,0,0,1,1,parent,nullptr,module,nullptr);
  if(!child)return E_FAIL;
  SendMessageW(child,WM_SETFONT,(WPARAM)GetStockObject(DEFAULT_GUI_FONT),FALSE);
  TreeView_SetItemHeight(child,MulDiv(25,GetDpiForWindow(parent),96));
  colors();
  if(!populate()){DestroyWindow(child);child=nullptr;return E_FAIL;}
  SetRect(&area);
  ShowWindow(child,SW_SHOWNOACTIVATE);
  return S_OK;
 } COM_CATCH
 HRESULT STDMETHODCALLTYPE Unload()override{if(child)DestroyWindow(child);child=nullptr;src.Reset();return S_OK;}
 HRESULT STDMETHODCALLTYPE SetFocus()override{if(!child)return E_FAIL;::SetFocus(child);return S_OK;}
 HRESULT STDMETHODCALLTYPE QueryFocus(HWND*out)override{if(!out)return E_POINTER;*out=::GetFocus();return *out?S_OK:S_FALSE;}
 HRESULT STDMETHODCALLTYPE TranslateAccelerator(MSG*msg)override{
  if(child&&msg&&msg->message==WM_KEYDOWN&&msg->wParam>=VK_PRIOR&&msg->wParam<=VK_DOWN){
   SendMessageW(child,msg->message,msg->wParam,msg->lParam);return S_OK;
  }
  ComPtr<IPreviewHandlerFrame> frame;
  return site&&SUCCEEDED(site.As(&frame))?frame->TranslateAccelerator(msg):S_FALSE;
 }
};
