#pragma once
#include "access_keys.h"
#include <QtWidgets>

namespace foldarc {
// Commands are borrowed from visible controls. Recheck liveness when the
// user commits, since a page or plugin may have changed during a search.
class Keyboard final : public QObject {
    struct Entry {
        QPointer<QToolButton> button;
        QPointer<QAction> action;
        QString tip;
        bool available() const {
            return button && action && button->isVisible() && button->isEnabled() &&
                   button->defaultAction() == action && action->isEnabled();
        }
        void invoke() const {
            if (available()) action->trigger();
        }
    };
    QWidget *window;
    AccessKeys modifier;
    QList<Entry> choices;
    QList<QLabel *> labels;
    QString prefix;
    QList<Entry> controls() const {
        QList<Entry> items;
        AccessKeys keys;
        for (auto *b : window->findChildren<QToolButton *>()) {
            auto *a = b->defaultAction();
            if (b->window() != window || !a || !a->isEnabled() || !b->isVisible() ||
                !b->isEnabled() || a->text().isEmpty() || b->visibleRegion().isEmpty()) continue;
            auto key = a->property("accessKey").toString();
            if (key.isEmpty()) key = a->property("art").toString();
            items.append({b, a, QString::fromStdString(keys.take(key.toStdString()))});
        }
        std::stable_sort(items.begin(), items.end(), [this](const Entry &l, const Entry &r) {
            auto a = l.button->mapTo(window, QPoint()), b = r.button->mapTo(window, QPoint());
            return a.y() / 16 == b.y() / 16 ? a.x() < b.x() : a.y() < b.y();
        });
        return items;
    }
    void dismiss() {
        for (auto *label : labels) {
            label->hide();
            label->deleteLater();
        }
        labels.clear();
        choices.clear();
        prefix.clear();
    }
    void hints() {
        if (!choices.isEmpty()) { dismiss(); return; }
        choices = controls();
        for (const auto &item : choices) {
            auto *badge = new QLabel(item.tip, window);
            labels.append(badge);
            if (item.tip.isEmpty()) continue;
            badge->setStyleSheet("QLabel { background:#28303e; color:white; padding:0 4px; "
                                "font-size:11px; border:1px solid #a5b3c6; border-radius:3px; }");
            badge->setAttribute(Qt::WA_TransparentForMouseEvents);
            badge->setFixedHeight(18);
            badge->adjustSize();
            auto *b = item.button.data();
            auto p = b->mapTo(window, QPoint(b->width() / 2, b->height() - 8));
            badge->move(qBound(0, p.x() - badge->width()/2, window->width() - badge->width()),
                        qMin(window->height()-18, p.y()));
            badge->show();
            badge->raise();
        }
    }
public:
    void palette() {
        dismiss();
        const auto items = controls();
        QDialog popup(window, Qt::Popup | Qt::FramelessWindowHint);
        popup.setObjectName("commands");
        popup.setWindowTitle("命令面板");
        auto *layout = new QVBoxLayout(&popup);
        auto *query = new QLineEdit;
        auto *list = new QListWidget;
        query->setPlaceholderText("搜索命令");
        query->setAccessibleName(query->placeholderText());
        list->setAccessibleName(popup.windowTitle());
        list->setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
        layout->addWidget(query);
        layout->addWidget(list);
        auto filter = [&](QString text) {
            list->clear();
            for (int i=0; i<items.size(); ++i) {
                const auto &item = items[i];
                if (!item.available()) continue;
                auto *a = item.action.data();
                auto name = a->text();
                if (!a->shortcut().isEmpty())
                    name += "     " + a->shortcut().toString(QKeySequence::NativeText);
                if (!name.contains(text.trimmed(), Qt::CaseInsensitive)) continue;
                auto *row = new QListWidgetItem(a->icon(), name, list);
                row->setData(Qt::UserRole, i);
                row->setSizeHint(QSize(0, 33));
            }
            if (list->count()) list->setCurrentRow(0);
            else {
                auto *none = new QListWidgetItem("没有匹配的命令", list);
                none->setFlags(Qt::NoItemFlags);
            }
            list->setFixedHeight(qMin(8, list->count()) * 33 + 4);
            popup.adjustSize();
        };
        filter({});
        connect(query, &QLineEdit::textChanged, &popup, filter);
        for (int step : {-1, 1}) {
            auto *arrow = new QShortcut(QKeySequence(step < 0 ? Qt::Key_Up : Qt::Key_Down), &popup);
            connect(arrow, &QShortcut::activated, &popup, [list, step] {
                list->setCurrentRow(qBound(0, list->currentRow()+step, list->count()-1));
            });
        }
        auto choose = [&] {
            if (list->currentItem() && list->currentItem()->data(Qt::UserRole).isValid()) popup.accept();
        };
        connect(query, &QLineEdit::returnPressed, &popup, choose);
        connect(list, &QListWidget::itemActivated, &popup, choose);
        connect(list, &QListWidget::itemClicked, &popup, choose);
        popup.setFixedWidth(qMin(464, window->width()-32));
        popup.adjustSize();
        popup.move(window->mapToGlobal(QPoint((window->width()-popup.width())/2, 48)));
        query->setFocus();
        if (popup.exec() == QDialog::Accepted && list->currentItem())
            items.at(list->currentItem()->data(Qt::UserRole).toInt()).invoke();
    }
private:
    bool eventFilter(QObject *target, QEvent *event) override {
        if ((target == window && (event->type() == QEvent::WindowDeactivate ||
             event->type() == QEvent::Resize)) || event->type() == QEvent::MouseButtonPress) {
            modifier.cancel();
            if (!choices.isEmpty()) dismiss();
            return false;
        }
        // A matched QAction shortcut can consume the key before KeyPress.
        // Releasing Alt after navigation must not also bring up badges.
        if (event->type() == QEvent::Shortcut) {
            modifier.cancel();
            if (!choices.isEmpty()) dismiss();
            return false;
        }
        if (event->type() != QEvent::KeyPress && event->type() != QEvent::KeyRelease) return false;
        auto *widget = qobject_cast<QWidget *>(target);
        if (!widget || widget->window() != window || QApplication::activePopupWidget() ||
            QApplication::activeModalWidget()) return false;
        auto *k = static_cast<QKeyEvent *>(event);
        auto key = k->key();
        auto mods = k->modifiers();
        bool press = k->type() == QEvent::KeyPress;
        if (key == Qt::Key_Alt) {
            if (press) modifier.press(!(mods & ~Qt::AltModifier), k->isAutoRepeat());
            else if (!k->isAutoRepeat() && modifier.release()) hints();
            // Let the native layout handle composed Option/AltGr input.
            return false;
        }
        if (!press) return false;
        modifier.cancel();
        if (key == Qt::Key_F10 && !mods) {
            if (!k->isAutoRepeat()) hints();
            return true;
        }
        if (!choices.isEmpty()) {
            if (!mods && ((key >= 'A' && key <= 'Z') || (key >= '0' && key <= '9'))) {
                prefix += QChar(ushort(key));
                bool more = false;
                for (int i=0; i<choices.size(); ++i) {
                    auto item = choices[i];
                    if (item.tip == prefix) {
                        dismiss();
                        item.invoke();
                        return true;
                    }
                    bool match = item.tip.startsWith(prefix);
                    labels[i]->setVisible(match);
                    more |= match;
                }
                if (!more) dismiss();
                return true;
            }
            dismiss();
            if (key == Qt::Key_Escape) return true;
        }
        return dispatch && dispatch(widget, k);
    }
public:
    std::function<bool(QWidget *, QKeyEvent *)> dispatch;
    explicit Keyboard(QWidget *owner) : QObject(owner), window(owner) {
        auto *paletteKey = new QShortcut(QKeySequence("Ctrl+Shift+P"), owner);
        paletteKey->setAutoRepeat(false);
        connect(paletteKey, &QShortcut::activated, this, [this] { palette(); });
        qApp->installEventFilter(this);
    }
};
} // namespace foldarc
