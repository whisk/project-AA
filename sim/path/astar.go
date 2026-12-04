package path

import (
	"math"

	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

const diagCost = 1.4142135623730951

var dirs8 = [8][2]int{
	{1, 0}, {-1, 0}, {0, 1}, {0, -1},
	{1, 1}, {1, -1}, {-1, 1}, {-1, -1},
}

// astarScratch holds reusable flat buffers so repeated A* calls do near-zero heap allocations.
type astarScratch struct {
	stamp   uint32
	seen    []uint32
	closed  []uint32
	gScore  []float64
	parent  []int32
	heap    []heapEntry
	size    int
}

type heapEntry struct {
	node int32
	f    float64
}

func (sc *astarScratch) ensure(n int) {
	if sc.size < n {
		sc.size = n
		sc.seen = make([]uint32, n)
		sc.closed = make([]uint32, n)
		sc.gScore = make([]float64, n)
		sc.parent = make([]int32, n)
		sc.stamp = 0
	}
	sc.stamp++
	if sc.stamp == 0 {
		for i := range sc.seen {
			sc.seen[i] = 0
			sc.closed[i] = 0
		}
		sc.stamp = 1
	}
	sc.heap = sc.heap[:0]
}

func (sc *astarScratch) push(node int32, f float64) {
	sc.heap = append(sc.heap, heapEntry{node: node, f: f})
	i := len(sc.heap) - 1
	for i > 0 {
		p := (i - 1) / 2
		if heapLess(sc.heap[i], sc.heap[p]) {
			sc.heap[i], sc.heap[p] = sc.heap[p], sc.heap[i]
			i = p
		} else {
			break
		}
	}
}

func (sc *astarScratch) pop() heapEntry {
	top := sc.heap[0]
	last := len(sc.heap) - 1
	sc.heap[0] = sc.heap[last]
	sc.heap = sc.heap[:last]
	n := len(sc.heap)
	i := 0
	for {
		l := 2*i + 1
		r := l + 1
		sm := i
		if l < n && heapLess(sc.heap[l], sc.heap[sm]) {
			sm = l
		}
		if r < n && heapLess(sc.heap[r], sc.heap[sm]) {
			sm = r
		}
		if sm == i {
			break
		}
		sc.heap[i], sc.heap[sm] = sc.heap[sm], sc.heap[i]
		i = sm
	}
	return top
}

// Deterministic tie-breaking on equal f-scores using node index.
func heapLess(a, b heapEntry) bool {
	if math.Abs(a.f-b.f) > 1e-9 {
		return a.f < b.f
	}
	return a.node < b.node
}

func octileHeuristic(x0, y0, x1, y1 int) float64 {
	dx := x0 - x1
	if dx < 0 {
		dx = -dx
	}
	dy := y0 - y1
	if dy < 0 {
		dy = -dy
	}
	if dx > dy {
		return float64(dx-dy) + float64(dy)*diagCost
	}
	return float64(dy-dx) + float64(dx)*diagCost
}

// astarGrid runs 8-direction no-corner-cutting A* inside the cell box [minX..maxX] x [minY..maxY].
// Returns cell indices (start..goal), total cost, expanded node count, and success.
func astarGrid(
	ng *terrain.NavGrid,
	sc *astarScratch,
	ci int,
	sx, sy, gx, gy int,
	minX, minY, maxX, maxY int,
	maxExpand int,
	useDynamicCost bool,
) ([]int, float64, int, bool) {
	if sx == gx && sy == gy {
		return []int{sy*ng.Cols + sx}, 0, 1, true
	}
	if !ng.Passable(ci, sx, sy) || !ng.Passable(ci, gx, gy) {
		return nil, 0, 0, false
	}

	cols := ng.Cols
	bw := maxX - minX + 1
	bh := maxY - minY + 1
	if bw <= 0 || bh <= 0 {
		return nil, 0, 0, false
	}
	sc.ensure(bw * bh)
	stamp := sc.stamp

	toLocal := func(cx, cy int) int32 {
		return int32((cy-minY)*bw + (cx - minX))
	}
	fromLocal := func(li int32) (int, int) {
		v := int(li)
		return minX + v%bw, minY + v/bw
	}

	startL := toLocal(sx, sy)
	goalL := toLocal(gx, gy)
	sc.seen[startL] = stamp
	sc.gScore[startL] = 0
	sc.parent[startL] = -1
	sc.push(startL, octileHeuristic(sx, sy, gx, gy)*0.77)

	expanded := 0
	for len(sc.heap) > 0 {
		cur := sc.pop()
		if sc.closed[cur.node] == stamp {
			continue
		}
		sc.closed[cur.node] = stamp
		expanded++

		if cur.node == goalL {
			// Reconstruct cell path from goal back to start
			var rev []int
			n := goalL
			for n >= 0 {
				cx, cy := fromLocal(n)
				rev = append(rev, cy*cols+cx)
				n = sc.parent[n]
			}
			for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
				rev[i], rev[j] = rev[j], rev[i]
			}
			return rev, sc.gScore[goalL], expanded, true
		}
		if maxExpand > 0 && expanded >= maxExpand {
			break
		}

		cx, cy := fromLocal(cur.node)
		gCur := sc.gScore[cur.node]

		for d := 0; d < 8; d++ {
			nx := cx + dirs8[d][0]
			ny := cy + dirs8[d][1]
			if nx < minX || nx > maxX || ny < minY || ny > maxY {
				continue
			}
			if !ng.CanStep(ci, cx, cy, nx, ny) {
				continue
			}
			nl := toLocal(nx, ny)
			if sc.closed[nl] == stamp {
				continue
			}
			step := 1.0
			if d >= 4 {
				step = diagCost
			}
			cellMult := 1.0
			if useDynamicCost {
				cellMult = ng.MoveCost(ci, nx, ny)
			}
			ngScore := gCur + step*cellMult
			if sc.seen[nl] != stamp || ngScore < sc.gScore[nl]-1e-9 {
				sc.seen[nl] = stamp
				sc.gScore[nl] = ngScore
				sc.parent[nl] = cur.node
				// Multiply heuristic by road speed inverse (~0.77) to stay admissible on 1.3x roads
				h := octileHeuristic(nx, ny, gx, gy) * 0.77
				sc.push(nl, ngScore+h)
			}
		}
	}
	return nil, 0, expanded, false
}

// SmoothPath applies greedy line-of-sight string-pulling to turn grid steps into clean waypoints.
func SmoothPath(ng *terrain.NavGrid, ci int, pts []vec.Vec2) []vec.Vec2 {
	if len(pts) <= 2 {
		return pts
	}
	out := make([]vec.Vec2, 0, len(pts)/3+2)
	out = append(out, pts[0])
	anchor := 0
	for anchor < len(pts)-1 {
		// Binary/backward scan for furthest visible waypoint from pts[anchor]
		far := anchor + 1
		for probe := len(pts) - 1; probe > anchor+1; probe-- {
			if ng.HasLineOfSight(ci, pts[anchor], pts[probe]) {
				far = probe
				break
			}
		}
		out = append(out, pts[far])
		anchor = far
	}
	return out
}
