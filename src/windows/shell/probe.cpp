// Exercise both menu contracts without registering anything or invoking a verb.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <shlobj.h>
#include <wrl/client.h>
#include <cstdio>
#include <shlwapi.h>
#include <propsys.h>
#include <commctrl.h>
#include <string>
using Microsoft::WRL::ComPtr;
#define CHECK(e) do{if(!(e)){fprintf(stderr,"Failed shell check at line %d: %s\n",__LINE__,#e);return 1;}}while(false)
int wmain(int argc,wchar_t** argv){
 CHECK(argc==4);
 CHECK(SUCCEEDED(CoInitializeEx(nullptr,COINIT_APARTMENTTHREADED)));
 HMODULE lib=LoadLibraryW(argv[1]);CHECK(lib);
 auto create=reinterpret_cast<decltype(&DllGetClassObject)>(GetProcAddress(lib,"DllGetClassObject"));
 auto idle=reinterpret_cast<decltype(&DllCanUnloadNow)>(GetProcAddress(lib,"DllCanUnloadNow"));
 CHECK(create&&idle);
 CLSID id,modern;
 {
  CLSID z;CHECK(SUCCEEDED(CLSIDFromString(L"{D80222E5-73EF-44B8-9E45-A8EFD7116043}",&z)));
  ComPtr<IClassFactory> f;CHECK(SUCCEEDED(create(z,IID_PPV_ARGS(&f))));
  ComPtr<IInitializeWithStream> init;CHECK(SUCCEEDED(f->CreateInstance(nullptr,IID_PPV_ARGS(&init))));
  ComPtr<IStream> stream;CHECK(SUCCEEDED(SHCreateStreamOnFileEx(argv[2],STGM_READ|STGM_SHARE_DENY_NONE,0,FALSE,nullptr,&stream)));
  CHECK(SUCCEEDED(init->Initialize(stream.Get(),STGM_READ)));
  ComPtr<IPreviewHandler> handler;CHECK(SUCCEEDED(init.As(&handler)));
  HWND host=CreateWindowW(L"STATIC",L"",WS_POPUP,0,0,320,240,nullptr,nullptr,nullptr,nullptr);
  RECT r={0,0,320,240};CHECK(host&&SUCCEEDED(handler->SetWindow(host,&r)));
  CHECK(SUCCEEDED(handler->DoPreview()));
  HWND tree=GetWindow(host,GW_CHILD);
  CHECK(tree&&TreeView_GetCount(tree)>=4&&TreeView_GetImageList(tree,TVSIL_NORMAL));
  auto root=TreeView_GetRoot(tree);
  auto dir=TreeView_GetChild(tree,root);
  CHECK(root&&dir&&TreeView_Expand(tree,dir,TVE_EXPAND));
  bool found=false;
  for(auto i=TreeView_GetChild(tree,dir);i;i=TreeView_GetNextSibling(tree,i)){
   wchar_t text[1024]{};
   TVITEMW item{};item.mask=TVIF_TEXT;item.hItem=i;item.pszText=text;item.cchTextMax=1024;
   CHECK(TreeView_GetItem(tree,&item));
   if(wcsstr(text,L"AppxManifest.xml"))found=true;
  }
  CHECK(found&&TreeView_Expand(tree,dir,TVE_COLLAPSE));
  r.right=500;CHECK(SUCCEEDED(handler->SetRect(&r)));
  RECT actual{};CHECK(GetClientRect(tree,&actual)&&actual.right==500);
  printf("ZIP preview: tree, system icons, expand, member name, collapse and resize OK\n");
  CHECK(SUCCEEDED(handler->Unload()));DestroyWindow(host);
 }
 CHECK(SUCCEEDED(CLSIDFromString(L"{7E2713EF-BD3A-490A-92B0-60C2CFE48ABA}",&modern)));
 CHECK(SUCCEEDED(CLSIDFromString(L"{F64FD138-DCA7-4964-94E1-58AEAEB02371}",&id)));
 {
  ComPtr<IClassFactory> factory,packaged;
  CHECK(SUCCEEDED(create(modern,IID_PPV_ARGS(&packaged))));
  CHECK(SUCCEEDED(create(id,IID_PPV_ARGS(&factory))));
  PIDLIST_ABSOLUTE p[2]={};
  for(int i=0;i<2;i++)CHECK(SUCCEEDED(SHParseDisplayName(argv[i+2],nullptr,&p[i],0,nullptr)));
  for(int n=1;n<=2;n++){
   ComPtr<IShellItemArray> files;
   CHECK(SUCCEEDED(SHCreateShellItemArrayFromIDLists(n,(PCIDLIST_ABSOLUTE*)p,&files)));
   ComPtr<IExplorerCommand> root;
   CHECK(SUCCEEDED(packaged->CreateInstance(nullptr,IID_PPV_ARGS(&root))));
   EXPCMDSTATE rootState;
   CHECK(root->GetState(files.Get(),FALSE,&rootState)==S_OK&&rootState==ECS_ENABLED);
   EXPCMDFLAGS flags;
   CHECK(SUCCEEDED(root->GetFlags(&flags))&&(flags&ECF_HASSUBCOMMANDS));
   ComPtr<IEnumExplorerCommand> list;
   CHECK(SUCCEEDED(root->EnumSubCommands(&list)));
   GUID canonical;
   CHECK(SUCCEEDED(root->GetCanonicalName(&canonical))&&canonical==modern);
   int visible=0,deferred=0,index=0;
   std::wstring titles[2];
   UINT ids[2]{};
   while(true){
    ComPtr<IExplorerCommand> item;
    if(list->Next(1,&item,nullptr)!=S_OK)break;
    index++;
    EXPCMDSTATE state;
    HRESULT fast=item->GetState(files.Get(),FALSE,&state);
    CHECK(fast==S_OK||fast==E_PENDING);
    if(fast==E_PENDING)deferred++;
    EXPCMDSTATE fastState=state;
    CHECK(SUCCEEDED(item->GetState(files.Get(),TRUE,&state)));
    CHECK(fast==E_PENDING||fastState==state);
    if(state==ECS_HIDDEN)continue;
    PWSTR label=nullptr;
    CHECK(SUCCEEDED(item->GetTitle(files.Get(),&label))&&label&&*label);
    if(index==6||index==7){
     std::wstring dest=n==1?L"test":L"Downloads";
     dest+=index==6?L".zip":L".7z";
     CHECK(wcsstr(label,dest.c_str()));
     titles[index-6]=label;
     ids[index-6]=1+visible;
    }
    CHECK(SUCCEEDED(item->GetFlags(&flags))&&bool(flags&ECF_SEPARATORBEFORE)==(index==9));
    PWSTR icon=nullptr;
    CHECK(SUCCEEDED(item->GetIcon(files.Get(),&icon))&&icon&&wcsstr(icon,L"FoldArc.exe,0"));
    CoTaskMemFree(icon);
    CoTaskMemFree(label);visible++;
   }
   CHECK(visible==(n==1?7:4));
   CHECK(deferred==(n==1?5:0));
   ComPtr<IDataObject> data;
   CHECK(SUCCEEDED(files->BindToHandler(nullptr,BHID_DataObject,IID_PPV_ARGS(&data))));
   ComPtr<IShellExtInit> init;
   CHECK(SUCCEEDED(factory->CreateInstance(nullptr,IID_PPV_ARGS(&init))));
   CHECK(SUCCEEDED(init->Initialize(nullptr,data.Get(),nullptr)));
   ComPtr<IContextMenu> classic;
   CHECK(SUCCEEDED(init.As(&classic)));
   HMENU menu=CreatePopupMenu();
   CHECK(classic->QueryContextMenu(menu,0,1,100,CMF_DEFAULTONLY)==S_OK&&GetMenuItemCount(menu)==0);
   CHECK(classic->QueryContextMenu(menu,0,1,100,CMF_NOVERBS)==S_OK&&GetMenuItemCount(menu)==0);
   auto added=classic->QueryContextMenu(menu,0,1,100,CMF_NORMAL);
   CHECK(SUCCEEDED(added)&&HRESULT_CODE(added)==visible&&GetSubMenu(menu,0));
   HMENU sub=GetSubMenu(menu,0);
   int count=GetMenuItemCount(sub);
   CHECK(count==visible+(n==1?2:1));
   for(int i=0;i<2;i++){
    wchar_t text[256]{};
    CHECK(GetMenuStringW(sub,ids[i],text,256,MF_BYCOMMAND)>0);
    CHECK(titles[i]==text);
   }
   CHECK(GetMenuState(sub,count-2,MF_BYPOSITION)&MF_SEPARATOR);
   CHECK(GetMenuItemID(sub,count-1)==UINT(visible));
   DestroyMenu(menu);
   printf("Selection %d: %d modern and %d classic actions\n",n,visible,HRESULT_CODE(added));
  }
  for(auto item:p)CoTaskMemFree(item);
 }
 CHECK(idle()==S_OK);
 FreeLibrary(lib);CoUninitialize();return 0;
}
