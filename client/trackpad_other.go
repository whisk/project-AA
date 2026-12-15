//go:build !darwin

package client

import (
	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
)

type modifierState struct {
	shift bool
	alt   bool
	ctrl  bool
	cmd   bool
}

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
