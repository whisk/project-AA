package mapgen

import (
	"math"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

type fordSite struct {
	Pos       vec.Vec2
	BankA     vec.Vec2
	BankB     vec.Vec2
	Normal    vec.Vec2
	HalfWidth float64
	HeavyOnly bool
}

type springSite struct {
	Pos        vec.Vec2 // center of the springhead pool
	UphillDir  vec.Vec2 // unit vector pointing behind the springhead (away from downstream creek)
	PoolRadius float64
}

type terrainFields struct {
	Heights   []float32 // W * H (1u)
	Surfaces  []uint8   // (W/2) * (H/2) (2u)
	WaterDist []float32 // (W/2) * (H/2) distance to nearest water cell in world units
	Wetness   []float32 // (W/2) * (H/2) normalized topographic wetness [0..1]
	PointBar  []float32 // (W/2) * (H/2) inner river bend point-bar strength [0..1]
	BaseH     float64
	Fords     []fordSite
	Overlooks []overlookSpec
	Springs   []springSite
	Eyots     []eyotSpec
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

	// Share exact macro relief seeds & watershed tilt with buildMacroSkeleton so rivers/creeks
	// follow the exact valleys of the synthesized 1u heightmap!
	seedPlain := zp.Skeleton.Relief.SeedPlain
	seedWarp := zp.Skeleton.Relief.SeedWarp
	seedHill := zp.Skeleton.Relief.SeedHill
	if seedPlain == 0 {
		seedPlain = int64(rng.Uint64() & 0x7fffffff)
		seedWarp = int64(rng.Uint64() & 0x7fffffff)
		seedHill = int64(rng.Uint64() & 0x7fffffff)
	}
	seedHumid := int64(rng.Uint64() & 0x7fffffff)
	seedSand := int64(rng.Uint64() & 0x7fffffff)

	// Spatial wavelengths governed by FeatureScale (0 = smaller patches, 1 = broad sweeping formations).
	plainFreq := 1.0 / vec.Lerp(150.0, 360.0, p.FeatureScale)
	hillFreq := 1.0 / vec.Lerp(110.0, 290.0, p.FeatureScale)
	warpAmp := vec.Lerp(18.0, 48.0, p.FeatureScale)

	// 1. Base European undulating plains + subtle watershed tilt + background rolling hills.
	plainAmp := 1.15 + 2.1*p.MountainAmount*(0.35+0.65*p.MountainHeight)
	bgHillAmp := 0.0
	if p.MountainAmount > 0.10 && p.MountainHeight > 0.05 {
		bgHillAmp = p.MountainAmount * vec.Lerp(2.0, 11.5, p.MountainHeight)
	}
	tiltDir := zp.Skeleton.Relief.TiltDir
	tiltAmp := zp.Skeleton.Relief.TiltAmp
	midX, midY := float64(W)*0.5, float64(H)*0.5
	invSpan := 1.0 / math.Max(1.0, math.Hypot(float64(W), float64(H))*0.5)

	for y := 0; y < H; y++ {
		fy := float64(y)
		rowOff := y * W
		for x := 0; x < W; x++ {
			fx := float64(x)
			wx := fx + warpAmp*FBM2D(fx*plainFreq*0.7, fy*plainFreq*0.7, seedWarp, 2)
			wy := fy + warpAmp*FBM2D(fx*plainFreq*0.7+19.3, fy*plainFreq*0.7-11.7, seedWarp+71, 2)

			nPlain := FBM2D(wx*plainFreq, wy*plainFreq, seedPlain, 3)
			proj := ((fx-midX)*tiltDir.X + (fy-midY)*tiltDir.Y) * invSpan
			hVal := baseH + nPlain*plainAmp - proj*tiltAmp
			// Never let background plain noise + watershed tilt dip below WaterLevel on its own
			// (only explicit rivers, lakes, creeks, and oxbows should flood below WaterLevel!).
			if minDry := waterLevel + 0.95; hVal < minDry {
				hVal = minDry
			}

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

	// 2. Stamp macro mountain massifs, cuesta escarpments & connected rolling foothill aprons/saddles
	// using smooth-max merging so adjacent ranges feel rooted in one continuous highland system.
	massifLift := make([]float32, W*H)
	for _, ap := range zp.Skeleton.Aprons {
		stampFoothillApron(massifLift, W, H, ap)
	}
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

	// 2B. Stamp high-ground tactical plateau overlooks (away from zone hubs) with 2-3 graded ramps.
	var activeOverlooks []overlookSpec
	for _, ov := range zp.Skeleton.Overlooks {
		nearHub := false
		for _, z := range zp.Zones {
			if ov.Center.Dist(z.HubPos) < ov.Radius+62.0 {
				nearHub = true
				break
			}
		}
		if nearHub {
			continue
		}
		stampOverlookPlateau(heights, W, H, ov, baseH, maxH)
		activeOverlooks = append(activeOverlooks, ov)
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

	// 4. Carve watershed rivers (with downstream widening & asymmetric meander banks),
	// lakes, and directed spring-fed/outlet shallow tributary creeks.
	pointBar := make([]float32, sw*sh)
	for _, rv := range zp.Skeleton.Rivers {
		carveRiverChannel(heights, pointBar, W, H, rv, waterLevel)
	}
	for _, lk := range zp.Skeleton.Lakes {
		carveLakeBasin(heights, W, H, lk, waterLevel)
	}
	var springs []springSite
	for _, cr := range zp.Skeleton.Creeks {
		if sp, ok := carveTributaryCreek(heights, W, H, cr, zp.Zones, waterLevel, rng); ok {
			springs = append(springs, sp)
		}
	}
	if len(zp.Skeleton.Confluences) > 0 {
		carveConfluenceFillets(heights, W, H, zp.Skeleton.Confluences, waterLevel)
	}

	// 5. Carve 1-2 graded shallow gravel/wading fords along rivers (away from hubs) for tactical flanking,
	// plus occasional mid-river vegetated eyots and oxbow backwater sloughs on wide bends.
	var fords []fordSite
	if len(zp.Skeleton.Rivers) > 0 && p.WaterAmount > 0.08 {
		fords = carveRiverFords(heights, W, H, zp, waterLevel, rng)
	}
	var eyots []eyotSpec
	if len(zp.Skeleton.Rivers) > 0 && p.WaterAmount >= 0.35 && W >= 1024 {
		eyots = sculptRiverEyotsAndOxbows(heights, pointBar, W, H, zp, fords, waterLevel, rng)
	}

	// 6. Fast thermal/talus relaxation pass: keeps terrain transitions smooth and rounded
	// while preserving genuinely impassable mountain slopes (> maxSlope) and rare alpine cliffs.
	thermalPasses := 5
	if p.MountainHeight >= 0.78 {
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
		PointBar:  pointBar,
		BaseH:     baseH,
		Fords:     fords,
		Overlooks: activeOverlooks,
		Springs:   springs,
		Eyots:     eyots,
	}

	// 7. Compute water distance, unified moisture field, and Humidity-driven surfaces (no mud; sand vs marsh/swamp mutually exclusive).
	paintNaturalSurfaces(tf, zp, p, cfg, prof, seedHumid, seedSand)
	// Paint mossy/marshy/swampy seepage aprons and rocky rims around creek springheads.
	paintSpringheadSurfaces(tf, zp.Skeleton.Lakes, W, H, waterLevel, prof)
	// Enforce strict dry-sand vs wet-marsh/swamp separation after springhead painting.
	enforceDryWetSeparation(tf.Surfaces, sw, sh, prof)
	// Paint subtle gravel ramp approaches on tactical plateau overlooks.
	paintOverlookRamps(tf, W, H, waterLevel)
	return tf
}

// syncWaterSurfaces guarantees strict consistency between the final 1u heightmap and the 2u
// surface grid so blue SurfWater paint can never linger on dry/elevated terrain above waterLevel,
// and re-enforces strict dry-sand vs wet-marsh/swamp non-coexistence.
func syncWaterSurfaces(heights []float32, surfaces []uint8, W, H int, waterLevel float64, prof BiomeProfile) {
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	orig := append([]uint8(nil), surfaces...)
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
				// Cell is dry above waterLevel — inherit adjacent beach/shore surface (rock/sand/marsh)
				// instead of blindly stamping a green grass stripe along rocky or sandy shorelines!
				bestSurf := prof.BaseSurface
				counts := [16]int{}
				for dy := -1; dy <= 1; dy++ {
					ny := cy + dy
					if ny < 0 || ny >= sh {
						continue
					}
					for dx := -1; dx <= 1; dx++ {
						nx := cx + dx
						if (dx == 0 && dy == 0) || nx < 0 || nx >= sw {
							continue
						}
						ns := orig[ny*sw+nx]
						if ns == SurfRock || ns == SurfSand || ns == SurfMarsh || ns == SurfSwamp {
							w := 1
							if dx == 0 || dy == 0 {
								w = 2
							}
							counts[ns] += w
						}
					}
				}
				bestCnt := 0
				for _, cand := range []uint8{SurfRock, SurfSand, SurfMarsh, SurfSwamp} {
					if counts[cand] > bestCnt {
						bestCnt = counts[cand]
						bestSurf = cand
					}
				}
				surfaces[idx] = bestSurf
			}
		}
	}
	enforceDryWetSeparation(surfaces, sw, sh, prof)
}

// exposeShallowRiverbedSurfaces converts shallow submerged SurfWater cells (0 < maxDepth <= MaxWadeDepth)
// into real underlying riverbed terrain (gravel_road on ford crossings, or nearest physical shore/bed soil
// such as sand, rock, scree, marsh, or swamp), reserving SurfWater ("deep_water") strictly for deep
// rivers and lakes beyond max wade depth.
func exposeShallowRiverbedSurfaces(heights []float32, surfaces []uint8, W, H int, waterLevel float64, biome string, fordMask []bool, gd *data.GameData) {
	if waterLevel <= 0 || len(surfaces) == 0 {
		return
	}
	if gd == nil {
		gd = defaultEmbeddedGameData()
	}
	maxWade := 1.45
	if gd != nil {
		maxWade = gd.MaxWadeDepth()
	}
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	prof := resolveBiomeProfile(biome)
	fallback := prof.BaseSurface
	if fallback == SurfGround && prof.DrySurface == SurfSand {
		fallback = SurfSand
	}

	orig := append([]uint8(nil), surfaces...)
	exposed := make([]bool, len(surfaces))
	isBedCandidate := func(s uint8) bool {
		return s != SurfWater && s != SurfLava && s != SurfRoad && s != SurfConcrete && s != SurfForestFloor
	}

	for cy := 0; cy < sh; cy++ {
		wy0, wy1 := cy*2, minInt(H-1, cy*2+1)
		for cx := 0; cx < sw; cx++ {
			idx := cy*sw + cx
			if orig[idx] != SurfWater {
				continue
			}
			wx0, wx1 := cx*2, minInt(W-1, cx*2+1)
			maxDep := 0.0
			for _, py := range [2]int{wy0, wy1} {
				for _, px := range [2]int{wx0, wx1} {
					if dep := waterLevel - float64(heights[py*W+px]); dep > maxDep {
						maxDep = dep
					}
				}
			}
			if maxDep > maxWade {
				continue // deep river or lake -> keep SurfWater ("deep_water")
			}
			exposed[idx] = true
			if len(fordMask) == len(surfaces) && fordMask[idx] {
				surfaces[idx] = SurfGravelRoad
				continue
			}
			rep := fallback
			found := false
			nearRock := false
			for r := 1; r <= 12 && !found; r++ {
				bestDistSq := 1 << 30
				for dy := -r; dy <= r; dy++ {
					ny := cy + dy
					if ny < 0 || ny >= sh {
						continue
					}
					for dx := -r; dx <= r; dx++ {
						if dx != -r && dx != r && dy != -r && dy != r {
							continue
						}
						nx := cx + dx
						if nx < 0 || nx >= sw {
							continue
						}
						cand := orig[ny*sw+nx]
						if cand == SurfRock || cand == SurfScree {
							nearRock = true
						}
						if !isBedCandidate(cand) {
							continue
						}
						d2 := dx*dx + dy*dy
						if d2 < bestDistSq {
							bestDistSq = d2
							rep = cand
							found = true
						}
					}
				}
			}
			if rep == SurfGround && nearRock {
				rep = SurfScree
			}
			surfaces[idx] = rep
		}
	}

	// Ensure newly exposed shallow riverbed sand cells never sit 8-adjacent to marsh/swamp.
	for cy := 0; cy < sh; cy++ {
		for cx := 0; cx < sw; cx++ {
			idx := cy*sw + cx
			if !exposed[idx] || surfaces[idx] != SurfSand {
				continue
			}
			nearWet := false
			for dy := -3; dy <= 3 && !nearWet; dy++ {
				ny := cy + dy
				if ny < 0 || ny >= sh {
					continue
				}
				for dx := -3; dx <= 3; dx++ {
					nx := cx + dx
					if nx < 0 || nx >= sw {
						continue
					}
					ns := surfaces[ny*sw+nx]
					if ns == SurfMarsh || ns == SurfSwamp {
						nearWet = true
						break
					}
				}
			}
			if nearWet {
				rep := prof.BaseSurface
				if rep == SurfSand {
					rep = SurfScree
				}
				surfaces[idx] = rep
			}
		}
	}
}

// enforceDryWetSeparation ensures dry sand never borders or coexists adjacent to wet marsh/swamp
// (separating them with at least a 6-unit buffer of natural base ground).
func enforceDryWetSeparation(surfaces []uint8, sw, sh int, prof BiomeProfile) {
	if prof.DrySurface == prof.BaseSurface {
		return
	}
	const sepCells = 3 // 6 world units minimum buffer
	isWet := func(s uint8) bool {
		return s == SurfMarsh || s == SurfSwamp
	}
	clearSand := make([]bool, len(surfaces))
	for cy := 0; cy < sh; cy++ {
		row := cy * sw
		for cx := 0; cx < sw; cx++ {
			if surfaces[row+cx] != SurfSand {
				continue
			}
			y0, y1 := maxInt(0, cy-sepCells), minInt(sh-1, cy+sepCells)
			x0, x1 := maxInt(0, cx-sepCells), minInt(sw-1, cx+sepCells)
			nearWet := false
			for ny := y0; ny <= y1 && !nearWet; ny++ {
				nrow := ny * sw
				for nx := x0; nx <= x1; nx++ {
					if isWet(surfaces[nrow+nx]) {
						nearWet = true
						break
					}
				}
			}
			if nearWet {
				clearSand[row+cx] = true
			}
		}
	}
	for i, c := range clearSand {
		if c {
			surfaces[i] = prof.BaseSurface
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
			if rg.CliffSide != 0 && bestSide*rg.CliffSide > 0 {
				// Rare localized rocky escarpment face
				profile = vec.Smoothstep(0.0, 0.48, u) * (0.76 + 0.32*RidgedFBM2D(warpX*0.022, warpY*0.022, rg.NoiseSeed+97, 3))
			} else if rg.Impassable {
				// Smooth rounded C1 alpine massif: gentle foothills curving smoothly into steep
				// impassable mountain slopes (0.68..1.12) without abrupt vertical cliff steps!
				ridgeField := RidgedFBM2D(warpX*0.020, warpY*0.020, rg.NoiseSeed+331, 3)
				broadMod := 0.5 + 0.5*FBM2D(warpX*0.015, warpY*0.015, rg.NoiseSeed+613, 2)
				env := vec.Smoothstep(0.0, 1.0, u)
				shaped := math.Pow(env, 1.02) * (0.50 + 0.38*ridgeField + 0.12*broadMod)
				profile = math.Pow(vec.Smoothstep(0.0, 1.0, shaped), 0.88)
			} else {
				profile = vec.Smoothstep(0.0, 1.0, u) * (0.78 + 0.28*FBM2D(warpX*0.018, warpY*0.018, rg.NoiseSeed+19, 3))
			}

			lift := rg.PeakHeight * endTaper * profile
			if rg.Impassable && mtnHeight >= 0.75 {
				lift *= 1.0 + 0.20*(mtnHeight-0.75)/0.25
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

// stampFoothillApron stamps a broad, low rolling piedmont link between two nearby mountain massifs
// with a distinct navigable saddle pass around SaddleFrac so mountain chains feel organically grounded.
func stampFoothillApron(heights []float32, W, H int, ap foothillApron) {
	ab := ap.B.Sub(ap.A)
	l2 := ab.LenSq()
	if l2 < 1e-4 {
		return
	}
	invL2 := 1.0 / l2
	pad := ap.HalfWidth + 6.0
	x0 := clampInt(int(math.Floor(math.Min(ap.A.X, ap.B.X)-pad)), 0, W-1)
	x1 := clampInt(int(math.Ceil(math.Max(ap.A.X, ap.B.X)+pad)), 0, W-1)
	y0 := clampInt(int(math.Floor(math.Min(ap.A.Y, ap.B.Y)-pad)), 0, H-1)
	y1 := clampInt(int(math.Ceil(math.Max(ap.A.Y, ap.B.Y)+pad)), 0, H-1)
	for y := y0; y <= y1; y++ {
		fy := float64(y)
		rowOff := y * W
		for x := x0; x <= x1; x++ {
			fx := float64(x)
			t := vec.Clamp(((fx-ap.A.X)*ab.X+(fy-ap.A.Y)*ab.Y)*invL2, 0, 1)
			px := ap.A.X + ab.X*t
			py := ap.A.Y + ab.Y*t
			d := math.Hypot(fx-px, fy-py)
			if d >= ap.HalfWidth {
				continue
			}
			u := 1.0 - d/ap.HalfWidth
			// Dip gently at the saddle so vehicles cross smoothly over a pass between massifs.
			saddleDip := 1.0 - 0.60*math.Exp(-math.Pow((t-ap.SaddleFrac)/0.22, 2))
			lift := ap.Lift * vec.Smoothstep(0, 1, u) * saddleDip
			if float32(lift) > heights[rowOff+x] {
				heights[rowOff+x] = float32(lift)
			}
		}
	}
}

func carveRiverChannel(heights []float32, pointBar []float32, W, H int, rv riverSpec, waterLevel float64) {
	if len(rv.Points) < 2 {
		return
	}
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	baseBankWidth := 26.0 + math.Min(18.0, rv.HalfWidth*0.32)
	valleyWidth := 46.0 + math.Min(36.0, rv.HalfWidth*0.65)
	curvs := computeRiverCurvatures(rv.Points)

	for i := 0; i+1 < len(rv.Points); i++ {
		a, b := rv.Points[i], rv.Points[i+1]
		ab := b.Sub(a)
		l2 := ab.LenSq()
		if l2 < 1e-6 {
			continue
		}
		segLen := math.Sqrt(l2)
		invL2 := 1.0 / l2
		tan := ab.Scale(1.0 / segLen)
		// Max possible half-width on this segment (accounts for downstream widening + meander point-bar).
		segMaxHW := math.Max(riverHalfWidthAt(rv, i, 0), riverHalfWidthAt(rv, i, 1)) * 1.25
		bankOuter := segMaxHW + baseBankWidth*1.48 + valleyWidth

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
				dx, dy := fx-px, fy-py
				d := math.Hypot(dx, dy)

				localHW := riverHalfWidthAt(rv, i, t)
				varW := localHW * (0.93 + 0.14*math.Sin(fx*0.035+fy*0.028))

				// Signed bend asymmetry:
				// signedSide > 0 = left of downstream tangent; curv > 0 = bending left.
				// Therefore bendSide > 0 is the INNER bend (point-bar), bendSide < 0 is the OUTER bend (cut-bank).
				curv := vec.Lerp(curvs[i], curvs[i+1], t)
				signedSide := tan.X*dy - tan.Y*dx
				sideSign := 0.0
				if d > 1e-4 {
					sideSign = signedSide / d
				}
				bendSide := sideSign * curv // +1 = inner point-bar, -1 = outer cut-bank

				bankWidth := baseBankWidth * vec.Clamp(1.0+0.42*bendSide, 0.70, 1.44)
				outerBank := varW + bankWidth
				outerValley := outerBank + valleyWidth*0.65
				if d >= outerValley {
					continue
				}

				// Shift thalweg slightly toward outer cut-bank and make inner point-bar shallower.
				localDepth := rv.Depth * vec.Clamp(1.0-0.18*bendSide, 0.78, 1.18)
				bedH := math.Max(0.15, waterLevel-localDepth)

				cur := float64(heights[rowOff+x])
				// Gently ease tall hills into a realistic European river valley so riverbanks stay smooth.
				valleyRim := math.Min(cur, waterLevel+4.8)
				valleyH := vec.Lerp(valleyRim, cur, vec.Smoothstep(outerBank*0.85, outerValley, d))
				var target float64
				if d < varW {
					// Smooth riverbed rising cleanly across waterLevel with gentle non-zero slope.
					u := vec.Clamp((d/varW-0.14)/0.86, 0, 1)
					s := u * u * (1.5 - 0.5*u)
					target = vec.Lerp(bedH, waterLevel, s)
				} else if d < outerBank {
					// Gentle Hermite riverbank: slope 0.30 at waterline (crisp edge), 0.0 at valley join.
					v := (d - varW) / (outerBank - varW)
					w := v * (0.30 + v*(2.40-1.70*v))
					target = vec.Lerp(waterLevel, valleyH, w)
				} else {
					target = valleyH
				}
				if target < cur {
					heights[rowOff+x] = float32(target)
				}

				// Record inner meander point-bar strength on the 2u surface grid for dry-sand / wet-marsh deposition.
				if bendSide > 0.25 && d >= varW*0.85 && d <= varW+16.0 && x%2 == 0 && y%2 == 0 {
					pb := vec.Smoothstep(0.25, 0.75, bendSide) * (1.0 - vec.Smoothstep(varW+4.0, varW+16.0, d))
					pIdx := clampInt(y/2, 0, sh-1)*sw + clampInt(x/2, 0, sw-1)
					if float32(pb) > pointBar[pIdx] {
						pointBar[pIdx] = float32(pb)
					}
				}
			}
		}
	}
}

// sculptRiverEyotsAndOxbows adds 1-2 streamlined vegetated mid-river islands (eyots) on wide
// reaches and an occasional shallow crescent oxbow backwater on strong river bends (away from hubs & fords).
func sculptRiverEyotsAndOxbows(heights []float32, pointBar []float32, W, H int, zp *zonePartition, fords []fordSite, waterLevel float64, rng *splitMixRNG) []eyotSpec {
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	var eyots []eyotSpec
	if len(zp.Skeleton.Rivers) == 0 {
		return nil
	}
	rv := zp.Skeleton.Rivers[0]
	if len(rv.Points) < 24 {
		return nil
	}
	curvs := computeRiverCurvatures(rv.Points)

	isClearSpot := func(pt vec.Vec2, minDist float64) bool {
		if pt.X < 64 || pt.X > float64(W-64) || pt.Y < 64 || pt.Y > float64(H-64) {
			return false
		}
		for _, z := range zp.Zones {
			if pt.Dist(z.HubPos) < minDist+48.0 {
				return false
			}
		}
		for _, fd := range fords {
			if pt.Dist(fd.Pos) < minDist+42.0 {
				return false
			}
		}
		for _, e := range eyots {
			if pt.Dist(e.Center) < 160.0 {
				return false
			}
		}
		return true
	}

	// 1. Occasional streamlined vegetated mid-river eyot(s) on wide straight-to-gentle reaches.
	maxEyots := 1
	if rv.HalfWidth >= 20.0 {
		maxEyots = 2
	}
	if rng.Chance(0.65) {
		for tries := 0; tries < 24 && len(eyots) < maxEyots; tries++ {
			idx := 6 + rng.Intn(len(rv.Points)-12)
			hw := riverHalfWidthAt(rv, idx, 0)
			if hw < 10.2 || math.Abs(curvs[idx]) > 0.45 {
				continue
			}
			c := rv.Points[idx]
			if !isClearSpot(c, math.Max(28.0, hw*1.15)) {
				continue
			}
			tan := rv.Points[idx+2].Sub(rv.Points[idx-2]).Norm()
			ey := eyotSpec{
				Center: c,
				Dir:    tan,
				Length: vec.Clamp(hw*rng.Range(1.15, 1.60), 14.0, 44.0),
				Width:  vec.Clamp(hw*rng.Range(0.24, 0.36), 3.6, 12.5),
				Height: rng.Range(0.95, 1.55),
			}
			// Widen the river gently around the eyot (barely needed on already-broad rivers) so both
			// channels stay flowing & readable, then raise the streamlined almond island above WaterLevel.
			perp := vec.V2(-tan.Y, tan.X)
			bowExtra := vec.Clamp(ey.Width*0.85-hw*0.12, 2.0, 7.0)
			span := math.Max(ey.Length*1.75, hw+bowExtra+24.0)
			x0 := clampInt(int(math.Floor(c.X-span)), 0, W-1)
			x1 := clampInt(int(math.Ceil(c.X+span)), 0, W-1)
			y0 := clampInt(int(math.Floor(c.Y-span)), 0, H-1)
			y1 := clampInt(int(math.Ceil(c.Y+span)), 0, H-1)
			for y := y0; y <= y1; y++ {
				rowOff := y * W
				for x := x0; x <= x1; x++ {
					rel := vec.V2(float64(x)-c.X, float64(y)-c.Y)
					along := rel.Dot(tan)
					across := rel.Dot(perp)
					// Almond-shaped island envelope.
					nu := along / ey.Length
					nv := across / (ey.Width * math.Max(0.25, 1.0-0.65*nu*nu))
					r2 := nu*nu + nv*nv
					if r2 < 1.0 {
						u := 1.0 - math.Sqrt(r2)
						target := waterLevel + ey.Height*vec.Smoothstep(0.0, 0.72, u)
						if target > float64(heights[rowOff+x]) {
							heights[rowOff+x] = float32(target)
						}
					} else if math.Abs(nu) < 1.65 {
						// Gracefully spindle-widen both side channels around the eyot with a smooth bell envelope.
						bell := vec.Smoothstep(1.65, 0.0, math.Abs(nu))
						bowW := hw + bowExtra*bell
						outerBow := bowW + 22.0
						ac := math.Abs(across)
						if ac < outerBow {
							cur := float64(heights[rowOff+x])
							var target float64
							if ac < bowW {
								u := vec.Clamp((ac/math.Max(1.0, bowW)-0.20)/0.80, 0, 1)
								target = vec.Lerp(waterLevel-1.35, waterLevel, u*u*(1.5-0.5*u))
							} else {
								v := (ac - bowW) / 22.0
								target = vec.Lerp(waterLevel, cur, v*(0.30+v*(2.40-1.70*v)))
							}
							if target < cur {
								heights[rowOff+x] = float32(vec.Lerp(cur, target, bell))
							}
						}
					}
				}
			}
			eyots = append(eyots, ey)
		}
	}

	// 2. Occasional detached crescent oxbow lake (old cut-off meander) beside a gentle river reach,
	// separated from the active river by a clean grassy/marshy levee so it never fuses into a blob.
	if rng.Chance(0.45) {
		for tries := 0; tries < 20; tries++ {
			idx := 8 + rng.Intn(len(rv.Points)-16)
			if math.Abs(curvs[idx]) > 0.28 {
				continue
			}
			c := rv.Points[idx]
			if !isClearSpot(c, 42.0) {
				continue
			}
			tan := rv.Points[idx+2].Sub(rv.Points[idx-2]).Norm()
			perp := vec.V2(-tan.Y, tan.X)
			side := 1.0
			if rng.Chance(0.5) {
				side = -1.0
			}
			outDir := perp.Scale(side)
			hw := riverHalfWidthAt(rv, idx, 0)
			oxR := rng.Range(20.0, 27.0) + math.Min(16.0, hw*0.35)
			oxHalfW := vec.Clamp(hw*rng.Range(0.24, 0.34), 3.6, 8.2)
			// Place center so the crescent's horns still stay cleanly >= 14u away from the river bank!
			oxCenter := c.Add(outDir.Scale(hw + 16.0))
			oxDepth := rng.Range(0.55, 0.85)
			bedH := math.Max(0.20, waterLevel-oxDepth)

			// Verify the entire crescent arc stays well-detached from the river channel and map borders.
			arcClear := true
			for aStep := -4; aStep <= 4; aStep++ {
				ang := float64(aStep) * 0.28 // ~-64..+64 deg around outDir
				arcDir := outDir.Rotate(ang)
				arcPt := oxCenter.Add(arcDir.Scale(oxR))
				if arcPt.X < 40 || arcPt.X > float64(W-40) || arcPt.Y < 40 || arcPt.Y > float64(H-40) {
					arcClear = false
					break
				}
				if dRv, _, _ := distPointToPolyline(arcPt, rv.Points); dRv < hw+oxHalfW+13.0 {
					arcClear = false
					break
				}
				for _, z := range zp.Zones {
					if arcPt.Dist(z.HubPos) < 52.0 {
						arcClear = false
						break
					}
				}
				if !arcClear {
					break
				}
			}
			if !arcClear {
				continue
			}

			span := oxR + oxHalfW + 14.0
			x0 := clampInt(int(math.Floor(oxCenter.X-span)), 0, W-1)
			x1 := clampInt(int(math.Ceil(oxCenter.X+span)), 0, W-1)
			y0 := clampInt(int(math.Floor(oxCenter.Y-span)), 0, H-1)
			y1 := clampInt(int(math.Ceil(oxCenter.Y+span)), 0, H-1)
			for y := y0; y <= y1; y++ {
				rowOff := y * W
				for x := x0; x <= x1; x++ {
					rel := vec.V2(float64(x)-oxCenter.X, float64(y)-oxCenter.Y)
					rLen := rel.Len()
					if rLen < 1.0 {
						continue
					}
					cosA := rel.Dot(outDir) / rLen
					// Clean ~140-deg C-shaped crescent curving away from the river, tapering smoothly to 0 at both horns!
					if cosA < 0.22 {
						continue
					}
					distRing := math.Abs(rLen - oxR)
					endTaper := vec.Smoothstep(0.22, 0.72, cosA)
					effHW := oxHalfW * endTaper
					outer := effHW + 10.0*vec.Smoothstep(0.22, 0.50, cosA)
					if outer < 0.5 || distRing >= outer {
						continue
					}
					cur := float64(heights[rowOff+x])
					var target float64
					if distRing < effHW && effHW > 0.35 {
						u := distRing / effHW
						target = vec.Lerp(bedH, waterLevel, u*u*(1.5-0.5*u))
					} else if outer > effHW+0.25 {
						v := (distRing - effHW) / (outer - effHW)
						w := v * (0.30 + v*(2.40-1.70*v))
						target = vec.Lerp(waterLevel, cur, w)
					} else {
						target = cur
					}
					if target < cur {
						heights[rowOff+x] = float32(target)
					}
					if distRing < outer && x%2 == 0 && y%2 == 0 {
						pIdx := clampInt(y/2, 0, sh-1)*sw + clampInt(x/2, 0, sw-1)
						if 0.60 > pointBar[pIdx] {
							pointBar[pIdx] = 0.60
						}
					}
				}
			}
			break
		}
	}
	return eyots
}

func carveLakeBasin(heights []float32, W, H int, lk lakeSpec, waterLevel float64) {
	maxR := math.Max(lk.RX, lk.RY)*2.35 + 32.0
	x0 := clampInt(int(math.Floor(lk.Center.X-maxR)), 0, W-1)
	x1 := clampInt(int(math.Ceil(lk.Center.X+maxR)), 0, W-1)
	y0 := clampInt(int(math.Floor(lk.Center.Y-maxR)), 0, H-1)
	y1 := clampInt(int(math.Ceil(lk.Center.Y+maxR)), 0, H-1)
	bedH := math.Max(0.15, waterLevel-lk.Depth)

	// Gentle outer beach & basin rim in normalized radius.
	const outerND = 1.68
	const valleyND = 2.05
	for y := y0; y <= y1; y++ {
		rowOff := y * W
		for x := x0; x <= x1; x++ {
			nd := lakeNormalizedDist(vec.V2(float64(x), float64(y)), lk)
			if nd >= valleyND {
				continue
			}
			cur := float64(heights[rowOff+x])
			// Gently ease tall lakeside hills into a natural lake basin rim so shores stay smooth.
			basinRim := math.Min(cur, waterLevel+5.2)
			basinH := vec.Lerp(basinRim, cur, vec.Smoothstep(outerND*0.85, valleyND, nd))
			var target float64
			if nd < 1.0 {
				// Smooth deep basin rising with a gentle non-zero beach slope at nd == 1.0.
				u := vec.Clamp((nd-0.15)/0.85, 0, 1)
				s := u * u * (1.5 - 0.5*u)
				target = vec.Lerp(bedH, waterLevel, s)
			} else if nd < outerND {
				// Gentle Hermite lakeshore: small non-zero slope at waterline, C1-smooth into basinH.
				v := (nd - 1.0) / (outerND - 1.0)
				w := v * (0.30 + v*(2.40-1.70*v))
				target = vec.Lerp(waterLevel, basinH, w)
			} else {
				target = basinH
			}
			if target < cur {
				heights[rowOff+x] = float32(target)
			}
		}
	}
}

func stampOverlookPlateau(heights []float32, W, H int, ov overlookSpec, baseH, maxH float64) {
	topH := math.Min(maxH-4.0, baseH+ov.Elevation)
	rimOuter := ov.Radius + 22.0
	rampLen := ov.Radius + 38.0
	outer := rampLen + 14.0
	x0 := clampInt(int(math.Floor(ov.Center.X-outer)), 0, W-1)
	x1 := clampInt(int(math.Ceil(ov.Center.X+outer)), 0, W-1)
	y0 := clampInt(int(math.Floor(ov.Center.Y-outer)), 0, H-1)
	y1 := clampInt(int(math.Ceil(ov.Center.Y+outer)), 0, H-1)

	// 1. Raise the smooth tactical hilltop plateau.
	for y := y0; y <= y1; y++ {
		dy := float64(y) - ov.Center.Y
		rowOff := y * W
		for x := x0; x <= x1; x++ {
			dx := float64(x) - ov.Center.X
			d := math.Hypot(dx, dy)
			if d >= rimOuter {
				continue
			}
			w := 1.0 - vec.Smoothstep(ov.Radius*0.85, rimOuter, d)
			cur := float64(heights[rowOff+x])
			nh := vec.Lerp(cur, topH, w)
			if nh > cur {
				heights[rowOff+x] = float32(nh)
			}
		}
	}

	// 2. Grade 2-3 wide XL-passable ramps (width ~14u, slope <= 0.22) down from the plateau rim.
	for _, ang := range ov.RampAngles {
		dir := vec.FromAngle(ang)
		pStart := ov.Center.Add(dir.Scale(ov.Radius * 0.78))
		pEnd := ov.Center.Add(dir.Scale(rampLen))
		ex := clampInt(int(math.Round(pEnd.X)), 0, W-1)
		ey := clampInt(int(math.Round(pEnd.Y)), 0, H-1)
		endH := float64(heights[ey*W+ex])
		ab := pEnd.Sub(pStart)
		l2 := math.Max(1.0, ab.LenSq())
		for y := y0; y <= y1; y++ {
			fy := float64(y)
			rowOff := y * W
			for x := x0; x <= x1; x++ {
				fx := float64(x)
				t := ((fx-pStart.X)*ab.X + (fy-pStart.Y)*ab.Y) / l2
				if t < -0.05 || t > 1.05 {
					continue
				}
				tc := vec.Clamp(t, 0, 1)
				px := pStart.X + ab.X*tc
				py := pStart.Y + ab.Y*tc
				lat := math.Hypot(fx-px, fy-py)
				if lat >= 14.0 {
					continue
				}
				rampH := vec.Lerp(topH, endH, vec.Smoothstep(0, 1, tc))
				w := (1.0 - vec.Smoothstep(6.5, 14.0, lat)) * (1.0 - vec.Smoothstep(0.88, 1.05, math.Abs(t-0.5)*2.0))
				cur := float64(heights[rowOff+x])
				heights[rowOff+x] = float32(vec.Lerp(cur, rampH, w))
			}
		}
	}
}

func paintOverlookRamps(tf *terrainFields, W, H int, waterLevel float64) {
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	for _, ov := range tf.Overlooks {
		for _, ang := range ov.RampAngles {
			dir := vec.FromAngle(ang)
			p0 := ov.Center.Add(dir.Scale(ov.Radius * 0.85))
			p1 := ov.Center.Add(dir.Scale(ov.Radius + 36.0))
			steps := 22
			for i := 0; i <= steps; i++ {
				pt := p0.Lerp(p1, float64(i)/float64(steps))
				cx, cy := clampInt(int(pt.X)/2, 0, sw-1), clampInt(int(pt.Y)/2, 0, sh-1)
				for dy := -2; dy <= 2; dy++ {
					for dx := -2; dx <= 2; dx++ {
						if dx*dx+dy*dy > 5 {
							continue
						}
						nx, ny := clampInt(cx+dx, 0, sw-1), clampInt(cy+dy, 0, sh-1)
						idx := ny*sw + nx
						if tf.Surfaces[idx] == SurfWater || tf.Surfaces[idx] == SurfRoad {
							continue
						}
						if float64(tf.Heights[clampInt(ny*2+1, 0, H-1)*W+clampInt(nx*2+1, 0, W-1)]) >= waterLevel+0.3 {
							tf.Surfaces[idx] = SurfGravelRoad
						}
					}
				}
			}
		}
	}
}

func carveTributaryCreek(heights []float32, W, H int, cr riverSpec, zones []zoneNode, waterLevel float64, rng *splitMixRNG) (springSite, bool) {
	if len(cr.Points) < 4 {
		return springSite{}, false
	}
	const bankW = 13.0

	// Convention: cr.Points is strictly upstream (Points[0]) -> downstream (Points[len-1]).
	// Gently deflect interior creek points around settlement/factory hubs while keeping
	// the anchored mouth Y-collar (last ~9 points for inflow creeks, first 4 for lake outlets) fixed.
	work := append([]vec.Vec2(nil), cr.Points...)
	loDef, hiDef := 0, maxInt(0, len(work)-9)
	if cr.IsOutlet {
		loDef, hiDef = 4, len(work)
		if cr.JoinsWater {
			hiDef = maxInt(loDef, len(work)-6)
		}
	}
	for pass := 0; pass < 5; pass++ {
		for i := loDef; i < hiDef; i++ {
			pt := work[i]
			for _, z := range zones {
				off := pt.Sub(z.HubPos)
				d := off.Len()
				const hubClear = 58.0
				if d < hubClear {
					var pushDir vec.Vec2
					if d > 1e-3 {
						pushDir = off.Scale(1.0 / d)
					} else {
						pushDir = vec.V2(1, 0)
					}
					pt = pt.Add(pushDir.Scale((hubClear - d) * 0.55))
				}
			}
			work[i] = pt
		}
		if len(work) > 5 {
			smoothed := append([]vec.Vec2(nil), work...)
			for i := maxInt(1, loDef); i < minInt(len(work)-1, hiDef); i++ {
				smoothed[i] = work[i-1].Scale(0.22).Add(work[i].Scale(0.56)).Add(work[i+1].Scale(0.22))
			}
			work = smoothed
		}
	}

	var pts []vec.Vec2
	offMapSpring := cr.IsOutlet // outlet brooks leave a lake (no springhead at Points[0])
	if cr.IsOutlet {
		// Outlet brook: walk downstream from lake shore (0) toward river/map border (len-1).
		activeEnd := 0
		for i := 0; i < len(work); i++ {
			pt := work[i]
			if i >= 2 {
				if pt.X < 2 || pt.X > float64(W-3) || pt.Y < 2 || pt.Y > float64(H-3) {
					activeEnd = i
					break
				}
				nearHub := false
				for _, z := range zones {
					if pt.Dist(z.HubPos) < 44.0 {
						nearHub = true
						break
					}
				}
				if nearHub {
					break
				}
				hx := clampInt(int(math.Round(pt.X)), 0, W-1)
				hy := clampInt(int(math.Round(pt.Y)), 0, H-1)
				mid := work[i-1].Lerp(pt, 0.5)
				mx := clampInt(int(math.Round(mid.X)), 0, W-1)
				my := clampInt(int(math.Round(mid.Y)), 0, H-1)
				if float64(heights[hy*W+hx]) > waterLevel+6.2 || float64(heights[my*W+mx]) > waterLevel+6.2 {
					break
				}
			}
			activeEnd = i
		}
		if activeEnd < 5 {
			return springSite{}, false
		}
		pts = work[:activeEnd+1]
	} else {
		// Inflow brook: walk UPSTREAM from mouth (len-1) toward spring/border (0) so the carved
		// creek is always continuously connected to its downstream river/lake mouth!
		activeStart := len(work) - 1
		exitedMap := false
		for i := len(work) - 1; i >= 0; i-- {
			pt := work[i]
			if i <= len(work)-3 {
				if pt.X < 2 || pt.X > float64(W-3) || pt.Y < 2 || pt.Y > float64(H-3) {
					activeStart = i
					exitedMap = true
					break
				}
				nearHub := false
				for _, z := range zones {
					if pt.Dist(z.HubPos) < 44.0 {
						nearHub = true
						break
					}
				}
				if nearHub {
					break
				}
				hx := clampInt(int(math.Round(pt.X)), 0, W-1)
				hy := clampInt(int(math.Round(pt.Y)), 0, H-1)
				mid := work[i+1].Lerp(pt, 0.5)
				mx := clampInt(int(math.Round(mid.X)), 0, W-1)
				my := clampInt(int(math.Round(mid.Y)), 0, H-1)
				if float64(heights[hy*W+hx]) > waterLevel+6.2 || float64(heights[my*W+mx]) > waterLevel+6.2 {
					break
				}
			}
			activeStart = i
		}
		if len(work)-1-activeStart < 5 {
			return springSite{}, false
		}
		pts = work[activeStart:]
		upTip := pts[0]
		offMapSpring = exitedMap || upTip.X <= 22 || upTip.X >= float64(W-23) || upTip.Y <= 22 || upTip.Y >= float64(H-23)
	}

	nSeg := len(pts) - 1
	upWidthScale := 0.56
	if offMapSpring {
		upWidthScale = 0.76
	}
	// Precompute cumulative arc distance to the downstream mouth (pts[nSeg]) so mouth flare
	// and gradual bed deepening happen smoothly over the final ~48u approaching the parent river/lake.
	distToMouth := make([]float64, len(pts))
	for i := nSeg - 1; i >= 0; i-- {
		distToMouth[i] = distToMouth[i+1] + pts[i].Dist(pts[i+1])
	}
	const mouthFlareLen = 48.0
	hasMouthFlare := cr.JoinsWater || !cr.IsOutlet

	// 1. Carve the tapered brook channel: narrower upstream (frac=0), widening smoothly
	// toward the downstream river/lake mouth (frac=1) with a flared estuary bell & gradual deepening.
	for i := 0; i < nSeg; i++ {
		a, b := pts[i], pts[i+1]
		ab := b.Sub(a)
		l2 := ab.LenSq()
		if l2 < 1e-6 {
			continue
		}
		invL2 := 1.0 / l2
		frac0 := float64(i) / float64(nSeg)
		frac1 := float64(i+1) / float64(nSeg)
		dm0 := math.Max(0.0, distToMouth[i]-cr.MouthInset)
		dm1 := math.Max(0.0, distToMouth[i+1]-cr.MouthInset)
		maxSegHalfW := cr.HalfWidth * 1.18
		if hasMouthFlare && math.Min(dm0, dm1) < mouthFlareLen {
			maxSegHalfW = cr.HalfWidth * 2.45
		}
		outerMax := maxSegHalfW + bankW
		x0 := clampInt(int(math.Floor(math.Min(a.X, b.X)-outerMax-1)), 0, W-1)
		x1 := clampInt(int(math.Ceil(math.Max(a.X, b.X)+outerMax+1)), 0, W-1)
		y0 := clampInt(int(math.Floor(math.Min(a.Y, b.Y)-outerMax-1)), 0, H-1)
		y1 := clampInt(int(math.Ceil(math.Max(a.Y, b.Y)+outerMax+1)), 0, H-1)

		for y := y0; y <= y1; y++ {
			fy := float64(y)
			rowOff := y * W
			for x := x0; x <= x1; x++ {
				fx := float64(x)
				t := vec.Clamp(((fx-a.X)*ab.X+(fy-a.Y)*ab.Y)*invL2, 0, 1)
				d := math.Hypot(fx-(a.X+ab.X*t), fy-(a.Y+ab.Y*t))
				frac := vec.Lerp(frac0, frac1, t)
				halfW := cr.HalfWidth * vec.Lerp(upWidthScale, 1.16, frac)
				localDepth := cr.Depth * vec.Lerp(0.80, 1.10, frac)
				if hasMouthFlare {
					dm := vec.Lerp(dm0, dm1, t)
					if dm < mouthFlareLen {
						flare := vec.Smoothstep(mouthFlareLen, 0.0, dm)
						f2 := flare * flare
						halfW *= 1.0 + 1.05*f2
						localDepth = vec.Lerp(localDepth, math.Max(localDepth*3.4, 1.45), f2)
					}
				}
				outer := halfW + bankW
				if d >= outer {
					continue
				}
				cur := float64(heights[rowOff+x])
				bedH := math.Max(0.20, waterLevel-localDepth)
				var target float64
				if d < halfW {
					u := d / halfW
					target = vec.Lerp(bedH, waterLevel, u*u*(1.5-0.5*u))
				} else {
					v := (d - halfW) / (outer - halfW)
					w := v * (0.30 + v*(2.40-1.70*v))
					target = vec.Lerp(waterLevel, cur, w)
				}
				if target < cur {
					heights[rowOff+x] = float32(target)
				}
			}
		}
	}

	// If the creek flows in from beyond the map border or drains out of a lake, skip sculpting a spring pool.
	if offMapSpring {
		return springSite{}, false
	}

	// 2. Sculpt a natural springhead at the upstream tip (pts[0]): a small organic clear spring pool
	// nestled against a low mossy/rocky springhead bank wrapping the uphill 180° arc.
	springPos := pts[0]
	nextPt := pts[minInt(len(pts)-1, 2)]
	uphillDir := springPos.Sub(nextPt).Norm()
	if uphillDir.LenSq() < 0.1 {
		uphillDir = vec.V2(1, 0)
	}
	poolR := rng.Range(5.8, 7.4)
	poolDepth := 0.58 // deeper clear blue spring eye, still safely wadeable/shallow
	poolBedH := math.Max(0.20, waterLevel-poolDepth)
	bermCenter := springPos.Add(uphillDir.Scale(poolR + 7.5))
	bermLift := rng.Range(1.5, 2.4)
	warpSeed := int64(rng.Uint64() & 0x7fffffff)

	span := poolR + 24.0
	sx0 := clampInt(int(math.Floor(springPos.X-span)), 0, W-1)
	sx1 := clampInt(int(math.Ceil(springPos.X+span)), 0, W-1)
	sy0 := clampInt(int(math.Floor(springPos.Y-span)), 0, H-1)
	sy1 := clampInt(int(math.Ceil(springPos.Y+span)), 0, H-1)

	// 2A. Raise a gentle natural hillside springhead bank behind the pool first.
	for y := sy0; y <= sy1; y++ {
		fy := float64(y)
		rowOff := y * W
		for x := sx0; x <= sx1; x++ {
			fx := float64(x)
			rel := vec.V2(fx-springPos.X, fy-springPos.Y)
			dSpring := rel.Len()
			if dSpring < poolR+1.5 {
				continue
			}
			// Concentrate the low earthy/rocky bank on the uphill crescent behind the spring.
			along := rel.Dot(uphillDir)
			if along < -poolR*0.25 {
				continue
			}
			dBerm := vec.V2(fx-bermCenter.X, fy-bermCenter.Y).Len()
			if dBerm >= 18.0 {
				continue
			}
			wBerm := (1.0 - vec.Smoothstep(4.5, 18.0, dBerm)) * vec.Smoothstep(poolR+1.5, poolR+7.0, dSpring)
			wBerm *= vec.Smoothstep(-poolR*0.25, poolR*0.65, along)
			if wBerm > 0.005 {
				heights[rowOff+x] += float32(bermLift * wBerm)
			}
		}
	}

	// 2B. Carve the slightly irregular organic spring pool basin into the ground.
	const poolBankW = 11.0
	for y := sy0; y <= sy1; y++ {
		fy := float64(y)
		rowOff := y * W
		for x := sx0; x <= sx1; x++ {
			fx := float64(x)
			d := math.Hypot(fx-springPos.X, fy-springPos.Y)
			// Organic edge wobble so the spring pool never looks like a geometric circle.
			wobble := 1.0 + 0.16*FBM2D(fx*0.14, fy*0.14, warpSeed, 2)
			effR := poolR * wobble
			outer := effR + poolBankW
			if d >= outer {
				continue
			}
			cur := float64(heights[rowOff+x])
			var target float64
			if d < effR {
				u := vec.Clamp((d/effR-0.15)/0.85, 0, 1)
				target = vec.Lerp(poolBedH, waterLevel, u*u*(1.5-0.5*u))
			} else {
				v := (d - effR) / (outer - effR)
				w := v * (0.30 + v*(2.40-1.70*v))
				target = vec.Lerp(waterLevel, cur, w)
			}
			if target < cur {
				heights[rowOff+x] = float32(target)
			}
		}
	}

	return springSite{
		Pos:        springPos,
		UphillDir:  uphillDir,
		PoolRadius: poolR,
	}, true
}

// carveConfluenceFillets sculpts smooth, organic downstream-widening confluence basins and
// rounded bank fillets at every river–river and creek–river junction so tributaries sweep
// naturally into widened parent channels instead of meeting at rigid 90-degree corners.
func carveConfluenceFillets(heights []float32, W, H int, confluences []confluenceSpec, waterLevel float64) {
	carveEllipticBasin := func(center, axisDir vec.Vec2, rAlong, rAcross, depth, bankW float64) {
		if rAlong < 2.0 || rAcross < 2.0 || depth <= 0.05 {
			return
		}
		dir := axisDir.Norm()
		if dir.LenSq() < 0.1 {
			dir = vec.V2(1, 0)
		}
		perp := vec.V2(-dir.Y, dir.X)
		maxR := math.Max(rAlong, rAcross) + bankW
		x0 := clampInt(int(math.Floor(center.X-maxR-1)), 0, W-1)
		x1 := clampInt(int(math.Ceil(center.X+maxR+1)), 0, W-1)
		y0 := clampInt(int(math.Floor(center.Y-maxR-1)), 0, H-1)
		y1 := clampInt(int(math.Ceil(center.Y+maxR+1)), 0, H-1)
		bedH := math.Max(0.20, waterLevel-depth)

		for y := y0; y <= y1; y++ {
			fy := float64(y)
			rowOff := y * W
			for x := x0; x <= x1; x++ {
				fx := float64(x)
				rel := vec.V2(fx-center.X, fy-center.Y)
				al := rel.Dot(dir)
				ac := rel.Dot(perp)
				// Normalized elliptical distance (1.0 at waterline rim).
				nd := math.Hypot(al/rAlong, ac/rAcross)
				// Approximate world distance past the waterline rim for consistent smooth bank slope.
				scaleR := math.Min(rAlong, rAcross)
				bankNorm := bankW / math.Max(4.0, scaleR)
				outerN := 1.0 + bankNorm
				if nd >= outerN {
					continue
				}
				cur := float64(heights[rowOff+x])
				var target float64
				if nd < 1.0 {
					target = vec.Lerp(bedH, waterLevel, nd*nd*(1.5-0.5*nd))
				} else {
					v := (nd - 1.0) / bankNorm
					w := v * (0.30 + v*(2.40-1.70*v))
					target = vec.Lerp(waterLevel, cur, w)
				}
				if target < cur {
					heights[rowOff+x] = float32(target)
				}
			}
		}
	}

	for _, cf := range confluences {
		down := cf.DownDir.Norm()
		trib := cf.TribDir.Norm()
		if down.LenSq() < 0.1 || trib.LenSq() < 0.1 {
			continue
		}
		tribUp := trib.Scale(-1)
		tribSide := vec.V2(-down.Y, down.X)
		if tribUp.Dot(tribSide) < 0 {
			tribSide = tribSide.Scale(-1)
		}

		// Anchor bank-edge shoulder fillets directly on the riverbank mouth (at cf.MainHalfW from centerline)
		// so both small streams and grand 90u-wide huge-map rivers get crisp, proportional rounded confluences!
		bankPt := cf.Pos.Add(tribSide.Scale(cf.MainHalfW * 0.90))
		effScale := math.Min(cf.MainHalfW, 13.0)
		if !cf.IsCreek {
			effScale = math.Min(cf.MainHalfW, 24.0)
		}

		// 1. Downstream confluence scour & widening basin: seamlessly opens the parent channel.
		basinCenter := cf.Pos.Add(down.Scale(effScale*0.50 + cf.TribHalfW*0.55)).Add(tribSide.Scale(cf.MainHalfW*0.18 + cf.TribHalfW*0.24))
		carveEllipticBasin(
			basinCenter, down,
			effScale*1.40+cf.TribHalfW*1.65,
			cf.MainHalfW*0.84+cf.TribHalfW*0.55,
			cf.MainDepth*0.76,
			16.0,
		)

		// 2. Downstream outer shoulder fillet: gently rounds the concave bank corner where tributary enters river.
		bis := down.Add(trib).Norm()
		if bis.LenSq() < 0.1 {
			bis = down
		}
		filletDepth := cf.MainDepth * 0.50
		if cf.IsCreek {
			filletDepth = math.Min(cf.MainDepth*0.38, 1.15)
		}
		downFilletCenter := bankPt.Add(down.Scale(effScale*0.42 + cf.TribHalfW*0.65)).Sub(tribSide.Scale(effScale * 0.22))
		carveEllipticBasin(
			downFilletCenter, bis,
			effScale*0.72+cf.TribHalfW*1.05,
			effScale*0.32+cf.TribHalfW*0.52,
			filletDepth,
			14.0,
		)

		// 3. Upstream mouth funnel fillet: widens & deepens the joining mouth smoothly into the riverbank.
		upFilletCenter := bankPt.Add(tribUp.Scale(effScale*0.18 + cf.TribHalfW*0.65))
		carveEllipticBasin(
			upFilletCenter, trib,
			effScale*0.55+cf.TribHalfW*1.00,
			cf.TribHalfW*1.18+effScale*0.12,
			math.Max(0.75, filletDepth*0.85),
			13.0,
		)
	}
}

// paintSpringheadSurfaces paints damp marsh/swamp seepage and exposed stone along the uphill rim
// of each natural creek springhead (respecting sandy/rocky lake shore halos so wet seepage never
// contaminates a sandy or rocky lake!).
func paintSpringheadSurfaces(tf *terrainFields, lakes []lakeSpec, W, H int, waterLevel float64, prof BiomeProfile) {
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	for _, sp := range tf.Springs {
		outerR := sp.PoolRadius + 13.0
		cx0 := clampInt(int(math.Floor((sp.Pos.X-outerR)/2.0)), 0, sw-1)
		cx1 := clampInt(int(math.Ceil((sp.Pos.X+outerR)/2.0)), 0, sw-1)
		cy0 := clampInt(int(math.Floor((sp.Pos.Y-outerR)/2.0)), 0, sh-1)
		cy1 := clampInt(int(math.Ceil((sp.Pos.Y+outerR)/2.0)), 0, sh-1)
		for cy := cy0; cy <= cy1; cy++ {
			wy := float64(cy*2 + 1)
			for cx := cx0; cx <= cx1; cx++ {
				wx := float64(cx*2 + 1)
				rel := vec.V2(wx-sp.Pos.X, wy-sp.Pos.Y)
				d := rel.Len()
				if d < sp.PoolRadius*0.85 || d > outerR {
					continue
				}
				idx := cy*sw + cx
				if tf.Surfaces[idx] == SurfWater || tf.Surfaces[idx] == SurfRoad || tf.Surfaces[idx] == SurfConcrete {
					continue
				}
				hv := float64(tf.Heights[clampInt(cy*2+1, 0, H-1)*W+clampInt(cx*2+1, 0, W-1)])
				if hv < waterLevel {
					continue
				}
				inNonMarshLake := false
				pt := vec.V2(wx, wy)
				for _, lk := range lakes {
					if lk.ShoreType != "marsh" && lakeNormalizedDist(pt, lk) < 1.85 {
						inNonMarshLake = true
						break
					}
				}
				along := rel.Dot(sp.UphillDir) / math.Max(1.0, d)
				if along > 0.35 && d < sp.PoolRadius+6.5 {
					tf.Surfaces[idx] = prof.MountainSurface // mossy/stony springhead lip
				} else if !inNonMarshLake && d < sp.PoolRadius+7.5 {
					tf.Surfaces[idx] = prof.WetSurface // deep mossy swamp rim around spring pool
				} else if !inNonMarshLake && d < sp.PoolRadius+12.0 && along > -0.2 {
					tf.Surfaces[idx] = prof.WetFringe // vegetated marsh seepage
				}
			}
		}
	}
}

func carveRiverFords(heights []float32, W, H int, zp *zonePartition, waterLevel float64, rng *splitMixRNG) []fordSite {
	var fords []fordSite
	for _, rv := range zp.Skeleton.Rivers {
		if len(rv.Points) < 12 {
			continue
		}
		numFords := 1
		if len(rv.Points) >= 28 && rng.Chance(0.65) {
			numFords = 2
		}
		for f := 0; f < numFords; f++ {
			idx := -1
			var pt vec.Vec2
			var localHW float64
			for tries := 0; tries < 8; tries++ {
				frac := (float64(f)+0.5)/float64(numFords) + rng.Range(-0.16, 0.16)
				candIdx := clampInt(int(frac*float64(len(rv.Points)-1)), 4, len(rv.Points)-5)
				candPt := rv.Points[candIdx]
				candHW := riverHalfWidthAt(rv, candIdx, 0)
				blocked := false
				for _, z := range zp.Zones {
					if candPt.Dist(z.HubPos) < candHW+40.0 {
						blocked = true
						break
					}
				}
				if !blocked {
					for _, cf := range zp.Skeleton.Confluences {
						if candPt.Dist(cf.Pos) < cf.MainHalfW+cf.TribHalfW+56.0 {
							blocked = true
							break
						}
					}
				}
				if !blocked {
					for _, prev := range fords {
						if candPt.Dist(prev.Pos) < 120.0 {
							blocked = true
							break
						}
					}
				}
				if !blocked {
					idx = candIdx
					pt = candPt
					localHW = candHW
					break
				}
			}
			if idx < 0 {
				continue
			}

			tan := rv.Points[idx+2].Sub(rv.Points[idx-2]).Norm()
			norm := vec.V2(-tan.Y, tan.X)
			heavyOnly := f == 1 && rng.Chance(0.45)
			fordDepth := 0.44 // shallow all-unit gravel ford
			if heavyOnly {
				fordDepth = 0.84 // heavy tank / robot wading ford
			}
			fordH := waterLevel - fordDepth

			// Grade riverbed shallow + smooth sandy/gravel ramp approaches on both banks!
			bankSpan := localHW + 18.0
			halfW := 9.5
			pA := pt.Add(norm.Scale(-bankSpan))
			pB := pt.Add(norm.Scale(bankSpan))
			ab := pB.Sub(pA)
			l2 := math.Max(1.0, ab.LenSq())

			x0 := clampInt(int(math.Floor(math.Min(pA.X, pB.X)-halfW-8)), 0, W-1)
			x1 := clampInt(int(math.Ceil(math.Max(pA.X, pB.X)+halfW+8)), 0, W-1)
			y0 := clampInt(int(math.Floor(math.Min(pA.Y, pB.Y)-halfW-8)), 0, H-1)
			y1 := clampInt(int(math.Ceil(math.Max(pA.Y, pB.Y)+halfW+8)), 0, H-1)
			for y := y0; y <= y1; y++ {
				fy := float64(y)
				rowOff := y * W
				for x := x0; x <= x1; x++ {
					fx := float64(x)
					t := ((fx-pA.X)*ab.X + (fy-pA.Y)*ab.Y) / l2
					if t < 0 || t > 1 {
						continue
					}
					px := pA.X + ab.X*t
					py := pA.Y + ab.Y*t
					lat := math.Hypot(fx-px, fy-py)
					if lat >= halfW+6.0 {
						continue
					}
					wLat := 1.0 - vec.Smoothstep(halfW*0.60, halfW+6.0, lat)
					cur := float64(heights[rowOff+x])
					if cur < fordH {
						heights[rowOff+x] = float32(vec.Lerp(cur, fordH, wLat))
					} else if cur > waterLevel+0.15 {
						// Smoothly ease tall riverbanks down to gentle wading ramps (~slope 0.14).
						distFromCenter := math.Abs(t-0.5) * 2.0 * bankSpan
						if distFromCenter > localHW*0.85 {
							rampT := vec.Clamp((distFromCenter-localHW*0.85)/(bankSpan-localHW*0.85), 0, 1)
							targetBank := vec.Lerp(waterLevel+0.10, cur, vec.Smoothstep(0, 1, rampT))
							if targetBank < cur {
								heights[rowOff+x] = float32(vec.Lerp(cur, targetBank, wLat*0.85))
							}
						}
					}
				}
			}

			fords = append(fords, fordSite{
				Pos:       pt,
				BankA:     pt.Add(norm.Scale(-(localHW + 10.0))),
				BankB:     pt.Add(norm.Scale(localHW + 10.0)),
				Normal:    norm,
				HalfWidth: halfW,
				HeavyOnly: heavyOnly,
			})
		}
	}
	return fords
}

// paintVisibleFords paints clear sandy/gravel bank ramps and short dirt approach tracks leading
// down into each river ford (skipping any ford already overlapped by a highway causeway).
func paintVisibleFords(tf *terrainFields, rn *roadNetwork, W, H int, waterLevel float64) {
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	for _, fd := range tf.Fords {
		skip := false
		for _, br := range rn.Crossings {
			if fd.Pos.Dist(br.Pos) < 36.0 {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		for _, side := range [2]float64{-1, 1} {
			pWater := fd.Pos.Add(fd.Normal.Scale(side * 6.0))
			pShore := fd.Pos.Add(fd.Normal.Scale(side * (fd.HalfWidth + 9.0)))
			pInland := fd.Pos.Add(fd.Normal.Scale(side * (fd.HalfWidth + 24.0)))
			// Paint packed gravel ramp at waterline + gravel approach track inland (avoids sand next to marsh).
			for i := 0; i <= 18; i++ {
				t := float64(i) / 18.0
				pt := pWater.Lerp(pInland, t)
				cx, cy := clampInt(int(pt.X)/2, 0, sw-1), clampInt(int(pt.Y)/2, 0, sh-1)
				radCells := 3
				surf := SurfGravelRoad
				if pt.Dist(fd.Pos) > pShore.Dist(fd.Pos) {
					radCells = 2
				}
				for dy := -radCells; dy <= radCells; dy++ {
					for dx := -radCells; dx <= radCells; dx++ {
						if dx*dx+dy*dy > radCells*radCells+1 {
							continue
						}
						nx, ny := clampInt(cx+dx, 0, sw-1), clampInt(cy+dy, 0, sh-1)
						idx := ny*sw + nx
						if tf.Surfaces[idx] == SurfWater || tf.Surfaces[idx] == SurfRoad {
							continue
						}
						hv := float64(tf.Heights[clampInt(ny*2+1, 0, H-1)*W+clampInt(nx*2+1, 0, W-1)])
						if hv >= waterLevel+0.05 {
							tf.Surfaces[idx] = surf
							if rn.RoadMask[idx] == 0 {
								rn.RoadMask[idx] = 1 // keep trees & rocks off the ford ramp!
							}
						}
					}
				}
			}
		}
	}
}

func applyThermalRelaxation(heights []float32, W, H int, waterLevel, maxSlope, mtnHeight float64, passes int) {
	// Talus angle: smoothly cap micro-cliffs below the sheer-cliff shader threshold (~1.24)
	// at normal MountainHeight while preserving genuinely impassable mountain slopes (> maxSlope = 0.65).
	talus := maxSlope * 0.92
	if mtnHeight >= 0.78 {
		talus = maxSlope * 1.95
	} else if mtnHeight >= 0.45 {
		talus = maxSlope * 1.38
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
// water, rock cliffs/peaks, snow caps, coherent per-lake shores (marsh/sand/rock),
// sandy & rocky river beaches, and Humidity-governed sand / ground / marsh / swamp.
func paintNaturalSurfaces(tf *terrainFields, zp *zonePartition, p GenerateParams, cfg RefineConfig, prof BiomeProfile, seedHumid, seedSand int64) {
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
	// Also track deep water (> 0.55u: lakes & main rivers) separately from shallow meadow brooks
	// so sandy/rocky beaches form along real lakes/rivers without speckling narrow grassy creeks.
	waterMask := make([]bool, sw*sh)
	deepWaterMask := make([]bool, sw*sh)
	cellHAvg := make([]float64, sw*sh)
	for cy := 0; cy < sh; cy++ {
		wy0 := cy * 2
		wy1 := minInt(H-1, wy0+1)
		for cx := 0; cx < sw; cx++ {
			wx0 := cx * 2
			wx1 := minInt(W-1, wx0+1)
			hv := 0.25 * (float64(tf.Heights[wy0*W+wx0]) + float64(tf.Heights[wy0*W+wx1]) +
				float64(tf.Heights[wy1*W+wx0]) + float64(tf.Heights[wy1*W+wx1]))
			cellHAvg[cy*sw+cx] = hv
			if hv < waterLevel {
				waterMask[cy*sw+cx] = true
				if waterLevel-hv > 0.55 {
					deepWaterMask[cy*sw+cx] = true
				}
			}
		}
	}
	computeWaterDistanceField(waterMask, tf.WaterDist, sw, sh)
	deepWaterDist := make([]float32, sw*sh)
	computeWaterDistanceField(deepWaterMask, deepWaterDist, sw, sh)

	// Precompute coherent per-lake shore zone grid (0=none, 1=marsh, 2=sand, 3=rock) and normalized
	// distance so each lake strictly obeys ONE shore identity (never mixing sand & swamp on one lake,
	// even where two neighboring lakes of different types sit close together).
	lakeZone := make([]uint8, sw*sh)
	lakeND := make([]float32, sw*sh)
	nearSandLake := make([]bool, sw*sh)
	nearMarshLake := make([]bool, sw*sh)
	for i := range lakeND {
		lakeND[i] = 99.0
	}
	for _, lk := range zp.Skeleton.Lakes {
		var kind uint8 = 1 // marsh
		switch lk.ShoreType {
		case "sand":
			kind = 2
		case "rock":
			kind = 3
		}
		maxR := math.Max(lk.RX, lk.RY)*2.35 + 48.0
		minX := math.Min(lk.Center.X, lk.SubLobe.X) - maxR
		maxX := math.Max(lk.Center.X, lk.SubLobe.X) + maxR
		minY := math.Min(lk.Center.Y, lk.SubLobe.Y) - maxR
		maxY := math.Max(lk.Center.Y, lk.SubLobe.Y) + maxR
		cx0 := clampInt(int(math.Floor(minX/2.0)), 0, sw-1)
		cx1 := clampInt(int(math.Ceil(maxX/2.0)), 0, sw-1)
		cy0 := clampInt(int(math.Floor(minY/2.0)), 0, sh-1)
		cy1 := clampInt(int(math.Ceil(maxY/2.0)), 0, sh-1)
		for cy := cy0; cy <= cy1; cy++ {
			wy := float64(cy*2 + 1)
			row := cy * sw
			for cx := cx0; cx <= cx1; cx++ {
				pt := vec.V2(float64(cx*2+1), wy)
				nd := float32(lakeNormalizedDist(pt, lk))
				if nd < 1.92 {
					if kind == 2 && nd < 1.70 {
						nearSandLake[row+cx] = true
					} else if kind == 1 && nd < 1.70 {
						nearMarshLake[row+cx] = true
					}
					if nd < lakeND[row+cx] {
						lakeND[row+cx] = nd
						lakeZone[row+cx] = kind
					}
				}
			}
		}
	}

	// Effective humidity [0..1] combining user Humidity slider + biome offset.
	// Single continuous moisture field guarantees dry sand and wet marsh/swamp NEVER coexist:
	//   - Dry pockets (moisture < 0.28) -> sand (dry!)
	//   - Mid range (0.28 .. 0.62) -> lush green grass buffer (including most normal riverbanks!)
	//   - Wet lowlands (0.62 .. 0.72) -> marsh (soggy sedge/reed wetland)
	//   - Wettest basins (> 0.72) -> swamp (deep mossy mire with bog pools)
	effHum := vec.Clamp(p.Humidity+prof.HumidityOffset, 0.0, 1.0)
	climateFreq := 1.0 / vec.Lerp(145.0, 320.0, p.FeatureScale)
	patchFreq := 1.0 / vec.Lerp(58.0, 145.0, p.FeatureScale)
	reachFreq := 1.0 / vec.Lerp(175.0, 320.0, p.FeatureScale)

	for cy := 0; cy < sh; cy++ {
		wy := cy*2 + 1
		fy := float64(wy)
		for cx := 0; cx < sw; cx++ {
			wx := cx*2 + 1
			fx := float64(wx)
			idx := cy*sw + cx

			hv := cellHAvg[idx]
			if hv < waterLevel {
				tf.Surfaces[idx] = SurfWater
				tf.Wetness[idx] = 1.0
				continue
			}

			slope := cellMaxSlope(tf.Heights, W, H, cx*2, cy*2)
			wd := float64(tf.WaterDist[idx])
			dwd := float64(deepWaterDist[idx])

			// Exposed high mountain rock faces & sheer cliffs (smooth slopes already blend to rock in 3D).
			if slope > maxSlope*1.08 || (hv > tf.BaseH+14.5 && slope > cfg.GentleMaxSlope*1.35) || hv > tf.BaseH+23.0 {
				if prof.PeakSnowHeight > 0 && hv >= prof.PeakSnowHeight && p.MountainHeight >= 0.78 && slope < maxSlope*1.35 {
					tf.Surfaces[idx] = SurfSnow
				} else {
					tf.Surfaces[idx] = prof.MountainSurface
				}
				tf.Wetness[idx] = 0.0
				continue
			}

			// Single coherent moisture scalar combining broad regional climate, local patch variation,
			// topographic lowness, gentle water proximity, hillside slope drainage, and global Humidity.
			// Use a gentle drainage ramp starting above riverbank slope (0.25) so swampy floodplains
			// flow continuously to the river without an artificial dry grass stripe on the mid-bank.
			lowness := vec.Clamp(1.0-(hv-waterLevel)/6.8, 0, 1)
			flatness := vec.Clamp(1.0-slope/math.Max(0.2, maxSlope*0.80), 0, 1)
			drainage := vec.Smoothstep(0.26, 0.52, slope) * 0.45
			waterProx := math.Exp(-wd / vec.Lerp(14.0, 42.0, effHum))
			nClimate := 0.5 + 0.5*FBM2D(fx*climateFreq, fy*climateFreq, seedHumid, 3)
			nDetail := 0.5 + 0.5*FBM2D(fx*patchFreq+37.1, fy*patchFreq-21.4, seedSand, 2)
			baseClimate := 0.72*nClimate + 0.28*nDetail

			// Keep riverbank wetness gentle so default riverbanks are lush green grass rather than
			// a continuous dark strip; wetlands form naturally in truly wet basins & floodplains.
			wetBoost := (0.18*lowness + 0.14*waterProx) * flatness
			moisture := vec.Clamp(baseClimate*0.68+wetBoost-drainage+(effHum-0.5)*0.95, 0.0, 1.0)
			tf.Wetness[idx] = float32(moisture)

			shoreNoise := FBM2D(fx*0.042+13.7, fy*0.042-29.1, seedSand+311, 2)
			lz := lakeZone[idx]
			lnd := float64(lakeND[idx])

			// Coherent per-lake shoreline painting (never mixes sand & marsh on the same lake!).
			if lz != 0 {
				switch lz {
				case 2: // Sandy beach lake: golden sand shore + clean green grass halo (strictly zero marsh/swamp!).
					if effHum <= 0.78 {
						if moisture > 0.50 {
							moisture = 0.50
							tf.Wetness[idx] = float32(moisture)
						}
						beachW := 8.5 + 3.5*shoreNoise
						if wd < beachW && lnd < 1.44 && slope < maxSlope*0.85 {
							tf.Surfaces[idx] = prof.DrySurface
							continue
						}
					}
				case 3: // Rocky lake: fractured stone/pebble beach + clean green grass halo (zero sand/marsh!).
					if moisture > 0.54 {
						moisture = 0.54
						tf.Wetness[idx] = float32(moisture)
					}
					rockW := 8.0 + 3.5*shoreNoise
					if wd < rockW && lnd < 1.40 {
						tf.Surfaces[idx] = prof.MountainSurface
						continue
					}
					// Keep rocky lake halo purely crisp grass (no stray sand or marsh).
					tf.Surfaces[idx] = prof.BaseSurface
					continue
				case 1: // Swampy/forest pond: strictly zero sand; cohesive mossy/marshy/grassy shoreline!
					if effHum >= 0.25 && lnd < 1.50 {
						pondWet := 0.13 * (1.0 - vec.Smoothstep(1.02, 1.48, lnd)) * flatness
						moisture = vec.Clamp(moisture+pondWet, 0.0, 1.0)
						tf.Wetness[idx] = float32(moisture)
					}
				}
			}

			// Smoothly suppress sand on rising hills/steep banks (no sharp per-cell slope staircase!).
			sandPenalty := vec.Smoothstep(tf.BaseH+3.0, tf.BaseH+6.8, hv)*0.36 +
				vec.Smoothstep(cfg.GentleMaxSlope*0.75, cfg.GentleMaxSlope*1.55, slope)*0.36
			dryScore := moisture + sandPenalty
			pb := float64(tf.PointBar[idx])

			// Occasional sandy & rocky river beaches on average humidity (broad, coherent river reaches
			// separated from swampy reaches by clean green grass!).
			isRiverSandyBeach := false
			isRiverRockyBeach := false
			if lz == 0 && dwd < 18.0 {
				reachNoise := FBM2D(fx*reachFreq+91.3, fy*reachFreq-53.7, seedSand+409, 2)
				// Sunny sandy river reach or dry-climate inner meander point-bar:
				sandClimLim := vec.Lerp(0.72, 0.36, effHum)
				if effHum <= 0.64 && nClimate < sandClimLim && (reachNoise < -0.10 || (pb > 0.28 && nClimate < 0.52)) {
					// Suppress marsh/swamp across the beach's 24u dry buffer so sand & marsh never touch.
					if wd < 24.0 && moisture > 0.54 {
						moisture = 0.54
						tf.Wetness[idx] = float32(moisture)
					}
					riverSandW := 7.6 + 3.2*shoreNoise
					if pb > 0.28 {
						riverSandW += 2.6 * pb
					}
					if wd < riverSandW && dwd < 14.0 && slope < cfg.GentleMaxSlope*1.38 {
						isRiverSandyBeach = true
					}
				} else if effHum >= 0.16 && effHum <= 0.84 && (reachNoise > 0.36 || (slope > 0.22 && nClimate < 0.58)) {
					// Stony / cobble rocky river beach along upland reaches & cut-banks:
					rockBankW := 6.6 + 2.8*shoreNoise
					if wd < rockBankW && dwd < 14.0 {
						isRiverRockyBeach = true
					}
				}
			}

			allowSand := effHum <= 0.64 && lz != 1 && lz != 3 && !nearMarshLake[idx]
			allowWet := lz != 2 && lz != 3 && !nearSandLake[idx]
			// Inner river meander point-bars collect wet marsh reeds in humid reaches.
			isWetPointBar := lz == 0 && allowWet && pb > 0.35 && effHum >= 0.35 && nClimate > 0.55 && moisture > 0.54 && slope < maxSlope*0.70

			switch {
			case isRiverRockyBeach:
				tf.Surfaces[idx] = prof.MountainSurface
			case isRiverSandyBeach && allowSand:
				tf.Surfaces[idx] = prof.DrySurface
			case allowWet && effHum >= 0.22 && moisture > 0.72 && slope < maxSlope*0.65:
				tf.Surfaces[idx] = prof.WetSurface // deep mossy swamp
			case allowWet && effHum >= 0.18 && (moisture > 0.62 || isWetPointBar) && slope < maxSlope*0.75:
				tf.Surfaces[idx] = prof.WetFringe // vegetated marsh
			case allowSand && dryScore < 0.28:
				tf.Surfaces[idx] = prof.DrySurface // dry sand
			default:
				tf.Surfaces[idx] = prof.BaseSurface // lush European green ground
			}
		}
	}

	// Remove isolated 1-cell sand/marsh/swamp/rock speckles so curved banks never show dotted squares.
	despeckleNaturalSurfaces(tf.Surfaces, sw, sh, prof)
}

func despeckleNaturalSurfaces(surfaces []uint8, sw, sh int, prof BiomeProfile) {
	if sw < 3 || sh < 3 {
		return
	}
	orig := append([]uint8(nil), surfaces...)
	for cy := 1; cy < sh-1; cy++ {
		row := cy * sw
		for cx := 1; cx < sw-1; cx++ {
			s := orig[row+cx]
			if s != SurfSand && s != SurfMarsh && s != SurfSwamp && s != SurfRock {
				continue
			}
			sameOrtho := 0
			waterOrtho := 0
			for _, nb := range [4]uint8{orig[row+cx-1], orig[row+cx+1], orig[row-sw+cx], orig[row+sw+cx]} {
				if nb == s {
					sameOrtho++
				} else if nb == SurfWater {
					waterOrtho++
				}
			}
			// Never erode continuous curved shoreline beach cells (which naturally border SurfWater on 1-2 sides)
			// into green grass — only remove genuinely isolated speckles!
			if sameOrtho == 0 || (waterOrtho == 0 && sameOrtho < 2) {
				// For swamp, fall back to marsh if surrounded by marsh/swamp; otherwise clean base ground.
				if s == SurfSwamp && (orig[row+cx-1] == SurfMarsh || orig[row+cx+1] == SurfMarsh || orig[row-sw+cx] == SurfMarsh || orig[row+sw+cx] == SurfMarsh) {
					surfaces[row+cx] = SurfMarsh
				} else {
					surfaces[row+cx] = prof.BaseSurface
				}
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
