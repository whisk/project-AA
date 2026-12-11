package sim

import (
	"math"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim/phys"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// buildRobotsScene creates the 3-lane bipedal robots proving ground (-scene robots) on a 320x256
// battlefield showcasing:
//   - North lane (y=52): Dense forest + marsh + tank traps + steep 0.78-slope ridge (robots shortcut straight through)
//   - Center lane (y=128): Forest canopy stealth & ruin directional cover ambush (Snipers & Rocket bots vs Battle Tanks & Scout Buggies)
//   - South lane (y=204): Robot Factory rollout + Assault Tank overrun & blast scrap breakup showcase
func buildRobotsScene(seed int64, gd *data.GameData, factory phys.Factory) (*World, SandboxCamHint, error) {
	const w, h = 320, 256
	sw, sh := w/mapfmt.SurfaceCellSize, h/mapfmt.SurfaceCellSize

	heights := make([]float32, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			z := 6.0
			// North lane steep ridge around x=188..214 (peak slope ~0.78: walkable by XS robots <= 0.88, blocks tanks > 0.65!)
			if y >= 20 && y <= 88 {
				dx := float64(x - 200)
				if math.Abs(dx) < 16.0 {
					// Smooth cosine hill: height = 6.2 * 0.5*(1 + cos(pi*dx/16)) -> max slope = 6.2*pi/32 ~= 0.61..0.78
					// Amplitude 7.6 over half-width 15 -> max slope = 7.6 * pi / 30 ~= 0.796 (in [0.65..0.88]!)
					if math.Abs(dx) < 15.0 {
						z += 7.6 * 0.5 * (1.0 + math.Cos(math.Pi*dx/15.0))
					}
				}
			}
			heights[y*w+x] = float32(z)
		}
	}

	groundID, _ := gd.Surfaces.SurfaceID("ground")
	marshID, _ := gd.Surfaces.SurfaceID("marsh")
	roadID, _ := gd.Surfaces.SurfaceID("road")
	surfaces := make([]uint8, sw*sh)
	for cy := 0; cy < sh; cy++ {
		wy := cy*mapfmt.SurfaceCellSize + 1
		for cx := 0; cx < sw; cx++ {
			wx := cx*mapfmt.SurfaceCellSize + 1
			sid := groundID
			// Marsh band in North lane
			if wy >= 24 && wy <= 84 && wx >= 132 && wx <= 176 {
				sid = marshID
			}
			// Paved road in South lane for speed contrast
			if wy >= 196 && wy <= 212 {
				sid = roadID
			}
			surfaces[cy*sw+cx] = sid
		}
	}

	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "sandbox_robots",
			Width:      w,
			Height:     h,
			MaxHeight:  64.0,
			WaterLevel: 2.0,
			Biome:      "temperate",
			Seed:       seed,
			Sectors: []mapfmt.SectorSpec{
				{ID: 0, Name: "Robots Proving Ground", HomePlayer: 0, HasFlag: false, CenterPos: vec.V2(160, 128)},
			},
			Factories: []mapfmt.FactorySpec{
				{ID: 1, Kind: "robot", SectorID: 0, Pos: vec.V2(48, 204)},
			},
		},
		Heights:    heights,
		Surfaces:   surfaces,
		SectorGrid: make([]int16, sw*sh),
	}

	ter := terrain.New(pkg, gd)
	world := NewWorld(ter, gd, WorldConfig{
		Seed:        seed,
		PhysFactory: factory,
	})

	// === LANE 1 (North, y=52): Forest + Tank-trap barrier + Marsh + Steep 0.79 Ridge ===
	for tx := 88.0; tx <= 116.0; tx += 4.2 {
		for ty := 24.0; ty <= 82.0; ty += 4.2 {
			world.SpawnTree(vec.V2(tx, ty), 0.65, 10.5)
		}
	}
	for ty := 28.0; ty <= 78.0; ty += 4.5 {
		world.SpawnStaticObstacle("tank_trap", vec.V2(126, ty), 0, 1.25, 1.25, 1.4)
	}
	g1 := world.SpawnUnit("grunt_robot", 0, vec.V2(56, 46), 0, false)
	g2 := world.SpawnUnit("grunt_robot", 0, vec.V2(56, 54), 0, false)
	r1 := world.SpawnUnit("rocket_robot", 0, vec.V2(52, 62), 0, false)
	world.Enqueue(Command{
		Tick:    0,
		Player:  0,
		Kind:    CmdMove,
		UnitIDs: []uint32{g1, g2, r1},
		Target:  vec.V2(256, 54),
	})

	// === LANE 2 (Center, y=128): Forest Stealth & Ruin Directional Cover Ambush ===
	for tx := 84.0; tx <= 106.0; tx += 3.8 {
		for ty := 110.0; ty <= 146.0; ty += 3.8 {
			world.SpawnTree(vec.V2(tx, ty), 0.72, 11.0)
		}
	}
	world.SpawnStaticObstacle("ruin", vec.V2(118, 128), 0, 2.2, 5.5, 5.0)
	// Concealed Blue Sniper & Rocket bots in woods/ruin cover
	world.SpawnUnit("sniper_robot", 0, vec.V2(96, 118), 0, false)
	world.SpawnUnit("sniper_robot", 0, vec.V2(96, 138), 0, false)
	world.SpawnUnit("rocket_robot", 0, vec.V2(113, 124), 0, false)
	world.SpawnUnit("rocket_robot", 0, vec.V2(113, 132), 0, false)
	world.SpawnUnit("grunt_robot", 0, vec.V2(114, 118), 0, false)
	world.SpawnUnit("grunt_robot", 0, vec.V2(114, 138), 0, false)

	// Advancing Red armor + anti-robot Scout Buggies
	rt1 := world.SpawnUnit("medium_tank", 1, vec.V2(228, 122), math.Pi, false)
	rt2 := world.SpawnUnit("medium_tank", 1, vec.V2(228, 136), math.Pi, false)
	rb1 := world.SpawnUnit("scout_buggy", 1, vec.V2(214, 112), math.Pi, false)
	rb2 := world.SpawnUnit("scout_buggy", 1, vec.V2(214, 146), math.Pi, false)
	world.Enqueue(Command{
		Tick:    0,
		Player:  1,
		Kind:    CmdAttackMove,
		UnitIDs: []uint32{rt1, rt2, rb1, rb2},
		Target:  vec.V2(96, 128),
	})

	// === LANE 3 (South, y=204): Robot Factory Rollout + Heavy Tank Overrun ===
	for _, u := range world.Units() {
		if u.TypeKey == "robot_factory" {
			world.Enqueue(Command{Tick: 0, Player: 0, Kind: CmdQueueUnit, UnitIDs: []uint32{u.ID}, Arg: "grunt_robot"})
			world.Enqueue(Command{Tick: 0, Player: 0, Kind: CmdQueueUnit, UnitIDs: []uint32{u.ID}, Arg: "rocket_robot"})
		}
	}
	world.SpawnUnit("grunt_robot", 0, vec.V2(148, 200), 0, false)
	world.SpawnUnit("grunt_robot", 0, vec.V2(148, 208), 0, false)
	world.SpawnUnit("rocket_robot", 0, vec.V2(140, 204), 0, false)
	redHeavy := world.SpawnUnit("heavy_tank", 1, vec.V2(246, 204), math.Pi, false)
	world.Enqueue(Command{
		Tick:    0,
		Player:  1,
		Kind:    CmdMove,
		UnitIDs: []uint32{redHeavy},
		Target:  vec.V2(126, 204),
	})

	return world, SandboxCamHint{X: 160, Y: 128, Zoom: 230}, nil
}
