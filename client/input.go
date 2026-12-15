package client

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/vec"
)

// InputMode selects mouse vs trackpad camera and order bindings.
type InputMode string

const (
	InputAuto     InputMode = "auto"
	InputMouse    InputMode = "mouse"
	InputTrackpad InputMode = "trackpad"
)

// InputState tracks active input mode, drag state, and edge scrolling.
type InputState struct {
	Configured InputMode
	Active     InputMode // always InputMouse or InputTrackpad
	EdgeScroll bool
	PanSpeed   float64
	ZoomSpeed  float64

	dragging     bool
	lastMouse    vec.Vec2
	prevLeftDown bool
}

// NewInputState creates an InputState from the requested mode ("auto", "mouse", "trackpad").
func NewInputState(mode InputMode) *InputState {
	active := InputMouse
	if mode == InputTrackpad {
		active = InputTrackpad
	}
	return &InputState{
		Configured: mode,
		Active:     active,
		EdgeScroll: true,
		PanSpeed:   1.1,
		ZoomSpeed:  0.12,
	}
}

// ToggleMode cycles explicitly between mouse and trackpad (bound to F6).
func (in *InputState) ToggleMode() {
	if in.Active == InputMouse {
		in.Active = InputTrackpad
	} else {
		in.Active = InputMouse
	}
	in.Configured = in.Active
}

// FrameActions summarizes camera and click/drag interactions from the current frame.
type FrameActions struct {
	OrderClick   bool
	SelectClick  bool
	LeftDown     bool
	LeftReleased bool
	ShiftDown    bool
	AltDown      bool
	CtrlDown     bool
	CmdDown      bool
	MouseFBX     float64
	MouseFBY     float64
	MouseScreenX float32
	MouseScreenY float32
	ClickStartX  float32 // exact press coordinates (populated when SelectClick is true)
	ClickStartY  float32
}

// Update processes keyboard, mouse, and trackpad input to move/zoom the camera
// and returns picking clicks in Retina framebuffer coordinates.
func (in *InputState) Update(cam *Camera, dt float64) FrameActions {
	if rl.IsKeyPressed(rl.KeyF6) {
		in.ToggleMode()
	}

	screenW := float64(rl.GetScreenWidth())
	screenH := float64(rl.GetScreenHeight())
	fbW := float64(rl.GetRenderWidth())
	fbH := float64(rl.GetRenderHeight())
	dpi := rl.GetWindowScaleDPI()
	mouse := rl.GetMousePosition()
	fbX, fbY := ScreenToFramebuffer(float64(mouse.X), float64(mouse.Y), float64(dpi.X), float64(dpi.Y))
	if fbW <= 0 {
		fbW = screenW
	}
	if fbH <= 0 {
		fbH = screenH
	}
	aspect := fbW / math.Max(1, fbH)
	nx := vec.Clamp(fbX/math.Max(1, fbW), 0, 1)
	ny := vec.Clamp(fbY/math.Max(1, fbH), 0, 1)

	// 1. Keyboard panning (Arrow keys; A/G/S/H/F/J are dedicated to unit orders & stances)
	focused := rl.IsWindowFocused()
	var panX, panY float64
	if focused {
		if rl.IsKeyDown(rl.KeyUp) {
			panY -= 1
		}
		if rl.IsKeyDown(rl.KeyDown) {
			panY += 1
		}
		if rl.IsKeyDown(rl.KeyLeft) {
			panX -= 1
		}
		if rl.IsKeyDown(rl.KeyRight) {
			panX += 1
		}
	}

	// Edge scrolling (only when window is focused and mouse is inside window near edges)
	if in.EdgeScroll && focused && rl.IsCursorOnScreen() {
		const margin = 12.0
		if float64(mouse.X) >= 0 && float64(mouse.X) < margin {
			panX -= 1
		} else if float64(mouse.X) > screenW-margin && float64(mouse.X) <= screenW {
			panX += 1
		}
		if float64(mouse.Y) >= 0 && float64(mouse.Y) < margin {
			panY -= 1
		} else if float64(mouse.Y) > screenH-margin && float64(mouse.Y) <= screenH {
			panY += 1
		}
	}

	if panX != 0 || panY != 0 {
		v := vec.V2(panX, panY).Norm()
		speed := cam.OrthoHeight * in.PanSpeed * dt
		cam.Pan(v.X*speed, v.Y*speed)
	}

	// 2. Keyboard zoom (+/-) and camera pitch tilt (V cycles presets; Q/E or PgDn/PgUp tilt smoothly 60..90 deg)
	if rl.IsKeyPressed(rl.KeyEqual) || rl.IsKeyPressed(rl.KeyKpAdd) {
		cam.ZoomAt(0.84, 0.5, 0.5, aspect)
	}
	if rl.IsKeyPressed(rl.KeyMinus) || rl.IsKeyPressed(rl.KeyKpSubtract) {
		cam.ZoomAt(1.19, 0.5, 0.5, aspect)
	}
	if rl.IsKeyPressed(rl.KeyV) {
		cam.CyclePitch()
	}
	const pitchRate = 28.0
	if focused {
		if rl.IsKeyDown(rl.KeyQ) || rl.IsKeyDown(rl.KeyPageDown) {
			cam.TargetPitchDeg = vec.Clamp(cam.TargetPitchDeg-pitchRate*dt, MinCameraPitchDeg, MaxCameraPitchDeg)
		}
		if rl.IsKeyDown(rl.KeyE) || rl.IsKeyDown(rl.KeyPageUp) {
			cam.TargetPitchDeg = vec.Clamp(cam.TargetPitchDeg+pitchRate*dt, MinCameraPitchDeg, MaxCameraPitchDeg)
		}
	}
	cam.StepPitch(dt)

	// 3. Scroll wheel / two-finger scroll handling + auto trackpad detection
	wheel := rl.GetMouseWheelMoveV()
	if in.Configured == InputAuto && (wheel.X != 0 || wheel.Y != 0) {
		if wheel.X != 0 || !isWholeNumber(float64(wheel.Y)) {
			in.Active = InputTrackpad
		}
	}

	mods := currentModifiers()
	altDown := mods.alt
	ctrlDown := mods.ctrl
	ev := drainTrackpadEvents()
	// Discard any modal key events queued during normal gameplay so they never replay when opening F9.
	drainModalKeyEvents()
	tapAlt := altDown || ev.leftDownAlt
	tapCtrl := ctrlDown || ev.leftDownCtrl

	rawLeftDown := focused && rl.IsMouseButtonDown(rl.MouseButtonLeft) && !altDown && !ctrlDown
	rawLeftPressed := focused && rl.IsMouseButtonPressed(rl.MouseButtonLeft) && !altDown && !ctrlDown
	rawLeftReleased := rl.IsMouseButtonReleased(rl.MouseButtonLeft)
	nativeLeftDown := ev.leftDownCount > 0 && !tapAlt && !tapCtrl
	nativeLeftUp := ev.leftUpCount > 0
	nativeRightDown := ev.rightDownCount > 0

	if wheel.X != 0 || wheel.Y != 0 {
		if in.Active == InputTrackpad && !altDown {
			// Two-finger scroll pans on trackpad (locked out while left-dragging a selection box)
			if !rawLeftDown && !in.prevLeftDown && !nativeLeftDown {
				panScale := cam.OrthoHeight * 0.08
				cam.Pan(-float64(wheel.X)*panScale, -float64(wheel.Y)*panScale)
			}
		} else {
			// Mouse wheel or Option+scroll zooms around cursor
			zoomFactor := math.Pow(1.0-in.ZoomSpeed, float64(wheel.Y))
			cam.ZoomAt(zoomFactor, nx, ny, aspect)
		}
	}

	// 4. Drag pan: middle-drag (mouse) or Option+left-drag (trackpad)
	dragBtn := rl.IsMouseButtonDown(rl.MouseButtonMiddle) ||
		(in.Active == InputTrackpad && altDown && rl.IsMouseButtonDown(rl.MouseButtonLeft))
	if dragBtn {
		cur := vec.V2(fbX, fbY)
		if in.dragging {
			delta := cur.Sub(in.lastMouse)
			worldPerPx := cam.OrthoHeight / math.Max(1, fbH)
			sinP := math.Max(0.5, math.Sin(cam.PitchDeg*math.Pi/180.0))
			cam.Pan(-delta.X*worldPerPx, -delta.Y*worldPerPx/sinP)
		}
		in.dragging = true
		in.lastMouse = cur
	} else {
		in.dragging = false
	}

	// 5. Order / select clicks & same-frame macOS trackpad tap-to-click capture
	var act FrameActions
	act.ShiftDown = mods.shift
	act.AltDown = mods.alt
	act.CtrlDown = mods.ctrl
	act.CmdDown = mods.cmd
	act.MouseFBX = fbX
	act.MouseFBY = fbY
	act.MouseScreenX = mouse.X
	act.MouseScreenY = mouse.Y
	act.ClickStartX = mouse.X
	act.ClickStartY = mouse.Y

	nativeCtrlLeft := in.Active == InputTrackpad && ev.leftDownCount > 0 && tapCtrl && !tapAlt
	if rl.IsMouseButtonPressed(rl.MouseButtonRight) || nativeRightDown ||
		(in.Active == InputTrackpad && ctrlDown && rl.IsMouseButtonPressed(rl.MouseButtonLeft)) || nativeCtrlLeft {
		act.OrderClick = true
		if nativeRightDown {
			act.MouseScreenX = ev.rightDownX
			act.MouseScreenY = ev.rightDownY
			act.MouseFBX, act.MouseFBY = ScreenToFramebuffer(float64(ev.rightDownX), float64(ev.rightDownY), float64(dpi.X), float64(dpi.Y))
		} else if nativeCtrlLeft {
			act.MouseScreenX = ev.leftDownX
			act.MouseScreenY = ev.leftDownY
			act.MouseFBX, act.MouseFBY = ScreenToFramebuffer(float64(ev.leftDownX), float64(ev.leftDownY), float64(dpi.X), float64(dpi.Y))
		}
	} else if !altDown && !ctrlDown {
		selClick, leftDown, leftRel := resolveLeftButtonActions(rawLeftPressed, rawLeftDown, rawLeftReleased, in.prevLeftDown, ev, tapAlt, tapCtrl)
		act.SelectClick = selClick
		if selClick && nativeLeftDown {
			act.ClickStartX = ev.leftDownX
			act.ClickStartY = ev.leftDownY
			// For same-frame tap (Down + Up in one frame), use exact tap position for picking
			if nativeLeftUp && !rawLeftDown && ev.leftDragCount == 0 {
				act.MouseScreenX = ev.leftDownX
				act.MouseScreenY = ev.leftDownY
				act.MouseFBX, act.MouseFBY = ScreenToFramebuffer(float64(ev.leftDownX), float64(ev.leftDownY), float64(dpi.X), float64(dpi.Y))
			}
		}
		if ev.leftDragCount > 0 && rawLeftDown {
			act.MouseScreenX = ev.leftDragX
			act.MouseScreenY = ev.leftDragY
			act.MouseFBX, act.MouseFBY = ScreenToFramebuffer(float64(ev.leftDragX), float64(ev.leftDragY), float64(dpi.X), float64(dpi.Y))
		}
		act.LeftDown = leftDown
		act.LeftReleased = leftRel
		if leftRel && nativeLeftUp {
			act.MouseScreenX = ev.leftUpX
			act.MouseScreenY = ev.leftUpY
			act.MouseFBX, act.MouseFBY = ScreenToFramebuffer(float64(ev.leftUpX), float64(ev.leftUpY), float64(dpi.X), float64(dpi.Y))
		}
	} else if in.prevLeftDown {
		act.LeftReleased = true
	}
	in.prevLeftDown = act.LeftDown
	return act
}

// UpdateModal drains native macOS trackpad tap-to-click events and reads live pointer/modifier
// state without panning/zooming the camera or triggering battlefield clicks while a modal is open.
func (in *InputState) UpdateModal() FrameActions {
	focused := rl.IsWindowFocused()
	mouse := rl.GetMousePosition()
	ev := drainTrackpadEvents()
	rawLeftDown := focused && rl.IsMouseButtonDown(rl.MouseButtonLeft)
	rawLeftPressed := focused && rl.IsMouseButtonPressed(rl.MouseButtonLeft)
	rawLeftReleased := rl.IsMouseButtonReleased(rl.MouseButtonLeft)
	selClick, leftDown, leftRel := resolveLeftButtonActions(rawLeftPressed, rawLeftDown, rawLeftReleased, in.prevLeftDown, ev, false, false)

	// Keep Shift/Alt/Ctrl/Cmd false on FrameActions while a modal owns keyboard input so
	// battlefield overlays (e.g. Alt show-all-HP) never react to text-editing modifiers.
	act := FrameActions{
		SelectClick:  selClick,
		LeftDown:     leftDown,
		LeftReleased: leftRel,
		MouseScreenX: mouse.X,
		MouseScreenY: mouse.Y,
		ClickStartX:  mouse.X,
		ClickStartY:  mouse.Y,
	}
	if selClick && ev.leftDownCount > 0 {
		act.MouseScreenX = ev.leftDownX
		act.MouseScreenY = ev.leftDownY
		act.ClickStartX = ev.leftDownX
		act.ClickStartY = ev.leftDownY
	}
	in.prevLeftDown = leftDown
	in.dragging = false
	return act
}

// resolveLeftButtonActions merges raylib's polled button state with native macOS Cocoa tap events
// so same-frame Tap-to-Click (Down + Up in one frame) and Frame-0 drags are never dropped.
func resolveLeftButtonActions(
	rawLeftPressed, rawLeftDown, rawLeftReleased, prevLeftDown bool,
	ev trackpadTapEvents,
	tapAlt, tapCtrl bool,
) (selectClick, leftDown, leftReleased bool) {
	nativeLeftDown := ev.leftDownCount > 0 && !tapAlt && !tapCtrl
	nativeLeftUp := ev.leftUpCount > 0
	if rawLeftPressed || nativeLeftDown || (rawLeftDown && !prevLeftDown) {
		selectClick = true
	}
	leftDown = rawLeftDown || (ev.leftDragCount > 0 && !nativeLeftUp && !tapAlt && !tapCtrl)
	if rawLeftReleased || (nativeLeftUp && !rawLeftDown) || (!leftDown && prevLeftDown) {
		leftReleased = true
	}
	return selectClick, leftDown, leftReleased
}

func isWholeNumber(v float64) bool {
	return math.Abs(v-math.Round(v)) < 1e-4
}
