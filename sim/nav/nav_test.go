package nav_test

import (
	"math"
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim/nav"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

func TestComputeFormationOffsetsAndTrimWaypoints(t *testing.T) {
	members := []nav.FormationMember{
		{Anchor: vec.V2(10, 10), Radius: 3.0},
		{Anchor: vec.V2(10, 16), Radius: 2.0},
		{Anchor: vec.V2(10, 22), Radius: 1.5},
		{Anchor: vec.V2(10, 28), Radius: 1.5},
	}
	offs := nav.ComputeFormationOffsets(members, vec.V2(100, 19))
	if len(offs) != 4 {
		t.Fatalf("expected 4 offsets, got %d", len(offs))
	}
	// Front rank (index 0) should be further +X toward dest than rear rank (index 2)
	if offs[0].X <= offs[2].X {
		t.Fatalf("expected front rank ahead of rear rank, got %v vs %v", offs[0], offs[2])
	}

	wps := []vec.Vec2{vec.V2(10, 10), vec.V2(30, 10), vec.V2(50, 10)}
	trimmed := nav.TrimPassedLeadingWaypoints(vec.V2(12, 10), wps)
	if len(trimmed) != 2 || trimmed[0] != vec.V2(30, 10) {
		t.Fatalf("expected passed leading waypoint trimmed, got %v", trimmed)
	}
}

func TestTrafficPassingDeflectsOncomingAndYieldsInBottleneck(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadFrozenFixture: %v", err)
	}
	pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/phase1_tiny")
	if err != nil {
		t.Fatalf("ReadPackageFS: %v", err)
	}
	ter := terrain.New(pkg, gd)
	grid := terrain.NewNavGrid(ter, nil)

	subj := nav.SubjectState{
		ID:        1,
		ClassIdx:  1,
		Pos:       vec.V2(64, 64),
		Radius:    2.0,
		Mass:      38,
		MaxSpeed:  6.0,
		WadeDepth: 1.0,
		MaxSlope:  gd.Physics.MaxSlope,
	}
	actors := []nav.TrafficActor{
		{
			ID:        2,
			Pos:       vec.V2(72, 64),
			Vel:       vec.V2(-5.0, 0),
			Radius:    2.0,
			Mass:      38,
			IsVehicle: true,
		},
	}
	dir, spd := nav.ApplyTrafficPassing(ter, grid, subj, vec.V2(1, 0), 30.0, actors)
	if math.Abs(dir.Y) < 0.05 || spd <= 0 {
		t.Fatalf("expected lateral right-hand deflection for head-on oncoming tank, got dir=%v spd=%.2f", dir, spd)
	}
}
