package mapgen

import (
	"fmt"
	"math"
	"runtime"
	"sort"
	"time"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

type gmMacroCandidate struct {
	idx      int
	seed     int64
	rngState uint64
	gh       *geomorphHydro
	zl       *gmZoneLayout
	hydroMS  float64
	zonesMS  float64
}

type gmFullCandidate struct {
	idx         int
	pkg         *mapfmt.MapPackage
	issues      []ValidationIssue
	errCount    int
	fairness    realFairnessReport
	score       float64
	stageTiming MapgenTimings
	extraCounts MapgenFeatureCounts
}

const geomorphDefaultWaterLevel = 7.0

// generateGeomorphMap runs the completely standalone Geography-First FastScape "geomorph" pipeline
// with a deterministic two-tier parallel tournament (4u macro screen -> 1u/2u full synthesis +
// S..XL validation + real-terrain Dijkstra fairness audit) and full structured MapgenTelemetry.
func generateGeomorphMap(p GenerateParams, spec presetSpec, cfg RefineConfig) (*mapfmt.MapPackage, []ValidationIssue, error) {
	tStart := time.Now()

	// Geomorph uses a raised WaterLevel datum (7.0 inside [0..64]) so major trunk rivers, contour lakes,
	// and estuaries have ~6.8m of real underwater bathymetry headroom while preserving 57m of mountain relief.
	if cfg.WaterLevel <= 2.05 {
		cfg.WaterLevel = geomorphDefaultWaterLevel
	}

	// Parallel tournament budget: fast enough for 2.5-6s on M1 Pro even at huge (2048x1536)!
	macroN := maxInt(spec.MacroN, 26)
	fullK := minInt(spec.FullK, 5)
	if p.Width*p.Height >= 2048*1536 {
		macroN = 16
		fullK = 5
	}
	if p.CandidateBudget == 1 {
		macroN = 1
		fullK = 1
	} else if p.CandidateBudget > 1 {
		fullK = p.CandidateBudget
		macroN = maxInt(fullK*3, 10)
	}

	workers := runtime.GOMAXPROCS(0)
	if workers < 1 {
		workers = 1
	}

	// --- TIER 1: Parallel 4u Tectonics + FastScape + Hydrology + Geography-First BSP Zones ---
	t1Start := time.Now()
	macros := make([]gmMacroCandidate, macroN)
	runParallel(macroN, workers, func(i int) {
		cSeed := int64(hash2D(int64(i), 0x6b2f91, p.Seed))
		rng := newRNG(cSeed, 0x202)
		th := time.Now()
		gh := buildGeomorphHydro(p, cfg, rng)
		hydroMS := float64(time.Since(th).Microseconds()) / 1000.0
		tz := time.Now()
		zl := buildGeomorphZones(gh, p, cfg, rng)
		zonesMS := float64(time.Since(tz).Microseconds()) / 1000.0
		macros[i] = gmMacroCandidate{
			idx:      i,
			seed:     cSeed,
			rngState: rng.Uint64(),
			gh:       gh,
			zl:       zl,
			hydroMS:  hydroMS,
			zonesMS:  zonesMS,
		}
	})
	tier1MS := float64(time.Since(t1Start).Microseconds()) / 1000.0

	sort.Slice(macros, func(i, j int) bool {
		if math.Abs(macros[i].zl.MacroScore-macros[j].zl.MacroScore) > 1e-6 {
			return macros[i].zl.MacroScore > macros[j].zl.MacroScore
		}
		return macros[i].idx < macros[j].idx
	})

	// --- TIER 2: Parallel 1u/2u Terrain, Roads/Bridges, Settlements, Ecology & Validation ---
	t2Start := time.Now()
	if fullK > len(macros) {
		fullK = len(macros)
	}
	var best *gmFullCandidate
	totalFullEvaluated := 0

	evalBatch := func(batch []gmMacroCandidate) {
		results := make([]gmFullCandidate, len(batch))
		totalFullEvaluated += len(batch)
		runParallel(len(batch), minInt(workers, len(batch)), func(i int) {
			mc := &batch[i]
			results[i] = synthesizeGeomorphCandidate(mc, p, cfg)
		})
		for i := range results {
			r := results[i]
			if best == nil || r.score > best.score+1e-6 || (math.Abs(r.score-best.score) <= 1e-6 && r.idx < best.idx) {
				cp := r
				best = &cp
			}
		}
	}

	evalBatch(macros[:fullK])

	// Safety fallback batches:
	//   - Up to maxFairRetries batches when fairness is below our 0.984 tournament target
	//   - Up to maxHardRetries batches when any hard validation error or factory half/kind mismatch remains
	maxFairRetries := 2
	maxHardRetries := 4
	fairTarget := 0.984
	isHuge := p.Width*p.Height >= 2048*1536
	if isHuge {
		maxFairRetries = 1
		maxHardRetries = 2
		fairTarget = 0.968
	}
	batchStart := fullK
	for retries := 0; retries < maxHardRetries && best != nil && batchStart < len(macros); retries++ {
		hardFail := best.errCount > 0 || best.fairness.HalfMismatch > 0 || best.fairness.KindMismatch > 0
		fairFail := retries < maxFairRetries && best.fairness.Score < fairTarget && (!isHuge || time.Since(tStart) < 6500*time.Millisecond)
		if !hardFail && !fairFail {
			break
		}
		batchEnd := minInt(len(macros), batchStart+maxInt(5, fullK))
		evalBatch(macros[batchStart:batchEnd])
		batchStart = batchEnd
	}
	tier2MS := float64(time.Since(t2Start).Microseconds()) / 1000.0

	if best == nil || best.pkg == nil {
		return nil, nil, fmt.Errorf("geomorph: failed to synthesize any candidate map")
	}

	totalMS := float64(time.Since(tStart).Microseconds()) / 1000.0

	// Stamp canonical metadata, parameters, and full structured MapgenTelemetry!
	best.pkg.Meta.Name = p.Name
	best.pkg.Meta.Seed = p.Seed
	best.pkg.Meta.Biome = p.Biome
	best.pkg.Meta.GeneratorVersion = "0.4.0-geomorph-fastscape"

	timings := best.stageTiming
	timings.TotalMS = round2(totalMS)
	timings.Tier1MS = round2(tier1MS)
	timings.Tier2MS = round2(tier2MS)
	timings.MacroCandidates = macroN
	timings.FullCandidates = totalFullEvaluated
	timings.WinnerIndex = best.idx
	timings.ValidationErrs = best.errCount

	tele := ComputeMapgenTelemetry(best.pkg, p, cfg, timings, best.fairness, &best.extraCounts)

	best.pkg.Meta.Parameters = map[string]any{
		"generator":          p.Generator,
		"preset":             p.Preset,
		"biome":              p.Biome,
		"zoneCount":          len(best.pkg.Meta.Sectors),
		"waterAmount":        p.WaterAmount,
		"waterStyle":         p.WaterStyle,
		"mountainAmount":     p.MountainAmount,
		"mountainHeight":     p.MountainHeight,
		"erosion":            p.Erosion,
		"rockAmount":         p.RockAmount,
		"featureScale":       p.FeatureScale,
		"vegetation":         p.Vegetation,
		"cityAmount":         p.CityAmount,
		"roadAmount":         p.RoadAmount,
		"humidity":           p.Humidity,
		"wreckAmount":        p.WreckAmount,
		"economyRichness":    p.EconomyRichness,
		"powerupCount":       p.PowerupCount,
		"fairnessScore":      round3(best.fairness.Score),
		"factoryParity":      round3(best.fairness.FactoryParity),
		"powerParity":        round3(best.fairness.PowerParity),
		"reachParity":        round3(best.fairness.ReachParity),
		"flagParity":         round3(best.fairness.FlagParity),
		"supportParity":      round3(best.fairness.SupportParity),
		"vehicleParity":      round3(best.fairness.VehicleParity),
		"blueFactories":      best.fairness.BlueFactories,
		"contestedFactories": best.fairness.ContestedFactories,
		"redFactories":       best.fairness.RedFactories,
		"bluePower":          round2(best.fairness.BluePower),
		"contestedPower":     round2(best.fairness.ContestedPower),
		"redPower":           round2(best.fairness.RedPower),
		"hiddenEnclaves":     best.extraCounts.HiddenEnclaves,
		"abandonedVehicles":  len(best.pkg.Meta.AbandonedVehicles),
		"battleWrecks":       len(best.pkg.Meta.BattleWrecks),
		"bridges":            len(best.pkg.Meta.Bridges),
		"roundabouts":        best.extraCounts.Roundabouts,
		"mapgenTelemetry":    tele,
	}

	return best.pkg, best.issues, nil
}

func synthesizeGeomorphCandidate(mc *gmMacroCandidate, p GenerateParams, cfg RefineConfig) gmFullCandidate {
	rng := newRNG(mc.seed, mc.rngState^0x7c3e55)
	gh := mc.gh
	zl := &gmZoneLayout{
		Zones:      append([]gmZone(nil), mc.zl.Zones...),
		Edges:      mc.zl.Edges,
		Adj:        mc.zl.Adj,
		HQ0:        mc.zl.HQ0,
		HQ1:        mc.zl.HQ1,
		MacroScore: mc.zl.MacroScore,
	}

	// Stages 5–6: 1u Catmull-Rom + UberFBM2D + Fluvial Terraces + Bathymetry + 2u TWI Soils
	tTer := time.Now()
	gt := buildGeomorphTerrain(gh, zl, p, cfg, rng)
	// Finalize every zone's HubPos against the exact carved 1u terrain so Stage 7 roads and Stage 8
	// settlements/flags share ONE guaranteed-dry source of truth.
	reconcileGeomorphZoneHubsWithTerrain(zl, gt, cfg)
	terMS := float64(time.Since(tTer).Microseconds()) / 1000.0

	// Stage 7: Branch-aware A* Roads, 3D Segmented Bridges, Crossroads, Roundabouts & Bypass Fords
	tRd := time.Now()
	rn := buildGeomorphRoads(gh, zl, gt, p, cfg, rng)
	rdMS := float64(time.Since(tRd).Microseconds()) / 1000.0

	// Stage 7.5: Post-road multi-class geodesic field & objective equalization targets for Stage 8!
	tSt := time.Now()
	initGF := computeMultiClassGeodesicField(
		gt.Heights, gt.Surfaces, rn.Bridges, gt.W, gt.H, gt.WaterLevel,
		zl.Zones[zl.HQ0].HubPos, zl.Zones[zl.HQ1].HubPos, cfg,
	)
	initTargets := rebalancePostRoadObjectives(zl, gt, rn, initGF, p, cfg, rng, false)

	// Stage 8: Geodesic-Balanced HQs/Factories/Flags, Terrace Compounds & 50/30/20 Hidden Enclaves
	st := buildGeomorphSettlements(gh, zl, gt, rn, initGF, initTargets, p, cfg, rng)
	stMS := float64(time.Since(tSt).Microseconds()) / 1000.0

	// Stage 9: Paired Vehicles, Calibrated Battlegrounds, Geomorphic Rocks, 6-Species Trees, Reeds & Bushes
	tEco := time.Now()
	eco := buildGeomorphEcology(gh, zl, gt, rn, st, p, cfg, rng)
	ecoMS := float64(time.Since(tEco).Microseconds()) / 1000.0

	// Final water-surface consistency sync so SurfWater matches Heights < WaterLevel - 0.12 everywhere.
	syncGeomorphWaterSurfaces(gt.Heights, gt.Surfaces, gt.W, gt.H, gt.WaterLevel)

	// Rasterize 2u SectorGrid directly from geography-first BSP polygons.
	sectorGrid := rasterizeGeomorphSectorGrid(zl, gt.SW, gt.SH)

	// Expose real riverbed terrain on shallow wading reaches (<= MaxWadeDepth), keeping SurfWater ("deep_water") only in deep channels/lakes.
	var fordMask []bool
	if rn != nil && len(rn.RoadMask2u) == len(gt.Surfaces) {
		fordMask = make([]bool, len(gt.Surfaces))
		for i, m := range rn.RoadMask2u {
			fordMask[i] = (m == 1 || m == 2) && (len(rn.BridgeMask2u) != len(gt.Surfaces) || !rn.BridgeMask2u[i])
		}
	}
	exposeShallowRiverbedSurfaces(gt.Heights, gt.Surfaces, gt.W, gt.H, gt.WaterLevel, p.Biome, fordMask, cfg.ResolvedGameData())

	// Re-enforce downslope talus continuity on final heights/surfaces so newly exposed shallow riverbeds
	// and carved road cuts never leave a waterline grass cell downslope of rock/scree.
	{
		sw, sh := gt.SW, gt.SH
		waterMask := make([]bool, sw*sh)
		cellH := make([]float64, sw*sh)
		for cy := 0; cy < sh; cy++ {
			wy0, wy1 := cy*2, minInt(gt.H-1, cy*2+1)
			for cx := 0; cx < sw; cx++ {
				wx0, wx1 := cx*2, minInt(gt.W-1, cx*2+1)
				idx := cy*sw + cx
				cellH[idx] = 0.25 * (float64(gt.Heights[wy0*gt.W+wx0]) + float64(gt.Heights[wy0*gt.W+wx1]) +
					float64(gt.Heights[wy1*gt.W+wx0]) + float64(gt.Heights[wy1*gt.W+wx1]))
				if gt.Surfaces[idx] == SurfWater {
					waterMask[idx] = true
				}
			}
		}
		finalWaterDist := make([]float32, sw*sh)
		computeWaterDistanceField(waterMask, finalWaterDist, sw, sh)
		enforceGeomorphDownslopeTalus(gt.Surfaces, cellH, finalWaterDist, sw, sh)
	}

	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:              p.Name,
			Width:             gt.W,
			Height:            gt.H,
			MaxHeight:         cfg.MaxHeight,
			WaterLevel:        gt.WaterLevel,
			Biome:             p.Biome,
			Seed:              p.Seed,
			GeneratorVersion:  "0.4.0-geomorph-fastscape",
			Obstacles:         eco.Obstacles,
			Trees:             eco.Trees,
			Bridges:           rn.Bridges,
			Sectors:           st.Sectors,
			SectorGridRLE:     mapfmt.EncodeRLE(sectorGrid),
			HQs:               st.HQs,
			Factories:         st.Factories,
			Facilities:        st.Facilities,
			AbandonedVehicles: eco.AbandonedVehicles,
			BattleWrecks:      eco.BattleWrecks,
			Spots:             st.Spots,
		},
		Heights:    gt.Heights,
		Surfaces:   gt.Surfaces,
		SectorGrid: sectorGrid,
	}

	// Stage 10: S..XL Clearance & Reachability Validation + Real-Terrain Dijkstra Fairness Audit
	tVal := time.Now()
	issues := Validate(pkg, nil, cfg)
	errCnt := 0
	for _, iss := range issues {
		if iss.Severity == "error" {
			errCnt++
		}
	}
	fair := EvaluateFairness(pkg, cfg)
	valMS := float64(time.Since(tVal).Microseconds()) / 1000.0

	// Directly maximize composite EvaluateFairness Score among valid, mismatch-free candidates,
	// with gentle tie-breaking toward balanced factory, power, and flag curves.
	score := fair.Score + 0.02*fair.FactoryParity + 0.02*fair.PowerParity + 0.01*fair.FlagParity
	if errCnt > 0 {
		score -= 1000.0 * float64(errCnt)
	}
	if fair.HalfMismatch > 0 {
		score -= 450.0 * float64(fair.HalfMismatch)
	}
	if fair.KindMismatch > 0 {
		score -= 220.0 * float64(fair.KindMismatch)
	}
	if fair.PowerMismatch > 0.5 {
		score -= 12.0 * fair.PowerMismatch
	}

	// Collect rich feature counts for MapgenTelemetry.
	playableIsl, eyots := 0, 0
	for _, isl := range gh.Islands {
		if isl.Playable {
			playableIsl++
		} else {
			eyots++
		}
	}
	extra := MapgenFeatureCounts{
		Rivers:              len(gh.Rivers),
		Lakes:               len(gh.Lakes),
		PlayableIslands:     playableIsl,
		Eyots:               eyots,
		Oxbows:              len(gh.Oxbows),
		Fords:               len(rn.BypassFords),
		Roundabouts:         len(rn.Roundabouts),
		HiddenEnclaves:      len(st.Enclaves),
		EnclavesNoRoad:      st.EnclaveNone,
		EnclavesGravelSpur:  st.EnclaveGravel,
		EnclavesAsphaltSpur: st.EnclaveAsphalt,
		TreeSpecies:         eco.TreeSpeciesCount,
		WreckZones:          eco.WreckZonesCount,
	}

	return gmFullCandidate{
		idx:      mc.idx,
		pkg:      pkg,
		issues:   issues,
		errCount: errCnt,
		fairness: fair,
		score:    score,
		stageTiming: MapgenTimings{
			HydroMS:        round2(mc.hydroMS),
			ZonesMS:        round2(mc.zonesMS),
			TerrainMS:      round2(terMS),
			RoadsBridgesMS: round2(rdMS),
			SettlementsMS:  round2(stMS),
			EcologyMS:      round2(ecoMS),
			ValidationMS:   round2(valMS),
		},
		extraCounts: extra,
	}
}

// rasterizeGeomorphSectorGrid assigns each 2u cell to its containing geography-first zone polygon,
// with nearest-centroid fallback for boundary ties so there are never orphaned cells.
func rasterizeGeomorphSectorGrid(zl *gmZoneLayout, sw, sh int) []int16 {
	grid := make([]int16, sw*sh)
	n := len(zl.Zones)
	if n == 0 {
		return grid
	}
	// Precompute polygon AABBs for fast rejection.
	type bbox struct{ minX, minY, maxX, maxY float64 }
	boxes := make([]bbox, n)
	for i, z := range zl.Zones {
		b := bbox{1e9, 1e9, -1e9, -1e9}
		for _, pt := range z.Poly {
			if pt.X < b.minX {
				b.minX = pt.X
			}
			if pt.X > b.maxX {
				b.maxX = pt.X
			}
			if pt.Y < b.minY {
				b.minY = pt.Y
			}
			if pt.Y > b.maxY {
				b.maxY = pt.Y
			}
		}
		boxes[i] = b
	}

	for cy := 0; cy < sh; cy++ {
		wy := float64(cy*2) + 1.0
		row := cy * sw
		for cx := 0; cx < sw; cx++ {
			wx := float64(cx*2) + 1.0
			pt := vec.V2(wx, wy)
			assigned := -1
			for i := 0; i < n; i++ {
				b := boxes[i]
				if wx < b.minX-0.5 || wx > b.maxX+0.5 || wy < b.minY-0.5 || wy > b.maxY+0.5 {
					continue
				}
				if gmPointInPoly(pt, zl.Zones[i].Poly) {
					assigned = i
					break
				}
			}
			if assigned < 0 {
				bestD := math.Inf(1)
				for i, z := range zl.Zones {
					if d := pt.DistSq(z.Centroid); d < bestD {
						bestD = d
						assigned = i
					}
				}
			}
			grid[row+cx] = int16(assigned)
		}
	}
	return grid
}
