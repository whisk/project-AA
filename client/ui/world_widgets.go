package ui

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
)

// WorldBarStack manages a vertical stack of crisp 1px-bordered micro progress bars anchored in
// screen space over a 3D world-projected entity (unit HP, reload, deploy, rebuild, sinking, flag, bridge).
type WorldBarStack struct {
	centerX float32
	leftX   float32
	width   float32
	topY    float32
	nextY   float32
}

// NewWorldBarStack creates a WorldBarStack centered horizontally at centerX, starting at topY with widthPx.
func NewWorldBarStack(centerX, topY, widthPx float32) WorldBarStack {
	bx := float32(math.Round(float64(centerX - widthPx*0.5)))
	by := float32(math.Round(float64(topY)))
	return WorldBarStack{
		centerX: centerX,
		leftX:   bx,
		width:   widthPx,
		topY:    by,
		nextY:   by,
	}
}

// AddBar draws a 1px-framed progress bar of heightPx filled to frac [0..1] and advances NextY.
func (s *WorldBarStack) AddBar(heightPx, frac float32, fillCol rl.Color) {
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	bx := int32(s.leftX)
	by := int32(s.nextY)
	bw := int32(math.Round(float64(s.width)))
	bh := int32(math.Round(float64(heightPx)))
	if bh < 1 {
		bh = 1
	}
	rl.DrawRectangle(bx-1, by-1, bw+2, bh+2, rl.NewColor(6, 8, 12, 232))
	if fw := int32(float32(bw) * frac); fw > 0 {
		rl.DrawRectangle(bx, by, fw, bh, fillCol)
	}
	s.nextY += float32(bh + 2)
}

// AddEmptyBar draws a 1px-framed empty bar background (e.g. 0% collapsed shell) and advances NextY.
func (s *WorldBarStack) AddEmptyBar(heightPx float32) {
	s.AddBar(heightPx, 0, rl.Blank)
}

// NextY returns the next vertical Y pixel below the last drawn bar.
func (s *WorldBarStack) NextY() float32 { return s.nextY }

// TopY returns the initial top Y pixel of the bar stack.
func (s *WorldBarStack) TopY() float32 { return s.topY }

// RightX returns the right edge X pixel of the bar stack (useful for inline pips like COV/STL).
func (s *WorldBarStack) RightX() float32 { return s.leftX + s.width }

// CenterX returns the horizontal center X pixel of the bar stack.
func (s *WorldBarStack) CenterX() float32 { return s.centerX }

// WorldPill draws a compact bordered bold badge centered horizontally at centerX with top edge topY
// (used for world-projected status pills: OFFLINE, REBUILD %, M:SS build timers, CONTESTED, placement tips).
func WorldPill(centerX, topY float32, text string, fontSize int32, borderCol, textCol rl.Color, minW, minH float32) Rect {
	sz := MeasureTextBold(text, fontSize)
	pw := float32(math.Ceil(float64(sz.X))) + 10
	if pw < minW {
		pw = minW
	}
	ph := float32(math.Ceil(float64(sz.Y))) + 2
	if ph < minH {
		ph = minH
	}
	px := float32(math.Round(float64(centerX - pw*0.5)))
	py := float32(math.Round(float64(topY)))
	return drawWorldPillBox(R(px, py, pw, ph), text, sz, fontSize, borderCol, textCol)
}

// WorldPillAt draws a compact bordered bold badge anchored at explicit top-left (x, y)
// (used for control-group badges [1] anchored to the bottom-left corner of a unit rect).
func WorldPillAt(x, y float32, text string, fontSize int32, borderCol, textCol rl.Color, minW, minH float32) Rect {
	sz := MeasureTextBold(text, fontSize)
	pw := float32(math.Ceil(float64(sz.X))) + 8
	if pw < minW {
		pw = minW
	}
	ph := float32(math.Ceil(float64(sz.Y))) + 2
	if ph < minH {
		ph = minH
	}
	return drawWorldPillBox(R(float32(math.Round(float64(x))), float32(math.Round(float64(y))), pw, ph), text, sz, fontSize, borderCol, textCol)
}

// WorldPillAbove draws a WorldPill positioned directly above anchorY (with bottom edge at anchorY).
func WorldPillAbove(centerX, anchorY float32, text string, fontSize int32, borderCol, textCol rl.Color, minW, minH float32) Rect {
	sz := MeasureTextBold(text, fontSize)
	ph := float32(math.Ceil(float64(sz.Y))) + 2
	if ph < minH {
		ph = minH
	}
	return WorldPill(centerX, anchorY-ph, text, fontSize, borderCol, textCol, minW, minH)
}

func drawWorldPillBox(r Rect, text string, sz rl.Vector2, fontSize int32, borderCol, textCol rl.Color) Rect {
	rl.DrawRectangle(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), rl.NewColor(10, 15, 22, 228))
	rl.DrawRectangleLines(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), borderCol)
	tx := r.X + (r.W-sz.X)*0.5
	ty := r.Y + (r.H-sz.Y)*0.5
	DrawTextBold(text, tx, ty, fontSize, textCol)
	return r
}

// WorldPip draws a tiny crisp inline status indicator next to a world bar (e.g. COV / STL).
func WorldPip(x, y float32, text string, fontSize int32, col rl.Color) {
	DrawTextBold(text, x, y, fontSize, col)
}
