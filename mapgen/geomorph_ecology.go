package mapgen

import (
	"math"
	"sort"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// gmEcology holds Stage 9 outputs: rocks/boulders, habitat-matched 6-species trees, 3D reeds,
// climate bushes, calibrated battlegrounds (wrecks & barricades), and paired abandoned vehicles.
type gmEcology struct {
	Obstacles         []mapfmt.ObstacleSpec
	Trees             []mapfmt.TreeSpec
	AbandonedVehicles []mapfmt.VehicleSpec
	BattleWrecks      []mapfmt.VehicleSpec

	// Detailed feature counts for telemetry
	RockCount        int
	BushCount        int
	ReedsCount       int
	WreckZonesCount  int
	TreeSpeciesCount map[string]int
}

type gmPlacedDisk struct {
	pos vec.Vec2
	r   float64
}

type gmSpatialHash struct {
	cellSize float64
	cols     int
	rows     int
	buckets  [][]gmPlacedDisk
}

func newGMSpatialHash(W, H int, cellSize float64) *gmSpatialHash {
	cols := maxInt(1, int(math.Ceil(float64(W)/cellSize)))
	rows := maxInt(1, int(math.Ceil(float64(H)/cellSize)))
	return &gmSpatialHash{
		cellSize: cellSize,
		cols:     cols,
		rows:     rows,
		buckets:  make([][]gmPlacedDisk, cols*rows),
	}
}

func (sh *gmSpatialHash) add(pos vec.Vec2, r float64) {
	cx := clampInt(int(pos.X/sh.cellSize), 0, sh.cols-1)
	cy := clampInt(int(pos.Y/sh.cellSize), 0, sh.rows-1)
	idx := cy*sh.cols + cx
	sh.buckets[idx] = append(sh.buckets[idx], gmPlacedDisk{pos: pos, r: r})
}

func (sh *gmSpatialHash) collides(pos vec.Vec2, r, pad float64) bool {
	reach := r + pad + 14.0
	cx0 := clampInt(int((pos.X-reach)/sh.cellSize), 0, sh.cols-1)
	cx1 := clampInt(int((pos.X+reach)/sh.cellSize), 0, sh.cols-1)
	cy0 := clampInt(int((pos.Y-reach)/sh.cellSize), 0, sh.rows-1)
	cy1 := clampInt(int((pos.Y+reach)/sh.cellSize), 0, sh.rows-1)
	for cy := cy0; cy <= cy1; cy++ {
		row := cy * sh.cols
		for cx := cx0; cx <= cx1; cx++ {
			for _, d := range sh.buckets[row+cx] {
				lim := d.r + r + pad
				if pos.DistSq(d.pos) < lim*lim {
					return true
				}
			}
		}
	}
	return false
}

// buildGeomorphEcology executes Stage 9 of the standalone "geomorph" generator:
//   - Paired claimable neutral AbandonedVehicles (from ResolvePowerupSplit, prioritizing enclaves!)
//   - Calibrated BattleWrecks & tactical flashpoints (0.0 = 0 wrecks, 0.5 = ~half of zones,
//     1.0 = 100% of zones + derelict border checkpoints at off-map highway stubs)
//   - Geomorphic rocks & boulders (RockAmount nonlinear around 0.50 = normal temperate!)
//   - Soil-depth & habitat-matched 6-species trees (pine, oak, cypress, willow, birch, snag) with
//     SurfForestFloor painted beneath mature woodland canopies, and poor tree growth on rock/scree
//   - 3D waterside reeds on marsh/swamp/oxbow/river margins (clear of sandy/rocky beaches & fords)
//   - 6 climate-matched bush variants (temperate 0..3 vs Arid Sage 4 & Desert Thorn 5).
func buildGeomorphEcology(
	gh *geomorphHydro,
	zl *gmZoneLayout,
	gt *gmTerrain,
	rn *gmRoadNetwork,
	st *gmSettlements,
	p GenerateParams,
	cfg RefineConfig,
	rng *splitMixRNG,
) *gmEcology {
	W, H := gt.W, gt.H
	sw, sh := gt.SW, gt.SH
	wl := gt.WaterLevel

	eco := &gmEcology{
		Obstacles:        append([]mapfmt.ObstacleSpec(nil), st.Obstacles...),
		TreeSpeciesCount: make(map[string]int),
	}
	nextObsID := st.NextObsID
	nextTreeID := 1

	solidHash := newGMSpatialHash(W, H, 24.0)
	softHash := newGMSpatialHash(W, H, 16.0)
	for _, b := range st.BuildingBoxes {
		solidHash.add(b.Center, b.radius()+2.0)
	}
	for _, pb := range st.PropBoxes {
		solidHash.add(pb.Center, pb.radius()+1.5)
	}
	for _, prot := range st.Protected {
		solidHash.add(prot.Center, prot.radius())
	}

	inProtected := func(pos vec.Vec2, pad float64) bool {
		probe := gmBox2D{Center: pos, HalfW: pad, HalfH: pad}
		for _, prot := range st.Protected {
			if probe.overlaps(prot, 1.5) {
				return true
			}
		}
		return false
	}

	isOnRoadOrBridge := func(pos vec.Vec2, marginCells int) bool {
		cx := clampInt(int(pos.X)/2, 0, sw-1)
		cy := clampInt(int(pos.Y)/2, 0, sh-1)
		for dy := -marginCells; dy <= marginCells; dy++ {
			ny := clampInt(cy+dy, 0, sh-1)
			for dx := -marginCells; dx <= marginCells; dx++ {
				nx := clampInt(cx+dx, 0, sw-1)
				idx := ny*sw + nx
				if rn.BridgeMask2u[idx] || rn.RoadMask2u[idx] == 1 || rn.RoadMask2u[idx] == 2 {
					return true
				}
			}
		}
		return false
	}

	isDryGentle := func(pos vec.Vec2, maxSl float64) bool {
		if !gmInsideMap(pos, W, H, 12.0) {
			return false
		}
		cx := clampInt(int(pos.X)/2, 0, sw-1)
		cy := clampInt(int(pos.Y)/2, 0, sh-1)
		idx := cy*sw + cx
		if gt.Surfaces[idx] == SurfWater || gt.Surfaces[idx] == SurfLava || rn.BridgeMask2u[idx] {
			return false
		}
		if gt.sampleHeight1u(pos.X, pos.Y) < wl+0.20 {
			return false
		}
		return gmCellMaxSlope1u(gt.Heights, W, H, int(pos.X), int(pos.Y), 2) <= maxSl
	}

	// --- 1. Calibrated Battlegrounds, Rusted BattleWrecks & Derelict Checkpoints ---
	//   WreckAmount <= 0.02 -> 0 wrecks, 0 barricades
	//   WreckAmount == 0.50 -> ~50% of zones (every second zone, balanced across halves!)
	//   WreckAmount >= 0.95 -> 100% of zones + derelict border checkpoints!
	if p.WreckAmount > 0.02 {
		nextObsID = eco.placeBattlegrounds(gh, zl, gt, rn, st, p, cfg, nextObsID, solidHash, inProtected, isOnRoadOrBridge, isDryGentle, rng)
	}

	// --- 2. Geomorphic Rocks & Multi-Polygon Boulders (RockAmount nonlinear around 0.50 = normal!) ---
	if p.RockAmount > 0.02 {
		nextObsID = eco.placeRocks(gh, gt, rn, p, cfg, nextObsID, solidHash, inProtected, isOnRoadOrBridge, rng)
	}

	// --- 3. Habitat-Matched 6-Species Trees + SurfForestFloor Woodland Carpets ---
	var treeHash *gmSpatialHash
	if p.Vegetation > 0.02 {
		nextTreeID, treeHash = eco.placeTreesAndForestFloor(gh, gt, rn, st, p, cfg, nextTreeID, solidHash, inProtected, isOnRoadOrBridge, rng)
	}

	// --- 4. Paired Claimable Neutral AbandonedVehicles (jointly co-optimized AFTER rocks, trees & SurfForestFloor!) ---
	targetVeh, _ := ResolvePowerupSplit(p)
	if targetVeh > 0 {
		vehGF := st.GeodesicField
		if W*H < 2048*1536 && len(st.HQs) >= 2 {
			var hq0, hq1 vec.Vec2
			for _, hq := range st.HQs {
				if hq.Player == 0 {
					hq0 = hq.Pos
				} else if hq.Player == 1 {
					hq1 = hq.Pos
				}
			}
			vehGF = computeGeodesicFieldFull(gt.Heights, gt.Surfaces, rn.Bridges, eco.Obstacles, eco.Trees, nil, W, H, wl, hq0, hq1, cfg)
		}
		eco.placeAbandonedVehicles(zl, gt, rn, st, vehGF, targetVeh, cfg, solidHash, treeHash, inProtected, isDryGentle, rng)
	}

	// --- 5. 3D Waterside Reeds (marsh/swamp/oxbow/shallow river margins, clear of sandy/rocky beaches) ---
	if p.Vegetation > 0.05 && p.Humidity > 0.14 && p.WaterAmount > 0.03 {
		nextObsID = eco.placeWatersideReeds(gh, gt, rn, p, nextObsID, solidHash, softHash, inProtected, isOnRoadOrBridge, rng)
	}

	// --- 6. Climate-Matched Bushes (Temperate 0..3 vs Arid Sage 4 & Desert Thorn 5) + Ruin/Roundabout Overgrowth ---
	if p.Vegetation > 0.02 {
		nextObsID = eco.placeBushesAndOvergrowth(gt, rn, st, p, cfg, nextObsID, solidHash, softHash, inProtected, isOnRoadOrBridge, rng)
	}

	return eco
}

// placeAbandonedVehicles places evenly paired intact claimable vehicles using the final post-forest/post-rock
// multi-class geodesic field (vehGF), jointly co-optimizing each (Blue, Red) vehicle pair so both
// expected logistic claim probabilities and arrival times match tightly!
func (eco *gmEcology) placeAbandonedVehicles(
	zl *gmZoneLayout,
	gt *gmTerrain,
	rn *gmRoadNetwork,
	st *gmSettlements,
	gf *gmGeodesicField,
	targetVeh int,
	cfg RefineConfig,
	solidHash, treeHash *gmSpatialHash,
	inProtected func(vec.Vec2, float64) bool,
	isDryGentle func(vec.Vec2, float64) bool,
	rng *splitMixRNG,
) {
	// Derive claimable vehicle roster sorted ascending by Cost directly from GameData.Units!
	roster := claimableVehicleRosterFromGameData(cfg.ResolvedGameData())
	spd := 9.0
	tBase := 18.0
	sideRatio := cfg.ResolvedFairnessConfig().SideOwnershipRatio
	if gf != nil {
		if gf.MeanSpeedUS > 0 {
			spd = gf.MeanSpeedUS
		}
		if gf.TBaseSec > 0 {
			tBase = gf.TBaseSec
		}
		if gf.SideRatio > 0 && gf.SideRatio < 1.0 {
			sideRatio = gf.SideRatio
		}
	}

	pickTierVehicle := func(minFrac, maxFrac float64) string {
		if len(roster) == 0 {
			return "light_tank"
		}
		lo := clampInt(int(math.Floor(minFrac*float64(len(roster)))), 0, len(roster)-1)
		hi := clampInt(int(math.Ceil(maxFrac*float64(len(roster))))-1, lo, len(roster)-1)
		return roster[lo+rng.Intn(hi-lo+1)]
	}

	type vehCand struct {
		pt     vec.Vec2
		r      float64
		t0, t1 float64
	}
	gatherVehCands := func(center vec.Vec2, minR, maxR float64) []vehCand {
		var out []vehCand
		for tries := 0; tries < 72; tries++ {
			var r, ang float64
			if tries < 48 {
				ring := tries / 12
				slot := tries % 12
				r = vec.Lerp(minR, maxR, (float64(ring)+0.5)/4.0)
				ang = float64(slot)*(2.0*math.Pi/12.0) + rng.Range(-0.12, 0.12)
			} else {
				r = rng.Range(minR, maxR)
				ang = rng.Range(0, 2*math.Pi)
			}
			pt := center.Add(vec.V2(math.Cos(ang)*r, math.Sin(ang)*r))
			if !isDryGentle(pt, cfg.GentleMaxSlope*1.15) || inProtected(pt, 5.0) || solidHash.collides(pt, 3.8, 3.5) {
				continue
			}
			if treeHash != nil && treeHash.collides(pt, 3.2, 2.0) {
				continue
			}
			t0, t1 := pt.Dist(zl.Zones[zl.HQ0].HubPos)/spd, pt.Dist(zl.Zones[zl.HQ1].HubPos)/spd
			if gf != nil {
				var ok bool
				t0, t1, ok = gf.SamplePairEarlySec(pt)
				if !ok {
					continue
				}
			}
			out = append(out, vehCand{pt: pt, r: r, t0: t0, t1: t1})
		}
		return out
	}

	commitVeh := func(pt vec.Vec2, vType string) {
		eco.AbandonedVehicles = append(eco.AbandonedVehicles, mapfmt.VehicleSpec{
			Type:  vType,
			Pos:   pt,
			Angle: rng.Range(0, 2*math.Pi),
		})
		solidHash.add(pt, 5.0)
		st.Protected = append(st.Protected, gmBox2D{Center: pt, HalfW: 5.5, HalfH: 5.5})
	}

	// Jointly picks (ptB, ptR) across matched Blue & Red regions so both own arrival times (t0(B) == t1(R))
	// and contest leads ((t1(B)-t0(B)) == (t0(R)-t1(R))) match tightly!
	tryPlaceJointPair := func(centerB, centerR vec.Vec2, minR, maxR float64, vType string) bool {
		candsB := gatherVehCands(centerB, minR, maxR)
		candsR := gatherVehCands(centerR, minR, maxR)
		if len(candsB) == 0 || len(candsR) == 0 {
			return false
		}
		bestCost := math.Inf(1)
		bestB, bestR := -1, -1
		for bi, cb := range candsB {
			leadB := cb.t1 - cb.t0
			for ri, cr := range candsR {
				if cb.pt.DistSq(cr.pt) < 36.0*36.0 {
					continue
				}
				leadR := cr.t0 - cr.t1
				cost := 4.4*math.Abs(cb.t0-cr.t1)*spd +
					2.4*math.Abs(leadB-leadR)*spd +
					0.04*(cb.r+cr.r)
				if cb.t0 >= cb.t1*sideRatio {
					cost += 120.0
				}
				if cr.t1 >= cr.t0*sideRatio {
					cost += 120.0
				}
				if cost < bestCost {
					bestCost = cost
					bestB = bi
					bestR = ri
				}
			}
		}
		if bestB < 0 || bestR < 0 {
			return false
		}
		commitVeh(candsB[bestB].pt, vType)
		commitVeh(candsR[bestR].pt, vType)
		return true
	}

	tryPlaceMidline := func(center vec.Vec2, minR, maxR float64, vType string) bool {
		cands := gatherVehCands(center, minR, maxR)
		if len(cands) == 0 {
			return false
		}
		bestI := 0
		bestCost := math.Inf(1)
		for i, c := range cands {
			cost := 4.8*math.Abs(c.t0-c.t1)*spd + 0.05*c.r
			if cost < bestCost {
				bestCost = cost
				bestI = i
			}
		}
		commitVeh(cands[bestI].pt, vType)
		return true
	}

	// 1. Pair vehicles inside geodesic-matched hidden enclaves first (only if their arrival times are comparable!).
	type encInfo struct {
		enc    gmEnclave
		t0, t1 float64
	}
	var blueEnc, redEnc []encInfo
	for _, enc := range st.Enclaves {
		if gf == nil {
			continue
		}
		t0, t1, ok := gf.SamplePairEarlySec(enc.Center)
		if !ok {
			continue
		}
		if t0 < t1*sideRatio {
			blueEnc = append(blueEnc, encInfo{enc: enc, t0: t0, t1: t1})
		} else if t1 < t0*sideRatio {
			redEnc = append(redEnc, encInfo{enc: enc, t0: t0, t1: t1})
		}
	}
	usedRE := make([]bool, len(redEnc))
	for _, be := range blueEnc {
		if len(eco.AbandonedVehicles)+2 > targetVeh {
			break
		}
		bestRI := -1
		bestRel := 0.24
		for ri, re := range redEnc {
			if usedRE[ri] {
				continue
			}
			rel := math.Abs(be.t0-re.t1) / (0.5*(be.t0+re.t1) + tBase)
			if rel < bestRel {
				bestRel = rel
				bestRI = ri
			}
		}
		if bestRI < 0 {
			continue
		}
		re := redEnc[bestRI]
		vType := pickTierVehicle(0.20, 0.85)
		if tryPlaceJointPair(be.enc.Center, re.enc.Center, 12.0, 42.0, vType) {
			usedRE[bestRI] = true
		}
	}

	// 2. Partition reachable non-HQ zones by true geodesic side and jointly pair optimally by travel time!
	n := len(zl.Zones)
	zT0 := make([]float64, n)
	zT1 := make([]float64, n)
	var blueZones, redZones, centerZones []int
	for i, z := range zl.Zones {
		if z.HomePlayer >= 0 {
			continue
		}
		if gf != nil {
			t0, t1, ok := gf.SamplePairEarlySec(z.HubPos)
			if !ok {
				continue
			}
			zT0[i], zT1[i] = t0, t1
			if t0 < t1*sideRatio {
				blueZones = append(blueZones, i)
			} else if t1 < t0*sideRatio {
				redZones = append(redZones, i)
			} else {
				centerZones = append(centerZones, i)
			}
		} else {
			zT0[i] = z.HubPos.Dist(zl.Zones[zl.HQ0].HubPos) / spd
			zT1[i] = z.HubPos.Dist(zl.Zones[zl.HQ1].HubPos) / spd
			if zT0[i] < zT1[i]*sideRatio {
				blueZones = append(blueZones, i)
			} else if zT1[i] < zT0[i]*sideRatio {
				redZones = append(redZones, i)
			} else {
				centerZones = append(centerZones, i)
			}
		}
	}

	remPairs := (targetVeh - len(eco.AbandonedVehicles)) / 2
	matched := matchBalancedZonePairs(blueZones, redZones, zT0, zT1, nil, minInt(remPairs, minInt(len(blueZones), len(redZones))), tBase)
	for i, pr := range matched {
		if len(eco.AbandonedVehicles)+2 > targetVeh {
			break
		}
		vType := pickTierVehicle(0.0, 0.80)
		if i == 0 {
			vType = pickTierVehicle(0.0, 0.45)
		}
		bi, ri := pr[0], pr[1]
		tryPlaceJointPair(zl.Zones[bi].HubPos, zl.Zones[ri].HubPos, 18.0, 74.0, vType)
	}
	// If odd target or remaining quota and contested central zones exist, place heavy armor centrally on t0==t1.
	sort.Slice(centerZones, func(i, j int) bool {
		return math.Abs(zT0[centerZones[i]]-zT1[centerZones[i]]) < math.Abs(zT0[centerZones[j]]-zT1[centerZones[j]])
	})
	for _, ci := range centerZones {
		if len(eco.AbandonedVehicles) >= targetVeh {
			break
		}
		vType := pickTierVehicle(0.45, 1.0)
		tryPlaceMidline(zl.Zones[ci].HubPos, 16.0, 68.0, vType)
	}
}

func claimableVehicleRosterFromGameData(gd *data.GameData) []string {
	if gd == nil || len(gd.Units.Units) == 0 {
		return []string{"scout_buggy", "light_tank", "medium_tank", "artillery", "heavy_tank"}
	}
	type item struct {
		key  string
		cost float64
	}
	var vehs []item
	for k, u := range gd.Units.Units {
		if u.Static || u.Robot || u.IsEngineer || u.Weapon == "" {
			continue
		}
		// Prefer standard battlefield vehicles up to Heavy Tank tier (exclude ultra-long-range siege unless no others exist).
		if u.Cost > 1350 {
			continue
		}
		vehs = append(vehs, item{key: k, cost: u.Cost})
	}
	if len(vehs) == 0 {
		for k, u := range gd.Units.Units {
			if !u.Static && !u.IsEngineer {
				vehs = append(vehs, item{key: k, cost: u.Cost})
			}
		}
	}
	sort.Slice(vehs, func(i, j int) bool {
		if math.Abs(vehs[i].cost-vehs[j].cost) > 1e-6 {
			return vehs[i].cost < vehs[j].cost
		}
		return vehs[i].key < vehs[j].key
	})
	out := make([]string, len(vehs))
	for i, v := range vehs {
		out[i] = v.key
	}
	return out
}

// placeBattlegrounds places calibrated rusted BattleWrecks and defensive barricades/tank-traps
// at tactical flashpoints (bridgeheads, fords, mountain saddles, town/factory perimeters).
// Calibration:
//   - WreckAmount == 0.0 -> 0 wrecks
//   - WreckAmount == 0.5 -> wrecks in ~50% of zones (every second zone)
//   - WreckAmount >= 0.95 -> wrecks in 100% of zones + derelict border checkpoints!
func (eco *gmEcology) placeBattlegrounds(
	gh *geomorphHydro,
	zl *gmZoneLayout,
	gt *gmTerrain,
	rn *gmRoadNetwork,
	st *gmSettlements,
	p GenerateParams,
	cfg RefineConfig,
	nextObsID int,
	solidHash *gmSpatialHash,
	inProtected func(vec.Vec2, float64) bool,
	isOnRoadOrBridge func(vec.Vec2, int) bool,
	isDryGentle func(vec.Vec2, float64) bool,
	rng *splitMixRNG,
) int {
	wreckRoster := claimableVehicleRosterFromGameData(cfg.ResolvedGameData())
	hq0 := zl.Zones[zl.HQ0].HubPos
	hq1 := zl.Zones[zl.HQ1].HubPos
	mapMid := hq0.Lerp(hq1, 0.5)

	// Exact target zone fraction: 0.50 at WreckAmount=0.50, 1.00 at WreckAmount>=0.95!
	nZones := len(zl.Zones)
	var targetZoneFrac float64
	if p.WreckAmount >= 0.95 {
		targetZoneFrac = 1.0
	} else if p.WreckAmount <= 0.50 {
		targetZoneFrac = p.WreckAmount // 0.0->0.0, 0.5->0.50
	} else {
		t := (p.WreckAmount - 0.50) / 0.45
		targetZoneFrac = vec.Lerp(0.50, 1.0, t)
	}
	targetWreckZones := clampInt(int(math.Round(float64(nZones)*targetZoneFrac)), 1, nZones)

	// Score each zone by strategic frontline relevance (central + bridgehead + factory zones first).
	type zoneRank struct {
		id    int
		score float64
	}
	ranks := make([]zoneRank, nZones)
	for i, z := range zl.Zones {
		dMid := z.HubPos.Dist(mapMid)
		sc := 1.0 / (1.0 + dMid/280.0)
		if z.HasFactory {
			sc += 0.35
		}
		if z.HomePlayer >= 0 {
			sc -= 0.40 // HQ zones only get wrecks at high WreckAmount (>= 0.80)
		}
		// Bonus if zone contains a bridgehead or ford!
		for _, br := range rn.Bridges {
			if gmPointInPoly(br.StartPos, z.Poly) || gmPointInPoly(br.EndPos, z.Poly) {
				sc += 0.30
				break
			}
		}
		sc += rng.Range(-0.12, 0.12)
		ranks[i] = zoneRank{id: i, score: sc}
	}
	// Deterministic selection: sort descending by score, pick top targetWreckZones!
	for i := 0; i < len(ranks); i++ {
		for j := i + 1; j < len(ranks); j++ {
			if ranks[j].score > ranks[i].score {
				ranks[i], ranks[j] = ranks[j], ranks[i]
			}
		}
	}

	wrecksPerZoneMin := 1
	wrecksPerZoneMax := 2
	if p.WreckAmount >= 0.45 {
		wrecksPerZoneMin = 2
		wrecksPerZoneMax = 4
	}
	if p.WreckAmount >= 0.85 {
		wrecksPerZoneMin = 3
		wrecksPerZoneMax = 6
	}

	for rIdx := 0; rIdx < targetWreckZones; rIdx++ {
		zi := ranks[rIdx].id
		z := zl.Zones[zi]

		// Pick the best tactical anchor inside this zone:
		//   1. A bridgehead approach inside this zone
		//   2. A wading ford inside this zone
		//   3. A town/factory perimeter facing the opposing HQ!
		anchor := z.HubPos
		faceDir := mapMid.Sub(z.HubPos)
		if faceDir.LenSq() < 1.0 {
			faceDir = hq1.Sub(hq0)
		}
		faceDir = faceDir.Norm()

		anchorFound := false
		for _, br := range rn.Bridges {
			if gmPointInPoly(br.StartPos, z.Poly) {
				dir := br.EndPos.Sub(br.StartPos).Norm()
				anchor = br.StartPos.Sub(dir.Scale(18.0))
				faceDir = dir
				anchorFound = true
				break
			}
			if gmPointInPoly(br.EndPos, z.Poly) {
				dir := br.StartPos.Sub(br.EndPos).Norm()
				anchor = br.EndPos.Sub(dir.Scale(18.0))
				faceDir = dir
				anchorFound = true
				break
			}
		}
		if !anchorFound {
			for _, f := range rn.BypassFords {
				if gmPointInPoly(f.Pos, z.Poly) {
					anchor = f.Pos.Add(f.Normal.Scale(22.0))
					faceDir = f.Normal.Scale(-1)
					anchorFound = true
					break
				}
			}
		}
		if !anchorFound {
			anchor = z.HubPos.Add(faceDir.Scale(36.0))
		}
		perp := vec.V2(-faceDir.Y, faceDir.X)

		// Place 1-2 defensive tank_trap or concrete barrier props off-road facing the attacker axis.
		barCount := 1 + int(math.Round(p.WreckAmount*2.0))
		for b := 0; b < barCount; b++ {
			lat := (float64(b) - float64(barCount-1)*0.5) * 9.0
			cand := anchor.Add(perp.Scale(lat + rng.Range(-3.0, 3.0))).Add(faceDir.Scale(rng.Range(-6.0, 6.0)))
			if !isDryGentle(cand, cfg.MaxSlope*0.75) || isOnRoadOrBridge(cand, 2) || inProtected(cand, 5.0) || solidHash.collides(cand, 2.5, 2.5) {
				continue
			}
			ang := math.Atan2(faceDir.Y, faceDir.X) + math.Pi*0.5 + rng.Range(-0.25, 0.25)
			if rng.Float64() < 0.55 {
				eco.Obstacles = append(eco.Obstacles, mapfmt.ObstacleSpec{
					ID:       nextObsID,
					Type:     "tank_trap",
					Variant:  rng.Intn(2),
					Pos:      cand,
					Rotation: ang,
					Scale:    1.9,
					Height:   1.4,
					Polygon:  makeRectPoly(cand, 1.9, 1.9, ang),
				})
				solidHash.add(cand, 2.4)
			} else {
				eco.Obstacles = append(eco.Obstacles, mapfmt.ObstacleSpec{
					ID:       nextObsID,
					Type:     "cargo_prop",
					Variant:  3, // weathered concrete barrier
					Pos:      cand,
					Rotation: ang,
					Scale:    2.8,
					Height:   1.35,
					Polygon:  makeRectPoly(cand, 2.8, 0.9, ang),
				})
				solidHash.add(cand, 3.0)
			}
			nextObsID++
		}

		// Place rusted BattleWrecks (both defender & attacker hulls oriented along engagement axis!).
		wantW := wrecksPerZoneMin + rng.Intn(wrecksPerZoneMax-wrecksPerZoneMin+1)
		placedInZone := 0
		for tries := 0; tries < wantW*14 && placedInZone < wantW; tries++ {
			var wp vec.Vec2
			if tries < wantW*8 {
				// Cluster around the tactical flashpoint
				wp = anchor.Add(faceDir.Scale(rng.Range(-24.0, 32.0))).Add(perp.Scale(rng.Range(-32.0, 32.0)))
			} else {
				// Fallback anywhere dry inside this zone so 100% of selected zones reliably receive wrecks!
				wp = z.HubPos.Add(vec.V2(rng.Range(-75.0, 75.0), rng.Range(-75.0, 75.0)))
			}
			if !gmPointInPoly(wp, z.Poly) || !isDryGentle(wp, cfg.MaxSlope*0.75) {
				continue
			}
			if isOnRoadOrBridge(wp, 1) || inProtected(wp, 4.5) || solidHash.collides(wp, 2.8, 2.8) {
				continue
			}
			wAng := math.Atan2(faceDir.Y, faceDir.X) + rng.Range(-0.45, 0.45)
			if placedInZone%2 == 1 {
				// Opposing attacker hull facing back toward the defense line
				wAng += math.Pi
			}
			eco.BattleWrecks = append(eco.BattleWrecks, mapfmt.VehicleSpec{
				Type:  wreckRoster[rng.Intn(len(wreckRoster))],
				Pos:   wp,
				Angle: wAng,
			})
			solidHash.add(wp, 3.2)
			placedInZone++
		}
		if placedInZone > 0 {
			eco.WreckZonesCount++
		}
	}

	// Derelict border checkpoint barriers flanking off-map highway stubs (never blocking the highway itself!).
	for _, cp := range rn.BorderCheckpoints {
		perp := vec.V2(-cp.Dir.Y, cp.Dir.X)
		for _, side := range [2]float64{-1, 1} {
			bp := cp.Pos.Add(perp.Scale(side * 12.5))
			if !isDryGentle(bp, cfg.MaxSlope*0.75) || isOnRoadOrBridge(bp, 1) || inProtected(bp, 4.0) || solidHash.collides(bp, 2.8, 2.0) {
				continue
			}
			ang := math.Atan2(cp.Dir.Y, cp.Dir.X) + math.Pi*0.5
			if side < 0 {
				// Tiny derelict guard kiosk (only if >= 16u clear of all buildings for XL vehicle safety!)
				fp := gmBuildingFootprints[5]
				kioskBox := gmBox2D{Center: bp, HalfW: fp.hw, HalfH: fp.hh, Angle: ang}
				clearOfBuildings := true
				for _, bb := range st.BuildingBoxes {
					if kioskBox.overlaps(bb, 16.0) {
						clearOfBuildings = false
						break
					}
				}
				if !clearOfBuildings {
					continue
				}
				eco.Obstacles = append(eco.Obstacles, mapfmt.ObstacleSpec{
					ID:       nextObsID,
					Type:     "ruin",
					Variant:  5,
					Pos:      bp,
					Rotation: ang,
					Scale:    fp.hw,
					Height:   fp.rHeight,
					Polygon:  makeRectPoly(bp, fp.hw, fp.hh, ang),
				})
				st.BuildingBoxes = append(st.BuildingBoxes, kioskBox)
				solidHash.add(bp, fp.hw+1.5)
			} else {
				eco.Obstacles = append(eco.Obstacles, mapfmt.ObstacleSpec{
					ID:       nextObsID,
					Type:     "cargo_prop",
					Variant:  3,
					Pos:      bp,
					Rotation: ang,
					Scale:    2.8,
					Height:   1.35,
					Polygon:  makeRectPoly(bp, 2.8, 0.9, ang),
				})
				solidHash.add(bp, 3.0)
			}
			nextObsID++
		}
	}

	return nextObsID
}

// placeRocks scatters multi-polygon rocky outcrops & loose boulders along scree talus aprons,
// highland dry gullies, springhead lips, rocky lake beaches, and exposed SurfRock/SurfScree fields.
// Nonlinear RockAmount curve: 0.50 = natural temperate density (not 50% covered!), 0.85..1.0 = rugged karst.
func (eco *gmEcology) placeRocks(
	gh *geomorphHydro,
	gt *gmTerrain,
	rn *gmRoadNetwork,
	p GenerateParams,
	cfg RefineConfig,
	nextObsID int,
	solidHash *gmSpatialHash,
	inProtected func(vec.Vec2, float64) bool,
	isOnRoadOrBridge func(vec.Vec2, int) bool,
	rng *splitMixRNG,
) int {
	W, H := gt.W, gt.H
	sw, sh := gt.SW, gt.SH
	wl := gt.WaterLevel

	areaScale := float64(W*H) / (1024.0 * 1024.0)
	// Nonlinear rock density: ~38 rocks at 0.50 on 1024x1024, ~140+ rocks at 1.0!
	rockFactor := math.Pow(p.RockAmount, 1.55)
	targetRocks := clampInt(int(math.Round((12.0+135.0*rockFactor)*areaScale)), 0, int(360*areaScale))

	tryAddRock := func(pos vec.Vec2, scale float64) bool {
		if !gmInsideMap(pos, W, H, 12.0) {
			return false
		}
		if isOnRoadOrBridge(pos, 2) || inProtected(pos, scale+4.0) || solidHash.collides(pos, scale, 2.2) {
			return false
		}
		sx := clampInt(int(pos.X)/2, 0, sw-1)
		sy := clampInt(int(pos.Y)/2, 0, sh-1)
		if gt.Surfaces[sy*sw+sx] == SurfWater || gt.sampleHeight1u(pos.X, pos.Y) < wl+0.12 {
			return false
		}
		rot := rng.Range(0, 2*math.Pi)
		poly := gmRockPoly(pos, scale, rot, int64(nextObsID)*0x9e37)
		h := scale * rng.Range(0.95, 1.65)
		eco.Obstacles = append(eco.Obstacles, mapfmt.ObstacleSpec{
			ID:       nextObsID,
			Type:     "rock",
			Variant:  rng.Intn(6),
			Pos:      pos,
			Rotation: rot,
			Scale:    scale,
			Height:   h,
			Polygon:  poly,
		})
		solidHash.add(pos, scale+0.6)
		nextObsID++
		eco.RockCount++
		return true
	}

	// 1. Always place 1-2 boulders cradling interior river springheads!
	for _, rv := range gh.Rivers {
		if !rv.HasSpring {
			continue
		}
		perp := vec.V2(-rv.SpringUphill.Y, rv.SpringUphill.X)
		for _, side := range [2]float64{-1, 1} {
			if rng.Float64() < 0.72 {
				pos := rv.SpringPos.Add(rv.SpringUphill.Scale(rng.Range(2.5, 6.0))).Add(perp.Scale(side * rng.Range(3.5, 7.5)))
				tryAddRock(pos, rng.Range(2.2, 3.6))
			}
		}
	}

	// 2. Scatter geomorphic boulders weighted strongly toward SurfScree, SurfRock, cliff talus & dry gullies.
	attempts := targetRocks * 16
	for t := 0; t < attempts && eco.RockCount < targetRocks; t++ {
		pos := vec.V2(rng.Range(14, float64(W)-14), rng.Range(14, float64(H)-14))
		sx := clampInt(int(pos.X)/2, 0, sw-1)
		sy := clampInt(int(pos.Y)/2, 0, sh-1)
		surf := gt.Surfaces[sy*sw+sx]
		if surf == SurfWater || surf == SurfRoad || surf == SurfGravelRoad || surf == SurfConcrete {
			continue
		}

		// Surface affinity weight: scree & rock outcrops strongly attract rocks; lush flat meadow rarely does.
		gx := clampInt(int(pos.X/gmCellSize), 0, gh.CW-1)
		gy := clampInt(int(pos.Y/gmCellSize), 0, gh.CH-1)
		gully := float64(gh.GullyMask[gy*gh.CW+gx])

		prob := 0.03 * rockFactor
		switch surf {
		case SurfScree:
			prob = 0.78
		case SurfRock:
			prob = 0.72
		case SurfSand:
			if p.Humidity <= 0.18 {
				prob = 0.14 + 0.32*rockFactor
			}
		case SurfGround, SurfForestFloor:
			if gully > 0.25 {
				prob = 0.40
			} else if p.RockAmount > 0.72 {
				prob = 0.18 * (p.RockAmount - 0.72) / 0.28
			}
		}
		if rng.Float64() >= prob {
			continue
		}

		scale := rng.Range(2.0, 4.8)
		if surf == SurfRock || p.RockAmount >= 0.80 {
			scale = rng.Range(2.6, 5.8)
		}
		if tryAddRock(pos, scale) && rng.Float64() < 0.35 && eco.RockCount < targetRocks {
			// Companion smaller talus boulder beside main outcrop
			sub := pos.Add(vec.V2(rng.Range(-6.5, 6.5), rng.Range(-6.5, 6.5)))
			tryAddRock(sub, scale*rng.Range(0.48, 0.72))
		}
	}

	return nextObsID
}

// placeTreesAndForestFloor scatters habitat-matched 6-species trees (pine, oak, cypress, willow,
// birch, snag), paints SurfForestFloor beneath mature deep-soil woodland interiors, and strictly
// enforces the soil-depth rule (trees grow poorly on SurfRock & SurfScree, and only in narrow
// river/oasis strips in arid Humidity<=0.10 deserts!).
func (eco *gmEcology) placeTreesAndForestFloor(
	gh *geomorphHydro,
	gt *gmTerrain,
	rn *gmRoadNetwork,
	st *gmSettlements,
	p GenerateParams,
	cfg RefineConfig,
	nextTreeID int,
	solidHash *gmSpatialHash,
	inProtected func(vec.Vec2, float64) bool,
	isOnRoadOrBridge func(vec.Vec2, int) bool,
	rng *splitMixRNG,
) (int, *gmSpatialHash) {
	W, H := gt.W, gt.H
	sw, sh := gt.SW, gt.SH
	wl := gt.WaterLevel

	seedForest := int64(rng.Uint64() & 0x7fffffff)
	forestFreq := 1.0 / vec.Lerp(58.0, 145.0, p.FeatureScale)
	areaScale := float64(W*H) / (1024.0 * 1024.0)

	// Base tree count scales smoothly with Vegetation and drops sharply in arid desert or extreme rockiness.
	aridFactor := vec.Smoothstep(0.06, 0.28, p.Humidity)
	rockDamp := vec.Lerp(1.0, 0.55, math.Pow(p.RockAmount, 2.0))
	targetTrees := int(math.Round((90.0 + 1600.0*p.Vegetation) * areaScale * (0.05 + 0.95*aridFactor) * rockDamp))
	targetTrees = clampInt(targetTrees, 0, int(3200*areaScale))

	// Spacing between tree trunks: looser in arid/low vegetation, denser inside woodland groves.
	minTreeGap := vec.Lerp(6.4, 3.8, p.Vegetation)
	treeHash := newGMSpatialHash(W, H, 16.0)

	addTree := func(pos vec.Vec2, species string, trunkR, canopyH float64) bool {
		if !gmInsideMap(pos, W, H, 10.0) {
			return false
		}
		if isOnRoadOrBridge(pos, 1) || inProtected(pos, trunkR+4.0) || solidHash.collides(pos, trunkR, 3.0) {
			return false
		}
		if treeHash.collides(pos, trunkR, minTreeGap) {
			return false
		}
		eco.Trees = append(eco.Trees, mapfmt.TreeSpec{
			ID:           nextTreeID,
			Pos:          pos,
			TrunkRadius:  trunkR,
			CanopyHeight: canopyH,
			Species:      species,
		})
		eco.TreeSpeciesCount[species]++
		treeHash.add(pos, trunkR)
		nextTreeID++
		return true
	}

	// 1. Riparian weeping willows & birches along riverbanks, brooks, eyots & playable river islands!
	if p.WaterAmount > 0.03 && p.Vegetation >= 0.12 {
		ripTarget := clampInt(int(math.Round(float64(targetTrees)*0.16)), 0, 260)
		ripPlaced := 0
		for tries := 0; tries < ripTarget*14 && ripPlaced < ripTarget; tries++ {
			pos := vec.V2(rng.Range(14, float64(W)-14), rng.Range(14, float64(H)-14))
			sx := clampInt(int(pos.X)/2, 0, sw-1)
			sy := clampInt(int(pos.Y)/2, 0, sh-1)
			idx := sy*sw + sx
			wd := float64(gt.WaterDist[idx])
			if wd < 3.5 || wd > 15.0 {
				continue
			}
			surf := gt.Surfaces[idx]
			if surf == SurfWater || surf == SurfRock || surf == SurfScree || surf == SurfRoad || surf == SurfConcrete {
				continue
			}
			// Keep sandy beaches mostly clear of dense trees except rare oasis clusters in desert.
			if surf == SurfSand && p.Humidity > 0.18 {
				continue
			}
			if gt.sampleHeight1u(pos.X, pos.Y) < wl+0.25 {
				continue
			}
			if gmCellMaxSlope1u(gt.Heights, W, H, int(pos.X), int(pos.Y), 2) > cfg.MaxSlope*0.80 {
				continue
			}
			species := "willow"
			if rng.Float64() < 0.38 {
				species = "birch"
			}
			if surf == SurfSwamp && rng.Float64() < 0.35 {
				species = "snag"
			}
			if addTree(pos, species, rng.Range(0.95, 1.35), rng.Range(7.8, 11.4)) {
				ripPlaced++
			}
		}
	}

	// 2. Patchy woodland groves + scattered clearings + snag trees in mires/battlegrounds.
	//    Higher contrast between dense groves and open meadows creates recognizable closed-canopy woods.
	woodThresh := vec.Lerp(0.73, 0.34, p.Vegetation)
	attempts := targetTrees * 22
	for t := 0; t < attempts && len(eco.Trees) < targetTrees; t++ {
		pos := vec.V2(rng.Range(12, float64(W)-12), rng.Range(12, float64(H)-12))
		sx := clampInt(int(pos.X)/2, 0, sw-1)
		sy := clampInt(int(pos.Y)/2, 0, sh-1)
		idx := sy*sw + sx
		surf := gt.Surfaces[idx]
		if surf == SurfWater || surf == SurfLava || surf == SurfRoad || surf == SurfGravelRoad || surf == SurfConcrete {
			continue
		}
		h := gt.sampleHeight1u(pos.X, pos.Y)
		if h < wl+0.30 {
			continue
		}
		sl := gmCellMaxSlope1u(gt.Heights, W, H, int(pos.X), int(pos.Y), 2)
		if sl > cfg.MaxSlope*0.85 {
			continue
		}

		// STRICT SOIL-DEPTH RULE: trees grow very poorly on SurfRock (0%) and SurfScree (<= 1.5%)!
		if surf == SurfRock {
			continue
		}
		if surf == SurfScree && rng.Float64() > 0.015 {
			continue
		}

		// STRICT ARID DESERT RULE (Humidity <= 0.10): trees grow ONLY near oasis/water margins (< 14u)
		// or as very rare dry dead snags!
		if p.Humidity <= 0.12 {
			if gt.WaterDist[idx] > 14.0 {
				if rng.Float64() < 0.04 {
					addTree(pos, "snag", rng.Range(0.75, 1.05), rng.Range(5.5, 8.2))
				}
				continue
			}
		} else if surf == SurfSand && gt.WaterDist[idx] > 10.0 {
			continue
		}

		// Macro woodland patch noise (FeatureScale controls patch breadth!)
		n := 0.5 + 0.5*FBM2D(pos.X*forestFreq, pos.Y*forestFreq, seedForest, 3)
		// Prefer cool upland soil & deep-sediment margins slightly.
		elevBonus := vec.Clamp((h-wl-1.5)/10.0, -0.05, 0.12)
		patchVal := n + elevBonus
		if patchVal < woodThresh {
			// Rare solitary tree in open meadows
			if rng.Float64() > 0.045*p.Vegetation {
				continue
			}
		} else {
			// Concentrate trees inside real woodland grove cores rather than scattering thinly everywhere
			groveProb := vec.Lerp(0.22, 1.0, vec.Smoothstep(woodThresh, woodThresh+0.18, patchVal))
			if rng.Float64() > groveProb {
				continue
			}
		}

		// Habitat-matched 6-species selection:
		isDeepInterior := patchVal > woodThresh+0.14
		var species string
		switch {
		case surf == SurfSwamp:
			if rng.Float64() < 0.50 {
				species = "snag"
			} else {
				species = "willow"
			}
		case surf == SurfMarsh:
			if rng.Float64() < 0.55 {
				species = "willow"
			} else {
				species = "birch"
			}
		case gt.WaterDist[idx] < 13.0 && p.WaterAmount > 0.05:
			if rng.Float64() < 0.65 {
				species = "willow"
			} else {
				species = "birch"
			}
		case h > wl+7.5:
			// Higher rocky ridges/uplands favor conifers (pine & cypress)
			if rng.Float64() < 0.74 {
				species = "pine"
			} else {
				species = "cypress"
			}
		case !isDeepInterior:
			// Woodland edges & pioneer clearings: silver birch + oak + pine
			r := rng.Float64()
			if r < 0.44 {
				species = "birch"
			} else if r < 0.78 {
				species = "oak"
			} else {
				species = "pine"
			}
		default:
			// Mature deep-soil woodland interiors: oak, pine, cypress!
			r := rng.Float64()
			if r < 0.46 {
				species = "oak"
			} else if r < 0.82 {
				species = "pine"
			} else {
				species = "cypress"
			}
		}

		// Heavy devastation turns some woodland/perimeter trees into dead snags!
		if p.WreckAmount >= 0.70 && rng.Float64() < (p.WreckAmount-0.60)*0.45 {
			species = "snag"
		}

		trunkR := rng.Range(0.85, 1.30)
		canopyH := rng.Range(7.4, 11.8)
		if species == "snag" {
			canopyH = rng.Range(5.6, 8.6)
		}
		addTree(pos, species, trunkR, canopyH)
	}

	// 3. Aggressive post-collapse pioneer saplings colonizing abandoned ruins & foundations!
	if p.Humidity > 0.14 && p.Vegetation >= 0.22 {
		for _, obs := range st.Obstacles {
			if obs.Type != "ruin" && obs.Type != "foundation" {
				continue
			}
			if rng.Float64() > vec.Lerp(0.25, 0.72, p.Vegetation) {
				continue
			}
			for tries := 0; tries < 8; tries++ {
				ang := rng.Range(0, 2*math.Pi)
				// Just outside the ruin edge (inside o.Scale + 5.5u) without colliding with its polygon!
				dist := obs.Scale + rng.Range(2.4, 4.8)
				pos := obs.Pos.Add(vec.V2(math.Cos(ang)*dist, math.Sin(ang)*dist))
				if !gmInsideMap(pos, W, H, 10.0) || isOnRoadOrBridge(pos, 1) || inProtected(pos, 3.0) {
					continue
				}
				sx := clampInt(int(pos.X)/2, 0, sw-1)
				sy := clampInt(int(pos.Y)/2, 0, sh-1)
				srf := gt.Surfaces[sy*sw+sx]
				if srf == SurfWater || srf == SurfRock || srf == SurfScree || gt.sampleHeight1u(pos.X, pos.Y) < wl+0.30 {
					continue
				}
				if treeHash.collides(pos, 0.85, 3.5) {
					continue
				}
				// Exact OBB check against all buildings and urban props so the sapling hugs walls without intersecting.
				sapBox := gmBox2D{Center: pos, HalfW: 1.0, HalfH: 1.0}
				hitsBld := false
				for _, bb := range st.BuildingBoxes {
					if sapBox.overlaps(bb, 1.0) {
						hitsBld = true
						break
					}
				}
				if !hitsBld {
					for _, pb := range st.PropBoxes {
						if sapBox.overlaps(pb, 1.0) {
							hitsBld = true
							break
						}
					}
				}
				if hitsBld {
					continue
				}
				sp := "birch"
				if rng.Float64() < 0.35 {
					sp = "oak"
				}
				eco.Trees = append(eco.Trees, mapfmt.TreeSpec{
					ID:           nextTreeID,
					Pos:          pos,
					TrunkRadius:  rng.Range(0.72, 0.95),
					CanopyHeight: rng.Range(5.8, 8.6),
					Species:      sp,
				})
				eco.TreeSpeciesCount[sp]++
				treeHash.add(pos, 0.9)
				nextTreeID++
				break
			}
		}
	}

	// 4. Continuous canopy-cover SurfForestFloor pass: only closed-canopy groves (3+ overlapping
	//    living tree crowns) form dark leaf-litter forest floors — never isolated halos under lone trees!
	if p.Humidity > 0.16 && len(eco.Trees) >= 3 {
		eco.paintGeomorphForestFloorFromCanopy(gt, rn, seedForest)
	}

	return nextTreeID, treeHash
}

// paintGeomorphForestFloorFromCanopy accumulates a smooth 2u living-canopy cover field over all
// placed trees (each living crown contributing <= 1.0 within its canopy shade radius) and paints
// SurfForestFloor only where overlapping crowns exceed a closed-canopy threshold (>= 3 trees).
func (eco *gmEcology) paintGeomorphForestFloorFromCanopy(gt *gmTerrain, rn *gmRoadNetwork, seed int64) {
	sw, sh := gt.SW, gt.SH
	cover := make([]float32, sw*sh)
	const shadeR = 14.5
	const innerR = 5.5
	radCells := int(math.Ceil(shadeR / 2.0))

	for _, tr := range eco.Trees {
		if tr.Species == "snag" {
			continue
		}
		tcx := int(tr.Pos.X) / 2
		tcy := int(tr.Pos.Y) / 2
		y0 := clampInt(tcy-radCells, 0, sh-1)
		y1 := clampInt(tcy+radCells, 0, sh-1)
		x0 := clampInt(tcx-radCells, 0, sw-1)
		x1 := clampInt(tcx+radCells, 0, sw-1)
		for cy := y0; cy <= y1; cy++ {
			wy := float64(cy*2 + 1)
			row := cy * sw
			for cx := x0; cx <= x1; cx++ {
				wx := float64(cx*2 + 1)
				d := math.Hypot(wx-tr.Pos.X, wy-tr.Pos.Y)
				if d >= shadeR {
					continue
				}
				w := 1.0 - vec.Smoothstep(innerR, shadeR, d)
				cover[row+cx] += float32(w)
			}
		}
	}

	for cy := 0; cy < sh; cy++ {
		wy := float64(cy*2 + 1)
		row := cy * sw
		for cx := 0; cx < sw; cx++ {
			idx := row + cx
			if cover[idx] < 2.10 {
				continue
			}
			if gt.Surfaces[idx] != SurfGround || rn.RoadMask2u[idx] != 0 || rn.BridgeMask2u[idx] {
				continue
			}
			wx := float64(cx*2 + 1)
			edgeN := FBM2D(wx*0.055+19.3, wy*0.055-31.7, seed+701, 2)
			if float64(cover[idx]) >= 2.45+0.35*edgeN {
				gt.Surfaces[idx] = SurfForestFloor
			}
		}
	}
}

// placeWatersideReeds places 3D waterside reed clusters (variants 0..2: cattails, marsh sedge,
// shallow-water bulrushes) along marsh/swamp/oxbow/river margins, strictly avoiding sandy/rocky
// beaches, bridges, and wading fords!
func (eco *gmEcology) placeWatersideReeds(
	gh *geomorphHydro,
	gt *gmTerrain,
	rn *gmRoadNetwork,
	p GenerateParams,
	nextObsID int,
	solidHash, softHash *gmSpatialHash,
	inProtected func(vec.Vec2, float64) bool,
	isOnRoadOrBridge func(vec.Vec2, int) bool,
	rng *splitMixRNG,
) int {
	W, H := gt.W, gt.H
	sw, sh := gt.SW, gt.SH
	wl := gt.WaterLevel

	areaScale := float64(W*H) / (1024.0 * 1024.0)
	targetReeds := clampInt(int(math.Round((45.0+260.0*p.Vegetation)*vec.Lerp(0.35, 1.45, p.Humidity)*areaScale)), 0, int(680*areaScale))

	for tries := 0; tries < targetReeds*18 && eco.ReedsCount < targetReeds; tries++ {
		pos := vec.V2(rng.Range(10, float64(W)-10), rng.Range(10, float64(H)-10))
		sx := clampInt(int(pos.X)/2, 0, sw-1)
		sy := clampInt(int(pos.Y)/2, 0, sh-1)
		idx := sy*sw + sx
		surf := gt.Surfaces[idx]
		// Strictly clear of sandy beaches, rocky scree beaches, roads, and concrete!
		if surf == SurfSand || surf == SurfScree || surf == SurfRock || surf == SurfRoad || surf == SurfGravelRoad || surf == SurfConcrete {
			continue
		}
		wd := float64(gt.WaterDist[idx])
		h := gt.sampleHeight1u(pos.X, pos.Y)
		// Place either right in shallow water fringes (wl-0.30..wl+0.15) or on marsh/swamp shoreline (wd <= 10u).
		validWaterEdge := (surf == SurfWater && h >= wl-0.32 && h <= wl+0.05)
		validMarshEdge := (surf == SurfMarsh || surf == SurfSwamp) && wd <= 12.0 && h >= wl-0.12 && h <= wl+0.95
		validGrassyBank := surf == SurfGround && wd >= 1.5 && wd <= 6.5 && p.Humidity >= 0.42 && rng.Float64() < 0.30
		if !validWaterEdge && !validMarshEdge && !validGrassyBank {
			continue
		}
		if isOnRoadOrBridge(pos, 2) || inProtected(pos, 4.0) || solidHash.collides(pos, 1.4, 1.5) || softHash.collides(pos, 1.6, 2.2) {
			continue
		}
		variant := rng.Intn(3)
		if validWaterEdge {
			variant = 2 // shallow-water bulrushes
		}
		scale := rng.Range(1.3, 2.2)
		eco.Obstacles = append(eco.Obstacles, mapfmt.ObstacleSpec{
			ID:       nextObsID,
			Type:     "reeds",
			Variant:  variant,
			Pos:      pos,
			Rotation: rng.Range(0, 2*math.Pi),
			Scale:    scale,
			Height:   rng.Range(1.8, 2.7),
			Polygon:  makeRectPoly(pos, scale*0.7, scale*0.7, 0),
		})
		softHash.add(pos, scale)
		nextObsID++
		eco.ReedsCount++
	}
	return nextObsID
}

// placeBushesAndOvergrowth places climate-matched bushes (temperate 0..3 vs Arid Sage 4 & Desert
// Thorn 5 on arid/rocky terrain), aggressive overgrowth hugging abandoned ruins/wrecks, and
// central shrubs inside roundabout islands! Notice hardy bushes thrive even on SurfScree & rocky maps!
func (eco *gmEcology) placeBushesAndOvergrowth(
	gt *gmTerrain,
	rn *gmRoadNetwork,
	st *gmSettlements,
	p GenerateParams,
	cfg RefineConfig,
	nextObsID int,
	solidHash, softHash *gmSpatialHash,
	inProtected func(vec.Vec2, float64) bool,
	isOnRoadOrBridge func(vec.Vec2, int) bool,
	rng *splitMixRNG,
) int {
	W, H := gt.W, gt.H
	sw, sh := gt.SW, gt.SH
	wl := gt.WaterLevel

	pickBushVariant := func(surf uint8) int {
		if p.Humidity <= 0.22 || surf == SurfSand || (surf == SurfScree && p.Humidity < 0.42) {
			return 4 + rng.Intn(2) // Arid Sage (4) or Desert Thorn (5)
		}
		return rng.Intn(4) // Temperate leafy bushes (0..3)
	}

	tryAddBush := func(pos vec.Vec2, allowNearBuilding bool) bool {
		if !gmInsideMap(pos, W, H, 8.0) {
			return false
		}
		if isOnRoadOrBridge(pos, 1) {
			return false
		}
		if !allowNearBuilding && (inProtected(pos, 3.0) || solidHash.collides(pos, 1.2, 1.2)) {
			return false
		}
		if softHash.collides(pos, 1.5, 2.5) {
			return false
		}
		sx := clampInt(int(pos.X)/2, 0, sw-1)
		sy := clampInt(int(pos.Y)/2, 0, sh-1)
		surf := gt.Surfaces[sy*sw+sx]
		if surf == SurfWater || surf == SurfLava || gt.sampleHeight1u(pos.X, pos.Y) < wl+0.15 {
			return false
		}
		scale := rng.Range(1.2, 2.2)
		eco.Obstacles = append(eco.Obstacles, mapfmt.ObstacleSpec{
			ID:       nextObsID,
			Type:     "bush",
			Variant:  pickBushVariant(surf),
			Pos:      pos,
			Rotation: rng.Range(0, 2*math.Pi),
			Scale:    scale,
			Height:   rng.Range(1.3, 2.2),
			Polygon:  makeRectPoly(pos, scale*0.7, scale*0.7, 0),
		})
		softHash.add(pos, scale)
		nextObsID++
		eco.BushCount++
		return true
	}

	// 1. Roundabout central island greenery (2-4 shrubs inside each roundabout island!)
	for _, rb := range rn.Roundabouts {
		for k := 0; k < 3; k++ {
			ang := float64(k)*(2.0*math.Pi/3.0) + rng.Range(-0.4, 0.4)
			bp := rb.Center.Add(vec.V2(math.Cos(ang), math.Sin(ang)).Scale(rng.Range(1.2, rb.InnerR-2.6)))
			tryAddBush(bp, true)
		}
	}

	// 2. Aggressive abandoned overgrowth hugging ruins, foundations, and decades-old rusty wrecks!
	if p.Humidity > 0.14 && p.Vegetation >= 0.25 {
		for _, obs := range st.Obstacles {
			if obs.Type != "ruin" && obs.Type != "foundation" && obs.Type != "building" {
				continue
			}
			n := 1
			if obs.Type != "building" {
				n = 1 + rng.Intn(3)
			}
			for k := 0; k < n; k++ {
				ang := rng.Range(0, 2*math.Pi)
				bp := obs.Pos.Add(vec.V2(math.Cos(ang), math.Sin(ang)).Scale(obs.Scale + rng.Range(1.2, 3.8)))
				tryAddBush(bp, true)
			}
		}
		for _, bw := range eco.BattleWrecks {
			if rng.Float64() < 0.65 {
				ang := rng.Range(0, 2*math.Pi)
				bp := bw.Pos.Add(vec.V2(math.Cos(ang), math.Sin(ang)).Scale(rng.Range(2.4, 4.2)))
				tryAddBush(bp, true)
			}
		}
	}

	// 3. Landscape scrub bushes (including hardy scrub on SurfScree & rocky ridges, and arid sage/thorn in desert!)
	areaScale := float64(W*H) / (1024.0 * 1024.0)
	targetBushes := clampInt(int(math.Round((60.0+420.0*p.Vegetation)*areaScale)), 0, int(900*areaScale))
	if p.Humidity <= 0.12 {
		// Desert still gets sparse arid sage & desert thorn scrub!
		targetBushes = int(float64(targetBushes) * 0.28)
	}

	for tries := 0; tries < targetBushes*10 && eco.BushCount < targetBushes; tries++ {
		pos := vec.V2(rng.Range(10, float64(W)-10), rng.Range(10, float64(H)-10))
		sx := clampInt(int(pos.X)/2, 0, sw-1)
		sy := clampInt(int(pos.Y)/2, 0, sh-1)
		surf := gt.Surfaces[sy*sw+sx]
		if surf == SurfWater || surf == SurfRoad || surf == SurfGravelRoad || surf == SurfConcrete {
			continue
		}
		if gmCellMaxSlope1u(gt.Heights, W, H, int(pos.X), int(pos.Y), 2) > cfg.MaxSlope*0.95 {
			continue
		}
		tryAddBush(pos, false)
	}

	return nextObsID
}

// gmRockPoly generates an irregular 7-vertex CCW convex hull for a multi-polygon boulder/outcrop.
func gmRockPoly(center vec.Vec2, radius, rot float64, seed int64) []vec.Vec2 {
	const n = 7
	poly := make([]vec.Vec2, n)
	for i := 0; i < n; i++ {
		ang := rot + float64(i)*(2.0*math.Pi/float64(n))
		jitter := 0.80 + 0.34*hashFloat(int64(i), 17, seed)
		r := radius * jitter
		poly[i] = vec.V2(center.X+math.Cos(ang)*r, center.Y+math.Sin(ang)*r)
	}
	return poly
}
