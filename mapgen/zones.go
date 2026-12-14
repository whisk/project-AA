package mapgen

import (
	"math"
	"sort"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

type riverSpec struct {
	Points     []vec.Vec2 // strictly upstream (Points[0]) -> downstream (Points[len-1])
	HalfWidth  float64
	HalfWidths []float64 // optional per-vertex half-width widening downstream across confluences
	Depth      float64
	Vertical   bool    // primary traversal axis (roughly N-S vs W-E)
	IsOutlet   bool    // true if creek drains out of a lake downstream (no springhead at Points[0])
	JoinsWater bool    // true if downstream end (Points[len-1]) joins a river or lake mouth (gets funnel flare)
	MouthInset float64 // parent river half-width at mouth so funnel flare unfolds outside the riverbank
}

type lakeSpec struct {
	Center    vec.Vec2
	RX, RY    float64
	Angle     float64
	Depth     float64
	WarpSeed  int64
	SubLobe   vec.Vec2 // offset secondary bay lobe for organic non-circular shorelines
	SubScale  float64
	ShoreType string // "marsh", "sand", or "rock" — coherent per-lake shoreline identity (never mixed on the same lake!)
}

type ridgeSpec struct {
	Points     []vec.Vec2
	HalfWidth  float64
	PeakHeight float64 // height above base plains
	Impassable bool    // true when MountainHeight >= 0.55 creates cliff walls
	CliffSide  float64 // +1 or -1 for asymmetric cuesta escarpment, 0 for symmetric alpine ridge
	NoiseSeed  int64
}

type overlookSpec struct {
	Center     vec.Vec2
	Radius     float64
	Elevation  float64
	RampAngles []float64
}

type macroSkeleton struct {
	WaterStyle  string
	Relief      macroReliefParams
	Ridges      []ridgeSpec
	Aprons      []foothillApron
	Rivers      []riverSpec
	Creeks      []riverSpec
	Lakes       []lakeSpec
	Overlooks   []overlookSpec
	Confluences []confluenceSpec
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

// buildMacroSkeleton synthesizes elevation-first topography (macro relief, basin tilt,
// mountain massifs, connected foothill aprons) and routes watershed-coupled rivers,
// connected lakes, and downhill valley creeks driven by the generator sliders.
func buildMacroSkeleton(p GenerateParams, rng *splitMixRNG) macroSkeleton {
	W, H := float64(p.Width), float64(p.Height)
	minDim := math.Min(W, H)
	scale := p.FeatureScale // 0..1

	style := p.WaterStyle
	if style == "estuary" {
		style = "mixed"
	}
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

	// Pick global watershed flow direction (upland -> lowland outlet).
	primaryVert := rng.Chance(0.5)
	if W > H*1.15 {
		primaryVert = rng.Chance(0.72) // rivers often cross the shorter span
	} else if H > W*1.15 {
		primaryVert = rng.Chance(0.28)
	}
	flowSign := 1.0
	if rng.Chance(0.5) {
		flowSign = -1.0
	}
	var tiltDir vec.Vec2
	if primaryVert {
		tiltDir = vec.V2(rng.Range(-0.28, 0.28), flowSign).Norm()
	} else {
		tiltDir = vec.V2(flowSign, rng.Range(-0.28, 0.28)).Norm()
	}

	sk := macroSkeleton{
		WaterStyle: style,
		Relief: macroReliefParams{
			SeedPlain: int64(rng.Uint64() & 0x7fffffff),
			SeedWarp:  int64(rng.Uint64() & 0x7fffffff),
			SeedHill:  int64(rng.Uint64() & 0x7fffffff),
			TiltDir:   tiltDir,
			TiltAmp:   vec.Lerp(1.2, 2.4, 0.35+0.65*p.MountainHeight),
		},
	}

	// 1. Mountain Massifs, Rare Escarpments & Connected Foothill Aprons FIRST (watershed divides!).
	if p.MountainAmount > 0.08 && p.MountainHeight > 0.08 {
		rawCount := (0.8 + p.MountainAmount*3.6) * vec.Lerp(1.30, 0.65, scale)
		numRidges := clampInt(int(math.Round(rawCount)), 1, 5)
		impassable := p.MountainHeight >= 0.45
		cliffsPlaced := 0

		for i := 0; i < numRidges; i++ {
			span := minDim * vec.Lerp(0.16, 0.38, scale) * vec.Lerp(0.76, 1.15, p.MountainAmount)
			halfW := vec.Lerp(46.0, 96.0, scale) * vec.Lerp(0.80, 1.22, p.MountainAmount)
			if minDim <= 600 {
				halfW = math.Min(halfW, 56.0)
			}
			peakH := vec.Lerp(4.0, 21.0, math.Min(1, p.MountainHeight*1.75))
			if p.MountainHeight > 0.38 {
				t := (p.MountainHeight - 0.38) / 0.62
				peakH += t * t * 26.0
			}
			peakH *= rng.Range(0.88, 1.14)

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
			cliffChance := 0.0
			if p.MountainHeight >= 0.78 && cliffsPlaced < 2 {
				cliffChance = 0.28
			} else if p.MountainHeight >= 0.48 && cliffsPlaced == 0 {
				cliffChance = 0.16
			}
			if cliffChance > 0 && rng.Chance(cliffChance) {
				cliffSide = 1.0
				if rng.Chance(0.5) {
					cliffSide = -1.0
				}
				cliffsPlaced++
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
		sk.Aprons = buildFoothillAprons(sk.Ridges, rng)
	}

	// Evaluate fast 16u coarse macro elevation field so all rivers, lakes, and creeks follow real valleys.
	const coarseStep = 16
	coarseH, cw, ch, coarseBaseH := evalCoarseMacroHeight(sk, p, coarseStep)
	valleyNoiseSeed := int64(rng.Uint64() & 0x7fffffff)

	// 2. Watershed-Routed Rivers ("rivers" or "mixed"), strictly upstream (Points[0]) -> downstream (Points[len-1]).
	if p.WaterAmount > 0.04 && (style == "rivers" || style == "mixed") {
		numRivers := 1
		if p.WaterAmount >= 0.60 && minDim >= 900 && rng.Chance(0.65) {
			numRivers = 2
		}
		if style == "mixed" {
			numRivers = 1
		}

		for ri := 0; ri < numRivers; ri++ {
			avgDim := 0.5 * (W + H)
			sizeFrac := vec.Clamp((avgDim-512.0)/(1792.0-512.0), 0.0, 1.25)
			// Scale river width strongly with map size: ~1x on small (512), ~1.7x on medium (1024),
			// ~2.6x on large (1536), and ~3.1x (up to ~4x at high WaterAmount/FeatureScale) on huge (2048x1536).
			sizeMult := 1.0 + 1.55*sizeFrac + 0.55*sizeFrac*sizeFrac
			halfW := vec.Lerp(8.0, 16.0, p.WaterAmount) * vec.Lerp(0.84, 1.24, scale) * sizeMult * rng.Range(0.84, 1.24)
			if ri == 1 {
				halfW *= rng.Range(0.56, 0.72)
			}
			if minDim <= 600 {
				halfW = math.Min(halfW, 14.5)
			} else {
				halfW = math.Min(halfW, minDim*0.042)
			}
			depth := math.Min(4.4, 2.4+0.85*p.WaterAmount+0.024*math.Max(0, halfW-12.0))

			if ri == 1 && len(sk.Rivers) > 0 && len(sk.Rivers[0].Points) >= 14 {
				// Second river is a major tributary sweeping into River 0 at an acute downstream Y-confluence (32-52 deg).
				mainRv := &sk.Rivers[0]
				joinFrac := rng.Range(0.32, 0.72)
				joinIdx := clampInt(int(joinFrac*float64(len(mainRv.Points)-1)), 5, len(mainRv.Points)-6)
				joinPt := mainRv.Points[joinIdx]
				downTan := mainRv.Points[joinIdx+2].Sub(mainRv.Points[joinIdx-2]).Norm()
				sideSign := 1.0
				if rng.Chance(0.5) {
					sideSign = -1.0
				}
				// Acute downstream Y: pin a smooth curved approach collar so the tributary sweeps tangentially into mainRv.
				acuteAng := rng.Range(0.56, 0.90) // ~32..52 degrees from upstream tangent
				upTan := downTan.Scale(-1)
				sidePerp := vec.V2(-downTan.Y*sideSign, downTan.X*sideSign)
				nearDir := upTan.Scale(math.Cos(acuteAng*0.64)).Add(sidePerp.Scale(math.Sin(acuteAng*0.64))).Norm()
				upDir := upTan.Scale(math.Cos(acuteAng)).Add(sidePerp.Scale(math.Sin(acuteAng))).Norm()

				mainHWAtJoin := riverHalfWidthAt(*mainRv, joinIdx, 0)
				midApproach := joinPt.Add(nearDir.Scale(mainHWAtJoin + 18.0))
				startApproach := joinPt.Add(upDir.Scale(mainHWAtJoin + 52.0))

				// Project to map border on that upstream/lateral side.
				borderTarget := projectToMapBorder(startApproach, upDir, W, H, 18.0)
				rawUp := routeValleyPath(coarseH, cw, ch, coarseStep, startApproach, borderTarget, coarseBaseH, valleyNoiseSeed+131, func(wx, wy float64) float64 {
					pt := vec.V2(wx, wy)
					if pt.Dist(joinPt) < mainHWAtJoin+halfW+38.0 {
						return 0
					}
					if d, _, _ := distPointToPolyline(pt, mainRv.Points); d < mainHWAtJoin+halfW+42.0 {
						return 60.0
					}
					return 0
				})
				tailSimp := simplifyPolylineRDP(rawUp, 26.0)
				if len(tailSimp) >= 2 {
					simp := make([]vec.Vec2, 0, len(tailSimp)+2)
					simp = append(simp, joinPt, midApproach)
					simp = append(simp, tailSimp...)
					// Lightly smooth tributary bends past the confluence collar so zero sharp V-kinks occur.
					if len(simp) >= 5 {
						for pass := 0; pass < 2; pass++ {
							sm := append([]vec.Vec2(nil), simp...)
							for i := 2; i+1 < len(simp); i++ {
								sm[i] = simp[i-1].Scale(0.24).Add(simp[i].Scale(0.52)).Add(simp[i+1].Scale(0.24))
							}
							simp = sm
						}
					}
					pts := sampleCatmullRom(simp, 10)
					// Trim cleanly on map edge or before re-approaching main river.
					trimmed := pts[:0]
					clearedMain := false
					for pi, pt := range pts {
						if pi > 6 && (pt.X < -16 || pt.X > W+16 || pt.Y < -16 || pt.Y > H+16) {
							trimmed = append(trimmed, pt)
							break
						}
						if pi >= 2 {
							if polylineSegmentCrosses(pts[pi-1], pt, mainRv.Points) {
								break
							}
							d, _, _ := distPointToPolyline(pt, mainRv.Points)
							if !clearedMain {
								if d > mainHWAtJoin+halfW+44.0 {
									clearedMain = true
								}
							} else if d < mainHWAtJoin+halfW+26.0 {
								break
							}
						}
						trimmed = append(trimmed, pt)
					}
					if len(trimmed) >= 12 {
						// Reverse so Points[0] is upstream border -> Points[len-1] is downstream confluence!
						revPts := reverseVec2(trimmed)
						trib := riverSpec{
							Points:     revPts,
							HalfWidth:  halfW,
							Depth:      depth * 0.90,
							Vertical:   !primaryVert,
							JoinsWater: true,
						}
						initRiverWidths(&trib)
						applyTributaryMouthFlare(&trib, 1.32)
						sk.Rivers = append(sk.Rivers, trib)
						// Record confluence fillet & widen main river visibly downstream of confluence.
						tribDir := revPts[len(revPts)-1].Sub(revPts[maxInt(0, len(revPts)-5)]).Norm()
						if tribDir.LenSq() < 0.1 {
							tribDir = nearDir.Scale(-1)
						}
						sk.Confluences = append(sk.Confluences, confluenceSpec{
							Pos:       joinPt,
							DownDir:   downTan,
							TribDir:   tribDir,
							MainHalfW: mainHWAtJoin,
							TribHalfW: halfW,
							MainDepth: mainRv.Depth,
							IsCreek:   false,
						})
						applyConfluenceWidening(mainRv, joinIdx, halfW, 0.78, halfW*0.36, mainRv.HalfWidth*1.52)
					}
				}
				continue
			}

			// Primary river: choose lowest-elevation start/end entries in the middle 24%..76% span
			// on the upland edge -> lowland outlet edge, then route through valley corridors around massifs.
			var pStart, pGoal vec.Vec2
			pickEdgeEntry := func(fixedCoord float64, vertical bool) vec.Vec2 {
				bestPt := vec.V2(W*0.5, H*0.5)
				bestScore := 1e18
				for tries := 0; tries < 9; tries++ {
					f := rng.Range(0.24, 0.76)
					var cand vec.Vec2
					if vertical {
						cand = vec.V2(f*W, fixedCoord)
					} else {
						cand = vec.V2(fixedCoord, f*H)
					}
					sc := sampleCoarseH(coarseH, cw, ch, coarseStep, cand) + rng.Range(0, 1.4)
					if sc < bestScore {
						bestScore = sc
						bestPt = cand
					}
				}
				return bestPt
			}
			if primaryVert {
				if flowSign >= 0 {
					pStart = pickEdgeEntry(8, true)
					pGoal = pickEdgeEntry(H-8, true)
				} else {
					pStart = pickEdgeEntry(H-8, true)
					pGoal = pickEdgeEntry(8, true)
				}
			} else {
				if flowSign >= 0 {
					pStart = pickEdgeEntry(8, false)
					pGoal = pickEdgeEntry(W-8, false)
				} else {
					pStart = pickEdgeEntry(W-8, false)
					pGoal = pickEdgeEntry(8, false)
				}
			}

			raw := routeValleyPath(coarseH, cw, ch, coarseStep, pStart, pGoal, coarseBaseH, valleyNoiseSeed, func(wx, wy float64) float64 {
				// Keep main river comfortably away from side borders so both banks have rich territory.
				if primaryVert {
					if wx < W*0.14 || wx > W*0.86 {
						return 14.0
					}
				} else {
					if wy < H*0.14 || wy > H*0.86 {
						return 14.0
					}
				}
				return 0
			})
			simp := simplifyPolylineRDP(raw, vec.Lerp(20.0, 30.0, scale))
			// Resample to regular control spacing (wider on broad rivers so curves stay stately and never pinch)
			// so flat valley stretches ALWAYS get natural European S-bends instead of straight canals.
			ctrlSpacing := math.Max(vec.Lerp(108.0, 158.0, scale), halfW*3.8)
			simp = resamplePolyline(simp, ctrlSpacing)
			meanderAmp := minDim * vec.Lerp(0.052, 0.105, 1.0-0.35*scale) * (0.72 + 0.28*p.WaterAmount)
			phase := rng.Range(0, 2*math.Pi)
			cycles := rng.Range(1.3, 2.3) * vec.Lerp(1.25, 0.80, scale)
			for i := 1; i+1 < len(simp); i++ {
				if sampleCoarseH(coarseH, cw, ch, coarseStep, simp[i]) > coarseBaseH+3.6 {
					continue // stay tucked inside natural mountain valley passes
				}
				t := float64(i) / float64(len(simp)-1)
				segDir := simp[i+1].Sub(simp[i-1]).Norm()
				perp := vec.V2(-segDir.Y, segDir.X)
				off := math.Sin(t*cycles*2*math.Pi+phase) * meanderAmp * 0.72
				off += rng.Range(-0.22, 0.22) * meanderAmp
				cand := simp[i].Add(perp.Scale(off))
				cand.X = vec.Clamp(cand.X, W*0.15, W*0.85)
				cand.Y = vec.Clamp(cand.Y, H*0.15, H*0.85)
				if sampleCoarseH(coarseH, cw, ch, coarseStep, cand) <= coarseBaseH+4.2 {
					simp[i] = cand
				}
			}
			// Smooth control points after meander offsets so rivers have wide, graceful bends (zero sharp V-kinks).
			if len(simp) >= 4 {
				for pass := 0; pass < 2; pass++ {
					sm := append([]vec.Vec2(nil), simp...)
					for i := 1; i+1 < len(simp); i++ {
						sm[i] = simp[i-1].Scale(0.24).Add(simp[i].Scale(0.52)).Add(simp[i+1].Scale(0.24))
					}
					simp = sm
				}
			}
			// Extend slightly past both map edges so the river flows cleanly off-map.
			if len(simp) >= 2 {
				d0 := simp[0].Sub(simp[1]).Norm()
				simp[0] = simp[0].Add(d0.Scale(28.0))
				d1 := simp[len(simp)-1].Sub(simp[len(simp)-2]).Norm()
				simp[len(simp)-1] = simp[len(simp)-1].Add(d1.Scale(28.0))
			}

			rv := riverSpec{
				Points:    sampleCatmullRom(simp, 10),
				HalfWidth: halfW,
				Depth:     depth,
				Vertical:  primaryVert,
			}
			initRiverWidths(&rv)
			sk.Rivers = append(sk.Rivers, rv)
		}
	}

	// 3. Lakes / Ponds ("lakes" or "mixed") placed in natural lowland basins away from massifs & rivers.
	if p.WaterAmount > 0.04 && (style == "lakes" || style == "mixed") {
		countScale := vec.Lerp(1.45, 0.58, scale)
		baseCount := 1.4 + p.WaterAmount*4.2
		if style == "mixed" {
			baseCount *= 0.55
		}
		numLakes := clampInt(int(math.Round(baseCount*countScale)), 1, 7)
		for i := 0; i < numLakes; i++ {
			baseR := minDim * vec.Lerp(0.038, 0.095, scale) * vec.Lerp(0.65, 1.20, p.WaterAmount)
			if style == "mixed" {
				baseR *= 0.78
			}
			rx := baseR * rng.Range(0.75, 1.35)
			ry := baseR * rng.Range(0.65, 1.25)
			maxLR := math.Max(rx, ry)
			margin := maxLR + 44.0
			if margin > minDim*0.42 {
				margin = minDim * 0.42
			}
			var c, subLobe vec.Vec2
			var subScale float64
			placed := false
			bestElev := 1e18
			for tries := 0; tries < 42; tries++ {
				cand := vec.V2(rng.Range(margin, W-margin), rng.Range(margin, H-margin))
				elev := sampleCoarseH(coarseH, cw, ch, coarseStep, cand)
				// Prefer lowland basins; never carve a lake into the side of a tall mountain massif.
				if elev > coarseBaseH+4.6 {
					continue
				}
				lobeAng := rng.Range(0, 2*math.Pi)
				candSubScale := rng.Range(0.58, 0.84)
				candSub := cand.Add(vec.FromAngle(lobeAng).Scale(math.Min(rx, ry) * rng.Range(0.55, 0.95)))
				if sampleCoarseH(coarseH, cw, ch, coarseStep, candSub) > coarseBaseH+5.0 {
					continue
				}
				ok := true
				for _, prev := range sk.Lakes {
					minLakeSep := (maxLR+math.Max(prev.RX, prev.RY))*1.35 + 28.0
					if cand.Dist(prev.Center) < minLakeSep || candSub.Dist(prev.Center) < minLakeSep*0.85 {
						ok = false
						break
					}
				}
				if ok {
					for _, rv := range sk.Rivers {
						dCenter, _, _ := distPointToPolyline(cand, rv.Points)
						dSub, _, _ := distPointToPolyline(candSub, rv.Points)
						if dCenter < maxLR*1.65+rv.HalfWidth*1.25+68.0 || dSub < maxLR*candSubScale*1.55+rv.HalfWidth*1.25+54.0 {
							ok = false
							break
						}
					}
				}
				if ok && elev < bestElev {
					c = cand
					subLobe = candSub
					subScale = candSubScale
					bestElev = elev
					placed = true
					if elev <= coarseBaseH+1.2 {
						break // ideal lowland basin found
					}
				}
			}
			if !placed {
				continue
			}
			// Assign one coherent shore archetype to this lake ("marsh", "sand", or "rock").
			// A map at average humidity can host a sandy or rocky lake alongside a swampy forest pond,
			// while each individual lake strictly maintains its own single shore identity!
			nearRidge := bestElev > coarseBaseH+1.1
			if !nearRidge {
				for _, rg := range sk.Ridges {
					if d, _, _ := distPointToPolyline(c, rg.Points); d < rg.HalfWidth+maxLR+90.0 {
						nearRidge = true
						break
					}
				}
			}
			shoreType := "marsh"
			switch {
			case p.Humidity <= 0.24:
				if nearRidge && rng.Chance(0.55) {
					shoreType = "rock"
				} else if rng.Chance(0.22) {
					shoreType = "rock"
				} else {
					shoreType = "sand"
				}
			case p.Humidity >= 0.78:
				if nearRidge && rng.Chance(0.35) {
					shoreType = "rock"
				} else {
					shoreType = "marsh"
				}
			default:
				humT := vec.Clamp((p.Humidity-0.24)/0.54, 0, 1)
				wMarsh := vec.Lerp(0.12, 0.78, humT)
				wSand := vec.Lerp(0.62, 0.10, humT)
				wRock := 0.26
				if nearRidge {
					wRock += 0.36
				}
				// Encourage multi-lake maps at average humidity to showcase distinct lake shore types.
				usedMarsh, usedSand, usedRock := 0, 0, 0
				for _, prev := range sk.Lakes {
					switch prev.ShoreType {
					case "marsh":
						usedMarsh++
					case "sand":
						usedSand++
					case "rock":
						usedRock++
					}
				}
				if len(sk.Lakes) > 0 {
					if usedMarsh == 0 {
						wMarsh *= 1.65
					}
					if usedSand == 0 {
						wSand *= 1.65
					}
					if usedRock == 0 {
						wRock *= 1.65
					}
				}
				tot := wMarsh + wSand + wRock
				roll := rng.Range(0, tot)
				if roll < wMarsh {
					shoreType = "marsh"
				} else if roll < wMarsh+wSand {
					shoreType = "sand"
				} else {
					shoreType = "rock"
				}
			}
			sk.Lakes = append(sk.Lakes, lakeSpec{
				Center:    c,
				RX:        rx,
				RY:        ry,
				Angle:     rng.Range(0, math.Pi),
				Depth:     2.2 + 1.0*p.WaterAmount,
				WarpSeed:  int64(rng.Uint64() & 0x7fffffff),
				SubLobe:   subLobe,
				SubScale:  subScale,
				ShoreType: shoreType,
			})
		}
	}

	// 4. Valley-Guided Long Tributary Creeks & Natural Lake Drainage
	//    Convention: Points[0] = upstream source (spring / border / lake outlet) -> Points[len-1] = downstream mouth!
	if p.WaterAmount >= 0.16 && (len(sk.Rivers) > 0 || len(sk.Lakes) > 0) && minDim >= 768 {
		// Helper to trace a valley-routed creek safely with zero X-crossings against all rivers, lakes, and creeks.
		// Optional collarPrefix pins an acute curved Y-approach into a parent river so RDP simplification
		// never collapses the mouth into a stiff 90-degree T-pipe!
		// Returns (points, joinedRiverIdx, joinedRiverSegIdx, ok).
		traceSafeCreek := func(
			collarPrefix []vec.Vec2,
			targetPt vec.Vec2,
			parentRiverIdx, parentLakeIdx int,
			isOutlet bool,
			seedOff int64,
		) ([]vec.Vec2, int, int, bool) {
			if len(collarPrefix) == 0 {
				return nil, -1, -1, false
			}
			anchorPt := collarPrefix[0]
			routeStart := collarPrefix[len(collarPrefix)-1]
			raw := routeValleyPath(coarseH, cw, ch, coarseStep, routeStart, targetPt, coarseBaseH, valleyNoiseSeed+seedOff, func(wx, wy float64) float64 {
				pt := vec.V2(wx, wy)
				pen := 0.0
				for li, lk := range sk.Lakes {
					if li == parentLakeIdx {
						continue
					}
					if lakeNormalizedDist(pt, lk) < 1.85 {
						pen += 80.0
					}
				}
				for ri, rv := range sk.Rivers {
					if ri == parentRiverIdx && pt.Dist(anchorPt) < rv.HalfWidth+54.0 {
						continue
					}
					d, _, _ := distPointToPolyline(pt, rv.Points)
					if d < rv.HalfWidth+40.0 {
						pen += 85.0
					} else if d < rv.HalfWidth+82.0 {
						// Encourage creeks to fan out into the countryside instead of hugging parallel to rivers.
						pen += 12.0 * (1.0 - (d-(rv.HalfWidth+40.0))/42.0)
					}
				}
				for _, prevCr := range sk.Creeks {
					if d, _, _ := distPointToPolyline(pt, prevCr.Points); d < prevCr.HalfWidth+34.0 {
						pen += 75.0
					}
				}
				return pen
			})
			tailSimp := simplifyPolylineRDP(raw, 20.0)
			if len(tailSimp) < 2 {
				return nil, -1, -1, false
			}
			// Combine pinned curved Y-approach collar with the valley-routed tail.
			simp := make([]vec.Vec2, 0, len(collarPrefix)+len(tailSimp))
			simp = append(simp, collarPrefix...)
			simp = append(simp, tailSimp[1:]...)
			// Extend past border if target lies outside map.
			if targetPt.X < 0 || targetPt.X > W || targetPt.Y < 0 || targetPt.Y > H {
				simp[len(simp)-1] = targetPt
			}
			pts := sampleCatmullRom(simp, 10)
			trimmed := pts[:0]
			clearedParentRiver := parentRiverIdx < 0
			joinedRvIdx, joinedRvSeg := -1, -1
			for pi, pt := range pts {
				if pi > 6 && (pt.X < -10 || pt.X > W+10 || pt.Y < -10 || pt.Y > H+10) {
					trimmed = append(trimmed, pt)
					break
				}
				hitObstacle := false
				if pi > 5 {
					for li, lk := range sk.Lakes {
						if li == parentLakeIdx {
							continue
						}
						if lakeNormalizedDist(pt, lk) < 1.75 {
							hitObstacle = true
							break
						}
					}
				}
				if !hitObstacle && pi >= 2 {
					for ri, rv := range sk.Rivers {
						if polylineSegmentCrosses(pts[pi-1], pt, rv.Points) {
							hitObstacle = true
							break
						}
						d, segIdx, segT, _ := nearestRiverInfo(pt, rv)
						localRvHW := riverHalfWidthAt(rv, segIdx, segT)
						if ri == parentRiverIdx {
							if !clearedParentRiver {
								if d > localRvHW+42.0 {
									clearedParentRiver = true
								}
							} else if d < localRvHW+26.0 {
								hitObstacle = true
								break
							}
						} else if d < localRvHW+30.0 {
							// For a lake outlet draining downhill into a main river, snap cleanly into a Y-mouth!
							if isOutlet && pi >= 8 {
								// Extend cleanly to the parent river centerline for a seamless confluence.
								snapIdx := clampInt(segIdx, 2, len(rv.Points)-3)
								trimmed = append(trimmed, pt, rv.Points[snapIdx])
								joinedRvIdx = ri
								joinedRvSeg = snapIdx
							}
							hitObstacle = true
							break
						}
					}
				}
				if !hitObstacle && pi >= 1 {
					for _, prevCr := range sk.Creeks {
						if polylineSegmentCrosses(pts[pi-1], pt, prevCr.Points) {
							hitObstacle = true
							break
						}
						if d, _, _ := distPointToPolyline(pt, prevCr.Points); d < prevCr.HalfWidth+28.0 {
							hitObstacle = true
							break
						}
					}
				}
				if hitObstacle {
					break
				}
				trimmed = append(trimmed, pt)
			}
			if len(trimmed) < 12 {
				return nil, -1, -1, false
			}
			// Require a genuine countryside creek (not a short stub glued to the riverbank).
			arcLen := 0.0
			for k := 1; k < len(trimmed); k++ {
				arcLen += trimmed[k].Dist(trimmed[k-1])
			}
			minCreekLen := 180.0
			if parentRiverIdx >= 0 && parentRiverIdx < len(sk.Rivers) {
				minCreekLen += sk.Rivers[parentRiverIdx].HalfWidth
			}
			if arcLen < minCreekLen {
				return nil, -1, -1, false
			}
			if !isOutlet {
				// Traced upstream from mouth -> reverse so Points[0] = upstream spring/border, Points[len-1] = mouth!
				return reverseVec2(trimmed), -1, -1, true
			}
			return trimmed, joinedRvIdx, joinedRvSeg, true
		}

		// 4A. River tributary brooks (sweeping smoothly into acute downstream Y-confluences 28-48 deg).
		numRiverCreeks := 0
		if len(sk.Rivers) > 0 {
			numRiverCreeks = 1
			if p.WaterAmount >= 0.45 && minDim >= 1024 && (style == "rivers" || len(sk.Lakes) == 0) {
				numRiverCreeks = 2
			}
		}
		for ci := 0; ci < numRiverCreeks; ci++ {
			rIdx := ci % len(sk.Rivers)
			rv := &sk.Rivers[rIdx]
			if len(rv.Points) < 14 {
				continue
			}
			fracLo, fracHi := 0.28, 0.48
			if ci%2 == 1 {
				fracLo, fracHi = 0.56, 0.78
			} else if numRiverCreeks == 1 {
				fracLo, fracHi = 0.30, 0.72
			}
			frac := rng.Range(fracLo, fracHi)
			joinIdx := clampInt(int(frac*float64(len(rv.Points)-1)), 5, len(rv.Points)-6)
			joinPt := rv.Points[joinIdx]
			downTan := rv.Points[joinIdx+2].Sub(rv.Points[joinIdx-2]).Norm()
			sideSign := 1.0
			if ci%2 == 1 {
				sideSign = -1.0
			} else if rng.Chance(0.5) {
				sideSign = -1.0
			}
			// Acute curved downstream Y-collar: sweeps smoothly from ~26 deg near mouth to ~38-50 deg further upstream.
			acuteAng := rng.Range(0.52, 0.86) // ~30..49 deg
			upTan := downTan.Scale(-1)
			sidePerp := vec.V2(-downTan.Y*sideSign, downTan.X*sideSign)
			nearDir := upTan.Scale(math.Cos(acuteAng*0.58)).Add(sidePerp.Scale(math.Sin(acuteAng*0.58))).Norm()
			upDir := upTan.Scale(math.Cos(acuteAng)).Add(sidePerp.Scale(math.Sin(acuteAng))).Norm()

			rvHWAtJoin := riverHalfWidthAt(*rv, joinIdx, 0)
			pMid := joinPt.Add(nearDir.Scale(rvHWAtJoin + 16.0))
			pCollar := joinPt.Add(upDir.Scale(rvHWAtJoin + 48.0))

			length := rng.Range(460.0, 960.0) * (minDim / 1024.0) * vec.Lerp(0.86, 1.14, scale)
			target := pCollar.Add(upDir.Scale(length))
			if pts, _, _, ok := traceSafeCreek([]vec.Vec2{joinPt, pMid, pCollar}, target, rIdx, -1, false, int64(311+ci*73)); ok {
				creekSizeScale := vec.Lerp(1.0, 1.45, vec.Clamp((0.5*(W+H)-1024.0)/768.0, 0.0, 1.0))
				cwVal := rng.Range(3.2, 4.3) * creekSizeScale
				sk.Creeks = append(sk.Creeks, riverSpec{
					Points:     pts,
					HalfWidth:  cwVal,
					Depth:      0.36,
					JoinsWater: true,
					MouthInset: rvHWAtJoin,
				})
				tribDir := pts[len(pts)-1].Sub(pts[maxInt(0, len(pts)-6)]).Norm()
				if tribDir.LenSq() < 0.1 {
					tribDir = nearDir.Scale(-1)
				}
				sk.Confluences = append(sk.Confluences, confluenceSpec{
					Pos:       joinPt,
					DownDir:   downTan,
					TribDir:   tribDir,
					MainHalfW: rvHWAtJoin,
					TribHalfW: cwVal,
					MainDepth: rv.Depth,
					IsCreek:   true,
				})
				applyConfluenceWidening(rv, joinIdx, cwVal, 0.95, math.Max(cwVal*0.46, rvHWAtJoin*0.09), rv.HalfWidth*1.46)
			}
		}

		// 4B. Natural Lake Drainage: connect ~65-75% of larger lakes in normal/humid climates
		// with an uphill inflow creek or downhill outlet brook, while leaving smaller woodland pools
		// naturally isolated (underground-spring fed).
		lakeStreamsAdded := 0
		maxLakeStreams := 2
		if style == "mixed" {
			maxLakeStreams = 1
		}
		for li, lk := range sk.Lakes {
			if lakeStreamsAdded >= maxLakeStreams {
				break
			}
			lakeSize := math.Max(lk.RX, lk.RY)
			// Smaller ponds often sit secluded with underground springs; larger lakes usually drain.
			connectChance := 0.72
			if lakeSize < minDim*0.052 {
				connectChance = 0.32
			}
			if p.Humidity < 0.25 {
				connectChance *= 0.40
			}
			if !rng.Chance(connectChance) {
				continue
			}

			// Alternate naturally between an upland inflow brook (spring/border -> lake)
			// and a lowland outlet stream (lake -> river/border).
			makeOutlet := rng.Chance(0.50)
			var dir vec.Vec2
			if makeOutlet {
				// Outlet drains roughly downhill in TiltDir.
				dir = tiltDir.Rotate(rng.Range(-0.55, 0.55)).Norm()
			} else {
				// Inflow comes from upland direction (or toward a nearby ridge foothill).
				dir = tiltDir.Scale(-1).Rotate(rng.Range(-0.65, 0.65)).Norm()
				bestDist := 1e9
				for _, rg := range sk.Ridges {
					if len(rg.Points) == 0 {
						continue
					}
					pm := rg.Points[len(rg.Points)/2]
					d := lk.Center.Dist(pm)
					if d > lakeSize+120.0 && d < bestDist && d < minDim*0.65 {
						bestDist = d
						dir = pm.Sub(lk.Center).Norm().Rotate(rng.Range(-0.26, 0.26)).Norm()
					}
				}
			}
			startPt := lk.Center.Add(dir.Scale(math.Min(lk.RX, lk.RY) * 0.78))
			length := rng.Range(440.0, 920.0) * (minDim / 1024.0) * vec.Lerp(0.86, 1.14, scale)
			target := startPt.Add(dir.Scale(length))
			if pts, joinedRv, joinedSeg, ok := traceSafeCreek([]vec.Vec2{startPt}, target, -1, li, makeOutlet, int64(709+li*97)); ok {
				creekSizeScale := vec.Lerp(1.0, 1.45, vec.Clamp((0.5*(W+H)-1024.0)/768.0, 0.0, 1.0))
				cwVal := rng.Range(3.2, 4.3) * creekSizeScale
				mouthInset := 0.0
				if makeOutlet && joinedRv >= 0 && joinedRv < len(sk.Rivers) {
					rv := &sk.Rivers[joinedRv]
					jIdx := clampInt(joinedSeg, 2, len(rv.Points)-3)
					mouthInset = riverHalfWidthAt(*rv, jIdx, 0)
				}
				sk.Creeks = append(sk.Creeks, riverSpec{
					Points:     pts,
					HalfWidth:  cwVal,
					Depth:      0.36,
					IsOutlet:   makeOutlet,
					JoinsWater: !makeOutlet || joinedRv >= 0,
					MouthInset: mouthInset,
				})
				if makeOutlet && joinedRv >= 0 && joinedRv < len(sk.Rivers) {
					rv := &sk.Rivers[joinedRv]
					jIdx := clampInt(joinedSeg, 2, len(rv.Points)-3)
					downTan := rv.Points[jIdx+2].Sub(rv.Points[jIdx-2]).Norm()
					tribDir := pts[len(pts)-1].Sub(pts[maxInt(0, len(pts)-5)]).Norm()
					rvHWAtJoin := riverHalfWidthAt(*rv, jIdx, 0)
					sk.Confluences = append(sk.Confluences, confluenceSpec{
						Pos:       rv.Points[jIdx],
						DownDir:   downTan,
						TribDir:   tribDir,
						MainHalfW: rvHWAtJoin,
						TribHalfW: cwVal,
						MainDepth: rv.Depth,
						IsCreek:   true,
					})
					applyConfluenceWidening(rv, jIdx, cwVal, 0.95, math.Max(cwVal*0.46, rvHWAtJoin*0.09), rv.HalfWidth*1.46)
				}
				lakeStreamsAdded++
			}
		}
	}

	// 5. High-Ground Tactical Overlooks (flat hilltop plateaus with 2-3 smooth graded ramps).
	if p.MountainAmount >= 0.25 && p.MountainHeight >= 0.25 && minDim >= 768 {
		numOv := 1
		if minDim >= 1400 {
			numOv = 2
		}
		for oi := 0; oi < numOv; oi++ {
			for tries := 0; tries < 24; tries++ {
				cand := vec.V2(rng.Range(W*0.22, W*0.78), rng.Range(H*0.22, H*0.78))
				ok := true
				for _, rv := range sk.Rivers {
					if d, _, _ := distPointToPolyline(cand, rv.Points); d < rv.HalfWidth+54.0 {
						ok = false
						break
					}
				}
				for _, lk := range sk.Lakes {
					if lakeNormalizedDist(cand, lk) < 1.55 {
						ok = false
						break
					}
				}
				for _, prev := range sk.Overlooks {
					if cand.Dist(prev.Center) < 240.0 {
						ok = false
						break
					}
				}
				if !ok {
					continue
				}
				numRamps := 2 + rng.Intn(2) // 2 or 3 ramped approaches
				baseA := rng.Range(0, 2*math.Pi)
				ramps := make([]float64, numRamps)
				for r := 0; r < numRamps; r++ {
					ramps[r] = baseA + float64(r)*(2*math.Pi/float64(numRamps)) + rng.Range(-0.28, 0.28)
				}
				sk.Overlooks = append(sk.Overlooks, overlookSpec{
					Center:     cand,
					Radius:     rng.Range(18.0, 22.0),
					Elevation:  vec.Lerp(5.5, 8.2, p.MountainHeight),
					RampAngles: ramps,
				})
				break
			}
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

	// Snap shared interior borders cleanly onto an impassable river centerline only where a
	// river already separates the two neighboring zones' hubs (eliminates stranded cross-river slivers
	// while keeping all land-only borders crisp straight H/V cadastral lines).
	alignRiverSectorBorders(grid, sw, sh, zp)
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

func polylineSegmentCrosses(a, b vec.Vec2, poly []vec.Vec2) bool {
	if len(poly) < 2 {
		return false
	}
	cross := func(p, q, r vec.Vec2) float64 {
		return (q.X-p.X)*(r.Y-p.Y) - (q.Y-p.Y)*(r.X-p.X)
	}
	for i := 0; i+1 < len(poly); i++ {
		c, d := poly[i], poly[i+1]
		d1 := cross(a, b, c)
		d2 := cross(a, b, d)
		d3 := cross(c, d, a)
		d4 := cross(c, d, b)
		if ((d1 > 0 && d2 < 0) || (d1 < 0 && d2 > 0)) && ((d3 > 0 && d4 < 0) || (d3 < 0 && d4 > 0)) {
			return true
		}
	}
	return false
}
