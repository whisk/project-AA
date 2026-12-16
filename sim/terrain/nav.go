package terrain

import (
	"math"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

const (
	// NavCellSize matches the 2-unit surface & occluder grid.
	NavCellSize = mapfmt.SurfaceCellSize
	// NumSizeClasses is the number of physical hull size classes (XS, S, M, L, XL).
	NumSizeClasses = 5
	// NumNavClasses is the total number of distinct navigation layers:
	//   0..4 = foot/tracked (XS, S, M, L, XL)
	//   5..7 = wheeled (S_wheeled, M_wheeled, L_wheeled)
	NumNavClasses = 8
	numClasses    = NumNavClasses
	// AllClassMask blocks every navigation class (bits 0..NumNavClasses-1 = 0xFF).
	AllClassMask uint8 = (1 << NumNavClasses) - 1
)

// Navigation layer indices (0..4 match ClassIndex(SizeXS..SizeXL) for full backward compatibility).
const (
	NavXS       = 0
	NavS        = 1
	NavM        = 2
	NavL        = 3
	NavXL       = 4
	NavSWheeled = 5
	NavMWheeled = 6
	NavLWheeled = 7
)

// ClassIndex maps a data.SizeClass to a dense array index [0..4] (XS, S, M, L, XL).
func ClassIndex(c data.SizeClass) int {
	switch c {
	case data.SizeXS:
		return NavXS
	case data.SizeS:
		return NavS
	case data.SizeM:
		return NavM
	case data.SizeL:
		return NavL
	case data.SizeXL:
		return NavXL
	default:
		return NavS
	}
}

// NavClassFor maps a physical SizeClass + wheeled flag to a navigation layer index [0..NumNavClasses-1].
func NavClassFor(c data.SizeClass, wheeled bool) int {
	if wheeled {
		switch c {
		case data.SizeS:
			return NavSWheeled
		case data.SizeM:
			return NavMWheeled
		case data.SizeL:
			return NavLWheeled
		}
	}
	return ClassIndex(c)
}

// UnitNavClass returns the navigation layer index [0..NumNavClasses-1] for a UnitDef.
func UnitNavClass(uDef data.UnitDef) int {
	return NavClassFor(uDef.Class, uDef.IsWheeled())
}

// NavLocomotion returns the mobile data.LocomotionType governed by navigation layer ci.
func NavLocomotion(ci int) data.LocomotionType {
	if ci == NavXS {
		return data.LocomotionFoot
	}
	if IsWheeledNavClass(ci) {
		return data.LocomotionWheels
	}
	return data.LocomotionTracks
}

// IsWheeledNavClass reports whether navigation layer ci represents a wheeled mobility profile.
func IsWheeledNavClass(ci int) bool {
	return ci >= NavSWheeled && ci <= NavLWheeled
}

// NavBaseSizeIndex maps any navigation layer index [0..NumNavClasses-1] back to its physical
// size-class index [0..NumSizeClasses-1] (XS..XL).
func NavBaseSizeIndex(ci int) int {
	switch ci {
	case NavSWheeled:
		return NavS
	case NavMWheeled:
		return NavM
	case NavLWheeled:
		return NavL
	default:
		if ci < 0 || ci >= NumSizeClasses {
			return NavS
		}
		return ci
	}
}

// NavBaseSizeClass maps a navigation layer index back to its physical data.SizeClass.
func NavBaseSizeClass(ci int) data.SizeClass {
	return data.AllSizeClasses[NavBaseSizeIndex(ci)]
}

// CanCrushWrecks reports whether units on navigation layer ci are heavy tracked armor
// capable of crushing trees/fences and pushing straight through wrecks and boulders.
func CanCrushWrecks(ci int) bool {
	return ci == NavL || ci == NavXL
}

// ObstacleFootprint describes a live static obstacle on the map for clearance computation.
type ObstacleFootprint struct {
	Pos            vec.Vec2
	Radius         float64
	Polygon        []vec.Vec2 // optional convex polygon; if empty, circle (Pos, Radius) is used
	BlockClassMask uint8      // bitmask of blocked size classes (1<<ClassIndex); 0 defaults to all classes (AllClassMask)
}

// ClassMaskForCrushClasses returns the bitmask of size classes blocked by an obstacle
// that can be crushed by crushClasses (e.g., crush ["L","XL"] -> blocks XS, S, M).
func ClassMaskForCrushClasses(crushClasses []data.SizeClass) uint8 {
	return ClassMaskForObstacle(crushClasses, nil)
}

// ClassMaskForObstacle returns the bitmask of nav classes blocked by an obstacle, clearing
// classes that crush through it (crushClasses, tracked heavy armor only) or weave/pass
// through it (passClasses).
func ClassMaskForObstacle(crushClasses, passClasses []data.SizeClass) uint8 {
	mask := AllClassMask
	for _, sc := range crushClasses {
		// Only tracked heavy classes (L/XL) crush trees, fences, and walls; soft wheeled trucks
		// of the same physical footprint (e.g. wheeled L missile_launcher) route around them.
		mask &^= 1 << uint(ClassIndex(sc))
	}
	for _, sc := range passClasses {
		mask &^= 1 << uint(ClassIndex(sc))
		if wci := NavClassFor(sc, true); wci != ClassIndex(sc) {
			mask &^= 1 << uint(wci)
		}
	}
	return mask
}

// WreckFootprint describes a persistent wreck or boulder that smaller classes route around.
type WreckFootprint struct {
	Pos    vec.Vec2
	Radius float64
	Mass   float64
}

// NavGrid stores the 2-unit passability clearance map, per-size-class connected components,
// and lightweight dynamic wreck-cost overlay derived from a Terrain.
type NavGrid struct {
	Ter  *Terrain
	Cols int
	Rows int

	ClassRadii     [numClasses]float64
	ClassWadeDepth [numClasses]float64
	ActiveClasses  [numClasses]bool // layers eagerly prebuilt by HPA* (0..4 plus wheeled classes present in units.json)

	BaseBlocked      []bool             // true on tracked cliff slopes (> tracks maxSlope) or bridge barriers
	FootBaseBlocked  []bool             // true on steep foot-cliff slopes (> foot maxSlope) or bridge barriers
	WheelBaseBlocked []bool             // true on steep wheeled slopes (> wheels maxSlope) or bridge barriers
	BridgeDeck       []bool             // true on intact elevated bridge decks (overrides raw water/surface below)
	BridgeSurf       []uint8            // road/gravel_road surface ID on intact bridge decks
	BridgeNarrow     []bool             // true on intact legacy narrow bridge decks (blocks L/XL classes)
	CellSlope        []float32          // max terrain slope across the 2x2 heightmap pixels in each cell
	CliffProx        []float32          // Euclidean distance (world units) to nearest tracked cliff cell
	FootCliffProx    []float32          // Euclidean distance (world units) to nearest foot cliff cell
	WheelCliffProx   []float32          // Euclidean distance (world units) to nearest wheeled cliff cell
	WaterDepth       []float32          // max water depth across the 2x2 heightmap pixels in each cell
	ObstacleMask     [numClasses][]uint16 // per-size-class count of static obstacles blocking each cell

	// Exact Euclidean clearance (world units) from cell centre to nearest impassable boundary
	// per size class (honoring class-specific water wading depths).
	Clearance [numClasses][]float32
	// Connected component IDs per size class (0 = impassable, >= 1 = component ID).
	CompID [numClasses][]int32

	// Lightweight dynamic penalty for persistent wrecks/boulders (S/M route around; L/XL push through).
	WreckCost     []uint8
	stampedWrecks []int

	// Lightweight dynamic penalty for stationary/parked living vehicles so moving units route around them.
	IdleUnitCost []uint8
	stampedIdle  []int

	// Reusable BFS queue scratch buffer to avoid heap allocations during component updates.
	bfsQueue []int

	Version uint64
}

// NewNavGrid builds the initial 2-unit clearance map and connected components for ter,
// pre-registering static rock obstacles from ter.Meta.Obstacles (or caller-supplied footprints).
func NewNavGrid(ter *Terrain, staticObstacles []ObstacleFootprint) *NavGrid {
	cols, rows := ter.SurfCols, ter.SurfRows
	n := cols * rows
	ng := &NavGrid{
		Ter:              ter,
		Cols:             cols,
		Rows:             rows,
		BaseBlocked:      make([]bool, n),
		FootBaseBlocked:  make([]bool, n),
		WheelBaseBlocked: make([]bool, n),
		BridgeDeck:       make([]bool, n),
		BridgeSurf:       make([]uint8, n),
		BridgeNarrow:     make([]bool, n),
		CellSlope:        make([]float32, n),
		CliffProx:        make([]float32, n),
		FootCliffProx:    make([]float32, n),
		WheelCliffProx:   make([]float32, n),
		WaterDepth:       make([]float32, n),
		WreckCost:        make([]uint8, n),
		IdleUnitCost:     make([]uint8, n),
	}
	for ci := 0; ci < numClasses; ci++ {
		ng.ObstacleMask[ci] = make([]uint16, n)
	}

	// Derive class radii and representative wading depths from GameData across all 8 nav layers.
	gd := ter.GameData
	defaults := [NumSizeClasses]float64{0.85, 1.5, 2.2, 3.2, 6.0}
	for ci := 0; ci < numClasses; ci++ {
		baseIdx := NavBaseSizeIndex(ci)
		sc := data.AllSizeClasses[baseIdx]
		r := gd.Units.SizeClasses[sc]
		if r <= 0 {
			r = defaults[baseIdx]
		}
		ng.ClassRadii[ci] = r
	}
	// Default wade depths per nav class from locomotion physics profiles (overridden by the tightest
	// non-static unit in each active nav class from units.json so no unit is routed into over-depth water).
	for ci := 0; ci < numClasses; ci++ {
		ng.ClassWadeDepth[ci] = gd.Physics.DefaultWadeDepthFor(NavLocomotion(ci))
	}
	for ci := 0; ci < NumSizeClasses; ci++ {
		ng.ActiveClasses[ci] = true
	}
	var seenClass [numClasses]bool
	for _, uDef := range gd.Units.Units {
		if uDef.Static || uDef.WadeDepth <= 0 {
			continue
		}
		ci := UnitNavClass(uDef)
		ng.ActiveClasses[ci] = true
		if !seenClass[ci] || uDef.WadeDepth < ng.ClassWadeDepth[ci] {
			ng.ClassWadeDepth[ci] = uDef.WadeDepth
			seenClass[ci] = true
		}
	}

	for ci := 0; ci < numClasses; ci++ {
		ng.Clearance[ci] = make([]float32, n)
		ng.CompID[ci] = make([]int32, n)
	}

	// 1. Precompute static terrain slope blockers per locomotion type (tracks, foot, wheels)
	// and water depth per 2-unit cell. Damaging surfaces like lava remain passable (penalized in MoveCost).
	hardMaxSlope := gd.Physics.MaxSlopeFor(data.LocomotionTracks) * 1.05
	navMaxSlope := gd.Physics.MaxSlopeFor(data.LocomotionTracks) * 0.92
	footHardMaxSlope := gd.Physics.MaxSlopeFor(data.LocomotionFoot) * 1.05
	footNavMaxSlope := gd.Physics.MaxSlopeFor(data.LocomotionFoot) * 0.92
	wheelHardMaxSlope := gd.Physics.MaxSlopeFor(data.LocomotionWheels) * 1.05
	wheelNavMaxSlope := gd.Physics.MaxSlopeFor(data.LocomotionWheels) * 0.92
	wl := ter.WaterLevel
	for cy := 0; cy < rows; cy++ {
		py0 := cy * NavCellSize
		for cx := 0; cx < cols; cx++ {
			px0 := cx * NavCellSize
			idx := cy*cols + cx

			maxSl := 0.0
			maxInnerSubSl := 0.0
			maxDep := 0.0
			for dy := 0; dy < NavCellSize; dy++ {
				wy := clampInt(py0+dy, 0, ter.Height-1)
				for dx := 0; dx < NavCellSize; dx++ {
					wx := clampInt(px0+dx, 0, ter.Width-1)
					if sl := ter.SlopeAt(float64(wx), float64(wy)); sl > maxSl {
						maxSl = sl
					}
					h0 := float64(ter.Heights[wy*ter.Width+wx])
					// Check strictly interior pixel steps inside this 2x2 nav cell (never peeking across into neighbor cells).
					if dx+1 < NavCellSize && wx+1 < ter.Width {
						if dh := math.Abs(float64(ter.Heights[wy*ter.Width+(wx+1)]) - h0); dh > maxInnerSubSl {
							maxInnerSubSl = dh
						}
					}
					if dy+1 < NavCellSize && wy+1 < ter.Height {
						if dh := math.Abs(float64(ter.Heights[(wy+1)*ter.Width+wx]) - h0); dh > maxInnerSubSl {
							maxInnerSubSl = dh
						}
					}
					if dx+1 < NavCellSize && dy+1 < NavCellSize && wx+1 < ter.Width && wy+1 < ter.Height {
						if sl := ter.SlopeAt(float64(wx)+0.5, float64(wy)+0.5); sl > maxInnerSubSl {
							maxInnerSubSl = sl
						}
					}
					if dep := wl - h0; dep > maxDep {
						maxDep = dep
					}
				}
			}
			cellSl := maxSl
			if maxInnerSubSl > hardMaxSlope && maxInnerSubSl > cellSl {
				cellSl = maxInnerSubSl
			}
			ng.CellSlope[idx] = float32(cellSl)
			if maxSl > navMaxSlope || maxInnerSubSl > hardMaxSlope {
				ng.BaseBlocked[idx] = true
			}
			if maxSl > footNavMaxSlope || maxInnerSubSl > footHardMaxSlope {
				ng.FootBaseBlocked[idx] = true
			}
			if maxSl > wheelNavMaxSlope || maxInnerSubSl > wheelHardMaxSlope {
				ng.WheelBaseBlocked[idx] = true
			}
			ng.WaterDepth[idx] = float32(maxDep)
		}
	}
	// Pass 1b: Catch sharp 1-pixel ledges that straddle a 2-unit cell boundary (e.g. x=511->512)
	// where integer central-difference SlopeAt halved the step below navMaxSlope on BOTH sides.
	// Only fires when BOTH adjacent cells are currently unblocked, so normal cliff walls are never inflated.
	for cy := 0; cy < rows; cy++ {
		py0 := cy * NavCellSize
		for cx := 0; cx < cols; cx++ {
			px0 := cx * NavCellSize
			idx := cy*cols + cx
			if cx+1 < cols {
				nIdx := idx + 1
				wx := px0 + NavCellSize - 1
				if wx+1 < ter.Width {
					edgeSl := 0.0
					for dy := 0; dy < NavCellSize; dy++ {
						wy := clampInt(py0+dy, 0, ter.Height-1)
						dh := math.Abs(float64(ter.Heights[wy*ter.Width+(wx+1)]) - float64(ter.Heights[wy*ter.Width+wx]))
						if dh > edgeSl {
							edgeSl = dh
						}
						if wy+1 < ter.Height {
							if qs := ter.SlopeAt(float64(wx)+0.5, float64(wy)+0.5); qs > edgeSl {
								edgeSl = qs
							}
						}
					}
					if edgeSl > hardMaxSlope && !ng.BaseBlocked[idx] && !ng.BaseBlocked[nIdx] {
						ng.BaseBlocked[idx] = true
						if float32(edgeSl) > ng.CellSlope[idx] {
							ng.CellSlope[idx] = float32(edgeSl)
						}
					}
					if edgeSl > footHardMaxSlope && !ng.FootBaseBlocked[idx] && !ng.FootBaseBlocked[nIdx] {
						ng.FootBaseBlocked[idx] = true
					}
					if edgeSl > wheelHardMaxSlope && !ng.WheelBaseBlocked[idx] && !ng.WheelBaseBlocked[nIdx] {
						ng.WheelBaseBlocked[idx] = true
					}
				}
			}
			if cy+1 < rows {
				nIdx := idx + cols
				wy := py0 + NavCellSize - 1
				if wy+1 < ter.Height {
					edgeSl := 0.0
					for dx := 0; dx < NavCellSize; dx++ {
						wx := clampInt(px0+dx, 0, ter.Width-1)
						dh := math.Abs(float64(ter.Heights[(wy+1)*ter.Width+wx]) - float64(ter.Heights[wy*ter.Width+wx]))
						if dh > edgeSl {
							edgeSl = dh
						}
						if wx+1 < ter.Width {
							if qs := ter.SlopeAt(float64(wx)+0.5, float64(wy)+0.5); qs > edgeSl {
								edgeSl = qs
							}
						}
					}
					if edgeSl > hardMaxSlope && !ng.BaseBlocked[idx] && !ng.BaseBlocked[nIdx] {
						ng.BaseBlocked[idx] = true
						if float32(edgeSl) > ng.CellSlope[idx] {
							ng.CellSlope[idx] = float32(edgeSl)
						}
					}
					if edgeSl > footHardMaxSlope && !ng.FootBaseBlocked[idx] && !ng.FootBaseBlocked[nIdx] {
						ng.FootBaseBlocked[idx] = true
					}
					if edgeSl > wheelHardMaxSlope && !ng.WheelBaseBlocked[idx] && !ng.WheelBaseBlocked[nIdx] {
						ng.WheelBaseBlocked[idx] = true
					}
				}
			}
		}
	}
	// Pass 1c: Apply 3D bridge decks (drivable over deep water/cliffs) and strict no-underpass flank barriers.
	if len(ter.Bridges) > 0 {
		ng.applyBridgeCellsInWindow(0, 0, cols-1, rows-1)
	}
	// Precompute exact Euclidean distance from every cell to the nearest cliff cell per locomotion
	// so MoveCost can apply a smooth cliff-brink repulsion skirt without per-tick cost.
	computeBoundaryClearanceInto(ng.BaseBlocked, cols, rows, float64(NavCellSize), ng.CliffProx)
	computeBoundaryClearanceInto(ng.FootBaseBlocked, cols, rows, float64(NavCellSize), ng.FootCliffProx)
	computeBoundaryClearanceInto(ng.WheelBaseBlocked, cols, rows, float64(NavCellSize), ng.WheelCliffProx)

	// 2. Stamp initial static obstacles
	if staticObstacles != nil {
		for _, obs := range staticObstacles {
			ng.stampObstacle(obs, 1)
		}
	} else {
		for _, obs := range ter.Meta.Obstacles {
			switch obs.Type {
			case "building", "ruin", "wall", "fence", "tank_trap":
				mask := AllClassMask
				if oDef, ok := gd.Obstacles.Obstacles[obs.Type]; ok {
					mask = ClassMaskForObstacle(oDef.CrushClasses, oDef.PassClasses)
				}
				ng.stampObstacle(ObstacleFootprint{
					Pos:            obs.Pos,
					Radius:         obs.Scale,
					Polygon:        obs.Polygon,
					BlockClassMask: mask,
				}, 1)
			case "rock":
				if obs.Scale > 2.4 && len(obs.Polygon) >= 3 {
					ng.stampObstacle(ObstacleFootprint{Pos: obs.Pos, Radius: obs.Scale, Polygon: obs.Polygon, BlockClassMask: AllClassMask}, 1)
				}
			}
		}
		treeMask := ClassMaskForObstacle([]data.SizeClass{data.SizeL, data.SizeXL}, []data.SizeClass{data.SizeXS})
		if tDef, ok := gd.Obstacles.Obstacles["tree"]; ok {
			treeMask = ClassMaskForObstacle(tDef.CrushClasses, tDef.PassClasses)
		}
		for _, tr := range ter.Meta.Trees {
			ng.stampObstacle(ObstacleFootprint{
				Pos:            tr.Pos,
				Radius:         math.Max(1.05, tr.TrunkRadius),
				BlockClassMask: treeMask,
			}, 1)
		}
	}

	// 3. Build exact clearance maps & connected components for all size classes
	ng.RebuildAll()
	return ng
}

func (ng *NavGrid) baseBlockedForClass(ci int) []bool {
	switch NavLocomotion(ci) {
	case data.LocomotionFoot:
		return ng.FootBaseBlocked
	case data.LocomotionWheels:
		return ng.WheelBaseBlocked
	default:
		return ng.BaseBlocked
	}
}

func (ng *NavGrid) cellEffectiveSurface(idx int) data.SurfaceDef {
	sid := ng.Ter.Surfaces[idx]
	if ng.BridgeDeck[idx] {
		sid = ng.BridgeSurf[idx]
	}
	if int(sid) < len(ng.Ter.GameData.Surfaces.ByID) {
		return ng.Ter.GameData.Surfaces.ByID[sid]
	}
	return ng.Ter.GameData.Surfaces.ByID[0]
}

func (ng *NavGrid) cellSurfaceBlocked(ci, idx int) bool {
	if ng.Ter == nil || ng.Ter.GameData == nil {
		return false
	}
	return !ng.cellEffectiveSurface(idx).PassableFor(NavLocomotion(ci))
}

// RebuildAll recomputes per-class Euclidean clearance and connected components across the full map.
func (ng *NavGrid) RebuildAll() {
	n := ng.Cols * ng.Rows
	impassable := make([]bool, n)
	for ci := 0; ci < numClasses; ci++ {
		wadeMax := float32(ng.ClassWadeDepth[ci] * 0.88)
		om := ng.ObstacleMask[ci]
		bb := ng.baseBlockedForClass(ci)
		blockNarrow := ci == NavL || ci == NavXL || ci == NavLWheeled
		for i := 0; i < n; i++ {
			impassable[i] = bb[i] || ng.cellSurfaceBlocked(ci, i) || om[i] > 0 || ng.WaterDepth[i] > wadeMax || (blockNarrow && ng.BridgeNarrow[i])
		}
		computeBoundaryClearanceInto(impassable, ng.Cols, ng.Rows, float64(NavCellSize), ng.Clearance[ci])
		ng.rebuildComponents(ci)
	}
	ng.Version++
}

// UpdateStaticObstacles rebuilds ObstacleMask, clearance, and components after a static obstacle
// is added or destroyed within [minX..maxX] x [minY..maxY].
func (ng *NavGrid) UpdateStaticObstacles(minX, minY, maxX, maxY float64, activeStatic []ObstacleFootprint) {
	c0 := clampInt(int(math.Floor(minX/float64(NavCellSize)))-1, 0, ng.Cols-1)
	c1 := clampInt(int(math.Ceil(maxX/float64(NavCellSize)))+1, 0, ng.Cols-1)
	r0 := clampInt(int(math.Floor(minY/float64(NavCellSize)))-1, 0, ng.Rows-1)
	r1 := clampInt(int(math.Ceil(maxY/float64(NavCellSize)))+1, 0, ng.Rows-1)

	// Clear obstacle mask inside affected rectangle and re-stamp any overlapping active static obstacles
	for ci := 0; ci < numClasses; ci++ {
		om := ng.ObstacleMask[ci]
		for cy := r0; cy <= r1; cy++ {
			row := cy * ng.Cols
			for cx := c0; cx <= c1; cx++ {
				om[row+cx] = 0
			}
		}
	}
	for _, obs := range activeStatic {
		r := obs.Radius + float64(NavCellSize)
		if obs.Pos.X+r < minX-2 || obs.Pos.X-r > maxX+2 || obs.Pos.Y+r < minY-2 || obs.Pos.Y-r > maxY+2 {
			continue
		}
		ng.stampObstacleClamped(obs, c0, r0, c1, r1)
	}

	// Recompute clearance locally inside a padded window (maxRadius/cellSize + 5 margin)
	maxRad := 0.0
	for ci := 0; ci < numClasses; ci++ {
		if ng.ClassRadii[ci] > maxRad {
			maxRad = ng.ClassRadii[ci]
		}
	}
	pad := int(math.Ceil(maxRad/float64(NavCellSize))) + 5
	wc0 := clampInt(c0-pad, 0, ng.Cols-1)
	wc1 := clampInt(c1+pad, 0, ng.Cols-1)
	wr0 := clampInt(r0-pad, 0, ng.Rows-1)
	wr1 := clampInt(r1+pad, 0, ng.Rows-1)
	ww := wc1 - wc0 + 1
	wh := wr1 - wr0 + 1
	subImp := make([]bool, ww*wh)
	subClr := make([]float32, ww*wh)

	for ci := 0; ci < numClasses; ci++ {
		wadeMax := float32(ng.ClassWadeDepth[ci] * 0.88)
		om := ng.ObstacleMask[ci]
		bb := ng.baseBlockedForClass(ci)
		blockNarrow := ci == NavL || ci == NavXL || ci == NavLWheeled
		for ly := 0; ly < wh; ly++ {
			gy := wr0 + ly
			for lx := 0; lx < ww; lx++ {
				gx := wc0 + lx
				gi := gy*ng.Cols + gx
				subImp[ly*ww+lx] = bb[gi] || ng.cellSurfaceBlocked(ci, gi) || om[gi] > 0 || ng.WaterDepth[gi] > wadeMax || (blockNarrow && ng.BridgeNarrow[gi])
			}
		}
		computeLocalClearanceInto(subImp, ww, wh, wc0, wr0, ng.Cols, ng.Rows, float64(NavCellSize), subClr)

		// Copy inner valid core back into ng.Clearance[ci]
		innerPad := int(math.Ceil(ng.ClassRadii[ci]/float64(NavCellSize))) + 2
		ic0 := clampInt(c0-innerPad, wc0, wc1)
		ic1 := clampInt(c1+innerPad, wc0, wc1)
		ir0 := clampInt(r0-innerPad, wr0, wr1)
		ir1 := clampInt(r1+innerPad, wr0, wr1)
		for gy := ir0; gy <= ir1; gy++ {
			ly := gy - wr0
			for gx := ic0; gx <= ic1; gx++ {
				lx := gx - wc0
				ng.Clearance[ci][gy*ng.Cols+gx] = subClr[ly*ww+lx]
			}
		}
		ng.updateComponentsLocal(ci, ic0, ir0, ic1, ir1)
	}
	ng.Version++
}

// applyBridgeCellsInWindow stamps intact bridge deck passability, narrow-bridge filters,
// lateral no-underpass flank barriers, and collapsed bridge gaps across [c0..c1] x [r0..r1].
func (ng *NavGrid) applyBridgeCellsInWindow(c0, r0, c1, r1 int) {
	ter := ng.Ter
	if ter == nil || len(ter.Bridges) == 0 {
		return
	}
	cs := float64(NavCellSize)
	for cy := r0; cy <= r1; cy++ {
		wy := float64(cy)*cs + cs*0.5
		row := cy * ng.Cols
		for cx := c0; cx <= c1; cx++ {
			wx := float64(cx)*cs + cs*0.5
			idx := row + cx
			onDeck, narrow, inBarrier, inGap := ter.BridgeNavInfoAt(wx, wy)
			if onDeck {
				ng.BaseBlocked[idx] = false
				ng.FootBaseBlocked[idx] = false
				ng.WheelBaseBlocked[idx] = false
				ng.BridgeDeck[idx] = true
				ng.BridgeSurf[idx] = ter.SurfaceIDAt(wx, wy)
				ng.WaterDepth[idx] = 0
				ng.CellSlope[idx] = 0.06
				ng.BridgeNarrow[idx] = narrow
			} else if inBarrier || inGap {
				ng.BaseBlocked[idx] = true
				ng.FootBaseBlocked[idx] = true
				ng.WheelBaseBlocked[idx] = true
				ng.BridgeDeck[idx] = false
				ng.BridgeNarrow[idx] = false
			} else {
				ng.BridgeDeck[idx] = false
				ng.BridgeNarrow[idx] = false
			}
		}
	}
}

// RefreshBridgeRegion recomputes terrain passability, bridge deck/barrier overlays, local
// clearance, and connected components after a bridge segment collapses or is rebuilt.
func (ng *NavGrid) RefreshBridgeRegion(minX, minY, maxX, maxY float64) {
	ter := ng.Ter
	if ter == nil {
		return
	}
	gd := ter.GameData
	c0 := clampInt(int(math.Floor(minX/float64(NavCellSize)))-2, 0, ng.Cols-1)
	c1 := clampInt(int(math.Ceil(maxX/float64(NavCellSize)))+2, 0, ng.Cols-1)
	r0 := clampInt(int(math.Floor(minY/float64(NavCellSize)))-2, 0, ng.Rows-1)
	r1 := clampInt(int(math.Ceil(maxY/float64(NavCellSize)))+2, 0, ng.Rows-1)

	hardMaxSlope := gd.Physics.MaxSlopeFor(data.LocomotionTracks) * 1.05
	navMaxSlope := gd.Physics.MaxSlopeFor(data.LocomotionTracks) * 0.92
	footHardMaxSlope := gd.Physics.MaxSlopeFor(data.LocomotionFoot) * 1.05
	footNavMaxSlope := gd.Physics.MaxSlopeFor(data.LocomotionFoot) * 0.92
	wheelHardMaxSlope := gd.Physics.MaxSlopeFor(data.LocomotionWheels) * 1.05
	wheelNavMaxSlope := gd.Physics.MaxSlopeFor(data.LocomotionWheels) * 0.92
	wl := ter.WaterLevel

	for cy := r0; cy <= r1; cy++ {
		py0 := cy * NavCellSize
		row := cy * ng.Cols
		for cx := c0; cx <= c1; cx++ {
			px0 := cx * NavCellSize
			idx := row + cx
			ng.BaseBlocked[idx] = false
			ng.FootBaseBlocked[idx] = false
			ng.WheelBaseBlocked[idx] = false
			ng.BridgeDeck[idx] = false
			ng.BridgeNarrow[idx] = false

			maxSl := 0.0
			maxDep := 0.0
			for dy := 0; dy < NavCellSize; dy++ {
				wy := clampInt(py0+dy, 0, ter.Height-1)
				for dx := 0; dx < NavCellSize; dx++ {
					wx := clampInt(px0+dx, 0, ter.Width-1)
					h0 := float64(ter.Heights[wy*ter.Width+wx])
					if dep := wl - h0; dep > maxDep {
						maxDep = dep
					}
					if wx+1 < ter.Width {
						if dh := math.Abs(float64(ter.Heights[wy*ter.Width+(wx+1)]) - h0); dh > maxSl {
							maxSl = dh
						}
					}
					if wy+1 < ter.Height {
						if dh := math.Abs(float64(ter.Heights[(wy+1)*ter.Width+wx]) - h0); dh > maxSl {
							maxSl = dh
						}
					}
				}
			}
			ng.CellSlope[idx] = float32(maxSl)
			ng.WaterDepth[idx] = float32(maxDep)
			if maxSl > navMaxSlope || maxSl > hardMaxSlope {
				ng.BaseBlocked[idx] = true
			}
			if maxSl > footNavMaxSlope || maxSl > footHardMaxSlope {
				ng.FootBaseBlocked[idx] = true
			}
			if maxSl > wheelNavMaxSlope || maxSl > wheelHardMaxSlope {
				ng.WheelBaseBlocked[idx] = true
			}
		}
	}
	ng.applyBridgeCellsInWindow(c0, r0, c1, r1)

	maxRad := 0.0
	for ci := 0; ci < numClasses; ci++ {
		if ng.ClassRadii[ci] > maxRad {
			maxRad = ng.ClassRadii[ci]
		}
	}
	pad := int(math.Ceil(maxRad/float64(NavCellSize))) + 5
	wc0 := clampInt(c0-pad, 0, ng.Cols-1)
	wc1 := clampInt(c1+pad, 0, ng.Cols-1)
	wr0 := clampInt(r0-pad, 0, ng.Rows-1)
	wr1 := clampInt(r1+pad, 0, ng.Rows-1)
	ww := wc1 - wc0 + 1
	wh := wr1 - wr0 + 1
	subImp := make([]bool, ww*wh)
	subClr := make([]float32, ww*wh)

	for ci := 0; ci < numClasses; ci++ {
		wadeMax := float32(ng.ClassWadeDepth[ci] * 0.88)
		om := ng.ObstacleMask[ci]
		bb := ng.baseBlockedForClass(ci)
		blockNarrow := ci == NavL || ci == NavXL || ci == NavLWheeled
		for ly := 0; ly < wh; ly++ {
			gy := wr0 + ly
			for lx := 0; lx < ww; lx++ {
				gx := wc0 + lx
				gi := gy*ng.Cols + gx
				subImp[ly*ww+lx] = bb[gi] || ng.cellSurfaceBlocked(ci, gi) || om[gi] > 0 || ng.WaterDepth[gi] > wadeMax || (blockNarrow && ng.BridgeNarrow[gi])
			}
		}
		computeLocalClearanceInto(subImp, ww, wh, wc0, wr0, ng.Cols, ng.Rows, float64(NavCellSize), subClr)

		innerPad := int(math.Ceil(ng.ClassRadii[ci]/float64(NavCellSize))) + 2
		ic0 := clampInt(c0-innerPad, wc0, wc1)
		ic1 := clampInt(c1+innerPad, wc0, wc1)
		ir0 := clampInt(r0-innerPad, wr0, wr1)
		ir1 := clampInt(r1+innerPad, wr0, wr1)
		for gy := ir0; gy <= ir1; gy++ {
			ly := gy - wr0
			for gx := ic0; gx <= ic1; gx++ {
				lx := gx - wc0
				ng.Clearance[ci][gy*ng.Cols+gx] = subClr[ly*ww+lx]
			}
		}
		ng.updateComponentsLocal(ci, ic0, ir0, ic1, ir1)
	}
	ng.Version++
}

// SetWreckFootprints updates the dynamic wreck/boulder traversal penalty layer in O(wrecks) time.
// Uses a high-cost inner core matching the obstacle body plus a softer outer clearance skirt so
// S/M paths route cleanly past boulders & wrecks instead of grazing their corners, while still
// permitting passage through narrow gaps when no open detour exists.
func (ng *NavGrid) SetWreckFootprints(wrecks []WreckFootprint) {
	for _, idx := range ng.stampedWrecks {
		ng.WreckCost[idx] = 0
	}
	ng.stampedWrecks = ng.stampedWrecks[:0]

	cs := float64(NavCellSize)
	for _, wr := range wrecks {
		coreRad := wr.Radius + 1.1
		outerRad := wr.Radius + 2.0
		c0 := clampInt(int(math.Floor((wr.Pos.X-outerRad)/cs)), 0, ng.Cols-1)
		c1 := clampInt(int(math.Floor((wr.Pos.X+outerRad)/cs)), 0, ng.Cols-1)
		r0 := clampInt(int(math.Floor((wr.Pos.Y-outerRad)/cs)), 0, ng.Rows-1)
		r1 := clampInt(int(math.Floor((wr.Pos.Y+outerRad)/cs)), 0, ng.Rows-1)
		corePen := uint8(80)
		outerPen := uint8(40)
		if wr.Mass >= 50 {
			corePen = 140 // heavy wrecks & boulders strongly encourage S/M detouring
			outerPen = 65
		}
		coreRadSq := coreRad * coreRad
		outerRadSq := outerRad * outerRad
		for cy := r0; cy <= r1; cy++ {
			wy := float64(cy)*cs + cs*0.5
			for cx := c0; cx <= c1; cx++ {
				wx := float64(cx)*cs + cs*0.5
				dx, dy := wx-wr.Pos.X, wy-wr.Pos.Y
				dSq := dx*dx + dy*dy
				if dSq <= outerRadSq {
					pen := outerPen
					if dSq <= coreRadSq {
						pen = corePen
					}
					idx := cy*ng.Cols + cx
					if ng.WreckCost[idx] == 0 {
						ng.stampedWrecks = append(ng.stampedWrecks, idx)
					}
					if pen > ng.WreckCost[idx] {
						ng.WreckCost[idx] = pen
					}
				}
			}
		}
	}
}

// SetIdleUnitFootprints updates the lightweight dynamic penalty layer for parked/idle/holding
// living vehicles so moving units route cleanly around stationary allies instead of pushing through them.
func (ng *NavGrid) SetIdleUnitFootprints(units []WreckFootprint) {
	for _, idx := range ng.stampedIdle {
		ng.IdleUnitCost[idx] = 0
	}
	ng.stampedIdle = ng.stampedIdle[:0]

	cs := float64(NavCellSize)
	for _, u := range units {
		rad := u.Radius + 1.0
		c0 := clampInt(int(math.Floor((u.Pos.X-rad)/cs)), 0, ng.Cols-1)
		c1 := clampInt(int(math.Floor((u.Pos.X+rad)/cs)), 0, ng.Cols-1)
		r0 := clampInt(int(math.Floor((u.Pos.Y-rad)/cs)), 0, ng.Rows-1)
		r1 := clampInt(int(math.Floor((u.Pos.Y+rad)/cs)), 0, ng.Rows-1)
		radSq := rad * rad
		for cy := r0; cy <= r1; cy++ {
			wy := float64(cy)*cs + cs*0.5
			for cx := c0; cx <= c1; cx++ {
				wx := float64(cx)*cs + cs*0.5
				dx, dy := wx-u.Pos.X, wy-u.Pos.Y
				dSq := dx*dx + dy*dy
				if dSq <= radSq {
					pen := uint8(90)
					if dSq <= u.Radius*u.Radius {
						pen = 140
					}
					idx := cy*ng.Cols + cx
					if ng.IdleUnitCost[idx] == 0 {
						ng.stampedIdle = append(ng.stampedIdle, idx)
					}
					if pen > ng.IdleUnitCost[idx] {
						ng.IdleUnitCost[idx] = pen
					}
				}
			}
		}
	}
}

func (ng *NavGrid) stampObstacle(obs ObstacleFootprint, delta int) {
	ng.stampObstacleClamped(obs, 0, 0, ng.Cols-1, ng.Rows-1)
	_ = delta
}

func (ng *NavGrid) stampObstacleClamped(obs ObstacleFootprint, minC, minR, maxC, maxR int) {
	mask := obs.BlockClassMask
	if mask == 0 {
		mask = AllClassMask
	}
	stampCell := func(idx int) {
		for ci := 0; ci < numClasses; ci++ {
			if (mask & (1 << uint(ci))) != 0 {
				ng.ObstacleMask[ci][idx]++
			}
		}
	}

	cs := float64(NavCellSize)
	rad := obs.Radius
	if len(obs.Polygon) >= 3 {
		minX, maxX := obs.Pos.X, obs.Pos.X
		minY, maxY := obs.Pos.Y, obs.Pos.Y
		for _, p := range obs.Polygon {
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
		c0 := clampInt(int(math.Floor((minX-0.75)/cs)), minC, maxC)
		c1 := clampInt(int(math.Floor((maxX+0.75)/cs)), minC, maxC)
		r0 := clampInt(int(math.Floor((minY-0.75)/cs)), minR, maxR)
		r1 := clampInt(int(math.Floor((maxY+0.75)/cs)), minR, maxR)
		// Allow thin barriers (walls/fences < 2u thick) to reliably stamp crossed 2u nav cells.
		edgePadSq := 0.0
		if (maxX-minX) < 3.0 || (maxY-minY) < 3.0 {
			edgePadSq = 0.72 * 0.72
		}
		for cy := r0; cy <= r1; cy++ {
			wy := float64(cy)*cs + cs*0.5
			for cx := c0; cx <= c1; cx++ {
				wx := float64(cx)*cs + cs*0.5
				pt := vec.V2(wx, wy)
				if pointInPoly(pt, obs.Polygon) || (edgePadSq > 0 && distSqToPoly(pt, obs.Polygon) <= edgePadSq) {
					stampCell(cy*ng.Cols + cx)
				}
			}
		}
		return
	}

	if rad < 0.45 {
		rad = 0.45
	}
	c0 := clampInt(int(math.Floor((obs.Pos.X-rad)/cs)), minC, maxC)
	c1 := clampInt(int(math.Floor((obs.Pos.X+rad)/cs)), minC, maxC)
	r0 := clampInt(int(math.Floor((obs.Pos.Y-rad)/cs)), minR, maxR)
	r1 := clampInt(int(math.Floor((obs.Pos.Y+rad)/cs)), minR, maxR)
	radSq := rad * rad
	halfCS := cs * 0.5
	for cy := r0; cy <= r1; cy++ {
		wy := float64(cy)*cs + halfCS
		dy := math.Abs(wy - obs.Pos.Y)
		if dy > halfCS {
			dy -= halfCS
		} else {
			dy = 0
		}
		for cx := c0; cx <= c1; cx++ {
			wx := float64(cx)*cs + halfCS
			dx := math.Abs(wx - obs.Pos.X)
			if dx > halfCS {
				dx -= halfCS
			} else {
				dx = 0
			}
			if dx*dx+dy*dy <= radSq {
				stampCell(cy*ng.Cols + cx)
			}
		}
	}
}

// WorldToCell converts a world coordinate to a clamped 2-unit navigation cell.
func (ng *NavGrid) WorldToCell(p vec.Vec2) (int, int) {
	cx := clampInt(int(math.Floor(p.X/float64(NavCellSize))), 0, ng.Cols-1)
	cy := clampInt(int(math.Floor(p.Y/float64(NavCellSize))), 0, ng.Rows-1)
	return cx, cy
}

// CellCenter returns the world-space center of navigation cell (cx, cy).
func (ng *NavGrid) CellCenter(cx, cy int) vec.Vec2 {
	cs := float64(NavCellSize)
	return vec.V2(float64(cx)*cs+cs*0.5, float64(cy)*cs+cs*0.5)
}

// Passable reports whether a unit of size class index ci (0..3) fits cleanly at cell (cx, cy).
func (ng *NavGrid) Passable(ci, cx, cy int) bool {
	if cx < 0 || cx >= ng.Cols || cy < 0 || cy >= ng.Rows {
		return false
	}
	return float64(ng.Clearance[ci][cy*ng.Cols+cx]) >= ng.ClassRadii[ci]-0.05
}

// CanStep reports whether moving one step (4- or 8-neighbor) from (x0,y0) to (x1,y1) is valid
// without corner-cutting across blocked diagonals.
func (ng *NavGrid) CanStep(ci, x0, y0, x1, y1 int) bool {
	if !ng.Passable(ci, x1, y1) {
		return false
	}
	if x0 != x1 && y0 != y1 {
		if !ng.Passable(ci, x1, y0) || !ng.Passable(ci, x0, y1) {
			return false
		}
	}
	return true
}

// MoveCost returns the relative traversal cost multiplier (>= 0.75) for entering cell (cx, cy)
// for size class index ci, accounting for roads, mud/rubble, wading water, and wreck detouring.
func (ng *NavGrid) MoveCost(ci, cx, cy int) float64 {
	idx := cy*ng.Cols + cx
	cost := 1.0

	loc := NavLocomotion(ci)
	isXS := loc == data.LocomotionFoot
	// Surface speed preference (1 / effectiveSpeed), combining underlying terrain speed with
	// shallow-water wading lerp(1.0, 0.50, depth/wadeDepth) and heavy hazard avoidance for DPS surfaces.
	s := ng.cellEffectiveSurface(idx)
	mult := s.SpeedFor(loc)
	wd := float64(ng.WaterDepth[idx])
	if !ng.BridgeDeck[idx] && wd > 0.04 {
		mult *= data.ShallowWaterSpeedScale(wd, ng.ClassWadeDepth[ci])
	}
	if mult > 0.05 {
		cost = 1.0 / mult
	} else {
		cost = 25.0
	}
	onFastRoad := (ng.BridgeDeck[idx] || s.Speed.Tracks >= 0.84 || s.Name == "road" || s.Name == "gravel_road" || s.Name == "concrete") && wd <= 0.08
	if onFastRoad {
		// Stronger road preference for vehicles (tracks & wheels) so tanks and buggies stick to nearby
		// asphalt/gravel roads around corners and bends, while foot robots stick to pure fastest-path physics
		// and all off-road obstacle/boulder/slope detouring weights keep their exact baseline balance.
		switch loc {
		case data.LocomotionWheels:
			if !ng.BridgeDeck[idx] && s.Name == "gravel_road" {
				cost *= 0.72
			} else {
				cost *= 0.65
			}
		case data.LocomotionTracks:
			if !ng.BridgeDeck[idx] && s.Name == "gravel_road" {
				cost *= 0.74
			} else {
				cost *= 0.68
			}
		}
		// Carriageway lane-centering margin so vehicles follow the interior of asphalt roads instead of scraping grass curbs.
		if !ng.IsInteriorFastRoadCell(cx, cy) {
			cost += 0.12
		} else if (cx > 0 && cy > 0 && !ng.IsFastRoadCell(cx-1, cy-1)) ||
			(cx+1 < ng.Cols && cy > 0 && !ng.IsFastRoadCell(cx+1, cy-1)) ||
			(cx > 0 && cy+1 < ng.Rows && !ng.IsFastRoadCell(cx-1, cy+1)) ||
			(cx+1 < ng.Cols && cy+1 < ng.Rows && !ng.IsFastRoadCell(cx+1, cy+1)) {
			cost += 0.03
		}
	}
	if !ng.BridgeDeck[idx] && wd > 0.08 {
		// Mild dry-land preference so units don't splash along shorelines right beside dry roads/ground,
		// while fast gravel/rock fords remain cheaper than long detours.
		cost += 0.25
	}
	if !ng.BridgeDeck[idx] && s.DPS > 0 {
		// Heavy hazard avoidance so units detour around damaging lava unless forced or ordered onto it.
		cost += s.DPS * 0.12
	}

	// Smooth quadratic slope penalty relative to locomotion's maxSlope
	locMaxSlope := ng.Ter.GameData.Physics.MaxSlopeFor(loc)
	if sl := float64(ng.CellSlope[idx]); sl > 0.12 {
		ratio := vec.Clamp(sl/math.Max(0.1, locMaxSlope), 0, 1)
		switch loc {
		case data.LocomotionFoot:
			cost += 0.9 * ratio * ratio
		case data.LocomotionWheels:
			cost += 3.8 * ratio * ratio
		default:
			cost += 3.0 * ratio * ratio
		}
	}

	// Smooth low-clearance repulsion skirt within 3.2u of any class-specific impassable boundary
	// (cliffs, rocks, 0-speed swamp/deep_water) so units stay centered on bridges, fords, and ramps.
	clrMargin := 3.2
	if isXS {
		clrMargin = 2.0
	}
	safeClr := ng.ClassRadii[ci] + clrMargin
	if clr := float64(ng.Clearance[ci][idx]); clr < safeClr {
		f := (safeClr - clr) / clrMargin
		cost += 2.4 * f * f
	}

	// Cliff-brink repulsion skirt within 4.5u of locomotion-specific cliffs
	cliffMargin := 4.5
	cliffProx := float64(ng.CliffProx[idx])
	switch loc {
	case data.LocomotionFoot:
		cliffMargin = 2.8
		cliffProx = float64(ng.FootCliffProx[idx])
	case data.LocomotionWheels:
		cliffProx = float64(ng.WheelCliffProx[idx])
	}
	if cliffProx < cliffMargin {
		f := (cliffMargin - cliffProx) / cliffMargin
		cost += 2.6 * f * f
	}

	baseCI := NavBaseSizeIndex(ci)
	// Dynamic wreck/boulder detouring for XS, S, M, and all wheeled units (tracked L/XL push through)
	if wc := ng.WreckCost[idx]; wc > 0 {
		if !CanCrushWrecks(ci) {
			if baseCI <= NavS {
				cost += float64(wc) * 0.14
			} else {
				cost += float64(wc) * 0.10
			}
		} else if ci == NavL && wc >= 120 {
			cost += 1.4 // heavies gently prefer open lanes but can push through boulders/wrecks
		}
	}

	// Dynamic detouring around stationary/parked friendly vehicles
	if ic := ng.IdleUnitCost[idx]; ic > 0 {
		if baseCI <= NavM {
			cost += float64(ic) * 0.14
		} else {
			cost += float64(ic) * 0.10
		}
	}
	return cost
}

// IsFastRoadCell reports whether cell (cx, cy) is a dry paved/gravel road, concrete apron, or
// intact elevated bridge deck (used to align HPA* cluster portals & formation lanes onto roads).
func (ng *NavGrid) IsFastRoadCell(cx, cy int) bool {
	if cx < 0 || cx >= ng.Cols || cy < 0 || cy >= ng.Rows || ng.Ter == nil || ng.Ter.GameData == nil {
		return false
	}
	idx := cy*ng.Cols + cx
	if ng.BridgeDeck[idx] {
		return true
	}
	if ng.WaterDepth[idx] > 0.08 {
		return false
	}
	s := ng.cellEffectiveSurface(idx)
	return s.Speed.Tracks >= 0.84 || s.Name == "road" || s.Name == "gravel_road" || s.Name == "concrete"
}

// IsInteriorFastRoadCell reports whether cell (cx, cy) and all 4 orthogonal neighbors are fast road cells
// (i.e. inside the road carriageway rather than on the outermost grass-blended curb pixel).
func (ng *NavGrid) IsInteriorFastRoadCell(cx, cy int) bool {
	if !ng.IsFastRoadCell(cx, cy) {
		return false
	}
	if (cx > 0 && !ng.IsFastRoadCell(cx-1, cy)) ||
		(cx+1 < ng.Cols && !ng.IsFastRoadCell(cx+1, cy)) ||
		(cy > 0 && !ng.IsFastRoadCell(cx, cy-1)) ||
		(cy+1 < ng.Rows && !ng.IsFastRoadCell(cx, cy+1)) {
		return false
	}
	return true
}

// IsAllFastRoadSegment reports whether every sampled point along a -> b already lies on a fast road.
func (ng *NavGrid) IsAllFastRoadSegment(a, b vec.Vec2) bool {
	dist := a.Dist(b)
	steps := int(math.Ceil(dist / 1.0))
	if steps < 1 {
		steps = 1
	}
	for i := 0; i <= steps; i++ {
		p := a.Lerp(b, float64(i)/float64(steps))
		cx, cy := ng.WorldToCell(p)
		if !ng.IsFastRoadCell(cx, cy) {
			return false
		}
	}
	return true
}

// IsAllInteriorFastRoadSegment reports whether every sampled point along a -> b stays inside the
// interior carriageway of a road (at least one cell clear of off-road grass shoulders).
func (ng *NavGrid) IsAllInteriorFastRoadSegment(a, b vec.Vec2) bool {
	dist := a.Dist(b)
	steps := int(math.Ceil(dist / 1.0))
	if steps < 1 {
		steps = 1
	}
	for i := 0; i <= steps; i++ {
		p := a.Lerp(b, float64(i)/float64(steps))
		cx, cy := ng.WorldToCell(p)
		if !ng.IsInteriorFastRoadCell(cx, cy) {
			return false
		}
	}
	return true
}

// SegmentOffRoadDistance estimates the world-unit distance along straight segment a -> b spent
// outside fast road cells, preventing string-pulling from replacing a short merge + road cruise
// with a long diagonal off-road shortcut across grass corners.
func (ng *NavGrid) SegmentOffRoadDistance(a, b vec.Vec2) float64 {
	dist := a.Dist(b)
	if dist < 1e-6 {
		return 0
	}
	steps := int(math.Ceil(dist / 1.0))
	if steps < 1 {
		steps = 1
	}
	off := 0
	for i := 0; i < steps; i++ {
		t := (float64(i) + 0.5) / float64(steps)
		p := a.Lerp(b, t)
		cx, cy := ng.WorldToCell(p)
		if !ng.IsFastRoadCell(cx, cy) {
			off++
		}
	}
	return dist * (float64(off) / float64(steps))
}

// SegmentTravelCost integrates MoveCost along straight world segment a -> b in 2-unit cell-step
// units, allowing path smoothing and live waypoint trimming to straighten grid staircases along
// uniform terrain without yanking road paths off onto slower grass, mud, or marsh.
func (ng *NavGrid) SegmentTravelCost(ci int, a, b vec.Vec2) float64 {
	dist := a.Dist(b)
	if dist < 1e-6 {
		return 0
	}
	steps := int(math.Ceil(dist / 1.0))
	if steps < 1 {
		steps = 1
	}
	acx, acy := ng.WorldToCell(a)
	startHasIdle := acx >= 0 && acx < ng.Cols && acy >= 0 && acy < ng.Rows && ng.IdleUnitCost[acy*ng.Cols+acx] > 0
	ownHalo := math.Max(3.5, ng.ClassRadii[ci]+2.6)
	baseCI := NavBaseSizeIndex(ci)
	sum := 0.0
	for i := 0; i < steps; i++ {
		t := (float64(i) + 0.5) / float64(steps)
		p := a.Lerp(b, t)
		cx, cy := ng.WorldToCell(p)
		mc := ng.MoveCost(ci, cx, cy)
		if startHasIdle && p.Dist(a) <= ownHalo && cx >= 0 && cx < ng.Cols && cy >= 0 && cy < ng.Rows {
			if ic := ng.IdleUnitCost[cy*ng.Cols+cx]; ic > 0 {
				if baseCI <= NavM {
					mc -= float64(ic) * 0.14
				} else {
					mc -= float64(ic) * 0.10
				}
			}
		}
		sum += mc
	}
	avgCost := sum / float64(steps)
	return (dist / float64(NavCellSize)) * avgCost
}

// ComponentAt returns the connected component ID at (cx, cy) for class ci (0 if impassable).
func (ng *NavGrid) ComponentAt(ci, cx, cy int) int32 {
	if cx < 0 || cx >= ng.Cols || cy < 0 || cy >= ng.Rows {
		return 0
	}
	return ng.CompID[ci][cy*ng.Cols+cx]
}

// SameComponent reports in O(1) whether two cells belong to the same passable connected component.
func (ng *NavGrid) SameComponent(ci, x0, y0, x1, y1 int) bool {
	c0 := ng.ComponentAt(ci, x0, y0)
	if c0 == 0 {
		return false
	}
	return c0 == ng.ComponentAt(ci, x1, y1)
}

// NearestPassable finds the closest passable cell to pos within maxRadiusCells.
func (ng *NavGrid) NearestPassable(ci int, pos vec.Vec2, maxRadiusCells int) (int, int, bool) {
	cx, cy := ng.WorldToCell(pos)
	if ng.Passable(ci, cx, cy) {
		return cx, cy, true
	}
	return ng.nearestMatchingCell(ci, cx, cy, 0, maxRadiusCells)
}

// NearestInComponent finds the closest passable cell to pos belonging to component comp (>0).
func (ng *NavGrid) NearestInComponent(ci int, pos vec.Vec2, comp int32, maxRadiusCells int) (int, int, bool) {
	cx, cy := ng.WorldToCell(pos)
	if comp > 0 && ng.ComponentAt(ci, cx, cy) == comp {
		return cx, cy, true
	}
	return ng.nearestMatchingCell(ci, cx, cy, comp, maxRadiusCells)
}

func (ng *NavGrid) nearestMatchingCell(ci, cx, cy int, wantComp int32, maxR int) (int, int, bool) {
	if maxR <= 0 {
		maxR = 24
	}
	bestX, bestY := -1, -1
	bestDistSq := 1 << 30
	for r := 1; r <= maxR; r++ {
		if bestX >= 0 && r*r > bestDistSq {
			break
		}
		for dy := -r; dy <= r; dy++ {
			ny := cy + dy
			if ny < 0 || ny >= ng.Rows {
				continue
			}
			for dx := -r; dx <= r; dx++ {
				if dx != -r && dx != r && dy != -r && dy != r {
					continue
				}
				nx := cx + dx
				if nx < 0 || nx >= ng.Cols {
					continue
				}
				comp := ng.CompID[ci][ny*ng.Cols+nx]
				if comp == 0 {
					continue
				}
				if wantComp > 0 && comp != wantComp {
					continue
				}
				d2 := dx*dx + dy*dy
				if d2 < bestDistSq || (d2 == bestDistSq && (ny < bestY || (ny == bestY && nx < bestX))) {
					bestDistSq = d2
					bestX, bestY = nx, ny
				}
			}
		}
	}
	return bestX, bestY, bestX >= 0
}

// CanSqueezeBetween reports whether a unit of class ci can physically exit a tight clearance crease
// (e.g. a diagonal 1-cell NavGrid pinch between an HQ and a nearby turret) along a short straight
// segment a -> b without crossing cliffs, deep water, solid obstacle cores, or steep vertical lips.
func (ng *NavGrid) CanSqueezeBetween(ci int, a, b vec.Vec2) bool {
	dist := a.Dist(b)
	if dist > 14.0 {
		return false
	}
	if dist < 0.5 {
		return true
	}
	wadeMax := float32(ng.ClassWadeDepth[ci] * 0.90)
	// Physical hull half-width clearance floor (tighter than conservative NavGrid ClassRadii,
	// yet strictly outside solid static structures/rocks).
	minPhysClr := float32(math.Max(1.15, ng.ClassRadii[ci]*0.58))
	if ci == ClassIndex(data.SizeXS) {
		minPhysClr = float32(math.Max(0.65, ng.ClassRadii[ci]*0.65))
	}
	bb := ng.baseBlockedForClass(ci)
	steps := int(math.Ceil(dist / 0.75))
	prevH := ng.Ter.HeightAt(a.X, a.Y)
	for i := 1; i <= steps; i++ {
		t := float64(i) / float64(steps)
		p := a.Lerp(b, t)
		cx, cy := ng.WorldToCell(p)
		idx := cy*ng.Cols + cx
		if bb[idx] || ng.cellSurfaceBlocked(ci, idx) || ng.ObstacleMask[ci][idx] > 0 || ng.WaterDepth[idx] > wadeMax {
			return false
		}
		if ng.Clearance[ci][idx] < minPhysClr {
			return false
		}
		h := ng.Ter.HeightAt(p.X, p.Y)
		if math.Abs(h-prevH) > 1.25 {
			return false
		}
		prevH = h
	}
	return true
}

// HasLineOfSight tests whether a straight segment from a to b stays inside passable,
// cliff-safe, low-cost cells for class ci (used by path smoothing / string-pulling).
func (ng *NavGrid) HasLineOfSight(ci int, a, b vec.Vec2) bool {
	dist := a.Dist(b)
	if dist < 0.5 {
		cx, cy := ng.WorldToCell(b)
		return ng.Passable(ci, cx, cy)
	}
	steps := int(math.Ceil(dist / 0.85))
	prevX, prevY := ng.WorldToCell(a)
	if !ng.Passable(ci, prevX, prevY) {
		return false
	}
	endX, endY := ng.WorldToCell(b)
	if !ng.Passable(ci, endX, endY) {
		return false
	}

	// Preserve extra clearance around cliffs/rocks during string-pulling whenever endpoints have room,
	// without rejecting genuine tight corridors where endpoints are already narrow.
	startIdx := prevY*ng.Cols + prevX
	endIdx := endY*ng.Cols + endX
	wantClr := ng.ClassRadii[ci] + 0.75
	endMinClr := math.Min(float64(ng.Clearance[ci][startIdx]), float64(ng.Clearance[ci][endIdx]))
	if endMinClr < wantClr {
		wantClr = math.Max(ng.ClassRadii[ci]-0.05, endMinClr-0.15)
	}
	endMaxSlope := math.Max(float64(ng.CellSlope[startIdx]), float64(ng.CellSlope[endIdx]))
	loc := NavLocomotion(ci)
	locMaxSlope := ng.Ter.GameData.Physics.MaxSlopeFor(loc)
	steepCutoff := ng.Ter.GameData.Physics.GentleMaxSlope + 0.18
	hardSlopeCutoff := locMaxSlope * 0.80
	if loc == data.LocomotionFoot {
		steepCutoff = locMaxSlope * 0.72
		hardSlopeCutoff = locMaxSlope * 0.88
	} else if loc == data.LocomotionWheels {
		steepCutoff = math.Min(steepCutoff, locMaxSlope*0.72)
	}
	endOnHazard := (!ng.BridgeDeck[startIdx] && ng.cellEffectiveSurface(startIdx).DPS > 0) ||
		(!ng.BridgeDeck[endIdx] && ng.cellEffectiveSurface(endIdx).DPS > 0)

	for i := 1; i <= steps; i++ {
		t := float64(i) / float64(steps)
		p := a.Lerp(b, t)
		cx, cy := ng.WorldToCell(p)
		if !ng.Passable(ci, cx, cy) {
			return false
		}
		idx := cy*ng.Cols + cx
		interior := dist > 3.5 && i > 1 && i < steps-1
		if interior {
			// Don't pull smoothed chords tight onto cliff brinks or rock corners
			if float64(ng.Clearance[ci][idx]) < wantClr {
				return false
			}
			// Don't shortcut flat/gentle paths diagonally across a steep ramp cheek
			if endMaxSlope < 0.30 && float64(ng.CellSlope[idx]) > steepCutoff {
				return false
			}
			// Never string-pull across near-cliff embankments (>80% MaxSlope) when endpoints are gentler
			if endMaxSlope < hardSlopeCutoff && float64(ng.CellSlope[idx]) > hardSlopeCutoff {
				return false
			}
			// Don't string-pull straight through other parked idle units when bypassing them
			// (ignoring the departing unit's own idle halo around endpoint a or b).
			ownHalo := math.Max(3.5, ng.ClassRadii[ci]+2.6)
			if ng.IdleUnitCost[idx] >= 80 && p.Dist(a) > ownHalo && p.Dist(b) > ownHalo {
				return false
			}
		}
		// Never string-pull safe paths across damaging surfaces (lava) when endpoints are safe
		if !endOnHazard && !ng.BridgeDeck[idx] && ng.cellEffectiveSurface(idx).DPS > 0 {
			return false
		}
		// Never string-pull non-crushing classes (XS/S/M and all wheeled units) across a blocking wreck/boulder
		if !CanCrushWrecks(ci) && ng.WreckCost[idx] >= 60 {
			return false
		}
		// Prevent corner-cutting on diagonal cell transitions
		if cx != prevX && cy != prevY {
			if !ng.Passable(ci, cx, prevY) || !ng.Passable(ci, prevX, cy) {
				return false
			}
		}
		prevX, prevY = cx, cy
	}
	return true
}

// updateComponentsLocal updates CompID[ci] after Clearance[ci] changed inside [ic0..ic1] x [ir0..ir1].
// Fast path (~0.01 ms): checks whether all passable cells on the 1-cell border ring share a single
// component AND remain mutually connected (along with every passable interior cell) via a single
// local BFS inside the expanded window. If so, global topology is mathematically guaranteed unchanged.
// Otherwise falls back cleanly to a full rebuildComponents(ci).
func (ng *NavGrid) updateComponentsLocal(ci, ic0, ir0, ic1, ir1 int) {
	cols, rows := ng.Cols, ng.Rows
	comp := ng.CompID[ci]
	clr := ng.Clearance[ci]
	minClr := float32(ng.ClassRadii[ci] - 0.05)

	bx0 := clampInt(ic0-1, 0, cols-1)
	bx1 := clampInt(ic1+1, 0, cols-1)
	by0 := clampInt(ir0-1, 0, rows-1)
	by1 := clampInt(ir1+1, 0, rows-1)
	bw := bx1 - bx0 + 1
	bh := by1 - by0 + 1

	// 1. Inspect the 1-cell exterior border ring around [ic0..ic1] x [ir0..ir1].
	var borderComp int32
	seedIdx := -1
	passableBorderCount := 0
	for y := by0; y <= by1; y++ {
		for x := bx0; x <= bx1; x++ {
			if x >= ic0 && x <= ic1 && y >= ir0 && y <= ir1 {
				continue // interior cell (clearance may have changed)
			}
			gi := y*cols + x
			if clr[gi] < minClr {
				continue
			}
			cid := comp[gi]
			if cid == 0 {
				ng.rebuildComponents(ci)
				return
			}
			if borderComp == 0 {
				borderComp = cid
				seedIdx = (y-by0)*bw + (x - bx0)
			} else if cid != borderComp {
				// Multiple components touch this window: obstacle addition/removal may bridge or split them.
				ng.rebuildComponents(ci)
				return
			}
			passableBorderCount++
		}
	}

	if borderComp == 0 {
		// Entire surrounding border ring is impassable (isolated pocket) -> safe fallback.
		ng.rebuildComponents(ci)
		return
	}

	// 2. Run a single local 4-connected BFS from seedIdx strictly inside [bx0..bx1] x [by0..by1].
	visited := make([]bool, bw*bh)
	queue := ng.bfsQueue[:0]
	visited[seedIdx] = true
	queue = append(queue, seedIdx)
	reachedBorder := 0
	for head := 0; head < len(queue); head++ {
		li := queue[head]
		lx := li % bw
		ly := li / bw
		gx := bx0 + lx
		gy := by0 + ly
		if gx < ic0 || gx > ic1 || gy < ir0 || gy > ir1 {
			reachedBorder++
		}
		if lx > 0 {
			nl := li - 1
			if !visited[nl] && clr[gy*cols+(gx-1)] >= minClr {
				visited[nl] = true
				queue = append(queue, nl)
			}
		}
		if lx+1 < bw {
			nl := li + 1
			if !visited[nl] && clr[gy*cols+(gx+1)] >= minClr {
				visited[nl] = true
				queue = append(queue, nl)
			}
		}
		if ly > 0 {
			nl := li - bw
			if !visited[nl] && clr[(gy-1)*cols+gx] >= minClr {
				visited[nl] = true
				queue = append(queue, nl)
			}
		}
		if ly+1 < bh {
			nl := li + bw
			if !visited[nl] && clr[(gy+1)*cols+gx] >= minClr {
				visited[nl] = true
				queue = append(queue, nl)
			}
		}
	}
	ng.bfsQueue = queue[:0]

	if reachedBorder != passableBorderCount {
		// Some border cell became disconnected locally (e.g. obstacle severed a bridge/chokepoint).
		ng.rebuildComponents(ci)
		return
	}

	// 3. Verify every passable interior cell was reached; if an isolated interior pocket exists, fall back.
	for y := ir0; y <= ir1; y++ {
		ly := y - by0
		rowG := y * cols
		rowL := ly * bw
		for x := ic0; x <= ic1; x++ {
			gi := rowG + x
			if clr[gi] >= minClr && !visited[rowL+(x-bx0)] {
				ng.rebuildComponents(ci)
				return
			}
		}
	}

	// 4. Commit exact updated CompID inside [ic0..ic1] x [ir0..ir1].
	for y := ir0; y <= ir1; y++ {
		rowG := y * cols
		for x := ic0; x <= ic1; x++ {
			gi := rowG + x
			if clr[gi] >= minClr {
				comp[gi] = borderComp
			} else {
				comp[gi] = 0
			}
		}
	}
}

func (ng *NavGrid) rebuildComponents(ci int) {
	cols, rows := ng.Cols, ng.Rows
	n := cols * rows
	comp := ng.CompID[ci]
	for i := 0; i < n; i++ {
		comp[i] = 0
	}
	minClr := float32(ng.ClassRadii[ci] - 0.05)
	clr := ng.Clearance[ci]

	// 4-connected BFS is exact for 8-direction no-corner-cutting movement.
	queue := ng.bfsQueue[:0]
	var nextComp int32 = 1
	for i := 0; i < n; i++ {
		if comp[i] != 0 || clr[i] < minClr {
			continue
		}
		cid := nextComp
		nextComp++
		comp[i] = cid
		queue = append(queue[:0], i)
		for head := 0; head < len(queue); head++ {
			cur := queue[head]
			cx := cur % cols
			cy := cur / cols
			if cx > 0 {
				ni := cur - 1
				if comp[ni] == 0 && clr[ni] >= minClr {
					comp[ni] = cid
					queue = append(queue, ni)
				}
			}
			if cx+1 < cols {
				ni := cur + 1
				if comp[ni] == 0 && clr[ni] >= minClr {
					comp[ni] = cid
					queue = append(queue, ni)
				}
			}
			if cy > 0 {
				ni := cur - cols
				if comp[ni] == 0 && clr[ni] >= minClr {
					comp[ni] = cid
					queue = append(queue, ni)
				}
			}
			if cy+1 < rows {
				ni := cur + cols
				if comp[ni] == 0 && clr[ni] >= minClr {
					comp[ni] = cid
					queue = append(queue, ni)
				}
			}
		}
	}
	ng.bfsQueue = queue[:0]
}

func computeBoundaryClearanceInto(impassable []bool, sw, sh int, cellSize float64, out []float32) {
	computeLocalClearanceInto(impassable, sw, sh, 0, 0, sw, sh, cellSize, out)
}

func computeLocalClearanceInto(impassable []bool, ww, wh, offX, offY, fullW, fullH int, cellSize float64, out []float32) {
	const inf = 1e12
	f := make([]float64, ww*wh)
	for i, imp := range impassable {
		if imp {
			f[i] = 0
		} else {
			f[i] = inf
		}
	}

	maxDim := ww
	if wh > maxDim {
		maxDim = wh
	}
	d1 := make([]float64, ww*wh)
	colIn := make([]float64, wh)
	colOut := make([]float64, wh)
	v := make([]int, maxDim)
	z := make([]float64, maxDim+1)

	for x := 0; x < ww; x++ {
		for y := 0; y < wh; y++ {
			colIn[y] = f[y*ww+x]
		}
		dt1D(colIn, colOut, v, z, wh)
		for y := 0; y < wh; y++ {
			d1[y*ww+x] = colOut[y]
		}
	}

	rowIn := make([]float64, ww)
	rowOut := make([]float64, ww)
	for y := 0; y < wh; y++ {
		copy(rowIn, d1[y*ww:(y+1)*ww])
		dt1D(rowIn, rowOut, v, z, ww)
		gy := offY + y
		edgeY := math.Min(float64(gy)+0.5, float64(fullH-gy)-0.5) * cellSize
		for x := 0; x < ww; x++ {
			idx := y*ww + x
			if impassable[idx] {
				out[idx] = 0
				continue
			}
			gx := offX + x
			dCells := math.Sqrt(rowOut[x])
			dWorld := math.Max(0, (dCells-0.5)*cellSize)
			edgeX := math.Min(float64(gx)+0.5, float64(fullW-gx)-0.5) * cellSize
			edgeD := math.Min(edgeX, edgeY)
			if edgeD < dWorld {
				dWorld = edgeD
			}
			out[idx] = float32(dWorld)
		}
	}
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
		d := float64(q - v[k])
		out[q] = d*d + f[v[k]]
	}
}
