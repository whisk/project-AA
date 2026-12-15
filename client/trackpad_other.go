//go:build !darwin

package client

import rl "github.com/gen2brain/raylib-go/raylib"

type modifierState struct {
	shift bool
	alt   bool
	ctrl  bool
	cmd   bool
}

type modalKeyCode int

const (
	modalKeyNone modalKeyCode = iota
	modalKeyLeft
	modalKeyRight
	modalKeyUp
	modalKeyDown
	modalKeyHome
	modalKeyEnd
	modalKeyBackspace
	modalKeyDelete
	modalKeyPaste
	modalKeyClearLine
	modalKeyLineStart
	modalKeyLineEnd
	modalKeyKillEnd
	modalKeyDelWord
)

type modalKeyEvent struct {
	code  modalKeyCode
	shift bool
	alt   bool
	ctrl  bool
	cmd   bool
}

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

func installTrackpadMonitor()                {}
func removeTrackpadMonitor()                 {}
func drainTrackpadEvents() trackpadTapEvents { return trackpadTapEvents{} }
func hasNativeModalKeys() bool             { return false }
func setNativeModalActive(active bool)     {}
func drainModalKeyEvents() []modalKeyEvent { return nil }

func currentModifiers() modifierState {
	if !rl.IsWindowFocused() {
		return modifierState{}
	}
	return modifierState{
		shift: rl.IsKeyDown(rl.KeyLeftShift) || rl.IsKeyDown(rl.KeyRightShift),
		alt:   rl.IsKeyDown(rl.KeyLeftAlt) || rl.IsKeyDown(rl.KeyRightAlt),
		ctrl:  rl.IsKeyDown(rl.KeyLeftControl) || rl.IsKeyDown(rl.KeyRightControl),
		cmd:   rl.IsKeyDown(rl.KeyLeftSuper) || rl.IsKeyDown(rl.KeyRightSuper),
	}
}
