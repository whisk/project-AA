package ui

import (
	"fmt"
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
)

const TooltipHoverDelaySec = 0.40

// ClampRect clamps r inside [minX, maxX] x [minY, maxY] while preserving its width and height.
func ClampRect(r Rect, minX, minY, maxX, maxY float32) Rect {
	if r.X+r.W > maxX {
		r.X = maxX - r.W
	}
	if r.X < minX {
		r.X = minX
	}
	if r.Y+r.H > maxY {
		r.Y = maxY - r.H
	}
	if r.Y < minY {
		r.Y = minY
	}
	return r
}

// Overlaps reports whether two axis-aligned rectangles intersect.
func (r Rect) Overlaps(o Rect) bool {
	if r.W <= 0 || r.H <= 0 || o.W <= 0 || o.H <= 0 {
		return false
	}
	return r.X < o.X+o.W && r.X+r.W > o.X && r.Y < o.Y+o.H && r.Y+r.H > o.Y
}

// Toggle draws a clickable on/off toggle row that responds reliably on the first trackpad tap.
func (c *Context) Toggle(r Rect, label string, checked bool, accent rl.Color) (newVal bool, changed bool) {
	if !c.RectVisible(r) {
		return checked, false
	}
	hover := c.PointInClip(c.MouseX, c.MouseY) && r.Contains(c.MouseX, c.MouseY)
	if hover {
		c.ConsumedMouse = true
	}
	bg := c.Style.CardBg
	border := c.Style.PanelBorder
	if hover {
		bg = c.Style.CardHover
		border = accent
	}
	rl.DrawRectangle(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), bg)
	rl.DrawRectangleLines(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), border)

	// Switch pill on right
	swW := c.S(36)
	swH := c.S(18)
	swX := r.X + r.W - swW - c.S(8)
	swY := r.Y + (r.H-swH)*0.5
	trackBg := rl.NewColor(32, 42, 54, 240)
	if checked {
		trackBg = accent
	}
	rl.DrawRectangle(int32(swX), int32(swY), int32(swW), int32(swH), trackBg)
	rl.DrawRectangleLines(int32(swX), int32(swY), int32(swW), int32(swH), border)
	knobSz := swH - c.S(4)
	knobX := swX + c.S(2)
	if checked {
		knobX = swX + swW - knobSz - c.S(2)
	}
	rl.DrawRectangle(int32(knobX), int32(swY+c.S(2)), int32(knobSz), int32(knobSz), rl.RayWhite)

	// Label on left (clipped to stay clear of switch, preserving parent ScrollPane scissor!)
	lblW := swX - r.X - c.S(14)
	if lblW > 8 {
		c.PushScissor(R(r.X+c.S(8), r.Y, lblW, r.H))
		fs := c.FontSize(13)
		sz := MeasureText(label, fs)
		DrawText(label, r.X+c.S(8), r.Y+(r.H-sz.Y)*0.5, fs, c.Style.TextPrimary)
		c.PopScissor()
	}

	if hover && c.MousePressed {
		return !checked, true
	}
	return checked, false
}

// Segmented draws a horizontal row of mutually-exclusive pill buttons.
func (c *Context) Segmented(r Rect, labels []string, selected int, accent rl.Color) (newSel int, changed bool) {
	if len(labels) == 0 {
		return selected, false
	}
	gap := c.S(4)
	n := float32(len(labels))
	cellW := (r.W - gap*(n-1)) / n
	newSel = selected
	for i, lbl := range labels {
		br := R(r.X+float32(i)*(cellW+gap), r.Y, cellW, r.H)
		if c.Button(br, lbl, i == selected, accent) && i != selected {
			newSel = i
			changed = true
		}
	}
	return newSel, changed
}

// Slider draws an interactive continuous slider supporting first-tap jump, continuous drag
// (even if the cursor drifts vertically), and right-click reset (caller handles default).
// Returns (newVal, changed, released) where released is true when a drag ends or a tap lands.
func (c *Context) Slider(id string, r Rect, label string, val, minVal, maxVal, step float64, valFmt string, accent rl.Color) (newVal float64, changed bool, released bool) {
	if maxVal <= minVal {
		return val, false, false
	}
	if c.ActiveDragID != id && !c.RectVisible(r) {
		return val, false, false
	}
	if valFmt == "" {
		valFmt = "%.2f"
	}
	newVal = val
	if newVal < minVal {
		newVal = minVal
	}
	if newVal > maxVal {
		newVal = maxVal
	}

	// Layout: top label + value readout; bottom full-width interactive track
	lblH := c.S(16)
	trackH := c.S(8)
	trackY := r.Y + lblH + (r.H-lblH-trackH)*0.5
	trackR := R(r.X+c.S(4), trackY, r.W-c.S(8), trackH)
	hitR := R(r.X, r.Y+lblH-c.S(2), r.W, r.H-lblH+c.S(4))

	hover := c.PointInClip(c.MouseX, c.MouseY) && (hitR.Contains(c.MouseX, c.MouseY) || r.Contains(c.MouseX, c.MouseY))
	if hover {
		c.ConsumedMouse = true
	}

	applyAtMouse := func() {
		if trackR.W <= 1 {
			return
		}
		frac := float64((c.MouseX - trackR.X) / trackR.W)
		if frac < 0 {
			frac = 0
		}
		if frac > 1 {
			frac = 1
		}
		v := minVal + frac*(maxVal-minVal)
		if step > 0 {
			v = minVal + math.Round((v-minVal)/step)*step
		}
		if v < minVal {
			v = minVal
		}
		if v > maxVal {
			v = maxVal
		}
		if math.Abs(v-newVal) > 1e-9 {
			newVal = v
			changed = true
		}
	}

	dragging := c.ActiveDragID == id
	if hover && c.MousePressed {
		applyAtMouse()
		if c.MouseDown && !c.MouseReleased {
			c.ActiveDragID = id
			dragging = true
		} else {
			// Same-frame trackpad tap-to-jump completes immediately.
			released = true
		}
	} else if dragging {
		c.ConsumedMouse = true
		if c.MouseDown {
			applyAtMouse()
		}
		if c.MouseReleased || !c.MouseDown {
			c.ActiveDragID = ""
			dragging = false
			released = true
		}
	}

	// Draw header label + formatted value
	c.Label(r.X+c.S(2), r.Y, label, 12, c.Style.TextPrimary)
	valStr := fmt.Sprintf(valFmt, newVal)
	vw := MeasureTextBold(valStr, c.FontSize(12)).X
	c.BoldLabel(r.X+r.W-vw-c.S(2), r.Y, valStr, 12, accent)

	// Draw track & fill
	frac := float32((newVal - minVal) / (maxVal - minVal))
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	rl.DrawRectangle(int32(trackR.X), int32(trackR.Y), int32(trackR.W), int32(trackR.H), c.Style.BarBg)
	fillW := trackR.W * frac
	if fillW > 0 {
		rl.DrawRectangle(int32(trackR.X), int32(trackR.Y), int32(fillW), int32(trackR.H), accent)
	}
	borderCol := c.Style.PanelBorder
	if hover || dragging {
		borderCol = accent
	}
	rl.DrawRectangleLines(int32(trackR.X), int32(trackR.Y), int32(trackR.W), int32(trackR.H), borderCol)

	// Thumb knob
	knobW := c.S(10)
	knobH := c.S(16)
	kx := trackR.X + fillW - knobW*0.5
	ky := trackR.Y + (trackR.H-knobH)*0.5
	knobCol := rl.NewColor(224, 234, 244, 255)
	if dragging {
		knobCol = rl.RayWhite
	}
	rl.DrawRectangle(int32(kx), int32(ky), int32(knobW), int32(knobH), knobCol)
	rl.DrawRectangleLines(int32(kx), int32(ky), int32(knobW), int32(knobH), rl.NewColor(20, 28, 38, 255))

	return newVal, changed, released
}

// IntSlider draws an integer slider with an optional leftmost "Auto" sentinel value (set autoVal
// equal to minVal-1 when an Auto option is desired, or < minVal-1 to disable Auto).
func (c *Context) IntSlider(id string, r Rect, label string, val, minVal, maxVal, autoVal int, autoLabel string, accent rl.Color) (newVal int, changed bool, released bool) {
	if c.ActiveDragID != id && !c.RectVisible(r) {
		return val, false, false
	}
	hasAuto := autoLabel != ""
	sliderMin := minVal
	cur := val
	if hasAuto {
		sliderMin = minVal - 1
		if val == autoVal || val < minVal {
			cur = sliderMin
		}
	}
	if cur < sliderMin {
		cur = sliderMin
	}
	if cur > maxVal {
		cur = maxVal
	}

	lblH := c.S(16)
	trackH := c.S(8)
	trackY := r.Y + lblH + (r.H-lblH-trackH)*0.5
	trackR := R(r.X+c.S(4), trackY, r.W-c.S(8), trackH)
	hitR := R(r.X, r.Y+lblH-c.S(2), r.W, r.H-lblH+c.S(4))

	hover := c.PointInClip(c.MouseX, c.MouseY) && (hitR.Contains(c.MouseX, c.MouseY) || r.Contains(c.MouseX, c.MouseY))
	if hover {
		c.ConsumedMouse = true
	}

	applyAtMouse := func() {
		if trackR.W <= 1 || maxVal <= sliderMin {
			return
		}
		frac := float64((c.MouseX - trackR.X) / trackR.W)
		if frac < 0 {
			frac = 0
		}
		if frac > 1 {
			frac = 1
		}
		v := sliderMin + int(math.Round(frac*float64(maxVal-sliderMin)))
		if v < sliderMin {
			v = sliderMin
		}
		if v > maxVal {
			v = maxVal
		}
		if v != cur {
			cur = v
			changed = true
		}
	}

	dragging := c.ActiveDragID == id
	if hover && c.MousePressed {
		applyAtMouse()
		if c.MouseDown && !c.MouseReleased {
			c.ActiveDragID = id
			dragging = true
		} else {
			released = true
		}
	} else if dragging {
		c.ConsumedMouse = true
		if c.MouseDown {
			applyAtMouse()
		}
		if c.MouseReleased || !c.MouseDown {
			c.ActiveDragID = ""
			dragging = false
			released = true
		}
	}

	newVal = cur
	valStr := fmt.Sprintf("%d", cur)
	if hasAuto && cur == sliderMin {
		newVal = autoVal
		valStr = autoLabel
	}

	c.Label(r.X+c.S(2), r.Y, label, 12, c.Style.TextPrimary)
	vw := MeasureTextBold(valStr, c.FontSize(12)).X
	c.BoldLabel(r.X+r.W-vw-c.S(2), r.Y, valStr, 12, accent)

	frac := float32(0)
	if maxVal > sliderMin {
		frac = float32(cur-sliderMin) / float32(maxVal-sliderMin)
	}
	rl.DrawRectangle(int32(trackR.X), int32(trackR.Y), int32(trackR.W), int32(trackR.H), c.Style.BarBg)
	fillW := trackR.W * frac
	if fillW > 0 {
		rl.DrawRectangle(int32(trackR.X), int32(trackR.Y), int32(fillW), int32(trackR.H), accent)
	}
	borderCol := c.Style.PanelBorder
	if hover || dragging {
		borderCol = accent
	}
	rl.DrawRectangleLines(int32(trackR.X), int32(trackR.Y), int32(trackR.W), int32(trackR.H), borderCol)

	knobW := c.S(10)
	knobH := c.S(16)
	kx := trackR.X + fillW - knobW*0.5
	ky := trackR.Y + (trackR.H-knobH)*0.5
	rl.DrawRectangle(int32(kx), int32(ky), int32(knobW), int32(knobH), rl.NewColor(224, 234, 244, 255))
	rl.DrawRectangleLines(int32(kx), int32(ky), int32(knobW), int32(knobH), rl.NewColor(20, 28, 38, 255))

	return newVal, changed, released
}

// BeginScrollPane clamps scrollY, processes mouse wheel / trackpad two-finger scroll inside r,
// and activates scissor clipping. Always pair with EndScrollPane.
func (c *Context) BeginScrollPane(r Rect, scrollY *float32, contentH float32) (innerW float32, contentY float32) {
	maxScroll := contentH - r.H
	if maxScroll < 0 {
		maxScroll = 0
	}
	if r.Contains(c.MouseX, c.MouseY) {
		c.ConsumedMouse = true
		if c.WheelY != 0 && maxScroll > 0 {
			*scrollY -= c.WheelY * c.S(34)
		}
	}
	if *scrollY < 0 {
		*scrollY = 0
	}
	if *scrollY > maxScroll {
		*scrollY = maxScroll
	}
	barReserve := float32(0)
	if maxScroll > 0 {
		barReserve = c.S(12)
	}
	c.PushScissor(r)
	return r.W - barReserve, r.Y - *scrollY
}

// EndScrollPane ends scissor clipping and draws a draggable/tappable scrollbar when content overflows.
func (c *Context) EndScrollPane(id string, r Rect, scrollY *float32, contentH float32) {
	c.PopScissor()
	maxScroll := contentH - r.H
	if maxScroll <= 0 || contentH <= 0 {
		return
	}
	barW := c.S(8)
	trackR := R(r.X+r.W-barW-c.S(2), r.Y+c.S(2), barW, r.H-c.S(4))
	rl.DrawRectangle(int32(trackR.X), int32(trackR.Y), int32(trackR.W), int32(trackR.H), rl.NewColor(16, 22, 30, 200))

	thumbFrac := r.H / contentH
	thumbH := trackR.H * thumbFrac
	if thumbH < c.S(22) {
		thumbH = c.S(22)
	}
	availTrack := trackR.H - thumbH
	scrollFrac := *scrollY / maxScroll
	if scrollFrac < 0 {
		scrollFrac = 0
	}
	if scrollFrac > 1 {
		scrollFrac = 1
	}
	thumbR := R(trackR.X, trackR.Y+availTrack*scrollFrac, trackR.W, thumbH)

	hitTrack := R(trackR.X-c.S(4), trackR.Y, trackR.W+c.S(6), trackR.H)
	hover := hitTrack.Contains(c.MouseX, c.MouseY)
	dragging := c.ActiveDragID == id
	if hover && c.MousePressed {
		c.ConsumedMouse = true
		if availTrack > 1 {
			f := (c.MouseY - trackR.Y - thumbH*0.5) / availTrack
			if f < 0 {
				f = 0
			}
			if f > 1 {
				f = 1
			}
			*scrollY = f * maxScroll
		}
		if c.MouseDown && !c.MouseReleased {
			c.ActiveDragID = id
			dragging = true
		}
	} else if dragging {
		c.ConsumedMouse = true
		if c.MouseDown && availTrack > 1 {
			f := (c.MouseY - trackR.Y - thumbH*0.5) / availTrack
			if f < 0 {
				f = 0
			}
			if f > 1 {
				f = 1
			}
			*scrollY = f * maxScroll
		}
		if c.MouseReleased || !c.MouseDown {
			c.ActiveDragID = ""
			dragging = false
		}
	}

	thumbCol := rl.NewColor(84, 108, 134, 220)
	if hover || dragging {
		thumbCol = rl.NewColor(116, 178, 232, 240)
	}
	rl.DrawRectangle(int32(thumbR.X), int32(thumbR.Y), int32(thumbR.W), int32(thumbR.H), thumbCol)
}

// TextInput renders a single-line Mac-native editable text box backed by TextBuffer.
// Clicking inside focuses the field and moves the caret to the clicked rune boundary.
func (c *Context) TextInput(r Rect, buf *TextBuffer, placeholder string, focused bool, scrollX *float32, blinkTime float64) (clicked bool) {
	if !c.RectVisible(r) {
		return false
	}
	hover := c.PointInClip(c.MouseX, c.MouseY) && r.Contains(c.MouseX, c.MouseY)
	if hover {
		c.ConsumedMouse = true
	}
	bg := rl.NewColor(10, 14, 20, 245)
	border := c.Style.PanelBorder
	thick := float32(1.0)
	if focused {
		border = rl.NewColor(84, 178, 246, 235)
		thick = 1.5
	} else if hover {
		border = rl.NewColor(112, 140, 170, 235)
	}
	rl.DrawRectangleRec(rl.NewRectangle(r.X, r.Y, r.W, r.H), bg)
	rl.DrawRectangleLinesEx(rl.NewRectangle(r.X, r.Y, r.W, r.H), thick, border)

	padX := c.S(10)
	fs := c.FontSize(14)
	lineH := MeasureText("Ag", fs).Y
	textY := r.Y + (r.H-lineH)*0.5
	maxVisW := r.W - padX*2
	if maxVisW < c.S(20) {
		maxVisW = c.S(20)
	}

	if hover && c.MousePressed && buf != nil {
		clicked = true
		buf.SelectAll = false
		clickX := c.MouseX - (r.X + padX - *scrollX)
		bestIdx := len(buf.Runes)
		bestDist := float32(1e9)
		for i := 0; i <= len(buf.Runes); i++ {
			w := MeasureText(string(buf.Runes[:i]), fs).X
			d := w - clickX
			if d < 0 {
				d = -d
			}
			if d < bestDist {
				bestDist = d
				bestIdx = i
			}
		}
		buf.Caret = bestIdx
	}

	c.PushScissor(R(r.X+4, r.Y+2, r.W-8, r.H-4))
	if buf == nil || len(buf.Runes) == 0 {
		if scrollX != nil {
			*scrollX = 0
		}
		if placeholder != "" {
			DrawText(placeholder, r.X+padX, textY, fs, rl.NewColor(112, 128, 146, 210))
		}
		if focused && math.Mod(blinkTime, 1.0) < 0.55 {
			rl.DrawRectangle(int32(r.X+padX), int32(r.Y+c.S(7)), 2, int32(r.H-c.S(14)), rl.NewColor(126, 224, 255, 255))
		}
	} else {
		textStr := buf.String()
		prefix := string(buf.Runes[:buf.Caret])
		caretXOffset := MeasureText(prefix, fs).X
		sx := float32(0)
		if scrollX != nil {
			sx = *scrollX
		}
		if caretXOffset-sx > maxVisW-c.S(6) {
			sx = caretXOffset - (maxVisW - c.S(6))
		} else if caretXOffset-sx < 0 {
			sx = caretXOffset
		}
		if sx < 0 {
			sx = 0
		}
		if scrollX != nil {
			*scrollX = sx
		}
		if focused && buf.SelectAll {
			fullW := MeasureText(textStr, fs).X
			rl.DrawRectangle(int32(r.X+padX-sx-2), int32(r.Y+c.S(6)), int32(fullW+4), int32(r.H-c.S(12)), rl.NewColor(54, 118, 188, 155))
		}
		DrawText(textStr, r.X+padX-sx, textY, fs, c.Style.TextPrimary)
		if focused && !buf.SelectAll && math.Mod(blinkTime, 1.0) < 0.55 {
			cx := r.X + padX + caretXOffset - sx
			rl.DrawRectangle(int32(cx), int32(r.Y+c.S(7)), 2, int32(r.H-c.S(14)), rl.NewColor(126, 224, 255, 255))
		}
	}
	c.PopScissor()
	return clicked
}

// RegisterHoverTooltip registers a delayed UI-only tooltip when the pointer hovers over anchor.
// Call DrawTooltip once at the end of the UI frame so the card draws cleanly above all panels.
func (c *Context) RegisterHoverTooltip(spec TooltipSpec) {
	if !spec.Anchor.Contains(c.MouseX, c.MouseY) || c.MouseDown {
		return
	}
	c.hoverTipActive = true
	if c.hoverTipID == spec.ID {
		c.hoverTipTime += c.FrameDT
	} else {
		c.hoverTipID = spec.ID
		c.hoverTipTime = 0
	}
	c.hoverTipSpec = spec
}

// ComputeTooltipRect positions a tooltip near anchor while staying strictly inside the screen
// and avoiding topOffset and any avoidRects (e.g. minimap). Pure geometry helper for unit tests.
func ComputeTooltipRect(anchor Rect, tipW, tipH, screenW, screenH, topOffset, pad float32, avoidRects ...Rect) Rect {
	// Default: right of anchor; flip left if overflowing; else below/above anchor.
	candidates := []Rect{
		R(anchor.X+anchor.W+pad, anchor.Y, tipW, tipH),
		R(anchor.X-tipW-pad, anchor.Y, tipW, tipH),
		R(anchor.X, anchor.Y+anchor.H+pad, tipW, tipH),
		R(anchor.X, anchor.Y-tipH-pad, tipW, tipH),
	}
	minX := pad
	minY := topOffset + pad
	maxX := screenW - pad
	maxY := screenH - pad

	fits := func(cand Rect) bool {
		if cand.X < minX || cand.Y < minY || cand.X+cand.W > maxX || cand.Y+cand.H > maxY {
			return false
		}
		for _, av := range avoidRects {
			if cand.Overlaps(av) {
				return false
			}
		}
		return true
	}
	for _, cand := range candidates {
		if fits(cand) {
			return cand
		}
	}
	// Fallback: clamp preferred candidate strictly inside screen bounds and nudge off avoidRects.
	r := ClampRect(candidates[2], minX, minY, maxX, maxY)
	for _, av := range avoidRects {
		if r.Overlaps(av) {
			if av.X-tipW-pad >= minX {
				r.X = av.X - tipW - pad
			} else if av.Y+av.H+pad+tipH <= maxY {
				r.Y = av.Y + av.H + pad
			}
		}
	}
	return ClampRect(r, minX, minY, maxX, maxY)
}

// DrawTooltip renders the active UI-only hover tooltip once the pointer has lingered >= 0.4 s.
func (c *Context) DrawTooltip(topOffset float32, avoidRects ...Rect) {
	if !c.hoverTipActive {
		c.hoverTipID = ""
		c.hoverTipTime = 0
		return
	}
	if c.hoverTipTime < TooltipHoverDelaySec {
		return
	}
	spec := c.hoverTipSpec
	pad := c.S(10)
	titleFS := c.FontSize(13)
	bodyFS := c.FontSize(12)
	lineStep := c.S(16)

	maxW := MeasureTextBold(spec.Title, titleFS).X
	for _, ln := range spec.Lines {
		if w := MeasureText(ln, bodyFS).X; w > maxW {
			maxW = w
		}
	}
	tipW := maxW + pad*2
	if maxAllowed := c.ScreenW - c.S(24); tipW > maxAllowed {
		tipW = maxAllowed
	}
	tipH := pad*2 + c.S(18) + float32(len(spec.Lines))*lineStep
	if len(spec.Lines) > 0 {
		tipH += c.S(4)
	}

	r := ComputeTooltipRect(spec.Anchor, tipW, tipH, c.ScreenW, c.ScreenH, topOffset, c.S(8), avoidRects...)
	accent := spec.Accent
	if accent.A == 0 {
		accent = rl.NewColor(84, 178, 246, 255)
	}
	rl.DrawRectangle(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), rl.NewColor(10, 14, 21, 246))
	rl.DrawRectangle(int32(r.X), int32(r.Y), 3, int32(r.H), accent)
	rl.DrawRectangleLines(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), accent)

	y := r.Y + pad
	DrawTextBold(spec.Title, r.X+pad, y, titleFS, c.Style.TextPrimary)
	y += c.S(20)
	for _, ln := range spec.Lines {
		DrawText(ln, r.X+pad, y, bodyFS, c.Style.TextMuted)
		y += lineStep
	}
}
