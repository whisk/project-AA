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
		{SurfDirtRoad, "dirt_road"},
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
		{SurfDirtRoad, "dirt_road"},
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
		{SurfDirtRoad, "dirt_road"},
		{SurfMarsh, "marsh"},
		{SurfConcrete, "concrete"},
		{SurfScorched, "scorched"},
	} {
		if counts[req.id] == 0 {
			t.Errorf("expected surface %s (id=%d), got 0 cells", req.name, req.id)
		}
	}

	// 2. Procedural generator produces Abandoned Earth roads, dirt roads, concrete plazas, and organic marsh/sand.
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
		if c[SurfRoad] == 0 || c[SurfDirtRoad] == 0 || c[SurfConcrete] == 0 {
			t.Errorf("expected road, dirt_road, and concrete on generated abandoned_earth map (got road=%d dirt=%d concrete=%d)",
				c[SurfRoad], c[SurfDirtRoad], c[SurfConcrete])
		}
		if c[SurfMarsh]+c[SurfSand] == 0 {
			t.Errorf("expected organic marsh/sand on generated abandoned_earth map")
		}
		if c[SurfScorched] == 0 || c[SurfRubble] == 0 {
			t.Errorf("expected battle scorched/rubble on generated abandoned_earth map (got scorched=%d rubble=%d)",
				c[SurfScorched], c[SurfRubble])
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

	// 2. Humidity: 0.0 (sandy) vs 0.5 (mostly green grass) vs 1.0 (marshes).
	t.Run("humidity", func(t *testing.T) {
		runHum := func(h float64) map[uint8]int {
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
			return countSurfs(pkg)
		}
		cDry := runHum(0.0)
		cNorm := runHum(0.5)
		cWet := runHum(1.0)
		if cDry[SurfSand] <= cNorm[SurfSand]*2 {
			t.Errorf("expected Humidity=0.0 to be much sandier than 0.5 (dry=%d, norm=%d)", cDry[SurfSand], cNorm[SurfSand])
		}
		if cWet[SurfMarsh]+cWet[SurfMud] <= (cNorm[SurfMarsh]+cNorm[SurfMud])*2 {
			t.Errorf("expected Humidity=1.0 to be much marshier than 0.5 (wet=%d, norm=%d)",
				cWet[SurfMarsh]+cWet[SurfMud], cNorm[SurfMarsh]+cNorm[SurfMud])
		}
		if cNorm[SurfGround] <= cNorm[SurfSand]+cNorm[SurfMarsh] {
			t.Errorf("expected Humidity=0.5 to be mostly green ground (ground=%d, sand=%d, marsh=%d)",
				cNorm[SurfGround], cNorm[SurfSand], cNorm[SurfMarsh])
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
				} else if o.Type == "ruin" {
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
	p.TreeAmount = 0.55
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
		"building": true, "ruin": true, "wall": true, "fence": true,
		"tank_trap": true, "rock": true, "boulder": true,
	}
	var buildings []obb2D
	for _, o := range pkg.Meta.Obstacles {
		if !allowed[o.Type] {
			t.Errorf("unexpected non-destructible obstacle type %q", o.Type)
		}
		if o.Type == "building" || o.Type == "ruin" {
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
