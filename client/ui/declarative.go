package ui

import (
	"fmt"
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
)

// ActionSpec declaratively describes a button in an ActionStack or ActionRow.
type ActionSpec struct {
	Label    string
	Primary  bool
	Accent   rl.Color
	Hidden   bool
	Disabled bool
	Tooltip  *TooltipSpec // optional; Anchor is filled automatically
	OnClick  func()
}

// ActionStack renders a vertical stack of full-width buttons from specs (skipping Hidden entries).
func (v *VBox) ActionStack(btnH float32, specs ...ActionSpec) {
	for i := range specs {
		sp := &specs[i]
		if sp.Hidden {
			continue
		}
		r := v.CutTop(btnH)
		acc := sp.Accent
		if acc.A == 0 {
			acc = v.ctx.Style.Accent
		}
		active := sp.Primary && !sp.Disabled
		if v.ctx.Button(r, sp.Label, active, acc) && !sp.Disabled && sp.OnClick != nil {
			sp.OnClick()
		}
		if sp.Tooltip != nil && v.ctx.PointInClip(v.ctx.MouseX, v.ctx.MouseY) && r.Contains(v.ctx.MouseX, v.ctx.MouseY) {
			tip := *sp.Tooltip
			tip.Anchor = r
			if tip.Accent.A == 0 {
				tip.Accent = acc
			}
			v.ctx.RegisterHoverTooltip(tip)
		}
	}
}

// ActionRow renders visible buttons from specs horizontally with equal widths inside r.
func (c *Context) ActionRow(r Rect, gap float32, specs ...ActionSpec) {
	visible := make([]*ActionSpec, 0, len(specs))
	for i := range specs {
		if !specs[i].Hidden {
			visible = append(visible, &specs[i])
		}
	}
	if len(visible) == 0 {
		return
	}
	cols := c.EqualCols(r, len(visible), gap)
	for i, sp := range visible {
		acc := sp.Accent
		if acc.A == 0 {
			acc = c.Style.Accent
		}
		active := sp.Primary && !sp.Disabled
		if c.Button(cols[i], sp.Label, active, acc) && !sp.Disabled && sp.OnClick != nil {
			sp.OnClick()
		}
		if sp.Tooltip != nil && c.PointInClip(c.MouseX, c.MouseY) && cols[i].Contains(c.MouseX, c.MouseY) {
			tip := *sp.Tooltip
			tip.Anchor = cols[i]
			if tip.Accent.A == 0 {
				tip.Accent = acc
			}
			c.RegisterHoverTooltip(tip)
		}
	}
}

// FormRow renders a responsive labeled row inside v: places label to the left of the control
// when wide, or automatically stacks label above the full-width control when narrow (e.g. 200% scale).
// Returns the control rectangle for optional tooltip registration.
func (v *VBox) FormRow(label string, ctrlH float32, drawCtrl func(r Rect)) Rect {
	stacked := v.LogicalWidth() < v.ctx.Theme.FormStackThreshold
	if stacked {
		lr := v.CutTop(15)
		if v.ctx.RectVisible(lr) {
			v.ctx.Label(lr.X, lr.Y, label, v.ctx.Theme.FontSm, v.ctx.Style.TextMuted)
		}
		cr := v.CutTop(ctrlH)
		if drawCtrl != nil {
			drawCtrl(cr)
		}
		return cr
	}
	rowR := v.CutTop(ctrlH)
	hb := v.ctx.HBox(rowR, 4)
	lr := hb.CutLeft(v.ctx.Theme.FormLabelW)
	if v.ctx.RectVisible(lr) {
		fs := v.ctx.FontSize(v.ctx.Theme.FontMd)
		lh := MeasureText(label, fs).Y
		DrawText(label, lr.X, lr.Y+(lr.H-lh)*0.5, fs, v.ctx.Style.TextMuted)
	}
	cr := hb.Remaining()
	if drawCtrl != nil {
		drawCtrl(cr)
	}
	return cr
}

// FormRowTip is FormRow with an optional delayed hover tooltip bound to the control rectangle.
func (v *VBox) FormRowTip(label string, ctrlH float32, tip TooltipSpec, drawCtrl func(r Rect)) Rect {
	cr := v.FormRow(label, ctrlH, drawCtrl)
	if tip.ID != "" && v.ctx.PointInClip(v.ctx.MouseX, v.ctx.MouseY) && cr.Contains(v.ctx.MouseX, v.ctx.MouseY) {
		tip.Anchor = cr
		v.ctx.RegisterHoverTooltip(tip)
	}
	return cr
}

// SliderSpec declaratively binds a continuous float64 pointer to a Slider inside a VBox.
type SliderSpec struct {
	ID      string
	Label   string
	Value   *float64
	Min     float64
	Max     float64
	Step    float64
	Format  string // defaults to "%.2f"
	RowH    float32
	Scale   float64 // optional display multiplier (0 = 1.0, e.g. 100 for 0..1 -> 0..100%)
	Tooltip *TooltipSpec
}

// Sliders renders a list of continuous sliders inside v, updating their bound pointers in place.
func (v *VBox) Sliders(accent rl.Color, specs ...SliderSpec) (anyChanged, anyReleased bool) {
	for i := range specs {
		sp := &specs[i]
		if sp.Value == nil {
			continue
		}
		rh := sp.RowH
		if rh <= 0 {
			rh = 36
		}
		r := v.CutTop(rh)
		scale := sp.Scale
		if scale == 0 {
			scale = 1.0
		}
		dispVal := (*sp.Value) * scale
		nv, ch, rel := v.ctx.Slider(sp.ID, r, sp.Label, dispVal, sp.Min, sp.Max, sp.Step, sp.Format, accent)
		if ch {
			*sp.Value = nv / scale
			anyChanged = true
		}
		if rel {
			*sp.Value = nv / scale
			anyReleased = true
		}
		if sp.Tooltip != nil && v.ctx.PointInClip(v.ctx.MouseX, v.ctx.MouseY) && r.Contains(v.ctx.MouseX, v.ctx.MouseY) {
			tip := *sp.Tooltip
			tip.Anchor = r
			v.ctx.RegisterHoverTooltip(tip)
		}
	}
	return anyChanged, anyReleased
}

// IntSliderSpec declaratively binds an int pointer to an IntSlider inside a VBox.
type IntSliderSpec struct {
	ID        string
	Label     string
	Value     *int
	Min       int
	Max       int
	AutoVal   int
	AutoLabel string
	RowH      float32
}

// IntSliders renders a list of integer sliders inside v, updating their bound pointers in place.
func (v *VBox) IntSliders(accent rl.Color, specs ...IntSliderSpec) (anyChanged, anyReleased bool) {
	for i := range specs {
		sp := &specs[i]
		if sp.Value == nil {
			continue
		}
		rh := sp.RowH
		if rh <= 0 {
			rh = 36
		}
		r := v.CutTop(rh)
		nv, ch, rel := v.ctx.IntSlider(sp.ID, r, sp.Label, *sp.Value, sp.Min, sp.Max, sp.AutoVal, sp.AutoLabel, accent)
		if ch {
			*sp.Value = nv
			anyChanged = true
		}
		if rel {
			*sp.Value = nv
			anyReleased = true
		}
	}
	return anyChanged, anyReleased
}

// DrawKeyValueCard renders a titled bordered stat card with left-aligned keys and right-aligned bold values.
func (c *Context) DrawKeyValueCard(r Rect, title string, accent rl.Color, rows [][2]string) {
	if !c.RectVisible(r) {
		return
	}
	rl.DrawRectangle(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), c.Style.CardBg)
	rl.DrawRectangleLines(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), accent)

	pad := c.S(10)
	col := c.VBox(r.InsetXY(pad, c.S(8)), 2)
	tr := col.CutTop(18)
	c.BoldLabel(tr.X, tr.Y, title, 13, accent)
	for _, pair := range rows {
		rr := col.CutTop(15)
		c.Label(rr.X, rr.Y, pair[0], 11, c.Style.TextMuted)
		vw := MeasureTextBold(pair[1], c.FontSize(11)).X
		c.BoldLabel(rr.X+rr.W-vw, rr.Y, pair[1], 11, c.Style.TextPrimary)
	}
}

// KeyValueCardHeight computes the exact unscaled logical height for a DrawKeyValueCard with n rows.
func KeyValueCardHeight(nRows int) float32 {
	return float32(16 + 20 + nRows*17)
}

// AutoCardLine describes one text line inside a content-sized HUD dock card (AutoCard).
type AutoCardLine struct {
	Text  string
	Size  int32
	Bold  bool
	Color rl.Color
}

// FooterPillSpec describes one clickable accent pill rendered in an AutoCard footer row.
type FooterPillSpec struct {
	Label   string
	Accent  rl.Color
	OnClick func()
}

// AutoCardSpec describes a content-measured HUD dock card (e.g. bottom-left unit inspector or
// bottom-right terrain readout) so measurement and rendering share one single source of truth.
type AutoCardSpec struct {
	Title       string
	Badge       string
	BadgeColor  rl.Color
	MetaRight   string // optional inline muted text after badge (e.g. "+3.5/s • Factory")
	IconTypeKey string // optional unit silhouette icon on left
	Accent      rl.Color
	BorderColor rl.Color // defaults to Accent
	BgColor     rl.Color // defaults to dark dock slate
	ShowBar     bool
	BarFrac     float32
	BarColor    rl.Color
	Lines       []AutoCardLine
	FooterPills []FooterPillSpec // optional interactive pill row at bottom with divider
	MinW        float32          // logical min width
	MaxWFrac    float32          // optional max width fraction of ScreenW (0 = unclamped)
	ExtraBottom float32          // optional extra logical height for custom footer
}

// MeasureAutoCard computes the exact pixel width and height for spec.
func (c *Context) MeasureAutoCard(spec AutoCardSpec) (wPx, hPx float32) {
	pad := c.S(10)
	titleFS := c.FontSize(13)
	badgeFS := c.FontSize(10)
	metaFS := c.FontSize(11)

	headerW := MeasureTextBold(spec.Title, titleFS).X
	if spec.Badge != "" {
		headerW += MeasureTextBold(spec.Badge, badgeFS).X + c.S(18)
	}
	if spec.MetaRight != "" {
		headerW += MeasureText(spec.MetaRight, metaFS).X + c.S(10)
	}

	contentW := headerW
	for _, ln := range spec.Lines {
		if ln.Text == "" {
			continue
		}
		fs := c.FontSize(ln.Size)
		var lw float32
		if ln.Bold {
			lw = MeasureTextBold(ln.Text, fs).X
		} else {
			lw = MeasureText(ln.Text, fs).X
		}
		if lw > contentW {
			contentW = lw
		}
	}

	leftExtra := float32(0)
	if spec.IconTypeKey != "" {
		leftExtra = c.S(34) + c.S(10)
	}
	wPx = pad*2 + leftExtra + contentW
	if len(spec.FooterPills) > 0 {
		pillRowW := pad * 2
		for i, p := range spec.FooterPills {
			if i > 0 {
				pillRowW += c.S(6)
			}
			pillRowW += c.MeasurePill(p.Label, 11)
		}
		if pillRowW > wPx {
			wPx = pillRowW
		}
	}
	if spec.MinW > 0 && wPx < c.S(spec.MinW) {
		wPx = c.S(spec.MinW)
	}
	if spec.MaxWFrac > 0 && wPx > c.ScreenW*spec.MaxWFrac {
		wPx = c.ScreenW * spec.MaxWFrac
	}
	if maxScr := c.ScreenW - c.S(24); wPx > maxScr {
		wPx = maxScr
	}

	hPx = c.S(14) + c.S(18) // top/bottom pad + header row
	if spec.ShowBar {
		hPx += c.S(8)
	}
	for _, ln := range spec.Lines {
		if ln.Text != "" {
			hPx += c.S(16)
		}
	}
	if spec.IconTypeKey != "" && hPx < c.S(50) {
		hPx = c.S(50)
	}
	if len(spec.FooterPills) > 0 {
		hPx += c.S(28)
	} else if spec.ExtraBottom > 0 {
		hPx += c.S(spec.ExtraBottom)
	}
	return float32(math.Round(float64(wPx))), float32(math.Round(float64(hPx)))
}

// DrawAutoCard renders spec inside r (which should be obtained via DockRect + MeasureAutoCard).
func (c *Context) DrawAutoCard(r Rect, spec AutoCardSpec) {
	bg := spec.BgColor
	if bg.A == 0 {
		bg = rl.NewColor(12, 17, 24, 232)
	}
	border := spec.BorderColor
	if border.A == 0 {
		border = spec.Accent
	}
	if border.A == 0 {
		border = c.Style.PanelBorder
	}
	rl.DrawRectangle(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), bg)
	rl.DrawRectangleLines(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), border)

	pad := c.S(10)
	tx := r.X + pad
	if spec.IconTypeKey != "" {
		iconSz := c.S(34)
		c.UnitIcon(R(r.X+pad, r.Y+c.S(8), iconSz, iconSz), spec.IconTypeKey, spec.Accent)
		tx += iconSz + c.S(10)
	}

	curY := r.Y + c.S(7)
	// Header row: Title + Badge (+ optional MetaRight)
	c.BoldLabel(tx, curY, spec.Title, 13, rl.RayWhite)
	curX := tx + MeasureTextBold(spec.Title, c.FontSize(13)).X + c.S(6)
	badgeCol := spec.BadgeColor
	if badgeCol.A == 0 {
		badgeCol = spec.Accent
	}
	if spec.Badge != "" {
		bw := MeasureTextBold(spec.Badge, c.FontSize(10)).X + c.S(12)
		bh := c.S(15)
		var br Rect
		if spec.MetaRight != "" {
			// Inline badge followed by meta text
			if curX+bw <= r.X+r.W-pad {
				br = R(curX, curY, bw, bh)
				curX += bw + c.S(6)
			}
		} else {
			// Right-aligned badge inside card
			br = R(r.X+r.W-bw-pad, curY, bw, bh)
		}
		if br.W > 0 {
			rl.DrawRectangle(int32(br.X), int32(br.Y), int32(br.W), int32(br.H), rl.NewColor(badgeCol.R, badgeCol.G, badgeCol.B, 46))
			rl.DrawRectangleLines(int32(br.X), int32(br.Y), int32(br.W), int32(br.H), badgeCol)
			c.CenteredBoldLabel(br, spec.Badge, 10, badgeCol)
		}
	}
	if spec.MetaRight != "" && curX < r.X+r.W-c.S(42) {
		c.PushScissor(R(curX, curY, r.X+r.W-pad-curX, c.S(18)))
		c.Label(curX, curY+c.S(1), spec.MetaRight, 11, c.Style.TextMuted)
		c.PopScissor()
	}

	curY += c.S(18)
	if spec.ShowBar {
		barW := r.X + r.W - pad - tx
		if barW > 4 {
			c.ProgressBar(R(tx, curY, barW, c.S(4)), spec.BarFrac, spec.BarColor)
		}
		curY += c.S(8)
	}
	for _, ln := range spec.Lines {
		if ln.Text == "" {
			continue
		}
		col := ln.Color
		if col.A == 0 {
			col = c.Style.TextPrimary
		}
		sz := ln.Size
		if sz <= 0 {
			sz = 12
		}
		c.PushScissor(R(tx, curY, r.X+r.W-pad-tx, c.S(18)))
		if ln.Bold {
			c.BoldLabel(tx, curY, ln.Text, sz, col)
		} else {
			c.Label(tx, curY, ln.Text, sz, col)
		}
		c.PopScissor()
		curY += c.S(16)
	}

	if len(spec.FooterPills) > 0 {
		if r.Contains(c.MouseX, c.MouseY) {
			c.ConsumedMouse = true
		}
		pillH := c.S(20)
		pillGap := c.S(6)
		pillY := r.Y + r.H - pillH - c.S(7)
		c.DividerLine(r.X+pad, r.X+r.W-pad, pillY-c.S(5), c.Style.Divider)
		px := r.X + pad
		for _, p := range spec.FooterPills {
			pw := c.MeasurePill(p.Label, 11)
			pr := R(px, pillY, pw, pillH)
			if c.PillButton(pr, p.Label, 11, p.Accent) && p.OnClick != nil {
				p.OnClick()
			}
			px += pw + pillGap
		}
	}
}

// FormatCountPair formats "a / b" cleanly for stat tables.
func FormatCountPair(a, b int) string {
	return fmt.Sprintf("%d  /  %d", a, b)
}
