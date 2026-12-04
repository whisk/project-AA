package sim_test

import (
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/phys/box2d"
)

// TestPathfindingGauntlet runs the expanded 6-turn, 12-vehicle expedition proving ground
// (plus opposing canyon convoy) deterministically and asserts:
//   - Main expedition has >= 10 vehicles and >= 5 turns (7 waypoints)
//   - 100% of vehicles survive (no drowning, cliff plunges, or boulder crushes)
//   - Every vehicle visits all interim waypoints in exact sequence and reaches the final goal
//   - Group arrives with >= 98% total health remaining
//   - Class-aware water split at the South River (Heavies wade the ford; Lights take the dry bridge)
//   - Bit-exact determinism across repeated runs with the same seed
func TestPathfindingGauntlet(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("load data: %v", err)
	}

	w, _, groups, err := sim.BuildPathGauntlet(101, gd, box2d.New)
	if err != nil {
		t.Fatalf("BuildPathGauntlet: %v", err)
	}
	defer w.Destroy()

	if len(groups) == 0 {
		t.Fatalf("expected at least one gauntlet group")
	}
	mainGroup := groups[0]
	if len(mainGroup.UnitIDs) < 10 {
		t.Fatalf("main expedition has %d vehicles, require >= 10", len(mainGroup.UnitIDs))
	}
	if len(mainGroup.Waypoints)-1 < 5 {
		t.Fatalf("main expedition has %d turns, require >= 5", len(mainGroup.Waypoints)-1)
	}

	type unitProgress struct {
		groupName    string
		typeKey      string
		nextWP       int
		totalWPs     int
		southCrossY  float64
		hasSouthCros bool
	}
	prog := make(map[uint32]*unitProgress)
	groupByUnit := make(map[uint32]sim.PathGauntletGroup)

	for _, g := range groups {
		for _, id := range g.UnitIDs {
			prog[id] = &unitProgress{
				groupName: g.Name,
				totalWPs:  len(g.Waypoints),
			}
			groupByUnit[id] = g
		}
	}

	// 12-vehicle expedition travels ~820u total; weighty 4.0 u/s heavy tanks (accel=3.1, turnRate=2.0) take ~320-450 sim sec
	const maxTicks = 15500
	for tick := 0; tick < maxTicks; tick++ {
		w.Step()
		snaps := w.Units()
		snapByID := make(map[uint32]sim.UnitSnapshot, len(snaps))
		for i := range snaps {
			snapByID[snaps[i].ID] = snaps[i]
		}

		allDone := true
		for id, p := range prog {
			u, ok := snapByID[id]
			if !ok || !u.Kind.IsVehicle() {
				if p.nextWP >= 0 {
					if ok {
						t.Errorf("tick %d: unit %d (%s %s) died/drowned at (%.1f,%.1f, z=%.2f, water=%.2f, kind=%v, hp=%.1f)!",
							tick, id, p.groupName, p.typeKey, u.Pos.X, u.Pos.Y, u.Z, w.Terrain().WaterLevel, u.Kind, u.HP)
					} else {
						t.Errorf("tick %d: unit %d (%s %s) vanished during gauntlet!", tick, id, p.groupName, p.typeKey)
					}
					p.nextWP = -1
				}
				continue
			}
			if p.typeKey == "" {
				p.typeKey = u.TypeKey
			}
			g := groupByUnit[id]

			// Record South River crossing latitude on Leg 2 (x in [168..180], y >= 166)
			if g.Name == mainGroup.Name && !p.hasSouthCros && u.Pos.Y >= 166 && u.Pos.X >= 168 && u.Pos.X <= 180 {
				p.southCrossY = u.Pos.Y
				p.hasSouthCros = true
			}

			// Advance sequential waypoint tracker when unit enters arrival radius of its next waypoint
			if p.nextWP < p.totalWPs {
				wp := g.Waypoints[p.nextWP]
				if u.Pos.Dist(wp) <= g.AllowRadius {
					p.nextWP++
				}
			}
			if p.nextWP < p.totalWPs || u.Order.Kind != sim.OrderNone {
				allDone = false
			}
		}
		if allDone {
			t.Logf("All %d gauntlet vehicles completed all waypoints in %d ticks (%.1f sim sec)",
				len(prog), tick+1, float64(tick+1)/30.0)
			break
		}
	}

	// Verify 100% survival, sequential waypoint visits, final arrival, and >= 98% group health
	snaps := w.Units()
	snapByID := make(map[uint32]sim.UnitSnapshot, len(snaps))
	for i := range snaps {
		snapByID[snaps[i].ID] = snaps[i]
	}

	for _, g := range groups {
		var hpSum, maxHPSum float64
		for _, id := range g.UnitIDs {
			p := prog[id]
			u, ok := snapByID[id]
			if !ok || !u.Kind.IsVehicle() {
				t.Errorf("[%s] unit %d (%s) did not survive", g.Name, id, p.typeKey)
				continue
			}
			hpSum += u.HP
			maxHPSum += u.MaxHP

			if p.nextWP < p.totalWPs {
				ng := w.NavGrid()
				cx, cy := ng.WorldToCell(u.Pos)
				ci := 0
				if u.TypeKey == "medium_tank" {
					ci = 1
				} else if u.TypeKey == "heavy_tank" {
					ci = 2
				}
				t.Errorf("[%s] unit %d (%s) only reached %d/%d waypoints (pos=%.1f,%.1f, z=%.1f, slope=%.2f, clr=%.2f, pass=%v, order=%d, remainingQ=%d, wps=%v, prev=%.1f,%.1f, ang=%.2f)",
					g.Name, id, p.typeKey, p.nextWP, p.totalWPs, u.Pos.X, u.Pos.Y, u.Z,
					w.Terrain().SlopeAt(u.Pos.X, u.Pos.Y), ng.Clearance[ci][cy*ng.Cols+cx], ng.Passable(ci, cx, cy),
					u.Order.Kind, len(u.OrderQueue), u.Waypoints, u.PrevPos.X, u.PrevPos.Y, u.Angle)
			}
			finalWP := g.Waypoints[len(g.Waypoints)-1]
			if d := u.Pos.Dist(finalWP); d > g.AllowRadius+4.0 {
				t.Errorf("[%s] unit %d (%s) final pos (%.1f,%.1f) too far from goal (%.1f,%.1f): dist=%.1f",
					g.Name, id, p.typeKey, u.Pos.X, u.Pos.Y, finalWP.X, finalWP.Y, d)
			}
			if g.Name == mainGroup.Name {
				if !p.hasSouthCros {
					t.Errorf("[%s] unit %d (%s) never crossed South River meridian x=174", g.Name, id, p.typeKey)
				} else if p.typeKey == "light_tank" && p.southCrossY > 189.0 {
					t.Errorf("[%s] light_tank %d entered Heavy-only ford (y=%.1f) instead of dry bridge (y<=189)", g.Name, id, p.southCrossY)
				} else if p.typeKey == "heavy_tank" && p.southCrossY < 188.0 {
					t.Errorf("[%s] heavy_tank %d detoured over bridge (y=%.1f) instead of wading ford (y>=188)", g.Name, id, p.southCrossY)
				}
			}
		}
		healthPct := 0.0
		if maxHPSum > 0 {
			healthPct = (hpSum / maxHPSum) * 100.0
		}
		t.Logf("[%s] %d vehicles arrived with %.2f%% total health (%.1f / %.1f HP)",
			g.Name, len(g.UnitIDs), healthPct, hpSum, maxHPSum)
		if healthPct < 98.0 {
			t.Errorf("[%s] arrived with %.2f%% health, below 98.0%% threshold", g.Name, healthPct)
		}
	}

	// Verify bit-exact determinism on a fresh run with the same seed (spot-check 1500 ticks for fast CI)
	w2, _, _, err := sim.BuildPathGauntlet(101, gd, box2d.New)
	if err != nil {
		t.Fatalf("second BuildPathGauntlet: %v", err)
	}
	defer w2.Destroy()
	targetTicks := w.Tick()
	for i := int64(0); i < targetTicks; i++ {
		w2.Step()
	}
	s1 := w.Units()
	s2 := w2.Units()
	if len(s1) != len(s2) {
		t.Fatalf("determinism mismatch: unit counts %d vs %d", len(s1), len(s2))
	}
	for i := range s1 {
		if s1[i].ID != s2[i].ID || s1[i].Pos.Dist(s2[i].Pos) > 1e-6 || s1[i].HP != s2[i].HP {
			t.Fatalf("determinism mismatch on unit %d: pos %v vs %v, hp %.2f vs %.2f",
				s1[i].ID, s1[i].Pos, s2[i].Pos, s1[i].HP, s2[i].HP)
		}
	}
}

// TestPathfindingWildGauntlet runs the 2x-larger (512x512), erratic organic proving ground
// (BuildPathWildGauntlet / -scene path_wild) with 14 mixed expedition vehicles across 9 waypoints
// (8 erratic turns) plus 2 opposing convoys (22 active vehicles total), asserting 100% survival,
// 100% sequential interim waypoint arrival, >= 98% total group health, and determinism.
func TestPathfindingWildGauntlet(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("load data: %v", err)
	}

	w, _, groups, err := sim.BuildPathWildGauntlet(202, gd, box2d.New)
	if err != nil {
		t.Fatalf("BuildPathWildGauntlet: %v", err)
	}
	defer w.Destroy()

	if w.Terrain().Width < 512 || w.Terrain().Height < 512 {
		t.Fatalf("expected >=512x512 wild map, got %dx%d", w.Terrain().Width, w.Terrain().Height)
	}
	mainGroup := groups[0]
	if len(mainGroup.UnitIDs) < 12 {
		t.Fatalf("wild expedition has %d vehicles, require >= 12", len(mainGroup.UnitIDs))
	}
	if len(mainGroup.Waypoints)-1 < 7 {
		t.Fatalf("wild expedition has %d turns, require >= 7", len(mainGroup.Waypoints)-1)
	}

	// Pre-flight nav connectivity check: every consecutive expedition waypoint must share a connected
	// component for all 3 tank size classes (S, M, L) so no ramp or ford is disconnected.
	nav := w.NavGrid()
	for ci := 0; ci < 3; ci++ {
		for k := 0; k < len(mainGroup.Waypoints)-1; k++ {
			a, b := mainGroup.Waypoints[k], mainGroup.Waypoints[k+1]
			ax, ay, okA := nav.NearestPassable(ci, a, 8)
			bx, by, okB := nav.NearestPassable(ci, b, 8)
			if !okA || !okB || !nav.SameComponent(ci, ax, ay, bx, by) {
				t.Fatalf("nav disconnect for class %d between WP%d %v and WP%d %v (okA=%v okB=%v)",
					ci, k+1, a, k+2, b, okA, okB)
			}
		}
	}

	type unitProgress struct {
		groupName string
		typeKey   string
		nextWP    int
		totalWPs  int
	}
	prog := make(map[uint32]*unitProgress)
	groupByUnit := make(map[uint32]sim.PathGauntletGroup)

	for _, g := range groups {
		for _, id := range g.UnitIDs {
			prog[id] = &unitProgress{
				groupName: g.Name,
				totalWPs:  len(g.Waypoints),
			}
			groupByUnit[id] = g
		}
	}

	// ~1500u zigzag trek across mud, rubble, and climbs; weighty 4.0 u/s heavy tanks take ~450-800 sim sec
	const maxTicks = 28000
	for tick := 0; tick < maxTicks; tick++ {
		w.Step()
		snaps := w.Units()
		snapByID := make(map[uint32]sim.UnitSnapshot, len(snaps))
		for i := range snaps {
			snapByID[snaps[i].ID] = snaps[i]
		}

		allDone := true
		for id, p := range prog {
			u, ok := snapByID[id]
			if !ok || !u.Kind.IsVehicle() {
				if p.nextWP >= 0 {
					if ok {
						t.Errorf("tick %d: unit %d (%s %s) died/drowned at (%.1f,%.1f, z=%.2f, water=%.2f, kind=%v, hp=%.1f)!",
							tick, id, p.groupName, p.typeKey, u.Pos.X, u.Pos.Y, u.Z, w.Terrain().WaterLevel, u.Kind, u.HP)
					} else {
						t.Errorf("tick %d: unit %d (%s %s) vanished during wild gauntlet!", tick, id, p.groupName, p.typeKey)
					}
					p.nextWP = -1
				}
				continue
			}
			if p.typeKey == "" {
				p.typeKey = u.TypeKey
			}
			g := groupByUnit[id]

			if p.nextWP < p.totalWPs {
				wp := g.Waypoints[p.nextWP]
				if u.Pos.Dist(wp) <= g.AllowRadius {
					p.nextWP++
				}
			}
			if p.nextWP < p.totalWPs || u.Order.Kind != sim.OrderNone {
				allDone = false
			}
		}
		if allDone {
			t.Logf("All %d wild gauntlet vehicles completed all waypoints in %d ticks (%.1f sim sec)",
				len(prog), tick+1, float64(tick+1)/30.0)
			break
		}
	}

	snaps := w.Units()
	snapByID := make(map[uint32]sim.UnitSnapshot, len(snaps))
	for i := range snaps {
		snapByID[snaps[i].ID] = snaps[i]
	}

	for _, g := range groups {
		var hpSum, maxHPSum float64
		for _, id := range g.UnitIDs {
			p := prog[id]
			u, ok := snapByID[id]
			if !ok || !u.Kind.IsVehicle() {
				t.Errorf("[%s] unit %d (%s) did not survive", g.Name, id, p.typeKey)
				continue
			}
			hpSum += u.HP
			maxHPSum += u.MaxHP

			if p.nextWP < p.totalWPs {
				ng := w.NavGrid()
				cx, cy := ng.WorldToCell(u.Pos)
				ci := 0
				if u.TypeKey == "medium_tank" {
					ci = 1
				} else if u.TypeKey == "heavy_tank" {
					ci = 2
				}
				t.Errorf("[%s] unit %d (%s) only reached %d/%d waypoints (pos=%.1f,%.1f, z=%.1f, slope=%.2f, clr=%.2f, pass=%v, order=%d, remainingQ=%d, wps=%v, prev=%.1f,%.1f, ang=%.2f)",
					g.Name, id, p.typeKey, p.nextWP, p.totalWPs, u.Pos.X, u.Pos.Y, u.Z,
					w.Terrain().SlopeAt(u.Pos.X, u.Pos.Y), ng.Clearance[ci][cy*ng.Cols+cx], ng.Passable(ci, cx, cy),
					u.Order.Kind, len(u.OrderQueue), u.Waypoints, u.PrevPos.X, u.PrevPos.Y, u.Angle)
			}
			finalWP := g.Waypoints[len(g.Waypoints)-1]
			if d := u.Pos.Dist(finalWP); d > g.AllowRadius+5.0 {
				t.Errorf("[%s] unit %d (%s) final pos (%.1f,%.1f) too far from goal (%.1f,%.1f): dist=%.1f",
					g.Name, id, p.typeKey, u.Pos.X, u.Pos.Y, finalWP.X, finalWP.Y, d)
			}
		}
		healthPct := 0.0
		if maxHPSum > 0 {
			healthPct = (hpSum / maxHPSum) * 100.0
		}
		t.Logf("[%s] %d vehicles arrived with %.2f%% total health (%.1f / %.1f HP)",
			g.Name, len(g.UnitIDs), healthPct, hpSum, maxHPSum)
		if healthPct < 98.0 {
			t.Errorf("[%s] arrived with %.2f%% health, below 98.0%% threshold", g.Name, healthPct)
		}
	}

	// Verify bit-exact determinism over the first 2400 ticks (80 sim sec, covers river split + mesa climb)
	wA, _, _, err := sim.BuildPathWildGauntlet(202, gd, box2d.New)
	if err != nil {
		t.Fatalf("determinism run A: %v", err)
	}
	defer wA.Destroy()
	wB, _, _, err := sim.BuildPathWildGauntlet(202, gd, box2d.New)
	if err != nil {
		t.Fatalf("determinism run B: %v", err)
	}
	defer wB.Destroy()
	for i := 0; i < 2400; i++ {
		wA.Step()
		wB.Step()
	}
	sA, sB := wA.Units(), wB.Units()
	if len(sA) != len(sB) {
		t.Fatalf("wild determinism mismatch: unit counts %d vs %d", len(sA), len(sB))
	}
	for i := range sA {
		if sA[i].ID != sB[i].ID || sA[i].Pos.Dist(sB[i].Pos) > 1e-6 || sA[i].HP != sB[i].HP {
			t.Fatalf("wild determinism mismatch on unit %d: pos %v vs %v, hp %.2f vs %.2f",
				sA[i].ID, sA[i].Pos, sB[i].Pos, sA[i].HP, sB[i].HP)
		}
	}
}

// TestPathfindingCityGauntlet runs the 512x512 urban proving ground (BuildPathCityGauntlet / -scene path_city)
// with rectangular city building blocks, diagonal motorways, terraced cliff districts, and urban water pools,
// asserting 100% survival, 100% sequential arrival across all 11 waypoints (10 turns) for the 14-vehicle
// expedition plus both opposing convoys (22 active vehicles), >= 98% total group health, and determinism.
func TestPathfindingCityGauntlet(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("load data: %v", err)
	}

	w, _, groups, err := sim.BuildPathCityGauntlet(303, gd, box2d.New)
	if err != nil {
		t.Fatalf("BuildPathCityGauntlet: %v", err)
	}
	defer w.Destroy()

	if w.Terrain().Width < 512 || w.Terrain().Height < 512 {
		t.Fatalf("expected >=512x512 city map, got %dx%d", w.Terrain().Width, w.Terrain().Height)
	}
	// Verify the city actually populated plenty of rectangular building blocks
	bldgCount := 0
	for _, u := range w.Units() {
		if u.PartKind == sim.PartBuilding {
			bldgCount++
		}
	}
	if bldgCount < 25 {
		t.Fatalf("expected >=25 rectangular city buildings, got %d", bldgCount)
	}
	t.Logf("City proving ground spawned %d rectangular buildings", bldgCount)

	mainGroup := groups[0]
	if len(mainGroup.UnitIDs) < 14 {
		t.Fatalf("city expedition has %d vehicles, require >= 14", len(mainGroup.UnitIDs))
	}
	if len(mainGroup.Waypoints)-1 < 9 {
		t.Fatalf("city expedition has %d turns, require >= 9", len(mainGroup.Waypoints)-1)
	}

	// Pre-flight connectivity check across all 3 size classes (S, M, L)
	nav := w.NavGrid()
	for ci := 0; ci < 3; ci++ {
		for k := 0; k < len(mainGroup.Waypoints)-1; k++ {
			a, b := mainGroup.Waypoints[k], mainGroup.Waypoints[k+1]
			ax, ay, okA := nav.NearestPassable(ci, a, 10)
			bx, by, okB := nav.NearestPassable(ci, b, 10)
			if !okA || !okB || !nav.SameComponent(ci, ax, ay, bx, by) {
				t.Fatalf("city nav disconnect for class %d between WP%d %v and WP%d %v (okA=%v okB=%v)",
					ci, k+1, a, k+2, b, okA, okB)
			}
		}
	}

	type unitProgress struct {
		groupName string
		typeKey   string
		nextWP    int
		totalWPs  int
	}
	prog := make(map[uint32]*unitProgress)
	groupByUnit := make(map[uint32]sim.PathGauntletGroup)

	for _, g := range groups {
		for _, id := range g.UnitIDs {
			prog[id] = &unitProgress{
				groupName: g.Name,
				totalWPs:  len(g.Waypoints),
			}
			groupByUnit[id] = g
		}
	}

	// ~1700u multi-district urban tour; 4.0 u/s heavy tanks take ~450-650 sim sec
	const maxTicks = 26000
	for tick := 0; tick < maxTicks; tick++ {
		w.Step()
		snaps := w.Units()
		snapByID := make(map[uint32]sim.UnitSnapshot, len(snaps))
		for i := range snaps {
			snapByID[snaps[i].ID] = snaps[i]
		}

		allDone := true
		for id, p := range prog {
			u, ok := snapByID[id]
			if !ok || !u.Kind.IsVehicle() {
				if p.nextWP >= 0 {
					if ok {
						t.Errorf("tick %d: unit %d (%s %s) died/drowned at (%.1f,%.1f, z=%.2f, water=%.2f, kind=%v, hp=%.1f)!",
							tick, id, p.groupName, p.typeKey, u.Pos.X, u.Pos.Y, u.Z, w.Terrain().WaterLevel, u.Kind, u.HP)
					} else {
						t.Errorf("tick %d: unit %d (%s %s) vanished during city gauntlet!", tick, id, p.groupName, p.typeKey)
					}
					p.nextWP = -1
				}
				continue
			}
			if p.typeKey == "" {
				p.typeKey = u.TypeKey
			}
			g := groupByUnit[id]

			if p.nextWP < p.totalWPs {
				wp := g.Waypoints[p.nextWP]
				if u.Pos.Dist(wp) <= g.AllowRadius {
					p.nextWP++
				}
			}
			if p.nextWP < p.totalWPs || u.Order.Kind != sim.OrderNone {
				allDone = false
			}
		}
		if allDone {
			t.Logf("All %d city gauntlet vehicles completed all waypoints in %d ticks (%.1f sim sec)",
				len(prog), tick+1, float64(tick+1)/30.0)
			break
		}
	}

	snaps := w.Units()
	snapByID := make(map[uint32]sim.UnitSnapshot, len(snaps))
	for i := range snaps {
		snapByID[snaps[i].ID] = snaps[i]
	}

	for _, g := range groups {
		var hpSum, maxHPSum float64
		for _, id := range g.UnitIDs {
			p := prog[id]
			u, ok := snapByID[id]
			if !ok || !u.Kind.IsVehicle() {
				t.Errorf("[%s] unit %d (%s) did not survive", g.Name, id, p.typeKey)
				continue
			}
			hpSum += u.HP
			maxHPSum += u.MaxHP

			if p.nextWP < p.totalWPs {
				ng := w.NavGrid()
				cx, cy := ng.WorldToCell(u.Pos)
				ci := 0
				if u.TypeKey == "medium_tank" {
					ci = 1
				} else if u.TypeKey == "heavy_tank" {
					ci = 2
				}
				t.Errorf("[%s] unit %d (%s) only reached %d/%d waypoints (pos=%.1f,%.1f, z=%.1f, slope=%.2f, clr=%.2f, pass=%v, order=%d, remainingQ=%d, wps=%v, prev=%.1f,%.1f, ang=%.2f)",
					g.Name, id, p.typeKey, p.nextWP, p.totalWPs, u.Pos.X, u.Pos.Y, u.Z,
					w.Terrain().SlopeAt(u.Pos.X, u.Pos.Y), ng.Clearance[ci][cy*ng.Cols+cx], ng.Passable(ci, cx, cy),
					u.Order.Kind, len(u.OrderQueue), u.Waypoints, u.PrevPos.X, u.PrevPos.Y, u.Angle)
			}
			finalWP := g.Waypoints[len(g.Waypoints)-1]
			if d := u.Pos.Dist(finalWP); d > g.AllowRadius+5.0 {
				t.Errorf("[%s] unit %d (%s) final pos (%.1f,%.1f) too far from goal (%.1f,%.1f): dist=%.1f",
					g.Name, id, p.typeKey, u.Pos.X, u.Pos.Y, finalWP.X, finalWP.Y, d)
			}
		}
		healthPct := 0.0
		if maxHPSum > 0 {
			healthPct = (hpSum / maxHPSum) * 100.0
		}
		t.Logf("[%s] %d vehicles arrived with %.2f%% total health (%.1f / %.1f HP)",
			g.Name, len(g.UnitIDs), healthPct, hpSum, maxHPSum)
		if healthPct < 98.0 {
			t.Errorf("[%s] arrived with %.2f%% health, below 98.0%% threshold", g.Name, healthPct)
		}
	}

	// Verify bit-exact determinism over 2400 ticks
	wA, _, _, err := sim.BuildPathCityGauntlet(303, gd, box2d.New)
	if err != nil {
		t.Fatalf("city determinism run A: %v", err)
	}
	defer wA.Destroy()
	wB, _, _, err := sim.BuildPathCityGauntlet(303, gd, box2d.New)
	if err != nil {
		t.Fatalf("city determinism run B: %v", err)
	}
	defer wB.Destroy()
	for i := 0; i < 2400; i++ {
		wA.Step()
		wB.Step()
	}
	sA, sB := wA.Units(), wB.Units()
	if len(sA) != len(sB) {
		t.Fatalf("city determinism mismatch: unit counts %d vs %d", len(sA), len(sB))
	}
	for i := range sA {
		if sA[i].ID != sB[i].ID || sA[i].Pos.Dist(sB[i].Pos) > 1e-6 || sA[i].HP != sB[i].HP {
			t.Fatalf("city determinism mismatch on unit %d: pos %v vs %v, hp %.2f vs %.2f",
				sA[i].ID, sA[i].Pos, sB[i].Pos, sA[i].HP, sB[i].HP)
		}
	}
}
