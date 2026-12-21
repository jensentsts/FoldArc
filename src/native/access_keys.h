#pragma once
#include <string>
#include <string_view>

// Shared by the Windows and Qt hosts. Preferred letters describe verbs,
// never translated labels or pixel positions. Reserve Y for overflow.
namespace foldarc {
class AccessKeys {
    std::string assigned;
    int overflow = 0;
    bool armed = false;
public:
    void cancel() { armed = false; }
    void press(bool bare, bool repeat) {
        if (!repeat) armed = bare;
    }
    bool release() {
        bool toggle = armed;
        cancel();
        return toggle;
    }
    std::string take(std::string_view id) {
        if (id.substr(0, 8) == "caption.") id.remove_prefix(8);
        static constexpr struct { std::string_view name; char key; } verbs[] = {
            {"paneNew",'T'}, {"plus",'T'}, {"newItem",'N'}, {"newCircle",'N'},
            {"openTab",'O'}, {"explorer",'O'}, {"save",'S'}, {"cut",'X'},
            {"copy",'C'}, {"rename",'R'}, {"paste",'V'}, {"trash",'D'},
            {"backDir",'B'}, {"left",'B'}, {"forwardDir",'F'}, {"right",'F'},
            {"up",'U'}, {"refreshDir",'G'}, {"refresh",'G'}, {"address",'L'},
            {"treeSwitch",'E'}, {"tree",'E'}, {"previewSwitch",'P'}, {"peekSwitch",'P'},
            {"side",'P'}, {"paneSplit",'W'}, {"split",'W'}, {"find",'Q'}, {"search",'Q'},
            {"expandPeek",'Z'}, {"expand",'Z'}, {"dockPeek",'Z'}, {"shrink",'Z'},
            {"hidePreview",'H'}, {"close",'H'}, {"compress",'A'}, {"extract",'I'},
            {"back",'B'}, {"forward",'F'}, {"systemFolder",'O'}, {"copyFiles",'C'},
            {"renameItem",'R'}, {"pasteLocal",'V'}, {"delete",'D'}, {"invert",'I'},
            {"copyAddress",'L'}, {"viewMode",'M'}, {"packSelection",'A'},
            {"gear",'K'}, {"settings",'K'}, {"home",'M'}, {"moon",'J'}, {"sun",'J'},
            {"theme",'J'}, {"toLight",'J'}, {"toDark",'J'}, {"newTop",'2'}, {"bench",'2'},
            {"managerTop",'E'}, {"manager",'E'}, {"captionOpen",'O'}, {"openTop",'O'}
        };
        for (auto v : verbs)
            if (id == v.name && assigned.find(v.key) == std::string::npos) {
                assigned += v.key;
                return std::string(1, v.key);
            }
        constexpr std::string_view digits = "1234567890ABCDEFGHIJKLMNOPQRSTUVWXYZ";
        if (overflow >= int(digits.size())) return {};
        return std::string("Y") + digits[overflow++];
    }
};
inline int tabNumber(int digit, int count) {
    return digit == 9 ? count - 1 : digit > 0 && digit <= count ? digit - 1 : -1;
}
} // namespace foldarc
