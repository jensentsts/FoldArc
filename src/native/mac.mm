#include "platform.h"
#import <AppKit/AppKit.h>

static NSArray<NSURL *> *localURLs(const QStringList &files) {
    NSMutableArray<NSURL *> *urls = [NSMutableArray array];
    for (const auto &file : files)
        [urls addObject:[NSURL fileURLWithPath:file.toNSString()]];
    return urls;
}

void platform::addFileActions(QMenu &menu, const QStringList &files, QWidget *window) {
    if (files.size() == 1 && QFileInfo(files.first()).isFile()) {
        auto *apps = menu.addMenu("打开方式");
        NSWorkspace *workspace = NSWorkspace.sharedWorkspace;
        for (NSURL *app in [workspace URLsForApplicationsToOpenURL:localURLs(files).firstObject]) {
            const QString name = QString::fromNSString(app.lastPathComponent.stringByDeletingPathExtension);
            apps->addAction(name, window, [app, files] {
                [NSWorkspace.sharedWorkspace openURLs:localURLs(files)
                                 withApplicationAtURL:app
                                        configuration:[NSWorkspaceOpenConfiguration configuration]
                                    completionHandler:nil];
            });
        }
        apps->setEnabled(!apps->isEmpty());
    }
}
QString platform::shareLabel(const QStringList &) {
    return "共享…";
}
void platform::share(const QStringList &files, QWidget *window) {
    auto *picker = [[NSSharingServicePicker alloc] initWithItems:localURLs(files)];
    NSView *view = (__bridge NSView *)(void *)window->winId();
    NSPoint p = [view convertPoint:view.window.mouseLocationOutsideOfEventStream fromView:nil];
    [picker showRelativeToRect:NSMakeRect(p.x, p.y, 1, 1) ofView:view preferredEdge:NSRectEdgeMaxY];
}

void platform::putFiles(const QStringList &files, bool cut) {
    auto *mime = new QMimeData;
    QList<QUrl> urls;
    for (const auto &file : files)
        urls.append(QUrl::fromLocalFile(file));
    mime->setUrls(urls);
    if (cut)
        mime->setData("application/x-foldarc-cut", "1");
    QApplication::clipboard()->setMimeData(mime);
}

bool platform::clipboardCut() {
    auto *data = QApplication::clipboard()->mimeData();
    return (data && data->data("application/x-foldarc-cut") == "1") ||
           QApplication::keyboardModifiers().testFlag(Qt::AltModifier);
}
