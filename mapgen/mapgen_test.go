package mapgen

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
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

func TestPhase1MapsRemainValid(t *testing.T) {
	sketches := []string{"phase1_tiny.txt", "phase1_main.txt", "phase1_huge.txt"}
	for _, name := range sketches {
		p := filepath.Join("..", "data", "files", "maps", "sketches", name)
		f, err := os.Open(p)
		if err != nil {
			t.Fatalf("open %s: %v", p, err)
		}
		sk, err := mapfmt.ParseSketch(f)
		f.Close()
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		cfg := DefaultRefineConfig(strings.TrimSuffix(name, ".txt"), 1)
		_, issues, err := Refine(sk, cfg)
		if err != nil {
			t.Fatalf("refine %s: %v", name, err)
		}
		for _, iss := range issues {
			if iss.Severity == "error" {
				t.Errorf("%s validation error: %s", name, iss)
			}
		}
	}
}

func TestRefinerPhase2Features(t *testing.T) {
	src := `
size 512x512
cell 32
biome temperate
symmetry mirror-x
heights
  22222211
  22222211
  22211111
  22211111
  22211111
  22211111
  22211100
  22211100
  22111100
  22111100
  22111111
  22111111
  22111111
  22111111
  22111111
  22111111
features
  .ff..uu.
  .ff..uu.
  .....=..
  .....=..
  ..====..
  ..=..=.w
  ..=..=.w
  ..=....~
  ..=..t.~
  ..=..t..
  ..====..
  .m...=..
  .s...=.b
  .n...=..
  .ff..r..
  .ff.....
markers
  hq 1,7
  flag 6,3
  factory 5,3
  flag 6,12
  vehicle light_tank 4,7
  vehicle artillery 6,14
`
	sk, err := mapfmt.ParseSketch(strings.NewReader(src))
	if err != nil {
		t.Fatalf("ParseSketch: %v", err)
	}
	cfg := DefaultRefineConfig("phase2-features", 99)
	pkg, issues, err := Refine(sk, cfg)
	if err != nil {
		t.Fatalf("Refine: %v", err)
	}
	pkg2, _, err := Refine(sk, cfg)
	if err != nil {
		t.Fatalf("Refine 2: %v", err)
	}
	if pkg.HeightmapHash() != pkg2.HeightmapHash() {
		t.Fatalf("non-deterministic refiner hash")
	}

	for _, iss := range issues {
		if iss.Severity == "error" {
			t.Fatalf("validation error: %s", iss)
		}
	}

	// Check surfaces: road, mud, sand, snow, water all present.
	surfCounts := make(map[uint8]int)
	for _, sf := range pkg.Surfaces {
		surfCounts[sf]++
	}
	for _, req := range []struct {
		id   uint8
		name string
	}{
		{SurfRoad, "road"},
		{SurfMud, "mud"},
		{SurfSand, "sand"},
		{SurfSnow, "snow"},
		{SurfWater, "water"},
	} {
		if surfCounts[req.id] == 0 {
			t.Errorf("expected surface %s (id=%d) to be painted, got 0 cells", req.name, req.id)
		}
	}

	// Check trees in bounds.
	if len(pkg.Meta.Trees) == 0 {
		t.Errorf("expected forest trees, got 0")
	}
	for _, tr := range pkg.Meta.Trees {
		if tr.TrunkRadius < 0.45 || tr.TrunkRadius > 0.90 {
			t.Errorf("tree trunkRadius %.2f out of [0.45..0.90]", tr.TrunkRadius)
		}
		if tr.CanopyHeight < 7.0 || tr.CanopyHeight > 13.5 {
			t.Errorf("tree canopyHeight %.2f out of [7.0..13.5]", tr.CanopyHeight)
		}
	}

	// Check obstacles by type.
	obsCounts := make(map[string]int)
	for _, o := range pkg.Meta.Obstacles {
		obsCounts[o.Type]++
	}
	for _, typ := range []string{"rock", "boulder", "ruin", "tank_trap"} {
		if obsCounts[typ] == 0 {
			t.Errorf("expected obstacle type %q, got 0 (counts=%v)", typ, obsCounts)
		}
	}
	if obsCounts["wall"]+obsCounts["fence"] == 0 {
		t.Errorf("expected wall/fence obstacles, got 0 (counts=%v)", obsCounts)
	}

	// Check mirrored abandoned vehicles: 2 authored -> 4 expanded.
	if len(pkg.Meta.AbandonedVehicles) != 4 {
		t.Errorf("expected 4 mirrored abandoned vehicles, got %d", len(pkg.Meta.AbandonedVehicles))
	}
}

func TestGeneratorPresetsAndDeterminism(t *testing.T) {
	presets := []string{"small", "medium", "large", "huge"}
	seedsPerPreset := 4
	if testing.Short() {
		seedsPerPreset = 2
	}

	for _, preset := range presets {
		preset := preset
		t.Run(preset, func(t *testing.T) {
			var maxElapsed time.Duration
			for seed := int64(1); seed <= int64(seedsPerPreset); seed++ {
				params := DefaultGenerateParams(preset, "abandoned_earth", seed)
				if seed > 1 {
					// Seed 1 exercises the full parallel tournament; subsequent seeds use fast budget in unit tests.
					params.CandidateBudget = 2
				}
				cfg := DefaultRefineConfig(params.Name, seed)

				start := time.Now()
				pkg, issues, err := GenerateMap(params, cfg)
				elapsed := time.Since(start)
				if elapsed > maxElapsed {
					maxElapsed = elapsed
				}
				if err != nil {
					t.Fatalf("preset=%s seed=%d: GenerateMap error: %v", preset, seed, err)
				}
				if elapsed > 15*time.Second {
					t.Errorf("preset=%s seed=%d took %v (> 15s M1 Pro budget)", preset, seed, elapsed)
				}
				for _, iss := range issues {
					if iss.Severity == "error" {
						t.Fatalf("preset=%s seed=%d validation error: %s", preset, seed, iss)
					}
				}
				if len(pkg.Meta.HQs) != 2 {
					t.Fatalf("preset=%s seed=%d: expected 2 HQs, got %d", preset, seed, len(pkg.Meta.HQs))
				}
				// Verify exactly 2 flagless HQ home zones and all remaining zones have flags.
				homeCount, flagCount := 0, 0
				for _, sec := range pkg.Meta.Sectors {
					if sec.HomePlayer >= 0 {
						homeCount++
						if sec.HasFlag {
							t.Errorf("preset=%s seed=%d: home sector %d must be flagless", preset, seed, sec.ID)
						}
					} else if sec.HasFlag {
						flagCount++
					} else {
						t.Errorf("preset=%s seed=%d: neutral sector %d missing flag", preset, seed, sec.ID)
					}
				}
				if homeCount != 2 || flagCount != len(pkg.Meta.Sectors)-2 {
					t.Fatalf("preset=%s seed=%d: unexpected home/flag counts (%d/%d of %d)", preset, seed, homeCount, flagCount, len(pkg.Meta.Sectors))
				}

				// Bit-exact parallel determinism check on seed 1.
				if seed == 1 {
					pkg2, _, err := GenerateMap(params, cfg)
					if err != nil {
						t.Fatalf("repeat GenerateMap error: %v", err)
					}
					if pkg.HeightmapHash() != pkg2.HeightmapHash() {
						t.Fatalf("preset=%s seed=%d non-deterministic hash: %s vs %s",
							preset, seed, pkg.HeightmapHash(), pkg2.HeightmapHash())
					}
				}
			}
			t.Logf("preset=%s: %d/%d seeds passed (max=%.2fs)", preset, seedsPerPreset, seedsPerPreset, maxElapsed.Seconds())
		})
	}
}

func TestImportHeightmap(t *testing.T) {
	// 1. Synthetic stepped pyramid -> quantized levels + sharp cliffs (no ramps).
	t.Run("stepped_pyramid", func(t *testing.T) {
		const size = 256
		img := image.NewGray16(image.Rect(0, 0, size, size))
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				dx := math.Abs(float64(x) + 0.5 - float64(size)/2)
				dy := math.Abs(float64(y) + 0.5 - float64(size)/2)
				d := math.Max(dx, dy)
				var v float64
				switch {
				case d < 32:
					v = 0.85
				case d < 64:
					v = 0.62
				case d < 96:
					v = 0.40
				default:
					v = 0.20
				}
				img.SetGray16(x, y, color.Gray16{Y: uint16(v * 65535)})
			}
		}
		sk, pkg, err := ImportHeightmap(img, ImportOptions{
			Mode:           ImportToSketch,
			Name:           "pyramid",
			CellSize:       16,
			Levels:         6,
			WaterThreshold: 0.12,
			Source:         "synthetic",
			License:        "CC0",
		})
		if err != nil {
			t.Fatalf("ImportHeightmap: %v", err)
		}
		distinctLevels := make(map[uint8]bool)
		rampCount := 0
		for i, h := range sk.Heights {
			distinctLevels[h] = true
			if sk.Features[i] == '/' {
				rampCount++
			}
		}
		if len(distinctLevels) < 3 {
			t.Fatalf("expected >= 3 quantized pyramid levels, got %d (%v)", len(distinctLevels), distinctLevels)
		}
		if rampCount != 0 {
			t.Fatalf("expected 0 ramps on sharp stepped pyramid, got %d", rampCount)
		}
		if pkg.Meta.Source != "synthetic" || pkg.Meta.License != "CC0" {
			t.Errorf("expected source/license preserved, got %q / %q", pkg.Meta.Source, pkg.Meta.License)
		}
	})

	// 2. Synthetic smooth cone -> quantized levels + ramps '/'.
	t.Run("smooth_cone", func(t *testing.T) {
		const size = 256
		img := image.NewGray16(image.Rect(0, 0, size, size))
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				d := math.Hypot(float64(x)+0.5-128, float64(y)+0.5-128)
				v := clampFloat(0.92-0.74*(d/128.0), 0.18, 0.92)
				img.SetGray16(x, y, color.Gray16{Y: uint16(v * 65535)})
			}
		}
		sk, _, err := ImportHeightmap(img, ImportOptions{
			Mode:           ImportToSketch,
			Name:           "cone",
			CellSize:       16,
			Levels:         6,
			WaterThreshold: 0.12,
		})
		if err != nil {
			t.Fatalf("ImportHeightmap: %v", err)
		}
		rampCount := 0
		for _, f := range sk.Features {
			if f == '/' {
				rampCount++
			}
		}
		if rampCount < 8 {
			t.Fatalf("expected smooth cone to produce ramps '/', got only %d", rampCount)
		}
	})

	// 3. Synthetic water basin -> cells below WaterThreshold become water '~'.
	t.Run("water_basin", func(t *testing.T) {
		const size = 256
		img := image.NewGray16(image.Rect(0, 0, size, size))
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				d := math.Hypot(float64(x)+0.5-128, float64(y)+0.5-128)
				v := 0.45
				if d < 48 {
					v = 0.04
				}
				img.SetGray16(x, y, color.Gray16{Y: uint16(v * 65535)})
			}
		}
		sk, _, err := ImportHeightmap(img, ImportOptions{
			Mode:           ImportToSketch,
			Name:           "basin",
			CellSize:       16,
			Levels:         6,
			WaterThreshold: 0.12,
		})
		if err != nil {
			t.Fatalf("ImportHeightmap: %v", err)
		}
		if sk.FeatureAt(8, 8) != '~' {
			t.Fatalf("expected center basin cell (8,8) to be water '~', got %q", sk.FeatureAt(8, 8))
		}
		if sk.FeatureAt(1, 1) == '~' {
			t.Fatalf("expected outer rim cell (1,1) to be dry land, got water")
		}
	})

	// 4. --to base preserves exact original full-resolution grayscale heights.
	t.Run("to_base_preserves_heights", func(t *testing.T) {
		const size = 256
		const maxH = 64.0
		img := image.NewGray16(image.Rect(0, 0, size, size))
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				v := 0.25 + 0.50*math.Sin(float64(x)*0.05)*math.Cos(float64(y)*0.05)*0.5 + 0.25*float64(x)/float64(size)
				v = clampFloat(v, 0, 1)
				img.SetGray16(x, y, color.Gray16{Y: uint16(math.Round(v * 65535))})
			}
		}
		_, pkg, err := ImportHeightmap(img, ImportOptions{
			Mode:           ImportToBase,
			Name:           "base-test",
			CellSize:       16,
			WaterThreshold: 0.12,
			MaxHeight:      maxH,
			Source:         "test-heightmap",
			License:        "MIT",
		})
		if err != nil {
			t.Fatalf("ImportHeightmap --to base: %v", err)
		}
		if len(pkg.Heights) != size*size {
			t.Fatalf("unexpected heightmap len %d", len(pkg.Heights))
		}
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				want := float64(img.Gray16At(x, y).Y) / 65535.0 * maxH
				got := float64(pkg.Heights[y*size+x])
				if math.Abs(got-want) > 1e-3 {
					t.Fatalf("pixel (%d,%d): got %.5f, want %.5f", x, y, got, want)
				}
			}
		}
		if len(pkg.Meta.HQs) < 2 || len(pkg.Meta.Sectors) < 2 {
			t.Errorf("expected valid HQs/sectors on base import, got %d HQs, %d sectors", len(pkg.Meta.HQs), len(pkg.Meta.Sectors))
		}
	})
}

func TestCoarsenRefineRoundTrip(t *testing.T) {
	skPath := filepath.Join("..", "data", "files", "maps", "sketches", "phase2_flagship.txt")
	f, err := os.Open(skPath)
	if err != nil {
		t.Fatalf("open %s: %v", skPath, err)
	}
	defer f.Close()
	origSketch, err := mapfmt.ParseSketch(f)
	if err != nil {
		t.Fatalf("ParseSketch: %v", err)
	}
	cfg := DefaultRefineConfig("roundtrip", 17)
	pkg1, issues1, err := Refine(origSketch, cfg)
	if err != nil {
		t.Fatalf("Refine: %v", err)
	}
	for _, iss := range issues1 {
		if iss.Severity == "error" {
			t.Fatalf("initial map error: %s", iss)
		}
	}
	origExp, err := origSketch.Expand()
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}

	coarsened, err := CoarsenMap(pkg1, 0)
	if err != nil {
		t.Fatalf("CoarsenMap: %v", err)
	}

	// Serialize and re-parse through text sketch format to verify full editability.
	var buf bytes.Buffer
	if err := coarsened.Write(&buf); err != nil {
		t.Fatalf("Sketch.Write: %v", err)
	}
	reparsed, err := mapfmt.ParseSketch(&buf)
	if err != nil {
		t.Fatalf("ParseSketch(coarsened): %v", err)
	}

	// Check marker counts preserved (HQs, flags, factories, vehicles).
	countKind := func(ms []mapfmt.SketchMarker, k mapfmt.MarkerKind) int {
		n := 0
		for _, m := range ms {
			if m.Kind == k {
				n++
			}
		}
		return n
	}
	for _, k := range []mapfmt.MarkerKind{mapfmt.MarkerHQ, mapfmt.MarkerFlag, mapfmt.MarkerFactory, mapfmt.MarkerVehicle} {
		want := countKind(origExp.Markers, k)
		got := countKind(reparsed.Markers, k)
		if got != want {
			t.Errorf("marker %s count mismatch after coarsen: got %d, want %d", k, got, want)
		}
	}

	// Check height levels and water match closely across the grid.
	totalCells := origExp.Cols * origExp.Rows
	heightMatches := 0
	waterOrig, waterMatched := 0, 0
	for i := 0; i < totalCells; i++ {
		if origExp.Features[i] == '~' {
			waterOrig++
			if reparsed.Features[i] == '~' {
				waterMatched++
			}
			continue
		}
		if absInt(int(reparsed.Heights[i])-int(origExp.Heights[i])) == 0 {
			heightMatches++
		}
	}
	dryCells := totalCells - waterOrig
	if float64(heightMatches)/float64(maxInt(1, dryCells)) < 0.85 {
		t.Errorf("coarsened height level accuracy too low: %d/%d", heightMatches, dryCells)
	}
	if waterOrig > 0 && float64(waterMatched)/float64(waterOrig) < 0.70 {
		t.Errorf("coarsened water preservation too low: %d/%d", waterMatched, waterOrig)
	}

	// Re-refine the coarsened sketch and verify it produces a valid package with matching markers.
	pkg2, _, err := Refine(reparsed, cfg)
	if err != nil {
		t.Fatalf("Refine(coarsened): %v", err)
	}
	if len(pkg2.Meta.HQs) != len(pkg1.Meta.HQs) || len(pkg2.Meta.Sectors) != len(pkg1.Meta.Sectors) ||
		len(pkg2.Meta.Factories) != len(pkg1.Meta.Factories) || len(pkg2.Meta.AbandonedVehicles) != len(pkg1.Meta.AbandonedVehicles) {
		t.Errorf("round-trip marker counts drifted: HQs %d->%d, Sectors %d->%d, Factories %d->%d, Vehicles %d->%d",
			len(pkg1.Meta.HQs), len(pkg2.Meta.HQs),
			len(pkg1.Meta.Sectors), len(pkg2.Meta.Sectors),
			len(pkg1.Meta.Factories), len(pkg2.Meta.Factories),
			len(pkg1.Meta.AbandonedVehicles), len(pkg2.Meta.AbandonedVehicles))
	}
}

func TestFlagshipMapValid(t *testing.T) {
	// 1. Verify the flagship sketch parses and refines cleanly.
	skPath := filepath.Join("..", "data", "files", "maps", "sketches", "phase2_flagship.txt")
	f, err := os.Open(skPath)
	if err != nil {
		t.Fatalf("open flagship sketch: %v", err)
	}
	sk, err := mapfmt.ParseSketch(f)
	f.Close()
	if err != nil {
		t.Fatalf("parse flagship sketch: %v", err)
	}
	exp, err := sk.Expand()
	if err != nil {
		t.Fatalf("expand flagship sketch: %v", err)
	}

	// 2. Verify the generated flagship map package loads and passes Validate with 0 issues.
	pkgDir := filepath.Join("..", "data", "files", "maps", "phase2_flagship")
	pkg, err := mapfmt.ReadPackage(pkgDir)
	if err != nil {
		t.Fatalf("ReadPackage(phase2_flagship): %v", err)
	}
	cfg := DefaultRefineConfig("phase2_flagship", pkg.Meta.Seed)
	issues := Validate(pkg, exp, cfg)
	for _, iss := range issues {
		t.Errorf("phase2_flagship validation issue: %s", iss)
	}

	// 3. Check flagship map specs.
	if pkg.Meta.Width != 1536 || pkg.Meta.Height != 1536 {
		t.Errorf("expected 1536x1536, got %dx%d", pkg.Meta.Width, pkg.Meta.Height)
	}
	if pkg.Meta.Biome != "temperate" {
		t.Errorf("expected biome temperate, got %q", pkg.Meta.Biome)
	}
	if len(pkg.Meta.HQs) != 2 {
		t.Errorf("expected 2 HQs, got %d", len(pkg.Meta.HQs))
	}
	if len(pkg.Meta.Sectors) < 16 || len(pkg.Meta.Sectors) > 18 {
		t.Errorf("expected 16..18 sectors, got %d", len(pkg.Meta.Sectors))
	}
	if len(pkg.Meta.Factories) < 6 || len(pkg.Meta.Factories) > 8 {
		t.Errorf("expected 6..8 factories, got %d", len(pkg.Meta.Factories))
	}
	if len(pkg.Meta.Trees) < 250 || len(pkg.Meta.Trees) > 900 {
		t.Errorf("expected 250..900 trees, got %d", len(pkg.Meta.Trees))
	}
	obsByType := make(map[string]int)
	for _, o := range pkg.Meta.Obstacles {
		obsByType[o.Type]++
	}
	for _, typ := range []string{"rock", "ruin", "wall", "tank_trap"} {
		if obsByType[typ] == 0 {
			t.Errorf("flagship missing obstacle type %q (counts=%v)", typ, obsByType)
		}
	}
	validUnits := map[string]bool{
		"scout_buggy": true, "light_tank": true, "medium_tank": true,
		"heavy_tank": true, "artillery": true,
		"long_range_artillery": true, "missile_launcher": true,
	}
	if len(pkg.Meta.AbandonedVehicles) < 4 || len(pkg.Meta.AbandonedVehicles)%2 != 0 {
		t.Errorf("expected mirrored abandoned vehicles (>=4, even), got %d", len(pkg.Meta.AbandonedVehicles))
	}
	for _, v := range pkg.Meta.AbandonedVehicles {
		if !validUnits[v.Type] {
			t.Errorf("invalid abandoned vehicle unit key %q", v.Type)
		}
	}
	if pkg.Meta.Rules == nil || len(pkg.Meta.Rules.WinConditions) < 2 {
		t.Fatalf("expected hq_destroy + domination winConditions in rules, got %+v", pkg.Meta.Rules)
	}
	hasHQDestroy, hasDom := false, false
	for _, wc := range pkg.Meta.Rules.WinConditions {
		if wc.Mode == mapfmt.WinHQDestroy {
			hasHQDestroy = true
		}
		if wc.Mode == mapfmt.WinDomination && wc.HoldSec == 60 {
			hasDom = true
		}
	}
	if !hasHQDestroy || !hasDom {
		t.Errorf("expected hq_destroy and domination(holdSec=60), got %+v", pkg.Meta.Rules.WinConditions)
	}

	// Verify rich surface palette including the new organic surfaces on the refreshed flagship map.
	surfCounts := make(map[uint8]int)
	for _, sf := range pkg.Surfaces {
		surfCounts[sf]++
	}
	for _, req := range []struct {
		id   uint8
		name string
	}{
		{SurfRoad, "road"},
		{SurfGravelRoad, "gravel_road"},
		{SurfMarsh, "marsh"},
		{SurfConcrete, "concrete"},
		{SurfSand, "sand"},
		{SurfWater, "water"},
		{SurfRubble, "rubble"},
	} {
		if surfCounts[req.id] == 0 {
			t.Errorf("flagship missing surface %s (id=%d)", req.name, req.id)
		}
	}
}

func TestDefaultPhase2MainMapValid(t *testing.T) {
	skPath := filepath.Join("..", "data", "files", "maps", "sketches", "phase2_main.txt")
	f, err := os.Open(skPath)
	if err != nil {
		t.Fatalf("open phase2_main sketch: %v", err)
	}
	sk, err := mapfmt.ParseSketch(f)
	f.Close()
	if err != nil {
		t.Fatalf("parse phase2_main sketch: %v", err)
	}
	exp, err := sk.Expand()
	if err != nil {
		t.Fatalf("expand phase2_main sketch: %v", err)
	}

	pkgDir := filepath.Join("..", "data", "files", "maps", "phase2_main")
	pkg, err := mapfmt.ReadPackage(pkgDir)
	if err != nil {
		t.Fatalf("ReadPackage(phase2_main): %v", err)
	}
	cfg := DefaultRefineConfig("phase2_main", pkg.Meta.Seed)
	issues := Validate(pkg, exp, cfg)
	for _, iss := range issues {
		t.Errorf("phase2_main validation issue: %s", iss)
	}

	if pkg.Meta.Width != 1024 || pkg.Meta.Height != 1024 {
		t.Errorf("expected 1024x1024, got %dx%d", pkg.Meta.Width, pkg.Meta.Height)
	}
	if pkg.Meta.Biome != "temperate" {
		t.Errorf("expected biome temperate, got %q", pkg.Meta.Biome)
	}
	if len(pkg.Meta.HQs) != 2 {
		t.Errorf("expected 2 HQs, got %d", len(pkg.Meta.HQs))
	}
	if len(pkg.Meta.Sectors) != 12 {
		t.Errorf("expected 12 sectors, got %d", len(pkg.Meta.Sectors))
	}
	if len(pkg.Meta.Factories) != 4 {
		t.Errorf("expected 4 factories, got %d", len(pkg.Meta.Factories))
	}
	if len(pkg.Meta.AbandonedVehicles) != 6 {
		t.Errorf("expected 6 abandoned vehicles, got %d", len(pkg.Meta.AbandonedVehicles))
	}
	if len(pkg.Meta.Trees) < 120 {
		t.Errorf("expected >= 120 trees on phase2_main, got %d", len(pkg.Meta.Trees))
	}

	obsByType := make(map[string]int)
	for _, o := range pkg.Meta.Obstacles {
		obsByType[o.Type]++
	}
	for _, typ := range []string{"rock", "ruin", "wall", "tank_trap"} {
		if obsByType[typ] == 0 {
			t.Errorf("phase2_main missing obstacle type %q (counts=%v)", typ, obsByType)
		}
	}

	surfCounts := make(map[uint8]int)
	for _, sf := range pkg.Surfaces {
		surfCounts[sf]++
	}
	for _, req := range []struct {
		id   uint8
		name string
	}{
		{SurfRoad, "road"},
		{SurfGravelRoad, "gravel_road"},
		{SurfMarsh, "marsh"},
		{SurfConcrete, "concrete"},
		{SurfSand, "sand"},
		{SurfWater, "water"},
		{SurfRubble, "rubble"},
	} {
		if surfCounts[req.id] == 0 {
			t.Errorf("phase2_main missing surface %s (id=%d)", req.name, req.id)
		}
	}

	// Verify concrete aprons exist directly under every HQ and Factory.
	sw, sh := pkg.SurfaceCols(), pkg.SurfaceRows()
	for _, hq := range pkg.Meta.HQs {
		cx := clampInt(int(hq.Pos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
		cy := clampInt(int(hq.Pos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
		if pkg.Surfaces[cy*sw+cx] != SurfConcrete {
			t.Errorf("HQ %d center not on concrete apron (got surface %d)", hq.Player, pkg.Surfaces[cy*sw+cx])
		}
	}
	for _, fac := range pkg.Meta.Factories {
		cx := clampInt(int(fac.Pos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
		cy := clampInt(int(fac.Pos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
		if pkg.Surfaces[cy*sw+cx] != SurfConcrete {
			t.Errorf("Factory %d center not on concrete apron (got surface %d)", fac.ID, pkg.Surfaces[cy*sw+cx])
		}
	}

	if pkg.Meta.Rules == nil || len(pkg.Meta.Rules.WinConditions) < 2 {
		t.Fatalf("expected hq_destroy + domination winConditions in rules, got %+v", pkg.Meta.Rules)
	}
}

func TestOrganicNewSurfacesAndPads(t *testing.T) {
	// 1. Direct sketch test covering all 4 new surface feature chars (d, M, c, x) + auto base concrete pads.
	src := `
size 512x512
cell 32
biome temperate
symmetry mirror-x
heights
  22211111
  22211111
  22211111
  22211111
  22211111
  22211111
  22211100
  22211100
  22211100
  22211100
  22211111
  22211111
  22211111
  22211111
  22211111
  22211111
features
  ........
  ....dd..
  ....d.d.
  ...=..d.
  ...=..d.
  ...====.
  ...=...~
  ...=..M~
  ...=..M~
  ...=...~
  ...====.
  ...=.cc.
  ...=.xx.
  ........
  ........
  ........
markers
  hq 1,7
  flag 6,3
  factory 5,4
  flag 6,12
`
	sk, err := mapfmt.ParseSketch(strings.NewReader(src))
	if err != nil {
		t.Fatalf("ParseSketch: %v", err)
	}
	cfg := DefaultRefineConfig("new-surfaces", 19)
	pkg, issues, err := Refine(sk, cfg)
	if err != nil {
		t.Fatalf("Refine: %v", err)
	}
	for _, iss := range issues {
		if iss.Severity == "error" {
			t.Fatalf("unexpected validation error: %s", iss)
		}
	}
	counts := make(map[uint8]int)
	for _, sf := range pkg.Surfaces {
		counts[sf]++
	}
	for _, req := range []struct {
		id   uint8
		name string
	}{
		{SurfRoad, "road"},
		{SurfGravelRoad, "gravel_road"},
		{SurfMarsh, "marsh"},
		{SurfConcrete, "concrete"},
		{SurfScorched, "scorched"},
	} {
		if counts[req.id] == 0 {
			t.Errorf("expected surface %s (id=%d), got 0 cells", req.name, req.id)
		}
	}

	// 2. Procedural generator produces Abandoned Earth roads, dirt roads, concrete plazas, and organic marsh/sand,
	// with ZERO scorched ground (decades-old grass reclaimed battle craters).
	t.Run("procedural_abandoned_earth", func(t *testing.T) {
		params := DefaultGenerateParams("medium", "abandoned_earth", 7)
		params.CandidateBudget = 2
		pkg, issues, err := GenerateMap(params, DefaultRefineConfig(params.Name, 7))
		if err != nil {
			t.Fatalf("GenerateMap: %v", err)
		}
		for _, iss := range issues {
			if iss.Severity == "error" {
				t.Fatalf("validation error: %s", iss)
			}
		}
		c := make(map[uint8]int)
		for _, sf := range pkg.Surfaces {
			c[sf]++
		}
		if c[SurfRoad] == 0 || c[SurfGravelRoad] == 0 || c[SurfConcrete] == 0 {
			t.Errorf("expected road, dirt_road, and concrete on generated abandoned_earth map (got road=%d dirt=%d concrete=%d)",
				c[SurfRoad], c[SurfGravelRoad], c[SurfConcrete])
		}
		if c[SurfMarsh]+c[SurfSand] == 0 {
			t.Errorf("expected organic marsh/sand on generated abandoned_earth map")
		}
		if c[SurfScorched] != 0 {
			t.Errorf("expected ZERO scorched ground on decades-old abandoned_earth map, got %d cells", c[SurfScorched])
		}
		if c[SurfRubble] == 0 {
			t.Errorf("expected weathered rubble on generated abandoned_earth map, got 0 cells")
		}
	})
}

func TestGeneratorParametersAndSliders(t *testing.T) {
	countSurfs := func(pkg *mapfmt.MapPackage) map[uint8]int {
		m := make(map[uint8]int)
		for _, s := range pkg.Surfaces {
			m[s]++
		}
		return m
	}

	// 1. ZoneCount sweep: 3..25 depending on map size.
	t.Run("zone_counts", func(t *testing.T) {
		for _, tc := range []struct {
			preset string
			zones  int
		}{
			{"small", 3},
			{"small", 6},
			{"medium", 12},
			{"large", 25},
		} {
			p := DefaultGenerateParams(tc.preset, "abandoned_earth", 101+int64(tc.zones))
			p.ZoneCount = tc.zones
			p.CandidateBudget = 2
			pkg, issues, err := GenerateMap(p, DefaultRefineConfig(p.Name, p.Seed))
			if err != nil {
				t.Fatalf("preset=%s zones=%d: %v", tc.preset, tc.zones, err)
			}
			for _, iss := range issues {
				if iss.Severity == "error" {
					t.Fatalf("preset=%s zones=%d error: %s", tc.preset, tc.zones, iss)
				}
			}
			if len(pkg.Meta.Sectors) != tc.zones {
				t.Errorf("preset=%s: got %d zones, want %d", tc.preset, len(pkg.Meta.Sectors), tc.zones)
			}
		}
	})

	// 2. Humidity: 0.0 (sandy) vs 0.5 (mostly green grass) vs 1.0 (marshes & swamps), no mud, sand never borders marsh/swamp.
	t.Run("humidity", func(t *testing.T) {
		runHum := func(h float64) (*mapfmt.MapPackage, map[uint8]int) {
			p := DefaultGenerateParams("small", "abandoned_earth", 33)
			p.Humidity = h
			p.WaterAmount = 0.25
			p.CandidateBudget = 2
			pkg, issues, err := GenerateMap(p, DefaultRefineConfig(p.Name, p.Seed))
			if err != nil {
				t.Fatalf("humidity=%.1f: %v", h, err)
			}
			for _, iss := range issues {
				if iss.Severity == "error" {
					t.Fatalf("humidity=%.1f error: %s", h, iss)
				}
			}
			counts := countSurfs(pkg)
			if counts[SurfMud] != 0 {
				t.Errorf("humidity=%.1f: expected 0 SurfMud cells on generated maps, got %d", h, counts[SurfMud])
			}
			sw, sh := pkg.SurfaceCols(), pkg.SurfaceRows()
			for cy := 0; cy < sh; cy++ {
				for cx := 0; cx < sw; cx++ {
					if pkg.Surfaces[cy*sw+cx] != SurfSand {
						continue
					}
					for dy := -2; dy <= 2; dy++ {
						ny := cy + dy
						if ny < 0 || ny >= sh {
							continue
						}
						for dx := -2; dx <= 2; dx++ {
							nx := cx + dx
							if nx < 0 || nx >= sw {
								continue
							}
							ns := pkg.Surfaces[ny*sw+nx]
							if ns == SurfMarsh || ns == SurfSwamp {
								t.Fatalf("humidity=%.1f: SurfSand at (%d,%d) borders wet surface %d at (%d,%d)", h, cx, cy, ns, nx, ny)
							}
						}
					}
				}
			}
			return pkg, counts
		}
		_, cDry := runHum(0.0)
		_, cNorm := runHum(0.5)
		_, cWet := runHum(1.0)
		if cDry[SurfSand] <= cNorm[SurfSand]*2 {
			t.Errorf("expected Humidity=0.0 to be much sandier than 0.5 (dry=%d, norm=%d)", cDry[SurfSand], cNorm[SurfSand])
		}
		if cDry[SurfMarsh]+cDry[SurfSwamp] != 0 {
			t.Errorf("expected 0 marsh/swamp when Humidity=0.0, got marsh=%d swamp=%d", cDry[SurfMarsh], cDry[SurfSwamp])
		}
		if cWet[SurfSand] != 0 {
			t.Errorf("expected 0 sand when Humidity=1.0, got %d", cWet[SurfSand])
		}
		normWet := cNorm[SurfMarsh] + cNorm[SurfSwamp]
		wetTotal := cWet[SurfMarsh] + cWet[SurfSwamp]
		if wetTotal <= normWet*2 || wetTotal < 500 {
			t.Errorf("expected Humidity=1.0 to be much marshier/swampier than 0.5 (wet=%d, norm=%d)", wetTotal, normWet)
		}
		if cNorm[SurfGround] <= cNorm[SurfSand]+normWet {
			t.Errorf("expected Humidity=0.5 to be mostly green ground (ground=%d, sand=%d, wet=%d)",
				cNorm[SurfGround], cNorm[SurfSand], normWet)
		}
	})

	// 3. WaterAmount=0 vs WaterStyle rivers/lakes/mixed.
	t.Run("water_styles", func(t *testing.T) {
		pDry := DefaultGenerateParams("small", "abandoned_earth", 41)
		pDry.WaterAmount = 0.0
		pDry.CandidateBudget = 2
		pkgDry, _, err := GenerateMap(pDry, DefaultRefineConfig(pDry.Name, pDry.Seed))
		if err != nil {
			t.Fatalf("dry: %v", err)
		}
		if countSurfs(pkgDry)[SurfWater] != 0 {
			t.Errorf("expected 0 water cells when WaterAmount=0, got %d", countSurfs(pkgDry)[SurfWater])
		}
		for _, ws := range []string{"rivers", "lakes", "mixed"} {
			p := DefaultGenerateParams("medium", "abandoned_earth", 42)
			p.WaterAmount = 0.45
			p.WaterStyle = ws
			p.CandidateBudget = 2
			pkg, issues, err := GenerateMap(p, DefaultRefineConfig(p.Name, p.Seed))
			if err != nil {
				t.Fatalf("waterStyle=%s: %v", ws, err)
			}
			for _, iss := range issues {
				if iss.Severity == "error" {
					t.Fatalf("waterStyle=%s error: %s", ws, iss)
				}
			}
			if countSurfs(pkg)[SurfWater] < 200 {
				t.Errorf("waterStyle=%s: expected visible water, got %d cells", ws, countSurfs(pkg)[SurfWater])
			}
			// Verify smooth gradual transition to water (not cliff rims ringing every river/lake)
			// and zero stale SurfWater cells painted on dry ground above waterLevel.
			sw, sh := pkg.SurfaceCols(), pkg.SurfaceRows()
			cfg := DefaultRefineConfig(p.Name, p.Seed)
			shoreTotal, shoreCliff, dryWaterCells := 0, 0, 0
			for cy := 1; cy < sh-1; cy++ {
				for cx := 1; cx < sw-1; cx++ {
					if pkg.Surfaces[cy*sw+cx] == SurfWater {
						hAvg := 0.25 * (float64(pkg.Heights[(cy*2)*pkg.Meta.Width+cx*2]) +
							float64(pkg.Heights[(cy*2)*pkg.Meta.Width+cx*2+1]) +
							float64(pkg.Heights[(cy*2+1)*pkg.Meta.Width+cx*2]) +
							float64(pkg.Heights[(cy*2+1)*pkg.Meta.Width+cx*2+1]))
						if hAvg >= pkg.Meta.WaterLevel+0.05 {
							dryWaterCells++
						}
						continue
					}
					adjW := pkg.Surfaces[cy*sw+cx-1] == SurfWater || pkg.Surfaces[cy*sw+cx+1] == SurfWater ||
						pkg.Surfaces[(cy-1)*sw+cx] == SurfWater || pkg.Surfaces[(cy+1)*sw+cx] == SurfWater
					if !adjW {
						continue
					}
					shoreTotal++
					if cellMaxSlope(pkg.Heights, pkg.Meta.Width, pkg.Meta.Height, cx*2, cy*2) > cfg.MaxSlope {
						shoreCliff++
					}
				}
			}
			if dryWaterCells > 0 {
				t.Errorf("waterStyle=%s: found %d stale SurfWater cells on dry terrain above waterLevel", ws, dryWaterCells)
			}
			if shoreTotal > 20 && float64(shoreCliff)/float64(shoreTotal) > 0.12 {
				t.Errorf("waterStyle=%s: too many cliff shoreline cells (%d/%d > 12%%); shorelines must transition smoothly to water",
					ws, shoreCliff, shoreTotal)
			}
		}
	})

	// 4. MountainAmount + MountainHeight: high values produce impassable rocky mountains with navigable passes.
	t.Run("impassable_mountains", func(t *testing.T) {
		pFlat := DefaultGenerateParams("medium", "abandoned_earth", 55)
		pFlat.MountainAmount = 0.25
		pFlat.MountainHeight = 0.15
		pFlat.CandidateBudget = 2
		pkgFlat, _, err := GenerateMap(pFlat, DefaultRefineConfig(pFlat.Name, pFlat.Seed))
		if err != nil {
			t.Fatalf("flat hills: %v", err)
		}

		pMtn := DefaultGenerateParams("medium", "abandoned_earth", 55)
		pMtn.MountainAmount = 0.78
		pMtn.MountainHeight = 0.88
		pMtn.CandidateBudget = 3
		cfg := DefaultRefineConfig(pMtn.Name, pMtn.Seed)
		pkgMtn, issues, err := GenerateMap(pMtn, cfg)
		if err != nil {
			t.Fatalf("high mountains: %v", err)
		}
		for _, iss := range issues {
			if iss.Severity == "error" {
				t.Fatalf("high mountains validation error: %s", iss)
			}
		}

		maxHFlat, maxHMtn := float32(0), float32(0)
		for _, h := range pkgFlat.Heights {
			if h > maxHFlat {
				maxHFlat = h
			}
		}
		for _, h := range pkgMtn.Heights {
			if h > maxHMtn {
				maxHMtn = h
			}
		}
		impassableCells := 0
		sw, sh := pkgMtn.SurfaceCols(), pkgMtn.SurfaceRows()
		for cy := 0; cy < sh; cy++ {
			for cx := 0; cx < sw; cx++ {
				if pkgMtn.Surfaces[cy*sw+cx] != SurfWater &&
					cellMaxSlope(pkgMtn.Heights, pkgMtn.Meta.Width, pkgMtn.Meta.Height, cx*2, cy*2) > cfg.MaxSlope {
					impassableCells++
				}
			}
		}
		if maxHMtn < 22.0 || maxHMtn <= maxHFlat+10.0 {
			t.Errorf("expected tall mountain peaks with MountainHeight=0.88 (flatMax=%.1f, mtnMax=%.1f)", maxHFlat, maxHMtn)
		}
		if impassableCells < 400 {
			t.Errorf("expected substantial impassable mountain cliff cells (>400), got %d", impassableCells)
		}
	})

	// 5. Decoupled CityAmount & RoadAmount + EconomyRichness + WreckAmount.
	t.Run("decoupled_cities_roads_richness_wrecks", func(t *testing.T) {
		pHighRoadLowCity := DefaultGenerateParams("medium", "abandoned_earth", 71)
		pHighRoadLowCity.CityAmount = 0.10
		pHighRoadLowCity.RoadAmount = 0.90
		pHighRoadLowCity.WreckAmount = 0.0
		pHighRoadLowCity.EconomyRichness = 0.15
		pHighRoadLowCity.CandidateBudget = 2
		pkgA, issuesA, err := GenerateMap(pHighRoadLowCity, DefaultRefineConfig(pHighRoadLowCity.Name, 71))
		if err != nil {
			t.Fatalf("pkgA: %v", err)
		}
		for _, iss := range issuesA {
			if iss.Severity == "error" {
				t.Fatalf("pkgA error: %s", iss)
			}
		}

		pHighCityLowRoad := DefaultGenerateParams("medium", "abandoned_earth", 71)
		pHighCityLowRoad.CityAmount = 0.85
		pHighCityLowRoad.RoadAmount = 0.10
		pHighCityLowRoad.WreckAmount = 0.80
		pHighCityLowRoad.EconomyRichness = 0.85
		pHighCityLowRoad.CandidateBudget = 2
		pkgB, issuesB, err := GenerateMap(pHighCityLowRoad, DefaultRefineConfig(pHighCityLowRoad.Name, 71))
		if err != nil {
			t.Fatalf("pkgB: %v", err)
		}
		for _, iss := range issuesB {
			if iss.Severity == "error" {
				t.Fatalf("pkgB error: %s", iss)
			}
		}

		sA, sB := countSurfs(pkgA), countSurfs(pkgB)
		if sA[SurfRoad] <= sB[SurfRoad] {
			t.Errorf("expected high RoadAmount to produce more paved roads (%d vs %d)", sA[SurfRoad], sB[SurfRoad])
		}
		bldgCount := func(pkg *mapfmt.MapPackage) (intact, ruined int) {
			for _, o := range pkg.Meta.Obstacles {
				if o.Type == "building" {
					intact++
				} else if o.Type == "ruin" || o.Type == "foundation" {
					ruined++
				}
			}
			return intact, ruined
		}
		intactA, ruinedA := bldgCount(pkgA)
		intactB, ruinedB := bldgCount(pkgB)
		if intactB+ruinedB <= intactA+ruinedA {
			t.Errorf("expected high CityAmount to produce more buildings/ruins (%d vs %d)", intactB+ruinedB, intactA+ruinedA)
		}
		if ruinedA != 0 {
			t.Errorf("expected 0 ruined buildings when WreckAmount=0, got %d ruined (intact=%d)", ruinedA, intactA)
		}
		if ruinedB <= intactB {
			t.Errorf("expected high WreckAmount=0.80 to turn most buildings into ruins (ruined=%d, intact=%d)", ruinedB, intactB)
		}
		if len(pkgA.Meta.BattleWrecks) != 0 {
			t.Errorf("expected 0 battle wrecks when WreckAmount=0, got %d", len(pkgA.Meta.BattleWrecks))
		}
		if len(pkgB.Meta.BattleWrecks) == 0 {
			t.Errorf("expected battle wrecks when WreckAmount=0.80, got 0")
		}
		if len(pkgB.Meta.Factories) <= len(pkgA.Meta.Factories) {
			t.Errorf("expected higher EconomyRichness to yield more factories (%d vs %d)",
				len(pkgB.Meta.Factories), len(pkgA.Meta.Factories))
		}
	})
}

func TestGeneratorCompoundSpacingAndDestructibility(t *testing.T) {
	p := DefaultGenerateParams("medium", "abandoned_earth", 88)
	p.CityAmount = 0.80
	p.WreckAmount = 0.65
	p.Vegetation = 0.55
	p.CandidateBudget = 2
	pkg, issues, err := GenerateMap(p, DefaultRefineConfig(p.Name, p.Seed))
	if err != nil {
		t.Fatalf("GenerateMap: %v", err)
	}
	for _, iss := range issues {
		if iss.Severity == "error" {
			t.Fatalf("validation error: %s", iss)
		}
	}

	// 1. Every obstacle type placed must be in the destructible set.
	allowed := map[string]bool{
		"building": true, "ruin": true, "foundation": true, "bush": true, "reeds": true,
		"wall": true, "fence": true, "tank_trap": true, "rock": true, "boulder": true,
		"fuel_tank": true, "radio_mast": true, "cargo_prop": true,
	}
	var buildings []obb2D
	for _, o := range pkg.Meta.Obstacles {
		if !allowed[o.Type] {
			t.Errorf("unexpected non-destructible obstacle type %q", o.Type)
		}
		if o.Type == "building" || o.Type == "ruin" || o.Type == "foundation" {
			if len(o.Polygon) == 4 {
				hw := o.Polygon[0].Dist(o.Polygon[1]) * 0.5
				hh := o.Polygon[1].Dist(o.Polygon[2]) * 0.5
				buildings = append(buildings, obb2D{Center: o.Pos, HalfW: hw, HalfH: hh, Angle: o.Rotation})
			}
		}
	}
	if len(buildings) < 15 {
		t.Fatalf("expected rich multi-building compounds (>=15 buildings/ruins), got %d", len(buildings))
	}

	// 2. Verify XL-safe edge-to-edge clearance (>= 14.0u) between every pair of buildings.
	for i := 0; i < len(buildings); i++ {
		for j := i + 1; j < len(buildings); j++ {
			gap := obbEdgeGap(buildings[i], buildings[j])
			if gap < 13.8 {
				t.Fatalf("buildings %d and %d too close for large units: edge gap %.2f < 13.8", i, j, gap)
			}
		}
	}

	// 3. Verify vegetation spreads near ruins (at least some trees close to ruins/walls).
	nearRuinTrees := 0
	for _, tr := range pkg.Meta.Trees {
		for _, o := range pkg.Meta.Obstacles {
			if o.Type == "ruin" || o.Type == "wall" || o.Type == "building" {
				if tr.Pos.Dist(o.Pos) < o.Scale+6.0 {
					nearRuinTrees++
					break
				}
			}
		}
	}
	if nearRuinTrees == 0 {
		t.Errorf("expected vegetation spreading across ruins (nearRuinTrees=0, totalTrees=%d)", len(pkg.Meta.Trees))
	}
}

func TestMidpointCalibration050(t *testing.T) {
	p := DefaultGenerateParams("medium", "abandoned_earth", 105)
	// Verify every 0..1 default slider is exactly at the 0.50 midpoint.
	for name, v := range map[string]float64{
		"WaterAmount": p.WaterAmount, "MountainAmount": p.MountainAmount, "MountainHeight": p.MountainHeight,
		"FeatureScale": p.FeatureScale, "TreeAmount": p.Vegetation, "CityAmount": p.CityAmount,
		"RoadAmount": p.RoadAmount, "Humidity": p.Humidity, "WreckAmount": p.WreckAmount, "EconomyRichness": p.EconomyRichness,
	} {
		if v != 0.50 {
			t.Errorf("default %s = %.2f, want 0.50", name, v)
		}
	}

	p.CandidateBudget = 3
	cfg := DefaultRefineConfig(p.Name, p.Seed)
	pkg, issues, err := GenerateMap(p, cfg)
	if err != nil {
		t.Fatalf("GenerateMap(0.50): %v", err)
	}
	for _, iss := range issues {
		if iss.Severity == "error" {
			t.Fatalf("midpoint 0.50 validation error: %s", iss)
		}
	}

	sw, sh := pkg.SurfaceCols(), pkg.SurfaceRows()
	totalCells := sw * sh
	surfCounts := make(map[uint8]int)
	impassableCells, sheerCliffCells, submergedCells := 0, 0, 0
	wl := pkg.Meta.WaterLevel
	for cy := 0; cy < sh; cy++ {
		for cx := 0; cx < sw; cx++ {
			s := pkg.Surfaces[cy*sw+cx]
			surfCounts[s]++
			wx, wy := cx*2, cy*2
			isSubmerged := s == SurfWater || (wl > 0 && float64(pkg.Heights[wy*pkg.Meta.Width+wx]) < wl)
			if isSubmerged {
				submergedCells++
			}
			if s != SurfWater {
				sl := cellMaxSlope(pkg.Heights, pkg.Meta.Width, pkg.Meta.Height, wx, wy)
				if sl > cfg.MaxSlope {
					impassableCells++
				}
				if sl > cfg.MaxSlope*1.90 {
					sheerCliffCells++
				}
			}
		}
	}

	waterFrac := float64(submergedCells) / float64(totalCells)
	sheerFrac := float64(sheerCliffCells) / float64(totalCells)
	if surfCounts[SurfScorched] != 0 {
		t.Errorf("expected 0 SurfScorched cells, got %d", surfCounts[SurfScorched])
	}
	if waterFrac < 0.02 || waterFrac > 0.30 {
		t.Errorf("expected balanced water coverage at 0.50 midpoint (2%%..30%%), got %.1f%%", waterFrac*100)
	}
	if sheerFrac > 0.04 {
		t.Errorf("expected sheer cliffs to be rare (<4%% of map) at 0.50 midpoint, got %.2f%% (impassable=%.2f%%)",
			sheerFrac*100, 100*float64(impassableCells)/float64(totalCells))
	}

	obsCounts := make(map[string]int)
	variantsSeen := make(map[int]bool)
	for _, o := range pkg.Meta.Obstacles {
		obsCounts[o.Type]++
		if o.Type == "building" || o.Type == "ruin" || o.Type == "foundation" {
			variantsSeen[o.Variant] = true
		}
	}
	for _, typ := range []string{"building", "ruin", "foundation", "bush"} {
		if obsCounts[typ] == 0 {
			t.Errorf("expected non-zero %q at 0.50 midpoint, got 0 (counts=%v)", typ, obsCounts)
		}
	}
	if len(variantsSeen) < 4 {
		t.Errorf("expected >=4 distinct industrial/office archetypes in buildings/ruins/foundations, got %d", len(variantsSeen))
	}
	if len(pkg.Meta.BattleWrecks) == 0 {
		t.Errorf("expected rusty battle wrecks at 0.50 midpoint, got 0")
	}
	t.Logf("0.50 midpoint stats: water=%.1f%%, impassable=%.1f%%, sheerCliffs=%.2f%%, road=%d, gravel=%d, concrete=%d, obs=%v, trees=%d, wrecks=%d",
		waterFrac*100, 100*float64(impassableCells)/float64(totalCells), sheerFrac*100,
		surfCounts[SurfRoad], surfCounts[SurfGravelRoad], surfCounts[SurfConcrete],
		obsCounts, len(pkg.Meta.Trees), len(pkg.Meta.BattleWrecks))
}

func TestFactoryHalfAndTypeBalanceAcrossSeeds(t *testing.T) {
	cases := []struct {
		preset string
		seed   int64
	}{
		{"small", 7},
		{"small", 42},
		{"medium", 42},
		{"medium", 105},
		{"medium", 303},
		{"medium", 75917000}, // regression seed where Blue half lacked a factory
		{"medium", 999},
		{"medium", 12345},
		{"large", 42},
		{"large", 75917000},
	}

	for _, tc := range cases {
		p := DefaultGenerateParams(tc.preset, "abandoned_earth", tc.seed)
		cfg := DefaultRefineConfig(p.Name, p.Seed)
		pkg, issues, err := GenerateMap(p, cfg)
		if err != nil {
			t.Fatalf("preset=%s seed=%d: GenerateMap error: %v", tc.preset, tc.seed, err)
		}
		for _, iss := range issues {
			if iss.Severity == "error" {
				t.Fatalf("preset=%s seed=%d: validation error: %s", tc.preset, tc.seed, iss)
			}
		}
		rep := evaluateRealTerrainFairness(pkg, cfg)
		if rep.HalfMismatch != 0 {
			t.Errorf("preset=%s seed=%d: unbalanced factory halves! blue=%d contested=%d red=%d (parity=%.3f)",
				tc.preset, tc.seed, rep.BlueFactories, rep.ContestedFactories, rep.RedFactories, rep.FactoryParity)
		}
		if rep.KindMismatch != 0 {
			t.Errorf("preset=%s seed=%d: unbalanced factory types! blue=%d contested=%d red=%d kindMismatch=%d",
				tc.preset, tc.seed, rep.BlueFactories, rep.ContestedFactories, rep.RedFactories, rep.KindMismatch)
		}
		if rep.FactoryParity < 0.70 {
			t.Errorf("preset=%s seed=%d: weak factory timing parity %.3f < 0.70 (maxRelDiff=%.3f, blue=%d contested=%d red=%d)",
				tc.preset, tc.seed, rep.FactoryParity, rep.MaxFacRelDiff, rep.BlueFactories, rep.ContestedFactories, rep.RedFactories)
		}
		t.Logf("preset=%s seed=%d: factories=%d [B:%d C:%d R:%d] facParity=%.3f maxRelDiff=%.3f fairness=%.3f",
			tc.preset, tc.seed, len(pkg.Meta.Factories), rep.BlueFactories, rep.ContestedFactories, rep.RedFactories,
			rep.FactoryParity, rep.MaxFacRelDiff, rep.Score)
	}
}

func TestHiddenWoodlandEnclaves(t *testing.T) {
	withEnclaves := 0
	totalEnclaves := 0
	for _, seed := range []int64{11, 22, 33, 42, 77, 105, 303, 75917000} {
		p := DefaultGenerateParams("medium", "abandoned_earth", seed)
		p.CandidateBudget = 2
		cfg := DefaultRefineConfig(p.Name, seed)
		pkg, issues, err := GenerateMap(p, cfg)
		if err != nil {
			t.Fatalf("seed=%d: GenerateMap: %v", seed, err)
		}
		for _, iss := range issues {
			if iss.Severity == "error" {
				t.Fatalf("seed=%d: validation error: %s", seed, iss)
			}
		}
		cnt, _ := paramInt(pkg.Meta.Parameters, "hiddenEnclaves")
		if cnt > 0 {
			withEnclaves++
			totalEnclaves += cnt
		}
	}
	if withEnclaves < 5 {
		t.Errorf("expected hidden woodland enclaves to appear regularly on medium maps (>=5/8 seeds), got %d/8 (total=%d)", withEnclaves, totalEnclaves)
	}
	t.Logf("hidden woodland enclaves appeared on %d/8 medium seeds (total=%d)", withEnclaves, totalEnclaves)
}

func TestSectorBordersPlanarSeamQuality(t *testing.T) {
	checkPkgBorders := func(t *testing.T, label string, pkg *mapfmt.MapPackage, sym mapfmt.Symmetry, cfg RefineConfig) {
		t.Helper()
		sw, sh := pkg.SurfaceCols(), pkg.SurfaceRows()
		grid := pkg.SectorGrid
		if len(grid) != sw*sh {
			t.Fatalf("%s: unexpected SectorGrid len %d (want %d)", label, len(grid), sw*sh)
		}

		env := newBorderEnv(pkg.Meta.Sectors, pkg.Heights, pkg.Surfaces, pkg.Meta.Width, pkg.Meta.Height, sym, cfg)

		// 1. Every sector must be a single 4-connected component containing its seed and any attached factory.
		var allSecs []int16
		for _, s := range pkg.Meta.Sectors {
			allSecs = append(allSecs, int16(s.ID))
			if s.HasFactory {
				fx := clampInt(int(s.FactoryPos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
				fy := clampInt(int(s.FactoryPos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
				if grid[fy*sw+fx] != int16(s.ID) {
					t.Errorf("%s: sector %d factory at (%d,%d) lies in sector %d", label, s.ID, fx, fy, grid[fy*sw+fx])
				}
			}
		}
		if !env.sectorsRemainConnected(grid, allSecs) {
			t.Errorf("%s: disconnected sector component detected", label)
		}
	}

	p := DefaultGenerateParams("medium", "abandoned_earth", 19)
	p.CandidateBudget = 2
	cfg := DefaultRefineConfig(p.Name, 19)
	pkg, issues, err := GenerateMap(p, cfg)
	if err != nil {
		t.Fatalf("GenerateMap: %v", err)
	}
	for _, iss := range issues {
		if iss.Severity == "error" {
			t.Fatalf("error: %s", iss)
		}
	}
	checkPkgBorders(t, "abandoned_earth", pkg, mapfmt.SymmetryNone, cfg)

	pkgMain, err := mapfmt.ReadPackage(filepath.Join("..", "data", "files", "maps", "phase2_main"))
	if err != nil {
		t.Fatalf("ReadPackage(phase2_main): %v", err)
	}
	checkPkgBorders(t, "phase2_main", pkgMain, mapfmt.SymmetryMirrorX, DefaultRefineConfig("phase2_main", pkgMain.Meta.Seed))
}

func TestRefineRot180SeamHasNoHeightDiscontinuity(t *testing.T) {
	// Flat rot180 sketch: previously canonicalCoords folded x > W/2 to (W-x, H-y), producing
	// sharp 1-pixel height jumps (up to ~1.0u) all along the x = W/2 vertical seam.
	const sketchTxt = `
size 256x256
cell 16
biome temperate
symmetry rot180
heights
  2222222222222222
  2222222222222222
  2222222222222222
  2222222222222222
  2222222222222222
  2222222222222222
  2222222222222222
  2222222222222222
  2222222222222222
  2222222222222222
  2222222222222222
  2222222222222222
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
  hq 2,2
`
	sk, err := mapfmt.ParseSketch(strings.NewReader(sketchTxt))
	if err != nil {
		t.Fatalf("ParseSketch: %v", err)
	}
	cfg := DefaultRefineConfig("rot180_seam_test", 702905000)
	pkg, _, err := Refine(sk, cfg)
	if err != nil {
		t.Fatalf("Refine: %v", err)
	}

	w, h := pkg.Meta.Width, pkg.Meta.Height
	halfX := w / 2
	maxJump := 0.0
	for y := 0; y < h; y++ {
		hL := float64(pkg.Heights[y*w+(halfX-1)])
		hR := float64(pkg.Heights[y*w+halfX])
		if d := math.Abs(hR - hL); d > maxJump {
			maxJump = d
		}
		// Verify exact 180-degree rotational symmetry
		symH := float64(pkg.Heights[(h-1-y)*w+(w-1-(halfX-1))])
		if math.Abs(hL-symH) > 1e-4 {
			t.Fatalf("rot180 height asymmetry at y=%d: %.5f != %.5f", y, hL, symH)
		}
	}
	if maxJump > 0.20 {
		t.Fatalf("expected smooth rot180 center seam (maxJump <= 0.20), got %.3f", maxJump)
	}
}

func TestGenerateHQsOrderedByPlayer(t *testing.T) {
	for seed := int64(1); seed <= 16; seed++ {
		params := DefaultGenerateParams("small", "abandoned_earth", seed)
		params.CandidateBudget = 1
		cfg := DefaultRefineConfig(params.Name, seed)
		pkg, _, err := GenerateMap(params, cfg)
		if err != nil {
			t.Fatalf("seed=%d: GenerateMap failed: %v", seed, err)
		}
		if len(pkg.Meta.HQs) != 2 {
			t.Fatalf("seed=%d: expected 2 HQs, got %d", seed, len(pkg.Meta.HQs))
		}
		if pkg.Meta.HQs[0].Player != 0 || pkg.Meta.HQs[1].Player != 1 {
			t.Fatalf("seed=%d: expected HQs ordered [Player 0, Player 1], got [Player %d, Player %d]",
				seed, pkg.Meta.HQs[0].Player, pkg.Meta.HQs[1].Player)
		}
		for _, hq := range pkg.Meta.HQs {
			if hq.SectorID < 0 || hq.SectorID >= len(pkg.Meta.Sectors) {
				t.Fatalf("seed=%d: HQ player %d invalid SectorID %d", seed, hq.Player, hq.SectorID)
			}
			if got := pkg.Meta.Sectors[hq.SectorID].HomePlayer; got != hq.Player {
				t.Fatalf("seed=%d: HQ player %d points to sector %d with HomePlayer=%d", seed, hq.Player, hq.SectorID, got)
			}
		}
	}
}

func TestNoWaterwayXCrossings(t *testing.T) {
	cross2D := func(a, b, c vec.Vec2) float64 {
		return (b.X-a.X)*(c.Y-a.Y) - (b.Y-a.Y)*(c.X-a.X)
	}
	segsCross := func(a, b, c, d vec.Vec2) bool {
		d1 := cross2D(a, b, c)
		d2 := cross2D(a, b, d)
		d3 := cross2D(c, d, a)
		d4 := cross2D(c, d, b)
		return ((d1 > 0 && d2 < 0) || (d1 < 0 && d2 > 0)) && ((d3 > 0 && d4 < 0) || (d3 < 0 && d4 > 0))
	}
	polylinesCross := func(p1, p2 []vec.Vec2, skipStart1, skipEnd1, skipStart2, skipEnd2 int) bool {
		end1 := len(p1) - 1 - skipEnd1
		end2 := len(p2) - 1 - skipEnd2
		for i := skipStart1; i < end1; i++ {
			for j := skipStart2; j < end2; j++ {
				if segsCross(p1[i], p1[i+1], p2[j], p2[j+1]) {
					return true
				}
			}
		}
		return false
	}

	for _, ws := range []string{"rivers", "lakes", "mixed"} {
		for seed := int64(1); seed <= 30; seed++ {
			p, _, err := resolveGenerateParams(GenerateParams{
				Preset:      "medium",
				Biome:       "abandoned_earth",
				WaterStyle:  ws,
				WaterAmount: 0.85,
				Seed:        seed,
			})
			if err != nil {
				t.Fatalf("resolveGenerateParams: %v", err)
			}
			sk := buildMacroSkeleton(p, newRNG(seed, 0x101))
			// Secondary rivers must only form Y-confluences at their downstream tip (never cross through primary river).
			for i := 0; i < len(sk.Rivers); i++ {
				rv := sk.Rivers[i]
				if len(rv.HalfWidths) == len(rv.Points) && len(rv.HalfWidths) >= 4 {
					if rv.HalfWidths[len(rv.HalfWidths)-1]+0.05 < rv.HalfWidths[0] {
						t.Fatalf("ws=%s seed=%d: river %d narrowed downstream (%.2f -> %.2f)",
							ws, seed, i, rv.HalfWidths[0], rv.HalfWidths[len(rv.HalfWidths)-1])
					}
				}
				for j := i + 1; j < len(sk.Rivers); j++ {
					if polylinesCross(sk.Rivers[i].Points, sk.Rivers[j].Points, 0, 0, 0, 4) {
						t.Fatalf("ws=%s seed=%d: river %d and river %d cross in an X-intersection", ws, seed, i, j)
					}
				}
			}
			// Creeks must never cross each other.
			for i := 0; i < len(sk.Creeks); i++ {
				for j := i + 1; j < len(sk.Creeks); j++ {
					if polylinesCross(sk.Creeks[i].Points, sk.Creeks[j].Points, 0, 0, 0, 0) {
						t.Fatalf("ws=%s seed=%d: creek %d and creek %d cross in an X-intersection", ws, seed, i, j)
					}
				}
				// Creeks must never cross through any river (only touch at downstream mouth len-1).
				for rIdx, rv := range sk.Rivers {
					if polylinesCross(sk.Creeks[i].Points, rv.Points, 0, 4, 0, 0) {
						t.Fatalf("ws=%s seed=%d: creek %d crosses through river %d", ws, seed, i, rIdx)
					}
				}
			}
		}
	}
}

func TestNoRoadsCutAcrossLakes(t *testing.T) {
	for _, ws := range []string{"lakes", "mixed"} {
		for _, seed := range []int64{42, 77, 105} {
			p := DefaultGenerateParams("medium", "abandoned_earth", seed)
			p.WaterStyle = ws
			p.WaterAmount = 0.55
			p.CandidateBudget = 2
			cfg := DefaultRefineConfig(p.Name, p.Seed)
			pkg, issues, err := GenerateMap(p, cfg)
			if err != nil {
				t.Fatalf("ws=%s seed=%d: %v", ws, seed, err)
			}
			for _, iss := range issues {
				if iss.Severity == "error" {
					t.Fatalf("ws=%s seed=%d validation error: %s", ws, seed, iss)
				}
			}
			// Check that no road cell sits surrounded on both left/right by deep lake water (a lake-damming causeway).
			// Specifically, verify zero SurfRoad/SurfGravelRoad cells inside any broad deep water basin (width > 42u).
			sw, sh := pkg.SurfaceCols(), pkg.SurfaceRows()
			W := pkg.Meta.Width
			badCells := 0
			for cy := 6; cy < sh-6; cy++ {
				for cx := 6; cx < sw-6; cx++ {
					s := pkg.Surfaces[cy*sw+cx]
					if s != SurfRoad && s != SurfGravelRoad {
						continue
					}
					deepWaterNear := 0
					for dy := -5; dy <= 5; dy += 2 {
						for dx := -5; dx <= 5; dx += 2 {
							wx, wy := (cx+dx)*2+1, (cy+dy)*2+1
							if pkg.Meta.WaterLevel-float64(pkg.Heights[wy*W+wx]) > 1.4 {
								deepWaterNear++
							}
						}
					}
					if deepWaterNear >= 24 {
						badCells++
					}
				}
			}
			if badCells > 0 {
				t.Errorf("ws=%s seed=%d: found %d road cells cutting across a deep lake basin", ws, seed, badCells)
			}
		}
	}
}

func TestNoDoubleRiverCrossingsByRoads(t *testing.T) {
	for _, ws := range []string{"rivers", "mixed"} {
		for seed := int64(1); seed <= 16; seed++ {
			p := DefaultGenerateParams("medium", "abandoned_earth", seed*37+11)
			p.WaterStyle = ws
			p.WaterAmount = 0.55
			p, _, err := resolveGenerateParams(p)
			if err != nil {
				t.Fatalf("resolveGenerateParams: %v", err)
			}
			cfg := DefaultRefineConfig(p.Name, p.Seed)
			prof := resolveBiomeProfile(p.Biome)
			rng := newRNG(p.Seed, 0x101)
			sk := buildMacroSkeleton(p, rng)
			zp := buildCadastralZones(p, sk, rng)
			planZoneGraph(&zp, p, rng)
			tf := synthesizeTerrain(&zp, p, cfg, prof, rng)
			rn := buildRoadNetwork(&zp, tf, p, cfg, rng)
			for si, sp := range rn.Splines {
				mpr, _ := countRoadRiverCrossings(sp.Points, zp.Skeleton.Rivers, tf.Heights, p.Width, p.Height, cfg.WaterLevel)
				if mpr >= 2 {
					t.Errorf("ws=%s seed=%d spline %d (tier %d, Z%d->Z%d): crossed same river %d times (expected <= 1)",
						ws, p.Seed, si, sp.Tier, sp.FromZ, sp.ToZ, mpr)
				}
			}
		}
	}
	// Also verify huge maps generate significantly wider rivers (2.5-4x wider than small/old baseline).
	pHuge := DefaultGenerateParams("huge", "abandoned_earth", 4242)
	pHuge.WaterStyle = "rivers"
	pHuge.WaterAmount = 0.60
	pHuge, _, err := resolveGenerateParams(pHuge)
	if err != nil {
		t.Fatalf("resolveGenerateParams huge: %v", err)
	}
	skHuge := buildMacroSkeleton(pHuge, newRNG(pHuge.Seed, 0x101))
	if len(skHuge.Rivers) == 0 || skHuge.Rivers[0].HalfWidth < 26.0 {
		got := 0.0
		if len(skHuge.Rivers) > 0 {
			got = skHuge.Rivers[0].HalfWidth
		}
		t.Errorf("expected wide river on huge map (HalfWidth >= 26u), got %.2f", got)
	}
}

func TestDistinctLakeShoreTypesAndBeaches(t *testing.T) {
	seenMarsh, seenSand, seenRock := 0, 0, 0
	seenMultiTypeMap := false
	for seed := int64(1); seed <= 14; seed++ {
		p := DefaultGenerateParams("medium", "abandoned_earth", seed*53+7)
		p.WaterStyle = "lakes"
		p.WaterAmount = 0.65
		p.Humidity = 0.50
		p, _, err := resolveGenerateParams(p)
		if err != nil {
			t.Fatalf("resolveGenerateParams: %v", err)
		}
		cfg := DefaultRefineConfig(p.Name, p.Seed)
		prof := resolveBiomeProfile(p.Biome)
		rng := newRNG(p.Seed, 0x101)
		sk := buildMacroSkeleton(p, rng)
		zp := buildCadastralZones(p, sk, rng)
		planZoneGraph(&zp, p, rng)
		tf := synthesizeTerrain(&zp, p, cfg, prof, rng)

		sw, sh := p.Width/mapfmt.SurfaceCellSize, p.Height/mapfmt.SurfaceCellSize
		mapTypes := map[string]bool{}
		for li, lk := range zp.Skeleton.Lakes {
			mapTypes[lk.ShoreType] = true
			switch lk.ShoreType {
			case "marsh":
				seenMarsh++
			case "sand":
				seenSand++
			case "rock":
				seenRock++
			}
			// Inspect the shoreline rim of THIS lake (nd in [0.95..1.45]):
			// NO single lake may mix sandy beach cells with marsh/swamp cells!
			maxR := math.Max(lk.RX, lk.RY)*1.9 + 36.0
			cx0 := clampInt(int((math.Min(lk.Center.X, lk.SubLobe.X)-maxR)/2), 0, sw-1)
			cx1 := clampInt(int((math.Max(lk.Center.X, lk.SubLobe.X)+maxR)/2), 0, sw-1)
			cy0 := clampInt(int((math.Min(lk.Center.Y, lk.SubLobe.Y)-maxR)/2), 0, sh-1)
			cy1 := clampInt(int((math.Max(lk.Center.Y, lk.SubLobe.Y)+maxR)/2), 0, sh-1)
			sandCnt, wetCnt, rockCnt := 0, 0, 0
			for cy := cy0; cy <= cy1; cy++ {
				wy := float64(cy*2 + 1)
				for cx := cx0; cx <= cx1; cx++ {
					pt := vec.V2(float64(cx*2+1), wy)
					nd := lakeNormalizedDist(pt, lk)
					if nd < 0.95 || nd > 1.45 {
						continue
					}
					switch tf.Surfaces[cy*sw+cx] {
					case SurfSand:
						sandCnt++
					case SurfMarsh, SurfSwamp:
						wetCnt++
					case SurfRock:
						rockCnt++
					}
				}
			}
			if sandCnt > 0 && wetCnt > 0 {
				t.Errorf("seed=%d lake %d (shoreType=%s): mixed sand (%d) and marsh/swamp (%d) on the same lake!",
					p.Seed, li, lk.ShoreType, sandCnt, wetCnt)
			}
			if lk.ShoreType == "sand" && sandCnt == 0 {
				t.Errorf("seed=%d lake %d (shoreType=sand): expected sandy beach cells, got 0", p.Seed, li)
			}
			if lk.ShoreType == "rock" && rockCnt == 0 {
				t.Errorf("seed=%d lake %d (shoreType=rock): expected rocky beach cells, got 0", p.Seed, li)
			}
		}
		if len(mapTypes) >= 2 {
			seenMultiTypeMap = true
		}

		// Verify zero direct adjacency between SurfSand and SurfMarsh/SurfSwamp anywhere on the map.
		for cy := 1; cy < sh-1; cy++ {
			for cx := 1; cx < sw-1; cx++ {
				if tf.Surfaces[cy*sw+cx] != SurfSand {
					continue
				}
				for dy := -1; dy <= 1; dy++ {
					for dx := -1; dx <= 1; dx++ {
						ns := tf.Surfaces[(cy+dy)*sw+(cx+dx)]
						if ns == SurfMarsh || ns == SurfSwamp {
							t.Fatalf("seed=%d: SurfSand directly borders SurfMarsh/SurfSwamp at (%d,%d)", p.Seed, cx, cy)
						}
					}
				}
			}
		}
	}
	t.Logf("Lake shore types at Humidity=0.50: marsh=%d, sand=%d, rock=%d, multiTypeMap=%v",
		seenMarsh, seenSand, seenRock, seenMultiTypeMap)
	if seenMarsh == 0 || seenSand == 0 || seenRock == 0 {
		t.Errorf("expected all three lake shore types at Humidity=0.50, got marsh=%d sand=%d rock=%d",
			seenMarsh, seenSand, seenRock)
	}
	if !seenMultiTypeMap {
		t.Errorf("expected at least one map with distinct lake shore types on the same map")
	}
}

// TestHydrologyAndShorelineProperties verifies cross-seed invariants across presets, water styles,
// and humidity levels: zero procedural mud, exact height<->water consistency, dry/wet separation,
// intact rocky/sandy waterlines (no green grass rim), monotonic downstream river widening,
// single-bridge road discipline, huge-map width scaling, and bit-exact seed determinism.
func TestHydrologyAndShorelineProperties(t *testing.T) {
	cases := []struct {
		preset string
		ws     string
		hum    float64
		wa     float64
		seed   int64
	}{
		{"small", "rivers", 0.50, 0.55, 1001},
		{"medium", "rivers", 0.50, 0.60, 2002},
		{"medium", "lakes", 0.50, 0.65, 219},
		{"medium", "mixed", 0.50, 0.55, 3003},
		{"medium", "mixed", 0.10, 0.55, 4004},
		{"medium", "mixed", 0.90, 0.55, 5005},
		{"huge", "rivers", 0.50, 0.65, 4242},
	}

	var smallRiverW, hugeRiverW float64

	for _, tc := range cases {
		p := DefaultGenerateParams(tc.preset, "abandoned_earth", tc.seed)
		p.WaterStyle = tc.ws
		p.Humidity = tc.hum
		p.WaterAmount = tc.wa
		p, _, err := resolveGenerateParams(p)
		if err != nil {
			t.Fatalf("%+v resolveGenerateParams: %v", tc, err)
		}
		cfg := DefaultRefineConfig(p.Name, p.Seed)
		prof := resolveBiomeProfile(p.Biome)
		rng := newRNG(p.Seed, 0x101)
		sk := buildMacroSkeleton(p, rng)
		zp := buildCadastralZones(p, sk, rng)
		planZoneGraph(&zp, p, rng)
		tf := synthesizeTerrain(&zp, p, cfg, prof, rng)
		rn := buildRoadNetwork(&zp, tf, p, cfg, rng)
		syncWaterSurfaces(tf.Heights, tf.Surfaces, p.Width, p.Height, cfg.WaterLevel, prof)

		W, H := p.Width, p.Height
		sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize

		// 1. Zero SurfMud in Abandoned Earth procedural generation & exact 4-corner height<->SurfWater parity.
		for cy := 0; cy < sh; cy++ {
			wy0, wy1 := cy*2, minInt(H-1, cy*2+1)
			for cx := 0; cx < sw; cx++ {
				wx0, wx1 := cx*2, minInt(W-1, cx*2+1)
				s := tf.Surfaces[cy*sw+cx]
				if s == SurfMud {
					t.Fatalf("%+v: unexpected SurfMud at (%d,%d)", tc, cx, cy)
				}
				hAvg := 0.25 * (float64(tf.Heights[wy0*W+wx0]) + float64(tf.Heights[wy0*W+wx1]) +
					float64(tf.Heights[wy1*W+wx0]) + float64(tf.Heights[wy1*W+wx1]))
				wantWater := hAvg < cfg.WaterLevel
				if (s == SurfWater) != wantWater {
					t.Fatalf("%+v: SurfWater mismatch at (%d,%d): surf=%d hAvg=%.3f wl=%.3f", tc, cx, cy, s, hAvg, cfg.WaterLevel)
				}
			}
		}

		// 2. Strict dry-sand vs wet-marsh/swamp non-adjacency (8-connected).
		for cy := 1; cy < sh-1; cy++ {
			for cx := 1; cx < sw-1; cx++ {
				if tf.Surfaces[cy*sw+cx] != SurfSand {
					continue
				}
				for dy := -1; dy <= 1; dy++ {
					for dx := -1; dx <= 1; dx++ {
						ns := tf.Surfaces[(cy+dy)*sw+(cx+dx)]
						if ns == SurfMarsh || ns == SurfSwamp {
							t.Fatalf("%+v: SurfSand adjacent to wet surface %d at (%d,%d)", tc, ns, cx, cy)
						}
					}
				}
			}
		}

		// 3. Rocky & sandy lakes must reach the waterline cleanly (no continuous green grass rim between beach and water).
		for li, lk := range zp.Skeleton.Lakes {
			if lk.ShoreType != "rock" && lk.ShoreType != "sand" {
				continue
			}
			wantBeach := SurfSand
			if lk.ShoreType == "rock" {
				wantBeach = SurfRock
			}
			maxR := math.Max(lk.RX, lk.RY)*1.8 + 28.0
			cx0 := clampInt(int((math.Min(lk.Center.X, lk.SubLobe.X)-maxR)/2), 1, sw-2)
			cx1 := clampInt(int((math.Max(lk.Center.X, lk.SubLobe.X)+maxR)/2), 1, sw-2)
			cy0 := clampInt(int((math.Min(lk.Center.Y, lk.SubLobe.Y)-maxR)/2), 1, sh-2)
			cy1 := clampInt(int((math.Max(lk.Center.Y, lk.SubLobe.Y)+maxR)/2), 1, sh-2)
			waterlineDry, beachMatched := 0, 0
			for cy := cy0; cy <= cy1; cy++ {
				wy := float64(cy*2 + 1)
				for cx := cx0; cx <= cx1; cx++ {
					s := tf.Surfaces[cy*sw+cx]
					if s == SurfWater || s == SurfRoad || s == SurfGravelRoad || s == SurfConcrete {
						continue
					}
					touchesWater := tf.Surfaces[cy*sw+cx-1] == SurfWater || tf.Surfaces[cy*sw+cx+1] == SurfWater ||
						tf.Surfaces[(cy-1)*sw+cx] == SurfWater || tf.Surfaces[(cy+1)*sw+cx] == SurfWater
					if !touchesWater {
						continue
					}
					pt := vec.V2(float64(cx*2+1), wy)
					if lakeNormalizedDist(pt, lk) > 1.28 {
						continue
					}
					waterlineDry++
					if s == wantBeach {
						beachMatched++
					}
				}
			}
			if waterlineDry >= 12 && float64(beachMatched)/float64(waterlineDry) < 0.80 {
				t.Errorf("%+v lake %d (%s): only %d/%d (%.0f%%) immediate waterline cells match beach surface (want >=80%%)",
					tc, li, lk.ShoreType, beachMatched, waterlineDry, 100*float64(beachMatched)/float64(waterlineDry))
			}
		}

		// 4. River width profile widens upstream -> downstream & no road crosses any river more than once.
		for ri, rv := range zp.Skeleton.Rivers {
			if len(rv.HalfWidths) >= 2 && rv.HalfWidths[len(rv.HalfWidths)-1]+1e-6 < rv.HalfWidths[0] {
				t.Errorf("%+v river %d narrowed downstream: %.2f -> %.2f", tc, ri, rv.HalfWidths[0], rv.HalfWidths[len(rv.HalfWidths)-1])
			}
		}
		if tc.preset == "small" && len(zp.Skeleton.Rivers) > 0 {
			smallRiverW = zp.Skeleton.Rivers[0].HalfWidth
		}
		if tc.preset == "huge" && len(zp.Skeleton.Rivers) > 0 {
			hugeRiverW = zp.Skeleton.Rivers[0].HalfWidth
		}
		for si, sp := range rn.Splines {
			if mpr, _ := countRoadRiverCrossings(sp.Points, zp.Skeleton.Rivers, tf.Heights, W, H, cfg.WaterLevel); mpr >= 2 {
				t.Errorf("%+v spline %d (tier %d): crossed same river %d times", tc, si, sp.Tier, mpr)
			}
		}
	}

	if smallRiverW > 0 && hugeRiverW < smallRiverW*2.2 {
		t.Errorf("expected huge river (>=2.2x small), got small=%.2f huge=%.2f", smallRiverW, hugeRiverW)
	}

	// 5. Determinism: identical seed + params yield bit-identical heights and surfaces.
	pDet := DefaultGenerateParams("small", "abandoned_earth", 7777)
	pDet.WaterStyle = "mixed"
	pDet.CandidateBudget = 1
	cfgDet := DefaultRefineConfig(pDet.Name, pDet.Seed)
	pkgA, _, err := GenerateMap(pDet, cfgDet)
	if err != nil {
		t.Fatalf("GenerateMap A: %v", err)
	}
	pkgB, _, err := GenerateMap(pDet, cfgDet)
	if err != nil {
		t.Fatalf("GenerateMap B: %v", err)
	}
	if !bytes.Equal(pkgA.Surfaces, pkgB.Surfaces) {
		t.Errorf("determinism violation: Surfaces differ for identical seed")
	}
	for i := range pkgA.Heights {
		if pkgA.Heights[i] != pkgB.Heights[i] {
			t.Fatalf("determinism violation: Heights[%d] %.6f != %.6f", i, pkgA.Heights[i], pkgB.Heights[i])
		}
	}
}
