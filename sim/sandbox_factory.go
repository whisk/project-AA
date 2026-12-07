package sim

import (
	"strings"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/mapgen"
	"github.com/whisk/project-aa/sim/phys"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

const sandboxFactorySketch = `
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
  ............
  ............
  ............
  ............
  ............
  ............
  ............
  ............
markers
  hq 2,3
  factory 5,3
  flag 6,3
  hq 10,3
`

// buildFactoryRolloutScene sets up an Engine Core showcase scene ("-scene factory") where an HQ
// and a captured Factory continuously produce and roll out light, medium, and heavy tanks through
// their bay doors onto forward rally routes.
func buildFactoryRolloutScene(seed int64, gd *data.GameData, factory phys.Factory) (*World, SandboxCamHint, error) {
	sk, err := mapfmt.ParseSketch(strings.NewReader(sandboxFactorySketch))
	if err != nil {
		return nil, SandboxCamHint{}, err
	}
	cfg := mapgen.DefaultRefineConfig("sandbox_factory", seed)
	cfg.LevelHeight = gd.Physics.HeightLevelUnits
	cfg.WaterLevel = gd.Physics.WaterLevel
	cfg.GentleMaxSlope = gd.Physics.GentleMaxSlope
	cfg.MaxSlope = gd.Physics.MaxSlope
	pkg, _, err := mapgen.Refine(sk, cfg)
	if err != nil {
		return nil, SandboxCamHint{}, err
	}
	pkg.Meta.Obstacles = nil // keep apron clear of random scattered stones
	ter := terrain.New(pkg, gd)

	cp := *gd
	cp.Economy.StartStored = 1000.0
	cp.Economy.StorageCap = 1000.0
	cp.Economy.HomeSectorIncome = 80.0

	w := NewWorld(ter, &cp, WorldConfig{Seed: seed, PhysFactory: factory, DisableCombat: true})

	var hqID, facID uint32
	for _, id := range w.order {
		u := w.units[id]
		if u.Kind != EntityStructure {
			continue
		}
		if u.TypeKey == "hq" && u.Team == 0 {
			hqID = u.ID
		} else if u.TypeKey == "factory" {
			u.Team = 0
			if w.capture != nil {
				w.capture.SetOwner(u.SectorID, 0)
			}
			facID = u.ID
		}
	}

	if hqID != 0 {
		w.Enqueue(Command{Kind: CmdSetRally, Player: 0, UnitIDs: []uint32{hqID}, Target: vec.V2(44, 102)})
		w.Enqueue(Command{Kind: CmdToggleRepeat, Player: 0, UnitIDs: []uint32{hqID}})
		w.Enqueue(Command{Kind: CmdQueueUnit, Player: 0, UnitIDs: []uint32{hqID}, Arg: "light_tank"})
		w.Enqueue(Command{Kind: CmdQueueUnit, Player: 0, UnitIDs: []uint32{hqID}, Arg: "medium_tank"})
		if u := w.units[hqID]; u != nil {
			u.buildSpent = cp.Units.Units["light_tank"].Cost * 0.85
		}
	}
	if facID != 0 {
		w.Enqueue(Command{Kind: CmdSetRally, Player: 0, UnitIDs: []uint32{facID}, Target: vec.V2(92, 102)})
		w.Enqueue(Command{Kind: CmdToggleRepeat, Player: 0, UnitIDs: []uint32{facID}})
		w.Enqueue(Command{Kind: CmdQueueUnit, Player: 0, UnitIDs: []uint32{facID}, Arg: "medium_tank"})
		w.Enqueue(Command{Kind: CmdQueueUnit, Player: 0, UnitIDs: []uint32{facID}, Arg: "heavy_tank"})
		if u := w.units[facID]; u != nil {
			u.buildSpent = cp.Units.Units["medium_tank"].Cost * 0.94
		}
	}

	return w, SandboxCamHint{X: 66, Y: 68, Zoom: 68}, nil
}
