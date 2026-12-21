#pragma once
// One cancellable metadata reader for the native hosts. No file content,
// directory links, or unbounded work queues are needed for a selection.
#include <atomic>
#include <chrono>
#include <condition_variable>
#include <cstdint>
#include <cstdio>
#include <ctime>
#include <filesystem>
#include <memory>
#include <mutex>
#include <optional>
#include <string>
#include <thread>
#include <vector>
#include <utility>
#include <string_view>
#include <cerrno>
#ifdef _WIN32
#include <windows.h>
#else
#include <dirent.h>
#include <sys/stat.h>
#endif

namespace foldarc {
namespace facts {
using Path = std::filesystem::path;
using Rows = std::vector<std::pair<std::string, std::string>>;
using Clock = std::chrono::steady_clock;
using Bytes = std::uint64_t;
inline std::string sizeText(Bytes n) {
    if (n < 1024)
        return std::to_string(n) + " B";
    static const char *units[]{"B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"};
    double v = double(n);
    int i = 0;
    while (v >= 1024) {
        v /= 1024;
        ++i;
    }
    char buf[64];
    std::snprintf(buf, sizeof buf, "%.2f %s", v, units[i]);
    return buf;
}
inline std::string date(std::time_t t) {
    std::tm tm{};
#ifdef _WIN32
    if (localtime_s(&tm, &t))
        return {};
#else
    if (!localtime_r(&t, &tm))
        return {};
#endif
    char buf[32];
    std::strftime(buf, sizeof buf, "%Y-%m-%d %H:%M:%S", &tm);
    return buf;
}
struct Stats {
    Bytes size{}, allocation{};
    unsigned files{}, dirs{};
    bool folder{}, partial{}, linked{}, known{}, offline{};
    std::time_t created{}, modified{};
    Rows rows(const Path &p) const {
        auto parent = p.parent_path().u8string();
        Rows out{{"位置", std::string(parent.begin(), parent.end())}};
        if (!known) {
            out.emplace_back("状态", "无法读取属性");
            return out;
        }
        const std::string prefix = partial ? "≥ " : "";
        if (linked || offline)
            out.emplace_back("状态", linked ? "链接，未跟随" : "未下载");
        else {
            if (folder)
                out.emplace_back("包含", prefix + std::to_string(files) + " 个文件，" + std::to_string(dirs) +
                                             " 个文件夹");
            out.emplace_back("大小", prefix + sizeText(size));
            out.emplace_back("占用空间", prefix + sizeText(allocation));
            if (partial)
                out.emplace_back("统计范围", "仅部分项目");
        }
        if (created > 0)
            out.emplace_back("创建时间", date(created));
        if (modified > 0)
            out.emplace_back("修改时间", date(modified));
        return out;
    }
};
template <class Cancel> Stats read(const Path &original, Cancel cancelled, unsigned limit = 25000) {
    Stats s;
    const auto stop = Clock::now() + std::chrono::milliseconds(900);
    auto done = [&] { return cancelled() || s.files + s.dirs >= limit || Clock::now() >= stop; };
    std::vector<Path> pending;
#ifdef _WIN32
    const auto &root = original.native();
    if (root.rfind(L"\\\\", 0) == 0 || root.size() < 3 ||
        GetDriveTypeW(root.substr(0, 3).c_str()) == DRIVE_REMOTE)
        return s;
    struct Handle {
        HANDLE h;
        ~Handle() {
            if (h != INVALID_HANDLE_VALUE)
                CloseHandle(h);
        }
    };
    auto open = [](const Path &path, DWORD access) {
        return Handle{
            CreateFileW(path.c_str(), access, FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE, nullptr,
                        OPEN_EXISTING, FILE_FLAG_BACKUP_SEMANTICS | FILE_FLAG_OPEN_REPARSE_POINT, nullptr)};
    };
    auto stamp = [](LARGE_INTEGER n) { return std::time_t(n.QuadPart / 10000000 - 11644473600LL); };
    constexpr DWORD skip =
        FILE_ATTRIBUTE_REPARSE_POINT | FILE_ATTRIBUTE_OFFLINE | FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS;
    {
        auto file = open(original, FILE_READ_ATTRIBUTES);
        FILE_BASIC_INFO b{};
        FILE_STANDARD_INFO info{};
        if (file.h == INVALID_HANDLE_VALUE ||
            !GetFileInformationByHandleEx(file.h, FileBasicInfo, &b, sizeof b) ||
            !GetFileInformationByHandleEx(file.h, FileStandardInfo, &info, sizeof info))
            return s;
        s.known = true;
        s.folder = info.Directory;
        s.linked = b.FileAttributes & FILE_ATTRIBUTE_REPARSE_POINT;
        s.offline = b.FileAttributes & (FILE_ATTRIBUTE_OFFLINE | FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS);
        s.created = stamp(b.CreationTime);
        s.modified = stamp(b.LastWriteTime);
        if (!s.folder) {
            s.size = info.EndOfFile.QuadPart;
            s.allocation = info.AllocationSize.QuadPart;
        }
    }
    if (!s.folder || s.linked || s.offline)
        return s;
    pending.push_back(original);
    alignas(FILE_FULL_DIR_INFO) unsigned char buffer[32768];
    while (!pending.empty() && !done()) {
        auto dir = std::move(pending.back());
        pending.pop_back();
        auto h = open(dir, FILE_LIST_DIRECTORY | FILE_READ_ATTRIBUTES);
        FILE_BASIC_INFO info{};
        if (h.h == INVALID_HANDLE_VALUE ||
            !GetFileInformationByHandleEx(h.h, FileBasicInfo, &info, sizeof info) ||
            (info.FileAttributes & skip)) {
            s.partial = true;
            continue;
        }
        while (!done()) {
            if (!GetFileInformationByHandleEx(h.h, FileFullDirectoryInfo, buffer, sizeof buffer)) {
                if (GetLastError() != ERROR_NO_MORE_FILES)
                    s.partial = true;
                break;
            }
            auto *p = reinterpret_cast<FILE_FULL_DIR_INFO *>(buffer);
            for (;;) {
                if (done()) {
                    s.partial = true;
                    return s;
                }
                std::wstring_view name(p->FileName, p->FileNameLength / sizeof(wchar_t));
                if (name != L"." && name != L"..") {
                    bool directory = p->FileAttributes & FILE_ATTRIBUTE_DIRECTORY;
                    if (directory)
                        ++s.dirs;
                    else
                        ++s.files;
                    if (p->FileAttributes & skip)
                        s.partial = true;
                    else if (directory)
                        pending.push_back(dir / name);
                    else {
                        s.size += p->EndOfFile.QuadPart;
                        s.allocation += p->AllocationSize.QuadPart;
                    }
                }
                if (!p->NextEntryOffset)
                    break;
                p = reinterpret_cast<FILE_FULL_DIR_INFO *>(reinterpret_cast<unsigned char *>(p) +
                                                           p->NextEntryOffset);
            }
        }
    }
#else
    struct stat b{};
    if (lstat(original.c_str(), &b))
        return s;
    s.known = true;
    s.folder = S_ISDIR(b.st_mode);
    s.linked = S_ISLNK(b.st_mode);
    s.modified = b.st_mtime;
#ifdef __APPLE__
    s.created = b.st_birthtimespec.tv_sec;
#endif
    if (!s.folder) {
        s.size = b.st_size;
        s.allocation = Bytes(b.st_blocks) * 512;
        return s;
    }
    pending.push_back(original);
    while (!pending.empty() && !done()) {
        auto dir = std::move(pending.back());
        pending.pop_back();
        std::unique_ptr<DIR, int (*)(DIR *)> handle(opendir(dir.c_str()), closedir);
        if (!handle) {
            s.partial = true;
            continue;
        }
        while (!done()) {
            errno = 0;
            auto *entry = readdir(handle.get());
            if (!entry) {
                if (errno)
                    s.partial = true;
                break;
            }
            std::string_view name(entry->d_name);
            if (name == "." || name == "..")
                continue;
            auto path = dir / name;
            struct stat item{};
            if (lstat(path.c_str(), &item)) {
                s.partial = true;
                continue;
            }
            if (S_ISDIR(item.st_mode)) {
                ++s.dirs;
                if (item.st_dev == b.st_dev)
                    pending.push_back(std::move(path));
                else
                    s.partial = true;
            } else {
                ++s.files;
                if (S_ISREG(item.st_mode)) {
                    s.size += item.st_size;
                    s.allocation += Bytes(item.st_blocks) * 512;
                } else
                    s.partial = true;
            }
        }
    }
#endif
    if (done())
        s.partial = true;
    return s;
}

// A new request supersedes an older one, even when switching A -> B -> A.
// Hosts only consume completed snapshots on their owning UI thread.
class Reader {
    struct State {
        std::mutex mutex;
        std::condition_variable changed;
        std::atomic<unsigned> revision{0};
        Path target;
        bool running = false;
        std::optional<Rows> result;
    };
    std::shared_ptr<State> state = std::make_shared<State>();
    static void run(std::shared_ptr<State> s) {
        std::unique_lock<std::mutex> lock(s->mutex);
        while (!s->target.empty()) {
            auto id = s->revision.load();
            auto stale = [&] { return id != s->revision.load(); };
            if (s->changed.wait_for(lock, std::chrono::milliseconds(220), stale))
                continue;
            auto path = s->target;
            lock.unlock();
            Rows rows;
            try {
                rows = read(path, stale).rows(path);
            } catch (...) {
                rows = {{"状态", "无法读取属性"}};
            }
            lock.lock();
            if (!stale()) {
                s->result = std::move(rows);
                break;
            }
        }
        s->running = false;
    }

  public:
    ~Reader() { request({}); }
    bool request(const Path &path) {
        std::lock_guard<std::mutex> lock(state->mutex);
        if (path == state->target)
            return false;
        state->target = path;
        ++state->revision;
        state->result.reset();
        state->changed.notify_one();
        if (!path.empty() && !state->running) {
            std::thread worker(run, state);
            state->running = true;
            worker.detach();
        }
        return true;
    }
    std::optional<Rows> take() {
        std::lock_guard<std::mutex> lock(state->mutex);
        return std::exchange(state->result, std::nullopt);
    }
};
} // namespace facts
} // namespace foldarc
