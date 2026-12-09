package client

import (
	"math"
	"testing"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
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

	// Pruning the last selected unit must disarm Attack-Move, Attack-Ground, and Patrol modes.
	s.attackMoveArmed = true
	s.attackGroundArmed = true
	s.patrolArmed = true
	s.prune(nil)
	if s.attackMoveArmed || s.attackGroundArmed || s.patrolArmed {
		t.Fatalf("expected empty prune to clear armed order modes, got move=%v ground=%v patrol=%v", s.attackMoveArmed, s.attackGroundArmed, s.patrolArmed)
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

func TestSingleSelectedUnitAndEffectiveRangeAlongDir(t *testing.T) {
	snaps := []sim.UnitSnapshot{
		{ID: 1, Kind: sim.EntityVehicle, TypeKey: "medium_tank", Team: 0},
		{ID: 2, Kind: sim.EntityVehicle, TypeKey: "artillery", Team: 0},
		{ID: 3, Kind: sim.EntityWreck, TypeKey: "medium_tank", Team: -1},
	}

	s := newSelectionState()
	// 0 selected -> nil
	if got := s.singleSelectedUnit(snaps); got != nil {
		t.Fatalf("expected nil with 0 selected, got %v", got)
	}
	// 1 living unit selected -> returns that unit
	s.selected[2] = true
	if got := s.singleSelectedUnit(snaps); got == nil || got.ID != 2 {
		t.Fatalf("expected unit ID 2 with 1 selected, got %v", got)
	}
	// 2 units selected -> nil (avoid overlapping range circles)
	s.selected[1] = true
	if got := s.singleSelectedUnit(snaps); got != nil {
		t.Fatalf("expected nil with 2 selected, got %v", got)
	}
	// 1 wreck selected -> nil
	s.clear()
	s.selected[3] = true
	if got := s.singleSelectedUnit(snaps); got != nil {
		t.Fatalf("expected nil for non-living wreck, got %v", got)
	}

	// Build a 256x256 terrain with a +14u western plateau (x <= 100) overlooking a z=0 eastern valley (x > 100)
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("data.LoadEmbedded: %v", err)
	}
	const w, h = 256, 256
	heights := make([]float32, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x <= 100 {
				heights[y*w+x] = 14.0
			}
		}
	}
	ter := &terrain.Terrain{Width: w, Height: h, Heights: heights}

	wDef := gd.Weapons.Weapons["medium_cannon"]
	origin := vec.V2(90, 128)
	// Looking west (still on +14u plateau): exact base range
	rWest := effectiveRangeAlongDir(origin, 14.0, vec.V2(-1, 0), wDef, gd.Weapons, ter)
	if math.Abs(rWest-wDef.Range) > 0.1 {
		t.Fatalf("flat plateau range: want %.2f, got %.2f", wDef.Range, rWest)
	}
	// Looking east (into z=0 valley, dh=+14u -> +21% bonus): extends to ~91.96u
	wantEast := wDef.Range * (1.0 + 14.0*gd.Weapons.HighGroundRangeBonusPerUnit)
	rEast := effectiveRangeAlongDir(origin, 14.0, vec.V2(1, 0), wDef, gd.Weapons, ter)
	if math.Abs(rEast-wantEast) > 0.5 {
		t.Fatalf("high-ground valley range: want %.2f, got %.2f", wantEast, rEast)
	}
}
