#include "platform.h"
#include "appearance.h"
#include <QtDBus>
#include <fcntl.h>
#include <unistd.h>

namespace {
namespace metrics = foldarc::layout;

// Client-side decorations only provide hit targets. The compositor owns
// the interactive operation, including snapping and pointer capture.
class ResizeHandle final : public QWidget {
    Qt::Edges edges;

    bool eventFilter(QObject *owner, QEvent *event) override {
        if (event->type() == QEvent::Resize || event->type() == QEvent::WindowStateChange ||
            event->type() == QEvent::Show) {
            auto *frame = parentWidget();
            const bool enabled = !frame->isMaximized() && !frame->isFullScreen();
            setVisible(enabled);
            if (enabled) {
                const int border = qMax(3, metrics::gutter / 2);
                int w = frame->width(), h = frame->height();
                int x = edges & Qt::RightEdge ? w - border : (edges & Qt::LeftEdge ? 0 : border);
                int y = edges & Qt::BottomEdge ? h - border : (edges & Qt::TopEdge ? 0 : border);
                setGeometry(x, y, edges & (Qt::LeftEdge | Qt::RightEdge) ? border : w - border * 2,
                            edges & (Qt::TopEdge | Qt::BottomEdge) ? border : h - border * 2);
                raise();
            }
        }
        return QWidget::eventFilter(owner, event);
    }
    void mousePressEvent(QMouseEvent *e) override {
        if (e->button() == Qt::LeftButton && window()->windowHandle()->startSystemResize(edges))
            return e->accept();
        QWidget::mousePressEvent(e);
    }

  public:
    ResizeHandle(QWidget &frame, Qt::Edges sides) : QWidget(&frame), edges(sides) {
        setAttribute(Qt::WA_NoSystemBackground);
        bool x = edges & (Qt::LeftEdge | Qt::RightEdge), y = edges & (Qt::TopEdge | Qt::BottomEdge);
        if (x && y)
            setCursor(edges.testFlag(Qt::LeftEdge) == edges.testFlag(Qt::TopEdge)
                          ? Qt::SizeFDiagCursor : Qt::SizeBDiagCursor);
        else
            setCursor(x ? Qt::SizeHorCursor : Qt::SizeVerCursor);
        frame.installEventFilter(this);
    }
};

class WindowButton final : public QToolButton {
    const QString role;

    void refresh() {
        const bool restore = window()->isMaximized() || window()->isFullScreen();
        QString title, icon;
        if (role == "close") {
            title = "关闭";
            icon = "close";
        } else if (role == "minimize") {
            title = "最小化";
            icon = "windowMin";
        } else {
            title = restore ? "还原" : "最大化";
            icon = restore ? "windowRestore" : "windowMax";
        }
        setToolTip(title);
        setAccessibleName(title);
        setIcon(foldarc::glyph(icon, role == "close" && underMouse() ? "white" : "ink"));
    }
    bool eventFilter(QObject *owner, QEvent *event) override {
        if (event->type() == QEvent::WindowStateChange || event->type() == QEvent::PaletteChange)
            refresh();
        return QToolButton::eventFilter(owner, event);
    }
    void enterEvent(QEnterEvent *e) override {
        QToolButton::enterEvent(e);
        refresh();
    }
    void leaveEvent(QEvent *e) override {
        QToolButton::leaveEvent(e);
        refresh();
    }

  public:
    WindowButton(QToolBar &bar, const QString &key) : QToolButton(&bar), role(key) {
        setObjectName(key == "close" ? "windowClose" : key);
        setProperty("windowControl", true);
        setFocusPolicy(Qt::NoFocus);
        setFixedSize(metrics::systemButton, metrics::caption);
        setIconSize({metrics::icon, metrics::icon});
        connect(this, &QToolButton::clicked, this, [this] {
            if (role == "close")
                window()->close();
            else if (role == "minimize")
                window()->showMinimized();
            else
                platform::doubleClickCaption(*window());
        });
        window()->installEventFilter(this);
        refresh();
    }
};

// Preserve the desktop's configured side and order, retaining the three
// operations even on desktops which suppress a button by default.
QString decorationLayout() {
    const auto config = QStandardPaths::writableLocation(QStandardPaths::GenericConfigLocation);
    if (qEnvironmentVariable("XDG_CURRENT_DESKTOP").contains("KDE", Qt::CaseInsensitive)) {
        QSettings kde(config + "/kwinrc", QSettings::IniFormat);
        auto decode = [](QString buttons) {
            QStringList names;
            for (auto ch : buttons) {
                if (ch == 'I')
                    names << "minimize";
                else if (ch == 'A')
                    names << "maximize";
                else if (ch == 'X')
                    names << "close";
            }
            return names.join(',');
        };
        const QString group = "org.kde.kdecoration2/";
        if (kde.contains(group + "ButtonsOnLeft") || kde.contains(group + "ButtonsOnRight"))
            return decode(kde.value(group + "ButtonsOnLeft").toString()) + ":" +
                   decode(kde.value(group + "ButtonsOnRight", "IAX").toString());
    }
    for (auto path : {"/gtk-4.0/settings.ini", "/gtk-3.0/settings.ini"}) {
        QSettings gtk(config + path, QSettings::IniFormat);
        const auto layout = gtk.value("Settings/gtk-decoration-layout").toStringList().join(',');
        if (layout.contains(':'))
            return layout;
    }
    return ":minimize,maximize,close";
}

void openChooser(QWidget *owner, const QString &path) {
    QFile file(path);
    if (!file.open(QIODevice::ReadOnly)) {
        QMessageBox::warning(owner, "打开方式", file.errorString());
        return;
    }
    auto request =
        QDBusMessage::createMethodCall("org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop",
                                       "org.freedesktop.portal.OpenURI", "OpenFile");
    request << QString() << QVariant::fromValue(QDBusUnixFileDescriptor(file.handle()))
            << QVariantMap{{"ask", true}};
    auto *pending = new QDBusPendingCallWatcher(QDBusConnection::sessionBus().asyncCall(request), owner);
    QObject::connect(pending, &QDBusPendingCallWatcher::finished, owner, [owner, pending] {
        pending->deleteLater();
        if (pending->isError())
            QMessageBox::warning(owner, "打开方式", pending->error().message());
    });
}
} // namespace

void platform::doubleClickCaption(QWidget &window) {
    if (window.isMaximized() || window.isFullScreen())
        window.showNormal();
    else
        window.showMaximized();
}

QString platform::rootVolumeName() {
    return QCoreApplication::translate("Locations", "文件系统");
}

QIcon platform::captionIcon() {
    return QIcon(":/foldarc/caption.png");
}

void platform::installWindowControls(QWidget &window, QToolBar &caption) {
    window.setWindowFlag(Qt::FramelessWindowHint);
    const auto layout = decorationLayout();
    const QStringList names{"minimize", "maximize", "close"};
    auto *start = caption.actions().first();
    QSet<QString> placed;
    auto add = [&](const QString &name, QAction *before) {
        if (names.contains(name) && !placed.contains(name)) {
            caption.insertWidget(before, new WindowButton(caption, name));
            placed.insert(name);
        }
    };
    for (const auto &key : layout.section(':', 0, 0).split(','))
        add(key.trimmed(), start);
    for (const auto &key : layout.section(':', 1).split(','))
        add(key.trimmed(), nullptr);
    for (const auto &key : names)
        add(key, nullptr);
    for (auto side : {Qt::TopEdge, Qt::BottomEdge, Qt::LeftEdge, Qt::RightEdge})
        new ResizeHandle(window, side);
    for (auto x : {Qt::LeftEdge, Qt::RightEdge})
        for (auto y : {Qt::TopEdge, Qt::BottomEdge})
            new ResizeHandle(window, x | y);
}

void platform::addFileActions(QMenu &menu, const QStringList &files, QWidget *window) {
    if (files.isEmpty())
        return;
    if (files.size() == 1 && QFileInfo(files.first()).isFile())
        menu.addAction("打开方式…", window, [window, path = files.first()] { openChooser(window, path); });

    // Ask the desktop's MIME database only after expansion. Keep the portal
    // chooser available even on desktops without a GIO command-line tool.
    const auto gio = QStandardPaths::findExecutable("gio");
    if (gio.isEmpty())
        return;
    auto *apps = menu.addMenu("应用扩展");
    auto *loading = apps->addAction("正在读取可用应用…");
    loading->setEnabled(false);
    QObject::connect(apps, &QMenu::aboutToShow, apps, [apps, window, files, gio, loading] {
        if (apps->property("requested").toBool())
            return;
        apps->setProperty("requested", true);
        const auto mime =
            QFileInfo(files.first()).isDir()
                ? QStringLiteral("inode/directory")
                : QMimeDatabase().mimeTypeForFile(files.first(), QMimeDatabase::MatchExtension).name();
        auto *query = new QProcess(apps);
        auto env = QProcessEnvironment::systemEnvironment();
        env.insert("LC_ALL", "C");
        query->setProcessEnvironment(env);
        QObject::connect(query, &QProcess::finished, apps, [apps, window, files, gio, query, loading] {
            QSet<QString> seen;
            auto output = QString::fromUtf8(query->readAllStandardOutput());
            for (const auto &line : output.split('\n')) {
                const auto id = line.trimmed();
                if (!id.endsWith(".desktop") || id.contains('/') || seen.contains(id))
                    continue;
                auto path = QStandardPaths::locate(QStandardPaths::ApplicationsLocation, id);
                if (path.isEmpty())
                    continue;
                QSettings entry(path, QSettings::IniFormat);
                entry.beginGroup("Desktop Entry");
                auto name = entry.value("Name[" + QLocale().name() + "]", entry.value("Name")).toString();
                if (name.isEmpty() || entry.value("Hidden").toBool() || entry.value("NoDisplay").toBool())
                    continue;
                seen.insert(id);
                auto *a = apps->addAction(
                    QIcon::fromTheme(entry.value("Icon").toString()), name, window,
                    [gio, path, files, window] {
                        if (!QProcess::startDetached(gio, QStringList{"launch", path} + files))
                            QMessageBox::warning(window, "应用扩展", "无法启动所选应用");
                    });
                a->setToolTip(id);
            }
            loading->setText("没有可用的应用扩展");
            loading->setVisible(seen.isEmpty());
        });
        QObject::connect(query, &QProcess::errorOccurred, apps,
                         [loading](QProcess::ProcessError) { loading->setText("无法读取可用应用"); });
        QObject::connect(apps, &QMenu::aboutToHide, query, [query] {
            if (query->state() != QProcess::NotRunning)
                query->kill();
        });
        QTimer::singleShot(2500, query, [query] {
            if (query->state() != QProcess::NotRunning)
                query->kill();
        });
        query->start(gio, {"mime", mime});
    });
}

QString platform::shareLabel(const QStringList &files) {
    if (QStandardPaths::findExecutable("xdg-email").isEmpty() ||
        !std::all_of(files.cbegin(), files.cend(), [](const auto &p) { return QFileInfo(p).isFile(); }))
        return {};
    return "作为邮件附件共享…";
}

void platform::share(const QStringList &files, QWidget *window) {
    QStringList args;
    for (const auto &p : files)
        args << "--attach" << p;
    if (!QProcess::startDetached("xdg-email", args))
        QMessageBox::warning(window, "共享", "无法打开邮件应用");
}

void platform::putFiles(const QStringList &files, bool cut) {
    auto *mime = new QMimeData;
    QList<QUrl> urls;
    QByteArray list = cut ? "cut" : "copy";
    for (const auto &path : files) {
        auto url = QUrl::fromLocalFile(path);
        urls.append(url);
        list += '\n' + url.toEncoded();
    }
    mime->setUrls(urls);
    mime->setData("x-special/gnome-copied-files", list);
    mime->setData("application/x-kde-cutselection", cut ? "1" : "0");
    QApplication::clipboard()->setMimeData(mime);
}
bool platform::clipboardCut() {
    const auto *m = QApplication::clipboard()->mimeData();
    return m && (m->data("application/x-kde-cutselection") == "1" ||
                 m->data("x-special/gnome-copied-files").startsWith("cut\n"));
}

#ifdef FOLDARC_UI_TEST
bool platform::verifyDecoration(QWidget &widget) {
    auto *bar = widget.findChild<QToolBar *>("caption");
    auto *tab = widget.findChild<QTabBar *>();
    auto *minimize = widget.findChild<QToolButton *>("minimize");
    auto *maximize = widget.findChild<QToolButton *>("maximize");
    auto *close = widget.findChild<QToolButton *>("windowClose");
    if (!bar || !tab || !tab->isVisible() || !widget.isVisible() || !widget.isWindow() ||
        !widget.windowFlags().testFlag(Qt::FramelessWindowHint))
        return false;
    auto aligned = [&] {
        if (widget.frameGeometry().size() != widget.size() || bar->y() || tab->mapTo(&widget, QPoint()).y())
            return false;
        for (auto *button : {minimize, maximize, close}) {
            if (!button || !button->isVisible() || !button->isEnabled() ||
                button->size() != QSize(metrics::systemButton, metrics::caption) ||
                button->mapTo(&widget, QPoint()).y() ||
                widget.childAt(button->mapTo(&widget, button->rect().center())) != button)
                return false;
        }
        return true;
    };
    if (!aligned())
        return false;
    if (QGuiApplication::platformName() == "offscreen")
        return widget.grab().save("window-frame.png");
    const auto frame = widget.frameGeometry();
    if (!widget.screen()->grabWindow(0, frame.x(), frame.y(), frame.width(), frame.height())
             .save("window-frame.png"))
        return false;
    auto settle = [] {
        QEventLoop loop;
        QTimer::singleShot(240, &loop, &QEventLoop::quit);
        loop.exec();
    };
    maximize->click();
    settle();
    if (!widget.isMaximized() || !aligned() || widget.width() <= frame.width())
        return false;
    auto *mark = bar->findChild<QLabel *>("appMark");
    if (!mark)
        return false;
    QMouseEvent doubleClick(QEvent::MouseButtonDblClick, mark->rect().center(),
                            mark->mapToGlobal(mark->rect().center()), Qt::LeftButton,
                            Qt::LeftButton, Qt::NoModifier);
    QApplication::sendEvent(mark, &doubleClick);
    settle();
    if (widget.isMaximized() || !aligned())
        return false;
    minimize->click();
    settle();
    if (!widget.isMinimized())
        return false;
    widget.showNormal();
    settle();
    return !widget.isMinimized() && aligned();
}
#endif
