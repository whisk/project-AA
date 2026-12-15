package ui

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/render/models"
)

// Rect is an axis-aligned rectangle in logical screen pixels.
type Rect struct {
	X, Y, W, H float32
}

func R(x, y, w, h float32) Rect { return Rect{X: x, Y: y, W: w, H: h} }

func (r Rect) Contains(px, py float32) bool {
	return px >= r.X && px <= r.X+r.W && py >= r.Y && py <= r.Y+r.H
}

func (r Rect) Inset(pad float32) Rect {
	return r.InsetXY(pad, pad)
}

func (r Rect) InsetXY(px, py float32) Rect {
	w := r.W - px*2
	h := r.H - py*2
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	return Rect{X: r.X + px, Y: r.Y + py, W: w, H: h}
}

// Style holds the flat, clean dark RTS HUD palette.
type Style struct {
	PanelBg      rl.Color
	PanelBorder  rl.Color
	CardBg       rl.Color
	CardHover    rl.Color
	ButtonBg     rl.Color
	ButtonHover  rl.Color
	ButtonActive rl.Color
	TextPrimary  rl.Color
	TextMuted    rl.Color
	BarBg        rl.Color
	Accent       rl.Color
	Good         rl.Color
	Warning      rl.Color
	Danger       rl.Color
}

func DefaultStyle() Style {
	return Style{
		PanelBg:      rl.NewColor(14, 18, 25, 218),
		PanelBorder:  rl.NewColor(68, 84, 104, 225),
		CardBg:       rl.NewColor(22, 29, 39, 232),
		CardHover:    rl.NewColor(34, 45, 60, 240),
		ButtonBg:     rl.NewColor(28, 36, 48, 235),
		ButtonHover:  rl.NewColor(42, 54, 72, 242),
		ButtonActive: rl.NewColor(54, 102, 162, 245),
		TextPrimary:  rl.NewColor(235, 242, 248, 255),
		TextMuted:    rl.NewColor(162, 178, 196, 255),
		BarBg:        rl.NewColor(10, 13, 18, 235),
		Accent:       TeamAccent(0),
		Good:         rl.NewColor(76, 218, 96, 240),
		Warning:      rl.NewColor(244, 194, 58, 240),
		Danger:       rl.NewColor(242, 74, 66, 240),
	}
}

// TeamAccent returns the flat UI accent color for a player team (0=blue, 1=red, -1=neutral).
func TeamAccent(team int) rl.Color {
	switch team {
	case 0:
		return rl.NewColor(76, 158, 245, 255)
	case 1:
		return rl.NewColor(238, 78, 72, 255)
	default:
		return rl.NewColor(216, 196, 94, 255)
	}
}

// HealthColor returns green/yellow/red based on HP fraction [0..1].
func HealthColor(frac float32, st Style) rl.Color {
	if frac < 0.35 {
		return st.Danger
	}
	if frac < 0.65 {
		return st.Warning
	}
	return st.Good
}

// TooltipSpec defines a delayed UI-only hover tooltip (never used for world units/terrain).
type TooltipSpec struct {
	ID     string
	Anchor Rect
	Title  string
	Lines  []string
	Accent rl.Color
}

// Context holds per-frame immediate-mode UI state and mouse consumption tracking.
type Context struct {
	ScreenW float32
	ScreenH float32
	Scale   float32
	Style   Style
	Theme   Theme

	MouseX        float32
	MouseY        float32
	MouseDown     bool
	MousePressed  bool
	MouseReleased bool
	RightPressed  bool
	ShiftDown     bool
	WheelY        float32
	FrameDT       float64

	// ActiveDragID tracks the currently dragged widget (e.g. slider or scrollbar) across frames
	// so dragging stays smooth even when the pointer drifts outside the track vertically.
	ActiveDragID string

	// scissorStack tracks nested scissor rectangles (ScrollPane + inner Toggle/TextInput clips)
	// so PopScissor restores the parent clip instead of prematurely disabling GL scissor testing.
	scissorStack []Rect

	// scrollCache stores per-ID scroll offsets and auto-measured content heights for ScrollBox.
	scrollCache map[string]*scrollState

	// Hover tooltip tracking (0.4 s delay before showing UI-only widget tooltips).
	hoverTipID     string
	hoverTipTime   float64
	hoverTipActive bool
	hoverTipSpec   TooltipSpec

	// ConsumedMouse is true whenever the pointer hovers or clicks inside any UI widget drawn this frame.
	ConsumedMouse bool
}

// NewContext initializes a UI context with default styling.
func NewContext() *Context {
	return &Context{
		Scale:       1.0,
		Style:       DefaultStyle(),
		Theme:       DefaultTheme(),
		scrollCache: make(map[string]*scrollState),
	}
}

// BeginFrame snapshots screen dimensions and logical mouse state before drawing UI widgets.
func (c *Context) BeginFrame(scale float32) {
	if scale < 0.75 {
		scale = 1.0
	}
	if scale > 2.0 {
		scale = 2.0
	}
	c.Scale = scale
	c.ScreenW = float32(rl.GetScreenWidth())
	c.ScreenH = float32(rl.GetScreenHeight())
	m := rl.GetMousePosition()
	c.MouseX = m.X
	c.MouseY = m.Y
	c.MouseDown = rl.IsMouseButtonDown(rl.MouseButtonLeft)
	c.MousePressed = rl.IsMouseButtonPressed(rl.MouseButtonLeft)
	c.MouseReleased = rl.IsMouseButtonReleased(rl.MouseButtonLeft)
	c.RightPressed = rl.IsMouseButtonPressed(rl.MouseButtonRight)
	c.ShiftDown = rl.IsKeyDown(rl.KeyLeftShift) || rl.IsKeyDown(rl.KeyRightShift)
	c.WheelY = rl.GetMouseWheelMoveV().Y
	c.FrameDT = float64(rl.GetFrameTime())
	if c.FrameDT > 0.1 {
		c.FrameDT = 0.1
	}
	c.ConsumedMouse = false
	c.hoverTipActive = false
	c.scissorStack = c.scissorStack[:0]
}

// PushScissor intersects r with any active parent scissor rect and applies GL scissor clipping.
func (c *Context) PushScissor(r Rect) {
	eff := r
	if n := len(c.scissorStack); n > 0 {
		p := c.scissorStack[n-1]
		x0 := float32(math.Max(float64(eff.X), float64(p.X)))
		y0 := float32(math.Max(float64(eff.Y), float64(p.Y)))
		x1 := float32(math.Min(float64(eff.X+eff.W), float64(p.X+p.W)))
		y1 := float32(math.Min(float64(eff.Y+eff.H), float64(p.Y+p.H)))
		if x1 < x0 {
			x1 = x0
		}
		if y1 < y0 {
			y1 = y0
		}
		eff = R(x0, y0, x1-x0, y1-y0)
	}
	c.scissorStack = append(c.scissorStack, eff)
	rl.BeginScissorMode(int32(eff.X), int32(eff.Y), int32(eff.W), int32(eff.H))
}

// PopScissor pops the current scissor rect and restores the parent scissor rect (or disables
// scissor testing when the stack becomes empty).
func (c *Context) PopScissor() {
	n := len(c.scissorStack)
	if n == 0 {
		rl.EndScissorMode()
		return
	}
	c.scissorStack = c.scissorStack[:n-1]
	if len(c.scissorStack) > 0 {
		p := c.scissorStack[len(c.scissorStack)-1]
		rl.BeginScissorMode(int32(p.X), int32(p.Y), int32(p.W), int32(p.H))
	} else {
		rl.EndScissorMode()
	}
}

// PointInClip reports whether (px, py) lies inside the active scissor clip rect (or true if unclipped).
func (c *Context) PointInClip(px, py float32) bool {
	if n := len(c.scissorStack); n > 0 {
		return c.scissorStack[n-1].Contains(px, py)
	}
	return true
}

// RectVisible reports whether r overlaps the active scissor clip rect (or true if unclipped).
func (c *Context) RectVisible(r Rect) bool {
	if n := len(c.scissorStack); n > 0 {
		return r.Overlaps(c.scissorStack[n-1])
	}
	return true
}

// SyncInput merges OS-captured trackpad tap-to-click / two-finger click events (which GLFW can
// swallow when down+up happen in the same frame on macOS) into the UI context's pointer state.
func (c *Context) SyncInput(mx, my float32, leftClick, rightClick, leftDown bool) {
	if leftClick || rightClick {
		c.MouseX = mx
		c.MouseY = my
	}
	if leftClick {
		c.MousePressed = true
	}
	if rightClick {
		c.RightPressed = true
	}
	if leftDown {
		c.MouseDown = true
	}
}

// SyncInputFull merges pointer clicks, release state, scroll wheel, and frame dt into the UI context.
func (c *Context) SyncInputFull(mx, my float32, leftClick, rightClick, leftDown, leftReleased bool, wheelY float32, dt float64) {
	c.SyncInput(mx, my, leftClick, rightClick, leftDown)
	if leftReleased {
		c.MouseReleased = true
	}
	if wheelY != 0 {
		c.WheelY = wheelY
	}
	if dt > 0 {
		c.FrameDT = dt
	}
}

// ConsumeClick clears MousePressed and RightPressed for the remainder of this frame (used when
// transitioning screens or closing modals so a single tap never clicks through onto the next screen).
func (c *Context) ConsumeClick() {
	c.MousePressed = false
	c.RightPressed = false
	c.ActiveDragID = ""
	c.ConsumedMouse = true
}

// S scales a logical pixel dimension by the active UI scale.
func (c *Context) S(v float32) float32 {
	return float32(math.Round(float64(v * c.Scale)))
}

// FontSize scales an integer font size by the active UI scale.
func (c *Context) FontSize(sz int32) int32 {
	out := int32(math.Round(float64(float32(sz) * c.Scale)))
	if out < 10 {
		out = 10
	}
	return out
}

// Panel draws a translucent dark panel with a 1px border and blocks world clicks underneath it.
func (c *Context) Panel(r Rect) {
	if r.Contains(c.MouseX, c.MouseY) {
		c.ConsumedMouse = true
	}
	rl.DrawRectangle(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), c.Style.PanelBg)
	rl.DrawRectangleLines(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), c.Style.PanelBorder)
}

// Label draws crisp left-aligned text using the embedded Chakra Petch font.
func (c *Context) Label(x, y float32, text string, size int32, col rl.Color) {
	DrawText(text, x, y, c.FontSize(size), col)
}

// BoldLabel draws crisp left-aligned bold text (used for titles, headers, and status readouts).
func (c *Context) BoldLabel(x, y float32, text string, size int32, col rl.Color) {
	DrawTextBold(text, x, y, c.FontSize(size), col)
}

// DrawMonoText draws text with a fixed tabular advance per character so numeric telemetry
// (FPS, ticks, coordinates, resources) never jitters horizontally while staying crisp and readable.
func DrawMonoText(text string, x, y, fontSize int32, col rl.Color) {
	f, useTTF := activeFont(false)
	fs := fontVisualSize(fontSize)
	cellW := float32(math.Round(float64(fontSize) * 0.62))
	if cellW < 6 {
		cellW = 6
	}
	cx := float32(x)
	fy := float32(y)
	for i := 0; i < len(text); i++ {
		ch := text[i : i+1]
		if ch != " " {
			if useTTF {
				gw := rl.MeasureTextEx(f, ch, fs, 0).X
				off := (cellW - gw) * 0.5
				if off < 0 {
					off = 0
				}
				rl.DrawTextEx(f, ch, rl.NewVector2(float32(math.Round(float64(cx+off))), fy), fs, 0, col)
			} else {
				gw := float32(rl.MeasureText(ch, fontSize))
				off := (cellW - gw) * 0.5
				if off < 0 {
					off = 0
				}
				rl.DrawText(ch, int32(cx+off), y, fontSize, col)
			}
		}
		cx += cellW
	}
}

// CenteredLabel draws text centered horizontally and vertically inside r.
func (c *Context) CenteredLabel(r Rect, text string, size int32, col rl.Color) {
	fs := c.FontSize(size)
	sz := MeasureText(text, fs)
	tx := r.X + (r.W-sz.X)*0.5
	ty := r.Y + (r.H-sz.Y)*0.5
	DrawText(text, tx, ty, fs, col)
}

// CenteredBoldLabel draws bold text centered horizontally and vertically inside r.
func (c *Context) CenteredBoldLabel(r Rect, text string, size int32, col rl.Color) {
	fs := c.FontSize(size)
	sz := MeasureTextBold(text, fs)
	tx := r.X + (r.W-sz.X)*0.5
	ty := r.Y + (r.H-sz.Y)*0.5
	DrawTextBold(text, tx, ty, fs, col)
}

// Button draws a clickable flat button and returns true when left-clicked.
func (c *Context) Button(r Rect, label string, active bool, accent rl.Color) bool {
	if !c.RectVisible(r) {
		return false
	}
	hover := c.PointInClip(c.MouseX, c.MouseY) && r.Contains(c.MouseX, c.MouseY)
	if hover {
		c.ConsumedMouse = true
	}
	bg := c.Style.ButtonBg
	border := c.Style.PanelBorder
	if active {
		bg = c.Style.ButtonActive
		border = accent
	} else if hover {
		bg = c.Style.ButtonHover
		border = accent
	}
	rl.DrawRectangle(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), bg)
	rl.DrawRectangleLines(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), border)
	c.CenteredBoldLabel(r, label, 13, c.Style.TextPrimary)
	return hover && c.MousePressed
}

// Card draws an interactive unit/group card background with an accent bar; returns (leftClick, hovered).
func (c *Context) Card(r Rect, accent rl.Color, highlighted bool) (clicked bool, hovered bool) {
	if !c.RectVisible(r) {
		return false, false
	}
	hovered = c.PointInClip(c.MouseX, c.MouseY) && r.Contains(c.MouseX, c.MouseY)
	if hovered {
		c.ConsumedMouse = true
	}
	bg := c.Style.CardBg
	border := c.Style.PanelBorder
	if hovered {
		bg = c.Style.CardHover
		border = accent
	} else if highlighted {
		border = accent
	}
	rl.DrawRectangle(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), bg)
	rl.DrawRectangle(int32(r.X), int32(r.Y), int32(r.W), 3, accent)
	rl.DrawRectangleLines(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), border)
	return hovered && c.MousePressed, hovered
}

// ProgressBar draws a flat horizontal fill bar clamped to [0..1].
func (c *Context) ProgressBar(r Rect, frac float32, fill rl.Color) {
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	rl.DrawRectangle(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), c.Style.BarBg)
	fw := int32(r.W * frac)
	if fw > 0 {
		rl.DrawRectangle(int32(r.X), int32(r.Y), fw, int32(r.H), fill)
	}
}

// Badge draws a compact pill label (e.g. size class S/M/L/XL or PAUSED).
func (c *Context) Badge(r Rect, text string, bg, fg rl.Color) {
	rl.DrawRectangle(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), bg)
	c.CenteredBoldLabel(r, text, 12, fg)
}

// UnitIcon draws a clean flat top-down tank/structure silhouette inside r using the 2D icon
// descriptor registered alongside the model in client/render/models.
func (c *Context) UnitIcon(r Rect, typeKey string, accent rl.Color) {
	cx := r.X + r.W*0.5
	cy := r.Y + r.H*0.5
	sz := r.W
	if r.H < sz {
		sz = r.H
	}
	trackCol := rl.NewColor(48, 54, 62, 255)
	gunCol := rl.NewColor(215, 224, 232, 255)

	ic := models.IconFor(typeKey)
	if ic.Bipedal {
		hullW := sz * ic.HullW
		hullH := sz * ic.HullH
		headR := sz * ic.TurretR
		// Legs / boots peeking beneath shoulders
		legW := hullW * 0.28
		legH := sz * 0.24
		rl.DrawRectangle(int32(cx-hullW*0.36), int32(cy+hullH*0.25), int32(legW), int32(legH), trackCol)
		rl.DrawRectangle(int32(cx+hullW*0.36-legW), int32(cy+hullH*0.25), int32(legW), int32(legH), trackCol)
		// Broad armored shoulders bar
		rl.DrawRectangle(int32(cx-hullW*0.5), int32(cy-hullH*0.35), int32(hullW), int32(hullH), accent)
		// Visor helmet head centered slightly forward
		if headR > 0 {
			headCol := rl.NewColor(
				uint8(minInt32(255, int32(accent.R)+40)),
				uint8(minInt32(255, int32(accent.G)+40)),
				uint8(minInt32(255, int32(accent.B)+40)),
				255,
			)
			rl.DrawCircle(int32(cx), int32(cy-hullH*0.28), headR, headCol)
		}
		// Weapon extending upward on right shoulder/arm
		if ic.GunLen > 0 {
			gunLen := sz * ic.GunLen
			rl.DrawRectangle(int32(cx+hullW*0.34), int32(cy-gunLen*0.92), 3, int32(gunLen), gunCol)
		}
		return
	}
	hullW := sz * ic.HullW
	hullH := sz * ic.HullH
	trackW := sz * ic.TrackW
	turR := sz * ic.TurretR

	if trackW > 0 {
		if ic.Wheeled {
			wH := hullH * 0.34
			rl.DrawRectangle(int32(cx-hullW*0.5-trackW*0.75), int32(cy-hullH*0.46), int32(trackW), int32(wH), trackCol)
			rl.DrawRectangle(int32(cx-hullW*0.5-trackW*0.75), int32(cy+hullH*0.46-wH), int32(trackW), int32(wH), trackCol)
			rl.DrawRectangle(int32(cx+hullW*0.5-trackW*0.25), int32(cy-hullH*0.46), int32(trackW), int32(wH), trackCol)
			rl.DrawRectangle(int32(cx+hullW*0.5-trackW*0.25), int32(cy+hullH*0.46-wH), int32(trackW), int32(wH), trackCol)
		} else {
			rl.DrawRectangle(int32(cx-hullW*0.5-trackW*0.7), int32(cy-hullH*0.52), int32(trackW), int32(hullH*1.04), trackCol)
			rl.DrawRectangle(int32(cx+hullW*0.5-trackW*0.3), int32(cy-hullH*0.52), int32(trackW), int32(hullH*1.04), trackCol)
		}
	}
	rl.DrawRectangle(int32(cx-hullW*0.5), int32(cy-hullH*0.5), int32(hullW), int32(hullH), accent)
	if turR > 0 {
		turCol := rl.NewColor(
			uint8(minInt32(255, int32(accent.R)+36)),
			uint8(minInt32(255, int32(accent.G)+36)),
			uint8(minInt32(255, int32(accent.B)+36)),
			255,
		)
		rl.DrawRectangle(int32(cx-turR), int32(cy-turR), int32(turR*2), int32(turR*2), turCol)
		if ic.GunLen > 0 {
			gunLen := sz * ic.GunLen
			if ic.TwinGun {
				rl.DrawRectangle(int32(cx-turR*0.48-1), int32(cy-turR-gunLen*0.75), 3, int32(gunLen), gunCol)
				rl.DrawRectangle(int32(cx+turR*0.48-1), int32(cy-turR-gunLen*0.75), 3, int32(gunLen), gunCol)
			} else {
				rl.DrawRectangle(int32(cx-1), int32(cy-turR-gunLen*0.75), 3, int32(gunLen), gunCol)
			}
		}
	}
}

func minInt32(a, b int32) int32 {
	if a < b {
		return a
	}
	return b
}
