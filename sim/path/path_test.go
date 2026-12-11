package path_test

import (
	"testing"
	"time"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim/path"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

func TestHPAStarCrossMapPhase1MainAndBudget(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/phase1_main")
	if err != nil {
		t.Fatalf("ReadPackageFS(phase1_main): %v", err)
	}
	ter := terrain.New(pkg, gd)
	ng := terrain.NewNavGrid(ter, nil)
	pf := path.NewHPAStar(ng)

	if len(ter.Meta.HQs) < 2 {
		t.Fatalf("expected 2 HQs on phase1_main")
	}
	start := ter.Meta.HQs[0].Pos
	goal := ter.Meta.HQs[1].Pos

	// 1. Cross-map HQ-to-HQ paths must succeed for every size class and stay collision-free
	for _, cls := range data.AllSizeClasses {
		wps, ok := pf.FindPathImmediate(cls, start, goal)
		if !ok || len(wps) == 0 {
			t.Fatalf("class %s: expected valid HQ-to-HQ path on phase1_main", cls)
		}
		ci := terrain.ClassIndex(cls)
		for i, wp := range wps {
			cx, cy := ng.WorldToCell(wp)
			if !ng.Passable(ci, cx, cy) {
				t.Fatalf("class %s: waypoint %d (%.1f,%.1f) lands on impassable cell", cls, i, wp.X, wp.Y)
			}
		}
		if wps[len(wps)-1].Dist(goal) > 8.0 {
			t.Fatalf("class %s: final waypoint %.1f too far from HQ goal %.1f", cls, wps[len(wps)-1], goal)
		}
	}

	// 2. Budgeted FIFO queue processes deterministically and deduplicates by Request.ID
	pf.Enqueue(path.Request{ID: 10, Class: data.SizeS, Start: start, Goal: vec.V2(120, 120)})
	pf.Enqueue(path.Request{ID: 20, Class: data.SizeM, Start: start, Goal: goal})
	pf.Enqueue(path.Request{ID: 10, Class: data.SizeS, Start: start, Goal: goal}) // updates ID 10 in-place
	if pf.QueueLen() != 2 {
		t.Fatalf("expected deduplicated QueueLen=2, got %d", pf.QueueLen())
	}
	var got []path.Result
	for pf.QueueLen() > 0 {
		got = append(got, pf.StepBudget(2000)...)
	}
	if len(got) != 2 || got[0].ID != 10 || got[1].ID != 20 || !got[0].Reachable || !got[1].Reachable {
		t.Fatalf("unexpected FIFO results: %+v", got)
	}
}

func TestHPAStarLarge2048PerformanceAndDeterminism(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	// Synthetic 1024x1024 map with a central cliff wall and two wide ramps
	const W, H = 1024, 1024
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "hpa_perf",
			Width:      W,
			Height:     H,
			Biome:      "temperate",
			WaterLevel: 2.0,
		},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, sw*sh),
	}
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			h := 6.0
			// Vertical ridge across x=512 with two open passes at y=220..300 and y=720..800
			inPass := (y >= 220 && y <= 300) || (y >= 720 && y <= 800)
			if !inPass && x >= 506 && x <= 518 {
				h = 18.0
			}
			pkg.Heights[y*W+x] = float32(h)
		}
	}
	ter := terrain.New(pkg, gd)
	ng := terrain.NewNavGrid(ter, nil)
	pf := path.NewHPAStar(ng)

	// Warm graph build, then time a cross-map query
	_, ok := pf.FindPathImmediate(data.SizeM, vec.V2(64, 512), vec.V2(960, 512))
	if !ok {
		t.Fatalf("expected HPA* to route around central cliff wall through pass")
	}

	t0 := time.Now()
	wps1, ok1 := pf.FindPathImmediate(data.SizeM, vec.V2(80, 120), vec.V2(940, 900))
	dur := time.Since(t0)
	wps2, ok2 := pf.FindPathImmediate(data.SizeM, vec.V2(80, 120), vec.V2(940, 900))
	if !ok1 || !ok2 || len(wps1) != len(wps2) {
		t.Fatalf("expected deterministic identical HPA* paths")
	}
	for i := range wps1 {
		if wps1[i] != wps2[i] {
			t.Fatalf("waypoint %d mismatch: %v != %v", i, wps1[i], wps2[i])
		}
	}
	if dur > 5*time.Millisecond {
		t.Fatalf("expected warmed cross-map 1024x1024 HPA* query < 5ms, took %v", dur)
	}
}

func TestHPAStarWheeledRoutingAndTrees(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	// 1. Cross-map phase1_main works for wheeled S and wheeled L layers too.
	pkgMain, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/phase1_main")
	if err != nil {
		t.Fatalf("ReadPackageFS(phase1_main): %v", err)
	}
	terMain := terrain.New(pkgMain, gd)
	ngMain := terrain.NewNavGrid(terMain, nil)
	pfMain := path.NewHPAStar(ngMain)
	pfMain.Prebuild()
	for _, ci := range []int{terrain.NavSWheeled, terrain.NavLWheeled} {
		wps, ok := pfMain.FindPathImmediateNav(ci, terMain.Meta.HQs[0].Pos, terMain.Meta.HQs[1].Pos)
		if !ok || len(wps) == 0 {
			t.Fatalf("navClass %d: expected valid HQ-to-HQ path on phase1_main", ci)
		}
		for i, wp := range wps {
			cx, cy := ngMain.WorldToCell(wp)
			if !ngMain.Passable(ci, cx, cy) {
				t.Fatalf("navClass %d: waypoint %d (%.1f,%.1f) lands on impassable cell", ci, i, wp.X, wp.Y)
			}
		}
	}

	// 2. River with a 0.60u north ford (y=24) and a 0.25u south crossing (y=96):
	//    - Tracked light_tank (NavS, wade 0.75) takes the shorter north ford.
	//    - Wheeled scout_buggy (NavSWheeled, wade 0.55) detours to the south shallow crossing.
	const W, H = 128, 128
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "wheeled_ford_test",
			Width:      W,
			Height:     H,
			Biome:      "temperate",
			WaterLevel: 2.0,
		},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, sw*sh),
	}
	waterID, _ := gd.Surfaces.SurfaceID("water")
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			h := 4.0
			dx := float64(x) - 64.0
			if dx < 0 {
				dx = -dx
			}
			bankT := 1.0 - vec.Smoothstep(5.0, 12.0, dx)
			if bankT > 0 {
				depth := 2.4 // deep river elsewhere
				if y >= 14 && y <= 36 {
					depth = 0.60 // tracked-S ford (blocks wheeled S)
				} else if y >= 88 && y <= 112 {
					depth = 0.25 // shallow crossing (all classes)
				}
				h = vec.Lerp(4.0, 2.0-depth, bankT)
			}
			pkg.Heights[y*W+x] = float32(h)
		}
	}
	for cy := 0; cy < sh; cy++ {
		for cx := 0; cx < sw; cx++ {
			wx, wy := cx*2+1, cy*2+1
			if pkg.Heights[wy*W+wx] < 2.0 {
				pkg.Surfaces[cy*sw+cx] = waterID
			}
		}
	}
	ter := terrain.New(pkg, gd)
	ng := terrain.NewNavGrid(ter, nil)
	pf := path.NewHPAStar(ng)

	start := vec.V2(24, 24)
	goal := vec.V2(104, 24)

	pf.Enqueue(path.Request{ID: 1, Class: data.SizeS, Wheeled: false, Start: start, Goal: goal})
	pf.Enqueue(path.Request{ID: 2, Class: data.SizeS, Wheeled: true, Start: start, Goal: goal})
	var resTracked, resWheeled path.Result
	for pf.QueueLen() > 0 {
		for _, r := range pf.StepBudget(4000) {
			if r.ID == 1 {
				resTracked = r
			} else if r.ID == 2 {
				resWheeled = r
			}
		}
	}
	if !resTracked.Reachable || !resWheeled.Reachable {
		t.Fatalf("expected both tracked and wheeled S paths to be reachable (tracked=%v wheeled=%v)",
			resTracked.Reachable, resWheeled.Reachable)
	}
	maxYTracked := 0.0
	for _, wp := range resTracked.Waypoints {
		if wp.Y > maxYTracked {
			maxYTracked = wp.Y
		}
	}
	maxYWheeled := 0.0
	for _, wp := range resWheeled.Waypoints {
		if wp.Y > maxYWheeled {
			maxYWheeled = wp.Y
		}
	}
	if maxYTracked > 45.0 {
		t.Fatalf("expected tracked S to cross directly via north 0.60u ford (maxY<=45), got maxY=%.1f", maxYTracked)
	}
	if maxYWheeled < 82.0 {
		t.Fatalf("expected wheeled S to detour via south 0.25u crossing (maxY>=82), got maxY=%.1f", maxYWheeled)
	}

	// 3. Tree wall from y=0..82 with an open south gap at y=86..120:
	//    - Tracked L (heavy_tank) crushes straight across y=32.
	//    - Foot XS (grunt_robot) weaves straight across y=32.
	//    - Wheeled L (missile_launcher) detours south through the open gap!
	treeDef := gd.Obstacles.Obstacles["tree"]
	treeMask := terrain.ClassMaskForObstacle(treeDef.CrushClasses, treeDef.PassClasses)
	var trees []terrain.ObstacleFootprint
	for ty := 4.0; ty <= 82.0; ty += 4.0 {
		trees = append(trees, terrain.ObstacleFootprint{
			Pos:            vec.V2(64, ty),
			Radius:         1.3,
			BlockClassMask: treeMask,
		})
	}
	flatPkg := &mapfmt.MapPackage{
		Meta:     mapfmt.MapMeta{Name: "tree_wall", Width: W, Height: H, Biome: "temperate", WaterLevel: 0},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, sw*sh),
	}
	for i := range flatPkg.Heights {
		flatPkg.Heights[i] = 4.0
	}
	terTrees := terrain.New(flatPkg, gd)
	ngTrees := terrain.NewNavGrid(terTrees, trees)
	pfTrees := path.NewHPAStar(ngTrees)

	tStart, tGoal := vec.V2(24, 32), vec.V2(104, 32)
	wpsXS, okXS := pfTrees.FindPathImmediateNav(terrain.NavXS, tStart, tGoal)
	wpsL, okL := pfTrees.FindPathImmediateNav(terrain.NavL, tStart, tGoal)
	wpsLW, okLW := pfTrees.FindPathImmediateNav(terrain.NavLWheeled, tStart, tGoal)
	if !okXS || !okL || !okLW {
		t.Fatalf("expected reachable paths across tree wall map (XS=%v L=%v LW=%v)", okXS, okL, okLW)
	}
	maxY := func(wps []vec.Vec2) float64 {
		m := 0.0
		for _, wp := range wps {
			if wp.Y > m {
				m = wp.Y
			}
		}
		return m
	}
	if maxY(wpsXS) > 44.0 || maxY(wpsL) > 44.0 {
		t.Fatalf("expected XS and tracked L to go straight through trees (maxY<=44), got XS=%.1f L=%.1f",
			maxY(wpsXS), maxY(wpsL))
	}
	if maxY(wpsLW) < 84.0 {
		t.Fatalf("expected wheeled L (missile_launcher) to detour south around trees (maxY>=84), got %.1f", maxY(wpsLW))
	}
}

// BenchmarkHPAStarCrossMap benchmarks warmed cross-map 1024x1024 HPA* + SmoothPath queries.
func BenchmarkHPAStarCrossMap(b *testing.B) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		b.Fatalf("load data: %v", err)
	}
	const W, H = 1024, 1024
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "hpa_bench",
			Width:      W,
			Height:     H,
			Biome:      "temperate",
			WaterLevel: 2.0,
		},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, sw*sh),
	}
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			h := 6.0
			inPass := (y >= 220 && y <= 300) || (y >= 720 && y <= 800)
			if !inPass && x >= 506 && x <= 518 {
				h = 18.0
			}
			pkg.Heights[y*W+x] = float32(h)
		}
	}
	ter := terrain.New(pkg, gd)
	ng := terrain.NewNavGrid(ter, nil)
	pf := path.NewHPAStar(ng)
	// Warm cluster graph
	pf.FindPathImmediate(data.SizeM, vec.V2(80, 120), vec.V2(940, 900))

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := pf.FindPathImmediate(data.SizeM, vec.V2(80, 120), vec.V2(940, 900)); !ok {
			b.Fatalf("expected reachable path")
		}
	}
}
