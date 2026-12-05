package client

import (
	"fmt"
	"math"
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/render"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/telemetry"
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
	World        *sim.World
	Sandbox      bool
	Spectator    bool // true in -ai-vs-ai windowed mode
	StartPaused  bool // true for human match mode so player can issue opening orders before clock runs
	SceneName    string
	ResetWorld   func() (*sim.World, error)
	OnBeforeStep func(w *sim.World) float64 // runs attached AI players and returns AI step ms
	OnReset      func()                     // resets attached AI players when match restarts
	Telemetry    *telemetry.Session         // optional in-memory telemetry & crash/periodic dumper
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
	view sim.View,
	ter *terrain.Terrain,
	cam *Camera,
	items []render.UnitRenderItem,
	minX, minY, maxX, maxY, orthoHeight, timeSec float64,
) {
	sr.tr.SetCameraPitch(cam.PitchDeg)
	sr.ur.SetCameraPitch(cam.PitchDeg)
	sMinX, sMinY, sMaxX, sMaxY := sr.sm.BeginPass(sr.tr.SunDir(), minX, minY, maxX, maxY, ter.WaterLevel+6.0)
	sr.tr.DrawShadowPass(view, sr.sm, sMinX, sMinY, sMaxX, sMaxY, orthoHeight, timeSec)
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
	alpha, animTime float64,
) {
	ter := view.Terrain()
	sr.tr.SetCameraPitch(cam.PitchDeg)
	sr.ur.SetCameraPitch(cam.PitchDeg)
	rlCam := cam.RaylibCamera()
	rl.ClearBackground(rl.NewColor(20, 26, 34, 255))

	cam.Begin3D()
	sr.tr.Draw(view, sr.sm, minX, minY, maxX, maxY, cam.OrthoHeight, animTime)
	if len(items) > 0 {
		sr.ur.Draw(sr.sm, ter, items, minX, minY, maxX, maxY)
	}
	sr.tr.DrawWater(sr.sm, rlCam.Position, minX, minY, maxX, maxY, animTime)
	sr.tr.DrawFlags(view, sr.sm, minX, minY, maxX, maxY, animTime)
	render.DrawProjectiles(view, ter, alpha, minX, minY, maxX, maxY)
	render.DrawShots(view, alpha, minX, minY, maxX, maxY)
	render.DrawBlasts(view, alpha)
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
	rl.SetExitKey(0) // Esc is used in-game to cancel help/placement/selection, never to silently quit!
	defer rl.CloseWindow()
	ui.InitFonts()
	defer ui.UnloadFonts()
	installTrackpadMonitor()
	defer removeTrackpadMonitor()

	world := cfg.World
	if world != nil {
		view = world
	}
	defer func() {
		if cfg.Telemetry != nil && world != nil {
			cfg.Telemetry.SetFinalState(world)
		}
		if world != nil && world != cfg.World {
			world.Destroy()
		}
	}()

	sr := newSceneRenderer(view)
	defer sr.unload()

	minimap := newMinimapWidget(view)
	defer minimap.Unload()

	input := NewInputState(cfg.InputMode)
	uiCtx := ui.NewContext()
	sel := newSelectionState()
	var hud hudState
	uiHoveredLastFrame := false
	perfMode := 0 // 0 = off, 1 = compact, 2 = detailed subsystem breakdown (cycled with F5)
	if cfg.Sandbox || world == nil {
		perfMode = 1
	}
	showHelp := false
	var perf perfStats
	var toastText string
	var toastTimer float64

	// Reusable per-frame buffers eliminating ~15-30 MB/s of GC churn across 60 fps frames.
	var snapsBuf []sim.UnitSnapshot
	var renderItemsBuf []render.UnitRenderItem
	snapsValid := false
	refreshSnaps := func() {
		if world != nil {
			snapsBuf = world.FillUnits(snapsBuf[:0])
		} else {
			snapsBuf = view.Units()
		}
		snapsValid = true
	}

	paused := cfg.StartPaused
	awaitingMatchStart := cfg.StartPaused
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
		tFrameStart := time.Now()
		dt := float64(rl.GetFrameTime())
		if dt > 0.1 {
			dt = 0.1
		}
		if toastTimer > 0 {
			toastTimer -= dt
			if toastTimer < 0 {
				toastTimer = 0
			}
		}

		if rl.IsKeyPressed(rl.KeyF5) {
			perfMode = (perfMode + 1) % 3
		}
		if rl.IsKeyPressed(rl.KeyF9) && cfg.Telemetry != nil {
			if world != nil {
				cfg.Telemetry.SetFinalState(world)
			}
			if path, err := cfg.Telemetry.SaveNamedSnapshot("manual_f9"); err == nil {
				toastText = fmt.Sprintf("Saved debug snapshot: %s", path)
				toastTimer = 3.2
			} else {
				toastText = fmt.Sprintf("Snapshot failed: %v", err)
				toastTimer = 3.2
			}
		}
		if rl.IsKeyPressed(rl.KeySlash) {
			showHelp = !showHelp
		}
		escConsumed := false
		if showHelp && rl.IsKeyPressed(rl.KeyEscape) {
			showHelp = false
			escConsumed = true
		}
		if !escConsumed && hud.buildTurretArmed && rl.IsKeyPressed(rl.KeyEscape) {
			hud.buildTurretArmed = false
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

		// Reuse cached unit snapshots across non-step frames (60 fps vs 30 Hz sim / pause -> 0 allocs)
		if !snapsValid {
			refreshSnaps()
		}
		snapsPre := snapsBuf
		sel.prune(snapsPre)

		// Simulation controls (active pause, game speed, selection/orders, sandbox)
		stepOnce := false
		didStep := false
		frameSimMS := 0.0
		frameAIMS := 0.0
		frameSimSteps := 0
		if world != nil {
			if rl.IsKeyPressed(rl.KeySpace) || rl.IsKeyPressed(rl.KeyP) {
				paused = !paused
				if !paused {
					awaitingMatchStart = false
				}
			}
			if paused && ((cfg.Sandbox && rl.IsKeyPressed(rl.KeyPeriod)) || (!cfg.Sandbox && rl.IsKeyPressed(rl.KeySemicolon))) {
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
			if !cfg.Sandbox && !cfg.Spectator {
				if rl.IsKeyPressed(rl.KeyPeriod) {
					idleFacs, _ := collectIdleLists(snapsPre, playerTeam)
					hud.cycleIdleFactory(idleFacs, sel, cam)
				}
				if rl.IsKeyPressed(rl.KeyComma) {
					_, idleUnits := collectIdleLists(snapsPre, playerTeam)
					hud.cycleIdleUnit(idleUnits, sel, cam, act.ShiftDown)
				}
			}
			showTopBar := !cfg.Sandbox
			inTopBar := showTopBar && act.MouseScreenY <= topBarHeightPx
			minimapBlocked := false
			if showTopBar {
				minimapBlocked = minimap.HandleInput(world, snapsPre, sel, cam, act, float32(rl.GetScreenWidth()), topBarHeightPx, playerTeam, cfg.Spectator)
			}
			uiBlocked := inTopBar || minimapBlocked || uiHoveredLastFrame

			// Phase 1 Turret placement hotkey (B outside sandbox/spectator) & placement click handling
			if !cfg.Sandbox && !cfg.Spectator && rl.IsKeyPressed(rl.KeyB) {
				hud.buildTurretArmed = !hud.buildTurretArmed
				if hud.buildTurretArmed {
					sel.attackMoveArmed = false
					sel.attackGroundArmed = false
				}
			}
			placementHandled := false
			if hud.buildTurretArmed && !uiBlocked {
				if act.OrderClick {
					hud.buildTurretArmed = false
					placementHandled = true
				} else if act.SelectClick && hoverOK {
					if ok, _ := world.CanPlaceDefence(playerTeam, "gun_turret", hoverPos.XY()); ok {
						world.Enqueue(sim.Command{
							Kind:   sim.CmdBuildDefence,
							Player: playerTeam,
							Arg:    "gun_turret",
							Target: hoverPos.XY(),
						})
						sel.setPing(hoverPos, rl.NewColor(84, 232, 134, 255))
						if !act.ShiftDown {
							hud.buildTurretArmed = false
						}
					}
					placementHandled = true
				}
			}

			// Handle RTS selection, control groups, and A/G/S/H/right-click orders (works during active pause too!)
			if !cfg.Spectator {
				sel.handleInput(world, snapsPre, 1.0, cam, act, hoverPos, hoverOK, cfg.Sandbox, playerTeam, dt, escConsumed, uiBlocked || placementHandled)
			}

			if cfg.Sandbox {
				if nw := sandbox.handleInput(world, act, hoverPos, hoverOK, sel.count() > 0, cfg); nw != nil {
					world.Destroy()
					world = nw
					view = world
					ter = view.Terrain()
					sr.rebuildTerrain(view)
					minimap.Rebuild(view)
					sel.clear()
					hud.buildTurretArmed = false
					snapsValid = false
					accum = 0
				}
			}

			stepSimTick := func() {
				var aiMS float64
				if cfg.OnBeforeStep != nil {
					aiMS = cfg.OnBeforeStep(world)
				}
				t0 := time.Now()
				world.Step()
				simMS := float64(time.Since(t0).Microseconds()) / 1000.0
				perf.recordSim(simMS, aiMS)
				frameSimMS += simMS
				frameAIMS += aiMS
				frameSimSteps++
				if cfg.Telemetry != nil {
					cfg.Telemetry.RecordSimTick(world, aiMS)
				}
			}
			if stepOnce {
				stepSimTick()
				didStep = true
				accum = 0
			} else if !paused {
				accum += dt * speedLevels[speedIdx]
				// Cap catch-up steps per frame so a momentary pause never spirals (up to 6 at 3x speed)
				for steps := 0; accum >= tickDt && steps < 6; steps++ {
					stepSimTick()
					didStep = true
					accum -= tickDt
				}
			}
		}

		alpha := 1.0
		if world != nil && !paused {
			alpha = vec.Clamp(accum/tickDt, 0.0, 1.0)
		}

		minX, minY, maxX, maxY := cam.VisibleBounds(aspect)
		if didStep || !snapsValid {
			refreshSnaps()
			sel.prune(snapsBuf)
		}
		snaps := snapsBuf
		renderItemsBuf = buildRenderItemsInto(renderItemsBuf[:0], snaps, alpha)
		renderItems := renderItemsBuf

		animTime := rl.GetTime()
		rl.BeginDrawing()
		tShad := time.Now()
		sr.drawShadowPass(view, ter, cam, renderItems, minX, minY, maxX, maxY, cam.OrthoHeight, animTime)
		shadowMS := float64(time.Since(tShad).Microseconds()) / 1000.0

		t3D := time.Now()
		sr.drawScene3D(view, cam, renderItems, minX, minY, maxX, maxY, alpha, animTime)
		scene3DMS := float64(time.Since(t3D).Microseconds()) / 1000.0

		// Always-on-top 2D screen-space tactical overlays: flag captures, turret ghost, range ring, path/rally traces, brackets, pings
		tOvl := time.Now()
		drawFlagCaptureOverlays2D(view, ter, cam)
		if world != nil && !cfg.Sandbox {
			hud.drawTurretPlacement2D(view, ter, cam, hoverPos, hoverOK, 0)
		}
		sel.drawOverlays2D(ter, view.GameData(), snaps, alpha, cam)
		if sel.attackMoveArmed {
			drawAttackMoveReticle2D(act.MouseScreenX, act.MouseScreenY, rl.NewColor(248, 86, 78, 240))
		} else if sel.attackGroundArmed {
			drawAttackMoveReticle2D(act.MouseScreenX, act.MouseScreenY, rl.NewColor(255, 166, 56, 245))
		}

		// 2D screen-space HP & construction bars (damaged/selected/constructing units; Alt shows all living units)
		showAllHP := act.AltDown
		if len(snaps) > 0 {
			drawUnitStatusBars(snaps, alpha, cam, sel, showAllHP)
		}
		sel.drawBoxSelect2D()
		overlayMS := float64(time.Since(tOvl).Microseconds()) / 1000.0

		tUI := time.Now()
		uiCtx.BeginFrame(1.0)
		uiCtx.SyncInput(act.MouseScreenX, act.MouseScreenY, act.SelectClick, act.OrderClick, act.LeftDown)
		uiCtx.ShiftDown = act.ShiftDown
		showTopBar := world != nil && !cfg.Sandbox
		topOffset := float32(0)
		if showTopBar {
			hud.drawTopBar(uiCtx, view, snaps, sel, cam, 0, paused, cfg.Spectator, &showHelp)
			topOffset = uiCtx.S(topBarHeightPx)
			if awaitingMatchStart && paused && view.Tick() == 0 {
				if drawOpeningPauseBanner(uiCtx, topOffset, 0) {
					paused = false
					awaitingMatchStart = false
				}
			}
			mmRect := minimap.Draw(uiCtx, view, snaps, cam, aspect, topOffset)
			if !cfg.Spectator {
				hud.drawFactoryPopup(uiCtx, world, view, snaps, sel, cam, 0, topOffset, mmRect)
			}
		} else if paused && world != nil {
			pw := uiCtx.S(118)
			ph := uiCtx.S(28)
			uiCtx.Badge(ui.R((uiCtx.ScreenW-pw)*0.5, uiCtx.S(14), pw, ph), "PAUSED", rl.NewColor(210, 62, 54, 225), rl.RayWhite)
		}

		if perfMode > 0 {
			perfTopY := int32(10)
			if showTopBar {
				perfTopY = int32(topOffset) + 8
			}
			drawPerfOverlay(view, world, ter, cam, sr.tr, input, hoverPos, hoverOK, cfg, paused, speedLevels[speedIdx], &sandbox, &perf, perfMode, perfTopY)
		}
		if toastTimer > 0 && toastText != "" {
			sz := ui.MeasureTextBold(toastText, 13)
			tw := sz.X + uiCtx.S(24)
			th := uiCtx.S(26)
			r := ui.R((uiCtx.ScreenW-tw)*0.5, uiCtx.ScreenH-th-uiCtx.S(16), tw, th)
			uiCtx.Panel(r)
			uiCtx.CenteredBoldLabel(r, toastText, 13, rl.NewColor(126, 236, 168, 255))
		}
		if !showTopBar {
			drawHelpHintBadge(uiCtx, showHelp)
		}
		if showTopBar && view.Winner() >= 0 {
			if drawMatchResultOverlay(uiCtx, view, 0) && cfg.ResetWorld != nil {
				if nw, err := cfg.ResetWorld(); err == nil && nw != nil {
					if cfg.Telemetry != nil {
						cfg.Telemetry.SetFinalState(world)
						cfg.Telemetry.ResetForNewMatch(0)
					}
					world.Destroy()
					world = nw
					view = world
					ter = view.Terrain()
					sr.rebuildTerrain(view)
					minimap.Rebuild(view)
					if cfg.OnReset != nil {
						cfg.OnReset()
					}
					sel.clear()
					hud.buildTurretArmed = false
					paused = cfg.StartPaused
					awaitingMatchStart = cfg.StartPaused
					snapsValid = false
					accum = 0
					if len(ter.Meta.HQs) > 0 {
						cam.X = ter.Meta.HQs[0].Pos.X + 16
						cam.Y = ter.Meta.HQs[0].Pos.Y
						cam.Clamp()
					}
				}
			}
		}
		if showHelp {
			drawHelpPanel(uiCtx, cfg.Sandbox)
		}
		uiHoveredLastFrame = uiCtx.ConsumedMouse
		uiMS := float64(time.Since(tUI).Microseconds()) / 1000.0
		rl.EndDrawing()

		if cfg.Telemetry != nil {
			totalMS := float64(time.Since(tFrameStart).Microseconds()) / 1000.0
			cfg.Telemetry.RecordFrame(telemetry.FrameProfile{
				Tick:         view.Tick(),
				TotalMS:      totalMS,
				ShadowMS:     shadowMS,
				Scene3DMS:    scene3DMS,
				OverlayMS:    overlayMS,
				UIMS:         uiMS,
				SimMS:        frameSimMS,
				AIMS:         frameAIMS,
				SimSteps:     frameSimSteps,
				VisibleItems: len(renderItems),
				OrthoHeight:  cam.OrthoHeight,
			})
		}
	}

	return nil
}

func runScreenshot(view sim.View, cam *Camera, cfg AppConfig) error {
	world := cfg.World
	if world != nil {
		view = world
		for i := 0; i < cfg.ScreenshotTicks; i++ {
			if cfg.OnBeforeStep != nil {
				cfg.OnBeforeStep(world)
			}
			world.Step()
		}
	}

	rl.SetTraceLogLevel(rl.LogWarning)
	rl.SetConfigFlags(rl.FlagWindowHidden | rl.FlagMsaa4xHint)
	rl.InitWindow(cfg.Width, cfg.Height, cfg.Title)
	defer rl.CloseWindow()
	ui.InitFonts()
	defer ui.UnloadFonts()

	sr := newSceneRenderer(view)
	defer sr.unload()

	rt := rl.LoadRenderTexture(cfg.Width, cfg.Height)
	defer rl.UnloadRenderTexture(rt)

	ter := view.Terrain()
	aspect := float64(cfg.Width) / math.Max(1, float64(cfg.Height))
	minX, minY, maxX, maxY := cam.VisibleBounds(aspect)
	snaps := view.Units()
	renderItems := buildRenderItems(snaps, 1.0)

	animTime := float64(cfg.ScreenshotTicks)/30.0 + 1.2
	// Pass 1: Shadow depth pass BEFORE binding offscreen color target rt
	sr.drawShadowPass(view, ter, cam, renderItems, minX, minY, maxX, maxY, cam.OrthoHeight, animTime)

	// Pass 2: Main shaded & shadowed scene pass into rt
	rl.BeginTextureMode(rt)
	sr.drawScene3D(view, cam, renderItems, minX, minY, maxX, maxY, 1.0, animTime)
	drawFlagCaptureOverlays2D(view, ter, cam)
	if (cfg.SceneName == "path" || cfg.SceneName == "path_wild" || cfg.SceneName == "path_city" || cfg.SceneName == "path_maze" || cfg.SceneName == "path_huge") && len(snaps) > 0 {
		sel := newSelectionState()
		for i := range snaps {
			if snaps[i].Kind.IsSelectable() && snaps[i].Order.Kind != sim.OrderNone {
				sel.selected[snaps[i].ID] = true
			}
		}
		sel.drawOverlays2D(ter, view.GameData(), snaps, 1.0, cam)
		drawUnitStatusBars(snaps, 1.0, cam, sel, false)
	} else if len(snaps) > 0 {
		drawUnitStatusBars(snaps, 1.0, cam, nil, false)
	}
	if world != nil && !cfg.Sandbox {
		uiCtx := ui.NewContext()
		uiCtx.BeginFrame(1.0)
		uiCtx.ScreenW = float32(cfg.Width)
		uiCtx.ScreenH = float32(cfg.Height)
		var hud hudState
		showHelp := false
		hud.drawTopBar(uiCtx, view, snaps, nil, cam, 0, false, cfg.Spectator, &showHelp)
		mm := newMinimapWidget(view)
		defer mm.Unload()
		mm.Draw(uiCtx, view, snaps, cam, aspect, uiCtx.S(topBarHeightPx))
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

func drawAttackMoveReticle2D(mx, my float32, col rl.Color) {
	c := rl.NewVector2(mx, my)
	shadow := rl.NewColor(10, 14, 18, 180)
	rl.DrawRing(c, 8.5, 11.5, 0, 360, 24, shadow)
	rl.DrawRing(c, 9.2, 10.8, 0, 360, 24, col)
	const gap, outer float32 = 5.0, 14.0
	rl.DrawLineEx(rl.NewVector2(mx-outer, my), rl.NewVector2(mx-gap, my), 1.8, col)
	rl.DrawLineEx(rl.NewVector2(mx+gap, my), rl.NewVector2(mx+outer, my), 1.8, col)
	rl.DrawLineEx(rl.NewVector2(mx, my-outer), rl.NewVector2(mx, my-gap), 1.8, col)
	rl.DrawLineEx(rl.NewVector2(mx, my+gap), rl.NewVector2(mx, my+outer), 1.8, col)
}

func buildRenderItems(snaps []sim.UnitSnapshot, alpha float64) []render.UnitRenderItem {
	return buildRenderItemsInto(nil, snaps, alpha)
}

func buildRenderItemsInto(dst []render.UnitRenderItem, snaps []sim.UnitSnapshot, alpha float64) []render.UnitRenderItem {
	if len(snaps) == 0 {
		return dst[:0]
	}
	if cap(dst) < len(snaps) {
		dst = make([]render.UnitRenderItem, 0, len(snaps))
	} else {
		dst = dst[:0]
	}
	items := dst
	for i := range snaps {
		u := &snaps[i]
		// HQs and sector factories are rendered via TerrainRenderer.drawMapMarkers with dedicated meshes
		if u.Kind == sim.EntityStructure && (u.TypeKey == "hq" || u.TypeKey == "factory") {
			continue
		}
		items = append(items, render.UnitRenderItem{
			Kind:              unitKindFor(u.TypeKey, u.Wreck),
			Team:              u.Team,
			PartKind:          u.PartKind,
			Parts:             u.Parts,
			ShapeVariant:      u.ShapeVariant,
			Height:            u.Height,
			HalfExtents:       u.HalfExtents,
			Pos:               u.PrevPos.Lerp(u.Pos, alpha),
			Z:                 vec.Lerp(u.PrevZ, u.Z, alpha),
			Angle:             lerpAngle(u.PrevAngle, u.Angle, alpha),
			TurretAngle:       lerpAngle(u.PrevTurretAngle, u.TurretAngle, alpha),
			Pitch:             vec.Lerp(u.PrevPitch, u.Pitch, alpha),
			Roll:              vec.Lerp(u.PrevRoll, u.Roll, alpha),
			SuspZ:             vec.Lerp(u.PrevSuspZ, u.SuspZ, alpha),
			SuspPitch:         vec.Lerp(u.PrevSuspPitch, u.SuspPitch, alpha),
			SuspRoll:          vec.Lerp(u.PrevSuspRoll, u.SuspRoll, alpha),
			Scale:             vec.Lerp(u.PrevScale, u.Scale, alpha),
			Recoil:            vec.Lerp(u.PrevRecoil, u.Recoil, alpha),
			Recoil2:           vec.Lerp(u.PrevRecoil2, u.Recoil2, alpha),
			Radius:            u.Radius,
			VZ:                u.VZ,
			Airborne:          u.Airborne,
			UnderConstruction: u.UnderConstruction,
			BuildProgress:     u.BuildProgress,
		})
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
	case "artillery":
		if wreck {
			return render.UnitWreckArtillery
		}
		return render.UnitArtillery
	case "gun_turret":
		if wreck {
			return render.UnitWreckMedium
		}
		return render.UnitGunTurret
	case "medium_tank":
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

func drawUnitStatusBars(snaps []sim.UnitSnapshot, alpha float64, cam *Camera, sel *selectionState, showAll bool) {
	rlCam := cam.RaylibCamera()
	for i := range snaps {
		u := &snaps[i]
		if !u.Kind.IsAlive() || u.Indestructible {
			continue
		}
		isSel := sel != nil && sel.isSelected(u.ID)
		damaged := u.HP < u.MaxHP-0.5
		if !damaged && !u.Sinking && !u.UnderConstruction && !isSel && !showAll {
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

		if (damaged || isSel || showAll || u.UnderConstruction) && u.MaxHP > 0 {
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
		if u.UnderConstruction {
			by2 := by + barH + 2
			frac := float32(vec.Clamp(u.BuildProgress, 0, 1))
			rl.DrawRectangle(bx-1, by2-1, barW+2, 4, rl.NewColor(10, 14, 18, 220))
			rl.DrawRectangle(bx, by2, int32(float32(barW)*frac), 2, rl.NewColor(84, 224, 248, 245))
		} else if u.Sinking {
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

	// Row 1: Fixed pixel X-columns + fixed-width monospace renderer -> zero horizontal jitter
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

	// Row 2: Camera, sim/AI tick time & input state at fixed columns
	row2Col := rl.NewColor(185, 205, 225, 255)
	ui.DrawMonoText(fmt.Sprintf("Input: %-8s (F6)", in.Active), 18, y2, 13, row2Col)
	ui.DrawMonoText(fmt.Sprintf("| Zoom %4.0f", cam.OrthoHeight), 208, y2, 13, row2Col)
	ui.DrawMonoText(fmt.Sprintf("| Pitch %2.0fd", cam.PitchDeg), 316, y2, 13, row2Col)
	if world != nil {
		ui.DrawMonoText(fmt.Sprintf("| Sim %4.2fms AI %4.2fms", perf.displaySimMS, perf.displayAIMS), 430, y2, 13, rl.NewColor(150, 195, 235, 255))
	} else {
		ui.DrawMonoText("| F5:Hide  ?:Help", 430, y2, 13, rl.NewColor(150, 185, 220, 255))
	}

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

	// Rows 4-6 (Detailed mode): Subsystem breakdown, p95/max spikes, GC, anomalies & F9 dump hint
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
	ph := ctx.S(392)
	if sandbox {
		ph = ctx.S(482)
	}
	panel := ui.R((ctx.ScreenW-pw)*0.5, (ctx.ScreenH-ph)*0.5, pw, ph)
	ctx.Panel(panel)

	// Header
	ctx.BoldLabel(panel.X+ctx.S(18), panel.Y+ctx.S(12), "CONTROLS & HOTKEYS", 17, ctx.Style.TextPrimary)
	ctx.Label(panel.X+panel.W-ctx.S(154), panel.Y+ctx.S(15), "[?] or [Esc] to close", 12, ctx.Style.TextMuted)
	rl.DrawLine(int32(panel.X+ctx.S(14)), int32(panel.Y+ctx.S(40)), int32(panel.X+panel.W-ctx.S(14)), int32(panel.Y+ctx.S(40)), ctx.Style.PanelBorder)

	type helpRow struct {
		key  string
		desc string
	}
	drawSection := func(y float32, title string, rows []helpRow) float32 {
		ctx.BoldLabel(panel.X+ctx.S(18), y, title, 13, rl.NewColor(110, 190, 255, 255))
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
		{"Left-Click / Drag", "Select unit, HQ/Factory, or box-select squad"},
		{"Double-Click Unit", "Select all on-screen units of same type"},
		{"Right-Click", "Move / Attack enemy / Set factory rally point"},
		{"A / G / S / H / B", "Attack-Move / Attack-Ground / Stop / Hold / Turret"},
		{". / , (Shift+,)", "Cycle idle factory / Cycle idle unit (select all idle)"},
		{"Ctrl+0..9 / 0..9", "Assign / recall control group (double-tap centers)"},
		{"Alt (hold) / Esc", "Show all HP bars / Cancel or clear selection"},
	})

	y = drawSection(y, "CAMERA & SIMULATION", []helpRow{
		{"Arrow Keys / Edge", "Pan camera (Trackpad: 2-finger scroll / Option+drag)"},
		{"Scroll / + / -", "Zoom around cursor (Trackpad: Option+scroll)"},
		{"V / Q, E / M", "Cycle/tilt camera (60°..80°) / Cycle minimap size"},
		{"Space or P / ;", "Active Pause / Single-step while paused (Sandbox: .)"},
		{"[ / ]", "Decrease / increase sim speed (0.5x .. 3.0x)"},
		{"F5 / F6 / F9", "Cycle telemetry / Mouse vs Trackpad / Save debug log"},
	})

	if sandbox {
		drawSection(y, "SANDBOX TOOLS", []helpRow{
			{"1 / 2 / 3 / 4 / 5", "Light / Med / Heavy / Boulder / Artillery"},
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
