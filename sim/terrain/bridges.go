package terrain

import (
	"math"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

const (
	// DefaultBridgeHighwayHP is the structural HP of one highway concrete viaduct segment.
	DefaultBridgeHighwayHP = 1500.0
	// DefaultBridgeCountryHP is the structural HP of one country steel-truss bridge segment.
	DefaultBridgeCountryHP = 900.0
	// BridgeSideBarrierWidth is the width of the lateral no-underpass/parapet strip on each side of a bridge.
	BridgeSideBarrierWidth = 2.6
)

// BridgeSegmentState holds live runtime geometry and destructibility state for one bridge span.
type BridgeSegmentState struct {
	BridgeIdx int
	BridgeID  int
	SegIdx    int
	SegID     int
	Style     string // "highway" | "country"
	Narrow    bool
	Pos       vec.Vec2
	Angle     float64
	Cos       float64
	Sin       float64
	Length    float64
	HalfL     float64
	Width     float64
	HalfW     float64
	DeckZ0    float64
	DeckZ1    float64
	HP        float64
	MaxHP     float64
	Destroyed bool
	SurfID    uint8
}

// BridgeState holds live runtime state for one segmented bridge.
type BridgeState struct {
	ID         int
	Style      string
	Narrow     bool
	Width      float64
	StartPos   vec.Vec2
	EndPos     vec.Vec2
	DeckZStart float64
	DeckZEnd   float64
	CrownZ     float64
	Segments   []BridgeSegmentState
}

type bridgeCellRef struct {
	bridgeIdx int
	segIdx    int
}

func (t *Terrain) initBridges() {
	if len(t.Meta.Bridges) == 0 {
		return
	}
	roadID := uint8(1)
	gravelID := uint8(9)
	if t.GameData != nil {
		if id, ok := t.GameData.Surfaces.SurfaceID("road"); ok {
			roadID = id
		}
		if id, ok := t.GameData.Surfaces.SurfaceID("gravel_road"); ok {
			gravelID = id
		} else if id, ok := t.GameData.Surfaces.SurfaceID("dirt_road"); ok {
			gravelID = id
		}
	}

	t.Bridges = make([]*BridgeState, 0, len(t.Meta.Bridges))
	t.bridgeCells = make([][]bridgeCellRef, t.SurfCols*t.SurfRows)

	for bIdx, sp := range t.Meta.Bridges {
		if len(sp.Segments) == 0 {
			continue
		}
		style := sp.Style
		if style == "" {
			if sp.Narrow {
				style = "country"
			} else {
				style = "highway"
			}
		}
		surfID := roadID
		defaultHP := DefaultBridgeHighwayHP
		if style == "country" {
			surfID = gravelID
			defaultHP = DefaultBridgeCountryHP
		}
		defaultW := sp.Width
		if defaultW <= 0 {
			if sp.Narrow {
				defaultW = 6.0
			} else if style == "country" {
				defaultW = 16.0
			} else {
				defaultW = 20.0
			}
		}

		// Resolve abutment endpoints if omitted on legacy sketch bridges.
		startPos := sp.StartPos
		endPos := sp.EndPos
		if startPos.LenSq() < 1e-6 && endPos.LenSq() < 1e-6 {
			first := sp.Segments[0]
			last := sp.Segments[len(sp.Segments)-1]
			segL := first.Length
			if segL <= 0 {
				segL = 9.0
			}
			dir := vec.FromAngle(first.Angle)
			startPos = first.Pos.Sub(dir.Scale(segL * 0.5))
			endPos = last.Pos.Add(dir.Scale(segL * 0.5))
		}
		deckZStart := sp.DeckZStart
		if deckZStart <= 0 {
			deckZStart = math.Max(t.RawHeightAt(startPos.X, startPos.Y), t.WaterLevel+1.8)
		}
		deckZEnd := sp.DeckZEnd
		if deckZEnd <= 0 {
			deckZEnd = math.Max(t.RawHeightAt(endPos.X, endPos.Y), t.WaterLevel+1.8)
		}
		crownZ := sp.CrownZ
		if crownZ <= 0 {
			crownZ = math.Max(math.Max(deckZStart, deckZEnd)+0.35, t.WaterLevel+2.2)
		}

		bs := &BridgeState{
			ID:         sp.ID,
			Style:      style,
			Narrow:     sp.Narrow,
			Width:      defaultW,
			StartPos:   startPos,
			EndPos:     endPos,
			DeckZStart: deckZStart,
			DeckZEnd:   deckZEnd,
			CrownZ:     crownZ,
			Segments:   make([]BridgeSegmentState, len(sp.Segments)),
		}
		nSeg := len(sp.Segments)
		for sIdx, seg := range sp.Segments {
			w := seg.Width
			if w <= 0 {
				w = defaultW
			}
			l := seg.Length
			if l <= 0 {
				l = 9.0
			}
			z0 := seg.DeckZ0
			z1 := seg.DeckZ1
			if z0 <= 0 && z1 <= 0 {
				t0 := float64(sIdx) / float64(nSeg)
				t1 := float64(sIdx+1) / float64(nSeg)
				arch := func(u float64) float64 {
					base := vec.Lerp(deckZStart, deckZEnd, u)
					bump := 4.0 * u * (1.0 - u) * math.Max(0, crownZ-0.5*(deckZStart+deckZEnd))
					return base + bump
				}
				z0 = arch(t0)
				z1 = arch(t1)
			} else if z1 <= 0 {
				z1 = z0
			} else if z0 <= 0 {
				z0 = z1
			}
			maxHP := seg.HP
			if maxHP <= 0 {
				maxHP = defaultHP
			}
			hp := maxHP
			if seg.Destroyed {
				hp = 0
			}
			st := BridgeSegmentState{
				BridgeIdx: bIdx,
				BridgeID:  sp.ID,
				SegIdx:    sIdx,
				SegID:     seg.ID,
				Style:     style,
				Narrow:    sp.Narrow,
				Pos:       seg.Pos,
				Angle:     seg.Angle,
				Cos:       math.Cos(seg.Angle),
				Sin:       math.Sin(seg.Angle),
				Length:    l,
				HalfL:     l * 0.5,
				Width:     w,
				HalfW:     w * 0.5,
				DeckZ0:    z0,
				DeckZ1:    z1,
				HP:        hp,
				MaxHP:     maxHP,
				Destroyed: seg.Destroyed,
				SurfID:    surfID,
			}
			bs.Segments[sIdx] = st
			t.indexBridgeSegment(bIdx, sIdx, &st)
		}
		t.Bridges = append(t.Bridges, bs)
	}
}

func (t *Terrain) indexBridgeSegment(bIdx, sIdx int, seg *BridgeSegmentState) {
	pad := BridgeSideBarrierWidth + 3.0
	rad := math.Hypot(seg.HalfL+2.0, seg.HalfW+pad)
	c0 := clampInt(int(math.Floor((seg.Pos.X-rad)/float64(mapfmt.SurfaceCellSize))), 0, t.SurfCols-1)
	c1 := clampInt(int(math.Ceil((seg.Pos.X+rad)/float64(mapfmt.SurfaceCellSize))), 0, t.SurfCols-1)
	r0 := clampInt(int(math.Floor((seg.Pos.Y-rad)/float64(mapfmt.SurfaceCellSize))), 0, t.SurfRows-1)
	r1 := clampInt(int(math.Ceil((seg.Pos.Y+rad)/float64(mapfmt.SurfaceCellSize))), 0, t.SurfRows-1)
	ref := bridgeCellRef{bridgeIdx: bIdx, segIdx: sIdx}
	for cy := r0; cy <= r1; cy++ {
		row := cy * t.SurfCols
		for cx := c0; cx <= c1; cx++ {
			t.bridgeCells[row+cx] = append(t.bridgeCells[row+cx], ref)
		}
	}
}

// segLocalCoords projects world (x, y) into the segment's local (along, across) frame.
func (seg *BridgeSegmentState) localCoords(x, y float64) (along, across float64) {
	dx := x - seg.Pos.X
	dy := y - seg.Pos.Y
	along = dx*seg.Cos + dy*seg.Sin
	across = -dx*seg.Sin + dy*seg.Cos
	return along, across
}

// deckZAtAlong linearly interpolates the segment's deck elevation along its local axis.
func (seg *BridgeSegmentState) deckZAtAlong(along float64) float64 {
	if seg.Length <= 1e-6 {
		return 0.5 * (seg.DeckZ0 + seg.DeckZ1)
	}
	u := vec.Clamp((along+seg.HalfL)/seg.Length, 0, 1)
	return seg.DeckZ0 + (seg.DeckZ1-seg.DeckZ0)*u
}

// BridgeDeckAt returns the highest active (non-destroyed) bridge deck elevation and surface ID at (x, y).
func (t *Terrain) BridgeDeckAt(x, y float64) (deckZ float64, surfID uint8, bridgeIdx, segIdx int, ok bool) {
	if t == nil || len(t.bridgeCells) == 0 {
		return 0, 0, -1, -1, false
	}
	cx := clampInt(int(math.Floor(x/float64(mapfmt.SurfaceCellSize))), 0, t.SurfCols-1)
	cy := clampInt(int(math.Floor(y/float64(mapfmt.SurfaceCellSize))), 0, t.SurfRows-1)
	refs := t.bridgeCells[cy*t.SurfCols+cx]
	if len(refs) == 0 {
		return 0, 0, -1, -1, false
	}
	bridgeIdx, segIdx = -1, -1
	for _, ref := range refs {
		seg := &t.Bridges[ref.bridgeIdx].Segments[ref.segIdx]
		if seg.Destroyed {
			continue
		}
		along, across := seg.localCoords(x, y)
		// Slight longitudinal overlap (+0.35u) eliminates seam cracks between adjacent segments.
		if math.Abs(along) <= seg.HalfL+0.35 && math.Abs(across) <= seg.HalfW {
			z := seg.deckZAtAlong(along)
			if !ok || z > deckZ {
				deckZ = z
				surfID = seg.SurfID
				bridgeIdx = ref.bridgeIdx
				segIdx = ref.segIdx
				ok = true
			}
		}
	}
	return deckZ, surfID, bridgeIdx, segIdx, ok
}

// BridgeNavInfoAt classifies a 2u cell center (x, y) for NavGrid construction:
//   - onActiveDeck: inside an intact drivable bridge deck (overrides water & cliff blocks)
//   - narrow: true when the active bridge is a legacy narrow S/M-only bridge
//   - inSideBarrier: inside the lateral no-underpass/parapet strip flanking any bridge span
//   - inCollapsedGap: inside a destroyed bridge span's footprint (forces impassable if dry ravine)
func (t *Terrain) BridgeNavInfoAt(x, y float64) (onActiveDeck, narrow, inSideBarrier, inCollapsedGap bool) {
	if t == nil || len(t.bridgeCells) == 0 {
		return false, false, false, false
	}
	cx := clampInt(int(math.Floor(x/float64(mapfmt.SurfaceCellSize))), 0, t.SurfCols-1)
	cy := clampInt(int(math.Floor(y/float64(mapfmt.SurfaceCellSize))), 0, t.SurfRows-1)
	refs := t.bridgeCells[cy*t.SurfCols+cx]
	if len(refs) == 0 {
		return false, false, false, false
	}
	for _, ref := range refs {
		seg := &t.Bridges[ref.bridgeIdx].Segments[ref.segIdx]
		along, across := seg.localCoords(x, y)
		absA := math.Abs(along)
		absC := math.Abs(across)
		if absA <= seg.HalfL+0.35 {
			if absC <= seg.HalfW {
				if !seg.Destroyed {
					onActiveDeck = true
					if seg.Narrow {
						narrow = true
					}
				} else {
					inCollapsedGap = true
				}
			} else if absC <= seg.HalfW+BridgeSideBarrierWidth {
				inSideBarrier = true
			}
		}
	}
	if onActiveDeck {
		inSideBarrier = false
		inCollapsedGap = false
	}
	return onActiveDeck, narrow, inSideBarrier, inCollapsedGap
}

// BridgeSegmentWorldBounds returns the padded world-space bounding box of one bridge segment.
func (t *Terrain) BridgeSegmentWorldBounds(bridgeIdx, segIdx int) (minX, minY, maxX, maxY float64, ok bool) {
	if t == nil || bridgeIdx < 0 || bridgeIdx >= len(t.Bridges) {
		return 0, 0, 0, 0, false
	}
	bs := t.Bridges[bridgeIdx]
	if segIdx < 0 || segIdx >= len(bs.Segments) {
		return 0, 0, 0, 0, false
	}
	seg := &bs.Segments[segIdx]
	r := math.Hypot(seg.HalfL+2.0, seg.HalfW+BridgeSideBarrierWidth+2.0)
	return seg.Pos.X - r, seg.Pos.Y - r, seg.Pos.X + r, seg.Pos.Y + r, true
}

// SetBridgeSegmentDestroyed updates a bridge segment's destroyed state, bumps BridgeVersion &
// SurfaceVersion (triggering minimap & 3D bridge mesh refreshes), and returns its world bounds.
func (t *Terrain) SetBridgeSegmentDestroyed(bridgeIdx, segIdx int, destroyed bool) (minX, minY, maxX, maxY float64, changed bool) {
	if t == nil || bridgeIdx < 0 || bridgeIdx >= len(t.Bridges) {
		return 0, 0, 0, 0, false
	}
	bs := t.Bridges[bridgeIdx]
	if segIdx < 0 || segIdx >= len(bs.Segments) {
		return 0, 0, 0, 0, false
	}
	seg := &bs.Segments[segIdx]
	if seg.Destroyed == destroyed {
		return 0, 0, 0, 0, false
	}
	seg.Destroyed = destroyed
	if destroyed {
		seg.HP = 0
	} else if seg.HP <= 0 {
		seg.HP = seg.MaxHP
	}
	t.BridgeVersion++
	t.SurfaceVersion++
	minX, minY, maxX, maxY, _ = t.BridgeSegmentWorldBounds(bridgeIdx, segIdx)
	return minX, minY, maxX, maxY, true
}
