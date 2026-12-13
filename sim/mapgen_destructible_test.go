package sim

import (
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapgen"
	"github.com/whisk/project-aa/sim/terrain"
)

func TestAbandonedEarthMapDestructiblePropsAndWrecks(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	p := mapgen.DefaultGenerateParams("medium", "abandoned_earth", 42)
	p.CityAmount = 0.75
	p.WreckAmount = 0.80
	p.TreeAmount = 0.55
	p.MountainAmount = 0.50
	p.CandidateBudget = 2

	cfg := mapgen.DefaultRefineConfig(p.Name, p.Seed)
	cfg.WaterLevel = gd.Physics.WaterLevel
	cfg.GentleMaxSlope = gd.Physics.GentleMaxSlope
	cfg.MaxSlope = gd.Physics.MaxSlope

	pkg, issues, err := mapgen.GenerateMap(p, cfg)
	if err != nil {
		t.Fatalf("GenerateMap: %v", err)
	}
	for _, iss := range issues {
		if iss.Severity == "error" {
			t.Fatalf("validation error: %s", iss)
		}
	}

	ter := terrain.New(pkg, gd)
	w := NewWorld(ter, gd, WorldConfig{Seed: 42})
	defer w.Destroy()
	w.SpawnStarterSquads()

	// Collect one sample entity from each destructible map prop category.
	samples := make(map[string]uint32)
	for _, id := range w.order {
		u := w.units[id]
		if u == nil {
			continue
		}
		if u.Kind == EntityWreck && u.PartKind == PartWreckHull {
			if _, ok := samples["battle_wreck"]; !ok {
				samples["battle_wreck"] = id
			}
			continue
		}
		if u.Kind == EntityObstacle {
			if _, ok := samples[u.TypeKey]; !ok {
				samples[u.TypeKey] = id
			}
		}
	}

	for _, required := range []string{"building", "ruin", "foundation", "bush", "tree", "battle_wreck"} {
		if _, ok := samples[required]; !ok {
			t.Fatalf("expected generated Abandoned Earth map to spawn %q, found keys=%v", required, samples)
		}
	}

	// Verify pre-placed BattleWrecks spawn with Rusty=true (decades-old oxidized hull palette).
	if bw := w.units[samples["battle_wreck"]]; bw == nil || !bw.Rusty {
		t.Fatalf("expected pre-placed BattleWreck to have Rusty=true, got %+v", bw)
	}

	// Verify 3-stage live building destruction: building -> ruin -> foundation -> cleared (preserving ShapeVariant).
	if bID, ok := samples["building"]; ok {
		origB := w.units[bID]
		origPos := origB.Pos
		origVar := origB.ShapeVariant
		w.Explode(origPos, 6.0, 120.0, 0.25, origB.MaxHP*3.0+500.0)
		w.Step()
		var ruinStage *Unit
		for _, id := range w.order {
			u := w.units[id]
			if u != nil && u.Kind == EntityObstacle && u.PartKind == PartRuin && u.Pos.Dist(origPos) < 1.0 {
				ruinStage = u
				break
			}
		}
		if ruinStage == nil {
			t.Fatalf("expected destroyed PartBuilding at %v to downgrade in-place into PartRuin", origPos)
		}
		if ruinStage.ShapeVariant != origVar {
			t.Errorf("building -> ruin changed ShapeVariant from %d to %d", origVar, ruinStage.ShapeVariant)
		}
		w.Explode(origPos, 6.0, 120.0, 0.25, ruinStage.MaxHP*3.0+500.0)
		w.Step()
		var foundStage *Unit
		for _, id := range w.order {
			u := w.units[id]
			if u != nil && u.Kind == EntityObstacle && u.PartKind == PartFoundation && u.Pos.Dist(origPos) < 1.0 {
				foundStage = u
				break
			}
		}
		if foundStage == nil {
			t.Fatalf("expected destroyed PartRuin at %v to downgrade in-place into PartFoundation", origPos)
		}
		if foundStage.ShapeVariant != origVar {
			t.Errorf("ruin -> foundation changed ShapeVariant from %d to %d", origVar, foundStage.ShapeVariant)
		}
		w.Explode(origPos, 6.0, 120.0, 0.25, foundStage.MaxHP*3.0+500.0)
		w.Step()
		for _, id := range w.order {
			u := w.units[id]
			if u != nil && u.Kind == EntityObstacle && u.PartKind == PartFoundation && u.Pos.Dist(origPos) < 1.0 {
				t.Fatalf("expected destroyed PartFoundation at %v to clear into rubble", origPos)
			}
		}
	}

	// Verify a moving wheeled S vehicle crushes a bush freely without stopping.
	if bushID, ok := samples["bush"]; ok {
		if bush := w.units[bushID]; bush != nil {
			buggyID := w.SpawnUnit("scout_buggy", 0, bush.Pos, 0, false)
			if buggyID != 0 {
				w.units[buggyID].Vel = w.units[buggyID].Pos.Sub(w.units[buggyID].Pos)
				w.units[buggyID].Vel.X = 6.0
				w.stepObstacleCrushing()
				if w.units[bushID] != nil {
					t.Errorf("expected moving wheeled scout_buggy (S) to crush bush (id=%d), but bush survived", bushID)
				}
			}
		}
	}

	// Verify destroying a fuel_tank triggers a real secondary explosive blast!
	if ftID, ok := samples["fuel_tank"]; ok {
		if ft := w.units[ftID]; ft != nil {
			ftPos := ft.Pos
			w.Explode(ftPos, 4.0, 60.0, 0.20, ft.MaxHP*2.0+50.0)
			w.Step()
			if w.units[ftID] != nil {
				t.Errorf("expected fuel_tank (id=%d) to be destroyed by lethal blast", ftID)
			}
			blasts := w.RecentBlasts()
			if len(blasts) < 2 {
				t.Errorf("expected destroyed fuel_tank to trigger a secondary explosion blast (>=2 blasts), got %d", len(blasts))
			}
		}
	}

	// Verify remaining prop categories start alive and are destructible by lethal blast.
	for _, cat := range []string{"ruin", "foundation", "tree", "battle_wreck"} {
		id := samples[cat]
		u := w.units[id]
		if u == nil || u.HP <= 0 || u.Kind == EntityScrap {
			continue
		}
		w.Explode(u.Pos, 9.0, 250.0, 0.35, u.MaxHP*4.0+500.0)
	}
	w.Step()
	w.Step()

	for _, cat := range []string{"foundation", "tree", "battle_wreck"} {
		id := samples[cat]
		if alive := w.units[id]; alive != nil && alive.Kind != EntityScrap && alive.HP > 0 {
			t.Errorf("prop category %q (id=%d) survived lethal blast with kind=%d HP=%.1f/%.1f (must be destructible!)",
				cat, id, alive.Kind, alive.HP, alive.MaxHP)
		}
	}
}
