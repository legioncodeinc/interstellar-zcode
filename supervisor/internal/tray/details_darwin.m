#import <Cocoa/Cocoa.h>

void supervisorDetails(const char *title, const char *details) {
    @autoreleasepool {
        NSString *heading = [NSString stringWithUTF8String:title];
        NSString *body = [NSString stringWithUTF8String:details];
        dispatch_async(dispatch_get_main_queue(), ^{
            NSAlert *panel = [[NSAlert alloc] init];
            panel.icon = [NSImage imageWithSystemSymbolName:@"person.2.circle" accessibilityDescription:@"Interstellar Supervisor"];
            panel.messageText = heading;
            panel.informativeText = body;
            [panel addButtonWithTitle:@"OK"];
            [NSApp activateIgnoringOtherApps:YES];
            [panel runModal];
            [panel release];
        });
    }
}

int supervisorChoose(const char *title, const char *details, const char *button, const char *items) {
    __block int result = -1;
    dispatch_sync(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            NSAlert *panel = [[NSAlert alloc] init];
            panel.icon = [NSImage imageWithSystemSymbolName:@"person.2.circle" accessibilityDescription:@"Interstellar Supervisor"];
            panel.messageText = [NSString stringWithUTF8String:title];
            panel.informativeText = [NSString stringWithUTF8String:details];
            [panel addButtonWithTitle:[NSString stringWithUTF8String:button]];
            [panel addButtonWithTitle:@"Cancel"];
            NSPopUpButton *picker = nil;
            if (*items) {
                picker = [[NSPopUpButton alloc] initWithFrame:NSMakeRect(0,0,470,30) pullsDown:NO];
                for (NSString *name in [[NSString stringWithUTF8String:items] componentsSeparatedByString:@"\n"]) {
                    [picker addItemWithTitle:name];
                }
                panel.accessoryView = picker;
            }
            [NSApp activateIgnoringOtherApps:YES];
            if ([panel runModal] == NSAlertFirstButtonReturn) result = picker ? (int)picker.indexOfSelectedItem : 0;
            [picker release];
            [panel release];
        }
    });
    return result;
}
