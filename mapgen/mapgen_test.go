package mapgen

import (
	"math"
	"strings"
	"testing"

	"github.com/whisk/project-aa/mapfmt"
)

func TestRefinerDeterminismAndCliffs(t *testing.T) {
	// Two adjacent height levels (0 on left, 2 on right) with no ramp -> cliff along entire border.
	src := `
size 128x128
cell 16
biome temperate
heights
  00002222
  00002222
  00002222
  00002222
  00002222
  00002222
  00002222
  00002222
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
  hq 1,4
  flag 6,4
`
	sk, err := mapfmt.ParseSketch(strings.NewReader(src))
	if err != nil {
		t.Fatalf("ParseSketch: %v", err)
	}
	cfg := DefaultRefineConfig("cliff-test", 42)
	pkg1, issues1, err := Refine(sk, cfg)
	if err != nil {
		t.Fatalf("Refine 1: %v", err)
	}
	pkg2, _, err := Refine(sk, cfg)
	if err != nil {
		t.Fatalf("Refine 2: %v", err)
	}

	// 1. Identical sketch and seed always give identical heightmap hash.
	if pkg1.HeightmapHash() != pkg2.HeightmapHash() {
		t.Fatalf("heightmap hash mismatch: %s vs %s", pkg1.HeightmapHash(), pkg2.HeightmapHash())
	}

	// 2. Without a ramp, the flag on the upper plateau must be reported unreachable with sketch-cell coords.
	foundUnreachable := false
	for _, iss := range issues1 {
		if iss.SketchCell == [2]int{6, 4} && strings.Contains(iss.Message, "unreachable") {
			foundUnreachable = true
			break
		}
	}
	if !foundUnreachable {
		t.Fatalf("expected unreachable flag at (6,4), got issues: %v", issues1)
	}

	// 3. Cliff borders aren't axis-aligned staircases: check cliff-pixel gradient angles for non-grid angles.
	nonAxisAngles := 0
	totalCliff := 0
	w, h := pkg1.Meta.Width, pkg1.Meta.Height
	for y := 8; y < h-8; y++ {
		for x := 8; x < w-8; x++ {
			gx := float64(pkg1.Heights[y*w+x+1]-pkg1.Heights[y*w+x-1]) * 0.5
			gy := float64(pkg1.Heights[(y+1)*w+x]-pkg1.Heights[(y-1)*w+x]) * 0.5
			slope := math.Hypot(gx, gy)
			if slope > cfg.MaxSlope {
				totalCliff++
				// Angle relative to nearest 45/90 deg axis
				ang := math.Mod(math.Abs(math.Atan2(gy, gx)), math.Pi/2)
				if ang > 0.12 && ang < (math.Pi/2-0.12) {
					nonAxisAngles++
				}
			}
		}
	}
	if totalCliff == 0 {
		t.Fatalf("expected cliff pixels along border, found 0")
	}
	if float64(nonAxisAngles)/float64(totalCliff) < 0.25 {
		t.Fatalf("cliff border looks too axis-aligned: %d/%d non-axis cliff pixels", nonAxisAngles, totalCliff)
	}
}

func TestRefinerRampAndWater(t *testing.T) {
	// Adjacent levels with a ramp and a water basin.
	src := `
size 128x128
cell 16
biome temperate
heights
  00001111
  00001111
  00001111
  00001111
  00001111
  00001111
  00001111
  00001111
features
  ........
  ....~...
  ........
  .../....
  .../....
  ........
  ........
  ........
markers
  hq 1,4
  hq 6,4
  flag 6,2
`
	sk, err := mapfmt.ParseSketch(strings.NewReader(src))
	if err != nil {
		t.Fatalf("ParseSketch: %v", err)
	}
	cfg := DefaultRefineConfig("ramp-water-test", 7)
	pkg, issues, err := Refine(sk, cfg)
	if err != nil {
		t.Fatalf("Refine: %v", err)
	}
	for _, iss := range issues {
		if iss.Severity == "error" {
			t.Fatalf("unexpected validation error on ramp map: %s", iss)
		}
	}

	// Verify water cell (4,1) is strictly below waterLevel and below surrounding ground.
	w := pkg.Meta.Width
	wx, wy := 4*16+8, 1*16+8
	waterH := float64(pkg.Heights[wy*w+wx])
	if waterH >= cfg.WaterLevel {
		t.Fatalf("water cell height %.2f not below waterLevel %.2f", waterH, cfg.WaterLevel)
	}
	landH := float64(pkg.Heights[(1*16+8)*w+(2*16+8)])
	if waterH >= landH {
		t.Fatalf("water height %.2f not below surrounding land %.2f", waterH, landH)
	}
}
