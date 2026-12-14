package sim_test

import (
	"math"
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// makeRiverBridgeMap builds a clean 256x256 map bisected by a deep N-S river (x=104..152, bedZ=-0.8u,
// WaterLevel=2.0u -> 2.8u deep water!) spanned by a 3D segmented highway bridge at y=128 (width=20u).
func makeRiverBridgeMap(t *testing.T, style string, width float64) *terrain.Terrain {
	t.Helper()
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	const W, H = 256, 256
	const waterLevel = 2.0
	heights := make([]float32, W*H)
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			fx := float64(x)
			dist := math.Abs(fx - 128.0)
			var h float64
			if dist < 22.0 {
				h = -0.8 // deep 2.8u river channel (impassable to all units!)
			} else if dist < 34.0 {
				u := (dist - 22.0) / 12.0
				s := u * u * (3.0 - 2.0*u)
				h = vec.Lerp(-0.8, 4.0, s)
			} else {
				h = 4.0
			}
			heights[y*W+x] = float32(h)
		}
	}
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	surfaces := make([]uint8, sw*sh)
	sectorGrid := make([]int16, sw*sh)
	for cy := 0; cy < sh; cy++ {
		for cx := 0; cx < sw; cx++ {
			wx := cx*2 + 1
			if float64(heights[(cy*2+1)*W+wx]) < waterLevel {
				surfaces[cy*sw+cx] = 7 // water
			}
			sectorGrid[cy*sw+cx] = 0
		}
	}

	// 6 segments spanning x=96..160 (length=10.67 each) at DeckZ=4.2u (above WaterLevel=2.0u)
	const nSeg = 6
	startX, endX := 96.0, 160.0
	segLen := (endX - startX) / float64(nSeg)
	segs := make([]mapfmt.BridgeSegmentSpec, nSeg)
	for i := 0; i < nSeg; i++ {
		x0 := startX + float64(i)*segLen
		x1 := x0 + segLen
		u0 := float64(i) / float64(nSeg)
		u1 := float64(i+1) / float64(nSeg)
		z0 := 4.0 + 0.45*4.0*u0*(1.0-u0)
		z1 := 4.0 + 0.45*4.0*u1*(1.0-u1)
		segs[i] = mapfmt.BridgeSegmentSpec{
			ID:     i + 1,
			Pos:    vec.V2(0.5*(x0+x1), 128.0),
			Angle:  0,
			Length: segLen,
			Width:  width,
			DeckZ0: z0,
			DeckZ1: z1,
		}
	}

	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "bridge_test",
			Width:      W,
			Height:     H,
			MaxHeight:  64.0,
			WaterLevel: waterLevel,
			Biome:      "abandoned_earth",
			Bridges: []mapfmt.BridgeSpec{
				{
					ID:         1,
					Style:      style,
					Width:      width,
					StartPos:   vec.V2(startX, 128.0),
					EndPos:     vec.V2(endX, 128.0),
					DeckZStart: 4.0,
					DeckZEnd:   4.0,
					CrownZ:     4.45,
					Segments:   segs,
				},
			},
			Sectors: []mapfmt.SectorSpec{{ID: 0, Name: "Test", HomePlayer: -1, CenterPos: vec.V2(128, 128)}},
		},
		Heights:    heights,
		Surfaces:   surfaces,
		SectorGrid: sectorGrid,
	}
	return terrain.New(pkg, gd)
}

func TestBridge3DXLCrossingAndCollapsePhysics(t *testing.T) {
	ter := makeRiverBridgeMap(t, "highway", 20.0)

	// 1. Verify RawHeightAt keeps the true underwater riverbed while HeightAt lifts onto the bridge deck!
	if raw := ter.RawHeightAt(128, 128); raw >= ter.WaterLevel {
		t.Fatalf("expected RawHeightAt under bridge to stay deep river (<%.2f), got %.2f", ter.WaterLevel, raw)
	}
	if deck := ter.HeightAt(128, 128); deck < 4.2 {
		t.Fatalf("expected HeightAt on bridge deck >= 4.2, got %.2f", deck)
	}
	if surf := ter.SurfaceAt(128, 128); surf.Name != "road" {
		t.Fatalf("expected SurfaceAt on highway bridge to be 'road', got %q", surf.Name)
	}

	// 2. Verify NavGrid connects West bank (60,128) and East bank (196,128) for XL units,
	// while lateral no-underpass flank cells right beside the bridge are blocked.
	w := sim.NewWorld(ter, ter.GameData, sim.WorldConfig{Seed: 7, DisableCombat: true})
	defer w.Destroy()

	ng := w.NavGrid()
	wx0, wy0 := ng.WorldToCell(vec.V2(60, 128))
	wx1, wy1 := ng.WorldToCell(vec.V2(196, 128))
	if !ng.SameComponent(terrain.NavXL, wx0, wy0, wx1, wy1) {
		t.Fatalf("expected XL units to cross 20u highway bridge between West and East banks")
	}
	// Check lateral side barrier right outside deck half-width (y = 128 + 11.2 -> outside HalfW=10.0)
	if _, _, inBarrier, _ := ter.BridgeNavInfoAt(128, 139.2); !inBarrier {
		t.Fatalf("expected lateral no-underpass flank barrier at (128, 139.2)")
	}

	// 3. Drive an XL super_heavy_tank from West bank (70, 128) cleanly across the 3D bridge to East bank (186, 128)!
	xlID := w.SpawnUnit("super_heavy_tank", 0, vec.V2(70, 128), 0, false)
	w.Enqueue(sim.Command{
		Kind:    sim.CmdMove,
		Player:  0,
		UnitIDs: []uint32{xlID},
		Target:  vec.V2(186, 128),
	})
	reachedEast := false
	for tick := 0; tick < 650; tick++ {
		w.Step()
		for _, u := range w.Units() {
			if u.ID == xlID {
				if u.Sinking || u.Wreck {
					t.Fatalf("XL tank sank/wrecked while crossing intact bridge at pos=(%.1f,%.1f) z=%.2f", u.Pos.X, u.Pos.Y, u.Z)
				}
				if u.Pos.X >= 174 {
					reachedEast = true
				}
			}
		}
		if reachedEast {
			break
		}
	}
	if !reachedEast {
		for _, u := range w.Units() {
			if u.ID == xlID {
				t.Fatalf("XL tank failed to cross intact bridge to East bank (ended at x=%.1f, y=%.1f, z=%.2f)", u.Pos.X, u.Pos.Y, u.Z)
			}
		}
	}

	// 4. Park a light_tank on the center span (128, 128), blow out the center segment, and verify:
	//    - bridge segment collapses (Destroyed == true)
	//    - ter.HeightAt drops immediately to underwater riverbed (-0.8u)
	//    - NavGrid immediately disconnects West & East banks
	//    - the tank drops into the river below!
	victimID := w.SpawnUnit("light_tank", 0, vec.V2(128, 128), 0, false)
	w.Step()
	startZ := 0.0
	for _, u := range w.Units() {
		if u.ID == victimID {
			startZ = u.Z
		}
	}
	if startZ < 4.0 {
		t.Fatalf("expected tank parked on intact bridge deck at Z>=4.0, got %.2f", startZ)
	}

	prevSurfVer := ter.SurfaceVersion
	w.DamageBridgeAt(vec.V2(128, 128), 6.0, 2200.0)
	if ter.SurfaceVersion == prevSurfVer {
		t.Fatalf("expected SurfaceVersion to bump on bridge collapse for minimap refresh")
	}
	if hAfter := ter.HeightAt(128, 128); hAfter >= ter.WaterLevel {
		t.Fatalf("expected HeightAt on collapsed span to drop into river (<%.2f), got %.2f", ter.WaterLevel, hAfter)
	}
	if ng.SameComponent(terrain.NavS, wx0, wy0, wx1, wy1) {
		t.Fatalf("expected NavGrid to disconnect West & East banks after center bridge segment collapsed")
	}

	droppedBelowWater := false
	for tick := 0; tick < 60; tick++ {
		w.Step()
		for _, u := range w.Units() {
			if u.ID == victimID && u.Z < ter.WaterLevel {
				droppedBelowWater = true
			}
		}
		if droppedBelowWater {
			break
		}
	}
	if !droppedBelowWater {
		t.Fatalf("expected tank standing on collapsed bridge segment to plunge below WaterLevel=%.2f", ter.WaterLevel)
	}
}
