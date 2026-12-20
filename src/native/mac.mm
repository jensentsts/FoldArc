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

#ifdef FOLDARC_UI_TEST
bool platform::verifyDecoration(QWidget &widget) {
    NSView *content = (__bridge NSView *)(void *)widget.winId();
    NSWindow *window = content.window;
    if (!window || !window.isVisible)
        return false;
    CGFloat previous = -1;
    for (auto type : {NSWindowCloseButton, NSWindowMiniaturizeButton, NSWindowZoomButton}) {
        NSButton *button = [window standardWindowButton:type];
        if (!button || button.isHiddenOrHasHiddenAncestor || !button.enabled)
            return false;
        NSRect frame = [button convertRect:button.bounds toView:nil];
        NSLog(@"FoldArc standard button %ld %@", (long)type, NSStringFromRect(frame));
        if (NSMinX(frame) <= previous || NSMaxX(frame) > NSWidth(window.frame) / 2 ||
            NSMaxY(frame) < NSHeight(window.frame) - 44)
            return false;
        previous = NSMinX(frame);
    }
    NSView *frame = window.contentView.superview;
    NSBitmapImageRep *image = [frame bitmapImageRepForCachingDisplayInRect:frame.bounds];
    [frame cacheDisplayInRect:frame.bounds toBitmapImageRep:image];
    // Qt's layer-backed content is absent from AppKit's frame cache.
    NSData *png = [image representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
    QImage capture = QImage::fromData(static_cast<const uchar *>(png.bytes), int(png.length));
    if (capture.isNull())
        return false;
    capture.setDevicePixelRatio(capture.width() / NSWidth(frame.bounds));
    QPainter paint(&capture);
    paint.drawPixmap(0, qRound(NSHeight(frame.bounds)) - widget.height(), widget.grab());
    paint.end();
    return capture.save("window-frame.png");
}
#endif
