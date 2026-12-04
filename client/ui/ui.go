package ui

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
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
	w := r.W - pad*2
	h := r.H - pad*2
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	return Rect{X: r.X + pad, Y: r.Y + pad, W: w, H: h}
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

// Context holds per-frame immediate-mode UI state and mouse consumption tracking.
type Context struct {
	ScreenW float32
	ScreenH float32
	Scale   float32
	Style   Style

	MouseX       float32
	MouseY       float32
	MouseDown    bool
	MousePressed bool
	RightPressed bool
	ShiftDown    bool

	// ConsumedMouse is true whenever the pointer hovers or clicks inside any UI widget drawn this frame.
	ConsumedMouse bool
}

// NewContext initializes a UI context with default styling.
func NewContext() *Context {
	return &Context{
		Scale: 1.0,
		Style: DefaultStyle(),
	}
}

// BeginFrame snapshots screen dimensions and logical mouse state before drawing UI widgets.
func (c *Context) BeginFrame(scale float32) {
	if scale < 0.75 {
		scale = 1.0
	}
	c.Scale = scale
	c.ScreenW = float32(rl.GetScreenWidth())
	c.ScreenH = float32(rl.GetScreenHeight())
	m := rl.GetMousePosition()
	c.MouseX = m.X
	c.MouseY = m.Y
	c.MouseDown = rl.IsMouseButtonDown(rl.MouseButtonLeft)
	c.MousePressed = rl.IsMouseButtonPressed(rl.MouseButtonLeft)
	c.RightPressed = rl.IsMouseButtonPressed(rl.MouseButtonRight)
	c.ShiftDown = rl.IsKeyDown(rl.KeyLeftShift) || rl.IsKeyDown(rl.KeyRightShift)
	c.ConsumedMouse = false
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

// Label draws crisp left-aligned text.
func (c *Context) Label(x, y float32, text string, size int32, col rl.Color) {
	rl.DrawText(text, int32(x), int32(y), c.FontSize(size), col)
}

// DrawMonoText draws text with a fixed per-character horizontal advance so numeric telemetry
// (FPS, ticks, coordinates) never jitters horizontally in raylib's proportional default font.
func DrawMonoText(text string, x, y, fontSize int32, col rl.Color) {
	cellW := int32(math.Round(float64(fontSize) * 0.62))
	if cellW < 6 {
		cellW = 6
	}
	cx := x
	for i := 0; i < len(text); i++ {
		ch := text[i : i+1]
		if ch != " " {
			gw := rl.MeasureText(ch, fontSize)
			off := (cellW - gw) / 2
			if off < 0 {
				off = 0
			}
			rl.DrawText(ch, cx+off, y, fontSize, col)
		}
		cx += cellW
	}
}

// CenteredLabel draws text centered horizontally and vertically inside r.
func (c *Context) CenteredLabel(r Rect, text string, size int32, col rl.Color) {
	fs := c.FontSize(size)
	tw := rl.MeasureText(text, fs)
	tx := int32(r.X + (r.W-float32(tw))*0.5)
	ty := int32(r.Y + (r.H-float32(fs))*0.5)
	rl.DrawText(text, tx, ty, fs, col)
}

// Button draws a clickable flat button and returns true when left-clicked.
func (c *Context) Button(r Rect, label string, active bool, accent rl.Color) bool {
	hover := r.Contains(c.MouseX, c.MouseY)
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
	c.CenteredLabel(r, label, 12, c.Style.TextPrimary)
	return hover && c.MousePressed
}

// Card draws an interactive unit/group card background with an accent bar; returns (leftClick, hovered).
func (c *Context) Card(r Rect, accent rl.Color, highlighted bool) (clicked bool, hovered bool) {
	hovered = r.Contains(c.MouseX, c.MouseY)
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
	c.CenteredLabel(r, text, 11, fg)
}

// UnitIcon draws a clean flat top-down tank silhouette inside r matching the unit's chassis class.
func (c *Context) UnitIcon(r Rect, typeKey string, accent rl.Color) {
	cx := r.X + r.W*0.5
	cy := r.Y + r.H*0.5
	sz := r.W
	if r.H < sz {
		sz = r.H
	}
	trackCol := rl.NewColor(48, 54, 62, 255)
	gunCol := rl.NewColor(215, 224, 232, 255)

	hullW := sz * 0.44
	hullH := sz * 0.56
	trackW := sz * 0.13
	turR := sz * 0.16
	twinGun := false

	switch typeKey {
	case "heavy_tank", "super_heavy_tank":
		hullW = sz * 0.56
		hullH = sz * 0.68
		trackW = sz * 0.16
		turR = sz * 0.21
		twinGun = true
	case "medium_tank", "artillery":
		hullW = sz * 0.48
		hullH = sz * 0.60
		trackW = sz * 0.14
		turR = sz * 0.18
	}

	// Left & right tracks
	rl.DrawRectangle(int32(cx-hullW*0.5-trackW*0.7), int32(cy-hullH*0.52), int32(trackW), int32(hullH*1.04), trackCol)
	rl.DrawRectangle(int32(cx+hullW*0.5-trackW*0.3), int32(cy-hullH*0.52), int32(trackW), int32(hullH*1.04), trackCol)
	// Hull body
	rl.DrawRectangle(int32(cx-hullW*0.5), int32(cy-hullH*0.5), int32(hullW), int32(hullH), accent)
	// Turret
	turCol := rl.NewColor(
		uint8(minInt32(255, int32(accent.R)+36)),
		uint8(minInt32(255, int32(accent.G)+36)),
		uint8(minInt32(255, int32(accent.B)+36)),
		255,
	)
	rl.DrawRectangle(int32(cx-turR), int32(cy-turR), int32(turR*2), int32(turR*2), turCol)
	// Gun barrel(s) pointing north
	gunLen := sz * 0.34
	if twinGun {
		rl.DrawRectangle(int32(cx-turR*0.48-1), int32(cy-turR-gunLen*0.75), 3, int32(gunLen), gunCol)
		rl.DrawRectangle(int32(cx+turR*0.48-1), int32(cy-turR-gunLen*0.75), 3, int32(gunLen), gunCol)
	} else {
		rl.DrawRectangle(int32(cx-1), int32(cy-turR-gunLen*0.75), 3, int32(gunLen), gunCol)
	}
}

func minInt32(a, b int32) int32 {
	if a < b {
		return a
	}
	return b
}
