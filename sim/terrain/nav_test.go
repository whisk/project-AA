package terrain_test

import (
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

func TestNavGridClearanceWadingComponentsAndDynamicUpdate(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	// Build a 128x64 test map split N-S by a water river:
	//   - North half (y < 32): shallow ford of depth 0.95u (passable for M/L/XL, blocked for S!)
	//   - South half (y >= 32): deep river of depth 2.6u (blocked for ALL classes)
	const W, H = 128, 64
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "nav_test",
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
			bankT := 1.0 - vec.Smoothstep(8.0, 18.0, absF(float64(x)-64.0))
			if bankT > 0 {
				deepT := vec.Smoothstep(28.0, 34.0, float64(y))
				bed := vec.Lerp(1.05, -0.6, deepT) // north: 0.95u shallow ford; south: 2.6u deep river
				h = vec.Lerp(4.0, bed, bankT)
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

	// Add a static rock outcrop blocking the middle of the shallow ford (64, 15)
	rock := terrain.ObstacleFootprint{Pos: vec.V2(64, 15), Radius: 10.0}
	ter := terrain.New(pkg, gd)
	ng := terrain.NewNavGrid(ter, []terrain.ObstacleFootprint{rock})

	ciS := terrain.ClassIndex(data.SizeS)
	ciL := terrain.ClassIndex(data.SizeL)

	westX, westY := ng.WorldToCell(vec.V2(24, 16))
	eastX, eastY := ng.WorldToCell(vec.V2(104, 16))

	// 1. Light tank (S) cannot cross either the 0.95u ford or the deep south channel
	if ng.SameComponent(ciS, westX, westY, eastX, eastY) {
		t.Fatalf("expected class S to be split across 0.95u river (wadeDepth 0.75)")
	}
	// 2. Heavy tank (L) is initially blocked at the ford by the huge rock outcrop (radius 10 across y=5..25)
	if ng.SameComponent(ciL, westX, westY, eastX, eastY) {
		t.Fatalf("expected class L to be blocked across ford while rock outcrop is intact")
	}

	// 3. Destroy the rock outcrop -> local UpdateStaticObstacles must immediately open the ford for L!
	ng.UpdateStaticObstacles(50, 2, 78, 28, nil)
	if !ng.SameComponent(ciL, westX, westY, eastX, eastY) {
		t.Fatalf("expected class L to connect across 0.95u ford once rock outcrop is destroyed")
	}
	// S must STILL be unable to cross the 0.95u ford
	if ng.SameComponent(ciS, westX, westY, eastX, eastY) {
		t.Fatalf("expected class S to remain unable to cross 0.95u ford even after rock removal")
	}

	// 4. NearestInComponent snaps a click inside deep water to the west bank in S's component
	westComp := ng.ComponentAt(ciS, westX, westY)
	sx, sy, ok := ng.NearestInComponent(ciS, vec.V2(64, 48), westComp, 24)
	if !ok {
		t.Fatalf("expected NearestInComponent to snap deep-water click onto reachable west shore")
	}
	snapPos := ng.CellCenter(sx, sy)
	if snapPos.X >= 58 {
		t.Fatalf("expected snapped west-component shoreline cell to be west of river (<58), got %.1f", snapPos.X)
	}
}

func absF(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
