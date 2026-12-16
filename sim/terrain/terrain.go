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
	SurfaceVersion uint64 // incremented when dynamic events paint surfaces (e.g. ruins -> rubble, blasts -> scorched)

	// Accumulated dirty world-unit bounding box for fast partial GPU albedo sub-texture updates.
	dirtySurfaceValid bool
	dirtyMinX         int
	dirtyMinY         int
	dirtyMaxX         int
	dirtyMaxY         int

	// Traced cliff segments with downhill normals (used for physics and cliff-readability checks).
	CliffSegments      []CliffSegment // tracked vehicle slope contour (MaxSlopeFor(LocomotionTracks))
	FootCliffSegments  []CliffSegment // steeper slope contour for bipedal foot robots (MaxSlopeFor(LocomotionFoot))
	WheelCliffSegments []CliffSegment // stricter slope contour for wheeled vehicles (MaxSlopeFor(LocomotionWheels))

	// Live destructible segmented 3D bridges (deck height overlay + 2u spatial index).
	Bridges       []*BridgeState
	BridgeVersion uint64
	bridgeCells   [][]bridgeCellRef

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
	t.normalizeShallowWaterSurfaces()
	t.initBridges()
	t.rebuildOccluderAll()
	t.CliffSegments = t.traceCliffsAt(gd.Physics.MaxSlopeFor(data.LocomotionTracks))
	t.FootCliffSegments = t.traceCliffsAt(gd.Physics.MaxSlopeFor(data.LocomotionFoot))
	t.WheelCliffSegments = t.traceCliffsAt(gd.Physics.MaxSlopeFor(data.LocomotionWheels))
	return t
}

// normalizeShallowWaterSurfaces migrates legacy submerged "water"/"deep_water" cells whose depth
// is within wadeable range (0 < maxDepth <= MaxWadeDepth) onto real underlying shore/riverbed
// terrain (sand, mud, rock, marsh, ground), reserving "deep_water" strictly for deep rivers/lakes.
func (t *Terrain) normalizeShallowWaterSurfaces() {
	if t == nil || t.GameData == nil || t.WaterLevel <= 0 || len(t.Surfaces) == 0 {
		return
	}
	deepID, ok := t.GameData.Surfaces.SurfaceID("deep_water")
	if !ok {
		return
	}
	maxWade := t.GameData.MaxWadeDepth() * 1.02
	fallbackID := uint8(0)
	biome := t.GameData.Surfaces.Biome(t.Biome)
	if bid, ok := t.GameData.Surfaces.SurfaceID(biome.BaseSurface); ok {
		fallbackID = bid
	}
	if sandID, ok := t.GameData.Surfaces.SurfaceID("sand"); ok && (biome.BaseSurface == "ground" || biome.BaseSurface == "sand") {
		fallbackID = sandID
	}

	orig := append([]uint8(nil), t.Surfaces...)
	isBedCandidate := func(sid uint8) bool {
		if sid == deepID || int(sid) >= len(t.GameData.Surfaces.ByID) {
			return false
		}
		name := t.GameData.Surfaces.ByID[sid].Name
		return name != "" && name != "deep_water" && name != "water" && name != "lava" &&
			name != "road" && name != "concrete"
	}

	for cy := 0; cy < t.SurfRows; cy++ {
		py0 := cy * mapfmt.SurfaceCellSize
		for cx := 0; cx < t.SurfCols; cx++ {
			idx := cy*t.SurfCols + cx
			if orig[idx] != deepID {
				continue
			}
			px0 := cx * mapfmt.SurfaceCellSize
			maxDep := 0.0
			for dy := 0; dy < mapfmt.SurfaceCellSize; dy++ {
				wy := clampInt(py0+dy, 0, t.Height-1)
				for dx := 0; dx < mapfmt.SurfaceCellSize; dx++ {
					wx := clampInt(px0+dx, 0, t.Width-1)
					if dep := t.WaterLevel - float64(t.Heights[wy*t.Width+wx]); dep > maxDep {
						maxDep = dep
					}
				}
			}
			if maxDep <= 0 || maxDep > maxWade {
				continue
			}
			rep := fallbackID
			found := false
			for r := 1; r <= 12 && !found; r++ {
				bestDistSq := 1 << 30
				for dy := -r; dy <= r; dy++ {
					ny := cy + dy
					if ny < 0 || ny >= t.SurfRows {
						continue
					}
					for dx := -r; dx <= r; dx++ {
						if dx != -r && dx != r && dy != -r && dy != r {
							continue
						}
						nx := cx + dx
						if nx < 0 || nx >= t.SurfCols {
							continue
						}
						cand := orig[ny*t.SurfCols+nx]
						if !isBedCandidate(cand) {
							continue
						}
						d2 := dx*dx + dy*dy
						if d2 < bestDistSq {
							bestDistSq = d2
							rep = cand
							found = true
						}
					}
				}
			}
			t.Surfaces[idx] = rep
		}
	}
}

// InCanopyAt reports whether world position (x, y) lies underneath a living tree canopy
// (used for robot forest concealment).
func (t *Terrain) InCanopyAt(x, y float64) bool {
	if t == nil || len(t.CanopyOccluder) == 0 {
		return false
	}
	cx := clampInt(int(math.Floor(x/float64(mapfmt.SurfaceCellSize))), 0, t.SurfCols-1)
	cy := clampInt(int(math.Floor(y/float64(mapfmt.SurfaceCellSize))), 0, t.SurfRows-1)
	return t.CanopyOccluder[cy*t.SurfCols+cx] > 0
}

// RawHeightAt returns the bilinearly interpolated bare ground/riverbed heightmap elevation
// at world (x, y), ignoring any elevated 3D bridge deck above it (used by terrain & water renderers).
func (t *Terrain) RawHeightAt(x, y float64) float64 {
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

// RawNormalAt returns the bare ground/riverbed unit 3D surface normal (Z up) at world (x, y),
// ignoring any elevated 3D bridge deck above it.
func (t *Terrain) RawNormalAt(x, y float64) vec.Vec3 {
	const eps = 0.5
	x0 := vec.Clamp(x-eps, 0, float64(t.Width-1))
	x1 := vec.Clamp(x+eps, 0, float64(t.Width-1))
	y0 := vec.Clamp(y-eps, 0, float64(t.Height-1))
	y1 := vec.Clamp(y+eps, 0, float64(t.Height-1))
	dx := x1 - x0
	dy := y1 - y0
	gx, gy := 0.0, 0.0
	if dx > 1e-6 {
		gx = (t.RawHeightAt(x1, y) - t.RawHeightAt(x0, y)) / dx
	}
	if dy > 1e-6 {
		gy = (t.RawHeightAt(x, y1) - t.RawHeightAt(x, y0)) / dy
	}
	return vec.V3(-gx, -gy, 1.0).Norm()
}

// HeightAt returns the drivable surface height at world (x, y), smoothly lifting onto any
// intact 3D bridge deck spanning above raw terrain/water.
func (t *Terrain) HeightAt(x, y float64) float64 {
	raw := t.RawHeightAt(x, y)
	if len(t.Bridges) > 0 {
		if deckZ, _, _, _, ok := t.BridgeDeckAt(x, y); ok && deckZ > raw {
			return deckZ
		}
	}
	return raw
}

// GradientAt returns (dh/dx, dh/dy) at world (x, y) via central differences,
// using the smooth analytical bridge deck slope on intact 3D bridge spans so
// vehicles near bridge side parapets never see a false sideways cliff drop.
func (t *Terrain) GradientAt(x, y float64) vec.Vec2 {
	if len(t.Bridges) > 0 {
		if _, _, bIdx, sIdx, ok := t.BridgeDeckAt(x, y); ok {
			seg := &t.Bridges[bIdx].Segments[sIdx]
			if seg.Length > 1e-6 {
				sl := (seg.DeckZ1 - seg.DeckZ0) / seg.Length
				return vec.V2(seg.Cos*sl, seg.Sin*sl)
			}
			return vec.V2(0, 0)
		}
	}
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

// SurfaceIDAt returns the numeric surface ID at world (x, y), returning the bridge deck's
// road/gravel_road surface ID on intact 3D bridge spans.
func (t *Terrain) SurfaceIDAt(x, y float64) uint8 {
	if len(t.Bridges) > 0 {
		if _, surfID, _, _, ok := t.BridgeDeckAt(x, y); ok {
			return surfID
		}
	}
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
		if obs.Type == "bush" || obs.Type == "reeds" {
			canopyR := math.Max(1.9, obs.Scale*1.35)
			ch := obs.Height
			if ch <= 0 {
				ch = 2.0
			}
			c0 := clampInt(int(math.Floor((obs.Pos.X-canopyR)/mapfmt.SurfaceCellSize)), 0, t.SurfCols-1)
			c1 := clampInt(int(math.Floor((obs.Pos.X+canopyR)/mapfmt.SurfaceCellSize)), 0, t.SurfCols-1)
			r0 := clampInt(int(math.Floor((obs.Pos.Y-canopyR)/mapfmt.SurfaceCellSize)), 0, t.SurfRows-1)
			r1 := clampInt(int(math.Floor((obs.Pos.Y+canopyR)/mapfmt.SurfaceCellSize)), 0, t.SurfRows-1)
			rSq := canopyR * canopyR
			for cy := r0; cy <= r1; cy++ {
				wy := float64(cy*mapfmt.SurfaceCellSize) + 1.0
				for cx := c0; cx <= c1; cx++ {
					wx := float64(cx*mapfmt.SurfaceCellSize) + 1.0
					if (wx-obs.Pos.X)*(wx-obs.Pos.X)+(wy-obs.Pos.Y)*(wy-obs.Pos.Y) <= rSq {
						idx := cy*t.SurfCols + cx
						top := float32(t.HeightAt(wx, wy) + ch)
						if top > t.CanopyOccluder[idx] {
							t.CanopyOccluder[idx] = top
						}
					}
				}
			}
			continue
		}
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
	for _, tr := range t.Meta.Trees {
		if tr.Species == "snag" {
			continue // dead leafless snag grants no leafy canopy stealth
		}
		canopyR := math.Max(2.2, tr.TrunkRadius*3.2)
		ch := tr.CanopyHeight
		if ch <= 0 {
			ch = 10.0
		}
		c0 := clampInt(int(math.Floor((tr.Pos.X-canopyR)/mapfmt.SurfaceCellSize)), 0, t.SurfCols-1)
		c1 := clampInt(int(math.Floor((tr.Pos.X+canopyR)/mapfmt.SurfaceCellSize)), 0, t.SurfCols-1)
		r0 := clampInt(int(math.Floor((tr.Pos.Y-canopyR)/mapfmt.SurfaceCellSize)), 0, t.SurfRows-1)
		r1 := clampInt(int(math.Floor((tr.Pos.Y+canopyR)/mapfmt.SurfaceCellSize)), 0, t.SurfRows-1)
		rSq := canopyR * canopyR
		for cy := r0; cy <= r1; cy++ {
			wy := float64(cy*mapfmt.SurfaceCellSize) + 1.0
			for cx := c0; cx <= c1; cx++ {
				wx := float64(cx*mapfmt.SurfaceCellSize) + 1.0
				if (wx-tr.Pos.X)*(wx-tr.Pos.X)+(wy-tr.Pos.Y)*(wy-tr.Pos.Y) <= rSq {
					idx := cy*t.SurfCols + cx
					top := float32(t.HeightAt(wx, wy) + ch)
					if top > t.CanopyOccluder[idx] {
						t.CanopyOccluder[idx] = top
					}
				}
			}
		}
	}
}

// SolidOccluderSpec describes a live solid vision-blocking obstacle for local occluder updates.
type SolidOccluderSpec struct {
	Pos     vec.Vec2
	Radius  float64
	Height  float64
	Polygon []vec.Vec2
}

// CanopyOccluderSpec describes a live standing tree canopy for local occluder updates.
type CanopyOccluderSpec struct {
	Pos          vec.Vec2
	CanopyRadius float64
	CanopyHeight float64
}

// UpdateOccludersRect rebuilds SolidOccluder and CanopyOccluder locally inside [minX..maxX] x [minY..maxY]
// whenever a vision-blocking obstacle (rock, ruin, wall, building) or tree is destroyed/felled.
func (t *Terrain) UpdateOccludersRect(
	minX, minY, maxX, maxY float64,
	solids []SolidOccluderSpec,
	canopies []CanopyOccluderSpec,
) {
	cs := float64(mapfmt.SurfaceCellSize)
	c0 := clampInt(int(math.Floor(minX/cs))-1, 0, t.SurfCols-1)
	c1 := clampInt(int(math.Ceil(maxX/cs))+1, 0, t.SurfCols-1)
	r0 := clampInt(int(math.Floor(minY/cs))-1, 0, t.SurfRows-1)
	r1 := clampInt(int(math.Ceil(maxY/cs))+1, 0, t.SurfRows-1)

	for cy := r0; cy <= r1; cy++ {
		wy := float64(cy)*cs + 1.0
		row := cy * t.SurfCols
		for cx := c0; cx <= c1; cx++ {
			wx := float64(cx)*cs + 1.0
			t.SolidOccluder[row+cx] = float32(t.HeightAt(wx, wy))
			t.CanopyOccluder[row+cx] = 0
		}
	}
	for _, s := range solids {
		pad := s.Radius + cs
		if s.Pos.X+pad < minX || s.Pos.X-pad > maxX || s.Pos.Y+pad < minY || s.Pos.Y-pad > maxY {
			continue
		}
		sc0 := clampInt(int(math.Floor((s.Pos.X-s.Radius)/cs)), c0, c1)
		sc1 := clampInt(int(math.Ceil((s.Pos.X+s.Radius)/cs)), c0, c1)
		sr0 := clampInt(int(math.Floor((s.Pos.Y-s.Radius)/cs)), r0, r1)
		sr1 := clampInt(int(math.Ceil((s.Pos.Y+s.Radius)/cs)), r0, r1)
		rSq := s.Radius * s.Radius
		for cy := sr0; cy <= sr1; cy++ {
			wy := float64(cy)*cs + 1.0
			for cx := sc0; cx <= sc1; cx++ {
				wx := float64(cx)*cs + 1.0
				hit := false
				if len(s.Polygon) >= 3 {
					hit = pointInPoly(vec.V2(wx, wy), s.Polygon)
				} else {
					dx, dy := wx-s.Pos.X, wy-s.Pos.Y
					hit = dx*dx+dy*dy <= rSq
				}
				if hit {
					idx := cy*t.SurfCols + cx
					top := float32(t.HeightAt(wx, wy) + s.Height)
					if top > t.SolidOccluder[idx] {
						t.SolidOccluder[idx] = top
					}
				}
			}
		}
	}
	for _, c := range canopies {
		pad := c.CanopyRadius + cs
		if c.Pos.X+pad < minX || c.Pos.X-pad > maxX || c.Pos.Y+pad < minY || c.Pos.Y-pad > maxY {
			continue
		}
		sc0 := clampInt(int(math.Floor((c.Pos.X-c.CanopyRadius)/cs)), c0, c1)
		sc1 := clampInt(int(math.Ceil((c.Pos.X+c.CanopyRadius)/cs)), c0, c1)
		sr0 := clampInt(int(math.Floor((c.Pos.Y-c.CanopyRadius)/cs)), r0, r1)
		sr1 := clampInt(int(math.Ceil((c.Pos.Y+c.CanopyRadius)/cs)), r0, r1)
		rSq := c.CanopyRadius * c.CanopyRadius
		for cy := sr0; cy <= sr1; cy++ {
			wy := float64(cy)*cs + 1.0
			for cx := sc0; cx <= sc1; cx++ {
				wx := float64(cx)*cs + 1.0
				dx, dy := wx-c.Pos.X, wy-c.Pos.Y
				if dx*dx+dy*dy <= rSq {
					idx := cy*t.SurfCols + cx
					top := float32(t.HeightAt(wx, wy) + c.CanopyHeight)
					if top > t.CanopyOccluder[idx] {
						t.CanopyOccluder[idx] = top
					}
				}
			}
		}
	}
}

// PaintSurfaceFootprint paints a named surface (e.g. "rubble") onto all 2-unit terrain cells
// covered by poly (or circle pos/radius if poly is empty), skipping water/lava cells.
func (t *Terrain) PaintSurfaceFootprint(poly []vec.Vec2, pos vec.Vec2, radius float64, surfName string) {
	if t.GameData == nil {
		return
	}
	sDef, ok := t.GameData.Surfaces.ByName[surfName]
	if !ok {
		return
	}
	cs := float64(mapfmt.SurfaceCellSize)
	minX, maxX := pos.X-radius, pos.X+radius
	minY, maxY := pos.Y-radius, pos.Y+radius
	for _, p := range poly {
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
	c0 := clampInt(int(math.Floor(minX/cs)), 0, t.SurfCols-1)
	c1 := clampInt(int(math.Floor(maxX/cs)), 0, t.SurfCols-1)
	r0 := clampInt(int(math.Floor(minY/cs)), 0, t.SurfRows-1)
	r1 := clampInt(int(math.Floor(maxY/cs)), 0, t.SurfRows-1)
	rSq := radius * radius
	changed := false
	for cy := r0; cy <= r1; cy++ {
		wy := float64(cy)*cs + 1.0
		for cx := c0; cx <= c1; cx++ {
			wx := float64(cx)*cs + 1.0
			hit := false
			if len(poly) >= 3 {
				hit = pointInPoly(vec.V2(wx, wy), poly) || distSqToPoly(vec.V2(wx, wy), poly) <= 1.0
			} else {
				dx, dy := wx-pos.X, wy-pos.Y
				hit = dx*dx+dy*dy <= rSq
			}
			if !hit {
				continue
			}
			idx := cy*t.SurfCols + cx
			curID := t.Surfaces[idx]
			if int(curID) < len(t.GameData.Surfaces.ByID) {
				curSurf := t.GameData.Surfaces.ByID[curID]
				if curSurf.IsDeepWater() || curSurf.Name == "lava" {
					continue
				}
			}
			if t.Surfaces[idx] != sDef.ID {
				t.Surfaces[idx] = sDef.ID
				changed = true
			}
		}
	}
	if changed {
		t.SurfaceVersion++
		pad := mapfmt.SurfaceCellSize * 2
		wx0 := clampInt(c0*mapfmt.SurfaceCellSize-pad, 0, t.Width-1)
		wy0 := clampInt(r0*mapfmt.SurfaceCellSize-pad, 0, t.Height-1)
		wx1 := clampInt((c1+1)*mapfmt.SurfaceCellSize+pad, 0, t.Width-1)
		wy1 := clampInt((r1+1)*mapfmt.SurfaceCellSize+pad, 0, t.Height-1)
		if !t.dirtySurfaceValid {
			t.dirtySurfaceValid = true
			t.dirtyMinX, t.dirtyMinY, t.dirtyMaxX, t.dirtyMaxY = wx0, wy0, wx1, wy1
		} else {
			if wx0 < t.dirtyMinX {
				t.dirtyMinX = wx0
			}
			if wy0 < t.dirtyMinY {
				t.dirtyMinY = wy0
			}
			if wx1 > t.dirtyMaxX {
				t.dirtyMaxX = wx1
			}
			if wy1 > t.dirtyMaxY {
				t.dirtyMaxY = wy1
			}
		}
	}
}

// ConsumeDirtySurfaceRect returns the accumulated world-unit bounding box [minX..maxX] x [minY..maxY]
// modified since the last consume call (for fast GPU sub-texture uploads), and clears the dirty flag.
func (t *Terrain) ConsumeDirtySurfaceRect() (minX, minY, maxX, maxY int, ok bool) {
	if !t.dirtySurfaceValid {
		return 0, 0, 0, 0, false
	}
	minX, minY, maxX, maxY = t.dirtyMinX, t.dirtyMinY, t.dirtyMaxX, t.dirtyMaxY
	t.dirtySurfaceValid = false
	return minX, minY, maxX, maxY, true
}

func distSqToPoly(pt vec.Vec2, poly []vec.Vec2) float64 {
	best := 1e18
	for i := range poly {
		a := poly[i]
		b := poly[(i+1)%len(poly)]
		ab := b.Sub(a)
		lenSq := ab.LenSq()
		var proj vec.Vec2
		if lenSq < 1e-9 {
			proj = a
		} else {
			t := vec.Clamp(pt.Sub(a).Dot(ab)/lenSq, 0, 1)
			proj = a.Add(ab.Scale(t))
		}
		if d2 := pt.DistSq(proj); d2 < best {
			best = d2
		}
	}
	return best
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
