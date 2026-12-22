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
	ctx *ui.Context,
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
	topOffset float32,
) ui.Rect {
	if ctx == nil {
		return ui.Rect{}
	}
	detailed := perfMode >= 2 && cfg.Telemetry != nil

	fps := perf.displayFPS
	ms := perf.displayMS
	if !perf.initialized {
		fps = int(rl.GetFPS())
		ms = float64(rl.GetFrameTime()) * 1000.0
	}

	var rows [][]ui.MonoSegment

	// Row 1: FPS, tick/speed or chunks, entity counts, backend/LOD, sandbox team or anomaly tag
	row1 := []ui.MonoSegment{
		{Text: fmt.Sprintf("FPS %3d (%4.1fms)", fps, ms), Color: rl.RayWhite},
	}
	if world != nil {
		living, wrecks := world.UnitCount()
		state := fmt.Sprintf("%3.1fx", gameSpeed)
		if paused {
			state = "PAUSE"
		}
		row1 = append(row1,
			ui.MonoSegment{Text: fmt.Sprintf("| Tick %6d [%-5s]", view.Tick(), state), Color: rl.RayWhite},
			ui.MonoSegment{Text: fmt.Sprintf("| U:%3d W:%3d", living, wrecks), Color: rl.RayWhite},
			ui.MonoSegment{Text: fmt.Sprintf("| %s LOD%d", view.BackendName(), tr.ActiveLOD), Color: rl.NewColor(195, 215, 235, 255)},
		)
		if cfg.Sandbox && sandbox != nil {
			teamCol := rl.NewColor(120, 195, 255, 255)
			if sandbox.spawnTeam == 1 {
				teamCol = rl.NewColor(255, 130, 120, 255)
			}
			row1 = append(row1, ui.MonoSegment{Text: fmt.Sprintf("[%s]", sandbox.teamLabel()), Color: teamCol})
		} else if cfg.Telemetry != nil {
			sum := cfg.Telemetry.LiveSummary()
			if sum.AnomalyCount > 0 {
				row1 = append(row1, ui.MonoSegment{Text: fmt.Sprintf("ANOM:%d", sum.AnomalyCount), Color: rl.NewColor(255, 118, 92, 255)})
			} else {
				row1 = append(row1, ui.MonoSegment{Text: "F5:More", Color: rl.NewColor(135, 165, 195, 255)})
			}
		}
	} else {
		row1 = append(row1,
			ui.MonoSegment{Text: fmt.Sprintf("| Chunks %3d/%-3d (LOD %d)", tr.VisibleChunks, tr.TotalChunks, tr.ActiveLOD), Color: rl.RayWhite},
			ui.MonoSegment{Text: fmt.Sprintf("| Map %dx%d", ter.Width, ter.Height), Color: rl.NewColor(195, 215, 235, 255)},
		)
	}
	rows = append(rows, row1)

	// Row 2: Input mode, zoom, pitch, sim/AI timings
	row2Col := rl.NewColor(185, 205, 225, 255)
	row2 := []ui.MonoSegment{
		{Text: fmt.Sprintf("Input: %-8s (F6)", in.Active), Color: row2Col},
		{Text: fmt.Sprintf("| Zoom %4.0f", cam.OrthoHeight), Color: row2Col},
		{Text: fmt.Sprintf("| Pitch %2.0fd", cam.PitchDeg), Color: row2Col},
	}
	if world != nil {
		row2 = append(row2, ui.MonoSegment{Text: fmt.Sprintf("| Sim %4.2fms AI %4.2fms", perf.displaySimMS, perf.displayAIMS), Color: rl.NewColor(150, 195, 235, 255)})
	} else {
		row2 = append(row2, ui.MonoSegment{Text: "| F5:Hide  ?:Help", Color: rl.NewColor(150, 185, 220, 255)})
	}
	rows = append(rows, row2)

	// Row 3: Cursor world coordinates & terrain cell
	row3Col := rl.NewColor(150, 228, 170, 255)
	if hoverOK {
		surf := ter.SurfaceAt(hover.X, hover.Y).Name
		slope := slopeLabel(ter.SlopeClassAt(hover.X, hover.Y))
		sec := ter.SectorAt(hover.X, hover.Y)
		rows = append(rows, []ui.MonoSegment{
			{Text: fmt.Sprintf("Pos (%6.1f,%6.1f, z=%4.1f)", hover.X, hover.Y, hover.Z), Color: row3Col},
			{Text: fmt.Sprintf("| %-7s | %-6s | sec %2d", surf, slope, sec), Color: row3Col},
		})
	} else {
		rows = append(rows, []ui.MonoSegment{
			{Text: "Pos: outside map", Color: rl.NewColor(140, 160, 175, 255)},
		})
	}

	dividerAfter := -1
	if detailed {
		dividerAfter = 2
		sum := cfg.Telemetry.LiveSummary()
		rows = append(rows,
			[]ui.MonoSegment{{
				Text: fmt.Sprintf("Sim avg:%4.2f p95:%4.2f max:%5.1f[%-6s] | path:%4.2f phys:%4.2f comb:%4.2f econ:%4.2f",
					sum.SimAvgMS, sum.SimP95MS, sum.SimMaxMS, sum.SimMaxCulprit,
					sum.PathAvgMS, sum.PhysAvgMS, sum.CombatAvgMS, sum.EconAvgMS),
				Color: rl.NewColor(168, 212, 248, 255),
				Size:  12,
			}},
			[]ui.MonoSegment{{
				Text: fmt.Sprintf("Frm avg:%4.1f p95:%4.1f max:%5.1f[%-6s] | shad:%4.1f 3D:%4.1f ovl:%4.1f ui:%4.1f",
					sum.FrameAvgMS, sum.FrameP95MS, sum.FrameMaxMS, sum.FrameMaxCulprit,
					sum.ShadowAvgMS, sum.Scene3DAvgMS, sum.OverlayAvgMS, sum.UIAvgMS),
				Color: rl.NewColor(214, 214, 162, 255),
				Size:  12,
			}},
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
		rows = append(rows, []ui.MonoSegment{{Text: row6, Color: row6Col, Size: 12}})
	}

	return ctx.MonoPanel(ui.AnchorTopLeft, topOffset, rows, dividerAfter)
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
