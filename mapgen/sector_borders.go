package mapgen

import (
	"math"
	"sort"

	"github.com/whisk/project-aa/mapfmt"
)

const (
	edgeFlat uint8 = iota
	edgeConcreteRim
	edgeWaterInterior
	edgeSteepBrink
	edgeRoadShoulder
	edgeCliffInterior
	edgeCliffOrShore
	edgeRoadCross
	edgeRoadParallel
)

const (
	roadOrientNone uint8 = iota
	roadOrientHoriz
	roadOrientVert
)

type astarNode struct {
	state int32
	f     float64
	g     float64
}

type astarMinHeap []astarNode

func (h *astarMinHeap) push(n astarNode) {
	*h = append(*h, n)
	i := len(*h) - 1
	for i > 0 {
		p := (i - 1) >> 1
		if !astarLess((*h)[i], (*h)[p]) {
			break
		}
		(*h)[i], (*h)[p] = (*h)[p], (*h)[i]
		i = p
	}
}

func (h *astarMinHeap) pop() astarNode {
	s := *h
	top := s[0]
	last := len(s) - 1
	s[0] = s[last]
	*h = s[:last]
	n := len(*h)
	i := 0
	for {
		l := 2*i + 1
		if l >= n {
			break
		}
		sm := l
		if r := l + 1; r < n && astarLess(s[r], s[l]) {
			sm = r
		}
		if !astarLess(s[sm], s[i]) {
			break
		}
		s[i], s[sm] = s[sm], s[i]
		i = sm
	}
	return top
}

func astarLess(a, b astarNode) bool {
	if math.Abs(a.f-b.f) > 1e-9 {
		return a.f < b.f
	}
	return a.state < b.state
}

// Cardinal corner step vectors: 0=N, 1=E, 2=S, 3=W.
var cornerDX = [4]int{0, 1, 0, -1}
var cornerDY = [4]int{-1, 0, 1, 0}

type borderEnv struct {
	w, h         int
	sw, sh       int
	vw, vh       int
	sym          mapfmt.Symmetry
	hasGlobalSym bool

	numSectors int
	maxSecID   int
	twinSec    []int16
	seedX      []int
	seedY      []int
	seedCell   []int

	hasHole       bool
	holeBox       [4]int // [hx0, hy0, hx1, hy1] surface-cell central cutout for SymmetryHybrid outer ring
	forbiddenCell []bool

	lockedOwner []int16

	cellWater    []bool
	cellCliff    []bool
	cellSteep    []bool
	cellRoad     []bool
	cellConcrete []bool
	roadOrient   []uint8

	hEdgeKind []uint8 // [vy*sw + vx] for horizontal edge (vx,vy)-(vx+1,vy)
	vEdgeKind []uint8 // [vy*vw + vx] for vertical edge (vx,vy)-(vx,vy+1)

	vertRoadCnt      []uint8
	vertShoreOrCliff []bool
	vertRoadShoulder []bool

	// Reusable A* scratch buffers over (vw*vh*4) directed vertex states
	gScore  []float64
	parent  []int32
	seenGen []uint32
	curGen  uint32
	pq      astarMinHeap

	// Reusable cell-level and graph-extraction scratch arrays (zero per-seam heap allocations)
	inDomain    []bool
	blockHEdg   []bool
	blockVEdg   []bool
	bfsDistA    []int
	bfsDistB    []int
	bfsQueue    []int
	vertEdgeBuf []int32
	intDegBuf   []uint8
	isJuncBuf   []bool
	cellGen     []uint32
	curCellGen  uint32
	cutCost     []float64
	cutPrev     []int32
}

type seamSpec struct {
	id         int
	u, w       int // start and end corner vertex indices (vy*vw + vx)
	secA, secB int16
	pts        []int // ordered corner vertex indices from u to w
	closed     bool
}

// buildNudgedVoronoi preserves backwards-compatible call signature for heightmap import.
func buildNudgedVoronoi(sectors []mapfmt.SectorSpec, heights []float32, surfaces []uint8, w, h int, cfg RefineConfig) []int16 {
	return buildSectorBorders(sectors, nil, heights, surfaces, w, h, mapfmt.SymmetryNone, cfg)
}

// buildSectorBorders partitions the 2-unit surface grid into crisp, Z-inspired rectilinear + feature-hugging
// sectors using a 3-stage Planar Seam Graph algorithm:
//  1. Smooth transitive 8-neighbor terrain-barrier seed regions + locked Flag/HQ/Factory anchor pads.
//  2. Planar junction collapse (merges nearby 3-way split junctions into single 4-way '+' cross-junctions,
//     expels junctions from road interiors, and aligns near-collinear flat-land junctions).
//  3. Pairwise turn-penalized orthogonal + feature-snapping A* seam routing between pinned junctions.
func buildSectorBorders(
	sectors []mapfmt.SectorSpec,
	factories []mapfmt.FactorySpec,
	heights []float32,
	surfaces []uint8,
	w, h int,
	sym mapfmt.Symmetry,
	cfg RefineConfig,
) []int16 {
	return buildSectorBordersWithCenterBox(sectors, factories, heights, surfaces, w, h, sym, [4]int{}, cfg)
}

func buildSectorBordersWithCenterBox(
	sectors []mapfmt.SectorSpec,
	factories []mapfmt.FactorySpec,
	heights []float32,
	surfaces []uint8,
	w, h int,
	sym mapfmt.Symmetry,
	centerSurfBox [4]int,
	cfg RefineConfig,
) []int16 {
	sw, sh := w/mapfmt.SurfaceCellSize, h/mapfmt.SurfaceCellSize
	n := sw * sh
	grid := make([]int16, n)
	if len(sectors) == 0 || sw < 4 || sh < 4 {
		return grid
	}
	if len(sectors) == 1 {
		sid := int16(sectors[0].ID)
		for i := range grid {
			grid[i] = sid
		}
		return grid
	}

	if sym == mapfmt.SymmetryHybrid && sw%2 == 0 && sh%2 == 0 {
		if hGrid, ok := buildHybridSectorBorders(sectors, factories, heights, surfaces, w, h, centerSurfBox, cfg); ok {
			return hGrid
		}
	}

	return runPlanarSeamBorders(sectors, factories, heights, surfaces, w, h, sym, false, [4]int{}, cfg)
}

func buildHybridSectorBorders(
	sectors []mapfmt.SectorSpec,
	factories []mapfmt.FactorySpec,
	heights []float32,
	surfaces []uint8,
	w, h int,
	centerSurfBox [4]int,
	cfg RefineConfig,
) ([]int16, bool) {
	sw, sh := w/mapfmt.SurfaceCellSize, h/mapfmt.SurfaceCellSize
	hx0, hy0, hx1, hy1 := centerSurfBox[0], centerSurfBox[1], centerSurfBox[2], centerSurfBox[3]
	if hx1 <= hx0 || hy1 <= hy0 {
		hx0 = (sw * 32) / 100
		hx1 = sw - hx0
		hy0 = (sh * 32) / 100
		hy1 = sh - hy0
	}
	// Ensure exact rot180 symmetry of the HBox frame.
	hx0 = clampInt(hx0, 6, sw/2-4)
	hx1 = sw - hx0
	hy0 = clampInt(hy0, 6, sh/2-4)
	hy1 = sh - hy0
	if hx1-hx0 < 8 || hy1-hy0 < 8 {
		return nil, false
	}

	var outerSectors, centerSectors []mapfmt.SectorSpec
	for _, s := range sectors {
		cx := clampInt(int(s.CenterPos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
		cy := clampInt(int(s.CenterPos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
		if cx >= hx0 && cx < hx1 && cy >= hy0 && cy < hy1 {
			centerSectors = append(centerSectors, s)
		} else {
			outerSectors = append(outerSectors, s)
		}
	}
	if len(outerSectors) < 2 || len(centerSectors) < 1 {
		return nil, false
	}

	var outerFactories, centerFactories []mapfmt.FactorySpec
	csWorld := float64(mapfmt.SurfaceCellSize)
	offX, offY := float64(hx0)*csWorld, float64(hy0)*csWorld
	for _, f := range factories {
		cx := clampInt(int(f.Pos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
		cy := clampInt(int(f.Pos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
		if cx >= hx0 && cx < hx1 && cy >= hy0 && cy < hy1 {
			sf := f
			sf.Pos.X -= offX
			sf.Pos.Y -= offY
			centerFactories = append(centerFactories, sf)
		} else {
			outerFactories = append(outerFactories, f)
		}
	}

	// 1. Solve the outer annulus (Map \ HBox) with strict bit-exact rot180 symmetry!
	hole := [4]int{hx0, hy0, hx1, hy1}
	grid := runPlanarSeamBorders(outerSectors, outerFactories, heights, surfaces, w, h, mapfmt.SymmetryRot180, true, hole, cfg)

	// 2. Solve the distinct asymmetric central zone(s) strictly inside HBox!
	cw, ch := hx1-hx0, hy1-hy0
	if len(centerSectors) == 1 {
		cid := int16(centerSectors[0].ID)
		for cy := hy0; cy < hy1; cy++ {
			for cx := hx0; cx < hx1; cx++ {
				grid[cy*sw+cx] = cid
			}
		}
		return grid, true
	}

	subW, subH := cw*mapfmt.SurfaceCellSize, ch*mapfmt.SurfaceCellSize
	subHeights := make([]float32, subW*subH)
	px0, py0 := hx0*mapfmt.SurfaceCellSize, hy0*mapfmt.SurfaceCellSize
	for y := 0; y < subH; y++ {
		copy(subHeights[y*subW:(y+1)*subW], heights[(py0+y)*w+px0:(py0+y)*w+px0+subW])
	}
	subSurfaces := make([]uint8, cw*ch)
	for cy := 0; cy < ch; cy++ {
		copy(subSurfaces[cy*cw:(cy+1)*cw], surfaces[(hy0+cy)*sw+hx0:(hy0+cy)*sw+hx0+cw])
	}
	subSectors := make([]mapfmt.SectorSpec, len(centerSectors))
	for i, s := range centerSectors {
		ss := s
		ss.CenterPos.X -= offX
		ss.CenterPos.Y -= offY
		ss.FlagPos.X -= offX
		ss.FlagPos.Y -= offY
		subSectors[i] = ss
	}
	subGrid := runPlanarSeamBorders(subSectors, centerFactories, subHeights, subSurfaces, subW, subH, mapfmt.SymmetryNone, false, [4]int{}, cfg)
	for cy := 0; cy < ch; cy++ {
		for cx := 0; cx < cw; cx++ {
			grid[(hy0+cy)*sw+(hx0+cx)] = subGrid[cy*cw+cx]
		}
	}
	return grid, true
}

func runPlanarSeamBorders(
	sectors []mapfmt.SectorSpec,
	factories []mapfmt.FactorySpec,
	heights []float32,
	surfaces []uint8,
	w, h int,
	sym mapfmt.Symmetry,
	hasHole bool,
	holeBox [4]int,
	cfg RefineConfig,
) []int16 {
	sw, sh := w/mapfmt.SurfaceCellSize, h/mapfmt.SurfaceCellSize
	n := sw * sh
	grid := make([]int16, n)
	if len(sectors) == 0 || sw < 4 || sh < 4 {
		return grid
	}
	if len(sectors) == 1 {
		sid := int16(sectors[0].ID)
		for i := range grid {
			grid[i] = sid
		}
		return grid
	}

	env := newBorderEnv(sectors, heights, surfaces, w, h, sym, cfg)
	if hasHole {
		env.hasHole = true
		env.holeBox = holeBox
		env.forbiddenCell = make([]bool, n)
		for cy := holeBox[1]; cy < holeBox[3]; cy++ {
			for cx := holeBox[0]; cx < holeBox[2]; cx++ {
				env.forbiddenCell[cy*sw+cx] = true
			}
		}
	}

	// Stage 1: Clean transitive terrain-barrier Dijkstra seed partition + locked anchor pads & spines.
	env.buildInitialRegions(sectors, factories, grid)

	// Stage 2: Collapse nearby 3-way split junctions into single 4-way '+' points & snap off roads.
	env.collapseAndAlignJunctions(grid)

	// Stage 3: Two passes of turn-penalized orthogonal + terrain-feature-snapping A* seam routing,
	// with an intermediate flat-land junction alignment pass so L-bends straighten to 0 turns where possible.
	env.routeAllSeams(grid)
	env.nudgeSingleJunctions(grid)
	env.routeAllSeams(grid)

	// Final safety: ensure strict global contiguity and bit-exact global symmetry when requested.
	if env.hasGlobalSym {
		env.enforceGridSymmetry(grid)
	}
	env.enforceContiguity(sectors, grid)
	if env.hasGlobalSym {
		env.enforceGridSymmetry(grid)
	}
	return grid
}

func newBorderEnv(
	sectors []mapfmt.SectorSpec,
	heights []float32,
	surfaces []uint8,
	w, h int,
	sym mapfmt.Symmetry,
	cfg RefineConfig,
) *borderEnv {
	sw, sh := w/mapfmt.SurfaceCellSize, h/mapfmt.SurfaceCellSize
	vw, vh := sw+1, sh+1
	n := sw * sh
	nv := vw * vh

	hasGlobalSym := (sym == mapfmt.SymmetryMirrorX && sw%2 == 0) ||
		(sym == mapfmt.SymmetryMirrorY && sh%2 == 0) ||
		(sym == mapfmt.SymmetryRot180 && sw%2 == 0 && sh%2 == 0)

	maxID := 0
	for _, s := range sectors {
		if s.ID > maxID {
			maxID = s.ID
		}
	}

	env := &borderEnv{
		w:            w,
		h:            h,
		sw:           sw,
		sh:           sh,
		vw:           vw,
		vh:           vh,
		sym:          sym,
		hasGlobalSym: hasGlobalSym,
		numSectors:   len(sectors),
		maxSecID:     maxID,
		twinSec:      make([]int16, maxID+1),
		seedX:        make([]int, maxID+1),
		seedY:        make([]int, maxID+1),
		seedCell:     make([]int, maxID+1),
		lockedOwner:  make([]int16, n),
		cellWater:    make([]bool, n),
		cellCliff:    make([]bool, n),
		cellSteep:    make([]bool, n),
		cellRoad:     make([]bool, n),
		cellConcrete: make([]bool, n),
		roadOrient:   make([]uint8, n),
		hEdgeKind:    make([]uint8, sw*vh),
		vEdgeKind:    make([]uint8, vw*sh),
		vertRoadCnt:      make([]uint8, nv),
		vertShoreOrCliff: make([]bool, nv),
		vertRoadShoulder: make([]bool, nv),
		gScore:       make([]float64, nv*4),
		parent:       make([]int32, nv*4),
		seenGen:      make([]uint32, nv*4),
		inDomain:     make([]bool, n),
		blockHEdg:    make([]bool, sw*vh),
		blockVEdg:    make([]bool, vw*sh),
		bfsDistA:     make([]int, n),
		bfsDistB:     make([]int, n),
		bfsQueue:     make([]int, 0, n/4),
		vertEdgeBuf:  make([]int32, nv*4),
		intDegBuf:    make([]uint8, nv),
		isJuncBuf:    make([]bool, nv),
		cellGen:      make([]uint32, n),
		cutCost:      make([]float64, n),
		cutPrev:      make([]int32, n),
	}
	for i := range env.seedCell {
		env.seedCell[i] = -1
		env.twinSec[i] = int16(i)
	}
	for i := range env.lockedOwner {
		env.lockedOwner[i] = -1
	}

	for _, s := range sectors {
		cx := clampInt(int(s.CenterPos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
		cy := clampInt(int(s.CenterPos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
		env.seedX[s.ID] = cx
		env.seedY[s.ID] = cy
		env.seedCell[s.ID] = cy*sw + cx
	}

	if hasGlobalSym {
		for _, s := range sectors {
			tx, ty := env.symCellXY(env.seedX[s.ID], env.seedY[s.ID])
			bestID := s.ID
			bestD := 1 << 30
			for _, o := range sectors {
				d := absInt(env.seedX[o.ID]-tx) + absInt(env.seedY[o.ID]-ty)
				if d < bestD {
					bestD = d
					bestID = o.ID
				}
			}
			if bestD <= 6 {
				env.twinSec[s.ID] = int16(bestID)
			}
		}
		// Ensure exact involution twinSec[twinSec[s]] == s.
		for _, s := range sectors {
			t := env.twinSec[s.ID]
			if env.twinSec[t] != int16(s.ID) {
				env.hasGlobalSym = false
				break
			}
		}
	}

	maxSlope := cfg.MaxSlope
	if maxSlope <= 0 {
		maxSlope = 0.65
	}
	for cy := 0; cy < sh; cy++ {
		for cx := 0; cx < sw; cx++ {
			idx := cy*sw + cx
			sf := surfaces[idx]
			if sf == SurfWater || sf == SurfLava {
				env.cellWater[idx] = true
				continue
			}
			sl := cellMaxSlope(heights, w, h, cx*mapfmt.SurfaceCellSize, cy*mapfmt.SurfaceCellSize)
			if sl > maxSlope {
				env.cellCliff[idx] = true
				continue
			}
			if sf == SurfRoad || sf == SurfGravelRoad {
				env.cellRoad[idx] = true
				continue
			}
			if sf == SurfConcrete {
				env.cellConcrete[idx] = true
			}
			if sl > maxSlope*0.68 {
				env.cellSteep[idx] = true
			}
		}
	}

	// Symmetrize cell feature masks so 1-pixel surface sampling offsets never skew symmetric maps.
	if env.hasGlobalSym {
		for cy := 0; cy < sh; cy++ {
			for cx := 0; cx < sw; cx++ {
				idx := cy*sw + cx
				sIdx := env.symCellIdx(idx)
				if env.cellWater[sIdx] {
					env.cellWater[idx] = true
				}
				if !env.cellWater[idx] && env.cellCliff[sIdx] {
					env.cellCliff[idx] = true
				}
				if !env.cellWater[idx] && !env.cellCliff[idx] && env.cellRoad[sIdx] {
					env.cellRoad[idx] = true
				}
				if env.cellConcrete[sIdx] {
					env.cellConcrete[idx] = true
				}
				if env.cellSteep[sIdx] {
					env.cellSteep[idx] = true
				}
			}
		}
	}

	// Compute local road tangent orientation via +-4 cell covariance so lengthwise road cuts are forbidden.
	for cy := 0; cy < sh; cy++ {
		for cx := 0; cx < sw; cx++ {
			idx := cy*sw + cx
			if !env.cellRoad[idx] {
				continue
			}
			var sxx, syy float64
			for dy := -4; dy <= 4; dy++ {
				ny := cy + dy
				if ny < 0 || ny >= sh {
					continue
				}
				for dx := -4; dx <= 4; dx++ {
					if dx*dx+dy*dy > 20 {
						continue
					}
					nx := cx + dx
					if nx < 0 || nx >= sw || !env.cellRoad[ny*sw+nx] {
						continue
					}
					sxx += float64(dx * dx)
					syy += float64(dy * dy)
				}
			}
			if sxx > 1.32*syy && sxx >= 4 {
				env.roadOrient[idx] = roadOrientHoriz
			} else if syy > 1.32*sxx && syy >= 4 {
				env.roadOrient[idx] = roadOrientVert
			}
		}
	}
	if env.hasGlobalSym {
		for idx := 0; idx < n; idx++ {
			if env.roadOrient[idx] == roadOrientNone {
				sIdx := env.symCellIdx(idx)
				env.roadOrient[idx] = env.roadOrient[sIdx]
			}
		}
	}

	// Precompute dual unit-edge feature classes.
	for vy := 1; vy < sh; vy++ {
		for vx := 0; vx < sw; vx++ {
			cN := (vy-1)*sw + vx
			cS := vy*sw + vx
			env.hEdgeKind[vy*sw+vx] = env.classifyCellPairEdge(cN, cS, true)
		}
	}
	for vy := 0; vy < sh; vy++ {
		for vx := 1; vx < sw; vx++ {
			cW := vy*sw + (vx - 1)
			cE := vy*sw + vx
			env.vEdgeKind[vy*vw+vx] = env.classifyCellPairEdge(cW, cE, false)
		}
	}

	// Precompute corner vertex terrain context for junction scoring & turn penalties.
	for vy := 0; vy <= sh; vy++ {
		for vx := 0; vx <= sw; vx++ {
			vIdx := vy*vw + vx
			var rMask uint8 // bit0=NW, bit1=NE, bit2=SE, bit3=SW
			rCnt := uint8(0)
			hasW, hasDry, hasC, hasNonC := false, false, false, false
			quads := [4][2]int{{vx - 1, vy - 1}, {vx, vy - 1}, {vx, vy}, {vx - 1, vy}}
			for q, c := range quads {
				if c[0] < 0 || c[0] >= sw || c[1] < 0 || c[1] >= sh {
					continue
				}
				ci := c[1]*sw + c[0]
				if env.cellRoad[ci] {
					rCnt++
					rMask |= 1 << uint(q)
				}
				if env.cellWater[ci] {
					hasW = true
				} else {
					hasDry = true
				}
				if env.cellCliff[ci] {
					hasC = true
				} else {
					hasNonC = true
				}
			}
			env.vertRoadCnt[vIdx] = rCnt
			env.vertShoreOrCliff[vIdx] = (hasW && hasDry) || (hasC && hasNonC)
			// Clean outer road shoulder: 1 road cell or 2 edge-adjacent road cells (never 0101=5 or 1010=10 diagonal pinch).
			if rCnt == 1 || (rCnt == 2 && rMask != 0b0101 && rMask != 0b1010) {
				env.vertRoadShoulder[vIdx] = true
			}
		}
	}

	return env
}

func (env *borderEnv) classifyCellPairEdge(c1, c2 int, isHoriz bool) uint8 {
	w1, w2 := env.cellWater[c1], env.cellWater[c2]
	if w1 != w2 {
		return edgeCliffOrShore
	}
	if w1 && w2 {
		return edgeWaterInterior
	}
	cl1, cl2 := env.cellCliff[c1], env.cellCliff[c2]
	if cl1 != cl2 {
		return edgeCliffOrShore
	}
	if cl1 && cl2 {
		return edgeCliffInterior
	}
	r1, r2 := env.cellRoad[c1], env.cellRoad[c2]
	if r1 != r2 {
		return edgeRoadShoulder
	}
	if r1 && r2 {
		o1, o2 := env.roadOrient[c1], env.roadOrient[c2]
		if isHoriz && (o1 == roadOrientHoriz || o2 == roadOrientHoriz) {
			return edgeRoadParallel
		}
		if !isHoriz && (o1 == roadOrientVert || o2 == roadOrientVert) {
			return edgeRoadParallel
		}
		return edgeRoadCross
	}
	st1, st2 := env.cellSteep[c1], env.cellSteep[c2]
	if st1 != st2 {
		return edgeSteepBrink
	}
	if env.cellConcrete[c1] != env.cellConcrete[c2] {
		return edgeConcreteRim
	}
	return edgeFlat
}

func edgeStepCost(kind uint8) float64 {
	switch kind {
	case edgeCliffOrShore:
		return 0.22
	case edgeCliffInterior:
		return 0.30
	case edgeWaterInterior:
		return 0.25
	case edgeSteepBrink:
		return 0.36
	case edgeRoadShoulder:
		return 0.46
	case edgeConcreteRim:
		return 0.86
	case edgeRoadCross:
		return 1.04
	case edgeRoadParallel:
		return 38.0
	default:
		return 1.00
	}
}

func isFeatureEdgeKind(kind uint8) bool {
	return kind == edgeCliffOrShore || kind == edgeCliffInterior || kind == edgeSteepBrink || kind == edgeRoadShoulder
}

func isInsideRoadEdgeKind(kind uint8) bool {
	return kind == edgeRoadCross || kind == edgeRoadParallel
}

func (env *borderEnv) edgeTurnCost(vIdx int, inKind, outKind uint8) float64 {
	// Never allow a 90-degree turn inside a road bed (prevents road boxes & diagonal road staircasing).
	if isInsideRoadEdgeKind(inKind) && isInsideRoadEdgeKind(outKind) {
		return 120.0
	}
	if (isInsideRoadEdgeKind(inKind) || isInsideRoadEdgeKind(outKind)) && env.vertRoadCnt[vIdx] >= 3 {
		return 120.0
	}
	fIn := isFeatureEdgeKind(inKind)
	fOut := isFeatureEdgeKind(outKind)
	if fIn && fOut {
		if inKind == edgeCliffOrShore || outKind == edgeCliffOrShore {
			return 0.10
		}
		return 0.36
	}
	if fIn != fOut {
		if inKind == edgeWaterInterior || outKind == edgeWaterInterior {
			return 14.0
		}
		// Clean 90-degree transition onto/off a real cliff, shoreline, or road shoulder (ignores <=2-cell noise).
		return 3.4
	}
	if inKind == edgeWaterInterior && outKind == edgeWaterInterior {
		return 42.0
	}
	// Open flat ground or rolling hills: crisp rectilinear segments with minimal 90-degree corners.
	return 36.0
}

func (env *borderEnv) symCellXY(cx, cy int) (int, int) {
	switch env.sym {
	case mapfmt.SymmetryMirrorX:
		return env.sw - 1 - cx, cy
	case mapfmt.SymmetryMirrorY:
		return cx, env.sh - 1 - cy
	case mapfmt.SymmetryRot180:
		return env.sw - 1 - cx, env.sh - 1 - cy
	default:
		return cx, cy
	}
}

func (env *borderEnv) symCellIdx(idx int) int {
	sx, sy := env.symCellXY(idx%env.sw, idx/env.sw)
	return sy*env.sw + sx
}

func (env *borderEnv) symVertXY(vx, vy int) (int, int) {
	switch env.sym {
	case mapfmt.SymmetryMirrorX:
		return env.sw - vx, vy
	case mapfmt.SymmetryMirrorY:
		return vx, env.sh - vy
	case mapfmt.SymmetryRot180:
		return env.sw - vx, env.sh - vy
	default:
		return vx, vy
	}
}

func (env *borderEnv) symVertIdx(vIdx int) int {
	sx, sy := env.symVertXY(vIdx%env.vw, vIdx/env.vw)
	return sy*env.vw + sx
}

func (env *borderEnv) enforceGridSymmetry(grid []int16) {
	if !env.hasGlobalSym {
		return
	}
	for cy := 0; cy < env.sh; cy++ {
		for cx := 0; cx < env.sw; cx++ {
			var canonical bool
			switch env.sym {
			case mapfmt.SymmetryMirrorX, mapfmt.SymmetryRot180:
				canonical = cx < env.sw/2
			case mapfmt.SymmetryMirrorY:
				canonical = cy < env.sh/2
			}
			if !canonical {
				continue
			}
			idx := cy*env.sw + cx
			if env.forbiddenCell != nil && env.forbiddenCell[idx] {
				continue
			}
			sIdx := env.symCellIdx(idx)
			grid[sIdx] = env.twinSec[grid[idx]]
		}
	}
}

// buildInitialRegions runs a smooth, transitive 8-neighbor terrain-barrier Dijkstra for G0
// and locks anchor pads around every HQ, Flag, and Factory (plus a 1-cell factory->seed spine).
func (env *borderEnv) buildInitialRegions(sectors []mapfmt.SectorSpec, factories []mapfmt.FactorySpec, grid []int16) {
	sw, sh := env.sw, env.sh
	n := sw * sh

	cellCost := make([]float64, n)
	for i := 0; i < n; i++ {
		switch {
		case env.cellWater[i]:
			cellCost[i] = 24.0
		case env.cellCliff[i]:
			cellCost[i] = 26.0
		case env.cellSteep[i]:
			cellCost[i] = 4.5
		default:
			cellCost[i] = 1.0
		}
	}

	dist := make([]float64, n)
	for i := range dist {
		dist[i] = math.Inf(1)
		grid[i] = -1
	}

	pq := make(typedMinHeap, 0, n/2)
	for _, s := range sectors {
		sc := env.seedCell[s.ID]
		dist[sc] = 0
		grid[sc] = int16(s.ID)
		pq.push(dijkNode{idx: sc, sectorID: int16(s.ID), dist: 0})
	}

	dirs8 := [8][2]int{
		{-1, 0}, {1, 0}, {0, -1}, {0, 1},
		{-1, -1}, {1, -1}, {-1, 1}, {1, 1},
	}
	dirLen := [8]float64{1, 1, 1, 1, math.Sqrt2, math.Sqrt2, math.Sqrt2, math.Sqrt2}

	for len(pq) > 0 {
		cur := pq.pop()
		if cur.dist > dist[cur.idx]+1e-9 || grid[cur.idx] != cur.sectorID {
			continue
		}
		cx, cy := cur.idx%sw, cur.idx/sw
		c0 := cellCost[cur.idx]
		r0 := env.cellRoad[cur.idx]
		for k, d := range dirs8 {
			nx, ny := cx+d[0], cy+d[1]
			if nx < 0 || nx >= sw || ny < 0 || ny >= sh {
				continue
			}
			ni := ny*sw + nx
			if env.forbiddenCell != nil && env.forbiddenCell[ni] {
				continue
			}
			step := dirLen[k] * 0.5 * (c0 + cellCost[ni])
			if r0 != env.cellRoad[ni] {
				step += 2.0
			}
			nd := cur.dist + step
			if nd+1e-9 < dist[ni] || (math.Abs(nd-dist[ni]) <= 1e-9 && cur.sectorID < grid[ni]) {
				dist[ni] = nd
				grid[ni] = cur.sectorID
				pq.push(dijkNode{idx: ni, sectorID: cur.sectorID, dist: nd})
			}
		}
	}

	for i := range grid {
		if env.forbiddenCell != nil && env.forbiddenCell[i] {
			grid[i] = -1
			continue
		}
		if grid[i] < 0 {
			grid[i] = int16(sectors[0].ID)
		}
	}

	// Lock seed pads around every HQ / Flag.
	seedRad := 4
	facRad := 3
	if minInt(sw, sh) < 128 {
		seedRad = 2
		facRad = 2
	}
	lockDist := make([]int, n)
	for i := range lockDist {
		lockDist[i] = 1 << 30
	}
	lockPad := func(cx, cy, rad int, sid int16) {
		for dy := -rad; dy <= rad; dy++ {
			ny := cy + dy
			if ny < 0 || ny >= sh {
				continue
			}
			for dx := -rad; dx <= rad; dx++ {
				nx := cx + dx
				if nx < 0 || nx >= sw {
					continue
				}
				idx := ny*sw + nx
				if env.forbiddenCell != nil && env.forbiddenCell[idx] {
					continue
				}
				d := maxInt(absInt(dx), absInt(dy))
				if d < lockDist[idx] {
					lockDist[idx] = d
					env.lockedOwner[idx] = sid
					grid[idx] = sid
				}
			}
		}
	}

	for _, s := range sectors {
		lockPad(env.seedX[s.ID], env.seedY[s.ID], seedRad, int16(s.ID))
	}
	if env.hasGlobalSym {
		env.enforceGridSymmetry(grid)
	}
	env.enforceContiguity(sectors, grid)
	if env.hasGlobalSym {
		env.enforceGridSymmetry(grid)
	}

	// Lock every Factory pad to its containing G0 sector + lock a 1-cell spine inside that sector
	// to the sector's seed so no junction collapse or seam A* can ever detach a factory from its flag.
	prev := make([]int, n)
	for _, fac := range factories {
		fx := clampInt(int(fac.Pos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
		fy := clampInt(int(fac.Pos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
		fIdx := fy*sw + fx
		sid := grid[fIdx]
		if sid < 0 || int(sid) > env.maxSecID || env.seedCell[sid] < 0 {
			continue
		}
		// Shortest 4-connected path inside sector `sid` from fIdx to seedCell[sid].
		target := env.seedCell[sid]
		for i := range prev {
			prev[i] = -1
		}
		q := env.bfsQueue[:0]
		q = append(q, fIdx)
		prev[fIdx] = fIdx
		found := fIdx == target
		for head := 0; head < len(q) && !found; head++ {
			cur := q[head]
			cx, cy := cur%sw, cur/sw
			for k := 0; k < 4; k++ {
				nx, ny := cx+cornerDX[k], cy+cornerDY[k]
				if nx < 0 || nx >= sw || ny < 0 || ny >= sh {
					continue
				}
				ni := ny*sw + nx
				if prev[ni] >= 0 || grid[ni] != sid {
					continue
				}
				prev[ni] = cur
				if ni == target {
					found = true
					break
				}
				q = append(q, ni)
			}
		}
		if !found {
			continue
		}
		lockPad(fx, fy, facRad, sid)
		for cur := target; ; cur = prev[cur] {
			if env.lockedOwner[cur] < 0 {
				env.lockedOwner[cur] = sid
			}
			if cur == fIdx {
				break
			}
		}
	}

	if env.hasGlobalSym {
		for idx := 0; idx < n; idx++ {
			if env.lockedOwner[idx] >= 0 {
				sIdx := env.symCellIdx(idx)
				if env.lockedOwner[sIdx] < 0 {
					env.lockedOwner[sIdx] = env.twinSec[env.lockedOwner[idx]]
				}
			}
		}
		env.enforceGridSymmetry(grid)
	}
}

func (env *borderEnv) enforceContiguity(sectors []mapfmt.SectorSpec, grid []int16) {
	sw, sh := env.sw, env.sh
	n := sw * sh
	keep := make([]bool, n)
	q := env.bfsQueue[:0]

	for _, s := range sectors {
		sc := env.seedCell[s.ID]
		if sc < 0 {
			continue
		}
		grid[sc] = int16(s.ID)
		keep[sc] = true
		q = append(q[:0], sc)
		for head := 0; head < len(q); head++ {
			cur := q[head]
			cx, cy := cur%sw, cur/sw
			for k := 0; k < 4; k++ {
				nx, ny := cx+cornerDX[k], cy+cornerDY[k]
				if nx >= 0 && nx < sw && ny >= 0 && ny < sh {
					ni := ny*sw + nx
					if !keep[ni] && grid[ni] == int16(s.ID) {
						keep[ni] = true
						q = append(q, ni)
					}
				}
			}
		}
	}

	q = q[:0]
	for i := 0; i < n; i++ {
		if !keep[i] {
			continue
		}
		cx, cy := i%sw, i/sw
		for k := 0; k < 4; k++ {
			nx, ny := cx+cornerDX[k], cy+cornerDY[k]
			if nx >= 0 && nx < sw && ny >= 0 && ny < sh && !keep[ny*sw+nx] {
				q = append(q, i)
				break
			}
		}
	}
	for head := 0; head < len(q); head++ {
		cur := q[head]
		sec := grid[cur]
		cx, cy := cur%sw, cur/sw
		for k := 0; k < 4; k++ {
			nx, ny := cx+cornerDX[k], cy+cornerDY[k]
			if nx >= 0 && nx < sw && ny >= 0 && ny < sh {
				ni := ny*sw + nx
				if env.forbiddenCell != nil && env.forbiddenCell[ni] {
					continue
				}
				if !keep[ni] {
					keep[ni] = true
					grid[ni] = sec
					q = append(q, ni)
				}
			}
		}
	}
}

func (env *borderEnv) isInteriorVert(v int) bool {
	vx, vy := v%env.vw, v/env.vw
	if vx <= 0 || vx >= env.sw || vy <= 0 || vy >= env.sh {
		return false
	}
	if env.hasHole {
		hb := env.holeBox
		if vx >= hb[0] && vx <= hb[2] && vy >= hb[1] && vy <= hb[3] {
			return false
		}
	}
	return true
}

// extractBoundaryGraph extracts all junctions and degree-2 boundary seams on the dual corner grid.
func (env *borderEnv) extractBoundaryGraph(grid []int16) (isJunction []bool, intDeg []uint8, seams []seamSpec) {
	sw, sh, vw, vh := env.sw, env.sh, env.vw, env.vh
	nv := vw * vh
	intDeg = env.intDegBuf
	isJunction = env.isJuncBuf
	for i := 0; i < nv; i++ {
		intDeg[i] = 0
		isJunction[i] = false
	}

	type bEdge struct {
		a, b       int
		secA, secB int16
	}
	edges := make([]bEdge, 0, (sw+sh)*4)
	vEdges := env.vertEdgeBuf

	addEdge := func(a, b int, s0, s1 int16) {
		if s0 > s1 {
			s0, s1 = s1, s0
		}
		ei := int32(len(edges))
		edges = append(edges, bEdge{a: a, b: b, secA: s0, secB: s1})
		vEdges[a*4+int(intDeg[a])] = ei
		vEdges[b*4+int(intDeg[b])] = ei
		intDeg[a]++
		intDeg[b]++
	}

	// Vertical interior cell borders
	for cy := 0; cy < sh; cy++ {
		for cx := 0; cx+1 < sw; cx++ {
			i0, i1 := cy*sw+cx, cy*sw+cx+1
			if env.forbiddenCell != nil && (env.forbiddenCell[i0] || env.forbiddenCell[i1]) {
				continue
			}
			s0, s1 := grid[i0], grid[i1]
			if s0 != s1 {
				addEdge(cy*vw+(cx+1), (cy+1)*vw+(cx+1), s0, s1)
			}
		}
	}
	// Horizontal interior cell borders
	for cy := 0; cy+1 < sh; cy++ {
		for cx := 0; cx < sw; cx++ {
			i0, i1 := cy*sw+cx, (cy+1)*sw+cx
			if env.forbiddenCell != nil && (env.forbiddenCell[i0] || env.forbiddenCell[i1]) {
				continue
			}
			s0, s1 := grid[i0], grid[i1]
			if s0 != s1 {
				addEdge((cy+1)*vw+cx, (cy+1)*vw+(cx+1), s0, s1)
			}
		}
	}

	for v := 0; v < nv; v++ {
		if intDeg[v] == 0 {
			continue
		}
		if env.isInteriorVert(v) {
			if intDeg[v] != 2 {
				isJunction[v] = true
			} else {
				e0, e1 := edges[vEdges[v*4]], edges[vEdges[v*4+1]]
				if e0.secA != e1.secA || e0.secB != e1.secB {
					isJunction[v] = true
				}
			}
		} else {
			isJunction[v] = true
		}
	}

	used := make([]bool, len(edges))
	other := func(e bEdge, v int) int {
		if e.a == v {
			return e.b
		}
		return e.a
	}

	// 1. Open seams between junctions.
	for v := 0; v < nv; v++ {
		if !isJunction[v] {
			continue
		}
		degV := int(intDeg[v])
		for slot := 0; slot < degV; slot++ {
			ei := int(vEdges[v*4+slot])
			if used[ei] {
				continue
			}
			used[ei] = true
			e0 := edges[ei]
			pts := []int{v}
			cur := other(e0, v)
			pts = append(pts, cur)
			for !isJunction[cur] {
				nextEI := -1
				degC := int(intDeg[cur])
				for cs := 0; cs < degC; cs++ {
					cand := int(vEdges[cur*4+cs])
					if !used[cand] {
						nextEI = cand
						break
					}
				}
				if nextEI < 0 {
					break
				}
				used[nextEI] = true
				cur = other(edges[nextEI], cur)
				pts = append(pts, cur)
			}
			u, w := pts[0], pts[len(pts)-1]
			if u > w {
				for i, j := 0, len(pts)-1; i < j; i, j = i+1, j-1 {
					pts[i], pts[j] = pts[j], pts[i]
				}
				u, w = w, u
			}
			seams = append(seams, seamSpec{
				id:     len(seams),
				u:      u,
				w:      w,
				secA:   e0.secA,
				secB:   e0.secB,
				pts:    pts,
				closed: false,
			})
		}
	}

	// 2. Closed enclave loops (rare).
	for ei, e0 := range edges {
		if used[ei] {
			continue
		}
		used[ei] = true
		pts := []int{e0.a, e0.b}
		cur := e0.b
		for {
			nextEI := -1
			degC := int(intDeg[cur])
			for cs := 0; cs < degC; cs++ {
				cand := int(vEdges[cur*4+cs])
				if !used[cand] {
					nextEI = cand
					break
				}
			}
			if nextEI < 0 {
				break
			}
			used[nextEI] = true
			cur = other(edges[nextEI], cur)
			pts = append(pts, cur)
		}
		seams = append(seams, seamSpec{
			id:     len(seams),
			u:      pts[0],
			w:      pts[len(pts)-1],
			secA:   e0.secA,
			secB:   e0.secB,
			pts:    pts,
			closed: true,
		})
	}

	return isJunction, intDeg, seams
}

// collapseAndAlignJunctions merges nearby 3-way junctions where 4 zones come close into single clean
// 4-way '+' cross-junctions, expels junctions from road interiors, and aligns near-axis flat-land junctions.
func (env *borderEnv) collapseAndAlignJunctions(grid []int16) {
	collapseMaxDist := float64(clampInt(minInt(env.sw, env.sh)/10, 10, 54))
	failedPairs := make(map[[2]int]bool)

	for iter := 0; iter < 36; iter++ {
		_, _, seams := env.extractBoundaryGraph(grid)

		bestIdx := -1
		bestDist := 1e18
		for i, sm := range seams {
			if sm.closed || !env.isInteriorVert(sm.u) || !env.isInteriorVert(sm.w) || sm.u == sm.w {
				continue
			}
			key := [2]int{sm.u, sm.w}
			if failedPairs[key] {
				continue
			}
			ux, uy := sm.u%env.vw, sm.u/env.vw
			wx, wy := sm.w%env.vw, sm.w/env.vw
			d := math.Hypot(float64(ux-wx), float64(uy-wy))
			if d > collapseMaxDist || float64(len(sm.pts)-1) > collapseMaxDist*1.55 {
				continue
			}
			if d < bestDist {
				bestDist = d
				bestIdx = i
			}
		}
		if bestIdx < 0 {
			break
		}

		target := seams[bestIdx]
		farVerts := collectFarJunctions(seams, target.u, target.w)

		collapsed := false
		for _, pad := range []int{11, 8, 14, 6} {
			if env.reanchorAroundVerts(grid, target.u, target.w, pad, farVerts, true) {
				collapsed = true
				break
			}
		}
		if !collapsed {
			failedPairs[[2]int{target.u, target.w}] = true
			if env.hasGlobalSym {
				su, sw := env.symVertIdx(target.u), env.symVertIdx(target.w)
				if su > sw {
					su, sw = sw, su
				}
				failedPairs[[2]int{su, sw}] = true
			}
		}
	}

	env.nudgeSingleJunctions(grid)
}

func (env *borderEnv) nudgeSingleJunctions(grid []int16) {
	isJunc, _, seams := env.extractBoundaryGraph(grid)
	visited := make(map[int]bool)

	// Collect deterministic list of interior junctions.
	var juncs []int
	for v, ok := range isJunc {
		if ok && env.isInteriorVert(v) {
			juncs = append(juncs, v)
		}
	}

	for _, v := range juncs {
		if visited[v] {
			continue
		}
		farVerts := collectFarJunctions(seams, v, v)
		inRoad := env.vertRoadCnt[v] >= 3
		nearAlign := false
		if !env.vertShoreOrCliff[v] {
			vx, vy := v%env.vw, v/env.vw
			for _, fv := range farVerts {
				fx, fy := fv%env.vw, fv/env.vw
				adx, ady := absInt(vx-fx), absInt(vy-fy)
				if (adx >= 1 && adx <= 11 && ady >= 16) || (ady >= 1 && ady <= 11 && adx >= 16) {
					nearAlign = true
					break
				}
			}
		}
		if !inRoad && !nearAlign {
			continue
		}
		visited[v] = true
		if env.hasGlobalSym {
			visited[env.symVertIdx(v)] = true
		}
		for _, pad := range []int{10, 7} {
			if env.reanchorAroundVerts(grid, v, v, pad, farVerts, inRoad) {
				break
			}
		}
	}
}

func collectFarJunctions(seams []seamSpec, u, w int) []int {
	var out []int
	for _, sm := range seams {
		if sm.closed {
			continue
		}
		if (sm.u == u && sm.w == w) || (sm.u == w && sm.w == u) {
			continue
		}
		if sm.u == u || sm.u == w {
			out = append(out, sm.w)
		} else if sm.w == u || sm.w == w {
			out = append(out, sm.u)
		}
	}
	return out
}

// reanchorAroundVerts opens a clean cell window Box=[cx0..cx1-1]x[cy0..cy1-1] around (v1, v2),
// chooses ONE optimal junction J* inside Box (strictly outside road interiors, snapped to cliffs/shores/road
// shoulders or orthogonally aligned with farVerts), routes k in {3,4} disjoint spokes to ∂Box, and commits.
func (env *borderEnv) reanchorAroundVerts(grid []int16, v1, v2, pad int, farVerts []int, forceMove bool) bool {
	sw, sh, vw := env.sw, env.sh, env.vw
	x1, y1 := v1%vw, v1/vw
	x2, y2 := v2%vw, v2/vw

	cx0 := clampInt(minInt(x1, x2)-pad, 1, sw-3)
	cx1 := clampInt(maxInt(x1, x2)+pad, cx0+6, sw-1)
	cy0 := clampInt(minInt(y1, y2)-pad, 1, sh-3)
	cy1 := clampInt(maxInt(y1, y2)+pad, cy0+6, sh-1)
	if cx1 >= sw || cy1 >= sh || cx1-cx0 < 6 || cy1-cy0 < 6 {
		return false
	}

	// If global symmetry is active, check if Box overlaps its symmetric twin Box.
	selfSym := false
	if env.hasGlobalSym {
		sx0, sy0 := env.symVertXY(cx1, cy1)
		sx1, sy1 := env.symVertXY(cx0, cy0)
		if sx0 > sx1 {
			sx0, sx1 = sx1, sx0
		}
		if sy0 > sy1 {
			sy0, sy1 = sy1, sy0
		}
		overlaps := !(cx1 <= sx0 || sx1 <= cx0 || cy1 <= sy0 || sy1 <= cy0)
		if overlaps {
			// Snap Box to be exact self-symmetric around the symmetry axis/center.
			switch env.sym {
			case mapfmt.SymmetryRot180:
				hx := maxInt(absInt(sw/2-cx0), absInt(cx1-sw/2))
				hy := maxInt(absInt(sh/2-cy0), absInt(cy1-sh/2))
				cx0, cx1 = sw/2-hx, sw/2+hx
				cy0, cy1 = sh/2-hy, sh/2+hy
			case mapfmt.SymmetryMirrorX:
				hx := maxInt(absInt(sw/2-cx0), absInt(cx1-sw/2))
				cx0, cx1 = sw/2-hx, sw/2+hx
			case mapfmt.SymmetryMirrorY:
				hy := maxInt(absInt(sh/2-cy0), absInt(cy1-sh/2))
				cy0, cy1 = sh/2-hy, sh/2+hy
			}
			if cx0 < 1 || cx1 >= sw || cy0 < 1 || cy1 >= sh {
				return false
			}
			selfSym = true
		}
	}

	// Expand sides slightly (up to 3 steps) if any of the 4 Box corners sits on a perimeter sector transition.
	cornersClean := func(x0, x1, y0, y1 int) bool {
		if grid[(y0-1)*sw+x0] != grid[y0*sw+(x0-1)] {
			return false
		}
		if grid[(y0-1)*sw+(x1-1)] != grid[y0*sw+x1] {
			return false
		}
		if grid[(y1-1)*sw+x1] != grid[y1*sw+(x1-1)] {
			return false
		}
		if grid[y1*sw+x0] != grid[(y1-1)*sw+(x0-1)] {
			return false
		}
		return true
	}
	for adjust := 0; adjust < 3 && !cornersClean(cx0, cx1, cy0, cy1); adjust++ {
		if selfSym {
			if cx0 > 1 && cx1 < sw-1 && cy0 > 1 && cy1 < sh-1 {
				cx0--
				cx1++
				cy0--
				cy1++
			} else {
				break
			}
		} else {
			if grid[(cy0-1)*sw+cx0] != grid[cy0*sw+(cx0-1)] && cx0 > 1 {
				cx0--
			}
			if grid[(cy0-1)*sw+(cx1-1)] != grid[cy0*sw+cx1] && cx1 < sw-1 {
				cx1++
			}
			if grid[(cy1-1)*sw+cx1] != grid[cy1*sw+(cx1-1)] && cy1 < sh-1 {
				cy1++
			}
			if grid[cy1*sw+cx0] != grid[(cy1-1)*sw+(cx0-1)] && cy0 > 1 {
				cy0--
			}
		}
	}
	if !cornersClean(cx0, cx1, cy0, cy1) {
		return false
	}

	// Re-check overlap after corner expansion for non-selfSym boxes.
	if env.hasGlobalSym && !selfSym {
		sx0, sy0 := env.symVertXY(cx1, cy1)
		sx1, sy1 := env.symVertXY(cx0, cy0)
		if sx0 > sx1 {
			sx0, sx1 = sx1, sx0
		}
		if sy0 > sy1 {
			sy0, sy1 = sy1, sy0
		}
		if !(cx1 <= sx0 || sx1 <= cx0 || cy1 <= sy0 || sy1 <= cy0) {
			return false
		}
	}

	// Never disturb locked HQ / Flag / Factory pads or forbidden hole cells.
	for cy := cy0; cy < cy1; cy++ {
		for cx := cx0; cx < cx1; cx++ {
			idx := cy*sw + cx
			if env.lockedOwner[idx] >= 0 || (env.forbiddenCell != nil && env.forbiddenCell[idx]) {
				return false
			}
		}
	}

	// Build clockwise perimeter slot list around ∂Box.
	type perimSlot struct {
		extSec      int16
		inX, inY    int
		startVX     int
		startVY     int
		inwardVX    int
		inwardVY    int
	}
	bw, bh := cx1-cx0, cy1-cy0
	slots := make([]perimSlot, 0, 2*(bw+bh))
	// Top: left -> right
	for cx := cx0; cx < cx1; cx++ {
		slots = append(slots, perimSlot{
			extSec: grid[(cy0-1)*sw+cx], inX: cx, inY: cy0,
			startVX: cx, startVY: cy0, inwardVX: cx, inwardVY: cy0 + 1,
		})
	}
	// Right: top -> bottom
	for cy := cy0; cy < cy1; cy++ {
		slots = append(slots, perimSlot{
			extSec: grid[cy*sw+cx1], inX: cx1 - 1, inY: cy,
			startVX: cx1, startVY: cy, inwardVX: cx1 - 1, inwardVY: cy,
		})
	}
	// Bottom: right -> left
	for cx := cx1 - 1; cx >= cx0; cx-- {
		slots = append(slots, perimSlot{
			extSec: grid[cy1*sw+cx], inX: cx, inY: cy1 - 1,
			startVX: cx + 1, startVY: cy1, inwardVX: cx + 1, inwardVY: cy1 - 1,
		})
	}
	// Left: bottom -> top
	for cy := cy1 - 1; cy >= cy0; cy-- {
		slots = append(slots, perimSlot{
			extSec: grid[cy*sw+(cx0-1)], inX: cx0, inY: cy,
			startVX: cx0, startVY: cy + 1, inwardVX: cx0 + 1, inwardVY: cy + 1,
		})
	}

	var exits []boxExitPt
	m := len(slots)
	for t := 0; t < m; t++ {
		prev := slots[(t-1+m)%m]
		cur := slots[t]
		if cur.extSec != prev.extSec {
			// Transition corner must not be one of the 4 Box corners.
			if (cur.startVX == cx0 || cur.startVX == cx1) && (cur.startVY == cy0 || cur.startVY == cy1) {
				return false
			}
			exits = append(exits, boxExitPt{
				vx: cur.startVX, vy: cur.startVY,
				ix: cur.inwardVX, iy: cur.inwardVY,
				secCW: cur.extSec,
			})
		}
	}

	k := len(exits)
	if k != 3 && k != 4 {
		return false
	}
	// Require all k sectors around ∂Box to be distinct and all inward vertices distinct.
	for i := 0; i < k; i++ {
		for j := i + 1; j < k; j++ {
			if exits[i].secCW == exits[j].secCW {
				return false
			}
			if exits[i].ix == exits[j].ix && exits[i].iy == exits[j].iy {
				return false
			}
		}
	}

	midX := 0.5 * float64(x1+x2)
	midY := 0.5 * float64(y1+y2)

	scoreJunc := func(jx, jy int) (float64, bool) {
		vIdx := jy*vw + jx
		if env.vertRoadCnt[vIdx] >= 3 {
			return 0, false
		}
		if env.vertRoadCnt[vIdx] == 2 && !env.vertRoadShoulder[vIdx] {
			return 0, false // diagonal road pinch
		}
		// Keep J* at least 1 cell away from inward exit targets unless exact match isn't conflicting.
		sc := 0.10 * math.Hypot(float64(jx)-midX, float64(jy)-midY)
		if env.vertShoreOrCliff[vIdx] {
			sc -= 16.0
		} else if env.vertRoadShoulder[vIdx] {
			sc -= 9.5
		}
		for _, fv := range farVerts {
			fx, fy := fv%vw, fv/vw
			dAlign := minInt(absInt(jx-fx), absInt(jy-fy))
			sc += 0.42 * float64(dAlign)
			if dAlign == 0 {
				sc -= 2.2
			}
		}
		for _, ex := range exits {
			sc += 0.12 * float64(minInt(absInt(jx-ex.vx), absInt(jy-ex.vy)))
		}
		return sc, true
	}

	type candJ struct {
		jx, jy int
		score  float64
	}
	var cands []candJ

	if selfSym {
		switch env.sym {
		case mapfmt.SymmetryRot180:
			jx, jy := sw/2, sh/2
			if jx >= cx0+2 && jx <= cx1-2 && jy >= cy0+2 && jy <= cy1-2 {
				if sc, ok := scoreJunc(jx, jy); ok {
					cands = append(cands, candJ{jx, jy, sc})
				}
			}
		case mapfmt.SymmetryMirrorX:
			jx := sw / 2
			if jx >= cx0+2 && jx <= cx1-2 {
				for jy := cy0 + 2; jy <= cy1-2; jy++ {
					if sc, ok := scoreJunc(jx, jy); ok {
						cands = append(cands, candJ{jx, jy, sc})
					}
				}
			}
		case mapfmt.SymmetryMirrorY:
			jy := sh / 2
			if jy >= cy0+2 && jy <= cy1-2 {
				for jx := cx0 + 2; jx <= cx1-2; jx++ {
					if sc, ok := scoreJunc(jx, jy); ok {
						cands = append(cands, candJ{jx, jy, sc})
					}
				}
			}
		}
	} else {
		for jy := cy0 + 2; jy <= cy1-2; jy++ {
			for jx := cx0 + 2; jx <= cx1-2; jx++ {
				if sc, ok := scoreJunc(jx, jy); ok {
					cands = append(cands, candJ{jx, jy, sc})
				}
			}
		}
	}

	if len(cands) == 0 {
		return false
	}
	sort.Slice(cands, func(i, j int) bool {
		if math.Abs(cands[i].score-cands[j].score) > 1e-9 {
			return cands[i].score < cands[j].score
		}
		if cands[i].jy != cands[j].jy {
			return cands[i].jy < cands[j].jy
		}
		return cands[i].jx < cands[j].jx
	})
	if len(cands) > 4 {
		cands = cands[:4]
	}

	// Build candidate clockwise direction tuples (0=N, 1=E, 2=S, 3=W).
	var baseTuples [][]int
	if k == 4 {
		baseTuples = [][]int{{0, 1, 2, 3}, {1, 2, 3, 0}, {2, 3, 0, 1}, {3, 0, 1, 2}}
	} else {
		base3 := [4][3]int{{0, 1, 2}, {0, 1, 3}, {0, 2, 3}, {1, 2, 3}}
		for _, b3 := range base3 {
			baseTuples = append(baseTuples,
				[]int{b3[0], b3[1], b3[2]},
				[]int{b3[1], b3[2], b3[0]},
				[]int{b3[2], b3[0], b3[1]},
			)
		}
	}

	bvw, bvh := bw+1, bh+1
	usedVert := make([]bool, bvw*bvh)
	boxHEdg := make([]bool, bw*bvh)
	boxVEdg := make([]bool, bvw*bh)
	boxGrid := make([]int16, bw*bh)

	markSpokeEdge := func(ax, ay, bx, by int) {
		if ay == by {
			mx := minInt(ax, bx) - cx0
			my := ay - cy0
			boxHEdg[my*bw+mx] = true
		} else {
			mx := ax - cx0
			my := minInt(ay, by) - cy0
			boxVEdg[my*bvw+mx] = true
		}
	}

	for _, cand := range cands {
		if v1 == v2 && !forceMove && cand.jx == x1 && cand.jy == y1 {
			return false
		}
		// Rank direction tuples by angular match to exits.
		type scoredTuple struct {
			dirs []int
			cost int
		}
		var tuples []scoredTuple
		for _, td := range baseTuples {
			c := 0
			for i := 0; i < k; i++ {
				sx := cand.jx + cornerDX[td[i]]
				sy := cand.jy + cornerDY[td[i]]
				c += absInt(exits[i].ix-sx) + absInt(exits[i].iy-sy)
			}
			tuples = append(tuples, scoredTuple{dirs: td, cost: c})
		}
		sort.Slice(tuples, func(i, j int) bool { return tuples[i].cost < tuples[j].cost })
		if len(tuples) > 4 {
			tuples = tuples[:4]
		}

		for _, tup := range tuples {
			for i := range usedVert {
				usedVert[i] = false
			}
			for i := range boxHEdg {
				boxHEdg[i] = false
			}
			for i := range boxVEdg {
				boxVEdg[i] = false
			}

			jLocal := (cand.jy-cy0)*bvw + (cand.jx - cx0)
			usedVert[jLocal] = true

			// Reserve initial step vertices and inward target vertices.
			validStarts := true
			startPts := make([][2]int, k)
			for i := 0; i < k; i++ {
				sx := cand.jx + cornerDX[tup.dirs[i]]
				sy := cand.jy + cornerDY[tup.dirs[i]]
				if sx < cx0+1 || sx > cx1-1 || sy < cy0+1 || sy > cy1-1 {
					validStarts = false
					break
				}
				startPts[i] = [2]int{sx, sy}
			}
			if !validStarts {
				continue
			}

			allSpokesOK := true
			spokes := make([][][2]int, k)

			if selfSym && env.sym == mapfmt.SymmetryRot180 && k == 4 {
				// Route spoke 0 & 1 and generate spoke 2 & 3 by exact 180-degree rotation!
				for i := 0; i < 2; i++ {
					mate := i + 2
					// Verify exits[mate] is exact rot180 of exits[i].
					rx, ry := env.symVertXY(exits[i].vx, exits[i].vy)
					if rx != exits[mate].vx || ry != exits[mate].vy {
						allSpokesOK = false
						break
					}
					path := env.routeBoxSpoke(cx0, cx1, cy0, cy1, startPts[i], tup.dirs[i], [2]int{exits[i].ix, exits[i].iy}, usedVert, startPts, exits, i, true)
					if path == nil {
						allSpokesOK = false
						break
					}
					spokes[i] = path
					rPath := make([][2]int, len(path))
					for pi, pt := range path {
						ux, uy := env.symVertXY(pt[0], pt[1])
						if usedVert[(uy-cy0)*bvw+(ux-cx0)] {
							allSpokesOK = false
							break
						}
						rPath[pi] = [2]int{ux, uy}
					}
					if !allSpokesOK {
						break
					}
					spokes[mate] = rPath
					for _, pt := range path {
						usedVert[(pt[1]-cy0)*bvw+(pt[0]-cx0)] = true
					}
					for _, pt := range rPath {
						usedVert[(pt[1]-cy0)*bvw+(pt[0]-cx0)] = true
					}
				}
			} else if selfSym {
				// For mirror-x / mirror-y self-symmetric boxes, skip complex partial mirroring unless regular.
				allSpokesOK = false
			} else {
				for i := 0; i < k; i++ {
					path := env.routeBoxSpoke(cx0, cx1, cy0, cy1, startPts[i], tup.dirs[i], [2]int{exits[i].ix, exits[i].iy}, usedVert, startPts, exits, i, false)
					if path == nil {
						allSpokesOK = false
						break
					}
					spokes[i] = path
					for _, pt := range path {
						usedVert[(pt[1]-cy0)*bvw+(pt[0]-cx0)] = true
					}
				}
			}
			if !allSpokesOK {
				continue
			}

			// Mark all spoke segments as walls inside Box.
			for i := 0; i < k; i++ {
				markSpokeEdge(cand.jx, cand.jy, spokes[i][0][0], spokes[i][0][1])
				for p := 0; p+1 < len(spokes[i]); p++ {
					markSpokeEdge(spokes[i][p][0], spokes[i][p][1], spokes[i][p+1][0], spokes[i][p+1][1])
				}
				last := spokes[i][len(spokes[i])-1]
				markSpokeEdge(last[0], last[1], exits[i].vx, exits[i].vy)
			}

			// Flood-fill Box cells from ∂Box perimeter slots.
			for i := range boxGrid {
				boxGrid[i] = -1
			}
			q := env.bfsQueue[:0]
			conflict := false
			for _, sl := range slots {
				li := (sl.inY-cy0)*bw + (sl.inX - cx0)
				if boxGrid[li] >= 0 && boxGrid[li] != sl.extSec {
					conflict = true
					break
				}
				if boxGrid[li] < 0 {
					boxGrid[li] = sl.extSec
					q = append(q, li)
				}
			}
			if conflict {
				continue
			}
			for head := 0; head < len(q); head++ {
				cur := q[head]
				lx, ly := cur%bw, cur/bw
				sec := boxGrid[cur]
				// N
				if ly > 0 && !boxHEdg[ly*bw+lx] && boxGrid[(ly-1)*bw+lx] < 0 {
					boxGrid[(ly-1)*bw+lx] = sec
					q = append(q, (ly-1)*bw+lx)
				}
				// S
				if ly+1 < bh && !boxHEdg[(ly+1)*bw+lx] && boxGrid[(ly+1)*bw+lx] < 0 {
					boxGrid[(ly+1)*bw+lx] = sec
					q = append(q, (ly+1)*bw+lx)
				}
				// W
				if lx > 0 && !boxVEdg[ly*bvw+lx] && boxGrid[ly*bw+(lx-1)] < 0 {
					boxGrid[ly*bw+(lx-1)] = sec
					q = append(q, ly*bw+(lx-1))
				}
				// E
				if lx+1 < bw && !boxVEdg[ly*bvw+(lx+1)] && boxGrid[ly*bw+(lx+1)] < 0 {
					boxGrid[ly*bw+(lx+1)] = sec
					q = append(q, ly*bw+(lx+1))
				}
			}
			filledAll := true
			for _, s := range boxGrid {
				if s < 0 {
					filledAll = false
					break
				}
			}
			if !filledAll {
				continue
			}

			// Tentatively apply boxGrid (and symmetric twin if applicable) and verify global 4-connectivity!
			backup := make([]int16, bw*bh)
			for ly := 0; ly < bh; ly++ {
				for lx := 0; lx < bw; lx++ {
					gi := (cy0+ly)*sw + (cx0 + lx)
					backup[ly*bw+lx] = grid[gi]
					grid[gi] = boxGrid[ly*bw+lx]
				}
			}
			var symBackup []int16
			if env.hasGlobalSym && !selfSym {
				symBackup = make([]int16, bw*bh)
				for ly := 0; ly < bh; ly++ {
					for lx := 0; lx < bw; lx++ {
						gi := (cy0+ly)*sw + (cx0 + lx)
						sgi := env.symCellIdx(gi)
						symBackup[ly*bw+lx] = grid[sgi]
						grid[sgi] = env.twinSec[grid[gi]]
					}
				}
			}

			var checkSecs []int16
			for _, ex := range exits {
				checkSecs = append(checkSecs, ex.secCW)
				if env.hasGlobalSym && !selfSym {
					checkSecs = append(checkSecs, env.twinSec[ex.secCW])
				}
			}
			if env.sectorsRemainConnected(grid, checkSecs) {
				return true
			}

			// Rollback if any sector got pinched.
			for ly := 0; ly < bh; ly++ {
				for lx := 0; lx < bw; lx++ {
					gi := (cy0+ly)*sw + (cx0 + lx)
					grid[gi] = backup[ly*bw+lx]
					if symBackup != nil {
						sgi := env.symCellIdx(gi)
						grid[sgi] = symBackup[ly*bw+lx]
					}
				}
			}
		}
	}
	return false
}

func (env *borderEnv) routeBoxSpoke(
	cx0, cx1, cy0, cy1 int,
	start [2]int,
	initDir int,
	goal [2]int,
	usedVert []bool,
	startPts [][2]int,
	exits []boxExitPt,
	spokeIdx int,
	avoidRot180Self bool,
) [][2]int {
	bw, bh := cx1-cx0, cy1-cy0
	bvw, bvh := bw+1, bh+1

	blocked := make([]bool, bvw*bvh)
	copy(blocked, usedVert)
	for j := range startPts {
		if j == spokeIdx {
			continue
		}
		sx, sy := startPts[j][0], startPts[j][1]
		blocked[(sy-cy0)*bvw+(sx-cx0)] = true
		ix, iy := exits[j].ix, exits[j].iy
		blocked[(iy-cy0)*bvw+(ix-cx0)] = true
	}
	sLoc := (start[1]-cy0)*bvw + (start[0] - cx0)
	gLoc := (goal[1]-cy0)*bvw + (goal[0] - cx0)
	if usedVert[sLoc] || usedVert[gLoc] {
		return nil
	}
	if avoidRot180Self {
		rsx, rsy := env.symVertXY(start[0], start[1])
		if rsx == start[0] && rsy == start[1] {
			return nil
		}
	}
	if start == goal {
		return [][2]int{start}
	}
	blocked[sLoc] = false
	blocked[gLoc] = false

	nStates := bvw * bvh * 4
	gCost := make([]float64, nStates)
	par := make([]int, nStates)
	for i := range gCost {
		gCost[i] = math.Inf(1)
		par[i] = -1
	}

	initState := sLoc*4 + initDir
	gCost[initState] = 0
	var pq astarMinHeap
	h0 := float64(absInt(start[0]-goal[0])+absInt(start[1]-goal[1])) * 0.25
	pq.push(astarNode{state: int32(initState), g: 0, f: h0})

	bestGoalState := -1
	for len(pq) > 0 {
		cur := pq.pop()
		st := int(cur.state)
		if cur.g > gCost[st]+1e-9 {
			continue
		}
		vLoc, dir := st>>2, st&3
		if vLoc == gLoc {
			bestGoalState = st
			break
		}
		lx, ly := vLoc%bvw, vLoc/bvw
		vx, vy := cx0+lx, cy0+ly

		for nd := 0; nd < 4; nd++ {
			if nd == (dir ^ 2) {
				continue
			}
			nx, ny := vx+cornerDX[nd], vy+cornerDY[nd]
			if nx < cx0+1 || nx > cx1-1 || ny < cy0+1 || ny > cy1-1 {
				continue
			}
			nLoc := (ny-cy0)*bvw + (nx - cx0)
			if blocked[nLoc] {
				continue
			}
			if avoidRot180Self {
				rx, ry := env.symVertXY(nx, ny)
				if rx == nx && ry == ny {
					continue
				}
			}
			var kind uint8
			if nd == 1 || nd == 3 {
				kind = env.hEdgeKind[vy*env.sw+minInt(vx, nx)]
			} else {
				kind = env.vEdgeKind[minInt(vy, ny)*env.vw+vx]
			}
			step := edgeStepCost(kind)
			turn := 0.0
			if nd != dir {
				turn = 4.5
				if isFeatureEdgeKind(kind) {
					turn = 0.4
				}
			}
			ng := cur.g + step + turn
			nst := nLoc*4 + nd
			if ng+1e-9 < gCost[nst] {
				gCost[nst] = ng
				par[nst] = st
				heur := float64(absInt(nx-goal[0])+absInt(ny-goal[1])) * 0.25
				pq.push(astarNode{state: int32(nst), g: ng, f: ng + heur})
			}
		}
	}

	if bestGoalState < 0 {
		return nil
	}
	var rev [][2]int
	for st := bestGoalState; st >= 0; st = par[st] {
		vLoc := st >> 2
		rev = append(rev, [2]int{cx0 + vLoc%bvw, cy0 + vLoc/bvw})
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	rev = eraseLoops2D(rev)
	if avoidRot180Self {
		seen := make(map[[2]int]bool, len(rev))
		for _, p := range rev {
			rp := [2]int{env.sw - p[0], env.sh - p[1]}
			if seen[rp] || rp == p {
				return nil
			}
			seen[p] = true
		}
	}
	return rev
}

func eraseLoops2D(pts [][2]int) [][2]int {
	out := make([][2]int, 0, len(pts))
	pos := make(map[[2]int]int, len(pts))
	for _, p := range pts {
		if idx, ok := pos[p]; ok {
			for k := idx + 1; k < len(out); k++ {
				delete(pos, out[k])
			}
			out = out[:idx+1]
		} else {
			pos[p] = len(out)
			out = append(out, p)
		}
	}
	return out
}

func eraseLoops1D(pts []int) []int {
	out := make([]int, 0, len(pts))
	pos := make(map[int]int, len(pts))
	for _, p := range pts {
		if idx, ok := pos[p]; ok {
			for k := idx + 1; k < len(out); k++ {
				delete(pos, out[k])
			}
			out = out[:idx+1]
		} else {
			pos[p] = len(out)
			out = append(out, p)
		}
	}
	return out
}

func (env *borderEnv) sectorsRemainConnected(grid []int16, secs []int16) bool {
	sw, sh := env.sw, env.sh
	n := sw * sh

	var uniq []int16
	for _, s := range secs {
		if s < 0 || int(s) > env.maxSecID {
			continue
		}
		dup := false
		for _, u := range uniq {
			if u == s {
				dup = true
				break
			}
		}
		if !dup {
			uniq = append(uniq, s)
		}
	}
	if len(uniq) == 0 {
		return true
	}

	want := make([]int, env.maxSecID+1)
	check := make([]bool, env.maxSecID+1)
	for _, s := range uniq {
		check[s] = true
	}
	for i, s := range grid {
		if env.lockedOwner[i] >= 0 && env.lockedOwner[i] != s {
			return false
		}
		if s >= 0 && int(s) <= env.maxSecID && check[s] {
			want[s]++
		}
	}

	env.curCellGen++
	if env.curCellGen == 0 {
		for i := 0; i < n; i++ {
			env.cellGen[i] = 0
		}
		env.curCellGen = 1
	}
	gen := env.curCellGen
	q := env.bfsQueue[:0]
	for _, s := range uniq {
		sc := env.seedCell[s]
		if sc < 0 || grid[sc] != s {
			return false
		}
		env.cellGen[sc] = gen
		q = append(q[:0], sc)
		got := 1
		for head := 0; head < len(q); head++ {
			cur := q[head]
			cx, cy := cur%sw, cur/sw
			for d := 0; d < 4; d++ {
				nx, ny := cx+cornerDX[d], cy+cornerDY[d]
				if nx >= 0 && nx < sw && ny >= 0 && ny < sh {
					ni := ny*sw + nx
					if env.cellGen[ni] != gen && grid[ni] == s {
						env.cellGen[ni] = gen
						got++
						q = append(q, ni)
					}
				}
			}
		}
		if got != want[s] {
			return false
		}
	}
	return true
}

type boxExitPt struct {
	vx, vy int
	ix, iy int
	secCW  int16
}

// routeAllSeams optimizes every boundary seam in deterministic order using turn-penalized
// rectilinear + feature-snapping A* while keeping all junctions pinned.
func (env *borderEnv) routeAllSeams(grid []int16) {
	isJunc, _, seams := env.extractBoundaryGraph(grid)
	if len(seams) == 0 {
		return
	}

	// Route longer seams first so major territory dividers establish clean straight lines.
	order := make([]int, len(seams))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool {
		a, b := seams[order[i]], seams[order[j]]
		if a.closed != b.closed {
			return !a.closed
		}
		if len(a.pts) != len(b.pts) {
			return len(a.pts) > len(b.pts)
		}
		if a.secA != b.secA {
			return a.secA < b.secA
		}
		if a.secB != b.secB {
			return a.secB < b.secB
		}
		if a.u != b.u {
			return a.u < b.u
		}
		return a.w < b.w
	})

	type seamKey struct {
		u, w       int
		secA, secB int16
	}
	makeKey := func(u, w int, s0, s1 int16) seamKey {
		if u > w {
			u, w = w, u
		}
		if s0 > s1 {
			s0, s1 = s1, s0
		}
		return seamKey{u: u, w: w, secA: s0, secB: s1}
	}
	done := make(map[seamKey]bool, len(seams)*2)

	for _, idx := range order {
		sm := seams[idx]
		if sm.closed || len(sm.pts) <= 2 {
			continue
		}
		k := makeKey(sm.u, sm.w, sm.secA, sm.secB)
		if done[k] {
			continue
		}
		done[k] = true
		if env.hasGlobalSym {
			tk := makeKey(env.symVertIdx(sm.u), env.symVertIdx(sm.w), env.twinSec[sm.secA], env.twinSec[sm.secB])
			done[tk] = true
		}
		// Refresh current seam's exact trace in case an adjacent seam shifted cells inside Domain
		// (endpoints u and w remain pinned unless a map-border endpoint slid, which doesn't affect interior junctions).
		curJunc, _, curSeams := env.extractBoundaryGraph(grid)
		matched := -1
		for ci, cs := range curSeams {
			if !cs.closed && cs.secA == sm.secA && cs.secB == sm.secB {
				if (cs.u == sm.u && cs.w == sm.w) ||
					(!env.isInteriorVert(sm.u) && cs.w == sm.w) ||
					(!env.isInteriorVert(sm.w) && cs.u == sm.u) ||
					(!env.isInteriorVert(sm.u) && !env.isInteriorVert(sm.w)) {
					matched = ci
					break
				}
			}
		}
		if matched < 0 {
			continue
		}
		_ = isJunc
		env.routeSingleSeam(grid, curSeams[matched], curJunc, curSeams)
	}
}

func (env *borderEnv) markUnitEdge(v0, v1 int, sliceH, sliceV []bool, val bool) {
	x0, y0 := v0%env.vw, v0/env.vw
	x1, y1 := v1%env.vw, v1/env.vw
	if y0 == y1 {
		sliceH[y0*env.sw+minInt(x0, x1)] = val
	} else {
		sliceV[minInt(y0, y1)*env.vw+x0] = val
	}
}

func (env *borderEnv) isUnitEdgeMarked(v0, v1 int, sliceH, sliceV []bool) bool {
	x0, y0 := v0%env.vw, v0/env.vw
	x1, y1 := v1%env.vw, v1/env.vw
	if y0 == y1 {
		return sliceH[y0*env.sw+minInt(x0, x1)]
	}
	return sliceV[minInt(y0, y1)*env.vw+x0]
}

func (env *borderEnv) routeSingleSeam(grid []int16, sm seamSpec, isJunc []bool, allSeams []seamSpec) {
	sw, sh, vw := env.sw, env.sh, env.vw
	n := sw * sh

	selfSym := false
	if env.hasGlobalSym {
		su, swv := env.symVertIdx(sm.u), env.symVertIdx(sm.w)
		tA, tB := env.twinSec[sm.secA], env.twinSec[sm.secB]
		if tA > tB {
			tA, tB = tB, tA
		}
		if tA == sm.secA && tB == sm.secB && ((su == sm.u && swv == sm.w) || (su == sm.w && swv == sm.u)) {
			selfSym = true
		}
	}

	// Self-symmetric mirror-x / mirror-y axis seams are already exact straight lines along the mirror midline.
	if selfSym && env.sym == mapfmt.SymmetryMirrorX {
		if sm.u%vw == sw/2 && sm.w%vw == sw/2 {
			return
		}
		return
	}
	if selfSym && env.sym == mapfmt.SymmetryMirrorY {
		if sm.u/vw == sh/2 && sm.w/vw == sh/2 {
			return
		}
		return
	}

	// 1. Build cell Domain = cells(secA) U cells(secB).
	inDom := env.inDomain
	for i := 0; i < n; i++ {
		if env.forbiddenCell != nil && env.forbiddenCell[i] {
			inDom[i] = false
			continue
		}
		s := grid[i]
		inDom[i] = (s == sm.secA || s == sm.secB)
	}

	// When global symmetry is active and this seam is NOT self-symmetric, ensure Domain is 100% disjoint
	// from sym(Domain) (relevant when one of secA/secB is a self-twin central sector).
	if env.hasGlobalSym && !selfSym {
		hasOverlap := false
		for i := 0; i < n; i++ {
			if inDom[i] && inDom[env.symCellIdx(i)] {
				hasOverlap = true
				break
			}
		}
		if hasOverlap {
			distE := env.bfsDistA
			for i := 0; i < n; i++ {
				distE[i] = 1 << 30
			}
			q := env.bfsQueue[:0]
			for p := 0; p+1 < len(sm.pts); p++ {
				c1, c2 := env.edgeAdjCells(sm.pts[p], sm.pts[p+1])
				if c1 >= 0 && inDom[c1] && distE[c1] > 0 {
					distE[c1] = 0
					q = append(q, c1)
				}
				if c2 >= 0 && inDom[c2] && distE[c2] > 0 {
					distE[c2] = 0
					q = append(q, c2)
				}
			}
			for head := 0; head < len(q); head++ {
				cur := q[head]
				cx, cy := cur%sw, cur/sw
				nd := distE[cur] + 1
				for d := 0; d < 4; d++ {
					nx, ny := cx+cornerDX[d], cy+cornerDY[d]
					if nx >= 0 && nx < sw && ny >= 0 && ny < sh {
						ni := ny*sw + nx
						if inDom[ni] && nd < distE[ni] {
							distE[ni] = nd
							q = append(q, ni)
						}
					}
				}
			}
			keepDom := make([]bool, n)
			for i := 0; i < n; i++ {
				if inDom[i] {
					si := env.symCellIdx(i)
					if !inDom[si] || distE[i] < distE[si] {
						keepDom[i] = true
					}
				}
			}
			copy(inDom, keepDom)
		}
	}

	// Restrict inDom to the single 4-connected cell component containing sm's edges.
	cStart1, cStart2 := env.edgeAdjCells(sm.pts[0], sm.pts[1])
	if cStart1 < 0 || cStart2 < 0 || !inDom[cStart1] || !inDom[cStart2] {
		return
	}
	compDom := make([]bool, n)
	var domCells []int
	q := env.bfsQueue[:0]
	compDom[cStart1] = true
	q = append(q, cStart1)
	if !compDom[cStart2] {
		compDom[cStart2] = true
		q = append(q, cStart2)
	}
	for head := 0; head < len(q); head++ {
		cur := q[head]
		domCells = append(domCells, cur)
		cx, cy := cur%sw, cur/sw
		for d := 0; d < 4; d++ {
			nx, ny := cx+cornerDX[d], cy+cornerDY[d]
			if nx >= 0 && nx < sw && ny >= 0 && ny < sh {
				ni := ny*sw + nx
				if inDom[ni] && !compDom[ni] {
					compDom[ni] = true
					q = append(q, ni)
				}
			}
		}
	}
	copy(inDom, compDom)

	// Clear blocked edge tables across Domain's bounding box.
	minCX, maxCX := sw-1, 0
	minCY, maxCY := sh-1, 0
	for _, ci := range domCells {
		cx, cy := ci%sw, ci/sw
		if cx < minCX {
			minCX = cx
		}
		if cx > maxCX {
			maxCX = cx
		}
		if cy < minCY {
			minCY = cy
		}
		if cy > maxCY {
			maxCY = cy
		}
	}
	for vy := minCY; vy <= maxCY+1; vy++ {
		for vx := minCX; vx <= maxCX; vx++ {
			env.blockHEdg[vy*sw+vx] = false
		}
	}
	for vy := minCY; vy <= maxCY; vy++ {
		for vx := minCX; vx <= maxCX+1; vx++ {
			env.blockVEdg[vy*vw+vx] = false
		}
	}

	// Record current seam edges so locked pads never block the existing fallback seam.
	onCurH := make(map[int]bool, len(sm.pts))
	onCurV := make(map[int]bool, len(sm.pts))
	for p := 0; p+1 < len(sm.pts); p++ {
		v0, v1 := sm.pts[p], sm.pts[p+1]
		x0, y0 := v0%vw, v0/vw
		x1, y1 := v1%vw, v1/vw
		if y0 == y1 {
			onCurH[y0*sw+minInt(x0, x1)] = true
		} else {
			onCurV[minInt(y0, y1)*vw+x0] = true
		}
	}

	// Block edges touching locked Flag / HQ / Factory pads (unless already on sm).
	for _, ci := range domCells {
		if env.lockedOwner[ci] < 0 {
			continue
		}
		cx, cy := ci%sw, ci/sw
		if !onCurH[cy*sw+cx] {
			env.blockHEdg[cy*sw+cx] = true
		}
		if !onCurH[(cy+1)*sw+cx] {
			env.blockHEdg[(cy+1)*sw+cx] = true
		}
		if !onCurV[cy*vw+cx] {
			env.blockVEdg[cy*vw+cx] = true
		}
		if !onCurV[cy*vw+(cx+1)] {
			env.blockVEdg[cy*vw+(cx+1)] = true
		}
	}

	// Block any other distinct seams between (secA, secB) and their vertices.
	blockedVert := make(map[int]bool)
	for _, other := range allSeams {
		if other.id == sm.id {
			continue
		}
		if other.secA == sm.secA && other.secB == sm.secB {
			for _, ov := range other.pts {
				if ov != sm.u && ov != sm.w {
					blockedVert[ov] = true
				}
			}
			for p := 0; p+1 < len(other.pts); p++ {
				env.markUnitEdge(other.pts[p], other.pts[p+1], env.blockHEdg, env.blockVEdg, true)
			}
		}
	}

	// Find local anchor cells for secA and secB inside Domain, and build outward branch cuts to ∂Domain
	// so A* is 100% topologically forced to keep secA and secB on opposite sides of P*!
	anchorA := env.pickDomainAnchor(domCells, grid, sm.secA)
	anchorB := env.pickDomainAnchor(domCells, grid, sm.secB)
	if anchorA < 0 || anchorB < 0 {
		return
	}
	cutBorderVertA := env.applyOutwardBranchCut(anchorA, sm.secA, sm.secB, grid, sm.u, sm.w)
	cutBorderVertB := env.applyOutwardBranchCut(anchorB, sm.secB, sm.secA, grid, sm.u, sm.w)
	if cutBorderVertA >= 0 {
		blockedVert[cutBorderVertA] = true
	}
	if cutBorderVertB >= 0 {
		blockedVert[cutBorderVertB] = true
	}

	// Special case: rot180 self-symmetric seam passing through the map symmetry center (sw/2, sh/2).
	if selfSym && env.sym == mapfmt.SymmetryRot180 {
		midV := (sh/2)*vw + (sw / 2)
		if !env.isTraversableInteriorVert(midV, blockedVert) {
			return
		}
		halfPath := env.runSeamAStar(
			[] endpointCand{{v: sm.u, pen: 0}},
			[] endpointCand{{v: midV, pen: 0}},
			blockedVert,
			sm.secA, sm.secB,
			minCX, maxCX, minCY, maxCY,
			true,
		)
		if len(halfPath) < 2 {
			return
		}
		// Verify halfPath intersects rot180(halfPath) ONLY at midV.
		seenHalf := make(map[int]bool, len(halfPath))
		for _, hv := range halfPath[:len(halfPath)-1] {
			seenHalf[hv] = true
		}
		for _, hv := range halfPath[:len(halfPath)-1] {
			if seenHalf[env.symVertIdx(hv)] {
				return
			}
		}
		fullPath := make([]int, 0, len(halfPath)*2-1)
		fullPath = append(fullPath, halfPath...)
		for i := len(halfPath) - 2; i >= 0; i-- {
			fullPath = append(fullPath, env.symVertIdx(halfPath[i]))
		}
		env.commitRoutedSeam(grid, sm, allSeams, domCells, anchorA, anchorB, fullPath, true)
		return
	}

	starts := env.collectEndpointCands(sm.u, sm.w, isJunc, blockedVert)
	goals := env.collectEndpointCands(sm.w, sm.u, isJunc, blockedVert)
	if len(starts) == 0 || len(goals) == 0 {
		return
	}

	newPath := env.runSeamAStar(starts, goals, blockedVert, sm.secA, sm.secB, minCX, maxCX, minCY, maxCY, false)
	if len(newPath) < 2 {
		return
	}
	env.commitRoutedSeam(grid, sm, allSeams, domCells, anchorA, anchorB, newPath, selfSym)
}

type endpointCand struct {
	v   int
	pen float64
}

func (env *borderEnv) edgeAdjCells(v0, v1 int) (int, int) {
	vw, sw, sh := env.vw, env.sw, env.sh
	x0, y0 := v0%vw, v0/vw
	x1, y1 := v1%vw, v1/vw
	if y0 == y1 {
		mx := minInt(x0, x1)
		cN, cS := -1, -1
		if y0 > 0 && mx >= 0 && mx < sw {
			cN = (y0-1)*sw + mx
		}
		if y0 < sh && mx >= 0 && mx < sw {
			cS = y0*sw + mx
		}
		return cN, cS
	}
	my := minInt(y0, y1)
	cW, cE := -1, -1
	if x0 > 0 && my >= 0 && my < sh {
		cW = my*sw + (x0 - 1)
	}
	if x0 < sw && my >= 0 && my < sh {
		cE = my*sw + x0
	}
	return cW, cE
}

func (env *borderEnv) pickDomainAnchor(domCells []int, grid []int16, sid int16) int {
	sc := env.seedCell[sid]
	if sc >= 0 && env.inDomain[sc] && grid[sc] == sid {
		return sc
	}
	for _, c := range domCells {
		if grid[c] == sid && env.lockedOwner[c] == sid {
			return c
		}
	}
	for _, c := range domCells {
		if grid[c] == sid {
			return c
		}
	}
	return -1
}

// applyOutwardBranchCut finds a 4-connected chain of cells inside `sid` from `anchor` to ∂Domain
// heading away from `otherSid`, and blocks the cell-to-cell shared edges along that chain so P*
// can never loop behind `anchor` and put both sectors on the same side.
func (env *borderEnv) applyOutwardBranchCut(anchor int, sid, otherSid int16, grid []int16, endU, endW int) int {
	sw, sh, vw := env.sw, env.sh, env.vw
	ox, oy := env.seedX[otherSid], env.seedY[otherSid]

	env.curCellGen++
	if env.curCellGen == 0 {
		for i := range env.cellGen {
			env.cellGen[i] = 0
		}
		env.curCellGen = 1
	}
	gen := env.curCellGen
	cost := env.cutCost
	prev := env.cutPrev

	env.cellGen[anchor] = gen
	cost[anchor] = 0
	prev[anchor] = -1
	pq := make(typedMinHeap, 0, 256)
	pq.push(dijkNode{idx: anchor, dist: 0})

	goalCell := -1
	goalBorderVert := -1

	// Helper checking if cell `ci` touches ∂Domain on an edge whose endpoints are disjoint from {endU, endW}.
	touchesOuterBoundary := func(ci int) (bool, int) {
		cx, cy := ci%sw, ci/sw
		if cy == 0 || !env.inDomain[(cy-1)*sw+cx] {
			v0, v1 := cy*vw+cx, cy*vw+(cx+1)
			if v0 != endU && v0 != endW && v1 != endU && v1 != endW {
				if cy == 0 {
					return true, v0
				}
				return true, -1
			}
		}
		if cy == sh-1 || !env.inDomain[(cy+1)*sw+cx] {
			v0, v1 := (cy+1)*vw+cx, (cy+1)*vw+(cx+1)
			if v0 != endU && v0 != endW && v1 != endU && v1 != endW {
				if cy == sh-1 {
					return true, v0
				}
				return true, -1
			}
		}
		if cx == 0 || !env.inDomain[cy*sw+(cx-1)] {
			v0, v1 := cy*vw+cx, (cy+1)*vw+cx
			if v0 != endU && v0 != endW && v1 != endU && v1 != endW {
				if cx == 0 {
					return true, v0
				}
				return true, -1
			}
		}
		if cx == sw-1 || !env.inDomain[cy*sw+(cx+1)] {
			v0, v1 := cy*vw+(cx+1), (cy+1)*vw+(cx+1)
			if v0 != endU && v0 != endW && v1 != endU && v1 != endW {
				if cx == sw-1 {
					return true, v0
				}
				return true, -1
			}
		}
		return false, -1
	}

	for len(pq) > 0 {
		cur := pq.pop()
		if env.cellGen[cur.idx] != gen || cur.dist > cost[cur.idx]+1e-9 {
			continue
		}
		if ok, bv := touchesOuterBoundary(cur.idx); ok {
			goalCell = cur.idx
			goalBorderVert = bv
			break
		}
		cx, cy := cur.idx%sw, cur.idx/sw
		for d := 0; d < 4; d++ {
			nx, ny := cx+cornerDX[d], cy+cornerDY[d]
			if nx < 0 || nx >= sw || ny < 0 || ny >= sh {
				continue
			}
			ni := ny*sw + nx
			if !env.inDomain[ni] || grid[ni] != sid {
				continue
			}
			dOther := float64(absInt(nx-ox) + absInt(ny-oy))
			step := 1.0 + 24.0/(2.0+dOther)
			nd := cur.dist + step
			if env.cellGen[ni] != gen || nd+1e-9 < cost[ni] {
				env.cellGen[ni] = gen
				cost[ni] = nd
				prev[ni] = int32(cur.idx)
				pq.push(dijkNode{idx: ni, dist: nd})
			}
		}
	}

	if goalCell < 0 {
		return -1
	}
	for cur := goalCell; prev[cur] >= 0; cur = int(prev[cur]) {
		p := int(prev[cur])
		cx, cy := cur%sw, cur/sw
		px, py := p%sw, p/sw
		if cx != px {
			env.blockVEdg[cy*vw+maxInt(cx, px)] = true
		} else {
			env.blockHEdg[maxInt(cy, py)*sw+cx] = true
		}
	}
	return goalBorderVert
}

func (env *borderEnv) isTraversableInteriorVert(v int, blockedVert map[int]bool) bool {
	if blockedVert[v] {
		return false
	}
	vx, vy := v%env.vw, v/env.vw
	if vx <= 0 || vx >= env.sw || vy <= 0 || vy >= env.sh {
		return false
	}
	sw := env.sw
	return env.inDomain[(vy-1)*sw+(vx-1)] &&
		env.inDomain[(vy-1)*sw+vx] &&
		env.inDomain[vy*sw+(vx-1)] &&
		env.inDomain[vy*sw+vx]
}

// collectEndpointCands returns {endV} for interior junctions, or a bounded sliding window along
// the map outer border when endV lies on the map edge (allowing flat-land seams to hit the map edge at 90° with 0 turns).
func (env *borderEnv) collectEndpointCands(endV, otherEndV int, isJunc []bool, blockedVert map[int]bool) []endpointCand {
	if env.isInteriorVert(endV) {
		return []endpointCand{{v: endV, pen: 0}}
	}
	sw, sh, vw := env.sw, env.sh, env.vw
	vx, vy := endV%vw, endV/vw
	out := []endpointCand{{v: endV, pen: 0}}

	const maxSlide = 30
	// Helper verifying the inward step from a border vertex enters Domain cleanly without hitting locked pads.
	validBorderVert := func(bx, by int) bool {
		if bx < 0 || bx > sw || by < 0 || by > sh {
			return false
		}
		if (bx == 0 || bx == sw) && (by == 0 || by == sh) {
			return false // never slide onto the 4 map corners
		}
		bv := by*vw + bx
		if bv == otherEndV || blockedVert[bv] || (bv != endV && isJunc[bv]) {
			return false
		}
		switch {
		case bx == 0:
			c0, c1 := (by-1)*sw, by*sw
			return env.inDomain[c0] && env.inDomain[c1] && !env.blockHEdg[by*sw]
		case bx == sw:
			c0, c1 := (by-1)*sw+(sw-1), by*sw+(sw-1)
			return env.inDomain[c0] && env.inDomain[c1] && !env.blockHEdg[by*sw+(sw-1)]
		case by == 0:
			c0, c1 := bx-1, bx
			return env.inDomain[c0] && env.inDomain[c1] && !env.blockVEdg[bx]
		case by == sh:
			c0, c1 := (sh-1)*sw+(bx-1), (sh-1)*sw+bx
			return env.inDomain[c0] && env.inDomain[c1] && !env.blockVEdg[(sh-1)*vw+bx]
		}
		return false
	}

	if vx == 0 || vx == sw {
		for _, sign := range [2]int{-1, 1} {
			for step := 1; step <= maxSlide; step++ {
				ny := vy + sign*step
				if ny <= 0 || ny >= sh || !validBorderVert(vx, ny) {
					break
				}
				out = append(out, endpointCand{v: ny*vw + vx, pen: 0.025 * float64(step)})
			}
		}
	} else if vy == 0 || vy == sh {
		for _, sign := range [2]int{-1, 1} {
			for step := 1; step <= maxSlide; step++ {
				nx := vx + sign*step
				if nx <= 0 || nx >= sw || !validBorderVert(nx, vy) {
					break
				}
				out = append(out, endpointCand{v: vy*vw + nx, pen: 0.025 * float64(step)})
			}
		}
	} else if env.hasHole {
		hb := env.holeBox
		// Allow outer-ring seam endpoints on ∂holeBox to slide along that side of ∂holeBox so outer
		// flat-land borders hit the central asymmetric compound frame at crisp 90-degree T-junctions!
		validHoleVert := func(bx, by int) bool {
			if (bx == hb[0] || bx == hb[2]) && (by == hb[1] || by == hb[3]) {
				return false // keep away from the 4 corners of holeBox
			}
			bv := by*vw + bx
			if bv == otherEndV || blockedVert[bv] || (bv != endV && isJunc[bv]) {
				return false
			}
			switch {
			case bx == hb[0] && by > hb[1] && by < hb[3]:
				c0, c1 := (by-1)*sw+(bx-1), by*sw+(bx-1)
				return env.inDomain[c0] && env.inDomain[c1] && !env.blockHEdg[by*sw+(bx-1)]
			case bx == hb[2] && by > hb[1] && by < hb[3]:
				c0, c1 := (by-1)*sw+bx, by*sw+bx
				return env.inDomain[c0] && env.inDomain[c1] && !env.blockHEdg[by*sw+bx]
			case by == hb[1] && bx > hb[0] && bx < hb[2]:
				c0, c1 := (by-1)*sw+(bx-1), (by-1)*sw+bx
				return env.inDomain[c0] && env.inDomain[c1] && !env.blockVEdg[(by-1)*vw+bx]
			case by == hb[3] && bx > hb[0] && bx < hb[2]:
				c0, c1 := by*sw+(bx-1), by*sw+bx
				return env.inDomain[c0] && env.inDomain[c1] && !env.blockVEdg[by*vw+bx]
			}
			return false
		}
		if (vx == hb[0] || vx == hb[2]) && vy > hb[1] && vy < hb[3] {
			for _, sign := range [2]int{-1, 1} {
				for step := 1; step <= maxSlide; step++ {
					ny := vy + sign*step
					if ny <= hb[1] || ny >= hb[3] || !validHoleVert(vx, ny) {
						break
					}
					out = append(out, endpointCand{v: ny*vw + vx, pen: 0.025 * float64(step)})
				}
			}
		} else if (vy == hb[1] || vy == hb[3]) && vx > hb[0] && vx < hb[2] {
			for _, sign := range [2]int{-1, 1} {
				for step := 1; step <= maxSlide; step++ {
					nx := vx + sign*step
					if nx <= hb[0] || nx >= hb[2] || !validHoleVert(nx, vy) {
						break
					}
					out = append(out, endpointCand{v: vy*vw + nx, pen: 0.025 * float64(step)})
				}
			}
		}
	}
	return out
}

func (env *borderEnv) runSeamAStar(
	starts, goals []endpointCand,
	blockedVert map[int]bool,
	secA, secB int16,
	minCX, maxCX, minCY, maxCY int,
	avoidCenterSelfSym bool,
) []int {
	sw, sh, vw := env.sw, env.sh, env.vw
	env.curGen++
	if env.curGen == 0 {
		for i := range env.seenGen {
			env.seenGen[i] = 0
		}
		env.curGen = 1
	}
	gen := env.curGen

	isGoal := make(map[int]float64, len(goals))
	gxMean, gyMean := 0, 0
	for _, g := range goals {
		isGoal[g.v] = g.pen
		gxMean += g.v % vw
		gyMean += g.v / vw
	}
	gxMean /= len(goals)
	gyMean /= len(goals)

	heur := func(vx, vy int) float64 {
		if len(goals) == 1 {
			return 0.175 * float64(absInt(vx-gxMean)+absInt(vy-gyMean))
		}
		best := 1e18
		for _, g := range goals {
			d := 0.175*float64(absInt(vx-g.v%vw)+absInt(vy-g.v/vw)) + g.pen
			if d < best {
				best = d
			}
		}
		return best
	}

	ax, ay := env.seedX[secA], env.seedY[secA]
	bx, by := env.seedX[secB], env.seedY[secB]

	// Helper validating a unit edge step v -> nv in direction d.
	stepEdgeValid := func(vx, vy, nx, ny, d int) (uint8, bool) {
		if nx < minCX || nx > maxCX+1 || ny < minCY || ny > maxCY+1 {
			return 0, false
		}
		// Must be an interior grid edge (never walk along the outer map border!).
		if d == 1 || d == 3 {
			if vy <= 0 || vy >= sh {
				return 0, false
			}
			mx := minInt(vx, nx)
			if mx < 0 || mx >= sw {
				return 0, false
			}
			if !env.inDomain[(vy-1)*sw+mx] || !env.inDomain[vy*sw+mx] || env.blockHEdg[vy*sw+mx] {
				return 0, false
			}
			return env.hEdgeKind[vy*sw+mx], true
		}
		if vx <= 0 || vx >= sw {
			return 0, false
		}
		my := minInt(vy, ny)
		if my < 0 || my >= sh {
			return 0, false
		}
		if !env.inDomain[my*sw+(vx-1)] || !env.inDomain[my*sw+vx] || env.blockVEdg[my*vw+vx] {
			return 0, false
		}
		return env.vEdgeKind[my*vw+vx], true
	}

	pq := env.pq[:0]
	for _, s := range starts {
		vx, vy := s.v%vw, s.v/vw
		for d := 0; d < 4; d++ {
			nx, ny := vx+cornerDX[d], vy+cornerDY[d]
			kind, ok := stepEdgeValid(vx, vy, nx, ny, d)
			if !ok {
				continue
			}
			nv := ny*vw + nx
			_, nvGoal := isGoal[nv]
			if !nvGoal && !env.isTraversableInteriorVert(nv, blockedVert) {
				continue
			}
			dSeed := minInt(absInt(nx-ax)+absInt(ny-ay), absInt(nx-bx)+absInt(ny-by))
			step := s.pen + edgeStepCost(kind) + 0.003/(1.0+0.12*float64(dSeed))
			nst := nv*4 + d
			if env.seenGen[nst] != gen || step+1e-9 < env.gScore[nst] {
				env.seenGen[nst] = gen
				env.gScore[nst] = step
				env.parent[nst] = int32(-(s.v + 2)) // encode start vertex s.v negatively
				pq.push(astarNode{state: int32(nst), g: step, f: step + heur(nx, ny)})
			}
		}
	}

	bestGoalState := -1
	bestGoalCost := math.Inf(1)

	for len(pq) > 0 {
		cur := pq.pop()
		st := int(cur.state)
		if env.seenGen[st] != gen || cur.g > env.gScore[st]+1e-9 {
			continue
		}
		if cur.f >= bestGoalCost-1e-9 {
			break
		}
		v, dir := st>>2, st&3
		if gPen, ok := isGoal[v]; ok {
			tot := cur.g + gPen
			if tot < bestGoalCost {
				bestGoalCost = tot
				bestGoalState = st
			}
			continue
		}

		vx, vy := v%vw, v/vw
		var inKind uint8
		px, py := vx-cornerDX[dir], vy-cornerDY[dir]
		if dir == 1 || dir == 3 {
			inKind = env.hEdgeKind[vy*sw+minInt(vx, px)]
		} else {
			inKind = env.vEdgeKind[minInt(vy, py)*vw+vx]
		}

		for nd := 0; nd < 4; nd++ {
			if nd == (dir ^ 2) {
				continue
			}
			nx, ny := vx+cornerDX[nd], vy+cornerDY[nd]
			outKind, ok := stepEdgeValid(vx, vy, nx, ny, nd)
			if !ok {
				continue
			}
			nv := ny*vw + nx
			_, nvGoal := isGoal[nv]
			if !nvGoal && !env.isTraversableInteriorVert(nv, blockedVert) {
				continue
			}
			if avoidCenterSelfSym && !nvGoal {
				if nx == sw/2 && ny == sh/2 {
					continue
				}
			}

			turn := 0.0
			if nd != dir {
				turn = env.edgeTurnCost(v, inKind, outKind)
			}
			dSeed := minInt(absInt(nx-ax)+absInt(ny-ay), absInt(nx-bx)+absInt(ny-by))
			ng := cur.g + turn + edgeStepCost(outKind) + 0.003/(1.0+0.12*float64(dSeed))
			nst := nv*4 + nd
			if env.seenGen[nst] != gen || ng+1e-9 < env.gScore[nst] {
				env.seenGen[nst] = gen
				env.gScore[nst] = ng
				env.parent[nst] = int32(st)
				pq.push(astarNode{state: int32(nst), g: ng, f: ng + heur(nx, ny)})
			}
		}
	}
	env.pq = pq[:0]

	if bestGoalState < 0 {
		return nil
	}

	var rev []int
	st := bestGoalState
	for {
		rev = append(rev, st>>2)
		p := int(env.parent[st])
		if p < 0 {
			startV := (-p) - 2
			rev = append(rev, startV)
			break
		}
		st = p
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return eraseLoops1D(rev)
}

func (env *borderEnv) commitRoutedSeam(
	grid []int16,
	sm seamSpec,
	allSeams []seamSpec,
	domCells []int,
	anchorA, anchorB int,
	newPath []int,
	selfSym bool,
) {
	sw, sh, vw := env.sw, env.sh, env.vw

	// Clear blockHEdg / blockVEdg over Domain and mark ONLY boundary walls:
	// (other seams between secA & secB) U newPath.
	for _, ci := range domCells {
		cx, cy := ci%sw, ci/sw
		env.blockHEdg[cy*sw+cx] = false
		env.blockHEdg[(cy+1)*sw+cx] = false
		env.blockVEdg[cy*vw+cx] = false
		env.blockVEdg[cy*vw+(cx+1)] = false
	}
	for _, other := range allSeams {
		if other.id != sm.id && other.secA == sm.secA && other.secB == sm.secB {
			for p := 0; p+1 < len(other.pts); p++ {
				env.markUnitEdge(other.pts[p], other.pts[p+1], env.blockHEdg, env.blockVEdg, true)
			}
		}
	}
	for p := 0; p+1 < len(newPath); p++ {
		env.markUnitEdge(newPath[p], newPath[p+1], env.blockHEdg, env.blockVEdg, true)
	}

	// 4-connected flood-fill of Domain from anchorA and anchorB.
	side := env.bfsDistB
	for _, ci := range domCells {
		side[ci] = -1
	}
	q := env.bfsQueue[:0]
	side[anchorA] = int(sm.secA)
	q = append(q, anchorA)
	for head := 0; head < len(q); head++ {
		cur := q[head]
		if cur == anchorB {
			// Failed to separate anchorA from anchorB; reject cleanly.
			return
		}
		cx, cy := cur%sw, cur/sw
		// N
		if cy > 0 && env.inDomain[(cy-1)*sw+cx] && !env.blockHEdg[cy*sw+cx] && side[(cy-1)*sw+cx] < 0 {
			side[(cy-1)*sw+cx] = int(sm.secA)
			q = append(q, (cy-1)*sw+cx)
		}
		// S
		if cy+1 < sh && env.inDomain[(cy+1)*sw+cx] && !env.blockHEdg[(cy+1)*sw+cx] && side[(cy+1)*sw+cx] < 0 {
			side[(cy+1)*sw+cx] = int(sm.secA)
			q = append(q, (cy+1)*sw+cx)
		}
		// W
		if cx > 0 && env.inDomain[cy*sw+(cx-1)] && !env.blockVEdg[cy*vw+cx] && side[cy*sw+(cx-1)] < 0 {
			side[cy*sw+(cx-1)] = int(sm.secA)
			q = append(q, cy*sw+(cx-1))
		}
		// E
		if cx+1 < sw && env.inDomain[cy*sw+(cx+1)] && !env.blockVEdg[cy*vw+(cx+1)] && side[cy*sw+(cx+1)] < 0 {
			side[cy*sw+(cx+1)] = int(sm.secA)
			q = append(q, cy*sw+(cx+1))
		}
	}
	if side[anchorB] >= 0 {
		return
	}

	q = q[:0]
	side[anchorB] = int(sm.secB)
	q = append(q, anchorB)
	for head := 0; head < len(q); head++ {
		cur := q[head]
		cx, cy := cur%sw, cur/sw
		if cy > 0 && env.inDomain[(cy-1)*sw+cx] && !env.blockHEdg[cy*sw+cx] && side[(cy-1)*sw+cx] < 0 {
			side[(cy-1)*sw+cx] = int(sm.secB)
			q = append(q, (cy-1)*sw+cx)
		}
		if cy+1 < sh && env.inDomain[(cy+1)*sw+cx] && !env.blockHEdg[(cy+1)*sw+cx] && side[(cy+1)*sw+cx] < 0 {
			side[(cy+1)*sw+cx] = int(sm.secB)
			q = append(q, (cy+1)*sw+cx)
		}
		if cx > 0 && env.inDomain[cy*sw+(cx-1)] && !env.blockVEdg[cy*vw+cx] && side[cy*sw+(cx-1)] < 0 {
			side[cy*sw+(cx-1)] = int(sm.secB)
			q = append(q, cy*sw+(cx-1))
		}
		if cx+1 < sw && env.inDomain[cy*sw+(cx+1)] && !env.blockVEdg[cy*vw+(cx+1)] && side[cy*sw+(cx+1)] < 0 {
			side[cy*sw+(cx+1)] = int(sm.secB)
			q = append(q, cy*sw+(cx+1))
		}
	}

	// Verify every cell in Domain was reached and all locked pads stay with their owner.
	for _, ci := range domCells {
		if side[ci] < 0 {
			return
		}
		if env.lockedOwner[ci] >= 0 && int(env.lockedOwner[ci]) != side[ci] {
			return
		}
	}

	// Tentatively commit and verify global 4-connectivity of secA, secB (and symmetric twins).
	backup := make([]int16, len(domCells))
	var symBackup []int16
	if env.hasGlobalSym && !selfSym {
		symBackup = make([]int16, len(domCells))
	}
	for i, ci := range domCells {
		backup[i] = grid[ci]
		grid[ci] = int16(side[ci])
	}
	if symBackup != nil {
		for i, ci := range domCells {
			sci := env.symCellIdx(ci)
			symBackup[i] = grid[sci]
			grid[sci] = env.twinSec[grid[ci]]
		}
	}

	checkSecs := []int16{sm.secA, sm.secB}
	if env.hasGlobalSym && !selfSym {
		checkSecs = append(checkSecs, env.twinSec[sm.secA], env.twinSec[sm.secB])
	}
	if env.sectorsRemainConnected(grid, checkSecs) {
		return
	}

	// Roll back if global connectivity was violated.
	for i, ci := range domCells {
		grid[ci] = backup[i]
	}
	if symBackup != nil {
		for i, ci := range domCells {
			sci := env.symCellIdx(ci)
			grid[sci] = symBackup[i]
		}
	}
}
