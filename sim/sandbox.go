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
		w := NewWorld(ter, gd, WorldConfig{Seed: seed + 11, PhysFactory: factory})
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
		w := NewWorld(ter, gd, WorldConfig{Seed: seed + 22, PhysFactory: factory})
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
		w := NewWorld(ter, gd, WorldConfig{Seed: seed + 33, PhysFactory: factory})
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
		w := NewWorld(ter, gd, WorldConfig{Seed: seed + 44, PhysFactory: factory})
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

	default:
		return nil, SandboxCamHint{}, fmt.Errorf("unknown sandbox scene %q (valid: push, blast, cliff, wrecks, water, suspension)", sceneName)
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
	w := NewWorld(ter, gd, WorldConfig{Seed: seed, PhysFactory: factory})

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
	w := NewWorld(ter, gd, WorldConfig{Seed: seed, PhysFactory: factory})

	// North shallow ford (depth ~0.95u): heavy & medium wade cleanly across; light floods in middle!
	fordHeavy := w.SpawnUnit("heavy_tank", 0, vec.V2(46, 25), 0, false)
	w.Enqueue(Command{Kind: CmdMove, Player: 0, UnitIDs: []uint32{fordHeavy}, Target: vec.V2(126, 25)})

	fordMed := w.SpawnUnit("medium_tank", 0, vec.V2(46, 34), 0, false)
	w.Enqueue(Command{Kind: CmdMove, Player: 0, UnitIDs: []uint32{fordMed}, Target: vec.V2(126, 34)})

	fordLight := w.SpawnUnit("light_tank", 1, vec.V2(46, 42), 0, false)
	w.Enqueue(Command{Kind: CmdMove, Player: 1, UnitIDs: []uint32{fordLight}, Target: vec.V2(126, 42)})

	// Middle deep channel (depth ~2.75u): tanks drive into deep river and stall into visible submerged wrecks
	deepLight := w.SpawnUnit("light_tank", 1, vec.V2(42, 60), 0, false)
	w.Enqueue(Command{Kind: CmdMove, Player: 1, UnitIDs: []uint32{deepLight}, Target: vec.V2(118, 60)})

	deepHeavy := w.SpawnUnit("heavy_tank", 1, vec.V2(42, 70), 0, false)
	w.Enqueue(Command{Kind: CmdMove, Player: 1, UnitIDs: []uint32{deepHeavy}, Target: vec.V2(118, 70)})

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
