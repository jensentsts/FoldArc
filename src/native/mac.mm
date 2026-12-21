#include "platform.h"
#include "layout.h"
#import <AppKit/AppKit.h>

namespace {
NSView *nativeContent(QWidget &widget) {
    return (__bridge NSView *)(void *)widget.winId();
}

// The real AppKit buttons remain in their titlebar, with content extending
// underneath. Reserve their measured span before the app mark and tabs.
class TrafficLights final : public QWidget {
    QWidget &host;
    bool pending = false;

    bool eventFilter(QObject *watched, QEvent *event) override {
        switch (event->type()) {
        case QEvent::Show:
        case QEvent::Resize:
        case QEvent::WindowStateChange:
        case QEvent::WinIdChange:
        case QEvent::PaletteChange:
            if (!pending) {
                pending = true;
                QTimer::singleShot(0, this, [this] {
                    if (host.isVisible())
                        sync();
                    pending = false;
                });
            }
            break;
        default:
            break;
        }
        return QWidget::eventFilter(watched, event);
    }

  public:
    TrafficLights(QWidget &window, QToolBar &bar) : QWidget(&bar), host(window) {
        setAttribute(Qt::WA_TransparentForMouseEvents);
        bar.insertWidget(bar.actions().first(), this);
        sync();
        host.installEventFilter(this);
    }

    void sync() {
        NSView *content = nativeContent(host);
        NSWindow *window = content.window;
        if (!window || (window.styleMask & NSWindowStyleMaskFullScreen))
            return;
        if (!(window.styleMask & NSWindowStyleMaskFullSizeContentView))
            window.styleMask |= NSWindowStyleMaskFullSizeContentView;
        window.titleVisibility = NSWindowTitleHidden;
        window.titlebarAppearsTransparent = YES;
        if (@available(macOS 11.0, *))
            window.titlebarSeparatorStyle = NSTitlebarSeparatorStyleNone;
        [content.superview layoutSubtreeIfNeeded];

        CGFloat right = 0;
        for (auto type : {NSWindowCloseButton, NSWindowMiniaturizeButton, NSWindowZoomButton}) {
            NSButton *button = [window standardWindowButton:type];
            if (!button)
                continue;
            NSRect rect = [button convertRect:button.bounds toView:nil];
            const CGFloat center = NSHeight(window.frame) - foldarc::layout::caption / 2.0;
            NSView *parent = button.superview;
            NSRect local = button.frame;
            local.origin.y += (parent.isFlipped ? -1 : 1) * (center - NSMidY(rect));
            if (NSContainsRect(parent.bounds, local) && !NSEqualRects(local, button.frame))
                [button setFrameOrigin:local.origin];
            right = qMax(right, NSMaxX(rect));
        }
        if (width() != qCeil(right))
            setFixedWidth(qCeil(right));
    }
};
} // namespace

void platform::installWindowControls(QWidget &window, QToolBar &caption) {
    if (QGuiApplication::platformName() == "cocoa")
        new TrafficLights(window, caption);
}

void platform::doubleClickCaption(QWidget &widget) {
    if (QGuiApplication::platformName() != "cocoa")
        return;
    NSWindow *window = nativeContent(widget).window;
    NSString *action = [NSUserDefaults.standardUserDefaults stringForKey:@"AppleActionOnDoubleClick"];
    if ([action isEqualToString:@"Minimize"])
        [window performMiniaturize:nil];
    else if (![action isEqualToString:@"None"])
        [window performZoom:nil];
}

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

#ifdef FOLDARC_UI_TEST
bool platform::verifyDecoration(QWidget &widget) {
    NSView *content = nativeContent(widget);
    NSWindow *window = content.window;
    auto *tabs = widget.findChild<QTabBar *>();
    auto *mark = widget.findChild<QLabel *>("appMark");
    if (!window || !window.isVisible || !tabs || !mark || !tabs->isVisible() ||
        !(window.styleMask & NSWindowStyleMaskFullSizeContentView) ||
        window.titleVisibility != NSWindowTitleHidden || !window.titlebarAppearsTransparent)
        return false;
    const auto tabOrigin = tabs->mapTo(&widget, QPoint());
    const auto markOrigin = mark->mapTo(&widget, QPoint());
    const CGFloat height = NSHeight(window.frame);
    NSLog(@"FoldArc frame %@ content %@ first tab (%d,%d) app mark (%d,%d)",
          NSStringFromRect(window.frame), NSStringFromRect(content.bounds),
          tabOrigin.x(), tabOrigin.y(), markOrigin.x(), markOrigin.y());
    if (qAbs(height - NSHeight(content.bounds)) > 1 || tabOrigin.y() || markOrigin.y() ||
        tabOrigin.x() < markOrigin.x() + mark->width())
        return false;
    CGFloat previous = -1;
    for (auto type : {NSWindowCloseButton, NSWindowMiniaturizeButton, NSWindowZoomButton}) {
        NSButton *button = [window standardWindowButton:type];
        if (!button || button.isHiddenOrHasHiddenAncestor || !button.enabled)
            return false;
        NSRect frame = [button convertRect:button.bounds toView:nil];
        NSLog(@"FoldArc standard button %ld %@", (long)type, NSStringFromRect(frame));
        if (NSMinX(frame) <= previous || NSMaxX(frame) + foldarc::layout::gutter > markOrigin.x() ||
            NSMaxY(frame) > height || NSMinY(frame) < height - tabs->height())
            return false;
        previous = NSMaxX(frame);
    }

    // Capture the actual on-screen window including AppKit controls in one pass.
    QProcess capture;
    capture.start("/usr/sbin/screencapture", {"-x", "-o", "-l" + QString::number(window.windowNumber),
                                               "window-frame.png"});
    if (capture.waitForFinished(3500) && capture.exitCode() == 0 &&
        QImageReader("window-frame.png").size().width() >= widget.width())
        return true;
    qWarning() << "screencapture:" << capture.readAllStandardError();
    return widget.screen()->grabWindow(widget.winId()).save("window-frame.png");
}
#endif
