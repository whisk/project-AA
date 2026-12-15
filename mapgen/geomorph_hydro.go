package mapgen

import (
	"container/heap"
	"math"
	"sort"

	"github.com/whisk/project-aa/vec"
)

const gmCellSize = 4.0

// gmRiver represents an Order 2+ trunk river or major tributary extracted from the FastScape receiver forest.
type gmRiver struct {
	BranchID       int
	ParentBranch   int // -1 for main trunk exiting the map
	Points         []vec.Vec2
	HalfWidths     []float64
	Depths         []float64
	Curvatures     []float64
	IsDistributary bool
}

// gmBrook represents an Order 1 fordable perennial creek/brook with an upland springhead.
type gmBrook struct {
	BranchID     int
	Points       []vec.Vec2
	HalfWidth    float64
	Depth        float64
	SpringPos    vec.Vec2
	SpringUphill vec.Vec2
	HasSpring    bool
	IsOutlet     bool
}

// gmLake represents a topographic contour basin lake extracted from Priority-Flood depressions.
type gmLake struct {
	ID         int
	Center     vec.Vec2
	Radius     float64
	Depth      float64
	SpillElev  float64
	ShoreType  string // "sandy", "grassy", "swampy", "rocky"
	HasOutlet  bool
	SpillCell  int32
	CellMask   []int32 // 4u cell indices belonging to this contour lake basin
}

// gmIsland represents either a large playable bifurcated river-trunk island (ford/bridge accessible)
// or a smaller scenic vegetated mid-river eyot / estuary delta shoal.
type gmIsland struct {
	Center    vec.Vec2
	Dir       vec.Vec2
	HalfLen   float64
	HalfWidth float64
	Playable  bool
	IsDelta   bool
	BranchID  int
}

// gmOxbow represents a detached ~140-degree C-shaped cutoff oxbow backwater beside a meandering floodplain river.
type gmOxbow struct {
	Center   vec.Vec2
	Dir      vec.Vec2 // unit direction from river bend toward oxbow bulge
	ArcR     float64
	TubeHalf float64
	Depth    float64
}

// gmFord represents a graded shallow gravel wading ford across a river or onto a playable island.
type gmFord struct {
	Pos       vec.Vec2
	Tangent   vec.Vec2 // downstream river tangent
	Normal    vec.Vec2 // crossing direction bank-to-bank
	HalfWidth float64  // half-span across river channel
	LaneHalfW float64  // half-width of the gravel crossing lane
	Depth     float64  // 0.44u universal wading ford
	BranchID  int
	ForIsland bool
}

// gmConfluence records a smooth downstream-widening tributary junction.
type gmConfluence struct {
	Pos       vec.Vec2
	DownDir   vec.Vec2
	TribDir   vec.Vec2
	MainHalfW float64
	TribHalfW float64
	MainDepth float64
	IsBrook   bool
}

// geomorphHydro holds the complete converged 4u tectonic, FastScape, and extracted hydrology state.
type geomorphHydro struct {
	CW, CH     int
	W, H       int
	WaterLevel float64
	BaseH      float64
	WaterStyle string
	TiltDir    vec.Vec2

	Elev        []float64 // CW * CH converged & MountainHeight-normalized 4u elevations
	Sediment    []float64 // CW * CH alluvial/colluvial sediment thickness [0..1+]
	Uplift      []float64 // CW * CH tectonic uplift mask [0..1]
	FlowArea    []float64 // CW * CH accumulated drainage catchment area
	Recv        []int32   // CW * CH D8 downhill receiver (-1 = border outlet)
	GullyMask   []float32 // CW * CH Order-0 dry highland gullies [0..1]
	EstuaryMask []float32 // CW * CH coastal embayment depression [0..1]
	LakeOwner   []int16   // CW * CH lake ID (0 = none, 1..N = lake ID)
	ChannelMask []int16   // CW * CH branchID (>0 = trunk/tributary river, <0 = brook, 0 = dry)

	Rivers      []gmRiver
	Brooks      []gmBrook
	Lakes       []gmLake
	Islands     []gmIsland
	Oxbows      []gmOxbow
	Fords       []gmFord
	Confluences []gmConfluence
}

// Priority-Flood min-heap node
type pfNode struct {
	idx  int32
	elev float64
}

type pfHeap []pfNode

func (h pfHeap) Len() int            { return len(h) }
func (h pfHeap) Less(i, j int) bool  { return h[i].elev < h[j].elev }
func (h pfHeap) Swap(i, j int)       { h[i], h[j] = h[j], h[i] }
func (h *pfHeap) Push(x any)         { *h = append(*h, x.(pfNode)) }
func (h *pfHeap) Pop() any           { old := *h; n := len(old); v := old[n-1]; *h = old[:n-1]; return v }

var d8DX = [8]int{1, 1, 0, -1, -1, -1, 0, 1}
var d8DY = [8]int{0, 1, 1, 1, 0, -1, -1, -1}
var d8Len = [8]float64{
	gmCellSize, gmCellSize * math.Sqrt2,
	gmCellSize, gmCellSize * math.Sqrt2,
	gmCellSize, gmCellSize * math.Sqrt2,
	gmCellSize, gmCellSize * math.Sqrt2,
}

type gmProtoLake struct {
	cx, cy float64
	rx, ry float64
	angle  float64
	depth  float64
}

// buildGeomorphHydro runs Stages 1–3 of the standalone "geomorph" generator on a 4u grid:
//  1. Tectonic uplift belts, cuesta scarps, caprock strata, and optional estuary embayment
//  2. Priority-Flood depression routing + O(N) implicit FastScape stream-power incision + hillslope sediment fill
//     + post-erosion MountainHeight relief normalization
//  3. Emergent 3-order dendritic stream tree (W ~ A^0.44), contour basin lakes, floodplain meandering,
//     eyots, occasional large playable river-trunk islands, detached oxbows, and braided estuary deltas.
func buildGeomorphHydro(p GenerateParams, cfg RefineConfig, rng *splitMixRNG) *geomorphHydro {
	W, H := p.Width, p.Height
	cw := maxInt(32, W/4)
	ch := maxInt(32, H/4)
	n := cw * ch
	wl := cfg.WaterLevel
	if wl <= 0 {
		wl = 2.0
	}
	baseH := wl + 2.0

	// Resolve concrete WaterStyle ("none", "rivers", "lakes", "mixed", "estuary")
	style := p.WaterStyle
	if p.WaterAmount <= 0.03 {
		style = "none"
	} else if style == "" || style == "auto" {
		r := rng.Float64()
		switch {
		case r < 0.42:
			style = "rivers"
		case r < 0.64:
			style = "lakes"
		case r < 0.86:
			style = "mixed"
		default:
			style = "estuary"
		}
	}

	// Pick coherent regional downhill drainage axis (preferring shorter span on rectangular maps)
	primaryVert := rng.Chance(0.5)
	if float64(W) > float64(H)*1.12 {
		primaryVert = rng.Chance(0.72)
	} else if float64(H) > float64(W)*1.12 {
		primaryVert = rng.Chance(0.28)
	}
	flowSign := 1.0
	if rng.Chance(0.5) {
		flowSign = -1.0
	}
	var tiltDir vec.Vec2
	if primaryVert {
		tiltDir = vec.V2(rng.Range(-0.24, 0.24), flowSign).Norm()
	} else {
		tiltDir = vec.V2(flowSign, rng.Range(-0.24, 0.24)).Norm()
	}
	tiltPerp := vec.V2(-tiltDir.Y, tiltDir.X)

	gh := &geomorphHydro{
		CW:          cw,
		CH:          ch,
		W:           W,
		H:           H,
		WaterLevel:  wl,
		BaseH:       baseH,
		WaterStyle:  style,
		TiltDir:     tiltDir,
		Elev:        make([]float64, n),
		Sediment:    make([]float64, n),
		Uplift:      make([]float64, n),
		FlowArea:    make([]float64, n),
		Recv:        make([]int32, n),
		GullyMask:   make([]float32, n),
		EstuaryMask: make([]float32, n),
		LakeOwner:   make([]int16, n),
		ChannelMask: make([]int16, n),
	}

	// --- STAGE 1: Tectonic Macro-Structure, Cuesta Uplift & Caprock Resistance ---
	seedWarpX := int64(rng.Uint64() & 0x7fffffff)
	seedWarpY := int64(rng.Uint64() & 0x7fffffff)
	seedPlate := int64(rng.Uint64() & 0x7fffffff)
	seedRidge := int64(rng.Uint64() & 0x7fffffff)
	seedStrata := int64(rng.Uint64() & 0x7fffffff)
	seedEst := int64(rng.Uint64() & 0x7fffffff)

	mapDiag := math.Hypot(float64(W), float64(H))
	featWave := vec.Lerp(165.0, 390.0, p.FeatureScale)
	warpAmp := featWave * 0.34

	rawTect := make([]float64, n)
	cuestaDir := tiltPerp.Rotate(rng.Range(-0.45, 0.45)).Norm()
	cuestaFreq := 1.0 / (featWave * 0.85)
	cxMid, cyMid := float64(W)*0.5, float64(H)*0.5

	// Optional estuary coastal embayment geometry along lowland outlet edge (+TiltDir side)
	estCenterFrac := rng.Range(-0.18, 0.18) // lateral offset along outlet edge
	estBayWidth := vec.Lerp(0.18, 0.32, p.WaterAmount) * math.Min(float64(W), float64(H))
	estBayDepth := vec.Lerp(0.16, 0.26, p.WaterAmount) * math.Min(float64(W), float64(H))

	baseGrad := make([]float64, n)
	for gy := 0; gy < ch; gy++ {
		wy := (float64(gy) + 0.5) * gmCellSize
		row := gy * cw
		for gx := 0; gx < cw; gx++ {
			wx := (float64(gx) + 0.5) * gmCellSize
			idx := row + gx

			// Downhill coordinate s in [-0.5, +0.5]: -0.5 upland, +0.5 lowland outlet
			dx, dy := wx-cxMid, wy-cyMid
			downProj := (dx*tiltDir.X + dy*tiltDir.Y) / (mapDiag * 0.68)
			acrossProj := (dx*tiltPerp.X + dy*tiltPerp.Y) / (mapDiag * 0.68)

			// Gentle bowl-like watershed base plane tilted toward the outlet edge
			bg := baseH + (0.5-downProj)*2.4 + math.Abs(acrossProj)*0.65
			baseGrad[idx] = bg

			// Estuary coastal bay depression along +TiltDir border
			estMask := 0.0
			if style == "estuary" {
				// Distance inward from the lowland border along TiltDir
				edgeDist := edgeDistAlongDir(wx, wy, float64(W), float64(H), tiltDir)
				latOff := (dx*tiltPerp.X + dy*tiltPerp.Y) - estCenterFrac*math.Min(float64(W), float64(H))
				wobble := FBM2D(wx*0.0085, wy*0.0085, seedEst, 3) * estBayWidth * 0.28
				// Funnel widens toward sea edge
				tSea := vec.Clamp(1.0-edgeDist/math.Max(60.0, estBayDepth), 0, 1)
				localBayW := estBayWidth * (0.42 + 0.85*tSea*tSea)
				latN := math.Abs(latOff+wobble) / math.Max(30.0, localBayW)
				if tSea > 0 && latN < 1.35 {
					estMask = vec.Smoothstep(0.0, 0.72, tSea) * (1.0 - vec.Smoothstep(0.55, 1.30, latN))
				}
				gh.EstuaryMask[idx] = float32(estMask)
			}

			// Domain-warped tectonic belt + asymmetric cuesta fault-scarp wave
			qx := wx + FBM2D(wx/featWave, wy/featWave, seedWarpX, 3)*warpAmp
			qy := wy + FBM2D(wx/featWave+17.3, wy/featWave-11.9, seedWarpY, 3)*warpAmp
			plate := 0.5 + 0.5*FBM2D(qx/featWave, qy/featWave, seedPlate, 3)
			ridge := 1.0 - math.Abs(FBM2D(qx/(featWave*0.62), qy/(featWave*0.62), seedRidge, 3))
			// Asymmetric sawtooth-like cuesta waveform (steeper scarp on one flank, gentler dip-slope plateau on other)
			phase := (qx*cuestaDir.X + qy*cuestaDir.Y) * cuestaFreq * 2.0 * math.Pi
			cuesta := 0.5 + 0.36*math.Sin(phase) + 0.14*math.Sin(2.0*phase+0.65)
			tect := 0.44*plate + 0.36*ridge + 0.20*cuesta

			// Keep a navigable valley corridor along the central river/estuary axis and suppress mountains inside estuary bay
			if estMask > 0.05 {
				tect *= (1.0 - estMask*0.92)
			}
			// Gently taper right at the outer 4-cell map edge so borders stay clean
			edgeMargin := math.Min(math.Min(wx, float64(W)-wx), math.Min(wy, float64(H)-wy))
			tect *= vec.Lerp(0.65, 1.0, vec.Smoothstep(0, 48.0, edgeMargin))
			rawTect[idx] = tect
		}
	}

	// Exact horizontal quantile thresholding for MountainAmount:
	// 0.0 -> 0% mountain footprint, 0.5 -> ~30% highland belts, 1.0 -> ~70% highland ranges.
	targetFrac := 0.0
	if p.MountainAmount > 0.01 {
		targetFrac = vec.Clamp(0.06+0.64*math.Pow(p.MountainAmount, 1.08), 0.04, 0.72)
	}
	thresh := 1.01
	if targetFrac > 0 {
		sorted := make([]float64, n)
		copy(sorted, rawTect)
		sort.Float64s(sorted)
		qIdx := clampInt(int(float64(n-1)*(1.0-targetFrac)), 0, n-1)
		thresh = sorted[qIdx]
	}

	// Compute Uplift[i] in [0..1], initial Elev[i], and spatially varying erodibility Kf[i] (caprock strata!)
	kf := make([]float64, n)
	baseKf := vec.Lerp(0.0022, 0.0085, p.Erosion)
	rawPeakAmp := vec.Lerp(4.0, 32.0, math.Pow(p.MountainHeight, 0.92))
	if p.MountainAmount <= 0.01 {
		rawPeakAmp = 1.6
	}
	for i := 0; i < n; i++ {
		gx, gy := i%cw, i/cw
		wx, wy := (float64(gx)+0.5)*gmCellSize, (float64(gy)+0.5)*gmCellSize
		u := 0.0
		if rawTect[i] > thresh {
			u = vec.Clamp((rawTect[i]-thresh)/math.Max(0.08, 1.0-thresh), 0, 1)
			// At low Erosion, flatten plateau tops into tabular cuesta mesas; at high Erosion, sharpen ridges.
			mesaPow := vec.Lerp(0.55, 1.25, p.Erosion)
			u = math.Pow(u, mesaPow)
		}
		gh.Uplift[i] = u
		gh.Elev[i] = baseGrad[i] + u*rawPeakAmp*0.55
		if gh.EstuaryMask[i] > 0.05 {
			gh.Elev[i] = vec.Lerp(gh.Elev[i], wl-2.3, float64(gh.EstuaryMask[i]))
		}
		// Caprock strata: low Erosion gives hard resistant mesa tops so FastScape carves around plateaus
		strata := 0.78 + 0.44*(0.5+0.5*FBM2D(wx*0.007, wy*0.007, seedStrata, 2))
		k := baseKf * strata
		if p.Erosion < 0.42 && u > 0.35 {
			capStrength := (0.42 - p.Erosion) / 0.42
			k *= vec.Lerp(1.0, 0.32, capStrength*vec.Smoothstep(0.35, 0.72, u))
		}
		kf[i] = k
	}

	// --- STAGE 2: Boundary Inflow Seeding, Proto-Lake Depressions & Coupled O(N) FastScape ---
	// 2A. Choose 1-2 upland river inlet cells along the -TiltDir border for rivers / mixed / estuary
	type riverInlet struct {
		idx int32
		qin float64
	}
	var inlets []riverInlet
	wantMainRiver := (style == "rivers" || style == "mixed" || style == "estuary") && p.WaterAmount > 0.04
	if wantMainRiver {
		numInlets := 1
		if (style == "rivers" || style == "estuary") && p.WaterAmount >= 0.42 && (W >= 1024 || H >= 1024) {
			numInlets = 2
		}
		// Find lowest-uplift valley entry cells on the upland border (-TiltDir side)
		type cand struct {
			idx   int32
			pos   vec.Vec2
			score float64
		}
		var borderCands []cand
		for gy := 2; gy < ch-2; gy++ {
			for gx := 2; gx < cw-2; gx++ {
				if gx > 2 && gx < cw-3 && gy > 2 && gy < ch-3 {
					continue
				}
				wx, wy := (float64(gx)+0.5)*gmCellSize, (float64(gy)+0.5)*gmCellSize
				downProj := ((wx-cxMid)*tiltDir.X + (wy-cyMid)*tiltDir.Y) / (mapDiag * 0.5)
				if downProj > -0.32 {
					continue
				}
				idx := gy*cw + gx
				latPen := math.Abs(((wx-cxMid)*tiltPerp.X+(wy-cyMid)*tiltPerp.Y)/(mapDiag*0.5)) * 1.4
				sc := gh.Uplift[idx]*2.8 + latPen + rng.Range(0, 0.25)
				borderCands = append(borderCands, cand{idx: int32(idx), pos: vec.V2(wx, wy), score: sc})
			}
		}
		sort.Slice(borderCands, func(i, j int) bool { return borderCands[i].score < borderCands[j].score })
		minSep := math.Min(float64(W), float64(H)) * 0.28
		baseQin := float64(W*H) * vec.Lerp(0.18, 0.65, p.WaterAmount)
		for _, c := range borderCands {
			if len(inlets) >= numInlets {
				break
			}
			far := true
			for _, in := range inlets {
				ix, iy := int(in.idx)%cw, int(in.idx)/cw
				if c.pos.Dist(vec.V2(float64(ix)*gmCellSize, float64(iy)*gmCellSize)) < minSep {
					far = false
					break
				}
			}
			if !far {
				continue
			}
			q := baseQin
			if len(inlets) == 1 {
				q *= 0.45 // secondary tributary inlet
			}
			inlets = append(inlets, riverInlet{idx: c.idx, qin: q})
		}
	}

	// 2B. Pick organic proto-lake depressions in low-uplift valleys for "lakes" and "mixed" (and small pond in "rivers")
	var protoLakes []gmProtoLake
	if p.WaterAmount > 0.05 && style != "none" {
		wantLakes := 0
		areaScale := math.Sqrt(float64(W*H) / (1024.0 * 1024.0))
		switch style {
		case "lakes":
			wantLakes = clampInt(int(math.Round((2.2+3.4*p.WaterAmount)*areaScale)), 2, 7)
		case "mixed":
			wantLakes = clampInt(int(math.Round((1.2+2.4*p.WaterAmount)*areaScale)), 1, 5)
		case "rivers":
			if p.WaterAmount >= 0.45 && rng.Chance(0.65) {
				wantLakes = 1 // occasional secluded forest/mountain pond off the river
			}
		case "estuary":
			if p.WaterAmount >= 0.50 && rng.Chance(0.50) {
				wantLakes = 1
			}
		}
		margin := math.Max(90.0, math.Min(float64(W), float64(H))*0.13)
		for attempt := 0; attempt < wantLakes*32 && len(protoLakes) < wantLakes; attempt++ {
			px := rng.Range(margin, float64(W)-margin)
			py := rng.Range(margin, float64(H)-margin)
			gx := clampInt(int(px/gmCellSize), 2, cw-3)
			gy := clampInt(int(py/gmCellSize), 2, ch-3)
			idx := gy*cw + gx
			if gh.EstuaryMask[idx] > 0.05 || gh.Uplift[idx] > 0.35 {
				continue
			}
			baseR := vec.Lerp(26.0, 56.0, p.WaterAmount) * vec.Lerp(0.75, 1.25, p.FeatureScale) * rng.Range(0.72, 1.24)
			if style == "rivers" || style == "estuary" {
				baseR *= 0.72
			}
			ok := true
			for _, pl := range protoLakes {
				if math.Hypot(px-pl.cx, py-pl.cy) < (baseR+pl.rx)*2.15+65.0 {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
			protoLakes = append(protoLakes, gmProtoLake{
				cx:    px,
				cy:    py,
				rx:    baseR,
				ry:    baseR * rng.Range(0.62, 0.92),
				angle: rng.Range(0, math.Pi),
				depth: vec.Lerp(2.1, 3.3, p.WaterAmount),
			})
		}
	}

	// 2C. Run T = 8..14 coupled Priority-Flood + implicit FastScape stream-power + hillslope diffusion steps
	steps := 8 + int(math.Round(p.Erosion*6.0))
	dt := 1.0
	diffRate := vec.Lerp(0.08, 0.22, p.Erosion)
	order := make([]int32, 0, n)
	visited := make([]bool, n)
	tmpElev := make([]float64, n)
	pq := make(pfHeap, 0, cw*4)
	precipSeed := int64(rng.Uint64() & 0x7fffffff)
	precip := make([]float64, n)
	for i := 0; i < n; i++ {
		gx, gy := i%cw, i/cw
		precip[i] = 16.0 * (0.75 + 0.50*(0.5+0.5*FBM2D(float64(gx)*0.025, float64(gy)*0.025, precipSeed, 2)))
	}

	runPriorityFlood := func() {
		order = order[:0]
		clear(visited)
		pq = pq[:0]
		for i := range gh.Recv {
			gh.Recv[i] = -1
		}
		// Seed map border cells (plus estuary deep water edge) as base-level outlets
		for gy := 0; gy < ch; gy++ {
			for gx := 0; gx < cw; gx++ {
				isBorder := gx == 0 || gx == cw-1 || gy == 0 || gy == ch-1
				idx := gy*cw + gx
				isBay := gh.EstuaryMask[idx] > 0.75
				if !isBorder && !isBay {
					continue
				}
				visited[idx] = true
				heap.Push(&pq, pfNode{idx: int32(idx), elev: gh.Elev[idx]})
			}
		}
		for pq.Len() > 0 {
			cur := heap.Pop(&pq).(pfNode)
			order = append(order, cur.idx)
			cx, cy := int(cur.idx)%cw, int(cur.idx)/cw
			for d := 0; d < 8; d++ {
				nx, ny := cx+d8DX[d], cy+d8DY[d]
				if nx < 0 || nx >= cw || ny < 0 || ny >= ch {
					continue
				}
				nIdx := ny*cw + nx
				if visited[nIdx] {
					continue
				}
				visited[nIdx] = true
				gh.Recv[nIdx] = cur.idx
				ne := gh.Elev[nIdx]
				if ne < cur.elev+1e-4 {
					ne = cur.elev + 1e-4
				}
				heap.Push(&pq, pfNode{idx: int32(nIdx), elev: ne})
			}
		}
	}

	carvedProtoLakes := false
	for step := 0; step < steps; step++ {
		// Excavate proto-lake basins right before the final 4 erosion passes so inflow gullies & spillways erode naturally!
		if !carvedProtoLakes && len(protoLakes) > 0 && step == maxInt(0, steps-4) {
			carvedProtoLakes = true
			for li, pl := range protoLakes {
				cA, sA := math.Cos(pl.angle), math.Sin(pl.angle)
				maxR := math.Max(pl.rx, pl.ry) * 1.65
				x0 := clampInt(int((pl.cx-maxR)/gmCellSize), 2, cw-3)
				x1 := clampInt(int((pl.cx+maxR)/gmCellSize), 2, cw-3)
				y0 := clampInt(int((pl.cy-maxR)/gmCellSize), 2, ch-3)
				y1 := clampInt(int((pl.cy+maxR)/gmCellSize), 2, ch-3)
				for gy := y0; gy <= y1; gy++ {
					wy := (float64(gy) + 0.5) * gmCellSize
					for gx := x0; gx <= x1; gx++ {
						wx := (float64(gx) + 0.5) * gmCellSize
						dx, dy := wx-pl.cx, wy-pl.cy
						lx := dx*cA + dy*sA
						ly := -dx*sA + dy*cA
						wob := 1.0 + 0.24*FBM2D(wx*0.025, wy*0.025, seedEst+int64(li)*97, 2)
						nd := math.Hypot(lx/(pl.rx*wob), ly/(pl.ry*wob))
						if nd < 1.45 {
							s := 1.0 - vec.Smoothstep(0.25, 1.45, nd)
							idx := gy*cw + gx
							target := wl - pl.depth*s + (1.0-s)*1.2
							if target < gh.Elev[idx] {
								gh.Elev[idx] = vec.Lerp(gh.Elev[idx], target, s*0.88)
							}
						}
					}
				}
			}
		}

		// Pin lowland border outlets to base level
		for gy := 0; gy < ch; gy++ {
			for gx := 0; gx < cw; gx++ {
				if gx > 0 && gx < cw-1 && gy > 0 && gy < ch-1 {
					continue
				}
				idx := gy*cw + gx
				if gh.EstuaryMask[idx] > 0.35 {
					gh.Elev[idx] = wl - 2.3*float64(gh.EstuaryMask[idx])
				} else if gh.Uplift[idx] < 0.05 && gh.Elev[idx] > wl+0.45 {
					wx, wy := (float64(gx)+0.5)*gmCellSize, (float64(gy)+0.5)*gmCellSize
					downProj := ((wx-cxMid)*tiltDir.X + (wy-cyMid)*tiltDir.Y) / (mapDiag * 0.5)
					if downProj > 0.22 {
						gh.Elev[idx] = wl + 0.38
					}
				}
			}
		}

		// 1. Priority-Flood receiver forest & topological order
		runPriorityFlood()

		// 2. Drainage area accumulation (upstream -> downstream)
		copy(gh.FlowArea, precip)
		for _, in := range inlets {
			gh.FlowArea[in.idx] += in.qin
		}
		for k := len(order) - 1; k >= 0; k-- {
			i := order[k]
			r := gh.Recv[i]
			if r >= 0 {
				gh.FlowArea[r] += gh.FlowArea[i]
			}
		}

		// 3. Unconditionally stable O(N) implicit FastScape stream-power incision (downstream -> upstream)
		upliftStep := rawPeakAmp * 0.085 / float64(steps)
		for k := 0; k < len(order); k++ {
			i := order[k]
			r := gh.Recv[i]
			if r < 0 || gh.EstuaryMask[i] > 0.45 {
				continue
			}
			cx, cy := int(i)%cw, int(i)/cw
			rx, ry := int(r)%cw, int(r)/cw
			dist := gmCellSize
			if cx != rx && cy != ry {
				dist = gmCellSize * math.Sqrt2
			}
			c := kf[i] * dt * math.Pow(gh.FlowArea[i], 0.45) / dist
			oldH := gh.Elev[i]
			newH := (oldH + gh.Uplift[i]*upliftStep + c*gh.Elev[r]) / (1.0 + c)
			// Base-level anchor: never incise terrestrial valleys wildly below WaterLevel + 0.15 outside lakes/estuary
			minFloor := wl + 0.12
			if carvedProtoLakes && oldH < wl+0.12 {
				minFloor = oldH
			}
			if newH < minFloor {
				newH = minFloor
			}
			eroded := math.Max(0, oldH-newH)
			gh.Elev[i] = newH
			// Deposit fraction of eroded hillslope colluvium into lower-slope valley floors
			if eroded > 0 && gh.Recv[r] >= 0 && gh.Uplift[r] < 0.25 {
				gh.Sediment[r] = math.Min(1.5, gh.Sediment[r]+eroded*0.18)
			}
		}

		// 4. Nonlinear hillslope diffusion & alluvial valley-floor widening
		copy(tmpElev, gh.Elev)
		for gy := 1; gy < ch-1; gy++ {
			row := gy * cw
			for gx := 1; gx < cw-1; gx++ {
				idx := row + gx
				if gh.EstuaryMask[idx] > 0.35 {
					continue
				}
				h0 := gh.Elev[idx]
				avg := 0.25 * (gh.Elev[idx-1] + gh.Elev[idx+1] + gh.Elev[idx-cw] + gh.Elev[idx+cw])
				lap := avg - h0
				// Stronger smoothing in sediment-filled valleys -> broad flat tank-friendly floodplains!
				locDiff := diffRate * (1.0 + 0.85*math.Min(1.0, gh.Sediment[idx]))
				if gh.Uplift[idx] > 0.4 && p.Erosion < 0.4 {
					locDiff *= 0.45 // keep mesa/cuesta scarps crisp
				}
				nh := h0 + lap*locDiff
				if lap > 0.04 {
					gh.Sediment[idx] = math.Min(1.5, gh.Sediment[idx]+lap*0.22)
				}
				tmpElev[idx] = nh
			}
		}
		copy(gh.Elev, tmpElev)
	}

	// Final Priority-Flood & drainage accumulation on converged topography
	runPriorityFlood()
	copy(gh.FlowArea, precip)
	for _, in := range inlets {
		gh.FlowArea[in.idx] += in.qin
	}
	for k := len(order) - 1; k >= 0; k-- {
		i := order[k]
		r := gh.Recv[i]
		if r >= 0 {
			gh.FlowArea[r] += gh.FlowArea[i]
		}
	}

	// 2D. Post-Erosion Relief Normalization (guarantees MountainHeight orthogonality at ANY Erosion!)
	targetPeakH := mountainHeightTargetRelief(p.MountainHeight)
	if p.MountainAmount <= 0.01 {
		targetPeakH = math.Min(targetPeakH, 2.2)
	}
	var upDeltas []float64
	for i := 0; i < n; i++ {
		if gh.Uplift[i] > 0.12 && gh.Elev[i] > baseGrad[i]+0.1 {
			upDeltas = append(upDeltas, gh.Elev[i]-baseGrad[i])
		}
	}
	if len(upDeltas) >= 16 {
		sort.Float64s(upDeltas)
		p98 := upDeltas[clampInt(int(float64(len(upDeltas)-1)*0.98), 0, len(upDeltas)-1)]
		if p98 > 0.25 {
			scale := targetPeakH / p98
			scale = vec.Clamp(scale, 0.12, 4.8)
			for i := 0; i < n; i++ {
				if gh.EstuaryMask[i] > 0.25 || gh.Elev[i] <= baseGrad[i] {
					continue
				}
				dh := gh.Elev[i] - baseGrad[i]
				gh.Elev[i] = baseGrad[i] + dh*scale
			}
		}
	}

	// --- STAGE 3: Emergent Watershed Hydrology Extraction ---
	gh.extractLakes(p, protoLakes, rng)
	gh.extractStreamsAndGullies(p, rng)
	gh.extractFloodplainFeatures(p, rng)

	return gh
}

// mountainHeightTargetRelief maps MountainHeight [0..1] to target 98th-percentile upland relief (world units).
// Calibrated so < 0.35 stays gentle drivable hills, ~0.50 yields foothills + selective rocky spines,
// and >= 0.55 always produces impassable rocky mountain walls (> MaxSlope) regardless of Erosion.
func mountainHeightTargetRelief(mh float64) float64 {
	mh = vec.Clamp(mh, 0, 1)
	if mh <= 0.35 {
		return vec.Lerp(1.6, 8.5, mh/0.35)
	}
	if mh <= 0.55 {
		return vec.Lerp(8.5, 22.0, (mh-0.35)/0.20)
	}
	return vec.Lerp(22.0, 44.0, (mh-0.55)/0.45)
}

func edgeDistAlongDir(wx, wy, W, H float64, dir vec.Vec2) float64 {
	d := math.Inf(1)
	if dir.X > 0.2 {
		if t := (W - wx) / dir.X; t < d {
			d = t
		}
	} else if dir.X < -0.2 {
		if t := wx / (-dir.X); t < d {
			d = t
		}
	}
	if dir.Y > 0.2 {
		if t := (H - wy) / dir.Y; t < d {
			d = t
		}
	} else if dir.Y < -0.2 {
		if t := wy / (-dir.Y); t < d {
			d = t
		}
	}
	if math.IsInf(d, 1) {
		return math.Min(math.Min(wx, W-wx), math.Min(wy, H-wy))
	}
	return math.Max(0, d)
}

// extractLakes builds coherent topographic contour basin lakes from excavated/converged depressions
// and assigns each lake ONE coherent shore identity ("sandy", "grassy", "swampy", "rocky").
func (gh *geomorphHydro) extractLakes(p GenerateParams, protoLakes []gmProtoLake, rng *splitMixRNG) {
	// Wait: extractLakes uses the exact converged gh.Elev < wl + 0.15 connected components (excluding estuary bay)
	// so every lake's shoreline follows the true eroded terrain contour!
	_ = protoLakes
	if gh.WaterStyle == "none" || p.WaterAmount <= 0.04 {
		return
	}
	cw, ch := gh.CW, gh.CH
	n := cw * ch
	seen := make([]bool, n)
	nextID := 1

	// Collect all interior depressions where Elev < WaterLevel + 0.05 and outside the estuary bay.
	for gy := 3; gy < ch-3; gy++ {
		for gx := 3; gx < cw-3; gx++ {
			idx := gy*cw + gx
			if seen[idx] || gh.EstuaryMask[idx] > 0.12 || gh.Elev[idx] >= gh.WaterLevel+0.02 {
				continue
			}
			// BFS connected basin
			q := []int32{int32(idx)}
			seen[idx] = true
			var cells []int32
			touchesBorder := false
			for len(q) > 0 {
				c := q[0]
				q = q[1:]
				cells = append(cells, c)
				cx, cy := int(c)%cw, int(c)/cw
				if cx <= 2 || cx >= cw-3 || cy <= 2 || cy >= ch-3 || gh.EstuaryMask[c] > 0.20 {
					touchesBorder = true
				}
				for d := 0; d < 8; d += 2 {
					nx, ny := cx+d8DX[d], cy+d8DY[d]
					if nx < 0 || nx >= cw || ny < 0 || ny >= ch {
						continue
					}
					ni := ny*cw + nx
					if !seen[ni] && gh.Elev[ni] < gh.WaterLevel+0.05 {
						seen[ni] = true
						q = append(q, int32(ni))
					}
				}
			}
			if touchesBorder || len(cells) < 18 {
				continue
			}
			var sumX, sumY, sumUplift, sumFlow float64
			minElev := gh.WaterLevel
			spillCell := cells[0]
			bestSpillFlow := -1.0
			for _, c := range cells {
				cx, cy := int(c)%cw, int(c)/cw
				sumX += (float64(cx) + 0.5) * gmCellSize
				sumY += (float64(cy) + 0.5) * gmCellSize
				sumUplift += gh.Uplift[c]
				sumFlow += gh.FlowArea[c]
				if gh.Elev[c] < minElev {
					minElev = gh.Elev[c]
				}
				gh.LakeOwner[c] = int16(nextID)
				if gh.FlowArea[c] > bestSpillFlow {
					bestSpillFlow = gh.FlowArea[c]
					spillCell = c
				}
			}
			cnt := float64(len(cells))
			center := vec.V2(sumX/cnt, sumY/cnt)
			rad := math.Sqrt(cnt*gmCellSize*gmCellSize/math.Pi) * 1.05
			meanUplift := sumUplift / cnt

			// Assign ONE coherent lake shore identity from surrounding geology + Humidity + RockAmount,
			// with multi-lake variety across all 4 identities (sandy, grassy, swampy, rocky) at mid Humidity!
			shore := pickLakeShoreType(nextID, meanUplift, p.Humidity, p.RockAmount, rng)

			gh.Lakes = append(gh.Lakes, gmLake{
				ID:        nextID,
				Center:    center,
				Radius:    rad,
				Depth:     vec.Clamp(gh.WaterLevel-minElev, 1.9, 3.4),
				SpillElev: gh.WaterLevel,
				ShoreType: shore,
				HasOutlet: len(cells) >= 42 && (gh.WaterStyle == "mixed" || rng.Chance(0.55)),
				SpillCell: spillCell,
				CellMask:  cells,
			})
			nextID++
		}
	}
}

func pickLakeShoreType(lakeIdx int, meanUplift, humidity, rockAmount float64, rng *splitMixRNG) string {
	if humidity <= 0.14 {
		if rockAmount >= 0.65 || meanUplift > 0.18 {
			return "rocky"
		}
		return "sandy"
	}
	if humidity >= 0.80 {
		if rockAmount >= 0.78 && meanUplift > 0.22 {
			return "rocky"
		}
		return "swampy"
	}
	// Around mid Humidity (0.35..0.65), encourage distinct natural lake types across lakes on the same map!
	if rockAmount >= 0.72 || meanUplift > 0.22 {
		return "rocky"
	}
	// Weighted geological roll biased by lakeIdx so multi-lake maps showcase sandy, grassy, swampy & rocky lakes.
	types := [4]string{"sandy", "grassy", "swampy", "rocky"}
	if humidity >= 0.28 && humidity <= 0.72 {
		// Deterministic variety rotation with organic randomness
		pick := (lakeIdx - 1 + rng.Intn(4)) % 4
		if types[pick] == "rocky" && rockAmount < 0.20 {
			return "grassy"
		}
		if types[pick] == "swampy" && humidity < 0.34 {
			return "grassy"
		}
		if types[pick] == "sandy" && humidity > 0.68 {
			return "swampy"
		}
		return types[pick]
	}
	if humidity < 0.35 {
		if rng.Chance(0.65) {
			return "sandy"
		}
		return "grassy"
	}
	if rng.Chance(0.65) {
		return "swampy"
	}
	return "grassy"
}

// extractStreamsAndGullies extracts the 3-order dendritic stream tree directly from the converged
// Priority-Flood receiver forest Recv[i] and drainage area FlowArea[i]:
//   - Order 0: dry highland scree gullies (GullyMask)
//   - Order 1: fordable perennial brooks with springheads (Brooks)
//   - Order 2+: trunk rivers & major tributaries with Leopold–Maddock W ~ A^0.44 (Rivers)
func (gh *geomorphHydro) extractStreamsAndGullies(p GenerateParams, rng *splitMixRNG) {
	cw, ch := gh.CW, gh.CH
	n := cw * ch
	mapArea := float64(gh.W * gh.H)
	sizeScale := vec.Clamp(math.Sqrt(mapArea/(1024.0*1024.0)), 0.70, 1.85)

	// Order 0: Dry highland gullies on sloping uplands (for scree cobble & boulder placement even on dry maps!)
	gullyMinA := mapArea * 0.0022
	gullyMaxA := mapArea * 0.025
	for i := 0; i < n; i++ {
		if gh.EstuaryMask[i] > 0.1 || gh.LakeOwner[i] > 0 {
			continue
		}
		a := gh.FlowArea[i]
		if a >= gullyMinA && a < gullyMaxA && gh.Uplift[i] > 0.08 {
			gh.GullyMask[i] = float32(vec.Smoothstep(gullyMinA, gullyMinA*4.5, a))
		}
	}

	if gh.WaterStyle == "none" || p.WaterAmount <= 0.04 {
		return
	}

	// Thresholds for Order 2+ rivers and Order 1 brooks
	riverThresh := mapArea * vec.Lerp(0.11, 0.045, p.WaterAmount)
	if gh.WaterStyle == "lakes" {
		riverThresh = mapArea * 2.5 // lakes-only mode keeps only brooks/lake outlets, no huge trunk rivers
	}
	brookThresh := mapArea * vec.Lerp(0.032, 0.011, p.WaterAmount)

	// Trace Order 2+ rivers starting from highest-area headwater sources down to outlets/lakes/existing trunks
	type srcCell struct {
		idx  int32
		area float64
	}
	var riverStarts []srcCell
	inDegRiver := make([]int, n)
	for i := 0; i < n; i++ {
		if gh.FlowArea[i] >= riverThresh && gh.LakeOwner[i] == 0 && gh.EstuaryMask[i] < 0.65 {
			r := gh.Recv[i]
			if r >= 0 && gh.FlowArea[r] >= riverThresh {
				inDegRiver[r]++
			}
		}
	}
	for i := 0; i < n; i++ {
		if gh.FlowArea[i] >= riverThresh && inDegRiver[i] == 0 && gh.LakeOwner[i] == 0 && gh.EstuaryMask[i] < 0.65 {
			riverStarts = append(riverStarts, srcCell{idx: int32(i), area: gh.FlowArea[i]})
		}
	}
	sort.Slice(riverStarts, func(i, j int) bool { return riverStarts[i].area > riverStarts[j].area })

	nextBranchID := 1
	maxRivers := 3
	if gh.WaterStyle == "rivers" || gh.WaterStyle == "estuary" {
		maxRivers = 4
	}
	// Width scaling calibrated so medium maps have ~18..34u wide rivers and huge maps reach ~70..110u full width!
	hugeBoost := vec.Lerp(1.0, 2.25, vec.Smoothstep(1024.0, 1850.0, math.Sqrt(mapArea)))
	widthScale := vec.Lerp(0.68, 1.45, p.WaterAmount) * sizeScale * hugeBoost

	for _, st := range riverStarts {
		if len(gh.Rivers) >= maxRivers {
			break
		}
		var rawPts []vec.Vec2
		var rawAreas []float64
		cur := st.idx
		parentBranch := -1
		steps := 0
		for cur >= 0 && steps < cw+ch {
			steps++
			cx, cy := int(cur)%cw, int(cur)/cw
			pt := vec.V2((float64(cx)+0.5)*gmCellSize, (float64(cy)+0.5)*gmCellSize)
			rawPts = append(rawPts, pt)
			rawAreas = append(rawAreas, gh.FlowArea[cur])
			if existing := gh.ChannelMask[cur]; existing > 0 {
				parentBranch = int(existing)
				break
			}
			gh.ChannelMask[cur] = int16(nextBranchID)
			if gh.EstuaryMask[cur] > 0.72 {
				break
			}
			if gh.LakeOwner[cur] > 0 && len(rawPts) > 8 {
				break
			}
			next := gh.Recv[cur]
			if next < 0 {
				// Extend cleanly through the outer border pixel so zero 1px lip dams the river mouth!
				extDir := pt.Sub(rawPts[maxInt(0, len(rawPts)-2)])
				if extDir.LenSq() < 1e-4 {
					extDir = gh.TiltDir
				} else {
					extDir = extDir.Norm()
				}
				rawPts = append(rawPts, pt.Add(extDir.Scale(14.0)))
				rawAreas = append(rawAreas, gh.FlowArea[cur])
				break
			}
			cur = next
		}
		if len(rawPts) < 10 {
			continue
		}
		// Extend river entry cleanly off the map border if it starts near an upland border edge!
		if rawPts[0].X < 18 || rawPts[0].X > float64(gh.W-18) || rawPts[0].Y < 18 || rawPts[0].Y > float64(gh.H-18) {
			inDir := rawPts[0].Sub(rawPts[minInt(len(rawPts)-1, 2)]).Norm()
			rawPts = append([]vec.Vec2{rawPts[0].Add(inDir.Scale(14.0))}, rawPts...)
			rawAreas = append([]float64{rawAreas[0]}, rawAreas...)
		}

		// Smooth raw D8 staircase into fluid valley centerline (preserving endpoints & confluence)
		smoothPts, smoothAreas := smoothPolylineWithScalar(rawPts, rawAreas, 3)
		// Apply floodplain-constrained Kinoshita S-meandering where the valley floor is broad & flat!
		smoothPts = gh.applyFloodplainMeanders(smoothPts, smoothAreas, p, rng, nextBranchID)
		smoothPts, smoothAreas = resamplePolylineWithScalar(smoothPts, smoothAreas, 7.0)

		halfW := make([]float64, len(smoothPts))
		depths := make([]float64, len(smoothPts))
		for i, a := range smoothAreas {
			// Leopold-Maddock hydraulic geometry: W ~ A^0.44, D ~ A^0.32
			normA := math.Max(0.05, a/(mapArea*0.18))
			hw := 10.5 * math.Pow(normA, 0.44) * widthScale
			hw = vec.Clamp(hw, 7.5, 56.0)
			if i > 0 && hw < halfW[i-1] {
				hw = halfW[i-1] // strictly non-decreasing downstream hydraulic width!
			}
			halfW[i] = hw
			depths[i] = vec.Clamp(1.55+0.95*math.Pow(normA, 0.32), 1.55, 3.10)
		}
		curvs := computeSignedCurvatures(smoothPts)

		if parentBranch > 0 && len(smoothPts) >= 3 {
			// Record smooth confluence with parent trunk river
			jPt := smoothPts[len(smoothPts)-1]
			tDir := jPt.Sub(smoothPts[len(smoothPts)-2]).Norm()
			for _, pr := range gh.Rivers {
				if pr.BranchID == parentBranch {
					bestI := nearestPolyIdx(pr.Points, jPt)
					dDir := polyTangentAt(pr.Points, bestI)
					gh.Confluences = append(gh.Confluences, gmConfluence{
						Pos:       jPt,
						DownDir:   dDir,
						TribDir:   tDir,
						MainHalfW: pr.HalfWidths[bestI],
						TribHalfW: halfW[len(halfW)-1],
						MainDepth: pr.Depths[bestI],
						IsBrook:   false,
					})
					break
				}
			}
		}

		gh.Rivers = append(gh.Rivers, gmRiver{
			BranchID:     nextBranchID,
			ParentBranch: parentBranch,
			Points:       smoothPts,
			HalfWidths:   halfW,
			Depths:       depths,
			Curvatures:   curvs,
		})
		nextBranchID++
	}

	// Estuary braided delta distributaries: where trunk river meets the estuary bay, fork 1-2 extra channels!
	if gh.WaterStyle == "estuary" && len(gh.Rivers) > 0 {
		gh.addEstuaryDistributaries(&nextBranchID, rng)
	}

	// Order 1: Fordable perennial brooks (from springheads A == brookThresh + spilling contour lakes!)
	wantBrooks := clampInt(int(math.Round((2.0+3.5*p.WaterAmount)*sizeScale)), 1, 7)
	var brookStarts []struct {
		idx      int32
		area     float64
		isOutlet bool
	}
	for _, lk := range gh.Lakes {
		if lk.HasOutlet {
			brookStarts = append(brookStarts, struct {
				idx      int32
				area     float64
				isOutlet bool
			}{idx: lk.SpillCell, area: gh.FlowArea[lk.SpillCell] + mapArea*0.04, isOutlet: true})
		}
	}
	inDegBrook := make([]int, n)
	for i := 0; i < n; i++ {
		if gh.FlowArea[i] >= brookThresh && gh.ChannelMask[i] == 0 {
			r := gh.Recv[i]
			if r >= 0 && gh.FlowArea[r] >= brookThresh {
				inDegBrook[r]++
			}
		}
	}
	for i := 0; i < n; i++ {
		if gh.FlowArea[i] >= brookThresh && inDegBrook[i] == 0 && gh.ChannelMask[i] == 0 && gh.LakeOwner[i] == 0 && gh.EstuaryMask[i] < 0.2 {
			brookStarts = append(brookStarts, struct {
				idx      int32
				area     float64
				isOutlet bool
			}{idx: int32(i), area: gh.FlowArea[i], isOutlet: false})
		}
	}
	sort.Slice(brookStarts, func(i, j int) bool { return brookStarts[i].area > brookStarts[j].area })

	brookID := -1
	for _, bs := range brookStarts {
		if len(gh.Brooks) >= wantBrooks {
			break
		}
		var rawPts []vec.Vec2
		cur := bs.idx
		steps := 0
		for cur >= 0 && steps < cw+ch {
			steps++
			cx, cy := int(cur)%cw, int(cur)/cw
			pt := vec.V2((float64(cx)+0.5)*gmCellSize, (float64(cy)+0.5)*gmCellSize)
			rawPts = append(rawPts, pt)
			if existing := gh.ChannelMask[cur]; existing != 0 && len(rawPts) > 3 {
				break
			}
			if gh.ChannelMask[cur] == 0 {
				gh.ChannelMask[cur] = int16(brookID)
			}
			if gh.LakeOwner[cur] > 0 && len(rawPts) > 6 && !bs.isOutlet {
				break
			}
			if gh.EstuaryMask[cur] > 0.65 {
				break
			}
			next := gh.Recv[cur]
			if next < 0 {
				// Extend cleanly through the outer border so brooks exit the map edge square.
				extDir := pt.Sub(rawPts[maxInt(0, len(rawPts)-2)])
				if extDir.LenSq() < 1e-4 {
					extDir = gh.TiltDir
				} else {
					extDir = extDir.Norm()
				}
				rawPts = append(rawPts, pt.Add(extDir.Scale(12.0)))
				break
			}
			cur = next
		}
		if len(rawPts) < 12 {
			continue
		}
		// Keep springs well spaced so brooks spread across the landscape
		springPos := rawPts[0]
		tooClose := false
		for _, prev := range gh.Brooks {
			if prev.SpringPos.Dist(springPos) < 110.0 {
				tooClose = true
				break
			}
		}
		if tooClose {
			continue
		}
		pts := smoothPolylineOnly(rawPts, 3)
		pts = gh.applyBrookMeanders(pts, p, rng, brookID)
		pts = resamplePolylineOnly(pts, 6.5)
		if len(pts) < 6 {
			continue
		}
		uphill := pts[0].Sub(pts[1]).Norm()
		hasSpring := !bs.isOutlet && springPos.X > 28 && springPos.X < float64(gh.W-28) && springPos.Y > 28 && springPos.Y < float64(gh.H-28)
		gh.Brooks = append(gh.Brooks, gmBrook{
			BranchID:     brookID,
			Points:       pts,
			HalfWidth:    vec.Lerp(3.2, 4.8, p.WaterAmount),
			Depth:        0.42, // fordable perennial brook (all classes XS..XL wade cleanly!)
			SpringPos:    pts[0],
			SpringUphill: uphill,
			HasSpring:    hasSpring,
			IsOutlet:     bs.isOutlet,
		})
		brookID--
	}
}

func (gh *geomorphHydro) applyFloodplainMeanders(pts []vec.Vec2, areas []float64, p GenerateParams, rng *splitMixRNG, branchID int) []vec.Vec2 {
	if len(pts) < 10 {
		return pts
	}
	out := make([]vec.Vec2, len(pts))
	copy(out, pts)
	// Meander amplitude grows in broad flat eroded floodplains (Erosion -> 1.0) and shrinks in narrow mountain gorges!
	baseAmp := vec.Lerp(6.0, 26.0, p.Erosion) * vec.Lerp(0.75, 1.25, p.FeatureScale)
	waveLen := vec.Lerp(110.0, 220.0, p.FeatureScale)
	phase0 := rng.Range(0, 2*math.Pi) + float64(branchID)*1.37
	cumDist := 0.0
	for i := 2; i < len(pts)-2; i++ {
		cumDist += pts[i].Dist(pts[i-1])
		// Keep ends pinned cleanly at borders & confluences
		endFade := vec.Smoothstep(0.0, 0.14, float64(i)/float64(len(pts)-1)) *
			vec.Smoothstep(0.0, 0.14, float64(len(pts)-1-i)/float64(len(pts)-1))
		if endFade <= 0.01 {
			continue
		}
		// Check local valley flatness (low uplift -> broad floodplain; high uplift -> straight gorge!)
		gx := clampInt(int(pts[i].X/gmCellSize), 0, gh.CW-1)
		gy := clampInt(int(pts[i].Y/gmCellSize), 0, gh.CH-1)
		idx := gy*gh.CW + gx
		plainFactor := 1.0 - vec.Smoothstep(0.04, 0.28, gh.Uplift[idx])
		if plainFactor <= 0.05 || gh.EstuaryMask[idx] > 0.3 {
			continue
		}
		tan := pts[i+1].Sub(pts[i-1]).Norm()
		perp := vec.V2(-tan.Y, tan.X)
		// Kinoshita skewed-sine meander waveform (slight asymmetric sweep)
		th := 2.0*math.Pi*cumDist/waveLen + phase0
		wave := math.Sin(th) + 0.18*math.Sin(3.0*th-0.55)
		disp := wave * baseAmp * plainFactor * endFade
		cand := pts[i].Add(perp.Scale(disp))
		// Clamp inside map and avoid pushing into steep mountain walls or lakes
		cand.X = vec.Clamp(cand.X, 24, float64(gh.W-24))
		cand.Y = vec.Clamp(cand.Y, 24, float64(gh.H-24))
		cgx := clampInt(int(cand.X/gmCellSize), 0, gh.CW-1)
		cgy := clampInt(int(cand.Y/gmCellSize), 0, gh.CH-1)
		if gh.Uplift[cgy*gh.CW+cgx] < 0.24 && gh.LakeOwner[cgy*gh.CW+cgx] == 0 {
			out[i] = cand
		}
	}
	return smoothPolylineOnly(out, 2)
}

// applyBrookMeanders adds slope-damped organic sinuosity to Order-1 brooks so lowland streams
// wind naturally through meadows instead of tracing 45-degree D8 grid diagonals, while staying
// disciplined in steep mountain valleys and pinned cleanly at springheads & mouths.
func (gh *geomorphHydro) applyBrookMeanders(pts []vec.Vec2, p GenerateParams, rng *splitMixRNG, brookID int) []vec.Vec2 {
	if len(pts) < 8 {
		return pts
	}
	out := make([]vec.Vec2, len(pts))
	copy(out, pts)
	baseAmp := vec.Lerp(5.5, 14.5, p.Erosion) * vec.Lerp(0.80, 1.20, p.FeatureScale)
	waveLen := vec.Lerp(52.0, 94.0, p.FeatureScale)
	phase0 := rng.Range(0, 2*math.Pi) + float64(-brookID)*1.91
	phase1 := rng.Range(0, 2*math.Pi) + float64(-brookID)*0.73
	cumDist := 0.0
	for i := 2; i < len(pts)-2; i++ {
		cumDist += pts[i].Dist(pts[i-1])
		endFade := vec.Smoothstep(0.0, 0.16, float64(i)/float64(len(pts)-1)) *
			vec.Smoothstep(0.0, 0.16, float64(len(pts)-1-i)/float64(len(pts)-1))
		if endFade <= 0.01 {
			continue
		}
		gx := clampInt(int(pts[i].X/gmCellSize), 0, gh.CW-1)
		gy := clampInt(int(pts[i].Y/gmCellSize), 0, gh.CH-1)
		idx := gy*gh.CW + gx
		plainFactor := 1.0 - vec.Smoothstep(0.05, 0.30, gh.Uplift[idx])
		if plainFactor <= 0.08 || gh.EstuaryMask[idx] > 0.25 {
			continue
		}
		tan := pts[i+1].Sub(pts[i-1]).Norm()
		perp := vec.V2(-tan.Y, tan.X)
		th := 2.0*math.Pi*cumDist/waveLen + phase0
		wave := 0.78*math.Sin(th) + 0.28*math.Sin(1.73*th+phase1)
		disp := wave * baseAmp * plainFactor * endFade
		cand := pts[i].Add(perp.Scale(disp))
		cand.X = vec.Clamp(cand.X, 16, float64(gh.W-16))
		cand.Y = vec.Clamp(cand.Y, 16, float64(gh.H-16))
		cgx := clampInt(int(cand.X/gmCellSize), 0, gh.CW-1)
		cgy := clampInt(int(cand.Y/gmCellSize), 0, gh.CH-1)
		if gh.Uplift[cgy*gh.CW+cgx] < 0.28 && gh.LakeOwner[cgy*gh.CW+cgx] == 0 {
			out[i] = cand
		}
	}
	return smoothPolylineOnly(out, 2)
}

func (gh *geomorphHydro) addEstuaryDistributaries(nextBranchID *int, rng *splitMixRNG) {
	main := &gh.Rivers[0]
	if len(main.Points) < 12 {
		return
	}
	// Find point where trunk approaches ~24% of map length from estuary bay
	forkIdx := clampInt(int(float64(len(main.Points))*0.64), 4, len(main.Points)-5)
	forkPt := main.Points[forkIdx]
	endPt := main.Points[len(main.Points)-1]
	axis := endPt.Sub(forkPt)
	span := axis.Len()
	if span < 85.0 {
		return
	}
	dir := axis.Scale(1.0 / span)
	perp := vec.V2(-dir.Y, dir.X)

	for _, side := range [2]float64{-1, 1} {
		spread := rng.Range(34.0, 62.0) * side
		var dPts []vec.Vec2
		var dHW []float64
		var dDep []float64
		const steps = 14
		for k := 0; k <= steps; k++ {
			u := float64(k) / float64(steps)
			lat := spread * math.Sin(u*math.Pi*0.72)
			pt := forkPt.Add(dir.Scale(u * (span + 18.0))).Add(perp.Scale(lat))
			pt.X = vec.Clamp(pt.X, 0, float64(gh.W-1))
			pt.Y = vec.Clamp(pt.Y, 0, float64(gh.H-1))
			dPts = append(dPts, pt)
			hw := vec.Lerp(main.HalfWidths[forkIdx]*0.55, main.HalfWidths[len(main.Points)-1]*0.72, u)
			dHW = append(dHW, math.Max(8.5, hw))
			dDep = append(dDep, vec.Lerp(1.65, 2.35, u))
		}
		gh.Rivers = append(gh.Rivers, gmRiver{
			BranchID:       *nextBranchID,
			ParentBranch:   main.BranchID,
			Points:         dPts,
			HalfWidths:     dHW,
			Depths:         dDep,
			Curvatures:     computeSignedCurvatures(dPts),
			IsDistributary: true,
		})
		// Add a vegetated delta shoal island nestled between the main trunk and distributary!
		islCenter := forkPt.Add(dir.Scale(span * 0.56)).Add(perp.Scale(spread * 0.44))
		gh.Islands = append(gh.Islands, gmIsland{
			Center:    islCenter,
			Dir:       dir,
			HalfLen:   vec.Clamp(span*0.24, 24.0, 56.0),
			HalfWidth: vec.Clamp(math.Abs(spread)*0.30, 12.0, 26.0),
			Playable:  span >= 140.0,
			IsDelta:   true,
			BranchID:  *nextBranchID,
		})
		*nextBranchID++
	}
}

// extractFloodplainFeatures creates occasional large playable bifurcated river-trunk islands
// (linked by shallow wading fords!), smaller scenic vegetated eyots, detached ~140-deg cutoff
// oxbows, and 1-2 tactical wading fords across main trunk rivers.
func (gh *geomorphHydro) extractFloodplainFeatures(p GenerateParams, rng *splitMixRNG) {
	if len(gh.Rivers) == 0 {
		return
	}
	main := &gh.Rivers[0]
	if len(main.Points) < 16 {
		return
	}

	// 1. Occasional large playable bifurcated river-trunk island (on medium/large/huge maps with wide trunk!)
	if gh.W >= 1024 && len(main.Points) >= 24 && p.WaterAmount >= 0.35 && rng.Chance(vec.Lerp(0.45, 0.85, p.Erosion)) {
		bestIdx := -1
		bestScore := -1.0
		for i := len(main.Points) / 4; i < (len(main.Points)*3)/4; i++ {
			pt := main.Points[i]
			if pt.X < 140 || pt.X > float64(gh.W-140) || pt.Y < 140 || pt.Y > float64(gh.H-140) {
				continue
			}
			gx, gy := clampInt(int(pt.X/gmCellSize), 0, gh.CW-1), clampInt(int(pt.Y/gmCellSize), 0, gh.CH-1)
			if gh.Uplift[gy*gh.CW+gx] > 0.15 || gh.EstuaryMask[gy*gh.CW+gx] > 0.1 {
				continue
			}
			// Prefer low curvature & wider lowland reaches
			sc := main.HalfWidths[i] - math.Abs(main.Curvatures[i])*12.0 + rng.Range(0, 2.0)
			if sc > bestScore {
				bestScore = sc
				bestIdx = i
			}
		}
		if bestIdx >= 0 {
			center := main.Points[bestIdx]
			dir := polyTangentAt(main.Points, bestIdx)
			perp := vec.V2(-dir.Y, dir.X)
			hl := vec.Clamp(vec.Lerp(34.0, 68.0, float64(gh.W-1024)/1024.0), 34.0, 70.0)
			hw := vec.Clamp(hl*0.52, 20.0, 38.0)
			gh.Islands = append(gh.Islands, gmIsland{
				Center:    center,
				Dir:       dir,
				HalfLen:   hl,
				HalfWidth: hw,
				Playable:  true,
				BranchID:  main.BranchID,
			})
			// Link both flanks of the playable island to the outer riverbanks via shallow gravel wading fords!
			chanHW := math.Max(10.0, main.HalfWidths[bestIdx]*0.68)
			for _, side := range [2]float64{-1, 1} {
				fordPos := center.Add(perp.Scale(side * (hw + chanHW*0.85)))
				gh.Fords = append(gh.Fords, gmFord{
					Pos:       fordPos,
					Tangent:   dir,
					Normal:    perp,
					HalfWidth: chanHW + 6.0,
					LaneHalfW: 9.5,
					Depth:     0.44, // universal wading ford (even wheeled units & XL tanks enter the island!)
					BranchID:  main.BranchID,
					ForIsland: true,
				})
			}
		}
	}

	// 2. 1-2 smaller scenic mid-river eyots on wide straight/gentle reaches
	for _, frac := range []float64{0.32, 0.72} {
		idx := clampInt(int(float64(len(main.Points)-1)*frac), 4, len(main.Points)-5)
		if main.HalfWidths[idx] < 13.5 {
			continue
		}
		pt := main.Points[idx]
		tooClose := false
		for _, isl := range gh.Islands {
			if isl.Center.Dist(pt) < isl.HalfLen+55.0 {
				tooClose = true
				break
			}
		}
		if tooClose {
			continue
		}
		dir := polyTangentAt(main.Points, idx)
		gh.Islands = append(gh.Islands, gmIsland{
			Center:    pt,
			Dir:       dir,
			HalfLen:   vec.Clamp(main.HalfWidths[idx]*1.35, 11.0, 26.0),
			HalfWidth: vec.Clamp(main.HalfWidths[idx]*0.34, 4.5, 10.5),
			Playable:  false,
			BranchID:  main.BranchID,
		})
	}

	// 3. 1-2 detached ~140-deg C-shaped cutoff oxbows on strong floodplain meanders (>= 13u clear dry levee!)
	if p.Erosion >= 0.30 {
		maxOxbows := 1
		if gh.W >= 1536 && p.Erosion >= 0.55 {
			maxOxbows = 2
		}
		for i := 6; i < len(main.Points)-6 && len(gh.Oxbows) < maxOxbows; i += 5 {
			c := main.Curvatures[i]
			if math.Abs(c) < 0.34 {
				continue
			}
			pt := main.Points[i]
			tan := polyTangentAt(main.Points, i)
			perp := vec.V2(-tan.Y, tan.X)
			// Outer bend direction (away from center of curvature)
			outDir := perp
			if c > 0 {
				outDir = perp.Neg()
			}
			arcR := vec.Clamp(main.HalfWidths[i]*1.45, 15.0, 28.0)
			tubeHalf := vec.Clamp(main.HalfWidths[i]*0.42, 4.5, 9.5)
			levee := math.Max(14.5, main.HalfWidths[i]*0.55)
			center := pt.Add(outDir.Scale(main.HalfWidths[i] + levee + tubeHalf + arcR*0.35))
			if center.X < 70 || center.X > float64(gh.W-70) || center.Y < 70 || center.Y > float64(gh.H-70) {
				continue
			}
			gx, gy := clampInt(int(center.X/gmCellSize), 0, gh.CW-1), clampInt(int(center.Y/gmCellSize), 0, gh.CH-1)
			if gh.Uplift[gy*gh.CW+gx] > 0.14 || gh.LakeOwner[gy*gh.CW+gx] > 0 || gh.EstuaryMask[gy*gh.CW+gx] > 0.1 {
				continue
			}
			// Verify clear dry levee separation from ALL river points
			clearRiver := true
			for _, rv := range gh.Rivers {
				for k, rp := range rv.Points {
					if center.Dist(rp) < rv.HalfWidths[k]+arcR*0.45+tubeHalf+11.0 {
						clearRiver = false
						break
					}
				}
				if !clearRiver {
					break
				}
			}
			if !clearRiver {
				continue
			}
			gh.Oxbows = append(gh.Oxbows, gmOxbow{
				Center:   center,
				Dir:      outDir,
				ArcR:     arcR,
				TubeHalf: tubeHalf,
				Depth:    1.15,
			})
		}
	}

	// 4. 1-2 natural shallow gravel wading fords across main river (clear of islands & confluences)
	for _, frac := range []float64{0.25, 0.78} {
		idx := clampInt(int(float64(len(main.Points)-1)*frac), 4, len(main.Points)-5)
		pt := main.Points[idx]
		if pt.X < 90 || pt.X > float64(gh.W-90) || pt.Y < 90 || pt.Y > float64(gh.H-90) {
			continue
		}
		clear := true
		for _, isl := range gh.Islands {
			if isl.Center.Dist(pt) < isl.HalfLen+40.0 {
				clear = false
				break
			}
		}
		for _, cf := range gh.Confluences {
			if cf.Pos.Dist(pt) < 55.0 {
				clear = false
				break
			}
		}
		if !clear {
			continue
		}
		tan := polyTangentAt(main.Points, idx)
		gh.Fords = append(gh.Fords, gmFord{
			Pos:       pt,
			Tangent:   tan,
			Normal:    vec.V2(-tan.Y, tan.X),
			HalfWidth: main.HalfWidths[idx] + 8.0,
			LaneHalfW: 10.5,
			Depth:     0.44,
			BranchID:  main.BranchID,
		})
	}
}

// --- Polyline geometry helpers local to geomorph ---

func smoothPolylineWithScalar(pts []vec.Vec2, vals []float64, iters int) ([]vec.Vec2, []float64) {
	if len(pts) < 3 {
		return pts, vals
	}
	curP := append([]vec.Vec2(nil), pts...)
	curV := append([]float64(nil), vals...)
	for it := 0; it < iters; it++ {
		nextP := make([]vec.Vec2, len(curP))
		nextV := make([]float64, len(curV))
		nextP[0], nextV[0] = curP[0], curV[0]
		nextP[len(curP)-1], nextV[len(curV)-1] = curP[len(curP)-1], curV[len(curV)-1]
		for i := 1; i < len(curP)-1; i++ {
			nextP[i] = vec.V2(
				0.25*curP[i-1].X+0.50*curP[i].X+0.25*curP[i+1].X,
				0.25*curP[i-1].Y+0.50*curP[i].Y+0.25*curP[i+1].Y,
			)
			nextV[i] = 0.25*curV[i-1] + 0.50*curV[i] + 0.25*curV[i+1]
		}
		curP, curV = nextP, nextV
	}
	return curP, curV
}

func smoothPolylineOnly(pts []vec.Vec2, iters int) []vec.Vec2 {
	if len(pts) < 3 {
		return pts
	}
	cur := append([]vec.Vec2(nil), pts...)
	for it := 0; it < iters; it++ {
		next := make([]vec.Vec2, len(cur))
		next[0] = cur[0]
		next[len(cur)-1] = cur[len(cur)-1]
		for i := 1; i < len(cur)-1; i++ {
			next[i] = vec.V2(
				0.25*cur[i-1].X+0.50*cur[i].X+0.25*cur[i+1].X,
				0.25*cur[i-1].Y+0.50*cur[i].Y+0.25*cur[i+1].Y,
			)
		}
		cur = next
	}
	return cur
}

func resamplePolylineWithScalar(pts []vec.Vec2, vals []float64, step float64) ([]vec.Vec2, []float64) {
	if len(pts) < 2 {
		return pts, vals
	}
	outP := []vec.Vec2{pts[0]}
	outV := []float64{vals[0]}
	acc := 0.0
	for i := 1; i < len(pts); i++ {
		seg := pts[i].Dist(pts[i-1])
		if seg < 1e-4 {
			continue
		}
		prevP, prevV := pts[i-1], vals[i-1]
		curP, curV := pts[i], vals[i]
		rem := seg
		for acc+rem >= step {
			need := step - acc
			t := need / rem
			prevP = prevP.Lerp(curP, t)
			prevV = prevV + (curV-prevV)*t
			outP = append(outP, prevP)
			outV = append(outV, prevV)
			rem -= need
			acc = 0
		}
		acc += rem
	}
	if outP[len(outP)-1].Dist(pts[len(pts)-1]) > step*0.25 {
		outP = append(outP, pts[len(pts)-1])
		outV = append(outV, vals[len(vals)-1])
	}
	return outP, outV
}

func resamplePolylineOnly(pts []vec.Vec2, step float64) []vec.Vec2 {
	if len(pts) < 2 {
		return pts
	}
	dummy := make([]float64, len(pts))
	out, _ := resamplePolylineWithScalar(pts, dummy, step)
	return out
}

func computeSignedCurvatures(pts []vec.Vec2) []float64 {
	n := len(pts)
	out := make([]float64, n)
	if n < 3 {
		return out
	}
	for i := 1; i < n-1; i++ {
		d0 := pts[i].Sub(pts[i-1])
		d1 := pts[i+1].Sub(pts[i])
		l0, l1 := d0.Len(), d1.Len()
		if l0 < 1e-4 || l1 < 1e-4 {
			continue
		}
		t0 := d0.Scale(1.0 / l0)
		t1 := d1.Scale(1.0 / l1)
		cross := t0.X*t1.Y - t0.Y*t1.X
		dot := vec.Clamp(t0.X*t1.X+t0.Y*t1.Y, -1, 1)
		ang := math.Atan2(cross, dot)
		out[i] = vec.Clamp(ang*2.4, -1.0, 1.0)
	}
	// Smooth curvatures for gentle cut-bank / point-bar transitions
	for pass := 0; pass < 2; pass++ {
		tmp := append([]float64(nil), out...)
		for i := 1; i < n-1; i++ {
			tmp[i] = 0.25*out[i-1] + 0.50*out[i] + 0.25*out[i+1]
		}
		out = tmp
	}
	return out
}

func polyTangentAt(pts []vec.Vec2, idx int) vec.Vec2 {
	if len(pts) < 2 {
		return vec.V2(1, 0)
	}
	i0 := maxInt(0, idx-1)
	i1 := minInt(len(pts)-1, idx+1)
	d := pts[i1].Sub(pts[i0])
	if d.LenSq() < 1e-6 {
		return vec.V2(1, 0)
	}
	return d.Norm()
}

func nearestPolyIdx(pts []vec.Vec2, p vec.Vec2) int {
	bestI := 0
	bestD := math.Inf(1)
	for i, q := range pts {
		if d := p.DistSq(q); d < bestD {
			bestD = d
			bestI = i
		}
	}
	return bestI
}
