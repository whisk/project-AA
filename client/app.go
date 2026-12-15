package client

import (
	"fmt"
	"math"
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/ai"
	"github.com/whisk/project-aa/client/render"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/telemetry"
	"github.com/whisk/project-aa/vec"
)

// AppConfig holds window, input, camera, simulation, sandbox, and screenshot options.
type AppConfig struct {
	Title           string
	Width           int32
	Height          int32
	InputMode          InputMode
	PitchDeg           float64
	InitialContourMode render.ContourMode
	ScreenshotPath     string
	ScreenshotTicks int
	HasCamOverride  bool
	CamX, CamY      float64
	CamZoom         float64

	// Optional authoritative simulation world (nil = static map viewer).
	World            *sim.World
	Sandbox          bool
	Spectator        bool // true in -ai-vs-ai windowed mode
	StartPaused      bool // true for human match mode so player can issue opening orders before clock runs
	SceneName        string
	ResetWorld       func() (*sim.World, error)
	OnBeforeStep     func(w *sim.World) float64 // runs attached AI players and returns AI step ms
	OnReset          func()                     // resets attached AI players when match restarts
	Telemetry        *telemetry.Session         // optional in-memory telemetry & crash/periodic dumper
	AIDebugProviders []ai.DebugProvider         // optional F1-F4/F7 AI diagnostic overlay providers
}

// sceneRenderer bundles the GPU renderers and executes the shared 2-pass directional-shadow
// and lit world rendering pipeline for both interactive windows and headless screenshots.
type sceneRenderer struct {
	tr *render.TerrainRenderer
	sm *render.ShadowMap
	ur *render.UnitRenderer
	br *render.BridgeRenderer
}

func newSceneRenderer(view sim.View) *sceneRenderer {
	tr := render.NewTerrainRenderer(view)
	sm := render.NewShadowMap(render.ShadowMapResolution)
	ur := render.NewUnitRenderer(tr.SunDir())
	ur.BindTerrainCue(tr)
	br := render.NewBridgeRenderer(tr.SunDir())
	br.BindTerrainCue(tr)
	return &sceneRenderer{tr: tr, sm: sm, ur: ur, br: br}
}

func (sr *sceneRenderer) rebuildTerrain(view sim.View) {
	mode := sr.tr.ContourMode()
	sr.tr.Unload()
	sr.tr = render.NewTerrainRenderer(view)
	sr.tr.SetContourMode(mode)
	sr.ur.BindTerrainCue(sr.tr)
	sr.br.BindTerrainCue(sr.tr)
}

func (sr *sceneRenderer) unload() {
	sr.br.Unload()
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
	sr.ur.SetAnimTime(timeSec)
	sMinX, sMinY, sMaxX, sMaxY := sr.sm.BeginPass(sr.tr.SunDir(), minX, minY, maxX, maxY, ter.WaterLevel+6.0)
	sr.tr.DrawShadowPass(view, sr.sm, sMinX, sMinY, sMaxX, sMaxY, orthoHeight, timeSec)
	sr.br.DrawShadowPass(sr.sm, ter, sMinX, sMinY, sMaxX, sMaxY)
	if len(items) > 0 {
		sr.ur.DrawShadowPass(sr.sm, ter, items, sMinX, sMinY, sMaxX, sMaxY)
	}
	sr.sm.EndPass()
}

// drawScene3D renders shaded terrain, units/structures/wrecks/rocks, translucent water, flags, and blast effects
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
	sr.ur.SetAnimTime(animTime)
	rlCam := cam.RaylibCamera()
	rl.ClearBackground(rl.NewColor(20, 26, 34, 255))

	cam.Begin3D()
	sr.tr.Draw(view, sr.sm, minX, minY, maxX, maxY, cam.OrthoHeight, animTime)
	sr.br.Draw(sr.sm, ter, minX, minY, maxX, maxY)
	if len(items) > 0 {
		sr.ur.Draw(sr.sm, ter, items, minX, minY, maxX, maxY)
	}
	sr.tr.DrawWater(sr.sm, rlCam.Position, minX, minY, maxX, maxY, animTime)
	sr.ur.DrawFlags(view, sr.sm, minX, minY, maxX, maxY, animTime)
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
	sr.tr.SetContourMode(cfg.InitialContourMode)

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
	var aiDebug aiDebugState
	snapModal := newSnapshotModal()
	defer snapModal.unload()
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

		var modalKeyAct snapshotModalAction
		var act FrameActions
		var hoverPos vec.Vec3
		var hoverOK bool
		escConsumed := false

		fbW := float64(rl.GetRenderWidth())
		fbH := float64(rl.GetRenderHeight())
		if fbW <= 0 {
			fbW = float64(rl.GetScreenWidth())
		}
		if fbH <= 0 {
			fbH = float64(rl.GetScreenHeight())
		}
		aspect := fbW / math.Max(1, fbH)

		// Reuse cached unit snapshots across non-step frames (60 fps vs 30 Hz sim / pause -> 0 allocs)
		if !snapsValid {
			refreshSnaps()
		}
		snapsPre := snapsBuf
		sel.prune(snapsPre)

		if snapModal.active {
			// Strict input isolation: while typing a snapshot comment, block all game/camera/debug hotkeys
			// while still draining native macOS trackpad tap-to-click events so modal buttons tap reliably.
			modalKeyAct = snapModal.handleInput(dt)
			act = input.UpdateModal()
			perf.update(dt)
		} else {
			if rl.IsKeyPressed(rl.KeyF5) {
				perfMode = (perfMode + 1) % 3
			}
			if rl.IsKeyPressed(rl.KeyI) &&
				!rl.IsKeyDown(rl.KeyLeftControl) && !rl.IsKeyDown(rl.KeyRightControl) &&
				!rl.IsKeyDown(rl.KeyLeftSuper) && !rl.IsKeyDown(rl.KeyRightSuper) &&
				!rl.IsKeyDown(rl.KeyLeftAlt) && !rl.IsKeyDown(rl.KeyRightAlt) {
				m := sr.tr.CycleContourMode()
				toastText = fmt.Sprintf("Isolines: %s", m.Label())
				toastTimer = 1.6
			}
			aiDebug.handleHotkeys()
			if rl.IsKeyPressed(rl.KeySlash) {
				showHelp = !showHelp
			}
			if showHelp && rl.IsKeyPressed(rl.KeyEscape) {
				showHelp = false
				escConsumed = true
			}
			if !escConsumed && hud.armedDefenceKey != "" && rl.IsKeyPressed(rl.KeyEscape) {
				hud.armedDefenceKey = ""
				escConsumed = true
			}
			perf.update(dt)

			act = input.Update(cam, dt)
			hoverPos, hoverOK = cam.PickTerrain(act.MouseFBX, act.MouseFBY, fbW, fbH, ter)

			// F9: Freeze exact world/client context & arm clean pre-modal screen capture!
			if rl.IsKeyPressed(rl.KeyF9) {
				if cfg.Telemetry == nil {
					toastText = "Snapshot unavailable (-no-log enabled)"
					toastTimer = 2.6
				} else {
					snapModal.arm(view, world, ter, cam, sr.tr, aiDebug, sel, &hud, snapsPre, act, hoverPos, hoverOK, paused, speedLevels[speedIdx], perfMode)
					paused = true
				}
			}
		}

		// Simulation controls (active pause, game speed, selection/orders, sandbox)
		stepOnce := false
		didStep := false
		frameSimMS := 0.0
		frameAIMS := 0.0
		frameSimSteps := 0
		if world != nil && !snapModal.isOpen() {
			if rl.IsKeyPressed(rl.KeySpace) {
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
					idleFacs := collectIdleFactories(snapsPre, playerTeam)
					hud.cycleIdleFactory(idleFacs, sel, cam)
				}
			}
			showTopBar := !cfg.Sandbox
			inTopBar := showTopBar && act.MouseScreenY <= topBarHeightPx
			minimapBlocked := false
			if showTopBar {
				minimapBlocked = minimap.HandleInput(world, snapsPre, sel, cam, act, float32(rl.GetScreenWidth()), topBarHeightPx, playerTeam, cfg.Spectator)
			}
			uiBlocked := inTopBar || minimapBlocked || uiHoveredLastFrame

			// Defence placement hotkeys (B = Gun Turret, N = Howitzer outside sandbox/spectator) & placement click handling
			if !cfg.Sandbox && !cfg.Spectator {
				if rl.IsKeyPressed(rl.KeyB) {
					hud.toggleDefence("gun_turret", sel)
				}
				if rl.IsKeyPressed(rl.KeyN) {
					hud.toggleDefence("howitzer_turret", sel)
				}
			}
			placementHandled := false
			if hud.armedDefenceKey != "" && !uiBlocked {
				if act.OrderClick {
					hud.armedDefenceKey = ""
					placementHandled = true
				} else if act.SelectClick && hoverOK {
					if ok, _ := world.CanPlaceDefence(playerTeam, hud.armedDefenceKey, hoverPos.XY()); ok {
						world.Enqueue(sim.Command{
							Kind:   sim.CmdBuildDefence,
							Player: playerTeam,
							Arg:    hud.armedDefenceKey,
							Target: hoverPos.XY(),
						})
						sel.setPing(hoverPos, rl.NewColor(84, 232, 134, 255))
						if !act.ShiftDown {
							hud.armedDefenceKey = ""
						}
					}
					placementHandled = true
				}
			}

			// Handle RTS selection, control groups, and A/G/S/H/F/J/right-click orders (works during active pause too!)
			if !cfg.Spectator {
				sel.handleInput(world, snapsPre, 1.0, cam, act, hoverPos, hoverOK, cfg.Sandbox, playerTeam, dt, escConsumed, uiBlocked || placementHandled)
				if !showHelp && sel.count() > 0 && !act.CtrlDown && !act.CmdDown && !act.AltDown {
					stanceTeam := playerTeam
					if cfg.Sandbox {
						stanceTeam = -1
					}
					if rl.IsKeyPressed(rl.KeyF) {
						stances := collectSelectedStances(snapsPre, sel, stanceTeam)
						enqueueCycleFireStance(world, stanceTeam, stances)
					}
					if rl.IsKeyPressed(rl.KeyJ) {
						stances := collectSelectedStances(snapsPre, sel, stanceTeam)
						enqueueCycleMoveStance(world, stanceTeam, stances)
					}
				}
			}

			if cfg.Sandbox {
				if hoverOK && !act.CtrlDown && !act.CmdDown && !act.AltDown {
					spawnTeam := sandbox.spawnTeam
					if act.ShiftDown {
						spawnTeam = 1 - spawnTeam
					}
					heading := 0.0
					if spawnTeam == 1 {
						heading = math.Pi
					}
					if rl.IsKeyPressed(rl.KeySix) {
						world.Enqueue(sim.Command{Kind: sim.CmdSandboxSpawn, Player: spawnTeam, Target: hoverPos.XY(), Arg: "long_range_artillery", Value: heading})
					}
					if rl.IsKeyPressed(rl.KeySeven) {
						world.Enqueue(sim.Command{Kind: sim.CmdSandboxSpawn, Player: spawnTeam, Target: hoverPos.XY(), Arg: "missile_launcher", Value: heading})
					}
					if rl.IsKeyPressed(rl.KeyEight) {
						world.Enqueue(sim.Command{Kind: sim.CmdSandboxSpawn, Player: spawnTeam, Target: hoverPos.XY(), Arg: "howitzer_turret", Value: heading})
					}
				}
				if nw := sandbox.handleInput(world, act, hoverPos, hoverOK, sel.count() > 0, cfg); nw != nil {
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
					sel.clear()
					hud.armedDefenceKey = ""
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
		renderItemsBuf = buildRenderItemsInto(renderItemsBuf[:0], view, snaps, alpha)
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
		if !snapModal.isOpen() {
			if sel.attackMoveArmed {
				drawAttackMoveReticle2D(act.MouseScreenX, act.MouseScreenY, rl.NewColor(248, 86, 78, 240))
			} else if sel.attackGroundArmed {
				drawAttackMoveReticle2D(act.MouseScreenX, act.MouseScreenY, rl.NewColor(255, 166, 56, 245))
			} else if sel.patrolArmed {
				drawAttackMoveReticle2D(act.MouseScreenX, act.MouseScreenY, rl.NewColor(74, 218, 242, 245))
			}
		}

		// 2D screen-space HP, recharge, factory countdown, construction & control-group overlays
		showAllHP := !snapModal.isOpen() && act.AltDown
		if len(snaps) > 0 {
			overlayTeam := 0
			if cfg.Sandbox {
				overlayTeam = -1
			}
			drawUnitStatusBars(snaps, alpha, cam, sel, showAllHP, overlayTeam)
		}
		ctrlDown := !snapModal.isOpen() && (rl.IsKeyDown(rl.KeyLeftControl) || rl.IsKeyDown(rl.KeyRightControl))
		drawBridgeStatusBars(ter, cam, hoverPos, hoverOK, ctrlDown || showAllHP)
		sel.drawBoxSelect2D()
		overlayMS := float64(time.Since(tOvl).Microseconds()) / 1000.0

		tUI := time.Now()
		uiCtx.BeginFrame(1.0)
		uiCtx.SyncInput(act.MouseScreenX, act.MouseScreenY, act.SelectClick, act.OrderClick, act.LeftDown)
		uiCtx.ShiftDown = !snapModal.isOpen() && act.ShiftDown
		// While the F9 modal is active, suppress pointer hover/clicks on background HUD widgets
		// and restore the live pointer state right before drawing the modal itself.
		modalMouseX, modalMouseY := uiCtx.MouseX, uiCtx.MouseY
		modalPressed, modalRight, modalDown := uiCtx.MousePressed, uiCtx.RightPressed, uiCtx.MouseDown
		if snapModal.active {
			uiCtx.MouseX, uiCtx.MouseY = -10000, -10000
			uiCtx.MousePressed, uiCtx.RightPressed, uiCtx.MouseDown = false, false, false
		}
		showTopBar := world != nil && !cfg.Sandbox
		topOffset := float32(0)
		if showTopBar {
			hud.drawTopBar(uiCtx, view, snaps, sel, cam, sr.tr, 0, paused, cfg.Spectator, &showHelp)
			topOffset = uiCtx.S(topBarHeightPx)
			drawDominationBanner(uiCtx, view, topOffset, animTime)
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
		if len(snaps) > 0 && !showHelp {
			tipTeam := 0
			if cfg.Sandbox || cfg.Spectator {
				tipTeam = -1
			}
			var dockWorld *sim.World
			if !cfg.Spectator {
				dockWorld = world
			}
			drawUnitHoverAndSelectionTooltip(uiCtx, dockWorld, view, snaps, alpha, hoverPos, hoverOK, cam, sel, topOffset, tipTeam)
		}

		if perfMode > 0 {
			perfTopY := int32(10)
			if showTopBar {
				perfTopY = int32(topOffset) + 8
			}
			drawPerfOverlay(view, world, ter, cam, sr.tr, input, hoverPos, hoverOK, cfg, paused, speedLevels[speedIdx], &sandbox, &perf, perfMode, perfTopY)
		}
		aiDebugTop := topOffset
		if perfMode == 1 {
			aiDebugTop += 84
		} else if perfMode >= 2 {
			aiDebugTop += 148
		}
		aiDebug.draw2D(uiCtx, view, ter, cam, cfg.AIDebugProviders, aiDebugTop)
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
			if drawMatchResultOverlay(uiCtx, view, 0) && !snapModal.isOpen() && cfg.ResetWorld != nil {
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
					hud.armedDefenceKey = ""
					paused = cfg.StartPaused
					awaitingMatchStart = cfg.StartPaused
					snapsValid = false
					accum = 0
					if pos, ok := DefaultHQCameraPos(ter, 0); ok {
						cam.X = pos.X
						cam.Y = pos.Y
						cam.Clamp()
					}
				}
			}
		}
		if showHelp {
			drawHelpPanel(uiCtx, cfg.Sandbox)
		}

		// Capture clean live screen BEFORE drawing the F9 comment modal on the trigger frame!
		skipFrameTelemetry := false
		if snapModal.armCapture {
			snapModal.captureScreenBeforeEndDrawing()
			skipFrameTelemetry = true
		} else if snapModal.active {
			uiCtx.MouseX, uiCtx.MouseY = modalMouseX, modalMouseY
			uiCtx.MousePressed, uiCtx.RightPressed, uiCtx.MouseDown = modalPressed, modalRight, modalDown
			btnAct := snapModal.draw(uiCtx)
			finalAct := modalKeyAct
			if finalAct == snapshotActionNone {
				finalAct = btnAct
			}
			switch finalAct {
			case snapshotActionSave:
				restorePaused := snapModal.wasPaused
				if jPath, _, err := snapModal.commit(cfg.Telemetry, world); err == nil {
					toastText = fmt.Sprintf("Saved snapshot: %s (+PNG)", jPath)
					toastTimer = 3.5
				} else {
					toastText = fmt.Sprintf("Snapshot failed: %v", err)
					toastTimer = 3.5
				}
				skipFrameTelemetry = true
				paused = restorePaused
			case snapshotActionCancel:
				restorePaused := snapModal.wasPaused
				snapModal.unload()
				paused = restorePaused
				toastText = "Snapshot canceled"
				toastTimer = 1.6
			}
		}

		uiHoveredLastFrame = uiCtx.ConsumedMouse
		uiMS := float64(time.Since(tUI).Microseconds()) / 1000.0
		rl.EndDrawing()

		if cfg.Telemetry != nil && !skipFrameTelemetry {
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
	sr.tr.SetContourMode(cfg.InitialContourMode)

	rt := rl.LoadRenderTexture(cfg.Width, cfg.Height)
	defer rl.UnloadRenderTexture(rt)

	ter := view.Terrain()
	aspect := float64(cfg.Width) / math.Max(1, float64(cfg.Height))
	minX, minY, maxX, maxY := cam.VisibleBounds(aspect)
	snaps := view.Units()
	renderItems := buildRenderItems(view, snaps, 1.0)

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
		drawUnitStatusBars(snaps, 1.0, cam, sel, false, 0)
	} else if len(snaps) > 0 {
		drawUnitStatusBars(snaps, 1.0, cam, nil, false, 0)
	}
	if world != nil && !cfg.Sandbox {
		uiCtx := ui.NewContext()
		uiCtx.BeginFrame(1.0)
		uiCtx.ScreenW = float32(cfg.Width)
		uiCtx.ScreenH = float32(cfg.Height)
		var hud hudState
		showHelp := false
		hud.drawTopBar(uiCtx, view, snaps, nil, cam, sr.tr, 0, false, cfg.Spectator, &showHelp)
		drawDominationBanner(uiCtx, view, uiCtx.S(topBarHeightPx), animTime)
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

func buildRenderItems(view sim.View, snaps []sim.UnitSnapshot, alpha float64) []render.UnitRenderItem {
	return buildRenderItemsInto(nil, view, snaps, alpha)
}

func buildRenderItemsInto(dst []render.UnitRenderItem, view sim.View, snaps []sim.UnitSnapshot, alpha float64) []render.UnitRenderItem {
	if len(snaps) == 0 {
		return dst[:0]
	}
	if cap(dst) < len(snaps) {
		dst = make([]render.UnitRenderItem, 0, len(snaps))
	} else {
		dst = dst[:0]
	}
	gd := view.GameData()
	items := dst
	for i := range snaps {
		u := &snaps[i]
		modelKey := u.TypeKey
		if gd != nil {
			if def, ok := gd.Units.Units[u.TypeKey]; ok {
				modelKey = def.EffectiveModelKey(u.TypeKey)
			}
		}
		pos := u.PrevPos.Lerp(u.Pos, alpha)
		rollProg := vec.Lerp(u.PrevRolloutProgress, u.RolloutProgress, alpha)
		if rollProg > 0 && rollProg < 0.999 && (u.RolloutOrigin.X != 0 || u.RolloutOrigin.Y != 0) {
			// Smoothly glide newly manufactured vehicles out from the open factory bay threshold
			bayStart := u.RolloutOrigin.Lerp(pos, 0.36)
			pos = bayStart.Lerp(pos, vec.Smoothstep(0.0, 1.0, rollProg))
		}
		items = append(items, render.UnitRenderItem{
			ID:                u.ID,
			ModelKey:          modelKey,
			Wreck:             u.Wreck,
			Rusty:             u.Rusty,
			Team:              u.Team,
			PartKind:          u.PartKind,
			Parts:             u.Parts,
			ShapeVariant:      u.ShapeVariant,
			Height:            u.Height,
			HalfExtents:       u.HalfExtents,
			Pos:               pos,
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
			WalkPhase:         vec.Lerp(u.PrevWalkPhase, u.WalkPhase, alpha),
			WalkBlend:         vec.Lerp(u.PrevWalkBlend, u.WalkBlend, alpha),
			Radius:            u.Radius,
			VZ:                u.VZ,
			Airborne:          u.Airborne,
			UnderConstruction: u.UnderConstruction,
			BuildProgress:     u.BuildProgress,
			DoorOpen:          vec.Lerp(u.PrevDoorOpen, u.DoorOpen, alpha),
			FallProgress:      vec.Lerp(u.PrevFallProgress, u.FallProgress, alpha),
		})
	}
	return items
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
