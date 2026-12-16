package main

import (
	"fmt"
	"math"
	"strings"

	"github.com/whisk/project-aa/client/render"
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/mapgen"
	"github.com/whisk/project-aa/sim/phys"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

type entityMeta struct {
	kind render.UnitKind
	team int
}

// BenchScene encapsulates a repeatable physics benchmark/visual scene.
type BenchScene struct {
	Name        string
	World       *phys.World
	Terrain     *terrain.Terrain
	GameData    *data.GameData
	Meta        map[phys.BodyID]entityMeta
	Tick        int
	DefaultCamX float64
	DefaultCamY float64
	DefaultZoom float64
	onTick      func(s *BenchScene)
}

func (s *BenchScene) Step() {
	if s.onTick != nil {
		s.onTick(s)
	}
	s.World.StepTick()
	s.Tick++
}

func (s *BenchScene) Destroy() {
	if s.World != nil {
		s.World.Destroy()
	}
}

func (s *BenchScene) RenderItems() []render.UnitRenderItem {
	bodies := s.World.Bodies()
	items := make([]render.UnitRenderItem, 0, len(bodies))
	for _, b := range bodies {
		if b.Spec.Static || b.Sunk {
			continue
		}
		m, ok := s.Meta[b.ID]
		if !ok {
			continue
		}
		items = append(items, render.UnitRenderItem{
			Kind:        m.kind,
			Team:        m.team,
			Pos:         b.Pos,
			Z:           b.Z,
			Angle:       b.Angle,
			TurretAngle: b.Angle,
			Radius:      b.Spec.Radius,
			VZ:          b.VZ,
			Airborne:    b.Airborne,
		})
	}
	return items
}

const flatArenaSketch = `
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

const cliffSceneSketch = `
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

const wreckRampSketch = `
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

const chokepointSketch = `
size 256x256
cell 16
biome temperate
heights
  2222222222222222
  2222222222222222
  2222222222222222
  2222222222222222
  1111112222111111
  1111112222111111
  1111111111111111
  1111111111111111
  1111111111111111
  1111111111111111
  1111112222111111
  1111112222111111
  2222222222222222
  2222222222222222
  2222222222222222
  2222222222222222
features
  ................
  ................
  ................
  ................
  ................
  ................
  ................
  ................
  ................
  ................
  ................
  ................
  ................
  ................
  ................
  ................
markers
  hq 1,7
`

func buildInlineTerrain(sketchSrc, name string, seed int64, gd *data.GameData) (*terrain.Terrain, error) {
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
	// Strip markers so scene screenshots focus purely on terrain + physics bodies
	pkg.Meta.HQs = nil
	pkg.Meta.Factories = nil
	pkg.Meta.Sectors = nil
	pkg.SectorGrid = nil
	if name != "bench400" {
		pkg.Meta.Obstacles = nil
	}
	return terrain.New(pkg, gd), nil
}

func spawnUnit(s *BenchScene, uKey string, kind render.UnitKind, team int, pos vec.Vec2, angle float64, wreck bool) phys.BodyID {
	uDef := s.GameData.Units.Units[uKey]
	mass := uDef.Mass
	fric := 0.55
	if wreck {
		mass *= s.GameData.Physics.WreckMassFactor
		fric = 1.05
	}
	id := s.World.AddBody(phys.BodySpec{
		Shape:       phys.ShapeBox,
		Radius:      uDef.Radius,
		Mass:        mass,
		Friction:    fric,
		Restitution: 0.08,
		SizeClass:   uDef.Class,
		Pos:         pos,
		Angle:       angle,
		MaxSpeed:    uDef.Speed,
		MaxAccel:    uDef.Speed * 2.8,
		TurnRate:    3.0,
		Wheeled:     uDef.IsWheeled(),
		Foot:        uDef.IsFoot() && !wreck,
	})
	s.Meta[id] = entityMeta{kind: kind, team: team}
	return id
}

// NewScene constructs one of: push, blast, cliff, wrecks, chokepoint, bench400.
func NewScene(name string, factory phys.Factory, gd *data.GameData) (*BenchScene, error) {
	switch name {
	case "push":
		return buildPushScene(factory, gd)
	case "blast":
		return buildBlastScene(factory, gd)
	case "cliff":
		return buildCliffScene(factory, gd)
	case "wrecks":
		return buildWrecksScene(factory, gd)
	case "chokepoint":
		return buildChokepointScene(factory, gd)
	case "bench400":
		return buildBench400Scene(factory, gd)
	default:
		return nil, fmt.Errorf("unknown scene %q", name)
	}
}

// Scene 1: push — two heavy tanks (mass 70) plow east through a dense pack of 20 light tanks (mass 10).
func buildPushScene(factory phys.Factory, gd *data.GameData) (*BenchScene, error) {
	ter, err := buildInlineTerrain(flatArenaSketch, "push", 11, gd)
	if err != nil {
		return nil, err
	}
	w := phys.NewWorld(factory(), ter, gd)
	s := &BenchScene{
		Name: "push", World: w, Terrain: ter, GameData: gd,
		Meta:        make(map[phys.BodyID]entityMeta),
		DefaultCamX: 64, DefaultCamY: 64, DefaultZoom: 58,
	}

	h1 := spawnUnit(s, "heavy_tank", render.UnitHeavyTank, 0, vec.V2(32, 60.5), 0, false)
	h2 := spawnUnit(s, "heavy_tank", render.UnitHeavyTank, 0, vec.V2(32, 67.5), 0, false)
	w.SetDrive(h1, 6.5, 0)
	w.SetDrive(h2, 6.5, 0)

	// Pack of 20 red light tanks sitting across their lane
	for r := 0; r < 5; r++ {
		for c := 0; c < 4; c++ {
			px := 54.0 + float64(c)*4.0 + float64(r%2)*0.8
			py := 56.0 + float64(r)*4.0
			ang := math.Pi + float64(r-2)*0.15
			id := spawnUnit(s, "light_tank", render.UnitLightTank, 1, vec.V2(px, py), ang, false)
			// Light tanks gently hold/creep west, getting shoved aside by 7x heavier hulls!
			w.SetDrive(id, 1.2, math.Pi)
		}
	}
	return s, nil
}

// Scene 2: blast — big explosion throws light tanks into the air (flying over neighbours!) while heavies barely budge.
func buildBlastScene(factory phys.Factory, gd *data.GameData) (*BenchScene, error) {
	ter, err := buildInlineTerrain(flatArenaSketch, "blast", 22, gd)
	if err != nil {
		return nil, err
	}
	w := phys.NewWorld(factory(), ter, gd)
	s := &BenchScene{
		Name: "blast", World: w, Terrain: ter, GameData: gd,
		Meta:        make(map[phys.BodyID]entityMeta),
		DefaultCamX: 64, DefaultCamY: 64, DefaultZoom: 62,
	}

	center := vec.V2(64, 64)
	// Inner ring: 8 light tanks + 2 heavy tanks right near ground zero!
	for i := 0; i < 8; i++ {
		ang := float64(i) * (2 * math.Pi / 8.0)
		pos := center.Add(vec.FromAngle(ang).Scale(5.5))
		spawnUnit(s, "light_tank", render.UnitLightTank, i%2, pos, ang+math.Pi, false)
	}
	spawnUnit(s, "heavy_tank", render.UnitHeavyTank, 0, center.Add(vec.V2(-6.5, 0)), 0, false)
	spawnUnit(s, "heavy_tank", render.UnitHeavyTank, 1, center.Add(vec.V2(+6.5, 0)), math.Pi, false)

	// Outer ring: 12 light/medium tanks so airborne inner tanks fly right OVER them!
	for i := 0; i < 12; i++ {
		ang := float64(i)*(2*math.Pi/12.0) + 0.2
		pos := center.Add(vec.FromAngle(ang).Scale(11.5))
		if i%3 == 0 {
			spawnUnit(s, "medium_tank", render.UnitMediumTank, i%2, pos, ang+math.Pi, false)
		} else {
			spawnUnit(s, "light_tank", render.UnitLightTank, i%2, pos, ang+math.Pi, false)
		}
	}

	s.onTick = func(sc *BenchScene) {
		if sc.Tick == 6 {
			// Massive blast at ground zero: lifts light tanks ~12 units high while heavies barely rock!
			sc.World.Explode(center, 0, 18.0, 250.0, 0.95, 120.0, 4242)
		}
	}
	return s, nil
}

// Scene 3: cliff — upper plateau tanks get shoved & driven off the cliff into free-fall; lower valley tanks are blocked!
func buildCliffScene(factory phys.Factory, gd *data.GameData) (*BenchScene, error) {
	ter, err := buildInlineTerrain(cliffSceneSketch, "cliff", 33, gd)
	if err != nil {
		return nil, err
	}
	w := phys.NewWorld(factory(), ter, gd)
	s := &BenchScene{
		Name: "cliff", World: w, Terrain: ter, GameData: gd,
		Meta:        make(map[phys.BodyID]entityMeta),
		DefaultCamX: 64, DefaultCamY: 64, DefaultZoom: 64,
	}

	// Upper group (north half of cliff): heavy tank shoves 3 light tanks off the cliff brink + 2 light tanks drive off!
	shover := spawnUnit(s, "heavy_tank", render.UnitHeavyTank, 0, vec.V2(42, 46), 0, false)
	w.SetDrive(shover, 7.5, 0)
	for i := 0; i < 3; i++ {
		spawnUnit(s, "light_tank", render.UnitLightTank, 1, vec.V2(53, 42+float64(i)*4.0), math.Pi*0.5, false)
	}
	for i := 0; i < 2; i++ {
		d := spawnUnit(s, "light_tank", render.UnitLightTank, 0, vec.V2(46, 56+float64(i)*4.5), 0, false)
		w.SetDrive(d, 9.5, 0)
	}

	// Lower valley group (south half): 4 red tanks try to drive WEST up the sheer cliff and get blocked!
	for i := 0; i < 4; i++ {
		c := spawnUnit(s, "light_tank", render.UnitLightTank, 1, vec.V2(80, 72+float64(i)*4.5), math.Pi, false)
		w.SetDrive(c, 9.0, math.Pi)
	}
	return s, nil
}

// Scene 4: wrecks — wrecks block a narrow canyon ramp; heavy tanks push light wrecks aside to clear the pass.
func buildWrecksScene(factory phys.Factory, gd *data.GameData) (*BenchScene, error) {
	ter, err := buildInlineTerrain(wreckRampSketch, "wrecks", 44, gd)
	if err != nil {
		return nil, err
	}
	w := phys.NewWorld(factory(), ter, gd)
	s := &BenchScene{
		Name: "wrecks", World: w, Terrain: ter, GameData: gd,
		Meta:        make(map[phys.BodyID]entityMeta),
		DefaultCamX: 54, DefaultCamY: 64, DefaultZoom: 58,
	}

	// 7 light/medium wrecks Littered across the canyon ramp mouth (x ~ 44..56, y ~ 56..72)
	wreckCoords := [][3]float64{
		{48, 59, 0.4}, {52, 62, 1.2}, {49, 65, -0.7},
		{53, 68, 0.9}, {45, 63, 2.1}, {56, 64, -1.1},
	}
	for i, wc := range wreckCoords {
		kind := render.UnitWreckLight
		uKey := "light_tank"
		if i == 2 {
			kind = render.UnitWreckMedium
			uKey = "medium_tank"
		}
		spawnUnit(s, uKey, kind, -1, vec.V2(wc[0], wc[1]), wc[2], true)
	}

	// Column of 2 heavy tanks + 3 light tanks driving west UP the ramp through the wreckage
	h1 := spawnUnit(s, "heavy_tank", render.UnitHeavyTank, 0, vec.V2(72, 61.5), math.Pi, false)
	h2 := spawnUnit(s, "heavy_tank", render.UnitHeavyTank, 0, vec.V2(72, 67.0), math.Pi, false)
	w.SetDrive(h1, 6.0, math.Pi)
	w.SetDrive(h2, 6.0, math.Pi)

	for i := 0; i < 3; i++ {
		lt := spawnUnit(s, "light_tank", render.UnitLightTank, 0, vec.V2(81, 60+float64(i)*4.0), math.Pi, false)
		w.SetDrive(lt, 6.5, math.Pi)
	}
	return s, nil
}

// Scene 5: chokepoint — 300 dynamic bodies (150 vs 150) funneled into a narrow central pass.
func buildChokepointScene(factory phys.Factory, gd *data.GameData) (*BenchScene, error) {
	ter, err := buildInlineTerrain(chokepointSketch, "chokepoint", 55, gd)
	if err != nil {
		return nil, err
	}
	w := phys.NewWorld(factory(), ter, gd)
	s := &BenchScene{
		Name: "chokepoint", World: w, Terrain: ter, GameData: gd,
		Meta:        make(map[phys.BodyID]entityMeta),
		DefaultCamX: 128, DefaultCamY: 128, DefaultZoom: 140,
	}

	// Spawn 150 west units + 150 east units = 300 dynamic bodies converging on (128, 128)
	for side := 0; side < 2; side++ {
		for i := 0; i < 150; i++ {
			col := i / 15 // 0..9
			row := i % 15 // 0..14
			var px float64
			if side == 0 {
				px = 20.0 + float64(col)*6.2
			} else {
				px = 236.0 - float64(col)*6.2
			}
			py := 84.0 + float64(row)*6.2

			uKey := "light_tank"
			kind := render.UnitLightTank
			if i%12 == 0 {
				uKey = "heavy_tank"
				kind = render.UnitHeavyTank
			} else if i%4 == 0 {
				uKey = "medium_tank"
				kind = render.UnitMediumTank
			}
			ang := 0.0
			if side == 1 {
				ang = math.Pi
			}
			spawnUnit(s, uKey, kind, side, vec.V2(px, py), ang, false)
		}
	}

	target := vec.V2(128, 128)
	s.onTick = func(sc *BenchScene) {
		// Re-aim every 5 ticks toward the chokepoint centre so all 300 bodies pile continuously
		if sc.Tick%5 == 0 {
			for _, b := range sc.World.Bodies() {
				if b.Spec.Static {
					continue
				}
				dir := target.Sub(b.Pos)
				sc.World.SetDrive(b.ID, b.Spec.MaxSpeed, dir.Angle())
			}
		}
	}
	return s, nil
}

// Scene 6: bench400 — 300 active tanks + 100 wrecks on phase1_main with periodic blasts.
func buildBench400Scene(factory phys.Factory, gd *data.GameData) (*BenchScene, error) {
	pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/phase1_main")
	if err != nil {
		return nil, err
	}
	ter := terrain.New(pkg, gd)
	w := phys.NewWorld(factory(), ter, gd)
	s := &BenchScene{
		Name: "bench400", World: w, Terrain: ter, GameData: gd,
		Meta:        make(map[phys.BodyID]entityMeta),
		DefaultCamX: 128, DefaultCamY: 128, DefaultZoom: 200,
	}

	// 100 wrecks placed deterministically across the map
	for i := 0; i < 100; i++ {
		px := 24.0 + float64(i%10)*22.5
		py := 24.0 + float64(i/10)*22.5
		uKey := "light_tank"
		kind := render.UnitWreckLight
		if i%5 == 0 {
			uKey = "medium_tank"
			kind = render.UnitWreckMedium
		}
		spawnUnit(s, uKey, kind, -1, vec.V2(px, py), float64(i)*0.7, true)
	}

	// 300 active tanks (150 per team) driving across terrain, hills, cliffs, and wrecks
	for side := 0; side < 2; side++ {
		for i := 0; i < 150; i++ {
			col := i / 15
			row := i % 15
			var px float64
			if side == 0 {
				px = 18.0 + float64(col)*5.5
			} else {
				px = 238.0 - float64(col)*5.5
			}
			py := 22.0 + float64(row)*14.5
			uKey := "light_tank"
			kind := render.UnitLightTank
			if i%10 == 0 {
				uKey = "heavy_tank"
				kind = render.UnitHeavyTank
			} else if i%3 == 0 {
				uKey = "medium_tank"
				kind = render.UnitMediumTank
			}
			ang := 0.0
			if side == 1 {
				ang = math.Pi
			}
			id := spawnUnit(s, uKey, kind, side, vec.V2(px, py), ang, false)
			w.SetDrive(id, bSpeed(gd, uKey), ang)
		}
	}

	s.onTick = func(sc *BenchScene) {
		if sc.Tick%30 == 0 {
			for _, b := range sc.World.Bodies() {
				if b.Spec.Static {
					continue
				}
				m := sc.Meta[b.ID]
				if m.team < 0 {
					continue
				}
				goal := vec.V2(128, 128)
				if sc.Tick > 600 {
					// Orbit around center to sustain continuous collisions and slope transitions
					ang := float64(b.ID)*0.2 + float64(sc.Tick)*0.01
					goal = vec.V2(128, 128).Add(vec.FromAngle(ang).Scale(55))
				}
				sc.World.SetDrive(b.ID, b.Spec.MaxSpeed, goal.Sub(b.Pos).Angle())
			}
		}
		if sc.Tick > 0 && sc.Tick%200 == 0 {
			bx := 96.0 + float64((sc.Tick/200)%3)*32.0
			sc.World.Explode(vec.V2(bx, 128), 0, 16.0, 200.0, 0.85, 80.0, uint64(sc.Tick))
		}
	}
	return s, nil
}

func bSpeed(gd *data.GameData, key string) float64 {
	return gd.Units.Units[key].Speed
}
