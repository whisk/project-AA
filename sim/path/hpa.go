package path

import (
	"math"
	"sort"
	"sync"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

const (
	// clusterCells is the width/height of one HPA* cluster in 2-unit nav cells (16 cells = 32 world units).
	clusterCells = 16
	numClasses   = terrain.NumNavClasses
)

type portalEdge struct {
	to   int32
	cost float64
}

type portalNode struct {
	cellX, cellY int
	clX, clY     int
	edges        []portalEdge
}

type classGraph struct {
	built              bool
	clusterCols        int
	clusterRows        int
	portals            []portalNode
	clusterNodes       [][]int32 // [clY*clusterCols + clX] -> slice of portal IDs inside that cluster
	dirtyClusters      []bool
	dirtyList          []int
	initialPortalCount int
}

// HPAStar implements Pathfinder using 16x16-cell hierarchical clusters + portals for long cross-map
// routes (1024x1024..2048x2048), direct 8-direction A* for short local routes, and a deterministic
// FIFO per-tick expansion budget.
type HPAStar struct {
	ng      *terrain.NavGrid
	graphs  [numClasses]classGraph
	scratch astarScratch
	gScratch astarScratch // separate scratch for abstract portal graph A*

	queue []Request
}

// NewHPAStar creates a hierarchical pathfinder backed by ng.
// Cluster portal graphs per size class are built on demand or eagerly via Prebuild.
func NewHPAStar(ng *terrain.NavGrid) *HPAStar {
	return &HPAStar{
		ng: ng,
	}
}

// Prebuild eagerly constructs the HPA* cluster graphs for all size classes in parallel
// during world initialization (for maps larger than 64x64 nav cells), eliminating lazy
// ~300 ms mid-match freezes on the first long-distance order of each unit class.
// Deterministic: each class builds its own independent classGraph with its own local scratch.
func (h *HPAStar) Prebuild() {
	if h == nil || h.ng == nil || (h.ng.Cols <= 64 && h.ng.Rows <= 64) {
		return
	}
	var wg sync.WaitGroup
	for ci := 0; ci < numClasses; ci++ {
		if h.graphs[ci].built || !h.ng.ActiveClasses[ci] {
			continue
		}
		wg.Add(1)
		go func(classIdx int) {
			defer wg.Done()
			var localScratch astarScratch
			h.buildGraphWithScratch(classIdx, &localScratch)
		}(ci)
	}
	wg.Wait()
}

// Enqueue schedules a deterministic path request, replacing any already-queued request for req.ID.
func (h *HPAStar) Enqueue(req Request) {
	for i := range h.queue {
		if h.queue[i].ID == req.ID {
			h.queue[i] = req
			return
		}
	}
	h.queue = append(h.queue, req)
}

// Cancel removes any pending queued request for id.
func (h *HPAStar) Cancel(id uint32) {
	for i := range h.queue {
		if h.queue[i].ID == id {
			copy(h.queue[i:], h.queue[i+1:])
			h.queue = h.queue[:len(h.queue)-1]
			return
		}
	}
}

// QueueLen returns the number of pending path requests.
func (h *HPAStar) QueueLen() int {
	return len(h.queue)
}

// InvalidateRect marks only the HPA* clusters overlapping the updated world rectangle dirty,
// so rock shatters and turret placements repair 1..4 clusters in ~0.1 ms instead of rebuilding
// the entire map graph.
func (h *HPAStar) InvalidateRect(minX, minY, maxX, maxY float64) {
	ng := h.ng
	if ng == nil {
		return
	}
	cs := float64(terrain.NavCellSize)
	for ci := 0; ci < numClasses; ci++ {
		g := &h.graphs[ci]
		if !g.built {
			continue
		}
		// Match NavGrid.UpdateStaticObstacles innerPad + 1 border cell so any touched cluster
		// boundary automatically marks BOTH adjacent clusters dirty.
		padWorld := ng.ClassRadii[ci] + 3.0*cs
		c0 := clampInt(int(math.Floor((minX-padWorld)/cs))-1, 0, ng.Cols-1)
		c1 := clampInt(int(math.Ceil((maxX+padWorld)/cs))+1, 0, ng.Cols-1)
		r0 := clampInt(int(math.Floor((minY-padWorld)/cs))-1, 0, ng.Rows-1)
		r1 := clampInt(int(math.Ceil((maxY+padWorld)/cs))+1, 0, ng.Rows-1)

		clX0 := clampInt(c0/clusterCells, 0, g.clusterCols-1)
		clX1 := clampInt(c1/clusterCells, 0, g.clusterCols-1)
		clY0 := clampInt(r0/clusterCells, 0, g.clusterRows-1)
		clY1 := clampInt(r1/clusterCells, 0, g.clusterRows-1)
		for clY := clY0; clY <= clY1; clY++ {
			for clX := clX0; clX <= clX1; clX++ {
				cid := clY*g.clusterCols + clX
				if !g.dirtyClusters[cid] {
					g.dirtyClusters[cid] = true
					g.dirtyList = append(g.dirtyList, cid)
				}
			}
		}
	}
}

// StepBudget processes queued requests in strict FIFO order until maxNodes are expanded
// (always completing at least one request if the queue is non-empty).
func (h *HPAStar) StepBudget(maxNodes int) []Result {
	if len(h.queue) == 0 {
		return nil
	}
	if maxNodes <= 0 {
		maxNodes = 2500
	}
	var results []Result
	used := 0
	for len(h.queue) > 0 && (used < maxNodes || len(results) == 0) {
		req := h.queue[0]
		copy(h.queue, h.queue[1:])
		h.queue = h.queue[:len(h.queue)-1]

		ci := terrain.NavClassFor(req.Class, req.Wheeled)
		wps, ok, expanded, fallback := h.findPath(ci, req.Start, req.Goal)
		used += expanded
		results = append(results, Result{
			ID:        req.ID,
			Waypoints: wps,
			Reachable: ok,
			Expanded:  expanded,
			Fallback:  fallback,
		})
	}
	return results
}

// FindPathImmediate computes a smoothed path immediately without going through the FIFO queue
// for the tracked/foot navigation layer matching class.
func (h *HPAStar) FindPathImmediate(class data.SizeClass, start, goal vec.Vec2) ([]vec.Vec2, bool) {
	wps, ok, _, _ := h.findPath(terrain.ClassIndex(class), start, goal)
	return wps, ok
}

// FindPathImmediateNav computes a smoothed path immediately for any navigation layer [0..NumNavClasses-1]
// (including wheeled layers NavSWheeled, NavMWheeled, NavLWheeled).
func (h *HPAStar) FindPathImmediateNav(navClass int, start, goal vec.Vec2) ([]vec.Vec2, bool) {
	wps, ok, _, _ := h.findPath(navClass, start, goal)
	return wps, ok
}

func (h *HPAStar) findPath(ci int, start, goal vec.Vec2) ([]vec.Vec2, bool, int, bool) {
	if ci < 0 || ci >= numClasses {
		ci = terrain.NavS
	}
	ng := h.ng

	sx, sy, okS := ng.NearestPassable(ci, start, 18)
	if !okS {
		return nil, false, 1, false
	}
	startComp := ng.ComponentAt(ci, sx, sy)
	var escPt vec.Vec2
	hasEsc := false

	// If start sits inside a tiny isolated clearance pocket (e.g. a narrow diagonal crease between
	// two structures where the physical hull still fits), escape into the goal's component directly
	// if it lies within a few cells with a physically clear, cliff-free, dry squeeze path.
	if gnx, gny, okGN := ng.NearestPassable(ci, goal, 24); okGN {
		goalComp := ng.ComponentAt(ci, gnx, gny)
		if goalComp > 0 && goalComp != startComp {
			if esx, esy, okEsc := ng.NearestInComponent(ci, start, goalComp, 6); okEsc {
				candEsc := ng.CellCenter(esx, esy)
				if ng.CanSqueezeBetween(ci, start, candEsc) {
					sx, sy = esx, esy
					startComp = goalComp
					escPt = candEsc
					hasEsc = true
				}
			}
		}
	}

	gx, gy, okG := ng.NearestInComponent(ci, goal, startComp, 40)
	if !okG {
		return nil, false, 1, false
	}
	prependEsc := func(wps []vec.Vec2) []vec.Vec2 {
		if !hasEsc {
			return wps
		}
		if len(wps) > 0 && wps[0].Dist(escPt) <= 1.0 {
			return wps
		}
		return append([]vec.Vec2{escPt}, wps...)
	}
	if sx == gx && sy == gy {
		return prependEsc([]vec.Vec2{ng.CellCenter(gx, gy)}), true, 1, false
	}

	// Short / medium local queries: direct bounded A* on the 2-unit grid is exact and ultra-fast
	distCells := math.Hypot(float64(gx-sx), float64(gy-sy))

	// Fast line-of-sight check ONLY for very short local steps (<= 6 cells = 12u) or segments already
	// running entirely inside a road carriageway; longer moves run A*/HPA* so road curves & nearby roads are used!
	startPt := ng.CellCenter(sx, sy)
	goalPt := ng.CellCenter(gx, gy)
	if (distCells <= 6 || ng.IsAllInteriorFastRoadSegment(startPt, goalPt)) && ng.HasLineOfSight(ci, startPt, goalPt) {
		return prependEsc([]vec.Vec2{goalPt}), true, 1, false
	}
	if distCells <= 72 || (ng.Cols <= 64 && ng.Rows <= 64) {
		pad := int(distCells*0.65) + 22
		minX := clampInt(minInt(sx, gx)-pad, 0, ng.Cols-1)
		maxX := clampInt(maxInt(sx, gx)+pad, 0, ng.Cols-1)
		minY := clampInt(minInt(sy, gy)-pad, 0, ng.Rows-1)
		maxY := clampInt(maxInt(sy, gy)+pad, 0, ng.Rows-1)
		cells, _, exp, ok := astarGrid(ng, &h.scratch, ci, sx, sy, gx, gy, minX, minY, maxX, maxY, 10000, true)
		if !ok {
			// Retry unbounded if obstacle detours outside heuristic bounding box
			var cells2 []int
			var exp2 int
			cells2, _, exp2, ok = astarGrid(ng, &h.scratch, ci, sx, sy, gx, gy, 0, 0, ng.Cols-1, ng.Rows-1, 20000, true)
			exp += exp2
			cells = cells2
		}
		if !ok {
			return nil, false, exp, false
		}
		return prependEsc(cellsToSmoothedWaypoints(ng, ci, cells, goalPt)), true, exp, false
	}

	// Long-distance cross-map queries (up to 2048x2048): HPA* cluster-portal search + corridor refinement
	h.ensureGraph(ci)
	wps, ok, exp := h.findPathHPA(ci, sx, sy, gx, gy, goalPt)
	if ok {
		return prependEsc(wps), true, exp, false
	}

	// Fallback to full-grid A* if abstract portals ever fail on a narrow dynamic detour
	cells, _, exp2, ok2 := astarGrid(ng, &h.scratch, ci, sx, sy, gx, gy, 0, 0, ng.Cols-1, ng.Rows-1, 20000, true)
	if !ok2 {
		return nil, false, exp + exp2, true
	}
	return prependEsc(cellsToSmoothedWaypoints(ng, ci, cells, goalPt)), true, exp + exp2, true
}

func (h *HPAStar) ensureGraph(ci int) {
	g := &h.graphs[ci]
	if g.built {
		if len(g.dirtyList) > 0 {
			h.repairDirtyClusters(ci)
		}
		return
	}
	h.buildGraphWithScratch(ci, &h.scratch)
}

func (h *HPAStar) buildGraphWithScratch(ci int, scratch *astarScratch) {
	g := &h.graphs[ci]
	ng := h.ng
	cCols := (ng.Cols + clusterCells - 1) / clusterCells
	cRows := (ng.Rows + clusterCells - 1) / clusterCells

	g.clusterCols = cCols
	g.clusterRows = cRows
	g.portals = g.portals[:0]
	totalClusters := cCols * cRows
	g.clusterNodes = make([][]int32, totalClusters)
	g.dirtyClusters = make([]bool, totalClusters)
	g.dirtyList = g.dirtyList[:0]

	addPortal := func(cx, cy, clX, clY int) int32 {
		cid := clY*cCols + clX
		// Reuse existing portal at the exact same cell if already created on an adjacent border
		for _, pid := range g.clusterNodes[cid] {
			p := &g.portals[pid]
			if p.cellX == cx && p.cellY == cy {
				return pid
			}
		}
		pid := int32(len(g.portals))
		g.portals = append(g.portals, portalNode{
			cellX: cx, cellY: cy, clX: clX, clY: clY,
		})
		g.clusterNodes[cid] = append(g.clusterNodes[cid], pid)
		return pid
	}

	link := func(a, b int32, cost float64) {
		g.portals[a].edges = append(g.portals[a].edges, portalEdge{to: b, cost: cost})
		g.portals[b].edges = append(g.portals[b].edges, portalEdge{to: a, cost: cost})
	}

	// 1. Place border portals along vertical borders between (clX, clY) and (clX+1, clY)
	for clY := 0; clY < cRows; clY++ {
		y0 := clY * clusterCells
		y1 := minInt(y0+clusterCells-1, ng.Rows-1)
		for clX := 0; clX < cCols-1; clX++ {
			bxL := (clX+1)*clusterCells - 1
			bxR := bxL + 1
			if bxR >= ng.Cols {
				continue
			}
			y := y0
			for y <= y1 {
				if !ng.Passable(ci, bxL, y) || !ng.Passable(ci, bxR, y) {
					y++
					continue
				}
				spanStart := y
				for y <= y1 && ng.Passable(ci, bxL, y) && ng.Passable(ci, bxR, y) {
					y++
				}
				spanEnd := y - 1
				emitSpanPortalsVert(ng, ci, spanStart, spanEnd, bxL, bxR, clX, clY, addPortal, link)
			}
		}
	}

	// 2. Place border portals along horizontal borders between (clX, clY) and (clX, clY+1)
	for clY := 0; clY < cRows-1; clY++ {
		byT := (clY+1)*clusterCells - 1
		byB := byT + 1
		if byB >= ng.Rows {
			continue
		}
		for clX := 0; clX < cCols; clX++ {
			x0 := clX * clusterCells
			x1 := minInt(x0+clusterCells-1, ng.Cols-1)
			x := x0
			for x <= x1 {
				if !ng.Passable(ci, x, byT) || !ng.Passable(ci, x, byB) {
					x++
					continue
				}
				spanStart := x
				for x <= x1 && ng.Passable(ci, x, byT) && ng.Passable(ci, x, byB) {
					x++
				}
				spanEnd := x - 1
				emitSpanPortalsHoriz(ng, ci, spanStart, spanEnd, byT, byB, clX, clY, addPortal, link)
			}
		}
	}

	// 3. Connect intra-cluster portals with exact local 16x16 A* weights
	for clY := 0; clY < cRows; clY++ {
		minY := clY * clusterCells
		maxY := minInt(minY+clusterCells-1, ng.Rows-1)
		for clX := 0; clX < cCols; clX++ {
			minX := clX * clusterCells
			maxX := minInt(minX+clusterCells-1, ng.Cols-1)
			nodes := g.clusterNodes[clY*cCols+clX]
			for i := 0; i < len(nodes); i++ {
				pA := g.portals[nodes[i]]
				for j := i + 1; j < len(nodes); j++ {
					pB := g.portals[nodes[j]]
					// Fast O(1) connected-component pre-filter skips impossible pairs
					if !ng.SameComponent(ci, pA.cellX, pA.cellY, pB.cellX, pB.cellY) {
						continue
					}
					_, cost, _, ok := astarGrid(ng, scratch, ci,
						pA.cellX, pA.cellY, pB.cellX, pB.cellY,
						minX, minY, maxX, maxY, 0, true)
					if ok {
						link(nodes[i], nodes[j], cost)
					}
				}
			}
		}
	}

	g.initialPortalCount = len(g.portals)
	g.built = true
}

// repairDirtyClusters locally refreshes border portals and intra-cluster A* weights ONLY for
// the clusters marked dirty by InvalidateRect (typically 1..4 clusters out of 1024).
func (h *HPAStar) repairDirtyClusters(ci int) {
	g := &h.graphs[ci]
	ng := h.ng
	cCols, cRows := g.clusterCols, g.clusterRows
	totalClusters := cCols * cRows

	// If a huge region changed or historical portal churn grew > 3x, compact via clean full rebuild.
	if len(g.dirtyList) > totalClusters/4 || (g.initialPortalCount > 0 && len(g.portals) > g.initialPortalCount*3) {
		g.built = false
		g.dirtyList = g.dirtyList[:0]
		h.ensureGraph(ci)
		return
	}

	sort.Ints(g.dirtyList)

	addPortal := func(cx, cy, clX, clY int) int32 {
		cid := clY*cCols + clX
		for _, pid := range g.clusterNodes[cid] {
			p := &g.portals[pid]
			if p.cellX == cx && p.cellY == cy {
				return pid
			}
		}
		pid := int32(len(g.portals))
		g.portals = append(g.portals, portalNode{
			cellX: cx, cellY: cy, clX: clX, clY: clY,
		})
		g.clusterNodes[cid] = append(g.clusterNodes[cid], pid)
		return pid
	}

	link := func(a, b int32, cost float64) {
		g.portals[a].edges = append(g.portals[a].edges, portalEdge{to: b, cost: cost})
		g.portals[b].edges = append(g.portals[b].edges, portalEdge{to: a, cost: cost})
	}

	stripCrossEdges := func(cid, otherClX, otherClY int) {
		for _, pid := range g.clusterNodes[cid] {
			p := &g.portals[pid]
			dst := p.edges[:0]
			for _, e := range p.edges {
				q := &g.portals[e.to]
				if q.clX == otherClX && q.clY == otherClY {
					continue
				}
				dst = append(dst, e)
			}
			p.edges = dst
		}
	}

	pruneOrphanPortals := func(cid, clX, clY int) {
		nodes := g.clusterNodes[cid]
		kept := nodes[:0]
		for _, pid := range nodes {
			p := &g.portals[pid]
			hasInter := false
			for _, e := range p.edges {
				q := &g.portals[e.to]
				if q.clX != clX || q.clY != clY {
					hasInter = true
					break
				}
			}
			if hasInter {
				kept = append(kept, pid)
			} else {
				p.edges = nil
			}
		}
		g.clusterNodes[cid] = kept
	}

	// 1. Refresh shared borders where BOTH neighboring clusters are dirty
	for _, cid := range g.dirtyList {
		clX := cid % cCols
		clY := cid / cCols

		// Vertical border between (clX, clY) and (clX+1, clY)
		if clX+1 < cCols && g.dirtyClusters[cid+1] {
			cidR := cid + 1
			stripCrossEdges(cid, clX+1, clY)
			stripCrossEdges(cidR, clX, clY)
			pruneOrphanPortals(cid, clX, clY)
			pruneOrphanPortals(cidR, clX+1, clY)

			bxL := (clX+1)*clusterCells - 1
			bxR := bxL + 1
			if bxR < ng.Cols {
				y0 := clY * clusterCells
				y1 := minInt(y0+clusterCells-1, ng.Rows-1)
				y := y0
				for y <= y1 {
					if !ng.Passable(ci, bxL, y) || !ng.Passable(ci, bxR, y) {
						y++
						continue
					}
					spanStart := y
					for y <= y1 && ng.Passable(ci, bxL, y) && ng.Passable(ci, bxR, y) {
						y++
					}
					emitSpanPortalsVert(ng, ci, spanStart, y-1, bxL, bxR, clX, clY, addPortal, link)
				}
			}
		}

		// Horizontal border between (clX, clY) and (clX, clY+1)
		if clY+1 < cRows && g.dirtyClusters[cid+cCols] {
			cidB := cid + cCols
			stripCrossEdges(cid, clX, clY+1)
			stripCrossEdges(cidB, clX, clY)
			pruneOrphanPortals(cid, clX, clY)
			pruneOrphanPortals(cidB, clX, clY+1)

			byT := (clY+1)*clusterCells - 1
			byB := byT + 1
			if byB < ng.Rows {
				x0 := clX * clusterCells
				x1 := minInt(x0+clusterCells-1, ng.Cols-1)
				x := x0
				for x <= x1 {
					if !ng.Passable(ci, x, byT) || !ng.Passable(ci, x, byB) {
						x++
						continue
					}
					spanStart := x
					for x <= x1 && ng.Passable(ci, x, byT) && ng.Passable(ci, x, byB) {
						x++
					}
					emitSpanPortalsHoriz(ng, ci, spanStart, x-1, byT, byB, clX, clY, addPortal, link)
				}
			}
		}
	}

	// 2. Rebuild intra-cluster A* edges ONLY for dirty clusters
	for _, cid := range g.dirtyList {
		clX := cid % cCols
		clY := cid / cCols
		nodes := g.clusterNodes[cid]
		// Strip old intra-cluster edges while keeping valid inter-cluster border edges intact
		for _, pid := range nodes {
			p := &g.portals[pid]
			dst := p.edges[:0]
			for _, e := range p.edges {
				q := &g.portals[e.to]
				if q.clX == clX && q.clY == clY {
					continue
				}
				dst = append(dst, e)
			}
			p.edges = dst
		}

		minX := clX * clusterCells
		maxX := minInt(minX+clusterCells-1, ng.Cols-1)
		minY := clY * clusterCells
		maxY := minInt(minY+clusterCells-1, ng.Rows-1)
		for i := 0; i < len(nodes); i++ {
			pA := g.portals[nodes[i]]
			for j := i + 1; j < len(nodes); j++ {
				pB := g.portals[nodes[j]]
				if !ng.SameComponent(ci, pA.cellX, pA.cellY, pB.cellX, pB.cellY) {
					continue
				}
				_, cost, _, ok := astarGrid(ng, &h.scratch, ci,
					pA.cellX, pA.cellY, pB.cellX, pB.cellY,
					minX, minY, maxX, maxY, 0, true)
				if ok {
					link(nodes[i], nodes[j], cost)
				}
			}
		}
		g.dirtyClusters[cid] = false
	}
	g.dirtyList = g.dirtyList[:0]
}

func emitSpanPortalsVert(
	ng *terrain.NavGrid,
	ci int,
	y0, y1, bxL, bxR, clX, clY int,
	addPortal func(cx, cy, clX, clY int) int32,
	link func(a, b int32, cost float64),
) {
	var chosen []int
	addY := func(py int, minGap int) {
		for _, ey := range chosen {
			if absInt(ey-py) <= minGap {
				return
			}
		}
		chosen = append(chosen, py)
	}

	// 1. Always place portals on any road/bridge crossing this cluster border (including entry/exit
	// lanes when a diagonal or border-grazing road spans >= 6 cells along the seam).
	y := y0
	for y <= y1 {
		if !ng.IsFastRoadCell(bxL, y) && !ng.IsFastRoadCell(bxR, y) {
			y++
			continue
		}
		rs := y
		for y <= y1 && (ng.IsFastRoadCell(bxL, y) || ng.IsFastRoadCell(bxR, y)) {
			y++
		}
		rLen := y - rs
		addY((rs+y-1)/2, 0)
		if rLen >= 6 {
			addY(rs+1, 1)
			addY(y-2, 1)
		}
	}

	// 2. Add balanced open-terrain portals (skipping if a road portal already sits within 2 cells).
	spanLen := y1 - y0 + 1
	if spanLen <= 8 {
		addY((y0+y1)/2, 2)
	} else {
		addY(y0+spanLen/4, 2)
		addY(y1-spanLen/4, 2)
	}

	for _, py := range chosen {
		a := addPortal(bxL, py, clX, clY)
		b := addPortal(bxR, py, clX+1, clY)
		stepCost := 0.5 * (ng.MoveCost(ci, bxL, py) + ng.MoveCost(ci, bxR, py))
		link(a, b, stepCost)
	}
}

func emitSpanPortalsHoriz(
	ng *terrain.NavGrid,
	ci int,
	x0, x1, byT, byB, clX, clY int,
	addPortal func(cx, cy, clX, clY int) int32,
	link func(a, b int32, cost float64),
) {
	var chosen []int
	addX := func(px int, minGap int) {
		for _, ex := range chosen {
			if absInt(ex-px) <= minGap {
				return
			}
		}
		chosen = append(chosen, px)
	}

	// 1. Always place portals on any road/bridge crossing this cluster border (including entry/exit
	// lanes when a diagonal or border-grazing road spans >= 6 cells along the seam).
	x := x0
	for x <= x1 {
		if !ng.IsFastRoadCell(x, byT) && !ng.IsFastRoadCell(x, byB) {
			x++
			continue
		}
		rs := x
		for x <= x1 && (ng.IsFastRoadCell(x, byT) || ng.IsFastRoadCell(x, byB)) {
			x++
		}
		rLen := x - rs
		addX((rs+x-1)/2, 0)
		if rLen >= 6 {
			addX(rs+1, 1)
			addX(x-2, 1)
		}
	}

	// 2. Add balanced open-terrain portals (skipping if a road portal already sits within 2 cells).
	spanLen := x1 - x0 + 1
	if spanLen <= 8 {
		addX((x0+x1)/2, 2)
	} else {
		addX(x0+spanLen/4, 2)
		addX(x1-spanLen/4, 2)
	}

	for _, px := range chosen {
		a := addPortal(px, byT, clX, clY)
		b := addPortal(px, byB, clX, clY+1)
		stepCost := 0.5 * (ng.MoveCost(ci, px, byT) + ng.MoveCost(ci, px, byB))
		link(a, b, stepCost)
	}
}

func (h *HPAStar) findPathHPA(ci, sx, sy, gx, gy int, goalPt vec.Vec2) ([]vec.Vec2, bool, int) {
	g := &h.graphs[ci]
	ng := h.ng
	expanded := 0

	sClX, sClY := sx/clusterCells, sy/clusterCells
	gClX, gClY := gx/clusterCells, gy/clusterCells

	// Temporary virtual start (node N) and goal (node N+1) connected to their cluster's portals
	baseN := len(g.portals)
	startNode := int32(baseN)
	goalNode := int32(baseN + 1)

	sMinX, sMinY := sClX*clusterCells, sClY*clusterCells
	sMaxX, sMaxY := minInt(sMinX+clusterCells-1, ng.Cols-1), minInt(sMinY+clusterCells-1, ng.Rows-1)
	var startEdges []portalEdge
	for _, pid := range g.clusterNodes[sClY*g.clusterCols+sClX] {
		p := g.portals[pid]
		_, cost, exp, ok := astarGrid(ng, &h.scratch, ci, sx, sy, p.cellX, p.cellY, sMinX, sMinY, sMaxX, sMaxY, 0, true)
		expanded += exp
		if ok {
			startEdges = append(startEdges, portalEdge{to: pid, cost: cost})
		}
	}
	if len(startEdges) == 0 {
		return nil, false, expanded
	}

	gMinX, gMinY := gClX*clusterCells, gClY*clusterCells
	gMaxX, gMaxY := minInt(gMinX+clusterCells-1, ng.Cols-1), minInt(gMinY+clusterCells-1, ng.Rows-1)
	goalConnect := make(map[int32]float64, 8)
	for _, pid := range g.clusterNodes[gClY*g.clusterCols+gClX] {
		p := g.portals[pid]
		_, cost, exp, ok := astarGrid(ng, &h.scratch, ci, p.cellX, p.cellY, gx, gy, gMinX, gMinY, gMaxX, gMaxY, 0, true)
		expanded += exp
		if ok {
			goalConnect[pid] = cost
		}
	}
	if len(goalConnect) == 0 {
		return nil, false, expanded
	}

	// Run abstract A* on the portal graph
	sc := &h.gScratch
	sc.ensure(baseN + 2)
	stamp := sc.stamp
	sc.seen[startNode] = stamp
	sc.gScore[startNode] = 0
	sc.parent[startNode] = -1
	sc.push(startNode, octileHeuristic(sx, sy, gx, gy)*minMoveCostHeuristic)

	found := false
	for len(sc.heap) > 0 {
		cur := sc.pop()
		if sc.closed[cur.node] == stamp {
			continue
		}
		sc.closed[cur.node] = stamp
		expanded++

		if cur.node == goalNode {
			found = true
			break
		}

		gCur := sc.gScore[cur.node]
		var edges []portalEdge
		if cur.node == startNode {
			edges = startEdges
		} else {
			edges = g.portals[cur.node].edges
		}
		for _, e := range edges {
			if sc.closed[e.to] == stamp {
				continue
			}
			ngScore := gCur + e.cost
			if sc.seen[e.to] != stamp || ngScore < sc.gScore[e.to]-1e-9 {
				sc.seen[e.to] = stamp
				sc.gScore[e.to] = ngScore
				sc.parent[e.to] = cur.node
				p := g.portals[e.to]
				sc.push(e.to, ngScore+octileHeuristic(p.cellX, p.cellY, gx, gy)*minMoveCostHeuristic)
			}
		}
		if cur.node != startNode {
			if toGoalCost, ok := goalConnect[cur.node]; ok && sc.closed[goalNode] != stamp {
				ngScore := gCur + toGoalCost
				if sc.seen[goalNode] != stamp || ngScore < sc.gScore[goalNode]-1e-9 {
					sc.seen[goalNode] = stamp
					sc.gScore[goalNode] = ngScore
					sc.parent[goalNode] = cur.node
					sc.push(goalNode, ngScore)
				}
			}
		}
	}
	if !found {
		return nil, false, expanded
	}

	// Reconstruct abstract portal sequence [startCell, portal_0, portal_1, ..., goalCell]
	var portalIDs []int32
	for n := sc.parent[goalNode]; n >= 0 && n != startNode; n = sc.parent[n] {
		portalIDs = append(portalIDs, n)
	}
	for i, j := 0, len(portalIDs)-1; i < j; i, j = i+1, j-1 {
		portalIDs[i], portalIDs[j] = portalIDs[j], portalIDs[i]
	}

	// Refine each intra-cluster segment via fast local A* to guarantee collision-free waypoints
	type cellPt struct{ x, y int }
	chain := make([]cellPt, 0, len(portalIDs)+2)
	chain = append(chain, cellPt{sx, sy})
	for _, pid := range portalIDs {
		p := g.portals[pid]
		chain = append(chain, cellPt{p.cellX, p.cellY})
	}
	chain = append(chain, cellPt{gx, gy})

	rawPts := make([]vec.Vec2, 0, len(chain)*8)
	rawPts = append(rawPts, ng.CellCenter(sx, sy))
	for i := 0; i < len(chain)-1; i++ {
		a, b := chain[i], chain[i+1]
		if a == b {
			continue
		}
		// Adjacent inter-cluster step (distance <= 1 cell) needs no A*
		if absInt(a.x-b.x) <= 1 && absInt(a.y-b.y) <= 1 {
			rawPts = append(rawPts, ng.CellCenter(b.x, b.y))
			continue
		}
		minX := clampInt(minInt(a.x, b.x)-2, 0, ng.Cols-1)
		maxX := clampInt(maxInt(a.x, b.x)+2, 0, ng.Cols-1)
		minY := clampInt(minInt(a.y, b.y)-2, 0, ng.Rows-1)
		maxY := clampInt(maxInt(a.y, b.y)+2, 0, ng.Rows-1)
		// Expand bounding box to cover the containing cluster
		clX, clY := a.x/clusterCells, a.y/clusterCells
		minX = minInt(minX, clX*clusterCells)
		maxX = maxInt(maxX, minInt((clX+1)*clusterCells-1, ng.Cols-1))
		minY = minInt(minY, clY*clusterCells)
		maxY = maxInt(maxY, minInt((clY+1)*clusterCells-1, ng.Rows-1))

		seg, _, exp, ok := astarGrid(ng, &h.scratch, ci, a.x, a.y, b.x, b.y, minX, minY, maxX, maxY, 0, true)
		expanded += exp
		if ok {
			for k := 1; k < len(seg); k++ {
				cx := seg[k] % ng.Cols
				cy := seg[k] / ng.Cols
				rawPts = append(rawPts, ng.CellCenter(cx, cy))
			}
		} else {
			rawPts = append(rawPts, ng.CellCenter(b.x, b.y))
		}
	}

	smoothed := SmoothPath(ng, ci, rawPts)
	if len(smoothed) > 1 {
		// Drop starting cell center so the unit steers immediately toward the first real waypoint
		smoothed = smoothed[1:]
	}
	if len(smoothed) > 0 {
		smoothed[len(smoothed)-1] = goalPt
	}
	return smoothed, true, expanded
}

func cellsToSmoothedWaypoints(ng *terrain.NavGrid, ci int, cells []int, goalPt vec.Vec2) []vec.Vec2 {
	raw := make([]vec.Vec2, len(cells))
	for i, idx := range cells {
		raw[i] = ng.CellCenter(idx%ng.Cols, idx/ng.Cols)
	}
	sm := SmoothPath(ng, ci, raw)
	if len(sm) > 1 {
		sm = sm[1:]
	}
	if len(sm) > 0 {
		sm[len(sm)-1] = goalPt
	}
	return sm
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
