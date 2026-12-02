package terrain

import (
	"math"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// SlopeClass classifies local terrain steepness from the heightmap gradient.
type SlopeClass uint8

const (
	SlopeGentle SlopeClass = iota
	SlopeSteep
	SlopeCliff
)

// CliffSegment is an oriented one-way cliff polyline segment with a downhill-pointing normal.
type CliffSegment struct {
	A              vec.Vec2
	B              vec.Vec2
	DownhillNormal vec.Vec2
	TopHeight      float64
}

// Terrain is the immutable-plus-locally-updatable terrain state used by sim and read by client.
type Terrain struct {
	Width      int
	Height     int
	SurfCols   int
	SurfRows   int
	WaterLevel float64
	MaxHeight  float64
	Biome      string

	Heights    []float32 // Width * Height
	Surfaces   []uint8   // SurfCols * SurfRows
	SectorGrid []int16   // SurfCols * SurfRows

	// Occluder raster at 2-unit cells: solid height kept separate from tree canopy height.
	SolidOccluder  []float32
	CanopyOccluder []float32

	// Traced cliff segments with downhill normals (used for physics and cliff-readability checks).
	CliffSegments []CliffSegment

	Meta     mapfmt.MapMeta
	GameData *data.GameData
}

// New builds a Terrain from a loaded MapPackage and validated GameData.
func New(pkg *mapfmt.MapPackage, gd *data.GameData) *Terrain {
	w, h := pkg.Meta.Width, pkg.Meta.Height
	sw, sh := pkg.SurfaceCols(), pkg.SurfaceRows()

	t := &Terrain{
		Width:          w,
		Height:         h,
		SurfCols:       sw,
		SurfRows:       sh,
		WaterLevel:     pkg.Meta.WaterLevel,
		MaxHeight:      pkg.Meta.MaxHeight,
		Biome:          pkg.Meta.Biome,
		Heights:        append([]float32(nil), pkg.Heights...),
		Surfaces:       append([]uint8(nil), pkg.Surfaces...),
		SectorGrid:     append([]int16(nil), pkg.SectorGrid...),
		SolidOccluder:  make([]float32, sw*sh),
		CanopyOccluder: make([]float32, sw*sh),
		Meta:           pkg.Meta,
		GameData:       gd,
	}
	t.rebuildOccluderAll()
	t.CliffSegments = t.traceCliffs()
	return t
}

// HeightAt returns the bilinearly interpolated terrain height at world (x, y).
func (t *Terrain) HeightAt(x, y float64) float64 {
	fx := vec.Clamp(x, 0, float64(t.Width-1))
	fy := vec.Clamp(y, 0, float64(t.Height-1))

	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	x1 := x0 + 1
	y1 := y0 + 1
	if x1 >= t.Width {
		x1 = t.Width - 1
	}
	if y1 >= t.Height {
		y1 = t.Height - 1
	}

	tx := fx - float64(x0)
	ty := fy - float64(y0)

	h00 := float64(t.Heights[y0*t.Width+x0])
	h10 := float64(t.Heights[y0*t.Width+x1])
	h01 := float64(t.Heights[y1*t.Width+x0])
	h11 := float64(t.Heights[y1*t.Width+x1])

	hx0 := h00 + (h10-h00)*tx
	hx1 := h01 + (h11-h01)*tx
	return hx0 + (hx1-hx0)*ty
}

// GradientAt returns (dh/dx, dh/dy) at world (x, y) via central differences.
func (t *Terrain) GradientAt(x, y float64) vec.Vec2 {
	const eps = 0.5
	x0 := vec.Clamp(x-eps, 0, float64(t.Width-1))
	x1 := vec.Clamp(x+eps, 0, float64(t.Width-1))
	y0 := vec.Clamp(y-eps, 0, float64(t.Height-1))
	y1 := vec.Clamp(y+eps, 0, float64(t.Height-1))
	dx := x1 - x0
	dy := y1 - y0
	gx, gy := 0.0, 0.0
	if dx > 1e-6 {
		gx = (t.HeightAt(x1, y) - t.HeightAt(x0, y)) / dx
	}
	if dy > 1e-6 {
		gy = (t.HeightAt(x, y1) - t.HeightAt(x, y0)) / dy
	}
	return vec.V2(gx, gy)
}

// NormalAt returns the unit 3D surface normal (Z up) at world (x, y).
func (t *Terrain) NormalAt(x, y float64) vec.Vec3 {
	g := t.GradientAt(x, y)
	return vec.V3(-g.X, -g.Y, 1.0).Norm()
}

// SlopeAt returns the gradient magnitude |grad h| at world (x, y).
func (t *Terrain) SlopeAt(x, y float64) float64 {
	return t.GradientAt(x, y).Len()
}

// SlopeClassAt classifies the slope at (x, y) against physics.json thresholds.
func (t *Terrain) SlopeClassAt(x, y float64) SlopeClass {
	s := t.SlopeAt(x, y)
	if s > t.GameData.Physics.MaxSlope {
		return SlopeCliff
	}
	if s > t.GameData.Physics.GentleMaxSlope {
		return SlopeSteep
	}
	return SlopeGentle
}

// SurfaceIDAt returns the numeric surface ID at world (x, y).
func (t *Terrain) SurfaceIDAt(x, y float64) uint8 {
	cx := int(vec.Clamp(math.Floor(x/mapfmt.SurfaceCellSize), 0, float64(t.SurfCols-1)))
	cy := int(vec.Clamp(math.Floor(y/mapfmt.SurfaceCellSize), 0, float64(t.SurfRows-1)))
	return t.Surfaces[cy*t.SurfCols+cx]
}

// SurfaceAt returns the SurfaceDef at world (x, y).
func (t *Terrain) SurfaceAt(x, y float64) data.SurfaceDef {
	id := t.SurfaceIDAt(x, y)
	if int(id) < len(t.GameData.Surfaces.ByID) {
		return t.GameData.Surfaces.ByID[id]
	}
	return t.GameData.Surfaces.ByID[0]
}

// SectorAt returns the sector ID at world (x, y), or -1 if no sectors exist.
func (t *Terrain) SectorAt(x, y float64) int {
	if len(t.SectorGrid) == 0 {
		return -1
	}
	cx := int(vec.Clamp(math.Floor(x/mapfmt.SurfaceCellSize), 0, float64(t.SurfCols-1)))
	cy := int(vec.Clamp(math.Floor(y/mapfmt.SurfaceCellSize), 0, float64(t.SurfRows-1)))
	return int(t.SectorGrid[cy*t.SurfCols+cx])
}

// Raycast marches a ray (in Z-up sim coordinates) against the heightmap with 0.5-unit steps
// and binary refinement on hit.
func (t *Terrain) Raycast(origin, dir vec.Vec3, maxDist float64) (vec.Vec3, bool) {
	d := dir.Norm()
	if d.LenSq() == 0 || maxDist <= 0 {
		return vec.Vec3{}, false
	}
	const step = 0.5
	prevT := 0.0
	for dist := step; dist <= maxDist; dist += step {
		p := origin.Add(d.Scale(dist))
		if p.X < 0 || p.X > float64(t.Width) || p.Y < 0 || p.Y > float64(t.Height) {
			prevT = dist
			continue
		}
		h := t.HeightAt(p.X, p.Y)
		if p.Z <= h {
			// Binary search between prevT and dist
			lo, hi := prevT, dist
			for i := 0; i < 8; i++ {
				mid := 0.5 * (lo + hi)
				mp := origin.Add(d.Scale(mid))
				if mp.Z <= t.HeightAt(mp.X, mp.Y) {
					hi = mid
				} else {
					lo = mid
				}
			}
			hit := origin.Add(d.Scale(hi))
			hit.Z = t.HeightAt(hit.X, hit.Y)
			return hit, true
		}
		prevT = dist
	}
	return vec.Vec3{}, false
}

func (t *Terrain) rebuildOccluderAll() {
	for cy := 0; cy < t.SurfRows; cy++ {
		wy := float64(cy*mapfmt.SurfaceCellSize) + 1.0
		for cx := 0; cx < t.SurfCols; cx++ {
			wx := float64(cx*mapfmt.SurfaceCellSize) + 1.0
			idx := cy*t.SurfCols + cx
			t.SolidOccluder[idx] = float32(t.HeightAt(wx, wy))
			t.CanopyOccluder[idx] = 0
		}
	}
	for _, obs := range t.Meta.Obstacles {
		def, ok := t.GameData.Obstacles.Obstacles[obs.Type]
		if ok && !def.BlocksVision {
			continue
		}
		minX, maxX := t.Width, 0
		minY, maxY := t.Height, 0
		for _, p := range obs.Polygon {
			if int(p.X) < minX {
				minX = int(p.X)
			}
			if int(p.X)+1 > maxX {
				maxX = int(p.X) + 1
			}
			if int(p.Y) < minY {
				minY = int(p.Y)
			}
			if int(p.Y)+1 > maxY {
				maxY = int(p.Y) + 1
			}
		}
		c0 := clampInt(minX/mapfmt.SurfaceCellSize, 0, t.SurfCols-1)
		c1 := clampInt(maxX/mapfmt.SurfaceCellSize, 0, t.SurfCols-1)
		r0 := clampInt(minY/mapfmt.SurfaceCellSize, 0, t.SurfRows-1)
		r1 := clampInt(maxY/mapfmt.SurfaceCellSize, 0, t.SurfRows-1)
		for cy := r0; cy <= r1; cy++ {
			wy := float64(cy*mapfmt.SurfaceCellSize) + 1.0
			for cx := c0; cx <= c1; cx++ {
				wx := float64(cx*mapfmt.SurfaceCellSize) + 1.0
				if pointInPoly(vec.V2(wx, wy), obs.Polygon) {
					idx := cy*t.SurfCols + cx
					top := float32(t.HeightAt(wx, wy) + obs.Height)
					if top > t.SolidOccluder[idx] {
						t.SolidOccluder[idx] = top
					}
				}
			}
		}
	}
}

func pointInPoly(pt vec.Vec2, poly []vec.Vec2) bool {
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

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
