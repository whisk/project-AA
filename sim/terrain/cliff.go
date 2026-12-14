package terrain

import (
	"math"

	"github.com/whisk/project-aa/vec"
)

type rawSeg struct {
	a, b vec.Vec2
}

// traceCliffs extracts oriented cliff polyline segments at Physics.MaxSlope.
func (t *Terrain) traceCliffs() []CliffSegment {
	return t.traceCliffsAt(t.GameData.Physics.MaxSlope)
}

// traceCliffsAt extracts oriented cliff polyline segments using marching squares over the
// slope > thresh boundary (specifically the uphill edge of cliff bands), then simplifies
// chained polylines with Ramer-Douglas-Peucker.
func (t *Terrain) traceCliffsAt(thresh float64) []CliffSegment {
	w, h := t.Width, t.Height

	// Sample scalar cliff-ness field on a 2-unit grid for clean, fast contour extraction.
	const step = 2
	gw := (w-1)/step + 1
	gh := (h-1)/step + 1
	field := make([]float64, gw*gh)
	for gy := 0; gy < gh; gy++ {
		py := gy * step
		if py >= h {
			py = h - 1
		}
		for gx := 0; gx < gw; gx++ {
			px := gx * step
			if px >= w {
				px = w - 1
			}
			// Never emit a terrain cliff wall across an intact 3D bridge deck or abutment ramp.
			if len(t.Bridges) > 0 {
				if _, _, _, _, onDeck := t.BridgeDeckAt(float64(px), float64(py)); onDeck {
					field[gy*gw+gx] = -thresh
					continue
				}
			}
			// Take max over local vertex + sub-pixel edge/quad steps so sharp 1-pixel ledges
			// aren't smoothed below thresh by integer central-difference sampling.
			sl := t.SlopeAt(float64(px), float64(py))
			for dy := 0; dy < step && py+dy < h; dy++ {
				wy := py + dy
				for dx := 0; dx < step && px+dx < w; dx++ {
					wx := px + dx
					if wx+1 < w && wy+1 < h {
						if qs := t.SlopeAt(float64(wx)+0.5, float64(wy)+0.5); qs > sl {
							sl = qs
						}
					}
					h0 := float64(t.Heights[wy*w+wx])
					if wx+1 < w {
						if dh := math.Abs(float64(t.Heights[wy*w+(wx+1)]) - h0); dh > sl {
							sl = dh
						}
					}
					if wy+1 < h {
						if dh := math.Abs(float64(t.Heights[(wy+1)*w+wx]) - h0); dh > sl {
							sl = dh
						}
					}
				}
			}
			field[gy*gw+gx] = sl - thresh
		}
	}

	var segs []rawSeg

	interp := func(x0, y0, v0, x1, y1, v1 float64) vec.Vec2 {
		denom := v1 - v0
		u := 0.5
		if math.Abs(denom) > 1e-9 {
			u = vec.Clamp(-v0/denom, 0, 1)
		}
		return vec.V2(x0+(x1-x0)*u, y0+(y1-y0)*u)
	}

	// Marching squares lookup table (edges: 0=top, 1=right, 2=bottom, 3=left)
	msTable := [16][][2]int{
		nil,
		{{3, 2}},
		{{2, 1}},
		{{3, 1}},
		{{1, 0}},
		{{3, 0}, {1, 2}},
		{{2, 0}},
		{{3, 0}},
		{{0, 3}},
		{{0, 2}},
		{{0, 1}, {2, 3}},
		{{0, 1}},
		{{1, 3}},
		{{1, 2}},
		{{2, 3}},
		nil,
	}

	for gy := 0; gy < gh-1; gy++ {
		y0 := float64(gy * step)
		y1 := float64((gy + 1) * step)
		for gx := 0; gx < gw-1; gx++ {
			x0 := float64(gx * step)
			x1 := float64((gx + 1) * step)

			v0 := field[gy*gw+gx]       // top-left
			v1 := field[gy*gw+(gx+1)]   // top-right
			v2 := field[(gy+1)*gw+gx+1] // bottom-right
			v3 := field[(gy+1)*gw+gx]   // bottom-left

			mask := 0
			if v0 > 0 {
				mask |= 8
			}
			if v1 > 0 {
				mask |= 4
			}
			if v2 > 0 {
				mask |= 2
			}
			if v3 > 0 {
				mask |= 1
			}
			pairs := msTable[mask]
			if len(pairs) == 0 {
				continue
			}

			var edgePt [4]vec.Vec2
			edgePt[0] = interp(x0, y0, v0, x1, y0, v1) // top
			edgePt[1] = interp(x1, y0, v1, x1, y1, v2) // right
			edgePt[2] = interp(x0, y1, v3, x1, y1, v2) // bottom
			edgePt[3] = interp(x0, y0, v0, x0, y1, v3) // left

			for _, p := range pairs {
				a := edgePt[p[0]]
				b := edgePt[p[1]]
				if a.DistSq(b) < 0.04 {
					continue
				}
				segs = append(segs, rawSeg{a: a, b: b})
			}
		}
	}

	// Chain neighboring segments into polylines, simplify with RDP, and attach downhill normals.
	polylines := chainSegments(segs)
	var out []CliffSegment
	for _, pl := range polylines {
		simp := simplifyRDP(pl, 0.75)
		for i := 0; i+1 < len(simp); i++ {
			a, b := simp[i], simp[i+1]
			mid := a.Lerp(b, 0.5)
			edgeDir := b.Sub(a).Norm()
			// Candidate normals perpendicular to edge
			n1 := edgeDir.Perp()
			// Downhill direction is opposite the height gradient
			grad := t.GradientAt(mid.X, mid.Y)
			downhill := grad.Neg()
			normal := n1
			if normal.Dot(downhill) < 0 {
				normal = normal.Neg()
			}
			// Estimate cliff top height slightly uphill from the contour
			uphillPt := mid.Sub(normal.Scale(2.0))
			topH := math.Max(t.HeightAt(mid.X, mid.Y), t.HeightAt(uphillPt.X, uphillPt.Y))
			out = append(out, CliffSegment{
				A:              a,
				B:              b,
				DownhillNormal: normal,
				TopHeight:      topH,
			})
		}
	}
	return out
}

func chainSegments(segs []rawSeg) [][]vec.Vec2 {
	if len(segs) == 0 {
		return nil
	}
	type key struct{ x, y int }
	quant := func(v vec.Vec2) key {
		return key{x: int(math.Round(v.X * 16)), y: int(math.Round(v.Y * 16))}
	}
	adj := make(map[key][]int, len(segs)*2)
	for i, s := range segs {
		ka, kb := quant(s.a), quant(s.b)
		adj[ka] = append(adj[ka], i)
		adj[kb] = append(adj[kb], i)
	}
	used := make([]bool, len(segs))
	var chains [][]vec.Vec2

	for i := range segs {
		if used[i] {
			continue
		}
		used[i] = true
		chain := []vec.Vec2{segs[i].a, segs[i].b}

		// Extend forward
		for {
			cur := chain[len(chain)-1]
			kc := quant(cur)
			nextIdx := -1
			var nextPt vec.Vec2
			for _, cand := range adj[kc] {
				if used[cand] {
					continue
				}
				if quant(segs[cand].a) == kc {
					nextIdx = cand
					nextPt = segs[cand].b
					break
				}
				if quant(segs[cand].b) == kc {
					nextIdx = cand
					nextPt = segs[cand].a
					break
				}
			}
			if nextIdx < 0 {
				break
			}
			used[nextIdx] = true
			chain = append(chain, nextPt)
		}

		// Extend backward
		for {
			cur := chain[0]
			kc := quant(cur)
			prevIdx := -1
			var prevPt vec.Vec2
			for _, cand := range adj[kc] {
				if used[cand] {
					continue
				}
				if quant(segs[cand].a) == kc {
					prevIdx = cand
					prevPt = segs[cand].b
					break
				}
				if quant(segs[cand].b) == kc {
					prevIdx = cand
					prevPt = segs[cand].a
					break
				}
			}
			if prevIdx < 0 {
				break
			}
			used[prevIdx] = true
			chain = append([]vec.Vec2{prevPt}, chain...)
		}

		chains = append(chains, chain)
	}
	return chains
}

func simplifyRDP(pts []vec.Vec2, eps float64) []vec.Vec2 {
	if len(pts) <= 2 {
		return pts
	}
	a, b := pts[0], pts[len(pts)-1]
	maxDist := -1.0
	idx := 0
	for i := 1; i < len(pts)-1; i++ {
		d := pointToSegmentDist(pts[i], a, b)
		if d > maxDist {
			maxDist = d
			idx = i
		}
	}
	if maxDist > eps {
		left := simplifyRDP(pts[:idx+1], eps)
		right := simplifyRDP(pts[idx:], eps)
		out := make([]vec.Vec2, 0, len(left)+len(right)-1)
		out = append(out, left[:len(left)-1]...)
		out = append(out, right...)
		return out
	}
	return []vec.Vec2{a, b}
}

func pointToSegmentDist(p, a, b vec.Vec2) float64 {
	ab := b.Sub(a)
	l2 := ab.LenSq()
	if l2 < 1e-12 {
		return p.Dist(a)
	}
	t := vec.Clamp(p.Sub(a).Dot(ab)/l2, 0, 1)
	proj := a.Add(ab.Scale(t))
	return p.Dist(proj)
}
