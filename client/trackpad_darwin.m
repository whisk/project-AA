#import <Cocoa/Cocoa.h>
#include <stdint.h>

typedef struct {
    int leftDownCount;
    int leftUpCount;
    int leftDragCount;
    int rightDownCount;
    float leftDownX;
    float leftDownY;
    float leftDragX;
    float leftDragY;
    float leftUpX;
    float leftUpY;
    float rightDownX;
    float rightDownY;
    int leftDownAlt;
    int leftDownCtrl;
} TrackpadTapEvents;

typedef struct {
    int shift;
    int alt;
    int ctrl;
    int cmd;
} ModifierFlags;

static id g_trackpadMonitor = nil;
static TrackpadTapEvents g_pendingEvents = {0};

void rtsInstallTrackpadMonitor(void) {
    if (g_trackpadMonitor != nil) {
        return;
    }
    memset(&g_pendingEvents, 0, sizeof(g_pendingEvents));
    NSEventMask mask = NSEventMaskLeftMouseDown | NSEventMaskLeftMouseUp | NSEventMaskLeftMouseDragged | NSEventMaskRightMouseDown;
    g_trackpadMonitor = [NSEvent addLocalMonitorForEventsMatchingMask:mask handler:^NSEvent *(NSEvent *event) {
        NSWindow *win = [event window];
        if (win != nil) {
            NSView *cv = [win contentView];
            if (cv != nil) {
                NSPoint loc = [event locationInWindow];
                NSRect bounds = [cv bounds];
                // Ignore clicks in the titlebar or outside the OpenGL content view.
                if (loc.x >= 0 && loc.x <= bounds.size.width && loc.y >= 0 && loc.y <= bounds.size.height) {
                    float sx = (float)loc.x;
                    float sy = (float)(bounds.size.height - loc.y);
                    NSEventModifierFlags mods = [event modifierFlags];
                    int alt = (mods & NSEventModifierFlagOption) ? 1 : 0;
                    int ctrl = (mods & NSEventModifierFlagControl) ? 1 : 0;

                    NSEventType et = [event type];
                    if (et == NSEventTypeLeftMouseDown) {
                        if (g_pendingEvents.leftDownCount == 0) {
                            g_pendingEvents.leftDownX = sx;
                            g_pendingEvents.leftDownY = sy;
                            g_pendingEvents.leftDownAlt = alt;
                            g_pendingEvents.leftDownCtrl = ctrl;
                        }
                        g_pendingEvents.leftDownCount++;
                    } else if (et == NSEventTypeLeftMouseDragged) {
                        g_pendingEvents.leftDragX = sx;
                        g_pendingEvents.leftDragY = sy;
                        g_pendingEvents.leftDragCount++;
                    } else if (et == NSEventTypeLeftMouseUp) {
                        g_pendingEvents.leftUpX = sx;
                        g_pendingEvents.leftUpY = sy;
                        g_pendingEvents.leftUpCount++;
                    } else if (et == NSEventTypeRightMouseDown) {
                        g_pendingEvents.rightDownX = sx;
                        g_pendingEvents.rightDownY = sy;
                        g_pendingEvents.rightDownCount++;
                    }
                }
            }
        }
        return event;
    }];
}

void rtsRemoveTrackpadMonitor(void) {
    if (g_trackpadMonitor != nil) {
        [NSEvent removeMonitor:g_trackpadMonitor];
        g_trackpadMonitor = nil;
    }
    memset(&g_pendingEvents, 0, sizeof(g_pendingEvents));
}

TrackpadTapEvents rtsDrainTrackpadEvents(void) {
    TrackpadTapEvents out = g_pendingEvents;
    memset(&g_pendingEvents, 0, sizeof(g_pendingEvents));
    return out;
}

ModifierFlags rtsCurrentModifiers(void) {
    // Query AppKit's live modifier flags directly so GLFW never gets stuck with a
    // stale Shift/Option/Ctrl/Cmd key-down after Cmd+Shift+4, Cmd+Tab, or focus loss.
    NSEventModifierFlags flags = [NSEvent modifierFlags];
    ModifierFlags out = {0};
    out.shift = (flags & NSEventModifierFlagShift) ? 1 : 0;
    out.alt   = (flags & NSEventModifierFlagOption) ? 1 : 0;
    out.ctrl  = (flags & NSEventModifierFlagControl) ? 1 : 0;
    out.cmd   = (flags & NSEventModifierFlagCommand) ? 1 : 0;
    return out;
}
