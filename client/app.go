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
	displayFPS   int
	displayMS    float64
	accumTime    float64
	initialized  bool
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
		p.accumTime = 0
	}
}

// AppConfig holds window, input, camera, simulation, sandbox, and screenshot options.
type AppConfig struct {
	Title           string
	Width           int32
	Height          int32
	InputMode       InputMode
	PitchDeg        float64
	ScreenshotPath  string
	ScreenshotTicks int
	HasCamOverride  bool
	CamX, CamY      float64
	CamZoom         float64

	// Optional authoritative simulation world (nil = static map viewer).
	World      *sim.World
	Sandbox    bool
	SceneName  string
	ResetWorld func() (*sim.World, error)
}

// sceneRenderer bundles the GPU renderers and executes the shared 2-pass directional-shadow
// and lit world rendering pipeline for both interactive windows and headless screenshots.
type sceneRenderer struct {
	tr *render.TerrainRenderer
	sm *render.ShadowMap
	ur *render.UnitRenderer
}

func newSceneRenderer(view sim.View) *sceneRenderer {
	tr := render.NewTerrainRenderer(view)
	sm := render.NewShadowMap(render.ShadowMapResolution)
	ur := render.NewUnitRenderer(tr.SunDir())
	ur.BindTerrainCue(tr)
	return &sceneRenderer{tr: tr, sm: sm, ur: ur}
}

func (sr *sceneRenderer) rebuildTerrain(view sim.View) {
	sr.tr.Unload()
	sr.tr = render.NewTerrainRenderer(view)
	sr.ur.BindTerrainCue(sr.tr)
}

func (sr *sceneRenderer) unload() {
	sr.ur.Unload()
	sr.sm.Unload()
	sr.tr.Unload()
}

// drawShadowPass renders solid casters into the directional shadow depth FBO.
// Callers must invoke this BEFORE BeginTextureMode (for offscreen captures) and Begin3D.
func (sr *sceneRenderer) drawShadowPass(
	ter *terrain.Terrain,
	items []render.UnitRenderItem,
	minX, minY, maxX, maxY, orthoHeight float64,
) {
	sMinX, sMinY, sMaxX, sMaxY := sr.sm.BeginPass(sr.tr.SunDir(), minX, minY, maxX, maxY, ter.WaterLevel+6.0)
	sr.tr.DrawShadowPass(sr.sm, sMinX, sMinY, sMaxX, sMaxY, orthoHeight)
	if len(items) > 0 {
		sr.ur.DrawShadowPass(sr.sm, ter, items, sMinX, sMinY, sMaxX, sMaxY)
	}
	sr.sm.EndPass()
}

// drawScene3D renders shaded terrain, units/wrecks/rocks, translucent water, and blast effects
// inside an active BeginDrawing or BeginTextureMode target.
func (sr *sceneRenderer) drawScene3D(
	view sim.View,
	cam *Camera,
	items []render.UnitRenderItem,
	minX, minY, maxX, maxY float64,
	alpha, waterTime float64,
) {
	ter := view.Terrain()
	rlCam := cam.RaylibCamera()
	rl.ClearBackground(rl.NewColor(20, 26, 34, 255))

	cam.Begin3D()
	sr.tr.Draw(view, sr.sm, minX, minY, maxX, maxY, cam.OrthoHeight)
	if len(items) > 0 {
		sr.ur.Draw(sr.sm, ter, items, minX, minY, maxX, maxY)
	}
	sr.tr.DrawWater(sr.sm, rlCam.Position, minX, minY, maxX, maxY, waterTime)
	drawBlastRings(view, alpha)
	cam.End3D()
}

// Run launches the raylib window (or hidden offscreen context in screenshot mode)
// and displays the map + live interpolated units using sim.View.
func Run(view sim.View, cfg AppConfig) error {
	if cfg.Width <= 0 {
		cfg.Width = 1280
	}
	if cfg.Height <= 0 {
		cfg.Height = 720
	}
	if cfg.Title == "" {
		cfg.Title = "rts-demo"
	}
	if cfg.PitchDeg <= 0 {
		cfg.PitchDeg = view.GameData().Physics.CameraPitchDeg
	}

	ter := view.Terrain()
	cam := NewCamera(ter.Width, ter.Height, cfg.PitchDeg)
	if cfg.HasCamOverride {
		cam.X = cfg.CamX
		cam.Y = cfg.CamY
		if cfg.CamZoom > 0 {
			cam.OrthoHeight = cfg.CamZoom
		}
		cam.Clamp()
	}

	if cfg.ScreenshotPath != "" {
		return runScreenshot(view, cam, cfg)
	}

	rl.SetTraceLogLevel(rl.LogWarning)
	rl.SetConfigFlags(rl.FlagWindowHighdpi | rl.FlagWindowResizable | rl.FlagMsaa4xHint | rl.FlagVsyncHint)
	rl.InitWindow(cfg.Width, cfg.Height, cfg.Title)
	defer rl.CloseWindow()
	installTrackpadMonitor()
	defer removeTrackpadMonitor()

	world := cfg.World
	if world != nil {
		view = world
	}
	defer func() {
		if world != nil && world != cfg.World {
			world.Destroy()
		}
	}()

	sr := newSceneRenderer(view)
	defer sr.unload()

	input := NewInputState(cfg.InputMode)
	uiCtx := ui.NewContext()
	sel := newSelectionState()
	showPerf := true // compact telemetry bar; toggleable with F5
	showHelp := false
	var perf perfStats

	paused := false
	speedLevels := []float64{0.5, 1.0, 1.5, 2.0, 3.0}
	speedIdx := 1 // default 1.0x
	var sandbox sandboxState
	accum := 0.0
	tickRate := float64(view.GameData().Physics.TickRate)
	if tickRate <= 0 {
		tickRate = 30.0
	}
	tickDt := 1.0 / tickRate

	for !rl.WindowShouldClose() {
		dt := float64(rl.GetFrameTime())
		if dt > 0.1 {
			dt = 0.1
		}

		if rl.IsKeyPressed(rl.KeyF5) {
			showPerf = !showPerf
		}
		if rl.IsKeyPressed(rl.KeySlash) {
			showHelp = !showHelp
		}
		escConsumed := false
		if showHelp && rl.IsKeyPressed(rl.KeyEscape) {
			showHelp = false
			escConsumed = true
		}
		perf.update(dt)

		act := input.Update(cam, dt)

		fbW := float64(rl.GetRenderWidth())
		fbH := float64(rl.GetRenderHeight())
		if fbW <= 0 {
			fbW = float64(rl.GetScreenWidth())
		}
		if fbH <= 0 {
			fbH = float64(rl.GetScreenHeight())
		}
		aspect := fbW / math.Max(1, fbH)

		hoverPos, hoverOK := cam.PickTerrain(act.MouseFBX, act.MouseFBY, fbW, fbH, ter)

		// Snapshot live units for selection/picking & prune dead entries
		snapsPre := view.Units()
		sel.prune(snapsPre)

		// Simulation controls (active pause, game speed, selection/orders, sandbox)
		stepOnce := false
		if world != nil {
			if rl.IsKeyPressed(rl.KeySpace) || rl.IsKeyPressed(rl.KeyP) {
				paused = !paused
			}
			if paused && rl.IsKeyPressed(rl.KeyPeriod) {
				stepOnce = true
			}
			if rl.IsKeyPressed(rl.KeyLeftBracket) && speedIdx > 0 {
				speedIdx--
			}
			if rl.IsKeyPressed(rl.KeyRightBracket) && speedIdx < len(speedLevels)-1 {
				speedIdx++
			}

			playerTeam := 0
			if cfg.Sandbox {
				playerTeam = sandbox.spawnTeam
			}
			// Handle RTS selection, control groups, and A/S/H/right-click orders (works during active pause too!)
			sel.handleInput(world, snapsPre, 1.0, cam, act, hoverPos, hoverOK, cfg.Sandbox, playerTeam, dt, escConsumed)

			if cfg.Sandbox {
				if nw := sandbox.handleInput(world, act, hoverPos, hoverOK, sel.count() > 0, cfg); nw != nil {
					world.Destroy()
					world = nw
					view = world
					ter = view.Terrain()
					sr.rebuildTerrain(view)
					sel.clear()
					accum = 0
				}
			}

			if stepOnce {
				world.Step()
				accum = 0
			} else if !paused {
				accum += dt * speedLevels[speedIdx]
				// Cap catch-up steps per frame so a momentary pause never spirals (up to 8 at 3x speed)
				for steps := 0; accum >= tickDt && steps < 8; steps++ {
					world.Step()
					accum -= tickDt
				}
			}
		}

		alpha := 1.0
		if world != nil && !paused {
			alpha = vec.Clamp(accum/tickDt, 0.0, 1.0)
		}

		minX, minY, maxX, maxY := cam.VisibleBounds(aspect)
		snaps := view.Units()
		sel.prune(snaps)
		renderItems := buildRenderItems(snaps, alpha)

		rl.BeginDrawing()
		sr.drawShadowPass(ter, renderItems, minX, minY, maxX, maxY, cam.OrthoHeight)
		sr.drawScene3D(view, cam, renderItems, minX, minY, maxX, maxY, alpha, rl.GetTime())

		// Always-on-top 2D screen-space tactical overlays: path traces, queued legs, corner brackets, click pings
		sel.drawOverlays2D(ter, snaps, alpha, cam)
		if sel.attackMoveArmed {
			drawAttackMoveReticle2D(act.MouseScreenX, act.MouseScreenY)
		}

		// 2D screen-space HP bars (damaged or selected units; Alt shows all living units)
		showAllHP := rl.IsKeyDown(rl.KeyLeftAlt) || rl.IsKeyDown(rl.KeyRightAlt)
		if len(snaps) > 0 {
			drawUnitStatusBars(snaps, alpha, cam, sel, showAllHP)
		}
		sel.drawBoxSelect2D()

		uiCtx.BeginFrame(1.0)
		if paused && world != nil {
			pw := uiCtx.S(118)
			ph := uiCtx.S(28)
			uiCtx.Badge(ui.R((uiCtx.ScreenW-pw)*0.5, uiCtx.S(14), pw, ph), "PAUSED", rl.NewColor(210, 62, 54, 225), rl.RayWhite)
		}

		if showPerf {
			drawPerfOverlay(view, world, ter, cam, sr.tr, input, hoverPos, hoverOK, cfg, paused, speedLevels[speedIdx], &sandbox, &perf)
		}
		drawHelpHintBadge(uiCtx, showHelp)
		if showHelp {
			drawHelpPanel(uiCtx, cfg.Sandbox)
		}
		rl.EndDrawing()
	}

	return nil
}

func runScreenshot(view sim.View, cam *Camera, cfg AppConfig) error {
	world := cfg.World
	if world != nil {
		view = world
		for i := 0; i < cfg.ScreenshotTicks; i++ {
			world.Step()
		}
	}

	rl.SetTraceLogLevel(rl.LogWarning)
	rl.SetConfigFlags(rl.FlagWindowHidden | rl.FlagMsaa4xHint)
	rl.InitWindow(cfg.Width, cfg.Height, cfg.Title)
	defer rl.CloseWindow()

	sr := newSceneRenderer(view)
	defer sr.unload()

	rt := rl.LoadRenderTexture(cfg.Width, cfg.Height)
	defer rl.UnloadRenderTexture(rt)

	ter := view.Terrain()
	aspect := float64(cfg.Width) / math.Max(1, float64(cfg.Height))
	minX, minY, maxX, maxY := cam.VisibleBounds(aspect)
	snaps := view.Units()
	renderItems := buildRenderItems(snaps, 1.0)

	// Pass 1: Shadow depth pass BEFORE binding offscreen color target rt
	sr.drawShadowPass(ter, renderItems, minX, minY, maxX, maxY, cam.OrthoHeight)

	// Pass 2: Main shaded & shadowed scene pass into rt
	rl.BeginTextureMode(rt)
	sr.drawScene3D(view, cam, renderItems, minX, minY, maxX, maxY, 1.0, float64(cfg.ScreenshotTicks)/30.0+1.2)
	if (cfg.SceneName == "path" || cfg.SceneName == "path_wild" || cfg.SceneName == "path_city" || cfg.SceneName == "path_maze" || cfg.SceneName == "path_huge") && len(snaps) > 0 {
		sel := newSelectionState()
		for i := range snaps {
			if snaps[i].Kind.IsSelectable() && snaps[i].Order.Kind != sim.OrderNone {
				sel.selected[snaps[i].ID] = true
			}
		}
		sel.drawOverlays2D(ter, snaps, 1.0, cam)
		drawUnitStatusBars(snaps, 1.0, cam, sel, false)
	}
	rl.EndTextureMode()

	img := rl.LoadImageFromTexture(rt.Texture)
	defer rl.UnloadImage(img)
	rl.ImageFlipVertical(img)
	if !rl.ExportImage(*img, cfg.ScreenshotPath) {
		return fmt.Errorf("failed to export screenshot to %s", cfg.ScreenshotPath)
	}
	return nil
}

func drawAttackMoveReticle2D(mx, my float32) {
	c := rl.NewVector2(mx, my)
	shadow := rl.NewColor(10, 14, 18, 180)
	red := rl.NewColor(248, 86, 78, 240)
	rl.DrawRing(c, 8.5, 11.5, 0, 360, 24, shadow)
	rl.DrawRing(c, 9.2, 10.8, 0, 360, 24, red)
	const gap, outer float32 = 5.0, 14.0
	rl.DrawLineEx(rl.NewVector2(mx-outer, my), rl.NewVector2(mx-gap, my), 1.8, red)
	rl.DrawLineEx(rl.NewVector2(mx+gap, my), rl.NewVector2(mx+outer, my), 1.8, red)
	rl.DrawLineEx(rl.NewVector2(mx, my-outer), rl.NewVector2(mx, my-gap), 1.8, red)
	rl.DrawLineEx(rl.NewVector2(mx, my+gap), rl.NewVector2(mx, my+outer), 1.8, red)
}

func buildRenderItems(snaps []sim.UnitSnapshot, alpha float64) []render.UnitRenderItem {
	if len(snaps) == 0 {
		return nil
	}
	items := make([]render.UnitRenderItem, len(snaps))
	for i := range snaps {
		u := &snaps[i]
		items[i] = render.UnitRenderItem{
			Kind:         unitKindFor(u.TypeKey, u.Wreck),
			Team:         u.Team,
			PartKind:     u.PartKind,
			Parts:        u.Parts,
			ShapeVariant: u.ShapeVariant,
			Height:       u.Height,
			HalfExtents:  u.HalfExtents,
			Pos:          u.PrevPos.Lerp(u.Pos, alpha),
			Z:            vec.Lerp(u.PrevZ, u.Z, alpha),
			Angle:        lerpAngle(u.PrevAngle, u.Angle, alpha),
			TurretAngle:  lerpAngle(u.PrevTurretAngle, u.TurretAngle, alpha),
			Pitch:        vec.Lerp(u.PrevPitch, u.Pitch, alpha),
			Roll:         vec.Lerp(u.PrevRoll, u.Roll, alpha),
			SuspZ:        vec.Lerp(u.PrevSuspZ, u.SuspZ, alpha),
			SuspPitch:    vec.Lerp(u.PrevSuspPitch, u.SuspPitch, alpha),
			SuspRoll:     vec.Lerp(u.PrevSuspRoll, u.SuspRoll, alpha),
			Scale:        vec.Lerp(u.PrevScale, u.Scale, alpha),
			Radius:       u.Radius,
			VZ:           u.VZ,
			Airborne:     u.Airborne,
		}
	}
	return items
}

func unitKindFor(typeKey string, wreck bool) render.UnitKind {
	switch typeKey {
	case "heavy_tank", "super_heavy_tank":
		if wreck {
			return render.UnitWreckHeavy
		}
		return render.UnitHeavyTank
	case "medium_tank", "artillery":
		if wreck {
			return render.UnitWreckMedium
		}
		return render.UnitMediumTank
	default:
		if wreck {
			return render.UnitWreckLight
		}
		return render.UnitLightTank
	}
}

func lerpAngle(a, b, t float64) float64 {
	diff := b - a
	for diff > math.Pi {
		diff -= 2 * math.Pi
	}
	for diff < -math.Pi {
		diff += 2 * math.Pi
	}
	return a + diff*t
}

func drawBlastRings(view sim.View, alpha float64) {
	blasts := view.RecentBlasts()
	if len(blasts) == 0 {
		return
	}
	curTick := float64(view.Tick()) + alpha
	maxAge := float64(view.GameData().Physics.TickRate) * 0.55
	if maxAge <= 1 {
		maxAge = 16
	}
	for _, b := range blasts {
		age := curTick - float64(b.Tick)
		dur := maxAge
		if b.InWater {
			dur = maxAge * 1.45
		}
		if age < 0 || age > dur {
			continue
		}
		t := age / dur
		if b.InWater {
			// Water explosion plume or cliff-plunge entry splash: expanding white/cyan surface wave rings + spray column
			surfY := float32(b.Z) + 0.08
			ring1R := float32(0.9 + b.Radius*0.72*t)
			a1 := uint8(vec.Clamp(1.0-t, 0, 1) * 235)
			pos := rl.NewVector3(float32(b.Pos.X), surfY, float32(b.Pos.Y))
			rl.DrawCylinderWires(pos, ring1R, ring1R, 0.08, 28, rl.NewColor(225, 246, 255, a1))
			if t > 0.14 {
				t2 := (t - 0.14) / 0.86
				ring2R := float32(0.7 + b.Radius*0.50*t2)
				a2 := uint8(vec.Clamp(1.0-t2, 0, 1) * 185)
				rl.DrawCylinderWires(pos, ring2R, ring2R, 0.06, 24, rl.NewColor(168, 224, 248, a2))
			}
			// Parabolic rising & collapsing water plume column
			plumeEnd := 0.62
			peakH := 5.8
			baseR := 2.4
			if b.SplashOnly {
				plumeEnd = 0.48
				peakH = vec.Clamp(b.Radius*0.55, 1.8, 4.2)
				baseR = vec.Clamp(b.Radius*0.26, 0.9, 1.8)
			}
			if t < plumeEnd {
				u := t / plumeEnd
				arc := 4.0 * u * (1.0 - u) // smooth 0 -> 1 -> 0 vertical fountain arc
				colH := float32(math.Max(0.25, peakH*arc))
				colRBot := float32(baseR * (0.65 + 0.55*u))
				colRTop := float32(baseR * (0.28 + 0.45*u))
				pa := uint8(vec.Clamp((1.0-u*0.85)*195, 0, 210))
				rl.DrawCylinder(pos, colRTop, colRBot, colH, 14, rl.NewColor(224, 245, 255, pa))
				capPos := rl.NewVector3(float32(b.Pos.X), surfY+colH, float32(b.Pos.Y))
				rl.DrawSphere(capPos, colRTop*1.25, rl.NewColor(242, 252, 255, uint8(float64(pa)*0.9)))
			}
			continue
		}

		r := float32(1.5 + b.Radius*t)
		a := uint8(vec.Clamp(1.0-t, 0, 1) * 235)
		pos := rl.NewVector3(float32(b.Pos.X), float32(b.Z)+0.35, float32(b.Pos.Y))
		rl.DrawCylinderWires(pos, r, r, 0.25, 28, rl.NewColor(255, 195, 75, a))
		if t < 0.35 {
			fa := uint8((1.0 - t/0.35) * 180)
			rl.DrawSphere(pos, float32(2.2+t*6.0), rl.NewColor(255, 155, 50, fa))
		}
	}
}

func drawUnitStatusBars(snaps []sim.UnitSnapshot, alpha float64, cam *Camera, sel *selectionState, showAll bool) {
	rlCam := cam.RaylibCamera()
	for i := range snaps {
		u := &snaps[i]
		if !u.Kind.IsAlive() {
			continue
		}
		isSel := sel != nil && sel.isSelected(u.ID)
		damaged := u.HP < u.MaxHP-0.5
		if !damaged && !u.Sinking && !isSel && !showAll {
			continue
		}
		rect := unitScreenRect(u, alpha, rlCam, cam, 9.0)

		barW := int32(28)
		if u.Radius >= 2.5 {
			barW = 42
		}
		barH := int32(4)
		bx := int32(rect.X+rect.W*0.5) - barW/2
		by := int32(rect.Y) - barH - 5

		if (damaged || isSel || showAll) && u.MaxHP > 0 {
			frac := float32(vec.Clamp(u.HP/u.MaxHP, 0, 1))
			col := rl.NewColor(80, 225, 95, 235)
			if frac < 0.35 {
				col = rl.NewColor(245, 72, 64, 235)
			} else if frac < 0.65 {
				col = rl.NewColor(245, 198, 60, 235)
			}
			rl.DrawRectangle(bx-1, by-1, barW+2, barH+2, rl.NewColor(10, 14, 18, 210))
			rl.DrawRectangle(bx, by, int32(float32(barW)*frac), barH, col)
		}
		if u.Sinking {
			by2 := by + barH + 2
			frac := float32(vec.Clamp(1.0-u.SinkProgress, 0, 1))
			rl.DrawRectangle(bx-1, by2-1, barW+2, 4, rl.NewColor(10, 14, 18, 210))
			rl.DrawRectangle(bx, by2, int32(float32(barW)*frac), 2, rl.NewColor(70, 185, 255, 240))
		}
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
) {
	boxW := int32(656)
	boxH := int32(76)
	if world == nil {
		boxW = 540
	} else if cfg.Sandbox {
		boxW = 730
	}
	rl.DrawRectangle(10, 10, boxW, boxH, rl.NewColor(12, 16, 22, 196))
	rl.DrawRectangleLines(10, 10, boxW, boxH, rl.NewColor(70, 86, 104, 215))

	fps := perf.displayFPS
	ms := perf.displayMS
	if !perf.initialized {
		fps = int(rl.GetFPS())
		ms = float64(rl.GetFrameTime()) * 1000.0
	}

	// Row 1: Fixed pixel X-columns + fixed-width monospace renderer -> zero horizontal jitter
	const y1, y2, y3 int32 = 17, 38, 59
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
		}
	} else {
		ui.DrawMonoText(fmt.Sprintf("| Chunks %3d/%-3d (LOD %d)", tr.VisibleChunks, tr.TotalChunks, tr.ActiveLOD), 166, y1, 13, rl.RayWhite)
		ui.DrawMonoText(fmt.Sprintf("| Map %dx%d", ter.Width, ter.Height), 392, y1, 13, rl.NewColor(195, 215, 235, 255))
	}

	// Row 2: Camera & input state at fixed columns
	row2Col := rl.NewColor(185, 205, 225, 255)
	ui.DrawMonoText(fmt.Sprintf("Input: %-8s (F6)", in.Active), 18, y2, 13, row2Col)
	ui.DrawMonoText(fmt.Sprintf("| Zoom %4.0f", cam.OrthoHeight), 208, y2, 13, row2Col)
	ui.DrawMonoText(fmt.Sprintf("| Pitch %2.0fd", cam.PitchDeg), 316, y2, 13, row2Col)
	ui.DrawMonoText("| F5:Hide  ?:Help", 430, y2, 13, rl.NewColor(150, 185, 220, 255))

	// Row 3: Terrain cursor readout at fixed columns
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
}

func drawHelpHintBadge(ctx *ui.Context, showHelp bool) {
	bw := ctx.S(84)
	bh := ctx.S(24)
	r := ui.R(ctx.ScreenW-bw-ctx.S(12), ctx.S(10), bw, bh)
	bg := rl.NewColor(16, 22, 30, 185)
	fg := rl.NewColor(195, 215, 235, 255)
	if showHelp {
		bg = rl.NewColor(54, 128, 196, 225)
		fg = rl.RayWhite
	}
	ctx.Badge(r, "? Help", bg, fg)
}

func drawHelpPanel(ctx *ui.Context, sandbox bool) {
	pw := ctx.S(540)
	ph := ctx.S(350)
	if sandbox {
		ph = ctx.S(440)
	}
	panel := ui.R((ctx.ScreenW-pw)*0.5, (ctx.ScreenH-ph)*0.5, pw, ph)
	ctx.Panel(panel)

	// Header
	ctx.Label(panel.X+ctx.S(18), panel.Y+ctx.S(14), "CONTROLS & HOTKEYS", 17, ctx.Style.TextPrimary)
	ctx.Label(panel.X+panel.W-ctx.S(154), panel.Y+ctx.S(17), "[?] or [Esc] to close", 12, ctx.Style.TextMuted)
	rl.DrawLine(int32(panel.X+ctx.S(14)), int32(panel.Y+ctx.S(40)), int32(panel.X+panel.W-ctx.S(14)), int32(panel.Y+ctx.S(40)), ctx.Style.PanelBorder)

	type helpRow struct {
		key  string
		desc string
	}
	drawSection := func(y float32, title string, rows []helpRow) float32 {
		ctx.Label(panel.X+ctx.S(18), y, title, 13, rl.NewColor(110, 190, 255, 255))
		y += ctx.S(20)
		for _, r := range rows {
			ctx.Label(panel.X+ctx.S(26), y, r.key, 13, rl.NewColor(246, 216, 126, 255))
			ctx.Label(panel.X+ctx.S(200), y, r.desc, 13, ctx.Style.TextPrimary)
			y += ctx.S(19)
		}
		return y + ctx.S(8)
	}

	y := panel.Y + ctx.S(50)
	y = drawSection(y, "SELECTION & ORDERS", []helpRow{
		{"Left-Click / Drag", "Select unit or box-select squad (Shift adds/toggles)"},
		{"Double-Click Unit", "Select all on-screen units of same type"},
		{"Right-Click", "Move to ground or attack enemy (Shift queues)"},
		{"A / S / H", "Attack-Move / Stop / Hold Position"},
		{"Ctrl+0..9 / 0..9", "Assign / recall control group (double-tap centers)"},
		{"Alt (hold) / Esc", "Show all HP bars / Cancel or clear selection"},
	})

	y = drawSection(y, "CAMERA & SIMULATION", []helpRow{
		{"Arrow Keys / Edge", "Pan camera (Trackpad: 2-finger scroll / Option+drag)"},
		{"Scroll / + / -", "Zoom around cursor (Trackpad: Option+scroll)"},
		{"Space or P / .", "Active Pause / Single-step while paused"},
		{"[ / ]", "Decrease / increase sim speed (0.5x .. 3.0x)"},
		{"F5 / F6", "Toggle telemetry bar / Switch Mouse vs Trackpad"},
	})

	if sandbox {
		drawSection(y, "SANDBOX TOOLS", []helpRow{
			{"1 / 2 / 3 / 4", "Spawn Light / Medium / Heavy tank / Boulder"},
			{"T / X / B", "Toggle team (Blue/Red) / Detonate blast / Brake all"},
			{"C / R", "Clear all units / Reset current scene"},
		})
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
