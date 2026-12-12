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

	for _, required := range []string{"building", "ruin", "tree", "battle_wreck"} {
		if _, ok := samples[required]; !ok {
			t.Fatalf("expected generated Abandoned Earth map to spawn %q, found keys=%v", required, samples)
		}
	}

	// Verify every discovered prop category starts alive with positive HP before blasting.
	for cat, id := range samples {
		u := w.units[id]
		if u == nil || u.HP <= 0 {
			t.Fatalf("sample %s (id=%d) did not start with positive HP", cat, id)
		}
	}

	// Blast every discovered prop category (skipping ones already killed by a nearby blast).
	for _, id := range samples {
		u := w.units[id]
		if u == nil || u.HP <= 0 || u.Kind == EntityScrap {
			continue
		}
		w.Explode(u.Pos, 9.0, 250.0, 0.35, u.MaxHP*4.0+500.0)
	}
	w.Step()
	w.Step()

	for cat, id := range samples {
		if alive := w.units[id]; alive != nil && alive.Kind != EntityScrap && alive.HP > 0 {
			t.Errorf("prop category %q (id=%d) survived lethal blast with kind=%d HP=%.1f/%.1f (must be destructible!)",
				cat, id, alive.Kind, alive.HP, alive.MaxHP)
		}
	}
}
