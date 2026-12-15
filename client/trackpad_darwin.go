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

typedef struct {
    int code;
    int shift;
    int alt;
    int ctrl;
    int cmd;
} ModalKeyEvent;

void rtsInstallTrackpadMonitor(void);
void rtsRemoveTrackpadMonitor(void);
void rtsSetModalActive(int active);
TrackpadTapEvents rtsDrainTrackpadEvents(void);
ModifierFlags rtsCurrentModifiers(void);
int rtsDrainModalKeys(ModalKeyEvent *out, int maxCount);
*/
import "C"

import (
	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
)

type modalKeyCode = ui.KeyCode
type modalKeyEvent = ui.KeyEvent

const (
	modalKeyNone      = ui.KeyNone
	modalKeyLeft      = ui.KeyLeft
	modalKeyRight     = ui.KeyRight
	modalKeyUp        = ui.KeyUp
	modalKeyDown      = ui.KeyDown
	modalKeyHome      = ui.KeyHome
	modalKeyEnd       = ui.KeyEnd
	modalKeyBackspace = ui.KeyBackspace
	modalKeyDelete    = ui.KeyDelete
	modalKeyPaste     = ui.KeyPaste
	modalKeyClearLine = ui.KeyClearLine
	modalKeyLineStart = ui.KeyLineStart
	modalKeyLineEnd   = ui.KeyLineEnd
	modalKeyKillEnd   = ui.KeyKillEnd
	modalKeyDelWord   = ui.KeyDelWord
	modalKeyCopy      = ui.KeyCopy
	modalKeySelectAll = ui.KeySelectAll
)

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

func hasNativeModalKeys() bool { return true }

func setNativeModalActive(active bool) {
	if active {
		C.rtsSetModalActive(1)
	} else {
		C.rtsSetModalActive(0)
	}
}

func drainModalKeyEvents() []modalKeyEvent {
	var buf [64]C.ModalKeyEvent
	n := int(C.rtsDrainModalKeys(&buf[0], 64))
	if n <= 0 {
		return nil
	}
	out := make([]modalKeyEvent, n)
	for i := 0; i < n; i++ {
		out[i] = modalKeyEvent{
			Code:  modalKeyCode(buf[i].code),
			Shift: buf[i].shift != 0,
			Alt:   buf[i].alt != 0,
			Ctrl:  buf[i].ctrl != 0,
			Cmd:   buf[i].cmd != 0,
		}
	}
	return out
}
