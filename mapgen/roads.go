package mapgen

import (
	"math"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

type roadSpline struct {
	EdgeIdx int
	FromZ   int
	ToZ     int
	Tier    int // 1 = paved road, 2 = dirt_road
	Points  []vec.Vec2
}

type bridgeCrossing struct {
	Pos     vec.Vec2
	Tangent vec.Vec2
	Length  float64
	Width   float64
	Tier    int
}

type roadNetwork struct {
	Splines   []roadSpline
	Crossings []bridgeCrossing
	RoadMask  []uint8 // 2u grid: 0=none, 1=shoulder(keep trees/obstacles clear), 2=active carriageway
}

// buildRoadNetwork routes every selected zone road edge via slope- & water-aware A*,
// smooths it with Catmull-Rom splines, grades the 1u heightmap (carving smooth mountain passes
// and raising dry causeway bridges over rivers), and paints road / dirt_road surfaces.
func buildRoadNetwork(zp *zonePartition, tf *terrainFields, p GenerateParams, cfg RefineConfig, rng *splitMixRNG) *roadNetwork {
	W, H := p.Width, p.Height
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	const step = 4 // 4u routing grid
	rw, rh := W/step, H/step

	waterLevel := cfg.WaterLevel
	if waterLevel <= 0 {
		waterLevel = 2.0
	}
	gentleSlope := cfg.GentleMaxSlope
	if gentleSlope <= 0 {
		gentleSlope = 0.30
	}
	maxSlope := cfg.MaxSlope
	if maxSlope <= 0 {
		maxSlope = 0.65
	}

	// Precompute routing traversal cost per 4u cell (with subtle organic terrain preference so even flat roads wind gently).
	roadNoiseSeed := int64(rng.Uint64() & 0x7fffffff)
	cellCost := make([]float64, rw*rh)
	for ry := 0; ry < rh; ry++ {
		wy := clampInt(ry*step+2, 1, H-2)
		for rx := 0; rx < rw; rx++ {
			wx := clampInt(rx*step+2, 1, W-2)
			hv := float64(tf.Heights[wy*W+wx])
			slope := cellMaxSlope(tf.Heights, W, H, wx-1, wy-1)
			c := 1.0 + 0.26*(0.5+0.5*FBM2D(float64(wx)*0.008, float64(wy)*0.008, roadNoiseSeed, 2))
			if hv < waterLevel {
				// Strongly discourage riding along water; only cross cleanly when required.
				c = 9.5 + (waterLevel-hv)*2.4
			} else {
				scx, scy := clampInt(wx/2, 0, sw-1), clampInt(wy/2, 0, sh-1)
				// Strong riverbank & lakeshore setback so roads never hug waterlines in parallel
				// and only enter the bank when making a straight perpendicular crossing.
				wd := float64(tf.WaterDist[scy*sw+scx])
				if wd < 26.0 {
					t := 1.0 - wd/26.0
					c += 5.5 * t * t
				}
				if slope > gentleSlope {
					c += (slope - gentleSlope) * 7.0
				}
				if slope > maxSlope {
					// Strongly route around impassable mountain walls, preferring natural passes/saddles.
					c += 10.0 + (slope-maxSlope)*22.0
				}
				if hv > tf.BaseH+10.0 {
					c += (hv - (tf.BaseH + 10.0)) * 0.45
				}
				// Slight preference away from deep marshes.
				if tf.Surfaces[scy*sw+scx] == SurfMarsh {
					c += 0.55
				}
			}
			// Keep roads comfortably away from hard map edges.
			if rx < 5 || rx >= rw-5 || ry < 5 || ry >= rh-5 {
				c += 4.5
			}
			cellCost[ry*rw+rx] = c
		}
	}

	rn := &roadNetwork{
		RoadMask: make([]uint8, sw*sh),
	}

	// Route Tier 1 paved arterials first so Tier 2 dirt roads naturally merge into them at junctions.
	for passTier := 1; passTier <= 2; passTier++ {
		for ei, e := range zp.Edges {
			if e.RoadTier != passTier {
				continue
			}
			pA := zp.Zones[e.A].HubPos
			pB := zp.Zones[e.B].HubPos
			rawPts := routeRoadAStar(cellCost, rw, rh, step, pA, pB)
			if len(rawPts) < 2 {
				rawPts = []vec.Vec2{pA, pB}
			}
			simp := simplifyPolylineRDP(rawPts, 5.0)
			smooth := sampleCatmullRom(simp, 6)
			dense := resamplePolyline(smooth, 2.0)
			// Straighten every river crossing span from dry bank to dry bank so crossings are crisp
			// straight causeways/future bridges with zero S-bends or zigzags.
			dense = straightenWaterCrossings(dense, tf.Heights, W, H, waterLevel)

			// Reward future roads for sharing existing road corridors (creates organic European forks & crossroads).
			for _, pt := range dense {
				rx := clampInt(int(pt.X)/step, 0, rw-1)
				ry := clampInt(int(pt.Y)/step, 0, rh-1)
				if cellCost[ry*rw+rx] > 0.65 {
					cellCost[ry*rw+rx] = 0.62
				}
			}

			rn.Splines = append(rn.Splines, roadSpline{
				EdgeIdx: ei,
				FromZ:   e.A,
				ToZ:     e.B,
				Tier:    passTier,
				Points:  dense,
			})
		}
	}

	// Grade the 1u heightmap smoothly along every spline (Tier 1 arterials first, then Tier 2 lanes)
	// and detect river bridge crossings.
	for _, sp := range rn.Splines {
		crossings := gradeRoadSpline(tf.Heights, W, H, sp, waterLevel, gentleSlope)
		rn.Crossings = append(rn.Crossings, crossings...)
	}

	// Re-synchronize water cells where causeway bridges lifted the terrain dry above waterLevel,
	// and paint paved road / dirt_road + update RoadMask.
	for cy := 0; cy < sh; cy++ {
		wy := cy*2 + 1
		for cx := 0; cx < sw; cx++ {
			wx := cx*2 + 1
			idx := cy*sw + cx
			hv := float64(tf.Heights[wy*W+wx])
			if tf.Surfaces[idx] == SurfWater && hv >= waterLevel+0.05 {
				tf.Surfaces[idx] = SurfGround
			}
		}
	}

	// Paint Tier 2 dirt roads first, then Tier 1 paved roads on top so arterials stay continuous at junctions.
	for passTier := 2; passTier >= 1; passTier-- {
		for _, sp := range rn.Splines {
			if sp.Tier != passTier {
				continue
			}
			paintRoadSpline(tf.Surfaces, rn.RoadMask, sw, sh, sp, waterLevel, tf.Heights, W, p.RoadAmount, rng)
		}
	}

	return rn
}

func routeRoadAStar(cellCost []float64, rw, rh, step int, start, goal vec.Vec2) []vec.Vec2 {
	sx := clampInt(int(start.X)/step, 0, rw-1)
	sy := clampInt(int(start.Y)/step, 0, rh-1)
	gx := clampInt(int(goal.X)/step, 0, rw-1)
	gy := clampInt(int(goal.Y)/step, 0, rh-1)

	total := rw * rh
	gScore := make([]float64, total)
	parent := make([]int32, total)
	closed := make([]bool, total)
	for i := range gScore {
		gScore[i] = 1e18
		parent[i] = -1
	}

	startIdx := sy*rw + sx
	goalIdx := gy*rw + gx
	gScore[startIdx] = 0

	var heap astarMinHeap
	heap.push(astarNode{
		state: int32(startIdx),
		g:     0,
		f:     math.Hypot(float64(gx-sx), float64(gy-sy)),
	})

	dirs := [8][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}, {1, 1}, {1, -1}, {-1, 1}, {-1, -1}}
	dirLen := [8]float64{1, 1, 1, 1, 1.41421356, 1.41421356, 1.41421356, 1.41421356}

	found := false
	for len(heap) > 0 {
		cur := heap.pop()
		ci := int(cur.state)
		if closed[ci] {
			continue
		}
		if ci == goalIdx {
			found = true
			break
		}
		closed[ci] = true
		cx, cy := ci%rw, ci/rw

		var prevDX, prevDY int
		if pIdx := int(parent[ci]); pIdx >= 0 {
			prevDX = cx - (pIdx % rw)
			prevDY = cy - (pIdx / rw)
		}

		for di, d := range dirs {
			nx, ny := cx+d[0], cy+d[1]
			if nx < 0 || nx >= rw || ny < 0 || ny >= rh {
				continue
			}
			ni := ny*rw + nx
			if closed[ni] {
				continue
			}
			// Gentle turn penalty makes roads sweep gracefully instead of stair-stepping.
			turnPen := 0.0
			if (prevDX != 0 || prevDY != 0) && (d[0] != prevDX || d[1] != prevDY) {
				turnPen = 0.22
			}
			ng := cur.g + dirLen[di]*cellCost[ni] + turnPen
			if ng < gScore[ni] {
				gScore[ni] = ng
				parent[ni] = int32(ci)
				h := math.Hypot(float64(gx-nx), float64(gy-ny)) * 0.62
				heap.push(astarNode{state: int32(ni), g: ng, f: ng + h})
			}
		}
	}

	if !found {
		return []vec.Vec2{start, goal}
	}

	var rev []vec.Vec2
	for cur := goalIdx; cur >= 0; cur = int(parent[cur]) {
		cx, cy := cur%rw, cur/rw
		rev = append(rev, vec.V2(float64(cx*step)+float64(step)*0.5, float64(cy*step)+float64(step)*0.5))
		if cur == startIdx {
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

func simplifyPolylineRDP(pts []vec.Vec2, eps float64) []vec.Vec2 {
	if len(pts) <= 2 {
		return pts
	}
	a, b := pts[0], pts[len(pts)-1]
	maxD := -1.0
	split := 0
	for i := 1; i < len(pts)-1; i++ {
		d, _ := distPointToSeg(pts[i], a, b)
		if d > maxD {
			maxD = d
			split = i
		}
	}
	if maxD > eps {
		left := simplifyPolylineRDP(pts[:split+1], eps)
		right := simplifyPolylineRDP(pts[split:], eps)
		out := make([]vec.Vec2, 0, len(left)+len(right)-1)
		out = append(out, left[:len(left)-1]...)
		out = append(out, right...)
		return out
	}
	return []vec.Vec2{a, b}
}

func resamplePolyline(pts []vec.Vec2, spacing float64) []vec.Vec2 {
	if len(pts) < 2 {
		return pts
	}
	out := make([]vec.Vec2, 0, len(pts)*2)
	out = append(out, pts[0])
	accum := 0.0
	for i := 0; i+1 < len(pts); i++ {
		a, b := pts[i], pts[i+1]
		segL := a.Dist(b)
		if segL < 1e-6 {
			continue
		}
		dir := b.Sub(a).Scale(1.0 / segL)
		pos := spacing - accum
		for pos <= segL {
			out = append(out, a.Add(dir.Scale(pos)))
			pos += spacing
		}
		accum = segL - (pos - spacing)
	}
	if out[len(out)-1].Dist(pts[len(pts)-1]) > 0.5 {
		out = append(out, pts[len(pts)-1])
	}
	return out
}

// straightenWaterCrossings replaces every contiguous span of a road spline that crosses water
// (plus a dry approach margin on both banks) with a clean straight chord so crossings have zero S-bends.
func straightenWaterCrossings(pts []vec.Vec2, heights []float32, W, H int, waterLevel float64) []vec.Vec2 {
	n := len(pts)
	if n < 4 {
		return pts
	}
	wet := make([]bool, n)
	for i, pt := range pts {
		x := clampInt(int(math.Round(pt.X)), 0, W-1)
		y := clampInt(int(math.Round(pt.Y)), 0, H-1)
		if float64(heights[y*W+x]) < waterLevel+0.25 {
			wet[i] = true
		}
	}

	out := append([]vec.Vec2(nil), pts...)
	const approachSamples = 8 // ~16u straight dry approach on each bank
	i := 0
	for i < n {
		if !wet[i] {
			i++
			continue
		}
		j := i
		for j < n && wet[j] {
			j++
		}
		// Merge nearby wet pockets separated by a tiny dry islet (<= 6 samples) into one clean crossing.
		for j < n {
			nextWet := -1
			for k := j; k < minInt(n, j+8); k++ {
				if wet[k] {
					nextWet = k
					break
				}
			}
			if nextWet < 0 {
				break
			}
			j = nextWet
			for j < n && wet[j] {
				j++
			}
		}

		a := maxInt(0, i-approachSamples)
		b := minInt(n-1, j-1+approachSamples)
		pA, pB := out[a], out[b]
		span := b - a
		if span >= 2 {
			for k := a + 1; k < b; k++ {
				t := float64(k-a) / float64(span)
				out[k] = pA.Lerp(pB, t)
			}
		}
		i = b + 1
	}
	return resamplePolyline(out, 2.0)
}

// gradeRoadSpline computes a slope-limited elevation profile along a road spline (automatically
// forming dry causeway bridges over water and graded passes through hills/mountains) and smoothly
// blends it into the 1u heightmap.
func gradeRoadSpline(heights []float32, W, H int, sp roadSpline, waterLevel, gentleSlope float64) []bridgeCrossing {
	n := len(sp.Points)
	if n < 2 {
		return nil
	}
	prof := make([]float64, n)
	overWater := make([]bool, n)

	minRoadH := waterLevel + 1.05
	for i, pt := range sp.Points {
		x := clampInt(int(math.Round(pt.X)), 0, W-1)
		y := clampInt(int(math.Round(pt.Y)), 0, H-1)
		hv := float64(heights[y*W+x])
		if hv < waterLevel+0.15 {
			overWater[i] = true
			prof[i] = minRoadH
		} else {
			prof[i] = math.Max(hv, minRoadH)
		}
	}

	// Detect contiguous bridge spans over water.
	var crossings []bridgeCrossing
	inBridge := false
	bStart := 0
	for i := 0; i <= n; i++ {
		wNow := i < n && overWater[i]
		if wNow && !inBridge {
			inBridge = true
			bStart = i
		} else if !wNow && inBridge {
			inBridge = false
			bEnd := i - 1
			spanLen := sp.Points[bStart].Dist(sp.Points[bEnd])
			if spanLen >= 4.0 {
				midIdx := (bStart + bEnd) / 2
				tan := sp.Points[minInt(n-1, bEnd+1)].Sub(sp.Points[maxInt(0, bStart-1)]).Norm()
				width := 18.0
				if sp.Tier == 2 {
					width = 16.4
				}
				crossings = append(crossings, bridgeCrossing{
					Pos:     sp.Points[midIdx],
					Tangent: tan,
					Length:  spanLen,
					Width:   width,
					Tier:    sp.Tier,
				})
				// Give bridges a slight clean crown above water.
				bridgeDeckH := waterLevel + 1.45
				for k := maxInt(0, bStart-3); k <= minInt(n-1, bEnd+3); k++ {
					if prof[k] < bridgeDeckH {
						prof[k] = bridgeDeckH
					}
				}
			}
		}
	}

	// Gaussian longitudinal smoothing so roads don't roller-coaster over micro-bumps.
	tmp := make([]float64, n)
	for pass := 0; pass < 6; pass++ {
		copy(tmp, prof)
		for i := 1; i < n-1; i++ {
			avg := 0.25*prof[i-1] + 0.50*prof[i] + 0.25*prof[i+1]
			if overWater[i] && avg < minRoadH {
				avg = minRoadH
			}
			tmp[i] = avg
		}
		copy(prof, tmp)
	}

	// Strictly enforce longitudinal slope <= gentleSlope * 0.75 (forward + backward relaxation passes)
	// so even steep mountain passes get cleanly graded navigable ramps!
	maxGrade := gentleSlope * 0.75
	for iter := 0; iter < 12; iter++ {
		changed := false
		for i := 1; i < n; i++ {
			ds := sp.Points[i].Dist(sp.Points[i-1])
			lim := ds * maxGrade
			if prof[i] > prof[i-1]+lim {
				prof[i] = prof[i-1] + lim
				changed = true
			} else if prof[i] < prof[i-1]-lim {
				if !overWater[i-1] {
					prof[i-1] = prof[i] + lim
				} else {
					prof[i] = prof[i-1] - lim
				}
				changed = true
			}
		}
		for i := n - 2; i >= 0; i-- {
			ds := sp.Points[i].Dist(sp.Points[i+1])
			lim := ds * maxGrade
			if prof[i] > prof[i+1]+lim {
				prof[i] = prof[i+1] + lim
				changed = true
			} else if prof[i] < prof[i+1]-lim {
				if !overWater[i+1] {
					prof[i+1] = prof[i] + lim
				} else {
					prof[i] = prof[i+1] - lim
				}
				changed = true
			}
		}
		for i := range prof {
			if overWater[i] && prof[i] < minRoadH {
				prof[i] = minRoadH
			}
		}
		if !changed {
			break
		}
	}

	// Stamp graded road corridor into the 1u heightmap.
	// Inner flat carriageway is wide enough for XL vehicles (radius 5.5u + 2u raster slack -> >= 8.2u halfW).
	// Outer shoulder smoothly blends embankments/cuts into hillsides, mountains, and riverbanks.
	innerW := 9.0
	outerW := 24.0
	if sp.Tier == 2 {
		innerW = 8.2
		outerW = 20.0
	}

	for i := 0; i+1 < n; i++ {
		a, b := sp.Points[i], sp.Points[i+1]
		ab := b.Sub(a)
		l2 := ab.LenSq()
		if l2 < 1e-6 {
			continue
		}
		invL2 := 1.0 / l2
		isBridgeSeg := overWater[i] || overWater[i+1]
		curOuter := outerW
		if isBridgeSeg {
			// Smooth causeway embankment slopes down gently into the river without creating cliff edges.
			curOuter = innerW + 8.5
		}

		x0 := clampInt(int(math.Floor(math.Min(a.X, b.X)-curOuter-1)), 0, W-1)
		x1 := clampInt(int(math.Ceil(math.Max(a.X, b.X)+curOuter+1)), 0, W-1)
		y0 := clampInt(int(math.Floor(math.Min(a.Y, b.Y)-curOuter-1)), 0, H-1)
		y1 := clampInt(int(math.Ceil(math.Max(a.Y, b.Y)+curOuter+1)), 0, H-1)

		for y := y0; y <= y1; y++ {
			fy := float64(y)
			rowOff := y * W
			for x := x0; x <= x1; x++ {
				fx := float64(x)
				t := vec.Clamp(((fx-a.X)*ab.X+(fy-a.Y)*ab.Y)*invL2, 0, 1)
				px := a.X + ab.X*t
				py := a.Y + ab.Y*t
				d := math.Hypot(fx-px, fy-py)
				if d >= curOuter {
					continue
				}
				th := vec.Lerp(prof[i], prof[i+1], t)
				curH := float64(heights[rowOff+x])
				// On causeway bridges, never pull underwater river floor down; only lift the causeway deck.
				if isBridgeSeg && d > innerW && curH < waterLevel {
					w := 1.0 - vec.Smoothstep(innerW, curOuter, d)
					nh := vec.Lerp(curH, th, w)
					if nh > curH {
						heights[rowOff+x] = float32(nh)
					}
					continue
				}
				// On non-bridge land road segments, taper grading smoothly to 0 near waterlines so
				// roads running near a river or lake can never pinch or overlap the water channel!
				w := 1.0 - vec.Smoothstep(innerW, curOuter, d)
				if !isBridgeSeg {
					dryWeight := vec.Smoothstep(waterLevel+0.05, waterLevel+1.6, curH)
					w *= dryWeight
				}
				if w > 0 {
					heights[rowOff+x] = float32(vec.Lerp(curH, th, w))
				}
			}
		}
	}

	return crossings
}

func paintRoadSpline(surfaces []uint8, roadMask []uint8, sw, sh int, sp roadSpline, waterLevel float64, heights []float32, W int, roadAmount float64, rng *splitMixRNG) {
	surfID := SurfRoad
	paintHalfW := 5.6 // ~11.2u paved European highway
	clearHalfW := 9.2 // shoulder kept free of buildings/trees
	if sp.Tier == 2 {
		surfID = SurfDirtRoad
		paintHalfW = 4.2 // ~8.4u country track
		clearHalfW = 7.6
	}
	decaySeed := int64(rng.Uint64() & 0x7fffffff)
	// Weathered partial decay on minor dirt spurs (never blocking movement, purely atmospheric).
	allowDecay := sp.Tier == 2 && roadAmount < 0.72

	for i := 0; i+1 < len(sp.Points); i++ {
		a, b := sp.Points[i], sp.Points[i+1]
		ab := b.Sub(a)
		l2 := ab.LenSq()
		if l2 < 1e-6 {
			continue
		}
		invL2 := 1.0 / l2
		cx0 := clampInt(int(math.Floor(math.Min(a.X, b.X)-clearHalfW))/2, 0, sw-1)
		cx1 := clampInt(int(math.Ceil(math.Max(a.X, b.X)+clearHalfW))/2, 0, sw-1)
		cy0 := clampInt(int(math.Floor(math.Min(a.Y, b.Y)-clearHalfW))/2, 0, sh-1)
		cy1 := clampInt(int(math.Ceil(math.Max(a.Y, b.Y)+clearHalfW))/2, 0, sh-1)

		for cy := cy0; cy <= cy1; cy++ {
			wy := float64(cy*2) + 1.0
			for cx := cx0; cx <= cx1; cx++ {
				wx := float64(cx*2) + 1.0
				t := vec.Clamp(((wx-a.X)*ab.X+(wy-a.Y)*ab.Y)*invL2, 0, 1)
				px := a.X + ab.X*t
				py := a.Y + ab.Y*t
				d := math.Hypot(wx-px, wy-py)
				if d > clearHalfW {
					continue
				}
				idx := cy*sw + cx
				if roadMask[idx] < 1 {
					roadMask[idx] = 1
				}
				if d <= paintHalfW {
					hv := float64(heights[clampInt(int(wy), 0, len(heights)/W-1)*W+clampInt(int(wx), 0, W-1)])
					if hv >= waterLevel-0.05 {
						roadMask[idx] = 2
						// Subtle overgrown grass/dirt breaks on neglected secondary tracks (still 100% passable).
						if allowDecay && d > paintHalfW*0.58 && FBM2D(wx*0.08, wy*0.08, decaySeed, 2) > 0.35 {
							continue
						}
						if surfaces[idx] != SurfRoad || surfID == SurfRoad {
							surfaces[idx] = surfID
						}
					}
				}
			}
		}
	}
}
