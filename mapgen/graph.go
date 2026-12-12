package mapgen

import (
	"fmt"
	"math"
	"sort"

	"github.com/whisk/project-aa/vec"
)

type graphMetrics struct {
	HQ0Zone        int
	HQ1Zone        int
	DistHQ0        []float64
	DistHQ1        []float64
	FairnessScore  float64 // higher is better (0..1)
	LayoutScore    float64 // combined Tier-1 candidate score
	HVBorderRatio  float64
	MinConvexity   float64
	VehicleZones   []int
	ArtifactZones  []int
}

// planZoneGraph places zone hubs away from water/peaks, picks opposing HQs, builds the
// sensible road graph (MST + loops scaled by RoadAmount), and assigns balanced asymmetric
// factory/vehicle/artifact roles scaled by EconomyRichness.
func planZoneGraph(zp *zonePartition, p GenerateParams, rng *splitMixRNG) graphMetrics {
	W, H := float64(p.Width), float64(p.Height)

	// 1. Place each zone's focal HubPos cleanly inside its polygon and clear of rivers/lakes/peaks.
	for i := range zp.Zones {
		zp.Zones[i].HubPos = pickZoneHubPos(&zp.Zones[i], zp.Skeleton, W, H, rng)
		// Subtle urban street orientation: mostly cardinal/European grid (0 or 90 deg) with occasional 15-35 deg town angle.
		if rng.Chance(0.55) {
			zp.Zones[i].CompoundAngle = float64(rng.Intn(2)) * (math.Pi * 0.5)
		} else {
			zp.Zones[i].CompoundAngle = rng.Range(-0.45, 0.45)
		}
	}

	// 2. Select opposing HQ0 and HQ1 zones on opposite sides/corners of the map.
	hq0, hq1 := pickOpposingHQs(zp, W, H, rng)
	zp.Zones[hq0].HomePlayer = 0
	zp.Zones[hq1].HomePlayer = 1

	// 3. Select sensible road graph edges (MST + low-detour loops scaled by RoadAmount).
	selectRoadNetwork(zp, hq0, hq1, p.RoadAmount, rng)

	// 4. Mark select non-road, non-river open borders for partial European hedgerows.
	for i := range zp.Edges {
		e := &zp.Edges[i]
		if !e.HasRiver && !e.HasMountain && e.Length >= 48.0 {
			e.Hedgerow = rng.Chance(0.45)
		}
	}

	// 5. Compute shortest road-weighted travel distances from HQ0 and HQ1.
	dist0 := dijkstraZoneDistances(zp, hq0)
	dist1 := dijkstraZoneDistances(zp, hq1)

	// 6. Assign factories (vehicle + robot) balanced in travel time between HQ0 and HQ1.
	assignBalancedFactories(zp, hq0, hq1, dist0, dist1, p, rng)

	// 7. Assign balanced claimable vehicle zones and extensible artifact POI zones.
	vehZones := assignBalancedPOIZones(zp, hq0, hq1, dist0, dist1, resolveCapturableVehicles(p), false, rng)
	artZones := assignBalancedPOIZones(zp, hq0, hq1, dist0, dist1, resolveArtifactCount(p), true, rng)

	// 8. Name zones tidily.
	neutralIdx := 1
	for i := range zp.Zones {
		switch zp.Zones[i].HomePlayer {
		case 0:
			zp.Zones[i].Name = "Blue HQ"
		case 1:
			zp.Zones[i].Name = "Red HQ"
		default:
			zp.Zones[i].Name = fmt.Sprintf("Sector %d", neutralIdx)
			neutralIdx++
		}
	}

	// 9. Compute Tier-1 fairness and geometric quality metrics.
	fairness := evaluateGraphFairness(zp, hq0, hq1, dist0, dist1, vehZones)
	hvRatio, minConv := evaluatePolygonQuality(zp)
	sepRatio := zp.Zones[hq0].HubPos.Dist(zp.Zones[hq1].HubPos) / math.Hypot(W, H)

	layoutScore := 0.55*fairness + 0.25*hvRatio + 0.10*minConv + 0.10*vec.Clamp(sepRatio/0.75, 0, 1)

	return graphMetrics{
		HQ0Zone:       hq0,
		HQ1Zone:       hq1,
		DistHQ0:       dist0,
		DistHQ1:       dist1,
		FairnessScore: fairness,
		LayoutScore:   layoutScore,
		HVBorderRatio: hvRatio,
		MinConvexity:  minConv,
		VehicleZones:  vehZones,
		ArtifactZones: artZones,
	}
}

func pickZoneHubPos(z *zoneNode, sk macroSkeleton, W, H float64, rng *splitMixRNG) vec.Vec2 {
	bestPt := z.Center
	bestScore := -1e18

	// Sample centroid + jittered candidates inside the zone's bounding rect.
	const samples = 24
	for i := 0; i < samples; i++ {
		var pt vec.Vec2
		if i == 0 {
			pt = z.Center
		} else {
			u := rng.Range(0.22, 0.78)
			v := rng.Range(0.22, 0.78)
			pt = vec.V2(vec.Lerp(z.Rect.x0, z.Rect.x1, u), vec.Lerp(z.Rect.y0, z.Rect.y1, v))
		}
		if !pointInPoly(pt, z.Poly) {
			continue
		}
		// Distance to polygon boundary and map border.
		edgeD := distPointToPolyEdges(pt, z.Poly)
		mapD := math.Min(math.Min(pt.X, W-pt.X), math.Min(pt.Y, H-pt.Y))
		score := math.Min(edgeD, 48.0)*1.4 + math.Min(mapD, 64.0)*0.8 - pt.Dist(z.Center)*0.28

		// Strongly avoid river beds.
		for _, rv := range sk.Rivers {
			d, _, _ := distPointToPolyline(pt, rv.Points)
			need := rv.HalfWidth + 32.0
			if d < need {
				score -= (need - d) * 14.0
			}
		}
		// Strongly avoid lake interiors.
		for _, lk := range sk.Lakes {
			d := lakeNormalizedDist(pt, lk)
			if d < 1.35 {
				score -= (1.35 - d) * 420.0
			}
		}
		// Avoid steep mountain ridge spines (especially impassable ridges).
		for _, rg := range sk.Ridges {
			d, _, _ := distPointToPolyline(pt, rg.Points)
			need := rg.HalfWidth * 0.90
			if d < need {
				pen := 5.0
				if rg.Impassable {
					pen = 14.0
				}
				score -= (need - d) * pen
			}
		}

		if score > bestScore {
			bestScore = score
			bestPt = pt
		}
	}

	bestPt.X = vec.Clamp(bestPt.X, 40, W-40)
	bestPt.Y = vec.Clamp(bestPt.Y, 40, H-40)
	return bestPt
}

func distPointToPolyEdges(p vec.Vec2, poly []vec.Vec2) float64 {
	best := 1e18
	n := len(poly)
	for i := 0; i < n; i++ {
		d, _ := distPointToSeg(p, poly[i], poly[(i+1)%n])
		if d < best {
			best = d
		}
	}
	return best
}

func lakeNormalizedDist(p vec.Vec2, lk lakeSpec) float64 {
	// Two-lobe smooth-min basin + strong domain warp -> organic European bays & inlets (never round circles!).
	wx := p.X + 22.0*FBM2D(p.X*0.018, p.Y*0.018, lk.WarpSeed, 3)
	wy := p.Y + 22.0*FBM2D(p.X*0.018+31.7, p.Y*0.018-19.3, lk.WarpSeed+137, 3)
	wp := vec.V2(wx, wy)

	rel := wp.Sub(lk.Center)
	c, s := math.Cos(-lk.Angle), math.Sin(-lk.Angle)
	lx := (rel.X*c - rel.Y*s) / math.Max(1, lk.RX)
	ly := (rel.X*s + rel.Y*c) / math.Max(1, lk.RY)
	d1 := math.Hypot(lx, ly)

	if lk.SubScale > 0.1 {
		rel2 := wp.Sub(lk.SubLobe)
		lx2 := (rel2.X*c - rel2.Y*s) / math.Max(1, lk.RX*lk.SubScale)
		ly2 := (rel2.X*s + rel2.Y*c) / math.Max(1, lk.RY*lk.SubScale)
		d2 := math.Hypot(lx2, ly2)
		// Smooth minimum (k=0.28) merges the two lobes with curved natural bays.
		const k = 0.28
		h := vec.Clamp(0.5+0.5*(d2-d1)/k, 0, 1)
		d1 = vec.Lerp(d2, d1, h) - k*h*(1.0-h)
	}
	return d1 + 0.18*FBM2D(p.X*0.045, p.Y*0.045, lk.WarpSeed+509, 2)
}

func pickOpposingHQs(zp *zonePartition, W, H float64, rng *splitMixRNG) (int, int) {
	n := len(zp.Zones)
	if n < 2 {
		return 0, 0
	}
	// Prefer peripheral zones (near map edges) and maximize separation + opposing quadrant symmetry.
	isPeripheral := func(z zoneNode) bool {
		return z.Rect.x0 < 8 || z.Rect.x1 > W-8 || z.Rect.y0 < 8 || z.Rect.y1 > H-8
	}
	center := vec.V2(W*0.5, H*0.5)
	diag := math.Hypot(W, H)

	bestA, bestB := 0, n-1
	bestScore := -1e18
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			pi, pj := zp.Zones[i].HubPos, zp.Zones[j].HubPos
			sep := pi.Dist(pj) / diag
			// Midpoint near map center encourages fair opposing sides.
			midOff := pi.Lerp(pj, 0.5).Dist(center) / diag
			score := sep*2.4 - midOff*1.1 + rng.Range(-0.04, 0.04)
			if isPeripheral(zp.Zones[i]) {
				score += 0.35
			}
			if isPeripheral(zp.Zones[j]) {
				score += 0.35
			}
			// Prefer comparable zone areas for HQ bases.
			areaRatio := math.Min(zp.Zones[i].Area, zp.Zones[j].Area) / math.Max(1, math.Max(zp.Zones[i].Area, zp.Zones[j].Area))
			score += 0.25 * areaRatio
			if score > bestScore {
				bestScore = score
				bestA, bestB = i, j
			}
		}
	}
	// Consistently assign Player 0 (Blue) to the western/northern side, Player 1 (Red) to eastern/southern.
	if zp.Zones[bestA].HubPos.X+zp.Zones[bestA].HubPos.Y*0.25 > zp.Zones[bestB].HubPos.X+zp.Zones[bestB].HubPos.Y*0.25 {
		bestA, bestB = bestB, bestA
	}
	return bestA, bestB
}

// selectRoadNetwork picks a sensible planar road graph over zone hubs:
// 1) Kruskal MST guarantees every zone is reachable by road.
// 2) Additional low-detour loop edges are added proportionally to RoadAmount.
// 3) Arterial highway backbone (RoadTier=1) vs secondary country dirt tracks (RoadTier=2)
//    is graded by shortest-path centrality & RoadAmount.
func selectRoadNetwork(zp *zonePartition, hq0, hq1 int, roadAmount float64, rng *splitMixRNG) {
	n := len(zp.Zones)
	if len(zp.Edges) == 0 {
		return
	}

	type candEdge struct {
		idx  int
		cost float64
	}
	cands := make([]candEdge, len(zp.Edges))
	for i, e := range zp.Edges {
		d := zp.Zones[e.A].HubPos.Dist(zp.Zones[e.B].HubPos)
		mult := 1.0
		if e.HasRiver {
			mult *= 1.28
		}
		if e.HasMountain {
			mult *= 1.38
		}
		cands[i] = candEdge{idx: i, cost: d * mult}
	}
	sort.Slice(cands, func(i, j int) bool {
		if math.Abs(cands[i].cost-cands[j].cost) > 1e-6 {
			return cands[i].cost < cands[j].cost
		}
		return cands[i].idx < cands[j].idx
	})

	// 1. Kruskal MST over zone adjacency.
	parent := make([]int, n)
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}

	inRoad := make([]bool, len(zp.Edges))
	mstCount := 0
	for _, ce := range cands {
		e := zp.Edges[ce.idx]
		ra, rb := find(e.A), find(e.B)
		if ra != rb {
			parent[ra] = rb
			inRoad[ce.idx] = true
			mstCount++
		}
	}

	// 2. Add loop edges based on RoadAmount & detour ratio (so armies have real flanking routes!).
	// RoadAmount=0.0 -> almost pure MST (minimal roads); RoadAmount=0.55 -> ~55% of extra edges; RoadAmount=1.0 -> rich mesh.
	extraBudget := int(math.Round(float64(len(zp.Edges)-mstCount) * vec.Clamp(roadAmount*0.92, 0.0, 0.95)))
	detourThreshold := vec.Lerp(2.15, 1.18, roadAmount)
	added := 0
	for _, ce := range cands {
		if added >= extraBudget {
			break
		}
		if inRoad[ce.idx] {
			continue
		}
		e := zp.Edges[ce.idx]
		curDist := shortestRoadGraphDist(zp, inRoad, e.A, e.B)
		direct := zp.Zones[e.A].HubPos.Dist(zp.Zones[e.B].HubPos)
		if curDist > direct*detourThreshold || (roadAmount >= 0.70 && rng.Chance(0.55)) {
			inRoad[ce.idx] = true
			added++
		}
	}

	// 3. Classify selected roads into Tier 1 (paved arterial 'road') vs Tier 2 (country 'dirt_road').
	// Always make the primary HQ0 <-> HQ1 highway path Tier 1 if RoadAmount >= 0.18.
	hqPathEdges := shortestRoadPathEdges(zp, inRoad, hq0, hq1)
	onSpine := make(map[int]bool, len(hqPathEdges))
	for _, ei := range hqPathEdges {
		onSpine[ei] = true
	}

	for i := range zp.Edges {
		if !inRoad[i] {
			zp.Edges[i].RoadTier = 0
			continue
		}
		if roadAmount < 0.12 {
			// Extremely low road setting: only dirt tracks.
			zp.Edges[i].RoadTier = 2
		} else if onSpine[i] {
			zp.Edges[i].RoadTier = 1
		} else {
			// Probability of paved road grows with RoadAmount; edges adjacent to HQs prefer paved arterials.
			e := zp.Edges[i]
			pavedProb := vec.Clamp((roadAmount-0.15)*1.15, 0.08, 0.92)
			if e.A == hq0 || e.B == hq0 || e.A == hq1 || e.B == hq1 {
				pavedProb = math.Max(pavedProb, 0.72)
			}
			if rng.Chance(pavedProb) {
				zp.Edges[i].RoadTier = 1
			} else {
				zp.Edges[i].RoadTier = 2
			}
		}
	}
}

func shortestRoadGraphDist(zp *zonePartition, active []bool, src, dst int) float64 {
	n := len(zp.Zones)
	dist := make([]float64, n)
	for i := range dist {
		dist[i] = 1e18
	}
	dist[src] = 0
	used := make([]bool, n)
	for step := 0; step < n; step++ {
		u := -1
		best := 1e18
		for i := 0; i < n; i++ {
			if !used[i] && dist[i] < best {
				best = dist[i]
				u = i
			}
		}
		if u < 0 || u == dst {
			break
		}
		used[u] = true
		for _, ei := range zp.Adj[u] {
			if !active[ei] {
				continue
			}
			e := zp.Edges[ei]
			v := e.A
			if v == u {
				v = e.B
			}
			w := zp.Zones[u].HubPos.Dist(zp.Zones[v].HubPos)
			if dist[u]+w < dist[v] {
				dist[v] = dist[u] + w
			}
		}
	}
	return dist[dst]
}

func shortestRoadPathEdges(zp *zonePartition, active []bool, src, dst int) []int {
	n := len(zp.Zones)
	dist := make([]float64, n)
	prevNode := make([]int, n)
	prevEdge := make([]int, n)
	for i := range dist {
		dist[i] = 1e18
		prevNode[i] = -1
		prevEdge[i] = -1
	}
	dist[src] = 0
	used := make([]bool, n)
	for step := 0; step < n; step++ {
		u := -1
		best := 1e18
		for i := 0; i < n; i++ {
			if !used[i] && dist[i] < best {
				best = dist[i]
				u = i
			}
		}
		if u < 0 || u == dst {
			break
		}
		used[u] = true
		for _, ei := range zp.Adj[u] {
			if !active[ei] {
				continue
			}
			e := zp.Edges[ei]
			v := e.A
			if v == u {
				v = e.B
			}
			w := zp.Zones[u].HubPos.Dist(zp.Zones[v].HubPos)
			if dist[u]+w < dist[v] {
				dist[v] = dist[u] + w
				prevNode[v] = u
				prevEdge[v] = ei
			}
		}
	}
	var out []int
	for cur := dst; cur != src && cur >= 0 && prevEdge[cur] >= 0; cur = prevNode[cur] {
		out = append(out, prevEdge[cur])
	}
	return out
}

func dijkstraZoneDistances(zp *zonePartition, src int) []float64 {
	n := len(zp.Zones)
	dist := make([]float64, n)
	for i := range dist {
		dist[i] = 1e18
	}
	dist[src] = 0
	used := make([]bool, n)
	for step := 0; step < n; step++ {
		u := -1
		best := 1e18
		for i := 0; i < n; i++ {
			if !used[i] && dist[i] < best {
				best = dist[i]
				u = i
			}
		}
		if u < 0 {
			break
		}
		used[u] = true
		for _, ei := range zp.Adj[u] {
			e := zp.Edges[ei]
			v := e.A
			if v == u {
				v = e.B
			}
			d := zp.Zones[u].HubPos.Dist(zp.Zones[v].HubPos)
			// Effective travel-time cost reflects road speed bonus (+30% paved, +18% dirt) & offroad/obstacle penalties.
			speed := 1.0
			switch e.RoadTier {
			case 1:
				speed = 1.30
			case 2:
				speed = 1.16
			default:
				speed = 0.86
				if e.HasRiver {
					speed = 0.45
				}
				if e.HasMountain {
					speed = 0.55
				}
			}
			cost := d / speed
			if dist[u]+cost < dist[v] {
				dist[v] = dist[u] + cost
			}
		}
	}
	return dist
}

func resolveFactoryCount(p GenerateParams, neutralZones int) int {
	if neutralZones <= 0 {
		return 0
	}
	if p.FactoryCount > 0 {
		return clampInt(p.FactoryCount, 1, neutralZones)
	}
	if neutralZones == 1 {
		if p.EconomyRichness >= 0.30 {
			return 1
		}
		return 0
	}
	frac := vec.Lerp(0.18, 0.55, p.EconomyRichness)
	cnt := int(math.Round(float64(neutralZones) * frac))
	if cnt < 2 && neutralZones >= 3 && p.EconomyRichness >= 0.20 {
		cnt = 2
	}
	return clampInt(cnt, 1, neutralZones)
}

func resolveCapturableVehicles(p GenerateParams) int {
	if p.CapturableVehicles >= 0 {
		return p.CapturableVehicles
	}
	areaFactor := float64(p.Width*p.Height) / (1024.0 * 1024.0)
	base := (2.0 + 3.0*math.Sqrt(areaFactor)) * vec.Lerp(0.35, 1.65, p.EconomyRichness)
	cnt := int(math.Round(base))
	// Prefer even counts so both sides can contest symmetric vehicle counts, unless very low.
	if cnt > 1 && cnt%2 == 1 {
		cnt++
	}
	return clampInt(cnt, 0, 16)
}

func resolveArtifactCount(p GenerateParams) int {
	if p.ArtifactCount >= 0 {
		return p.ArtifactCount
	}
	if p.EconomyRichness < 0.15 {
		return 0
	}
	base := (1.0 + float64(p.ZoneCount)*0.16) * vec.Lerp(0.4, 1.5, p.EconomyRichness)
	return clampInt(int(math.Round(base)), 1, 10)
}

// assignBalancedFactories chooses factory zones (vehicle & robot) so both players have matched
// travel times to their natural expansions plus optional contested central factories.
func assignBalancedFactories(zp *zonePartition, hq0, hq1 int, dist0, dist1 []float64, p GenerateParams, rng *splitMixRNG) {
	var neutrals []int
	for i := range zp.Zones {
		if i != hq0 && i != hq1 {
			neutrals = append(neutrals, i)
		}
	}
	target := resolveFactoryCount(p, len(neutrals))
	if target <= 0 {
		return
	}

	used := make(map[int]bool, target)
	var chosen []int
	var chosenKinds []string

	// Partition neutrals into Blue-leaning, Red-leaning, and contested middle.
	var blueSide, redSide []int
	for _, z := range neutrals {
		if dist0[z] <= dist1[z] {
			blueSide = append(blueSide, z)
		} else {
			redSide = append(redSide, z)
		}
	}
	sort.Slice(blueSide, func(i, j int) bool { return dist0[blueSide[i]] < dist0[blueSide[j]] })
	sort.Slice(redSide, func(i, j int) bool { return dist1[redSide[i]] < dist1[redSide[j]] })

	// Assign pairs (one per side with minimal travel-time difference).
	pairs := target / 2
	pairTypes := make([]string, pairs)
	for k := 0; k < pairs; k++ {
		if k == 0 {
			pairTypes[k] = "vehicle"
		} else if k == 1 {
			pairTypes[k] = "robot"
		} else if k%2 == 0 {
			pairTypes[k] = "vehicle"
		} else {
			pairTypes[k] = "robot"
		}
	}

	for k := 0; k < pairs; k++ {
		bestA, bestB := -1, -1
		bestCost := 1e18
		for _, a := range blueSide {
			if used[a] {
				continue
			}
			for _, b := range redSide {
				if used[b] || b == a {
					continue
				}
				// Minimize travel-time asymmetry + avoid clustering factories right next to existing factories.
				diff := math.Abs(dist0[a] - dist1[b])
				avg := 0.5 * (dist0[a] + dist1[b])
				// Prefer first pair moderately close to HQs (natural expansion), subsequent pairs further out.
				prefSpread := 0.0
				for _, prev := range chosen {
					if zp.Zones[a].HubPos.Dist(zp.Zones[prev].HubPos) < 180 {
						prefSpread += 90
					}
					if zp.Zones[b].HubPos.Dist(zp.Zones[prev].HubPos) < 180 {
						prefSpread += 90
					}
				}
				// Encourage pair 0 to be relatively accessible, later pairs mid-map.
				orderWeight := 0.25
				if k == 0 {
					orderWeight = 0.55
				}
				cost := diff*2.4 + avg*orderWeight + prefSpread
				if cost < bestCost {
					bestCost = cost
					bestA, bestB = a, b
				}
			}
		}
		if bestA < 0 || bestB < 0 {
			break
		}
		used[bestA] = true
		used[bestB] = true
		chosen = append(chosen, bestA, bestB)
		chosenKinds = append(chosenKinds, pairTypes[k], pairTypes[k])
	}

	// If odd factory count (or remaining slots), place contested middle factory(s) minimizing |dist0 - dist1|.
	for len(chosen) < target {
		bestZ := -1
		bestScore := 1e18
		for _, z := range neutrals {
			if used[z] {
				continue
			}
			diff := math.Abs(dist0[z] - dist1[z])
			score := diff + rng.Range(0, 15)
			if score < bestScore {
				bestScore = score
				bestZ = z
			}
		}
		if bestZ < 0 {
			break
		}
		used[bestZ] = true
		kind := "vehicle"
		if len(chosen)%2 == 1 {
			kind = "robot"
		}
		chosen = append(chosen, bestZ)
		chosenKinds = append(chosenKinds, kind)
	}

	for i, zid := range chosen {
		zp.Zones[zid].HasFactory = true
		zp.Zones[zid].FactoryKind = chosenKinds[i]
	}
}

func assignBalancedPOIZones(zp *zonePartition, hq0, hq1 int, dist0, dist1 []float64, count int, preferNonFactory bool, rng *splitMixRNG) []int {
	if count <= 0 {
		return nil
	}
	var pool []int
	for i := range zp.Zones {
		if i == hq0 || i == hq1 {
			continue
		}
		pool = append(pool, i)
	}
	if len(pool) == 0 {
		return nil
	}

	// Sort pool by how contested/central they are, then pick balanced pairs + central spots.
	var blueSide, redSide []int
	for _, z := range pool {
		if dist0[z] <= dist1[z] {
			blueSide = append(blueSide, z)
		} else {
			redSide = append(redSide, z)
		}
	}
	var out []int
	usedCount := make(map[int]int)

	scoreZone := func(z int) float64 {
		s := float64(usedCount[z]) * 240.0
		if preferNonFactory && zp.Zones[z].HasFactory {
			s += 110.0
		}
		return s
	}

	for len(out)+2 <= count && len(blueSide) > 0 && len(redSide) > 0 {
		bestA, bestB := blueSide[0], redSide[0]
		bestCost := 1e18
		for _, a := range blueSide {
			for _, b := range redSide {
				if a == b {
					continue
				}
				c := math.Abs(dist0[a]-dist1[b])*2.0 + scoreZone(a) + scoreZone(b) + rng.Range(0, 35)
				if c < bestCost {
					bestCost = c
					bestA, bestB = a, b
				}
			}
		}
		usedCount[bestA]++
		usedCount[bestB]++
		out = append(out, bestA, bestB)
	}
	for len(out) < count {
		bestZ := pool[0]
		bestCost := 1e18
		for _, z := range pool {
			c := math.Abs(dist0[z]-dist1[z])*1.8 + scoreZone(z) + rng.Range(0, 25)
			if c < bestCost {
				bestCost = c
				bestZ = z
			}
		}
		usedCount[bestZ]++
		out = append(out, bestZ)
	}
	return out
}

// evaluateGraphFairness returns a [0..1] fairness score comparing HQ0 vs HQ1 expansion curves
// across factory travel times, early flag timings, discounted economic reach, and vehicle access.
func evaluateGraphFairness(zp *zonePartition, hq0, hq1 int, dist0, dist1 []float64, vehZones []int) float64 {
	// 1. Discounted economic reach (closer sectors & factories worth exponentially more early game).
	var reach0, reach1 float64
	var facD0, facD1 []float64
	var flagD0, flagD1 []float64
	const tau = 420.0
	for i, z := range zp.Zones {
		if i == hq0 || i == hq1 {
			continue
		}
		val := 1.0
		if z.HasFactory {
			val = 2.6
			facD0 = append(facD0, dist0[i])
			facD1 = append(facD1, dist1[i])
		}
		flagD0 = append(flagD0, dist0[i])
		flagD1 = append(flagD1, dist1[i])
		reach0 += val * math.Exp(-dist0[i]/tau)
		reach1 += val * math.Exp(-dist1[i]/tau)
	}
	reachParity := 1.0 - math.Abs(reach0-reach1)/math.Max(1e-6, reach0+reach1)*2.2

	// 2. Nearest factory travel-time parity.
	sort.Float64s(facD0)
	sort.Float64s(facD1)
	facParity := 1.0
	if len(facD0) > 0 && len(facD1) > 0 {
		k := minInt(2, len(facD0))
		var sumDiff, sumBase float64
		for i := 0; i < k; i++ {
			sumDiff += math.Abs(facD0[i] - facD1[i])
			sumBase += 0.5*(facD0[i]+facD1[i]) + 80.0
		}
		facParity = 1.0 - (sumDiff/sumBase)*2.5
	}

	// 3. Nearest 3 flags travel-time parity.
	sort.Float64s(flagD0)
	sort.Float64s(flagD1)
	flagParity := 1.0
	if len(flagD0) > 0 {
		k := minInt(3, len(flagD0))
		var sumDiff, sumBase float64
		for i := 0; i < k; i++ {
			sumDiff += math.Abs(flagD0[i] - flagD1[i])
			sumBase += 0.5*(flagD0[i]+flagD1[i]) + 80.0
		}
		flagParity = 1.0 - (sumDiff/sumBase)*2.5
	}

	// 4. Vehicle access parity.
	vehParity := 1.0
	if len(vehZones) > 0 {
		var v0, v1 float64
		for _, vz := range vehZones {
			v0 += math.Exp(-dist0[vz] / tau)
			v1 += math.Exp(-dist1[vz] / tau)
		}
		vehParity = 1.0 - math.Abs(v0-v1)/math.Max(1e-6, v0+v1)*1.8
	}

	score := 0.35*vec.Clamp(reachParity, 0, 1) +
		0.35*vec.Clamp(facParity, 0, 1) +
		0.20*vec.Clamp(flagParity, 0, 1) +
		0.10*vec.Clamp(vehParity, 0, 1)
	return vec.Clamp(score, 0, 1)
}

func evaluatePolygonQuality(zp *zonePartition) (hvRatio float64, minConvexity float64) {
	var hvLen, totalLen float64
	minConvexity = 1.0
	for _, z := range zp.Zones {
		if !polyIsConvex(z.Poly) {
			minConvexity = math.Min(minConvexity, 0.75)
		}
		n := len(z.Poly)
		for i := 0; i < n; i++ {
			a := z.Poly[i]
			b := z.Poly[(i+1)%n]
			l := a.Dist(b)
			if l < 1e-3 {
				continue
			}
			totalLen += l
			dx := math.Abs(b.X - a.X)
			dy := math.Abs(b.Y - a.Y)
			if dx < 1e-3 || dy < 1e-3 || math.Min(dx, dy)/math.Max(dx, dy) < 0.08 {
				hvLen += l
			}
		}
	}
	if totalLen > 0 {
		hvRatio = hvLen / totalLen
	}
	return hvRatio, minConvexity
}
