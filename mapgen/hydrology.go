package mapgen

import (
	"container/heap"
	"math"

	"github.com/whisk/project-aa/vec"
)

type foothillApron struct {
	A, B       vec.Vec2
	HalfWidth  float64
	Lift       float64
	SaddleFrac float64 // normalized [0.38..0.62] saddle pass position between A and B
}

type macroReliefParams struct {
	SeedPlain int64
	SeedWarp  int64
	SeedHill  int64
	TiltDir   vec.Vec2 // unit vector pointing DOWNHILL (upland -> lowland outlet)
	TiltAmp   float64  // subtle regional watershed tilt (~1.6..2.6u)
}

type eyotSpec struct {
	Center vec.Vec2
	Dir    vec.Vec2 // river tangent
	Length float64  // half-length along channel (~13..20u)
	Width  float64  // half-width across channel (~3.4..5.2u)
	Height float64  // height above WaterLevel (~0.9..1.45u)
}

type oxbowSpec struct {
	Center  vec.Vec2
	Dir     vec.Vec2 // points from bend apex toward outer/inner slough arc
	Perp    vec.Vec2
	Radius  float64
	HalfW   float64
	Depth   float64
}

type confluenceSpec struct {
	Pos       vec.Vec2 // junction on parent river centerline
	DownDir   vec.Vec2 // parent river downstream unit tangent
	TribDir   vec.Vec2 // tributary downstream unit tangent (pointing INTO the junction)
	MainHalfW float64  // parent river half-width at junction
	TribHalfW float64  // tributary half-width before mouth flare
	MainDepth float64  // parent river depth
	IsCreek   bool     // true for creek -> river confluence
}

// buildFoothillAprons links nearby mountain massifs with broad rolling piedmont aprons
// and distinct passable saddles so ridges feel rooted in one continuous highland system.
func buildFoothillAprons(ridges []ridgeSpec, rng *splitMixRNG) []foothillApron {
	if len(ridges) < 2 {
		return nil
	}
	type pair struct {
		i, j int
		a, b vec.Vec2
		d    float64
	}
	var pairs []pair
	for i := 0; i < len(ridges); i++ {
		if len(ridges[i].Points) == 0 {
			continue
		}
		pi := ridges[i].Points[len(ridges[i].Points)/2]
		for j := i + 1; j < len(ridges); j++ {
			if len(ridges[j].Points) == 0 {
				continue
			}
			pj := ridges[j].Points[len(ridges[j].Points)/2]
			d := pi.Dist(pj)
			if d >= 110.0 && d <= 360.0 {
				pairs = append(pairs, pair{i: i, j: j, a: pi, b: pj, d: d})
			}
		}
	}
	// Sort closest pairs first and link up to 3 pairs.
	for i := 0; i < len(pairs); i++ {
		for j := i + 1; j < len(pairs); j++ {
			if pairs[j].d < pairs[i].d {
				pairs[i], pairs[j] = pairs[j], pairs[i]
			}
		}
	}
	maxLinks := minInt(3, len(pairs))
	aprons := make([]foothillApron, 0, maxLinks)
	for k := 0; k < maxLinks; k++ {
		pr := pairs[k]
		avgW := 0.5 * (ridges[pr.i].HalfWidth + ridges[pr.j].HalfWidth)
		aprons = append(aprons, foothillApron{
			A:          pr.a,
			B:          pr.b,
			HalfWidth:  vec.Clamp(avgW*1.15, 58.0, 105.0),
			Lift:       rng.Range(2.4, 4.4),
			SaddleFrac: rng.Range(0.38, 0.62),
		})
	}
	return aprons
}

// evalCoarseMacroHeight builds a fast 16u coarse relief grid sharing the exact macro noise seeds,
// basin tilt, mountain massifs, and foothill aprons used by full 1u terrain synthesis.
func evalCoarseMacroHeight(sk macroSkeleton, p GenerateParams, step int) ([]float64, int, int, float64) {
	W, H := p.Width, p.Height
	cw := (W + step - 1) / step
	ch := (H + step - 1) / step
	grid := make([]float64, cw*ch)

	const baseH = 4.6
	plainFreq := 1.0 / vec.Lerp(150.0, 360.0, p.FeatureScale)
	warpAmp := vec.Lerp(18.0, 48.0, p.FeatureScale)
	plainAmp := 1.15 + 2.1*p.MountainAmount*(0.35+0.65*p.MountainHeight)
	invSpan := 1.0 / math.Max(1.0, math.Hypot(float64(W), float64(H))*0.5)
	midX, midY := float64(W)*0.5, float64(H)*0.5

	for gy := 0; gy < ch; gy++ {
		fy := float64(gy*step) + float64(step)*0.5
		row := gy * cw
		for gx := 0; gx < cw; gx++ {
			fx := float64(gx*step) + float64(step)*0.5
			wx := fx + warpAmp*FBM2D(fx*plainFreq*0.7, fy*plainFreq*0.7, sk.Relief.SeedWarp, 2)
			wy := fy + warpAmp*FBM2D(fx*plainFreq*0.7+19.3, fy*plainFreq*0.7-11.7, sk.Relief.SeedWarp+71, 2)
			hVal := baseH + FBM2D(wx*plainFreq, wy*plainFreq, sk.Relief.SeedPlain, 2)*plainAmp

			// Subtle global watershed tilt: upland (negative dot with TiltDir) slightly higher,
			// lowland outlet (positive dot with TiltDir) slightly lower.
			proj := ((fx-midX)*sk.Relief.TiltDir.X + (fy-midY)*sk.Relief.TiltDir.Y) * invSpan
			hVal -= proj * sk.Relief.TiltAmp

			// Add smooth massif height proxy so watershed rivers steer cleanly around mountains.
			maxLift := 0.0
			pt := vec.V2(fx, fy)
			for _, rg := range sk.Ridges {
				d, _, _ := distPointToPolyline(pt, rg.Points)
				if d < rg.HalfWidth*1.15 {
					u := 1.0 - d/(rg.HalfWidth*1.15)
					lift := rg.PeakHeight * u * u
					if lift > maxLift {
						maxLift = lift
					}
				}
			}
			for _, ap := range sk.Aprons {
				d, t := distPointToSeg(pt, ap.A, ap.B)
				if d < ap.HalfWidth {
					u := 1.0 - d/ap.HalfWidth
					saddleDip := 1.0 - 0.58*math.Exp(-math.Pow((t-ap.SaddleFrac)/0.22, 2))
					lift := ap.Lift * vec.Smoothstep(0, 1, u) * saddleDip
					if lift > maxLift {
						maxLift = lift
					}
				}
			}
			grid[row+gx] = hVal + maxLift
		}
	}
	return grid, cw, ch, baseH
}

func sampleCoarseH(grid []float64, cw, ch, step int, pt vec.Vec2) float64 {
	gx := clampInt(int(pt.X)/step, 0, cw-1)
	gy := clampInt(int(pt.Y)/step, 0, ch-1)
	return grid[gy*cw+gx]
}

type valleyNode struct {
	idx int
	f   float64
}

type valleyHeap []valleyNode

func (h valleyHeap) Len() int           { return len(h) }
func (h valleyHeap) Less(i, j int) bool { return h[i].f < h[j].f }
func (h valleyHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *valleyHeap) Push(x any)        { *h = append(*h, x.(valleyNode)) }
func (h *valleyHeap) Pop() any {
	old := *h
	n := len(old)
	v := old[n-1]
	*h = old[:n-1]
	return v
}

// routeValleyPath runs fast 8-neighbor valley-seeking A* on the 16u coarse elevation grid,
// steering rivers and brooks naturally through lowland valleys around mountain massifs.
func routeValleyPath(
	coarseH []float64,
	cw, ch, step int,
	start, goal vec.Vec2,
	baseH float64,
	noiseSeed int64,
	extraPenalty func(wx, wy float64) float64,
) []vec.Vec2 {
	sx := clampInt(int(start.X)/step, 0, cw-1)
	sy := clampInt(int(start.Y)/step, 0, ch-1)
	gx := clampInt(int(goal.X)/step, 0, cw-1)
	gy := clampInt(int(goal.Y)/step, 0, ch-1)
	sIdx := sy*cw + sx
	gIdx := gy*cw + gx
	if sIdx == gIdx {
		return []vec.Vec2{start, goal}
	}

	n := cw * ch
	gScore := make([]float64, n)
	parent := make([]int, n)
	closed := make([]bool, n)
	for i := 0; i < n; i++ {
		gScore[i] = 1e18
		parent[i] = -1
	}
	gScore[sIdx] = 0

	// Precompute cell traversal cost: low in valleys, prohibitive over mountain cores,
	// with gentle FBM variation so floodplain paths meander organically instead of straight lines.
	cellCost := make([]float64, n)
	for y := 0; y < ch; y++ {
		wy := float64(y*step) + float64(step)*0.5
		row := y * cw
		for x := 0; x < cw; x++ {
			wx := float64(x*step) + float64(step)*0.5
			hv := coarseH[row+x]
			c := 1.0 + 0.55*(0.5+0.5*FBM2D(wx*0.009, wy*0.009, noiseSeed, 2))
			if hv > baseH+0.6 {
				dh := hv - (baseH + 0.6)
				c += dh*0.65 + dh*dh*0.42
			}
			if extraPenalty != nil {
				c += extraPenalty(wx, wy)
			}
			cellCost[row+x] = c
		}
	}

	pq := &valleyHeap{{idx: sIdx, f: math.Hypot(float64(gx-sx), float64(gy-sy))}}
	heap.Init(pq)

	dirs := [8][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}, {1, 1}, {-1, 1}, {1, -1}, {-1, -1}}
	dirLen := [8]float64{1, 1, 1, 1, 1.41421356, 1.41421356, 1.41421356, 1.41421356}

	found := false
	for pq.Len() > 0 {
		cur := heap.Pop(pq).(valleyNode)
		if closed[cur.idx] {
			continue
		}
		if cur.idx == gIdx {
			found = true
			break
		}
		closed[cur.idx] = true
		cx, cy := cur.idx%cw, cur.idx/cw
		curG := gScore[cur.idx]
		for di, d := range dirs {
			nx, ny := cx+d[0], cy+d[1]
			if nx < 0 || nx >= cw || ny < 0 || ny >= ch {
				continue
			}
			nIdx := ny*cw + nx
			if closed[nIdx] {
				continue
			}
			ng := curG + dirLen[di]*cellCost[nIdx]
			if ng < gScore[nIdx] {
				gScore[nIdx] = ng
				parent[nIdx] = cur.idx
				h := math.Hypot(float64(gx-nx), float64(gy-ny)) * 0.92
				heap.Push(pq, valleyNode{idx: nIdx, f: ng + h})
			}
		}
	}
	if !found {
		return []vec.Vec2{start, goal}
	}

	var rev []vec.Vec2
	for cur := gIdx; cur >= 0; cur = parent[cur] {
		x, y := cur%cw, cur/cw
		rev = append(rev, vec.V2(float64(x*step)+float64(step)*0.5, float64(y*step)+float64(step)*0.5))
		if cur == sIdx {
			break
		}
	}
	out := make([]vec.Vec2, len(rev))
	for i := range rev {
		out[i] = rev[len(rev)-1-i]
	}
	out[0] = start
	out[len(out)-1] = goal
	return out
}

// initRiverWidths initializes a smooth upstream->downstream half-width profile.
func initRiverWidths(rv *riverSpec) {
	n := len(rv.Points)
	if n == 0 {
		return
	}
	rv.HalfWidths = make([]float64, n)
	for i := 0; i < n; i++ {
		t := 0.5
		if n > 1 {
			t = float64(i) / float64(n-1)
		}
		// Gently widen from 0.84x upstream to 1.04x downstream before tributary confluences.
		rv.HalfWidths[i] = rv.HalfWidth * vec.Lerp(0.84, 1.04, t)
	}
}

// applyConfluenceWidening widens rv across and downstream of joinIdx using discharge conservation
// plus a minimum visible expansion so both river–river and creek–river confluences visibly widen downstream.
func applyConfluenceWidening(rv *riverSpec, joinIdx int, tribHalfW, weight, minExpand, maxCap float64) {
	n := len(rv.Points)
	if n == 0 {
		return
	}
	if len(rv.HalfWidths) != n {
		initRiverWidths(rv)
	}
	startIdx := maxInt(0, joinIdx-3)
	for i := startIdx; i < n; i++ {
		ramp := vec.Smoothstep(-3.0, 8.0, float64(i-joinIdx))
		cur := rv.HalfWidths[i]
		target := math.Max(math.Sqrt(cur*cur+weight*tribHalfW*tribHalfW), cur+minExpand)
		if target > maxCap {
			target = maxCap
		}
		rv.HalfWidths[i] = vec.Lerp(cur, target, ramp)
	}
}

// applyTributaryMouthFlare smoothly flares the final ~50u of a tributary river approaching its confluence mouth.
func applyTributaryMouthFlare(rv *riverSpec, flareScale float64) {
	n := len(rv.Points)
	if n < 3 {
		return
	}
	if len(rv.HalfWidths) != n {
		initRiverWidths(rv)
	}
	const flareLen = 52.0
	dist := 0.0
	for i := n - 1; i >= 0; i-- {
		if i < n-1 {
			dist += rv.Points[i].Dist(rv.Points[i+1])
		}
		if dist >= flareLen {
			break
		}
		u := vec.Smoothstep(flareLen, 0.0, dist)
		rv.HalfWidths[i] *= 1.0 + (flareScale-1.0)*u*u
	}
}

func riverHalfWidthAt(rv riverSpec, segIdx int, t float64) float64 {
	if len(rv.HalfWidths) == len(rv.Points) && segIdx >= 0 && segIdx+1 < len(rv.HalfWidths) {
		return vec.Lerp(rv.HalfWidths[segIdx], rv.HalfWidths[segIdx+1], t)
	}
	return rv.HalfWidth
}

// nearestRiverInfo returns the Euclidean distance from pt to river rv, plus the closest segment index,
// parametric t in [0,1], and unit downstream tangent vector along that segment.
func nearestRiverInfo(pt vec.Vec2, rv riverSpec) (dist float64, segIdx int, segT float64, tangent vec.Vec2) {
	bestD2 := 1e18
	tangent = vec.V2(1, 0)
	for i := 0; i+1 < len(rv.Points); i++ {
		a, b := rv.Points[i], rv.Points[i+1]
		ab := b.Sub(a)
		l2 := ab.LenSq()
		if l2 < 1e-8 {
			continue
		}
		t := vec.Clamp(pt.Sub(a).Dot(ab)/l2, 0, 1)
		proj := a.Add(ab.Scale(t))
		d2 := pt.DistSq(proj)
		if d2 < bestD2 {
			bestD2 = d2
			segIdx = i
			segT = t
			tangent = ab.Scale(1.0 / math.Sqrt(l2))
		}
	}
	return math.Sqrt(bestD2), segIdx, segT, tangent
}

// distPointToRiver returns the minimum distance from p to rv.Points along with the interpolated
// local half-width, closest point, and downstream unit tangent on the river centerline.
func distPointToRiver(p vec.Vec2, rv riverSpec) (float64, float64, vec.Vec2, vec.Vec2) {
	n := len(rv.Points)
	if n == 0 {
		return 1e9, rv.HalfWidth, vec.Vec2{}, vec.V2(1, 0)
	}
	if n == 1 {
		return p.Dist(rv.Points[0]), riverHalfWidthAt(rv, 0, 0), rv.Points[0], vec.V2(1, 0)
	}
	bestD := 1e18
	bestHW := rv.HalfWidth
	var bestPt vec.Vec2
	bestTan := vec.V2(1, 0)
	for i := 0; i+1 < n; i++ {
		d, t := distPointToSeg(p, rv.Points[i], rv.Points[i+1])
		if d < bestD {
			bestD = d
			bestHW = riverHalfWidthAt(rv, i, t)
			bestPt = rv.Points[i].Lerp(rv.Points[i+1], t)
			bestTan = rv.Points[i+1].Sub(rv.Points[i]).Norm()
		}
	}
	return bestD, bestHW, bestPt, bestTan
}

// computeRiverCurvatures computes a smoothed signed bend curvature in [-1..1] at each vertex:
// positive means turning toward +perp (left of downstream tangent), negative toward -perp.
func computeRiverCurvatures(pts []vec.Vec2) []float64 {
	n := len(pts)
	curv := make([]float64, n)
	if n < 5 {
		return curv
	}
	for i := 2; i < n-2; i++ {
		t1 := pts[i].Sub(pts[i-2])
		t2 := pts[i+2].Sub(pts[i])
		l1, l2 := t1.Len(), t2.Len()
		if l1 < 1e-4 || l2 < 1e-4 {
			continue
		}
		u1 := t1.Scale(1.0 / l1)
		u2 := t2.Scale(1.0 / l2)
		// Signed sin(deltaAngle) normalized by typical bend curvature.
		s := u1.X*u2.Y - u1.Y*u2.X
		curv[i] = vec.Clamp(s*3.2, -1.0, 1.0)
	}
	// Light 2-pass smoothing so cut-bank/point-bar transitions stay natural.
	tmp := make([]float64, n)
	for pass := 0; pass < 2; pass++ {
		copy(tmp, curv)
		for i := 1; i < n-1; i++ {
			tmp[i] = 0.25*curv[i-1] + 0.50*curv[i] + 0.25*curv[i+1]
		}
		copy(curv, tmp)
	}
	return curv
}

func reverseVec2(pts []vec.Vec2) []vec.Vec2 {
	out := make([]vec.Vec2, len(pts))
	for i := range pts {
		out[i] = pts[len(pts)-1-i]
	}
	return out
}

// alignRiverSectorBorders snaps interior zone borders cleanly onto an impassable main river
// centerline whenever a zone edge already runs roughly parallel along that river between the
// two zones' hubs, eliminating awkward cross-river sector slivers while keeping land borders straight.
func alignRiverSectorBorders(grid []int16, sw, sh int, zp *zonePartition) {
	if len(zp.Skeleton.Rivers) == 0 {
		return
	}
	for _, e := range zp.Edges {
		if !e.HasRiver || e.A < 0 || e.B < 0 || e.A >= len(zp.Zones) || e.B >= len(zp.Zones) {
			continue
		}
		hubA := zp.Zones[e.A].HubPos
		hubB := zp.Zones[e.B].HubPos

		// Find a primary river that genuinely runs roughly parallel along edge e (near midpoint AND
		// both endpoints) and cleanly separates HubA and HubB, avoiding sharp Z-hooks on diagonal crossings!
		var matchRv *riverSpec
		var sideA float64
		for ri := range zp.Skeleton.Rivers {
			rv := &zp.Skeleton.Rivers[ri]
			if len(rv.Points) < 6 {
				continue
			}
			dMid, _, _ := distPointToPolyline(e.Mid, rv.Points)
			d0, _, _ := distPointToPolyline(e.P0, rv.Points)
			d1, _, _ := distPointToPolyline(e.P1, rv.Points)
			maxMid := math.Max(44.0, rv.HalfWidth+28.0)
			maxEnd := math.Max(52.0, rv.HalfWidth+36.0)
			if dMid > maxMid || d0 > maxEnd || d1 > maxEnd {
				continue
			}
			sA := signedSideOfPolyline(hubA, rv.Points)
			sB := signedSideOfPolyline(hubB, rv.Points)
			if sA*sB < 0 && math.Abs(sA) > rv.HalfWidth+16.0 && math.Abs(sB) > rv.HalfWidth+16.0 {
				matchRv = rv
				sideA = sA
				break
			}
		}
		if matchRv == nil {
			continue
		}

		// Restrict snapping strictly inside the two-zone envelope (A U B) within envR of edge e
		// and clear of both hubs so no third zone is ever affected and land borders stay crisp H/V.
		envR := math.Max(58.0, matchRv.HalfWidth+38.0)
		minX := math.Min(e.P0.X, e.P1.X) - envR
		maxX := math.Max(e.P0.X, e.P1.X) + envR
		minY := math.Min(e.P0.Y, e.P1.Y) - envR
		maxY := math.Max(e.P0.Y, e.P1.Y) + envR
		cx0 := clampInt(int(minX)/2, 0, sw-1)
		cx1 := clampInt(int(maxX)/2, 0, sw-1)
		cy0 := clampInt(int(minY)/2, 0, sh-1)
		cy1 := clampInt(int(maxY)/2, 0, sh-1)

		zA, zB := int16(e.A), int16(e.B)
		for cy := cy0; cy <= cy1; cy++ {
			wy := float64(cy*2) + 1.0
			row := cy * sw
			for cx := cx0; cx <= cx1; cx++ {
				cur := grid[row+cx]
				if cur != zA && cur != zB {
					continue
				}
				pt := vec.V2(float64(cx*2)+1.0, wy)
				if pt.Dist(hubA) < 28.0 || pt.Dist(hubB) < 28.0 {
					continue
				}
				dEdge, _ := distPointToSeg(pt, e.P0, e.P1)
				if dEdge > envR-4.0 {
					continue
				}
				s := signedSideOfPolyline(pt, matchRv.Points)
				if math.Abs(s) > math.Max(68.0, matchRv.HalfWidth+44.0) {
					continue
				}
				if s*sideA >= 0 {
					grid[row+cx] = zA
				} else {
					grid[row+cx] = zB
				}
			}
		}
	}
}

// signedSideOfPolyline returns the signed perpendicular distance from pt to the closest segment
// of polyline pts (positive = left of polyline direction, negative = right).
func signedSideOfPolyline(pt vec.Vec2, pts []vec.Vec2) float64 {
	bestD2 := 1e18
	bestSign := 1.0
	for i := 0; i+1 < len(pts); i++ {
		a, b := pts[i], pts[i+1]
		ab := b.Sub(a)
		l2 := ab.LenSq()
		if l2 < 1e-8 {
			continue
		}
		t := vec.Clamp(((pt.X-a.X)*ab.X+(pt.Y-a.Y)*ab.Y)/l2, 0, 1)
		proj := a.Add(ab.Scale(t))
		d2 := pt.DistSq(proj)
		if d2 < bestD2 {
			bestD2 = d2
			cross := ab.X*(pt.Y-a.Y) - ab.Y*(pt.X-a.X)
			if cross >= 0 {
				bestSign = 1.0
			} else {
				bestSign = -1.0
			}
		}
	}
	return bestSign * math.Sqrt(bestD2)
}

// projectToMapBorder extends a ray from origin in unit direction dir until it exits [0..W]x[0..H]
// by pad units so tributary rivers/creeks flow cleanly across map borders.
func projectToMapBorder(origin, dir vec.Vec2, W, H, pad float64) vec.Vec2 {
	tMax := math.Hypot(W, H)
	if dir.X > 1e-5 {
		if t := (W + pad - origin.X) / dir.X; t > 0 && t < tMax {
			tMax = t
		}
	} else if dir.X < -1e-5 {
		if t := (-pad - origin.X) / dir.X; t > 0 && t < tMax {
			tMax = t
		}
	}
	if dir.Y > 1e-5 {
		if t := (H + pad - origin.Y) / dir.Y; t > 0 && t < tMax {
			tMax = t
		}
	} else if dir.Y < -1e-5 {
		if t := (-pad - origin.Y) / dir.Y; t > 0 && t < tMax {
			tMax = t
		}
	}
	return origin.Add(dir.Scale(tMax))
}
