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
