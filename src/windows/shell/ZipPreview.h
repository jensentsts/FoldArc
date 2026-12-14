// Loaded in the Preview Handler surrogate. Read only the ZIP central directory.
#pragma once
#include <propsys.h>
static constexpr CLSID zipPreview={0xd80222e5,0x73ef,0x44b8,{0x9e,0x45,0xa8,0xef,0xd7,0x11,0x60,0x43}};
class ZipPreview final:public IPreviewHandler,public IInitializeWithStream,public IObjectWithSite,public Lifetime {
 ComPtr<IStream> src;
 ComPtr<IUnknown> site;
 HWND parent=nullptr,child=nullptr;
 RECT area{};
 bool readAt(ULONGLONG offset,void* p,ULONG n){
  LARGE_INTEGER where{};where.QuadPart=offset;ULONG got=0;
  return SUCCEEDED(src->Seek(where,STREAM_SEEK_SET,nullptr))&&SUCCEEDED(src->Read(p,n,&got))&&got==n;
 }
 static unsigned u16(const BYTE*p){return unsigned(p[0])|(unsigned(p[1])<<8);}
 static unsigned u32(const BYTE*p){return u16(p)|(u16(p+2)<<16);}
 wstring listing(){
  STATSTG st{};
  if(FAILED(src->Stat(&st,STATFLAG_NONAME))||st.cbSize.QuadPart<22)return {};
  const auto end=st.cbSize.QuadPart;
  const int n=int(std::min<ULONGLONG>(65557,end));
  vector<BYTE> tail(n);
  if(!readAt(end-n,tail.data(),n))return {};
  for(int i=n-22;i>=0;--i){
   auto e=tail.data()+i;
   if(u32(e)!=0x06054b50||i+22+u16(e+20)!=n)continue;
   const unsigned count=u16(e+10);
   ULONGLONG offset=u32(e+16),limit=offset+u32(e+12);
   if(u32(e+4)||count==65535||limit>end-n+i)return {};
   wstring text=L"ZIP    ·    "+std::to_wstring(count)+L" items\r\n\r\n";
   for(unsigned j=0;j<count;++j){
    if(j>=200||text.size()>48000){text+=L"…";break;}
    BYTE h[46];
    if(offset+46>limit||!readAt(offset,h,46)||u32(h)!=0x02014b50)return {};
    auto len=u16(h+28);
    auto next=offset+46+len+u16(h+30)+u16(h+32);
    if(!len||next>limit)return {};
    char bytes[768];int take=int(std::min<unsigned>(len,sizeof bytes));
    if(!readAt(offset+46,bytes,take))return {};
    wchar_t name[768];
    int k=MultiByteToWideChar(CP_UTF8,MB_ERR_INVALID_CHARS,bytes,take,name,768);
    if(!k)k=MultiByteToWideChar(CP_ACP,0,bytes,take,name,768);
    for(int z=0;z<k;++z)if(name[z]<32||(name[z]>=0x202a&&name[z]<=0x202e))name[z]=L' ';
    text.append(name,k);if(len>768)text+=L"…";
    text+=L"\r\n";offset=next;
   }
   return text;
  }
  return {};
 }
public:
 REF_COUNT
 ~ZipPreview(){Unload();}
 HRESULT STDMETHODCALLTYPE QueryInterface(REFIID iid,void** out)override{
  if(!out)return E_POINTER;*out=nullptr;
  if(iid==IID_IUnknown||iid==__uuidof(IPreviewHandler))*out=static_cast<IPreviewHandler*>(this);
  else if(iid==__uuidof(IInitializeWithStream))*out=static_cast<IInitializeWithStream*>(this);
  else if(iid==IID_IObjectWithSite)*out=static_cast<IObjectWithSite*>(this);
  else return E_NOINTERFACE;
  AddRef();return S_OK;
 }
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
  auto text=listing();if(text.empty())return E_FAIL;
  child=CreateWindowExW(0,L"EDIT",text.c_str(),WS_CHILD|WS_VISIBLE|WS_VSCROLL|ES_MULTILINE|ES_READONLY|ES_AUTOVSCROLL,0,0,1,1,parent,nullptr,module,nullptr);
  if(!child)return E_FAIL;
  SendMessageW(child,WM_SETFONT,(WPARAM)GetStockObject(DEFAULT_GUI_FONT),TRUE);
  return SetRect(&area);
 } COM_CATCH
 HRESULT STDMETHODCALLTYPE Unload()override{if(child)DestroyWindow(child);child=nullptr;src.Reset();return S_OK;}
 HRESULT STDMETHODCALLTYPE SetFocus()override{if(!child)return E_FAIL;::SetFocus(child);return S_OK;}
 HRESULT STDMETHODCALLTYPE QueryFocus(HWND*out)override{if(!out)return E_POINTER;*out=::GetFocus();return *out?S_OK:S_FALSE;}
 HRESULT STDMETHODCALLTYPE TranslateAccelerator(MSG*msg)override{
  ComPtr<IPreviewHandlerFrame> frame;
  return site&&SUCCEEDED(site.As(&frame))?frame->TranslateAccelerator(msg):S_FALSE;
 }
};
