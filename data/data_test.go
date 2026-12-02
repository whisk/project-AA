package data

import "testing"

func TestLoadEmbedded(t *testing.T) {
	gd, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded failed: %v", err)
	}
	if gd.Physics.TickRate != 30 || gd.Physics.Substeps != 2 {
		t.Fatalf("unexpected tick/substeps: %+v", gd.Physics)
	}
	if _, ok := gd.Surfaces.ByName["water"]; !ok {
		t.Fatalf("missing water surface")
	}
	if _, ok := gd.Surfaces.ByName["rock"]; !ok {
		t.Fatalf("missing rock surface")
	}
	if _, ok := gd.Obstacles.Obstacles["rock"]; !ok {
		t.Fatalf("missing rock obstacle")
	}
	if len(gd.Units.Units) < 10 {
		t.Fatalf("expected 10 unit/building defs, got %d", len(gd.Units.Units))
	}
	if gd.Economy.MaxDefencesPerSector != 3 {
		t.Fatalf("unexpected max defences: %d", gd.Economy.MaxDefencesPerSector)
	}
}
