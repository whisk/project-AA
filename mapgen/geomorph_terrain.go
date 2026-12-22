package mapgen

import (
	"math"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// gmTerrain holds the native 1u heightmap, 2u physical geomorphology surfaces, and derived fields
// produced by Stages 5 & 6 of the standalone "geomorph" generator.
type gmTerrain struct {
	W, H       int
	SW, SH     int
	WaterLevel float64
	BaseH      float64

	Heights       []float32 // W * H native 1u heightmap
	Surfaces      []uint8   // SW * SH 2u surface IDs
	WaterDist     []float32 // SW * SH Chamfer distance to nearest SurfWater
	DeepWaterDist []float32 // SW * SH Chamfer distance to deep non-wadeable water
	TWI           []float32 // SW * SH normalized Topographic Wetness Index [0..1]
	Moisture      []float32 // SW * SH unified climate + TWI moisture [0..1]
	MacroSlope2u  []float32 // SW * SH pre-carve tectonic/hillslope slope (before stream bathymetry)
	Sediment2u    []float32 // SW * SH upsampled alluvial/colluvial sediment thickness
	PointBar      []float32 // SW * SH inner meander point-bar strength [0..1]
	RiverBranch2u []int16   // SW * SH branchID (>0 trunk/tributary river, <0 brook, 0 none)
	LakeMask2u    []int16   // SW * SH contour lake ID (0 = none)
	PlayableIsl2u []bool    // SW * SH inside a large playable bifurcated river-trunk island
}

// buildGeomorphTerrain runs Stages 5 & 6 of "geomorph":
//   - Bicubic 4u->1u upsampling + analytical-derivative UberFBM2D crags + fluvial river terraces
//   - Smooth bathymetry carving (rivers W~A^0.44, playable bifurcated islands, eyots, contour lakes,
//     fordable brooks with springs, detached C-shaped oxbows, gravel wading fords)
//   - Physical 2u surface classification driven by exact TWI, sediment thickness, RockAmount
//     (calibrated around 0.50 = normal temperate!), 4 coherent per-basin lake shore identities
//     (sandy, grassy, swampy, rocky), arid Humidity<=0.10 desert rule, and strict dry/wet separation.
func buildGeomorphTerrain(gh *geomorphHydro, zl *gmZoneLayout, p GenerateParams, cfg RefineConfig, rng *splitMixRNG) *gmTerrain {
	W, H := gh.W, gh.H
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	wl := gh.WaterLevel

	gt := &gmTerrain{
		W:             W,
		H:             H,
		SW:            sw,
		SH:            sh,
		WaterLevel:    wl,
		BaseH:         gh.BaseH,
		Heights:       make([]float32, W*H),
		Surfaces:      make([]uint8, sw*sh),
		WaterDist:     make([]float32, sw*sh),
		DeepWaterDist: make([]float32, sw*sh),
		TWI:           make([]float32, sw*sh),
		Moisture:      make([]float32, sw*sh),
		MacroSlope2u:  make([]float32, sw*sh),
		Sediment2u:    make([]float32, sw*sh),
		PointBar:      make([]float32, sw*sh),
		RiverBranch2u: make([]int16, sw*sh),
		LakeMask2u:    make([]int16, sw*sh),
		PlayableIsl2u: make([]bool, sw*sh),
	}

	seedUber := int64(rng.Uint64() & 0x7fffffff)
	seedClimate := int64(rng.Uint64() & 0x7fffffff)
	seedDetail := int64(rng.Uint64() & 0x7fffffff)
	seedRock := int64(rng.Uint64() & 0x7fffffff)

	// --- STAGE 5A: 4u -> 1u Catmull-Rom Bicubic Upsampling + UberFBM2D Crags + Fluvial Terraces ---
	uberAmp := vec.Lerp(0.35, 3.6, p.MountainHeight) * vec.Lerp(0.45, 1.15, p.MountainAmount)
	uberFreq := 1.0 / vec.Lerp(26.0, 56.0, p.FeatureScale)
	ridgeBlend := vec.Lerp(0.25, 0.78, p.Erosion)
	gradDamp := vec.Lerp(0.45, 1.35, p.Erosion)

	for y := 0; y < H; y++ {
		fy := float64(y)/gmCellSize - 0.5
		row := y * W
		for x := 0; x < W; x++ {
			fx := float64(x)/gmCellSize - 0.5
			h := bicubicSample4u(gh.Elev, gh.CW, gh.CH, fx, fy)
			sed := vec.Clamp(bilinearSample4u(gh.Sediment, gh.CW, gh.CH, fx, fy), 0, 1.2)
			up := vec.Clamp(bilinearSample4u(gh.Uplift, gh.CW, gh.CH, fx, fy), 0, 1)
			est := vec.Clamp(bilinearSample4uF32(gh.EstuaryMask, gh.CW, gh.CH, fx, fy), 0, 1)

			// Bedrock-weighted analytical Uber-Noise adds crisp ridge crags without roughening flat valleys!
			if est < 0.25 && h > wl+0.6 {
				uVal, _, _ := UberFBM2D(float64(x)*uberFreq, float64(y)*uberFreq, seedUber, 3, ridgeBlend, gradDamp)
				cragWeight := (1.0 - vec.Clamp(sed*0.85, 0, 0.90)) * (0.20 + 0.80*up)
				h += uVal * uberAmp * cragWeight
			}

			// Subtle higher river terrace benches (+2.6..5.4m above WaterLevel) only in moderately eroded
			// valleys — leaving active alluvial floodplains (+0.3..0.9m) untouched and flat!
			rel := h - wl
			if rel > 2.5 && rel < 5.6 && up < 0.35 && est < 0.15 && p.Erosion < 0.72 {
				tBand := (rel - 2.5) / 3.1
				terrace := 2.5 + 3.1*(tBand-0.07*math.Sin(2.0*math.Pi*tBand))
				h = wl + vec.Lerp(rel, terrace, 0.45*(1.0-p.Erosion*0.6))
			}

			gt.Heights[row+x] = float32(math.Max(0.15, h))
		}
	}

	// Gently level only steep micro-bumps right at zone hubs (small radius; preserve low floodplain elevation!)
	for _, z := range zl.Zones {
		gmFlattenTerracePad(gt.Heights, W, H, z.HubPos, 24.0, 40.0, wl+0.55, wl)
	}

	// Capture pre-carve macro hillslope gradient so upland bedrock/talus classification reflects
	// genuine tectonic/mountain slopes rather than incised fluvial bank bevels.
	for cy := 0; cy < sh; cy++ {
		for cx := 0; cx < sw; cx++ {
			gt.MacroSlope2u[cy*sw+cx] = float32(cellMaxSlope(gt.Heights, W, H, cx*2, cy*2))
		}
	}

	// --- STAGE 5B: Bathymetry Carving (Estuary, Contour Lakes, Unified River Continuum, Islands & Oxbows) ---
	gt.carveEstuaryBay(gh)
	gt.carveContourLakes(gh, seedDetail)
	gt.carveRiversAndConfluences(gh, p, seedDetail)
	gt.sculptIslandsAndEyots(gh, seedDetail)
	gt.carveDetachedOxbows(gh)

	// 3 passes of gentle slope-preserving talus relaxation (never blunting steep impassable walls at MountainHeight >= 0.55)
	gmTalusRelax(gt.Heights, W, H, wl, cfg.MaxSlope, p.MountainHeight, 3)

	// --- STAGE 6: Physical Geomorphology 2u Surface Classification ---
	gt.classifyPhysicalSurfaces(gh, p, cfg, seedClimate, seedDetail, seedRock)

	return gt
}

func (gt *gmTerrain) carveEstuaryBay(gh *geomorphHydro) {
	if gh.WaterStyle != "estuary" {
		return
	}
	W, H := gt.W, gt.H
	wl := gt.WaterLevel
	for y := 0; y < H; y++ {
		fy := float64(y)/gmCellSize - 0.5
		row := y * W
		for x := 0; x < W; x++ {
			fx := float64(x)/gmCellSize - 0.5
			em := bilinearSample4uF32(gh.EstuaryMask, gh.CW, gh.CH, fx, fy)
			if em <= 0.02 {
				continue
			}
			cur := float64(gt.Heights[row+x])
			// Smooth shelf descending below WaterLevel into a deep coastal bay (up to ~5.2m deep)
			estMaxD := math.Min(wl-0.30, 5.2)
			bedH := math.Max(0.22, wl-estMaxD*vec.Smoothstep(0.16, 0.85, em))
			target := vec.Lerp(cur, bedH, vec.Smoothstep(0.02, 0.58, em))
			if target < cur {
				gt.Heights[row+x] = float32(target)
			}
		}
	}
}

func (gt *gmTerrain) carveContourLakes(gh *geomorphHydro, seed int64) {
	if len(gh.Lakes) == 0 {
		return
	}
	W, H := gt.W, gt.H
	wl := gt.WaterLevel
	// Smoothly deepen every contour lake basin using the exact converged 4u basin elevation
	for _, lk := range gh.Lakes {
		maxR := lk.Radius*1.65 + 26.0
		x0 := clampInt(int(lk.Center.X-maxR), 0, W-1)
		x1 := clampInt(int(lk.Center.X+maxR), 0, W-1)
		y0 := clampInt(int(lk.Center.Y-maxR), 0, H-1)
		y1 := clampInt(int(lk.Center.Y+maxR), 0, H-1)
		for y := y0; y <= y1; y++ {
			gy := clampInt(int(float64(y)/gmCellSize), 0, gh.CH-1)
			row := y * W
			for x := x0; x <= x1; x++ {
				gx := clampInt(int(float64(x)/gmCellSize), 0, gh.CW-1)
				if gh.LakeOwner[gy*gh.CW+gx] == int16(lk.ID) {
					gt.LakeMask2u[(y/2)*gt.SW+(x/2)] = int16(lk.ID)
				}
				cur := float64(gt.Heights[row+x])
				if cur < wl+0.45 && gh.LakeOwner[gy*gh.CW+gx] == int16(lk.ID) {
					// Deepen center cleanly (up to ~5.5m in deep basins) while preserving gentle contoured shoreline
					dDepth := math.Max(0, wl-cur)
					extra := vec.Smoothstep(0.0, 2.0, dDepth) * 1.15
					gt.Heights[row+x] = float32(math.Max(0.22, cur-extra))
				}
			}
		}
	}
}

// carveRiversAndConfluences carves the unified dendritic river continuum (narrow passable upper
// rivers through deep lowland trunks) with Erosion- & FastScape-driven asymmetric left/right
// bank confinement:
//   - Unconfined alluvial flank (low Uplift, high Sediment/Erosion): broad flat European floodplain
//     meadow at wl + 0.30..0.72m meeting the water gently (SlopeGentle, no cliff step!)
//   - Confined hill/bluff flank (high Uplift / steep outer cut-bank / low Erosion): zero flat
//     floodplain shelf so the wooded hillslope or rocky crag plunges directly into deep water!
func (gt *gmTerrain) carveRiversAndConfluences(gh *geomorphHydro, p GenerateParams, seed int64) {
	W, H := gt.W, gt.H
	wl := gt.WaterLevel
	sw, sh := gt.SW, gt.SH

	sampleUpSed := func(wx, wy float64) (float64, float64, float64) {
		fx := vec.Clamp(wx/gmCellSize-0.5, 0, float64(gh.CW-1))
		fy := vec.Clamp(wy/gmCellSize-0.5, 0, float64(gh.CH-1))
		up := vec.Clamp(bilinearSample4u(gh.Uplift, gh.CW, gh.CH, fx, fy), 0, 1)
		sed := vec.Clamp(bilinearSample4u(gh.Sediment, gh.CW, gh.CH, fx, fy), 0, 1.4)
		el := bilinearSample4u(gh.Elev, gh.CW, gh.CH, fx, fy)
		return up, sed, el - wl
	}

	// Continuous Erosion + FastScape confinement C in [0..1] (0 = broad flat meadow, 1 = direct bluff/gorge):
	evalConfinement := func(up, sed, relH, bendSide float64) float64 {
		hill := vec.Smoothstep(0.03, 0.26, up)
		relief := vec.Smoothstep(1.3, 4.5, relH)
		erosionConfine := vec.Lerp(0.46, 0.0, p.Erosion)
		sedOpen := vec.Clamp(sed*vec.Lerp(0.16, 0.58, p.Erosion), 0, 0.48)
		// Outer bends (-bendSide) hug valley walls tighter; inner bends (+bendSide) open flat point-bars
		bendBias := -0.18 * bendSide
		return vec.Clamp(math.Max(hill, relief*0.88)+erosionConfine-sedOpen+bendBias, 0, 1)
	}

	// Target active floodplain elevation above WaterLevel (+0.45..0.85m, lower & wider at higher Erosion)
	fpElevBase := wl + vec.Lerp(0.85, 0.45, p.Erosion)

	for ri, rv := range gh.Rivers {
		if len(rv.Points) < 2 {
			continue
		}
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
			perp := vec.V2(-tan.Y, tan.X) // +perp corresponds to signedSide > 0
			maxHW := math.Max(rv.HalfWidths[i], rv.HalfWidths[i+1])
			mid := a.Lerp(b, 0.5)
			curvMid := 0.5 * (rv.Curvatures[i] + rv.Curvatures[i+1])

			// Independently measure left (+perp) and right (-perp) valley confinement from FastScape fields!
			probeDist := maxHW + vec.Clamp(maxHW*1.4, 16.0, 34.0)
			upL, sedL, relL := sampleUpSed(mid.X+perp.X*probeDist, mid.Y+perp.Y*probeDist)
			upR, sedR, relR := sampleUpSed(mid.X-perp.X*probeDist, mid.Y-perp.Y*probeDist)
			confL := evalConfinement(upL, sedL, relL, curvMid)
			confR := evalConfinement(upR, sedR, relR, -curvMid)

			// Broad active floodplain width on unconfined flanks (scales smoothly with Erosion & river scale)
			maxFpScale := vec.Lerp(0.9, 3.6, p.Erosion)
			fpWidthL := vec.Clamp(maxHW*maxFpScale, 12.0, 68.0) * (1.0 - vec.Smoothstep(0.22, 0.62, confL))
			fpWidthR := vec.Clamp(maxHW*maxFpScale, 12.0, 68.0) * (1.0 - vec.Smoothstep(0.22, 0.62, confR))
			maxFP := math.Max(fpWidthL, fpWidthR)

			// Crisp 3.5..6.5m grassy bank margin on meadows (prevents soggy 16m near-wl apron!)
			bankW := vec.Clamp(maxHW*0.26, 3.5, 6.8)
			blendW := vec.Clamp(maxHW*1.15, 16.0, 38.0)
			outer := maxHW*1.20 + bankW*1.45 + maxFP + blendW

			x0 := clampInt(int(math.Floor(math.Min(a.X, b.X)-outer-1)), 0, W-1)
			x1 := clampInt(int(math.Ceil(math.Max(a.X, b.X)+outer+1)), 0, W-1)
			y0 := clampInt(int(math.Floor(math.Min(a.Y, b.Y)-outer-1)), 0, H-1)
			y1 := clampInt(int(math.Ceil(math.Max(a.Y, b.Y)+outer+1)), 0, H-1)

			for y := y0; y <= y1; y++ {
				fy := float64(y)
				row := y * W
				for x := x0; x <= x1; x++ {
					fx := float64(x)
					t := vec.Clamp(((fx-a.X)*ab.X+(fy-a.Y)*ab.Y)*invL2, 0, 1)
					px, py := a.X+ab.X*t, a.Y+ab.Y*t
					dx, dy := fx-px, fy-py
					d := math.Hypot(dx, dy)

					hw := vec.Lerp(rv.HalfWidths[i], rv.HalfWidths[i+1], t)
					hwVar := hw * (0.94 + 0.12*math.Sin(fx*0.032+fy*0.027))
					curv := vec.Lerp(rv.Curvatures[i], rv.Curvatures[i+1], t)
					signedSide := tan.X*dy - tan.Y*dx
					sideSign := 0.0
					if d > 1e-4 {
						sideSign = signedSide / d
					}
					bendSide := sideSign * curv // +1 inner point-bar, -1 outer cut-bank

					// Select this flank's independent confinement & floodplain width
					conf := confR
					fpW := fpWidthR
					if signedSide >= 0 {
						conf = confL
						fpW = fpWidthL
					}

					locBankW := bankW * vec.Clamp(1.0+0.35*bendSide, 0.72, 1.38)
					outerBank := hwVar + locBankW
					outerFP := outerBank + fpW
					outerVal := outerFP + blendW*(0.45+0.55*(1.0-conf))
					if d >= outerVal {
						continue
					}

					locDepth := vec.Lerp(rv.Depths[i], rv.Depths[i+1], t) * vec.Clamp(1.0-0.18*bendSide, 0.76, 1.24)
					bedH := math.Max(0.22, wl-locDepth)
					cur := float64(gt.Heights[row+x])

					var target float64
					if d < hwVar {
						// Asymmetric underwater channel cross-section (deeper outer cut-bank, shallower inner point-bar)
						u := vec.Clamp((d/hwVar-0.12)/0.88, 0, 1)
						// Slightly gentler underwater ramp on shallow/point-bar sides, steeper on deep cut-banks
						bedExp := vec.Lerp(1.35, 1.85, vec.Clamp(0.5-0.5*bendSide, 0, 1))
						target = vec.Lerp(bedH, wl, math.Pow(u, bedExp))
						if x%2 == 0 && y%2 == 0 {
							gt.RiverBranch2u[clampInt(y/2, 0, sh-1)*sw+clampInt(x/2, 0, sw-1)] = int16(rv.BranchID)
						}
					} else if conf < 0.56 && fpW > 3.0 {
						// Unconfined / semi-confined European floodplain flank:
						// Smooth gentle bank (+0.45..0.85m) rising onto a flat valley meadow, then smoothly
						// transitioning up into any flanking hills beyond outerFP!
						fpH := vec.Lerp(fpElevBase, math.Min(cur, wl+1.85), conf*0.80)
						if fpH > cur {
							fpH = cur
						}
						if d < outerBank {
							v := (d - hwVar) / math.Max(1e-4, locBankW)
							// Gentle convex-planar rise on flat meadows; sharper cut-bank as confinement grows
							prof := vec.Lerp(vec.Smoothstep(0, 1, v), gmBankProfile(v), conf)
							target = vec.Lerp(wl, fpH, prof)
						} else if d < outerFP {
							// Flat alluvial floodplain meadow rising very subtly away from the river
							uFP := (d - outerBank) / math.Max(1e-4, fpW)
							target = fpH + uFP*0.28
						} else {
							// Smooth transition from flat floodplain toe up into flanking valley hills
							uV := (d - outerFP) / math.Max(1e-4, outerVal-outerFP)
							target = vec.Lerp(fpH+0.28, cur, vec.Smoothstep(0, 1, uV))
						}
					} else {
						// Confined valley-wall bluff / undercut hill flank:
						// ZERO artificial flat shelf — the hillside or cliff plunges straight into the water!
						bluffW := vec.Clamp(maxHW*0.42, 5.5, 11.5) * vec.Lerp(1.15, 0.80, conf)
						if d < hwVar+bluffW {
							v := (d - hwVar) / math.Max(1e-4, bluffW)
							target = vec.Lerp(wl, cur, gmBankProfile(v))
						} else {
							target = cur
						}
					}

					if target < cur {
						gt.Heights[row+x] = float32(target)
					}

					// Inner meander point-bar strength for sandy beaches / gravel bars (stronger on meandering bends)
					if bendSide > 0.24 && d >= hwVar*0.85 && d <= hwVar+15.0 && x%2 == 0 && y%2 == 0 {
						pb := vec.Smoothstep(0.24, 0.74, bendSide) * (1.0 - vec.Smoothstep(hwVar+3.0, hwVar+15.0, d))
						pIdx := clampInt(y/2, 0, sh-1)*sw + clampInt(x/2, 0, sw-1)
						if float32(pb) > gt.PointBar[pIdx] {
							gt.PointBar[pIdx] = float32(pb)
						}
					}
				}
			}
		}

		// Natural springhead basin pool for interior headwater rivers
		if rv.HasSpring && len(rv.HalfWidths) > 0 {
			poolR := rv.HalfWidths[0] * 1.55
			poolDepth := vec.Clamp(rv.Depths[0]*1.35, 0.45, 0.95)
			outer := poolR + 10.0
			x0 := clampInt(int(rv.SpringPos.X-outer), 0, W-1)
			x1 := clampInt(int(rv.SpringPos.X+outer), 0, W-1)
			y0 := clampInt(int(rv.SpringPos.Y-outer), 0, H-1)
			y1 := clampInt(int(rv.SpringPos.Y+outer), 0, H-1)
			for y := y0; y <= y1; y++ {
				row := y * W
				for x := x0; x <= x1; x++ {
					d := math.Hypot(float64(x)-rv.SpringPos.X, float64(y)-rv.SpringPos.Y)
					effR := poolR * (1.0 + 0.16*FBM2D(float64(x)*0.12, float64(y)*0.12, seed+int64(ri)*73, 2))
					if d >= effR+10.0 {
						continue
					}
					cur := float64(gt.Heights[row+x])
					var target float64
					if d < effR {
						u := d / effR
						target = vec.Lerp(wl-poolDepth, wl, u*u*(1.5-0.5*u))
					} else {
						v := (d - effR) / 10.0
						target = vec.Lerp(wl, cur, vec.Smoothstep(0, 1, v))
					}
					if target < cur {
						gt.Heights[row+x] = float32(target)
					}
				}
			}
		}
	}

	// Smooth downstream-widening confluence scour basins
	for _, cf := range gh.Confluences {
		down := cf.DownDir.Norm()
		perp := vec.V2(-down.Y, down.X)
		rAlong := cf.MainHalfW*1.35 + cf.TribHalfW*1.45
		rAcross := cf.MainHalfW*0.95 + cf.TribHalfW*0.65
		center := cf.Pos.Add(down.Scale(cf.MainHalfW * 0.45))
		maxR := math.Max(rAlong, rAcross) + 18.0
		x0 := clampInt(int(center.X-maxR), 0, W-1)
		x1 := clampInt(int(center.X+maxR), 0, W-1)
		y0 := clampInt(int(center.Y-maxR), 0, H-1)
		y1 := clampInt(int(center.Y+maxR), 0, H-1)
		bedH := math.Max(0.24, wl-cf.MainDepth*0.95)
		for y := y0; y <= y1; y++ {
			row := y * W
			for x := x0; x <= x1; x++ {
				rel := vec.V2(float64(x)-center.X, float64(y)-center.Y)
				nd := math.Hypot(rel.Dot(down)/rAlong, rel.Dot(perp)/rAcross)
				if nd >= 1.55 {
					continue
				}
				cur := float64(gt.Heights[row+x])
				var target float64
				if nd < 1.0 {
					target = vec.Lerp(bedH, wl, nd*nd*(1.5-0.5*nd))
				} else {
					v := (nd - 1.0) / 0.55
					target = vec.Lerp(wl, cur, vec.Smoothstep(0, 1, v))
				}
				if target < cur {
					gt.Heights[row+x] = float32(target)
				}
			}
		}
	}
}

// sculptIslandsAndEyots shapes both large playable bifurcated river-trunk islands (carving two
// clean anabranching river arms around a flat elevated terrace interior!) and scenic mid-river eyots.
func (gt *gmTerrain) sculptIslandsAndEyots(gh *geomorphHydro, seed int64) {
	W, H := gt.W, gt.H
	wl := gt.WaterLevel
	sw, sh := gt.SW, gt.SH

	for ii, isl := range gh.Islands {
		dir := isl.Dir.Norm()
		perp := vec.V2(-dir.Y, dir.X)

		if isl.Playable && !isl.IsDelta {
			// Carve bifurcated river channel wrapping cleanly around the large playable island!
			chanW := math.Max(14.0, isl.HalfWidth*0.58)
			outerHL := isl.HalfLen + chanW*1.65
			outerHW := isl.HalfWidth + chanW*1.55
			maxR := math.Max(outerHL, outerHW) + 22.0
			x0 := clampInt(int(isl.Center.X-maxR), 0, W-1)
			x1 := clampInt(int(isl.Center.X+maxR), 0, W-1)
			y0 := clampInt(int(isl.Center.Y-maxR), 0, H-1)
			y1 := clampInt(int(isl.Center.Y+maxR), 0, H-1)
			for y := y0; y <= y1; y++ {
				row := y * W
				for x := x0; x <= x1; x++ {
					rel := vec.V2(float64(x)-isl.Center.X, float64(y)-isl.Center.Y)
					al, ac := rel.Dot(dir), rel.Dot(perp)
					wob := 1.0 + 0.12*FBM2D(float64(x)*0.03, float64(y)*0.03, seed+int64(ii)*41, 2)
					ndIn := math.Hypot(al/(isl.HalfLen*wob), ac/(isl.HalfWidth*wob))
					ndOut := math.Hypot(al/(outerHL*wob), ac/(outerHW*wob))
					if ndOut >= 1.35 {
						continue
					}
					cur := float64(gt.Heights[row+x])
					if ndIn > 1.0 && ndOut < 1.0 {
						// Flowing channel ring around the island
						u := (ndIn - 1.0) / math.Max(0.1, (outerHW/isl.HalfWidth)-1.0)
						chProf := math.Sin(vec.Clamp(u, 0, 1) * math.Pi)
						bed := math.Max(0.25, wl-math.Min(wl-0.4, 2.6)*chProf)
						if bed < cur {
							gt.Heights[row+x] = float32(bed)
						}
						if x%2 == 0 && y%2 == 0 {
							gt.RiverBranch2u[clampInt(y/2, 0, sh-1)*sw+clampInt(x/2, 0, sw-1)] = int16(isl.BranchID)
						}
					} else if ndOut >= 1.0 && ndOut < 1.35 {
						v := (ndOut - 1.0) / 0.35
						bankH := vec.Lerp(wl, cur, vec.Smoothstep(0, 1, v))
						if bankH < cur {
							gt.Heights[row+x] = float32(bankH)
						}
					}
				}
			}
		}

		// Lift playable island interior into a gentle alluvial terrace with a continuous underwater
		// shoal skirt blending all the way down to the surrounding riverbed (zero cliff wall!).
		topH := wl + 0.95
		maxR := math.Max(isl.HalfLen, isl.HalfWidth)*1.75 + 8.0
		x0 := clampInt(int(isl.Center.X-maxR), 0, W-1)
		x1 := clampInt(int(isl.Center.X+maxR), 0, W-1)
		y0 := clampInt(int(isl.Center.Y-maxR), 0, H-1)
		y1 := clampInt(int(isl.Center.Y+maxR), 0, H-1)
		for y := y0; y <= y1; y++ {
			row := y * W
			for x := x0; x <= x1; x++ {
				rel := vec.V2(float64(x)-isl.Center.X, float64(y)-isl.Center.Y)
				al, ac := rel.Dot(dir), rel.Dot(perp)
				wob := 1.0 + 0.14*FBM2D(float64(x)*0.028, float64(y)*0.028, seed+int64(ii)*41, 2)
				nd := math.Hypot(al/(isl.HalfLen*wob), ac/(isl.HalfWidth*wob))
				if nd >= 1.55 {
					continue
				}
				cur := float64(gt.Heights[row+x])
				var target float64
				if nd <= 1.0 {
					// Gentle convex alluvial terrace tapering smoothly down to WaterLevel at nd=1.0
					dryT := vec.Smoothstep(0.62, 1.0, nd)
					target = vec.Lerp(topH, wl, dryT)
				} else {
					// Smooth underwater shoal ramp tapering continuously to the carved channel bed (cur)
					subT := vec.Smoothstep(1.0, 1.55, nd)
					target = vec.Lerp(wl, math.Min(cur, wl), subT)
				}
				if target > cur {
					gt.Heights[row+x] = float32(target)
				}
				if isl.Playable && nd < 0.88 && x%2 == 0 && y%2 == 0 {
					gt.PlayableIsl2u[clampInt(y/2, 0, sh-1)*sw+clampInt(x/2, 0, sw-1)] = true
					gt.RiverBranch2u[clampInt(y/2, 0, sh-1)*sw+clampInt(x/2, 0, sw-1)] = 0
				}
			}
		}
	}
}

func (gt *gmTerrain) carveDetachedOxbows(gh *geomorphHydro) {
	W, H := gt.W, gt.H
	wl := gt.WaterLevel
	for _, ox := range gh.Oxbows {
		dir := ox.Dir.Norm()
		perp := vec.V2(-dir.Y, dir.X)
		maxR := ox.ArcR + ox.TubeHalf + 14.0
		x0 := clampInt(int(ox.Center.X-maxR), 0, W-1)
		x1 := clampInt(int(ox.Center.X+maxR), 0, W-1)
		y0 := clampInt(int(ox.Center.Y-maxR), 0, H-1)
		y1 := clampInt(int(ox.Center.Y+maxR), 0, H-1)
		const halfAng = 72.0 * math.Pi / 180.0
		for y := y0; y <= y1; y++ {
			row := y * W
			for x := x0; x <= x1; x++ {
				rel := vec.V2(float64(x)-ox.Center.X, float64(y)-ox.Center.Y)
				ang := math.Atan2(rel.Dot(perp), rel.Dot(dir))
				clAng := vec.Clamp(ang, -halfAng, halfAng)
				arcPt := dir.Scale(math.Cos(clAng) * ox.ArcR).Add(perp.Scale(math.Sin(clAng) * ox.ArcR))
				d := rel.Dist(arcPt)
				tipTaper := 1.0 - 0.35*vec.Smoothstep(halfAng*0.65, halfAng, math.Abs(ang))
				effTube := ox.TubeHalf * tipTaper
				outer := effTube + 9.0
				if d >= outer {
					continue
				}
				cur := float64(gt.Heights[row+x])
				var target float64
				if d < effTube {
					u := d / effTube
					target = vec.Lerp(wl-ox.Depth, wl, u*u*(1.5-0.5*u))
				} else {
					v := (d - effTube) / 9.0
					target = vec.Lerp(wl, cur, gmBankProfile(v))
				}
				if target < cur {
					gt.Heights[row+x] = float32(target)
				}
			}
		}
	}
}

// classifyPhysicalSurfaces classifies every 2u cell from FastScape's exact TWI, sediment thickness,
// RockAmount (calibrated around 0.50 = normal temperate ~3-6%!), Humidity (0.0 = pure arid desert,
// 0.50 = lush grass with diverse beaches, 1.0 = extensive marshes/swamps), and 4 coherent per-lake shores.
func (gt *gmTerrain) classifyPhysicalSurfaces(gh *geomorphHydro, p GenerateParams, cfg RefineConfig, seedClimate, seedDetail, seedRock int64) {
	W, H := gt.W, gt.H
	sw, sh := gt.SW, gt.SH
	wl := gt.WaterLevel
	maxSlope := cfg.MaxSlope
	if maxSlope <= 0 {
		maxSlope = 0.65
	}
	gentle := cfg.GentleMaxSlope
	if gentle <= 0 {
		gentle = 0.30
	}

	// 1. Exact 4-corner water mask + Chamfer BFS distances
	waterMask := make([]bool, sw*sh)
	deepWaterMask := make([]bool, sw*sh)
	cellH := make([]float64, sw*sh)
	for cy := 0; cy < sh; cy++ {
		wy0, wy1 := cy*2, minInt(H-1, cy*2+1)
		for cx := 0; cx < sw; cx++ {
			wx0, wx1 := cx*2, minInt(W-1, cx*2+1)
			hv := 0.25 * (float64(gt.Heights[wy0*W+wx0]) + float64(gt.Heights[wy0*W+wx1]) +
				float64(gt.Heights[wy1*W+wx0]) + float64(gt.Heights[wy1*W+wx1]))
			idx := cy*sw + cx
			cellH[idx] = hv
			if hv < wl {
				waterMask[idx] = true
				if wl-hv > 0.58 {
					deepWaterMask[idx] = true
				}
			}
		}
	}
	computeWaterDistanceField(waterMask, gt.WaterDist, sw, sh)
	computeWaterDistanceField(deepWaterMask, gt.DeepWaterDist, sw, sh)

	// 2. Coherent per-lake shore influence halo (never mixing incompatible lake shores on one lake!)
	lakeShoreKind := make([]uint8, sw*sh) // 0=none, 1=swampy, 2=sandy, 3=rocky, 4=grassy
	lakeNearDist := make([]float32, sw*sh)
	for i := range lakeNearDist {
		lakeNearDist[i] = 999.0
	}
	for _, lk := range gh.Lakes {
		var kind uint8 = 4 // grassy
		switch lk.ShoreType {
		case "swampy":
			kind = 1
		case "sandy":
			kind = 2
		case "rocky":
			kind = 3
		case "grassy":
			kind = 4
		}
		haloR := lk.Radius*1.55 + 34.0
		cx0 := clampInt(int((lk.Center.X-haloR)/2.0), 0, sw-1)
		cx1 := clampInt(int((lk.Center.X+haloR)/2.0), 0, sw-1)
		cy0 := clampInt(int((lk.Center.Y-haloR)/2.0), 0, sh-1)
		cy1 := clampInt(int((lk.Center.Y+haloR)/2.0), 0, sh-1)
		for cy := cy0; cy <= cy1; cy++ {
			wy := float64(cy*2 + 1)
			for cx := cx0; cx <= cx1; cx++ {
				wx := float64(cx*2 + 1)
				d := math.Hypot(wx-lk.Center.X, wy-lk.Center.Y) - lk.Radius
				idx := cy*sw + cx
				if d < 36.0 && float32(d) < lakeNearDist[idx] {
					lakeNearDist[idx] = float32(d)
					lakeShoreKind[idx] = kind
				}
			}
		}
	}

	// Nonlinear RockAmount curve calibrated so:
	//   0.00 -> 0.00 (near-zero loose rock outside sheer cliffs)
	//   0.50 -> 0.14 (normal temperate ~3-6% natural talus/gully scree + sparse outcrops, mostly lush grass!)
	//   0.85 -> 0.68 (rugged rocky moorland)
	//   1.00 -> 1.00 (karst/rocky landscape ~40-60% scree/rock!)
	rockStrength := math.Pow(vec.Clamp(p.RockAmount, 0, 1), 2.35)
	if p.RockAmount > 0.50 {
		tHi := (p.RockAmount - 0.50) / 0.50
		rockStrength = vec.Lerp(0.11, 1.00, math.Pow(tHi, 1.35))
	} else {
		rockStrength = 0.11 * (p.RockAmount / 0.50)
	}

	climFreq := 1.0 / vec.Lerp(155.0, 340.0, p.FeatureScale)
	rockFreq := 1.0 / vec.Lerp(42.0, 110.0, p.FeatureScale)
	reachFreq := 1.0 / vec.Lerp(170.0, 320.0, p.FeatureScale)
	aridMode := p.Humidity <= 0.10

	for cy := 0; cy < sh; cy++ {
		wy := float64(cy*2 + 1)
		fy4 := wy/gmCellSize - 0.5
		for cx := 0; cx < sw; cx++ {
			wx := float64(cx*2 + 1)
			fx4 := wx/gmCellSize - 0.5
			idx := cy*sw + cx

			hv := cellH[idx]
			if hv < wl {
				gt.Surfaces[idx] = SurfWater
				gt.Moisture[idx] = 1.0
				continue
			}

			slope := cellMaxSlope(gt.Heights, W, H, cx*2, cy*2)
			macroSlope := float64(gt.MacroSlope2u[idx])
			wd := float64(gt.WaterDist[idx])
			sed := vec.Clamp(bilinearSample4u(gh.Sediment, gh.CW, gh.CH, fx4, fy4), 0, 1.2)
			gt.Sediment2u[idx] = float32(sed)
			flowA := math.Max(16.0, bilinearSample4u(gh.FlowArea, gh.CW, gh.CH, fx4, fy4))
			gully := bilinearSample4uF32(gh.GullyMask, gh.CW, gh.CH, fx4, fy4)

			// Exact Topographic Wetness Index: TWI = ln((A + 32) / (tan(slope) + 0.015))
			twiRaw := math.Log((flowA + 32.0) / (slope + 0.015))
			twiNorm := vec.Clamp((twiRaw-6.0)/7.0, 0, 1)
			gt.TWI[idx] = float32(twiNorm)

			// Unified continuous moisture M in [0..1] combining TWI, regional climate, water proximity & Humidity
			nClim := 0.5 + 0.5*FBM2D(wx*climFreq, wy*climFreq, seedClimate, 3)
			nDet := 0.5 + 0.5*FBM2D(wx*0.018+29.1, wy*0.018-17.4, seedDetail, 2)
			waterProx := math.Exp(-wd / vec.Lerp(12.0, 38.0, p.Humidity))
			flat := vec.Clamp(1.0-slope/math.Max(0.2, maxSlope*0.82), 0, 1)
			m := vec.Clamp(0.46*nClim+0.14*nDet+0.20*twiNorm*flat+0.16*waterProx*flat+(p.Humidity-0.50)*0.98, 0, 1)
			gt.Moisture[idx] = float32(m)

			// 1. Sheer exposed mountain bedrock & alpine crests (uses pre-carve macroSlope for mountains,
			//    and extreme post-carve cliffs for deep canyon walls)
			if macroSlope > maxSlope*1.02 || slope > maxSlope*1.12 || (hv > gt.BaseH+16.5 && macroSlope > gentle*1.40) || hv > gt.BaseH+26.0 {
				gt.Surfaces[idx] = SurfRock
				continue
			}

			// 2. Upland cliff-base talus aprons (driven by pre-carve macroSlope so incised lowland stream
			//    bevels never trigger mid-bank scree stripes above grassy waterlines!), dry Order-0 highland
			//    gullies, and RockAmount outcrops -> SurfScree / SurfRock
			nRock := 0.5 + 0.5*FBM2D(wx*rockFreq+11.3, wy*rockFreq-43.7, seedRock, 3)
			talus := macroSlope > maxSlope*0.74 && macroSlope <= maxSlope*1.02
			if talus && (p.RockAmount >= 0.14 || hv > gt.BaseH+7.0) {
				gt.Surfaces[idx] = SurfScree
				continue
			}
			if gully > 0.38 && macroSlope > 0.16 && p.RockAmount >= 0.18 {
				gt.Surfaces[idx] = SurfScree
				continue
			}
			// RockAmount plain/hill outcrops (thin sediment + rock noise; at 0.50 only rare natural stony patches ~3-6%,
			// at 0.85..1.00 broad rugged scree & rock pavements across plains and rolling hills!)
			if rockStrength > 0.02 && wd > 7.0 {
				thinSoil := 1.0 - vec.Clamp(sed*0.65, 0, 0.55)
				rockScore := nRock*0.78 + thinSoil*0.22
				screeThresh := vec.Lerp(0.91, 0.36, rockStrength)
				slabThresh := vec.Lerp(0.97, 0.62, rockStrength)
				if rockScore > slabThresh && (slope > 0.10 || rockStrength > 0.55) {
					gt.Surfaces[idx] = SurfRock
					continue
				}
				if rockScore > screeThresh {
					gt.Surfaces[idx] = SurfScree
					continue
				}
			}

			// 3. Arid Desert Mode (Humidity <= 0.10): ZERO green meadow grass (pure sand + scree + rock,
			//    keeping only a narrow oasis grass fringe right next to water if WaterAmount > 0!)
			if aridMode {
				if wd < 6.5 && p.WaterAmount > 0.05 && slope < gentle {
					gt.Surfaces[idx] = SurfGround // narrow desert oasis riparian ribbon!
					continue
				}
				if slope > gentle*0.85 || gully > 0.18 || (nRock > 0.58 && hv > gt.BaseH+2.8) {
					gt.Surfaces[idx] = SurfScree
				} else {
					gt.Surfaces[idx] = SurfSand
				}
				continue
			}

			// 4. Coherent Per-Basin Lake Shore Painting (4 distinct identities: sandy, grassy, swampy, rocky!)
			shoreNoise := FBM2D(wx*0.042+13.7, wy*0.042-29.1, seedDetail+311, 2)
			lkKind := lakeShoreKind[idx]
			if lkKind != 0 && wd < 24.0 {
				switch lkKind {
				case 2: // Sandy Beach Lake
					if p.Humidity <= 0.78 && wd < 8.5+3.2*shoreNoise && slope < maxSlope*0.85 {
						gt.Surfaces[idx] = SurfSand
						continue
					}
					gt.Surfaces[idx] = SurfGround // clean dry grass halo blocking marsh
					continue
				case 3: // Rocky / Shingle Lake
					if wd < 8.0+3.0*shoreNoise {
						if slope > gentle*0.85 {
							gt.Surfaces[idx] = SurfRock
						} else {
							gt.Surfaces[idx] = SurfScree
						}
						continue
					}
					gt.Surfaces[idx] = SurfGround
					continue
				case 4: // Grassy Meadow Lake
					gt.Surfaces[idx] = SurfGround // crisp green grass right down to the waterline!
					continue
				case 1: // Swampy Forest Pond (strictly zero sand!)
					if p.Humidity >= 0.25 && wd < 14.0+4.0*shoreNoise && flat > 0.45 {
						if m > 0.64 || wd < 6.0 {
							gt.Surfaces[idx] = SurfSwamp
						} else {
							gt.Surfaces[idx] = SurfMarsh
						}
						continue
					}
				}
			}

			// 5. Natural Fluvial Shorelines (Unified River Continuum & Estuary):
			//    Bank surface emerges directly from local slope, curvature (point-bars), moisture & geology:
			//    - Flat temperate floodplain meadows (slope <= GentleMaxSlope): lush green SurfGround runs
			//      ALL THE WAY to WaterLevel with ZERO mandatory sand/scree stripe!
			//    - Steep/cliffy undercut bluffs & rocky reaches: SurfRock/SurfScree plunges straight into water
			//    - Humid low-drainage floodplain reaches: continuous SurfMarsh/SurfSwamp right to water
			//    - Depositional inner meander point-bars & sunny sandy reaches: SurfSand with grass buffer behind
			pb := float64(gt.PointBar[idx])
			if lkKind == 0 && wd < 18.0 {
				reachN := FBM2D(wx*reachFreq+71.3, wy*reachFreq-49.1, seedDetail+409, 2)
				// 5A. Steep undercut rock cliff or stony reach -> continuous rock/scree right into waterline
				isCliffyBank := slope > maxSlope*0.76 && wd < 10.5+2.2*shoreNoise
				isRockyReach := p.Humidity >= 0.14 && p.Humidity <= 0.86 && (reachN > 0.44 || macroSlope > maxSlope*0.72) && p.RockAmount >= 0.28 && wd < 6.0+2.2*shoreNoise
				if isCliffyBank || isRockyReach {
					if slope > maxSlope*0.92 {
						gt.Surfaces[idx] = SurfRock
					} else {
						gt.Surfaces[idx] = SurfScree
					}
					continue
				}
				// 5B. Swampy / marshy lowland floodplain reach (strictly zero sand!)
				if p.Humidity >= 0.26 && m > 0.59 && flat > 0.46 && pb < 0.30 && reachN >= -0.08 && slope < gentle*0.95 {
					if wd < 13.0+3.5*shoreNoise {
						if m > 0.68 || wd < 4.5 {
							gt.Surfaces[idx] = SurfSwamp
						} else {
							gt.Surfaces[idx] = SurfMarsh
						}
						continue
					}
				}
				// 5C. Depositional inner meander point-bars & sunny sandy beaches on low-to-mid Humidity
				if p.Humidity <= 0.66 && (pb > 0.26 || (reachN < -0.22 && nClim < 0.52)) && slope < gentle*1.30 {
					if wd < 7.0+2.8*shoreNoise+2.8*pb {
						gt.Surfaces[idx] = SurfSand
						continue
					}
					if wd < 18.0 {
						// Grass buffer behind sandy beach so sand & marsh never touch
						gt.Surfaces[idx] = SurfGround
						continue
					}
				}
				// 5D. Flat floodplain meadows & soil-mantled wooded bluffs fall straight through to
				//     SurfGround (lush green grass meeting the waterline directly, matching European rivers!).
			}

			// 6. General TWI / Humidity Lowland & Meadow Soils (zero mud! Inland sand only on dry/semi-arid maps
			//    so temperate Humidity=0.50 hilltops stay lush grass/scree while sandy beaches & point-bars stay bright!)
			if p.Humidity >= 0.24 && m > 0.72 && flat > 0.52 && hv < gt.BaseH+3.6 {
				gt.Surfaces[idx] = SurfSwamp
			} else if p.Humidity >= 0.22 && m > 0.61 && flat > 0.42 && hv < gt.BaseH+4.6 {
				gt.Surfaces[idx] = SurfMarsh
			} else if (p.Humidity < 0.38 && m < vec.Lerp(0.45, 0.24, p.Humidity/0.38) && slope < gentle*1.25) ||
				(p.Humidity < 0.48 && m < 0.17 && hv < gt.BaseH+2.6 && slope < gentle) {
				gt.Surfaces[idx] = SurfSand
			} else {
				gt.Surfaces[idx] = SurfGround
			}
		}
	}

	// 7. Downslope talus gravity invariant: rocky/scree bank cells always propagate scree downslope
	//    to the waterline so grass never sits underneath rock on a river/brook/lake bank.
	enforceGeomorphDownslopeTalus(gt.Surfaces, cellH, gt.WaterDist, sw, sh)

	// 8. Strict dry/wet separation (>= 6u buffer between SurfSand and SurfMarsh/SurfSwamp)
	enforceGeomorphDryWetSeparation(gt.Surfaces, gt.WaterDist, sw, sh, p.Humidity)
}

// gmBankProfile maps normalized bank distance v in [0, 1] (0 = waterline, 1 = bank rim)
// to a concave-slope bank rise whose steepest grade sits directly at the waterline (no flat
// grass shelf at the bottom of incised banks) and blends C1-smoothly into the terrace at v = 1.
func gmBankProfile(v float64) float64 {
	v = vec.Clamp(v, 0, 1)
	return 1.0 - math.Pow(1.0-v, 1.65)
}

// enforceGeomorphDownslopeTalus propagates SurfScree downslope from any bank rock/scree cell
// toward lower water-adjacent grass cells (wd <= 10u), mathematically preventing "grass-rock-grass"
// bank inversions on rivers, brooks, lakes, and canyons.
func enforceGeomorphDownslopeTalus(surfaces []uint8, cellH []float64, waterDist []float32, sw, sh int) {
	isRocky := func(s uint8) bool { return s == SurfScree || s == SurfRock }
	next := make([]uint8, len(surfaces))
	for pass := 0; pass < 8; pass++ {
		copy(next, surfaces)
		changed := false
		for cy := 1; cy < sh-1; cy++ {
			for cx := 1; cx < sw-1; cx++ {
				idx := cy*sw + cx
				if surfaces[idx] != SurfGround || waterDist[idx] > 10.0 {
					continue
				}
				h0 := cellH[idx]
				wd0 := waterDist[idx]
				foundUpslopeRock := false
				for dy := -1; dy <= 1 && !foundUpslopeRock; dy++ {
					for dx := -1; dx <= 1; dx++ {
						if dx == 0 && dy == 0 {
							continue
						}
						nIdx := (cy+dy)*sw + (cx + dx)
						if isRocky(surfaces[nIdx]) && cellH[nIdx] > h0+0.08 && waterDist[nIdx] > wd0+0.15 {
							foundUpslopeRock = true
							break
						}
					}
				}
				if foundUpslopeRock {
					next[idx] = SurfScree
					changed = true
				}
			}
		}
		copy(surfaces, next)
		if !changed {
			break
		}
	}
}

func enforceGeomorphDryWetSeparation(surfaces []uint8, waterDist []float32, sw, sh int, humidity float64) {
	// Any SurfSand within 3 cells (6u) of SurfMarsh/SurfSwamp converts to SurfScree right at the
	// waterline (wet pebble shingle is naturally compatible with marsh) or SurfGround further inland.
	isWet := func(s uint8) bool { return s == SurfMarsh || s == SurfSwamp }
	nearWet := make([]bool, sw*sh)
	for cy := 0; cy < sh; cy++ {
		for cx := 0; cx < sw; cx++ {
			if !isWet(surfaces[cy*sw+cx]) {
				continue
			}
			for dy := -3; dy <= 3; dy++ {
				ny := cy + dy
				if ny < 0 || ny >= sh {
					continue
				}
				for dx := -3; dx <= 3; dx++ {
					nx := cx + dx
					if nx < 0 || nx >= sw {
						continue
					}
					nearWet[ny*sw+nx] = true
				}
			}
		}
	}
	for i, s := range surfaces {
		if s == SurfSand && nearWet[i] {
			if waterDist[i] <= 4.5 {
				surfaces[i] = SurfScree
			} else if humidity < 0.48 {
				surfaces[i] = SurfGround
			} else {
				surfaces[i] = SurfGround
			}
		}
	}
}

// syncGeomorphWaterSurfaces guarantees 100% parity between 1u Heights < WaterLevel and 2u SurfWater
// without ever painting green grass rims onto rocky/scree/sandy beaches.
func syncGeomorphWaterSurfaces(heights []float32, surfaces []uint8, W, H int, waterLevel float64) {
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	for cy := 0; cy < sh; cy++ {
		wy0, wy1 := cy*2, minInt(H-1, cy*2+1)
		for cx := 0; cx < sw; cx++ {
			wx0, wx1 := cx*2, minInt(W-1, cx*2+1)
			hv := 0.25 * (float64(heights[wy0*W+wx0]) + float64(heights[wy0*W+wx1]) +
				float64(heights[wy1*W+wx0]) + float64(heights[wy1*W+wx1]))
			idx := cy*sw + cx
			if hv < waterLevel {
				surfaces[idx] = SurfWater
			} else if surfaces[idx] == SurfWater {
				// Inherit nearest non-water neighbor surface (sand/scree/rock/marsh/ground) cleanly
				rep := SurfGround
				for r := 1; r <= 2 && rep == SurfGround; r++ {
					for dy := -r; dy <= r && rep == SurfGround; dy++ {
						ny := cy + dy
						if ny < 0 || ny >= sh {
							continue
						}
						for dx := -r; dx <= r; dx++ {
							nx := cx + dx
							if nx < 0 || nx >= sw {
								continue
							}
							ns := surfaces[ny*sw+nx]
							if ns != SurfWater && ns != SurfRoad && ns != SurfGravelRoad && ns != SurfConcrete && ns != SurfForestFloor {
								rep = ns
								break
							}
						}
					}
				}
				surfaces[idx] = rep
			}
		}
	}

	// Re-verify downslope talus monotonicity on the final heightmap/waterline after roads,
	// bridges, and settlements finish grading so zero grass-below-rock bank inversions remain.
	waterMask := make([]bool, sw*sh)
	cellH := make([]float64, sw*sh)
	for cy := 0; cy < sh; cy++ {
		wy0, wy1 := cy*2, minInt(H-1, cy*2+1)
		for cx := 0; cx < sw; cx++ {
			wx0, wx1 := cx*2, minInt(W-1, cx*2+1)
			idx := cy*sw + cx
			cellH[idx] = 0.25 * (float64(heights[wy0*W+wx0]) + float64(heights[wy0*W+wx1]) +
				float64(heights[wy1*W+wx0]) + float64(heights[wy1*W+wx1]))
			if surfaces[idx] == SurfWater {
				waterMask[idx] = true
			}
		}
	}
	waterDist := make([]float32, sw*sh)
	computeWaterDistanceField(waterMask, waterDist, sw, sh)
	enforceGeomorphDownslopeTalus(surfaces, cellH, waterDist, sw, sh)
}

// --- Interpolation & terrain smoothing helpers local to geomorph_terrain ---

func catmullRom1D(p0, p1, p2, p3, t float64) float64 {
	t2 := t * t
	t3 := t2 * t
	return 0.5 * ((2.0 * p1) +
		(-p0+p2)*t +
		(2.0*p0-5.0*p1+4.0*p2-p3)*t2 +
		(-p0+3.0*p1-3.0*p2+p3)*t3)
}

func bicubicSample4u(grid []float64, cw, ch int, fx, fy float64) float64 {
	ix := int(math.Floor(fx))
	iy := int(math.Floor(fy))
	tx := fx - float64(ix)
	ty := fy - float64(iy)
	at := func(x, y int) float64 {
		return grid[clampInt(y, 0, ch-1)*cw+clampInt(x, 0, cw-1)]
	}
	var rows [4]float64
	for j := -1; j <= 2; j++ {
		y := iy + j
		rows[j+1] = catmullRom1D(at(ix-1, y), at(ix, y), at(ix+1, y), at(ix+2, y), tx)
	}
	return catmullRom1D(rows[0], rows[1], rows[2], rows[3], ty)
}

func bilinearSample4u(grid []float64, cw, ch int, fx, fy float64) float64 {
	x0 := clampInt(int(math.Floor(fx)), 0, cw-1)
	y0 := clampInt(int(math.Floor(fy)), 0, ch-1)
	x1 := clampInt(x0+1, 0, cw-1)
	y1 := clampInt(y0+1, 0, ch-1)
	tx := vec.Clamp(fx-float64(x0), 0, 1)
	ty := vec.Clamp(fy-float64(y0), 0, 1)
	h0 := grid[y0*cw+x0]*(1-tx) + grid[y0*cw+x1]*tx
	h1 := grid[y1*cw+x0]*(1-tx) + grid[y1*cw+x1]*tx
	return h0*(1-ty) + h1*ty
}

func bilinearSample4uF32(grid []float32, cw, ch int, fx, fy float64) float64 {
	x0 := clampInt(int(math.Floor(fx)), 0, cw-1)
	y0 := clampInt(int(math.Floor(fy)), 0, ch-1)
	x1 := clampInt(x0+1, 0, cw-1)
	y1 := clampInt(y0+1, 0, ch-1)
	tx := vec.Clamp(fx-float64(x0), 0, 1)
	ty := vec.Clamp(fy-float64(y0), 0, 1)
	h0 := float64(grid[y0*cw+x0])*(1-tx) + float64(grid[y0*cw+x1])*tx
	h1 := float64(grid[y1*cw+x0])*(1-tx) + float64(grid[y1*cw+x1])*tx
	return h0*(1-ty) + h1*ty
}

func gmFlattenTerracePad(heights []float32, W, H int, center vec.Vec2, innerR, outerR, minElev, waterLevel float64) {
	cx := clampInt(int(center.X), 0, W-1)
	cy := clampInt(int(center.Y), 0, H-1)
	targetH := math.Max(minElev, float64(heights[cy*W+cx]))
	// Strictly preserve all riverbeds, shallow riffles, and lake pixels below waterLevel.
	waterGuard := waterLevel + 0.04
	x0 := clampInt(int(center.X-outerR), 0, W-1)
	x1 := clampInt(int(center.X+outerR), 0, W-1)
	y0 := clampInt(int(center.Y-outerR), 0, H-1)
	y1 := clampInt(int(center.Y+outerR), 0, H-1)
	for y := y0; y <= y1; y++ {
		row := y * W
		for x := x0; x <= x1; x++ {
			d := math.Hypot(float64(x)-center.X, float64(y)-center.Y)
			if d >= outerR {
				continue
			}
			cur := float64(heights[row+x])
			if cur < waterGuard {
				continue
			}
			w := 1.0 - vec.Smoothstep(innerR, outerR, d)
			heights[row+x] = float32(vec.Lerp(cur, targetH, w*0.88))
		}
	}
}

func gmTalusRelax(heights []float32, W, H int, wl, maxSlope, mtnHeight float64, passes int) {
	talus := maxSlope * 0.90
	if mtnHeight >= 0.72 {
		talus = maxSlope * 1.90
	} else if mtnHeight >= 0.45 {
		talus = maxSlope * 1.38
	}
	tmp := make([]float32, len(heights))
	for pass := 0; pass < passes; pass++ {
		copy(tmp, heights)
		for y := 0; y < H; y++ {
			row := y * W
			for x := 0; x < W; x++ {
				idx := row + x
				h0 := float64(heights[idx])
				if h0 < wl-0.25 {
					continue
				}
				maxDiff := 0.0
				if x > 0 {
					if diff := h0 - float64(heights[idx-1]); diff > maxDiff {
						maxDiff = diff
					}
				}
				if x < W-1 {
					if diff := h0 - float64(heights[idx+1]); diff > maxDiff {
						maxDiff = diff
					}
				}
				if y > 0 {
					if diff := h0 - float64(heights[idx-W]); diff > maxDiff {
						maxDiff = diff
					}
				}
				if y < H-1 {
					if diff := h0 - float64(heights[idx+W]); diff > maxDiff {
						maxDiff = diff
					}
				}
				if maxDiff > talus {
					tmp[idx] -= float32(0.20 * (maxDiff - talus))
				}
			}
		}
		copy(heights, tmp)
	}
}
