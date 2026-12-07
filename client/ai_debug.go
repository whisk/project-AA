package client

import (
	"fmt"
	"math"
	"strings"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/ai"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
)

// aiDebugState tracks client-toggled F1-F4 / F7 AI overlay layers and renders generic ai.DebugOverlay primitives.
type aiDebugState struct {
	layers ai.DebugLayer
}

func (d *aiDebugState) handleHotkeys() {
	if rl.IsKeyPressed(rl.KeyF1) {
		d.layers ^= ai.LayerThreat
	}
	if rl.IsKeyPressed(rl.KeyF2) {
		d.layers ^= ai.LayerTasks
	}
	if rl.IsKeyPressed(rl.KeyF3) {
		d.layers ^= ai.LayerPosture
	}
	if rl.IsKeyPressed(rl.KeyF4) {
		d.layers ^= ai.LayerLookahead
	}
	if rl.IsKeyPressed(rl.KeyF7) {
		d.layers ^= ai.LayerBelief
	}
}

func (d *aiDebugState) draw2D(ctx *ui.Context, view sim.View, ter *terrain.Terrain, cam *Camera, providers []ai.DebugProvider, topOffset float32) {
	if d.layers == 0 || len(providers) == 0 || view == nil || ter == nil || cam == nil {
		return
	}
	rlCam := cam.RaylibCamera()
	screenH := float64(rl.GetScreenHeight())
	if screenH <= 0 {
		screenH = 720
	}
	pxPerWorld := screenH / math.Max(1.0, cam.OrthoHeight)

	project := func(wx, wy float64) rl.Vector2 {
		wz := math.Max(ter.HeightAt(wx, wy), ter.WaterLevel) + 0.45
		return rl.GetWorldToScreen(rl.NewVector3(float32(wx), float32(wz), float32(wy)), rlCam)
	}
	toCol := func(c ai.DebugRGBA) rl.Color {
		return rl.NewColor(c[0], c[1], c[2], c[3])
	}

	var hudLines []string
	for _, p := range providers {
		if p == nil {
			continue
		}
		ov := p.BuildDebugOverlay(view, d.layers)
		hudLines = append(hudLines, ov.HUDLines...)

		for _, cell := range ov.Cells {
			sp := project(cell.Center.X, cell.Center.Y)
			half := float32(math.Max(2.0, cell.Size*0.5*pxPerWorld))
			rl.DrawRectangle(int32(sp.X-half), int32(sp.Y-half), int32(half*2), int32(half*2), toCol(cell.Color))
		}
		for _, c := range ov.Circles {
			sp := project(c.Center.X, c.Center.Y)
			rPx := float32(math.Max(4.0, c.Radius*pxPerWorld))
			col := toCol(c.Color)
			if c.Filled {
				rl.DrawCircleV(sp, rPx, col)
			} else {
				rl.DrawRing(sp, rPx-1.2, rPx+1.0, 0, 360, 28, col)
			}
		}
		for _, ln := range ov.Lines {
			a := project(ln.From.X, ln.From.Y)
			b := project(ln.To.X, ln.To.Y)
			col := toCol(ln.Color)
			if ln.Dashed {
				drawDashedPolyline2D([]rl.Vector2{a, b}, 1.3, 6.0, 5.0, col)
			} else {
				rl.DrawLineEx(a, b, 1.8, col)
			}
		}
		for _, lb := range ov.Labels {
			sp := project(lb.Pos.X, lb.Pos.Y)
			ui.DrawTextBold(lb.Text, sp.X+5, sp.Y-7, 12, toCol(lb.Color))
		}
	}

	// Render active layer badge + HUD summary lines below top bar
	var tags []string
	if d.layers&ai.LayerThreat != 0 {
		tags = append(tags, "F1:Threat")
	}
	if d.layers&ai.LayerTasks != 0 {
		tags = append(tags, "F2:Tasks")
	}
	if d.layers&ai.LayerPosture != 0 {
		tags = append(tags, "F3:Posture")
	}
	if d.layers&ai.LayerLookahead != 0 {
		tags = append(tags, "F4:Lookahead")
	}
	if d.layers&ai.LayerBelief != 0 {
		tags = append(tags, "F7:Belief")
	}
	header := "AI DEBUG [" + strings.Join(tags, " ") + "]"
	allLines := append([]string{header}, hudLines...)
	maxW := float32(220)
	for _, s := range allLines {
		if w := ui.MeasureTextBold(s, 12).X + 22; w > maxW {
			maxW = w
		}
	}
	boxH := float32(len(allLines)*18 + 10)
	panel := ui.R(10, topOffset+8, maxW, boxH)
	ctx.Panel(panel)
	for i, s := range allLines {
		col := ctx.Style.TextPrimary
		if i == 0 {
			col = rl.NewColor(246, 196, 78, 255)
		}
		ctx.BoldLabel(panel.X+10, panel.Y+5+float32(i*18), fmt.Sprintf("%s", s), 12, col)
	}
}
