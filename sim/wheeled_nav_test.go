package sim

import (
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim/phys/box2d"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

func TestMixedGroupMove_WheeledAndTrackedTakeSafePerLayerRoutes(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	// Build a 160x160 map split N-S by a river at x=80:
	//   - North ford (y in [22..52]): depth 0.78u (tracked heavy_tank passes; wheeled scout_buggy 0.55 & missile_launcher 0.70 blocked!)
	//   - South dry bridge/causeway (y in [112..140]): dry ground (all classes pass cleanly)
	const W, H = 160, 160
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "mixed_group_ford",
			Width:      W,
			Height:     H,
			Biome:      "temperate",
			WaterLevel: 2.0,
		},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, sw*sh),
	}
	waterID, _ := gd.Surfaces.SurfaceID("water")
	roadID, _ := gd.Surfaces.SurfaceID("road")
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			h := 4.0
			dx := float64(x) - 80.0
			if dx < 0 {
				dx = -dx
			}
			bankT := 1.0 - vec.Smoothstep(6.0, 15.0, dx)
			if bankT > 0 {
				if y >= 112 && y <= 140 {
					h = 4.0 // dry bridge causeway
				} else if y >= 22 && y <= 52 {
					h = vec.Lerp(4.0, 2.0-0.78, bankT) // tracked heavy ford
				} else {
					h = vec.Lerp(4.0, -0.5, bankT) // deep river
				}
			}
			pkg.Heights[y*W+x] = float32(h)
		}
	}
	for cy := 0; cy < sh; cy++ {
		for cx := 0; cx < sw; cx++ {
			wx, wy := cx*2+1, cy*2+1
			if pkg.Heights[wy*W+wx] < 2.0 {
				pkg.Surfaces[cy*sw+cx] = waterID
			} else if wy >= 116 && wy <= 136 && wx >= 50 && wx <= 110 {
				pkg.Surfaces[cy*sw+cx] = roadID
			}
		}
	}

	ter := terrain.New(pkg, gd)
	w := NewWorld(ter, gd, WorldConfig{Seed: 42, PhysFactory: box2d.New})
	defer w.Destroy()

	buggyID := w.SpawnUnit("scout_buggy", 0, vec.V2(32, 34), 0, false)
	lightID := w.SpawnUnit("light_tank", 0, vec.V2(32, 42), 0, false)
	mlrsID := w.SpawnUnit("missile_launcher", 0, vec.V2(22, 34), 0, false)
	heavyID := w.SpawnUnit("heavy_tank", 0, vec.V2(22, 44), 0, false)

	// Issue ONE shared group Move command across the river to all 4 mixed units.
	dest := vec.V2(130, 38)
	w.Enqueue(Command{
		Kind:    CmdMove,
		Player:  0,
		UnitIDs: []uint32{buggyID, lightID, mlrsID, heavyID},
		Target:  dest,
	})

	maxY := map[uint32]float64{}
	for tick := 0; tick < 1800; tick++ {
		w.Step()
		for _, id := range []uint32{buggyID, lightID, mlrsID, heavyID} {
			if u := w.units[id]; u != nil {
				if u.Pos.Y > maxY[id] {
					maxY[id] = u.Pos.Y
				}
			}
		}
	}

	for _, id := range []uint32{buggyID, lightID, mlrsID, heavyID} {
		u := w.units[id]
		if u == nil || u.HP <= 0 || u.Sinking {
			t.Fatalf("unit %d failed to survive mixed-group river crossing (u=%+v)", id, u)
		}
		if u.Pos.X < 105.0 {
			t.Fatalf("unit %s (%d) did not reach east bank: pos=(%.1f,%.1f) maxY=%.1f",
				u.TypeKey, id, u.Pos.X, u.Pos.Y, maxY[id])
		}
	}
	if maxY[heavyID] > 70.0 {
		t.Fatalf("expected tracked heavy_tank to ford north (maxY<=70), got maxY=%.1f", maxY[heavyID])
	}
	if maxY[buggyID] < 105.0 || maxY[mlrsID] < 105.0 {
		t.Fatalf("expected wheeled units to take south bridge (maxY>=105), got buggy=%.1f mlrs=%.1f",
			maxY[buggyID], maxY[mlrsID])
	}
}

func TestWheeledMissileLauncherDoesNotCrushTrees(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	const W, H = 128, 128
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "mlrs_tree_detour",
			Width:      W,
			Height:     H,
			Biome:      "temperate",
			WaterLevel: 0,
		},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, sw*sh),
	}
	for i := range pkg.Heights {
		pkg.Heights[i] = 4.0
	}
	ter := terrain.New(pkg, gd)
	w := NewWorld(ter, gd, WorldConfig{Seed: 7, PhysFactory: box2d.New})
	defer w.Destroy()

	// Tree belt across x=64, y=6..76 (open corridor at y=84..120).
	for ty := 6.0; ty <= 76.0; ty += 4.5 {
		w.SpawnTree(vec.V2(64, ty), 1.2, 9.0)
	}

	initialTrees := 0
	for _, u := range w.units {
		if u.Kind == EntityObstacle && u.TypeKey == "tree" && u.HP > 0 {
			initialTrees++
		}
	}
	if initialTrees == 0 {
		t.Fatalf("expected trees to be spawned on map")
	}

	mlrsID := w.SpawnUnit("missile_launcher", 0, vec.V2(28, 36), 0, false)
	w.Enqueue(Command{
		Kind:    CmdMove,
		Player:  0,
		UnitIDs: []uint32{mlrsID},
		Target:  vec.V2(100, 36),
	})

	maxY := 0.0
	for tick := 0; tick < 1200; tick++ {
		w.Step()
		if u := w.units[mlrsID]; u != nil && u.Pos.Y > maxY {
			maxY = u.Pos.Y
		}
	}

	mlrs := w.units[mlrsID]
	if mlrs == nil || mlrs.HP <= 0 {
		t.Fatalf("missile_launcher died during tree detour")
	}
	if mlrs.Pos.Dist(vec.V2(100, 36)) > 8.0 {
		t.Fatalf("missile_launcher did not reach destination: pos=(%.1f,%.1f) maxY=%.1f", mlrs.Pos.X, mlrs.Pos.Y, maxY)
	}
	if maxY < 76.0 {
		t.Fatalf("expected missile_launcher to route south around trees (maxY>=76), got maxY=%.1f", maxY)
	}

	aliveTrees := 0
	for _, u := range w.units {
		if u.Kind == EntityObstacle && u.TypeKey == "tree" && u.HP > 0 {
			aliveTrees++
		}
	}
	if aliveTrees != initialTrees {
		t.Fatalf("wheeled missile_launcher crushed %d trees (expected 0)", initialTrees-aliveTrees)
	}
}

func TestArtilleryDetoursAroundOnePixelCliffLedge(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	// Reproduce a 1-pixel 0.95u vertical step on sand along x=63->64 for y<84, with an open smooth
	// corridor at y>=88. Previously NavGrid missed the 1-pixel ledge and long_range_artillery bounced
	// against x=63.1 forever without triggering stuck detection.
	const W, H = 128, 128
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "artillery_one_pixel_ledge",
			Width:      W,
			Height:     H,
			Biome:      "temperate",
			WaterLevel: 2.0,
		},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, sw*sh),
	}
	sandID, _ := gd.Surfaces.SurfaceID("sand")
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			if y < 84 {
				if x <= 63 {
					pkg.Heights[y*W+x] = 9.52
				} else {
					pkg.Heights[y*W+x] = 10.47
				}
			} else {
				// Smooth gentle ramp transition from 9.52 to 10.47 across x=56..72
				tRamp := vec.Smoothstep(56.0, 72.0, float64(x))
				pkg.Heights[y*W+x] = float32(vec.Lerp(9.52, 10.47, tRamp))
			}
		}
	}
	for i := range pkg.Surfaces {
		pkg.Surfaces[i] = sandID
	}

	ter := terrain.New(pkg, gd)
	w := NewWorld(ter, gd, WorldConfig{Seed: 13, PhysFactory: box2d.New})
	defer w.Destroy()

	artID := w.SpawnUnit("long_range_artillery", 0, vec.V2(36, 40), 0, false)
	dest := vec.V2(96, 40)
	w.Enqueue(Command{
		Kind:    CmdMove,
		Player:  0,
		UnitIDs: []uint32{artID},
		Target:  dest,
	})

	for tick := 0; tick < 1500; tick++ {
		w.Step()
	}

	u := w.units[artID]
	if u == nil || u.HP <= 0 {
		t.Fatalf("long_range_artillery did not survive")
	}
	if u.Pos.Dist(dest) > 10.0 {
		t.Fatalf("long_range_artillery stuck before reaching east side: pos=(%.1f,%.1f) goal=(%.1f,%.1f)",
			u.Pos.X, u.Pos.Y, dest.X, dest.Y)
	}
}
