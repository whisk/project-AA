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

	dragging  bool
	lastMouse vec.Vec2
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

// FrameActions summarizes camera and click interactions from the current frame.
type FrameActions struct {
	OrderClick bool
	SelectClick bool
	MouseFBX   float64
	MouseFBY   float64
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

	// 1. Keyboard panning (WASD + arrow keys)
	var panX, panY float64
	if rl.IsKeyDown(rl.KeyW) || rl.IsKeyDown(rl.KeyUp) {
		panY -= 1
	}
	if rl.IsKeyDown(rl.KeyS) || rl.IsKeyDown(rl.KeyDown) {
		panY += 1
	}
	if rl.IsKeyDown(rl.KeyA) || rl.IsKeyDown(rl.KeyLeft) {
		panX -= 1
	}
	if rl.IsKeyDown(rl.KeyD) || rl.IsKeyDown(rl.KeyRight) {
		panX += 1
	}

	// Edge scrolling (only when window is focused and mouse is inside window near edges)
	if in.EdgeScroll && rl.IsWindowFocused() && rl.IsCursorOnScreen() {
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

	// 2. Keyboard zoom (+/-) works in both mouse and trackpad modes
	if rl.IsKeyPressed(rl.KeyEqual) || rl.IsKeyPressed(rl.KeyKpAdd) {
		cam.ZoomAt(0.84, 0.5, 0.5, aspect)
	}
	if rl.IsKeyPressed(rl.KeyMinus) || rl.IsKeyPressed(rl.KeyKpSubtract) {
		cam.ZoomAt(1.19, 0.5, 0.5, aspect)
	}

	// 3. Scroll wheel / two-finger scroll handling + auto trackpad detection
	wheel := rl.GetMouseWheelMoveV()
	if in.Configured == InputAuto && (wheel.X != 0 || wheel.Y != 0) {
		if wheel.X != 0 || !isWholeNumber(float64(wheel.Y)) {
			in.Active = InputTrackpad
		}
	}

	altDown := rl.IsKeyDown(rl.KeyLeftAlt) || rl.IsKeyDown(rl.KeyRightAlt)
	ctrlDown := rl.IsKeyDown(rl.KeyLeftControl) || rl.IsKeyDown(rl.KeyRightControl)

	if wheel.X != 0 || wheel.Y != 0 {
		if in.Active == InputTrackpad && !altDown {
			// Two-finger scroll pans on trackpad
			panScale := cam.OrthoHeight * 0.08
			cam.Pan(-float64(wheel.X)*panScale, -float64(wheel.Y)*panScale)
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
			cam.Pan(-delta.X*worldPerPx, -delta.Y*worldPerPx)
		}
		in.dragging = true
		in.lastMouse = cur
	} else {
		in.dragging = false
	}

	// 5. Order / select clicks
	var act FrameActions
	act.MouseFBX = fbX
	act.MouseFBY = fbY

	if rl.IsMouseButtonPressed(rl.MouseButtonRight) ||
		(in.Active == InputTrackpad && ctrlDown && rl.IsMouseButtonPressed(rl.MouseButtonLeft)) {
		act.OrderClick = true
	} else if rl.IsMouseButtonPressed(rl.MouseButtonLeft) && !altDown && !ctrlDown {
		act.SelectClick = true
	}
	return act
}

func isWholeNumber(v float64) bool {
	return math.Abs(v-math.Round(v)) < 1e-4
}
