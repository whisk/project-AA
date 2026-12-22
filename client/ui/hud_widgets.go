package ui

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
)

// MeasureVStack computes the exact unscaled logical height for a VBox-laid panel with top/bottom
// padding padY, inter-item spacing gap, and the given logical row heights (zero heights ignored).
func MeasureVStack(padY, gap float32, rowHeights ...float32) float32 {
	total := padY * 2
	count := 0
	for _, h := range rowHeights {
		if h <= 0 {
			continue
		}
		if count > 0 {
			total += gap
		}
		total += h
		count++
	}
	return total
}

// MeasurePill computes the scaled pixel width needed for a PillButton with label at logical fontSize.
func (c *Context) MeasurePill(label string, fontSize int32) float32 {
	fs := c.FontSize(fontSize)
	return MeasureTextBold(label, fs).X + c.S(16)
}

// PillButton draws a compact left-accented interactive pill button and returns true on left-click.
func (c *Context) PillButton(r Rect, label string, fontSize int32, accent rl.Color) bool {
	if !c.RectVisible(r) {
		return false
	}
	hover := c.PointInClip(c.MouseX, c.MouseY) && r.Contains(c.MouseX, c.MouseY)
	if hover {
		c.ConsumedMouse = true
	}
	bg := rl.NewColor(
		uint8(14+int(accent.R)/7),
		uint8(18+int(accent.G)/7),
		uint8(24+int(accent.B)/7),
		236,
	)
	border := rl.NewColor(accent.R, accent.G, accent.B, 210)
	fg := accent
	if hover {
		bg = rl.NewColor(
			uint8(24+int(accent.R)/4),
			uint8(30+int(accent.G)/4),
			uint8(38+int(accent.B)/4),
			248,
		)
		border = accent
		fg = rl.RayWhite
	}
	rl.DrawRectangle(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), bg)
	rl.DrawRectangle(int32(r.X), int32(r.Y), 2, int32(r.H), accent)
	rl.DrawRectangleLines(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), border)
	c.CenteredBoldLabel(r, label, fontSize, fg)
	return hover && c.MousePressed
}

// ToastItem draws a clickable, fading alert toast card with a left accent rail inside r.
func (c *Context) ToastItem(r Rect, text string, accent rl.Color, alphaFrac float32) (clicked, hovered bool) {
	if alphaFrac <= 0 {
		return false, false
	}
	if alphaFrac > 1 {
		alphaFrac = 1
	}
	alpha := uint8(math.Round(228 * float64(alphaFrac)))
	if alpha < 12 {
		return false, false
	}
	hovered = c.PointInClip(c.MouseX, c.MouseY) && r.Contains(c.MouseX, c.MouseY)
	if hovered {
		c.ConsumedMouse = true
		alpha = 246
	}
	bg := rl.NewColor(c.Style.ToastBg.R, c.Style.ToastBg.G, c.Style.ToastBg.B, alpha)
	if hovered {
		bg = rl.NewColor(26, 38, 52, alpha)
	}
	barCol := rl.NewColor(accent.R, accent.G, accent.B, alpha)
	border := rl.NewColor(accent.R, accent.G, accent.B, uint8(math.Round(float64(alpha)*0.75)))
	rl.DrawRectangle(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), bg)
	rl.DrawRectangle(int32(r.X), int32(r.Y), int32(c.S(4)), int32(r.H), barCol)
	rl.DrawRectangleLines(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), border)

	txtCol := rl.NewColor(238, 244, 252, alpha)
	txtR := R(r.X+c.S(10), r.Y, r.W-c.S(14), r.H)
	c.PushScissor(txtR)
	fs := c.FontSize(12)
	lh := MeasureTextBold(text, fs).Y
	DrawTextBold(text, txtR.X, txtR.Y+(txtR.H-lh)*0.5, fs, txtCol)
	c.PopScissor()
	return hovered && c.MousePressed, hovered
}

// BannerSpec declaratively configures a docked top/bottom HUD banner (e.g. Domination countdown
// or Opening Pause prompt).
type BannerSpec struct {
	Width         float32 // logical width
	Height        float32 // logical height
	PadY          float32 // logical vertical margin from topOffset
	Text          string
	TextSize      int32 // defaults to 14
	Bold          bool
	Centered      bool
	Accent        rl.Color
	AccentRails   AccentSide // defaults to AccentLeft
	BorderWidth   float32    // optional thick/pulsing border width (<=1 draws 1px line)
	BorderColor   rl.Color   // defaults to PanelBorder
	ShowProgress  bool
	ProgressFrac  float32
	ActionLabel   string // optional right-aligned CTA button
	ActionWidth   float32
	ActionPrimary bool
}

// Banner renders a docked HUD banner and returns true when its optional action button is clicked.
func (c *Context) Banner(anchor AnchorCorner, topOffset float32, spec BannerSpec) bool {
	padY := spec.PadY
	if padY <= 0 {
		padY = 8
	}
	panel := c.DockRect(anchor, c.S(spec.Width), c.S(spec.Height), 0, padY, topOffset)
	if panel.Contains(c.MouseX, c.MouseY) {
		c.ConsumedMouse = true
	}
	rl.DrawRectangle(int32(panel.X), int32(panel.Y), int32(panel.W), int32(panel.H), rl.NewColor(10, 14, 20, 236))
	c.AccentStrip(panel, spec.AccentRails, 4, spec.Accent)
	borderCol := spec.BorderColor
	if borderCol.A == 0 {
		borderCol = c.Style.PanelBorder
	}
	if spec.BorderWidth > 1.05 {
		rl.DrawRectangleLinesEx(rl.NewRectangle(panel.X, panel.Y, panel.W, panel.H), spec.BorderWidth, borderCol)
	} else {
		rl.DrawRectangleLines(int32(panel.X), int32(panel.Y), int32(panel.W), int32(panel.H), borderCol)
	}

	txtSz := spec.TextSize
	if txtSz <= 0 {
		txtSz = 14
	}
	if spec.ActionLabel != "" {
		hb := c.HBox(panel.InsetXY(c.S(12), c.S(5)), 10)
		aw := spec.ActionWidth
		if aw <= 0 {
			aw = 132
		}
		btnR := hb.CutRight(aw)
		lblR := hb.Remaining()
		fs := c.FontSize(txtSz)
		lh := MeasureText(spec.Text, fs).Y
		if spec.Bold {
			DrawTextBold(spec.Text, lblR.X+c.S(2), lblR.Y+(lblR.H-lh)*0.5, fs, c.Style.TextPrimary)
		} else {
			DrawText(spec.Text, lblR.X+c.S(2), lblR.Y+(lblR.H-lh)*0.5, fs, c.Style.TextPrimary)
		}
		return c.Button(btnR, spec.ActionLabel, spec.ActionPrimary, spec.Accent)
	}

	col := c.VBox(panel.InsetXY(c.S(12), c.S(4)), 3)
	textH := spec.Height - 8
	if spec.ShowProgress {
		textH = spec.Height - 16
	}
	tr := col.CutTop(textH)
	if spec.Centered {
		if spec.Bold {
			c.CenteredBoldLabel(tr, spec.Text, txtSz, rl.RayWhite)
		} else {
			c.CenteredLabel(tr, spec.Text, txtSz, c.Style.TextPrimary)
		}
	} else {
		if spec.Bold {
			c.BoldLabel(tr.X, tr.Y, spec.Text, txtSz, rl.RayWhite)
		} else {
			c.Label(tr.X, tr.Y, spec.Text, txtSz, c.Style.TextPrimary)
		}
	}
	if spec.ShowProgress {
		barR := col.CutTop(5)
		c.ProgressBarBordered(barR, spec.ProgressFrac, spec.Accent, c.Style.Divider)
	}
	return false
}

// UnitTileSpec describes one icon + 2-line card inside a factory production grid.
type UnitTileSpec struct {
	TypeKey     string
	Title       string
	Subtitle    string
	Accent      rl.Color
	TitleColor  rl.Color
	SubColor    rl.Color
	Highlighted bool
}

// UnitTile renders a standard interactive unit card using internal HBox/VBox layout (zero hardcoded
// icon/text coordinates) and returns (clicked, hovered).
func (c *Context) UnitTile(r Rect, spec UnitTileSpec) (clicked, hovered bool) {
	clicked, hovered = c.Card(r, spec.Accent, spec.Highlighted)
	if !c.RectVisible(r) {
		return clicked, hovered
	}
	hb := c.HBox(r.InsetXY(c.S(5), c.S(7)), 5)
	iconR := hb.CutLeft(32)
	c.UnitIcon(R(iconR.X, iconR.Y+(iconR.H-c.S(32))*0.5, c.S(32), c.S(32)), spec.TypeKey, spec.Accent)

	tb := c.VBox(hb.Remaining(), 2)
	tCol := spec.TitleColor
	if tCol.A == 0 {
		tCol = c.Style.TextPrimary
	}
	sCol := spec.SubColor
	if sCol.A == 0 {
		sCol = c.Style.TextMuted
	}
	r1 := tb.CutTop(16)
	r2 := tb.CutTop(14)
	c.PushScissor(r1)
	c.Label(r1.X, r1.Y, spec.Title, 12, tCol)
	c.PopScissor()
	c.PushScissor(r2)
	c.Label(r2.X, r2.Y, spec.Subtitle, 11, sCol)
	c.PopScissor()
	return clicked, hovered
}

// QueueSlot draws one interactive factory production queue slot with hover-to-cancel styling and
// an optional bottom progress strip (when progress > 0). Returns (clickedOrRightClicked, hovered).
func (c *Context) QueueSlot(r Rect, label string, progress float32, filled bool) (triggered, hovered bool) {
	if !c.RectVisible(r) {
		return false, false
	}
	hovered = c.PointInClip(c.MouseX, c.MouseY) && r.Contains(c.MouseX, c.MouseY)
	if hovered {
		c.ConsumedMouse = true
	}
	bg := c.Style.BarBg
	border := c.Style.PanelBorder
	if filled {
		bg = c.Style.CardBg
		if hovered {
			bg = rl.NewColor(72, 32, 34, 240)
			border = c.Style.Danger
		}
	}
	c.Box(r, bg, border)
	if filled {
		c.CenteredLabel(R(r.X, r.Y, r.W, r.H-c.S(6)), label, 11, c.Style.TextPrimary)
		if progress > 0 {
			c.ProgressBar(R(r.X+2, r.Y+r.H-5, r.W-4, 3), progress, rl.NewColor(244, 248, 255, 245))
		}
		if hovered && (c.MousePressed || c.RightPressed) {
			triggered = true
		}
	}
	return triggered, hovered
}

// MonoSegment is one colored tabular text run inside a MonoPanel row.
type MonoSegment struct {
	Text  string
	Color rl.Color
	Size  int32 // defaults to 13
}

// MeasureMonoPanel computes the exact pixel dimensions for a MonoPanel given rows and divider index.
func (c *Context) MeasureMonoPanel(rows [][]MonoSegment, dividerAfterRow int) (wPx, hPx float32) {
	padX := c.S(10)
	padY := c.S(7)
	segGap := c.S(8)
	var maxW float32
	totalH := padY * 2
	for rIdx, row := range rows {
		var rowW float32
		rowH := c.S(19)
		for sIdx, seg := range row {
			if seg.Text == "" {
				continue
			}
			sz := seg.Size
			if sz <= 0 {
				sz = 13
			}
			if sz <= 12 {
				rowH = c.S(17)
			}
			if sIdx > 0 {
				rowW += segGap
			}
			rowW += c.MeasureMonoWidth(seg.Text, sz)
		}
		if rowW > maxW {
			maxW = rowW
		}
		totalH += rowH
		if dividerAfterRow >= 0 && rIdx == dividerAfterRow {
			totalH += c.S(7)
		}
	}
	wPx = maxW + padX*2
	if maxScr := c.ScreenW - c.S(20); maxScr > 0 && wPx > maxScr {
		wPx = maxScr
	}
	return float32(math.Round(float64(wPx))), float32(math.Round(float64(totalH)))
}

// MonoPanel draws an auto-measured, UI-scale-aware tabular readout panel docked at anchor
// (used by F5 Telemetry), clamping cleanly to viewport bounds with zero hardcoded coordinates.
func (c *Context) MonoPanel(anchor AnchorCorner, topOffset float32, rows [][]MonoSegment, dividerAfterRow int) Rect {
	if len(rows) == 0 {
		return Rect{}
	}
	wPx, hPx := c.MeasureMonoPanel(rows, dividerAfterRow)
	panel := c.DockRect(anchor, wPx, hPx, 10, 6, topOffset)
	c.Box(panel, rl.NewColor(12, 16, 22, 206), c.Style.PanelBorder)

	padX := c.S(10)
	padY := c.S(7)
	segGap := c.S(8)
	curY := panel.Y + padY
	innerW := panel.W - padX*2
	c.PushScissor(panel.InsetXY(padX-2, 2))
	for rIdx, row := range rows {
		rowH := c.S(19)
		for _, seg := range row {
			if seg.Size > 0 && seg.Size <= 12 {
				rowH = c.S(17)
			}
		}
		curX := panel.X + padX
		for sIdx, seg := range row {
			if seg.Text == "" {
				continue
			}
			sz := seg.Size
			if sz <= 0 {
				sz = 13
			}
			col := seg.Color
			if col.A == 0 {
				col = c.Style.TextPrimary
			}
			if sIdx > 0 {
				curX += segGap
			}
			sw := c.MeasureMonoWidth(seg.Text, sz)
			c.MonoLabel(R(curX, curY, sw, rowH), seg.Text, sz, col)
			curX += sw
		}
		curY += rowH
		if dividerAfterRow >= 0 && rIdx == dividerAfterRow {
			c.DividerLine(panel.X+padX, panel.X+padX+innerW, curY+c.S(3), c.Style.Divider)
			curY += c.S(7)
		}
	}
	c.PopScissor()
	return panel
}

// TextPanel renders a compact auto-measured docked panel with a bold header and body lines
// (used by AI Debug HUD summaries).
func (c *Context) TextPanel(anchor AnchorCorner, topOffset float32, title string, titleCol rl.Color, lines []string) Rect {
	padX := c.S(10)
	padY := c.S(7)
	rowH := c.S(17)
	fs := c.FontSize(12)
	maxW := MeasureTextBold(title, fs).X
	for _, s := range lines {
		if w := MeasureTextBold(s, fs).X; w > maxW {
			maxW = w
		}
	}
	wPx := maxW + padX*2
	if minW := c.S(210); wPx < minW {
		wPx = minW
	}
	if maxScr := c.ScreenW - c.S(24); maxScr > 0 && wPx > maxScr {
		wPx = maxScr
	}
	hPx := padY*2 + float32(1+len(lines))*rowH
	panel := c.DockRect(anchor, wPx, hPx, 10, 8, topOffset)
	c.Panel(panel)

	col := c.VBox(panel.InsetXY(padX, padY), 1)
	tr := col.CutTopPx(rowH)
	c.PushScissor(tr)
	c.BoldLabel(tr.X, tr.Y, title, 12, titleCol)
	c.PopScissor()
	for _, s := range lines {
		lr := col.CutTopPx(rowH)
		c.PushScissor(lr)
		c.BoldLabel(lr.X, lr.Y, s, 12, c.Style.TextPrimary)
		c.PopScissor()
	}
	return panel
}

// IconTag renders a compact bordered icon + bold label card centered horizontally at (centerX, topY)
// (used on model contact sheets and visual diagnostics).
func (c *Context) IconTag(centerX, topY float32, iconKey, text string, accent rl.Color) Rect {
	fs := c.FontSize(12)
	sz := MeasureTextBold(text, fs)
	iconSz := c.S(18)
	padX := c.S(5)
	gap := c.S(5)
	bw := padX*2 + iconSz + gap + sz.X
	bh := c.S(22)
	card := R(centerX-bw*0.5, topY, bw, bh)
	c.Box(card, rl.NewColor(12, 16, 22, 218), c.Style.PanelBorder)
	c.UnitIcon(R(card.X+padX, card.Y+(bh-iconSz)*0.5, iconSz, iconSz), iconKey, accent)
	DrawTextBold(text, card.X+padX+iconSz+gap, card.Y+(bh-sz.Y)*0.5, fs, rl.RayWhite)
	return card
}
