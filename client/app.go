package client

import (
	"fmt"
	"math"
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/ai"
	"github.com/whisk/project-aa/client/render"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/mapgen"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/telemetry"
	"github.com/whisk/project-aa/vec"
)

// AppConfig holds window, input, camera, simulation, sandbox, and screenshot options.
type AppConfig struct {
	Title              string
	Width              int32
	Height             int32
	InputMode          InputMode
	PitchDeg           float64
	InitialContourMode render.ContourMode
	UIScale            float32 // 0 = default/persisted (clamped 0.75..2.0)
	InitialScreen      string  // "", "start", "setup", "settings", "results", "match"
	ScreenshotPath     string
	ScreenshotTicks    int
	HasCamOverride     bool
	CamX, CamY         float64
	CamZoom            float64

	// Optional authoritative simulation world (nil = static map viewer).
	World            *sim.World
	PlayerTeam       int    // 0 = Blue (default), 1 = Red
	MapName          string // displayed in results & setup screens
	Seed             int64  // match seed
	Sandbox          bool
	Spectator        bool // true in -ai-vs-ai / replay windowed mode
	StartPaused      bool // true for human match mode so player can issue opening orders before clock runs
	SceneName        string
	ResetWorld       func() (*sim.World, error)
	OnBeforeStep     func(w *sim.World) float64 // runs attached AI players and returns AI step ms
	OnReset          func()                     // resets attached AI players when match restarts
	Telemetry        *telemetry.Session         // optional in-memory telemetry & crash/periodic dumper
	AIDebugProviders []ai.DebugProvider         // optional F1-F4/F7 AI diagnostic overlay providers

	// Screen flow callbacks supplied by cmd/rts (keeps client decoupled from ai/basic & phys backends).
	BuiltinMaps   []string
	InitialParams mapgen.GenerateParams
	StartMatchFn  func(req MatchLaunchRequest) (*MatchSession, error)
	LoadPreviewFn func(req MatchLaunchRequest) MapPreviewResult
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

	settings := LoadSettings()
	if cfg.UIScale >= 0.75 && cfg.UIScale <= 2.0 {
		settings.UIScale = cfg.UIScale
	}
	if cfg.InputMode != "" && cfg.InputMode != "auto" {
		settings.InputMode = cfg.InputMode
	}
	km := NewKeymap(settings.Keybinds)

	input := NewInputState(settings.InputMode)
	uiCtx := ui.NewContext()
	sel := newSelectionState()
	sel.keymap = km
	var hud hudState
	var alerts alertManager
	var settingsScr settingsScreenState
	var startScr startScreenState
	var setupScr setupScreenState
	defer setupScr.unload()
	var pauseMenu pauseMenuState
	var resultsScr resultsScreenState

	activeScreen := ScreenMatch
	showSettings := false
	switch cfg.InitialScreen {
	case "start":
		activeScreen = ScreenStart
	case "setup":
		activeScreen = ScreenSetup
	case "results":
		activeScreen = ScreenResults
	case "settings":
		if cfg.StartMatchFn != nil {
			activeScreen = ScreenStart
		}
		showSettings = true
	}

	activePlayerTeam := cfg.PlayerTeam
	activeSpectator := cfg.Spectator
	activeMapName := cfg.MapName
	if activeMapName == "" && ter != nil {
		activeMapName = ter.Meta.Name
	}
	activeSeed := cfg.Seed
	activeResetWorld := cfg.ResetWorld
	activeOnBeforeStep := cfg.OnBeforeStep
	activeOnReset := cfg.OnReset
	activeAIDebug := cfg.AIDebugProviders
	activeLaunchReq := MatchLaunchRequest{
		Source:     MapSourceBuiltin,
		MapName:    activeMapName,
		PlayerSide: activePlayerTeam,
		Seed:       activeSeed,
	}
	var localRecordedCmds []sim.Command
	wantQuit := false

	applyLiveSettings := func(persist bool) {
		settings.Sanitize()
		km = NewKeymap(settings.Keybinds)
		input.ApplySettings(settings, km)
		sel.keymap = km
		sel.rangeCircleMode = settings.RangeCircles
		sel.playerTeam = activePlayerTeam
		if sr != nil && sr.tr != nil {
			sr.tr.SetContourMode(settings.ContourMode())
		}
		if cam != nil && !cfg.HasCamOverride {
			cam.PitchDeg = settings.CameraPitchDeg
		}
		if rl.IsWindowFullscreen() != settings.Fullscreen {
			rl.ToggleFullscreen()
		}
		if persist {
			_ = SaveSettings(settings)
		}
	}
	applyLiveSettings(false)
	if cfg.InitialContourMode != 0 {
		sr.tr.SetContourMode(cfg.InitialContourMode)
	}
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

	uiScale := settings.UIScale
	if uiScale < 0.75 || uiScale > 2.0 {
		uiScale = 1.0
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

	applySession := func(sess *MatchSession, req MatchLaunchRequest) {
		if sess == nil || sess.World == nil {
			return
		}
		if cfg.Telemetry != nil && world != nil {
			cfg.Telemetry.SetFinalState(world)
			cfg.Telemetry.ResetForNewMatch(sess.Seed)
		}
		if world != nil {
			world.Destroy()
		}
		world = sess.World
		view = world
		ter = view.Terrain()
		sr.rebuildTerrain(view)
		minimap.Rebuild(view)
		activePlayerTeam = sess.PlayerTeam
		activeSpectator = sess.Spectator
		activeMapName = sess.MapName
		if activeMapName == "" && ter != nil {
			activeMapName = ter.Meta.Name
		}
		activeSeed = sess.Seed
		activeResetWorld = sess.ResetWorld
		activeOnBeforeStep = sess.OnBeforeStep
		activeOnReset = sess.OnReset
		activeAIDebug = sess.AIDebugProviders
		if len(req.ReplayCommands) == 0 {
			activeLaunchReq = req
		}
		localRecordedCmds = localRecordedCmds[:0]
		sel.clear()
		sel.playerTeam = activePlayerTeam
		alerts.Reset()
		hud.armedDefenceKey = ""
		pauseMenu.open = false
		resultsScr.Reset()
		showHelp = false
		showSettings = false
		paused = !activeSpectator && !cfg.Sandbox
		awaitingMatchStart = paused
		activeScreen = ScreenMatch
		snapsValid = false
		accum = 0
		cam = NewCamera(ter.Width, ter.Height, settings.CameraPitchDeg)
		if !activeSpectator {
			if pos, ok := DefaultHQCameraPos(ter, activePlayerTeam); ok {
				cam.X = pos.X
				cam.Y = pos.Y
				cam.OrthoHeight = 112
				cam.Clamp()
			}
		} else {
			cam.OrthoHeight = math.Min(160, float64(ter.Height)*0.45)
			cam.Clamp()
		}
	}

	restartCurrentMatch := func() {
		if activeResetWorld == nil {
			return
		}
		nw, err := activeResetWorld()
		if err != nil || nw == nil {
			toastText = fmt.Sprintf("Restart failed: %v", err)
			toastTimer = 3.0
			return
		}
		if cfg.Telemetry != nil && world != nil {
			cfg.Telemetry.SetFinalState(world)
			cfg.Telemetry.ResetForNewMatch(activeSeed)
		}
		if world != nil {
			world.Destroy()
		}
		world = nw
		view = world
		ter = view.Terrain()
		sr.rebuildTerrain(view)
		minimap.Rebuild(view)
		if activeOnReset != nil {
			activeOnReset()
		}
		localRecordedCmds = localRecordedCmds[:0]
		sel.clear()
		sel.playerTeam = activePlayerTeam
		alerts.Reset()
		hud.armedDefenceKey = ""
		pauseMenu.open = false
		resultsScr.Reset()
		paused = !activeSpectator && !cfg.Sandbox
		awaitingMatchStart = paused
		activeScreen = ScreenMatch
		snapsValid = false
		accum = 0
		if !activeSpectator {
			if pos, ok := DefaultHQCameraPos(ter, activePlayerTeam); ok {
				cam.X = pos.X
				cam.Y = pos.Y
				cam.Clamp()
			}
		}
	}

	collectRecordedCommands := func() []sim.Command {
		if cfg.Telemetry != nil {
			if cmds := cfg.Telemetry.RecordedCommands(); len(cmds) > 0 {
				return cmds
			}
		}
		if len(localRecordedCmds) > 0 {
			out := make([]sim.Command, len(localRecordedCmds))
			copy(out, localRecordedCmds)
			return out
		}
		return nil
	}

	for !rl.WindowShouldClose() && !wantQuit {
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

		// Poll background Quick Start map generation while on Start Screen
		if activeScreen == ScreenStart {
			if sess, req, ready := startScr.pollAsync(); ready {
				applySession(sess, req)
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

		uiScale = settings.UIScale
		if uiScale < 0.75 || uiScale > 2.0 {
			uiScale = 1.0
		}
		isMenuScreen := activeScreen == ScreenStart || activeScreen == ScreenSetup || (activeScreen == ScreenResults && !resultsScr.inspecting)
		modalOpen := snapModal.isOpen() || showSettings || pauseMenu.open || isMenuScreen

		// Gentle cinematic camera drift behind Start & Setup screens
		if activeScreen == ScreenStart || activeScreen == ScreenSetup {
			tDrift := rl.GetTime() * 0.08
			cx := float64(ter.Width) * (0.5 + 0.16*math.Cos(tDrift))
			cy := float64(ter.Height) * (0.5 + 0.14*math.Sin(tDrift*0.73))
			cam.X = cx
			cam.Y = cy
			cam.OrthoHeight = math.Min(145, float64(ter.Height)*0.32)
			cam.Clamp()
		}

		if snapModal.active {
			// Strict input isolation: while typing a snapshot comment, block all game/camera/debug hotkeys
			// while still draining native macOS trackpad tap-to-click events so modal buttons tap reliably.
			modalKeyAct = snapModal.handleInput(dt)
			act = input.UpdateModal()
			perf.update(dt)
		} else if modalOpen {
			act = input.UpdateModal()
			perf.update(dt)
		} else {
			if km.Pressed(ActionTelemetry) {
				perfMode = (perfMode + 1) % 3
			}
			if km.Pressed(ActionCycleIsolines) &&
				!rl.IsKeyDown(rl.KeyLeftControl) && !rl.IsKeyDown(rl.KeyRightControl) &&
				!rl.IsKeyDown(rl.KeyLeftSuper) && !rl.IsKeyDown(rl.KeyRightSuper) &&
				!rl.IsKeyDown(rl.KeyLeftAlt) && !rl.IsKeyDown(rl.KeyRightAlt) {
				m := sr.tr.CycleContourMode()
				switch m {
				case render.ContourDense:
					settings.Isolines = "2x"
				case render.ContourNone:
					settings.Isolines = "off"
				default:
					settings.Isolines = "1x"
				}
				toastText = fmt.Sprintf("Isolines: %s", m.Label())
				toastTimer = 1.6
			}
			aiDebug.handleHotkeys()
			if km.Pressed(ActionHelp) {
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
			if km.Pressed(ActionSnapshot) {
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
		if world != nil && !modalOpen && activeScreen == ScreenMatch {
			if km.Pressed(ActionPause) {
				paused = !paused
				if !paused {
					awaitingMatchStart = false
				}
			}
			if paused && ((cfg.Sandbox && rl.IsKeyPressed(rl.KeyPeriod)) || (!cfg.Sandbox && rl.IsKeyPressed(rl.KeySemicolon))) {
				stepOnce = true
			}
			if km.Pressed(ActionSpeedDown) && speedIdx > 0 {
				speedIdx--
			}
			if km.Pressed(ActionSpeedUp) && speedIdx < len(speedLevels)-1 {
				speedIdx++
			}

			playerTeam := activePlayerTeam
			if cfg.Sandbox {
				playerTeam = sandbox.spawnTeam
			}
			if !cfg.Sandbox && !activeSpectator {
				if km.Pressed(ActionIdleFactory) {
					idleFacs := collectIdleFactories(snapsPre, playerTeam)
					hud.cycleIdleFactory(idleFacs, snapsPre, sel, cam)
				}
			}
			if !cfg.Sandbox && km.Pressed(ActionJumpAlert) {
				alerts.JumpToNext(cam)
			}
			showTopBar := !cfg.Sandbox
			curTopBarH := topBarHeightFor(float32(rl.GetScreenWidth()), uiScale)
			inTopBar := showTopBar && act.MouseScreenY <= curTopBarH
			minimapBlocked := false
			if showTopBar {
				minimapBlocked = minimap.HandleInput(world, snapsPre, sel, cam, act, float32(rl.GetScreenWidth()), curTopBarH, uiScale, playerTeam, activeSpectator, km)
			}
			uiBlocked := inTopBar || minimapBlocked || uiHoveredLastFrame

			// Defence placement hotkeys (B = Gun Turret, N = Howitzer outside sandbox/spectator) & placement click handling
			if !cfg.Sandbox && !activeSpectator {
				if km.Pressed(ActionBuildTurret) {
					hud.toggleDefence("gun_turret", sel)
				}
				if km.Pressed(ActionBuildHowitzer) {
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

			hadSelectionOrOrder := sel.count() > 0 || sel.attackMoveArmed || sel.attackGroundArmed || sel.patrolArmed
			// Handle RTS selection, control groups, and A/G/S/H/F/J/right-click orders (works during active pause too!)
			if !activeSpectator {
				sel.handleInput(world, snapsPre, 1.0, cam, act, hoverPos, hoverOK, cfg.Sandbox, playerTeam, dt, escConsumed, uiBlocked || placementHandled)
				if !showHelp && sel.count() > 0 && !act.CtrlDown && !act.CmdDown && !act.AltDown {
					stanceTeam := playerTeam
					if cfg.Sandbox {
						stanceTeam = -1
					}
					if km.Pressed(ActionFireStance) {
						stances := collectSelectedStances(snapsPre, sel, stanceTeam)
						enqueueCycleFireStance(world, stanceTeam, stances)
					}
					if km.Pressed(ActionMoveStance) {
						stances := collectSelectedStances(snapsPre, sel, stanceTeam)
						enqueueCycleMoveStance(world, stanceTeam, stances)
					}
				}
			}

			// Esc with nothing left to cancel opens the Pause Menu!
			if !escConsumed && !hadSelectionOrOrder && rl.IsKeyPressed(rl.KeyEscape) {
				pauseMenu.Open(paused)
				paused = true
				escConsumed = true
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
					alerts.Reset()
					hud.armedDefenceKey = ""
					snapsValid = false
					accum = 0
				}
			}

			stepSimTick := func() {
				var aiMS float64
				if activeOnBeforeStep != nil {
					aiMS = activeOnBeforeStep(world)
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
				} else if cmds := world.DrainAppliedCommands(); len(cmds) > 0 {
					const maxLocalCmds = 20000
					for _, c := range cmds {
						if len(localRecordedCmds) < maxLocalCmds {
							localRecordedCmds = append(localRecordedCmds, c)
						}
					}
				}
				if drained := world.DrainAlerts(); len(drained) > 0 {
					alerts.Ingest(drained, activePlayerTeam, activeSpectator, settings.Alerts)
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

			// Transition cleanly into full Results Screen once a non-sandbox match concludes
			if !cfg.Sandbox && world.Winner() >= 0 {
				activeScreen = ScreenResults
				resultsScr.Reset()
				paused = true
			}
		}

		alpha := 1.0
		if world != nil && !paused && activeScreen == ScreenMatch {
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

		if !modalOpen && activeScreen == ScreenMatch {
			alerts.Update(dt)
		}

		// Always-on-top 2D screen-space tactical overlays (hidden behind Start/Setup title menus)
		tOvl := time.Now()
		inWorldView := activeScreen == ScreenMatch || activeScreen == ScreenResults
		showAllHP := inWorldView && !modalOpen && act.AltDown
		ctrlDown := inWorldView && !modalOpen && (rl.IsKeyDown(rl.KeyLeftControl) || rl.IsKeyDown(rl.KeyRightControl))
		if inWorldView {
			drawFlagCaptureOverlays2D(view, ter, cam)
			if world != nil && !cfg.Sandbox && activeScreen == ScreenMatch {
				hud.drawTurretPlacement2D(view, ter, cam, hoverPos, hoverOK, activePlayerTeam)
			}
			sel.drawOverlays2D(ter, view.GameData(), snaps, alpha, cam)

			// 2D screen-space HP, recharge, factory countdown, construction & control-group overlays
			if len(snaps) > 0 {
				overlayTeam := activePlayerTeam
				if cfg.Sandbox || activeSpectator {
					overlayTeam = -1
				}
				drawFacilityWorldOverlays(view, cam, overlayTeam)
				drawUnitStatusBars(snaps, alpha, cam, sel, showAllHP, settings.HealthBars, overlayTeam)
			}
			drawBridgeStatusBars(ter, cam, hoverPos, hoverOK, ctrlDown || showAllHP)
			sel.drawBoxSelect2D()
		}
		overlayMS := float64(time.Since(tOvl).Microseconds()) / 1000.0

		tUI := time.Now()
		uiCtx.BeginFrame(uiScale)
		uiCtx.SyncInputFull(act.MouseScreenX, act.MouseScreenY, act.SelectClick, act.OrderClick, act.LeftDown, act.LeftReleased, act.WheelY, dt)
		uiCtx.ShiftDown = !modalOpen && act.ShiftDown
		// Save live modal pointer state before suppressing background HUD interaction when a modal is active.
		modalMouseX, modalMouseY := uiCtx.MouseX, uiCtx.MouseY
		modalPressed, modalRight, modalDown, modalReleased := uiCtx.MousePressed, uiCtx.RightPressed, uiCtx.MouseDown, uiCtx.MouseReleased
		if modalOpen {
			uiCtx.MouseX, uiCtx.MouseY = -10000, -10000
			uiCtx.MousePressed, uiCtx.RightPressed, uiCtx.MouseDown, uiCtx.MouseReleased = false, false, false, false
		}
		showTopBar := inWorldView && world != nil && !cfg.Sandbox
		topOffset := float32(0)
		var mmRect ui.Rect
		if showTopBar {
			var menuClicked bool
			topOffset, menuClicked = hud.drawTopBar(uiCtx, view, snaps, sel, cam, sr.tr, activePlayerTeam, paused, activeSpectator, &showHelp)
			if menuClicked && activeScreen == ScreenMatch {
				pauseMenu.Open(paused)
				paused = true
			}
			drawDominationBanner(uiCtx, view, topOffset, animTime)
			if activeScreen == ScreenMatch && awaitingMatchStart && paused && view.Tick() == 0 {
				if drawOpeningPauseBanner(uiCtx, topOffset, activePlayerTeam) {
					paused = false
					awaitingMatchStart = false
				}
			}
			mmRect = minimap.Draw(uiCtx, view, snaps, cam, aspect, topOffset, alerts.ActivePings())
			if !activeSpectator && activeScreen == ScreenMatch {
				hud.drawFactoryPopup(uiCtx, world, view, snaps, sel, cam, activePlayerTeam, topOffset, mmRect)
			}
		} else if inWorldView && paused && world != nil {
			pw := uiCtx.S(118)
			ph := uiCtx.S(28)
			uiCtx.Badge(ui.R((uiCtx.ScreenW-pw)*0.5, uiCtx.S(14), pw, ph), "PAUSED", rl.NewColor(210, 62, 54, 225), rl.RayWhite)
		}
		if inWorldView && len(snaps) > 0 && !showHelp {
			tipTeam := activePlayerTeam
			if cfg.Sandbox || activeSpectator {
				tipTeam = -1
			}
			var dockWorld *sim.World
			if !activeSpectator && activeScreen == ScreenMatch {
				dockWorld = world
			}
			drawUnitHoverAndSelectionTooltip(uiCtx, dockWorld, view, snaps, alpha, hoverPos, hoverOK, cam, sel, topOffset, tipTeam)
		}
		if inWorldView && !showHelp && !modalOpen && !cfg.Sandbox {
			drawCornerTerrainReadout(uiCtx, view, ter, hoverPos, hoverOK, activePlayerTeam)
		}

		aiDebugTop := topOffset
		if inWorldView && perfMode > 0 {
			perfTop := float32(4)
			if showTopBar {
				perfTop = topOffset
			}
			perfRect := drawPerfOverlay(uiCtx, view, world, ter, cam, sr.tr, input, hoverPos, hoverOK, cfg, paused, speedLevels[speedIdx], &sandbox, &perf, perfMode, perfTop)
			if perfRect.H > 0 {
				aiDebugTop = perfRect.Y + perfRect.H
			}
		}
		if showTopBar && !showHelp && activeScreen == ScreenMatch {
			alerts.DrawFeed(uiCtx, cam, aiDebugTop)
		}
		if inWorldView {
			aiDebug.draw2D(uiCtx, view, ter, cam, activeAIDebug, aiDebugTop)
		}
		if toastTimer > 0 && toastText != "" {
			sz := ui.MeasureTextBold(toastText, uiCtx.FontSize(13))
			tw := sz.X + uiCtx.S(24)
			th := uiCtx.S(26)
			r := ui.R((uiCtx.ScreenW-tw)*0.5, uiCtx.ScreenH-th-uiCtx.S(16), tw, th)
			uiCtx.Panel(r)
			uiCtx.CenteredBoldLabel(r, toastText, 13, rl.NewColor(126, 236, 168, 255))
		}
		if inWorldView && !showTopBar {
			drawHelpHintBadge(uiCtx, showHelp)
		}
		if inWorldView && showHelp {
			drawHelpPanel(uiCtx, cfg.Sandbox, km)
		}

		// Restore live pointer state for top-level Screens & Modals (Start, Setup, Results, Pause, Settings, F9)
		restoreModalInput := func() {
			uiCtx.MouseX, uiCtx.MouseY = modalMouseX, modalMouseY
			uiCtx.MousePressed, uiCtx.RightPressed, uiCtx.MouseDown, uiCtx.MouseReleased = modalPressed, modalRight, modalDown, modalReleased
		}

		if activeScreen == ScreenStart && !showSettings && !snapModal.active {
			restoreModalInput()
			sAct, sChanged := startScr.draw(uiCtx, &settings, dt, cfg.StartMatchFn != nil)
			if sChanged {
				applyLiveSettings(true)
			}
			switch sAct {
			case startActionQuickStart:
				startScr.beginQuickStart(settings, cfg.StartMatchFn)
			case startActionCustomMatch:
				activeScreen = ScreenSetup
			case startActionSettings:
				showSettings = true
			case startActionQuit:
				wantQuit = true
			}
		} else if activeScreen == ScreenSetup && !showSettings && !snapModal.active {
			restoreModalInput()
			sAct, req := setupScr.draw(uiCtx, cfg, settings, dt)
			switch sAct {
			case setupActionBack:
				activeScreen = ScreenStart
			case setupActionStartMatch:
				if cfg.StartMatchFn != nil {
					if sess, err := cfg.StartMatchFn(req); err == nil && sess != nil {
						applySession(sess, req)
					} else if err != nil {
						toastText = fmt.Sprintf("Failed to start match: %v", err)
						toastTimer = 3.5
					}
				}
			}
		} else if activeScreen == ScreenResults && !showSettings && !snapModal.active {
			restoreModalInput()
			recCmds := collectRecordedCommands()
			canReplay := cfg.StartMatchFn != nil && len(recCmds) > 0
			rAct := resultsScr.draw(
				uiCtx, view, view.MatchStats(), view.Winner(), activePlayerTeam, activeSpectator,
				activeMapName, activeSeed, activeResetWorld != nil, canReplay, cfg.StartMatchFn != nil, topOffset,
			)
			switch rAct {
			case resultsActionRestart:
				restartCurrentMatch()
			case resultsActionReplay:
				if canReplay {
					repReq := activeLaunchReq
					repReq.ReplayCommands = recCmds
					repReq.PlayerSide = -1
					repReq.Seed = activeSeed
					if sess, err := cfg.StartMatchFn(repReq); err == nil && sess != nil {
						applySession(sess, repReq)
						toastText = "Watching deterministic match replay"
						toastTimer = 2.8
					} else if err != nil {
						toastText = fmt.Sprintf("Replay failed: %v", err)
						toastTimer = 3.0
					}
				}
			case resultsActionNewMatch:
				activeScreen = ScreenSetup
			case resultsActionMainMenu:
				activeScreen = ScreenStart
			}
		}

		// In-match Pause Menu
		if activeScreen == ScreenMatch && pauseMenu.open && !showSettings && !snapModal.active {
			restoreModalInput()
			pAct := pauseMenu.draw(uiCtx, activeResetWorld != nil, cfg.Telemetry != nil, cfg.StartMatchFn != nil)
			switch pAct {
			case pauseActionResume:
				paused = pauseMenu.Close()
			case pauseActionRestart:
				restartCurrentMatch()
			case pauseActionSettings:
				showSettings = true
			case pauseActionSnapshot:
				restoreP := pauseMenu.Close()
				snapModal.arm(view, world, ter, cam, sr.tr, aiDebug, sel, &hud, snapsPre, act, hoverPos, hoverOK, restoreP, speedLevels[speedIdx], perfMode)
				paused = true
			case pauseActionQuitToTitle:
				pauseMenu.open = false
				activeScreen = ScreenStart
				paused = true
			case pauseActionQuitGame:
				wantQuit = true
			}
		}

		// Settings modal (works identically from Start Screen and in-match Pause Menu)
		if showSettings && !snapModal.active {
			restoreModalInput()
			closed, changed := settingsScr.draw(uiCtx, &settings, km, dt)
			if changed {
				applyLiveSettings(true)
			}
			if closed {
				showSettings = false
			}
		}

		if activeScreen == ScreenMatch && !modalOpen {
			cursorAct := ResolveContextCursor(view, ter, snaps, alpha, cam, sel, &hud, hoverPos, hoverOK, act.MouseScreenX, act.MouseScreenY, activePlayerTeam, ctrlDown, activeSpectator, uiCtx.ConsumedMouse)
			DrawContextCursor(uiCtx, cursorAct, act.MouseScreenX, act.MouseScreenY)
			uiCtx.DrawTooltip(topOffset, mmRect)
		} else if !snapModal.active {
			uiCtx.DrawTooltip(topOffset, mmRect)
		}

		// Capture clean live screen BEFORE drawing the F9 comment modal on the trigger frame!
		skipFrameTelemetry := false
		if snapModal.armCapture {
			snapModal.captureScreenBeforeEndDrawing()
			skipFrameTelemetry = true
		} else if snapModal.active {
			uiCtx.MouseX, uiCtx.MouseY = modalMouseX, modalMouseY
			uiCtx.MousePressed, uiCtx.RightPressed, uiCtx.MouseDown, uiCtx.MouseReleased = modalPressed, modalRight, modalDown, modalReleased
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
		drawUnitStatusBars(snaps, 1.0, cam, sel, false, HealthBarsDamagedOrSelected, 0)
	} else if len(snaps) > 0 {
		drawUnitStatusBars(snaps, 1.0, cam, nil, false, HealthBarsDamagedOrSelected, 0)
	}
	uiScale := cfg.UIScale
	if uiScale < 0.75 || uiScale > 2.0 {
		uiScale = 1.0
	}
	uiCtx := ui.NewContext()
	uiCtx.BeginFrame(uiScale)
	uiCtx.ScreenW = float32(cfg.Width)
	uiCtx.ScreenH = float32(cfg.Height)
	// Place synthetic screenshot cursor safely in open battlefield (not at 0,0 inside top bar)
	uiCtx.MouseX = float32(cfg.Width) * 0.5
	uiCtx.MouseY = float32(cfg.Height) * 0.5
	uiCtx.SyncInputFull(uiCtx.MouseX, uiCtx.MouseY, false, false, false, false, 0, 1.0/60.0)

	screenMode := cfg.InitialScreen
	if screenMode == "" {
		screenMode = "match"
	}

	switch screenMode {
	case "start":
		var st startScreenState
		s := DefaultSettings()
		s.UIScale = uiScale
		st.draw(uiCtx, &s, 0.016, true)

	case "setup":
		var st setupScreenState
		s := DefaultSettings()
		s.UIScale = uiScale
		st.init(cfg, s)
		if cfg.LoadPreviewFn != nil {
			req := st.buildLaunchRequest()
			req.Source = MapSourceBuiltin
			req.MapName = "phase2_main"
			res := cfg.LoadPreviewFn(req)
			if res.Err == nil {
				st.previewPkg = res.Pkg
				st.previewMapName = res.MapName
				st.previewFairness = res.Fairness
				st.previewIssues = res.Issues
				if res.Image != nil {
					pImg := rl.NewImageFromImage(res.Image)
					st.previewTex = rl.LoadTextureFromImage(pImg)
					rl.UnloadImage(pImg)
					st.hasPreviewTex = true
				}
			}
		}
		defer st.unload()
		st.draw(uiCtx, cfg, s, 0.016)

	case "settings":
		var st settingsScreenState
		s := DefaultSettings()
		s.UIScale = uiScale
		km := NewKeymap(s.Keybinds)
		st.draw(uiCtx, &s, km, 0.016)

	case "help":
		km := NewKeymap(nil)
		drawHelpPanel(uiCtx, cfg.Sandbox, km)

	case "results":
		var st resultsScreenState
		stats := view.MatchStats()
		if len(stats.Samples) < 2 {
			stats = demoResultsStats()
		}
		mapName := cfg.MapName
		if mapName == "" && ter != nil {
			mapName = ter.Meta.Name
		}
		st.draw(uiCtx, view, stats, 0, cfg.PlayerTeam, cfg.Spectator, mapName, cfg.Seed, true, true, true, 0)

	default: // "match"
		if world != nil && !cfg.Sandbox {
			var hud hudState
			showHelp := false
			topOffset, _ := hud.drawTopBar(uiCtx, view, snaps, nil, cam, sr.tr, cfg.PlayerTeam, false, cfg.Spectator, &showHelp)
			drawDominationBanner(uiCtx, view, topOffset, animTime)
			mm := newMinimapWidget(view)
			defer mm.Unload()
			mm.Draw(uiCtx, view, snaps, cam, aspect, topOffset, nil)
			// Render bottom-right corner Sector & Terrain readout at map center for visual verification
			cx := float64(ter.Width) * 0.5
			cy := float64(ter.Height) * 0.5
			drawCornerTerrainReadout(uiCtx, view, ter, vec.V3(cx, cy, ter.HeightAt(cx, cy)), true, cfg.PlayerTeam)
		}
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

func demoResultsStats() sim.MatchStatsSnapshot {
	return sim.MatchStatsSnapshot{
		WinReason: "hq_destroy",
		Players: [2]sim.PlayerMatchStats{
			{
				UnitsBuilt:      map[string]int{"scout_buggy": 6, "light_tank": 8, "medium_tank": 5, "heavy_tank": 2, "artillery": 2},
				UnitsLost:       map[string]int{"scout_buggy": 4, "light_tank": 4, "medium_tank": 2, "heavy_tank": 0, "artillery": 1},
				ValueBuilt:      4250,
				ValueLost:       1680,
				ValueDestroyed:  3890,
				SectorsCaptured: 9,
				SectorsLost:     2,
				PeakSectors:     8,
			},
			{
				UnitsBuilt:      map[string]int{"scout_buggy": 5, "light_tank": 7, "medium_tank": 4, "heavy_tank": 1, "artillery": 1},
				UnitsLost:       map[string]int{"scout_buggy": 5, "light_tank": 6, "medium_tank": 4, "heavy_tank": 1, "artillery": 1},
				ValueBuilt:      3710,
				ValueLost:       3890,
				ValueDestroyed:  1680,
				SectorsCaptured: 5,
				SectorsLost:     7,
				PeakSectors:     5,
			},
		},
		Samples: []sim.MatchStatsSample{
			{TimeSec: 0, Players: [2]sim.PlayerSample{{Income: 4, ArmyValue: 220, SectorsOwned: 1}, {Income: 4, ArmyValue: 220, SectorsOwned: 1}}},
			{TimeSec: 60, Players: [2]sim.PlayerSample{{Income: 7, ArmyValue: 580, SectorsOwned: 3}, {Income: 7, ArmyValue: 540, SectorsOwned: 3}}},
			{TimeSec: 120, Players: [2]sim.PlayerSample{{Income: 10, ArmyValue: 1120, SectorsOwned: 5}, {Income: 8.5, ArmyValue: 960, SectorsOwned: 4}}},
			{TimeSec: 180, Players: [2]sim.PlayerSample{{Income: 13, ArmyValue: 1750, SectorsOwned: 7}, {Income: 7, ArmyValue: 1240, SectorsOwned: 3}}},
			{TimeSec: 240, Players: [2]sim.PlayerSample{{Income: 14.5, ArmyValue: 2380, SectorsOwned: 8}, {Income: 5.5, ArmyValue: 610, SectorsOwned: 2}}},
			{TimeSec: 300, Players: [2]sim.PlayerSample{{Income: 14.5, ArmyValue: 2570, SectorsOwned: 8}, {Income: 4, ArmyValue: 120, SectorsOwned: 1}}},
		},
	}
}
