#import <AppKit/AppKit.h>

pid_t frontmostApplicationPID(void) {
    @autoreleasepool {
        return NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier;
    }
}
