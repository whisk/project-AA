package sim

import (
	"math"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim/phys"
	"github.com/whisk/project-aa/vec"
)

const sandboxObstacleFieldSketch = `
size 256x192
cell 16
biome temperate
heights
  1111111111111111
  1111111111111111
  1111111111111111
  1111111111111111
  1111111111111111
  1111111111111111
  1111111111111111
  1111111111111111
  1111111111111111
  1111111111111111
  1111111111111111
  1111111111111111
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
markers
  hq 0,0
`

const sandboxArtilleryFieldSketch = `
size 320x256
cell 16
biome temperate
heights
  11111111111111111111
  11111111111111111111
  11111111111111111111
  11111111111111111111
  11111111111111111111
  11111111111111111111
  11111111111111111111
  11111111111111111111
  11111111111111111111
  11111111111111111111
  11111111111111111111
  11111111111111111111
  11111111111111111111
  11111111111111111111
  11111111111111111111
  11111111111111111111
features
  ....................
  ....................
  ....................
  ....................
  ....................
  ....................
  ....................
  ....................
  ....................
  ....................
  ....................
  ....................
  ....................
  ....................
  ....................
  ....................
markers
  hq 0,0
`

// buildTreesScene creates a 256x192 proving ground showcasing dense forests:
//   - North lane: an L-class Assault tank drives through a dense tree band, crushing trees
//     and opening a passable lane for a trailing S-class Light tank.
//   - South lane: direct-fire battle tank fires at a tree trunk (blocked by trunks),
//     while an Artillery SPG lobs high-arc shells cleanly over the forest canopy.
func buildTreesScene(seed int64, gd *data.GameData, factory phys.Factory) (*World, SandboxCamHint, error) {
	ter, err := buildSandboxTerrain(sandboxObstacleFieldSketch, "sandbox_trees", seed, gd)
	if err != nil {
		return nil, SandboxCamHint{}, err
	}
	w := NewWorld(ter, gd, WorldConfig{Seed: seed, PhysFactory: factory})

	// Dense forest belt across x = 112..144, y = 26..166 (impassable to S/M, crushable by L/XL)
	for x := 112.0; x <= 144.0; x += 5.5 {
		for y := 26.0; y <= 166.0; y += 5.5 {
			jx := math.Sin(x*0.37+y*0.19) * 1.1
			jy := math.Cos(x*0.23-y*0.41) * 1.1
			w.SpawnTree(vec.V2(x+jx, y+jy), 0.72, 10.5+math.Mod(x+y, 3.0))
		}
	}

	// North lane: Assault tank (L) crushes a lane through the forest; Light tank (S) follows once lane opens
	assault := w.SpawnUnit("heavy_tank", 0, vec.V2(86, 62), 0, false)
	light := w.SpawnUnit("light_tank", 0, vec.V2(72, 62), 0, false)
	w.Enqueue(Command{
		Tick:    0,
		Player:  0,
		Kind:    CmdMove,
		UnitIDs: []uint32{assault},
		Target:  vec.V2(174, 62),
	})
	w.Enqueue(Command{
		Tick:    0,
		Player:  0,
		Kind:    CmdMove,
		UnitIDs: []uint32{light},
		Target:  vec.V2(174, 62),
	})

	// South lane: Battle tank + Artillery vs Red tanks behind forest cover
	w.SpawnUnit("medium_tank", 0, vec.V2(96, 132), 0, false)
	w.SpawnUnit("artillery", 0, vec.V2(56, 140), 0, false)
	w.SpawnUnit("medium_tank", 1, vec.V2(166, 132), math.Pi, false)
	w.SpawnUnit("light_tank", 1, vec.V2(176, 142), math.Pi, false)

	return w, SandboxCamHint{X: 128, Y: 96, Zoom: 105}, nil
}

// buildRuinsScene creates a 256x192 proving ground showcasing destructible ruins and concrete walls
// collapsing into rubble surface patches, clearing solid occluders, and opening paths.
func buildRuinsScene(seed int64, gd *data.GameData, factory phys.Factory) (*World, SandboxCamHint, error) {
	ter, err := buildSandboxTerrain(sandboxObstacleFieldSketch, "sandbox_ruins", seed, gd)
	if err != nil {
		return nil, SandboxCamHint{}, err
	}
	w := NewWorld(ter, gd, WorldConfig{Seed: seed, PhysFactory: factory})

	// Central ruined village & defensive walls
	w.SpawnStaticObstacle("ruin", vec.V2(124, 72), 0.0, 6.5, 5.0, 7.5)
	w.SpawnStaticObstacle("ruin", vec.V2(126, 98), 0.15, 6.0, 5.5, 7.0)
	w.SpawnStaticObstacle("ruin", vec.V2(124, 124), -0.1, 6.5, 4.8, 7.2)
	w.SpawnStaticObstacle("wall", vec.V2(106, 84), math.Pi*0.5, 5.5, 0.85, 4.5)
	w.SpawnStaticObstacle("wall", vec.V2(106, 112), math.Pi*0.5, 5.5, 0.85, 4.5)

	// Blue siege force bombarding the central ruins
	a1 := w.SpawnUnit("artillery", 0, vec.V2(42, 86), 0, false)
	a2 := w.SpawnUnit("heavy_tank", 0, vec.V2(78, 98), 0, false)
	w.Enqueue(Command{
		Tick:    0,
		Player:  0,
		Kind:    CmdAttackGround,
		UnitIDs: []uint32{a1, a2},
		Target:  vec.V2(126, 98),
	})

	// Red defenders behind ruins
	w.SpawnUnit("medium_tank", 1, vec.V2(160, 86), math.Pi, false)
	w.SpawnUnit("medium_tank", 1, vec.V2(160, 112), math.Pi, false)

	return w, SandboxCamHint{X: 120, Y: 98, Zoom: 100}, nil
}

// buildTrapsScene creates a 256x192 proving ground showcasing tank traps (block all classes,
// shells pass over) and low fences (block S/M, crushed by L/XL, shells pass over).
func buildTrapsScene(seed int64, gd *data.GameData, factory phys.Factory) (*World, SandboxCamHint, error) {
	ter, err := buildSandboxTerrain(sandboxObstacleFieldSketch, "sandbox_traps", seed, gd)
	if err != nil {
		return nil, SandboxCamHint{}, err
	}
	w := NewWorld(ter, gd, WorldConfig{Seed: seed, PhysFactory: factory})

	// North lane: low perimeter fences (Assault tank L crushes right through; shells pass over)
	for y := 48.0; y <= 84.0; y += 9.0 {
		w.SpawnStaticObstacle("fence", vec.V2(126, y), math.Pi*0.5, 4.2, 0.55, 1.2)
	}
	assault := w.SpawnUnit("heavy_tank", 0, vec.V2(92, 66), 0, false)
	w.Enqueue(Command{
		Tick:    0,
		Player:  0,
		Kind:    CmdMove,
		UnitIDs: []uint32{assault},
		Target:  vec.V2(162, 66),
	})

	// South lane: dense line of tank traps (blocks all vehicles, but shells fly straight over!)
	for y := 104.0; y <= 156.0; y += 3.6 {
		w.SpawnStaticObstacle("tank_trap", vec.V2(126, y), 0.35, 1.25, 1.25, 1.4)
	}
	w.SpawnUnit("medium_tank", 0, vec.V2(94, 130), 0, false)
	w.SpawnUnit("medium_tank", 1, vec.V2(158, 130), math.Pi, false)

	return w, SandboxCamHint{X: 126, Y: 98, Zoom: 95}, nil
}

// buildArtilleryScene showcases the 3 new artillery/missile units: Long-Range Artillery,
// wheeled 4-rocket Missile Launcher (3s setup delay + 4-rocket salvo), and static Howitzer turret.
func buildArtilleryScene(seed int64, gd *data.GameData, factory phys.Factory) (*World, SandboxCamHint, error) {
	ter, err := buildSandboxTerrain(sandboxArtilleryFieldSketch, "sandbox_artillery", seed, gd)
	if err != nil {
		return nil, SandboxCamHint{}, err
	}
	w := NewWorld(ter, gd, WorldConfig{Seed: seed, PhysFactory: factory})

	// Blue battery on west side
	w.SpawnUnit("long_range_artillery", 0, vec.V2(48, 86), 0, false)
	w.SpawnUnit("missile_launcher", 0, vec.V2(48, 128), 0, false)
	if _, ok := gd.Units.Units["howitzer_turret"]; ok {
		w.SpawnUnit("howitzer_turret", 0, vec.V2(56, 168), 0, false)
	}
	// Forward spotter buggy
	w.SpawnUnit("scout_buggy", 0, vec.V2(150, 128), 0, false)

	// Red armored column on east side (~180-210u away, well within LRA/MLRS/Howitzer arcs)
	for i := 0; i < 4; i++ {
		w.SpawnUnit("medium_tank", 1, vec.V2(236+float64(i%2)*14, 96+float64(i)*22), math.Pi, false)
	}
	w.SpawnUnit("heavy_tank", 1, vec.V2(224, 128), math.Pi, false)

	return w, SandboxCamHint{X: 145, Y: 128, Zoom: 140}, nil
}
