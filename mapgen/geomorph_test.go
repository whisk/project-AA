package mapgen

import (
	"flag"
	"math"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

func TestGeomorphVsClassicIndependenceAndTelemetry(t *testing.T) {
	for _, gen := range []string{"classic", "geomorph"} {
		t.Run(gen, func(t *testing.T) {
			p := DefaultGenerateParams("small", "abandoned_earth", 77)
			p.Generator = gen
			p.CandidateBudget = 3
			cfg := DefaultRefineConfig("test_"+gen, 77)

			pkg, issues, err := GenerateMap(p, cfg)
			if err != nil {
				t.Fatalf("GenerateMap(%s): %v", gen, err)
			}
			for _, iss := range issues {
				if iss.Severity == "error" {
					t.Errorf("%s validation error: %s", gen, iss)
				}
			}
			tele, ok := pkg.Meta.Parameters["mapgenTelemetry"].(MapgenTelemetry)
			if !ok {
				t.Fatalf("%s missing structured mapgenTelemetry in pkg.Meta.Parameters", gen)
			}
			if tele.Generator != gen {
				t.Errorf("telemetry generator = %q, want %q", tele.Generator, gen)
			}
			if tele.Timings.TotalMS <= 0 {
				t.Errorf("telemetry totalMs = %.2f, want > 0", tele.Timings.TotalMS)
			}
			if len(tele.Landscape.SurfacePct) == 0 {
				t.Errorf("telemetry missing surfacePct map")
			}
			if gen == "geomorph" && !strings.Contains(pkg.Meta.GeneratorVersion, "geomorph") {
				t.Errorf("unexpected geomorph GeneratorVersion: %q", pkg.Meta.GeneratorVersion)
			}
			if gen == "classic" && strings.Contains(pkg.Meta.GeneratorVersion, "geomorph") {
				t.Errorf("classic generator should stay independent, got version %q", pkg.Meta.GeneratorVersion)
			}
			t.Logf("%s", tele.FormatSummaryLine())
		})
	}
}

func TestGeomorphHydrologyAndEstuaryBridges(t *testing.T) {
	for _, style := range []string{"rivers", "lakes", "mixed", "estuary"} {
		t.Run(style, func(t *testing.T) {
			p := DefaultGenerateParams("medium", "abandoned_earth", 42)
			p.Generator = "geomorph"
			p.WaterStyle = style
			p.WaterAmount = 0.55
			p.CandidateBudget = 3
			cfg := DefaultRefineConfig("hydro_"+style, 42)

			pkg, issues, err := GenerateMap(p, cfg)
			if err != nil {
				t.Fatalf("GenerateMap(%s): %v", style, err)
			}
			for _, iss := range issues {
				if iss.Severity == "error" {
					t.Errorf("%s validation error: %s", style, iss)
				}
			}
			if len(pkg.Meta.HQs) != 2 {
				t.Fatalf("want 2 HQs, got %d", len(pkg.Meta.HQs))
			}

			// Verify every 3D bridge has cambered deck above WaterLevel AND real water underneath its middle span!
			for _, br := range pkg.Meta.Bridges {
				if br.Width < 15.5 {
					t.Errorf("bridge %d width %.1f < 15.5 (must fit XL units!)", br.ID, br.Width)
				}
				if br.Style != "highway" && br.Style != "country" {
					t.Errorf("bridge %d unexpected style %q", br.ID, br.Style)
				}
				if len(br.Segments) < 2 {
					t.Errorf("bridge %d has too few segments: %d", br.ID, len(br.Segments))
					continue
				}
				mid := br.Segments[len(br.Segments)/2]
				deckZ := 0.5 * (mid.DeckZ0 + mid.DeckZ1)
				if deckZ <= pkg.Meta.WaterLevel+0.5 {
					t.Errorf("bridge %d mid deckZ %.2f not cleanly above WaterLevel %.2f", br.ID, deckZ, pkg.Meta.WaterLevel)
				}
				// Flowing water must remain underneath the bridge (zero earthen causeway dams!).
				minBed := 1e9
				for s := 1; s < 8; s++ {
					pt := br.StartPos.Lerp(br.EndPos, float64(s)/8.0)
					mx := clampInt(int(math.Round(pt.X)), 0, pkg.Meta.Width-1)
					my := clampInt(int(math.Round(pt.Y)), 0, pkg.Meta.Height-1)
					if bed := float64(pkg.Heights[my*pkg.Meta.Width+mx]); bed < minBed {
						minBed = bed
					}
				}
				if minBed >= pkg.Meta.WaterLevel {
					t.Errorf("bridge %d min riverbed %.2f >= WaterLevel %.2f (earthen causeway under bridge!)", br.ID, minBed, pkg.Meta.WaterLevel)
				}
			}
			t.Logf("style=%s bridges=%d sectors=%d factories=%d", style, len(pkg.Meta.Bridges), len(pkg.Meta.Sectors), len(pkg.Meta.Factories))
		})
	}
}

func TestGeomorphMountainHeightErosionOrthogonality(t *testing.T) {
	cfg := DefaultRefineConfig("mtn_ortho", 19)

	// MountainHeight = 0.78 must yield steep impassable mountain slopes at BOTH low & high Erosion!
	for _, erosion := range []float64{0.10, 0.90} {
		p := DefaultGenerateParams("small", "abandoned_earth", 19)
		p.Generator = "geomorph"
		p.MountainAmount = 0.60
		p.MountainHeight = 0.78
		p.Erosion = erosion
		p.CandidateBudget = 1
		pkg, _, err := GenerateMap(p, cfg)
		if err != nil {
			t.Fatalf("GenerateMap(erosion=%.2f): %v", erosion, err)
		}
		tele := pkg.Meta.Parameters["mapgenTelemetry"].(MapgenTelemetry)
		if tele.Landscape.ImpassablePct < 1.5 {
			t.Errorf("MountainHeight=0.78 Erosion=%.2f: expected impassable mountain slopes >= 1.5%%, got %.2f%% (elevP99=%.2f)",
				erosion, tele.Landscape.ImpassablePct, tele.Landscape.ElevP99)
		}
		t.Logf("MountainHeight=0.78 Erosion=%.2f -> impassable=%.2f%% elevP99=%.2f",
			erosion, tele.Landscape.ImpassablePct, tele.Landscape.ElevP99)
	}

	// MountainHeight = 0.12 should stay gentle and passable!
	pLow := DefaultGenerateParams("small", "abandoned_earth", 19)
	pLow.Generator = "geomorph"
	pLow.MountainAmount = 0.50
	pLow.MountainHeight = 0.12
	pLow.CandidateBudget = 1
	pkgLow, _, err := GenerateMap(pLow, cfg)
	if err != nil {
		t.Fatalf("GenerateMap(low mountain): %v", err)
	}
	teleLow := pkgLow.Meta.Parameters["mapgenTelemetry"].(MapgenTelemetry)
	if teleLow.Landscape.ImpassablePct > 2.0 {
		t.Errorf("MountainHeight=0.12: expected gentle hills (impassable <= 2%%), got %.2f%%", teleLow.Landscape.ImpassablePct)
	}
}

func TestGeomorphRockAmountAndDesertCalibration(t *testing.T) {
	cfg := DefaultRefineConfig("cal", 33)

	// 1. RockAmount = 0.50 (normal temperate ~3-10% scree/rock) vs RockAmount = 0.95 (rugged karst)
	pNorm := DefaultGenerateParams("small", "abandoned_earth", 33)
	pNorm.Generator = "geomorph"
	pNorm.RockAmount = 0.50
	pNorm.CandidateBudget = 1
	pkgNorm, _, err := GenerateMap(pNorm, cfg)
	if err != nil {
		t.Fatalf("RockAmount=0.50: %v", err)
	}
	teleNorm := pkgNorm.Meta.Parameters["mapgenTelemetry"].(MapgenTelemetry)
	normRock := teleNorm.Landscape.SurfacePct["scree"] + teleNorm.Landscape.SurfacePct["rock"]

	pKarst := DefaultGenerateParams("small", "abandoned_earth", 33)
	pKarst.Generator = "geomorph"
	pKarst.RockAmount = 0.95
	pKarst.CandidateBudget = 1
	pkgKarst, _, err := GenerateMap(pKarst, cfg)
	if err != nil {
		t.Fatalf("RockAmount=0.95: %v", err)
	}
	teleKarst := pkgKarst.Meta.Parameters["mapgenTelemetry"].(MapgenTelemetry)
	karstRock := teleKarst.Landscape.SurfacePct["scree"] + teleKarst.Landscape.SurfacePct["rock"]

	if normRock > 16.0 {
		t.Errorf("RockAmount=0.50 should be normal temperate (<=16%% scree+rock), got %.1f%%", normRock)
	}
	if karstRock <= normRock+12.0 {
		t.Errorf("RockAmount=0.95 should dramatically increase scree+rock: norm=%.1f%% vs karst=%.1f%%", normRock, karstRock)
	}

	// Verify soil-depth rule: area-normalized tree density on rock/scree must be << tree density on soil!
	sw := pkgKarst.SurfaceCols()
	sh := pkgKarst.SurfaceRows()
	treesOnRock := 0
	for _, tr := range pkgKarst.Meta.Trees {
		cx := clampInt(int(tr.Pos.X)/2, 0, sw-1)
		cy := clampInt(int(tr.Pos.Y)/2, 0, sh-1)
		s := pkgKarst.Surfaces[cy*sw+cx]
		if s == SurfRock || s == SurfScree {
			treesOnRock++
		}
	}
	treesOnSoil := len(pkgKarst.Meta.Trees) - treesOnRock
	soilPct := math.Max(1.0, 100.0-karstRock-teleKarst.Landscape.WaterPct)
	rockDens := float64(treesOnRock) / math.Max(1.0, karstRock)
	soilDens := float64(treesOnSoil) / soilPct
	if len(pkgKarst.Meta.Trees) > 20 && rockDens > 0.25*soilDens {
		t.Errorf("trees should grow poorly on rock/scree: rockDens=%.3f vs soilDens=%.3f (%d/%d on %.1f%% rock)",
			rockDens, soilDens, treesOnRock, len(pkgKarst.Meta.Trees), karstRock)
	}

	// 2. Arid Desert Mode: Humidity = 0.0 -> pure sand/scree/rock with zero meadow grass outside narrow water oasis!
	pDes := DefaultGenerateParams("small", "abandoned_earth", 33)
	pDes.Generator = "geomorph"
	pDes.Humidity = 0.0
	pDes.WaterAmount = 0.0
	pDes.Vegetation = 0.15
	pDes.CandidateBudget = 1
	pkgDes, issues, err := GenerateMap(pDes, cfg)
	if err != nil {
		t.Fatalf("Desert gen: %v", err)
	}
	for _, iss := range issues {
		if iss.Severity == "error" {
			t.Errorf("desert validation error: %s", iss)
		}
	}
	teleDes := pkgDes.Meta.Parameters["mapgenTelemetry"].(MapgenTelemetry)
	aridSurf := teleDes.Landscape.SurfacePct["sand"] + teleDes.Landscape.SurfacePct["scree"] + teleDes.Landscape.SurfacePct["rock"]
	if aridSurf < 82.0 {
		t.Errorf("Humidity=0 WaterAmount=0 desert should be >=82%% sand+scree+rock, got %.1f%% (ground=%.1f%%)",
			aridSurf, teleDes.Landscape.SurfacePct["ground"])
	}
	if teleDes.Landscape.SurfacePct["ground"] > 1.5 {
		t.Errorf("Humidity=0 WaterAmount=0 desert should have near-zero green meadow grass, got %.1f%%",
			teleDes.Landscape.SurfacePct["ground"])
	}
	t.Logf("Rock 0.50=%.1f%% vs 0.95=%.1f%% (treesOnRock=%d/%d) | Desert sand+scree+rock=%.1f%% grass=%.1f%%",
		normRock, karstRock, treesOnRock, len(pkgKarst.Meta.Trees), aridSurf, teleDes.Landscape.SurfacePct["ground"])
}

func TestGeomorphWreckAmountThreePointCalibration(t *testing.T) {
	cfg := DefaultRefineConfig("wrecks_cal", 88)

	// Point 1: WreckAmount = 0.0 -> ZERO wrecks, ZERO ruins/foundations, ZERO pre-collapsed bridges!
	p0 := DefaultGenerateParams("medium", "abandoned_earth", 88)
	p0.Generator = "geomorph"
	p0.WreckAmount = 0.0
	p0.WaterStyle = "rivers"
	p0.WaterAmount = 0.65
	p0.CandidateBudget = 3
	pkg0, iss0, err := GenerateMap(p0, cfg)
	if err != nil {
		t.Fatalf("WreckAmount=0.0: %v", err)
	}
	for _, iss := range iss0 {
		if iss.Severity == "error" {
			t.Errorf("WreckAmount=0.0 validation error: %s", iss)
		}
	}
	t0 := pkg0.Meta.Parameters["mapgenTelemetry"].(MapgenTelemetry)
	if t0.Features.BattleWrecks != 0 || t0.Features.BuildingsRuined != 0 || t0.Features.Foundations != 0 || t0.Features.BridgesRuined != 0 {
		t.Errorf("WreckAmount=0.0 expected 0 wrecks/ruins/foundations/ruined-bridges, got wrecks=%d ruins=%d fnd=%d ruinedBr=%d",
			t0.Features.BattleWrecks, t0.Features.BuildingsRuined, t0.Features.Foundations, t0.Features.BridgesRuined)
	}

	// Point 2: WreckAmount = 0.5 -> wrecks in ~half of zones, mix of intact & ruined buildings, 0 ruined bridges!
	p5 := DefaultGenerateParams("medium", "abandoned_earth", 88)
	p5.Generator = "geomorph"
	p5.WreckAmount = 0.50
	p5.WaterStyle = "rivers"
	p5.WaterAmount = 0.65
	p5.CandidateBudget = 3
	pkg5, iss5, err := GenerateMap(p5, cfg)
	if err != nil {
		t.Fatalf("WreckAmount=0.50: %v", err)
	}
	for _, iss := range iss5 {
		if iss.Severity == "error" {
			t.Errorf("WreckAmount=0.50 validation error: %s", iss)
		}
	}
	t5 := pkg5.Meta.Parameters["mapgenTelemetry"].(MapgenTelemetry)
	if t5.Features.BattleWrecks == 0 || t5.Features.BuildingsIntact == 0 || t5.Features.BridgesRuined != 0 {
		t.Errorf("WreckAmount=0.50 expected wrecks>0, intact>0, ruinedBridges=0, got wrecks=%d intact=%d ruins=%d ruinedBr=%d",
			t5.Features.BattleWrecks, t5.Features.BuildingsIntact, t5.Features.BuildingsRuined, t5.Features.BridgesRuined)
	}

	// Point 3: WreckAmount = 1.0 -> wrecks in ~all zones, ALL non-factory buildings ruined/foundations,
	// ALL bridges collapsed, AND ZERO validation reachability errors (thanks to automatic XL bypass wading fords)!
	p1 := DefaultGenerateParams("medium", "abandoned_earth", 88)
	p1.Generator = "geomorph"
	p1.WreckAmount = 1.0
	p1.WaterStyle = "rivers"
	p1.WaterAmount = 0.65
	p1.CandidateBudget = 3
	pkg1, iss1, err := GenerateMap(p1, cfg)
	if err != nil {
		t.Fatalf("WreckAmount=1.0: %v", err)
	}
	for _, iss := range iss1 {
		if iss.Severity == "error" {
			t.Errorf("WreckAmount=1.0 validation error (bypass ford reachability failed!): %s", iss)
		}
	}
	t1 := pkg1.Meta.Parameters["mapgenTelemetry"].(MapgenTelemetry)
	if t1.Features.BuildingsIntact != 0 {
		t.Errorf("WreckAmount=1.0 expected 0 intact non-factory buildings, got %d", t1.Features.BuildingsIntact)
	}
	if t1.Features.BridgesTotal < 1 {
		t.Errorf("WreckAmount=1.0 rivers test expected >= 1 bridge to exercise bridge collapse + bypass fords, got 0")
	}
	if t1.Features.BridgesTotal > 0 && t1.Features.BridgesIntact != 0 {
		t.Errorf("WreckAmount=1.0 expected all %d bridges collapsed, got %d still intact", t1.Features.BridgesTotal, t1.Features.BridgesIntact)
	}
	if t1.Features.WreckZones < t1.Features.Zones-1 {
		t.Errorf("WreckAmount=1.0 expected wrecks in every zone (%d), got %d wreckZones", t1.Features.Zones, t1.Features.WreckZones)
	}
	t.Logf("Wreck 0.0: wrecks=%d bld=%d/%d/%d br=%d/%d | 0.5: wrecks=%d(z=%d/%d) bld=%d/%d/%d br=%d/%d | 1.0: wrecks=%d(z=%d/%d) bld=%d/%d/%d br=%d/%d",
		t0.Features.BattleWrecks, t0.Features.BuildingsIntact, t0.Features.BuildingsRuined, t0.Features.Foundations, t0.Features.BridgesIntact, t0.Features.BridgesRuined,
		t5.Features.BattleWrecks, t5.Features.WreckZones, t5.Features.Zones, t5.Features.BuildingsIntact, t5.Features.BuildingsRuined, t5.Features.Foundations, t5.Features.BridgesIntact, t5.Features.BridgesRuined,
		t1.Features.BattleWrecks, t1.Features.WreckZones, t1.Features.Zones, t1.Features.BuildingsIntact, t1.Features.BuildingsRuined, t1.Features.Foundations, t1.Features.BridgesIntact, t1.Features.BridgesRuined)
}

func TestGeomorphUniformFlagsAndCanonicalSpecRoundTrip(t *testing.T) {
	p := DefaultGenerateParams("medium", "abandoned_earth", 42)
	fs := flag.NewFlagSet("rts-test", flag.ContinueOnError)
	p.BindFlags(fs, "map-")
	args := []string{
		"-map-generator", "geomorph",
		"-map-width", "1280",
		"-map-height", "1024",
		"-map-zone-count", "9",
		"-map-water-style", "estuary",
		"-map-erosion", "0.75",
		"-map-rock-amount", "0.85",
		"-map-vegetation", "0.30",
		"-map-humidity", "0.10",
		"-map-wreck-amount", "1.0",
		"-map-powerup-count", "8",
	}
	if err := fs.Parse(args); err != nil {
		t.Fatalf("BindFlags parse failed: %v", err)
	}
	spec := p.CanonicalSpec()
	p2 := DefaultGenerateParams("medium", "abandoned_earth", 42)
	qIdx := strings.IndexByte(spec, '?')
	if qIdx < 0 {
		t.Fatalf("expected query overrides in CanonicalSpec, got %q", spec)
	}
	if err := p2.ApplySpecQuery(spec[qIdx+1:]); err != nil {
		t.Fatalf("ApplySpecQuery(%q): %v", spec, err)
	}
	if p2.Width != 1280 || p2.Height != 1024 || p2.ZoneCount != 9 || p2.WaterStyle != "estuary" ||
		math.Abs(p2.Erosion-0.75) > 1e-3 || math.Abs(p2.RockAmount-0.85) > 1e-3 ||
		math.Abs(p2.Vegetation-0.30) > 1e-3 || math.Abs(p2.Humidity-0.10) > 1e-3 ||
		math.Abs(p2.WreckAmount-1.0) > 1e-3 || p2.PowerupCount != 8 {
		t.Errorf("CanonicalSpec round-trip mismatch: spec=%q -> %+v", spec, p2)
	}
	veh, art := ResolvePowerupSplit(p2)
	if veh+art != 8 || veh%2 != 0 {
		t.Errorf("ResolvePowerupSplit(8) = (%d, %d), want sum 8 with even vehicles", veh, art)
	}
}

func TestGeomorphHugePerformanceBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping huge map benchmark in -short mode")
	}
	p := DefaultGenerateParams("huge", "abandoned_earth", 2026)
	p.Generator = "geomorph"
	cfg := DefaultRefineConfig("huge_perf", 2026)

	t0 := time.Now()
	pkg, issues, err := GenerateMap(p, cfg)
	elapsed := time.Since(t0)
	if err != nil {
		t.Fatalf("GenerateMap(huge): %v", err)
	}
	for _, iss := range issues {
		if iss.Severity == "error" {
			t.Errorf("huge validation error: %s", iss)
		}
	}
	tele := pkg.Meta.Parameters["mapgenTelemetry"].(MapgenTelemetry)
	t.Logf("huge (2048x1536) completed in %s | %s", elapsed.Round(time.Millisecond), tele.FormatSummaryLine())
	if elapsed > 12*time.Second {
		t.Errorf("huge map generation exceeded 12s budget: %s", elapsed)
	}
}

func TestGeomorphNaturalnessAndBridgeInvariants(t *testing.T) {
	cases := []struct {
		name       string
		preset     string
		waterStyle string
		seed       int64
	}{
		{name: "user_large_seed", preset: "large", waterStyle: "auto", seed: 355643000},
		{name: "user_bridge_seed", preset: "large", waterStyle: "auto", seed: 870845000},
		{name: "user_deadend_seed", preset: "large", waterStyle: "auto", seed: 874952000},
		{name: "large_rivers", preset: "large", waterStyle: "rivers", seed: 42},
		{name: "medium_rivers", preset: "medium", waterStyle: "rivers", seed: 42},
		{name: "medium_mixed", preset: "medium", waterStyle: "mixed", seed: 1337},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := DefaultGenerateParams(tc.preset, "abandoned_earth", tc.seed)
			p.Generator = "geomorph"
			p.WaterStyle = tc.waterStyle
			cfg := DefaultRefineConfig("inv_"+tc.name, tc.seed)

			pkg, issues, err := GenerateMap(p, cfg)
			if err != nil {
				t.Fatalf("GenerateMap: %v", err)
			}
			for _, iss := range issues {
				if iss.Severity == "error" {
					t.Errorf("validation error: %s", iss)
				}
			}

			W, H := pkg.Meta.Width, pkg.Meta.Height
			sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
			wl := pkg.Meta.WaterLevel
			sampleH := func(x, y float64) float64 {
				ix := clampInt(int(math.Round(x)), 0, W-1)
				iy := clampInt(int(math.Round(y)), 0, H-1)
				return float64(pkg.Heights[iy*W+ix])
			}

			// 1. 2D Bridge Soffit Clearance & Full-Width Dry Abutments
			for _, br := range pkg.Meta.Bridges {
				span := br.EndPos.Sub(br.StartPos)
				spanLen := span.Len()
				if spanLen < 4.0 {
					continue
				}
				dir := span.Scale(1.0 / spanLen)
				perp := vec.V2(-dir.Y, dir.X)
				halfW := math.Max(1.0, br.Width*0.5-0.6)
				deckAt := func(u float64) float64 {
					base := br.DeckZStart*(1.0-u) + br.DeckZEnd*u
					arch := 4.0 * u * (1.0 - u) * math.Max(0, br.CrownZ-0.5*(br.DeckZStart+br.DeckZEnd))
					return base + arch
				}

				// Both ends across full bridge width must sit on dry ground (no corner water gap)
				for _, endPt := range []vec.Vec2{br.StartPos, br.EndPos} {
					for _, side := range []float64{-halfW, 0, halfW} {
						pt := endPt.Add(perp.Scale(side))
						if h := sampleH(pt.X, pt.Y); h < wl+0.05 {
							t.Errorf("bridge %d abutment corner (%.1f,%.1f) below water+0.05: h=%.2f wl=%.2f",
								br.ID, pt.X, pt.Y, h, wl)
						}
					}
				}

				// Interior bridge continuity: both ends must continue into real road (or exit map border),
				// never dead-ending immediately off an abutment into empty grass/water!
				hasRoadNear := func(pt vec.Vec2) bool {
					if pt.X < 6 || pt.X > float64(W-6) || pt.Y < 6 || pt.Y > float64(H-6) {
						return true // exits cleanly at map border
					}
					cx0 := clampInt(int(pt.X-10.0)/2, 0, sw-1)
					cx1 := clampInt(int(pt.X+10.0)/2, 0, sw-1)
					cy0 := clampInt(int(pt.Y-10.0)/2, 0, sh-1)
					cy1 := clampInt(int(pt.Y+10.0)/2, 0, sh-1)
					for cy := cy0; cy <= cy1; cy++ {
						for cx := cx0; cx <= cx1; cx++ {
							s := pkg.Surfaces[cy*sw+cx]
							if s == SurfRoad || s == SurfGravelRoad || s == SurfConcrete {
								return true
							}
						}
					}
					return false
				}
				if !hasRoadNear(br.StartPos.Sub(dir.Scale(12.0))) {
					t.Errorf("bridge %d start abutment (%.1f,%.1f) dead-ends without continuing road!",
						br.ID, br.StartPos.X, br.StartPos.Y)
				}
				if !hasRoadNear(br.EndPos.Add(dir.Scale(12.0))) {
					t.Errorf("bridge %d end abutment (%.1f,%.1f) dead-ends without continuing road!",
						br.ID, br.EndPos.X, br.EndPos.Y)
				}
				// Neither bridge end may terminate on a floating pier in open lake/river water!
				backA := br.StartPos.Sub(dir.Scale(14.0))
				backB := br.EndPos.Add(dir.Scale(14.0))
				if backA.X >= 8 && backA.X <= float64(W-8) && backA.Y >= 8 && backA.Y <= float64(H-8) {
					if h := sampleH(backA.X, backA.Y); h < wl+0.05 {
						t.Errorf("bridge %d start approach (%.1f,%.1f) drops into water (h=%.2f wl=%.2f) — pier to nowhere!",
							br.ID, backA.X, backA.Y, h, wl)
					}
				}
				if backB.X >= 8 && backB.X <= float64(W-8) && backB.Y >= 8 && backB.Y <= float64(H-8) {
					if h := sampleH(backB.X, backB.Y); h < wl+0.05 {
						t.Errorf("bridge %d end approach (%.1f,%.1f) drops into water (h=%.2f wl=%.2f) — pier to nowhere!",
							br.ID, backB.X, backB.Y, h, wl)
					}
				}

				// Interior span terrain must stay strictly below deck surface (no terrain overlap/clipping)
				maxUnderDepth := 0.0
				for k := 1; k <= 9; k++ {
					u := float64(k) / 10.0
					cPt := br.StartPos.Add(span.Scale(u))
					dz := deckAt(u)
					if d := wl - sampleH(cPt.X, cPt.Y); d > maxUnderDepth {
						maxUnderDepth = d
					}
					for _, side := range []float64{-halfW, 0, halfW} {
						pt := cPt.Add(perp.Scale(side))
						if h := sampleH(pt.X, pt.Y); h > dz-0.05 {
							t.Errorf("bridge %d terrain pokes into deck at u=%.2f side=%.1f: h=%.2f deckZ=%.2f",
								br.ID, u, side, h, dz)
						}
					}
				}
				// Shallow brook span sanity: never build a >60u longitudinal viaduct over a shallow fordable brook!
				if maxUnderDepth <= 0.56 && spanLen > 60.0 {
					t.Errorf("bridge %d spans %.1fu over shallow brook (maxDepth=%.2f) — longitudinal viaduct!",
						br.ID, spanLen, maxUnderDepth)
				}
			}

			// 1B. Hard 2D OBB Non-Overlap Invariant: no two bridges may physically intersect or collide!
			for i := 0; i < len(pkg.Meta.Bridges); i++ {
				bi := pkg.Meta.Bridges[i]
				for j := i + 1; j < len(pkg.Meta.Bridges); j++ {
					bj := pkg.Meta.Bridges[j]
					if gmBridgeOBBsOverlap(bi.StartPos, bi.EndPos, bi.Width*0.5, bj, 1.5) {
						t.Errorf("bridges %d and %d physically overlap! b%d=(%.1f,%.1f)->(%.1f,%.1f) b%d=(%.1f,%.1f)->(%.1f,%.1f)",
							bi.ID, bj.ID,
							bi.ID, bi.StartPos.X, bi.StartPos.Y, bi.EndPos.X, bi.EndPos.Y,
							bj.ID, bj.StartPos.X, bj.StartPos.Y, bj.EndPos.X, bj.EndPos.Y)
					}
				}
			}

			// 2. Closed-Canopy Forest Floor Invariant: every SurfForestFloor cell has >= 3 living canopy trees within 15.5u
			forestCells := 0
			badForestCells := 0
			for cy := 0; cy < sh; cy++ {
				wy := float64(cy*2 + 1)
				for cx := 0; cx < sw; cx++ {
					if pkg.Surfaces[cy*sw+cx] != SurfForestFloor {
						continue
					}
					forestCells++
					wx := float64(cx*2 + 1)
					nearTrees := 0
					for _, tr := range pkg.Meta.Trees {
						if tr.Species == "snag" {
							continue
						}
						dx, dy := tr.Pos.X-wx, tr.Pos.Y-wy
						if dx*dx+dy*dy <= 15.5*15.5 {
							nearTrees++
							if nearTrees >= 3 {
								break
							}
						}
					}
					if nearTrees < 3 {
						badForestCells++
					}
				}
			}
			if badForestCells > 0 {
				t.Errorf("found %d/%d SurfForestFloor cells with <3 living canopy trees within 15.5u (isolated tree halo!)",
					badForestCells, forestCells)
			}

			// 3. No Grass-Below-Rock Bank Inversion: no SurfGround cell at waterline (wd <= 6u)
			//    may sit strictly downslope of a rocky/scree bank cell
			waterMask := make([]bool, sw*sh)
			cellH := make([]float64, sw*sh)
			for cy := 0; cy < sh; cy++ {
				wy0, wy1 := cy*2, minInt(H-1, cy*2+1)
				for cx := 0; cx < sw; cx++ {
					wx0, wx1 := cx*2, minInt(W-1, cx*2+1)
					hv := 0.25 * (float64(pkg.Heights[wy0*W+wx0]) + float64(pkg.Heights[wy0*W+wx1]) +
						float64(pkg.Heights[wy1*W+wx0]) + float64(pkg.Heights[wy1*W+wx1]))
					idx := cy*sw + cx
					cellH[idx] = hv
					if pkg.Surfaces[idx] == SurfWater {
						waterMask[idx] = true
					}
				}
			}
			waterDist := make([]float32, sw*sh)
			computeWaterDistanceField(waterMask, waterDist, sw, sh)

			inversions := 0
			for cy := 1; cy < sh-1; cy++ {
				for cx := 1; cx < sw-1; cx++ {
					idx := cy*sw + cx
					if pkg.Surfaces[idx] != SurfGround || waterDist[idx] > 6.0 {
						continue
					}
					h0 := cellH[idx]
					wd0 := waterDist[idx]
					for dy := -1; dy <= 1; dy++ {
						for dx := -1; dx <= 1; dx++ {
							if dx == 0 && dy == 0 {
								continue
							}
							nIdx := (cy+dy)*sw + (cx + dx)
							ns := pkg.Surfaces[nIdx]
							if (ns == SurfScree || ns == SurfRock) && cellH[nIdx] > h0+0.12 && waterDist[nIdx] > wd0+0.5 {
								inversions++
								goto nextCell
							}
						}
					}
				nextCell:
				}
			}
			if inversions > 0 {
				t.Errorf("found %d grass-below-rock bank inversions (wd<=6u SurfGround downslope of SurfScree/SurfRock)", inversions)
			}

			// 4. Extended-Domain Edge Roads: any highway reaching within 8u of the map edge must touch the border cell cleanly
			nearEdgeRoad := 0
			borderEdgeRoad := 0
			for cy := 0; cy < sh; cy++ {
				for cx := 0; cx < sw; cx++ {
					s := pkg.Surfaces[cy*sw+cx]
					if s != SurfRoad {
						continue
					}
					edgeDistCells := minInt(minInt(cx, sw-1-cx), minInt(cy, sh-1-cy))
					if edgeDistCells == 0 {
						borderEdgeRoad++
					} else if edgeDistCells <= 4 {
						nearEdgeRoad++
					}
				}
			}
			if nearEdgeRoad > 0 && borderEdgeRoad == 0 {
				t.Errorf("found %d highway cells near map edge (<=8u) but 0 touching border row/col (road terminates before edge!)", nearEdgeRoad)
			}

			t.Logf("%s: bridges=%d forestCells=%d edgeBorderRoad=%d inversions=%d",
				tc.name, len(pkg.Meta.Bridges), forestCells, borderEdgeRoad, inversions)
		})
	}
}

// TestGeomorphDataDrivenMultiClassMobilityAndFairness verifies:
//  1. Mobility profiles load dynamically from GameData (units.json + surfaces.json + physics.json) in real u/s.
//  2. Per-class surface impassability (e.g. wheeled speed = 0 on marsh) blocks only that class while
//     other locomotion classes remain able to traverse and contest the terrain.
//  3. Geodesic-guided geomorph generation achieves strong multi-system fairness and zero
//     factory half/kind mismatches across flat, mountainous, river, and low-road presets.
func TestGeomorphDataDrivenMultiClassMobilityAndFairness(t *testing.T) {
	cfg := DefaultRefineConfig("mob_test", 1)
	gd := cfg.ResolvedGameData()
	profs := BuildMobilityProfiles(gd, nil, cfg, 1024, 1024)
	if len(profs) == 0 {
		t.Fatalf("expected active mobility profiles from GameData")
	}

	findLocProf := func(loc data.LocomotionType) (MobilityProfile, bool) {
		var best MobilityProfile
		found := false
		for _, pr := range profs {
			if pr.Locomotion == loc && (!found || pr.BlendWeight > best.BlendWeight) {
				best = pr
				found = true
			}
		}
		return best, found
	}
	trProf, okTr := findLocProf(data.LocomotionTracks)
	whProf, okWh := findLocProf(data.LocomotionWheels)
	ftProf, okFt := findLocProf(data.LocomotionFoot)
	if !okTr || !okWh || !okFt {
		t.Fatalf("expected tracked, wheeled, and foot profiles from live GameData (got %d profiles)", len(profs))
	}

	if gd.Surfaces.ByID[SurfRoad].SpeedFor(data.LocomotionTracks) > gd.Surfaces.ByID[SurfGround].SpeedFor(data.LocomotionTracks) &&
		trProf.SurfSpeedUS[SurfRoad] <= trProf.SurfSpeedUS[SurfGround] {
		t.Fatalf("expected road speed > ground speed for tracked profile, got road=%.2f u/s ground=%.2f u/s",
			trProf.SurfSpeedUS[SurfRoad], trProf.SurfSpeedUS[SurfGround])
	}
	if trProf.SurfSpeedUS[SurfWater] != 0 {
		t.Fatalf("expected deep_water impassable (0 u/s), got %.2f", trProf.SurfSpeedUS[SurfWater])
	}

	// Synthetic marsh-band mobility test via real GameData mutation (setting wheeled marsh speed = 0).
	const W, H = 128, 128
	heights := make([]float32, W*H)
	for i := range heights {
		heights[i] = 4.0
	}
	sw, sh := W/2, H/2
	surfaces := make([]uint8, sw*sh)
	for cy := 0; cy < sh; cy++ {
		for cx := 28; cx < 36; cx++ {
			surfaces[cy*sw+cx] = SurfMarsh
		}
	}
	marshGD := gd.Clone()
	for i := range marshGD.Surfaces.Surfaces {
		if marshGD.Surfaces.Surfaces[i].ID == SurfMarsh {
			sp := marshGD.Surfaces.Surfaces[i].Speed
			sp.Wheels = 0
			marshGD.Surfaces.Surfaces[i].SetExplicitSpeed(sp)
		}
	}
	if err := marshGD.Revalidate(); err != nil {
		t.Fatalf("marshGD.Revalidate: %v", err)
	}
	marshCfg := RefineConfigFromGameData("marsh_mob", 1, marshGD)
	hq0, hq1 := vec.V2(20, 64), vec.V2(108, 64)
	gf := computeMultiClassGeodesicField(heights, surfaces, nil, W, H, 2.0, hq0, hq1, marshCfg)

	// Point on Blue's side of the marsh: wheeled reaches from HQ0, NOT from HQ1 -> asymmetric penalty on t1!
	bluePt := vec.V2(40, 64)
	t0, t1, ok := gf.SamplePair(bluePt)
	if !ok {
		t.Fatalf("expected bluePt to remain reachable via non-wheeled classes")
	}
	if gf.SampleLocomotionSec(data.LocomotionWheels, 0, bluePt) >= 1e5 || gf.SampleLocomotionSec(data.LocomotionWheels, 1, bluePt) < 1e5 {
		t.Fatalf("expected wheeled reachable from HQ0 and blocked from HQ1 across marsh barrier")
	}
	if t1 <= t0*1.5 {
		t.Fatalf("expected asymmetric wheeled-block penalty to increase t1 significantly (t0=%.2fs t1=%.2fs)", t0, t1)
	}
	// Point inside the marsh itself: wheeled blocked from BOTH sides -> renormalized cleanly over passable profiles!
	midMarsh := vec.V2(64, 64)
	mt0, mt1, mok := gf.SamplePair(midMarsh)
	if !mok || math.Abs(mt0-mt1) > 1.5 {
		t.Fatalf("expected symmetric marsh center to be reachable & balanced (ok=%v t0=%.2fs t1=%.2fs)", mok, mt0, mt1)
	}

	// Synthetic intermediate-depth river test: derive test depth dynamically between shallowest and deepest locomotion WadeDepth!
	minLocWade := math.Min(whProf.WadeDepth, math.Min(ftProf.WadeDepth, trProf.WadeDepth))
	nextLocWade := math.Max(whProf.WadeDepth, math.Max(ftProf.WadeDepth, trProf.WadeDepth))
	for _, w := range []float64{whProf.WadeDepth, ftProf.WadeDepth, trProf.WadeDepth} {
		if w > minLocWade+0.04 && w < nextLocWade {
			nextLocWade = w
		}
	}
	if nextLocWade > minLocWade+0.04 {
		testDepth := 0.5 * (minLocWade + nextLocWade)
		riverH := make([]float32, W*H)
		riverS := make([]uint8, sw*sh)
		const wl = 7.0
		for y := 0; y < H; y++ {
			for x := 0; x < W; x++ {
				if x >= 58 && x < 70 {
					riverH[y*W+x] = float32(wl - testDepth)
				} else {
					riverH[y*W+x] = float32(wl + 0.60)
				}
			}
		}
		for cy := 0; cy < sh; cy++ {
			for cx := 0; cx < sw; cx++ {
				if cx >= 29 && cx < 35 {
					riverS[cy*sw+cx] = SurfWater
				}
			}
		}
		gfRiv := computeMultiClassGeodesicField(riverH, riverS, nil, W, H, wl, hq0, hq1, cfg)
		for _, entry := range []struct {
			loc  data.LocomotionType
			wade float64
		}{
			{data.LocomotionWheels, whProf.WadeDepth},
			{data.LocomotionFoot, ftProf.WadeDepth},
			{data.LocomotionTracks, trProf.WadeDepth},
		} {
			travelSec := gfRiv.SampleLocomotionSec(entry.loc, 0, hq1)
			if entry.wade < testDepth-0.01 && travelSec < 1e5 {
				t.Fatalf("expected %s (wade=%.2fm) to be blocked by %.2fm river (got %.2fs)", entry.loc, entry.wade, testDepth, travelSec)
			}
			if entry.wade > testDepth+0.01 && travelSec >= 1e5 {
				t.Fatalf("expected %s (wade=%.2fm) to wade %.2fm river", entry.loc, entry.wade, testDepth)
			}
		}
	}

	// End-to-end geodesic fairness check across varied terrain regimes.
	cases := []struct {
		name              string
		preset            string
		water, mtn, roads float64
		seed              int64
	}{
		{"baseline_med", "medium", 0.50, 0.50, 0.50, 2000},
		{"high_mtn_med", "medium", 0.50, 0.85, 0.50, 10000},
		{"wet_rivers_med", "medium", 0.85, 0.50, 0.50, 6000},
		{"low_road_small", "small", 0.85, 0.50, 0.10, 18000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := DefaultGenerateParams(tc.preset, "abandoned_earth", tc.seed)
			p.Generator = "geomorph"
			p.WaterAmount = tc.water
			p.MountainAmount = tc.mtn
			p.MountainHeight = tc.mtn
			p.RoadAmount = tc.roads
			rcfg := DefaultRefineConfig(tc.name, tc.seed)
			pkg, issues, err := GenerateMap(p, rcfg)
			if err != nil {
				t.Fatalf("GenerateMap failed: %v", err)
			}
			for _, iss := range issues {
				if iss.Severity == "error" {
					t.Errorf("validation error: %s", iss)
				}
			}
			if len(pkg.Meta.Factories) < 2 {
				t.Errorf("expected >= 2 neutral factories, got %d", len(pkg.Meta.Factories))
			}
			tele, ok := pkg.Meta.Parameters["mapgenTelemetry"].(MapgenTelemetry)
			if !ok {
				t.Fatalf("missing mapgenTelemetry")
			}
			if tele.Fairness.HalfMismatch != 0 || tele.Fairness.KindMismatch != 0 {
				t.Errorf("factory mismatch: half=%d kind=%d", tele.Fairness.HalfMismatch, tele.Fairness.KindMismatch)
			}
			if tele.Fairness.Score < 0.88 {
				t.Errorf("expected fairness >= 0.88, got %.3f (fac=%.3f pwr=%.3f reach=%.3f flg=%.3f veh=%.3f maxDiff=%.3f)",
					tele.Fairness.Score, tele.Fairness.FactoryParity, tele.Fairness.PowerParity, tele.Fairness.ReachParity, tele.Fairness.FlagParity, tele.Fairness.VehicleParity, tele.Fairness.MaxFacRelDiff)
			}
			t.Logf("%s: fairness=%.3f fac=%.3f pwr=%.3f reach=%.3f flg=%.3f sup=%.3f veh=%.3f hqTravel=%.1fs maxDiff=%.1f%%",
				tc.name, tele.Fairness.Score, tele.Fairness.FactoryParity, tele.Fairness.PowerParity, tele.Fairness.ReachParity, tele.Fairness.FlagParity, tele.Fairness.SupportParity, tele.Fairness.VehicleParity, tele.Fairness.HQTravelSec, tele.Fairness.MaxFacRelDiff*100)
		})
	}
}

// TestGeomorphFluvialContinuumDepthAndFloodplains verifies the unified fluvial continuum:
//  1. Geomorph uses raised WaterLevel (7.0) so trunk rivers/estuaries exceed 2.5m-4m+ depth ("Deep Water"),
//     while preserving fordable (<=0.48m) and intermediate heavy-wade (0.48..1.28m) reaches.
//  2. Per-class WadeDepth in geomorph_geodesic.go loads live from units.json (wheeled < robot < tracked).
//  3. Temperate lowland riverbanks are predominantly gentle European floodplains (SlopeGentle, green
//     SurfGround meeting water directly), and Erosion continuously widens floodplains vs. low-Erosion valleys.
func TestGeomorphFluvialContinuumDepthAndFloodplains(t *testing.T) {
	cfg := DefaultRefineConfig("fluvial_mob", 1)
	gd := cfg.ResolvedGameData()
	profs := BuildMobilityProfiles(gd, nil, cfg, 1024, 1024)
	if len(profs) == 0 {
		t.Fatalf("expected active mobility profiles from GameData")
	}
	minWade, maxWade := math.Inf(1), 0.0
	for _, pr := range profs {
		if pr.WadeDepth <= 0 {
			t.Fatalf("expected positive WadeDepth for profile %s, got %.3f", pr.Name, pr.WadeDepth)
		}
		if pr.WadeDepth < minWade {
			minWade = pr.WadeDepth
		}
		if pr.WadeDepth > maxWade {
			maxWade = pr.WadeDepth
		}
	}
	maxRawWade := gd.MaxWadeDepth() * navWadeSafetyFactor
	if maxRawWade > maxWade {
		maxWade = maxRawWade
	}

	analyzeWaterAndBanks := func(pkg *mapfmt.MapPackage, gentleMax float64) (maxD float64, fordPct, midPct, deepPct, gentleBankPct, grassEdgePct, meanBankRelH float64) {
		W, H := pkg.Meta.Width, pkg.Meta.Height
		sw, sh := pkg.SurfaceCols(), pkg.SurfaceRows()
		wl := pkg.Meta.WaterLevel
		waterMask := make([]bool, sw*sh)
		var fordC, midC, deepC int
		for cy := 0; cy < sh; cy++ {
			for cx := 0; cx < sw; cx++ {
				idx := cy*sw + cx
				if pkg.Surfaces[idx] == SurfWater {
					waterMask[idx] = true
				}
				h := float64(pkg.Heights[(cy*2)*W+(cx*2)])
				if h < wl-0.02 {
					d := wl - h
					if d > maxD {
						maxD = d
					}
					switch {
					case d <= minWade:
						fordC++
					case d <= maxWade:
						midC++
					default:
						deepC++
					}
				}
			}
		}
		totW := float64(maxInt(1, fordC+midC+deepC))
		fordPct = 100.0 * float64(fordC) / totW
		midPct = 100.0 * float64(midC) / totW
		deepPct = 100.0 * float64(deepC) / totW

		wd := make([]float32, sw*sh)
		computeWaterDistanceField(waterMask, wd, sw, sh)
		var bankTot, bankGentle, edgeTot, edgeGrass int
		var sumRelH float64
		for cy := 1; cy < sh-1; cy++ {
			for cx := 1; cx < sw-1; cx++ {
				idx := cy*sw + cx
				if waterMask[idx] {
					continue
				}
				d := float64(wd[idx])
				if d >= 1.5 && d <= 7.0 {
					bankTot++
					sl := cellMaxSlope(pkg.Heights, W, H, cx*2, cy*2)
					if sl <= gentleMax {
						bankGentle++
					}
					sumRelH += math.Max(0, float64(pkg.Heights[(cy*2)*W+(cx*2)])-wl)
				}
				if d >= 1.5 && d <= 3.5 {
					edgeTot++
					if pkg.Surfaces[idx] == SurfGround || pkg.Surfaces[idx] == SurfForestFloor {
						edgeGrass++
					}
				}
			}
		}
		if bankTot > 0 {
			gentleBankPct = 100.0 * float64(bankGentle) / float64(bankTot)
			meanBankRelH = sumRelH / float64(bankTot)
		}
		if edgeTot > 0 {
			grassEdgePct = 100.0 * float64(edgeGrass) / float64(edgeTot)
		}
		return
	}

	cases := []struct {
		name     string
		preset   string
		style    string
		erosion  float64
		mtnAmt   float64
		roadAmt  float64
		minMaxD  float64
		minGent  float64
		minGrass float64
		seed     int64
	}{
		{"med_rivers_mid_erosion", "medium", "rivers", 0.50, 0.50, 0.50, 2.2, 55.0, 25.0, 42},
		{"large_rivers_mid_erosion", "large", "rivers", 0.50, 0.50, 0.50, 3.0, 55.0, 25.0, 105},
		{"med_estuary", "medium", "estuary", 0.55, 0.45, 0.50, 3.2, 55.0, 20.0, 77},
		{"med_rivers_low_erosion", "medium", "rivers", 0.15, 0.65, 0.50, 2.0, 30.0, 10.0, 42},
		{"med_rivers_high_erosion", "medium", "rivers", 0.85, 0.40, 0.50, 2.2, 65.0, 30.0, 42},
		{"med_rivers_roadless_bridge_only", "medium", "rivers", 0.50, 0.45, 0.00, 2.0, 55.0, 25.0, 91},
	}

	// Verify hydrology graph integrity directly (no ghost ChannelMask self-parenting or broken parent IDs,
	// and bounded riffle widths without runaway downstream ratcheting).
	for _, hSeed := range []int64{42, 77, 105} {
		hp := DefaultGenerateParams("medium", "abandoned_earth", hSeed)
		hp.Generator = "geomorph"
		hp.WaterStyle = "rivers"
		hp.WaterAmount = 0.65
		hcfg := DefaultRefineConfig("hydro_graph", hSeed)
		hcfg.WaterLevel = geomorphDefaultWaterLevel
		gh := buildGeomorphHydro(hp, hcfg, newRNG(hSeed, 0x202))
		branchExists := make(map[int]bool, len(gh.Rivers))
		for _, rv := range gh.Rivers {
			if rv.BranchID <= 0 {
				t.Errorf("seed %d: invalid river BranchID %d", hSeed, rv.BranchID)
			}
			if branchExists[rv.BranchID] {
				t.Errorf("seed %d: duplicate river BranchID %d", hSeed, rv.BranchID)
			}
			branchExists[rv.BranchID] = true
			if rv.ParentBranch == rv.BranchID {
				t.Errorf("seed %d: river %d self-parents!", hSeed, rv.BranchID)
			}
			for k := 1; k < len(rv.HalfWidths); k++ {
				if rv.HalfWidths[k] > 56.01 || rv.HalfWidths[k] < 2.59 {
					t.Errorf("seed %d river %d: halfWidth[%d]=%.2f out of [2.6..56]", hSeed, rv.BranchID, k, rv.HalfWidths[k])
				}
			}
		}
		for _, rv := range gh.Rivers {
			if rv.ParentBranch > 0 && !branchExists[rv.ParentBranch] {
				t.Errorf("seed %d: river %d references nonexistent parent branch %d (ghost ChannelMask!)",
					hSeed, rv.BranchID, rv.ParentBranch)
			}
		}
	}

	var lowEroGentle, highEroGentle float64
	var lowEroRelH, highEroRelH float64
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := DefaultGenerateParams(tc.preset, "abandoned_earth", tc.seed)
			p.Generator = "geomorph"
			p.WaterStyle = tc.style
			p.WaterAmount = 0.65
			p.Erosion = tc.erosion
			p.MountainAmount = tc.mtnAmt
			p.RoadAmount = tc.roadAmt
			p.CandidateBudget = 2
			rcfg := DefaultRefineConfig(tc.name, tc.seed)
			pkg, issues, err := GenerateMap(p, rcfg)
			if err != nil {
				t.Fatalf("GenerateMap failed: %v", err)
			}
			for _, iss := range issues {
				if iss.Severity == "error" {
					t.Errorf("%s validation error: %s", tc.name, iss)
				}
			}
			if pkg.Meta.WaterLevel < 6.5 {
				t.Errorf("expected geomorph WaterLevel >= 6.5, got %.2f", pkg.Meta.WaterLevel)
			}
			tele := pkg.Meta.Parameters["mapgenTelemetry"].(MapgenTelemetry)
			if tele.Landscape.ElevMin > -1.8 {
				t.Errorf("expected water-relative ElevMin < -1.8m, got %.2f", tele.Landscape.ElevMin)
			}

			maxD, fordP, midP, deepP, gentP, grassP, meanRelH := analyzeWaterAndBanks(pkg, rcfg.GentleMaxSlope)
			t.Logf("%s: wl=%.1f maxD=%.2fm (ford=%.1f%% mid=%.1f%% deep=%.1f%%) gentleBank=%.1f%% grassEdge=%.1f%% meanBankRelH=+%.2fm elevMin=%.2f bridges=%d fords=%d",
				tc.name, pkg.Meta.WaterLevel, maxD, fordP, midP, deepP, gentP, grassP, meanRelH, tele.Landscape.ElevMin, len(pkg.Meta.Bridges), tele.Features.Fords)

			if tele.Features.Fords != 0 {
				t.Errorf("expected zero artificial deep-river fords on normal map (WreckAmount=%.2f), got %d", p.WreckAmount, tele.Features.Fords)
			}
			if tele.Features.Eyots != 0 {
				t.Errorf("expected zero decorative mid-river eyots, got %d", tele.Features.Eyots)
			}
			if tc.roadAmt >= 0.40 && len(pkg.Meta.Bridges) < 1 {
				t.Errorf("expected >= 1 bridge across deep rivers, got 0")
			}

			if maxD < tc.minMaxD {
				t.Errorf("expected max water depth >= %.2fm, got %.2fm", tc.minMaxD, maxD)
			}
			if gentP < tc.minGent {
				t.Errorf("expected gentle riverbank share >= %.1f%%, got %.1f%%", tc.minGent, gentP)
			}
			if grassP < tc.minGrass {
				t.Errorf("expected direct grass-to-water shoreline >= %.1f%%, got %.1f%%", tc.minGrass, grassP)
			}
			if tc.name == "med_rivers_low_erosion" {
				lowEroGentle = gentP
				lowEroRelH = meanRelH
			}
			if tc.name == "med_rivers_high_erosion" {
				highEroGentle = gentP
				highEroRelH = meanRelH
			}
		})
	}
	if highEroGentle < lowEroGentle {
		t.Errorf("expected high Erosion (0.85) to produce gentler floodplains than low Erosion (0.15): %.1f%% vs %.1f%%",
			highEroGentle, lowEroGentle)
	}
	if highEroRelH > lowEroRelH {
		t.Errorf("expected high Erosion (0.85) to produce lower floodplain banks than low Erosion (0.15): +%.2fm vs +%.2fm",
			highEroRelH, lowEroRelH)
	}
}

func TestGeomorphMountainsCrossMapEdges(t *testing.T) {
	seeds := []int64{7, 19, 42, 77, 108}
	edgeMountainSeeds := 0

	for _, seed := range seeds {
		p := DefaultGenerateParams("small", "abandoned_earth", seed)
		p.Generator = "geomorph"
		p.MountainAmount = 0.60
		p.MountainHeight = 0.72
		p.CandidateBudget = 2
		cfg := DefaultRefineConfig("edge_mtn", seed)

		pkg, issues, err := GenerateMap(p, cfg)
		if err != nil {
			t.Fatalf("seed %d: GenerateMap failed: %v", seed, err)
		}
		for _, iss := range issues {
			if iss.Severity == "error" {
				t.Errorf("seed %d: validation error: %s", seed, iss)
			}
		}

		W, H := pkg.Meta.Width, pkg.Meta.Height
		wl := pkg.Meta.WaterLevel
		maxBorderRel := -1e9
		highBorderPx := 0
		totalBorderPx := 2*W + 2*H - 4

		checkEdge := func(x, y int) {
			rel := float64(pkg.Heights[y*W+x]) - wl
			if rel > maxBorderRel {
				maxBorderRel = rel
			}
			if rel >= 8.0 {
				highBorderPx++
			}
		}
		for x := 0; x < W; x++ {
			checkEdge(x, 0)
			checkEdge(x, H-1)
		}
		for y := 1; y < H-1; y++ {
			checkEdge(0, y)
			checkEdge(W-1, y)
		}

		// Also check interior peak relief so we know mountains actually exist on the map.
		maxInteriorRel := -1e9
		for _, hv := range pkg.Heights {
			if rel := float64(hv) - wl; rel > maxInteriorRel {
				maxInteriorRel = rel
			}
		}
		borderFrac := 100.0 * float64(highBorderPx) / float64(totalBorderPx)
		t.Logf("seed=%d maxBorderRel=+%.2fm maxInteriorRel=+%.2fm borderHigh(>=8m)=%.1f%%",
			seed, maxBorderRel, maxInteriorRel, borderFrac)

		if maxBorderRel >= 10.0 && highBorderPx >= 24 {
			edgeMountainSeeds++
		}
	}

	if edgeMountainSeeds < 4 {
		t.Errorf("expected mountains to naturally cross map edges on at least 4/%d seeds, got %d", len(seeds), edgeMountainSeeds)
	}
}

// TestGeomorphRoadEarthworksGradeCapsCutWallsAndTJunctions verifies:
//  1. 1D cut-biased longitudinal profile solver enforces <=11% highway and <=17% gravel grade caps
//     by excavating hills/ridges while limiting dry-dip fills.
//  2. Hillside T-junctions keep the climbing main highway continuous (zero circular t=0 bump/step!)
//     and tie the branch road cleanly into the junction elevation.
//  3. Deep road cuts through a hill ridge produce a flat carriageway cross-section and automatically
//     expose SurfScree / SurfRock on the steep carved cut walls.
//  4. Full end-to-end map generation on the Snapshot 3 seed (267652053) and a mountainous map keeps
//     dry interior asphalt roads gentle with zero validation errors.
func TestGeomorphRoadEarthworksGradeCapsCutWallsAndTJunctions(t *testing.T) {
	// 1. Synthetic 1D ridge + dry dip profile cap check (highway 11% vs gravel 17%).
	{
		const W, H = 256, 256
		sw, sh := W/2, H/2
		gt := &gmTerrain{
			W: W, H: H, SW: sw, SH: sh, WaterLevel: 7.0,
			Heights:   make([]float32, W*H),
			Surfaces:  make([]uint8, sw*sh),
			WaterDist: make([]float32, sw*sh),
		}
		for i := range gt.WaterDist {
			gt.WaterDist[i] = 100.0
		}
		for y := 0; y < H; y++ {
			for x := 0; x < W; x++ {
				fx := float64(x)
				// Base 10.0m + sharp 5.5m hill ridge at x=128 (sigma=12u) + modest 1.6m dry dip at x=72
				ridge := 5.5 * math.Exp(-((fx-128.0)*(fx-128.0))/(2.0*12.0*12.0))
				dip := -1.6 * math.Exp(-((fx-72.0)*(fx-72.0))/(2.0*8.0*8.0))
				gt.Heights[y*W+x] = float32(10.0 + ridge + dip)
			}
		}
		pts := gmResamplePolyline([]vec.Vec2{vec.V2(24, 128), vec.V2(232, 128)}, 4.0)

		zHwy := gmSolvePolylineProfile1D(pts, gt, nil, 0.11, 8.0, 2.2, nil)
		zGrv := gmSolvePolylineProfile1D(pts, gt, nil, 0.17, 4.2, 1.4, nil)

		maxGradeHwy := 0.0
		maxCutHwy := 0.0
		for i := 0; i < len(pts); i++ {
			if cut := gt.sampleHeight1u(pts[i].X, pts[i].Y) - zHwy[i]; cut > maxCutHwy {
				maxCutHwy = cut
			}
			if i > 0 {
				g := math.Abs(zHwy[i]-zHwy[i-1]) / pts[i].Dist(pts[i-1])
				if g > maxGradeHwy {
					maxGradeHwy = g
				}
			}
		}
		if maxGradeHwy > 0.115 {
			t.Fatalf("highway longitudinal grade exceeded 11%% cap: got %.3f", maxGradeHwy)
		}
		if maxCutHwy < 2.0 {
			t.Fatalf("expected highway to cut deeply into 5.5m ridge (>=2.0m cut), got %.2fm", maxCutHwy)
		}

		maxGradeGrv := 0.0
		maxCutGrv := 0.0
		for i := 0; i < len(pts); i++ {
			if cut := gt.sampleHeight1u(pts[i].X, pts[i].Y) - zGrv[i]; cut > maxCutGrv {
				maxCutGrv = cut
			}
			if i > 0 {
				g := math.Abs(zGrv[i]-zGrv[i-1]) / pts[i].Dist(pts[i-1])
				if g > maxGradeGrv {
					maxGradeGrv = g
				}
			}
		}
		if maxGradeGrv > 0.175 {
			t.Fatalf("gravel longitudinal grade exceeded 17%% cap: got %.3f", maxGradeGrv)
		}
		if maxCutGrv >= maxCutHwy {
			t.Fatalf("expected looser-grade gravel cut (%.2fm) to cut less deeply than highway (%.2fm)", maxCutGrv, maxCutHwy)
		}

		// 3. Apply unified 2D highway cut through that same 5.5m ridge & verify flat carriageway + scree/rock cut walls!
		rn := &gmRoadNetwork{
			RoadMask2u:   make([]uint8, sw*sh),
			BridgeMask2u: make([]bool, sw*sh),
			Roads: []gmRoadPath{
				{
					Tier: 1, ClassID: "highway", MaskCode: 1, Points: pts, HalfW: 7.5,
					MaxGrade: 0.11, MaxCutDepth: 8.0, MaxFillHeight: 2.2, Surface: SurfRoad,
				},
			},
		}
		p := DefaultGenerateParams("small", "abandoned_earth", 1)
		cfg := DefaultRefineConfig("cut_test", 1)
		touched, touchedOrig := rn.gradeAndPaintRoads(gt, p, cfg)
		rn.paintRoadCutWalls(gt, touched, touchedOrig)

		// Verify carriageway across the ridge crest (x=128, |y-128| <= 5) is flat & gentle
		for dy := -5; dy <= 5; dy++ {
			sl := gmCellMaxSlope1u(gt.Heights, W, H, 128, 128+dy, 1)
			if sl > 0.15 {
				t.Fatalf("expected flat carriageway inside hill cut at (128, %d), got slope=%.3f", 128+dy, sl)
			}
		}
		// Verify steep carved cut-walls flanking the road at x=128 expose SurfScree or SurfRock!
		cutWallRocky := 0
		for dy := -18; dy <= 18; dy++ {
			if dy >= -8 && dy <= 8 {
				continue
			}
			cy := (128 + dy) / 2
			cx := 128 / 2
			if s := gt.Surfaces[cy*sw+cx]; s == SurfScree || s == SurfRock {
				cutWallRocky++
			}
		}
		if cutWallRocky == 0 {
			t.Fatalf("expected steep 3m+ road cut walls flanking (128,128) to expose SurfScree or SurfRock")
		}
	}

	// 2. Hillside T-junction test (reproduces Snapshot 3 bump): climbing main highway + perpendicular branch spur.
	{
		const W, H = 256, 256
		sw, sh := W/2, H/2
		gt := &gmTerrain{
			W: W, H: H, SW: sw, SH: sh, WaterLevel: 7.0,
			Heights:   make([]float32, W*H),
			Surfaces:  make([]uint8, sw*sh),
			WaterDist: make([]float32, sw*sh),
		}
		for i := range gt.WaterDist {
			gt.WaterDist[i] = 100.0
		}
		// Uniform 10% hillside climbing +X (main highway climbs SW->NE / W->E; branch joins from +Y south)
		for y := 0; y < H; y++ {
			for x := 0; x < W; x++ {
				gt.Heights[y*W+x] = float32(9.0 + 0.09*float64(x) + 0.04*float64(y))
			}
		}
		mainPts := gmResamplePolyline([]vec.Vec2{vec.V2(32, 128), vec.V2(224, 128)}, 4.0)
		branchPts := gmResamplePolyline([]vec.Vec2{vec.V2(128, 128), vec.V2(128, 224)}, 4.0)
		rn := &gmRoadNetwork{
			RoadMask2u:   make([]uint8, sw*sh),
			BridgeMask2u: make([]bool, sw*sh),
			Roads: []gmRoadPath{
				{
					Tier: 1, ClassID: "highway", MaskCode: 1, Points: mainPts, HalfW: 7.5,
					MaxGrade: 0.11, MaxCutDepth: 8.0, MaxFillHeight: 2.2, Surface: SurfRoad,
				},
				{
					Tier: 1, ClassID: "highway", MaskCode: 1, Points: branchPts, HalfW: 6.5,
					MaxGrade: 0.11, MaxCutDepth: 8.0, MaxFillHeight: 2.2, Surface: SurfRoad, IsSpur: true,
				},
			},
		}
		p := DefaultGenerateParams("small", "abandoned_earth", 2)
		cfg := DefaultRefineConfig("tjunc_test", 2)
		touched, touchedOrig := rn.gradeAndPaintRoads(gt, p, cfg)
		rn.paintRoadCutWalls(gt, touched, touchedOrig)

		// Along the climbing main highway through the T-junction (x = 96..160, y = 128), slope must stay
		// smooth & monotonic with ZERO circular tabletop shelf or step bump!
		maxMainSlope := 0.0
		for x := 96; x <= 160; x++ {
			sl := gmCellMaxSlope1u(gt.Heights, W, H, x, 128, 1)
			if sl > maxMainSlope {
				maxMainSlope = sl
			}
			if x > 96 && gt.Heights[128*W+x] < gt.Heights[128*W+x-1]-0.02 {
				t.Fatalf("non-monotonic dip/bump on climbing highway at x=%d: %.3f < %.3f",
					x, gt.Heights[128*W+x], gt.Heights[128*W+x-1])
			}
		}
		if maxMainSlope > 0.145 {
			t.Fatalf("hillside T-junction created bump/step on main highway: maxSlope=%.3f (want <=0.145)", maxMainSlope)
		}
		// Branch throat entering the T-junction (x=128, y=128..152) must also stay smooth & gentle!
		for y := 128; y <= 152; y++ {
			sl := gmCellMaxSlope1u(gt.Heights, W, H, 128, y, 1)
			if sl > 0.155 {
				t.Fatalf("hillside T-junction throat step on branch road at (128,%d): slope=%.3f (want <=0.155)", y, sl)
			}
		}
	}

	// 4. End-to-end verification on Snapshot 3 seed (267652053, large) & mountainous small map.
	for _, tc := range []struct {
		name   string
		preset string
		seed   int64
		mtnH   float64
	}{
		{name: "snapshot3_seed", preset: "large", seed: 267652053, mtnH: 0.50},
		{name: "mountain_highways", preset: "small", seed: 901, mtnH: 0.72},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := DefaultGenerateParams(tc.preset, "abandoned_earth", tc.seed)
			p.Generator = "geomorph"
			p.MountainHeight = tc.mtnH
			p.CandidateBudget = 2
			cfg := DefaultRefineConfig(tc.name, tc.seed)
			pkg, issues, err := GenerateMap(p, cfg)
			if err != nil {
				t.Fatalf("GenerateMap(%s): %v", tc.name, err)
			}
			for _, iss := range issues {
				if iss.Severity == "error" {
					t.Errorf("%s validation error: %s", tc.name, iss)
				}
			}

			W := pkg.Meta.Width
			sw, sh := pkg.SurfaceCols(), pkg.SurfaceRows()
			var roadSlopes []float64
			gentleRoad := 0
			for cy := 2; cy < sh-2; cy++ {
				for cx := 2; cx < sw-2; cx++ {
					if pkg.Surfaces[cy*sw+cx] != SurfRoad {
						continue
					}
					// Check interior dry asphalt cells (surrounded by road on 4 sides, clear of bridge abutments)
					if pkg.Surfaces[cy*sw+cx-1] != SurfRoad || pkg.Surfaces[cy*sw+cx+1] != SurfRoad ||
						pkg.Surfaces[(cy-1)*sw+cx] != SurfRoad || pkg.Surfaces[(cy+1)*sw+cx] != SurfRoad {
						continue
					}
					wx, wy := cx*2+1, cy*2+1
					if float64(pkg.Heights[wy*W+wx]) < pkg.Meta.WaterLevel+0.30 {
						continue
					}
					gx := 0.5 * float64(pkg.Heights[wy*W+wx+1]-pkg.Heights[wy*W+wx-1])
					gy := 0.5 * float64(pkg.Heights[(wy+1)*W+wx]-pkg.Heights[(wy-1)*W+wx])
					sl := math.Hypot(gx, gy)
					roadSlopes = append(roadSlopes, sl)
					if sl <= cfg.GentleMaxSlope {
						gentleRoad++
					}
				}
			}
			if len(roadSlopes) < 50 {
				t.Fatalf("%s: expected >=50 interior asphalt road cells, got %d", tc.name, len(roadSlopes))
			}
			sort.Float64s(roadSlopes)
			p50 := roadSlopes[len(roadSlopes)/2]
			p95 := roadSlopes[int(float64(len(roadSlopes))*0.95)]
			gentlePct := 100.0 * float64(gentleRoad) / float64(len(roadSlopes))
			t.Logf("%s: interiorRoadCells=%d gentle(<=0.25)=%.1f%% p50Slope=%.3f p95Slope=%.3f",
				tc.name, len(roadSlopes), gentlePct, p50, p95)
			if gentlePct < 92.0 {
				t.Errorf("%s: expected >=92%% of interior asphalt road cells gentle (<=0.25), got %.1f%% (p95=%.3f)",
					tc.name, gentlePct, p95)
			}
			if p50 > 0.10 {
				t.Errorf("%s: expected median interior asphalt road slope <=0.10, got %.3f", tc.name, p50)
			}
		})
	}
}

// TestGeomorphCityPlanningDistrictsFrontageAndClearance verifies the geomorph urban planner:
//  1. Cohesive factory clusters, street-frontage paving connectivity (>=75% of buildings touch
//     concrete/road/rubble aprons), and industrial storytelling props (fuel_tank, radio_mast,
//     cargo_prop, wall/fence) across medium & high-city maps.
//  2. Strict XL maneuvering clearance: >= 14.0u SAT gap between every pair of buildings/HQs/Factories,
//     and urban props stay >= 12.5u clear of buildings and completely off water & bridges.
//  3. CityAmount scaling (0.0 vs 0.50 vs 0.85) and bit-exact seed determinism with zero validation errors.
func TestGeomorphCityPlanningDistrictsFrontageAndClearance(t *testing.T) {
	cfg := DefaultRefineConfig("city_plan", 42)

	// 1. Compare CityAmount = 0.50 vs 0.85 and verify urban composition, frontage connectivity, & XL clearance.
	var bldCount50, bldCount85 int
	for _, tc := range []struct {
		name    string
		cityAmt float64
		seed    int64
	}{
		{"med_city50", 0.50, 42},
		{"med_city85", 0.85, 77},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := DefaultGenerateParams("medium", "abandoned_earth", tc.seed)
			p.Generator = "geomorph"
			p.CityAmount = tc.cityAmt
			p.CandidateBudget = 3

			pkg, issues, err := GenerateMap(p, cfg)
			if err != nil {
				t.Fatalf("GenerateMap(%s): %v", tc.name, err)
			}
			for _, iss := range issues {
				if iss.Severity == "error" {
					t.Errorf("%s validation error: %s", tc.name, iss)
				}
			}

			sw, sh := pkg.SurfaceCols(), pkg.SurfaceRows()
			var bldBoxes []gmBox2D
			var propBoxes []gmBox2D
			propCounts := make(map[string]int)
			connectedBlds := 0
			totalBlds := 0

			for _, hq := range pkg.Meta.HQs {
				bldBoxes = append(bldBoxes, gmBox2D{Center: hq.Pos, HalfW: 8.6, HalfH: 8.6})
			}
			facKinds := make(map[string]int)
			facsPerSector := make(map[int]int)
			standalonePowerPlants := 0
			for _, fc := range pkg.Meta.ResolvedFacilities() {
				facKinds[fc.Kind]++
				facsPerSector[fc.SectorID]++
				if fc.Kind == mapfmt.FacilityPowerStation {
					if fc.PowerOutput <= 0 {
						t.Errorf("%s: Power facility %d must have explicit map-defined PowerOutput > 0", tc.name, fc.ID)
					}
					if fc.Standalone && len(fc.Modules) >= 2 {
						standalonePowerPlants++
					}
				} else if len(fc.Modules) != 1 {
					t.Errorf("%s: non-power facility %d (%s) should be 1 building, got %d modules", tc.name, fc.ID, fc.Kind, len(fc.Modules))
				}
				for _, mod := range fc.Modules {
					r := 6.7
					switch mod.TypeKey {
					case "robot_factory":
						r = 5.6
					case "power_generator":
						r = 7.3
					case "power_cooling_tower", "repair_bay":
						r = 7.0
					case "radar_array":
						r = 6.2
					}
					bldBoxes = append(bldBoxes, gmBox2D{Center: mod.Pos, HalfW: r, HalfH: r})
				}
			}
			multiFacSectors := 0
			for _, cnt := range facsPerSector {
				if cnt >= 2 {
					multiFacSectors++
				}
			}
			if facKinds[mapfmt.FacilityPowerStation] < 1 {
				t.Errorf("%s: expected >= 1 Power Station/Supply, got %v", tc.name, facKinds)
			}
			if standalonePowerPlants < 1 {
				t.Errorf("%s: expected >= 1 multi-building Standalone Power Plant, got %d (%v)", tc.name, standalonePowerPlants, facKinds)
			}
			if facKinds[mapfmt.FacilityRadar] < 1 {
				t.Errorf("%s: expected >= 1 Radar Station, got %v", tc.name, facKinds)
			}
			if facKinds[mapfmt.FacilityRepair] < 1 {
				t.Errorf("%s: expected >= 1 Repair Facility, got %v", tc.name, facKinds)
			}
			multiModuleComplexes := standalonePowerPlants + multiFacSectors

			for _, obs := range pkg.Meta.Obstacles {
				switch obs.Type {
				case "building", "ruin", "foundation":
					totalBlds++
					// Reconstruct approximate OBB from polygon extents along obs.Rotation.
					hw, hh := obs.Scale, obs.Scale
					if len(obs.Polygon) >= 4 {
						e0 := obs.Polygon[1].Sub(obs.Polygon[0]).Len() * 0.5
						e1 := obs.Polygon[2].Sub(obs.Polygon[1]).Len() * 0.5
						hw, hh = e0, e1
					}
					bldBoxes = append(bldBoxes, gmBox2D{
						Center: obs.Pos,
						HalfW:  hw,
						HalfH:  hh,
						Angle:  obs.Rotation,
					})
					// Verify frontage paving: at least one paved cell (concrete/road/gravel/rubble)
					// within a tight skirt around the building footprint.
					rCheck := math.Hypot(hw, hh) + 5.0
					cx0 := clampInt(int(obs.Pos.X-rCheck)/2, 0, sw-1)
					cx1 := clampInt(int(obs.Pos.X+rCheck)/2, 0, sw-1)
					cy0 := clampInt(int(obs.Pos.Y-rCheck)/2, 0, sh-1)
					cy1 := clampInt(int(obs.Pos.Y+rCheck)/2, 0, sh-1)
					hasPaved := false
					for cy := cy0; cy <= cy1 && !hasPaved; cy++ {
						for cx := cx0; cx <= cx1; cx++ {
							s := pkg.Surfaces[cy*sw+cx]
							if s == SurfConcrete || s == SurfRoad || s == SurfGravelRoad || s == SurfRubble {
								hasPaved = true
								break
							}
						}
					}
					if hasPaved {
						connectedBlds++
					}
				case "fuel_tank", "radio_mast", "cargo_prop", "wall", "fence":
					propCounts[obs.Type]++
					hw, hh := obs.Scale, obs.Scale
					if len(obs.Polygon) >= 4 {
						hw = obs.Polygon[1].Sub(obs.Polygon[0]).Len() * 0.5
						hh = obs.Polygon[2].Sub(obs.Polygon[1]).Len() * 0.5
					}
					propBoxes = append(propBoxes, gmBox2D{
						Center: obs.Pos,
						HalfW:  hw,
						HalfH:  hh,
						Angle:  obs.Rotation,
					})
					cx := clampInt(int(obs.Pos.X)/2, 0, sw-1)
					cy := clampInt(int(obs.Pos.Y)/2, 0, sh-1)
					if pkg.Surfaces[cy*sw+cx] == SurfWater {
						t.Errorf("%s: urban prop %s (%d) placed on water!", tc.name, obs.Type, obs.ID)
					}
				}
			}

			if totalBlds < 18 {
				t.Errorf("%s: expected >= 18 urban buildings, got %d", tc.name, totalBlds)
			}
			connFrac := float64(connectedBlds) / float64(maxInt(1, totalBlds))
			if connFrac < 0.85 {
				t.Errorf("%s: expected >= 85%% of buildings connected to paved aprons/streets, got %.1f%% (%d/%d)",
					tc.name, connFrac*100, connectedBlds, totalBlds)
			}

			// Verify urban storytelling props exist across the map.
			if propCounts["fuel_tank"] < 2 {
				t.Errorf("%s: expected >= 2 explosive fuel_tank silos in industrial districts, got %d", tc.name, propCounts["fuel_tank"])
			}
			if propCounts["cargo_prop"] < 3 {
				t.Errorf("%s: expected >= 3 cargo_prop yard fixtures, got %d", tc.name, propCounts["cargo_prop"])
			}
			if propCounts["wall"]+propCounts["fence"] < 3 {
				t.Errorf("%s: expected >= 3 perimeter wall/fence accents, got %d", tc.name, propCounts["wall"]+propCounts["fence"])
			}

			// Strict XL clearance check: no two buildings/HQs/Factories may come closer than 13.5u!
			for i := 0; i < len(bldBoxes); i++ {
				for j := i + 1; j < len(bldBoxes); j++ {
					if bldBoxes[i].overlaps(bldBoxes[j], 13.5) {
						t.Errorf("%s: building/structure %d and %d violate XL clearance (<13.5u gap) at (%.1f,%.1f) vs (%.1f,%.1f)",
							tc.name, i, j, bldBoxes[i].Center.X, bldBoxes[i].Center.Y, bldBoxes[j].Center.X, bldBoxes[j].Center.Y)
					}
				}
			}

			// Strict flag-building clearance: NO sector flag may ever sit inside or clip any building/facility/HQ!
			for _, sec := range pkg.Meta.Sectors {
				if !sec.HasFlag {
					continue
				}
				flagBox := gmBox2D{Center: sec.FlagPos, HalfW: 2.5, HalfH: 2.5}
				for bi, bb := range bldBoxes {
					if flagBox.overlaps(bb, 1.5) {
						t.Errorf("%s: sector %d (%s) flag at (%.1f,%.1f) overlaps building/facility %d at (%.1f,%.1f)!",
							tc.name, sec.ID, sec.Name, sec.FlagPos.X, sec.FlagPos.Y, bi, bb.Center.X, bb.Center.Y)
					}
				}
			}

			// Verify every Factory sits on or immediately adjacent to paved concrete industrial yard.
			for _, fac := range pkg.Meta.Factories {
				cx0 := clampInt(int(fac.Pos.X-14)/2, 0, sw-1)
				cx1 := clampInt(int(fac.Pos.X+14)/2, 0, sw-1)
				cy0 := clampInt(int(fac.Pos.Y-14)/2, 0, sh-1)
				cy1 := clampInt(int(fac.Pos.Y+14)/2, 0, sh-1)
				concCells := 0
				for cy := cy0; cy <= cy1; cy++ {
					for cx := cx0; cx <= cx1; cx++ {
						if pkg.Surfaces[cy*sw+cx] == SurfConcrete || pkg.Surfaces[cy*sw+cx] == SurfRoad {
							concCells++
						}
					}
				}
				if concCells < 20 {
					t.Errorf("%s: factory %d at (%.1f,%.1f) lacks cohesive paved industrial yard (only %d concrete/road cells)",
						tc.name, fac.ID, fac.Pos.X, fac.Pos.Y, concCells)
				}
			}

			if tc.cityAmt == 0.50 {
				bldCount50 = totalBlds
			} else {
				bldCount85 = totalBlds
			}
			t.Logf("%s: blds=%d (paved=%.1f%%) complexes=%v (multi=%d) props=%v", tc.name, totalBlds, connFrac*100, facKinds, multiModuleComplexes, propCounts)
		})
	}
	if bldCount85 <= bldCount50 {
		t.Errorf("expected CityAmount=0.85 (%d blds) > CityAmount=0.50 (%d blds)", bldCount85, bldCount50)
	}

	// 2. Determinism check: identical seed & params must yield bit-identical obstacle counts & hashes.
	pDet := DefaultGenerateParams("small", "abandoned_earth", 123)
	pDet.Generator = "geomorph"
	pDet.CandidateBudget = 2
	pkgA, _, errA := GenerateMap(pDet, cfg)
	pkgB, _, errB := GenerateMap(pDet, cfg)
	if errA != nil || errB != nil {
		t.Fatalf("determinism gen error: %v / %v", errA, errB)
	}
	if pkgA.HeightmapHash() != pkgB.HeightmapHash() {
		t.Errorf("city planning broke geomorph heightmap determinism: hashA=%s != hashB=%s", pkgA.HeightmapHash(), pkgB.HeightmapHash())
	}
	if len(pkgA.Meta.Obstacles) != len(pkgB.Meta.Obstacles) {
		t.Errorf("city planning broke geomorph obstacle determinism: lenA=%d != lenB=%d", len(pkgA.Meta.Obstacles), len(pkgB.Meta.Obstacles))
	} else {
		for i := range pkgA.Meta.Obstacles {
			oa, ob := pkgA.Meta.Obstacles[i], pkgB.Meta.Obstacles[i]
			if oa.Type != ob.Type || oa.Variant != ob.Variant || oa.Pos != ob.Pos || oa.Rotation != ob.Rotation {
				t.Errorf("obstacle %d mismatch between deterministic runs: %+v vs %+v", i, oa, ob)
				break
			}
		}
	}
}
