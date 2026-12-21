#pragma once
#include <windows.h>
#include <string>
#include <vector>
#include <memory>
#include <mutex>
#include <utility>

// Only the UI process reads this snapshot. The isolated provider owns all COM
// pointers, menu handles and the exact ordinals allocated by QueryContextMenu.
namespace foldarc::extensions {
constexpr int slots = 32;
constexpr int capacity = 65536;
struct Entry {
    wchar_t title[160];
    bool nested;
};
struct Exchange {
    volatile LONG state; // 0 loading, 1 ready, -1 dismissed, 2+i chosen
    int count;
    bool background;
    Entry rows[slots];
    wchar_t paths[capacity];
};
struct Mapping {
    HANDLE handle{};
    Exchange *data{};
    bool map(HANDLE h) {
        handle = h;
        if (handle)
            data = static_cast<Exchange *>(MapViewOfFile(handle, FILE_MAP_WRITE, 0, 0, sizeof(Exchange)));
        return data != nullptr;
    }
    ~Mapping() {
        if (data)
            UnmapViewOfFile(data);
        if (handle)
            CloseHandle(handle);
    }
};
struct Session : Mapping {
    HANDLE process{};
    ~Session() {
        if (process)
            CloseHandle(process);
        if (data) {
            InterlockedCompareExchange(&data->state, -1, 0);
            InterlockedCompareExchange(&data->state, -1, 1);
        }
    }
    void invoke(int index) {
        if (process)
            AllowSetForegroundWindow(GetProcessId(process));
        InterlockedCompareExchange(&data->state, 2 + index, 1);
    }
};
struct Scope {
    std::wstring names;
    bool background{};
};
inline std::mutex guard;
inline Scope current;
inline std::shared_ptr<Session> start() {
    Scope input;
    {
        std::lock_guard<std::mutex> lock(guard);
        input = current;
    }
    if (input.names.empty() || input.names.size() >= capacity)
        return {};
    auto session = std::make_shared<Session>();
    // Private anonymous mapping inherited only by this helper. No path is
    // passed in the command line or written to disk.
    SECURITY_ATTRIBUTES sa{sizeof(SECURITY_ATTRIBUTES), nullptr, TRUE};
    if (!session->map(
            CreateFileMappingW(INVALID_HANDLE_VALUE, &sa, PAGE_READWRITE, 0, sizeof(Exchange), nullptr)))
        return {};
    auto &data = *session->data;
    data.background = input.background;
    std::copy(input.names.begin(), input.names.end(), data.paths);
    wchar_t exe[32768];
    auto len = GetModuleFileNameW(nullptr, exe, 32768);
    if (!len || len >= 32768)
        return {};
    auto args = L"\"" + std::wstring(exe) + L"\" --foldarc-extension-host " +
                std::to_wstring(reinterpret_cast<UINT_PTR>(session->handle));
    SIZE_T bytes = 0;
    InitializeProcThreadAttributeList(nullptr, 1, 0, &bytes);
    std::vector<unsigned char> buffer(bytes);
    STARTUPINFOEXW si{};
    si.StartupInfo.cb = sizeof(si);
    si.lpAttributeList = reinterpret_cast<LPPROC_THREAD_ATTRIBUTE_LIST>(buffer.data());
    if (!InitializeProcThreadAttributeList(si.lpAttributeList, 1, 0, &bytes))
        return {};
    PROCESS_INFORMATION proc{};
    bool ok = UpdateProcThreadAttribute(si.lpAttributeList, 0, PROC_THREAD_ATTRIBUTE_HANDLE_LIST,
                                        &session->handle, sizeof(HANDLE), nullptr, nullptr) &&
              CreateProcessW(exe, args.data(), nullptr, nullptr, TRUE,
                             EXTENDED_STARTUPINFO_PRESENT | CREATE_NO_WINDOW, nullptr, nullptr,
                             &si.StartupInfo, &proc);
    DeleteProcThreadAttributeList(si.lpAttributeList);
    SetHandleInformation(session->handle, HANDLE_FLAG_INHERIT, 0);
    if (!ok)
        return {};
    CloseHandle(proc.hThread);
    session->process = proc.hProcess;
    AllowSetForegroundWindow(proc.dwProcessId);
    return session;
}
} // namespace foldarc::extensions
