package client

import (
	"fmt"
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/render"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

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
	rl.SetTargetFPS(60)

	world := cfg.World
	if world != nil {
		view = world
	}
	defer func() {
		if world != nil && world != cfg.World {
			world.Destroy()
		}
	}()

	tr := render.NewTerrainRenderer(view)
	defer tr.Unload()

	sm := render.NewShadowMap(render.ShadowMapResolution)
	defer sm.Unload()

	ur := render.NewUnitRenderer(tr.SunDir())
	defer ur.Unload()
	ur.BindTerrainCue(tr)

	input := NewInputState(cfg.InputMode)
	showPerf := true // compact HUD bar; toggleable with F5

	var pingPos vec.Vec3
	pingTimer := 0.0

	paused := false
	spawnTeam := 0 // 0 = blue, 1 = red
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
		if (act.OrderClick || act.SelectClick) && hoverOK {
			pingPos = hoverPos
			pingTimer = 1.5
		}
		if pingTimer > 0 {
			pingTimer -= dt
		}

		// Sandbox controls & simulation stepping
		stepOnce := false
		if world != nil {
			if rl.IsKeyPressed(rl.KeySpace) || rl.IsKeyPressed(rl.KeyP) {
				paused = !paused
			}
			if paused && rl.IsKeyPressed(rl.KeyPeriod) {
				stepOnce = true
			}
			if cfg.Sandbox {
				if rl.IsKeyPressed(rl.KeyT) {
					spawnTeam = 1 - spawnTeam
				}
				if rl.IsKeyPressed(rl.KeyC) {
					world.Enqueue(sim.Command{Kind: sim.CmdSandboxClear})
				}
				if rl.IsKeyPressed(rl.KeyR) && cfg.ResetWorld != nil {
					if nw, err := cfg.ResetWorld(); err == nil && nw != nil {
						world.Destroy()
						world = nw
						view = world
						ter = view.Terrain()
						tr.Unload()
						tr = render.NewTerrainRenderer(view)
						ur.BindTerrainCue(tr)
						accum = 0
					}
				}
				if rl.IsKeyPressed(rl.KeyB) {
					// Hard brake all living tanks so you can test sudden-stop nose-dive & rebound
					world.Enqueue(sim.Command{Kind: sim.CmdStop, Player: -1})
				}
				if hoverOK {
					team := spawnTeam
					if rl.IsKeyDown(rl.KeyLeftShift) || rl.IsKeyDown(rl.KeyRightShift) {
						team = 1 - team
					}
					if act.OrderClick {
						movePlayer := spawnTeam
						if rl.IsKeyDown(rl.KeyLeftShift) || rl.IsKeyDown(rl.KeyRightShift) {
							movePlayer = -1
						}
						world.Enqueue(sim.Command{
							Kind:   sim.CmdMove,
							Player: movePlayer,
							Target: hoverPos.XY(),
						})
					}
					heading := 0.0
					if team == 1 {
						heading = math.Pi
					}
					if rl.IsKeyPressed(rl.KeyOne) {
						world.Enqueue(sim.Command{
							Kind:   sim.CmdSandboxSpawn,
							Player: team,
							Target: hoverPos.XY(),
							Arg:    "light_tank",
							Value:  heading,
						})
					}
					if rl.IsKeyPressed(rl.KeyTwo) {
						world.Enqueue(sim.Command{
							Kind:   sim.CmdSandboxSpawn,
							Player: team,
							Target: hoverPos.XY(),
							Arg:    "medium_tank",
							Value:  heading,
						})
					}
					if rl.IsKeyPressed(rl.KeyThree) {
						world.Enqueue(sim.Command{
							Kind:   sim.CmdSandboxSpawn,
							Player: team,
							Target: hoverPos.XY(),
							Arg:    "heavy_tank",
							Value:  heading,
						})
					}
					if rl.IsKeyPressed(rl.KeyFour) {
						world.Enqueue(sim.Command{
							Kind:   sim.CmdSandboxSpawn,
							Player: -1,
							Target: hoverPos.XY(),
							Arg:    "boulder",
						})
					}
					if rl.IsKeyPressed(rl.KeyX) {
						world.Enqueue(sim.Command{
							Kind:   sim.CmdSandboxBlast,
							Player: team,
							Target: hoverPos.XY(),
							Value:  1.0,
						})
					}
				}
			}

			if stepOnce {
				world.Step()
				accum = 0
			} else if !paused {
				accum += dt
				// Cap catch-up steps per frame so a momentary pause never spirals
				for steps := 0; accum >= tickDt && steps < 4; steps++ {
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
		renderItems := buildRenderItems(snaps, alpha)

		rl.BeginDrawing()

		// Pass 1: Directional shadow depth pass for solid objects (rocks, buildings, interpolated units)
		sMinX, sMinY, sMaxX, sMaxY := sm.BeginPass(tr.SunDir(), minX, minY, maxX, maxY, ter.WaterLevel+6.0)
		tr.DrawShadowPass(sm, sMinX, sMinY, sMaxX, sMaxY, cam.OrthoHeight)
		if len(renderItems) > 0 {
			ur.DrawShadowPass(sm, ter, renderItems, sMinX, sMinY, sMaxX, sMaxY)
		}
		sm.EndPass()

		// Pass 2: Main shaded & shadowed scene pass
		rl.ClearBackground(rl.NewColor(20, 26, 34, 255))

		rlCam := cam.RaylibCamera()
		cam.Begin3D()
		tr.Draw(view, sm, minX, minY, maxX, maxY, cam.OrthoHeight)
		if len(renderItems) > 0 {
			ur.Draw(sm, ter, renderItems, minX, minY, maxX, maxY)
		}
		tr.DrawWater(sm, rlCam.Position, minX, minY, maxX, maxY, rl.GetTime())
		drawBlastRings(view, alpha)

		// Draw hover cursor ring and click ping to verify Retina HiDPI picking
		if hoverOK {
			ringY := float32(math.Max(hoverPos.Z, ter.WaterLevel)) + 0.20
			rl.DrawCylinderWires(
				rl.NewVector3(float32(hoverPos.X), ringY, float32(hoverPos.Y)),
				1.6, 1.6, 0.1, 16, rl.NewColor(255, 255, 255, 170),
			)
		}
		if pingTimer > 0 {
			r := float32(1.5 + (1.5-pingTimer)*4.5)
			alphaByte := uint8(vec.Clamp(pingTimer/1.5, 0, 1) * 230)
			pingY := float32(math.Max(pingPos.Z, ter.WaterLevel)) + 0.25
			rl.DrawCylinderWires(
				rl.NewVector3(float32(pingPos.X), pingY, float32(pingPos.Y)),
				r, r, 0.15, 20, rl.NewColor(90, 245, 130, alphaByte),
			)
		}
		cam.End3D()

		// 2D screen-space HP bars for damaged living units & sinking indicators
		if len(snaps) > 0 {
			drawUnitStatusBars(snaps, alpha, rlCam)
		}

		if showPerf {
			drawPerfOverlay(view, world, ter, cam, tr, input, hoverPos, hoverOK, cfg, paused, spawnTeam)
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

	tr := render.NewTerrainRenderer(view)
	defer tr.Unload()

	sm := render.NewShadowMap(render.ShadowMapResolution)
	defer sm.Unload()

	ur := render.NewUnitRenderer(tr.SunDir())
	defer ur.Unload()
	ur.BindTerrainCue(tr)

	rt := rl.LoadRenderTexture(cfg.Width, cfg.Height)
	defer rl.UnloadRenderTexture(rt)

	ter := view.Terrain()
	aspect := float64(cfg.Width) / math.Max(1, float64(cfg.Height))
	minX, minY, maxX, maxY := cam.VisibleBounds(aspect)
	snaps := view.Units()
	renderItems := buildRenderItems(snaps, 1.0)

	// Pass 1: Shadow depth pass BEFORE binding offscreen color target rt
	sMinX, sMinY, sMaxX, sMaxY := sm.BeginPass(tr.SunDir(), minX, minY, maxX, maxY, ter.WaterLevel+6.0)
	tr.DrawShadowPass(sm, sMinX, sMinY, sMaxX, sMaxY, cam.OrthoHeight)
	if len(renderItems) > 0 {
		ur.DrawShadowPass(sm, ter, renderItems, sMinX, sMinY, sMaxX, sMaxY)
	}
	sm.EndPass()

	// Pass 2: Main shaded & shadowed scene pass into rt
	rlCam := cam.RaylibCamera()
	rl.BeginTextureMode(rt)
	rl.ClearBackground(rl.NewColor(20, 26, 34, 255))
	cam.Begin3D()
	tr.Draw(view, sm, minX, minY, maxX, maxY, cam.OrthoHeight)
	if len(renderItems) > 0 {
		ur.Draw(sm, ter, renderItems, minX, minY, maxX, maxY)
	}
	tr.DrawWater(sm, rlCam.Position, minX, minY, maxX, maxY, float64(cfg.ScreenshotTicks)/30.0+1.2)
	drawBlastRings(view, 1.0)
	cam.End3D()
	rl.EndTextureMode()

	img := rl.LoadImageFromTexture(rt.Texture)
	defer rl.UnloadImage(img)
	rl.ImageFlipVertical(img)
	if !rl.ExportImage(*img, cfg.ScreenshotPath) {
		return fmt.Errorf("failed to export screenshot to %s", cfg.ScreenshotPath)
	}
	return nil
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
			Pos:          u.PrevPos.Lerp(u.Pos, alpha),
			Z:           vec.Lerp(u.PrevZ, u.Z, alpha),
			Angle:       lerpAngle(u.PrevAngle, u.Angle, alpha),
			TurretAngle: lerpAngle(u.PrevTurretAngle, u.TurretAngle, alpha),
			Pitch:       vec.Lerp(u.PrevPitch, u.Pitch, alpha),
			Roll:        vec.Lerp(u.PrevRoll, u.Roll, alpha),
			SuspZ:       vec.Lerp(u.PrevSuspZ, u.SuspZ, alpha),
			SuspPitch:   vec.Lerp(u.PrevSuspPitch, u.SuspPitch, alpha),
			SuspRoll:    vec.Lerp(u.PrevSuspRoll, u.SuspRoll, alpha),
			Scale:       vec.Lerp(u.PrevScale, u.Scale, alpha),
			Radius:      u.Radius,
			VZ:          u.VZ,
			Airborne:    u.Airborne,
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

func drawUnitStatusBars(snaps []sim.UnitSnapshot, alpha float64, cam rl.Camera3D) {
	for i := range snaps {
		u := &snaps[i]
		if u.Wreck {
			continue
		}
		if u.HP >= u.MaxHP-0.5 && !u.Sinking {
			continue
		}
		pos := u.PrevPos.Lerp(u.Pos, alpha)
		z := vec.Lerp(u.PrevZ, u.Z, alpha)
		sp := rl.GetWorldToScreen(rl.NewVector3(float32(pos.X), float32(z+2.2), float32(pos.Y)), cam)

		barW := int32(28)
		if u.Radius >= 2.5 {
			barW = 42
		}
		barH := int32(4)
		bx := int32(sp.X) - barW/2
		by := int32(sp.Y) - 18

		if u.HP < u.MaxHP-0.5 && u.MaxHP > 0 {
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

func drawPerfOverlay(view sim.View, world *sim.World, ter *terrain.Terrain, cam *Camera, tr *render.TerrainRenderer, in *InputState, hover vec.Vec3, hoverOK bool, cfg AppConfig, paused bool, spawnTeam int) {
	boxW := int32(460)
	boxH := int32(84)
	if cfg.Sandbox {
		boxW = 810
		boxH = 108
	}
	rl.DrawRectangle(10, 10, boxW, boxH, rl.NewColor(12, 16, 22, 190))
	rl.DrawRectangleLines(10, 10, boxW, boxH, rl.NewColor(70, 86, 104, 215))

	fps := rl.GetFPS()
	ms := rl.GetFrameTime() * 1000.0
	line1 := fmt.Sprintf("FPS: %d (%.1f ms) | Chunks: %d/%d (LOD %d) | Map: %dx%d",
		fps, ms, tr.VisibleChunks, tr.TotalChunks, tr.ActiveLOD, ter.Width, ter.Height)
	if world != nil {
		living, wrecks := world.UnitCount()
		state := "RUN"
		if paused {
			state = "PAUSED"
		}
		line1 = fmt.Sprintf("FPS: %d (%.1f ms) | Tick: %d [%s] | Units: %d Wrecks: %d | Phys: %s | LOD %d",
			fps, ms, view.Tick(), state, living, wrecks, view.BackendName(), tr.ActiveLOD)
	}
	rl.DrawText(line1, 18, 18, 14, rl.RayWhite)

	line2 := fmt.Sprintf("Input: %s (F6) | Zoom: %.0f | Pitch: %.0f deg | F5: overlay",
		in.Active, cam.OrthoHeight, cam.PitchDeg)
	rl.DrawText(line2, 18, 40, 14, rl.NewColor(185, 205, 225, 255))

	var line3 string
	if hoverOK {
		surf := ter.SurfaceAt(hover.X, hover.Y).Name
		slope := slopeLabel(ter.SlopeClassAt(hover.X, hover.Y))
		sec := ter.SectorAt(hover.X, hover.Y)
		line3 = fmt.Sprintf("Cursor: (%.1f, %.1f, z=%.1f) | %s | %s | sector %d",
			hover.X, hover.Y, hover.Z, surf, slope, sec)
	} else {
		line3 = "Cursor: outside map"
	}
	rl.DrawText(line3, 18, 62, 14, rl.NewColor(150, 228, 170, 255))

	if cfg.Sandbox {
		teamName := "BLUE"
		if spawnTeam == 1 {
			teamName = "RED"
		}
		line4 := fmt.Sprintf("Sandbox [%s]: 1-3=Tank 4=Boulder | RClick=drive B=brake | X=blast | T=team | Space/P=pause .=step | C=clear R=reset", teamName)
		rl.DrawText(line4, 18, 86, 12, rl.NewColor(250, 215, 130, 255))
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
