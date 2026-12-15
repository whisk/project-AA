package ui

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
)

// AnchorCorner selects a screen edge/corner anchor for DockRect.
type AnchorCorner int

const (
	AnchorTopLeft AnchorCorner = iota
	AnchorTopCenter
	AnchorTopRight
	AnchorBottomLeft
	AnchorBottomCenter
	AnchorBottomRight
)

// Backdrop draws a full-screen translucent dark scrim and marks the mouse as consumed so
// world picking and background HUD widgets stay isolated behind active screens/modals.
func (c *Context) Backdrop(alpha uint8) {
	rl.DrawRectangle(0, 0, int32(c.ScreenW), int32(c.ScreenH), rl.NewColor(6, 9, 14, alpha))
	c.ConsumedMouse = true
}

// ModalRect computes a centered logical-scaled rectangle clamped strictly within screen margins.
// prefW, prefH, and margin are unscaled logical pixels (automatically scaled via c.S).
func (c *Context) ModalRect(prefW, prefH, margin float32) Rect {
	m := c.S(margin)
	w := c.S(prefW)
	h := c.S(prefH)
	if maxW := c.ScreenW - m*2; maxW > 0 && w > maxW {
		w = maxW
	}
	if maxH := c.ScreenH - m*2; maxH > 0 && h > maxH {
		h = maxH
	}
	x := float32(math.Round(float64((c.ScreenW - w) * 0.5)))
	y := float32(math.Round(float64((c.ScreenH - h) * 0.5)))
	if x < m {
		x = m
	}
	if y < m {
		y = m
	}
	return R(x, y, w, h)
}

// ModalPanel draws a centered, viewport-clamped Panel and returns both the outer panel rect
// and its padded inner content rect.
func (c *Context) ModalPanel(prefW, prefH, margin, pad float32) (panel, inner Rect) {
	panel = c.ModalRect(prefW, prefH, margin)
	c.Panel(panel)
	return panel, panel.Inset(c.S(pad))
}

// DockRect computes a screen-anchored HUD rect using already-scaled pixel dimensions w and h
// (for content-measured cards), respecting topOffset and standard edge padding padX/padY (logical).
func (c *Context) DockRect(anchor AnchorCorner, wPx, hPx, padX, padY, topOffset float32) Rect {
	px := c.S(padX)
	py := c.S(padY)
	var x, y float32
	switch anchor {
	case AnchorTopLeft:
		x = px
		y = topOffset + py
	case AnchorTopCenter:
		x = float32(math.Round(float64((c.ScreenW - wPx) * 0.5)))
		y = topOffset + py
	case AnchorTopRight:
		x = c.ScreenW - wPx - px
		y = topOffset + py
	case AnchorBottomLeft:
		x = px
		y = c.ScreenH - hPx - py
	case AnchorBottomCenter:
		x = float32(math.Round(float64((c.ScreenW - wPx) * 0.5)))
		y = c.ScreenH - hPx - py
	case AnchorBottomRight:
		x = c.ScreenW - wPx - px
		y = c.ScreenH - hPx - py
	}
	return ClampRect(R(x, y, wPx, hPx), c.S(8), topOffset+c.S(6), c.ScreenW-c.S(8), c.ScreenH-c.S(8))
}

// PopupNear positions a contextual popup of pixel size (wPx, hPx) next to target (trying right,
// then left, then below, then above), avoiding topOffset and any avoidRects (e.g. minimap),
// and clamping strictly inside the viewport.
func (c *Context) PopupNear(target Rect, wPx, hPx, topOffset float32, avoidRects ...Rect) Rect {
	return ComputeTooltipRect(target, wPx, hPx, c.ScreenW, c.ScreenH, topOffset, c.S(10), avoidRects...)
}
