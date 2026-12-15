package sim

import (
	"fmt"
	"math"

	"github.com/whisk/project-aa/sim/phys"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// BridgeSegmentSnapshot is the read-only live state of one bridge segment exposed to client render & UI.
type BridgeSegmentSnapshot struct {
	BridgeIdx int
	BridgeID  int
	SegIdx    int
	SegID     int
	Style     string
	Pos       vec.Vec2
	Angle     float64
	Length    float64
	Width     float64
	DeckZ0    float64
	DeckZ1    float64
	HP        float64
	MaxHP     float64
	Destroyed bool
}

// BridgeSnapshot is the read-only live state of one segmented bridge exposed via View.
type BridgeSnapshot struct {
	ID         int
	Style      string
	Narrow     bool
	Width      float64
	StartPos   vec.Vec2
	EndPos     vec.Vec2
	DeckZStart float64
	DeckZEnd   float64
	CrownZ     float64
	Segments   []BridgeSegmentSnapshot
}

// initBridges spawns static side-parapet / no-underpass guardrail physics strips along both flanks
// of every bridge span so units cannot drive sideways off an intact bridge or pass underneath it.
func (w *World) initBridges() {
	if w.ter == nil || len(w.ter.Bridges) == 0 || w.phys == nil {
		return
	}
	const railHalfW = 0.65
	for _, bs := range w.ter.Bridges {
		for sIdx := range bs.Segments {
			seg := &bs.Segments[sIdx]
			perp := vec.V2(-seg.Sin, seg.Cos)
			deckZ := 0.5 * (seg.DeckZ0 + seg.DeckZ1)
			railH := math.Max(1.6, deckZ-w.ter.RawHeightAt(seg.Pos.X, seg.Pos.Y)+1.4)
			for _, side := range [2]float64{-1, 1} {
				railPos := seg.Pos.Add(perp.Scale(side * (seg.HalfW + railHalfW)))
				w.phys.AddBody(phys.BodySpec{
					Static:      true,
					Shape:       phys.ShapeBox,
					HalfExtents: vec.V2(seg.HalfL+0.15, railHalfW),
					Pos:         railPos,
					Angle:       seg.Angle,
					BodyHeight:  railH,
					Friction:    0.45,
					Restitution: 0.06,
				})
			}
		}
	}
}

// Bridges returns read-only live snapshots of all bridges on the map.
func (w *World) Bridges() []BridgeSnapshot {
	return buildBridgeSnapshots(w.ter)
}

func buildBridgeSnapshots(ter *terrain.Terrain) []BridgeSnapshot {
	if ter == nil || len(ter.Bridges) == 0 {
		return nil
	}
	out := make([]BridgeSnapshot, len(ter.Bridges))
	for i, bs := range ter.Bridges {
		segs := make([]BridgeSegmentSnapshot, len(bs.Segments))
		for j := range bs.Segments {
			s := &bs.Segments[j]
			segs[j] = BridgeSegmentSnapshot{
				BridgeIdx: s.BridgeIdx,
				BridgeID:  s.BridgeID,
				SegIdx:    s.SegIdx,
				SegID:     s.SegID,
				Style:     s.Style,
				Pos:       s.Pos,
				Angle:     s.Angle,
				Length:    s.Length,
				Width:     s.Width,
				DeckZ0:    s.DeckZ0,
				DeckZ1:    s.DeckZ1,
				HP:        s.HP,
				MaxHP:     s.MaxHP,
				Destroyed: s.Destroyed,
			}
		}
		out[i] = BridgeSnapshot{
			ID:         bs.ID,
			Style:      bs.Style,
			Narrow:     bs.Narrow,
			Width:      bs.Width,
			StartPos:   bs.StartPos,
			EndPos:     bs.EndPos,
			DeckZStart: bs.DeckZStart,
			DeckZEnd:   bs.DeckZEnd,
			CrownZ:     bs.CrownZ,
			Segments:   segs,
		}
	}
	return out
}

// DamageBridgeAt applies blast/fire damage to any intact bridge segments within radius of pos.
// When a segment's HP reaches 0 it collapses, exposing the water/ravine below, spawning breakup
// debris & water splash FX, and rebuilding local NavGrid/HPA* clusters so units immediately repath.
func (w *World) DamageBridgeAt(pos vec.Vec2, radius, maxDamage float64) {
	if w.ter == nil || len(w.ter.Bridges) == 0 || maxDamage <= 0 {
		return
	}
	effRad := math.Max(1.5, radius)
	for bIdx, bs := range w.ter.Bridges {
		for sIdx := range bs.Segments {
			seg := &bs.Segments[sIdx]
			if seg.Destroyed || seg.HP <= 0 {
				continue
			}
			// Distance from pos to the segment's oriented deck rectangle.
			dx := pos.X - seg.Pos.X
			dy := pos.Y - seg.Pos.Y
			along := dx*seg.Cos + dy*seg.Sin
			across := -dx*seg.Sin + dy*seg.Cos
			clA := math.Max(0, math.Abs(along)-seg.HalfL)
			clC := math.Max(0, math.Abs(across)-seg.HalfW)
			dist := math.Hypot(clA, clC)
			if dist > effRad {
				continue
			}
			falloff := 1.0
			if dist > 0.25 {
				falloff = vec.Clamp(1.0-dist/effRad, 0.18, 1.0)
			}
			seg.HP -= maxDamage * falloff
			if seg.HP <= 0 {
				w.collapseBridgeSegment(bIdx, sIdx, pos)
			}
		}
	}
}

func (w *World) collapseBridgeSegment(bIdx, sIdx int, blastPos vec.Vec2) {
	minX, minY, maxX, maxY, changed := w.ter.SetBridgeSegmentDestroyed(bIdx, sIdx, true)
	if !changed {
		return
	}
	seg := &w.ter.Bridges[bIdx].Segments[sIdx]
	w.emitAlert(SeverityWarn, "bridge_destroyed", -1, 0, seg.Pos,
		fmt.Sprintf("Bridge #%d collapsed", seg.BridgeID))
	deckZ := 0.5 * (seg.DeckZ0 + seg.DeckZ1)
	rawZ := w.ter.RawHeightAt(seg.Pos.X, seg.Pos.Y)
	inWater := rawZ < w.ter.WaterLevel-0.05

	// Dramatic collapse blast & water plume visual event.
	w.blasts = append(w.blasts, BlastEvent{
		Tick:    w.tick,
		Pos:     seg.Pos,
		Z:       math.Max(deckZ, w.ter.WaterLevel+0.2),
		Radius:  math.Max(6.5, seg.Width*0.55),
		InWater: inWater,
	})

	// Scatter concrete/steel debris chunks & gravel into the river/ravine below.
	dir := vec.V2(seg.Cos, seg.Sin)
	perp := vec.V2(-seg.Sin, seg.Cos)
	for i := 0; i < 4; i++ {
		offA := (w.randUnit()*2.0 - 1.0) * seg.HalfL * 0.75
		offC := (w.randUnit()*2.0 - 1.0) * seg.HalfW * 0.70
		cPos := seg.Pos.Add(dir.Scale(offA)).Add(perp.Scale(offC))
		push := cPos.Sub(blastPos)
		if push.LenSq() < 1e-4 {
			push = w.randDir()
		} else {
			push = push.Norm()
		}
		vel := push.Scale(3.5 + w.randUnit()*4.5)
		w.spawnRockPiece(PartRockShard, 3, cPos, deckZ+0.3, 0.75+w.randUnit()*0.45, 0.65, vel, w.randSigned()*6.0, 2.5+w.randUnit()*3.0, 12.0, 40.0)
	}

	// Refresh NavGrid & HPA* locally so units immediately route around the collapsed span.
	w.tickNavUpdates++
	pad := 4.0
	if w.nav != nil {
		w.nav.RefreshBridgeRegion(minX-pad, minY-pad, maxX+pad, maxY+pad)
	}
	if w.pathfinder != nil {
		w.pathfinder.InvalidateRect(minX-pad, minY-pad, maxX+pad, maxY+pad)
	}

	// Cancel cached paths for any moving unit whose remaining waypoints pass near the collapsed span.
	for _, id := range w.order {
		u := w.units[id]
		if u == nil || u.Static || len(u.waypoints) == 0 {
			continue
		}
		for _, wp := range u.waypoints {
			if wp.X >= minX-8 && wp.X <= maxX+8 && wp.Y >= minY-8 && wp.Y <= maxY+8 {
				u.waypoints = nil
				u.repathForced = true
				u.pathPending = false
				if w.pathfinder != nil {
					w.pathfinder.Cancel(u.ID)
				}
				break
			}
		}
	}
}
