package client

import (
	"math"
	"testing"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/vec"
)

func TestRectsOverlapAndChooseTeamBoxHits(t *testing.T) {
	unitBox := ui.R(100, 100, 30, 30)
	if !rectsOverlap(90, 90, 105, 105, unitBox) {
		t.Fatalf("expected corner overlap to be true")
	}
	if !rectsOverlap(110, 110, 115, 115, unitBox) {
		t.Fatalf("expected inner box overlap to be true")
	}
	if rectsOverlap(50, 50, 99, 99, unitBox) {
		t.Fatalf("expected disjoint top-left box to be false")
	}
	if rectsOverlap(131, 100, 150, 130, unitBox) {
		t.Fatalf("expected disjoint right box to be false")
	}

	// Mixed Blue + Red -> prefer player's friendly team (Blue)
	mixed := chooseTeamBoxHits([]uint32{2, 5}, []uint32{2, 5, 8, 9})
	if len(mixed) != 2 || mixed[0] != 2 || mixed[1] != 5 {
		t.Fatalf("expected friendly preference [2 5], got %v", mixed)
	}
	// Red-only box -> fall back to opposite team
	redOnly := chooseTeamBoxHits(nil, []uint32{8, 9})
	if len(redOnly) != 2 || redOnly[0] != 8 || redOnly[1] != 9 {
		t.Fatalf("expected opposite-team fallback [8 9], got %v", redOnly)
	}
	// Empty box
	if got := chooseTeamBoxHits(nil, nil); len(got) != 0 {
		t.Fatalf("expected empty result, got %v", got)
	}
}

func TestClipPolylineStartToRect(t *testing.T) {
	// Unit bracket centered at (100, 100) with size 20x20 (halfW=10, halfH=10), pad=2 -> outer border at x=112
	box := ui.R(90, 90, 20, 20)
	pts := []rl.Vector2{
		rl.NewVector2(100, 100),
		rl.NewVector2(200, 100),
		rl.NewVector2(260, 140),
	}
	clipped := clipPolylineStartToRect(pts, box, 2.0)
	if len(clipped) != 3 {
		t.Fatalf("expected 3 points after border clip, got %d (%v)", len(clipped), clipped)
	}
	if math.Abs(float64(clipped[0].X-112.0)) > 0.25 || math.Abs(float64(clipped[0].Y-100.0)) > 0.25 {
		t.Fatalf("expected clipped start at (112, 100), got (%.2f, %.2f)", clipped[0].X, clipped[0].Y)
	}
	if clipped[2].X != 260 || clipped[2].Y != 140 {
		t.Fatalf("expected tail waypoint preserved, got %v", clipped[2])
	}

	// Polyline completely inside the unit's bracket should clip away cleanly
	tiny := []rl.Vector2{rl.NewVector2(100, 100), rl.NewVector2(105, 104)}
	if out := clipPolylineStartToRect(tiny, box, 2.0); len(out) != 0 {
		t.Fatalf("expected interior-only stub to clip to empty, got %v", out)
	}
}

func TestSelectionPruneAndGroupCentroid(t *testing.T) {
	s := newSelectionState()
	s.selected[10] = true
	s.selected[3] = true
	s.selected[7] = true
	s.groups[1] = []uint32{3, 7, 10}

	snaps := []sim.UnitSnapshot{
		{ID: 3, Kind: sim.EntityVehicle, Team: 0, Pos: vec.V2(10, 20)},
		{ID: 7, Kind: sim.EntityWreck, Team: -1, Pos: vec.V2(50, 50)}, // died -> becomes wreck
		{ID: 10, Kind: sim.EntityVehicle, Team: 0, Pos: vec.V2(30, 40)},
	}
	s.prune(snaps)

	ids := s.selectedIDs()
	if len(ids) != 2 || ids[0] != 3 || ids[1] != 10 {
		t.Fatalf("expected pruned sorted IDs [3 10], got %v", ids)
	}
	if len(s.groups[1]) != 2 || s.groups[1][0] != 3 || s.groups[1][1] != 10 {
		t.Fatalf("expected control group pruned to [3 10], got %v", s.groups[1])
	}
	c, ok := groupCentroid(snaps, s.groups[1])
	if !ok || math.Abs(c.X-20) > 1e-6 || math.Abs(c.Y-30) > 1e-6 {
		t.Fatalf("expected centroid (20, 30), got %v (ok=%v)", c, ok)
	}
}

func TestResolveLeftButtonActionsTrackpadTapAndDrag(t *testing.T) {
	// 1. Same-frame macOS Tap-to-Click swallowed by GLFW (raylib reports all false, Cocoa saw Down+Up)
	evTap := trackpadTapEvents{leftDownCount: 1, leftUpCount: 1, leftDownX: 120, leftDownY: 80}
	sel, down, rel := resolveLeftButtonActions(false, false, false, false, evTap, false, false)
	if !sel || down || !rel {
		t.Fatalf("same-frame tap: want selectClick=true leftDown=false leftReleased=true, got %v %v %v", sel, down, rel)
	}

	// 2. Frame-0 fast click+drag (Cocoa saw Down+Drag, button still held)
	evDrag := trackpadTapEvents{leftDownCount: 1, leftDragCount: 2}
	sel, down, rel = resolveLeftButtonActions(true, true, false, false, evDrag, false, false)
	if !sel || !down || rel {
		t.Fatalf("frame-0 drag: want selectClick=true leftDown=true leftReleased=false, got %v %v %v", sel, down, rel)
	}

	// 3. Option+click (trackpad pan) must NOT trigger selectClick
	evAlt := trackpadTapEvents{leftDownCount: 1, leftDownAlt: true}
	sel, down, _ = resolveLeftButtonActions(false, false, false, false, evAlt, true, false)
	if sel || down {
		t.Fatalf("option-click must not trigger selection, got sel=%v down=%v", sel, down)
	}
}
