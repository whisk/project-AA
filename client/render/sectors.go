package render

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// sectorBorderStrip is a GPU-resident pair of alternating border-post stripe meshes draped tightly
// onto the 3D terrain surface along the boundary between sectors (secA, secB).
type sectorBorderStrip struct {
	secA, secB int
	evenMesh   rl.Mesh // stripes 0, 2, 4, ...
	oddMesh    rl.Mesh // stripes 1, 3, 5, ...
	minX, minY float64
	maxX, maxY float64
}

func (s *sectorBorderStrip) unload() {
	if s.evenMesh.VertexCount > 0 {
		rl.UnloadMesh(&s.evenMesh)
	}
	if s.oddMesh.VertexCount > 0 {
		rl.UnloadMesh(&s.oddMesh)
	}
}

type borderGridPt struct{ x, y int }

// buildSectorBorderStrips extracts the dual border graph from the 2-unit SectorGrid, tracks the
// adjacent (secA, secB) pair for every boundary chain, smooths grid zigzags while locking junctions,
// and builds tightly terrain-draped alternating border-post stripe GPU meshes.
func buildSectorBorderStrips(ter *terrain.Terrain) []sectorBorderStrip {
	sw, sh := ter.SurfCols, ter.SurfRows
	grid := ter.SectorGrid
	if len(grid) != sw*sh || sw < 2 || sh < 2 {
		return nil
	}

	type gridPt = borderGridPt
	type secPair struct{ a, b int }
	type edge struct {
		a, b gridPt
		pair secPair
	}

	normPair := func(s0, s1 int16) secPair {
		a, b := int(s0), int(s1)
		if a > b {
			a, b = b, a
		}
		return secPair{a: a, b: b}
	}

	var edges []edge
	adj := make(map[gridPt][]int)
	addEdge := func(a, b gridPt, s0, s1 int16) {
		idx := len(edges)
		edges = append(edges, edge{a: a, b: b, pair: normPair(s0, s1)})
		adj[a] = append(adj[a], idx)
		adj[b] = append(adj[b], idx)
	}

	// Vertical cell boundaries between (cx, cy) and (cx+1, cy)
	for cy := 0; cy < sh; cy++ {
		for cx := 0; cx+1 < sw; cx++ {
			s0, s1 := grid[cy*sw+cx], grid[cy*sw+cx+1]
			if s0 != s1 {
				addEdge(gridPt{cx + 1, cy}, gridPt{cx + 1, cy + 1}, s0, s1)
			}
		}
	}
	// Horizontal cell boundaries between (cx, cy) and (cx, cy+1)
	for cy := 0; cy+1 < sh; cy++ {
		for cx := 0; cx < sw; cx++ {
			s0, s1 := grid[cy*sw+cx], grid[(cy+1)*sw+cx]
			if s0 != s1 {
				addEdge(gridPt{cx, cy + 1}, gridPt{cx + 1, cy + 1}, s0, s1)
			}
		}
	}

	if len(edges) == 0 {
		return nil
	}

	used := make([]bool, len(edges))
	type rawChain struct {
		pts    []gridPt
		pair   secPair
		closed bool
	}
	var chains []rawChain

	otherEnd := func(e edge, p gridPt) gridPt {
		if e.a == p {
			return e.b
		}
		return e.a
	}

	// 1. Trace all open chains starting at anchor vertices (degree != 2: map borders or triple junctions).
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
				pair := edges[eIdx].pair
				chain := []gridPt{start}
				cur := otherEnd(edges[eIdx], start)
				chain = append(chain, cur)

				for len(adj[cur]) == 2 {
					nextEdge := -1
					for _, cand := range adj[cur] {
						if !used[cand] && edges[cand].pair == pair {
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
				chains = append(chains, rawChain{pts: chain, pair: pair, closed: false})
			}
		}
	}

	// 2. Trace any remaining closed loops (all vertices degree == 2).
	for i, e := range edges {
		if used[i] {
			continue
		}
		used[i] = true
		pair := e.pair
		chain := []gridPt{e.a, e.b}
		cur := e.b
		for {
			nextEdge := -1
			for _, cand := range adj[cur] {
				if !used[cand] && edges[cand].pair == pair {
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
		chains = append(chains, rawChain{pts: chain, pair: pair, closed: true})
	}

	// 3. Smooth, simplify, resample tightly along terrain slopes, and emit alternating stripe quads.
	cs := float64(mapfmt.SurfaceCellSize)
	const (
		halfWidth = 0.22 // sleek ~0.44u thin tactical ribbon
		stripeLen = 3.0  // crisp alternating border-post stripe band length
		drapeStep = 1.2  // dense terrain height sampling so border hugs hills & cliffs cleanly
		liftY     = 0.16 // tiny vertical offset above terrain/water to eliminate z-fighting
	)

	out := make([]sectorBorderStrip, 0, len(chains))
	for _, ch := range chains {
		if len(ch.pts) < 2 {
			continue
		}
		pts := make([]vec.Vec2, len(ch.pts))
		for i, p := range ch.pts {
			pts[i] = vec.V2(float64(p.x)*cs, float64(p.y)*cs)
		}

		pinned := detectSharpOrthoCorners(ch.pts, ch.closed, 3)
		pts = smoothPolylinePinned(pts, pinned, ch.closed, 2, 0.38)
		pts = simplifyPolyline(pts, 0.25)
		pts = resamplePolyline(pts, drapeStep)
		if len(pts) < 2 {
			continue
		}

		strip := sectorBorderStrip{
			secA: ch.pair.a,
			secB: ch.pair.b,
			minX: math.Inf(1),
			minY: math.Inf(1),
			maxX: math.Inf(-1),
			maxY: math.Inf(-1),
		}
		for _, p := range pts {
			if p.X < strip.minX {
				strip.minX = p.X
			}
			if p.X > strip.maxX {
				strip.maxX = p.X
			}
			if p.Y < strip.minY {
				strip.minY = p.Y
			}
			if p.Y > strip.maxY {
				strip.maxY = p.Y
			}
		}

		var evenMB, oddMB MeshBuilder
		sampleVert := func(p vec.Vec2) vec.Vec3 {
			// Sample RawHeightAt so river-centerline borders pass cleanly at water level underneath 3D bridge decks.
			y := math.Max(ter.RawHeightAt(p.X, p.Y), ter.WaterLevel) + liftY
			return vec.V3(p.X, y, p.Y)
		}
		isOpenEstuaryBay := func(p vec.Vec2) bool {
			if ter.RawHeightAt(p.X, p.Y) >= ter.WaterLevel-1.25 {
				return false
			}
			const r = 34.0
			probes := [4]vec.Vec2{
				{X: p.X + r, Y: p.Y},
				{X: p.X - r, Y: p.Y},
				{X: p.X, Y: p.Y + r},
				{X: p.X, Y: p.Y - r},
			}
			for _, q := range probes {
				if ter.RawHeightAt(q.X, q.Y) >= ter.WaterLevel-0.65 {
					return false
				}
			}
			return true
		}

		// Compute true mitered perpendicular offset vectors along the polyline so 90-degree corners
		// form razor-sharp constant-width architectural joints without pinching or rounding.
		norms := make([]vec.Vec2, len(pts))
		for i := range pts {
			if i == 0 {
				d := pts[1].Sub(pts[0])
				if d.LenSq() < 1e-8 {
					norms[i] = vec.V2(0, 1)
				} else {
					norms[i] = d.Norm().Perp()
				}
			} else if i == len(pts)-1 {
				d := pts[i].Sub(pts[i-1])
				if d.LenSq() < 1e-8 {
					norms[i] = vec.V2(0, 1)
				} else {
					norms[i] = d.Norm().Perp()
				}
			} else {
				d0 := pts[i].Sub(pts[i-1])
				d1 := pts[i+1].Sub(pts[i])
				if d0.LenSq() > 1e-8 {
					d0 = d0.Norm()
				}
				if d1.LenSq() > 1e-8 {
					d1 = d1.Norm()
				}
				sum := d0.Add(d1)
				if sum.LenSq() < 1e-8 {
					norms[i] = d1.Perp()
				} else {
					miter := sum.Norm().Perp()
					denom := miter.Dot(d1.Perp())
					scale := 1.0
					if math.Abs(denom) > 0.35 {
						scale = vec.Clamp(1.0/denom, -1.45, 1.45)
					}
					norms[i] = miter.Scale(scale)
				}
			}
		}

		// Walk segments and split cleanly at exact stripeLen boundaries for razor-sharp alternating bands
		cumDist := 0.0
		for i := 0; i+1 < len(pts); i++ {
			a, b := pts[i], pts[i+1]
			na, nb := norms[i], norms[i+1]
			segLen := a.Dist(b)
			if segLen < 1e-4 {
				continue
			}
			if isOpenEstuaryBay(a.Lerp(b, 0.5)) {
				cumDist += segLen
				continue
			}

			la, ra := a.Sub(na.Scale(halfWidth)), a.Add(na.Scale(halfWidth))
			lb, rb := b.Sub(nb.Scale(halfWidth)), b.Add(nb.Scale(halfWidth))

			pos := 0.0
			for pos < segLen-1e-5 {
				bandIdx := int(math.Floor((cumDist + pos) / stripeLen))
				nextBoundary := float64(bandIdx+1)*stripeLen - cumDist
				endPos := math.Min(segLen, nextBoundary)
				if endPos <= pos+1e-5 {
					endPos = math.Min(segLen, pos+0.01)
				}

				t0 := pos / segLen
				t1 := endPos / segLen

				l0 := sampleVert(la.Lerp(lb, t0))
				r0 := sampleVert(ra.Lerp(rb, t0))
				r1 := sampleVert(ra.Lerp(rb, t1))
				l1 := sampleVert(la.Lerp(lb, t1))

				// Winding (l0, r0, r1, l1) faces +Y up toward the top-down camera
				if bandIdx%2 == 0 {
					evenMB.AddQuad(l0, r0, r1, l1, rl.White)
				} else {
					oddMB.AddQuad(l0, r0, r1, l1, rl.White)
				}
				pos = endPos
			}
			cumDist += segLen
		}

		strip.evenMesh = evenMB.Upload()
		strip.oddMesh = oddMB.Upload()
		out = append(out, strip)
	}
	return out
}

func borderStripeColors(ownerA, ownerB int) (col0, col1 rl.Color) {
	// Normalize so owned team is checked symmetrically
	if ownerA > ownerB {
		ownerA, ownerB = ownerB, ownerA
	}
	// Soft translucent border-post stripes so tactical boundaries read clearly without overpowering terrain
	blue := rl.NewColor(56, 138, 224, 126)
	red := rl.NewColor(214, 72, 68, 126)
	white := rl.NewColor(214, 220, 226, 104)

	switch {
	case ownerA == 0 && ownerB == 1:
		// Contested rival frontline: translucent alternating Blue / Red border-post stripes
		return rl.NewColor(56, 138, 224, 142), rl.NewColor(214, 72, 68, 142)
	case ownerA == -1 && ownerB == 0:
		// Blue outer border against neutral
		return blue, white
	case ownerA == -1 && ownerB == 1:
		// Red outer border against neutral
		return red, white
	case ownerA == 0 && ownerB == 0:
		// Internal Blue-Blue border: extra subtle
		return rl.NewColor(56, 138, 224, 88), rl.NewColor(208, 214, 220, 72)
	case ownerA == 1 && ownerB == 1:
		// Internal Red-Red border: extra subtle
		return rl.NewColor(214, 72, 68, 88), rl.NewColor(208, 214, 220, 72)
	default:
		// Neutral-Neutral border: gentle muted slate / off-white dashes
		return rl.NewColor(76, 84, 92, 92), rl.NewColor(192, 198, 204, 82)
	}
}

func drawSectorBorders(strips []sectorBorderStrip, mat rl.Material, view sim.View, minX, minY, maxX, maxY float64) {
	ident := rl.MatrixIdentity()
	for i := range strips {
		s := &strips[i]
		if s.maxX < minX || s.minX > maxX || s.maxY < minY || s.minY > maxY {
			continue
		}
		c0, c1 := borderStripeColors(view.SectorOwner(s.secA), view.SectorOwner(s.secB))
		if s.evenMesh.VertexCount > 0 {
			mat.GetMap(rl.MapDiffuse).Color = c0
			rl.DrawMesh(s.evenMesh, mat, ident)
		}
		if s.oddMesh.VertexCount > 0 {
			mat.GetMap(rl.MapDiffuse).Color = c1
			rl.DrawMesh(s.oddMesh, mat, ident)
		}
	}
}

// detectSharpOrthoCorners marks grid chain vertices that form a clean 90-degree turn between
// straight horizontal/vertical runs of at least minRun steps on both sides, so flat-land and
// road-crossing corners remain razor-sharp while 1-2 step curved cliff/shoreline staircases smooth out.
func detectSharpOrthoCorners(pts []borderGridPt, closed bool, minRun int) []bool {
	n := len(pts)
	pinned := make([]bool, n)
	if n < 2*minRun+1 {
		return pinned
	}
	stepDir := func(a, b borderGridPt) [2]int {
		return [2]int{b.x - a.x, b.y - a.y}
	}
	if closed {
		m := n - 1
		if m < 2*minRun {
			return pinned
		}
		for i := 0; i < m; i++ {
			dIn := stepDir(pts[(i+m-1)%m], pts[i])
			dOut := stepDir(pts[i], pts[(i+1)%m])
			if dIn == dOut {
				continue
			}
			ok := true
			for s := 2; s <= minRun; s++ {
				if stepDir(pts[(i+m-s)%m], pts[(i+m-s+1)%m]) != dIn {
					ok = false
					break
				}
				if stepDir(pts[(i+s-1)%m], pts[(i+s)%m]) != dOut {
					ok = false
					break
				}
			}
			if ok {
				pinned[i] = true
			}
		}
		pinned[m] = pinned[0]
		return pinned
	}

	for i := minRun; i < n-minRun; i++ {
		dIn := stepDir(pts[i-1], pts[i])
		dOut := stepDir(pts[i], pts[i+1])
		if dIn == dOut {
			continue
		}
		ok := true
		for s := 2; s <= minRun; s++ {
			if stepDir(pts[i-s], pts[i-s+1]) != dIn || stepDir(pts[i+s-1], pts[i+s]) != dOut {
				ok = false
				break
			}
		}
		if ok {
			pinned[i] = true
		}
	}
	return pinned
}

func smoothPolylinePinned(pts []vec.Vec2, pinned []bool, closed bool, iters int, alpha float64) []vec.Vec2 {
	n := len(pts)
	if n < 3 {
		return pts
	}
	cur := append([]vec.Vec2(nil), pts...)
	next := make([]vec.Vec2, n)
	for it := 0; it < iters; it++ {
		copy(next, cur)
		if closed {
			m := n - 1
			for i := 0; i < m; i++ {
				if len(pinned) == n && pinned[i] {
					continue
				}
				prev := cur[(i+m-1)%m]
				succ := cur[(i+1)%m]
				avg := prev.Add(succ).Scale(0.5)
				next[i] = cur[i].Lerp(avg, alpha)
			}
			next[m] = next[0]
		} else {
			for i := 1; i < n-1; i++ {
				if len(pinned) == n && pinned[i] {
					continue
				}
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
