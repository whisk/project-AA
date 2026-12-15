#import <Cocoa/Cocoa.h>
#import <objc/runtime.h>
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

typedef struct {
    int code;
    int shift;
    int alt;
    int ctrl;
    int cmd;
} ModalKeyEvent;

enum {
    RTSModalKeyNone      = 0,
    RTSModalKeyLeft      = 1,
    RTSModalKeyRight     = 2,
    RTSModalKeyUp        = 3,
    RTSModalKeyDown      = 4,
    RTSModalKeyHome      = 5,
    RTSModalKeyEnd       = 6,
    RTSModalKeyBackspace = 7,
    RTSModalKeyDelete    = 8,
    RTSModalKeyPaste     = 9,
    RTSModalKeyClearLine = 10,
    RTSModalKeyLineStart = 11,
    RTSModalKeyLineEnd   = 12,
    RTSModalKeyKillEnd   = 13,
    RTSModalKeyDelWord   = 14,
    RTSModalKeyCopy      = 15,
    RTSModalKeySelectAll = 16
};

#define RTS_MAX_MODAL_KEYS 64

static Method g_sendEventMethod = NULL;
static void (*g_origSendEvent)(id, SEL, NSEvent *) = NULL;
static int g_modalActive = 0;
static TrackpadTapEvents g_pendingEvents = {0};
static ModalKeyEvent g_pendingModalKeys[RTS_MAX_MODAL_KEYS];
static int g_pendingModalKeyCount = 0;

static void rtsEnqueueModalKey(int code, int shift, int alt, int ctrl, int cmd) {
    if (code == RTSModalKeyNone || g_pendingModalKeyCount >= RTS_MAX_MODAL_KEYS) {
        return;
    }
    ModalKeyEvent *ev = &g_pendingModalKeys[g_pendingModalKeyCount++];
    ev->code = code;
    ev->shift = shift;
    ev->alt = alt;
    ev->ctrl = ctrl;
    ev->cmd = cmd;
}

static int rtsMapModalKey(NSEvent *event, int alt, int ctrl, int cmd) {
    (void)alt;
    unsigned short kc = [event keyCode];
    switch (kc) {
        case 123: return RTSModalKeyLeft;       // kVK_LeftArrow
        case 124: return RTSModalKeyRight;      // kVK_RightArrow
        case 126: return RTSModalKeyUp;         // kVK_UpArrow
        case 125: return RTSModalKeyDown;       // kVK_DownArrow
        case 115: return RTSModalKeyHome;       // kVK_Home
        case 119: return RTSModalKeyEnd;        // kVK_End
        case 51:  return RTSModalKeyBackspace;  // kVK_Delete (Backspace)
        case 117: return RTSModalKeyDelete;     // kVK_ForwardDelete
        default:
            break;
    }
    if (cmd || ctrl) {
        NSString *chars = [[event charactersIgnoringModifiers] lowercaseString];
        if ([chars isEqualToString:@"v"] || kc == 9) {         // kVK_ANSI_V
            return RTSModalKeyPaste;
        }
        if ([chars isEqualToString:@"c"] || kc == 8) {         // kVK_ANSI_C
            return RTSModalKeyCopy;
        }
        if (cmd && ([chars isEqualToString:@"a"] || kc == 0)) { // kVK_ANSI_A (Cmd+A Select All)
            return RTSModalKeySelectAll;
        }
        if ([chars isEqualToString:@"u"] || kc == 32) {        // kVK_ANSI_U
            return RTSModalKeyClearLine;
        }
        if (ctrl && !cmd) {
            if ([chars isEqualToString:@"a"] || kc == 0) {
                return RTSModalKeyLineStart;
            }
            if ([chars isEqualToString:@"e"] || kc == 14) {
                return RTSModalKeyLineEnd;
            }
            if ([chars isEqualToString:@"k"] || kc == 40) {
                return RTSModalKeyKillEnd;
            }
            if ([chars isEqualToString:@"w"] || kc == 13) {
                return RTSModalKeyDelWord;
            }
        }
    }
    return RTSModalKeyNone;
}

static void rtsSendEvent(id self, SEL _cmd, NSEvent *event) {
    if (event != nil) {
        NSEventType et = [event type];
        if (et == NSEventTypeKeyDown) {
            if (g_modalActive) {
                NSEventModifierFlags mods = [event modifierFlags];
                int shift = (mods & NSEventModifierFlagShift) ? 1 : 0;
                int alt   = (mods & NSEventModifierFlagOption) ? 1 : 0;
                int ctrl  = (mods & NSEventModifierFlagControl) ? 1 : 0;
                int cmd   = (mods & NSEventModifierFlagCommand) ? 1 : 0;
                int mapped = rtsMapModalKey(event, alt, ctrl, cmd);
                if (mapped != RTSModalKeyNone) {
                    rtsEnqueueModalKey(mapped, shift, alt, ctrl, cmd);
                    // Consume handled modal navigation/editing keys before performKeyEquivalent:/keyDown:
                    // so Cmd+Arrow never triggers a macOS beep or leaves stale GLFW key state.
                    return;
                }
            }
        } else if (et == NSEventTypeLeftMouseDown || et == NSEventTypeLeftMouseDragged ||
                   et == NSEventTypeLeftMouseUp || et == NSEventTypeRightMouseDown) {
            NSWindow *win = [event window];
            if (win == nil) {
                win = [NSApp keyWindow];
            }
            if (win != nil) {
                NSView *cv = [win contentView];
                if (cv != nil) {
                    NSPoint loc = [cv convertPoint:[event locationInWindow] fromView:nil];
                    NSRect bounds = [cv bounds];
                    // Ignore clicks in the titlebar or outside the OpenGL content view.
                    if (loc.x >= 0 && loc.x <= bounds.size.width && loc.y >= 0 && loc.y <= bounds.size.height) {
                        float sx = (float)loc.x;
                        float sy = (float)(bounds.size.height - loc.y);
                        NSEventModifierFlags mods = [event modifierFlags];
                        int alt = (mods & NSEventModifierFlagOption) ? 1 : 0;
                        int ctrl = (mods & NSEventModifierFlagControl) ? 1 : 0;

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
        }
    }
    if (g_origSendEvent != NULL) {
        g_origSendEvent(self, _cmd, event);
    }
}

void rtsInstallTrackpadMonitor(void) {
    if (g_origSendEvent != NULL) {
        return;
    }
    memset(&g_pendingEvents, 0, sizeof(g_pendingEvents));
    g_pendingModalKeyCount = 0;
    g_modalActive = 0;

    // Hook -[NSApplication sendEvent:] directly because GLFW's _glfwPollEventsCocoa calls
    // [NSApp sendEvent:event] for every mouse, trackpad tap, and key event — immune to
    // local event monitor suppression (e.g. macOS Secure Keyboard Entry) and Cmd+key performKeyEquivalent.
    Class appCls = (NSApp != nil) ? object_getClass(NSApp) : [NSApplication class];
    Method m = class_getInstanceMethod(appCls, @selector(sendEvent:));
    if (m != NULL) {
        g_sendEventMethod = m;
        g_origSendEvent = (void (*)(id, SEL, NSEvent *))method_setImplementation(m, (IMP)rtsSendEvent);
    }
}

void rtsRemoveTrackpadMonitor(void) {
    if (g_sendEventMethod != NULL && g_origSendEvent != NULL) {
        method_setImplementation(g_sendEventMethod, (IMP)g_origSendEvent);
        g_sendEventMethod = NULL;
        g_origSendEvent = NULL;
    }
    memset(&g_pendingEvents, 0, sizeof(g_pendingEvents));
    g_pendingModalKeyCount = 0;
    g_modalActive = 0;
}

void rtsSetModalActive(int active) {
    g_modalActive = active ? 1 : 0;
    if (!g_modalActive) {
        g_pendingModalKeyCount = 0;
    }
}

TrackpadTapEvents rtsDrainTrackpadEvents(void) {
    TrackpadTapEvents out = g_pendingEvents;
    memset(&g_pendingEvents, 0, sizeof(g_pendingEvents));
    return out;
}

int rtsDrainModalKeys(ModalKeyEvent *out, int maxCount) {
    int n = g_pendingModalKeyCount;
    if (n > maxCount) {
        n = maxCount;
    }
    if (out != NULL && n > 0) {
        memcpy(out, g_pendingModalKeys, (size_t)n * sizeof(ModalKeyEvent));
    }
    g_pendingModalKeyCount = 0;
    return n;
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
