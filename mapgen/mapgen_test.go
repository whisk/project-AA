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

	// 2. Procedural generator produces concrete pads, paved highways, dirt flank tracks, and organic shores/lava margins.
	t.Run("procedural_temperate", func(t *testing.T) {
		params := DefaultGenerateParams("medium", "temperate", 7)
		_, pkg, issues, err := GenerateMap(params, DefaultRefineConfig(params.Name, 7))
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
			t.Errorf("expected road, dirt_road, and concrete on generated temperate map (got road=%d dirt=%d concrete=%d)",
				c[SurfRoad], c[SurfDirtRoad], c[SurfConcrete])
		}
		if c[SurfMarsh]+c[SurfSand] == 0 {
			t.Errorf("expected organic marsh/sand shoreline on generated temperate map")
		}
	})

	t.Run("procedural_volcanic", func(t *testing.T) {
		params := DefaultGenerateParams("medium", "volcanic", 11)
		_, pkg, issues, err := GenerateMap(params, DefaultRefineConfig(params.Name, 11))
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
		if c[SurfLava] == 0 || c[SurfScorched] == 0 || c[SurfConcrete] == 0 {
			t.Errorf("expected lava, scorched, and concrete on generated volcanic map (got lava=%d scorched=%d concrete=%d)",
				c[SurfLava], c[SurfScorched], c[SurfConcrete])
		}
	})
}

func TestGeneratorHQEdgeSpreadAndDefaultRot180(t *testing.T) {
	def := DefaultGenerateParams("medium", "temperate", 1)
	if def.Symmetry != mapfmt.SymmetryRot180 {
		t.Fatalf("expected default symmetry to be rot180, got %s", def.Symmetry)
	}

	// 1. mirror-x: HQ 0 spans top, middle, and bottom along the west edge; HQ 1 mirrors across X.
	minY, maxY := 1e9, -1e9
	for seed := int64(1); seed <= 30; seed++ {
		p := DefaultGenerateParams("medium", "temperate", seed)
		p.Symmetry = mapfmt.SymmetryMirrorX
		sk, err := GenerateSketch(p)
		if err != nil {
			t.Fatalf("mirror-x seed %d: %v", seed, err)
		}
		exp, err := sk.Expand()
		if err != nil {
			t.Fatalf("Expand: %v", err)
		}
		var hqs []mapfmt.SketchMarker
		for _, m := range exp.Markers {
			if m.Kind == mapfmt.MarkerHQ {
				hqs = append(hqs, m)
			}
		}
		if len(hqs) != 2 {
			t.Fatalf("expected 2 HQs, got %d", len(hqs))
		}
		fullCols := exp.Width / exp.CellSize
		fullRows := exp.Height / exp.CellSize
		if hqs[0].Col > 4 {
			t.Fatalf("mirror-x HQ0 not near west edge: col=%d", hqs[0].Col)
		}
		if hqs[1].Col != fullCols-1-hqs[0].Col || hqs[1].Row != hqs[0].Row {
			t.Fatalf("mirror-x HQ1 not mirrored: hq0=%+v hq1=%+v", hqs[0], hqs[1])
		}
		fracY := float64(hqs[0].Row) / float64(fullRows-1)
		if fracY < minY {
			minY = fracY
		}
		if fracY > maxY {
			maxY = fracY
		}
	}
	if minY > 0.22 || maxY < 0.78 {
		t.Fatalf("expected mirror-x HQ0 to span top-to-bottom west edge, got fracY [%.2f..%.2f]", minY, maxY)
	}

	// 2. rot180 (default): HQs spawn around the full perimeter (west, north, south) and rotate 180 deg.
	sawWest, sawNorth, sawSouth := false, false, false
	for seed := int64(1); seed <= 40; seed++ {
		p := DefaultGenerateParams("medium", "temperate", seed)
		sk, err := GenerateSketch(p)
		if err != nil {
			t.Fatalf("rot180 seed %d: %v", seed, err)
		}
		exp, err := sk.Expand()
		if err != nil {
			t.Fatalf("Expand: %v", err)
		}
		var hqs []mapfmt.SketchMarker
		for _, m := range exp.Markers {
			if m.Kind == mapfmt.MarkerHQ {
				hqs = append(hqs, m)
			}
		}
		if len(hqs) != 2 {
			t.Fatalf("expected 2 HQs, got %d", len(hqs))
		}
		fullCols := exp.Width / exp.CellSize
		fullRows := exp.Height / exp.CellSize
		if hqs[1].Col != fullCols-1-hqs[0].Col || hqs[1].Row != fullRows-1-hqs[0].Row {
			t.Fatalf("rot180 HQ1 not 180-deg opposite: hq0=%+v hq1=%+v", hqs[0], hqs[1])
		}
		if hqs[0].Col <= 4 {
			sawWest = true
		}
		if hqs[0].Row <= 4 {
			sawNorth = true
		}
		if hqs[0].Row >= fullRows-5 {
			sawSouth = true
		}
	}
	if !sawWest || !sawNorth || !sawSouth {
		t.Fatalf("expected rot180 HQ0 to cover west/north/south edges (sawWest=%v sawNorth=%v sawSouth=%v)", sawWest, sawNorth, sawSouth)
	}

	// 3. mirror-y: HQ 0 spans west-to-east along the north edge; HQ 1 mirrors across Y.
	minX, maxX := 1e9, -1e9
	for seed := int64(1); seed <= 25; seed++ {
		p := DefaultGenerateParams("medium", "temperate", seed)
		p.Symmetry = mapfmt.SymmetryMirrorY
		sk, err := GenerateSketch(p)
		if err != nil {
			t.Fatalf("mirror-y seed %d: %v", seed, err)
		}
		exp, err := sk.Expand()
		if err != nil {
			t.Fatalf("Expand: %v", err)
		}
		var hqs []mapfmt.SketchMarker
		for _, m := range exp.Markers {
			if m.Kind == mapfmt.MarkerHQ {
				hqs = append(hqs, m)
			}
		}
		fullCols := exp.Width / exp.CellSize
		fullRows := exp.Height / exp.CellSize
		if hqs[0].Row > 4 {
			t.Fatalf("mirror-y HQ0 not near north edge: row=%d", hqs[0].Row)
		}
		if hqs[1].Row != fullRows-1-hqs[0].Row || hqs[1].Col != hqs[0].Col {
			t.Fatalf("mirror-y HQ1 not mirrored: hq0=%+v hq1=%+v", hqs[0], hqs[1])
		}
		fracX := float64(hqs[0].Col) / float64(fullCols-1)
		if fracX < minX {
			minX = fracX
		}
		if fracX > maxX {
			maxX = fracX
		}
	}
	if minX > 0.25 || maxX < 0.75 {
		t.Fatalf("expected mirror-y HQ0 to span west-to-east north edge, got fracX [%.2f..%.2f]", minX, maxX)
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

		// 2. Bit-exact global symmetry for rot180 / mirror-x.
		if env.hasGlobalSym {
			for idx := 0; idx < sw*sh; idx++ {
				sIdx := env.symCellIdx(idx)
				want := env.twinSec[grid[idx]]
				if grid[sIdx] != want {
					t.Fatalf("%s: SectorGrid symmetry mismatch at cell (%d,%d): got %d, want %d",
						label, sIdx%sw, sIdx/sw, grid[sIdx], want)
				}
			}
		}

		// 3. Zero interior road 90-degree turns (no road boxes or diagonal road staircasing!).
		_, _, seams := env.extractBoundaryGraph(grid)
		vw := env.vw
		for _, sm := range seams {
			for i := 1; i+1 < len(sm.pts); i++ {
				vPrev, vCur, vNext := sm.pts[i-1], sm.pts[i], sm.pts[i+1]
				x0, y0 := vPrev%vw, vPrev/vw
				x1, y1 := vCur%vw, vCur/vw
				x2, y2 := vNext%vw, vNext/vw
				if (x1-x0 == x2-x1) && (y1-y0 == y2-y1) {
					continue // collinear straight step
				}
				cA1, cA2 := env.edgeAdjCells(vPrev, vCur)
				cB1, cB2 := env.edgeAdjCells(vCur, vNext)
				inRoadA := cA1 >= 0 && cA2 >= 0 && env.cellRoad[cA1] && env.cellRoad[cA2]
				inRoadB := cB1 >= 0 && cB2 >= 0 && env.cellRoad[cB1] && env.cellRoad[cB2]
				if inRoadA && inRoadB {
					t.Errorf("%s: border makes a 90-degree turn inside a road at corner (%d,%d)", label, x1, y1)
				}
			}
		}
	}

	for _, seed := range []int64{7, 19} {
		p := DefaultGenerateParams("medium", "temperate", seed)
		p.Symmetry = mapfmt.SymmetryRot180
		cfg := DefaultRefineConfig(p.Name, seed)
		_, pkg, issues, err := GenerateMap(p, cfg)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		for _, iss := range issues {
			if iss.Severity == "error" {
				t.Fatalf("seed %d error: %s", seed, iss)
			}
		}
		checkPkgBorders(t, "rot180", pkg, mapfmt.SymmetryRot180, cfg)
	}

	pkgMain, err := mapfmt.ReadPackage(filepath.Join("..", "data", "files", "maps", "phase2_main"))
	if err != nil {
		t.Fatalf("ReadPackage(phase2_main): %v", err)
	}
	checkPkgBorders(t, "phase2_main", pkgMain, mapfmt.SymmetryMirrorX, DefaultRefineConfig("phase2_main", pkgMain.Meta.Seed))
}

func TestGeneratorHybridSymmetryAndCentralZones(t *testing.T) {
	// Test across the full 1 .. 50% central asymmetric zone range.
	for idx, wantCenter := range []int{1, 3, 4, 6} {
		seed := int64(11 + idx*6)
		p := DefaultGenerateParams("medium", "temperate", seed)
		p.Symmetry = mapfmt.SymmetryHybrid
		p.CenterZones = wantCenter
		cfg := DefaultRefineConfig(p.Name, seed)

		sk, pkg, issues, err := GenerateMap(p, cfg)
		if err != nil {
			t.Fatalf("wantCenter=%d: GenerateMap: %v", wantCenter, err)
		}
		for _, iss := range issues {
			if iss.Severity == "error" {
				t.Fatalf("wantCenter=%d validation error: %s", wantCenter, iss)
			}
		}

		// Verify center_box round-trips through Sketch.Write -> ParseSketch.
		var buf bytes.Buffer
		if err := sk.Write(&buf); err != nil {
			t.Fatalf("Sketch.Write: %v", err)
		}
		reparsed, err := mapfmt.ParseSketch(&buf)
		if err != nil {
			t.Fatalf("ParseSketch(hybrid): %v", err)
		}
		if reparsed.Symmetry != mapfmt.SymmetryHybrid || reparsed.CenterBox != sk.CenterBox {
			t.Fatalf("hybrid CenterBox round-trip mismatch: got %s %v, want %v", reparsed.Symmetry, reparsed.CenterBox, sk.CenterBox)
		}

		sw, sh := pkg.SurfaceCols(), pkg.SurfaceRows()
		sScale := sk.CellSize / mapfmt.SurfaceCellSize
		hx0, hy0 := sk.CenterBox[0]*sScale, sk.CenterBox[1]*sScale
		hx1, hy1 := sk.CenterBox[2]*sScale, sk.CenterBox[3]*sScale

		isCenterSec := make(map[int16]bool)
		isOuterSec := make(map[int16]bool)
		for _, s := range pkg.Meta.Sectors {
			cx := clampInt(int(s.CenterPos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
			cy := clampInt(int(s.CenterPos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
			if cx >= hx0 && cx < hx1 && cy >= hy0 && cy < hy1 {
				isCenterSec[int16(s.ID)] = true
			} else {
				isOuterSec[int16(s.ID)] = true
			}
		}

		// 1. Central asymmetric area must own its own distinct zones (1 to 50% of total zones).
		if len(isCenterSec) != wantCenter {
			t.Errorf("wantCenter=%d: got %d central zones, want %d", wantCenter, len(isCenterSec), wantCenter)
		}
		if len(isCenterSec) < 1 || len(isCenterSec)*2 > len(pkg.Meta.Sectors) {
			t.Errorf("central zones %d outside [1 .. 50%%] of total zones %d", len(isCenterSec), len(pkg.Meta.Sectors))
		}

		// 2. Strict domain separation: every cell inside HBox belongs to a central zone; every cell outside belongs to an outer zone.
		for cy := 0; cy < sh; cy++ {
			for cx := 0; cx < sw; cx++ {
				sid := pkg.SectorGrid[cy*sw+cx]
				inBox := cx >= hx0 && cx < hx1 && cy >= hy0 && cy < hy1
				if inBox && !isCenterSec[sid] {
					t.Fatalf("wantCenter=%d: outer sector %d leaked inside CenterBox at (%d,%d)", wantCenter, sid, cx, cy)
				}
				if !inBox && !isOuterSec[sid] {
					t.Fatalf("wantCenter=%d: central sector %d leaked outside CenterBox at (%d,%d)", wantCenter, sid, cx, cy)
				}
			}
		}

		// 3. Outer ring must be 100% bit-for-bit rot180-symmetric in zone layout!
		twin := make(map[int16]int16)
		for cy := 0; cy < sh; cy++ {
			for cx := 0; cx < sw; cx++ {
				if cx >= hx0 && cx < hx1 && cy >= hy0 && cy < hy1 {
					continue
				}
				s0 := pkg.SectorGrid[cy*sw+cx]
				s1 := pkg.SectorGrid[(sh-1-cy)*sw+(sw-1-cx)]
				if prev, ok := twin[s0]; ok && prev != s1 {
					t.Fatalf("wantCenter=%d: outer zone %d is not rot180-symmetric at (%d,%d) (mapped to both %d and %d)",
						wantCenter, s0, cx, cy, prev, s1)
				}
				twin[s0] = s1
			}
		}

		// 4. When >= 2 central zones exist, the central zone layout itself must be genuinely asymmetric (not rot180-symmetric).
		if wantCenter >= 2 {
			centerTwin := make(map[int16]int16)
			isRotSym := true
			for cy := hy0; cy < hy1 && isRotSym; cy++ {
				for cx := hx0; cx < hx1; cx++ {
					s0 := pkg.SectorGrid[cy*sw+cx]
					s1 := pkg.SectorGrid[(sh-1-cy)*sw+(sw-1-cx)]
					if prev, ok := centerTwin[s0]; ok && prev != s1 {
						isRotSym = false
						break
					}
					centerTwin[s0] = s1
				}
			}
			if isRotSym {
				t.Errorf("wantCenter=%d: expected asymmetric central zone subdivision, but central SectorGrid was rot180-symmetric", wantCenter)
			}
		}

		// 5. Verify central prize presence (contested central factory and/or prize abandoned vehicle inside CenterBox).
		hasPrize := false
		for _, f := range pkg.Meta.Factories {
			cx := int(f.Pos.X) / mapfmt.SurfaceCellSize
			cy := int(f.Pos.Y) / mapfmt.SurfaceCellSize
			if cx >= hx0 && cx < hx1 && cy >= hy0 && cy < hy1 {
				hasPrize = true
				break
			}
		}
		for _, v := range pkg.Meta.AbandonedVehicles {
			cx := int(v.Pos.X) / mapfmt.SurfaceCellSize
			cy := int(v.Pos.Y) / mapfmt.SurfaceCellSize
			if cx >= hx0 && cx < hx1 && cy >= hy0 && cy < hy1 {
				hasPrize = true
				break
			}
		}
		if !hasPrize {
			t.Errorf("wantCenter=%d: expected central prize factory or abandoned vehicle inside CenterBox", wantCenter)
		}
	}
}
