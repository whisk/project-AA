//go:build darwin

package client

/*
#cgo LDFLAGS: -framework Cocoa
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

void rtsInstallTrackpadMonitor(void);
void rtsRemoveTrackpadMonitor(void);
TrackpadTapEvents rtsDrainTrackpadEvents(void);
ModifierFlags rtsCurrentModifiers(void);
*/
import "C"

import rl "github.com/gen2brain/raylib-go/raylib"

type trackpadTapEvents struct {
	leftDownCount  int
	leftUpCount    int
	leftDragCount  int
	rightDownCount int
	leftDownX      float32
	leftDownY      float32
	leftDragX      float32
	leftDragY      float32
	leftUpX        float32
	leftUpY        float32
	rightDownX     float32
	rightDownY     float32
	leftDownAlt    bool
	leftDownCtrl   bool
}

func installTrackpadMonitor() {
	C.rtsInstallTrackpadMonitor()
}

func removeTrackpadMonitor() {
	C.rtsRemoveTrackpadMonitor()
}

type modifierState struct {
	shift bool
	alt   bool
	ctrl  bool
	cmd   bool
}

func currentModifiers() modifierState {
	if !rl.IsWindowFocused() {
		return modifierState{}
	}
	m := C.rtsCurrentModifiers()
	return modifierState{
		shift: m.shift != 0,
		alt:   m.alt != 0,
		ctrl:  m.ctrl != 0,
		cmd:   m.cmd != 0,
	}
}

func drainTrackpadEvents() trackpadTapEvents {
	ev := C.rtsDrainTrackpadEvents()
	return trackpadTapEvents{
		leftDownCount:  int(ev.leftDownCount),
		leftUpCount:    int(ev.leftUpCount),
		leftDragCount:  int(ev.leftDragCount),
		rightDownCount: int(ev.rightDownCount),
		leftDownX:      float32(ev.leftDownX),
		leftDownY:      float32(ev.leftDownY),
		leftDragX:      float32(ev.leftDragX),
		leftDragY:      float32(ev.leftDragY),
		leftUpX:        float32(ev.leftUpX),
		leftUpY:        float32(ev.leftUpY),
		rightDownX:     float32(ev.rightDownX),
		rightDownY:     float32(ev.rightDownY),
		leftDownAlt:    ev.leftDownAlt != 0,
		leftDownCtrl:   ev.leftDownCtrl != 0,
	}
}
