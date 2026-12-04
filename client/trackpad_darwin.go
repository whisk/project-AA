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

void rtsInstallTrackpadMonitor(void);
void rtsRemoveTrackpadMonitor(void);
TrackpadTapEvents rtsDrainTrackpadEvents(void);
*/
import "C"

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
