package ui

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
)

// VBox is a zero-allocation immediate-mode vertical Rect-Cut layout container.
// Carve top rows with CutTop, pinned footers with CutBottom, and pass Remaining() to flexible bodies.
type VBox struct {
	ctx        *Context
	rem        Rect
	startY     float32
	maxUsedY   float32
	gap        float32 // already scaled px
	hasTopItem bool
}

// VBox creates a vertical layout container over r with logical vertical spacing gap.
func (c *Context) VBox(r Rect, gap float32) VBox {
	return VBox{
		ctx:      c,
		rem:      r,
		startY:   r.Y,
		maxUsedY: r.Y,
		gap:      c.S(gap),
	}
}

// Remaining returns the remaining unallocated rectangle (automatically respecting gap below
// any prior CutTop item so flexible bodies like ScrollBox never collide with headers or tabs).
func (v *VBox) Remaining() Rect {
	r := v.rem
	if v.hasTopItem && v.gap > 0 {
		r.Y += v.gap
		r.H -= v.gap
		if r.H < 0 {
			r.H = 0
		}
	}
	return r
}

// Width returns the current width in pixels.
func (v *VBox) Width() float32 { return v.rem.W }

// LogicalWidth returns the current width in unscaled 100%-baseline logical units.
func (v *VBox) LogicalWidth() float32 {
	if v.ctx == nil || v.ctx.Scale <= 0 {
		return v.rem.W
	}
	return v.rem.W / v.ctx.Scale
}

// UsedHeight returns the exact total vertical pixels consumed by top-down items (ideal for ScrollBox).
func (v *VBox) UsedHeight() float32 {
	if v.maxUsedY < v.startY {
		return 0
	}
	return v.maxUsedY - v.startY
}

// CutTop carves a full-width row of logical height h (scaled by ctx.Scale) from the top.
func (v *VBox) CutTop(h float32) Rect {
	return v.CutTopPx(v.ctx.S(h))
}

// CutTopPx carves a full-width row of exact pixel height hPx from the top.
func (v *VBox) CutTopPx(hPx float32) Rect {
	if v.hasTopItem && v.gap > 0 {
		v.rem.Y += v.gap
		v.rem.H -= v.gap
		if v.rem.H < 0 {
			v.rem.H = 0
		}
	}
	out := R(v.rem.X, v.rem.Y, v.rem.W, hPx)
	v.rem.Y += hPx
	v.rem.H -= hPx
	if v.rem.H < 0 {
		v.rem.H = 0
	}
	if endY := out.Y + out.H; endY > v.maxUsedY {
		v.maxUsedY = endY
	}
	v.hasTopItem = true
	return out
}

// CutBottom carves a pinned row of logical height h from the bottom (reserving gap above it).
func (v *VBox) CutBottom(h float32) Rect {
	return v.CutBottomPx(v.ctx.S(h))
}

// CutBottomPx carves a pinned row of exact pixel height hPx from the bottom.
func (v *VBox) CutBottomPx(hPx float32) Rect {
	out := R(v.rem.X, v.rem.Y+v.rem.H-hPx, v.rem.W, hPx)
	v.rem.H -= hPx + v.gap
	if v.rem.H < 0 {
		v.rem.H = 0
	}
	return out
}

// Space inserts extra vertical logical spacing below the previous top item.
func (v *VBox) Space(h float32) {
	px := v.ctx.S(h)
	v.rem.Y += px
	v.rem.H -= px
	if v.rem.H < 0 {
		v.rem.H = 0
	}
	if v.rem.Y > v.maxUsedY {
		v.maxUsedY = v.rem.Y
	}
	v.hasTopItem = false
}

// Divider draws a horizontal divider line and advances the top cursor cleanly.
func (v *VBox) Divider() {
	r := v.CutTop(5)
	if v.ctx.RectVisible(r) {
		y := int32(r.Y + r.H*0.5)
		rl.DrawLine(int32(r.X), y, int32(r.X+r.W), y, v.ctx.Style.PanelBorder)
	}
}

// HBox is a zero-allocation immediate-mode horizontal Rect-Cut container.
type HBox struct {
	ctx *Context
	rem Rect
	gap float32 // scaled px
}

// HBox creates a horizontal layout container over r with logical horizontal spacing gap.
func (c *Context) HBox(r Rect, gap float32) HBox {
	return HBox{
		ctx: c,
		rem: r,
		gap: c.S(gap),
	}
}

// Remaining returns the remaining horizontal rect between left and right cuts.
func (h *HBox) Remaining() Rect { return h.rem }

// CutLeft carves a logical-width slice from the left side.
func (h *HBox) CutLeft(w float32) Rect {
	return h.CutLeftPx(h.ctx.S(w))
}

// CutLeftPx carves an exact pixel-width slice from the left side.
func (h *HBox) CutLeftPx(wPx float32) Rect {
	out := R(h.rem.X, h.rem.Y, wPx, h.rem.H)
	adv := wPx + h.gap
	h.rem.X += adv
	h.rem.W -= adv
	if h.rem.W < 0 {
		h.rem.W = 0
	}
	return out
}

// CutRight carves a logical-width slice from the right side.
func (h *HBox) CutRight(w float32) Rect {
	return h.CutRightPx(h.ctx.S(w))
}

// CutRightPx carves an exact pixel-width slice from the right side.
func (h *HBox) CutRightPx(wPx float32) Rect {
	out := R(h.rem.X+h.rem.W-wPx, h.rem.Y, wPx, h.rem.H)
	h.rem.W -= wPx + h.gap
	if h.rem.W < 0 {
		h.rem.W = 0
	}
	return out
}

// SplitCols divides r horizontally into weighted columns separated by logical gap.
func (c *Context) SplitCols(r Rect, gap float32, weights ...float32) []Rect {
	n := len(weights)
	if n == 0 {
		return nil
	}
	g := c.S(gap)
	totalW := float32(0)
	for _, w := range weights {
		if w > 0 {
			totalW += w
		}
	}
	if totalW <= 0 {
		totalW = float32(n)
	}
	avail := r.W - g*float32(n-1)
	if avail < 0 {
		avail = 0
	}
	out := make([]Rect, n)
	x := r.X
	for i, w := range weights {
		if w <= 0 {
			w = 1
		}
		cw := avail * (w / totalW)
		if i == n-1 {
			cw = r.X + r.W - x
			if cw < 0 {
				cw = 0
			}
		}
		out[i] = R(x, r.Y, cw, r.H)
		x += cw + g
	}
	return out
}

// EqualCols divides r horizontally into n equal columns separated by logical gap.
func (c *Context) EqualCols(r Rect, n int, gap float32) []Rect {
	if n <= 0 {
		return nil
	}
	weights := make([]float32, n)
	for i := range weights {
		weights[i] = 1
	}
	return c.SplitCols(r, gap, weights...)
}

// Grid yields uniform N-column cell rectangles flowing left-to-right, top-to-bottom.
type Grid struct {
	originX float32
	originY float32
	cols    int
	cellW   float32
	cellH   float32
	gapX    float32
	gapY    float32
	count   int
}

// Grid constructs a uniform column grid spanning r.W with logical cellH, gapX, gapY.
func (c *Context) Grid(r Rect, cols int, cellH, gapX, gapY float32) Grid {
	if cols < 1 {
		cols = 1
	}
	gx := c.S(gapX)
	gy := c.S(gapY)
	cw := (r.W - gx*float32(cols-1)) / float32(cols)
	if cw < 0 {
		cw = 0
	}
	return Grid{
		originX: r.X,
		originY: r.Y,
		cols:    cols,
		cellW:   cw,
		cellH:   c.S(cellH),
		gapX:    gx,
		gapY:    gy,
	}
}

// Next returns the next cell rectangle in row-major order.
func (g *Grid) Next() Rect {
	r := g.Cell(g.count)
	g.count++
	return r
}

// Cell returns the rectangle of cell idx without advancing the internal counter.
func (g *Grid) Cell(idx int) Rect {
	col := idx % g.cols
	row := idx / g.cols
	return R(
		g.originX+float32(col)*(g.cellW+g.gapX),
		g.originY+float32(row)*(g.cellH+g.gapY),
		g.cellW,
		g.cellH,
	)
}

// UsedHeight returns the exact pixel height spanned by all cells yielded so far.
func (g *Grid) UsedHeight() float32 {
	if g.count == 0 {
		return 0
	}
	rows := (g.count + g.cols - 1) / g.cols
	return float32(rows)*g.cellH + float32(rows-1)*g.gapY
}

// Toolbar manages a full-width responsive HUD top bar that automatically wraps secondary controls
// onto Row 2 when ScreenW/Scale < wrapBelowLogicalW (e.g. 200% UI scale in 1280x720).
type Toolbar struct {
	ctx    *Context
	twoRow bool
	barR   Rect
	row1   HBox
	row2   HBox
}

// ToolbarHeight computes the exact pixel height of a Toolbar for screenW and scale.
func ToolbarHeight(screenW, scale, row1LogicalH, row2LogicalH, wrapBelowLogicalW float32) float32 {
	if scale < 0.75 {
		scale = 1.0
	}
	if screenW/scale < wrapBelowLogicalW {
		return float32(math.Round(float64((row1LogicalH + row2LogicalH) * scale)))
	}
	return float32(math.Round(float64(row1LogicalH * scale)))
}

// BeginToolbar draws the full-width top bar panel (plus row divider when wrapped) and returns a
// Toolbar layout cursor with Row1Left/Row1Right and CtrlLeft/CtrlRight helpers.
func (c *Context) BeginToolbar(row1H, row2H, pad, gap, wrapBelowLogicalW float32) Toolbar {
	twoRow := c.ScreenW/c.Scale < wrapBelowLogicalW
	totalH := ToolbarHeight(c.ScreenW, c.Scale, row1H, row2H, wrapBelowLogicalW)
	barR := R(0, 0, c.ScreenW, totalH)
	c.Panel(barR)

	r1Px := c.S(row1H)
	padPx := c.S(pad)
	row1R := R(padPx, c.S(4), c.ScreenW-padPx*2, r1Px-c.S(8))
	var row2R Rect
	if twoRow {
		rl.DrawLine(0, int32(r1Px), int32(c.ScreenW), int32(r1Px), rl.NewColor(48, 60, 76, 175))
		r2Px := totalH - r1Px
		row2R = R(padPx, r1Px+c.S(3), c.ScreenW-padPx*2, r2Px-c.S(6))
	}
	return Toolbar{
		ctx:    c,
		twoRow: twoRow,
		barR:   barR,
		row1:   c.HBox(row1R, gap),
		row2:   c.HBox(row2R, gap),
	}
}

func (tb *Toolbar) TwoRow() bool         { return tb.twoRow }
func (tb *Toolbar) TotalHeight() float32 { return tb.barR.H }
func (tb *Toolbar) Row1Left(w float32) Rect {
	return tb.row1.CutLeft(w)
}
func (tb *Toolbar) Row1LeftPx(wPx float32) Rect {
	return tb.row1.CutLeftPx(wPx)
}
func (tb *Toolbar) Row1Right(w float32) Rect {
	return tb.row1.CutRight(w)
}
func (tb *Toolbar) Row1Divider() {
	r := tb.row1.CutLeft(2)
	rl.DrawLine(int32(r.X), int32(tb.barR.Y+5), int32(r.X), int32(tb.barR.Y+tb.ctx.S(34)-5), tb.ctx.Style.PanelBorder)
}

// CtrlLeft carves a control slot on Row 1 when wide, or on Row 2 when wrapped.
func (tb *Toolbar) CtrlLeft(w float32) Rect {
	if tb.twoRow {
		return tb.row2.CutLeft(w)
	}
	return tb.row1.CutLeft(w)
}

// CtrlRight carves a right-aligned control slot on Row 1 when wide, or on Row 2 when wrapped.
func (tb *Toolbar) CtrlRight(w float32) Rect {
	if tb.twoRow {
		return tb.row2.CutRight(w)
	}
	return tb.row1.CutRight(w)
}
