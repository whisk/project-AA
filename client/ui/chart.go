package ui

import (
	"fmt"
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
)

// LineChartSeries represents one colored data series plotted in DrawLineChart.
type LineChartSeries struct {
	Label  string
	Color  rl.Color
	Values []float64
}

// DrawLineChart renders a clean dark-themed multi-series time-series chart with gridlines,
// axis labels, legend, and interactive hover crosshair readout.
func (c *Context) DrawLineChart(r Rect, title string, timesSec []float64, series []LineChartSeries, suffix string) {
	rl.DrawRectangle(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), rl.NewColor(12, 16, 23, 235))
	rl.DrawRectangleLines(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), c.Style.PanelBorder)

	pad := c.S(10)
	c.BoldLabel(r.X+pad, r.Y+c.S(6), title, 13, c.Style.TextPrimary)

	// Legend right-aligned in header
	lx := r.X + r.W - pad
	for i := len(series) - 1; i >= 0; i-- {
		s := series[i]
		lw := MeasureTextBold(s.Label, c.FontSize(11)).X
		lx -= lw
		c.BoldLabel(lx, r.Y+c.S(7), s.Label, 11, s.Color)
		lx -= c.S(14)
		rl.DrawRectangle(int32(lx+c.S(2)), int32(r.Y+c.S(11)), int32(c.S(8)), int32(c.S(4)), s.Color)
		lx -= c.S(8)
	}

	leftAxisW := c.S(46)
	bottomAxisH := c.S(20)
	headerH := c.S(26)
	plot := R(r.X+leftAxisW, r.Y+headerH, r.W-leftAxisW-pad, r.H-headerH-bottomAxisH)
	if plot.W < c.S(40) || plot.H < c.S(30) {
		return
	}

	if len(timesSec) == 0 {
		c.CenteredLabel(plot, "No match samples recorded yet", 12, c.Style.TextMuted)
		return
	}

	maxVal := 1.0
	for _, s := range series {
		for _, v := range s.Values {
			if v > maxVal {
				maxVal = v
			}
		}
	}
	// Nice rounded top tick
	maxVal = niceChartCeil(maxVal)
	maxT := timesSec[len(timesSec)-1]
	if maxT < 5.0 {
		maxT = 5.0
	}

	// Horizontal gridlines & Y ticks
	gridCol := rl.NewColor(42, 54, 70, 150)
	for i := 0; i <= 4; i++ {
		frac := float32(i) / 4.0
		gy := plot.Y + plot.H - frac*plot.H
		rl.DrawLine(int32(plot.X), int32(gy), int32(plot.X+plot.W), int32(gy), gridCol)
		v := maxVal * float64(frac)
		lbl := formatChartVal(v, suffix)
		lw := MeasureText(lbl, c.FontSize(10)).X
		c.Label(plot.X-lw-c.S(6), gy-c.S(6), lbl, 10, c.Style.TextMuted)
	}

	// X axis time labels (00:00, mid, end)
	for i := 0; i <= 2; i++ {
		frac := float32(i) / 2.0
		tx := plot.X + frac*plot.W
		tSec := int(math.Round(maxT * float64(frac)))
		lbl := fmt.Sprintf("%02d:%02d", tSec/60, tSec%60)
		lw := MeasureText(lbl, c.FontSize(10)).X
		px := tx - lw*0.5
		if i == 0 {
			px = plot.X
		} else if i == 2 {
			px = plot.X + plot.W - lw
		}
		c.Label(px, plot.Y+plot.H+c.S(4), lbl, 10, c.Style.TextMuted)
	}

	// Plot series polylines
	for _, s := range series {
		n := len(s.Values)
		if n > len(timesSec) {
			n = len(timesSec)
		}
		if n == 1 {
			py := plot.Y + plot.H - float32(s.Values[0]/maxVal)*plot.H
			rl.DrawCircle(int32(plot.X), int32(py), c.S(3), s.Color)
			continue
		}
		for i := 1; i < n; i++ {
			x0 := plot.X + float32(timesSec[i-1]/maxT)*plot.W
			y0 := plot.Y + plot.H - float32(s.Values[i-1]/maxVal)*plot.H
			x1 := plot.X + float32(timesSec[i]/maxT)*plot.W
			y1 := plot.Y + plot.H - float32(s.Values[i]/maxVal)*plot.H
			rl.DrawLineEx(rl.NewVector2(x0, y0), rl.NewVector2(x1, y1), c.S(2.0), s.Color)
		}
	}

	// Interactive hover vertical crosshair + sample readout
	if plot.Contains(c.MouseX, c.MouseY) && len(timesSec) > 0 {
		c.ConsumedMouse = true
		frac := float64((c.MouseX - plot.X) / plot.W)
		targetT := frac * maxT
		bestIdx := 0
		bestDiff := 1e18
		for i, t := range timesSec {
			if d := math.Abs(t - targetT); d < bestDiff {
				bestDiff = d
				bestIdx = i
			}
		}
		hx := plot.X + float32(timesSec[bestIdx]/maxT)*plot.W
		rl.DrawLine(int32(hx), int32(plot.Y), int32(hx), int32(plot.Y+plot.H), rl.NewColor(180, 204, 228, 175))
		tSec := int(math.Round(timesSec[bestIdx]))
		tip := fmt.Sprintf("%02d:%02d", tSec/60, tSec%60)
		for _, s := range series {
			if bestIdx < len(s.Values) {
				py := plot.Y + plot.H - float32(s.Values[bestIdx]/maxVal)*plot.H
				rl.DrawCircle(int32(hx), int32(py), c.S(3.5), s.Color)
				tip += fmt.Sprintf("  %s %s", s.Label, formatChartVal(s.Values[bestIdx], suffix))
			}
		}
		tw := MeasureTextBold(tip, c.FontSize(11)).X + c.S(12)
		th := c.S(20)
		tr := ClampRect(R(hx-tw*0.5, plot.Y+c.S(4), tw, th), plot.X+c.S(2), plot.Y+c.S(2), plot.X+plot.W-c.S(2), plot.Y+plot.H-c.S(2))
		rl.DrawRectangle(int32(tr.X), int32(tr.Y), int32(tr.W), int32(tr.H), rl.NewColor(8, 12, 18, 235))
		rl.DrawRectangleLines(int32(tr.X), int32(tr.Y), int32(tr.W), int32(tr.H), c.Style.PanelBorder)
		c.CenteredBoldLabel(tr, tip, 11, c.Style.TextPrimary)
	}
}

func niceChartCeil(v float64) float64 {
	if v <= 1 {
		return 1
	}
	mag := math.Pow(10, math.Floor(math.Log10(v)))
	norm := v / mag
	switch {
	case norm <= 1.2:
		return 1.2 * mag
	case norm <= 2:
		return 2 * mag
	case norm <= 4:
		return 4 * mag
	case norm <= 5:
		return 5 * mag
	case norm <= 8:
		return 8 * mag
	default:
		return 10 * mag
	}
}

func formatChartVal(v float64, suffix string) string {
	if v >= 1000 {
		return fmt.Sprintf("%.1fk%s", v/1000.0, suffix)
	}
	if math.Abs(v-math.Round(v)) < 0.05 || v >= 20 {
		return fmt.Sprintf("%.0f%s", math.Round(v), suffix)
	}
	return fmt.Sprintf("%.1f%s", v, suffix)
}
