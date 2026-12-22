package mapgen

import (
	"container/heap"
	"math"
	"sort"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// gmRoadClass defines a data-driven road & bridge engineering class so the network planner
// naturally scales to N road types (highways, gravel roads, future boulevards/haul roads/trails)
// with zero hardcoded 2-tier branches.
type gmRoadClass struct {
	ID           string  // "highway", "gravel", ...
	Rank         int     // 1 = highest-capacity arterial .. N = lightest track
	Surface      uint8   // SurfRoad, SurfGravelRoad, ...
	MaskCode     uint8   // RoadMask2u value (1 = paved arterial, 2 = gravel/track)
	HalfWidth    float64 // carriageway half-width
	SimplifyEps  float64 // Douglas-Peucker dry straightness tolerance
	FilletRadius float64 // corner fillet turn radius
	FilletSteps  int     // Bezier fillet subdivisions
	TurnPenalty  float64 // A* heading-continuity penalty (world-unit cost)

	// Bridge & ford crossing properties
	BridgeStyle  string  // "highway" | "country"
	BridgeWidth  float64 // 3D deck width
	BridgeHP     float64 // per-segment HP
	FordMaxDepth float64 // <= depth uses splash ford (0.0 = always bridge; 0.56 = ford brooks)

	// Economic construction cost profile (1.0 = 1 world unit of flat dry road of this class)
	CostWeight        float64 // relative unit build expense across classes
	BenefitAffinity   float64 // traffic capacity value multiplier
	MinDemandForClass float64 // soft demand level where this class earns full affinity
	GentleSlopeExtra  float64 // extra per-u cost at GentleMaxSlope
	SteepSlopeExtra   float64 // extra per-u cost at MaxSlope (passable hills stay cheap vs bridges!)
	CliffPenalty      float64 // > MaxSlope (impassable to XL vehicles)
	BankSetbackWeight float64 // penalty within 16u of water banks

	// A* geometry-search water weights (strong enough to pick narrowest pinch-point & share bridges
	// without making wide rivers exceed A* expansion budgets!)
	DeepBridgeEntry   float64 // A* fixed entry cost into deep river
	DeepBridgePerU    float64 // A* per-u crossing cost across deep river
	ShallowCrossEntry float64 // A* fixed entry cost into shallow brook
	ShallowCrossPerU  float64 // A* per-u crossing cost across shallow brook
	ReuseMultiplier   float64 // cost multiplier when sharing an existing road/bridge

	// True real-world economic build cost multipliers (15-35x bridge cost!) evaluated on the routed polyline
	EconBridgeFixed float64 // capital cost per new bridge built
	EconBridgePerU  float64 // per-u economic cost of new bridge deck
	EconBrookPerU   float64 // per-u economic cost of new brook crossing (high for bridged asphalt, low for gravel ford)
	EconBrookFixed  float64 // fixed economic cost per new brook crossing

	// Civil-engineering longitudinal grading & earthwork cut/fill limits
	MaxGrade       float64 // max longitudinal slope |dz/ds| along road centerline (e.g. 0.11 highway, 0.17 gravel)
	MaxCutDepth    float64 // practical max excavation depth before prohibitive routing cost (e.g. 8.0m highway, 4.2m gravel)
	MaxFillHeight  float64 // max modest fill height over small dry dips (e.g. 2.2m highway, 1.4m gravel)
	CutCostPerSqU  float64 // routing & economic cost weight per unit cutDepth^2 along the corridor
	FillCostPerSqU float64 // routing & economic cost weight per unit fillHeight^2 along the corridor
}

func gmDefaultRoadClasses() []gmRoadClass {
	return []gmRoadClass{
		{
			ID:                "highway",
			Rank:              1,
			Surface:           SurfRoad,
			MaskCode:          1,
			HalfWidth:         7.5,
			SimplifyEps:       8.5,
			FilletRadius:      18.0,
			FilletSteps:       5,
			TurnPenalty:       3.6,
			BridgeStyle:       "highway",
			BridgeWidth:       20.0,
			BridgeHP:          1500.0,
			FordMaxDepth:      0.0, // highways always bridge water (no magic span-length cliff)
			CostWeight:        1.00,
			BenefitAffinity:   1.00,
			MinDemandForClass: 0.48,
			GentleSlopeExtra:  0.45,
			SteepSlopeExtra:   3.35, // total 4.8/u at MaxSlope + quadratic excavation volume cost over hills!
			CliffPenalty:      240.0,
			BankSetbackWeight: 5.5,
			DeepBridgeEntry:   52.0,
			DeepBridgePerU:    7.5, // A* picks narrowest straight crossing & shares bridges within ~250u
			ShallowCrossEntry: 42.0,
			ShallowCrossPerU:  9.5, // A* never runs longitudinally down a brook
			ReuseMultiplier:   0.22,
			EconBridgeFixed:   220.0,
			EconBridgePerU:    24.0, // true 24x real-world bridge economics for network scoring!
			EconBrookFixed:    160.0,
			EconBrookPerU:     30.0, // huge penalty for asphalt across brooks!
			MaxGrade:          0.11,
			MaxCutDepth:       8.0,
			MaxFillHeight:     2.2,
			CutCostPerSqU:     0.65,
			FillCostPerSqU:    0.45,
		},
		{
			ID:                "gravel",
			Rank:              2,
			Surface:           SurfGravelRoad,
			MaskCode:          2,
			HalfWidth:         5.5,
			SimplifyEps:       5.5,
			FilletRadius:      11.0,
			FilletSteps:       4,
			TurnPenalty:       0.9,
			BridgeStyle:       "country",
			BridgeWidth:       16.0,
			BridgeHP:          900.0,
			FordMaxDepth:      0.56, // gravel roads ford shallow brooks and bridge deep rivers
			CostWeight:        0.52,
			BenefitAffinity:   0.64,
			MinDemandForClass: 0.12,
			GentleSlopeExtra:  0.30,
			SteepSlopeExtra:   1.90, // total 3.2/u at MaxSlope + lighter mountain-pass cut cost
			CliffPenalty:      200.0,
			BankSetbackWeight: 2.0,
			DeepBridgeEntry:   44.0,
			DeepBridgePerU:    6.2,
			ShallowCrossEntry: 8.0,
			ShallowCrossPerU:  2.2, // gravel easily fords shallow brooks
			ReuseMultiplier:   0.24,
			EconBridgeFixed:   150.0,
			EconBridgePerU:    17.0,
			EconBrookFixed:    10.0,
			EconBrookPerU:     2.6, // tiny ford cost for gravel tracks!
			MaxGrade:          0.17,
			MaxCutDepth:       4.2,
			MaxFillHeight:     1.4,
			CutCostPerSqU:     0.42,
			FillCostPerSqU:    0.30,
		},
	}
}

// gmRoadNode represents any connectable destination in the road network (settlement of any size,
// factory of any tier, HQ, off-map regional border portal, or future POI).
type gmRoadNode struct {
	ID        int
	Pos       vec.Vec2
	ZoneID    int // >= 0 for zone hub, -1 for border portal / standalone POI
	Demand    float64
	Required  bool     // must be connected (HQs & factories)
	IsBorder  bool     // off-map regional transit portal
	BorderDir vec.Vec2 // outward map-edge unit normal when IsBorder == true
}

const (
	gmWaterNone      uint8 = 0
	gmWaterShallow   uint8 = 1
	gmWaterDeep      uint8 = 2
	gmWaterForbidden uint8 = 3
)

// gmRoadAStarEnv holds precomputed per-class 4u construction cost grids, dynamic road/bridge reuse
// layers, and O(1)-reset stamped A* scratch buffers.
type gmRoadAStarEnv struct {
	cw, ch      int
	gt          *gmTerrain
	classes     []gmRoadClass
	classCost   [][]float64 // [classIdx][cw*ch] per-world-unit static terrain & earthwork cost
	estCut4u    []float64   // [cw*ch] estimated ridge/hill excavation depth (world units)
	waterKind   []uint8     // [cw*ch] gmWater*
	routedRank  []uint8     // [cw*ch] best class.Rank routed so far (0 = none)
	bridgeReuse []bool      // [cw*ch] existing bridge deck centerlines & dry approach leads
	bridgeHalo  []bool      // [cw*ch] water/bank exclusion halo flanking existing bridges

	// Reusable O(1)-reset A* workspace
	gScore   []float64
	parent   []int32
	stamp    []uint32
	curStamp uint32
	pq       gmAStarHeap
}

// gmBoxBlurGrid4u computes a fast O(W*H) separable box blur over a cw*ch grid with radius r cells.
func gmBoxBlurGrid4u(src []float64, cw, ch, r int) []float64 {
	tmp := make([]float64, cw*ch)
	dst := make([]float64, cw*ch)
	if r < 1 {
		copy(dst, src)
		return dst
	}
	// Horizontal pass
	for y := 0; y < ch; y++ {
		row := y * cw
		sum := 0.0
		cnt := 0
		for x := 0; x <= minInt(r, cw-1); x++ {
			sum += src[row+x]
			cnt++
		}
		for x := 0; x < cw; x++ {
			tmp[row+x] = sum / float64(cnt)
			addX := x + r + 1
			if addX < cw {
				sum += src[row+addX]
				cnt++
			}
			remX := x - r
			if remX >= 0 {
				sum -= src[row+remX]
				cnt--
			}
		}
	}
	// Vertical pass
	for x := 0; x < cw; x++ {
		sum := 0.0
		cnt := 0
		for y := 0; y <= minInt(r, ch-1); y++ {
			sum += tmp[y*cw+x]
			cnt++
		}
		for y := 0; y < ch; y++ {
			dst[y*cw+x] = sum / float64(cnt)
			addY := y + r + 1
			if addY < ch {
				sum += tmp[addY*cw+x]
				cnt++
			}
			remY := y - r
			if remY >= 0 {
				sum -= tmp[remY*cw+x]
				cnt--
			}
		}
	}
	return dst
}

func newGMRoadAStarEnv(gh *geomorphHydro, gt *gmTerrain, classes []gmRoadClass, cfg RefineConfig) *gmRoadAStarEnv {
	cw, ch := gh.CW, gh.CH
	total := cw * ch
	sw, sh := gt.SW, gt.SH

	env := &gmRoadAStarEnv{
		cw:          cw,
		ch:          ch,
		gt:          gt,
		classes:     classes,
		classCost:   make([][]float64, len(classes)),
		estCut4u:    make([]float64, total),
		waterKind:   make([]uint8, total),
		routedRank:  make([]uint8, total),
		bridgeReuse: make([]bool, total),
		bridgeHalo:  make([]bool, total),
		gScore:      make([]float64, total),
		parent:      make([]int32, total),
		stamp:       make([]uint32, total),
		pq:          make(gmAStarHeap, 0, 2048),
	}
	for ci := range classes {
		env.classCost[ci] = make([]float64, total)
	}

	// Precompute 4u dry terrain elevations and two-scale blurred baselines (56u ridge & 112u massif)
	// so earthwork routing prices narrow spurs as excavatable cuts and tall mountains as costly climbs.
	h4u := make([]float64, total)
	for cy := 0; cy < ch; cy++ {
		wy := float64(cy)*gmCellSize + 2.0
		for cx := 0; cx < cw; cx++ {
			wx := float64(cx)*gmCellSize + 2.0
			h4u[cy*cw+cx] = math.Max(gt.WaterLevel, gt.sampleHeight1u(wx, wy))
		}
	}
	base56 := gmBoxBlurGrid4u(h4u, cw, ch, 14)  // 56u radius: detects narrow ridges/spurs
	base112 := gmBoxBlurGrid4u(h4u, cw, ch, 28) // 112u radius: detects broad hills/mountain massifs
	for i := 0; i < total; i++ {
		ridgeExcess := math.Max(0, h4u[i]-base56[i])
		massifRise := math.Max(0, h4u[i]-base112[i])
		env.estCut4u[i] = math.Max(ridgeExcess, massifRise*0.65)
	}

	gentle := math.Max(0.05, cfg.GentleMaxSlope)
	maxSl := math.Max(gentle+0.05, cfg.MaxSlope)

	for cy := 0; cy < ch; cy++ {
		wy := float64(cy)*gmCellSize + 2.0
		sy := clampInt(int(wy)/2, 0, sh-1)
		for cx := 0; cx < cw; cx++ {
			wx := float64(cx)*gmCellSize + 2.0
			sx := clampInt(int(wx)/2, 0, sw-1)
			idx4 := cy*cw + cx
			idx2 := sy*sw + sx

			// Open sea estuary mouth and contour lakes are strictly forbidden.
			if gh.EstuaryMask[idx4] > 0.58 || gh.LakeOwner[idx4] > 0 || gt.LakeMask2u[idx2] > 0 {
				env.waterKind[idx4] = gmWaterForbidden
				for ci := range classes {
					env.classCost[ci][idx4] = 1e7
				}
				continue
			}
			if gh.EstuaryMask[idx4] > 0.28 {
				env.waterKind[idx4] = gmWaterDeep
				for ci, c := range classes {
					env.classCost[ci][idx4] = c.DeepBridgePerU * 2.4
				}
				continue
			}
			// 1-cell lakeshore buffer so roads don't graze contour lakes.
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
				env.waterKind[idx4] = gmWaterNone
				for ci := range classes {
					env.classCost[ci][idx4] = 95.0
				}
				continue
			}

			surf := gt.Surfaces[idx2]
			h := gt.sampleHeight1u(wx, wy)
			depth := gt.WaterLevel - h
			if surf == SurfWater || depth > 0.25 {
				// Purely physical depth-driven crossing classification (no brook vs river binary tag!):
				// any river reach/riffle <= 0.54m can be splash-forded by gravel tracks; deeper water needs a bridge.
				if depth <= 0.54 {
					env.waterKind[idx4] = gmWaterShallow
					for ci, c := range classes {
						env.classCost[ci][idx4] = c.ShallowCrossPerU
					}
				} else {
					env.waterKind[idx4] = gmWaterDeep
					for ci, c := range classes {
						env.classCost[ci][idx4] = c.DeepBridgePerU
					}
				}
				continue
			}

			// Dry land: volume-based earthwork routing. Narrow steep spurs/ridges (estCut <= MaxCutDepth,
			// slope <= 1.85*MaxSlope) can be punched straight through with a rocky road cut at excavation
			// volume cost, while broad tall mountain massifs & peaks above MaxCutDepth incur prohibitive
			// excavation cost so roads prefer valleys, natural saddles, or detours.
			sl := gmCellMaxSlope1u(gt.Heights, gt.W, gt.H, int(wx), int(wy), 3)
			wd := float64(gt.WaterDist[idx2])
			estCut := env.estCut4u[idx4]
			wetPen := 0.0
			if surf == SurfSwamp {
				wetPen = 2.6
			} else if surf == SurfMarsh {
				wetPen = 1.4
			}

			for ci, c := range classes {
				var cost float64
				effCut := math.Max(0, estCut-0.55)
				cutVolCost := c.CutCostPerSqU * effCut * effCut
				if estCut > c.MaxCutDepth {
					over := estCut - c.MaxCutDepth
					cutVolCost += over*over*18.0 + c.CliffPenalty*0.45
				}
				if sl > maxSl {
					if estCut <= c.MaxCutDepth && sl <= maxSl*1.85 {
						// Excavatable steep ridge/spur: pay full steep slope + excavation volume cost + rock-blasting surcharge
						extraSl := (sl - maxSl) / math.Max(0.1, maxSl)
						cost = 1.0 + c.GentleSlopeExtra + c.SteepSlopeExtra + cutVolCost + 4.5 + extraSl*14.0
					} else {
						// Sheer mountain cliff / tall massif face beyond practical open-cut depth
						cost = c.CliffPenalty + (sl-maxSl)*240.0 + cutVolCost
					}
				} else if sl > gentle {
					t := (sl - gentle) / (maxSl - gentle)
					cost = 1.0 + c.GentleSlopeExtra + c.SteepSlopeExtra*t*t + cutVolCost
				} else {
					t := sl / gentle
					cost = 1.0 + c.GentleSlopeExtra*t + cutVolCost
				}
				if wd > 0 && wd < 16.0 {
					cost += c.BankSetbackWeight * (1.0 - wd/16.0)
				}
				cost += wetPen
				env.classCost[ci][idx4] = cost
			}
		}
	}

	return env
}

// route runs bridge-aware, class-specific economic A* returning the world-space polyline and total
// construction cost in equivalent world-units of flat road of class ci.
func (env *gmRoadAStarEnv) route(start, end vec.Vec2, ci int) ([]vec.Vec2, float64, bool) {
	cw, ch := env.cw, env.ch
	sx := clampInt(int(start.X/gmCellSize), 0, cw-1)
	sy := clampInt(int(start.Y/gmCellSize), 0, ch-1)
	gx := clampInt(int(end.X/gmCellSize), 0, cw-1)
	gy := clampInt(int(end.Y/gmCellSize), 0, ch-1)
	sIdx := sy*cw + sx
	gIdx := gy*cw + gx
	if sIdx == gIdx {
		return []vec.Vec2{start, end}, 0, true
	}

	c := env.classes[ci]
	costs := env.classCost[ci]

	env.curStamp++
	if env.curStamp == 0 {
		clear(env.stamp)
		env.curStamp = 1
	}
	st := env.curStamp

	env.stamp[sIdx] = st
	env.gScore[sIdx] = 0
	env.parent[sIdx] = -1

	env.pq = env.pq[:0]
	heap.Push(&env.pq, gmAStarItem{
		idx: int32(sIdx),
		g:   0,
		f:   math.Hypot(float64(gx-sx), float64(gy-sy)) * gmCellSize * 1.35,
	})

	const maxIter = 55000
	iter := 0
	found := false
	for env.pq.Len() > 0 && iter < maxIter {
		iter++
		cur := heap.Pop(&env.pq).(gmAStarItem)
		idx := int(cur.idx)
		if idx == gIdx {
			found = true
			break
		}
		if cur.g > env.gScore[idx]+1e-6 {
			continue
		}
		cx, cy := idx%cw, idx/cw
		pIdx := env.parent[idx]
		var prevDX, prevDY int
		if pIdx >= 0 {
			prevDX = cx - int(pIdx)%cw
			prevDY = cy - int(pIdx)/cw
		}
		curWK := env.waterKind[idx]

		for d := 0; d < 8; d++ {
			nx, ny := cx+d8DX[d], cy+d8DY[d]
			if nx < 1 || nx >= cw-1 || ny < 1 || ny >= ch-1 {
				continue
			}
			ni := ny*cw + nx
			nWK := env.waterKind[ni]
			if nWK == gmWaterForbidden {
				continue
			}
			unitCost := costs[ni]
			if unitCost >= 1e6 {
				continue
			}

			reusedBridge := env.bridgeReuse[ni]
			if reusedBridge {
				unitCost = c.ReuseMultiplier
			} else if env.bridgeHalo[ni] {
				if unitCost < 550.0 {
					unitCost = 550.0
				}
			} else if rt := env.routedRank[ni]; rt > 0 && nWK == gmWaterNone {
				if int(rt) <= c.Rank {
					unitCost *= c.ReuseMultiplier
				} else {
					unitCost *= 0.62
				}
			}

			stepDist := gmCellSize
			if d8DX[d] != 0 && d8DY[d] != 0 {
				stepDist = gmCellSize * math.Sqrt2
			}

			turnPen := 0.0
			if pIdx >= 0 && (d8DX[d] != prevDX || d8DY[d] != prevDY) {
				turnPen = c.TurnPenalty
				if curWK != gmWaterNone && nWK != gmWaterNone && !reusedBridge {
					turnPen += 22.0 // keep water crossings straight rather than curving mid-channel
				}
			}

			entryPen := 0.0
			if nWK != gmWaterNone && curWK == gmWaterNone && !reusedBridge {
				if nWK == gmWaterShallow {
					entryPen = c.ShallowCrossEntry
				} else if nWK == gmWaterDeep {
					entryPen = c.DeepBridgeEntry
				}
			}

			ng := cur.g + stepDist*unitCost + turnPen + entryPen
			if env.stamp[ni] != st || ng < env.gScore[ni] {
				env.stamp[ni] = st
				env.gScore[ni] = ng
				env.parent[ni] = int32(idx)
				heur := math.Hypot(float64(gx-nx), float64(gy-ny)) * gmCellSize * 1.35
				heap.Push(&env.pq, gmAStarItem{idx: int32(ni), g: ng, f: ng + heur})
			}
		}
	}

	if !found {
		return nil, 1e12, false
	}

	var rev []vec.Vec2
	for cur := int32(gIdx); cur >= 0; cur = env.parent[cur] {
		cx, cy := int(cur)%cw, int(cur)/cw
		rev = append(rev, vec.V2(float64(cx)*gmCellSize+2.0, float64(cy)*gmCellSize+2.0))
		if cur == int32(sIdx) {
			break
		}
	}
	pts := gmReversePoints(rev)
	pts[0] = start
	pts[len(pts)-1] = end
	// Compute true real-world economic construction cost along the routed polyline (with full 15-35x
	// bridge & brook economics, dry road & slope costs, and existing road/bridge reuse discounts).
	econCost := env.evaluateEconomicCost(pts, ci)
	return pts, econCost, true
}

// evaluateEconomicCost measures the true real-world civil-engineering build cost along a routed
// polyline pts for road class ci: flat/sloped dry road + exact 1D cut-and-fill excavation volume
// required to maintain c.MaxGrade + existing road/bridge reuse discounts + full 17-30x new bridge costs.
func (env *gmRoadAStarEnv) evaluateEconomicCost(pts []vec.Vec2, ci int) float64 {
	if len(pts) < 2 {
		return 0
	}
	c := env.classes[ci]
	costs := env.classCost[ci]
	total := 0.0
	prevWK := gmWaterNone

	// Solve the actual grade-constrained vertical profile along pts (fast mode) to price real cut-and-fill earthworks!
	var gradedZ []float64
	if env.gt != nil {
		gradedZ = gmSolvePolylineProfile1DFast(pts, env.gt, c.MaxGrade, c.MaxCutDepth, c.MaxFillHeight)
	}

	for i := 1; i < len(pts); i++ {
		segLen := pts[i].Dist(pts[i-1])
		if segLen < 1e-4 {
			continue
		}
		mid := pts[i-1].Lerp(pts[i], 0.5)
		cx := clampInt(int(mid.X/gmCellSize), 0, env.cw-1)
		cy := clampInt(int(mid.Y/gmCellSize), 0, env.ch-1)
		idx := cy*env.cw + cx
		wk := env.waterKind[idx]

		if env.bridgeReuse[idx] {
			total += segLen * c.ReuseMultiplier
			prevWK = gmWaterNone
			continue
		}
		switch wk {
		case gmWaterDeep:
			if prevWK != gmWaterDeep {
				total += c.EconBridgeFixed
			}
			total += segLen * c.EconBridgePerU
		case gmWaterShallow:
			if prevWK != gmWaterShallow {
				total += c.EconBrookFixed
			}
			total += segLen * c.EconBrookPerU
		default:
			uc := costs[idx]
			if uc >= 1e6 {
				uc = c.CliffPenalty
			}
			// Replace approximate cell cut estimate with exact solved 1D cut/fill volume cost along this corridor.
			if len(gradedZ) == len(pts) && env.gt != nil {
				rawMid := env.gt.sampleHeight1u(mid.X, mid.Y)
				tarMid := 0.5 * (gradedZ[i-1] + gradedZ[i])
				delta := rawMid - tarMid
				if delta > 0 {
					// Actual excavation cut depth needed to keep c.MaxGrade
					uc = math.Max(1.0, uc-c.CutCostPerSqU*env.estCut4u[idx]*env.estCut4u[idx])
					uc += c.CutCostPerSqU * delta * delta
					if delta > c.MaxCutDepth {
						over := delta - c.MaxCutDepth
						uc += over * over * 16.0
					}
				} else if fill := -delta; fill > 0.15 {
					uc += c.FillCostPerSqU * fill * fill
				}
			}
			if rt := env.routedRank[idx]; rt > 0 {
				if int(rt) <= c.Rank {
					uc *= c.ReuseMultiplier
				} else {
					uc *= 0.62
				}
			}
			total += segLen * uc
		}
		prevWK = wk
	}
	return total
}

func (env *gmRoadAStarEnv) markRoad(pts []vec.Vec2, rank uint8) {
	for _, pt := range pts {
		cx := clampInt(int(pt.X/gmCellSize), 0, env.cw-1)
		cy := clampInt(int(pt.Y/gmCellSize), 0, env.ch-1)
		idx := cy*env.cw + cx
		if env.routedRank[idx] == 0 || rank < env.routedRank[idx] {
			env.routedRank[idx] = rank
		}
	}
}

func (env *gmRoadAStarEnv) markBridge(br mapfmt.BridgeSpec, gt *gmTerrain) {
	span := br.EndPos.Sub(br.StartPos)
	spanLen := span.Len()
	if spanLen < 4.0 {
		return
	}
	dir := span.Scale(1.0 / spanLen)
	perp := vec.V2(-dir.Y, dir.X)
	halfW := br.Width * 0.5
	haloLat := halfW + 36.0
	pad := haloLat + 20.0

	x0 := clampInt(int(math.Floor((math.Min(br.StartPos.X, br.EndPos.X)-pad)/gmCellSize)), 1, env.cw-2)
	x1 := clampInt(int(math.Ceil((math.Max(br.StartPos.X, br.EndPos.X)+pad)/gmCellSize)), 1, env.cw-2)
	y0 := clampInt(int(math.Floor((math.Min(br.StartPos.Y, br.EndPos.Y)-pad)/gmCellSize)), 1, env.ch-2)
	y1 := clampInt(int(math.Ceil((math.Max(br.StartPos.Y, br.EndPos.Y)+pad)/gmCellSize)), 1, env.ch-2)

	for cy := y0; cy <= y1; cy++ {
		wy := float64(cy)*gmCellSize + 2.0
		sy := clampInt(int(wy)/2, 0, gt.SH-1)
		for cx := x0; cx <= x1; cx++ {
			wx := float64(cx)*gmCellSize + 2.0
			rel := vec.V2(wx-br.StartPos.X, wy-br.StartPos.Y)
			along := rel.Dot(dir)
			if along < -18.0 || along > spanLen+18.0 {
				continue
			}
			lat := math.Abs(rel.Dot(perp))
			idx4 := cy*env.cw + cx
			if lat <= 4.5 && along >= -12.0 && along <= spanLen+12.0 {
				env.bridgeReuse[idx4] = true
				env.bridgeHalo[idx4] = false
				continue
			}
			if lat <= haloLat && !env.bridgeReuse[idx4] {
				sx := clampInt(int(wx)/2, 0, gt.SW-1)
				wd := float64(gt.WaterDist[sy*gt.SW+sx])
				if env.waterKind[idx4] != gmWaterNone || (wd < 14.0 && lat <= halfW+22.0) {
					env.bridgeHalo[idx4] = true
				}
			}
		}
	}
}

// selectGeomorphBorderPortals picks up to 4 clean dry map-border transit portals (one per side,
// clear of rivers, brooks, lakes, estuary, and steep cliffs) aligned near peripheral high-demand
// settlements so regional highways pass naturally through the battlefield.
func selectGeomorphBorderPortals(gh *geomorphHydro, zl *gmZoneLayout, gt *gmTerrain, env *gmRoadAStarEnv, p GenerateParams, cfg RefineConfig) []gmRoadNode {
	if p.RoadAmount < 0.12 {
		return nil
	}
	W, H := float64(gt.W), float64(gt.H)
	margin := math.Max(80.0, math.Min(W, H)*0.10)

	type sideSpec struct {
		dir    vec.Vec2
		sample func(t float64) vec.Vec2
	}
	sides := []sideSpec{
		{dir: vec.V2(-1, 0), sample: func(t float64) vec.Vec2 { return vec.V2(4.0, vec.Lerp(margin, H-margin, t)) }},
		{dir: vec.V2(1, 0), sample: func(t float64) vec.Vec2 { return vec.V2(W-4.0, vec.Lerp(margin, H-margin, t)) }},
		{dir: vec.V2(0, -1), sample: func(t float64) vec.Vec2 { return vec.V2(vec.Lerp(margin, W-margin, t), 4.0) }},
		{dir: vec.V2(0, 1), sample: func(t float64) vec.Vec2 { return vec.V2(vec.Lerp(margin, W-margin, t), H-4.0) }},
	}

	isDryClearPortal := func(pt vec.Vec2) bool {
		cx := clampInt(int(pt.X/gmCellSize), 0, env.cw-1)
		cy := clampInt(int(pt.Y/gmCellSize), 0, env.ch-1)
		if env.waterKind[cy*env.cw+cx] != gmWaterNone {
			return false
		}
		if gt.sampleHeight1u(pt.X, pt.Y) < gt.WaterLevel+0.25 {
			return false
		}
		sx := clampInt(int(pt.X)/2, 0, gt.SW-1)
		sy := clampInt(int(pt.Y)/2, 0, gt.SH-1)
		if gt.WaterDist[sy*gt.SW+sx] < 24.0 {
			return false
		}
		if gmCellMaxSlope1u(gt.Heights, gt.W, gt.H, int(pt.X), int(pt.Y), 3) > cfg.MaxSlope*0.72 {
			return false
		}
		return true
	}

	var portals []gmRoadNode
	for _, sd := range sides {
		bestScore := -1e9
		var bestPt vec.Vec2
		found := false
		for k := 0; k <= 28; k++ {
			t := float64(k) / 28.0
			pt := sd.sample(t)
			if !isDryClearPortal(pt) {
				continue
			}
			// Prefer border points near a high-demand settlement (HQ/factory/town) for natural corridors.
			nearScore := -1e9
			for _, z := range zl.Zones {
				if z.Demand < 0.45 {
					continue
				}
				d := pt.Dist(z.HubPos)
				sc := z.Demand*1.6 - d/(math.Min(W, H)*0.45)
				if sc > nearScore {
					nearScore = sc
				}
			}
			// Gently prefer middle 65% of the edge rather than extreme map corners.
			midBias := 0.35 * (1.0 - math.Abs(2.0*t-1.0))
			sc := nearScore + midBias
			if sc > bestScore {
				bestScore = sc
				bestPt = pt
				found = true
			}
		}
		if found {
			portals = append(portals, gmRoadNode{
				Pos:       bestPt,
				ZoneID:    -1,
				Demand:    0.95,
				Required:  false,
				IsBorder:  true,
				BorderDir: sd.dir,
			})
		}
	}
	return portals
}

// gmNetEdge records a built road corridor between two gmRoadNodes for shortest-path detour scoring.
type gmNetEdge struct {
	to   int
	dist float64
}

// planAndBuildGeomorphRoadNetwork runs the real-world economic benefit-minus-cost road planner:
//  1. Builds unified gmRoadNode list from zones with Demand > 0 + dry map-border portals.
//  2. Routes 1-2 continuous through-battlefield regional corridors (Border -> Major Anchors -> Opposing Border).
//  3. Runs greedy best-first benefit-minus-cost corridor selection across all registered gmRoadClasses
//     until all Required anchors (HQs & factories) are connected and no positive-value link remains.
func (rn *gmRoadNetwork) planAndBuildGeomorphRoadNetwork(
	gh *geomorphHydro,
	zl *gmZoneLayout,
	gt *gmTerrain,
	env *gmRoadAStarEnv,
	p GenerateParams,
	cfg RefineConfig,
	rng *splitMixRNG,
) {
	// 1. Collect all active nodes (zones with Demand > 0 + dry border portals).
	var nodes []gmRoadNode
	zoneToNode := make([]int, len(zl.Zones))
	for i := range zoneToNode {
		zoneToNode[i] = -1
	}
	for zi, z := range zl.Zones {
		if z.Demand <= 0.01 && z.HomePlayer < 0 && !z.HasFactory {
			continue
		}
		req := z.HomePlayer >= 0 || z.HasFactory
		nid := len(nodes)
		zoneToNode[zi] = nid
		nodes = append(nodes, gmRoadNode{
			ID:       nid,
			Pos:      z.HubPos,
			ZoneID:   zi,
			Demand:   z.Demand,
			Required: req,
		})
	}

	portals := selectGeomorphBorderPortals(gh, zl, gt, env, p, cfg)
	var borderIDs []int
	for _, bp := range portals {
		bp.ID = len(nodes)
		borderIDs = append(borderIDs, bp.ID)
		nodes = append(nodes, bp)
	}
	if len(nodes) < 2 {
		return
	}

	nNodes := len(nodes)
	netAdj := make([][]gmNetEdge, nNodes)
	builtPair := make(map[[2]int]bool)
	hubLegs := make([][]gmRoadPath, nNodes)
	hubAxis := make([]float64, nNodes)
	hasHubAxis := make([]bool, nNodes)

	pairKey := func(a, b int) [2]int {
		if a > b {
			a, b = b, a
		}
		return [2]int{a, b}
	}

	// Commit one routed road corridor between nodes[a] and nodes[b] using road class ci.
	commitCorridor := func(a, b, ci int, rawPts []vec.Vec2) {
		c := env.classes[ci]
		na, nb := nodes[a], nodes[b]

		// Acute (<50°) T-junction pre-merge on non-border settlement hubs.
		actualStart, actualEnd := na.Pos, nb.Pos
		mergedA, mergedB := false, false
		if !na.IsBorder {
			if mp, ok := gmFindAcuteMergePoint(na.Pos, nb.Pos, hubLegs[a], 50.0*math.Pi/180.0); ok {
				actualStart = mp
				mergedA = true
			}
		}
		if !nb.IsBorder {
			if mp, ok := gmFindAcuteMergePoint(nb.Pos, na.Pos, hubLegs[b], 50.0*math.Pi/180.0); ok {
				actualEnd = mp
				mergedB = true
			}
		}
		if mergedA || mergedB {
			if rePts, _, ok := env.route(actualStart, actualEnd, ci); ok && len(rePts) >= 2 {
				rawPts = rePts
			}
		}
		if len(rawPts) < 2 {
			rawPts = []vec.Vec2{actualStart, actualEnd}
		}

		// Eliminate double-crossings on any river or brook branch.
		rawPts = gmEliminateDoubleBranchCrossings(rawPts, gt, env.waterKind, env.cw, env.ch)

		// Snap cleanly onto any nearby existing bridge (full-segment check).
		rawPts = gmSnapToNearbyBridge(rawPts, rn.Bridges, 28.0)

		// Orthogonal 90-degree crossroad alignment on arterial settlement hubs (Rank == 1).
		if c.Rank == 1 {
			if !na.IsBorder && !mergedA && len(rawPts) >= 4 {
				if !hasHubAxis[a] {
					d := rawPts[minInt(len(rawPts)-1, 5)].Sub(na.Pos)
					if d.LenSq() > 1.0 {
						ang := math.Atan2(d.Y, d.X)
						if math.Abs(ang) < 14.0*math.Pi/180.0 || math.Abs(math.Abs(ang)-math.Pi*0.5) < 14.0*math.Pi/180.0 {
							ang = 0
						}
						hubAxis[a] = ang
						hasHubAxis[a] = true
					}
				}
				if hasHubAxis[a] {
					rawPts = gmAlignEndpointOrthogonal(rawPts, true, hubAxis[a], 30.0)
				}
			}
			if !nb.IsBorder && !mergedB && len(rawPts) >= 4 {
				if !hasHubAxis[b] {
					d := rawPts[maxInt(0, len(rawPts)-6)].Sub(nb.Pos)
					if d.LenSq() > 1.0 {
						ang := math.Atan2(d.Y, d.X)
						if math.Abs(ang) < 14.0*math.Pi/180.0 || math.Abs(math.Abs(ang)-math.Pi*0.5) < 14.0*math.Pi/180.0 {
							ang = 0
						}
						hubAxis[b] = ang
						hasHubAxis[b] = true
					}
				}
				if hasHubAxis[b] {
					rawPts = gmAlignEndpointOrthogonal(rawPts, false, hubAxis[b], 30.0)
				}
			}
		}

		simp := gmSimplifyRoadDry(rawPts, gt, c.SimplifyEps)
		smoothPts := gmFilletPolyline(simp, c.FilletRadius, c.FilletSteps)
		smoothPts = gmResamplePolyline(smoothPts, 4.0)

		// Extract class-consistent 3D bridges (or splash fords when maxDepth <= c.FordMaxDepth).
		prevBridgeCnt := len(rn.Bridges)
		smoothPts = rn.extractBridgesAndFordsForPath(smoothPts, c, gh, gt, cfg)
		for bi := prevBridgeCnt; bi < len(rn.Bridges); bi++ {
			env.markBridge(rn.Bridges[bi], gt)
		}

		// Extended-domain square border exit for any border portal endpoint (+20u past map edge).
		if na.IsBorder && len(smoothPts) >= 2 {
			extPt := smoothPts[0].Add(na.BorderDir.Scale(20.0))
			smoothPts = append([]vec.Vec2{extPt}, smoothPts...)
			rn.BorderCheckpoints = append(rn.BorderCheckpoints, gmCheckpoint{
				Pos: na.Pos.Sub(na.BorderDir.Scale(34.0)),
				Dir: na.BorderDir.Neg(),
			})
		}
		if nb.IsBorder && len(smoothPts) >= 2 {
			extPt := smoothPts[len(smoothPts)-1].Add(nb.BorderDir.Scale(20.0))
			smoothPts = append(smoothPts, extPt)
			rn.BorderCheckpoints = append(rn.BorderCheckpoints, gmCheckpoint{
				Pos: nb.Pos.Sub(nb.BorderDir.Scale(34.0)),
				Dir: nb.BorderDir.Neg(),
			})
		}

		env.markRoad(smoothPts, uint8(c.Rank))

		// Measure true polyline length for network detour graph.
		polyLen := 0.0
		for k := 1; k < len(smoothPts); k++ {
			polyLen += smoothPts[k].Dist(smoothPts[k-1])
		}
		netAdj[a] = append(netAdj[a], gmNetEdge{to: b, dist: polyLen})
		netAdj[b] = append(netAdj[b], gmNetEdge{to: a, dist: polyLen})
		builtPair[pairKey(a, b)] = true

		rp := gmRoadPath{
			Tier:          c.Rank,
			ClassID:       c.ID,
			MaskCode:      c.MaskCode,
			Points:        smoothPts,
			HalfW:         c.HalfWidth,
			MaxGrade:      c.MaxGrade,
			MaxCutDepth:   c.MaxCutDepth,
			MaxFillHeight: c.MaxFillHeight,
			Surface:       c.Surface,
			FromZone:      na.ZoneID,
			ToZone:        nb.ZoneID,
			IsOffmap:      na.IsBorder || nb.IsBorder,
		}
		rn.Roads = append(rn.Roads, rp)
		if !mergedA {
			hubLegs[a] = append(hubLegs[a], rp)
		}
		if !mergedB {
			rev := rp
			rev.Points = gmReversePoints(rp.Points)
			hubLegs[b] = append(hubLegs[b], rev)
		}
	}

	// --- PHASE 1: Regional Through-Battlefield Arteries (Border -> Major Anchors -> Opposing Border) ---
	// Find opposing map-border portal pairs (e.g., West<->East, North<->South) so primary highways
	// sweep cleanly THROUGH the battlefield instead of dead-ending inside it.
	if p.RoadAmount >= 0.15 && len(borderIDs) >= 2 {
		type borderPair struct {
			a, b  int
			score float64
		}
		var bpairs []borderPair
		for i := 0; i < len(borderIDs); i++ {
			for j := i + 1; j < len(borderIDs); j++ {
				na, nb := nodes[borderIDs[i]], nodes[borderIDs[j]]
				if na.BorderDir.Dot(nb.BorderDir) > -0.35 {
					continue // only opposing edges (W<->E or N<->S)
				}
				// Score by how many high-demand settlements lie near the corridor line na->nb
				sc := 0.0
				for _, nd := range nodes {
					if nd.IsBorder || nd.Demand < 0.50 {
						continue
					}
					d, _ := gmDistPointToSegT(nd.Pos, na.Pos, nb.Pos)
					if d < math.Min(float64(gt.W), float64(gt.H))*0.30 {
						sc += nd.Demand * (1.0 - d/(math.Min(float64(gt.W), float64(gt.H))*0.32))
					}
				}
				bpairs = append(bpairs, borderPair{a: borderIDs[i], b: borderIDs[j], score: sc})
			}
		}
		sort.Slice(bpairs, func(i, j int) bool { return bpairs[i].score > bpairs[j].score })

		wantThrough := 1
		if p.RoadAmount >= 0.45 && math.Min(float64(gt.W), float64(gt.H)) >= 1200 && len(bpairs) >= 2 {
			wantThrough = 2
		}
		highwayCI := 0 // Rank 1 primary arterial class
		gravelCI := len(env.classes) - 1

		for pi := 0; pi < len(bpairs) && pi < wantThrough; pi++ {
			bp := bpairs[pi]
			pa, pb := nodes[bp.a].Pos, nodes[bp.b].Pos
			axis := pb.Sub(pa)
			axisLen := math.Max(1.0, axis.Len())
			axisDir := axis.Scale(1.0 / axisLen)

			// Gather 2..4 major anchors (Demand >= 0.65) close to this through-corridor, ordered along axis.
			type anchorProj struct {
				id   int
				proj float64
				lat  float64
			}
			var anchors []anchorProj
			maxLat := math.Min(float64(gt.W), float64(gt.H)) * 0.28
			for _, nd := range nodes {
				if nd.IsBorder || nd.Demand < 0.65 {
					continue
				}
				rel := nd.Pos.Sub(pa)
				proj := rel.Dot(axisDir)
				if proj < 60.0 || proj > axisLen-60.0 {
					continue
				}
				lat := math.Abs(rel.X*(-axisDir.Y) + rel.Y*axisDir.X)
				if lat <= maxLat {
					anchors = append(anchors, anchorProj{id: nd.ID, proj: proj, lat: lat})
				}
			}
			sort.Slice(anchors, func(i, j int) bool { return anchors[i].proj < anchors[j].proj })
			// Keep well-spaced anchors along the corridor (at most 4 waypoints so the artery stays sweeping)
			var chain []int
			chain = append(chain, bp.a)
			lastProj := 0.0
			for _, an := range anchors {
				if an.proj-lastProj >= 150.0 && len(chain) < 5 {
					chain = append(chain, an.id)
					lastProj = an.proj
				}
			}
			chain = append(chain, bp.b)
			if len(chain) < 3 {
				// Always pick at least the single closest major anchor so the highway serves the battlefield!
				bestID := -1
				bestD := math.Inf(1)
				for _, nd := range nodes {
					if nd.IsBorder || nd.Demand < 0.55 {
						continue
					}
					d, _ := gmDistPointToSegT(nd.Pos, pa, pb)
					if d < bestD {
						bestD = d
						bestID = nd.ID
					}
				}
				if bestID >= 0 {
					chain = []int{bp.a, bestID, bp.b}
				}
			}

			useCI := highwayCI
			if p.RoadAmount < 0.22 {
				useCI = gravelCI
			}
			for k := 0; k+1 < len(chain); k++ {
				u, v := chain[k], chain[k+1]
				if builtPair[pairKey(u, v)] {
					continue
				}
				if pts, _, ok := env.route(nodes[u].Pos, nodes[v].Pos, useCI); ok {
					commitCorridor(u, v, useCI, pts)
				}
			}
		}
	}

	// --- PHASE 2: Economic Benefit-Minus-Cost Greedy Best-First Corridor Planner ---
	// Generate candidate settlement pairs (k-nearest neighbors + organic cost multiplier per pair).
	type candPair struct {
		a, b int
		dist float64
		eta  float64 // organic variation [0.82..1.22] for realistic town-to-town gravel variety
	}
	seenCand := make(map[[2]int]bool)
	var cands []candPair
	addCand := func(a, b int) {
		if a == b || (nodes[a].IsBorder && nodes[b].IsBorder) {
			return
		}
		k := pairKey(a, b)
		if seenCand[k] || builtPair[k] {
			return
		}
		seenCand[k] = true
		cands = append(cands, candPair{
			a:    a,
			b:    b,
			dist: nodes[a].Pos.Dist(nodes[b].Pos),
			eta:  rng.Range(0.82, 1.22),
		})
	}

	// Connect each non-border node to its 4 nearest neighbor nodes (plus nearest border portal if close).
	for i := 0; i < nNodes; i++ {
		if nodes[i].IsBorder {
			continue
		}
		type nb struct {
			id int
			d  float64
		}
		var nbs []nb
		for j := 0; j < nNodes; j++ {
			if i == j {
				continue
			}
			d := nodes[i].Pos.Dist(nodes[j].Pos)
			if nodes[j].IsBorder && d > math.Min(float64(gt.W), float64(gt.H))*0.30 {
				continue
			}
			nbs = append(nbs, nb{id: j, d: d})
		}
		sort.Slice(nbs, func(x, y int) bool { return nbs[x].d < nbs[y].d })
		lim := minInt(4, len(nbs))
		for k := 0; k < lim; k++ {
			addCand(i, nbs[k].id)
		}
	}

	// Per-(cand, class) A* result cache invalidated only when a newly built road passes nearby!
	type cachedRoute struct {
		valid bool
		ok    bool
		cost  float64
		pts   []vec.Vec2
	}
	nClasses := len(env.classes)
	cache := make([]cachedRoute, len(cands)*nClasses)

	// Determine the primary connected component containing Blue HQ (or first Required node).
	rootNode := 0
	for i, nd := range nodes {
		if nd.ZoneID == zl.HQ0 {
			rootNode = i
			break
		}
	}

	// Reusable O(V^3) all-pairs shortest-path table (V <= 24 -> ~0.01ms per greedy step).
	apsp := make([]float64, nNodes*nNodes)
	recomputeAPSP := func() {
		for i := 0; i < nNodes*nNodes; i++ {
			apsp[i] = 1e9
		}
		for i := 0; i < nNodes; i++ {
			apsp[i*nNodes+i] = 0
			for _, e := range netAdj[i] {
				if e.dist < apsp[i*nNodes+e.to] {
					apsp[i*nNodes+e.to] = e.dist
				}
			}
		}
		for k := 0; k < nNodes; k++ {
			rowK := k * nNodes
			for i := 0; i < nNodes; i++ {
				dik := apsp[i*nNodes+k]
				if dik >= 1e8 {
					continue
				}
				rowI := i * nNodes
				for j := 0; j < nNodes; j++ {
					if nd := dik + apsp[rowK+j]; nd < apsp[rowI+j] {
						apsp[rowI+j] = nd
					}
				}
			}
		}
	}

	roadScale := vec.Lerp(0.42, 1.65, p.RoadAmount)
	maxSteps := nNodes * 3

	for step := 0; step < maxSteps; step++ {
		recomputeAPSP()

		// Check if any Required node is still disconnected from rootNode.
		needReqConnect := false
		for i, nd := range nodes {
			if nd.Required && apsp[rootNode*nNodes+i] >= 1e8 {
				needReqConnect = true
				break
			}
		}

		bestScore := -1e18
		bestCI := -1
		bestCandIdx := -1
		var bestPts []vec.Vec2
		bestIsForced := false

		for ciIdx, cp := range cands {
			if builtPair[pairKey(cp.a, cp.b)] {
				continue
			}
			na, nb := nodes[cp.a], nodes[cp.b]
			dNet := apsp[cp.a*nNodes+cp.b]

			var connectMult float64
			reqBridge := false
			if dNet >= 1e8 {
				connectMult = 1.0
				aRoot := apsp[rootNode*nNodes+cp.a] < 1e8
				bRoot := apsp[rootNode*nNodes+cp.b] < 1e8
				if (na.Required && !aRoot && bRoot) || (nb.Required && !bRoot && aRoot) {
					reqBridge = true
					connectMult = 1.35
				} else if (na.Required && !aRoot) || (nb.Required && !bRoot) {
					reqBridge = true
					connectMult = 1.15
				}
			} else {
				if needReqConnect {
					continue
				}
				detour := dNet / math.Max(1.0, cp.dist)
				if detour < 1.55 {
					continue
				}
				connectMult = vec.Clamp((detour-1.50)/0.95, 0.0, 0.85)
				if na.IsBorder || nb.IsBorder {
					connectMult *= 0.25
				}
			}

			pairMean := 0.5*(na.Demand+nb.Demand) + 0.5*math.Sqrt(math.Max(0, na.Demand*nb.Demand))
			minDem := math.Min(na.Demand, nb.Demand)
			traffic := 0.38*pairMean + 0.62*minDem

			for k, rc := range env.classes {
				aff := rc.BenefitAffinity * vec.Lerp(0.68, 1.0, vec.Smoothstep(rc.MinDemandForClass*0.45, rc.MinDemandForClass, traffic))
				benefit := 1220.0 * traffic * aff * connectMult * roadScale
				if rc.Rank == 1 && p.RoadAmount < 0.30 {
					// Smoothly taper paved asphalt highway preference on low-RoadAmount maps so
					// high CityAmount / EconomyRichness stays cleanly decoupled from RoadAmount.
					benefit *= vec.Lerp(0.32, 1.0, vec.Clamp(p.RoadAmount/0.30, 0, 1))
				}
				// Fast lower-bound prune: skip A* when even ideal reuse cost cannot beat current bestScore!
				minCostLB := cp.dist * rc.ReuseMultiplier * rc.CostWeight * cp.eta
				if !reqBridge && (benefit-minCostLB <= 0 || benefit-minCostLB <= bestScore) {
					continue
				}
				slot := ciIdx*nClasses + k
				if !cache[slot].valid {
					pts, cost, ok := env.route(na.Pos, nb.Pos, k)
					cache[slot] = cachedRoute{valid: true, ok: ok, cost: cost, pts: pts}
				}
				cr := cache[slot]
				if !cr.ok {
					continue
				}
				netScore := benefit - cr.cost*rc.CostWeight*cp.eta

				if reqBridge {
					if !bestIsForced || netScore > bestScore {
						bestIsForced = true
						bestScore = netScore
						bestCI = k
						bestCandIdx = ciIdx
						bestPts = cr.pts
					}
				} else if !bestIsForced && netScore > 0 && netScore > bestScore {
					bestScore = netScore
					bestCI = k
					bestCandIdx = ciIdx
					bestPts = cr.pts
				}
			}
		}

		if bestCandIdx < 0 {
			if needReqConnect {
				linked := false
				for i, nd := range nodes {
					if !nd.Required || apsp[rootNode*nNodes+i] < 1e8 {
						continue
					}
					bestTarget := -1
					bestD := math.Inf(1)
					for j := range nodes {
						if apsp[rootNode*nNodes+j] < 1e8 {
							if d := nd.Pos.Dist(nodes[j].Pos); d < bestD {
								bestD = d
								bestTarget = j
							}
						}
					}
					if bestTarget >= 0 {
						bestK, bestC := -1, 1e18
						var bestP []vec.Vec2
						for k, rc := range env.classes {
							if pts, cost, ok := env.route(nd.Pos, nodes[bestTarget].Pos, k); ok {
								ec := cost * rc.CostWeight
								if ec < bestC {
									bestC = ec
									bestK = k
									bestP = pts
								}
							}
						}
						if bestK >= 0 {
							commitCorridor(i, bestTarget, bestK, bestP)
							linked = true
							break
						}
					}
				}
				if linked {
					continue
				}
			}
			break
		}

		cp := cands[bestCandIdx]
		commitCorridor(cp.a, cp.b, bestCI, bestPts)

		// Invalidate cached A* routes whose bounding box (padded 90u) overlaps the newly built road.
		if len(bestPts) >= 2 {
			minX, minY, maxX, maxY := bestPts[0].X, bestPts[0].Y, bestPts[0].X, bestPts[0].Y
			for _, pt := range bestPts[1:] {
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
			minX -= 90.0
			minY -= 90.0
			maxX += 90.0
			maxY += 90.0
			for ciIdx, oc := range cands {
				pa, pb := nodes[oc.a].Pos, nodes[oc.b].Pos
				cMinX, cMaxX := math.Min(pa.X, pb.X), math.Max(pa.X, pb.X)
				cMinY, cMaxY := math.Min(pa.Y, pb.Y), math.Max(pa.Y, pb.Y)
				if cMaxX >= minX && cMinX <= maxX && cMaxY >= minY && cMinY <= maxY {
					for k := 0; k < nClasses; k++ {
						cache[ciIdx*nClasses+k].valid = false
					}
				}
			}
		}
	}

	// --- PHASE 2B: Bridge-Only Reachability Safeguard ---
	// Deep rivers have zero artificial wading fords, so verify via 4u universal passability
	// (dry passable ground + shallow <=0.46m riffles + built roads + intact bridges) that every
	// capture zone—including wilderness sectors without factories—is reachable from HQ0. Any zone
	// cut off behind a deep river gets a minimal country gravel road + 3D bridge to the closest
	// already-reachable zone hub.
	rn.ensureAllZonesReachableAcrossDeepWater(gh, zl, gt, env, cfg)

	// --- PHASE 3: Build Crossroads & Roundabouts from ACTUAL Routed Roads per Zone Hub ---
	deg := make([]int, len(zl.Zones))
	arterialDeg := make([]int, len(zl.Zones))
	incDirs := make([][]vec.Vec2, len(zl.Zones))
	for _, rp := range rn.Roads {
		if len(rp.Points) < 2 {
			continue
		}
		if rp.FromZone >= 0 && rp.FromZone < len(zl.Zones) {
			deg[rp.FromZone]++
			if rp.Tier == 1 {
				arterialDeg[rp.FromZone]++
			}
			d := rp.Points[minInt(len(rp.Points)-1, 5)].Sub(rp.Points[0])
			if d.LenSq() > 1.0 {
				incDirs[rp.FromZone] = append(incDirs[rp.FromZone], d.Norm())
			}
		}
		if rp.ToZone >= 0 && rp.ToZone < len(zl.Zones) {
			deg[rp.ToZone]++
			if rp.Tier == 1 {
				arterialDeg[rp.ToZone]++
			}
			d := rp.Points[maxInt(0, len(rp.Points)-6)].Sub(rp.Points[len(rp.Points)-1])
			if d.LenSq() > 1.0 {
				incDirs[rp.ToZone] = append(incDirs[rp.ToZone], d.Norm())
			}
		}
	}

	maxRoundabouts := clampInt(len(zl.Zones)/5, 1, 3)
	if p.RoadAmount < 0.25 {
		maxRoundabouts = 0
	}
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
		// Compute dominant 4-fold orthogonal axis from actual incident road directions.
		var sx, sy float64
		for _, d := range incDirs[zi] {
			a := math.Atan2(d.Y, d.X)
			sx += math.Cos(4.0 * a)
			sy += math.Sin(4.0 * a)
		}
		axisAngle := 0.0
		if sx*sx+sy*sy > 1e-6 {
			axisAngle = 0.25 * math.Atan2(sy, sx)
			if math.Abs(axisAngle) < 12.0*math.Pi/180.0 {
				axisAngle = 0
			}
		}

		if len(rn.Roundabouts) < maxRoundabouts && z.HomePlayer < 0 &&
			(arterialDeg[zi] >= 3 || (arterialDeg[zi] >= 2 && deg[zi] >= 3)) &&
			gmHubClearForRoundabout(gt, z.HubPos, 30.0, cfg.MaxSlope) &&
			rng.Float64() < vec.Lerp(0.35, 0.70, p.RoadAmount) {
			rn.Roundabouts = append(rn.Roundabouts, gmRoundabout{
				Center: z.HubPos,
				ZoneID: zi,
				InnerR: 7.5,
				OuterR: 23.0,
			})
			continue
		}
		rn.Crossroads = append(rn.Crossroads, gmCrossroad{
			Center:    z.HubPos,
			ZoneID:    zi,
			AxisAngle: axisAngle,
			NumLegs:   deg[zi],
		})
	}
}

// ensureAllZonesReachableAcrossDeepWater verifies that every zone hub in zl is universally
// reachable from HQ0 using dry passable terrain, naturally shallow riffles (<=0.46m), built
// roads, and intact bridges. Any zone cut off by a deep bridge-only river is connected via the
// lightest registered road class (gravel track + 3D country bridge) to the nearest reachable hub.
func (rn *gmRoadNetwork) ensureAllZonesReachableAcrossDeepWater(gh *geomorphHydro, zl *gmZoneLayout, gt *gmTerrain, env *gmRoadAStarEnv, cfg RefineConfig) {
	if zl == nil || len(zl.Zones) < 2 || zl.HQ0 < 0 || zl.HQ0 >= len(zl.Zones) {
		return
	}
	cw, ch := env.cw, env.ch
	total := cw * ch
	gravelCI := len(env.classes) - 1
	rc := env.classes[gravelCI]
	maxSl := math.Max(0.35, cfg.MaxSlope)

	// Precompute base terrain passability (without dynamic roads/bridges which update per link).
	basePass := make([]bool, total)
	for cy := 0; cy < ch; cy++ {
		wy := float64(cy)*gmCellSize + 2.0
		sy := clampInt(int(wy)/2, 0, gt.SH-1)
		for cx := 0; cx < cw; cx++ {
			wx := float64(cx)*gmCellSize + 2.0
			sx := clampInt(int(wx)/2, 0, gt.SW-1)
			idx4 := cy*cw + cx
			wk := env.waterKind[idx4]
			if wk == gmWaterDeep || wk == gmWaterForbidden {
				continue
			}
			if wk == gmWaterShallow {
				if gt.WaterLevel-gt.sampleHeight1u(wx, wy) > 0.46 {
					continue
				}
			} else {
				surf := gt.Surfaces[sy*gt.SW+sx]
				if surf == SurfSwamp || surf == SurfMarsh {
					continue
				}
			}
			if gmCellMaxSlope1u(gt.Heights, gt.W, gt.H, int(wx), int(wy), 3) > maxSl {
				continue
			}
			basePass[idx4] = true
		}
	}

	cellPass := func(idx4 int) bool {
		if env.bridgeReuse[idx4] {
			return true
		}
		if env.routedRank[idx4] > 0 && env.waterKind[idx4] != gmWaterDeep && env.waterKind[idx4] != gmWaterForbidden {
			return true
		}
		return basePass[idx4]
	}

	vis := make([]bool, total)
	queue := make([]int, 0, 4096)
	runBFS := func() {
		for i := range vis {
			vis[i] = false
		}
		queue = queue[:0]
		hq := zl.Zones[zl.HQ0].HubPos
		scx := clampInt(int(hq.X/gmCellSize), 0, cw-1)
		scy := clampInt(int(hq.Y/gmCellSize), 0, ch-1)
		for dy := -2; dy <= 2; dy++ {
			ny := scy + dy
			if ny < 0 || ny >= ch {
				continue
			}
			for dx := -2; dx <= 2; dx++ {
				nx := scx + dx
				if nx < 0 || nx >= cw {
					continue
				}
				idx := ny*cw + nx
				if !vis[idx] && cellPass(idx) {
					vis[idx] = true
					queue = append(queue, idx)
				}
			}
		}
		// Fallback seed if HQ hub cell itself was slightly sloped before grading.
		if len(queue) == 0 {
			idx := scy*cw + scx
			vis[idx] = true
			queue = append(queue, idx)
		}
		dirs := [8][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}, {1, 1}, {-1, 1}, {1, -1}, {-1, -1}}
		for head := 0; head < len(queue); head++ {
			cur := queue[head]
			cx, cy := cur%cw, cur/cw
			for _, d := range dirs {
				nx, ny := cx+d[0], cy+d[1]
				if nx < 0 || nx >= cw || ny < 0 || ny >= ch {
					continue
				}
				nIdx := ny*cw + nx
				if vis[nIdx] || !cellPass(nIdx) {
					continue
				}
				vis[nIdx] = true
				queue = append(queue, nIdx)
			}
		}
	}

	zoneReached := func(zi int) bool {
		pos := zl.Zones[zi].HubPos
		cx := clampInt(int(pos.X/gmCellSize), 0, cw-1)
		cy := clampInt(int(pos.Y/gmCellSize), 0, ch-1)
		for dy := -2; dy <= 2; dy++ {
			ny := cy + dy
			if ny < 0 || ny >= ch {
				continue
			}
			for dx := -2; dx <= 2; dx++ {
				nx := cx + dx
				if nx < 0 || nx >= cw {
					continue
				}
				if vis[ny*cw+nx] {
					return true
				}
			}
		}
		return false
	}

	attempted := make([]bool, len(zl.Zones))
	for iter := 0; iter < len(zl.Zones); iter++ {
		runBFS()
		// Find the closest disconnected zone to any currently reachable zone hub.
		bestIso := -1
		bestTarget := -1
		bestDist := math.Inf(1)
		for zi := range zl.Zones {
			if attempted[zi] || zoneReached(zi) {
				continue
			}
			for zj := range zl.Zones {
				if !zoneReached(zj) {
					continue
				}
				if d := zl.Zones[zi].HubPos.Dist(zl.Zones[zj].HubPos); d < bestDist {
					bestDist = d
					bestIso = zi
					bestTarget = zj
				}
			}
		}
		if bestIso < 0 || bestTarget < 0 {
			break
		}
		attempted[bestIso] = true

		pts, _, ok := env.route(zl.Zones[bestIso].HubPos, zl.Zones[bestTarget].HubPos, gravelCI)
		if !ok || len(pts) < 2 {
			break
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
			FromZone: bestIso,
			ToZone:   bestTarget,
			IsSpur:   true,
		})
	}
}
