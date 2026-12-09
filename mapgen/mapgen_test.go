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

func TestGeneratorPresets50Seeds(t *testing.T) {
	seedsPerPreset := 50
	if testing.Short() {
		seedsPerPreset = 10
	}
	presets := []string{"small", "medium", "large", "huge"}
	biomes := []string{"temperate", "desert", "arctic", "volcanic", "zstyle"}
	syms := []mapfmt.Symmetry{mapfmt.SymmetryMirrorX, mapfmt.SymmetryRot180}

	for _, preset := range presets {
		preset := preset
		t.Run(preset, func(t *testing.T) {
			t.Parallel()
			var maxElapsed time.Duration
			for seed := int64(1); seed <= int64(seedsPerPreset); seed++ {
				params := DefaultGenerateParams(preset, biomes[int(seed)%len(biomes)], seed)
				params.Symmetry = syms[int(seed)%len(syms)]
				cfg := DefaultRefineConfig(params.Name, seed)

				start := time.Now()
				_, pkg, issues, err := GenerateMap(params, cfg)
				elapsed := time.Since(start)
				if elapsed > maxElapsed {
					maxElapsed = elapsed
				}
				if err != nil {
					t.Fatalf("preset=%s seed=%d sym=%s: GenerateMap error: %v", preset, seed, params.Symmetry, err)
				}
				if elapsed > 10*time.Second {
					t.Errorf("preset=%s seed=%d took %v (> 10s limit)", preset, seed, elapsed)
				}
				for _, iss := range issues {
					if iss.Severity == "error" {
						t.Fatalf("preset=%s seed=%d sym=%s biome=%s validation error: %s",
							preset, seed, params.Symmetry, params.Biome, iss)
					}
					if strings.Contains(iss.Message, "asymmetric") {
						t.Fatalf("preset=%s seed=%d sym=%s symmetry warning: %s",
							preset, seed, params.Symmetry, iss)
					}
				}
				if len(pkg.Meta.HQs) != 2 {
					t.Fatalf("preset=%s seed=%d: expected 2 HQs, got %d", preset, seed, len(pkg.Meta.HQs))
				}

				// Determinism check on first 2 seeds per preset.
				if seed <= 2 {
					_, pkg2, _, err := GenerateMap(params, cfg)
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
	params := DefaultGenerateParams("small", "temperate", 17)
	cfg := DefaultRefineConfig("roundtrip", 17)
	origSketch, pkg1, issues1, err := GenerateMap(params, cfg)
	if err != nil {
		t.Fatalf("GenerateMap: %v", err)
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
}
