package client

import (
	"fmt"
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/render"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

type perfStats struct {
	emaFPS       float64
	emaMS        float64
	emaSimMS     float64
	emaAIMS      float64
	displayFPS   int
	displayMS    float64
	displaySimMS float64
	displayAIMS  float64
	accumTime    float64
	initialized  bool
}

func (p *perfStats) recordSim(simMS, aiMS float64) {
	const alpha = 0.15
	p.emaSimMS += (simMS - p.emaSimMS) * alpha
	p.emaAIMS += (aiMS - p.emaAIMS) * alpha
}

func (p *perfStats) update(dt float64) {
	if dt <= 0 {
		return
	}
	instMS := dt * 1000.0
	instFPS := 1.0 / dt
	if !p.initialized {
		p.emaFPS = instFPS
		p.emaMS = instMS
		p.displayFPS = int(math.Round(instFPS))
		p.displayMS = instMS
		p.displaySimMS = p.emaSimMS
		p.displayAIMS = p.emaAIMS
		p.initialized = true
		return
	}
	const alpha = 0.12
	p.emaFPS += (instFPS - p.emaFPS) * alpha
	p.emaMS += (instMS - p.emaMS) * alpha
	p.accumTime += dt
	if p.accumTime >= 0.25 {
		p.displayFPS = int(math.Round(p.emaFPS))
		p.displayMS = p.emaMS
		p.displaySimMS = p.emaSimMS
		p.displayAIMS = p.emaAIMS
		p.accumTime = 0
	}
}

func drawPerfOverlay(
	view sim.View,
	world *sim.World,
	ter *terrain.Terrain,
	cam *Camera,
	tr *render.TerrainRenderer,
	in *InputState,
	hover vec.Vec3,
	hoverOK bool,
	cfg AppConfig,
	paused bool,
	gameSpeed float64,
	sandbox *sandboxState,
	perf *perfStats,
	perfMode int,
	topY int32,
) {
	detailed := perfMode >= 2 && cfg.Telemetry != nil
	boxW := int32(680)
	boxH := int32(76)
	if world == nil {
		boxW = 540
	} else if cfg.Sandbox {
		boxW = 730
	}
	if detailed {
		boxW = 740
		boxH = 140
	}
	rl.DrawRectangle(10, topY, boxW, boxH, rl.NewColor(12, 16, 22, 206))
	rl.DrawRectangleLines(10, topY, boxW, boxH, rl.NewColor(70, 86, 104, 215))

	fps := perf.displayFPS
	ms := perf.displayMS
	if !perf.initialized {
		fps = int(rl.GetFPS())
		ms = float64(rl.GetFrameTime()) * 1000.0
	}

	y1, y2, y3 := topY+7, topY+28, topY+49
	ui.DrawMonoText(fmt.Sprintf("FPS %3d (%4.1fms)", fps, ms), 18, y1, 13, rl.RayWhite)
	if world != nil {
		living, wrecks := world.UnitCount()
		state := fmt.Sprintf("%3.1fx", gameSpeed)
		if paused {
			state = "PAUSE"
		}
		ui.DrawMonoText(fmt.Sprintf("| Tick %6d [%-5s]", view.Tick(), state), 166, y1, 13, rl.RayWhite)
		ui.DrawMonoText(fmt.Sprintf("| U:%3d W:%3d", living, wrecks), 366, y1, 13, rl.RayWhite)
		ui.DrawMonoText(fmt.Sprintf("| %s LOD%d", view.BackendName(), tr.ActiveLOD), 494, y1, 13, rl.NewColor(195, 215, 235, 255))
		if cfg.Sandbox && sandbox != nil {
			teamCol := rl.NewColor(120, 195, 255, 255)
			if sandbox.spawnTeam == 1 {
				teamCol = rl.NewColor(255, 130, 120, 255)
			}
			ui.DrawMonoText(fmt.Sprintf("[%s]", sandbox.teamLabel()), 662, y1, 13, teamCol)
		} else if cfg.Telemetry != nil {
			sum := cfg.Telemetry.LiveSummary()
			if sum.AnomalyCount > 0 {
				ui.DrawMonoText(fmt.Sprintf("ANOM:%d", sum.AnomalyCount), 618, y1, 13, rl.NewColor(255, 118, 92, 255))
			} else {
				ui.DrawMonoText("F5:More", 618, y1, 13, rl.NewColor(135, 165, 195, 255))
			}
		}
	} else {
		ui.DrawMonoText(fmt.Sprintf("| Chunks %3d/%-3d (LOD %d)", tr.VisibleChunks, tr.TotalChunks, tr.ActiveLOD), 166, y1, 13, rl.RayWhite)
		ui.DrawMonoText(fmt.Sprintf("| Map %dx%d", ter.Width, ter.Height), 392, y1, 13, rl.NewColor(195, 215, 235, 255))
	}

	row2Col := rl.NewColor(185, 205, 225, 255)
	ui.DrawMonoText(fmt.Sprintf("Input: %-8s (F6)", in.Active), 18, y2, 13, row2Col)
	ui.DrawMonoText(fmt.Sprintf("| Zoom %4.0f", cam.OrthoHeight), 208, y2, 13, row2Col)
	ui.DrawMonoText(fmt.Sprintf("| Pitch %2.0fd", cam.PitchDeg), 316, y2, 13, row2Col)
	if world != nil {
		ui.DrawMonoText(fmt.Sprintf("| Sim %4.2fms AI %4.2fms", perf.displaySimMS, perf.displayAIMS), 430, y2, 13, rl.NewColor(150, 195, 235, 255))
	} else {
		ui.DrawMonoText("| F5:Hide  ?:Help", 430, y2, 13, rl.NewColor(150, 185, 220, 255))
	}

	row3Col := rl.NewColor(150, 228, 170, 255)
	if hoverOK {
		surf := ter.SurfaceAt(hover.X, hover.Y).Name
		slope := slopeLabel(ter.SlopeClassAt(hover.X, hover.Y))
		sec := ter.SectorAt(hover.X, hover.Y)
		ui.DrawMonoText(fmt.Sprintf("Pos (%6.1f,%6.1f, z=%4.1f)", hover.X, hover.Y, hover.Z), 18, y3, 13, row3Col)
		ui.DrawMonoText(fmt.Sprintf("| %-7s | %-6s | sec %2d", surf, slope, sec), 278, y3, 13, row3Col)
	} else {
		ui.DrawMonoText("Pos: outside map", 18, y3, 13, rl.NewColor(140, 160, 175, 255))
	}

	if detailed {
		sum := cfg.Telemetry.LiveSummary()
		y4, y5, y6 := topY+72, topY+93, topY+114
		rl.DrawLine(16, topY+68, 10+boxW-6, topY+68, rl.NewColor(55, 70, 88, 200))
		ui.DrawMonoText(
			fmt.Sprintf("Sim avg:%4.2f p95:%4.2f max:%5.1f[%-6s] | path:%4.2f phys:%4.2f comb:%4.2f econ:%4.2f",
				sum.SimAvgMS, sum.SimP95MS, sum.SimMaxMS, sum.SimMaxCulprit,
				sum.PathAvgMS, sum.PhysAvgMS, sum.CombatAvgMS, sum.EconAvgMS),
			18, y4, 12, rl.NewColor(168, 212, 248, 255),
		)
		ui.DrawMonoText(
			fmt.Sprintf("Frm avg:%4.1f p95:%4.1f max:%5.1f[%-6s] | shad:%4.1f 3D:%4.1f ovl:%4.1f ui:%4.1f",
				sum.FrameAvgMS, sum.FrameP95MS, sum.FrameMaxMS, sum.FrameMaxCulprit,
				sum.ShadowAvgMS, sum.Scene3DAvgMS, sum.OverlayAvgMS, sum.UIAvgMS),
			18, y5, 12, rl.NewColor(214, 214, 162, 255),
		)
		row6Col := rl.NewColor(164, 224, 186, 255)
		row6 := fmt.Sprintf("Heap:%5.1fMB GC:%4d | Spikes:%3d Anom:%3d Cmds:%4d | F9:Snapshot",
			sum.HeapMB, sum.NumGC, sum.SpikeCount, sum.AnomalyCount, sum.CommandCount)
		if sum.AnomalyCount > 0 && sum.LastAnomaly != "" {
			row6Col = rl.NewColor(255, 146, 114, 255)
			last := sum.LastAnomaly
			if len(last) > 52 {
				last = last[:52] + "..."
			}
			row6 = fmt.Sprintf("Heap:%4.0fMB GC:%d Anom:%d Spk:%d | %s",
				sum.HeapMB, sum.NumGC, sum.AnomalyCount, sum.SpikeCount, last)
		}
		ui.DrawMonoText(row6, 18, y6, 12, row6Col)
	}
}

func slopeLabel(s terrain.SlopeClass) string {
	switch s {
	case terrain.SlopeCliff:
		return "cliff"
	case terrain.SlopeSteep:
		return "steep"
	default:
		return "gentle"
	}
}
