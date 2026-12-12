package mapgen

import (
	"math"
	"sort"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

type riverSpec struct {
	Points    []vec.Vec2
	HalfWidth float64
	Depth     float64
	Vertical  bool // primary traversal axis (roughly N-S vs W-E)
}

type lakeSpec struct {
	Center   vec.Vec2
	RX, RY   float64
	Angle    float64
	Depth    float64
	WarpSeed int64
	SubLobe  vec.Vec2 // offset secondary bay lobe for organic non-circular shorelines
	SubScale float64
}

type ridgeSpec struct {
	Points     []vec.Vec2
	HalfWidth  float64
	PeakHeight float64 // height above base plains
	Impassable bool    // true when MountainHeight >= 0.55 creates cliff walls
	CliffSide  float64 // +1 or -1 for asymmetric cuesta escarpment, 0 for symmetric alpine ridge
	NoiseSeed  int64
}

type macroSkeleton struct {
	WaterStyle string
	Rivers     []riverSpec
	Lakes      []lakeSpec
	Ridges     []ridgeSpec
}

type zoneRect struct {
	x0, y0, x1, y1 float64
}

func (r zoneRect) W() float64      { return r.x1 - r.x0 }
func (r zoneRect) H() float64      { return r.y1 - r.y0 }
func (r zoneRect) Area() float64   { return r.W() * r.H() }
func (r zoneRect) Center() vec.Vec2 { return vec.V2(0.5*(r.x0+r.x1), 0.5*(r.y0+r.y1)) }

type zoneNode struct {
	ID            int
	Name          string
	Rect          zoneRect
	Poly          []vec.Vec2
	Center        vec.Vec2
	Area          float64
	HomePlayer    int    // 0, 1, or -1
	HasFactory    bool
	FactoryKind   string // "vehicle" or "robot"
	HubPos        vec.Vec2
	FlagPos       vec.Vec2
	FactoryPos    vec.Vec2
	CompoundAngle float64
	BuildingCount int
	TargetTier    int // BFS/graph distance tier
}

type zoneEdge struct {
	A, B        int
	P0, P1      vec.Vec2
	Horiz       bool
	Length      float64
	Mid         vec.Vec2
	HasRiver    bool
	HasMountain bool
	RoadTier    int // 0 = none, 1 = primary paved road, 2 = secondary dirt road
	Hedgerow    bool
}

type zonePartition struct {
	Zones    []zoneNode
	Edges    []zoneEdge
	Adj      [][]int // neighbor edge indices per zone
	Skeleton macroSkeleton
}

// buildMacroSkeleton synthesizes continuous rivers, lake basins, and mountain/hill ridges
// driven by WaterAmount, WaterStyle, MountainAmount, MountainHeight, and FeatureScale.
func buildMacroSkeleton(p GenerateParams, rng *splitMixRNG) macroSkeleton {
	W, H := float64(p.Width), float64(p.Height)
	minDim := math.Min(W, H)
	scale := p.FeatureScale // 0..1

	style := p.WaterStyle
	if style == "" || style == "auto" {
		if p.WaterAmount <= 0.04 {
			style = "none"
		} else {
			r := rng.Float64()
			switch {
			case r < 0.48:
				style = "rivers"
			case r < 0.72:
				style = "lakes"
			default:
				style = "mixed"
			}
		}
	}

	sk := macroSkeleton{WaterStyle: style}

	// 1. Rivers ("rivers" or "mixed")
	if p.WaterAmount > 0.04 && (style == "rivers" || style == "mixed") {
		numRivers := 1
		if p.WaterAmount >= 0.52 && minDim >= 900 && rng.Chance(0.65) {
			numRivers = 2
		}
		if style == "mixed" {
			numRivers = 1
		}
		primaryVert := rng.Chance(0.5)
		if W > H*1.15 {
			primaryVert = rng.Chance(0.72) // rivers often cross the shorter span
		} else if H > W*1.15 {
			primaryVert = rng.Chance(0.28)
		}

		for ri := 0; ri < numRivers; ri++ {
			vert := primaryVert
			if ri == 1 {
				vert = !primaryVert
			}
			halfW := vec.Lerp(7.5, 16.5, p.WaterAmount) * vec.Lerp(0.82, 1.25, scale)
			if ri == 1 {
				halfW *= 0.75
			}
			if minDim <= 600 {
				halfW = math.Min(halfW, 10.5)
			}
			depth := 2.4 + 0.8*p.WaterAmount
			ctrlCount := 6 + int(math.Round(vec.Lerp(3, 0, scale)))
			ctrl := make([]vec.Vec2, ctrlCount)

			// Keep river passing through middle 25%..75% of the map so both sides have rich territory.
			baseFrac := rng.Range(0.32, 0.68)
			drift := rng.Range(-0.18, 0.18)
			meanderAmp := minDim * vec.Lerp(0.06, 0.13, 1.0-0.4*scale) * (0.65 + 0.35*p.WaterAmount)
			phase := rng.Range(0, 2*math.Pi)
			cycles := rng.Range(1.2, 2.4) * vec.Lerp(1.35, 0.75, scale)

			for i := 0; i < ctrlCount; i++ {
				t := float64(i) / float64(ctrlCount-1)
				s := vec.Lerp(-0.04, 1.04, t)
				lateral := baseFrac + drift*(t-0.5)
				bend := math.Sin(t*cycles*2*math.Pi+phase) * meanderAmp
				jitter := rng.Range(-0.35, 0.35) * meanderAmp * 0.4
				if vert {
					x := vec.Clamp(lateral*W+bend+jitter, W*0.16, W*0.84)
					y := s * H
					ctrl[i] = vec.V2(x, y)
				} else {
					x := s * W
					y := vec.Clamp(lateral*H+bend+jitter, H*0.16, H*0.84)
					ctrl[i] = vec.V2(x, y)
				}
			}
			sk.Rivers = append(sk.Rivers, riverSpec{
				Points:    sampleCatmullRom(ctrl, 10),
				HalfWidth: halfW,
				Depth:     depth,
				Vertical:  vert,
			})
		}
	}

	// 2. Lakes / Ponds ("lakes" or "mixed")
	if p.WaterAmount > 0.04 && (style == "lakes" || style == "mixed") {
		countScale := vec.Lerp(1.5, 0.55, scale)
		baseCount := 2.0 + p.WaterAmount*5.5
		if style == "mixed" {
			baseCount *= 0.55
		}
		numLakes := clampInt(int(math.Round(baseCount*countScale)), 1, 9)
		for i := 0; i < numLakes; i++ {
			baseR := minDim * vec.Lerp(0.045, 0.115, scale) * vec.Lerp(0.65, 1.25, p.WaterAmount)
			if style == "mixed" {
				baseR *= 0.75
			}
			rx := baseR * rng.Range(0.75, 1.35)
			ry := baseR * rng.Range(0.65, 1.25)
			margin := math.Max(rx, ry) + 40.0
			if margin > minDim*0.42 {
				margin = minDim * 0.42
			}
			// Try a few samples to avoid overlapping existing lakes tightly.
			var c vec.Vec2
			for tries := 0; tries < 14; tries++ {
				cand := vec.V2(rng.Range(margin, W-margin), rng.Range(margin, H-margin))
				ok := true
				for _, prev := range sk.Lakes {
					if cand.Dist(prev.Center) < (math.Max(rx, ry)+math.Max(prev.RX, prev.RY))*1.15 {
						ok = false
						break
					}
				}
				c = cand
				if ok {
					break
				}
			}
			lobeAng := rng.Range(0, 2*math.Pi)
			subOff := vec.FromAngle(lobeAng).Scale(math.Min(rx, ry) * rng.Range(0.55, 0.95))
			sk.Lakes = append(sk.Lakes, lakeSpec{
				Center:   c,
				RX:       rx,
				RY:       ry,
				Angle:    rng.Range(0, math.Pi),
				Depth:    2.2 + 1.0*p.WaterAmount,
				WarpSeed: int64(rng.Uint64() & 0x7fffffff),
				SubLobe:  c.Add(subOff),
				SubScale: rng.Range(0.58, 0.84),
			})
		}
	}

	// 3. Mountain Massifs & Escarpments (MountainAmount + MountainHeight + FeatureScale)
	if p.MountainAmount > 0.08 && p.MountainHeight > 0.08 {
		// Lower FeatureScale -> more smaller massifs; higher FeatureScale -> fewer broad alpine ranges.
		rawCount := (1.0 + p.MountainAmount*4.2) * vec.Lerp(1.35, 0.65, scale)
		numRidges := clampInt(int(math.Round(rawCount)), 1, 6)
		impassable := p.MountainHeight >= 0.52

		for i := 0; i < numRidges; i++ {
			// Broad organic mountain massifs (aspect ~2:1 to 3:1) instead of thin crossing worms.
			span := minDim * vec.Lerp(0.16, 0.40, scale) * vec.Lerp(0.75, 1.15, p.MountainAmount)
			halfW := vec.Lerp(42.0, 96.0, scale) * vec.Lerp(0.78, 1.25, p.MountainAmount)
			if minDim <= 600 {
				halfW = math.Min(halfW, 56.0)
			}
			// Peak height scales nonlinearly with MountainHeight so >= 0.55 creates commanding impassable alpine peaks.
			peakH := vec.Lerp(4.0, 12.0, math.Min(1, p.MountainHeight*2.0))
			if p.MountainHeight > 0.45 {
				t := (p.MountainHeight - 0.45) / 0.55
				peakH += t * t * 34.0
			}
			peakH *= rng.Range(0.82, 1.18)

			// Place massif center well-spaced from previous massifs so they never form artificial X-crosses.
			var cx, cy float64
			for tries := 0; tries < 18; tries++ {
				candX := rng.Range(W*0.16, W*0.84)
				candY := rng.Range(H*0.16, H*0.84)
				ok := true
				for _, prev := range sk.Ridges {
					if len(prev.Points) > 0 {
						pm := prev.Points[len(prev.Points)/2]
						if vec.V2(candX, candY).Dist(pm) < (halfW+prev.HalfWidth)*1.35 {
							ok = false
							break
						}
					}
				}
				cx, cy = candX, candY
				if ok {
					break
				}
			}
			ang := rng.Range(0, math.Pi)
			dir := vec.FromAngle(ang)
			perp := vec.V2(-dir.Y, dir.X)

			ctrl := make([]vec.Vec2, 5)
			bendSign := 1.0
			if rng.Chance(0.5) {
				bendSign = -1.0
			}
			bendMag := span * rng.Range(0.10, 0.28)
			for j := 0; j < 5; j++ {
				u := float64(j)/4.0 - 0.5
				pt := vec.V2(cx, cy).Add(dir.Scale(u * span))
				arch := math.Cos(u*math.Pi) * bendMag * bendSign
				pt = pt.Add(perp.Scale(arch + rng.Range(-0.22, 0.22)*halfW))
				pt.X = vec.Clamp(pt.X, 32, W-32)
				pt.Y = vec.Clamp(pt.Y, 32, H-32)
				ctrl[j] = pt
			}

			cliffSide := 0.0
			if !impassable && p.MountainHeight >= 0.30 {
				cliffSide = 1.0
				if rng.Chance(0.5) {
					cliffSide = -1.0
				}
			}

			sk.Ridges = append(sk.Ridges, ridgeSpec{
				Points:     sampleCatmullRom(ctrl, 8),
				HalfWidth:  halfW,
				PeakHeight: peakH,
				Impassable: impassable,
				CliffSide:  cliffSide,
				NoiseSeed:  int64(rng.Uint64() & 0x7fffffff),
			})
		}
	}

	return sk
}

// buildCadastralZones recursively partitions [0..W]x[0..H] into p.ZoneCount mostly-H/V, mostly-convex
// polygons with staggered T-junctions, subtle 45-degree corner bevels/tilts, and hybrid river/ridge alignment.
func buildCadastralZones(p GenerateParams, sk macroSkeleton, rng *splitMixRNG) zonePartition {
	W, H := float64(p.Width), float64(p.Height)
	nZones := clampInt(p.ZoneCount, 3, 25)

	type splitNode struct {
		rect  zoneRect
		count int
		lastV bool // true if parent split was vertical
	}

	// Track prior split coordinates to stagger T-junctions and avoid checkerboard '+' crosses.
	var prevXCuts, prevYCuts []float64
	leaves := make([]zoneRect, 0, nZones)

	queue := []splitNode{{
		rect:  zoneRect{0, 0, W, H},
		count: nZones,
		lastV: rng.Chance(0.5),
	}}

	minZoneSpan := math.Max(68.0, math.Min(W, H)/float64(maxInt(3, int(math.Ceil(math.Sqrt(float64(nZones))))+2)))

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur.count <= 1 {
			leaves = append(leaves, cur.rect)
			continue
		}

		// Choose child counts (balanced with gentle variation).
		loK := maxInt(1, int(math.Floor(float64(cur.count)*0.34)))
		hiK := minInt(cur.count-1, int(math.Ceil(float64(cur.count)*0.66)))
		k1 := loK
		if hiK > loK {
			k1 = loK + rng.Intn(hiK-loK+1)
		}
		k2 := cur.count - k1

		// Choose split orientation: favor cutting the longer axis; break ties by alternating from parent.
		aspect := cur.rect.W() / math.Max(1, cur.rect.H())
		splitVert := !cur.lastV
		if aspect > 1.22 {
			splitVert = true
		} else if aspect < 0.82 {
			splitVert = false
		} else if rng.Chance(0.22) {
			splitVert = !splitVert
		}

		frac := float64(k1) / float64(cur.count)
		jitter := rng.Range(-0.08, 0.08)
		targetFrac := vec.Clamp(frac+jitter, 0.24, 0.76)

		if splitVert {
			minX := cur.rect.x0 + minZoneSpan*math.Sqrt(float64(k1))*0.65
			maxX := cur.rect.x1 - minZoneSpan*math.Sqrt(float64(k2))*0.65
			if minX >= maxX {
				minX = cur.rect.x0 + cur.rect.W()*0.28
				maxX = cur.rect.x1 - cur.rect.W()*0.28
			}
			cutX := vec.Clamp(cur.rect.x0+cur.rect.W()*targetFrac, minX, maxX)
			cutX = refineCutCoord(cutX, minX, maxX, cur.rect.y0, cur.rect.y1, true, prevXCuts, sk)
			prevXCuts = append(prevXCuts, cutX)

			queue = append(queue,
				splitNode{rect: zoneRect{cur.rect.x0, cur.rect.y0, cutX, cur.rect.y1}, count: k1, lastV: true},
				splitNode{rect: zoneRect{cutX, cur.rect.y0, cur.rect.x1, cur.rect.y1}, count: k2, lastV: true},
			)
		} else {
			minY := cur.rect.y0 + minZoneSpan*math.Sqrt(float64(k1))*0.65
			maxY := cur.rect.y1 - minZoneSpan*math.Sqrt(float64(k2))*0.65
			if minY >= maxY {
				minY = cur.rect.y0 + cur.rect.H()*0.28
				maxY = cur.rect.y1 - cur.rect.H()*0.28
			}
			cutY := vec.Clamp(cur.rect.y0+cur.rect.H()*targetFrac, minY, maxY)
			cutY = refineCutCoord(cutY, minY, maxY, cur.rect.x0, cur.rect.x1, false, prevYCuts, sk)
			prevYCuts = append(prevYCuts, cutY)

			queue = append(queue,
				splitNode{rect: zoneRect{cur.rect.x0, cur.rect.y0, cur.rect.x1, cutY}, count: k1, lastV: false},
				splitNode{rect: zoneRect{cur.rect.x0, cutY, cur.rect.x1, cur.rect.y1}, count: k2, lastV: false},
			)
		}
	}

	// Deterministic ordering (top-to-bottom, left-to-right) so zone IDs are tidy.
	sort.Slice(leaves, func(i, j int) bool {
		ci, cj := leaves[i].Center(), leaves[j].Center()
		if math.Abs(ci.Y-cj.Y) > 12.0 {
			return ci.Y < cj.Y
		}
		return ci.X < cj.X
	})

	zones := make([]zoneNode, len(leaves))
	for i, rc := range leaves {
		// Quantize rect boundaries to 2u surface grid so H/V borders align crisply with SectorGrid.
		rc.x0 = math.Round(rc.x0/2.0) * 2.0
		rc.y0 = math.Round(rc.y0/2.0) * 2.0
		rc.x1 = math.Round(rc.x1/2.0) * 2.0
		rc.y1 = math.Round(rc.y1/2.0) * 2.0
		poly := []vec.Vec2{
			vec.V2(rc.x0, rc.y0),
			vec.V2(rc.x1, rc.y0),
			vec.V2(rc.x1, rc.y1),
			vec.V2(rc.x0, rc.y1),
		}
		zones[i] = zoneNode{
			ID:         i,
			Rect:       rc,
			Poly:       poly,
			Center:     rc.Center(),
			Area:       rc.Area(),
			HomePlayer: -1,
		}
	}

	// Build shared-vertex graph and subtly chamfer/tilt a small subset of interior vertices
	// (strictly preserving convexity on every touching polygon and keeping ~80%+ borders pure H/V).
	applySubtleCadastralTilts(zones, W, H, rng)

	// Recompute centroids, areas, and exact adjacency edges.
	for i := range zones {
		zones[i].Center = polyCentroid(zones[i].Poly)
		zones[i].Area = math.Abs(polyAreaSigned(zones[i].Poly))
	}
	edges, adj := extractZoneAdjacency(zones, sk)

	return zonePartition{
		Zones:    zones,
		Edges:    edges,
		Adj:      adj,
		Skeleton: sk,
	}
}

// refineCutCoord nudges a split coordinate away from prior collinear cuts (creating T-junctions)
// and gently attracts it toward any macro river or mountain ridge running roughly parallel nearby.
func refineCutCoord(base, lo, hi, span0, span1 float64, vertical bool, prevCuts []float64, sk macroSkeleton) float64 {
	if hi <= lo {
		return base
	}
	bestPos := base
	bestScore := -1e9
	const steps = 15
	for i := 0; i <= steps; i++ {
		c := vec.Lerp(lo, hi, float64(i)/float64(steps))
		// Stay reasonably close to balanced area target.
		score := -math.Abs(c-base) / math.Max(1, hi-lo) * 1.4

		// Penalize aligning closely with existing parallel cuts (prevents '+' 4-way grid intersections).
		for _, pc := range prevCuts {
			d := math.Abs(c - pc)
			if d < 28.0 {
				score -= (1.0 - d/28.0) * 1.8
			}
		}

		// Reward aligning near a river or ridge segment that runs parallel to this cut.
		midSpan := 0.5 * (span0 + span1)
		var samplePts [3]vec.Vec2
		for k, u := range [3]float64{0.25, 0.50, 0.75} {
			s := vec.Lerp(span0, span1, u)
			if vertical {
				samplePts[k] = vec.V2(c, s)
			} else {
				samplePts[k] = vec.V2(s, c)
			}
		}
		_ = midSpan
		for _, rv := range sk.Rivers {
			if rv.Vertical != vertical {
				continue
			}
			avgD := 0.0
			for _, sp := range samplePts {
				d, _, _ := distPointToPolyline(sp, rv.Points)
				avgD += d
			}
			avgD /= 3.0
			if avgD < 36.0 {
				score += (1.0 - avgD/36.0) * 2.2
			}
		}
		for _, rg := range sk.Ridges {
			avgD := 0.0
			for _, sp := range samplePts {
				d, _, _ := distPointToPolyline(sp, rg.Points)
				avgD += d
			}
			avgD /= 3.0
			if avgD < 32.0 {
				score += (1.0 - avgD/32.0) * 1.3
			}
		}

		if score > bestScore {
			bestScore = score
			bestPos = c
		}
	}
	return math.Round(bestPos/2.0) * 2.0
}

// applySubtleCadastralTilts inserts shared 45-degree corner bevels on a few eligible
// interior vertices while verifying every affected zone stays strictly convex and gap-free.
func applySubtleCadastralTilts(zones []zoneNode, W, H float64, rng *splitMixRNG) {
	// First insert T-junction vertices along polygon edges so adjacent polygons share exact vertices.
	const eps = 1.5
	var allVerts []vec.Vec2
	for _, z := range zones {
		allVerts = append(allVerts, z.Poly...)
	}
	for zi := range zones {
		poly := zones[zi].Poly
		var refined []vec.Vec2
		for i := 0; i < len(poly); i++ {
			a := poly[i]
			b := poly[(i+1)%len(poly)]
			refined = append(refined, a)
			type splitPt struct {
				t float64
				p vec.Vec2
			}
			var mids []splitPt
			for _, v := range allVerts {
				if v.Dist(a) < eps || v.Dist(b) < eps {
					continue
				}
				d, t := distPointToSeg(v, a, b)
				if d < eps && t > 0.02 && t < 0.98 {
					mids = append(mids, splitPt{t: t, p: a.Lerp(b, t)})
				}
			}
			sort.Slice(mids, func(i, j int) bool { return mids[i].t < mids[j].t })
			for _, m := range mids {
				if len(refined) == 0 || refined[len(refined)-1].Dist(m.p) > eps {
					refined = append(refined, m.p)
				}
			}
		}
		zones[zi].Poly = refined
	}

	// Collect unique interior vertices shared by >= 3 zones and occasionally apply a small
	// shared 45-degree vertex shift (~12-24u) if all incident polygons remain strictly convex.
	type vKey struct{ x, y int }
	vMap := make(map[vKey][]int)
	for zi, z := range zones {
		for _, p := range z.Poly {
			if p.X <= eps || p.X >= W-eps || p.Y <= eps || p.Y >= H-eps {
				continue
			}
			k := vKey{int(math.Round(p.X / 2.0)), int(math.Round(p.Y / 2.0))}
			found := false
			for _, id := range vMap[k] {
				if id == zi {
					found = true
					break
				}
			}
			if !found {
				vMap[k] = append(vMap[k], zi)
			}
		}
	}

	var keys []vKey
	for k, ids := range vMap {
		if len(ids) >= 3 {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].y != keys[j].y {
			return keys[i].y < keys[j].y
		}
		return keys[i].x < keys[j].x
	})

	// Only shift ~25% of interior T/X junctions so borders remain overwhelmingly (~80%+) crisp H/V.
	maxShifts := maxInt(1, len(keys)/4)
	shiftsDone := 0
	for _, k := range keys {
		if shiftsDone >= maxShifts {
			break
		}
		if !rng.Chance(0.32) {
			continue
		}
		orig := vec.V2(float64(k.x)*2.0, float64(k.y)*2.0)
		// 45-degree diagonal shift of 12..22u
		mag := math.Round(rng.Range(10.0, 20.0)/2.0) * 2.0
		sx := 1.0
		if rng.Chance(0.5) {
			sx = -1.0
		}
		sy := 1.0
		if rng.Chance(0.5) {
			sy = -1.0
		}
		cand := vec.V2(orig.X+sx*mag, orig.Y+sy*mag)
		if cand.X < 48 || cand.X > W-48 || cand.Y < 48 || cand.Y > H-48 {
			continue
		}

		// Verify all incident polygons remain strictly convex and keep healthy edge lengths.
		ids := vMap[k]
		allValid := true
		backup := make([][]vec.Vec2, len(ids))
		for idx, zi := range ids {
			backup[idx] = append([]vec.Vec2(nil), zones[zi].Poly...)
		}
		for _, zi := range ids {
			for vi := range zones[zi].Poly {
				if zones[zi].Poly[vi].Dist(orig) < eps {
					zones[zi].Poly[vi] = cand
				}
			}
			if !polyIsConvex(zones[zi].Poly) || math.Abs(polyAreaSigned(zones[zi].Poly)) < 3600 {
				allValid = false
				break
			}
			for vi := range zones[zi].Poly {
				a := zones[zi].Poly[vi]
				b := zones[zi].Poly[(vi+1)%len(zones[zi].Poly)]
				if a.Dist(b) < 22.0 {
					allValid = false
					break
				}
			}
			if !allValid {
				break
			}
		}
		if !allValid {
			for idx, zi := range ids {
				zones[zi].Poly = backup[idx]
			}
		} else {
			shiftsDone++
		}
	}
}

func extractZoneAdjacency(zones []zoneNode, sk macroSkeleton) ([]zoneEdge, [][]int) {
	const eps = 2.0
	type seg struct {
		z  int
		p0 vec.Vec2
		p1 vec.Vec2
	}
	var segs []seg
	for _, z := range zones {
		n := len(z.Poly)
		for i := 0; i < n; i++ {
			a := z.Poly[i]
			b := z.Poly[(i+1)%n]
			if a.Dist(b) > eps {
				segs = append(segs, seg{z: z.ID, p0: a, p1: b})
			}
		}
	}

	type pairKey struct{ a, b int }
	edgeMap := make(map[pairKey]zoneEdge)
	for i := 0; i < len(segs); i++ {
		for j := i + 1; j < len(segs); j++ {
			if segs[i].z == segs[j].z {
				continue
			}
			// Opposite-orientation shared segment match.
			if (segs[i].p0.Dist(segs[j].p1) < eps && segs[i].p1.Dist(segs[j].p0) < eps) ||
				(segs[i].p0.Dist(segs[j].p0) < eps && segs[i].p1.Dist(segs[j].p1) < eps) {
				a, b := segs[i].z, segs[j].z
				if a > b {
					a, b = b, a
				}
				l := segs[i].p0.Dist(segs[i].p1)
				pk := pairKey{a, b}
				prev, exists := edgeMap[pk]
				if !exists || l > prev.Length {
					dx := math.Abs(segs[i].p1.X - segs[i].p0.X)
					dy := math.Abs(segs[i].p1.Y - segs[i].p0.Y)
					mid := segs[i].p0.Lerp(segs[i].p1, 0.5)
					hasRiv := false
					for _, rv := range sk.Rivers {
						if d, _, _ := distPointToPolyline(mid, rv.Points); d < rv.HalfWidth+28.0 {
							hasRiv = true
							break
						}
					}
					hasMtn := false
					for _, rg := range sk.Ridges {
						if d, _, _ := distPointToPolyline(mid, rg.Points); d < rg.HalfWidth*0.95 {
							hasMtn = true
							break
						}
					}
					edgeMap[pk] = zoneEdge{
						A:           a,
						B:           b,
						P0:          segs[i].p0,
						P1:          segs[i].p1,
						Horiz:       dx >= dy,
						Length:      l,
						Mid:         mid,
						HasRiver:    hasRiv,
						HasMountain: hasMtn,
					}
				}
			}
		}
	}

	var keys []pairKey
	for k := range edgeMap {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].a != keys[j].a {
			return keys[i].a < keys[j].a
		}
		return keys[i].b < keys[j].b
	})

	edges := make([]zoneEdge, 0, len(keys))
	adj := make([][]int, len(zones))
	for _, k := range keys {
		eIdx := len(edges)
		e := edgeMap[k]
		edges = append(edges, e)
		adj[e.A] = append(adj[e.A], eIdx)
		adj[e.B] = append(adj[e.B], eIdx)
	}
	return edges, adj
}

// rasterizeSectorGrid fills the 2-unit SectorGrid from the zone polygons and performs
// gentle hybrid snapping onto nearby rivers/ridge lines along river/mountain-aligned edges,
// guaranteeing every sector remains 100% single-component contiguous.
func rasterizeSectorGrid(zp *zonePartition, w, h int, heights []float32, surfaces []uint8, maxSlope float64) []int16 {
	sw := w / mapfmt.SurfaceCellSize
	sh := h / mapfmt.SurfaceCellSize
	grid := make([]int16, sw*sh)
	for i := range grid {
		grid[i] = -1
	}

	// 1. Exact polygon rasterization.
	for cy := 0; cy < sh; cy++ {
		wy := float64(cy*mapfmt.SurfaceCellSize) + 1.0
		for cx := 0; cx < sw; cx++ {
			wx := float64(cx*mapfmt.SurfaceCellSize) + 1.0
			p := vec.V2(wx, wy)
			assigned := int16(-1)
			for i := range zp.Zones {
				if pointInPoly(p, zp.Zones[i].Poly) {
					assigned = int16(i)
					break
				}
			}
			if assigned < 0 {
				// Boundary tie-break: nearest polygon centroid.
				bestD := 1e18
				for i := range zp.Zones {
					d := p.DistSq(zp.Zones[i].Center)
					if d < bestD {
						bestD = d
						assigned = int16(i)
					}
				}
			}
			grid[cy*sw+cx] = assigned
		}
	}

	// Keep crisp straight polygonal H/V (+ subtle 45-degree bevel) borders directly from zp.Zones
	// (no local pixel-window river-snap hooks that create jagged hairpin zigzags).
	enforceContiguousSectors(grid, sw, sh, zp)
	_ = heights
	_ = surfaces
	_ = maxSlope
	return grid
}

func enforceContiguousSectors(grid []int16, sw, sh int, zp *zonePartition) {
	nZones := len(zp.Zones)
	visited := make([]bool, sw*sh)
	queue := make([]int, 0, 2048)

	// Mark the primary component containing each zone's HubPos (or largest component).
	keep := make([]bool, sw*sh)
	for zid := 0; zid < nZones; zid++ {
		var bestComp []int
		hx := clampInt(int(zp.Zones[zid].HubPos.X)/2, 0, sw-1)
		hy := clampInt(int(zp.Zones[zid].HubPos.Y)/2, 0, sh-1)
		hubIdx := hy*sw + hx

		for i := 0; i < sw*sh; i++ {
			if visited[i] || int(grid[i]) != zid {
				continue
			}
			visited[i] = true
			queue = queue[:0]
			queue = append(queue, i)
			comp := []int{i}
			hasHub := i == hubIdx
			for head := 0; head < len(queue); head++ {
				cur := queue[head]
				cx, cy := cur%sw, cur/sw
				for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
					nx, ny := cx+d[0], cy+d[1]
					if nx < 0 || nx >= sw || ny < 0 || ny >= sh {
						continue
					}
					ni := ny*sw + nx
					if !visited[ni] && int(grid[ni]) == zid {
						visited[ni] = true
						queue = append(queue, ni)
						comp = append(comp, ni)
						if ni == hubIdx {
							hasHub = true
						}
					}
				}
			}
			if hasHub || len(comp) > len(bestComp) {
				if hasHub {
					bestComp = comp
					break
				}
				bestComp = comp
			}
		}
		for _, idx := range bestComp {
			keep[idx] = true
		}
	}

	// Dilate kept cells into any unkept tiny orphan specks via multi-source BFS.
	queue = queue[:0]
	for i := 0; i < sw*sh; i++ {
		if keep[i] {
			queue = append(queue, i)
		}
	}
	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		cx, cy := cur%sw, cur/sw
		for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			nx, ny := cx+d[0], cy+d[1]
			if nx < 0 || nx >= sw || ny < 0 || ny >= sh {
				continue
			}
			ni := ny*sw + nx
			if !keep[ni] {
				keep[ni] = true
				grid[ni] = grid[cur]
				queue = append(queue, ni)
			}
		}
	}
}
