#import <Cocoa/Cocoa.h>

void supervisorDetails(const char *title, const char *details) {
    @autoreleasepool {
        NSString *heading = [NSString stringWithUTF8String:title];
        NSString *body = [NSString stringWithUTF8String:details];
        dispatch_async(dispatch_get_main_queue(), ^{
            NSAlert *panel = [[NSAlert alloc] init];
            panel.messageText = heading;
            panel.informativeText = body;
            [panel addButtonWithTitle:@"OK"];
            [NSApp activateIgnoringOtherApps:YES];
            [panel runModal];
            [panel release];
        });
    }
}
