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

// AppConfig holds window, input, camera, and screenshot options for running the client.
type AppConfig struct {
	Title          string
	Width          int32
	Height         int32
	InputMode      InputMode
	PitchDeg       float64
	ScreenshotPath string
	HasCamOverride bool
	CamX, CamY     float64
	CamZoom        float64
}

// Run launches the raylib window (or hidden offscreen context in screenshot mode)
// and displays the map using sim.View.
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

	tr := render.NewTerrainRenderer(view)
	defer tr.Unload()

	sm := render.NewShadowMap(render.ShadowMapResolution)
	defer sm.Unload()

	input := NewInputState(cfg.InputMode)
	showPerf := true // show compact info bar by default in Milestone 1; toggleable with F5

	var pingPos vec.Vec3
	pingTimer := 0.0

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

		minX, minY, maxX, maxY := cam.VisibleBounds(aspect)

		rl.BeginDrawing()

		// Pass 1: Directional shadow depth pass (must run before main 3D pass)
		sMinX, sMinY, sMaxX, sMaxY := sm.BeginPass(tr.SunDir(), minX, minY, maxX, maxY, ter.WaterLevel+6.0)
		tr.DrawShadowPass(sm, sMinX, sMinY, sMaxX, sMaxY, cam.OrthoHeight)
		sm.EndPass()

		// Pass 2: Main shaded & shadowed scene pass
		rl.ClearBackground(rl.NewColor(20, 26, 34, 255))

		cam.Begin3D()
		tr.Draw(view, sm, minX, minY, maxX, maxY, cam.OrthoHeight)

		// Draw hover cursor ring and click ping to verify Retina HiDPI picking
		if hoverOK {
			rl.DrawCylinderWires(
				rl.NewVector3(float32(hoverPos.X), float32(hoverPos.Z)+0.25, float32(hoverPos.Y)),
				1.6, 1.6, 0.1, 16, rl.NewColor(255, 255, 255, 170),
			)
		}
		if pingTimer > 0 {
			r := float32(1.5 + (1.5-pingTimer)*4.5)
			alpha := uint8(vec.Clamp(pingTimer/1.5, 0, 1) * 230)
			rl.DrawCylinderWires(
				rl.NewVector3(float32(pingPos.X), float32(pingPos.Z)+0.3, float32(pingPos.Y)),
				r, r, 0.15, 20, rl.NewColor(90, 245, 130, alpha),
			)
		}
		cam.End3D()

		if showPerf {
			drawPerfOverlay(ter, cam, tr, input, hoverPos, hoverOK)
		}

		rl.EndDrawing()
	}

	return nil
}

func runScreenshot(view sim.View, cam *Camera, cfg AppConfig) error {
	rl.SetTraceLogLevel(rl.LogWarning)
	rl.SetConfigFlags(rl.FlagWindowHidden | rl.FlagMsaa4xHint)
	rl.InitWindow(cfg.Width, cfg.Height, cfg.Title)
	defer rl.CloseWindow()

	tr := render.NewTerrainRenderer(view)
	defer tr.Unload()

	sm := render.NewShadowMap(render.ShadowMapResolution)
	defer sm.Unload()

	rt := rl.LoadRenderTexture(cfg.Width, cfg.Height)
	defer rl.UnloadRenderTexture(rt)

	aspect := float64(cfg.Width) / math.Max(1, float64(cfg.Height))
	minX, minY, maxX, maxY := cam.VisibleBounds(aspect)

	// Pass 1: Shadow depth pass BEFORE binding offscreen color target rt
	sMinX, sMinY, sMaxX, sMaxY := sm.BeginPass(tr.SunDir(), minX, minY, maxX, maxY, view.Terrain().WaterLevel+6.0)
	tr.DrawShadowPass(sm, sMinX, sMinY, sMaxX, sMaxY, cam.OrthoHeight)
	sm.EndPass()

	// Pass 2: Main shaded & shadowed scene pass into rt
	rl.BeginTextureMode(rt)
	rl.ClearBackground(rl.NewColor(20, 26, 34, 255))
	cam.Begin3D()
	tr.Draw(view, sm, minX, minY, maxX, maxY, cam.OrthoHeight)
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

func drawPerfOverlay(ter *terrain.Terrain, cam *Camera, tr *render.TerrainRenderer, in *InputState, hover vec.Vec3, hoverOK bool) {
	rl.DrawRectangle(10, 10, 440, 82, rl.NewColor(12, 16, 22, 185))
	rl.DrawRectangleLines(10, 10, 440, 82, rl.NewColor(70, 86, 104, 210))

	fps := rl.GetFPS()
	ms := rl.GetFrameTime() * 1000.0
	line1 := fmt.Sprintf("FPS: %d (%.1f ms) | Chunks: %d/%d (LOD %d) | Map: %dx%d",
		fps, ms, tr.VisibleChunks, tr.TotalChunks, tr.ActiveLOD, ter.Width, ter.Height)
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
