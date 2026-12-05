package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client"
	"github.com/whisk/project-aa/client/render"
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/phys"
	"github.com/whisk/project-aa/sim/phys/box2d"
	"github.com/whisk/project-aa/sim/phys/chipmunk"
)

type backendDef struct {
	name    string
	factory phys.Factory
}

var allBackends = []backendDef{
	{"box2d", box2d.New},
	{"chipmunk", chipmunk.New},
}

func main() {
	benchFlag := flag.Bool("bench", false, "run 2000-tick determinism, parallel safety, stability, and step-time benchmarks")
	seqDirFlag := flag.String("seq-dir", "", "render GIF-like screenshot comparison strips into directory")
	interFlag := flag.Bool("interactive", false, "open interactive physics viewer window")
	sceneFlag := flag.String("scene", "blast", "scene for interactive mode: push|blast|cliff|wrecks|chokepoint")
	backendFlag := flag.String("backend", "box2d", "initial backend for interactive mode: box2d|chipmunk")
	ticksFlag := flag.Int("ticks", 2000, "ticks per benchmark run")
	flag.Parse()

	gd, err := data.LoadEmbedded()
	if err != nil {
		fmt.Fprintf(os.Stderr, "load data: %v\n", err)
		os.Exit(1)
	}

	if *interFlag {
		if err := runInteractive(*sceneFlag, *backendFlag, gd); err != nil {
			fmt.Fprintf(os.Stderr, "interactive error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if *seqDirFlag != "" {
		if err := renderSequences(*seqDirFlag, gd); err != nil {
			fmt.Fprintf(os.Stderr, "render sequences error: %v\n", err)
			os.Exit(1)
		}
	}

	if *benchFlag || *seqDirFlag == "" {
		if err := runBenchmarks(*ticksFlag, gd); err != nil {
			fmt.Fprintf(os.Stderr, "benchmark error: %v\n", err)
			os.Exit(1)
		}
	}
}

type benchMetrics struct {
	backend         string
	scene           string
	deterministic   bool
	parallelSafe    bool
	hash            string
	meanMs          float64
	p50Ms           float64
	p95Ms           float64
	maxMs           float64
	maxSpeed        float64
	maxOverlapRatio float64
	nanOrInf        bool
}

func runBenchmarks(ticks int, gd *data.GameData) error {
	fmt.Printf("=== physbench: %d ticks per run (3 sequential runs + 8 parallel goroutines) ===\n\n", ticks)

	scenes := []string{"push", "blast", "cliff", "wrecks", "chokepoint", "bench400"}
	var results []benchMetrics

	for _, be := range allBackends {
		for _, scName := range scenes {
			m, err := evalScene(be, scName, ticks, gd)
			if err != nil {
				return err
			}
			results = append(results, m)
			fmt.Printf("%-9s | %-10s | det=%-5v | par=%-5v | mean=%5.3f ms | p95=%5.3f ms | max=%5.3f ms | maxSpd=%5.1f | maxOvlp=%4.2f | hash=%s\n",
				m.backend, m.scene, m.deterministic, m.parallelSafe,
				m.meanMs, m.p95Ms, m.maxMs, m.maxSpeed, m.maxOverlapRatio, m.hash[:12])
		}
		fmt.Println()
	}

	return nil
}

func evalScene(be backendDef, scName string, ticks int, gd *data.GameData) (benchMetrics, error) {
	var hashes [3]string
	var stepDurs []float64
	var maxSpeed, maxOvlp float64
	var nanOrInf bool

	// 1. Three sequential runs of `ticks` ticks
	for run := 0; run < 3; run++ {
		sc, err := NewScene(scName, be.factory, gd)
		if err != nil {
			return benchMetrics{}, err
		}
		if run == 0 {
			stepDurs = make([]float64, 0, ticks)
		}
		for t := 0; t < ticks; t++ {
			t0 := time.Now()
			sc.Step()
			if run == 0 {
				stepDurs = append(stepDurs, float64(time.Since(t0).Nanoseconds())/1e6)
				// Sample stability every 20 ticks on run 0
				if t%20 == 0 {
					sp, ov, bad := checkStability(sc.World)
					if bad {
						nanOrInf = true
					}
					if sp > maxSpeed {
						maxSpeed = sp
					}
					if ov > maxOvlp {
						maxOvlp = ov
					}
				}
			}
		}
		hashes[run] = sc.World.StateHash()
		sc.Destroy()
	}

	det := (hashes[0] == hashes[1]) && (hashes[1] == hashes[2]) && !nanOrInf

	// 2. Parallel safety & determinism: 8 concurrent goroutines running the exact same scene
	parSafe := true
	if scName == "bench400" || scName == "chokepoint" {
		const workers = 8
		parHashes := make([]string, workers)
		var wg sync.WaitGroup
		wg.Add(workers)
		for w := 0; w < workers; w++ {
			go func(idx int) {
				defer wg.Done()
				sc, err := NewScene(scName, be.factory, gd)
				if err != nil {
					return
				}
				defer sc.Destroy()
				for t := 0; t < ticks; t++ {
					sc.Step()
				}
				parHashes[idx] = sc.World.StateHash()
			}(w)
		}
		wg.Wait()
		for _, ph := range parHashes {
			if ph != hashes[0] {
				parSafe = false
				break
			}
		}
	}

	sort.Float64s(stepDurs)
	var sum float64
	for _, d := range stepDurs {
		sum += d
	}
	n := len(stepDurs)
	return benchMetrics{
		backend:         be.name,
		scene:           scName,
		deterministic:   det,
		parallelSafe:    parSafe,
		hash:            hashes[0],
		meanMs:          sum / float64(n),
		p50Ms:           stepDurs[n/2],
		p95Ms:           stepDurs[int(float64(n)*0.95)],
		maxMs:           stepDurs[n-1],
		maxSpeed:        maxSpeed,
		maxOverlapRatio: maxOvlp,
		nanOrInf:        nanOrInf,
	}, nil
}

func checkStability(w *phys.World) (maxSpeed, maxOverlapRatio float64, nanOrInf bool) {
	bodies := w.Bodies()
	var dyn []phys.BodyState
	for _, b := range bodies {
		if b.Spec.Static || b.Sunk {
			continue
		}
		if math.IsNaN(b.Pos.X) || math.IsNaN(b.Pos.Y) || math.IsNaN(b.Z) ||
			math.IsInf(b.Pos.X, 0) || math.IsInf(b.Pos.Y, 0) {
			return 0, 0, true
		}
		sp := math.Hypot(b.Vel.X, b.Vel.Y)
		if sp > maxSpeed {
			maxSpeed = sp
		}
		dyn = append(dyn, b)
	}
	// Check pairwise overlap among grounded/co-altitude bodies
	for i := 0; i < len(dyn); i++ {
		for j := i + 1; j < len(dyn); j++ {
			a, b := dyn[i], dyn[j]
			if math.Abs(a.Z-b.Z) > 1.5 {
				continue
			}
			// Use inscribed hull minor half-width (0.72 * Radius) for box overlap check
			rSum := (a.Spec.Radius + b.Spec.Radius) * 0.72
			d := a.Pos.Dist(b.Pos)
			if d < rSum && rSum > 0 {
				ratio := (rSum - d) / rSum
				if ratio > maxOverlapRatio {
					maxOverlapRatio = ratio
				}
			}
		}
	}
	return maxSpeed, maxOverlapRatio, false
}

// renderSequences captures 5-frame filmstrips for push, blast, cliff, and wrecks on both backends,
// writing side-by-side comparison PNGs (Top row: Box2D v3, Bottom row: Chipmunk2D).
func renderSequences(outDir string, gd *data.GameData) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}

	const frameW, frameH = 380, 300
	rl.SetTraceLogLevel(rl.LogWarning)
	rl.SetConfigFlags(rl.FlagWindowHidden | rl.FlagMsaa4xHint)
	rl.InitWindow(frameW, frameH, "physbench-seq")
	defer rl.CloseWindow()

	rt := rl.LoadRenderTexture(frameW, frameH)
	defer rl.UnloadRenderTexture(rt)

	sm := render.NewShadowMap(render.ShadowMapResolution)
	defer sm.Unload()

	type seqSpec struct {
		scene string
		ticks []int
	}
	specs := []seqSpec{
		{scene: "push", ticks: []int{5, 55, 105, 155, 210}},
		{scene: "blast", ticks: []int{4, 10, 20, 34, 65}},
		{scene: "cliff", ticks: []int{5, 25, 45, 70, 105}},
		{scene: "wrecks", ticks: []int{5, 60, 115, 170, 230}},
	}

	for _, sp := range specs {
		const pad = 6
		cols := len(sp.ticks)
		stripW := cols*frameW + (cols+1)*pad
		stripH := 2*frameH + 3*pad
		strip := image.NewRGBA(image.Rect(0, 0, stripW, stripH))
		draw.Draw(strip, strip.Bounds(), &image.Uniform{color.RGBA{18, 22, 28, 255}}, image.Point{}, draw.Src)

		for row, be := range allBackends {
			sc, err := NewScene(sp.scene, be.factory, gd)
			if err != nil {
				return err
			}
			view := sim.NewStaticView(sc.Terrain, gd)
			tr := render.NewTerrainRenderer(view)
			ur := render.NewUnitRenderer(tr.SunDir())
			ur.BindTerrainCue(tr)

			cam := client.NewCamera(sc.Terrain.Width, sc.Terrain.Height, 90.0)
			cam.X, cam.Y = sc.DefaultCamX, sc.DefaultCamY
			cam.OrthoHeight = sc.DefaultZoom

			aspect := float64(frameW) / float64(frameH)
			minX, minY, maxX, maxY := cam.VisibleBounds(aspect)

			frameIdx := 0
			maxTick := sp.ticks[len(sp.ticks)-1]
			for t := 0; t <= maxTick; t++ {
				if frameIdx < len(sp.ticks) && t == sp.ticks[frameIdx] {
					items := sc.RenderItems()

					// Pass 1: Directional shadow depth pass BEFORE binding offscreen color target rt
					animTime := float64(t) / 30.0
					sMinX, sMinY, sMaxX, sMaxY := sm.BeginPass(tr.SunDir(), minX, minY, maxX, maxY, sc.Terrain.WaterLevel+6.0)
					tr.DrawShadowPass(view, sm, sMinX, sMinY, sMaxX, sMaxY, cam.OrthoHeight, animTime)
					ur.DrawShadowPass(sm, sc.Terrain, items, sMinX, sMinY, sMaxX, sMaxY)
					sm.EndPass()

					// Pass 2: Main shaded & shadowed scene pass into rt
					rl.BeginTextureMode(rt)
					rl.ClearBackground(rl.NewColor(20, 26, 34, 255))
					cam.Begin3D()
					tr.Draw(view, sm, minX, minY, maxX, maxY, cam.OrthoHeight, animTime)
					ur.Draw(sm, sc.Terrain, items, minX, minY, maxX, maxY)
					// Visual blast flash ring on blast scene right after detonation
					if sp.scene == "blast" && t >= 6 && t <= 16 {
						r := float32(2.0 + float64(t-6)*1.5)
						rl.DrawCylinderWires(rl.NewVector3(64, float32(sc.Terrain.HeightAt(64, 64))+0.5, 64), r, r, 0.2, 24, rl.NewColor(255, 190, 70, 220))
					}
					cam.End3D()

					// Crisp corner badge with backend + tick
					rl.DrawRectangle(6, 6, 172, 24, rl.NewColor(10, 14, 20, 195))
					label := fmt.Sprintf("%s | %s t=%d", be.name, sp.scene, t)
					rl.DrawText(label, 12, 11, 14, rl.RayWhite)
					rl.EndTextureMode()

					rlImg := rl.LoadImageFromTexture(rt.Texture)
					rl.ImageFlipVertical(rlImg)
					goImg := rlImg.ToImage()
					rl.UnloadImage(rlImg)

					ox := pad + frameIdx*(frameW+pad)
					oy := pad + row*(frameH+pad)
					dstRect := image.Rect(ox, oy, ox+frameW, oy+frameH)
					draw.Draw(strip, dstRect, goImg, goImg.Bounds().Min, draw.Src)

					frameIdx++
				}
				sc.Step()
			}

			ur.Unload()
			tr.Unload()
			sc.Destroy()
		}

		outPath := filepath.Join(outDir, fmt.Sprintf("compare_%s.png", sp.scene))
		f, err := os.Create(outPath)
		if err != nil {
			return err
		}
		err = png.Encode(f, strip)
		f.Close()
		if err != nil {
			return err
		}
		fmt.Printf("wrote sequence strip %s\n", outPath)
	}
	return nil
}

func runInteractive(initialScene, initialBackend string, gd *data.GameData) error {
	rl.SetTraceLogLevel(rl.LogWarning)
	rl.SetConfigFlags(rl.FlagWindowHighdpi | rl.FlagWindowResizable | rl.FlagMsaa4xHint | rl.FlagVsyncHint)
	rl.InitWindow(1280, 720, "physbench — interactive spike viewer")
	defer rl.CloseWindow()
	rl.SetTargetFPS(60)

	curSceneName := initialScene
	curBackendIdx := 0
	if initialBackend == "chipmunk" {
		curBackendIdx = 1
	}

	var sc *BenchScene
	var tr *render.TerrainRenderer
	var ur *render.UnitRenderer
	var view sim.View
	var cam *client.Camera
	input := client.NewInputState(client.InputAuto)

	sm := render.NewShadowMap(render.ShadowMapResolution)
	defer sm.Unload()

	reload := func() error {
		if ur != nil {
			ur.Unload()
		}
		if tr != nil {
			tr.Unload()
		}
		if sc != nil {
			sc.Destroy()
		}
		var err error
		sc, err = NewScene(curSceneName, allBackends[curBackendIdx].factory, gd)
		if err != nil {
			return err
		}
		view = sim.NewStaticView(sc.Terrain, gd)
		tr = render.NewTerrainRenderer(view)
		ur = render.NewUnitRenderer(tr.SunDir())
		ur.BindTerrainCue(tr)
		cam = client.NewCamera(sc.Terrain.Width, sc.Terrain.Height, 90.0)
		cam.X, cam.Y = sc.DefaultCamX, sc.DefaultCamY
		cam.OrthoHeight = sc.DefaultZoom
		return nil
	}
	if err := reload(); err != nil {
		return err
	}
	defer func() {
		if ur != nil {
			ur.Unload()
		}
		if tr != nil {
			tr.Unload()
		}
		if sc != nil {
			sc.Destroy()
		}
	}()

	paused := false
	accum := 0.0
	tickDt := 1.0 / float64(gd.Physics.TickRate)

	sceneKeys := map[int32]string{
		rl.KeyOne:   "push",
		rl.KeyTwo:   "blast",
		rl.KeyThree: "cliff",
		rl.KeyFour:  "wrecks",
		rl.KeyFive:  "chokepoint",
	}

	for !rl.WindowShouldClose() {
		dt := float64(rl.GetFrameTime())
		if dt > 0.1 {
			dt = 0.1
		}

		for k, name := range sceneKeys {
			if rl.IsKeyPressed(k) {
				curSceneName = name
				_ = reload()
			}
		}
		if rl.IsKeyPressed(rl.KeyB) {
			curBackendIdx = (curBackendIdx + 1) % len(allBackends)
			_ = reload()
		}
		if rl.IsKeyPressed(rl.KeyR) {
			_ = reload()
		}
		if rl.IsKeyPressed(rl.KeySpace) {
			paused = !paused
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
		hoverPos, hoverOK := cam.PickTerrain(act.MouseFBX, act.MouseFBY, fbW, fbH, sc.Terrain)

		if rl.IsKeyPressed(rl.KeyX) && hoverOK {
			sc.World.Explode(hoverPos.XY(), 0, 16.0, 240.0, 0.90, 100.0, uint64(sc.Tick+1))
		}

		if !paused {
			accum += dt
			for accum >= tickDt {
				sc.Step()
				accum -= tickDt
			}
		}

		aspect := fbW / math.Max(1, fbH)
		minX, minY, maxX, maxY := cam.VisibleBounds(aspect)
		items := sc.RenderItems()

		rl.BeginDrawing()

		// Pass 1: Directional shadow depth pass
		animTime := rl.GetTime()
		sMinX, sMinY, sMaxX, sMaxY := sm.BeginPass(tr.SunDir(), minX, minY, maxX, maxY, sc.Terrain.WaterLevel+6.0)
		tr.DrawShadowPass(view, sm, sMinX, sMinY, sMaxX, sMaxY, cam.OrthoHeight, animTime)
		ur.DrawShadowPass(sm, sc.Terrain, items, sMinX, sMinY, sMaxX, sMaxY)
		sm.EndPass()

		// Pass 2: Main shaded & shadowed scene pass
		rl.ClearBackground(rl.NewColor(20, 26, 34, 255))
		cam.Begin3D()
		tr.Draw(view, sm, minX, minY, maxX, maxY, cam.OrthoHeight, animTime)
		ur.Draw(sm, sc.Terrain, items, minX, minY, maxX, maxY)
		cam.End3D()

		rl.DrawRectangle(10, 10, 620, 62, rl.NewColor(12, 16, 22, 195))
		rl.DrawText(fmt.Sprintf("Backend: %s (B to swap) | Scene: %s (1-5) | Tick: %d | Bodies: %d | FPS: %d",
			allBackends[curBackendIdx].name, curSceneName, sc.Tick, sc.World.DynamicBodyCount(), rl.GetFPS()), 18, 18, 14, rl.RayWhite)
		rl.DrawText("Controls: 1=push 2=blast 3=cliff 4=wrecks 5=chokepoint | B=swap backend | R=restart | Space=pause | X=blast at cursor",
			18, 42, 12, rl.NewColor(180, 210, 235, 255))
		rl.EndDrawing()
	}
	return nil
}
