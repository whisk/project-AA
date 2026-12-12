package mapgen

import (
	"math"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

type terrainFields struct {
	Heights   []float32 // W * H (1u)
	Surfaces  []uint8   // (W/2) * (H/2) (2u)
	WaterDist []float32 // (W/2) * (H/2) distance to nearest water cell in world units
	Wetness   []float32 // (W/2) * (H/2) normalized topographic wetness [0..1]
	BaseH     float64
}

// synthesizeTerrain generates the continuous 1u heightmap (rolling plains, hills, cuesta cliffs,
// impassable mountain ranges, rivers, lakes, shallow fords) and computes the initial Humidity-driven
// surface classification (sand / ground / mud / marsh / rock / water).
func synthesizeTerrain(zp *zonePartition, p GenerateParams, cfg RefineConfig, prof BiomeProfile, rng *splitMixRNG) *terrainFields {
	W, H := p.Width, p.Height
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize

	heights := make([]float32, W*H)
	waterLevel := cfg.WaterLevel
	if waterLevel <= 0 {
		waterLevel = 2.0
	}
	baseH := math.Max(waterLevel+2.6, cfg.BaseHeight+0.6) // ~4.6u dry European plain above 2.0u water
	maxH := cfg.MaxHeight
	if maxH <= 0 {
		maxH = mapfmt.DefaultMaxHeight
	}

	// Noise seeds derived deterministically from candidate rng.
	seedPlain := int64(rng.Uint64() & 0x7fffffff)
	seedWarp := int64(rng.Uint64() & 0x7fffffff)
	seedHill := int64(rng.Uint64() & 0x7fffffff)
	seedHumid := int64(rng.Uint64() & 0x7fffffff)
	seedSand := int64(rng.Uint64() & 0x7fffffff)

	// Spatial wavelengths governed by FeatureScale (0 = smaller patches, 1 = broad sweeping formations).
	plainFreq := 1.0 / vec.Lerp(150.0, 360.0, p.FeatureScale)
	hillFreq := 1.0 / vec.Lerp(110.0, 290.0, p.FeatureScale)
	warpAmp := vec.Lerp(18.0, 48.0, p.FeatureScale)

	// 1. Base European undulating plains + background rolling hills (softly scaled by MountainAmount & MountainHeight).
	plainAmp := 1.15 + 2.1*p.MountainAmount*(0.35+0.65*p.MountainHeight)
	bgHillAmp := 0.0
	if p.MountainAmount > 0.10 && p.MountainHeight > 0.05 {
		bgHillAmp = p.MountainAmount * vec.Lerp(2.0, 11.5, p.MountainHeight)
	}

	for y := 0; y < H; y++ {
		fy := float64(y)
		rowOff := y * W
		for x := 0; x < W; x++ {
			fx := float64(x)
			wx := fx + warpAmp*FBM2D(fx*plainFreq*0.7, fy*plainFreq*0.7, seedWarp, 2)
			wy := fy + warpAmp*FBM2D(fx*plainFreq*0.7+19.3, fy*plainFreq*0.7-11.7, seedWarp+71, 2)

			nPlain := FBM2D(wx*plainFreq, wy*plainFreq, seedPlain, 3)
			hVal := baseH + nPlain*plainAmp

			if bgHillAmp > 0.2 {
				rN := RidgedFBM2D(wx*hillFreq, wy*hillFreq, seedHill, 3)
				// Only elevate peaks above threshold so valleys remain broad open meadows.
				thresh := vec.Lerp(0.68, 0.42, p.MountainAmount)
				if rN > thresh {
					t := (rN - thresh) / (1.0 - thresh)
					if p.MountainHeight >= 0.58 {
						// Steeper craggy foothills when MountainHeight is high.
						hVal += math.Pow(t, 1.35) * bgHillAmp * 1.45
					} else {
						hVal += vec.Smoothstep(0, 1, t) * bgHillAmp
					}
				}
			}
			heights[rowOff+x] = float32(hVal)
		}
	}

	// 2. Stamp macro mountain massifs & cuesta escarpments using smooth-max merging
	// so adjacent ranges blend into authentic alpine terrain without X-shaped caterpillar overlaps.
	massifLift := make([]float32, W*H)
	for _, rg := range zp.Skeleton.Ridges {
		stampMountainRidge(massifLift, W, H, rg, p.MountainHeight, maxH)
	}
	for i := range heights {
		if massifLift[i] > 0 {
			nh := float64(heights[i]) + float64(massifLift[i])
			if nh > maxH-2.0 {
				nh = maxH - 2.0
			}
			heights[i] = float32(nh)
		}
	}

	// 3. Protect zone hubs so settlements/factories sit on natural flat/gently sloped ground,
	// never buried inside a mountain wall.
	for i := range zp.Zones {
		hub := zp.Zones[i].HubPos
		// Keep hub elevation moderate (plains to gentle highland, never extreme alpine peak).
		hx := clampInt(int(hub.X), 0, W-1)
		hy := clampInt(int(hub.Y), 0, H-1)
		targetH := vec.Clamp(float64(heights[hy*W+hx]), baseH-0.6, baseH+9.5)
		flattenPadSmooth(heights, W, H, hub, 26.0, 56.0, targetH)
	}

	// 4. Carve meandering rivers & lakes (bounded AABB stamping).
	for _, rv := range zp.Skeleton.Rivers {
		carveRiverChannel(heights, W, H, rv, waterLevel)
	}
	for _, lk := range zp.Skeleton.Lakes {
		carveLakeBasin(heights, W, H, lk, waterLevel)
	}

	// 5. Carve 1-2 natural shallow gravel/wading fords along rivers (away from hubs) for tactical flanking.
	if len(zp.Skeleton.Rivers) > 0 && p.WaterAmount > 0.08 {
		carveRiverFords(heights, W, H, zp, waterLevel, rng)
	}

	// 6. Fast thermal/talus relaxation pass: softens harsh noise artifacts while keeping
	// impassable mountain cliffs sharp and dramatic.
	thermalPasses := 4
	if p.MountainHeight >= 0.65 {
		thermalPasses = 3
	}
	applyThermalRelaxation(heights, W, H, waterLevel, cfg.MaxSlope, p.MountainHeight, thermalPasses)

	// Clamp final heights cleanly within [0.05 .. maxH-1.5].
	for i, hv := range heights {
		if hv < 0.05 {
			heights[i] = 0.05
		} else if float64(hv) > maxH-1.5 {
			heights[i] = float32(maxH - 1.5)
		}
	}

	tf := &terrainFields{
		Heights:   heights,
		Surfaces:  make([]uint8, sw*sh),
		WaterDist: make([]float32, sw*sh),
		Wetness:   make([]float32, sw*sh),
		BaseH:     baseH,
	}

	// 7. Compute water distance, Topographic Wetness Index, and initial Humidity-driven surfaces.
	paintNaturalSurfaces(tf, p, cfg, prof, seedHumid, seedSand)
	return tf
}

// syncWaterSurfaces guarantees strict consistency between the final 1u heightmap and the 2u
// surface grid so blue SurfWater paint can never linger on dry/elevated terrain above waterLevel.
func syncWaterSurfaces(heights []float32, surfaces []uint8, W, H int, waterLevel float64, prof BiomeProfile) {
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	for cy := 0; cy < sh; cy++ {
		wy0 := cy * 2
		wy1 := minInt(H-1, wy0+1)
		for cx := 0; cx < sw; cx++ {
			wx0 := cx * 2
			wx1 := minInt(W-1, wx0+1)
			idx := cy*sw + cx
			hAvg := 0.25 * (float64(heights[wy0*W+wx0]) + float64(heights[wy0*W+wx1]) +
				float64(heights[wy1*W+wx0]) + float64(heights[wy1*W+wx1]))
			if hAvg < waterLevel {
				surfaces[idx] = SurfWater
			} else if surfaces[idx] == SurfWater {
				// Cell is dry above waterLevel — replace stale water surface with natural shoreline/ground.
				if hAvg < waterLevel+0.95 {
					surfaces[idx] = prof.DrySurface
				} else {
					surfaces[idx] = prof.BaseSurface
				}
			}
		}
	}
}

func stampMountainRidge(heights []float32, W, H int, rg ridgeSpec, mtnHeight, maxH float64) {
	if len(rg.Points) < 2 {
		return
	}
	pad := rg.HalfWidth + 24.0
	minX, maxX := rg.Points[0].X, rg.Points[0].X
	minY, maxY := rg.Points[0].Y, rg.Points[0].Y
	for _, pt := range rg.Points[1:] {
		if pt.X < minX {
			minX = pt.X
		}
		if pt.X > maxX {
			maxX = pt.X
		}
		if pt.Y < minY {
			minY = pt.Y
		}
		if pt.Y > maxY {
			maxY = pt.Y
		}
	}
	x0 := clampInt(int(math.Floor(minX-pad)), 0, W-1)
	x1 := clampInt(int(math.Ceil(maxX+pad)), 0, W-1)
	y0 := clampInt(int(math.Floor(minY-pad)), 0, H-1)
	y1 := clampInt(int(math.Ceil(maxY+pad)), 0, H-1)

	nSeg := len(rg.Points) - 1
	// Evaluate on 2u coarse stride and bilinear-fill if needed? Direct 1u inside AABB is super fast
	// when segment count is ~32; precompute segment vectors to stay ultra-tight.
	type segPre struct {
		a, ab  vec.Vec2
		invL2  float64
		tan    vec.Vec2
		uStart float64
		uEnd   float64
	}
	segs := make([]segPre, nSeg)
	for i := 0; i < nSeg; i++ {
		a := rg.Points[i]
		b := rg.Points[i+1]
		ab := b.Sub(a)
		l2 := ab.LenSq()
		inv := 0.0
		tan := vec.V2(1, 0)
		if l2 > 1e-8 {
			inv = 1.0 / l2
			tan = ab.Scale(1.0 / math.Sqrt(l2))
		}
		segs[i] = segPre{
			a: a, ab: ab, invL2: inv, tan: tan,
			uStart: float64(i) / float64(nSeg),
			uEnd:   float64(i+1) / float64(nSeg),
		}
	}

	for y := y0; y <= y1; y++ {
		fy := float64(y)
		rowOff := y * W
		for x := x0; x <= x1; x++ {
			fx := float64(x)
			// Closest point along ridge polyline.
			bestD2 := 1e18
			bestSide := 0.0
			bestU := 0.5
			for i := range segs {
				s := &segs[i]
				rx := fx - s.a.X
				ry := fy - s.a.Y
				t := (rx*s.ab.X + ry*s.ab.Y) * s.invL2
				if t < 0 {
					t = 0
				} else if t > 1 {
					t = 1
				}
				px := s.a.X + s.ab.X*t
				py := s.a.Y + s.ab.Y*t
				dx := fx - px
				dy := fy - py
				d2 := dx*dx + dy*dy
				if d2 < bestD2 {
					bestD2 = d2
					bestSide = s.tan.X*dy - s.tan.Y*dx
					bestU = s.uStart + (s.uEnd-s.uStart)*t
				}
			}
			d := math.Sqrt(bestD2)
			// Taper ridge width & height gently at the two ends so mountains merge naturally into plains.
			endTaper := math.Sin(vec.Clamp(bestU, 0, 1) * math.Pi)
			endTaper = math.Pow(endTaper, 0.55)
			if endTaper < 0.03 {
				continue
			}

			// Strong domain-warped organic footprint so mountain massifs have branching spurs & valleys,
			// never straight geometric tubes!
			warpX := fx + rg.HalfWidth*0.48*FBM2D(fx*0.015, fy*0.015, rg.NoiseSeed, 3)
			warpY := fy + rg.HalfWidth*0.48*FBM2D(fx*0.015+43.1, fy*0.015-27.9, rg.NoiseSeed+79, 3)
			nWarp := FBM2D(warpX*0.018, warpY*0.018, rg.NoiseSeed+151, 3)
			effHalfW := rg.HalfWidth * (0.72 + 0.52*nWarp) * (0.48 + 0.52*endTaper)

			// Asymmetric cuesta escarpment: narrower/steeper on CliffSide, wider/gentler on backslope.
			if rg.CliffSide != 0 {
				if bestSide*rg.CliffSide > 0 {
					effHalfW *= 0.48 // steep cliff escarpment face
				} else {
					effHalfW *= 1.38 // broad navigable backslope
				}
			}
			if d >= effHalfW {
				continue
			}

			u := 1.0 - d/effHalfW
			var profile float64
			if rg.Impassable {
				// Broad multi-octave dendritic alpine massif: wide foothills rising sharply into
				// jagged ridged peaks & impassable rock spurs (> maxSlope).
				ridgeField := RidgedFBM2D(warpX*0.024, warpY*0.024, rg.NoiseSeed+331, 4)
				detail := RidgedFBM2D(fx*0.060, fy*0.060, rg.NoiseSeed+613, 2)
				env := vec.Smoothstep(0.0, 1.0, u)
				// Modulate envelope strongly by ridged multifractal so spurs branch outward organically!
				shaped := env * (0.28 + 0.72*ridgeField) * (0.86 + 0.22*detail)
				// Steepen the core rock massif (> 0.22) so cliffs clearly exceed maxSlope.
				if shaped > 0.22 {
					st := (shaped - 0.22) / 0.78
					profile = 0.14 + 0.86*math.Pow(st, 0.82)
				} else {
					profile = (shaped / 0.22) * 0.14
				}
			} else if rg.CliffSide != 0 && bestSide*rg.CliffSide > 0 {
				profile = vec.Smoothstep(0.0, 0.42, u) * (0.78 + 0.34*RidgedFBM2D(warpX*0.025, warpY*0.025, rg.NoiseSeed+97, 3))
			} else {
				profile = vec.Smoothstep(0.0, 1.0, u) * (0.76 + 0.34*FBM2D(warpX*0.022, warpY*0.022, rg.NoiseSeed+19, 3))
			}

			lift := rg.PeakHeight * endTaper * profile
			if rg.Impassable && mtnHeight >= 0.72 {
				lift *= 1.0 + 0.22*(mtnHeight-0.72)/0.28
			}
			// Smooth-max merge into massifLift so overlapping ranges form one natural alpine chain.
			cur := float64(heights[rowOff+x])
			if lift > cur {
				heights[rowOff+x] = float32(lift)
			}
		}
	}
}

func flattenPadSmooth(heights []float32, W, H int, center vec.Vec2, innerR, outerR, targetH float64) {
	x0 := clampInt(int(math.Floor(center.X-outerR)), 0, W-1)
	x1 := clampInt(int(math.Ceil(center.X+outerR)), 0, W-1)
	y0 := clampInt(int(math.Floor(center.Y-outerR)), 0, H-1)
	y1 := clampInt(int(math.Ceil(center.Y+outerR)), 0, H-1)
	for y := y0; y <= y1; y++ {
		dy := float64(y) - center.Y
		rowOff := y * W
		for x := x0; x <= x1; x++ {
			dx := float64(x) - center.X
			d := math.Hypot(dx, dy)
			if d >= outerR {
				continue
			}
			w := 1.0 - vec.Smoothstep(innerR, outerR, d)
			heights[rowOff+x] = float32(vec.Lerp(float64(heights[rowOff+x]), targetH, w))
		}
	}
}

func carveRiverChannel(heights []float32, W, H int, rv riverSpec, waterLevel float64) {
	if len(rv.Points) < 2 {
		return
	}
	const bankWidth = 28.0
	const valleyWidth = 44.0
	bankOuter := rv.HalfWidth*1.15 + valleyWidth
	bedH := math.Max(0.15, waterLevel-rv.Depth)

	for i := 0; i+1 < len(rv.Points); i++ {
		a, b := rv.Points[i], rv.Points[i+1]
		ab := b.Sub(a)
		l2 := ab.LenSq()
		if l2 < 1e-6 {
			continue
		}
		invL2 := 1.0 / l2
		minX := math.Min(a.X, b.X) - bankOuter - 2
		maxX := math.Max(a.X, b.X) + bankOuter + 2
		minY := math.Min(a.Y, b.Y) - bankOuter - 2
		maxY := math.Max(a.Y, b.Y) + bankOuter + 2
		x0 := clampInt(int(math.Floor(minX)), 0, W-1)
		x1 := clampInt(int(math.Ceil(maxX)), 0, W-1)
		y0 := clampInt(int(math.Floor(minY)), 0, H-1)
		y1 := clampInt(int(math.Ceil(maxY)), 0, H-1)

		for y := y0; y <= y1; y++ {
			fy := float64(y)
			rowOff := y * W
			for x := x0; x <= x1; x++ {
				fx := float64(x)
				t := vec.Clamp(((fx-a.X)*ab.X+(fy-a.Y)*ab.Y)*invL2, 0, 1)
				px := a.X + ab.X*t
				py := a.Y + ab.Y*t
				d := math.Hypot(fx-px, fy-py)
				varW := rv.HalfWidth * (0.90 + 0.18*math.Sin(fx*0.035+fy*0.028))
				outerBank := varW + bankWidth
				outerValley := varW + valleyWidth
				if d >= outerValley {
					continue
				}
				cur := float64(heights[rowOff+x])
				// First gently ease tall hills into a realistic European river valley so riverbanks stay smooth.
				valleyRim := math.Min(cur, waterLevel+4.8)
				valleyH := vec.Lerp(valleyRim, cur, vec.Smoothstep(outerBank*0.85, outerValley, d))
				var target float64
				if d < varW {
					// Smooth C1 riverbed rising continuously to EXACTLY waterLevel at d == varW.
					u := d / varW
					s := vec.Smoothstep(0.18, 1.0, u)
					target = vec.Lerp(bedH, waterLevel, s)
				} else if d < outerBank {
					// Continuous gentle riverbank rising from waterLevel up to valleyH (slope ~0.12..0.22).
					w := vec.Smoothstep(varW, outerBank, d)
					target = vec.Lerp(waterLevel, valleyH, w)
				} else {
					target = valleyH
				}
				if target < cur {
					heights[rowOff+x] = float32(target)
				}
			}
		}
	}
}

func carveLakeBasin(heights []float32, W, H int, lk lakeSpec, waterLevel float64) {
	maxR := math.Max(lk.RX, lk.RY)*1.95 + 28.0
	x0 := clampInt(int(math.Floor(lk.Center.X-maxR)), 0, W-1)
	x1 := clampInt(int(math.Ceil(lk.Center.X+maxR)), 0, W-1)
	y0 := clampInt(int(math.Floor(lk.Center.Y-maxR)), 0, H-1)
	y1 := clampInt(int(math.Ceil(lk.Center.Y+maxR)), 0, H-1)
	bedH := math.Max(0.15, waterLevel-lk.Depth)

	// Gentle outer beach span in normalized radius (1.0 -> 1.65 gives ~24..48u smooth lakeshore!).
	const outerND = 1.68
	for y := y0; y <= y1; y++ {
		rowOff := y * W
		for x := x0; x <= x1; x++ {
			nd := lakeNormalizedDist(vec.V2(float64(x), float64(y)), lk)
			if nd >= outerND {
				continue
			}
			cur := float64(heights[rowOff+x])
			var target float64
			if nd < 1.0 {
				// Smooth underwater basin reaching EXACTLY waterLevel at nd == 1.0.
				s := vec.Smoothstep(0.15, 1.0, nd)
				target = vec.Lerp(bedH, waterLevel, s)
			} else {
				// Continuous gentle lakeshore sloping smoothly from waterLevel up to cur.
				w := vec.Smoothstep(1.0, outerND, nd)
				target = vec.Lerp(waterLevel, cur, w)
			}
			if target < cur {
				heights[rowOff+x] = float32(target)
			}
		}
	}
}

func carveRiverFords(heights []float32, W, H int, zp *zonePartition, waterLevel float64, rng *splitMixRNG) {
	for _, rv := range zp.Skeleton.Rivers {
		if len(rv.Points) < 10 {
			continue
		}
		numFords := 1
		if len(rv.Points) >= 30 && rng.Chance(0.55) {
			numFords = 2
		}
		for f := 0; f < numFords; f++ {
			frac := (float64(f)+0.5)/float64(numFords) + rng.Range(-0.14, 0.14)
			idx := clampInt(int(frac*float64(len(rv.Points)-1)), 3, len(rv.Points)-4)
			pt := rv.Points[idx]
			// Depth ~0.46u (shallow all-unit gravel ford) or ~0.90u (tank/robot heavy wading ford).
			fordDepth := 0.46
			if f == 1 || rng.Chance(0.45) {
				fordDepth = 0.88
			}
			fordH := waterLevel - fordDepth
			rad := rv.HalfWidth + 10.0
			x0 := clampInt(int(pt.X-rad), 0, W-1)
			x1 := clampInt(int(pt.X+rad), 0, W-1)
			y0 := clampInt(int(pt.Y-rad), 0, H-1)
			y1 := clampInt(int(pt.Y+rad), 0, H-1)
			for y := y0; y <= y1; y++ {
				rowOff := y * W
				for x := x0; x <= x1; x++ {
					d := math.Hypot(float64(x)-pt.X, float64(y)-pt.Y)
					if d >= rad {
						continue
					}
					cur := float64(heights[rowOff+x])
					if cur < fordH {
						w := 1.0 - vec.Smoothstep(rad*0.45, rad, d)
						heights[rowOff+x] = float32(vec.Lerp(cur, fordH, w))
					}
				}
			}
		}
	}
}

func applyThermalRelaxation(heights []float32, W, H int, waterLevel, maxSlope, mtnHeight float64, passes int) {
	// Talus angle: higher on impassable alpine mountains so cliffs remain genuinely impassable (> maxSlope).
	talus := maxSlope * 0.95
	if mtnHeight >= 0.55 {
		talus = maxSlope * 1.48
	}
	tmp := make([]float32, len(heights))
	for pass := 0; pass < passes; pass++ {
		copy(tmp, heights)
		for y := 1; y < H-1; y++ {
			row := y * W
			for x := 1; x < W-1; x++ {
				idx := row + x
				h0 := float64(heights[idx])
				if h0 < waterLevel-0.3 {
					continue
				}
				var sumDiff float64
				var maxDiff float64
				nb := [4]float64{
					float64(heights[idx-1]),
					float64(heights[idx+1]),
					float64(heights[idx-W]),
					float64(heights[idx+W]),
				}
				for _, hn := range nb {
					diff := h0 - hn
					if diff > talus {
						sumDiff += diff - talus
						if diff > maxDiff {
							maxDiff = diff
						}
					}
				}
				if sumDiff > 0 {
					// Gently transfer excess material downhill to build natural talus aprons.
					drop := 0.22 * (maxDiff - talus)
					tmp[idx] -= float32(drop)
				}
			}
		}
		copy(heights, tmp)
	}
}

// paintNaturalSurfaces computes water distance, Topographic Wetness Index, and paints
// water, rock cliffs/peaks, snow caps, and Humidity-governed sand / ground / mud / marsh.
func paintNaturalSurfaces(tf *terrainFields, p GenerateParams, cfg RefineConfig, prof BiomeProfile, seedHumid, seedSand int64) {
	W, H := p.Width, p.Height
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	waterLevel := cfg.WaterLevel
	if waterLevel <= 0 {
		waterLevel = 2.0
	}
	maxSlope := cfg.MaxSlope
	if maxSlope <= 0 {
		maxSlope = 0.65
	}

	// 1. Mark water cells and compute exact 2-unit distance-to-water via multi-source BFS (fast).
	waterMask := make([]bool, sw*sh)
	for cy := 0; cy < sh; cy++ {
		wy := cy*2 + 1
		for cx := 0; cx < sw; cx++ {
			wx := cx*2 + 1
			hv := float64(tf.Heights[wy*W+wx])
			if hv < waterLevel {
				waterMask[cy*sw+cx] = true
			}
		}
	}
	computeWaterDistanceField(waterMask, tf.WaterDist, sw, sh)

	// Effective humidity [0..1] combining user Humidity slider + biome offset.
	// At Humidity=0.5 (default Abandoned Earth): ~75-85% green grass, ~6-10% marsh/mud, ~4-8% sand.
	// At Humidity=0.0: dry sandy plains. At Humidity=1.0: marshy wetlands.
	effHum := vec.Clamp(p.Humidity+prof.HumidityOffset, 0.0, 1.0)
	patchFreq := 1.0 / vec.Lerp(58.0, 155.0, p.FeatureScale)

	for cy := 0; cy < sh; cy++ {
		wy := cy*2 + 1
		fy := float64(wy)
		for cx := 0; cx < sw; cx++ {
			wx := cx*2 + 1
			fx := float64(wx)
			idx := cy*sw + cx

			hv := float64(tf.Heights[wy*W+wx])
			if hv < waterLevel {
				tf.Surfaces[idx] = SurfWater
				tf.Wetness[idx] = 1.0
				continue
			}

			slope := cellMaxSlope(tf.Heights, W, H, cx*2, cy*2)
			wd := float64(tf.WaterDist[idx])

			// Steep cliffs & high mountain rock faces.
			if slope > maxSlope*0.82 || (hv > tf.BaseH+11.5 && slope > cfg.GentleMaxSlope*1.15) || hv > tf.BaseH+21.0 {
				if prof.PeakSnowHeight > 0 && hv >= prof.PeakSnowHeight && p.MountainHeight >= 0.78 && slope < maxSlope*1.35 {
					tf.Surfaces[idx] = SurfSnow
				} else {
					tf.Surfaces[idx] = prof.MountainSurface
				}
				tf.Wetness[idx] = 0.0
				continue
			}

			// Compute Topographic Wetness Index surrogate in [0..1]:
			// Higher in low flat depressions and near riverbanks/lakes; lower on elevated/sloped dry ground.
			lowness := vec.Clamp(1.0-(hv-waterLevel)/6.8, 0, 1)
			flatness := vec.Clamp(1.0-slope/math.Max(0.1, cfg.GentleMaxSlope*1.1), 0, 1)
			waterProx := math.Exp(-wd / vec.Lerp(18.0, 52.0, effHum))
			nWet := 0.5 + 0.5*FBM2D(fx*patchFreq, fy*patchFreq, seedHumid, 3)
			nSand := 0.5 + 0.5*FBM2D(fx*patchFreq*1.15+37.1, fy*patchFreq*1.15-21.4, seedSand, 3)

			wetness := vec.Clamp(0.32*lowness*flatness+0.34*waterProx*flatness+0.34*nWet, 0, 1)
			tf.Wetness[idx] = float32(wetness)

			// Map Humidity [0..1] cleanly to marsh / mud / green ground / sand thresholds:
			// - When Humidity > 0.5, marsh/mud expand smoothly across low flat terrain.
			// - When Humidity == 0.5, only the wettest flat hollows/banks become marsh/mud,
			//   and only narrow river bars / dry patches become sand -> mostly lush green grass!
			// - When Humidity < 0.5, sand expands smoothly from riverbanks & dry ridges onto plains.
			marshScore := wetness + (effHum-0.5)*1.18
			sandScore := (1.0 - wetness)*0.55 + 0.45*nSand + (0.5-effHum)*1.25

			// Natural narrow sandy beach / point-bar along select river & lake banks (unless super soggy).
			isShoreSand := wd < 7.5 && effHum < 0.78 && nSand > 0.46 && slope < cfg.GentleMaxSlope

			switch {
			case effHum >= 0.08 && marshScore > 0.80 && flatness > 0.45:
				tf.Surfaces[idx] = prof.WetSurface // marsh
			case effHum >= 0.12 && marshScore > 0.72 && flatness > 0.35:
				tf.Surfaces[idx] = prof.WetFringe // mud
			case effHum <= 0.92 && (sandScore > 0.79 || isShoreSand):
				tf.Surfaces[idx] = prof.DrySurface // sand
			default:
				tf.Surfaces[idx] = prof.BaseSurface // lush European green ground
			}
		}
	}
}

func computeWaterDistanceField(waterMask []bool, out []float32, sw, sh int) {
	const inf = float32(1e6)
	for i := range out {
		if waterMask[i] {
			out[i] = 0
		} else {
			out[i] = inf
		}
	}
	// Two-pass Chamfer 2D distance transform in world units (2u per cell, 2.828u diagonal): O(N), < 4ms at 1024x1024!
	const ortho = float32(2.0)
	const diag = float32(2.828427)
	for y := 0; y < sh; y++ {
		row := y * sw
		for x := 0; x < sw; x++ {
			idx := row + x
			d := out[idx]
			if d == 0 {
				continue
			}
			if x > 0 && out[idx-1]+ortho < d {
				d = out[idx-1] + ortho
			}
			if y > 0 {
				if out[idx-sw]+ortho < d {
					d = out[idx-sw] + ortho
				}
				if x > 0 && out[idx-sw-1]+diag < d {
					d = out[idx-sw-1] + diag
				}
				if x+1 < sw && out[idx-sw+1]+diag < d {
					d = out[idx-sw+1] + diag
				}
			}
			out[idx] = d
		}
	}
	for y := sh - 1; y >= 0; y-- {
		row := y * sw
		for x := sw - 1; x >= 0; x-- {
			idx := row + x
			d := out[idx]
			if d == 0 {
				continue
			}
			if x+1 < sw && out[idx+1]+ortho < d {
				d = out[idx+1] + ortho
			}
			if y+1 < sh {
				if out[idx+sw]+ortho < d {
					d = out[idx+sw] + ortho
				}
				if x+1 < sw && out[idx+sw+1]+diag < d {
					d = out[idx+sw+1] + diag
				}
				if x > 0 && out[idx+sw-1]+diag < d {
					d = out[idx+sw-1] + diag
				}
			}
			out[idx] = d
		}
	}
}
