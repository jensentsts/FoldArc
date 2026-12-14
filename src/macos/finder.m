// Finder delivers documents as Apple events. Forward each archive as an
// argument to its own FoldArc process without going through a shell.
#import <AppKit/AppKit.h>
#import <CoreServices/CoreServices.h>

static NSString *typeFor(NSString *ext) {
    return CFBridgingRelease(UTTypeCreatePreferredIdentifierForTag(
        kUTTagClassFilenameExtension, (__bridge CFStringRef)ext, NULL));
}

static int opener(NSString *ext) {
    NSString *type = typeFor(ext);
    if (!type) return 1;
    NSString *handler = CFBridgingRelease(LSCopyDefaultRoleHandlerForContentType(
        (__bridge CFStringRef)type, kLSRolesAll));
    if (!handler) return 1;
    NSURL *url = [NSWorkspace.sharedWorkspace URLForApplicationWithBundleIdentifier:handler];
    if (!url) return 1;
    NSString *name = [NSFileManager.defaultManager displayNameAtPath:url.path].stringByDeletingPathExtension;
    NSImage *icon = [NSWorkspace.sharedWorkspace iconForFile:url.path];
    NSImage *thumb = [[NSImage alloc] initWithSize:NSMakeSize(32, 32)];
    [thumb lockFocus];
    [icon drawInRect:NSMakeRect(0, 0, 32, 32)];
    [thumb unlockFocus];
    NSBitmapImageRep *rep = [NSBitmapImageRep imageRepWithData:thumb.TIFFRepresentation];
    NSData *png = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
    NSDictionary *info = @{@"Name":name, @"Icon":[png base64EncodedStringWithOptions:0] ?: @""};
    NSData *json = [NSJSONSerialization dataWithJSONObject:info options:0 error:nil];
    [NSFileHandle.fileHandleWithStandardOutput writeData:json];
    return 0;
}

static int defaults(void) {
    NSString *identifier = NSBundle.mainBundle.bundleIdentifier;
    if (!identifier) return 1;
    int failed = 0;
    for (NSString *ext in @[@"zip", @"7z", @"rar", @"tar", @"gz", @"tgz", @"bz2", @"xz", @"zst"]) {
        NSString *type = typeFor(ext);
        if (!type || LSSetDefaultRoleHandlerForContentType((__bridge CFStringRef)type,
            kLSRolesViewer, (__bridge CFStringRef)identifier) != noErr) failed++;
    }
    return failed ? 1 : 0;
}

@interface FoldArcLauncher : NSObject <NSApplicationDelegate>
@property BOOL receivedFiles;
@end

@implementation FoldArcLauncher
- (BOOL)open:(NSArray<NSString *> *)paths {
    NSURL *tool = [NSBundle.mainBundle.executableURL.URLByDeletingLastPathComponent URLByAppendingPathComponent:@"foldarc"];
    NSTask *child = [NSTask new];
    child.executableURL = tool;
    child.arguments = paths;
    return [child launchAndReturnError:nil];
}
- (void)application:(NSApplication *)app openFiles:(NSArray<NSString *> *)paths {
    self.receivedFiles = YES;
    BOOL success = YES;
    for (NSString *path in paths) {
        if (![self open:@[path]]) success = NO;
    }
    [app replyToOpenOrPrint:success ? NSApplicationDelegateReplySuccess : NSApplicationDelegateReplyFailure];
}
- (void)applicationDidFinishLaunching:(NSNotification *)note {
    if (!self.receivedFiles) [self open:@[]];
    [NSApp terminate:nil];
}
@end

int main(int argc, const char **argv) {
    @autoreleasepool {
        if (argc == 2 && !strcmp(argv[1], "--defaults")) return defaults();
        if (argc == 3 && !strcmp(argv[1], "--opener")) return opener(@(argv[2]));
        NSApplication *app = [NSApplication sharedApplication];
        FoldArcLauncher *delegate = [FoldArcLauncher new];
        app.delegate = delegate;
        [app run];
    }
    return 0;
}
