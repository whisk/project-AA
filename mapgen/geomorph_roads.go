package mapgen

import (
	"container/heap"
	"math"
	"sort"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// gmRoadPath is one routed highway, gravel road, off-map stub, or bypass track in "geomorph".
type gmRoadPath struct {
	Tier     int // 1 = SurfRoad asphalt highway, 2 = SurfGravelRoad country track
	Points   []vec.Vec2
	HalfW    float64
	Surface  uint8
	FromZone int
	ToZone   int
	IsSpur   bool
	IsOffmap bool
}

// gmRoundabout marks a true XL-passable annular asphalt roundabout at an open Tier-1 hub.
type gmRoundabout struct {
	Center vec.Vec2
	ZoneID int
	InnerR float64 // central island radius (~7.5u)
	OuterR float64 // outer carriageway radius (~23.0u -> 15.5u XL ring lane)
}

// gmCrossroad records an orthogonal 90-degree town crossroad hub (+ or T).
type gmCrossroad struct {
	Center    vec.Vec2
	ZoneID    int
	AxisAngle float64
	NumLegs   int
}

// gmCheckpoint records a derelict border checkpoint anchor along an off-map arterial highway stub.
type gmCheckpoint struct {
	Pos vec.Vec2
	Dir vec.Vec2
}

// gmRoadNetwork holds the complete Stage 7 road, bridge, roundabout, crossroad, and ford network.
type gmRoadNetwork struct {
	Roads             []gmRoadPath
	Bridges           []mapfmt.BridgeSpec
	Roundabouts       []gmRoundabout
	Crossroads        []gmCrossroad
	BorderCheckpoints []gmCheckpoint
	BypassFords       []gmFord
	RoadMask2u        []uint8 // 0=none, 1=asphalt, 2=gravel, 3=roundabout island
	BridgeMask2u      []bool  // true on 2u cells covered by any bridge deck/abutment
	IntactBridges     int
	RuinedBridges     int
}

type gmAStarItem struct {
	idx int32
	g   float64
	f   float64
}

type gmAStarHeap []gmAStarItem

func (h gmAStarHeap) Len() int           { return len(h) }
func (h gmAStarHeap) Less(i, j int) bool { return h[i].f < h[j].f }
func (h gmAStarHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *gmAStarHeap) Push(x any)        { *h = append(*h, x.(gmAStarItem)) }
func (h *gmAStarHeap) Pop() any {
	old := *h
	n := len(old)
	v := old[n-1]
	*h = old[:n-1]
	return v
}

// buildGeomorphRoads executes Stage 7 of the standalone "geomorph" generator:
//   - Branch-aware 4u A* routing through FastScape mountain saddles & fluvial terraces
//   - Crisp T-junction pre-merges (no acute <50° V-wedges), orthogonal town crossroads, and
//     true XL-passable annular ring roundabouts
//   - Real 3D segmented bridges (20u concrete highway viaducts & 16u steel-truss country bridges)
//     spanning rivers/estuary channels with flowing water underneath (zero earthen causeway dams!)
//   - Exact WreckAmount bridge collapse calibration (0% at <=0.55 -> 100% at 1.0) paired with
//     automatic XL-passable gravel bypass wading fords beside every pre-collapsed bridge
//   - 1-3 off-map "outside world" arterial highway stubs with border checkpoint anchors.
func buildGeomorphRoads(gh *geomorphHydro, zl *gmZoneLayout, gt *gmTerrain, p GenerateParams, cfg RefineConfig, rng *splitMixRNG) *gmRoadNetwork {
	sw, sh := gt.SW, gt.SH
	rn := &gmRoadNetwork{
		RoadMask2u:   make([]uint8, sw*sh),
		BridgeMask2u: make([]bool, sw*sh),
	}

	// 1. Classify hub intersections: true ring roundabouts vs orthogonal town crossroads.
	deg := make([]int, len(zl.Zones))
	tier1Deg := make([]int, len(zl.Zones))
	incEdges := make([][]int, len(zl.Zones))
	for ei, e := range zl.Edges {
		deg[e.A]++
		deg[e.B]++
		incEdges[e.A] = append(incEdges[e.A], ei)
		incEdges[e.B] = append(incEdges[e.B], ei)
		if e.Tier == 1 {
			tier1Deg[e.A]++
			tier1Deg[e.B]++
		}
	}

	maxRoundabouts := clampInt(len(zl.Zones)/5, 1, 3)
	if p.RoadAmount < 0.25 {
		maxRoundabouts = 0
	}
	roundaboutByZone := make(map[int]int)
	crossroadByZone := make(map[int]int)

	// Deterministic hub iteration sorted by distance from map center so central arterial hubs get roundabouts first.
	hubOrder := make([]int, len(zl.Zones))
	for i := range hubOrder {
		hubOrder[i] = i
	}
	mapCenter := vec.V2(float64(gt.W)*0.5, float64(gt.H)*0.5)
	sort.Slice(hubOrder, func(i, j int) bool {
		di := zl.Zones[hubOrder[i]].HubPos.DistSq(mapCenter)
		dj := zl.Zones[hubOrder[j]].HubPos.DistSq(mapCenter)
		if math.Abs(di-dj) > 1e-4 {
			return di < dj
		}
		return hubOrder[i] < hubOrder[j]
	})

	for _, zi := range hubOrder {
		z := zl.Zones[zi]
		if deg[zi] < 2 {
			continue
		}
		// Compute dominant orthogonal axis from incident hub vectors.
		axisAngle := gmDominantAxisAngle(zi, zl, incEdges[zi])

		// Promote spacious 3+ way arterial hubs (non-HQ, clear of water/cliffs) to true ring roundabouts.
		if len(rn.Roundabouts) < maxRoundabouts && z.HomePlayer < 0 &&
			(tier1Deg[zi] >= 3 || (tier1Deg[zi] >= 2 && deg[zi] >= 3)) &&
			gmHubClearForRoundabout(gt, z.HubPos, 30.0, cfg.MaxSlope) &&
			rng.Float64() < vec.Lerp(0.35, 0.70, p.RoadAmount) {
			rb := gmRoundabout{
				Center: z.HubPos,
				ZoneID: zi,
				InnerR: 7.5,
				OuterR: 23.0,
			}
			roundaboutByZone[zi] = len(rn.Roundabouts)
			rn.Roundabouts = append(rn.Roundabouts, rb)
			continue
		}

		cr := gmCrossroad{
			Center:    z.HubPos,
			ZoneID:    zi,
			AxisAngle: axisAngle,
			NumLegs:   deg[zi],
		}
		crossroadByZone[zi] = len(rn.Crossroads)
		rn.Crossroads = append(rn.Crossroads, cr)
	}

	// 2. Build 4u branch-aware A* cost grid.
	cw, ch := gh.CW, gh.CH
	baseCost := make([]float64, cw*ch)
	waterCell := make([]bool, cw*ch)
	for cy := 0; cy < ch; cy++ {
		wy := float64(cy)*gmCellSize + 2.0
		sy := clampInt(int(wy)/2, 0, sh-1)
		for cx := 0; cx < cw; cx++ {
			wx := float64(cx)*gmCellSize + 2.0
			sx := clampInt(int(wx)/2, 0, sw-1)
			idx4 := cy*cw + cx
			idx2 := sy*sw + sx

			// Open sea estuary mouth and contour lakes are strictly forbidden; narrowing upper estuary
			// gets high crossing cost so roads naturally bridge upstream instead of failing A*!
			if gh.EstuaryMask[idx4] > 0.58 || gh.LakeOwner[idx4] > 0 || gt.LakeMask2u[idx2] > 0 {
				baseCost[idx4] = 1e7
				waterCell[idx4] = true
				continue
			}
			if gh.EstuaryMask[idx4] > 0.28 {
				baseCost[idx4] = 58.0
				waterCell[idx4] = true
				continue
			}
			// Buffer 1 cell around contour lakes so highways don't graze lakeshores.
			nearLake := false
			for dy := -1; dy <= 1 && !nearLake; dy++ {
				ny := clampInt(cy+dy, 0, ch-1)
				for dx := -1; dx <= 1; dx++ {
					nx := clampInt(cx+dx, 0, cw-1)
					if gh.LakeOwner[ny*cw+nx] > 0 || gh.EstuaryMask[ny*cw+nx] > 0.50 {
						nearLake = true
						break
					}
				}
			}
			if nearLake {
				baseCost[idx4] = 85.0
				continue
			}

			// River / brook water check
			surf := gt.Surfaces[idx2]
			h := gt.sampleHeight1u(wx, wy)
			depth := gt.WaterLevel - h
			if surf == SurfWater || depth > 0.30 {
				waterCell[idx4] = true
				if depth <= 0.52 && gt.RiverBranch2u[idx2] < 0 {
					// Shallow fordable brook: low crossing cost!
					baseCost[idx4] = 5.5
				} else {
					// Deep river: affordable to cross perpendicularly once, expensive to run longitudinally!
					baseCost[idx4] = 17.0
				}
				continue
			}

			// Slope penalty guides roads through FastScape mountain saddles & valleys.
			sl := gmCellMaxSlope1u(gt.Heights, gt.W, gt.H, int(wx), int(wy), 3)
			cost := 1.0
			if sl > cfg.MaxSlope {
				cost = 180.0 + (sl-cfg.MaxSlope)*240.0
			} else if sl > cfg.GentleMaxSlope {
				ratio := sl / math.Max(0.05, cfg.GentleMaxSlope)
				cost = 1.0 + 14.0*(ratio-1.0)*(ratio-1.0)
			} else {
				cost = 1.0 + 1.8*(sl/math.Max(0.05, cfg.GentleMaxSlope))
			}

			// Gentle riverbank setback penalty: keeps highways on dry terraces rather than grazing banks.
			wd := float64(gt.WaterDist[idx2])
			if wd > 0 && wd < 14.0 && gt.DeepWaterDist[idx2] < 18.0 {
				cost += 5.5 * (1.0 - wd/14.0)
			}
			// Soft wetland penalty
			if surf == SurfSwamp {
				cost += 3.2
			} else if surf == SurfMarsh {
				cost += 1.8
			}
			baseCost[idx4] = cost
		}
	}

	// Track already-routed road cells on 4u grid to reward clean T-merges (shared trunks).
	routedTier := make([]uint8, cw*ch)

	// Sort edges: Tier-1 MST first, then Tier-1 loops, then Tier-2 MST, then Tier-2 loops.
	edgeOrder := make([]int, len(zl.Edges))
	for i := range edgeOrder {
		edgeOrder[i] = i
	}
	sort.Slice(edgeOrder, func(i, j int) bool {
		ea, eb := zl.Edges[edgeOrder[i]], zl.Edges[edgeOrder[j]]
		if ea.Tier != eb.Tier {
			return ea.Tier < eb.Tier
		}
		if ea.InMST != eb.InMST {
			return ea.InMST
		}
		if math.Abs(ea.Cost-eb.Cost) > 1e-4 {
			return ea.Cost < eb.Cost
		}
		return edgeOrder[i] < edgeOrder[j]
	})

	// Track per-hub outgoing road legs for acute (<50°) T-junction pre-merging.
	hubLegs := make([][]gmRoadPath, len(zl.Zones))

	for _, ei := range edgeOrder {
		e := zl.Edges[ei]
		start := zl.Zones[e.A].HubPos
		end := zl.Zones[e.B].HubPos

		// Check if start or end already has an outgoing leg within <50° of this edge's direction.
		// If so, merge cleanly into that existing trunk ~48-65u away from the hub (crisp T-junction!).
		actualStart := start
		actualEnd := end
		if mp, ok := gmFindAcuteMergePoint(start, end, hubLegs[e.A], 50.0*math.Pi/180.0); ok {
			actualStart = mp
		}
		if mp, ok := gmFindAcuteMergePoint(end, start, hubLegs[e.B], 50.0*math.Pi/180.0); ok {
			actualEnd = mp
		}

		// Route on 4u grid with A*.
		rawPts := gmRouteRoadAStar(actualStart, actualEnd, e.Tier, cw, ch, baseCost, routedTier, waterCell)
		if len(rawPts) < 2 {
			rawPts = []vec.Vec2{actualStart, actualEnd}
		}

		// Enforce single-crossing discipline per river branch (eliminate U-turn bank loops).
		rawPts = gmEliminateDoubleBranchCrossings(rawPts, gt, waterCell, cw, ch)

		// Snap near existing bridges so two roads never build redundant parallel bridges 15u apart.
		rawPts = gmSnapToNearbyBridge(rawPts, rn.Bridges, 28.0)

		// Apply Tier-1 straight engineering simplification + smooth fillets, or Tier-2 contour spline.
		var smoothPts []vec.Vec2
		if e.Tier == 1 {
			// Orthogonal crossroad entry alignment at endpoints (only if not merged mid-trunk or roundabout)
			if actualStart == start {
				if ci, ok := crossroadByZone[e.A]; ok {
					rawPts = gmAlignEndpointOrthogonal(rawPts, true, rn.Crossroads[ci].AxisAngle, 34.0)
				}
			}
			if actualEnd == end {
				if ci, ok := crossroadByZone[e.B]; ok {
					rawPts = gmAlignEndpointOrthogonal(rawPts, false, rn.Crossroads[ci].AxisAngle, 34.0)
				}
			}
			simp := gmSimplifyRoadDry(rawPts, gt, 8.5)
			smoothPts = gmFilletPolyline(simp, 18.0, 5)
		} else {
			simp := gmSimplifyRoadDry(rawPts, gt, 5.5)
			smoothPts = gmFilletPolyline(simp, 11.0, 4)
		}
		smoothPts = gmResamplePolyline(smoothPts, 4.0)

		// Extract 3D segmented bridges across deep water (and gravel splash fords across shallow brooks).
		smoothPts = rn.extractBridgesAndFordsForPath(smoothPts, e.Tier, gh, gt, cfg)

		// Record routed cells so later roads merge cleanly into shared trunks.
		for _, pt := range smoothPts {
			cx := clampInt(int(pt.X/gmCellSize), 0, cw-1)
			cy := clampInt(int(pt.Y/gmCellSize), 0, ch-1)
			if routedTier[cy*cw+cx] == 0 || uint8(e.Tier) < routedTier[cy*cw+cx] {
				routedTier[cy*cw+cx] = uint8(e.Tier)
			}
		}

		halfW := 7.5
		surf := uint8(SurfRoad)
		if e.Tier == 2 {
			halfW = 5.5
			surf = SurfGravelRoad
		}
		rp := gmRoadPath{
			Tier:     e.Tier,
			Points:   smoothPts,
			HalfW:    halfW,
			Surface:  surf,
			FromZone: e.A,
			ToZone:   e.B,
		}
		rn.Roads = append(rn.Roads, rp)
		if actualStart == start {
			hubLegs[e.A] = append(hubLegs[e.A], rp)
		}
		if actualEnd == end {
			rev := rp
			rev.Points = gmReversePoints(rp.Points)
			hubLegs[e.B] = append(hubLegs[e.B], rev)
		}
	}

	// 3. Connect playable bifurcated river islands to nearest dry road/hub if not already linked.
	rn.connectPlayableIslands(gh, zl, gt, cw, ch, baseCost, routedTier, waterCell, cfg)

	// 4. Extend 1-3 outer arterial highways cleanly to the map edge ("outside world" stubs).
	if p.RoadAmount >= 0.15 {
		rn.addOffmapHighwayStubs(gh, zl, gt, cw, ch, baseCost, routedTier, waterCell, p, cfg, rng)
	}

	// 5. Apply exact WreckAmount bridge collapse calibration (0% at <=0.55 -> 100% at 1.0)
	//    and carve XL-passable shallow gravel bypass wading fords beside every pre-collapsed bridge!
	rn.applyWreckBridgeCollapseAndBypassFords(gt, p, rng)

	// 6. Grade dry road embankments, paint asphalt/gravel surfaces, and paint annular roundabouts.
	//    Strictly never raises terrain height or paints road surfaces inside any bridge's water span!
	rn.gradeAndPaintRoads(gt, p, cfg)
	rn.paintRoundabouts(gt, p)

	// Mark BridgeMask2u for downstream settlement/ecology clearance.
	rn.rebuildBridgeMask(gt)

	// Count intact vs ruined bridges for telemetry.
	for _, br := range rn.Bridges {
		anyRuined := false
		for _, seg := range br.Segments {
			if seg.Destroyed {
				anyRuined = true
				break
			}
		}
		if anyRuined {
			rn.RuinedBridges++
		} else {
			rn.IntactBridges++
		}
	}

	return rn
}

// gmRouteRoadAStar routes a branch-aware path on the 4u cost grid.
func gmRouteRoadAStar(start, end vec.Vec2, tier, cw, ch int, baseCost []float64, routedTier []uint8, waterCell []bool) []vec.Vec2 {
	sx := clampInt(int(start.X/gmCellSize), 0, cw-1)
	sy := clampInt(int(start.Y/gmCellSize), 0, ch-1)
	gx := clampInt(int(end.X/gmCellSize), 0, cw-1)
	gy := clampInt(int(end.Y/gmCellSize), 0, ch-1)
	sIdx := sy*cw + sx
	gIdx := gy*cw + gx
	if sIdx == gIdx {
		return []vec.Vec2{start, end}
	}

	total := cw * ch
	gScore := make([]float64, total)
	parent := make([]int32, total)
	for i := range gScore {
		gScore[i] = 1e18
		parent[i] = -1
	}
	gScore[sIdx] = 0

	h := &gmAStarHeap{}
	heap.Init(h)
	heap.Push(h, gmAStarItem{
		idx: int32(sIdx),
		g:   0,
		f:   math.Hypot(float64(gx-sx), float64(gy-sy)),
	})

	const maxIter = 45000
	iter := 0
	for h.Len() > 0 && iter < maxIter {
		iter++
		cur := heap.Pop(h).(gmAStarItem)
		ci := int(cur.idx)
		if ci == gIdx {
			break
		}
		if cur.g > gScore[ci]+1e-6 {
			continue
		}
		cx, cy := ci%cw, ci/cw
		pIdx := parent[ci]
		var prevDX, prevDY int
		if pIdx >= 0 {
			prevDX = cx - int(pIdx)%cw
			prevDY = cy - int(pIdx)/cw
		}

		for d := 0; d < 8; d++ {
			nx, ny := cx+d8DX[d], cy+d8DY[d]
			if nx < 1 || nx >= cw-1 || ny < 1 || ny >= ch-1 {
				continue
			}
			ni := ny*cw + nx
			c := baseCost[ni]
			if c >= 1e6 {
				continue
			}
			// Encourage sharing already-routed road corridors for clean T-merges.
			if rt := routedTier[ni]; rt > 0 && !waterCell[ni] {
				if int(rt) <= tier {
					c *= 0.45
				} else {
					c *= 0.65
				}
			}
			stepLen := 1.0
			if d8DX[d] != 0 && d8DY[d] != 0 {
				stepLen = math.Sqrt2
			}
			// Heading continuity penalty keeps Tier-1 highways straight instead of hairpin zig-zags.
			turnPen := 0.0
			if pIdx >= 0 && (d8DX[d] != prevDX || d8DY[d] != prevDY) {
				if tier == 1 {
					turnPen = 0.95
				} else {
					turnPen = 0.24
				}
			}
			// Extra penalty for entering water obliquely vs straight.
			if waterCell[ni] && !waterCell[ci] {
				c += 4.0
			}

			ng := cur.g + stepLen*c + turnPen
			if ng < gScore[ni] {
				gScore[ni] = ng
				parent[ni] = int32(ci)
				heur := math.Hypot(float64(gx-nx), float64(gy-ny)) * 0.92
				heap.Push(h, gmAStarItem{idx: int32(ni), g: ng, f: ng + heur})
			}
		}
	}

	if parent[gIdx] < 0 {
		return []vec.Vec2{start, end}
	}

	var rev []vec.Vec2
	for cur := int32(gIdx); cur >= 0; cur = parent[cur] {
		cx, cy := int(cur)%cw, int(cur)/cw
		rev = append(rev, vec.V2(float64(cx)*gmCellSize+2.0, float64(cy)*gmCellSize+2.0))
		if cur == int32(sIdx) {
			break
		}
	}
	pts := gmReversePoints(rev)
	pts[0] = start
	pts[len(pts)-1] = end
	return pts
}

// gmFindAcuteMergePoint checks if any existing road leg leaves hub within maxAngle of (other - hub),
// returning a merge anchor 48..68u along that leg to create a crisp T-junction instead of a V-wedge.
func gmFindAcuteMergePoint(hub, other vec.Vec2, existing []gmRoadPath, maxAngle float64) (vec.Vec2, bool) {
	dir := other.Sub(hub)
	dist := dir.Len()
	if dist < 110.0 || len(existing) == 0 {
		return vec.Vec2{}, false
	}
	dir = dir.Scale(1.0 / dist)
	cosThresh := math.Cos(maxAngle)

	for _, leg := range existing {
		if len(leg.Points) < 4 {
			continue
		}
		// Walk ~52u out along leg from hub.
		acc := 0.0
		var samplePt vec.Vec2
		found := false
		for i := 1; i < len(leg.Points); i++ {
			seg := leg.Points[i].Dist(leg.Points[i-1])
			acc += seg
			if acc >= 52.0 {
				samplePt = leg.Points[i]
				found = true
				break
			}
		}
		if !found || samplePt.Dist(other) > dist*0.92 {
			continue
		}
		lDir := samplePt.Sub(hub).Norm()
		if dir.Dot(lDir) >= cosThresh {
			return samplePt, true
		}
	}
	return vec.Vec2{}, false
}

// gmEliminateDoubleBranchCrossings removes unnatural meander double-crossings where a road crosses
// the same river branch twice within 180u by keeping the direct dry chord when safe.
func gmEliminateDoubleBranchCrossings(pts []vec.Vec2, gt *gmTerrain, waterCell []bool, cw, ch int) []vec.Vec2 {
	if len(pts) < 12 {
		return pts
	}
	type span struct {
		start, end int
		branch     int16
	}
	var spans []span
	inSpan := false
	curStart := 0
	var curBr int16
	for i, pt := range pts {
		sx := clampInt(int(pt.X)/2, 0, gt.SW-1)
		sy := clampInt(int(pt.Y)/2, 0, gt.SH-1)
		br := gt.RiverBranch2u[sy*gt.SW+sx]
		isW := br > 0 && gt.sampleHeight1u(pt.X, pt.Y) < gt.WaterLevel-0.35
		if isW && !inSpan {
			inSpan = true
			curStart = i
			curBr = br
		} else if !isW && inSpan {
			spans = append(spans, span{start: curStart, end: i - 1, branch: curBr})
			inSpan = false
		}
	}
	if inSpan {
		spans = append(spans, span{start: curStart, end: len(pts) - 1, branch: curBr})
	}
	if len(spans) < 2 {
		return pts
	}
	// If two consecutive spans cross the same river branch within 45 samples (~180u), shortcut between
	// just before the first span and just after the second span if the straight chord is mostly dry.
	for i := 0; i+1 < len(spans); i++ {
		if spans[i].branch != spans[i+1].branch {
			continue
		}
		if spans[i+1].start-spans[i].end > 45 {
			continue
		}
		a := maxInt(0, spans[i].start-2)
		b := minInt(len(pts)-1, spans[i+1].end+2)
		if gmChordMostlyDry(pts[a], pts[b], gt) {
			out := make([]vec.Vec2, 0, len(pts))
			out = append(out, pts[:a+1]...)
			out = append(out, pts[b:]...)
			return out
		}
	}
	return pts
}

func gmChordMostlyDry(a, b vec.Vec2, gt *gmTerrain) bool {
	steps := maxInt(6, int(a.Dist(b)/3.0))
	wet := 0
	for i := 1; i < steps; i++ {
		t := float64(i) / float64(steps)
		p := a.Lerp(b, t)
		sx := clampInt(int(p.X)/2, 0, gt.SW-1)
		sy := clampInt(int(p.Y)/2, 0, gt.SH-1)
		if gt.LakeMask2u[sy*gt.SW+sx] > 0 {
			return false
		}
		if gt.sampleHeight1u(p.X, p.Y) < gt.WaterLevel-0.35 {
			wet++
		}
	}
	return wet <= 1
}

// gmSnapToNearbyBridge snaps a road crossing within radius of an existing bridge onto its approaches.
func gmSnapToNearbyBridge(pts []vec.Vec2, bridges []mapfmt.BridgeSpec, snapR float64) []vec.Vec2 {
	if len(bridges) == 0 || len(pts) < 4 {
		return pts
	}
	for _, br := range bridges {
		mid := br.StartPos.Lerp(br.EndPos, 0.5)
		bestI := -1
		bestD := snapR
		for i, pt := range pts {
			if d := pt.Dist(mid); d < bestD {
				bestD = d
				bestI = i
			}
		}
		if bestI < 0 {
			continue
		}
		// Find entry and exit indices outside bridge radius.
		spanHalf := br.StartPos.Dist(br.EndPos)*0.5 + 14.0
		i0 := bestI
		for i0 > 0 && pts[i0].Dist(mid) < spanHalf {
			i0--
		}
		i1 := bestI
		for i1 < len(pts)-1 && pts[i1].Dist(mid) < spanHalf {
			i1++
		}
		// Match direction along bridge.
		pA, pB := br.StartPos, br.EndPos
		if pts[i0].DistSq(pB) < pts[i0].DistSq(pA) {
			pA, pB = pB, pA
		}
		out := make([]vec.Vec2, 0, len(pts))
		out = append(out, pts[:i0+1]...)
		out = append(out, pA, pB)
		out = append(out, pts[i1:]...)
		return out
	}
	return pts
}

// extractBridgesAndFordsForPath scans a resampled road polyline for deep water crossings and emits
// real 3D segmented BridgeSpecs (highway=20u concrete viaduct, country=16u steel-truss), leaving
// gt.Heights untouched beneath the bridge so water flows continuously underneath!
func (rn *gmRoadNetwork) extractBridgesAndFordsForPath(pts []vec.Vec2, tier int, gh *geomorphHydro, gt *gmTerrain, cfg RefineConfig) []vec.Vec2 {
	if len(pts) < 4 {
		return pts
	}
	wl := gt.WaterLevel
	isWet := make([]bool, len(pts))
	depthAt := make([]float64, len(pts))
	for i, pt := range pts {
		h := gt.sampleHeight1u(pt.X, pt.Y)
		d := wl - h
		depthAt[i] = d
		if d > 0.34 {
			isWet[i] = true
		}
	}

	// Merge tiny 1-2 sample dry islands inside a single wide channel crossing.
	for i := 1; i+1 < len(isWet); i++ {
		if !isWet[i] && isWet[i-1] && isWet[i+1] {
			isWet[i] = true
		}
	}

	type span struct{ i0, i1 int }
	var spans []span
	for i := 0; i < len(isWet); i++ {
		if !isWet[i] {
			continue
		}
		j := i
		for j+1 < len(isWet) && isWet[j+1] {
			j++
		}
		spans = append(spans, span{i0: i, i1: j})
		i = j
	}
	if len(spans) == 0 {
		return pts
	}

	out := make([]vec.Vec2, 0, len(pts))
	cursor := 0
	for _, sp := range spans {
		// Measure peak water depth along this crossing.
		maxDepth := 0.0
		for k := sp.i0; k <= sp.i1; k++ {
			if depthAt[k] > maxDepth {
				maxDepth = depthAt[k]
			}
		}

		// Shallow meadow brooks on country gravel tracks become smooth wet gravel splash fords!
		if tier == 2 && maxDepth <= 0.54 {
			mid := pts[(sp.i0+sp.i1)/2]
			dir := pts[minInt(len(pts)-1, sp.i1+1)].Sub(pts[maxInt(0, sp.i0-1)]).Norm()
			gt.carveSplashFord(mid, dir, math.Max(12.0, pts[sp.i0].Dist(pts[sp.i1])*0.5+6.0), 7.5, 0.42)
			continue
		}

		// Pull abutment anchors firmly onto dry gentle ground on both banks (~8-12u behind waterline)
		// so XL units (radius 5.5u) roll cleanly off the deck with zero steep bank-lip cliff!
		aIdx := sp.i0
		for steps := 0; aIdx > 0 && (steps < 3 || gt.sampleHeight1u(pts[aIdx].X, pts[aIdx].Y) < wl+0.48); steps++ {
			aIdx--
			if steps > 9 {
				break
			}
		}
		bIdx := sp.i1
		for steps := 0; bIdx < len(pts)-1 && (steps < 3 || gt.sampleHeight1u(pts[bIdx].X, pts[bIdx].Y) < wl+0.48); steps++ {
			bIdx++
			if steps > 9 {
				break
			}
		}

		startPos := pts[aIdx]
		endPos := pts[bIdx]
		spanLen := startPos.Dist(endPos)
		mid := startPos.Lerp(endPos, 0.5)
		// Only emit a 3D bridge if it genuinely spans real water at its midpoint; otherwise grade a splash ford!
		if spanLen < 14.0 || gt.sampleHeight1u(mid.X, mid.Y) >= wl-0.22 {
			dir := endPos.Sub(startPos)
			if dir.LenSq() < 1e-4 {
				dir = vec.V2(1, 0)
			} else {
				dir = dir.Norm()
			}
			gt.carveSplashFord(mid, dir, math.Max(10.0, spanLen*0.5+4.0), 10.5, 0.36)
			continue
		}

		// Check if an already-emitted bridge covers this exact span.
		dup := false
		for _, existing := range rn.Bridges {
			em := existing.StartPos.Lerp(existing.EndPos, 0.5)
			if em.Dist(mid) < 22.0 {
				dup = true
				break
			}
		}
		if dup {
			continue
		}

		// Build 3D segmented BridgeSpec (straight chord, cambered deck above WaterLevel).
		style := "highway"
		width := 20.0
		hp := 1500.0
		if tier == 2 {
			style = "country"
			width = 16.0
			hp = 900.0
		}
		br := buildGeomorphBridgeSpec(len(rn.Bridges)+1, style, width, hp, startPos, endPos, gt)
		rn.Bridges = append(rn.Bridges, br)

		// Grade wide dry approach embankments behind startPos and endPos (strictly outside water!)
		gmGradeBridgeApproach(gt, startPos, startPos.Sub(endPos).Norm(), br.DeckZStart, width*0.5+4.0, 20.0)
		gmGradeBridgeApproach(gt, endPos, endPos.Sub(startPos).Norm(), br.DeckZEnd, width*0.5+4.0, 20.0)

		// Replace curved water span in road polyline with straight chord matching bridge deck.
		if aIdx >= cursor {
			out = append(out, pts[cursor:aIdx+1]...)
		}
		nSub := maxInt(2, int(math.Ceil(spanLen/4.0)))
		for k := 1; k <= nSub; k++ {
			out = append(out, startPos.Lerp(endPos, float64(k)/float64(nSub)))
		}
		cursor = bIdx + 1
	}
	if cursor < len(pts) {
		out = append(out, pts[cursor:]...)
	}
	return out
}

func buildGeomorphBridgeSpec(id int, style string, width, hp float64, startPos, endPos vec.Vec2, gt *gmTerrain) mapfmt.BridgeSpec {
	wl := gt.WaterLevel
	span := endPos.Sub(startPos)
	spanLen := span.Len()
	angle := math.Atan2(span.Y, span.X)

	zStart := math.Max(gt.sampleHeight1u(startPos.X, startPos.Y), wl+0.85)
	zEnd := math.Max(gt.sampleHeight1u(endPos.X, endPos.Y), wl+0.85)
	// Clamp excessive bank elevation delta so deck slope always stays gently drivable (< GentleMaxSlope).
	maxDelta := math.Max(0.8, spanLen*0.14)
	if zStart-zEnd > maxDelta {
		zStart = zEnd + maxDelta
	} else if zEnd-zStart > maxDelta {
		zEnd = zStart + maxDelta
	}
	crownZ := math.Max(math.Max(zStart, zEnd)+0.75, wl+2.35)

	numSegs := clampInt(int(math.Round(spanLen/9.0)), 2, 18)
	segLen := spanLen / float64(numSegs)
	segs := make([]mapfmt.BridgeSegmentSpec, numSegs)

	deckAt := func(u float64) float64 {
		base := zStart*(1.0-u) + zEnd*u
		arch := 4.0 * u * (1.0 - u) * math.Max(0, crownZ-0.5*(zStart+zEnd))
		return base + arch
	}

	for i := 0; i < numSegs; i++ {
		u0 := float64(i) / float64(numSegs)
		u1 := float64(i+1) / float64(numSegs)
		um := 0.5 * (u0 + u1)
		segs[i] = mapfmt.BridgeSegmentSpec{
			ID:     id*100 + i + 1,
			Pos:    startPos.Lerp(endPos, um),
			Angle:  angle,
			Length: segLen,
			Width:  width,
			DeckZ0: deckAt(u0),
			DeckZ1: deckAt(u1),
			HP:     hp,
		}
	}

	return mapfmt.BridgeSpec{
		ID:         id,
		Style:      style,
		Width:      width,
		StartPos:   startPos,
		EndPos:     endPos,
		DeckZStart: zStart,
		DeckZEnd:   zEnd,
		CrownZ:     crownZ,
		Segments:   segs,
	}
}

// gmGradeBridgeApproach grades a smooth, XL-passable dry bank embankment behind an abutment
// without creating any steep step cliff at the waterline or raising underwater riverbed cells.
func gmGradeBridgeApproach(gt *gmTerrain, anchor, awayDir vec.Vec2, targetZ, halfW, length float64) {
	perp := vec.V2(-awayDir.Y, awayDir.X)
	wl := gt.WaterLevel
	padW := halfW + 8.0
	minX := clampInt(int(math.Floor(math.Min(anchor.X, anchor.X+awayDir.X*length)-padW)), 1, gt.W-2)
	maxX := clampInt(int(math.Ceil(math.Max(anchor.X, anchor.X+awayDir.X*length)+padW)), 1, gt.W-2)
	minY := clampInt(int(math.Floor(math.Min(anchor.Y, anchor.Y+awayDir.Y*length)-padW)), 1, gt.H-2)
	maxY := clampInt(int(math.Ceil(math.Max(anchor.Y, anchor.Y+awayDir.Y*length)+padW)), 1, gt.H-2)

	for y := minY; y <= maxY; y++ {
		row := y * gt.W
		for x := minX; x <= maxX; x++ {
			rel := vec.V2(float64(x)-anchor.X, float64(y)-anchor.Y)
			along := rel.Dot(awayDir)
			if along < 0.0 || along > length {
				continue
			}
			lat := math.Abs(rel.Dot(perp))
			if lat > padW {
				continue
			}
			cur := float64(gt.Heights[row+x])
			if cur < wl+0.05 {
				continue
			}
			wAlong := 1.0 - vec.Smoothstep(4.0, length, along)
			wLat := 1.0 - vec.Smoothstep(halfW, padW, lat)
			w := wAlong * wLat
			if w > 0.01 {
				gt.Heights[row+x] = float32(vec.Lerp(cur, targetZ, w*0.85))
			}
		}
	}

	// 4 passes of local dry-bank slope smoothing across the approach apron so XL vehicles never hit a step cliff!
	tmp := make([]float32, (maxY-minY+3)*(maxX-minX+3))
	tw := maxX - minX + 3
	for pass := 0; pass < 4; pass++ {
		for y := minY; y <= maxY; y++ {
			for x := minX; x <= maxX; x++ {
				h0 := float64(gt.Heights[y*gt.W+x])
				if h0 < wl+0.05 {
					tmp[(y-minY+1)*tw+(x-minX+1)] = float32(h0)
					continue
				}
				rel := vec.V2(float64(x)-anchor.X, float64(y)-anchor.Y)
				along := rel.Dot(awayDir)
				lat := math.Abs(rel.Dot(perp))
				if along < -1.0 || along > length || lat > padW {
					tmp[(y-minY+1)*tw+(x-minX+1)] = float32(h0)
					continue
				}
				sum := h0 * 2.0
				cnt := 2.0
				for _, off := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
					hn := float64(gt.Heights[(y+off[1])*gt.W+(x+off[0])])
					if hn >= wl-0.05 {
						sum += hn
						cnt += 1.0
					}
				}
				tmp[(y-minY+1)*tw+(x-minX+1)] = float32(sum / cnt)
			}
		}
		for y := minY; y <= maxY; y++ {
			for x := minX; x <= maxX; x++ {
				gt.Heights[y*gt.W+x] = tmp[(y-minY+1)*tw+(x-minX+1)]
			}
		}
	}
}

// connectPlayableIslands ensures every large playable river-trunk island is tied to a nearby hub/road
// via either a bridge or its island-access gravel ford.
func (rn *gmRoadNetwork) connectPlayableIslands(gh *geomorphHydro, zl *gmZoneLayout, gt *gmTerrain, cw, ch int, baseCost []float64, routedTier []uint8, waterCell []bool, cfg RefineConfig) {
	for _, isl := range gh.Islands {
		if !isl.Playable {
			continue
		}
		// Find nearest zone hub to the island.
		bestZ := -1
		bestD := math.Inf(1)
		for i, z := range zl.Zones {
			if d := z.HubPos.Dist(isl.Center); d < bestD {
				bestD = d
				bestZ = i
			}
		}
		if bestZ < 0 || bestD < 25.0 {
			continue
		}
		pts := gmRouteRoadAStar(zl.Zones[bestZ].HubPos, isl.Center, 2, cw, ch, baseCost, routedTier, waterCell)
		if len(pts) < 2 {
			continue
		}
		pts = gmResamplePolyline(gmFilletPolyline(gmSimplifyRoadDry(pts, gt, 5.5), 10.0, 4), 4.0)
		pts = rn.extractBridgesAndFordsForPath(pts, 2, gh, gt, cfg)
		rn.Roads = append(rn.Roads, gmRoadPath{
			Tier:     2,
			Points:   pts,
			HalfW:    5.5,
			Surface:  SurfGravelRoad,
			FromZone: bestZ,
			ToZone:   -1,
			IsSpur:   true,
		})
	}
}

// addOffmapHighwayStubs extends 1-3 outer arterial highways cleanly to the map edge so the road
// network feels connected to the outside abandoned world.
func (rn *gmRoadNetwork) addOffmapHighwayStubs(gh *geomorphHydro, zl *gmZoneLayout, gt *gmTerrain, cw, ch int, baseCost []float64, routedTier []uint8, waterCell []bool, p GenerateParams, cfg RefineConfig, rng *splitMixRNG) {
	W, H := float64(gt.W), float64(gt.H)
	targetStubs := clampInt(1+int(math.Round(p.RoadAmount*2.0)), 1, 3)

	type edgeCand struct {
		zoneID int
		edgePt vec.Vec2
		dir    vec.Vec2
		dist   float64
	}
	var cands []edgeCand
	for i, z := range zl.Zones {
		// Find closest map edge from this zone's hub.
		dL, dR := z.HubPos.X, W-z.HubPos.X
		dT, dB := z.HubPos.Y, H-z.HubPos.Y
		minD := dL
		ep := vec.V2(4.0, z.HubPos.Y)
		dir := vec.V2(-1, 0)
		if dR < minD {
			minD = dR
			ep = vec.V2(W-4.0, z.HubPos.Y)
			dir = vec.V2(1, 0)
		}
		if dT < minD {
			minD = dT
			ep = vec.V2(z.HubPos.X, 4.0)
			dir = vec.V2(0, -1)
		}
		if dB < minD {
			minD = dB
			ep = vec.V2(z.HubPos.X, H-4.0)
			dir = vec.V2(0, 1)
		}
		if minD > math.Min(W, H)*0.30 {
			continue
		}
		// Reject map-edge endpoints that fall into open estuary bay or deep lakes.
		cx := clampInt(int(ep.X/gmCellSize), 0, cw-1)
		cy := clampInt(int(ep.Y/gmCellSize), 0, ch-1)
		if baseCost[cy*cw+cx] >= 1e6 || gt.sampleHeight1u(ep.X, ep.Y) < gt.WaterLevel+0.35 {
			continue
		}
		cands = append(cands, edgeCand{zoneID: i, edgePt: ep, dir: dir, dist: minD})
	}
	sort.Slice(cands, func(i, j int) bool {
		if math.Abs(cands[i].dist-cands[j].dist) > 1e-3 {
			return cands[i].dist < cands[j].dist
		}
		return cands[i].zoneID < cands[j].zoneID
	})

	usedDir := make([]vec.Vec2, 0, targetStubs)
	for _, c := range cands {
		if len(rn.BorderCheckpoints) >= targetStubs {
			break
		}
		// Spread stubs across different map sides.
		dupSide := false
		for _, ud := range usedDir {
			if ud.Dot(c.dir) > 0.7 && c.edgePt.Dist(zl.Zones[c.zoneID].HubPos) > 0 {
				dupSide = true
				break
			}
		}
		if dupSide {
			continue
		}
		pts := gmRouteRoadAStar(zl.Zones[c.zoneID].HubPos, c.edgePt, 1, cw, ch, baseCost, routedTier, waterCell)
		if len(pts) < 2 {
			continue
		}
		pts = gmResamplePolyline(gmFilletPolyline(gmSimplifyRoadDry(pts, gt, 8.0), 16.0, 4), 4.0)
		pts = rn.extractBridgesAndFordsForPath(pts, 1, gh, gt, cfg)
		rn.Roads = append(rn.Roads, gmRoadPath{
			Tier:     1,
			Points:   pts,
			HalfW:    7.5,
			Surface:  SurfRoad,
			FromZone: c.zoneID,
			ToZone:   -1,
			IsOffmap: true,
		})
		// Place derelict checkpoint anchor ~36u inside map edge along stub.
		cpPos := c.edgePt.Sub(c.dir.Scale(math.Min(38.0, c.dist*0.45)))
		rn.BorderCheckpoints = append(rn.BorderCheckpoints, gmCheckpoint{
			Pos: cpPos,
			Dir: c.dir,
		})
		usedDir = append(usedDir, c.dir)
	}
}

// applyWreckBridgeCollapseAndBypassFords collapses bridge spans according to the exact WreckAmount
// calibration (0% at <=0.55, ramping to 100% of bridges collapsed at WreckAmount >= 0.95) and
// automatically carves an XL-passable shallow gravel bypass wading ford beside every collapsed bridge!
func (rn *gmRoadNetwork) applyWreckBridgeCollapseAndBypassFords(gt *gmTerrain, p GenerateParams, rng *splitMixRNG) {
	if len(rn.Bridges) == 0 || p.WreckAmount <= 0.55 {
		return
	}
	collapseProb := 0.0
	if p.WreckAmount >= 0.95 {
		collapseProb = 1.0
	} else {
		collapseProb = (p.WreckAmount - 0.55) / 0.40
	}

	for bi := range rn.Bridges {
		br := &rn.Bridges[bi]
		if len(br.Segments) < 2 {
			continue
		}
		if collapseProb < 1.0 && rng.Float64() >= collapseProb {
			continue
		}
		// Collapse middle span(s) over the water channel while leaving bank abutment ends as ruined overhangs!
		mid := len(br.Segments) / 2
		br.Segments[mid].Destroyed = true
		if len(br.Segments) >= 4 && mid-1 > 0 {
			br.Segments[mid-1].Destroyed = true
		}

		// Carve an XL-passable shallow gravel bypass wading ford 30..42u alongside the ruined bridge
		// so vehicles can always detour around collapsed bridges and maps stay 100% XL-reachable!
		chord := br.EndPos.Sub(br.StartPos)
		spanLen := chord.Len()
		if spanLen < 6.0 {
			continue
		}
		dir := chord.Scale(1.0 / spanLen)
		perp := vec.V2(-dir.Y, dir.X)

		// Pick the lateral side (left or right of bridge) with drier/less-lake approaches.
		side := 1.0
		offset := 34.0
		midPt := br.StartPos.Lerp(br.EndPos, 0.5)
		candA := midPt.Add(perp.Scale(offset))
		candB := midPt.Add(perp.Scale(-offset))
		if !gmInsideMap(candA, gt.W, gt.H, 24.0) || gmNearLake2u(gt, candA) {
			if gmInsideMap(candB, gt.W, gt.H, 24.0) && !gmNearLake2u(gt, candB) {
				side = -1.0
			}
		} else if rng.Float64() < 0.5 && gmInsideMap(candB, gt.W, gt.H, 24.0) && !gmNearLake2u(gt, candB) {
			side = -1.0
		}

		shift := perp.Scale(side * offset)
		fMid := midPt.Add(shift)
		fStart := br.StartPos.Sub(dir.Scale(10.0)).Add(shift)
		fEnd := br.EndPos.Add(dir.Scale(10.0)).Add(shift)

		gt.carveSplashFord(fMid, dir, spanLen*0.5+16.0, 12.0, 0.36)
		rn.BypassFords = append(rn.BypassFords, gmFord{
			Pos:       fMid,
			Tangent:   perp,
			Normal:    dir,
			HalfWidth: spanLen*0.5 + 14.0,
			LaneHalfW: 12.0,
			Depth:     0.36,
		})

		// Add short gravel bypass detour track connecting the highway approaches around the ruined bridge.
		detourPts := []vec.Vec2{
			br.StartPos.Sub(dir.Scale(18.0)),
			fStart,
			fMid,
			fEnd,
			br.EndPos.Add(dir.Scale(18.0)),
		}
		rn.Roads = append(rn.Roads, gmRoadPath{
			Tier:    2,
			Points:  gmResamplePolyline(gmFilletPolyline(detourPts, 9.0, 3), 4.0),
			HalfW:   6.0,
			Surface: SurfGravelRoad,
			IsSpur:  true,
		})
	}
}

// carveSplashFord grades a smooth XL-passable shallow gravel wading ford into gt.Heights.
func (gt *gmTerrain) carveSplashFord(center, crossDir vec.Vec2, halfSpan, laneHalfW, depth float64) {
	perp := vec.V2(-crossDir.Y, crossDir.X)
	wl := gt.WaterLevel
	fordZ := wl - depth
	r := math.Hypot(halfSpan+14.0, laneHalfW+10.0)
	x0 := clampInt(int(center.X-r), 0, gt.W-1)
	x1 := clampInt(int(center.X+r), 0, gt.W-1)
	y0 := clampInt(int(center.Y-r), 0, gt.H-1)
	y1 := clampInt(int(center.Y+r), 0, gt.H-1)

	for y := y0; y <= y1; y++ {
		row := y * gt.W
		for x := x0; x <= x1; x++ {
			rel := vec.V2(float64(x)-center.X, float64(y)-center.Y)
			along := math.Abs(rel.Dot(crossDir))
			lat := math.Abs(rel.Dot(perp))
			if along > halfSpan+12.0 || lat > laneHalfW+8.0 {
				continue
			}
			wLat := 1.0 - vec.Smoothstep(laneHalfW*0.75, laneHalfW+7.5, lat)
			wAlong := 1.0 - vec.Smoothstep(halfSpan, halfSpan+12.0, along)
			w := wLat * wAlong
			if w <= 0.01 {
				continue
			}
			cur := float64(gt.Heights[row+x])
			if cur < fordZ {
				// Raise deep riverbed smoothly up to fordZ (universal wading depth).
				gt.Heights[row+x] = float32(vec.Lerp(cur, fordZ, w))
			} else if along > halfSpan*0.65 && cur > wl+0.30 {
				// Gently ease steep bank lip down toward water edge.
				rampZ := vec.Lerp(fordZ+0.35, cur, vec.Smoothstep(halfSpan*0.65, halfSpan+11.0, along))
				gt.Heights[row+x] = float32(vec.Lerp(cur, rampZ, w*0.85))
			}
		}
	}

	// Paint SurfGravelRoad on dry approach ramps of the ford.
	cx0 := clampInt(x0/2, 0, gt.SW-1)
	cx1 := clampInt(x1/2, 0, gt.SW-1)
	cy0 := clampInt(y0/2, 0, gt.SH-1)
	cy1 := clampInt(y1/2, 0, gt.SH-1)
	for cy := cy0; cy <= cy1; cy++ {
		wy := float64(cy*2) + 1.0
		for cx := cx0; cx <= cx1; cx++ {
			wx := float64(cx*2) + 1.0
			rel := vec.V2(wx-center.X, wy-center.Y)
			along := math.Abs(rel.Dot(crossDir))
			lat := math.Abs(rel.Dot(perp))
			if along <= halfSpan+10.0 && lat <= laneHalfW*0.85 {
				h := gt.sampleHeight1u(wx, wy)
				if h >= wl-0.25 {
					gt.Surfaces[cy*gt.SW+cx] = SurfGravelRoad
				} else if h >= wl-0.56 {
					// Shallow wading gravel bar
					gt.Surfaces[cy*gt.SW+cx] = SurfScree
				}
			}
		}
	}
}

// gradeAndPaintRoads gently levels dry road corridors (never filling riverbeds under bridges!)
// and paints weathered asphalt (SurfRoad) & crushed gravel (SurfGravelRoad) surfaces.
func (rn *gmRoadNetwork) gradeAndPaintRoads(gt *gmTerrain, p GenerateParams, cfg RefineConfig) {
	wl := gt.WaterLevel
	rn.rebuildBridgeMask(gt)

	// Pass 1: Gentle dry-corridor height smoothing so roads never have sudden cliff bumps.
	for _, rp := range rn.Roads {
		if len(rp.Points) < 2 {
			continue
		}
		// Compute smoothed centerline elevations along dry points.
		elev := make([]float64, len(rp.Points))
		dry := make([]bool, len(rp.Points))
		for i, pt := range rp.Points {
			h := gt.sampleHeight1u(pt.X, pt.Y)
			elev[i] = h
			sx := clampInt(int(pt.X)/2, 0, gt.SW-1)
			sy := clampInt(int(pt.Y)/2, 0, gt.SH-1)
			dry[i] = h >= wl+0.25 && !rn.BridgeMask2u[sy*gt.SW+sx]
		}
		// 4 passes of 1D centerline smoothing across contiguous dry segments.
		for pass := 0; pass < 4; pass++ {
			tmp := append([]float64(nil), elev...)
			for i := 1; i+1 < len(elev); i++ {
				if dry[i] && dry[i-1] && dry[i+1] {
					tmp[i] = 0.25*elev[i-1] + 0.50*elev[i] + 0.25*elev[i+1]
				}
			}
			elev = tmp
		}

		// Stamp cross-section leveling along dry segments.
		halfW := rp.HalfW
		outerW := halfW + 7.0
		for i := 0; i+1 < len(rp.Points); i++ {
			if !dry[i] && !dry[i+1] {
				continue
			}
			a, b := rp.Points[i], rp.Points[i+1]
			za, zb := elev[i], elev[i+1]
			x0 := clampInt(int(math.Floor(math.Min(a.X, b.X)-outerW)), 0, gt.W-1)
			x1 := clampInt(int(math.Ceil(math.Max(a.X, b.X)+outerW)), 0, gt.W-1)
			y0 := clampInt(int(math.Floor(math.Min(a.Y, b.Y)-outerW)), 0, gt.H-1)
			y1 := clampInt(int(math.Ceil(math.Max(a.Y, b.Y)+outerW)), 0, gt.H-1)
			for y := y0; y <= y1; y++ {
				row := y * gt.W
				for x := x0; x <= x1; x++ {
					sx := clampInt(x/2, 0, gt.SW-1)
					sy := clampInt(y/2, 0, gt.SH-1)
					if rn.BridgeMask2u[sy*gt.SW+sx] {
						continue
					}
					cur := float64(gt.Heights[row+x])
					if cur < wl-0.25 {
						continue
					}
					d, t := gmDistPointToSegT(vec.V2(float64(x), float64(y)), a, b)
					if d >= outerW {
						continue
					}
					targetZ := math.Max(wl+0.30, za*(1.0-t)+zb*t)
					w := 1.0 - vec.Smoothstep(halfW*0.75, outerW, d)
					gt.Heights[row+x] = float32(vec.Lerp(cur, targetZ, w*0.72))
				}
			}
		}
	}

	// Pass 2: Paint road surfaces onto gt.Surfaces (gravel first, asphalt on top so highways dominate junctions).
	for _, passTier := range []int{2, 1} {
		for _, rp := range rn.Roads {
			if rp.Tier != passTier || len(rp.Points) < 2 {
				continue
			}
			halfW := rp.HalfW
			for i := 0; i+1 < len(rp.Points); i++ {
				a, b := rp.Points[i], rp.Points[i+1]
				cx0 := clampInt(int(math.Floor(math.Min(a.X, b.X)-halfW-2.0))/2, 0, gt.SW-1)
				cx1 := clampInt(int(math.Ceil(math.Max(a.X, b.X)+halfW+2.0))/2, 0, gt.SW-1)
				cy0 := clampInt(int(math.Floor(math.Min(a.Y, b.Y)-halfW-2.0))/2, 0, gt.SH-1)
				cy1 := clampInt(int(math.Ceil(math.Max(a.Y, b.Y)+halfW+2.0))/2, 0, gt.SH-1)
				for cy := cy0; cy <= cy1; cy++ {
					wy := float64(cy*2) + 1.0
					for cx := cx0; cx <= cx1; cx++ {
						idx := cy*gt.SW + cx
						wx := float64(cx*2) + 1.0
						if gt.sampleHeight1u(wx, wy) < wl-0.15 || gt.Surfaces[idx] == SurfWater {
							continue
						}
						d, _ := gmDistPointToSegT(vec.V2(wx, wy), a, b)
						if d <= halfW {
							if passTier == 1 || gt.Surfaces[idx] != SurfRoad {
								gt.Surfaces[idx] = rp.Surface
							}
							if passTier == 1 {
								rn.RoadMask2u[idx] = 1
							} else if rn.RoadMask2u[idx] == 0 {
								rn.RoadMask2u[idx] = 2
							}
						}
					}
				}
			}
		}
	}
}

// paintRoundabouts flattens and paints true XL-passable annular asphalt ring roundabouts.
func (rn *gmRoadNetwork) paintRoundabouts(gt *gmTerrain, p GenerateParams) {
	islandSurf := uint8(SurfGround)
	if p.Humidity <= 0.14 {
		islandSurf = SurfSand
	}
	for _, rb := range rn.Roundabouts {
		gmFlattenTerracePad(gt.Heights, gt.W, gt.H, rb.Center, rb.OuterR+3.0, rb.OuterR+14.0, gt.WaterLevel+1.0)
		rMax := rb.OuterR + 3.0
		cx0 := clampInt(int(rb.Center.X-rMax)/2, 0, gt.SW-1)
		cx1 := clampInt(int(rb.Center.X+rMax)/2, 0, gt.SW-1)
		cy0 := clampInt(int(rb.Center.Y-rMax)/2, 0, gt.SH-1)
		cy1 := clampInt(int(rb.Center.Y+rMax)/2, 0, gt.SH-1)
		for cy := cy0; cy <= cy1; cy++ {
			wy := float64(cy*2) + 1.0
			for cx := cx0; cx <= cx1; cx++ {
				wx := float64(cx*2) + 1.0
				idx := cy*gt.SW + cx
				if gt.Surfaces[idx] == SurfWater {
					continue
				}
				d := math.Hypot(wx-rb.Center.X, wy-rb.Center.Y)
				if d < rb.InnerR-1.6 {
					gt.Surfaces[idx] = islandSurf
					rn.RoadMask2u[idx] = 3
				} else if d <= rb.InnerR {
					gt.Surfaces[idx] = SurfConcrete
					rn.RoadMask2u[idx] = 3
				} else if d <= rb.OuterR {
					gt.Surfaces[idx] = SurfRoad
					rn.RoadMask2u[idx] = 1
				}
			}
		}
	}
}

func (rn *gmRoadNetwork) rebuildBridgeMask(gt *gmTerrain) {
	for i := range rn.BridgeMask2u {
		rn.BridgeMask2u[i] = false
	}
	for _, br := range rn.Bridges {
		for _, seg := range br.Segments {
			halfL := seg.Length*0.5 + 1.5
			halfW := seg.Width*0.5 + 2.5
			poly := makeRectPoly(seg.Pos, halfL, halfW, seg.Angle)
			r := math.Hypot(halfL, halfW) + 2.0
			cx0 := clampInt(int(seg.Pos.X-r)/2, 0, gt.SW-1)
			cx1 := clampInt(int(seg.Pos.X+r)/2, 0, gt.SW-1)
			cy0 := clampInt(int(seg.Pos.Y-r)/2, 0, gt.SH-1)
			cy1 := clampInt(int(seg.Pos.Y+r)/2, 0, gt.SH-1)
			for cy := cy0; cy <= cy1; cy++ {
				wy := float64(cy*2) + 1.0
				for cx := cx0; cx <= cx1; cx++ {
					wx := float64(cx*2) + 1.0
					if pointInConvexPoly(vec.V2(wx, wy), poly) {
						rn.BridgeMask2u[cy*gt.SW+cx] = true
					}
				}
			}
		}
	}
}

// --- Geometry & Polyline Helpers ---

func gmDominantAxisAngle(zi int, zl *gmZoneLayout, edges []int) float64 {
	if len(edges) == 0 {
		return 0
	}
	// Sum 4-fold doubled angles (mod pi/2) to find natural orthogonal crossroad orientation.
	var sx, sy float64
	hub := zl.Zones[zi].HubPos
	for _, ei := range edges {
		e := zl.Edges[ei]
		other := e.B
		if other == zi {
			other = e.A
		}
		d := zl.Zones[other].HubPos.Sub(hub)
		if d.LenSq() < 1e-4 {
			continue
		}
		a := math.Atan2(d.Y, d.X)
		w := 1.0
		if e.Tier == 1 {
			w = 2.0
		}
		sx += w * math.Cos(4.0*a)
		sy += w * math.Sin(4.0*a)
	}
	if sx*sx+sy*sy < 1e-6 {
		return 0
	}
	ang := 0.25 * math.Atan2(sy, sx)
	// Snap gently toward cardinal 0° when within 12° for crisp visual architecture.
	if math.Abs(ang) < 12.0*math.Pi/180.0 {
		return 0
	}
	return ang
}

func gmHubClearForRoundabout(gt *gmTerrain, center vec.Vec2, radius, maxSlope float64) bool {
	if center.X < radius+24 || center.X > float64(gt.W)-radius-24 ||
		center.Y < radius+24 || center.Y > float64(gt.H)-radius-24 {
		return false
	}
	for a := 0; a < 16; a++ {
		ang := float64(a) * (2.0 * math.Pi / 16.0)
		for _, r := range [2]float64{radius * 0.5, radius} {
			px := center.X + math.Cos(ang)*r
			py := center.Y + math.Sin(ang)*r
			sx := clampInt(int(px)/2, 0, gt.SW-1)
			sy := clampInt(int(py)/2, 0, gt.SH-1)
			if gt.Surfaces[sy*gt.SW+sx] == SurfWater || gt.sampleHeight1u(px, py) < gt.WaterLevel+0.45 {
				return false
			}
			if gmCellMaxSlope1u(gt.Heights, gt.W, gt.H, int(px), int(py), 2) > maxSlope*0.85 {
				return false
			}
		}
	}
	return true
}

func gmAlignEndpointOrthogonal(pts []vec.Vec2, atStart bool, axisAngle, leadDist float64) []vec.Vec2 {
	if len(pts) < 4 {
		return pts
	}
	var hub, probe vec.Vec2
	if atStart {
		hub = pts[0]
		probe = pts[minInt(len(pts)-1, 6)]
	} else {
		hub = pts[len(pts)-1]
		probe = pts[maxInt(0, len(pts)-7)]
	}
	d := probe.Sub(hub)
	if d.Len() < leadDist*1.35 {
		return pts
	}
	a := math.Atan2(d.Y, d.X)
	// Snap to nearest of the 4 orthogonal rays axisAngle + k*pi/2.
	rel := a - axisAngle
	k := math.Round(rel / (math.Pi * 0.5))
	snapped := axisAngle + k*(math.Pi*0.5)
	knee := hub.Add(vec.V2(math.Cos(snapped), math.Sin(snapped)).Scale(leadDist))

	if atStart {
		out := make([]vec.Vec2, 0, len(pts))
		out = append(out, hub, knee)
		for i := 1; i < len(pts); i++ {
			if pts[i].Dist(hub) > leadDist*1.15 {
				out = append(out, pts[i:]...)
				break
			}
		}
		if len(out) < 3 {
			return pts
		}
		return out
	}
	cut := len(pts) - 1
	for cut > 1 && pts[cut].Dist(hub) <= leadDist*1.15 {
		cut--
	}
	out := make([]vec.Vec2, 0, cut+3)
	out = append(out, pts[:cut+1]...)
	out = append(out, knee, hub)
	return out
}

// gmSimplifyRoadDry simplifies dry sections of a road polyline with Douglas-Peucker while preserving
// water crossing entry/exit points verbatim.
func gmSimplifyRoadDry(pts []vec.Vec2, gt *gmTerrain, eps float64) []vec.Vec2 {
	if len(pts) <= 3 {
		return pts
	}
	keep := make([]bool, len(pts))
	keep[0] = true
	keep[len(pts)-1] = true
	// Lock water-crossing points so bridges never drift off channels.
	for i := 1; i+1 < len(pts); i++ {
		if gt.sampleHeight1u(pts[i].X, pts[i].Y) < gt.WaterLevel+0.15 {
			keep[i] = true
			keep[i-1] = true
			keep[i+1] = true
		}
	}
	var dp func(a, b int)
	dp = func(a, b int) {
		if b <= a+1 {
			return
		}
		maxD := 0.0
		maxI := -1
		for i := a + 1; i < b; i++ {
			if keep[i] {
				dp(a, i)
				dp(i, b)
				return
			}
			d, _ := gmDistPointToSegT(pts[i], pts[a], pts[b])
			if d > maxD {
				maxD = d
				maxI = i
			}
		}
		if maxD > eps && maxI > a {
			keep[maxI] = true
			dp(a, maxI)
			dp(maxI, b)
		}
	}
	dp(0, len(pts)-1)
	out := make([]vec.Vec2, 0, len(pts))
	for i, k := range keep {
		if k {
			out = append(out, pts[i])
		}
	}
	return out
}

// gmFilletPolyline rounds sharp corners of a simplified highway polyline into smooth arcs of radius r.
func gmFilletPolyline(pts []vec.Vec2, radius float64, steps int) []vec.Vec2 {
	if len(pts) < 3 {
		return pts
	}
	out := make([]vec.Vec2, 0, len(pts)*2)
	out = append(out, pts[0])
	for i := 1; i+1 < len(pts); i++ {
		prev, cur, next := pts[i-1], pts[i], pts[i+1]
		v1 := prev.Sub(cur)
		v2 := next.Sub(cur)
		l1, l2 := v1.Len(), v2.Len()
		if l1 < 2.0 || l2 < 2.0 {
			out = append(out, cur)
			continue
		}
		trim := math.Min(radius, math.Min(l1, l2)*0.42)
		pA := cur.Add(v1.Scale(trim / l1))
		pB := cur.Add(v2.Scale(trim / l2))
		for s := 0; s <= steps; s++ {
			t := float64(s) / float64(steps)
			omt := 1.0 - t
			// Quadratic Bezier corner fillet
			pt := pA.Scale(omt * omt).Add(cur.Scale(2.0 * omt * t)).Add(pB.Scale(t * t))
			out = append(out, pt)
		}
	}
	out = append(out, pts[len(pts)-1])
	return out
}

func gmResamplePolyline(pts []vec.Vec2, step float64) []vec.Vec2 {
	if len(pts) < 2 {
		return pts
	}
	out := []vec.Vec2{pts[0]}
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		d := a.Dist(b)
		if d < 1e-4 {
			continue
		}
		n := maxInt(1, int(math.Ceil(d/step)))
		for k := 1; k <= n; k++ {
			out = append(out, a.Lerp(b, float64(k)/float64(n)))
		}
	}
	return out
}

func gmReversePoints(pts []vec.Vec2) []vec.Vec2 {
	out := make([]vec.Vec2, len(pts))
	for i := range pts {
		out[i] = pts[len(pts)-1-i]
	}
	return out
}

func gmDistPointToSegT(p, a, b vec.Vec2) (float64, float64) {
	ab := b.Sub(a)
	l2 := ab.LenSq()
	if l2 < 1e-8 {
		return p.Dist(a), 0
	}
	t := vec.Clamp(p.Sub(a).Dot(ab)/l2, 0, 1)
	proj := a.Add(ab.Scale(t))
	return p.Dist(proj), t
}

func gmCellMaxSlope1u(heights []float32, W, H, x, y, r int) float64 {
	x0 := clampInt(x-r, 1, W-2)
	x1 := clampInt(x+r, 1, W-2)
	y0 := clampInt(y-r, 1, H-2)
	y1 := clampInt(y+r, 1, H-2)
	maxS := 0.0
	for yy := y0; yy <= y1; yy++ {
		row := yy * W
		for xx := x0; xx <= x1; xx++ {
			gx := 0.5 * float64(heights[row+xx+1]-heights[row+xx-1])
			gy := 0.5 * float64(heights[row+W+xx]-heights[row-W+xx])
			if s := math.Hypot(gx, gy); s > maxS {
				maxS = s
			}
		}
	}
	return maxS
}

func gmInsideMap(p vec.Vec2, W, H int, margin float64) bool {
	return p.X >= margin && p.X <= float64(W)-margin && p.Y >= margin && p.Y <= float64(H)-margin
}

func gmNearLake2u(gt *gmTerrain, p vec.Vec2) bool {
	cx := clampInt(int(p.X)/2, 0, gt.SW-1)
	cy := clampInt(int(p.Y)/2, 0, gt.SH-1)
	for dy := -3; dy <= 3; dy++ {
		ny := clampInt(cy+dy, 0, gt.SH-1)
		for dx := -3; dx <= 3; dx++ {
			nx := clampInt(cx+dx, 0, gt.SW-1)
			if gt.LakeMask2u[ny*gt.SW+nx] > 0 {
				return true
			}
		}
	}
	return false
}

func (gt *gmTerrain) sampleHeight1u(wx, wy float64) float64 {
	x := clampInt(int(math.Round(wx)), 0, gt.W-1)
	y := clampInt(int(math.Round(wy)), 0, gt.H-1)
	return float64(gt.Heights[y*gt.W+x])
}
