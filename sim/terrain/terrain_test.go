package terrain

import (
	"math"
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

func TestTerrainLoadAndCliffs(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/phase1_main")
	if err != nil {
		t.Fatalf("ReadPackageFS phase1_main: %v", err)
	}
	ter := New(pkg, gd)
	if ter.Width != 256 || ter.Height != 256 {
		t.Fatalf("unexpected terrain size %dx%d", ter.Width, ter.Height)
	}

	// Verify cliff polylines exist and include non-axis-aligned angles (no staircase borders).
	if len(ter.CliffSegments) == 0 {
		t.Fatalf("expected traced cliff segments on phase1_main")
	}
	nonAxis := 0
	for _, seg := range ter.CliffSegments {
		if math.Abs(seg.DownhillNormal.Len()-1.0) > 1e-6 {
			t.Fatalf("cliff normal not unit length: %v", seg.DownhillNormal)
		}
		dir := seg.B.Sub(seg.A)
		ang := math.Mod(math.Abs(dir.Angle()), math.Pi/2)
		if ang > 0.12 && ang < (math.Pi/2-0.12) {
			nonAxis++
		}
	}
	if float64(nonAxis)/float64(len(ter.CliffSegments)) < 0.25 {
		t.Fatalf("cliff polylines too axis-aligned: %d/%d", nonAxis, len(ter.CliffSegments))
	}

	// Verify downward raycast hits terrain at the expected height.
	hit, ok := ter.Raycast(vec.V3(128, 128, 100), vec.V3(0, 0, -1), 200)
	if !ok {
		t.Fatalf("expected downward raycast to hit terrain")
	}
	wantZ := ter.HeightAt(128, 128)
	if math.Abs(hit.Z-wantZ) > 0.05 {
		t.Fatalf("raycast hit Z=%.3f, want %.3f", hit.Z, wantZ)
	}
}

func TestTerrainTinyMap(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/phase1_tiny")
	if err != nil {
		t.Fatalf("ReadPackageFS phase1_tiny: %v", err)
	}
	ter := New(pkg, gd)
	if ter.Width != 128 || ter.Height != 128 {
		t.Fatalf("unexpected tiny map size %dx%d", ter.Width, ter.Height)
	}
}
