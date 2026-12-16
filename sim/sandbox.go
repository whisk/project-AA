package sim

import (
	"fmt"
	"math"
	"strings"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/mapgen"
	"github.com/whisk/project-aa/sim/phys"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// SandboxCamHint provides the suggested initial camera focus for a built-in sandbox scene.
type SandboxCamHint struct {
	X, Y, Zoom float64
}

const sandboxFlatSketch = `
size 128x128
cell 16
biome temperate
heights
  11111111
  11111111
  11111111
  11111111
  11111111
  11111111
  11111111
  11111111
features
  h......h
  ........
  ........
  ........
  ........
  ........
  ........
  h......h
markers
  hq 0,0
`

const sandboxCliffSketch = `
size 128x128
cell 16
biome temperate
heights
  22220000
  22220000
  22220000
  22220000
  22220000
  22220000
  22220000
  22220000
features
  ........
  ........
  ........
  ........
  ........
  ........
  ........
  ........
markers
  hq 0,0
`

const sandboxWreckRampSketch = `
size 128x128
cell 16
biome temperate
heights
  22222222
  22222222
  22222222
  22211111
  22211111
  22222222
  22222222
  22222222
features
  ........
  ........
  ........
  ..//....
  ..//....
  ........
  ........
  ........
markers
  hq 0,0
`

const sandboxSuspensionSketch = `
size 192x128
cell 16
biome temperate
heights
  111111111111
  111111111111
  111111111111
  111111111111
  111111111111
  111111111111
  111111111111
  111111111111
features
  ....hh......
  ....hh......
  ....hh......
  ....hh......
  ....hh......
  ....hh......
  ....hh......
  ....hh......
markers
  hq 0,0
`

func buildSandboxTerrain(sketchSrc, name string, seed int64, gd *data.GameData) (*terrain.Terrain, error) {
	sk, err := mapfmt.ParseSketch(strings.NewReader(sketchSrc))
	if err != nil {
		return nil, err
	}
	cfg := mapgen.DefaultRefineConfig(name, seed)
	cfg.LevelHeight = gd.Physics.HeightLevelUnits
	cfg.WaterLevel = gd.Physics.WaterLevel
	cfg.GentleMaxSlope = gd.Physics.GentleMaxSlope
	cfg.MaxSlope = gd.Physics.MaxSlope
	pkg, _, err := mapgen.Refine(sk, cfg)
	if err != nil {
		return nil, err
	}
	// Strip markers/sectors/obstacles so sandbox scenes stay clean and focused
	pkg.Meta.HQs = nil
	pkg.Meta.Factories = nil
	pkg.Meta.Sectors = nil
	pkg.Meta.Obstacles = nil
	pkg.SectorGrid = nil
	return terrain.New(pkg, gd), nil
}

// BuildSandboxScene constructs a deterministic World pre-populated with one of the Milestone 2
// acceptance scenes: "push", "blast", "cliff", "wrecks", "water".
func BuildSandboxScene(sceneName string, seed int64, gd *data.GameData, factory phys.Factory) (*World, SandboxCamHint, error) {
	switch strings.ToLower(sceneName) {
	case "push":
		ter, err := buildSandboxTerrain(sandboxFlatSketch, "sandbox_push", seed+11, gd)
		if err != nil {
			return nil, SandboxCamHint{}, err
		}
		w := NewWorld(ter, gd, WorldConfig{Seed: seed + 11, PhysFactory: factory, DisableCombat: true})
		h1 := w.SpawnUnit("heavy_tank", 0, vec.V2(32, 60.5), 0, false)
		h2 := w.SpawnUnit("heavy_tank", 0, vec.V2(32, 67.5), 0, false)
		w.SetUnitDrive(h1, 6.5, 0)
		w.SetUnitDrive(h2, 6.5, 0)
		for r := 0; r < 5; r++ {
			for c := 0; c < 4; c++ {
				px := 54.0 + float64(c)*4.0 + float64(r%2)*0.8
				py := 56.0 + float64(r)*4.0
				id := w.SpawnUnit("light_tank", 1, vec.V2(px, py), math.Pi+float64(r-2)*0.15, false)
				w.SetUnitDrive(id, 1.2, math.Pi)
			}
		}
		return w, SandboxCamHint{X: 64, Y: 64, Zoom: 58}, nil

	case "blast":
		ter, err := buildSandboxTerrain(sandboxFlatSketch, "sandbox_blast", seed+22, gd)
		if err != nil {
			return nil, SandboxCamHint{}, err
		}
		w := NewWorld(ter, gd, WorldConfig{Seed: seed + 22, PhysFactory: factory, DisableCombat: true})
		center := vec.V2(64, 64)
		for i := 0; i < 8; i++ {
			ang := float64(i) * (2 * math.Pi / 8.0)
			pos := center.Add(vec.FromAngle(ang).Scale(5.5))
			w.SpawnUnit("light_tank", i%2, pos, ang+math.Pi, false)
		}
		w.SpawnUnit("heavy_tank", 0, center.Add(vec.V2(-8.2, 0)), 0, false)
		w.SpawnUnit("heavy_tank", 1, center.Add(vec.V2(+8.2, 0)), math.Pi, false)
		for i := 0; i < 12; i++ {
			ang := float64(i)*(2*math.Pi/12.0) + 0.2
			pos := center.Add(vec.FromAngle(ang).Scale(12.5))
			uKey := "light_tank"
			if i%3 == 0 {
				uKey = "medium_tank"
			}
			w.SpawnUnit(uKey, i%2, pos, ang+math.Pi, false)
		}
		w.onTickHook = func(world *World) {
			if world.Tick() == 6 {
				// Strong blast shatters inner light tanks into hulls + flying turrets + detached tracks,
				// shoves outer ring cleanly with Coulomb friction arrest, while heavies barely shift.
				world.Explode(center, 19.0, 290.0, 0.85, 165.0)
			}
		}
		return w, SandboxCamHint{X: 64, Y: 64, Zoom: 62}, nil

	case "cliff":
		ter, err := buildSandboxTerrain(sandboxCliffSketch, "sandbox_cliff", seed+33, gd)
		if err != nil {
			return nil, SandboxCamHint{}, err
		}
		w := NewWorld(ter, gd, WorldConfig{Seed: seed + 33, PhysFactory: factory, DisableCombat: true})
		shover := w.SpawnUnit("heavy_tank", 0, vec.V2(42, 46), 0, false)
		w.SetUnitDrive(shover, 7.5, 0)
		for i := 0; i < 3; i++ {
			w.SpawnUnit("light_tank", 1, vec.V2(53, 42+float64(i)*4.0), math.Pi*0.5, false)
		}
		for i := 0; i < 2; i++ {
			d := w.SpawnUnit("light_tank", 0, vec.V2(46, 56+float64(i)*4.5), 0, false)
			w.SetUnitDrive(d, 9.5, 0)
		}
		for i := 0; i < 4; i++ {
			c := w.SpawnUnit("light_tank", 1, vec.V2(80, 72+float64(i)*4.5), math.Pi, false)
			w.SetUnitDrive(c, 9.0, math.Pi)
		}
		return w, SandboxCamHint{X: 64, Y: 64, Zoom: 64}, nil

	case "wrecks":
		ter, err := buildSandboxTerrain(sandboxWreckRampSketch, "sandbox_wrecks", seed+44, gd)
		if err != nil {
			return nil, SandboxCamHint{}, err
		}
		w := NewWorld(ter, gd, WorldConfig{Seed: seed + 44, PhysFactory: factory, DisableCombat: true})
		wreckCoords := [][3]float64{
			{48, 59, 0.4}, {52, 62, 1.2}, {49, 65, -0.7},
			{53, 68, 0.9}, {45, 63, 2.1}, {56, 64, -1.1},
		}
		for i, wc := range wreckCoords {
			uKey := "light_tank"
			if i == 2 {
				uKey = "medium_tank"
			}
			w.SpawnUnit(uKey, -1, vec.V2(wc[0], wc[1]), wc[2], true)
		}
		h1 := w.SpawnUnit("heavy_tank", 0, vec.V2(72, 61.5), math.Pi, false)
		h2 := w.SpawnUnit("heavy_tank", 0, vec.V2(72, 67.0), math.Pi, false)
		w.SetUnitDrive(h1, 6.0, math.Pi)
		w.SetUnitDrive(h2, 6.0, math.Pi)
		for i := 0; i < 3; i++ {
			lt := w.SpawnUnit("light_tank", 0, vec.V2(81, 60+float64(i)*4.0), math.Pi, false)
			w.SetUnitDrive(lt, 6.5, math.Pi)
		}
		return w, SandboxCamHint{X: 54, Y: 64, Zoom: 58}, nil

	case "water":
		return buildWaterScene(seed+55, gd, factory)

	case "suspension":
		return buildSuspensionScene(seed+66, gd, factory)

	case "orders":
		return buildOrdersScene(seed+77, gd, factory)

	case "ballistics":
		w, hint, _, err := BuildBallisticsScene(seed+82, gd, factory)
		return w, hint, err

	case "path":
		w, hint, _, err := BuildPathGauntlet(seed+88, gd, factory)
		return w, hint, err

	case "path_wild":
		w, hint, _, err := BuildPathWildGauntlet(seed+99, gd, factory)
		return w, hint, err

	case "path_city":
		w, hint, _, err := BuildPathCityGauntlet(seed+111, gd, factory)
		return w, hint, err

	case "path_maze":
		w, hint, _, err := BuildPathMazeGauntlet(seed+122, gd, factory)
		return w, hint, err

	case "path_huge":
		w, hint, _, err := BuildPathHugeGauntlet(seed+133, gd, factory)
		return w, hint, err

	case "factory":
		return buildFactoryRolloutScene(seed+144, gd, factory)

	case "trees":
		return buildTreesScene(seed+155, gd, factory)

	case "ruins":
		return buildRuinsScene(seed+166, gd, factory)

	case "traps":
		return buildTrapsScene(seed+177, gd, factory)

	case "artillery":
		return buildArtilleryScene(seed+188, gd, factory)

	case "robots":
		return buildRobotsScene(seed+199, gd, factory)

	default:
		return nil, SandboxCamHint{}, fmt.Errorf("unknown sandbox scene %q (valid: push, blast, cliff, wrecks, water, suspension, orders, ballistics, factory, trees, ruins, traps, artillery, robots, path, path_wild, path_city, path_maze, path_huge)", sceneName)
	}
}

// buildSuspensionScene creates a 3-lane proving ground comparing Light (soft/bouncy), Medium
// (balanced), and Heavy (stiff) tank suspensions across smooth road -> grassy hill -> rough rubble
// -> sudden hard brake -> rock obstacle bump.
func buildSuspensionScene(seed int64, gd *data.GameData, factory phys.Factory) (*World, SandboxCamHint, error) {
	sk, err := mapfmt.ParseSketch(strings.NewReader(sandboxSuspensionSketch))
	if err != nil {
		return nil, SandboxCamHint{}, err
	}
	cfg := mapgen.DefaultRefineConfig("sandbox_suspension", seed)
	cfg.LevelHeight = gd.Physics.HeightLevelUnits
	cfg.WaterLevel = gd.Physics.WaterLevel
	cfg.GentleMaxSlope = gd.Physics.GentleMaxSlope
	cfg.MaxSlope = gd.Physics.MaxSlope
	pkg, _, err := mapgen.Refine(sk, cfg)
	if err != nil {
		return nil, SandboxCamHint{}, err
	}
	pkg.Meta.HQs = nil
	pkg.Meta.Factories = nil
	pkg.Meta.Sectors = nil
	pkg.Meta.Obstacles = nil
	pkg.SectorGrid = nil

	// Paint 3 clear surface test zones: smooth paved road (x=10..56), rolling grass/hill (56..96),
	// and heavy rough rubble (96..148) so roughness contrast is immediately visible!
	roadID, _ := gd.Surfaces.SurfaceID("road")
	rubbleID, _ := gd.Surfaces.SurfaceID("rubble")
	sw := pkg.Meta.Width / mapfmt.SurfaceCellSize
	sh := pkg.Meta.Height / mapfmt.SurfaceCellSize
	for cy := 0; cy < sh; cy++ {
		wy := float64(cy*mapfmt.SurfaceCellSize) + 1.0
		if wy < 24 || wy > 104 {
			continue
		}
		for cx := 0; cx < sw; cx++ {
			wx := float64(cx*mapfmt.SurfaceCellSize) + 1.0
			if wx >= 10 && wx < 56 {
				pkg.Surfaces[cy*sw+cx] = roadID
			} else if wx >= 96 && wx < 148 {
				pkg.Surfaces[cy*sw+cx] = rubbleID
			}
		}
	}

	// Add 3 rock boulders at the east end of the lanes so each tank demonstrates an obstacle bump!
	laneYs := [3]float64{42, 64, 86}
	for i, ly := range laneYs {
		pos := vec.V2(154, ly)
		const sides = 7
		poly := make([]vec.Vec2, sides)
		r := 3.4
		for k := 0; k < sides; k++ {
			ang := float64(k) * (2.0 * math.Pi / float64(sides))
			rad := r * (0.85 + 0.25*math.Sin(float64(k*3+i)))
			poly[k] = pos.Add(vec.FromAngle(ang).Scale(rad))
		}
		pkg.Meta.Obstacles = append(pkg.Meta.Obstacles, mapfmt.ObstacleSpec{
			ID:      i + 1,
			Type:    "rock",
			Pos:     pos,
			Scale:   r,
			Height:  4.2,
			Polygon: poly,
		})
	}

	ter := terrain.New(pkg, gd)
	w := NewWorld(ter, gd, WorldConfig{Seed: seed, PhysFactory: factory, DisableCombat: true})

	lightID := w.SpawnUnit("light_tank", 0, vec.V2(18, laneYs[0]), 0, false)
	medID := w.SpawnUnit("medium_tank", 0, vec.V2(18, laneYs[1]), 0, false)
	heavyID := w.SpawnUnit("heavy_tank", 0, vec.V2(18, laneYs[2]), 0, false)
	ids := [3]uint32{lightID, medID, heavyID}
	speeds := [3]float64{
		gd.Units.Units["light_tank"].Speed,
		gd.Units.Units["medium_tank"].Speed,
		gd.Units.Units["heavy_tank"].Speed,
	}

	// Drive east across road -> hill -> rubble, slam on the brakes at t=175..215, then resume into rocks!
	w.onTickHook = func(world *World) {
		t := world.Tick()
		if t == 1 || t == 220 {
			for i, id := range ids {
				world.SetUnitDrive(id, speeds[i], 0)
			}
		} else if t == 175 {
			// Sudden hard brake across all 3 tanks (watch Light/Med/Heavy nose-dive contrast!)
			for _, id := range ids {
				world.ClearUnitDrive(id)
			}
		}
	}
	return w, SandboxCamHint{X: 88, Y: 64, Zoom: 96}, nil
}

// buildWaterScene creates a 3-lane water proving ground demonstrating:
//   - North lane (y=25..42): shallow ford (depth ~0.95u) — heavy & medium tanks wade cleanly across while light tank floods
//   - Middle lane (y=58..74): deep river channel (depth ~2.7u) — tanks drive down sloped bank, flood, and rest as visible wrecks on the riverbed
//   - South lane (y=90..108): high cliff overlooking deep water — heavy tank shoves light tanks & a boulder off the cliff into deep water (plunge splash + cushioned sink)
func buildWaterScene(seed int64, gd *data.GameData, factory phys.Factory) (*World, SandboxCamHint, error) {
	const W, H = 160, 128
	surfCols := (W + mapfmt.SurfaceCellSize - 1) / mapfmt.SurfaceCellSize
	surfRows := (H + mapfmt.SurfaceCellSize - 1) / mapfmt.SurfaceCellSize
	waterLevel := gd.Physics.WaterLevel
	if waterLevel <= 0 {
		waterLevel = 2.0
	}

	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "sandbox_water",
			Width:      W,
			Height:     H,
			Biome:      "temperate",
			WaterLevel: waterLevel,
		},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, surfCols*surfRows),
	}

	waterID, _ := gd.Surfaces.SurfaceID("water")
	sandID, _ := gd.Surfaces.SurfaceID("sand")

	for y := 0; y < H; y++ {
		fy := float64(y)
		for x := 0; x < W; x++ {
			fx := float64(x)
			// Base low bank elevation = waterLevel + 2.6 (4.6u)
			h := waterLevel + 2.6

			// Carve central river running N-S around x=60..100 with gently sloping ford banks
			riverDist := math.Abs(fx - 80.0)
			bankT := 1.0 - vec.Smoothstep(10.0, 26.0, riverDist) // 1.0 in channel center, 0.0 on dry land

			// Depth varies smoothly from North shallow ford (~0.95u) to Middle/South deep channel (~2.75u)
			deepT := vec.Smoothstep(42.0, 56.0, fy)
			targetBed := vec.Lerp(waterLevel-0.95, waterLevel-2.75, deepT)
			h = vec.Lerp(h, targetBed, bankT)

			// South-West cliff plateau overlooking the deep south basin (x < 56, y > 82)
			if fy > 76.0 {
				cliffY := vec.Smoothstep(76.0, 86.0, fy)
				cliffX := 1.0 - vec.Smoothstep(50.0, 57.0, fx)
				cliffH := waterLevel + 9.2
				h = math.Max(h, vec.Lerp(h, cliffH, cliffX*cliffY))
			}

			pkg.Heights[y*W+x] = float32(h)
		}
	}

	for cy := 0; cy < surfRows; cy++ {
		wy := clampF64(float64(cy*mapfmt.SurfaceCellSize)+1.0, 0, float64(H-1))
		for cx := 0; cx < surfCols; cx++ {
			wx := clampF64(float64(cx*mapfmt.SurfaceCellSize)+1.0, 0, float64(W-1))
			hv := float64(pkg.Heights[int(wy)*W+int(wx)])
			if hv < waterLevel {
				pkg.Surfaces[cy*surfCols+cx] = waterID
			} else if hv < waterLevel+0.8 {
				pkg.Surfaces[cy*surfCols+cx] = sandID
			}
		}
	}

	ter := terrain.New(pkg, gd)
	w := NewWorld(ter, gd, WorldConfig{Seed: seed, PhysFactory: factory, DisableCombat: true})

	// North shallow ford (depth ~0.95u): heavy & medium wade cleanly across via pathfinding; light drives straight in to demonstrate flooding!
	fordHeavy := w.SpawnUnit("heavy_tank", 0, vec.V2(46, 25), 0, false)
	w.Enqueue(Command{Kind: CmdMove, Player: 0, UnitIDs: []uint32{fordHeavy}, Target: vec.V2(126, 25)})

	fordMed := w.SpawnUnit("medium_tank", 0, vec.V2(46, 34), 0, false)
	w.Enqueue(Command{Kind: CmdMove, Player: 0, UnitIDs: []uint32{fordMed}, Target: vec.V2(126, 34)})

	fordLight := w.SpawnUnit("light_tank", 1, vec.V2(46, 42), 0, false)
	w.SetUnitDrive(fordLight, gd.Units.Units["light_tank"].Speed, 0)

	// Middle deep channel (depth ~2.75u): tanks drive straight into deep river to demonstrate flooding & submerged wrecks
	deepLight := w.SpawnUnit("light_tank", 1, vec.V2(42, 60), 0, false)
	w.SetUnitDrive(deepLight, gd.Units.Units["light_tank"].Speed, 0)

	deepHeavy := w.SpawnUnit("heavy_tank", 1, vec.V2(42, 70), 0, false)
	w.SetUnitDrive(deepHeavy, gd.Units.Units["heavy_tank"].Speed, 0)

	// Underwater boulders resting visibly on the shallow & deep riverbed
	w.SpawnBoulder(vec.V2(74, 48), 1.9, 2.2)
	w.SpawnBoulder(vec.V2(86, 66), 2.2, 2.5)

	// South cliff plunge into deep water: heavy shoves 2 light tanks & a boulder off the cliff, stopping near the brink
	cliffShover := w.SpawnUnit("heavy_tank", 0, vec.V2(35, 96), 0, false)
	w.Enqueue(Command{Kind: CmdMove, Player: 0, UnitIDs: []uint32{cliffShover}, Target: vec.V2(50, 96)})
	w.SpawnUnit("light_tank", 1, vec.V2(47, 94), math.Pi*0.5, false)
	w.SpawnUnit("light_tank", 1, vec.V2(47, 99), math.Pi*0.5, false)
	w.SpawnBoulder(vec.V2(49, 96.5), 1.8, 2.1)

	return w, SandboxCamHint{X: 80, Y: 64, Zoom: 76}, nil
}

func clampF64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// buildOrdersScene creates a Milestone 3 orders & pathfinding playground with a cliff ridge,
// wide ramp, rock cluster, blocking wrecks, and mixed Blue + Red tank squads ready to select & order.
func buildOrdersScene(seed int64, gd *data.GameData, factory phys.Factory) (*World, SandboxCamHint, error) {
	ter, err := buildSandboxTerrain(sandboxWreckRampSketch, "sandbox_orders", seed, gd)
	if err != nil {
		return nil, SandboxCamHint{}, err
	}
	w := NewWorld(ter, gd, WorldConfig{Seed: seed, PhysFactory: factory})

	// Blue mixed squad on the eastern valley ready to box-select and order up the ramp
	blueLayout := []struct {
		key string
		pos vec.Vec2
	}{
		{"heavy_tank", vec.V2(92, 58)},
		{"heavy_tank", vec.V2(92, 70)},
		{"medium_tank", vec.V2(101, 55)},
		{"medium_tank", vec.V2(101, 64)},
		{"medium_tank", vec.V2(101, 73)},
		{"light_tank", vec.V2(110, 56)},
		{"light_tank", vec.V2(110, 64)},
		{"light_tank", vec.V2(110, 72)},
	}
	for _, b := range blueLayout {
		w.SpawnUnit(b.key, 0, b.pos, math.Pi, false)
	}

	// Wrecks partially obstructing the ramp mouth (light/medium tanks route around, heavies shove through)
	w.SpawnUnit("medium_tank", -1, vec.V2(56, 61), 0.3, true)
	w.SpawnUnit("light_tank", -1, vec.V2(58, 67), -0.8, true)

	// Red defenders on the western plateau (targets for right-click Attack / A+click Attack-Move)
	w.SpawnUnit("heavy_tank", 1, vec.V2(28, 64), 0, false)
	w.SpawnUnit("medium_tank", 1, vec.V2(24, 54), 0, false)
	w.SpawnUnit("light_tank", 1, vec.V2(24, 74), 0, false)

	return w, SandboxCamHint{X: 68, Y: 64, Zoom: 76}, nil
}

// PathGauntletGroup describes one ordered test squad inside the pathfinding gauntlet scene,
// listing its unit IDs and the exact sequence of interim + final waypoints every unit must visit.
type PathGauntletGroup struct {
	Name        string
	UnitIDs     []uint32
	Waypoints   []vec.Vec2
	AllowRadius float64
}

// BuildPathGauntlet creates the expanded Milestone 3 wayfinding proving ground (-scene path):
// a 288x256 multi-elevation obstacle course with cliffs, ascending/descending ramps, a Heavy-only
// shallow ford + Light/Medium dry bridge, a shallow sandy creek, 10 static rock outcrops, 8 loose
// rollable boulders, wrecks, parked allies, and an opposing canyon convoy. A 12-vehicle mixed Blue
// expedition traverses 7 sequential waypoints (6 turns) and must arrive with >= 98% group health.
func BuildPathGauntlet(seed int64, gd *data.GameData, factory phys.Factory) (*World, SandboxCamHint, []PathGauntletGroup, error) {
	const W, H = 288, 256
	surfCols := (W + mapfmt.SurfaceCellSize - 1) / mapfmt.SurfaceCellSize
	surfRows := (H + mapfmt.SurfaceCellSize - 1) / mapfmt.SurfaceCellSize
	waterLevel := gd.Physics.WaterLevel
	if waterLevel <= 0 {
		waterLevel = 2.0
	}
	baseH := waterLevel + 2.8
	highH := waterLevel + 10.2

	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "sandbox_path",
			Width:      W,
			Height:     H,
			Biome:      "temperate",
			WaterLevel: waterLevel,
		},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, surfCols*surfRows),
	}

	waterID, _ := gd.Surfaces.SurfaceID("water")
	sandID, _ := gd.Surfaces.SurfaceID("sand")
	roadID, _ := gd.Surfaces.SurfaceID("road")
	gravelRoadID, okGravel := gd.Surfaces.SurfaceID("gravel_road")
	if !okGravel {
		gravelRoadID = roadID
	}

	rectMask := func(x, y, x0, y0, x1, y1, edge float64) float64 {
		mx := vec.Smoothstep(x0-edge, x0+edge, x) * (1.0 - vec.Smoothstep(x1-edge, x1+edge, x))
		my := vec.Smoothstep(y0-edge, y0+edge, y) * (1.0 - vec.Smoothstep(y1-edge, y1+edge, y))
		return mx * my
	}

	for y := 0; y < H; y++ {
		fy := float64(y)
		for x := 0; x < W; x++ {
			fx := float64(x)
			h := baseH

			// 1. Central High Plateau (x=92..266, y=96..162) with steep cliff walls all around
			plat := rectMask(fx, fy, 92, 96, 266, 162, 2.2)
			h = math.Max(h, vec.Lerp(baseH, highH, plat))

			// East Ascending Ramp (x=226..258, y=160..200): joins flush at plateau edge y=160 (zero cliff lip!)
			if fx >= 222 && fx <= 262 && fy >= 154 && fy <= 204 {
				rx := vec.Smoothstep(222, 228, fx) * (1.0 - vec.Smoothstep(256, 262, fx))
				ry := 1.0 - vec.Smoothstep(160, 200, fy)
				rampH := vec.Lerp(baseH, highH, ry)
				h = math.Max(h, vec.Lerp(baseH, rampH, rx))
			}

			// West Descending Ramp (x=52..90, y=114..144): joins flush at plateau edge x=90 (zero cliff lip!)
			if fx >= 48 && fx <= 96 && fy >= 110 && fy <= 148 {
				ry := vec.Smoothstep(110, 116, fy) * (1.0 - vec.Smoothstep(142, 148, fy))
				rx := vec.Smoothstep(52, 90, fx)
				rampH := vec.Lerp(baseH, highH, rx)
				h = math.Max(h, vec.Lerp(baseH, rampH, ry))
			}

			// 2. West Canyon Outer Cliff Wall (x=8..22, y=72..166) framing canyon floor x=26..52
			westWall := rectMask(fx, fy, 8, 72, 22, 166, 2.0)
			h = math.Max(h, vec.Lerp(baseH, highH, westWall))

			// 3. NE Cliff Ridge (x=184..234, y=6..24) framing the northern chokepoint
			neWall := rectMask(fx, fy, 184, 6, 234, 24, 2.0)
			h = math.Max(h, vec.Lerp(baseH, highH-1.2, neWall))

			// 4. South River (x=152..196, y=168..256): Heavy-only shallow ford (depth ~1.12u) in south (y>=192)
			//    and dry earthen road bridge across y=170..184
			if fy >= 166 {
				riverDist := math.Abs(fx - 174.0)
				channel := 1.0 - vec.Smoothstep(8.0, 22.0, riverDist)
				fordH := waterLevel - 1.12
				bridgeMask := vec.Smoothstep(167, 171, fy) * (1.0 - vec.Smoothstep(183, 188, fy))
				laneMask := vec.Smoothstep(166, 171, fy)
				h = vec.Lerp(h, fordH, channel*(1.0-bridgeMask)*laneMask)
			}

			// 5. Northern Shallow Sandy Creek (x=126..162, y=8..86): universal wadable creek (depth ~0.45u)
			if fy <= 88 {
				creekCenter := 144.0 + 6.0*math.Sin(fy*0.06)
				creekDist := math.Abs(fx - creekCenter)
				creek := 1.0 - vec.Smoothstep(6.0, 18.0, creekDist)
				creekMask := 1.0 - vec.Smoothstep(80, 88, fy)
				creekH := waterLevel - 0.45
				h = vec.Lerp(h, creekH, creek*creekMask)
			}

			pkg.Heights[y*W+x] = float32(h)
		}
	}

	// Paint visual surfaces (water, sandy banks, bridge & ramp roads)
	for cy := 0; cy < surfRows; cy++ {
		wy := clampF64(float64(cy*mapfmt.SurfaceCellSize)+1.0, 0, float64(H-1))
		for cx := 0; cx < surfCols; cx++ {
			wx := clampF64(float64(cx*mapfmt.SurfaceCellSize)+1.0, 0, float64(W-1))
			hv := float64(pkg.Heights[int(wy)*W+int(wx)])
			idx := cy*surfCols + cx
			if hv < waterLevel {
				if waterLevel-hv > gd.MaxWadeDepth() {
					pkg.Surfaces[idx] = waterID
				} else if wy >= 188 {
					pkg.Surfaces[idx] = gravelRoadID // firm gravel/cobble bed across Heavy-only South River ford
				} else {
					pkg.Surfaces[idx] = sandID // shallow sandy creek bed
				}
			} else if hv < waterLevel+0.7 {
				pkg.Surfaces[idx] = sandID
			} else if wy >= 171 && wy <= 183 && wx >= 158 && wx <= 190 {
				pkg.Surfaces[idx] = sandID // dry earthen/sandy causeway bridge
			} else if (wx >= 230 && wx <= 254 && wy >= 158 && wy <= 200) ||
				(wy >= 118 && wy <= 140 && wx >= 52 && wx <= 92) {
				pkg.Surfaces[idx] = roadID
			}
		}
	}

	// 10 Static Fractured Rock Outcrops across all 6 legs of the course
	rockSpecs := []struct {
		pos vec.Vec2
		r   float64
	}{
		// Leg 1: SW valley obstacle field
		{vec.V2(78, 204), 3.3},
		{vec.V2(104, 230), 3.4},
		{vec.V2(124, 202), 3.1},
		// Leg 3-4: High plateau rock slalom
		{vec.V2(210, 114), 3.4},
		{vec.V2(182, 144), 3.5},
		{vec.V2(138, 114), 3.3},
		{vec.V2(114, 146), 3.2},
		// Leg 6-7: Northern creek banks & NE choke
		{vec.V2(118, 36), 3.3},
		{vec.V2(170, 60), 3.4},
		{vec.V2(212, 36), 3.2},
	}
	for i, rs := range rockSpecs {
		const sides = 7
		poly := make([]vec.Vec2, sides)
		for k := 0; k < sides; k++ {
			ang := float64(k) * (2.0 * math.Pi / float64(sides))
			rad := rs.r * (0.86 + 0.18*math.Sin(float64(k*3+i)))
			poly[k] = rs.pos.Add(vec.FromAngle(ang).Scale(rad))
		}
		pkg.Meta.Obstacles = append(pkg.Meta.Obstacles, mapfmt.ObstacleSpec{
			ID:      i + 1,
			Type:    "rock",
			Pos:     rs.pos,
			Scale:   rs.r,
			Height:  4.2,
			Polygon: poly,
		})
	}

	ter := terrain.New(pkg, gd)
	w := NewWorld(ter, gd, WorldConfig{Seed: seed, PhysFactory: factory})

	// 8 Loose Rollable Boulders scattered across the valley, plateau, and NE approach
	boulderCoords := [][3]float64{
		{88, 224, 2.0},
		{114, 214, 2.1},
		{220, 222, 2.0},
		{196, 128, 2.1},
		{162, 122, 2.0},
		{126, 132, 1.9},
		{178, 42, 2.0},
		{224, 62, 2.1},
	}
	for _, bc := range boulderCoords {
		w.SpawnBoulder(vec.V2(bc[0], bc[1]), bc[2], bc[2]*1.15)
	}

	// 4 Persistent Tank Wrecks partially obstructing lanes
	w.SpawnUnit("medium_tank", -1, vec.V2(96, 206), 0.5, true)
	w.SpawnUnit("light_tank", -1, vec.V2(168, 138), -0.8, true)
	w.SpawnUnit("medium_tank", -1, vec.V2(130, 62), 0.9, true)
	w.SpawnUnit("light_tank", -1, vec.V2(204, 64), -0.4, true)

	// 3 Parked Holding Friendly Allies along the course (moving vehicles must route cleanly around them)
	parkedIDs := []uint32{
		w.SpawnUnit("heavy_tank", 0, vec.V2(102, 218), math.Pi*0.5, false),
		w.SpawnUnit("medium_tank", 0, vec.V2(154, 146), -math.Pi*0.5, false),
		w.SpawnUnit("medium_tank", 0, vec.V2(218, 52), math.Pi, false),
	}
	w.Enqueue(Command{Kind: CmdHoldPosition, Player: 0, UnitIDs: parkedIDs})
	w.refreshDynamicNavCosts()

	queueMove := func(team int, ids []uint32, wps []vec.Vec2) {
		for k, wp := range wps {
			w.Enqueue(Command{
				Kind:    CmdMove,
				Player:  team,
				UnitIDs: ids,
				Target:  wp,
				Queue:   k > 0,
			})
		}
	}

	// Main Expedition Squad: 12 mixed Blue vehicles (2 Heavy, 4 Medium, 6 Light)
	// navigating 7 sequential waypoints (6 major turns) across the full proving ground!
	expeditionIDs := []uint32{
		// Front rank: 2 Heavy tanks
		w.SpawnUnit("heavy_tank", 0, vec.V2(46, 212), 0, false),
		w.SpawnUnit("heavy_tank", 0, vec.V2(46, 224), 0, false),
		// Middle rank: 4 Medium tanks
		w.SpawnUnit("medium_tank", 0, vec.V2(35, 204), 0, false),
		w.SpawnUnit("medium_tank", 0, vec.V2(35, 214), 0, false),
		w.SpawnUnit("medium_tank", 0, vec.V2(35, 224), 0, false),
		w.SpawnUnit("medium_tank", 0, vec.V2(35, 234), 0, false),
		// Rear rank: 6 Light tanks
		w.SpawnUnit("light_tank", 0, vec.V2(24, 204), 0, false),
		w.SpawnUnit("light_tank", 0, vec.V2(24, 212), 0, false),
		w.SpawnUnit("light_tank", 0, vec.V2(24, 220), 0, false),
		w.SpawnUnit("light_tank", 0, vec.V2(24, 228), 0, false),
		w.SpawnUnit("light_tank", 0, vec.V2(24, 236), 0, false),
		w.SpawnUnit("light_tank", 0, vec.V2(16, 220), 0, false),
	}
	expeditionWPs := []vec.Vec2{
		vec.V2(134, 218), // Turn 1: past SW rock/boulder/parked-unit field
		vec.V2(242, 210), // Turn 2: reunited east of Heavy-ford / Light-bridge river split
		vec.V2(240, 128), // Turn 3: climbed East Ramp onto High Plateau
		vec.V2(154, 130), // Turn 4: slalomed across High Plateau rocks & boulders
		vec.V2(42, 112),  // Turn 5: descended West Ramp into West Cliff Canyon
		vec.V2(86, 46),   // Turn 6: exited West Canyon north, turning east toward sandy creek
		vec.V2(254, 48),  // Final Goal: crossed creek & NE cliff choke into staging clearing
	}
	queueMove(0, expeditionIDs, expeditionWPs)

	// Opposing West Canyon Convoy: 4 friendly Blue vehicles heading South through the West Canyon
	// to test head-on right-hand passing against the northbound expedition.
	convoyIDs := []uint32{
		w.SpawnUnit("medium_tank", 0, vec.V2(38, 44), math.Pi*0.5, false),
		w.SpawnUnit("medium_tank", 0, vec.V2(48, 44), math.Pi*0.5, false),
		w.SpawnUnit("light_tank", 0, vec.V2(38, 34), math.Pi*0.5, false),
		w.SpawnUnit("light_tank", 0, vec.V2(48, 34), math.Pi*0.5, false),
	}
	convoyWPs := []vec.Vec2{
		vec.V2(42, 112), // Pass through West Canyon midpoint
		vec.V2(44, 174), // South canyon staging bay
	}
	queueMove(0, convoyIDs, convoyWPs)

	groups := []PathGauntletGroup{
		{Name: "Expedition_12Units_6Turns", UnitIDs: expeditionIDs, Waypoints: expeditionWPs, AllowRadius: 20.0},
		{Name: "WestCanyon_OpposingConvoy", UnitIDs: convoyIDs, Waypoints: convoyWPs, AllowRadius: 16.0},
	}
	return w, SandboxCamHint{X: 144, Y: 128, Zoom: 236}, groups, nil
}

// BuildPathWildGauntlet constructs a 2x-larger (512x512), organic, erratic wayfinding proving ground
// (-scene path_wild) featuring domain-warped cliff mesas, diagonal ramps, a winding S-curve river
// with deep impassable channels, Heavy-only fords, angled dry causeways, a deep crater lake, mud/rubble
// patches, ~28 static rocks, ~18 rollable boulders, ~10 wrecks, 6 parked allies, 2 opposing convoys,
// and a 14-vehicle mixed expedition traversing 9 sequential waypoints (8 erratic zigzag turns).
func BuildPathWildGauntlet(seed int64, gd *data.GameData, factory phys.Factory) (*World, SandboxCamHint, []PathGauntletGroup, error) {
	const W, H = 512, 512
	surfCols := (W + mapfmt.SurfaceCellSize - 1) / mapfmt.SurfaceCellSize
	surfRows := (H + mapfmt.SurfaceCellSize - 1) / mapfmt.SurfaceCellSize
	waterLevel := gd.Physics.WaterLevel
	if waterLevel <= 0 {
		waterLevel = 2.0
	}
	baseH := waterLevel + 3.0
	highH := waterLevel + 11.0

	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "sandbox_path_wild",
			Width:      W,
			Height:     H,
			Biome:      "temperate",
			WaterLevel: waterLevel,
		},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, surfCols*surfRows),
	}

	waterID, _ := gd.Surfaces.SurfaceID("water")
	sandID, _ := gd.Surfaces.SurfaceID("sand")
	roadID, _ := gd.Surfaces.SurfaceID("road")
	mudID, _ := gd.Surfaces.SurfaceID("mud")
	rockIDSurf, _ := gd.Surfaces.SurfaceID("rock")
	rubbleID, _ := gd.Surfaces.SurfaceID("rubble")

	// Smooth organic domain-warped blob mask (non-rectangular irregular mesas)
	warpedBlob := func(fx, fy, cx, cy, rx, ry, rotDeg, warpAmp float64) float64 {
		rad := rotDeg * math.Pi / 180.0
		c, s := math.Cos(rad), math.Sin(rad)
		dx, dy := fx-cx, fy-cy
		lx := dx*c + dy*s
		ly := -dx*s + dy*c
		w1 := warpAmp * (math.Sin(fx*0.037+fy*0.023)*0.6 + math.Cos(fx*0.061-fy*0.049)*0.4)
		w2 := warpAmp * (math.Cos(fx*0.029-fy*0.041)*0.6 + math.Sin(fx*0.053+fy*0.067)*0.4)
		d := math.Hypot((lx+w1)/rx, (ly+w2)/ry)
		return 1.0 - vec.Smoothstep(0.88, 1.04, d)
	}

	// Angled ramp corridor between lowEnd (baseH) and highEnd (deep inside mesa core at highH)
	angledRamp := func(fx, fy float64, lowEnd, highEnd vec.Vec2, halfW float64) (float64, float64) {
		ab := highEnd.Sub(lowEnd)
		abLen := ab.Len()
		dir := ab.Scale(1.0 / abLen)
		perp := dir.Perp()
		rel := vec.V2(fx, fy).Sub(lowEnd)
		along := rel.Dot(dir)
		across := math.Abs(rel.Dot(perp))
		if along < -12 || along > abLen+10 || across > halfW+8 {
			return baseH, 0
		}
		latMask := 1.0 - vec.Smoothstep(halfW-3.0, halfW+5.0, across)
		// Reach full highH at 74% along the ramp so the top 26% overlaps flush into the warped mesa core
		t := vec.Smoothstep(0, abLen*0.74, along)
		endMask := vec.Smoothstep(-10, 2, along) * (1.0 - vec.Smoothstep(abLen-2, abLen+8, along))
		return vec.Lerp(baseH, highH, t), latMask * endMask
	}

	// Winding S-curve river centerline x(y) from NW down to SE
	riverCenterX := func(fy float64) float64 {
		return 252.0 + 78.0*math.Sin((fy-240.0)*0.0115) + 24.0*math.Cos(fy*0.029+0.7)
	}

	// Distance to a line segment (for angled bridges & visual road stripes)
	segDist := func(p, a, b vec.Vec2) float64 {
		ab := b.Sub(a)
		l2 := ab.LenSq()
		if l2 < 1e-6 {
			return p.Dist(a)
		}
		t := vec.Clamp(p.Sub(a).Dot(ab)/l2, 0, 1)
		return p.Dist(a.Add(ab.Scale(t)))
	}

	// Key diagonal ramps (highEnd reaches deep into each mesa core so zero cliff lips ever occur)
	ramps := []struct {
		low, high vec.Vec2
		halfW     float64
	}{
		// SE Mesa (center 396,318): ascending from S-SE, descending to W-NW
		{vec.V2(422, 424), vec.V2(396, 326), 17.0},
		{vec.V2(304, 248), vec.V2(390, 314), 17.0},
		// West-Central Mesa (center 140,248): ascending from E, descending to N-NW
		{vec.V2(220, 272), vec.V2(146, 250), 16.0},
		{vec.V2(114, 158), vec.V2(140, 244), 16.0},
		// North-East Mesa (center 376,102): ascending from W, descending to E
		{vec.V2(284, 118), vec.V2(372, 102), 16.0},
		{vec.V2(464, 78), vec.V2(380, 102), 16.0},
	}

	// Angled dry road causeways across the deep winding river (centered right on riverCenterX(y))
	// At y=360: rcx~312 -> bridge spans x=272..354; at y=166: rcx~194 -> bridge spans x=154..238
	southBridgeA, southBridgeB := vec.V2(268, 366), vec.V2(358, 354)
	northBridgeA, northBridgeB := vec.V2(154, 174), vec.V2(242, 160)

	for y := 0; y < H; y++ {
		fy := float64(y)
		rcx := riverCenterX(fy)
		for x := 0; x < W; x++ {
			fx := float64(x)
			p := vec.V2(fx, fy)

			// 1. Organic rough rolling hills, knolls & micro-relief bumps (damped near riverbanks/ramps)
			undul := 0.85*math.Sin(fx*0.024+0.4)*math.Cos(fy*0.022-0.3) +
				0.48*math.Sin((fx+fy)*0.039+0.8) +
				0.24*math.Cos(fx*0.085-fy*0.072)*math.Sin(fy*0.063+0.5)
			h := baseH + undul

			// 2. Irregular organic cliff mesas (highH = 13.0u) with slightly rugged tops
			mSE := warpedBlob(fx, fy, 396, 318, 64, 54, -18, 10.0)  // SE Mesa
			mWC := warpedBlob(fx, fy, 140, 248, 54, 50, 24, 9.0)    // West-Central Mesa
			mNE := warpedBlob(fx, fy, 376, 102, 56, 42, -12, 9.0)   // North-East Mesa
			mNW := warpedBlob(fx, fy, 54, 94, 34, 42, 15, 7.0)      // NW Flanking Cliff Ridge
			mSW := warpedBlob(fx, fy, 146, 394, 38, 24, -22, 6.0)   // SW Barrier Ridge
			mesaMask := math.Max(math.Max(mSE, mWC), math.Max(mNE, math.Max(mNW, mSW)))
			if mesaMask > 0 {
				mesaTop := highH + 0.35*math.Sin(fx*0.055+fy*0.041)
				h = math.Max(h, vec.Lerp(baseH, mesaTop, mesaMask))
			}

			// 3. Carve smooth diagonal ramps through the jagged mesa cliffs (Lerp guarantees zero cliff lips!)
			for _, rm := range ramps {
				rh, rmMask := angledRamp(fx, fy, rm.low, rm.high, rm.halfW)
				if rmMask > 0 {
					h = vec.Lerp(h, rh, rmMask)
				}
			}

			// 4. Winding S-curve River with deep channels, Heavy-only fords, universal sandy shallow, and dry bridges
			riverDist := math.Abs(fx - rcx)
			if riverDist < 32.0 {
				chanMask := 1.0 - vec.Smoothstep(8.0, 28.0, riverDist)
				// Smooth alluvial banks (damp hills inside river corridor so fords never form cliff banks)
				h = vec.Lerp(h, baseH, chanMask*0.85)
				// Base river depth is DEEP impassable (2.65u)
				bedH := waterLevel - 2.65
				// Southern Heavy-only shallow ford around y=424..468 (depth 1.08u)
				fordS := vec.Smoothstep(414, 426, fy) * (1.0 - vec.Smoothstep(464, 476, fy))
				bedH = vec.Lerp(bedH, waterLevel-1.08, fordS)
				// Central universal shallow sandy crossing around y=246..284 (depth 0.45u)
				fordM := vec.Smoothstep(238, 248, fy) * (1.0 - vec.Smoothstep(280, 290, fy))
				bedH = vec.Lerp(bedH, waterLevel-0.45, fordM)
				// Northern Heavy-only shallow ford around y=96..132 (depth 1.06u)
				fordN := vec.Smoothstep(88, 98, fy) * (1.0 - vec.Smoothstep(128, 138, fy))
				bedH = vec.Lerp(bedH, waterLevel-1.06, fordN)

				// Dry angled causeway bridges over the deep river
				dBridgeS := segDist(p, southBridgeA, southBridgeB)
				dBridgeN := segDist(p, northBridgeA, northBridgeB)
				bridgeMask := math.Max(
					1.0-vec.Smoothstep(9.0, 14.0, dBridgeS),
					1.0-vec.Smoothstep(9.0, 14.0, dBridgeN),
				)
				effChan := chanMask * (1.0 - bridgeMask)
				// Keep mesas above river if close
				if mesaMask < 0.15 {
					h = vec.Lerp(h, bedH, effChan)
				}
			}

			// 5. Deep erratic crater lake in West-North valley around (176, 86) forcing curved northern bypass
			lakeWarp := 7.0 * math.Sin(fx*0.07+fy*0.05)
			lakeD := math.Hypot(fx-178.0+lakeWarp, (fy-86.0)*1.15)
			if lakeD < 42.0 {
				lakeMask := 1.0 - vec.Smoothstep(18.0, 38.0, lakeD)
				h = vec.Lerp(h, waterLevel-2.55, lakeMask)
			}

			pkg.Heights[y*W+x] = float32(h)
		}
	}

	// Paint organic surfaces (water, sandy shores, mud flats, rough rubble, and bridge/ramp roads)
	for cy := 0; cy < surfRows; cy++ {
		wy := clampF64(float64(cy*mapfmt.SurfaceCellSize)+1.0, 0, float64(H-1))
		for cx := 0; cx < surfCols; cx++ {
			wx := clampF64(float64(cx*mapfmt.SurfaceCellSize)+1.0, 0, float64(W-1))
			hv := float64(pkg.Heights[int(wy)*W+int(wx)])
			idx := cy*surfCols + cx
			p := vec.V2(wx, wy)

			if hv < waterLevel {
				pkg.Surfaces[idx] = waterID
			} else if hv < waterLevel+0.85 {
				pkg.Surfaces[idx] = sandID
			} else if segDist(p, southBridgeA, southBridgeB) < 9.5 || segDist(p, northBridgeA, northBridgeB) < 9.5 {
				pkg.Surfaces[idx] = roadID
			} else {
				onRamp := false
				for _, rm := range ramps {
					if segDist(p, rm.low, rm.high) < rm.halfW-3.0 {
						onRamp = true
						break
					}
				}
				if onRamp {
					pkg.Surfaces[idx] = roadID
				} else {
					// Bold rough-ground zones: jagged rubble fields, rocky scree & highlands, and muddy lowlands
					patch := math.Sin(wx*0.031+1.1)*math.Cos(wy*0.027-0.6) + 0.55*math.Sin((wx-wy)*0.047)
					rough2 := math.Cos(wx*0.043+wy*0.035) * math.Sin(wx*0.019-wy*0.051)
					if patch > 0.45 {
						pkg.Surfaces[idx] = rubbleID
					} else if hv > baseH+2.4 || rough2 > 0.38 {
						pkg.Surfaces[idx] = rockIDSurf
					} else if patch < -0.52 && hv < baseH+1.6 {
						pkg.Surfaces[idx] = mudID
					}
				}
			}
		}
	}

	// Expedition 9-waypoint zigzag route (8 erratic turns spanning >1400u across all 4 quadrants)
	expeditionWPs := []vec.Vec2{
		vec.V2(184, 452), // Turn 1: South of SW barrier ridge through rock/boulder field
		vec.V2(382, 438), // Turn 2: East of South River (Heavies wade south ford; Lights/Meds cross angled bridge!)
		vec.V2(398, 326), // Turn 3: Climbed SE diagonal ramp onto jagged SE Mesa
		vec.V2(302, 246), // Turn 4: Slalomed across SE Mesa, descended NW ramp toward central sandy crossing
		vec.V2(150, 250), // Turn 5: Crossed central sandy ford & climbed West-Central Mesa
		vec.V2(114, 152), // Turn 6: Descended NW ramp into NW canyon past opposing patrol
		vec.V2(262, 158), // Turn 7: Skirted crater lake & crossed North River (Lights/Meds bridge, Heavies ford)
		vec.V2(378, 102), // Turn 8: Climbed NE Mesa ramp through rocks, boulders & parked guards
		vec.V2(474, 72),  // Final Goal: Descended east ramp into NE Fortress Staging Clearing
	}

	// Protected anchor points (start, waypoints, ramps, bridge centers) so procedural obstacles never seal a choke
	keepClear := append([]vec.Vec2{
		vec.V2(56, 444), // Expedition start
		vec.V2(288, 361),
		vec.V2(233, 168),
		vec.V2(252, 266),
		vec.V2(472, 166), // Convoy 2 start
		vec.V2(126, 62),  // Convoy 1 start
	}, expeditionWPs...)
	for _, rm := range ramps {
		keepClear = append(keepClear, rm.low, rm.high, rm.low.Lerp(rm.high, 0.5))
	}

	// Deterministic LCG for organic obstacle placement
	rng := uint64(seed*6364136223846793005 + 1442695040888963407)
	nextF := func() float64 {
		rng = rng*6364136223846793005 + 1442695040888963407
		return float64((rng>>16)&0xFFFFFF) / float64(0x1000000)
	}

	clampI := func(v, lo, hi int) int {
		if v < lo {
			return lo
		}
		if v > hi {
			return hi
		}
		return v
	}
	heightAtRaw := func(x, y float64) float64 {
		ix := clampI(int(math.Round(x)), 0, W-1)
		iy := clampI(int(math.Round(y)), 0, H-1)
		return float64(pkg.Heights[iy*W+ix])
	}
	slopeAtRaw := func(x, y float64) float64 {
		ix := clampI(int(math.Round(x)), 1, W-2)
		iy := clampI(int(math.Round(y)), 1, H-2)
		gx := (float64(pkg.Heights[iy*W+ix+1]) - float64(pkg.Heights[iy*W+ix-1])) * 0.5
		gy := (float64(pkg.Heights[(iy+1)*W+ix]) - float64(pkg.Heights[(iy-1)*W+ix])) * 0.5
		return math.Hypot(gx, gy)
	}

	// Place 28 static fractured rock outcrops in erratic clusters near the expedition route
	var placedRocks []vec.Vec2
	canPlace := func(pos vec.Vec2, minClearAnchor, minRockDist float64) bool {
		if pos.X < 26 || pos.X > W-26 || pos.Y < 26 || pos.Y > H-26 {
			return false
		}
		if heightAtRaw(pos.X, pos.Y) < waterLevel+0.8 || slopeAtRaw(pos.X, pos.Y) > 0.25 {
			return false
		}
		for _, kc := range keepClear {
			if pos.Dist(kc) < minClearAnchor {
				return false
			}
		}
		for _, pr := range placedRocks {
			if pos.Dist(pr) < minRockDist {
				return false
			}
		}
		return true
	}

	rockID := 1
	for attempt := 0; attempt < 900 && len(placedRocks) < 28; attempt++ {
		// Bias placement near legs of the expedition so obstacles actively challenge pathing
		legIdx := attempt % (len(expeditionWPs) - 1)
		a := expeditionWPs[legIdx]
		b := expeditionWPs[legIdx+1]
		if legIdx == 0 && attempt%2 == 0 {
			a = vec.V2(56, 444)
			b = expeditionWPs[0]
		}
		t := 0.15 + nextF()*0.70
		off := vec.V2((nextF()-0.5)*72.0, (nextF()-0.5)*72.0)
		pos := a.Lerp(b, t).Add(off)
		if !canPlace(pos, 22.0, 22.0) {
			continue
		}
		r := 2.9 + nextF()*1.3
		const sides = 7
		poly := make([]vec.Vec2, sides)
		for k := 0; k < sides; k++ {
			ang := float64(k) * (2.0 * math.Pi / float64(sides))
			rad := r * (0.84 + 0.22*math.Sin(float64(k*3+rockID)))
			poly[k] = pos.Add(vec.FromAngle(ang).Scale(rad))
		}
		pkg.Meta.Obstacles = append(pkg.Meta.Obstacles, mapfmt.ObstacleSpec{
			ID:      rockID,
			Type:    "rock",
			Pos:     pos,
			Scale:   r,
			Height:  r * 1.25,
			Polygon: poly,
		})
		placedRocks = append(placedRocks, pos)
		rockID++
	}

	ter := terrain.New(pkg, gd)
	w := NewWorld(ter, gd, WorldConfig{Seed: seed, PhysFactory: factory})

	// Place 18 loose pushable boulders & 10 persistent wrecks in passable terrain away from chokes
	var placedDyn []vec.Vec2
	canPlaceDyn := func(pos vec.Vec2) bool {
		if !canPlace(pos, 20.0, 14.0) {
			return false
		}
		for _, d := range placedDyn {
			if pos.Dist(d) < 18.0 {
				return false
			}
		}
		cx, cy := w.nav.WorldToCell(pos)
		return w.nav.Passable(terrain.ClassIndex(data.SizeL), cx, cy) // safe flat open ground
	}

	boulderCount := 0
	for attempt := 0; attempt < 600 && boulderCount < 18; attempt++ {
		legIdx := attempt % (len(expeditionWPs) - 1)
		a := expeditionWPs[legIdx]
		b := expeditionWPs[legIdx+1]
		pos := a.Lerp(b, 0.15+nextF()*0.70).Add(vec.V2((nextF()-0.5)*60.0, (nextF()-0.5)*60.0))
		if !canPlaceDyn(pos) {
			continue
		}
		r := 1.85 + nextF()*0.45
		w.SpawnBoulder(pos, r, r*1.15)
		placedDyn = append(placedDyn, pos)
		boulderCount++
	}

	wreckTypes := [3]string{"light_tank", "medium_tank", "heavy_tank"}
	wreckCount := 0
	for attempt := 0; attempt < 400 && wreckCount < 10; attempt++ {
		legIdx := attempt % (len(expeditionWPs) - 1)
		a := expeditionWPs[legIdx]
		b := expeditionWPs[legIdx+1]
		pos := a.Lerp(b, 0.20+nextF()*0.60).Add(vec.V2((nextF()-0.5)*56.0, (nextF()-0.5)*56.0))
		if !canPlaceDyn(pos) {
			continue
		}
		w.SpawnUnit(wreckTypes[wreckCount%3], -1, pos, nextF()*2*math.Pi, true)
		placedDyn = append(placedDyn, pos)
		wreckCount++
	}

	// 6 Parked Holding Allies along bends (moving vehicles must route smoothly around them)
	var parkedIDs []uint32
	parkedSpots := []vec.Vec2{
		vec.V2(138, 456),
		vec.V2(376, 336),
		vec.V2(236, 258),
		vec.V2(148, 226),
		vec.V2(286, 146),
		vec.V2(394, 108),
	}
	for i, sp := range parkedSpots {
		if cx, cy, ok := w.nav.NearestPassable(terrain.ClassIndex(data.SizeL), sp, 14); ok {
			p := w.nav.CellCenter(cx, cy)
			tk := "medium_tank"
			if i%3 == 0 {
				tk = "heavy_tank"
			}
			parkedIDs = append(parkedIDs, w.SpawnUnit(tk, 0, p, float64(i)*1.1, false))
		}
	}
	w.Enqueue(Command{Kind: CmdHoldPosition, Player: 0, UnitIDs: parkedIDs})
	w.refreshDynamicNavCosts()

	queueMove := func(team int, ids []uint32, wps []vec.Vec2) {
		for k, wp := range wps {
			w.Enqueue(Command{
				Kind:    CmdMove,
				Player:  team,
				UnitIDs: ids,
				Target:  wp,
				Queue:   k > 0,
			})
		}
	}

	spawnPassable := func(typeKey string, team int, p vec.Vec2, ang float64) uint32 {
		uDef := gd.Units.Units[typeKey]
		ci := terrain.UnitNavClass(uDef)
		if cx, cy, ok := w.nav.NearestPassable(ci, p, 14); ok {
			p = w.nav.CellCenter(cx, cy)
		}
		return w.SpawnUnit(typeKey, team, p, ang, false)
	}

	// Main Expedition: 14 mixed Blue vehicles (2 Heavy, 5 Medium, 7 Light)
	expeditionIDs := []uint32{
		spawnPassable("heavy_tank", 0, vec.V2(74, 438), 0),
		spawnPassable("heavy_tank", 0, vec.V2(74, 452), 0),
		spawnPassable("medium_tank", 0, vec.V2(60, 426), 0),
		spawnPassable("medium_tank", 0, vec.V2(60, 436), 0),
		spawnPassable("medium_tank", 0, vec.V2(60, 446), 0),
		spawnPassable("medium_tank", 0, vec.V2(60, 456), 0),
		spawnPassable("medium_tank", 0, vec.V2(60, 466), 0),
		spawnPassable("light_tank", 0, vec.V2(46, 422), 0),
		spawnPassable("light_tank", 0, vec.V2(46, 430), 0),
		spawnPassable("light_tank", 0, vec.V2(46, 438), 0),
		spawnPassable("light_tank", 0, vec.V2(46, 446), 0),
		spawnPassable("light_tank", 0, vec.V2(46, 454), 0),
		spawnPassable("light_tank", 0, vec.V2(46, 462), 0),
		spawnPassable("light_tank", 0, vec.V2(46, 470), 0),
	}
	queueMove(0, expeditionIDs, expeditionWPs)

	// Opposing Convoy 1 (NW -> South-Central through West-Central Mesa & central gorge)
	convoy1IDs := []uint32{
		spawnPassable("medium_tank", 0, vec.V2(120, 60), math.Pi*0.5),
		spawnPassable("medium_tank", 0, vec.V2(132, 60), math.Pi*0.5),
		spawnPassable("light_tank", 0, vec.V2(120, 48), math.Pi*0.5),
		spawnPassable("light_tank", 0, vec.V2(132, 48), math.Pi*0.5),
	}
	convoy1WPs := []vec.Vec2{
		vec.V2(114, 152),
		vec.V2(150, 250),
		vec.V2(238, 304),
	}
	queueMove(0, convoy1IDs, convoy1WPs)

	// Opposing Convoy 2 (NE -> West across NE Mesa & North River bridge)
	convoy2IDs := []uint32{
		spawnPassable("medium_tank", 0, vec.V2(468, 162), math.Pi),
		spawnPassable("medium_tank", 0, vec.V2(468, 174), math.Pi),
		spawnPassable("light_tank", 0, vec.V2(480, 162), math.Pi),
		spawnPassable("light_tank", 0, vec.V2(480, 174), math.Pi),
	}
	convoy2WPs := []vec.Vec2{
		vec.V2(378, 102),
		vec.V2(262, 158),
		vec.V2(142, 180),
	}
	queueMove(0, convoy2IDs, convoy2WPs)

	groups := []PathGauntletGroup{
		{Name: "WildExpedition_14Units_8Turns", UnitIDs: expeditionIDs, Waypoints: expeditionWPs, AllowRadius: 24.0},
		{Name: "WildConvoy1_WestMesa", UnitIDs: convoy1IDs, Waypoints: convoy1WPs, AllowRadius: 18.0},
		{Name: "WildConvoy2_NorthRiver", UnitIDs: convoy2IDs, Waypoints: convoy2WPs, AllowRadius: 18.0},
	}
	return w, SandboxCamHint{X: 256, Y: 256, Zoom: 440}, groups, nil
}

// BuildPathCityGauntlet constructs a 512x512 urban wayfinding proving ground (-scene path_city)
// with the same 22-vehicle crew as path_wild (14 mixed expedition vehicles + 2 opposing 4-vehicle
// convoys + 6 parked allies), filled with rectangular concrete city building blocks, broad diagonal
// motorways, orthogonal avenues, uneven ground elevations, two terraced cliff districts, an urban
// cliff quarry, and three deep water pools. The expedition navigates 11 sequential waypoints (10 turns).
func BuildPathCityGauntlet(seed int64, gd *data.GameData, factory phys.Factory) (*World, SandboxCamHint, []PathGauntletGroup, error) {
	const W, H = 512, 512
	surfCols := (W + mapfmt.SurfaceCellSize - 1) / mapfmt.SurfaceCellSize
	surfRows := (H + mapfmt.SurfaceCellSize - 1) / mapfmt.SurfaceCellSize
	waterLevel := gd.Physics.WaterLevel
	if waterLevel <= 0 {
		waterLevel = 2.0
	}
	baseH := waterLevel + 3.0
	highH := waterLevel + 10.6

	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "sandbox_path_city",
			Width:      W,
			Height:     H,
			Biome:      "temperate",
			WaterLevel: waterLevel,
		},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, surfCols*surfRows),
	}

	waterID, _ := gd.Surfaces.SurfaceID("water")
	sandID, _ := gd.Surfaces.SurfaceID("sand")
	roadID, _ := gd.Surfaces.SurfaceID("road")
	mudID, _ := gd.Surfaces.SurfaceID("mud")
	rockIDSurf, _ := gd.Surfaces.SurfaceID("rock")
	rubbleID, _ := gd.Surfaces.SurfaceID("rubble")

	rectMask := func(x, y, x0, y0, x1, y1, edge float64) float64 {
		mx := vec.Smoothstep(x0-edge, x0+edge, x) * (1.0 - vec.Smoothstep(x1-edge, x1+edge, x))
		my := vec.Smoothstep(y0-edge, y0+edge, y) * (1.0 - vec.Smoothstep(y1-edge, y1+edge, y))
		return mx * my
	}

	segDist := func(p, a, b vec.Vec2) float64 {
		ab := b.Sub(a)
		l2 := ab.LenSq()
		if l2 < 1e-6 {
			return p.Dist(a)
		}
		t := vec.Clamp(p.Sub(a).Dot(ab)/l2, 0, 1)
		return p.Dist(a.Add(ab.Scale(t)))
	}

	angledRamp := func(fx, fy float64, lowEnd, highEnd vec.Vec2, halfW float64) (float64, float64) {
		ab := highEnd.Sub(lowEnd)
		abLen := ab.Len()
		dir := ab.Scale(1.0 / abLen)
		perp := dir.Perp()
		rel := vec.V2(fx, fy).Sub(lowEnd)
		along := rel.Dot(dir)
		across := math.Abs(rel.Dot(perp))
		if along < -10 || along > abLen+10 || across > halfW+8 {
			return baseH, 0
		}
		latMask := 1.0 - vec.Smoothstep(halfW-3.0, halfW+4.5, across)
		t := vec.Smoothstep(0, abLen*0.76, along)
		endMask := vec.Smoothstep(-8, 2, along) * (1.0 - vec.Smoothstep(abLen-2, abLen+8, along))
		return vec.Lerp(baseH, highH, t), latMask * endMask
	}

	// Diagonal motorways crossing the city (carving wide smooth avenues through building blocks)
	motorways := [][2]vec.Vec2{
		// SW -> NE Diagonal Expressway (splits cleanly around the Central Plaza Pool at 256,256)
		{vec.V2(32, 480), vec.V2(216, 296)},
		{vec.V2(216, 296), vec.V2(216, 216)}, // West ring bypass of Central Pool
		{vec.V2(216, 216), vec.V2(296, 216)}, // North ring bypass of Central Pool
		{vec.V2(216, 296), vec.V2(296, 296)}, // South ring bypass of Central Pool
		{vec.V2(296, 296), vec.V2(296, 216)}, // East ring bypass of Central Pool
		{vec.V2(296, 216), vec.V2(480, 32)},
		// NW -> SE Diagonal Expressway
		{vec.V2(32, 32), vec.V2(216, 216)},
		{vec.V2(296, 296), vec.V2(480, 480)},
	}

	// 4 Broad paved terrace ramps (connecting SW Industrial Terrace & NE Uptown Terrace cleanly)
	ramps := []struct {
		low, high vec.Vec2
		halfW     float64
	}{
		// SW Terrace (x=14..202, y=312..498): diagonal NE motorway ramp + East avenue ramp
		{vec.V2(236, 276), vec.V2(174, 338), 16.0},
		{vec.V2(244, 412), vec.V2(180, 412), 16.0},
		// NE Terrace (x=312..498, y=14..202): diagonal SW motorway ramp + West avenue ramp
		{vec.V2(276, 236), vec.V2(338, 174), 16.0},
		{vec.V2(268, 108), vec.V2(334, 108), 16.0},
	}

	// Urban water pools (deep pools with sandy/concrete rims)
	type waterPool struct {
		cx, cy, rx, ry float64
	}
	pools := []waterPool{
		{256, 256, 21, 21}, // Central Plaza Flooded Basin (leaves full 20u ring boulevard all around)
		{416, 408, 28, 20}, // SE Dockside Basin
		{152, 82, 20, 17},  // NW Park Pond
	}

	for y := 0; y < H; y++ {
		fy := float64(y)
		for x := 0; x < W; x++ {
			fx := float64(x)

			// 1. Uneven urban ground (subtle hills, dips, and terraced grades)
			undul := 0.75*math.Sin(fx*0.022+0.5)*math.Cos(fy*0.020-0.2) +
				0.38*math.Sin((fx-fy)*0.035) +
				0.18*math.Cos(fx*0.075+fy*0.068)
			h := baseH + undul

			// 2. Two elevated terraced city districts + Mid-West cliff quarry
			swTerrace := rectMask(fx, fy, 14, 312, 202, 498, 2.2)
			neTerrace := rectMask(fx, fy, 312, 14, 498, 202, 2.2)
			mwQuarry := rectMask(fx, fy, 32, 146, 98, 224, 2.0)
			terrMask := math.Max(math.Max(swTerrace, neTerrace), mwQuarry)
			if terrMask > 0 {
				topH := highH + 0.30*math.Sin(fx*0.04+fy*0.03)
				h = math.Max(h, vec.Lerp(baseH, topH, terrMask))
			}

			// 3. Carve smooth motorway & avenue ramps through the terrace cliffs (Lerp = zero cliff lips!)
			for _, rm := range ramps {
				rh, rmMask := angledRamp(fx, fy, rm.low, rm.high, rm.halfW)
				if rmMask > 0 {
					h = vec.Lerp(h, rh, rmMask)
				}
			}

			// 4. Carve 3 urban water pools (deep impassable centers with gentle sloped shorelines)
			for _, pl := range pools {
				d := math.Hypot((fx-pl.cx)/pl.rx, (fy-pl.cy)/pl.ry)
				if d < 1.35 {
					m := 1.0 - vec.Smoothstep(0.68, 1.30, d)
					h = vec.Lerp(h, waterLevel-2.45, m)
				}
			}

			pkg.Heights[y*W+x] = float32(h)
		}
	}

	// Paint urban surfaces: diagonal motorways, orthogonal city avenues, water pools, rubble/rock/mud lots
	onStreetGrid := func(wx, wy float64) bool {
		// Orthogonal city avenues every 64u centered at 48, 112, 176, 240, 304, 368, 432, 496 (half-width 10u)
		gx := math.Mod(wx-48.0+512.0, 64.0)
		gy := math.Mod(wy-48.0+512.0, 64.0)
		return gx < 10.0 || gx > 54.0 || gy < 10.0 || gy > 54.0
	}
	onMotorway := func(p vec.Vec2, halfW float64) bool {
		for _, mw := range motorways {
			if segDist(p, mw[0], mw[1]) < halfW {
				return true
			}
		}
		return false
	}

	for cy := 0; cy < surfRows; cy++ {
		wy := clampF64(float64(cy*mapfmt.SurfaceCellSize)+1.0, 0, float64(H-1))
		for cx := 0; cx < surfCols; cx++ {
			wx := clampF64(float64(cx*mapfmt.SurfaceCellSize)+1.0, 0, float64(W-1))
			hv := float64(pkg.Heights[int(wy)*W+int(wx)])
			idx := cy*surfCols + cx
			p := vec.V2(wx, wy)

			if hv < waterLevel {
				pkg.Surfaces[idx] = waterID
			} else if hv < waterLevel+0.75 {
				pkg.Surfaces[idx] = sandID
			} else if onMotorway(p, 11.5) || onStreetGrid(wx, wy) {
				pkg.Surfaces[idx] = roadID
			} else {
				onRamp := false
				for _, rm := range ramps {
					if segDist(p, rm.low, rm.high) < rm.halfW-2.5 {
						onRamp = true
						break
					}
				}
				if onRamp {
					pkg.Surfaces[idx] = roadID
				} else {
					patch := math.Sin(wx*0.038+0.7)*math.Cos(wy*0.033-0.4)
					if patch > 0.35 {
						pkg.Surfaces[idx] = rubbleID
					} else if patch < -0.55 && hv < baseH+1.5 {
						pkg.Surfaces[idx] = mudID
					} else {
						pkg.Surfaces[idx] = rockIDSurf
					}
				}
			}
		}
	}

	// Expedition 11-waypoint multi-district urban tour (10 turns across streets, motorways & terraces)
	expeditionWPs := []vec.Vec2{
		vec.V2(176, 432), // Turn 1: East across SW Industrial Terrace avenues
		vec.V2(240, 412), // Turn 2: Descended East ramp off SW Terrace into South Midtown
		vec.V2(368, 464), // Turn 3: South of SE Dockside Pool through warehouse blocks
		vec.V2(464, 336), // Turn 4: East waterfront boulevard around Dockside Pool
		vec.V2(304, 304), // Turn 5: West onto SE->NW Diagonal Motorway hub
		vec.V2(208, 208), // Turn 6: Rounded Central Plaza Pool onto NW Diagonal Motorway
		vec.V2(112, 240), // Turn 7: West downtown avenue below Mid-West Cliff Quarry
		vec.V2(78, 86),   // Turn 8: North along West Boulevard past Park Pond
		vec.V2(240, 112), // Turn 9: East along North Avenue toward Uptown terrace ramp
		vec.V2(368, 112), // Turn 10: Climbed West ramp onto NE Uptown Terrace
		vec.V2(456, 64),  // Final Goal: NE Uptown Citadel Plaza
	}

	keepClear := append([]vec.Vec2{
		vec.V2(64, 444),  // Expedition start
		vec.V2(456, 448), // Convoy 1 start
		vec.V2(112, 52),  // Convoy 2 start
	}, expeditionWPs...)
	for _, rm := range ramps {
		keepClear = append(keepClear, rm.low, rm.high, rm.low.Lerp(rm.high, 0.5))
	}

	clampI := func(v, lo, hi int) int {
		if v < lo {
			return lo
		}
		if v > hi {
			return hi
		}
		return v
	}
	heightAtRaw := func(x, y float64) float64 {
		ix := clampI(int(math.Round(x)), 0, W-1)
		iy := clampI(int(math.Round(y)), 0, H-1)
		return float64(pkg.Heights[iy*W+ix])
	}
	slopeAtRaw := func(x, y float64) float64 {
		ix := clampI(int(math.Round(x)), 1, W-2)
		iy := clampI(int(math.Round(y)), 1, H-2)
		gx := (float64(pkg.Heights[iy*W+ix+1]) - float64(pkg.Heights[iy*W+ix-1])) * 0.5
		gy := (float64(pkg.Heights[(iy+1)*W+ix]) - float64(pkg.Heights[(iy-1)*W+ix])) * 0.5
		return math.Hypot(gx, gy)
	}

	rng := uint64(seed*6364136223846793005 + 1442695040888963407)
	nextF := func() float64 {
		rng = rng*6364136223846793005 + 1442695040888963407
		return float64((rng>>16)&0xFFFFFF) / float64(0x1000000)
	}

	// Populate crisp rectangular city building blocks inside the 64x64 urban blocks,
	// carving clean corridors for both diagonal motorways, orthogonal avenues, cliffs, and water pools.
	obsID := 1
	type bldgRect struct {
		cx, cy, hw, hh float64
	}
	var placedBldgs []bldgRect

	tryPlaceBuilding := func(cx, cy, hw, hh, bh float64) {
		if cx-hw < 22 || cx+hw > W-22 || cy-hh < 22 || cy+hh > H-22 {
			return
		}
		// Check 5 footprint points (center + 4 corners with 4u clearance cushion)
		checkPts := [5]vec.Vec2{
			vec.V2(cx, cy),
			vec.V2(cx-hw-3, cy-hh-3),
			vec.V2(cx+hw+3, cy-hh-3),
			vec.V2(cx+hw+3, cy+hh+3),
			vec.V2(cx-hw-3, cy+hh+3),
		}
		for _, cp := range checkPts {
			if heightAtRaw(cp.X, cp.Y) < waterLevel+1.0 {
				return
			}
			if slopeAtRaw(cp.X, cp.Y) > 0.24 {
				return
			}
			if onMotorway(cp, 14.0) {
				return
			}
			for _, rm := range ramps {
				if segDist(cp, rm.low, rm.high) < rm.halfW+4.0 {
					return
				}
			}
		}
		center := vec.V2(cx, cy)
		rad := math.Hypot(hw, hh)
		for _, kc := range keepClear {
			if center.Dist(kc) < rad+10.0 {
				return
			}
		}
		for _, pb := range placedBldgs {
			if math.Abs(cx-pb.cx) < hw+pb.hw+5.5 && math.Abs(cy-pb.cy) < hh+pb.hh+5.5 {
				return
			}
		}
		poly := []vec.Vec2{
			vec.V2(cx-hw, cy-hh),
			vec.V2(cx+hw, cy-hh),
			vec.V2(cx+hw, cy+hh),
			vec.V2(cx-hw, cy+hh),
		}
		pkg.Meta.Obstacles = append(pkg.Meta.Obstacles, mapfmt.ObstacleSpec{
			ID:      obsID,
			Type:    "building",
			Pos:     center,
			Scale:   rad,
			Height:  bh,
			Polygon: poly,
		})
		placedBldgs = append(placedBldgs, bldgRect{cx, cy, hw, hh})
		obsID++
	}

	// Iterate over the 7x7 interior city blocks (centers at 80, 144, 208, 272, 336, 400, 464)
	for by := 0; by < 7; by++ {
		blockCY := 80.0 + float64(by)*64.0
		for bx := 0; bx < 7; bx++ {
			blockCX := 80.0 + float64(bx)*64.0
			pattern := (bx*3 + by*5 + int(nextF()*3)) % 4
			switch pattern {
			case 0: // Single large rectangular headquarters/apartment block
				hw := 13.0 + nextF()*4.0
				hh := 10.0 + nextF()*5.0
				tryPlaceBuilding(blockCX, blockCY, hw, hh, 7.0+nextF()*6.5)
			case 1: // Twin horizontal warehouse/office slabs separated by a passable alley
				tryPlaceBuilding(blockCX, blockCY-11.0, 14.0+nextF()*3.0, 5.5+nextF()*1.5, 6.0+nextF()*5.0)
				tryPlaceBuilding(blockCX, blockCY+11.0, 12.0+nextF()*4.0, 5.5+nextF()*1.5, 5.5+nextF()*4.5)
			case 2: // Twin vertical mid-rise towers
				tryPlaceBuilding(blockCX-11.0, blockCY, 5.5+nextF()*1.5, 13.5+nextF()*3.0, 8.0+nextF()*6.0)
				tryPlaceBuilding(blockCX+11.0, blockCY, 5.5+nextF()*1.5, 11.5+nextF()*3.5, 6.5+nextF()*5.0)
			default: // Corner L-cluster of 3 smaller rectangular shops/blocks
				tryPlaceBuilding(blockCX-9.5, blockCY-9.5, 6.5, 6.0, 5.5+nextF()*4.5)
				tryPlaceBuilding(blockCX+9.5, blockCY-9.5, 6.0, 6.5, 7.5+nextF()*5.5)
				tryPlaceBuilding(blockCX-9.5, blockCY+9.5, 7.0, 5.5, 6.0+nextF()*4.0)
			}
		}
	}

	ter := terrain.New(pkg, gd)
	w := NewWorld(ter, gd, WorldConfig{Seed: seed, PhysFactory: factory})

	// Scatter 10 loose rubble boulders & 8 burned-out tank wrecks in side streets/plazas
	var placedDyn []vec.Vec2
	canPlaceDyn := func(pos vec.Vec2) bool {
		if pos.X < 28 || pos.X > W-28 || pos.Y < 28 || pos.Y > H-28 {
			return false
		}
		if heightAtRaw(pos.X, pos.Y) < waterLevel+0.9 || slopeAtRaw(pos.X, pos.Y) > 0.22 {
			return false
		}
		for _, kc := range keepClear {
			if pos.Dist(kc) < 18.0 {
				return false
			}
		}
		for _, d := range placedDyn {
			if pos.Dist(d) < 20.0 {
				return false
			}
		}
		cx, cy := w.nav.WorldToCell(pos)
		ciL := terrain.ClassIndex(data.SizeL)
	return w.nav.Passable(ciL, cx, cy) && float64(w.nav.Clearance[ciL][cy*w.nav.Cols+cx]) >= 5.5
	}

	bouldersPlaced := 0
	for attempt := 0; attempt < 500 && bouldersPlaced < 10; attempt++ {
		legIdx := attempt % (len(expeditionWPs) - 1)
		pos := expeditionWPs[legIdx].Lerp(expeditionWPs[legIdx+1], 0.2+nextF()*0.6).Add(vec.V2((nextF()-0.5)*56, (nextF()-0.5)*56))
		if !canPlaceDyn(pos) {
			continue
		}
		r := 1.85 + nextF()*0.4
		w.SpawnBoulder(pos, r, r*1.1)
		placedDyn = append(placedDyn, pos)
		bouldersPlaced++
	}

	wreckTypes := [3]string{"light_tank", "medium_tank", "heavy_tank"}
	wrecksPlaced := 0
	for attempt := 0; attempt < 400 && wrecksPlaced < 8; attempt++ {
		legIdx := attempt % (len(expeditionWPs) - 1)
		pos := expeditionWPs[legIdx].Lerp(expeditionWPs[legIdx+1], 0.2+nextF()*0.6).Add(vec.V2((nextF()-0.5)*56, (nextF()-0.5)*56))
		if !canPlaceDyn(pos) {
			continue
		}
		w.SpawnUnit(wreckTypes[wrecksPlaced%3], -1, pos, nextF()*2*math.Pi, true)
		placedDyn = append(placedDyn, pos)
		wrecksPlaced++
	}

	// 6 Parked Holding Allies posted at intersections along the city tour
	var parkedIDs []uint32
	parkedSpots := []vec.Vec2{
		vec.V2(128, 432),
		vec.V2(312, 444),
		vec.V2(384, 304),
		vec.V2(216, 256),
		vec.V2(112, 144),
		vec.V2(368, 152),
	}
	for i, sp := range parkedSpots {
		if cx, cy, ok := w.nav.NearestPassable(terrain.ClassIndex(data.SizeL), sp, 16); ok {
			p := w.nav.CellCenter(cx, cy)
			tk := "medium_tank"
			if i%3 == 0 {
				tk = "heavy_tank"
			}
			parkedIDs = append(parkedIDs, w.SpawnUnit(tk, 0, p, float64(i)*1.05, false))
		}
	}
	w.Enqueue(Command{Kind: CmdHoldPosition, Player: 0, UnitIDs: parkedIDs})
	w.refreshDynamicNavCosts()

	queueMove := func(team int, ids []uint32, wps []vec.Vec2) {
		for k, wp := range wps {
			w.Enqueue(Command{
				Kind:    CmdMove,
				Player:  team,
				UnitIDs: ids,
				Target:  wp,
				Queue:   k > 0,
			})
		}
	}

	spawnPassable := func(typeKey string, team int, p vec.Vec2, ang float64) uint32 {
		uDef := gd.Units.Units[typeKey]
		ci := terrain.UnitNavClass(uDef)
		if cx, cy, ok := w.nav.NearestPassable(ci, p, 16); ok {
			p = w.nav.CellCenter(cx, cy)
		}
		return w.SpawnUnit(typeKey, team, p, ang, false)
	}

	// Same 14-vehicle mixed Blue expedition crew as path_wild (2 Heavy, 5 Medium, 7 Light)
	expeditionIDs := []uint32{
		spawnPassable("heavy_tank", 0, vec.V2(80, 438), 0),
		spawnPassable("heavy_tank", 0, vec.V2(80, 452), 0),
		spawnPassable("medium_tank", 0, vec.V2(66, 426), 0),
		spawnPassable("medium_tank", 0, vec.V2(66, 436), 0),
		spawnPassable("medium_tank", 0, vec.V2(66, 446), 0),
		spawnPassable("medium_tank", 0, vec.V2(66, 456), 0),
		spawnPassable("medium_tank", 0, vec.V2(66, 466), 0),
		spawnPassable("light_tank", 0, vec.V2(52, 422), 0),
		spawnPassable("light_tank", 0, vec.V2(52, 430), 0),
		spawnPassable("light_tank", 0, vec.V2(52, 438), 0),
		spawnPassable("light_tank", 0, vec.V2(52, 446), 0),
		spawnPassable("light_tank", 0, vec.V2(52, 454), 0),
		spawnPassable("light_tank", 0, vec.V2(52, 462), 0),
		spawnPassable("light_tank", 0, vec.V2(52, 470), 0),
	}
	queueMove(0, expeditionIDs, expeditionWPs)

	// Opposing Urban Convoy 1 (SE -> NW along the SE->NW Diagonal Motorway)
	convoy1IDs := []uint32{
		spawnPassable("medium_tank", 0, vec.V2(452, 444), -math.Pi*0.75),
		spawnPassable("medium_tank", 0, vec.V2(464, 444), -math.Pi*0.75),
		spawnPassable("light_tank", 0, vec.V2(452, 456), -math.Pi*0.75),
		spawnPassable("light_tank", 0, vec.V2(464, 456), -math.Pi*0.75),
	}
	convoy1WPs := []vec.Vec2{
		vec.V2(304, 304),
		vec.V2(208, 208),
		vec.V2(48, 48),
	}
	queueMove(0, convoy1IDs, convoy1WPs)

	// Opposing Urban Convoy 2 (NW -> East -> SW across the North & Central avenues)
	convoy2IDs := []uint32{
		spawnPassable("medium_tank", 0, vec.V2(106, 48), 0),
		spawnPassable("medium_tank", 0, vec.V2(118, 48), 0),
		spawnPassable("light_tank", 0, vec.V2(106, 58), 0),
		spawnPassable("light_tank", 0, vec.V2(118, 58), 0),
	}
	convoy2WPs := []vec.Vec2{
		vec.V2(240, 112),
		vec.V2(304, 216),
		vec.V2(240, 368),
	}
	queueMove(0, convoy2IDs, convoy2WPs)

	groups := []PathGauntletGroup{
		{Name: "CityExpedition_14Units_10Turns", UnitIDs: expeditionIDs, Waypoints: expeditionWPs, AllowRadius: 24.0},
		{Name: "CityConvoy1_DiagMotorway", UnitIDs: convoy1IDs, Waypoints: convoy1WPs, AllowRadius: 18.0},
		{Name: "CityConvoy2_CrossTown", UnitIDs: convoy2IDs, Waypoints: convoy2WPs, AllowRadius: 18.0},
	}
	return w, SandboxCamHint{X: 256, Y: 256, Zoom: 440}, groups, nil
}
