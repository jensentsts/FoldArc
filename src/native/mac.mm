#include "platform.h"
#include "layout.h"
#import <AppKit/AppKit.h>

namespace {
NSView *nativeContent(QWidget &widget) {
    return (__bridge NSView *)(void *)widget.winId();
}

// The real AppKit buttons remain in their titlebar, with content extending
// underneath. Reserve only their measured span before the shared gutter.
class TrafficLights final : public QWidget {
    QWidget &host;
    bool pending = false;

    bool eventFilter(QObject *watched, QEvent *event) override {
        switch (event->type()) {
        case QEvent::Show:
        case QEvent::Resize:
        case QEvent::WindowStateChange:
        case QEvent::WindowActivate:
        case QEvent::LayoutRequest:
        case QEvent::WindowTitleChange:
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
        bar.installEventFilter(this);
    }

    void sync() {
        NSView *content = nativeContent(host);
        NSWindow *window = content.window;
        if (!window || (window.styleMask & NSWindowStyleMaskFullScreen))
            return;
        if (!(window.styleMask & NSWindowStyleMaskFullSizeContentView))
            window.styleMask |= NSWindowStyleMaskFullSizeContentView;
        // Qt can clear transparency while applying toolbar content borders.
        // Reconcile after layout, changing only properties that drifted.
        if (window.titleVisibility != NSWindowTitleHidden)
            window.titleVisibility = NSWindowTitleHidden;
        if (!window.titlebarAppearsTransparent)
            window.titlebarAppearsTransparent = YES;
        if (@available(macOS 11.0, *)) {
            if (window.titlebarSeparatorStyle != NSTitlebarSeparatorStyleNone)
                window.titlebarSeparatorStyle = NSTitlebarSeparatorStyleNone;
        }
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

QString platform::rootVolumeName() {
    NSURL *root = [NSURL fileURLWithPath:QDir::rootPath().toNSString() isDirectory:YES];
    NSString *name = nil;
    if ([root getResourceValue:&name forKey:NSURLVolumeLocalizedNameKey error:nil] && name.length &&
        ![name isEqualToString:root.path])
        return QString::fromNSString(name);
    return QCoreApplication::translate("Locations", "启动磁盘");
}

QIcon platform::captionIcon() {
    return {};
}

void platform::installWindowControls(QWidget &window, QToolBar &caption) {
    if (QGuiApplication::platformName() != "cocoa")
        return;
    // AppKit still reports its titlebar as a top safe-area inset. The caption
    // owns that space and reserves the actual buttons horizontally. Leave
    // other panes, overlays and dialogs on Qt's normal safe-area handling.
    window.setAttribute(Qt::WA_ContentsMarginsRespectsSafeArea, false);
    caption.setAttribute(Qt::WA_ContentsMarginsRespectsSafeArea, false);
    for (auto *child : caption.findChildren<QWidget *>())
        child->setAttribute(Qt::WA_ContentsMarginsRespectsSafeArea, false);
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
        if (!apps->isEmpty())
            apps->addSeparator();
        apps->addAction("其他应用…", window, [files, window] {
            NSOpenPanel *picker = [NSOpenPanel openPanel];
            picker.directoryURL = [NSURL fileURLWithPath:@"/Applications" isDirectory:YES];
            picker.canChooseDirectories = NO;
            picker.allowsMultipleSelection = NO;
            picker.allowedFileTypes = @[ @"app" ];
            [picker beginSheetModalForWindow:nativeContent(*window).window
                           completionHandler:^(NSModalResponse response) {
                             if (response == NSModalResponseOK && picker.URL)
                                 [NSWorkspace.sharedWorkspace
                                                 openURLs:localURLs(files)
                                     withApplicationAtURL:picker.URL
                                            configuration:[NSWorkspaceOpenConfiguration configuration]
                                        completionHandler:nil];
                           }];
        });
    }
    if (files.isEmpty())
        return;
    auto *extensions = menu.addMenu("应用扩展");
    auto *placeholder = extensions->addAction("没有可用的服务");
    placeholder->setEnabled(false);
    QObject::connect(extensions, &QMenu::aboutToShow, extensions, [extensions, files, window, placeholder] {
        if (extensions->actions().size() > 1)
            return;
        auto *items = localURLs(files);
        for (NSSharingService *service in [NSSharingService sharingServicesForItems:items]) {
            if (![service canPerformWithItems:items])
                continue;
            extensions->addAction(QString::fromNSString(service.title), window,
                                  [service, items] { [service performWithItems:items]; });
            placeholder->setVisible(false);
        }
    });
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
    qInfo() << "Cocoa frame" << bool(window) << bool(window.isVisible)
               << bool(window.styleMask & NSWindowStyleMaskFullSizeContentView)
               << bool(window.titleVisibility == NSWindowTitleHidden)
               << bool(window.titlebarAppearsTransparent) << (tabs && tabs->isVisible())
               << widget.size() << NSHeight(content.bounds) << NSHeight(window.frame);
    if (!window || !window.isVisible || !tabs || !tabs->isVisible() ||
        !tabs->count() || tabs->tabIcon(0).isNull() || widget.findChild<QLabel *>("appMark") ||
        !(window.styleMask & NSWindowStyleMaskFullSizeContentView) ||
        window.titleVisibility != NSWindowTitleHidden || !window.titlebarAppearsTransparent)
        return false;
    const auto tabOrigin = tabs->mapTo(&widget, QPoint());
    const CGFloat height = NSHeight(window.frame);
    qInfo() << "Tab origin" << tabOrigin;
    if (qAbs(height - NSHeight(content.bounds)) > 1 || tabOrigin.y())
        return false;
    CGFloat previous = -1;
    for (auto type : {NSWindowCloseButton, NSWindowMiniaturizeButton, NSWindowZoomButton}) {
        NSButton *button = [window standardWindowButton:type];
        if (!button || button.isHiddenOrHasHiddenAncestor || !button.enabled)
            return false;
        NSRect frame = [button convertRect:button.bounds toView:nil];
        qInfo() << "Button geometry" << NSMinX(frame) << NSMaxX(frame) << height - NSMidY(frame);
        if (NSMinX(frame) <= previous || NSMaxY(frame) > height ||
            NSMinY(frame) < height - tabs->height())
            return false;
        previous = NSMaxX(frame);
    }

    // The standard gutter must be the only space between the controls and the tabs.
    if (tabOrigin.x() != qCeil(previous) + foldarc::layout::gutter)
        return false;

    // One window-server capture includes both the Qt client and the AppKit controls.
    const auto image = widget.screen()->grabWindow(widget.winId());
    return !image.isNull() && image.save("window-frame.png");
}
#endif
