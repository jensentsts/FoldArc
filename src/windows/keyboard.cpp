// Keyboard navigation is projected from the mounted Core UI controls.
// No registry of parallel callbacks and no scan while the keyboard is idle.
#include "ui_core.h"
#include "ui_context.h"
#include "ui_window.h"
#include "controls.h"
#include "../native/access_keys.h"
#include <algorithm>
#include <cwctype>
#include <cfloat>
#include <string>
#include <vector>

namespace ui {
namespace {
using Weak = std::weak_ptr<Widget>;
using Box = D2D1_RECT_F;
bool has(const Widget& w, std::string_view name) {
    auto found = [&](const auto& list) { return std::find(list.begin(), list.end(), name) != list.end(); };
    return found(w.classList) || found(w.dynamicClasses);
}
bool available(const Widget& w) {
    return w.visible && w.enabled && w.opacity > 0 && w.rect.right > w.rect.left &&
           w.rect.bottom > w.rect.top;
}
bool mounted(UiWindowImpl& win, Widget* w) {
    for (; w; w = w->Parent()) {
        if (!available(*w)) return false;
        if (w == win.Root().get()) return true;
    }
    return false;
}
bool editing(UiWindowImpl& win) {
    return dynamic_cast<TextInputWidget*>(win.FocusedWidget()) ||
           dynamic_cast<TextAreaWidget*>(win.FocusedWidget());
}
std::wstring label(Widget& w) {
    if (!w.tooltip.empty()) return w.tooltip;
    if (auto *l = dynamic_cast<LabelWidget*>(&w)) return l->Text();
    if (auto *b = dynamic_cast<ButtonWidget*>(&w); b && !b->Text().empty()) return b->Text();
    for (auto& child : w.Children()) if (child->visible) {
        auto name = label(*child);
        if (!name.empty()) return name;
    }
    return {};
}
// New buttons inherit keyboard behavior from the same role as existing
// controls. A custom component can opt in with class="command" and a title.
bool command(const Widget& w) {
    if (!w.onClick || has(w,"tabClose")) return false;
    for (auto role : {"command", "tool", "seg", "primary", "card", "tile", "tab", "flat",
                     "moduleButton", "readSwitch", "changeRow", "creditRow", "aboutLink"})
        if (has(w,role)) return true;
    return dynamic_cast<const ButtonWidget*>(&w) ||
           dynamic_cast<const CaptionButtonWidget*>(&w);
}
bool inViewport(Widget& w) {
    auto& b=w.rect;
    float x=(b.left+b.right)/2, y=(b.top+b.bottom)/2;
    for (auto *p=w.Parent(); p; p=p->Parent()) {
        if (p->Parent() && !dynamic_cast<ScrollViewWidget*>(p)) continue;
        if (x<p->rect.left || x>=p->rect.right || y<p->rect.top || y>=p->rect.bottom) return false;
    }
    return true;
}
enum Zone { Other, Tabs, Tools, Navigation, Address, Search, Tree, Files, Preview, Form, Count };
struct Entry {
    Weak control;
    std::wstring name;
    std::string tip;
};
using Group = std::vector<WidgetPtr>;
struct Controls {
    Group groups[Count];
    std::vector<Entry> commands;
    foldarc::AccessKeys keys;
    bool palette;
    Controls(UiWindowImpl& win, bool actions) : palette(actions) { visit(win.Root(), Other); }
    void visit(const WidgetPtr& ptr, Zone zone) {
        auto& w = *ptr;
        if (!w.visible || !w.enabled || w.opacity <= 0) return;
        const auto& id = w.id;
        if (id == "keyPanel") return;
        if (id == "grid" || id == "lookupPane" || has(w, "parked")) {
            if (available(w)) groups[Files].push_back(ptr);
            return; // Row navigation belongs to the virtualized listing.
        }
        if (id == "tabViewport") zone = Tabs;
        if (has(w,"actions")) zone = Tools;
        if (has(w,"pathbar")) zone = Navigation;
        if (id == "directory") zone = Tree;
        if (id == "inspector") zone = Preview;
        bool input = dynamic_cast<TextInputWidget*>(&w) != nullptr;
        bool tab = has(w,"tabTarget");
        bool treeNode = has(w,"nodeName");
        if (available(w)) {
            if (id == "addressBlank" || id == "address" && input) groups[Address].push_back(ptr);
            else if (id == "query" || id == "settingsQuery" && input) groups[Search].push_back(ptr);
            else if (zone == Preview && (has(w, "plainPreview") || id == "previewScroll"))
                groups[Preview].insert(groups[Preview].begin(), ptr);
            else if (tab || treeNode || (zone != Other && zone != Tree && command(w)))
                groups[zone].push_back(ptr);
            else if (zone == Other && (command(w) || input || w.focusable))
                groups[Form].push_back(ptr);
            if (palette && command(w) && inViewport(w)) {
                auto name = label(w);
                if (!name.empty()) commands.push_back({ptr, name, keys.take(id)});
                return;
            }
        }
        if (treeNode || tab || id == "previewScroll" || id == "zipScroll") return;
        for (auto& child : w.Children()) visit(child, zone);
    }
};

void reveal(Widget& w) {
    for (auto *p = w.Parent(); p; p = p->Parent())
        if (auto *s = dynamic_cast<ScrollViewWidget*>(p)) {
            const auto offset = (std::min)(0.f, w.rect.top-p->rect.top) +
                                (std::max)(0.f, w.rect.bottom-p->rect.bottom);
            if (offset) s->SetScrollY(s->ScrollY() + offset);
            break;
        }
}
bool inPreview(Widget *w) {
    for (; w; w = w->Parent())
        if (w->id == "inspector")
            return true;
    return false;
}
bool scrollKey(int key) {
    return key == VK_UP || key == VK_DOWN || key == VK_PRIOR || key == VK_NEXT || key == VK_HOME ||
           key == VK_END;
}
template <class Surface> void scrollBody(Surface &body, float line, int key) {
    float page = (std::max)(line, body.rect.bottom - body.rect.top - line);
    float y = body.ScrollY();
    switch (key) {
    case VK_UP:
        y -= line;
        break;
    case VK_DOWN:
        y += line;
        break;
    case VK_PRIOR:
        y -= page;
        break;
    case VK_NEXT:
        y += page;
        break;
    case VK_HOME:
        y = 0;
        break;
    case VK_END:
        y = FLT_MAX;
        break;
    }
    body.SetScrollY(y);
}
bool scroll(Widget& w, int key) {
    if (!available(w))
        return false;
    if (auto *area = dynamic_cast<TextAreaWidget *>(&w); area && area->readOnly) {
        scrollBody(*area, area->ScrollStep(), key);
        return true;
    }
    if (auto *s = dynamic_cast<ScrollViewWidget *>(&w); s && s->MaxScrollY() > 0) {
        scrollBody(*s, 20.f, key);
        return true;
    }
    for (auto &child : w.Children())
        if (scroll(*child, key))
            return true;
    return false;
}
std::wstring lower(std::wstring s) {
    for (auto& c : s) c = static_cast<wchar_t>(towlower(c));
    return s;
}

// Project a popup's tab order from its live children. Arrow movement uses
// the same rectangles as pointer hit testing, including conditional rows.
void popupControls(const WidgetPtr &w, Group &items) {
    if (!w->visible || !w->enabled || w->opacity <= 0)
        return;
    if (w->onClick && available(*w)) {
        items.push_back(w);
        return;
    }
    for (auto &child : w->Children())
        popupControls(child, items);
}

int popupStep(const Group &items, int index, int key, bool reverse) {
    int count = int(items.size());
    if (key == VK_TAB)
        return (index + (reverse ? -1 : 1) + count) % count;
    if (key == VK_HOME)
        return 0;
    if (key == VK_END)
        return count - 1;
    auto from = items[index]->rect;
    bool vertical = key == VK_UP || key == VK_DOWN;
    int direction = key == VK_RIGHT || key == VK_DOWN ? 1 : -1;
    int best = index;
    float row = 1e9f, distance = 1e9f;
    for (int i = 0; i < count; ++i) {
        auto to = items[i]->rect;
        float dx = (to.left + to.right - from.left - from.right) / 2;
        float dy = (to.top + to.bottom - from.top - from.bottom) / 2;
        bool sameRow = to.top < from.bottom && to.bottom > from.top;
        if (vertical == sameRow || direction * (vertical ? dy : dx) <= 0)
            continue;
        float gap = vertical ? (direction > 0 ? to.top - from.bottom : from.top - to.bottom) : 0;
        float delta = std::abs(dx);
        if (gap < row - 1 || (std::abs(gap - row) <= 1 && delta < distance)) {
            row = gap;
            distance = delta;
            best = i;
        }
    }
    return best;
}

struct Keyboard {
    Weak root, cursor, previous;
    Zone zone = Other;
    foldarc::AccessKeys alt;
    std::vector<Entry> commands;
    std::string prefix;
    bool palette = false;
    std::wstring query;
    std::vector<int> matches;
    int selected = 0;
    static constexpr int rows = 8;
    int start() const { return (std::max)(0, selected - rows + 1); }
    void filter(UiWindowImpl& win) {
        auto *edit = dynamic_cast<TextInputWidget*>(win.Root()->FindById("keyFilter"));
        if (!edit || query == edit->Text()) return;
        query = edit->Text();
        auto needle = lower(query);
        matches.clear();
        for (int i = 0; i < int(commands.size()); ++i)
            if (lower(commands[i].name).find(needle) != std::wstring::npos) matches.push_back(i);
        selected = 0;
    }
    void close(UiWindowImpl& win, UiPage page, bool restore = true) {
        alt.cancel();
        if (!palette && commands.empty()) return;
        if (palette) {
            palette = false;
            auto w = previous.lock();
            win.FocusWidget(restore && mounted(win,w.get()) ? w.get() : nullptr);
            ui_page_set_json(page, "keyboardOpen", "false");
            previous.reset();
        }
        commands.clear();
        matches.clear();
        prefix.clear();
        win.Invalidate();
    }
    void open(UiWindowImpl& win, UiPage page, bool search) {
        close(win,page);
        commands = Controls(win,true).commands;
        if (search) {
            auto *input = dynamic_cast<TextInputWidget*>(win.Root()->FindById("keyFilter"));
            if (!input) { commands.clear(); return; }
            if (auto *w = win.FocusedWidget()) previous = w->shared_from_this();
            palette = true;
            query = L"\n";
            input->SetText(L"");
            ui_page_set_json(page,"keyboardOpen","true");
            win.LayoutRoot();
            win.FocusWidget(input);
            filter(win);
        }
        win.Invalidate();
    }
    void activate(UiWindowImpl& win, UiPage page, Weak target) {
        close(win,page);
        auto action = target.lock();
        if (mounted(win,action.get()) && action->onClick) {
            cursor.reset();
            zone=Other;
            auto run = action->onClick;
            run();
        }
    }
    void choose(UiWindowImpl& win, UiPage page) {
        if (selected >= 0 && selected < int(matches.size()))
            activate(win,page,commands[matches[selected]].control);
    }
    int focus(UiWindowImpl& win, Zone dest, WidgetPtr target) {
        zone = dest;
        cursor = target;
        bool input = dynamic_cast<TextInputWidget*>(target.get()) != nullptr;
        win.FocusWidget(input || target->focusable ? target.get() : nullptr);
        reveal(*target);
        if (dest == Files && has(*target,"parked")) {
            cursor.reset();
            return 3; // Activate the adjacent pane through the session.
        }
        return 1;
    }
    int move(UiWindowImpl& win, int key, bool reverse) {
        Controls controls(win,false);
        auto current = cursor.lock();
        auto *at = win.FocusedWidget();
        if (!at) at = current.get();
        int z = zone, pos = -1;
        for (int i=1; i<Count; ++i) {
            auto& group = controls.groups[i];
            for (int j=0; j<int(group.size()); ++j)
                if (group[j].get()==at) { z=i; pos=j; break; }
        }
        int step = reverse ? -1 : 1;
        if (key == VK_TAB && pos == -1 && z == Files) {
            auto& files = controls.groups[Files];
            for (int i=0; i<int(files.size()); ++i)
                if (!has(*files[i],"parked")) pos=i;
        }
        if (key == VK_TAB) {
            // Plain forms use conventional control-by-control tab stops.
            if ((z == Form || z == Preview) && pos >= 0 && pos + step >= 0 &&
                pos + step < int(controls.groups[z].size()))
                return focus(win, Zone(z), controls.groups[z][pos + step]);
            if (z == Files && pos >= 0 && pos+step>=0 && pos+step<int(controls.groups[z].size()))
                return focus(win,Files,controls.groups[z][pos+step]);
            for (int i=0; i<Count; ++i) {
                z = (z+step+Count)%Count;
                auto& group = controls.groups[z];
                if (group.empty()) continue;
                auto target = reverse && (z == Files || z == Form) ? group.back() : group.front();
                if (z == Tree || z == Tabs) for (auto& w: group)
                    if (w->Parent() && has(*w->Parent(),"current")) { target=w; break; }
                return focus(win,Zone(z),target);
            }
            return 0;
        }
        if (pos<0 || z == Files || z == Address || z == Search) return 0;
        auto& group = controls.groups[z];
        if (z == Tree && (key == VK_LEFT || key == VK_RIGHT)) {
            auto *row = group[pos]->Parent();
            for (auto& child: row->Children())
                if (has(*child,"triangle") && child->onClick && !child->Children().empty()) {
                    bool open = has(*child,"expanded");
                    if (open == (key == VK_LEFT)) { auto run=child->onClick; run(); }
                    break;
                }
            return 1;
        }
        int i = key == VK_HOME ? 0 : key == VK_END ? int(group.size())-1 :
                std::clamp(pos+step,0,int(group.size())-1);
        return focus(win,Zone(z),group[i]);
    }
    Weak popupCursor;
    int popupKey(UiWindowImpl &win, Widget &panel, int key, bool shift, bool repeat) {
        if (key == VK_SHIFT)
            return 1;
        if (key == VK_ESCAPE) {
            popupCursor.reset();
            if (auto *opener = win.Root()->FindById("viewMode"); mounted(win, opener))
                focus(win, Tools, opener->shared_from_this());
            return 0; // The owner closes its panel.
        }
        if (key != VK_TAB && key != VK_SPACE && key != VK_RETURN && key != VK_HOME && key != VK_END &&
            (key < VK_LEFT || key > VK_DOWN))
            return 0;
        Group items;
        popupControls(panel.shared_from_this(), items);
        if (items.empty())
            return 1;
        auto current = popupCursor.lock();
        auto pos = std::find(items.begin(), items.end(), current);
        if (pos == items.end())
            pos = std::find_if(items.begin(), items.end(),
                               [](const WidgetPtr &w) { return has(*w, "viewChosen"); });
        int i = pos == items.end() ? 0 : int(pos - items.begin());
        const bool press = key == VK_RETURN || key == VK_SPACE;
        if (!press)
            i = popupStep(items, i, key, shift);
        popupCursor = items[i];
        reveal(*items[i]);
        win.Invalidate();
        if (press && !repeat) {
            auto run = items[i]->onClick;
            run();
        }
        return 1;
    }
    // 0 dispatch normally, 1 consumed, 2 translate only (IME/WM_CHAR), 3 switch pane.
    int event(UiWindowImpl& win, UiPage page, UINT msg, WPARAM k, LPARAM lp, int flags) {
        const bool ctrl=flags&1, shift=flags&2, modified=flags&4;
        const bool repeat=(lp & (1LL<<30))!=0;
        const bool popup = flags & 32;
        if (!popup || msg == WM_LBUTTONDOWN || msg == WM_KILLFOCUS)
            popupCursor.reset();
        if (popup && msg == WM_KEYDOWN && !ctrl && !modified) {
            if (auto *panel = win.Root()->FindById("viewBox"); mounted(win, panel))
                return popupKey(win, *panel, int(k), shift, repeat);
        }
        if (msg==WM_KILLFOCUS || msg==WM_CANCELMODE || msg==WM_ACTIVATEAPP && !k || (flags & 8)) {
            close(win,page,false);
            zone=Other;
            cursor.reset();
            return 0;
        }
        if (msg==WM_LBUTTONDOWN || msg==WM_RBUTTONDOWN || msg==WM_NCLBUTTONDOWN) {
            zone=Other;
            cursor.reset();
            if (palette && msg==WM_LBUTTONDOWN) {
                auto r=win.Root()->FindById("keyPanel")->rect;
                float x=short(LOWORD(lp))/win.DpiScale(), y=short(HIWORD(lp))/win.DpiScale();
                if (x>=r.left && x<=r.right && y>=r.top) {
                    if (y<=r.bottom) return 0;
                    int index=start()+int((y-r.bottom-4)/34);
                    if (index<int(matches.size()) && index<start()+rows) {
                        selected=index;
                        choose(win,page);
                        return 1;
                    }
                }
            }
            if (!palette && msg == WM_LBUTTONDOWN) {
                auto *panel = win.Root()->FindById("inspector");
                if (mounted(win, panel) &&
                    panel->Contains(short(LOWORD(lp)) / win.DpiScale(), short(HIWORD(lp)) / win.DpiScale()))
                    zone = Preview;
            }
            bool eat=palette;
            close(win,page);
            return eat;
        }
        if (msg==WM_MOUSEWHEEL && palette) {
            if (!matches.empty()) selected=std::clamp(selected+(short(HIWORD(k))>0 ? -1:1),
                                                       0,int(matches.size())-1);
            win.Invalidate();
            return 1;
        }
        const bool press=msg==WM_KEYDOWN || msg==WM_SYSKEYDOWN;
        if (!press && msg!=WM_KEYUP && msg!=WM_SYSKEYUP) return 0;
        if (k==VK_MENU) {
            if (press) alt.press(!ctrl && !shift,repeat);
            else if (alt.release()) {
                if (palette || !commands.empty()) close(win,page);
                else open(win,page,false);
            }
            return !ctrl && !shift;
        }
        if (!press) return 0;
        alt.cancel();
        if (!modified && ctrl && shift && k=='P') {
            if (!repeat) {
                if (palette) close(win,page);
                else open(win,page,true);
            }
            return 1;
        }
        if (palette) {
            filter(win);
            switch (k) {
            case VK_ESCAPE: close(win,page); break;
            case VK_RETURN: if (!repeat) choose(win,page); break;
            case VK_TAB: case VK_UP: case VK_DOWN:
                if (!matches.empty()) selected=std::clamp(selected+(k==VK_UP || (k==VK_TAB && shift) ? -1:1),
                                                           0,int(matches.size())-1);
                break;
            default:
                if (modified && !ctrl) { close(win,page); return 0; }
                if (auto *input = win.FocusedWidget()) input->OnKeyDown(int(k));
                win.Invalidate();
                return 2;
            }
            win.Invalidate();
            return 1;
        }
        if (!ctrl && !shift && !modified && k==VK_F10) {
            if (!repeat) {
                if (commands.empty()) open(win,page,false);
                else close(win,page);
            }
            return 1;
        }
        if (!commands.empty()) {
            if (!ctrl && !modified && !shift && ((k>='A' && k<='Z') || (k>='0' && k<='9'))) {
                if (repeat) return 1;
                prefix+=char(k);
                bool more=false;
                for (auto& item : commands) {
                    if (prefix==item.tip) { activate(win,page,item.control); return 1; }
                    more |= item.tip.find(prefix)==0;
                }
                if (!more) close(win,page);
                win.Invalidate();
                return 1;
            }
            close(win,page);
            if (k==VK_ESCAPE) return 1;
        }
        if (ctrl || modified) {
            if (k != VK_CONTROL && k != VK_SHIFT) {
                cursor.reset();
                zone=Other;
                win.Invalidate();
            }
            return 0;
        }
        if (k==VK_TAB) return move(win,VK_TAB,shift);
        auto *focused = win.FocusedWidget();
        const bool expanded = flags & 16;
        if (!shift && !dynamic_cast<TextInputWidget *>(focused) &&
            (expanded || zone == Preview || inPreview(focused))) {
            auto *panel = win.Root()->FindById("inspector");
            if (mounted(win, panel)) {
                if (scrollKey(int(k)) &&
                    (scroll(*panel, int(k)) || !expanded || k == VK_UP || k == VK_DOWN)) {
                    win.Invalidate();
                    return 1;
                }
                if (k == VK_ESCAPE ||
                    (expanded && (k == VK_LEFT || k == VK_RIGHT || k == VK_RETURN || k == VK_SPACE))) {
                    if (auto *area = dynamic_cast<TextAreaWidget *>(focused); area && area->readOnly)
                        win.FocusWidget(nullptr);
                    if (!expanded) {
                        zone = Files;
                        cursor.reset();
                        win.Invalidate();
                        return 1;
                    }
                }
            }
        }
        if (shift || editing(win)) return 0;
        auto item=cursor.lock();
        if (mounted(win,item.get()) && zone!=Files) {
            if (zone == Address && k!=VK_RETURN && k!=VK_SPACE) return 0;
            if ((k==VK_RETURN || k==VK_SPACE) && item->onClick) {
                if (!repeat) activate(win,page,item);
                return 1;
            }
            if ((k>=VK_END && k<=VK_DOWN) && !(zone==Preview && (flags&16)))
                return move(win,int(k), k==VK_LEFT || k==VK_UP);
            if (k==VK_ESCAPE && !(flags&16)) {
                zone=Files;
                cursor.reset();
                win.Invalidate();
                return 1;
            }
        }
        return 0;
    }
    void draw(UiWindowImpl& win) {
        auto& r=win.GetRenderer();
        bool dark=has(*win.Root(),"night");
        auto rgb=[](UINT32 color) { return D2D1::ColorF(color); };
        auto ink=rgb(dark ? 0xf5f7fa : 0x1b293b);
        auto blue=rgb(dark ? 0x82c4ff : 0x205fe4);
        if (palette) {
            auto *panel=win.Root()->FindById("keyPanel");
            if (!panel || !panel->visible) return;
            filter(win);
            auto rect=panel->rect;
            rect.top=rect.bottom;
            rect.bottom+=8+34*std::clamp(int(matches.size()),1,rows);
            r.FillRoundedRect(rect,6,6,rgb(dark ? 0x252525 : 0xffffff));
            r.DrawRoundedRect(rect,6,6,rgb(dark ? 0x535961 : 0xc6d4e7));
            Box row{rect.left+5,rect.top+4,rect.right-5,rect.top+37};
            if (matches.empty()) r.DrawText(L"没有匹配的命令",row,ink,13,DWRITE_TEXT_ALIGNMENT_CENTER);
            for (int i=start(); i<start()+rows && i<int(matches.size()); ++i) {
                if (selected==i)
                    r.FillRoundedRect(row,4,4,rgb(dark ? 0x344969 : 0xddeaff));
                auto text=row;
                text.left+=12;
                text.right-=10;
                r.DrawText(commands[matches[i]].name,text,selected==i?blue:ink,13);
                row.top+=34; row.bottom+=34;
            }
            return;
        }
        auto w = popupCursor.lock();
        if (!mounted(win, w.get()))
            w = cursor.lock();
        if (mounted(win, w.get()) && !editing(win)) {
            auto b=w->rect;
            b.top++; b.left++; b.right--; b.bottom--;
            r.DrawRoundedRect(b,4,4,blue,1.5f);
        }
        for (auto& item: commands) {
            auto w=item.control.lock();
            if (item.tip.empty() || item.tip.find(prefix)!=0 || !mounted(win,w.get())) continue;
            auto a=w->rect;
            float x=(a.left+a.right)*.5f, y=(std::min)(win.Root()->rect.bottom-19,a.bottom-7);
            float pad=item.tip.size()==1?9.f:12.f;
            Box b{x-pad,y,x+pad,y+18};
            r.FillRoundedRect(b,3,3,rgb(0x28303e));
            r.DrawRoundedRect(b,3,3,rgb(0xa5b3c6));
            r.DrawText(std::wstring(item.tip.begin(),item.tip.end()),b,rgb(0xffffff),11,
                       DWRITE_TEXT_ALIGNMENT_CENTER,DWRITE_FONT_WEIGHT_SEMI_BOLD);
        }
    }
};
// Each desktop host owns one UI thread. Never retain a page or a control
// across replacement of its tree, including popups on the same thread.
thread_local Keyboard keyboard;
} // namespace

} // namespace ui

void DrawKeyboard(ui::UiWindowImpl& win) {
    if (ui::keyboard.root.lock()==win.Root()) ui::keyboard.draw(win);
}

extern "C" UI_API int ui_foldarc_keyboard(UiWindow id, UiPage page, UINT msg,
                                           WPARAM key, LPARAM lp, int flags) {
    auto *win=ui::GetContext().GetWindow(id);
    if (!win || !win->Root()) return 0;
    auto& k=ui::keyboard;
    if (k.root.lock()!=win->Root()) {
        k=ui::Keyboard{};
        k.root=win->Root();
    }
    return k.event(*win,page,msg,key,lp,flags);
}
