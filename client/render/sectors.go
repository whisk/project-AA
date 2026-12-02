package render

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// sectorPolyline is a pre-draped 3D polyline (in raylib Y-up coordinates) with a 2D world AABB
// for fast culling.
type sectorPolyline struct {
	pts        []rl.Vector3
	minX, minY float64
	maxX, maxY float64
}

// buildSectorBorderPolylines extracts the dual border graph from the 2-unit SectorGrid,
// chains edges between anchor junctions (degree != 2), smooths stair-steps while locking
// junction points, and drapes the resulting polylines onto the heightmap.
func buildSectorBorderPolylines(ter *terrain.Terrain) []sectorPolyline {
	sw, sh := ter.SurfCols, ter.SurfRows
	grid := ter.SectorGrid
	if len(grid) != sw*sh || sw < 2 || sh < 2 {
		return nil
	}

	type gridPt struct{ x, y int }
	type edge struct{ a, b gridPt }

	var edges []edge
	adj := make(map[gridPt][]int)
	addEdge := func(a, b gridPt) {
		idx := len(edges)
		edges = append(edges, edge{a: a, b: b})
		adj[a] = append(adj[a], idx)
		adj[b] = append(adj[b], idx)
	}

	// Vertical cell boundaries between (cx, cy) and (cx+1, cy)
	for cy := 0; cy < sh; cy++ {
		for cx := 0; cx+1 < sw; cx++ {
			if grid[cy*sw+cx] != grid[cy*sw+cx+1] {
				addEdge(gridPt{cx + 1, cy}, gridPt{cx + 1, cy + 1})
			}
		}
	}
	// Horizontal cell boundaries between (cx, cy) and (cx, cy+1)
	for cy := 0; cy+1 < sh; cy++ {
		for cx := 0; cx < sw; cx++ {
			if grid[cy*sw+cx] != grid[(cy+1)*sw+cx] {
				addEdge(gridPt{cx, cy + 1}, gridPt{cx + 1, cy + 1})
			}
		}
	}

	if len(edges) == 0 {
		return nil
	}

	used := make([]bool, len(edges))
	var chains [][]gridPt
	var isLoop []bool

	otherEnd := func(e edge, p gridPt) gridPt {
		if e.a == p {
			return e.b
		}
		return e.a
	}

	// 1. Trace all open chains starting at anchor vertices (degree != 2: map borders or triple junctions).
	// Iterate in deterministic grid order so output is stable.
	for vy := 0; vy <= sh; vy++ {
		for vx := 0; vx <= sw; vx++ {
			start := gridPt{vx, vy}
			inc := adj[start]
			if len(inc) == 0 || len(inc) == 2 {
				continue
			}
			for _, eIdx := range inc {
				if used[eIdx] {
					continue
				}
				used[eIdx] = true
				chain := []gridPt{start}
				cur := otherEnd(edges[eIdx], start)
				chain = append(chain, cur)

				for len(adj[cur]) == 2 {
					nextEdge := -1
					for _, cand := range adj[cur] {
						if !used[cand] {
							nextEdge = cand
							break
						}
					}
					if nextEdge < 0 {
						break
					}
					used[nextEdge] = true
					cur = otherEnd(edges[nextEdge], cur)
					chain = append(chain, cur)
				}
				chains = append(chains, chain)
				isLoop = append(isLoop, false)
			}
		}
	}

	// 2. Trace any remaining closed loops (all vertices degree == 2).
	for i, e := range edges {
		if used[i] {
			continue
		}
		used[i] = true
		chain := []gridPt{e.a, e.b}
		cur := e.b
		for {
			nextEdge := -1
			for _, cand := range adj[cur] {
				if !used[cand] {
					nextEdge = cand
					break
				}
			}
			if nextEdge < 0 {
				break
			}
			used[nextEdge] = true
			cur = otherEnd(edges[nextEdge], cur)
			chain = append(chain, cur)
		}
		chains = append(chains, chain)
		isLoop = append(isLoop, true)
	}

	// Convert chains to world coordinates, smooth stair-steps while preserving junctions, and drape on heightmap.
	cs := float64(mapfmt.SurfaceCellSize)
	out := make([]sectorPolyline, 0, len(chains))
	for ci, ch := range chains {
		if len(ch) < 2 {
			continue
		}
		pts := make([]vec.Vec2, len(ch))
		for i, p := range ch {
			pts[i] = vec.V2(float64(p.x)*cs, float64(p.y)*cs)
		}

		// Laplacian smoothing removes 2-unit grid zigzags while keeping anchor endpoints exact.
		pts = smoothPolyline(pts, isLoop[ci], 4, 0.5)
		pts = simplifyPolyline(pts, 0.35)
		pts = resamplePolyline(pts, 4.0)

		pl := sectorPolyline{
			pts:  make([]rl.Vector3, len(pts)),
			minX: math.Inf(1),
			minY: math.Inf(1),
			maxX: math.Inf(-1),
			maxY: math.Inf(-1),
		}
		for i, p := range pts {
			if p.X < pl.minX {
				pl.minX = p.X
			}
			if p.X > pl.maxX {
				pl.maxX = p.X
			}
			if p.Y < pl.minY {
				pl.minY = p.Y
			}
			if p.Y > pl.maxY {
				pl.maxY = p.Y
			}
			h := math.Max(ter.HeightAt(p.X, p.Y), ter.WaterLevel) + 0.20
			pl.pts[i] = rl.NewVector3(float32(p.X), float32(h), float32(p.Y))
		}
		out = append(out, pl)
	}
	return out
}

func smoothPolyline(pts []vec.Vec2, closed bool, iters int, alpha float64) []vec.Vec2 {
	n := len(pts)
	if n < 3 {
		return pts
	}
	cur := append([]vec.Vec2(nil), pts...)
	next := make([]vec.Vec2, n)
	for it := 0; it < iters; it++ {
		copy(next, cur)
		if closed {
			// Last point duplicates first point in closed chains
			m := n - 1
			for i := 0; i < m; i++ {
				prev := cur[(i+m-1)%m]
				succ := cur[(i+1)%m]
				avg := prev.Add(succ).Scale(0.5)
				next[i] = cur[i].Lerp(avg, alpha)
			}
			next[m] = next[0]
		} else {
			for i := 1; i < n-1; i++ {
				avg := cur[i-1].Add(cur[i+1]).Scale(0.5)
				next[i] = cur[i].Lerp(avg, alpha)
			}
		}
		cur, next = next, cur
	}
	return cur
}

func simplifyPolyline(pts []vec.Vec2, eps float64) []vec.Vec2 {
	if len(pts) <= 2 {
		return pts
	}
	a, b := pts[0], pts[len(pts)-1]
	maxDist := -1.0
	idx := 0
	for i := 1; i < len(pts)-1; i++ {
		d := ptSegDist(pts[i], a, b)
		if d > maxDist {
			maxDist = d
			idx = i
		}
	}
	if maxDist > eps {
		left := simplifyPolyline(pts[:idx+1], eps)
		right := simplifyPolyline(pts[idx:], eps)
		out := make([]vec.Vec2, 0, len(left)+len(right)-1)
		out = append(out, left[:len(left)-1]...)
		out = append(out, right...)
		return out
	}
	return []vec.Vec2{a, b}
}

func ptSegDist(p, a, b vec.Vec2) float64 {
	ab := b.Sub(a)
	l2 := ab.LenSq()
	if l2 < 1e-12 {
		return p.Dist(a)
	}
	t := vec.Clamp(p.Sub(a).Dot(ab)/l2, 0, 1)
	return p.Dist(a.Add(ab.Scale(t)))
}

// resamplePolyline subdivides segments longer than maxStep so lines drape smoothly over hills and cliffs.
func resamplePolyline(pts []vec.Vec2, maxStep float64) []vec.Vec2 {
	if len(pts) < 2 {
		return pts
	}
	out := make([]vec.Vec2, 0, len(pts))
	out = append(out, pts[0])
	for i := 0; i+1 < len(pts); i++ {
		a, b := pts[i], pts[i+1]
		d := a.Dist(b)
		steps := int(math.Ceil(d / maxStep))
		if steps < 1 {
			steps = 1
		}
		for s := 1; s <= steps; s++ {
			out = append(out, a.Lerp(b, float64(s)/float64(steps)))
		}
	}
	return out
}

func drawSectorBorders(lines []sectorPolyline, minX, minY, maxX, maxY float64) {
	col := rl.NewColor(246, 242, 206, 175)
	for i := range lines {
		pl := &lines[i]
		if pl.maxX < minX || pl.minX > maxX || pl.maxY < minY || pl.minY > maxY {
			continue
		}
		for j := 0; j+1 < len(pl.pts); j++ {
			rl.DrawLine3D(pl.pts[j], pl.pts[j+1], col)
		}
	}
}
