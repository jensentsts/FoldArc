#include "platform.h"
#include <QtDBus>
#include <fcntl.h>
#include <unistd.h>

namespace {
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

void platform::addFileActions(QMenu &menu, const QStringList &files, QWidget *window) {
    if (files.size() == 1 && QFileInfo(files.first()).isFile())
        menu.addAction("打开方式…", window, [window, path = files.first()] { openChooser(window, path); });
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
    auto frame = widget.frameGeometry();
    if (frame.height() <= widget.height() || !widget.isVisible())
        return false;
    return widget.screen()
        ->grabWindow(0, frame.x(), frame.y(), frame.width(), frame.height())
        .save("window-frame.png");
}
#endif
