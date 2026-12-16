package path_test

import (
	"math"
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

// TestHPAStarTrackedAndWheeledFollowCurvedRoadOverOpenGrass reproduces the snapshot bug where a
// tracked tank standing beside a paved road with unobstructed grass LOS to a distant down-road goal
// bypassed HPA*/SmoothPath and cut straight across slow grass instead of snapping onto the road.
func TestHPAStarTrackedAndWheeledFollowCurvedRoadOverOpenGrass(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	const W, H = 320, 320
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "road_follow_open_grass",
			Width:      W,
			Height:     H,
			Biome:      "abandoned_earth",
			WaterLevel: 0,
		},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, sw*sh),
	}
	for i := range pkg.Heights {
		pkg.Heights[i] = 6.0
	}
	roadID, _ := gd.Surfaces.SurfaceID("road")
	// Gentle arched paved highway from (40, 64) curving up through (160, 46) to (280, 64)
	// (intentionally crossing 32u HPA* cluster borders near y=46..64 away from 1/4 & 3/4 marks).
	roadYAt := func(wx float64) float64 {
		u := (wx - 160.0) / 120.0
		return 46.0 + 18.0*u*u
	}
	for cy := 0; cy < sh; cy++ {
		wy := float64(cy*2 + 1)
		for cx := 0; cx < sw; cx++ {
			wx := float64(cx*2 + 1)
			if wx >= 32 && wx <= 288 {
				ry := roadYAt(wx)
				if wy >= ry-5.5 && wy <= ry+5.5 {
					pkg.Surfaces[cy*sw+cx] = roadID
				}
			}
		}
	}

	ter := terrain.New(pkg, gd)
	ng := terrain.NewNavGrid(ter, nil)
	pf := path.NewHPAStar(ng)
	pf.Prebuild()

	// Start 12u south of the road on open grass at (44, 78); goal on the road at (276, 64).
	// Note: straight line (44,78)->(276,64) across grass has 100% clear NavGrid HasLineOfSight!
	start := vec.V2(44, 78)
	goal := vec.V2(276, 64)
	if !ng.HasLineOfSight(terrain.NavS, start, goal) {
		t.Fatalf("expected unobstructed grass LOS from start to goal in test setup")
	}

	for _, ci := range []int{terrain.NavS, terrain.NavM, terrain.NavL, terrain.NavSWheeled} {
		wps, ok := pf.FindPathImmediateNav(ci, start, goal)
		if !ok || len(wps) < 2 {
			t.Fatalf("ci=%d: expected multi-waypoint road-following path, got ok=%v wps=%v", ci, ok, wps)
		}
		// Sample points along the returned polyline over the middle 70% of X [80..240]
		// and verify the smoothed path stays right on the curved paved road!
		prev := start
		roadSamples, totalSamples := 0, 0
		for _, wp := range wps {
			segLen := prev.Dist(wp)
			steps := int(segLen/2.0) + 1
			for s := 1; s <= steps; s++ {
				p := prev.Lerp(wp, float64(s)/float64(steps))
				if p.X >= 85 && p.X <= 245 {
					totalSamples++
					cx, cy := ng.WorldToCell(p)
					if ng.IsFastRoadCell(cx, cy) {
						roadSamples++
					}
				}
			}
			prev = wp
		}
		roadFrac := float64(roadSamples) / float64(totalSamples)
		if roadFrac < 0.95 {
			t.Fatalf("ci=%d: expected >=95%% of mid-route on curved road, got %.1f%% (wps=%v)", ci, roadFrac*100, wps)
		}
	}
}

// TestHPAStarVehiclesFollowAsphaltCornersAndSBendWhileRobotsShortcut verifies both snapshot scenarios:
//  1. 90-degree HQ asphalt road loop (~1.55x longer than cutting diagonally across open grass):
//     tracked and wheeled vehicles follow the asphalt loop, while foot robots take their faster grass diagonal.
//  2. Long 360u S-curving asphalt road across HPA* cluster seams: smoothed vehicle chords stay 100%
//     locked inside the asphalt carriageway without cutting straight chords across grass bends.
func TestHPAStarVehiclesFollowAsphaltCornersAndSBendWhileRobotsShortcut(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	roadID, _ := gd.Surfaces.SurfaceID("road")
	concreteID, _ := gd.Surfaces.SurfaceID("concrete")

	// Scenario A (Snapshot 1): HQ concrete apron at (50, 96) connected to an asphalt road going NE to
	// a 90-degree bend at (92, 52), then SE to (148, 108), then S to goal (148, 160).
	// Direct grass diagonal is ~117u; full asphalt road is ~178u (~1.52x distance).
	{
		const W, H = 256, 256
		sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
		pkg := &mapfmt.MapPackage{
			Meta:     mapfmt.MapMeta{Name: "hq_road_corner", Width: W, Height: H, Biome: "abandoned_earth"},
			Heights:  make([]float32, W*H),
			Surfaces: make([]uint8, sw*sh),
		}
		for i := range pkg.Heights {
			pkg.Heights[i] = 8.0
		}
		segDist := func(p, a, b vec.Vec2) float64 {
			ab := b.Sub(a)
			l2 := ab.LenSq()
			if l2 < 1e-6 {
				return p.Dist(a)
			}
			u := vec.Clamp(p.Sub(a).Dot(ab)/l2, 0, 1)
			return p.Dist(a.Add(ab.Scale(u)))
		}
		p0 := vec.V2(52, 92)
		p1 := vec.V2(92, 52)
		p2 := vec.V2(148, 108)
		p3 := vec.V2(148, 164)
		for cy := 0; cy < sh; cy++ {
			wy := float64(cy*2 + 1)
			for cx := 0; cx < sw; cx++ {
				wx := float64(cx*2 + 1)
				pt := vec.V2(wx, wy)
				if wx >= 38 && wx <= 58 && wy >= 84 && wy <= 108 {
					pkg.Surfaces[cy*sw+cx] = concreteID
				} else if segDist(pt, p0, p1) <= 5.5 || segDist(pt, p1, p2) <= 5.5 || segDist(pt, p2, p3) <= 5.5 {
					pkg.Surfaces[cy*sw+cx] = roadID
				}
			}
		}
		ter := terrain.New(pkg, gd)
		ng := terrain.NewNavGrid(ter, nil)
		pf := path.NewHPAStar(ng)
		pf.Prebuild()

		start := vec.V2(50, 96)
		goal := vec.V2(148, 158)
		roadFraction := func(wps []vec.Vec2) float64 {
			prev := start
			onR, tot := 0, 0
			for _, wp := range wps {
				steps := int(prev.Dist(wp)/1.5) + 1
				for s := 1; s <= steps; s++ {
					p := prev.Lerp(wp, float64(s)/float64(steps))
					tot++
					cx, cy := ng.WorldToCell(p)
					if ng.IsFastRoadCell(cx, cy) {
						onR++
					}
				}
				prev = wp
			}
			return float64(onR) / float64(tot)
		}

		for _, ci := range []int{terrain.NavS, terrain.NavSWheeled} {
			wps, ok := pf.FindPathImmediateNav(ci, start, goal)
			if !ok {
				t.Fatalf("Scenario A ci=%d unreachable", ci)
			}
			if frac := roadFraction(wps); frac < 0.94 {
				t.Fatalf("Scenario A ci=%d: expected vehicle to follow 90-deg asphalt road (>=94%% on road), got %.1f%% wps=%v",
					ci, frac*100, wps)
			}
		}
		// Foot robot (0.88 grass vs 0.95 road) chooses its faster direct grass shortcut (< 50% on road)
		footWPs, ok := pf.FindPathImmediateNav(terrain.NavXS, start, goal)
		if !ok {
			t.Fatalf("Scenario A foot unreachable")
		}
		if frac := roadFraction(footWPs); frac > 0.50 {
			t.Fatalf("Scenario A foot: expected robot to take faster direct grass shortcut (<50%% on road), got %.1f%% wps=%v",
				frac*100, footWPs)
		}
	}

	// Scenario B (Snapshot 2): 380u winding S-curve asphalt road across HPA* clusters.
	// Every smoothed segment of vehicles must stay 100% on the asphalt road (0 off-road grass chords).
	{
		const W, H = 512, 256
		sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
		pkg := &mapfmt.MapPackage{
			Meta:     mapfmt.MapMeta{Name: "s_bend_asphalt", Width: W, Height: H, Biome: "abandoned_earth"},
			Heights:  make([]float32, W*H),
			Surfaces: make([]uint8, sw*sh),
		}
		for i := range pkg.Heights {
			pkg.Heights[i] = 8.0
		}
		roadY := func(wx float64) float64 {
			// S-bend oscillating +/-24u across HPA* horizontal cluster borders y=96 and y=128
			tPhase := (wx - 40.0) / 360.0
			return 116.0 + 24.0*vec.Clamp(math.Sin(tPhase*2.0*math.Pi), -1, 1)
		}
		for cy := 0; cy < sh; cy++ {
			wy := float64(cy*2 + 1)
			for cx := 0; cx < sw; cx++ {
				wx := float64(cx*2 + 1)
				if wx >= 32 && wx <= 424 {
					ry := roadY(wx)
					if wy >= ry-5.5 && wy <= ry+5.5 {
						pkg.Surfaces[cy*sw+cx] = roadID
					}
				}
			}
		}
		ter := terrain.New(pkg, gd)
		ng := terrain.NewNavGrid(ter, nil)
		pf := path.NewHPAStar(ng)
		pf.Prebuild()

		start := vec.V2(44, roadY(44))
		goal := vec.V2(404, roadY(404))
		for _, ci := range []int{terrain.NavS, terrain.NavM, terrain.NavSWheeled} {
			wps, ok := pf.FindPathImmediateNav(ci, start, goal)
			if !ok || len(wps) < 3 {
				t.Fatalf("Scenario B ci=%d: expected multi-chord S-bend path, got ok=%v wps=%v", ci, ok, wps)
			}
			prev := start
			for idx, wp := range wps {
				if !ng.IsAllFastRoadSegment(prev, wp) {
					t.Fatalf("Scenario B ci=%d: chord %d (%v -> %v) stepped off asphalt road onto grass! full wps=%v",
						ci, idx, prev, wp, wps)
				}
				prev = wp
			}
		}
	}
}
