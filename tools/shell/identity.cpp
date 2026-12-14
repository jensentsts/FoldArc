// Only this activation target carries the optional sparse package identity.
// The editor and CLI must also launch when no package has been registered.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <cwchar>

int WINAPI wWinMain(HINSTANCE,HINSTANCE,PWSTR,int){
 wchar_t target[32768];
 DWORD n=GetModuleFileNameW(nullptr,target,ARRAYSIZE(target));
 if(!n||n>=ARRAYSIZE(target))return 1;
 auto leaf=wcsrchr(target,L'\\');
 if(!leaf||wcscpy_s(leaf+1,ARRAYSIZE(target)-(leaf+1-target),L"FoldArc.exe"))return 1;
 STARTUPINFOW si={sizeof(si)};
 PROCESS_INFORMATION pi={};
 if(!CreateProcessW(target,nullptr,nullptr,nullptr,FALSE,0,nullptr,nullptr,&si,&pi))return 1;
 CloseHandle(pi.hThread);CloseHandle(pi.hProcess);
 return 0;
}
