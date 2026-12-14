package mapgen

import (
	"flag"
	"math"
	"strings"
	"testing"
	"time"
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
