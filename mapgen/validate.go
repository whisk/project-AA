package mapgen

import (
	"fmt"
	"math"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// ValidationIssue describes a problem found during map validation, annotated with sketch-cell coordinates.
type ValidationIssue struct {
	Severity   string // "error" or "warning"
	SketchCell [2]int
	Message    string
}

func (v ValidationIssue) String() string {
	return fmt.Sprintf("[%s] cell (%d,%d): %s", v.Severity, v.SketchCell[0], v.SketchCell[1], v.Message)
}

type classRadius struct {
	Name   string
	Radius float64
}

var validateClasses = []classRadius{
	{"S", 1.5},
	{"M", 2.2},
	{"L", 3.2},
	{"XL", 5.5},
}

// Validate checks marker clearance/hazards and reachability for every size class.
func Validate(pkg *mapfmt.MapPackage, exp *mapfmt.Sketch, cfg RefineConfig) []ValidationIssue {
	var issues []ValidationIssue
	sw, sh := pkg.SurfaceCols(), pkg.SurfaceRows()
	w, h := pkg.Meta.Width, pkg.Meta.Height
	cs := float64(mapfmt.SurfaceCellSize)

	// Build impassable cell mask on the 2-unit grid: deep water (>0.46u universal wade depth), lava, cliffs, static obstacles.
	wl := pkg.Meta.WaterLevel
	impassable := make([]bool, sw*sh)
	for cy := 0; cy < sh; cy++ {
		for cx := 0; cx < sw; cx++ {
			idx := cy*sw + cx
			if pkg.Surfaces[idx] == SurfLava || pkg.Surfaces[idx] == SurfWater {
				impassable[idx] = true
				continue
			}
			// Match sim/terrain/nav.go universal wading depth (scout_buggy 0.55*0.88 = 0.484u):
			// shallow wading fords (<= 0.46u) are passable for all classes; deeper water is impassable to wheels.
			x0, y0 := cx*mapfmt.SurfaceCellSize, cy*mapfmt.SurfaceCellSize
			maxDepth := 0.0
			for dy := 0; dy < 2; dy++ {
				yy := clampInt(y0+dy, 0, h-1)
				for dx := 0; dx < 2; dx++ {
					xx := clampInt(x0+dx, 0, w-1)
					if d := wl - float64(pkg.Heights[yy*w+xx]); d > maxDepth {
						maxDepth = d
					}
				}
			}
			if maxDepth > 0.46 {
				impassable[idx] = true
				continue
			}
			// Check the 2x2 heightmap pixels covered by this cell for any cliff-class slope.
			if cellMaxSlope(pkg.Heights, w, h, cx*mapfmt.SurfaceCellSize, cy*mapfmt.SurfaceCellSize) > cfg.MaxSlope {
				impassable[idx] = true
			}
		}
	}

	// Bridges span water/lava: cells covered by an intact bridge segment are passable.
	for _, br := range pkg.Meta.Bridges {
		for _, seg := range br.Segments {
			if seg.Destroyed {
				continue
			}
			halfW := seg.Width * 0.5
			if halfW <= 0 {
				halfW = br.Width * 0.5
			}
			if halfW <= 0 {
				halfW = 3.0
			}
			halfL := seg.Length * 0.5
			if halfL <= 0 {
				halfL = 4.5
			}
			poly := makeRectPoly(seg.Pos, halfL+0.35, halfW, seg.Angle)
			r := math.Hypot(halfL+0.35, halfW) + 2.0
			cx0 := clampInt(int(math.Floor(seg.Pos.X-r))/mapfmt.SurfaceCellSize, 0, sw-1)
			cx1 := clampInt(int(math.Ceil(seg.Pos.X+r))/mapfmt.SurfaceCellSize, 0, sw-1)
			cy0 := clampInt(int(math.Floor(seg.Pos.Y-r))/mapfmt.SurfaceCellSize, 0, sh-1)
			cy1 := clampInt(int(math.Ceil(seg.Pos.Y+r))/mapfmt.SurfaceCellSize, 0, sh-1)
			for cy := cy0; cy <= cy1; cy++ {
				wy := float64(cy*mapfmt.SurfaceCellSize) + 1.0
				for cx := cx0; cx <= cx1; cx++ {
					wx := float64(cx*mapfmt.SurfaceCellSize) + 1.0
					if pointInConvexPoly(vec.V2(wx, wy), poly) {
						impassable[cy*sw+cx] = false
					}
				}
			}
		}
	}

	// Rasterize obstacle footprints via bounding boxes instead of scanning all obstacles per cell.
	for _, obs := range pkg.Meta.Obstacles {
		if obs.Type == "bush" || obs.Type == "reeds" || len(obs.Polygon) < 3 {
			continue
		}
		minX, maxX := obs.Polygon[0].X, obs.Polygon[0].X
		minY, maxY := obs.Polygon[0].Y, obs.Polygon[0].Y
		for _, p := range obs.Polygon[1:] {
			if p.X < minX {
				minX = p.X
			}
			if p.X > maxX {
				maxX = p.X
			}
			if p.Y < minY {
				minY = p.Y
			}
			if p.Y > maxY {
				maxY = p.Y
			}
		}
		cx0 := clampInt(int(math.Floor(minX))/mapfmt.SurfaceCellSize, 0, sw-1)
		cx1 := clampInt(int(math.Ceil(maxX))/mapfmt.SurfaceCellSize, 0, sw-1)
		cy0 := clampInt(int(math.Floor(minY))/mapfmt.SurfaceCellSize, 0, sh-1)
		cy1 := clampInt(int(math.Ceil(maxY))/mapfmt.SurfaceCellSize, 0, sh-1)
		for cy := cy0; cy <= cy1; cy++ {
			wy := float64(cy*mapfmt.SurfaceCellSize + 1)
			for cx := cx0; cx <= cx1; cx++ {
				idx := cy*sw + cx
				if impassable[idx] {
					continue
				}
				wx := float64(cx*mapfmt.SurfaceCellSize + 1)
				if pointInConvexPoly(vec.V2(wx, wy), obs.Polygon) {
					impassable[idx] = true
				}
			}
		}
	}

	// Compute clearance from cell centre to nearest impassable cell boundary.
	clearance := computeBoundaryClearance(impassable, sw, sh, cs)

	// Helper to check a marker's pad for hazards / clearance.
	checkMarker := func(label string, pos vec.Vec2, sketchCell [2]int, minClearance float64) {
		cx := clampInt(int(pos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
		cy := clampInt(int(pos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
		idx := cy*sw + cx
		hx := clampInt(int(pos.X), 0, w-1)
		hy := clampInt(int(pos.Y), 0, h-1)
		if pkg.Surfaces[idx] == SurfWater || pkg.Surfaces[idx] == SurfLava || float64(pkg.Heights[hy*w+hx]) < wl-0.05 {
			issues = append(issues, ValidationIssue{
				Severity:   "error",
				SketchCell: sketchCell,
				Message:    fmt.Sprintf("%s is placed in water/lava hazard", label),
			})
			return
		}
		if impassable[idx] || clearance[idx] < minClearance {
			issues = append(issues, ValidationIssue{
				Severity:   "error",
				SketchCell: sketchCell,
				Message:    fmt.Sprintf("%s has insufficient clearance (%.1f < %.1f)", label, clearance[idx], minClearance),
			})
		}
	}

	for _, hq := range pkg.Meta.HQs {
		checkMarker(fmt.Sprintf("HQ %d", hq.Player), hq.Pos, hq.SketchCell, 3.0)
	}
	for _, fac := range pkg.Meta.Factories {
		checkMarker(fmt.Sprintf("Factory %d", fac.ID), fac.Pos, fac.SketchCell, 2.5)
	}
	for _, sec := range pkg.Meta.Sectors {
		if sec.HasFlag {
			checkMarker(sec.Name+" flag", sec.FlagPos, sec.SketchCell, 2.0)
		}
	}
	for _, veh := range pkg.Meta.AbandonedVehicles {
		checkMarker(fmt.Sprintf("Vehicle %s", veh.Type), veh.Pos, veh.SketchCell, 2.0)
	}

	// Check reachability from HQ 0 to HQ 1 and all flags/factories for each size class.
	if len(pkg.Meta.HQs) >= 1 {
		hq0Idx := 0
		for i, hq := range pkg.Meta.HQs {
			if hq.Player == 0 {
				hq0Idx = i
				break
			}
		}
		hq0 := pkg.Meta.HQs[hq0Idx]
		startX := clampInt(int(hq0.Pos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
		startY := clampInt(int(hq0.Pos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)

		for _, cls := range validateClasses {
			distMap := bfsDistance(clearance, sw, sh, startX, startY, cls.Radius)

			for i, hq := range pkg.Meta.HQs {
				if i == hq0Idx {
					continue
				}
				gx := clampInt(int(hq.Pos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
				gy := clampInt(int(hq.Pos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
				if distMap[gy*sw+gx] < 0 {
					issues = append(issues, ValidationIssue{
						Severity:   "error",
						SketchCell: hq.SketchCell,
						Message:    fmt.Sprintf("HQ %d is unreachable from HQ %d for class %s", hq.Player, hq0.Player, cls.Name),
					})
				}
			}

			for _, sec := range pkg.Meta.Sectors {
				if !sec.HasFlag {
					continue
				}
				gx := clampInt(int(sec.FlagPos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
				gy := clampInt(int(sec.FlagPos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
				if distMap[gy*sw+gx] < 0 {
					issues = append(issues, ValidationIssue{
						Severity:   "error",
						SketchCell: sec.SketchCell,
						Message:    fmt.Sprintf("%s flag is unreachable from HQ %d for class %s", sec.Name, hq0.Player, cls.Name),
					})
				}
			}

			for _, fac := range pkg.Meta.Factories {
				gx := clampInt(int(fac.Pos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
				gy := clampInt(int(fac.Pos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
				if distMap[gy*sw+gx] < 0 {
					issues = append(issues, ValidationIssue{
						Severity:   "error",
						SketchCell: fac.SketchCell,
						Message:    fmt.Sprintf("Factory %d is unreachable from HQ %d for class %s", fac.ID, hq0.Player, cls.Name),
					})
				}
			}

			// Symmetry fairness check: verify symmetric HQ-to-center / HQ0->HQ1 == HQ1->HQ0 distances.
			if exp != nil && exp.Symmetry != mapfmt.SymmetryNone && len(pkg.Meta.HQs) >= 2 {
				hq1Idx := 1
				if hq0Idx == 1 {
					hq1Idx = 0
				}
				for i, hq := range pkg.Meta.HQs {
					if i != hq0Idx && hq.Player == 1 {
						hq1Idx = i
						break
					}
				}
				hq1 := pkg.Meta.HQs[hq1Idx]
				x1 := clampInt(int(hq1.Pos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
				y1 := clampInt(int(hq1.Pos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
				d01 := distMap[y1*sw+x1]
				if d01 >= 0 {
					dist1 := bfsDistance(clearance, sw, sh, x1, y1, cls.Radius)
					d10 := dist1[startY*sw+startX]
					if d10 < 0 || absInt(d01-d10) > 2 {
						issues = append(issues, ValidationIssue{
							Severity:   "warning",
							SketchCell: hq1.SketchCell,
							Message:    fmt.Sprintf("asymmetric HQ-to-HQ path length for class %s (%d vs %d)", cls.Name, d01, d10),
						})
					}
				}
			}
		}
	}

	return issues
}

func cellMaxSlope(heights []float32, w, h, x0, y0 int) float64 {
	maxS := 0.0
	for dy := 0; dy < mapfmt.SurfaceCellSize; dy++ {
		for dx := 0; dx < mapfmt.SurfaceCellSize; dx++ {
			s := localMaxSlope(heights, w, h, clampInt(x0+dx, 0, w-1), clampInt(y0+dy, 0, h-1))
			if s > maxS {
				maxS = s
			}
		}
	}
	return maxS
}

// computeBoundaryClearance computes the Euclidean distance from each cell's centre to the boundary
// of the nearest impassable cell (or map edge).
func computeBoundaryClearance(impassable []bool, sw, sh int, cellSize float64) []float64 {
	// Chamfer/Euclidean distance transform via Felzenszwalb-Huttenlocher 1D squared distance transform,
	// then convert centre-to-centre distance to centre-to-boundary distance.
	const inf = 1e12
	f := make([]float64, sw*sh)
	for i, imp := range impassable {
		if imp {
			f[i] = 0
		} else {
			f[i] = inf
		}
	}

	// Pass 1: columns
	d1 := make([]float64, sw*sh)
	colIn := make([]float64, sh)
	colOut := make([]float64, sh)
	v := make([]int, maxInt(sw, sh))
	z := make([]float64, maxInt(sw, sh)+1)
	for x := 0; x < sw; x++ {
		for y := 0; y < sh; y++ {
			colIn[y] = f[y*sw+x]
		}
		dt1D(colIn, colOut, v, z, sh)
		for y := 0; y < sh; y++ {
			d1[y*sw+x] = colOut[y]
		}
	}

	// Pass 2: rows
	out := make([]float64, sw*sh)
	rowIn := make([]float64, sw)
	rowOut := make([]float64, sw)
	for y := 0; y < sh; y++ {
		copy(rowIn, d1[y*sw:(y+1)*sw])
		dt1D(rowIn, rowOut, v, z, sw)
		for x := 0; x < sw; x++ {
			idx := y*sw + x
			if impassable[idx] {
				out[idx] = 0
				continue
			}
			// Subtract half a cell (distance from impassable cell centre to its boundary)
			// and also clamp against distance to the map border.
			dCells := math.Sqrt(rowOut[x])
			dWorld := math.Max(0, (dCells-0.5)*cellSize)
			edgeX := math.Min(float64(x)+0.5, float64(sw-x)-0.5) * cellSize
			edgeY := math.Min(float64(y)+0.5, float64(sh-y)-0.5) * cellSize
			edgeD := math.Min(edgeX, edgeY)
			if edgeD < dWorld {
				dWorld = edgeD
			}
			out[idx] = dWorld
		}
	}
	return out
}

func dt1D(f, out []float64, v []int, z []float64, n int) {
	k := 0
	v[0] = 0
	z[0] = -1e18
	z[1] = 1e18
	for q := 1; q < n; q++ {
		var s float64
		for {
			r := v[k]
			s = ((f[q] + float64(q*q)) - (f[r] + float64(r*r))) / float64(2*(q-r))
			if s <= z[k] {
				k--
				if k < 0 {
					k = 0
					break
				}
			} else {
				break
			}
		}
		k++
		v[k] = q
		z[k] = s
		z[k+1] = 1e18
	}
	k = 0
	for q := 0; q < n; q++ {
		for z[k+1] < float64(q) {
			k++
		}
		dx := float64(q - v[k])
		out[q] = dx*dx + f[v[k]]
	}
}

func bfsDistance(clearance []float64, sw, sh, sx, sy int, minClearance float64) []int {
	dist := make([]int, sw*sh)
	for i := range dist {
		dist[i] = -1
	}
	startIdx := sy*sw + sx
	if clearance[startIdx] < minClearance {
		return dist
	}
	queue := make([]int, 0, sw*sh/4)
	dist[startIdx] = 0
	queue = append(queue, startIdx)

	dirs := [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}}
	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		cx, cy := cur%sw, cur/sw
		d := dist[cur] + 1
		for _, dir := range dirs {
			nx, ny := cx+dir[0], cy+dir[1]
			if nx < 0 || nx >= sw || ny < 0 || ny >= sh {
				continue
			}
			nidx := ny*sw + nx
			if dist[nidx] >= 0 || clearance[nidx] < minClearance {
				continue
			}
			dist[nidx] = d
			queue = append(queue, nidx)
		}
	}
	return dist
}

func pointInConvexPoly(pt vec.Vec2, poly []vec.Vec2) bool {
	if len(poly) < 3 {
		return false
	}
	for i := range poly {
		a := poly[i]
		b := poly[(i+1)%len(poly)]
		if b.Sub(a).Cross(pt.Sub(a)) < 0 {
			return false
		}
	}
	return true
}
