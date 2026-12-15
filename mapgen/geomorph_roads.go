package mapgen

import (
	"math"
	"sort"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// gmRoadPath is one routed highway, gravel road, off-map arterial, or bypass track in "geomorph".
type gmRoadPath struct {
	Tier     int    // class Rank (1 = primary arterial .. N = lightest track)
	ClassID  string // gmRoadClass.ID ("highway", "gravel", ...)
	MaskCode uint8  // RoadMask2u value (1 = paved arterial, 2 = gravel/track)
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

	// 1. Build extensible N-class road registry & precomputed 4u economic A* environment.
	classes := gmDefaultRoadClasses()
	env := newGMRoadAStarEnv(gh, gt, classes, cfg)

	// 2. Plan & build through-battlefield regional highways + benefit-minus-cost settlement links
	//    + actual crossroads & annular roundabouts.
	rn.planAndBuildGeomorphRoadNetwork(gh, zl, gt, env, p, cfg, rng)

	// 3. Connect playable bifurcated river islands to nearest dry road/hub if not already linked.
	rn.connectPlayableIslands(gh, zl, gt, env, cfg)

	// 4. Apply exact WreckAmount bridge collapse calibration (0% at <=0.55 -> 100% at 1.0)
	//    and carve XL-passable shallow gravel bypass wading fords beside every pre-collapsed bridge!
	rn.applyWreckBridgeCollapseAndBypassFords(gt, p, rng)

	// 5. Grade dry road embankments, paint road surfaces (lowest rank first, arterial on top),
	//    paint annular roundabouts, and re-enforce bridge soffit earthwork.
	rn.gradeAndPaintRoads(gt, p, cfg)
	rn.paintRoundabouts(gt, p)
	for _, br := range rn.Bridges {
		gmApplyBridgeCorridorEarthwork(gt, br)
	}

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
// the same river OR brook branch twice within ~220u by keeping the direct dry chord when safe.
func gmEliminateDoubleBranchCrossings(pts []vec.Vec2, gt *gmTerrain, waterKind []uint8, cw, ch int) []vec.Vec2 {
	for iter := 0; iter < 4 && len(pts) >= 10; iter++ {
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
			isW := br != 0 && gt.sampleHeight1u(pt.X, pt.Y) < gt.WaterLevel-0.25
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
		shortened := false
		for i := 0; i+1 < len(spans); i++ {
			if spans[i].branch != spans[i+1].branch {
				continue
			}
			if spans[i+1].start-spans[i].end > 55 {
				continue
			}
			a := maxInt(0, spans[i].start-2)
			b := minInt(len(pts)-1, spans[i+1].end+2)
			if gmChordMostlyDry(pts[a], pts[b], gt) {
				out := make([]vec.Vec2, 0, len(pts))
				out = append(out, pts[:a+1]...)
				out = append(out, pts[b:]...)
				pts = out
				shortened = true
				break
			}
		}
		if !shortened {
			break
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

// gmSnapToNearbyBridge snaps any road crossing that enters the full 2D corridor of an existing
// bridge (checked against the entire bridge segment, not just its midpoint!) cleanly onto that
// bridge's dry approach leads and deck centerline.
func gmSnapToNearbyBridge(pts []vec.Vec2, bridges []mapfmt.BridgeSpec, snapPad float64) []vec.Vec2 {
	if len(bridges) == 0 || len(pts) < 4 {
		return pts
	}
	for _, br := range bridges {
		span := br.EndPos.Sub(br.StartPos)
		spanLen := span.Len()
		if spanLen < 4.0 {
			continue
		}
		dir := span.Scale(1.0 / spanLen)
		mid := br.StartPos.Lerp(br.EndPos, 0.5)
		hitR := br.Width*0.5 + snapPad
		clearR := br.Width*0.5 + snapPad + 10.0

		bestI := -1
		bestD := hitR
		for i, pt := range pts {
			d, _ := gmDistPointToSegT(pt, br.StartPos, br.EndPos)
			if d < bestD {
				bestD = d
				bestI = i
			}
		}
		if bestI < 0 {
			continue
		}
		// Walk outward from bestI until cleanly outside the bridge's extended envelope.
		i0 := bestI
		for i0 > 0 {
			d, _ := gmDistPointToSegT(pts[i0], br.StartPos, br.EndPos)
			if d >= clearR {
				break
			}
			i0--
		}
		i1 := bestI
		for i1 < len(pts)-1 {
			d, _ := gmDistPointToSegT(pts[i1], br.StartPos, br.EndPos)
			if d >= clearR {
				break
			}
			i1++
		}
		// Only snap through the bridge if the road actually crosses from one end side to the other.
		s0 := pts[i0].Sub(mid).Dot(dir)
		s1 := pts[i1].Sub(mid).Dot(dir)
		if s0*s1 > 0 && math.Abs(s0) > spanLen*0.35 && math.Abs(s1) > spanLen*0.35 {
			continue
		}
		pA, pB := br.StartPos, br.EndPos
		leadDir := dir
		if pts[i0].DistSq(pB) < pts[i0].DistSq(pA) {
			pA, pB = pB, pA
			leadDir = dir.Neg()
		}
		leadA := pA.Sub(leadDir.Scale(10.0))
		leadB := pB.Add(leadDir.Scale(10.0))
		out := make([]vec.Vec2, 0, len(pts)+4)
		out = append(out, pts[:i0+1]...)
		out = append(out, leadA, pA, pB, leadB)
		out = append(out, pts[i1:]...)
		pts = out
	}
	return pts
}

// gmBridgeOBBsOverlap performs an exact 2D Separating Axis Theorem (SAT) overlap test between
// a candidate bridge rectangle (aStart..aEnd, half-width aHalfW) and an existing BridgeSpec,
// inflated by pad on all sides so two bridges never physically intersect or collide.
func gmBridgeOBBsOverlap(aStart, aEnd vec.Vec2, aHalfW float64, b mapfmt.BridgeSpec, pad float64) bool {
	aSpan := aEnd.Sub(aStart)
	aLen := aSpan.Len()
	bSpan := b.EndPos.Sub(b.StartPos)
	bLen := bSpan.Len()
	if aLen < 1.0 || bLen < 1.0 {
		return false
	}
	aDir := aSpan.Scale(1.0 / aLen)
	aPerp := vec.V2(-aDir.Y, aDir.X)
	bDir := bSpan.Scale(1.0 / bLen)
	bPerp := vec.V2(-bDir.Y, bDir.X)

	aCenter := aStart.Lerp(aEnd, 0.5)
	bCenter := b.StartPos.Lerp(b.EndPos, 0.5)
	aHL := aLen*0.5 + pad
	aHW := aHalfW + pad
	bHL := bLen*0.5 + pad
	bHW := b.Width*0.5 + pad

	delta := bCenter.Sub(aCenter)
	axes := [4]vec.Vec2{aDir, aPerp, bDir, bPerp}
	for _, ax := range axes {
		projA := math.Abs(ax.Dot(aDir))*aHL + math.Abs(ax.Dot(aPerp))*aHW
		projB := math.Abs(ax.Dot(bDir))*bHL + math.Abs(ax.Dot(bPerp))*bHW
		if math.Abs(delta.Dot(ax)) > projA+projB {
			return false
		}
	}
	return true
}

// extractBridgesAndFordsForPath scans a resampled road polyline for wet channel crossings and emits
// class-consistent crossing structures (rc.FordMaxDepth decides splash ford vs 3D BridgeSpec —
// zero arbitrary span-length downgrade cliffs!), keeping bridges strictly interior to the corridor
// and pairwise 2D-OBB disjoint with all existing bridges.
func (rn *gmRoadNetwork) extractBridgesAndFordsForPath(pts []vec.Vec2, rc gmRoadClass, gh *geomorphHydro, gt *gmTerrain, cfg RefineConfig) []vec.Vec2 {
	if len(pts) < 4 {
		return pts
	}
	wl := gt.WaterLevel
	isWet := make([]bool, len(pts))
	depthAt := make([]float64, len(pts))
	for i, pt := range pts {
		d := wl - gt.sampleHeight1u(pt.X, pt.Y)
		// Also probe half-step toward neighbors so narrow 6u brooks never slip between 4u samples!
		if i+1 < len(pts) {
			mp := pt.Lerp(pts[i+1], 0.5)
			if dm := wl - gt.sampleHeight1u(mp.X, mp.Y); dm > d {
				d = dm
			}
		}
		depthAt[i] = d
		if d > 0.34 {
			isWet[i] = true
		}
	}

	// Merge narrow mid-river sandbars/eyots (< 28u = <= 7 samples at 4u) between consecutive wet
	// spans on the same road so one continuous viaduct spans cleanly bank-to-bank over tiny shoals!
	for i := 0; i < len(isWet); i++ {
		if !isWet[i] {
			continue
		}
		j := i + 1
		for j < len(isWet) && !isWet[j] {
			j++
		}
		if j < len(isWet) && j-i <= 8 {
			for k := i + 1; k < j; k++ {
				isWet[k] = true
			}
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

	style := rc.BridgeStyle
	width := rc.BridgeWidth
	hp := rc.BridgeHP
	halfW := width * 0.5

	livePerp := func(ai, bi, i0, i1 int) vec.Vec2 {
		d := pts[bi].Sub(pts[ai])
		if d.LenSq() < 1e-4 {
			d = pts[minInt(len(pts)-1, i1+2)].Sub(pts[maxInt(0, i0-2)])
		}
		if d.LenSq() < 1e-4 {
			return vec.V2(0, 1)
		}
		d = d.Norm()
		return vec.V2(-d.Y, d.X)
	}

	// Pre-resolve splash fords vs bridge spans, backing each bridge abutment onto firm dry ground
	// (>= wl + 0.40) and fusing any consecutive bridge spans whose dry abutments overlap or leave
	// < 24u (6 samples) of firm road between them into ONE continuous viaduct!
	type bridgeSpan struct {
		i0, i1     int
		aIdx, bIdx int
	}
	var bSpans []bridgeSpan
	for _, sp := range spans {
		// Measure peak water depth along this crossing.
		maxDepth := 0.0
		for k := sp.i0; k <= sp.i1; k++ {
			if depthAt[k] > maxDepth {
				maxDepth = depthAt[k]
			}
		}

		// Class-consistent crossing rule: if channel depth <= rc.FordMaxDepth, grade a smooth splash ford!
		if rc.FordMaxDepth > 0 && maxDepth <= rc.FordMaxDepth {
			mid := pts[(sp.i0+sp.i1)/2]
			dir := pts[minInt(len(pts)-1, sp.i1+1)].Sub(pts[maxInt(0, sp.i0-1)])
			if dir.LenSq() < 1e-4 {
				dir = vec.V2(1, 0)
			} else {
				dir = dir.Norm()
			}
			gt.carveSplashFord(mid, dir, math.Max(12.0, pts[sp.i0].Dist(pts[sp.i1])*0.5+6.0), rc.HalfWidth+2.0, 0.42)
			continue
		}

		// Hard physical crossing precondition: a bridge must span FROM dry land TO dry land,
		// never starting or ending in open water!
		if sp.i0 == 0 || sp.i1 >= len(pts)-1 {
			continue
		}

		aIdx := sp.i0
		bIdx := sp.i1
		minA := minInt(sp.i0, 1)
		maxB := maxInt(sp.i1, len(pts)-2)
		for steps := 0; aIdx > minA && (steps < 2 || gmCrossSectionMinElev(gt, pts[aIdx], livePerp(aIdx, bIdx, sp.i0, sp.i1), halfW+0.5) < wl+0.40); steps++ {
			aIdx--
			if steps >= 18 {
				break
			}
		}
		for steps := 0; bIdx < maxB && (steps < 2 || gmCrossSectionMinElev(gt, pts[bIdx], livePerp(aIdx, bIdx, sp.i0, sp.i1), halfW+0.5) < wl+0.40); steps++ {
			bIdx++
			if steps >= 18 {
				break
			}
		}

		if len(bSpans) > 0 && aIdx <= bSpans[len(bSpans)-1].bIdx+6 {
			// Adjacent crossings without enough dry embankment between abutments fuse into one viaduct.
			prev := &bSpans[len(bSpans)-1]
			prev.i1 = sp.i1
			if bIdx > prev.bIdx {
				prev.bIdx = bIdx
			}
		} else {
			bSpans = append(bSpans, bridgeSpan{i0: sp.i0, i1: sp.i1, aIdx: aIdx, bIdx: bIdx})
		}
	}
	if len(bSpans) == 0 {
		return pts
	}

	priorBridgeCount := len(rn.Bridges)
	out := make([]vec.Vec2, 0, len(pts))
	cursor := 0
	lastBridgeOutStart := -1
	for _, bsp := range bSpans {
		aIdx := maxInt(bsp.aIdx, minInt(bsp.i0, cursor+1))
		bIdx := bsp.bIdx

		startPos := pts[aIdx]
		endPos := pts[bIdx]
		// If an oblique bank still leaves an abutment corner in water, march that abutment cleanly
		// along the chord onto dry ground (never past the map interior margin or road endpoints).
		if ch := endPos.Sub(startPos); ch.LenSq() > 1.0 {
			cDir := ch.Norm()
			cPerp := vec.V2(-cDir.Y, cDir.X)
			for ext := 0; ext < 10 && gmCrossSectionMinElev(gt, startPos, cPerp, halfW+0.5) < wl+0.35; ext++ {
				cand := startPos.Sub(cDir.Scale(2.0))
				if !gmInsideMap(cand, gt.W, gt.H, 10.0) || cand.Dist(pts[0]) < 8.0 {
					break
				}
				startPos = cand
			}
			for ext := 0; ext < 10 && gmCrossSectionMinElev(gt, endPos, cPerp, halfW+0.5) < wl+0.35; ext++ {
				cand := endPos.Add(cDir.Scale(2.0))
				if !gmInsideMap(cand, gt.W, gt.H, 10.0) || cand.Dist(pts[len(pts)-1]) < 8.0 {
					break
				}
				endPos = cand
			}
		}
		spanLen := startPos.Dist(endPos)
		// Sample across the ENTIRE bridge chord (not just exact midpoint u=0.5!) so asymmetric
		// river crossings never get falsely skipped when the channel lies off-center.
		maxSpanDepth := 0.0
		nProbe := maxInt(6, int(math.Ceil(spanLen/2.0)))
		for pk := 0; pk <= nProbe; pk++ {
			pp := startPos.Lerp(endPos, float64(pk)/float64(nProbe))
			if dp := wl - gt.sampleHeight1u(pp.X, pp.Y); dp > maxSpanDepth {
				maxSpanDepth = dp
			}
		}
		if spanLen < 10.0 || maxSpanDepth <= 0.28 {
			continue
		}
		// Hard physical dry-bank invariant: BOTH bridge abutments must actually reach pre-existing dry
		// land (never emit a dead-end pier terminating in deep lake/river water!).
		cDirCheck := endPos.Sub(startPos).Scale(1.0 / spanLen)
		cPerpCheck := vec.V2(-cDirCheck.Y, cDirCheck.X)
		startDry := gt.sampleHeight1u(startPos.X, startPos.Y) >= wl+0.05 &&
			gmCrossSectionMinElev(gt, startPos, cPerpCheck, halfW*0.75) >= wl-0.55
		endDry := gt.sampleHeight1u(endPos.X, endPos.Y) >= wl+0.05 &&
			gmCrossSectionMinElev(gt, endPos, cPerpCheck, halfW*0.75) >= wl-0.55
		if !startDry || !endDry {
			continue
		}
		backA := startPos.Sub(cDirCheck.Scale(10.0))
		backB := endPos.Add(cDirCheck.Scale(10.0))
		if gmInsideMap(backA, gt.W, gt.H, 6.0) && gt.sampleHeight1u(backA.X, backA.Y) < wl-0.25 {
			continue
		}
		if gmInsideMap(backB, gt.W, gt.H, 6.0) && gt.sampleHeight1u(backB.X, backB.Y) < wl-0.25 {
			continue
		}

		// Hard 2D OBB non-overlap invariant across ALL bridges (earlier roads AND earlier spans on
		// this same polyline!).
		overlapIdx := -1
		for ei := 0; ei < len(rn.Bridges); ei++ {
			if gmBridgeOBBsOverlap(startPos, endPos, halfW, rn.Bridges[ei], 3.0) {
				overlapIdx = ei
				break
			}
		}
		if overlapIdx >= 0 && overlapIdx < priorBridgeCount {
			ex := rn.Bridges[overlapIdx]
			pA, pB := ex.StartPos, ex.EndPos
			if startPos.DistSq(pB) < startPos.DistSq(pA) {
				pA, pB = pB, pA
			}
			if aIdx >= cursor {
				out = append(out, pts[cursor:aIdx+1]...)
			}
			exLen := pA.Dist(pB)
			nSub := maxInt(2, int(math.Ceil(exLen/4.0)))
			for k := 0; k <= nSub; k++ {
				out = append(out, pA.Lerp(pB, float64(k)/float64(nSub)))
			}
			cursor = bIdx + 1
			lastBridgeOutStart = -1
			continue
		}
		if overlapIdx >= priorBridgeCount && overlapIdx == len(rn.Bridges)-1 && lastBridgeOutStart >= 0 {
			// Same-road overlap (e.g. sharp bend or chord extension): fuse into one continuous viaduct.
			mergedStart := rn.Bridges[overlapIdx].StartPos
			mergedLen := mergedStart.Dist(endPos)
			if mergedLen >= 10.0 {
				// Ensure merged bridge doesn't collide with any earlier bridge.
				collidesOther := false
				for ei := 0; ei < overlapIdx; ei++ {
					if gmBridgeOBBsOverlap(mergedStart, endPos, halfW, rn.Bridges[ei], 3.0) {
						collidesOther = true
						break
					}
				}
				if !collidesOther {
					br := buildGeomorphBridgeSpec(rn.Bridges[overlapIdx].ID, style, width, hp, mergedStart, endPos, gt)
					rn.Bridges[overlapIdx] = br
					gmApplyBridgeCorridorEarthwork(gt, br)
					out = out[:lastBridgeOutStart]
					nSub := maxInt(2, int(math.Ceil(mergedLen/4.0)))
					for k := 1; k <= nSub; k++ {
						out = append(out, mergedStart.Lerp(endPos, float64(k)/float64(nSub)))
					}
					cursor = bIdx + 1
					continue
				}
			}
			// Fallback if fusion collides with a third bridge: skip emitting an overlapping duplicate.
			continue
		}
		if overlapIdx >= priorBridgeCount {
			continue
		}

		// Build 3D segmented BridgeSpec (straight chord, cambered deck above full-width bank heights).
		br := buildGeomorphBridgeSpec(len(rn.Bridges)+1, style, width, hp, startPos, endPos, gt)
		rn.Bridges = append(rn.Bridges, br)

		// Unified 2D bridge-local earthwork: clears terrain under deck soffit & grades full-width abutment aprons!
		gmApplyBridgeCorridorEarthwork(gt, br)

		// Replace curved water span in road polyline with straight chord matching bridge deck.
		if aIdx >= cursor {
			out = append(out, pts[cursor:aIdx+1]...)
		}
		lastBridgeOutStart = len(out)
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

func gmCrossSectionMinElev(gt *gmTerrain, center, perp vec.Vec2, halfW float64) float64 {
	minH := math.Inf(1)
	for _, f := range [5]float64{-1.0, -0.5, 0.0, 0.5, 1.0} {
		p := center.Add(perp.Scale(f * halfW))
		if h := gt.sampleHeight1u(p.X, p.Y); h < minH {
			minH = h
		}
	}
	return minH
}

func gmCrossSectionElevStats(gt *gmTerrain, center, perp vec.Vec2, halfW float64) (meanH, maxH float64) {
	maxH = math.Inf(-1)
	sum := 0.0
	for _, f := range [5]float64{-1.0, -0.5, 0.0, 0.5, 1.0} {
		p := center.Add(perp.Scale(f * halfW))
		h := gt.sampleHeight1u(p.X, p.Y)
		sum += h
		if h > maxH {
			maxH = h
		}
	}
	return sum / 5.0, maxH
}

func buildGeomorphBridgeSpec(id int, style string, width, hp float64, startPos, endPos vec.Vec2, gt *gmTerrain) mapfmt.BridgeSpec {
	wl := gt.WaterLevel
	span := endPos.Sub(startPos)
	spanLen := span.Len()
	angle := math.Atan2(span.Y, span.X)
	dir := span.Scale(1.0 / math.Max(1e-6, spanLen))
	perp := vec.V2(-dir.Y, dir.X)
	halfW := width * 0.5

	// Sample full-width cross-section heights so sloped banks never sit higher than the deck abutment.
	meanS, maxS := gmCrossSectionElevStats(gt, startPos, perp, halfW)
	meanE, maxE := gmCrossSectionElevStats(gt, endPos, perp, halfW)
	zStart := math.Max(vec.Lerp(meanS, maxS, 0.65)+0.08, wl+0.90)
	zEnd := math.Max(vec.Lerp(meanE, maxE, 0.65)+0.08, wl+0.90)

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

// gmApplyBridgeCorridorEarthwork enforces the unified 2D bridge-terrain contract in bridge-local
// (along, across) coordinates:
//  1. Under the bridge span (0 < along < L): excavates any bank earth poking above the deck soffit
//     (deckZ - 0.68) across the full bridge width so terrain never clips diagonally through the deck.
//  2. Behind both abutments (along <= 0, along >= L): grades a flush full-width dry embankment prism
//     matching DeckZStart/DeckZEnd - 0.04 and blends smoothly over 20u into surrounding ground.
func gmApplyBridgeCorridorEarthwork(gt *gmTerrain, br mapfmt.BridgeSpec) {
	span := br.EndPos.Sub(br.StartPos)
	spanLen := span.Len()
	if spanLen < 4.0 {
		return
	}
	dir := span.Scale(1.0 / spanLen)
	perp := vec.V2(-dir.Y, dir.X)
	halfW := br.Width * 0.5

	deckAt := func(u float64) float64 {
		u = vec.Clamp(u, 0, 1)
		base := br.DeckZStart*(1.0-u) + br.DeckZEnd*u
		arch := 4.0 * u * (1.0 - u) * math.Max(0, br.CrownZ-0.5*(br.DeckZStart+br.DeckZEnd))
		return base + arch
	}

	// Pass 1: Grade smooth full-width dry approach embankments behind both abutments first
	// so any Laplacian smoothing spillover toward the span is cleanly trimmed by Pass 2 below.
	gmGradeBridgeApproach(gt, br.StartPos, dir.Neg(), br.DeckZStart-0.05, halfW+2.0, 20.0)
	gmGradeBridgeApproach(gt, br.EndPos, dir, br.DeckZEnd-0.05, halfW+2.0, 20.0)

	// Pass 2: Clear any bank earth protruding above deck soffit underneath the span [0..spanLen]
	// while keeping the exact abutment lips (edgeDist <= 1.5u) firmly above water!
	padSpan := halfW + 4.5
	wl := gt.WaterLevel
	minX := clampInt(int(math.Floor(math.Min(br.StartPos.X, br.EndPos.X)-padSpan)), 1, gt.W-2)
	maxX := clampInt(int(math.Ceil(math.Max(br.StartPos.X, br.EndPos.X)+padSpan)), 1, gt.W-2)
	minY := clampInt(int(math.Floor(math.Min(br.StartPos.Y, br.EndPos.Y)-padSpan)), 1, gt.H-2)
	maxY := clampInt(int(math.Ceil(math.Max(br.StartPos.Y, br.EndPos.Y)+padSpan)), 1, gt.H-2)

	for y := minY; y <= maxY; y++ {
		row := y * gt.W
		for x := minX; x <= maxX; x++ {
			rel := vec.V2(float64(x)-br.StartPos.X, float64(y)-br.StartPos.Y)
			along := rel.Dot(dir)
			if along < 0.0 || along > spanLen {
				continue
			}
			lat := math.Abs(rel.Dot(perp))
			if lat > padSpan {
				continue
			}
			u := along / spanLen
			dz := deckAt(u)
			edgeDist := math.Min(along, spanLen-along)
			clearance := vec.Lerp(0.08, 0.68, vec.Smoothstep(0.0, 3.5, edgeDist))
			ceiling := dz - clearance
			if edgeDist <= 1.5 {
				ceiling = math.Max(ceiling, wl+0.15)
			}
			cur := float64(gt.Heights[row+x])
			if cur > ceiling {
				wLat := 1.0 - vec.Smoothstep(halfW+0.8, padSpan, lat)
				gt.Heights[row+x] = float32(vec.Lerp(cur, ceiling, wLat))
			}
		}
	}
}

// gmGradeBridgeApproach grades a smooth, XL-passable dry bank embankment behind an abutment,
// constructing a solid full-width dry abutment pad right behind the deck face so oblique bank
// corners never expose a water gap, while never filling open river channels outside the pier.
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
			if along < -1.0 || along > length {
				continue
			}
			lat := math.Abs(rel.Dot(perp))
			if lat > padW {
				continue
			}
			cur := float64(gt.Heights[row+x])
			// Inside the immediate full-width abutment pier pad (along in [-1, 6.5], |lat| <= halfW),
			// gently raise ONLY shallow shoreline/waterline pixels (cur >= wl - 0.65) into a solid dry
			// abutment pad — NEVER fabricate a floating green island out of deep lake/river water!
			inPierPad := along >= -1.0 && along <= 6.5 && lat <= halfW && cur >= wl-0.65
			if !inPierPad && cur < wl+0.05 {
				continue
			}
			wAlong := 1.0 - vec.Smoothstep(4.0, length, math.Max(0, along))
			wLat := 1.0 - vec.Smoothstep(halfW-0.5, padW, lat)
			w := wAlong * wLat
			if inPierPad {
				pierZ := math.Max(wl+0.32, targetZ)
				pierW := 1.0 - vec.Smoothstep(3.5, 6.5, math.Max(0, along))
				wEff := math.Max(w*0.88, pierW*(1.0-vec.Smoothstep(halfW-1.5, halfW, lat)))
				if wEff > 0.01 {
					gt.Heights[row+x] = float32(vec.Lerp(cur, pierZ, wEff))
				}
			} else if w > 0.01 {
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
// via the lightest registered road class (gravel country bridge or splash ford).
func (rn *gmRoadNetwork) connectPlayableIslands(gh *geomorphHydro, zl *gmZoneLayout, gt *gmTerrain, env *gmRoadAStarEnv, cfg RefineConfig) {
	gravelCI := len(env.classes) - 1
	rc := env.classes[gravelCI]
	for _, isl := range gh.Islands {
		if !isl.Playable {
			continue
		}
		icx := clampInt(int(isl.Center.X)/2, 0, gt.SW-1)
		icy := clampInt(int(isl.Center.Y)/2, 0, gt.SH-1)
		if gt.Surfaces[icy*gt.SW+icx] == SurfWater || gt.sampleHeight1u(isl.Center.X, isl.Center.Y) < gt.WaterLevel+0.35 {
			continue
		}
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
		pts, _, ok := env.route(zl.Zones[bestZ].HubPos, isl.Center, gravelCI)
		if !ok || len(pts) < 2 {
			continue
		}
		pts = gmEliminateDoubleBranchCrossings(pts, gt, env.waterKind, env.cw, env.ch)
		pts = gmSnapToNearbyBridge(pts, rn.Bridges, 28.0)
		pts = gmResamplePolyline(gmFilletPolyline(gmSimplifyRoadDry(pts, gt, rc.SimplifyEps), rc.FilletRadius, rc.FilletSteps), 4.0)
		prevBridgeCnt := len(rn.Bridges)
		pts = rn.extractBridgesAndFordsForPath(pts, rc, gh, gt, cfg)
		for bi := prevBridgeCnt; bi < len(rn.Bridges); bi++ {
			env.markBridge(rn.Bridges[bi], gt)
		}
		env.markRoad(pts, uint8(rc.Rank))
		rn.Roads = append(rn.Roads, gmRoadPath{
			Tier:     rc.Rank,
			ClassID:  rc.ID,
			MaskCode: rc.MaskCode,
			Points:   pts,
			HalfW:    rc.HalfWidth,
			Surface:  rc.Surface,
			FromZone: bestZ,
			ToZone:   -1,
			IsSpur:   true,
		})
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
			Tier:     2,
			ClassID:  "gravel",
			MaskCode: 2,
			Points:   gmResamplePolyline(gmFilletPolyline(detourPts, 9.0, 3), 4.0),
			HalfW:    6.0,
			Surface:  SurfGravelRoad,
			FromZone: -1,
			ToZone:   -1,
			IsSpur:   true,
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

	// Pass 2: Paint road surfaces onto gt.Surfaces (lowest-priority rank first, Rank 1 arterial on top).
	paintOrder := make([]int, len(rn.Roads))
	for i := range paintOrder {
		paintOrder[i] = i
	}
	sort.SliceStable(paintOrder, func(i, j int) bool {
		return rn.Roads[paintOrder[i]].Tier > rn.Roads[paintOrder[j]].Tier
	})
	for _, ri := range paintOrder {
		rp := rn.Roads[ri]
		if len(rp.Points) < 2 {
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
						if rp.Tier == 1 || gt.Surfaces[idx] != SurfRoad {
							gt.Surfaces[idx] = rp.Surface
						}
						maskCode := rp.MaskCode
						if maskCode == 0 {
							if rp.Tier == 1 {
								maskCode = 1
							} else {
								maskCode = 2
							}
						}
						if maskCode == 1 {
							rn.RoadMask2u[idx] = 1
						} else if rn.RoadMask2u[idx] == 0 {
							rn.RoadMask2u[idx] = maskCode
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
		gmFlattenTerracePad(gt.Heights, gt.W, gt.H, rb.Center, rb.OuterR+3.0, rb.OuterR+14.0, gt.WaterLevel+0.45, gt.WaterLevel)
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
			if gt.Surfaces[sy*gt.SW+sx] == SurfWater || gt.sampleHeight1u(px, py) < gt.WaterLevel+0.22 {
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
