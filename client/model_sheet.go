package client

import (
	"fmt"
	"math"
	"strings"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/render"
	"github.com/whisk/project-aa/client/render/models"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// RunModelSheet renders an offscreen lit + shadowed contact sheet of all registered 3D models
// in client/render/models (optionally filtered by substring filter) so Model Design agents can
// visually inspect meshes, collision-radius rings, team palettes, and 2D HUD icons in one command.
func RunModelSheet(outPath, filter string, width, height int32, gd *data.GameData) error {
	if width <= 0 {
		width = 1440
	}
	if height <= 0 {
		height = 960
	}
	all := models.All()
	var specs []models.Spec
	filt := strings.ToLower(strings.TrimSpace(filter))
	for _, s := range all {
		if filt == "" || strings.Contains(strings.ToLower(s.Key), filt) || strings.Contains(strings.ToLower(s.Title), filt) {
			specs = append(specs, s)
		}
	}
	if len(specs) == 0 {
		return fmt.Errorf("no registered models matched filter %q", filter)
	}

	// Build a clean flat studio terrain stage so directional shadows cast crisply onto a neutral floor
	const stageW, stageH = 256, 256
	heights := make([]float32, stageW*stageH)
	for i := range heights {
		heights[i] = 6.0
	}
	sw, sh := stageW/mapfmt.SurfaceCellSize, stageH/mapfmt.SurfaceCellSize
	surfaces := make([]uint8, sw*sh)
	sectorGrid := make([]int16, sw*sh)
	for i := range sectorGrid {
		sectorGrid[i] = -1
	}

	cols := int(math.Ceil(math.Sqrt(float64(len(specs)) * 1.35)))
	if cols < 1 {
		cols = 1
	}
	rows := (len(specs) + cols - 1) / cols
	cellSpacing := 20.0
	startX := float64(stageW)*0.5 - float64(cols-1)*cellSpacing*0.5
	startY := float64(stageH)*0.5 - float64(rows-1)*cellSpacing*0.5

	var flagSectors []mapfmt.SectorSpec
	for idx, sp := range specs {
		c := idx % cols
		r := idx / cols
		wx := startX + float64(c)*cellSpacing
		wy := startY + float64(r)*cellSpacing
		if sp.Category == models.CategoryFlag {
			flagSectors = append(flagSectors, mapfmt.SectorSpec{
				ID:         0,
				Name:       "Flag",
				HomePlayer: 0,
				HasFlag:    true,
				FlagPos:    vec.V2(wx, wy),
				CenterPos:  vec.V2(wx, wy),
			})
		}
	}

	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "model_sheet_stage",
			Width:      stageW,
			Height:     stageH,
			MaxHeight:  64.0,
			WaterLevel: 2.0,
			Biome:      "temperate",
			Sectors:    flagSectors,
		},
		Heights:    heights,
		Surfaces:   surfaces,
		SectorGrid: sectorGrid,
	}
	ter := terrain.New(pkg, gd)
	view := sim.NewStaticView(ter, gd)

	var items []render.UnitRenderItem
	type labelInfo struct {
		spec   models.Spec
		pos    vec.Vec2
		radius float64
	}
	var labels []labelInfo

	for idx, sp := range specs {
		c := idx % cols
		r := idx / cols
		pos := vec.V2(startX+float64(c)*cellSpacing, startY+float64(r)*cellSpacing)
		rad := sp.DefaultRadius
		if gd != nil {
			if uDef, ok := gd.Units.Units[sp.Key]; ok && uDef.Radius > 0 {
				rad = uDef.Radius
			}
		}
		if rad <= 0 {
			rad = 2.0
		}
		labels = append(labels, labelInfo{spec: sp, pos: pos, radius: rad})

		if sp.Category == models.CategoryFlag {
			continue // drawn by ur.DrawFlags via flagSectors
		}

		it := render.UnitRenderItem{
			ModelKey:    sp.Key,
			Team:        0,
			PartKind:    sim.PartAssembled,
			Parts:       sim.MaskAllTankParts,
			Pos:         pos,
			Z:           6.0,
			Angle:       -0.45,
			TurretAngle: 0.25,
			Scale:       1.0,
			Radius:      rad,
			DoorOpen:    0.45, // show bay doors half-open for structure inspection
		}
		switch sp.Key {
		case "rock":
			it.PartKind = sim.PartRockOutcrop
			it.Height = sp.DefaultHeight
		case "building":
			it.PartKind = sim.PartBuilding
			it.HalfExtents = vec.V2(rad, rad*0.82)
			it.Height = sp.DefaultHeight
		case "ruin":
			it.PartKind = sim.PartRuin
			it.HalfExtents = vec.V2(rad, rad*0.85)
			it.Height = sp.DefaultHeight
		case "foundation":
			it.PartKind = sim.PartFoundation
			it.HalfExtents = vec.V2(rad, rad*0.85)
			it.Height = sp.DefaultHeight
		case "bush":
			it.PartKind = sim.PartBush
			it.Height = sp.DefaultHeight
		case "reeds":
			it.PartKind = sim.PartReeds
			it.Height = sp.DefaultHeight
		case "wall":
			it.PartKind = sim.PartWall
			it.HalfExtents = vec.V2(rad, 0.85)
			it.Height = sp.DefaultHeight
		case "fence":
			it.PartKind = sim.PartFence
			it.HalfExtents = vec.V2(rad, 0.50)
			it.Height = sp.DefaultHeight
		case "tank_trap":
			it.PartKind = sim.PartTankTrap
			it.Height = sp.DefaultHeight
		case "fuel_tank":
			it.PartKind = sim.PartFuelTank
			it.Height = sp.DefaultHeight
		case "radio_mast":
			it.PartKind = sim.PartRadioMast
			it.Height = sp.DefaultHeight
		case "cargo_prop":
			it.PartKind = sim.PartCargoProp
			it.HalfExtents = vec.V2(rad, rad*0.48)
			it.Height = sp.DefaultHeight
		case "tree":
			it.PartKind = sim.PartTree
			it.Height = sp.DefaultHeight
		case "scrap_debris":
			it.PartKind = sim.PartScrapA
			it.Radius = 1.2
		}
		items = append(items, it)
	}

	rl.SetTraceLogLevel(rl.LogWarning)
	rl.SetConfigFlags(rl.FlagWindowHidden | rl.FlagMsaa4xHint)
	rl.InitWindow(width, height, "rts-demo — model sheet")
	defer rl.CloseWindow()
	ui.InitFonts()
	defer ui.UnloadFonts()

	sr := newSceneRenderer(view)
	defer sr.unload()

	rt := rl.LoadRenderTexture(width, height)
	defer rl.UnloadRenderTexture(rt)

	aspect := float64(width) / math.Max(1, float64(height))
	spanW := float64(cols)*cellSpacing + 18.0
	spanH := float64(rows)*cellSpacing + 22.0
	orthoH := math.Max(spanH, spanW/aspect)
	cam := NewCamera(stageW, stageH, 63.0)
	cam.X = float64(stageW) * 0.5
	cam.Y = float64(stageH)*0.5 + 2.0
	cam.OrthoHeight = vec.Clamp(orthoH, 26.0, 220.0)

	minX, minY, maxX, maxY := cam.VisibleBounds(aspect)
	sr.drawShadowPass(view, ter, cam, items, minX, minY, maxX, maxY, cam.OrthoHeight, 1.2)

	rl.BeginTextureMode(rt)
	sr.drawScene3D(view, cam, items, minX, minY, maxX, maxY, 1.0, 1.2)

	// Draw collision-radius reference rings in 3D so Model Design agents can verify physical footprint fit
	cam.Begin3D()
	for _, lb := range labels {
		rl.DrawCylinderWires(
			rl.NewVector3(float32(lb.pos.X), 6.08, float32(lb.pos.Y)),
			float32(lb.radius), float32(lb.radius), 0.04, 28,
			rl.NewColor(88, 226, 255, 165),
		)
	}
	cam.End3D()

	// Overlay 2D title banner, model key labels, radius readouts, and 2D HUD icons
	uiCtx := ui.NewContext()
	uiCtx.BeginFrame(1.0)
	uiCtx.ScreenW = float32(width)
	uiCtx.ScreenH = float32(height)
	header := ui.R(0, 0, float32(width), 34)
	uiCtx.Panel(header)
	uiCtx.BoldLabel(14, 8, fmt.Sprintf("MODEL DESIGN SHEET  (%d registered models)", len(specs)), 15, ui.TeamAccent(0))

	rlCam := cam.RaylibCamera()
	for _, lb := range labels {
		sp := rl.GetWorldToScreen(rl.NewVector3(float32(lb.pos.X), 6.0, float32(lb.pos.Y+cellSpacing*0.36)), rlCam)
		tag := fmt.Sprintf("%s  [r=%.1f]", lb.spec.Key, lb.radius)
		sz := ui.MeasureTextBold(tag, 12)
		bw := sz.X + 34
		bx := sp.X - bw*0.5
		by := sp.Y - 6
		card := ui.R(bx, by, bw, 22)
		rl.DrawRectangle(int32(card.X), int32(card.Y), int32(card.W), int32(card.H), rl.NewColor(12, 16, 22, 218))
		rl.DrawRectangleLines(int32(card.X), int32(card.Y), int32(card.W), int32(card.H), rl.NewColor(68, 88, 112, 220))
		uiCtx.UnitIcon(ui.R(bx+4, by+2, 18, 18), lb.spec.Key, ui.TeamAccent(0))
		ui.DrawTextBold(tag, bx+26, by+4, 12, rl.RayWhite)
	}
	rl.EndTextureMode()

	img := rl.LoadImageFromTexture(rt.Texture)
	defer rl.UnloadImage(img)
	rl.ImageFlipVertical(img)
	if !rl.ExportImage(*img, outPath) {
		return fmt.Errorf("failed to export model sheet to %s", outPath)
	}
	return nil
}
