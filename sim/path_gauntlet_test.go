package sim_test

import (
	"encoding/binary"
	"hash/fnv"
	"math"
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/phys"
	"github.com/whisk/project-aa/sim/phys/box2d"
	"github.com/whisk/project-aa/sim/terrain"
)

// worldStateHash computes a deterministic 64-bit FNV-1a digest over the full observable state
// of a sim.World (tick, every entity's ID, kind, team, pose, angle, HP, and active/queued orders).
// Used across determinism tests to catch subtle drift in velocities, headings, or order queues.
func worldStateHash(w *sim.World) uint64 {
	h := fnv.New64a()
	var buf [8]byte
	putU64 := func(v uint64) {
		binary.LittleEndian.PutUint64(buf[:], v)
		_, _ = h.Write(buf[:])
	}
	putF64 := func(v float64) {
		if v == 0 {
			v = 0 // normalize -0.0
		}
		putU64(math.Float64bits(v))
	}

	putU64(uint64(w.Tick()))
	snaps := w.Units()
	putU64(uint64(len(snaps)))
	for i := range snaps {
		u := &snaps[i]
		putU64(uint64(u.ID))
		putU64(uint64(u.Kind))
		putU64(uint64(u.Team + 2))
		putF64(u.Pos.X)
		putF64(u.Pos.Y)
		putF64(u.Z)
		putF64(u.Angle)
		putF64(u.TurretAngle)
		putF64(u.HP)
		putU64(uint64(u.Order.Kind))
		putU64(uint64(len(u.OrderQueue)))
	}
	return h.Sum64()
}

type gauntletSpec struct {
	build           func(seed int64, gd *data.GameData, f phys.Factory) (*sim.World, sim.SandboxCamHint, []sim.PathGauntletGroup, error)
	seed            int64
	minMapSize      int
	minMainUnits    int
	minMainTurns    int
	minBuildings    int
	maxTicks        int
	detTicks        int     // ticks to cross-check determinism (0 = full run)
	minHealthPct    float64 // minimum group health percentage required on arrival (default 98.0)
	checkConnRadius int
	// Optional per-tick hook (e.g. verifying class-aware river ford vs dry bridge split)
	onTick     func(tick int, w *sim.World, snapByID map[uint32]sim.UnitSnapshot)
	afterCheck func(t *testing.T, w *sim.World, groups []sim.PathGauntletGroup)
}

func runGauntlet(t *testing.T, spec gauntletSpec) {
	t.Helper()
	if spec.minHealthPct <= 0 {
		spec.minHealthPct = 98.0
	}
	if spec.checkConnRadius <= 0 {
		spec.checkConnRadius = 10
	}

	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("load data: %v", err)
	}

	w, _, groups, err := spec.build(spec.seed, gd, box2d.New)
	if err != nil {
		t.Fatalf("build gauntlet: %v", err)
	}
	defer w.Destroy()

	if spec.minMapSize > 0 && (w.Terrain().Width < spec.minMapSize || w.Terrain().Height < spec.minMapSize) {
		t.Fatalf("expected >=%dx%d map, got %dx%d", spec.minMapSize, spec.minMapSize, w.Terrain().Width, w.Terrain().Height)
	}
	if spec.minBuildings > 0 {
		bldgCount := 0
		for _, u := range w.Units() {
			if u.PartKind == sim.PartBuilding {
				bldgCount++
			}
		}
		if bldgCount < spec.minBuildings {
			t.Fatalf("expected >=%d rectangular buildings, got %d", spec.minBuildings, bldgCount)
		}
		t.Logf("Spawned %d rectangular buildings", bldgCount)
	}
	if len(groups) == 0 {
		t.Fatalf("expected at least one gauntlet group")
	}

	mainGroup := groups[0]
	if len(mainGroup.UnitIDs) < spec.minMainUnits {
		t.Fatalf("main expedition has %d vehicles, require >= %d", len(mainGroup.UnitIDs), spec.minMainUnits)
	}
	if len(mainGroup.Waypoints)-1 < spec.minMainTurns {
		t.Fatalf("main expedition has %d turns, require >= %d", len(mainGroup.Waypoints)-1, spec.minMainTurns)
	}

	// Pre-flight nav connectivity check across all 3 tank size classes (S, M, L)
	nav := w.NavGrid()
	for _, sc := range []data.SizeClass{data.SizeS, data.SizeM, data.SizeL} {
		ci := terrain.ClassIndex(sc)
		for k := 0; k < len(mainGroup.Waypoints)-1; k++ {
			a, b := mainGroup.Waypoints[k], mainGroup.Waypoints[k+1]
			ax, ay, okA := nav.NearestPassable(ci, a, spec.checkConnRadius)
			bx, by, okB := nav.NearestPassable(ci, b, spec.checkConnRadius)
			if !okA || !okB || !nav.SameComponent(ci, ax, ay, bx, by) {
				t.Fatalf("nav disconnect for class %s between WP%d %v and WP%d %v (okA=%v okB=%v)",
					sc, k+1, a, k+2, b, okA, okB)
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
			prog[id] = &unitProgress{groupName: g.Name, totalWPs: len(g.Waypoints)}
			groupByUnit[id] = g
		}
	}

	var detHashA uint64
	detTarget := spec.detTicks

	for tick := 0; tick < spec.maxTicks; tick++ {
		w.Step()
		if detTarget > 0 && tick+1 == detTarget {
			detHashA = worldStateHash(w)
		}

		snaps := w.Units()
		snapByID := make(map[uint32]sim.UnitSnapshot, len(snaps))
		for i := range snaps {
			snapByID[snaps[i].ID] = snaps[i]
		}
		if spec.onTick != nil {
			spec.onTick(tick, w, snapByID)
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
			if p.nextWP < p.totalWPs {
				if u.Pos.Dist(g.Waypoints[p.nextWP]) <= g.AllowRadius {
					p.nextWP++
				}
			}
			if p.nextWP < p.totalWPs || u.Order.Kind != sim.OrderNone {
				allDone = false
			}
		}
		if allDone {
			t.Logf("All %d vehicles completed all waypoints in %d ticks (%.1f sim sec)",
				len(prog), tick+1, float64(tick+1)/30.0)
			break
		}
	}

	if detTarget <= 0 || int64(detTarget) > w.Tick() {
		detTarget = int(w.Tick())
		detHashA = worldStateHash(w)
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
				cx, cy := nav.WorldToCell(u.Pos)
				ci := terrain.ClassIndex(data.SizeS)
				if u.TypeKey == "medium_tank" {
					ci = terrain.ClassIndex(data.SizeM)
				} else if u.TypeKey == "heavy_tank" {
					ci = terrain.ClassIndex(data.SizeL)
				}
				t.Errorf("[%s] unit %d (%s) only reached %d/%d waypoints (pos=%.1f,%.1f, z=%.1f, slope=%.2f, clr=%.2f, pass=%v, order=%d, remainingQ=%d, wps=%v, prev=%.1f,%.1f, ang=%.2f)",
					g.Name, id, p.typeKey, p.nextWP, p.totalWPs, u.Pos.X, u.Pos.Y, u.Z,
					w.Terrain().SlopeAt(u.Pos.X, u.Pos.Y), nav.Clearance[ci][cy*nav.Cols+cx], nav.Passable(ci, cx, cy),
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
		if healthPct < spec.minHealthPct {
			t.Errorf("[%s] arrived with %.2f%% health, below %.1f%% threshold", g.Name, healthPct, spec.minHealthPct)
		}
	}

	if spec.afterCheck != nil {
		spec.afterCheck(t, w, groups)
	}

	// Verify bit-exact full-state determinism via 64-bit FNV-1a digest
	w2, _, _, err := spec.build(spec.seed, gd, box2d.New)
	if err != nil {
		t.Fatalf("determinism rebuild: %v", err)
	}
	defer w2.Destroy()
	for i := 0; i < detTarget; i++ {
		w2.Step()
	}
	detHashB := worldStateHash(w2)
	if detHashA != detHashB {
		t.Fatalf("determinism hash mismatch at tick %d: %016x vs %016x", detTarget, detHashA, detHashB)
	}
}

// TestPathfindingGauntlet runs the 6-turn, 12-vehicle expedition proving ground (-scene path)
// plus opposing canyon convoy, including class-aware South River ford vs dry-bridge verification.
func TestPathfindingGauntlet(t *testing.T) {
	t.Parallel()

	type crossInfo struct {
		typeKey string
		y       float64
		crossed bool
	}
	southCross := make(map[uint32]*crossInfo)

	runGauntlet(t, gauntletSpec{
		build:        sim.BuildPathGauntlet,
		seed:         101,
		minMainUnits: 10,
		minMainTurns: 5,
		maxTicks:     15500,
		detTicks:     2400,
		onTick: func(tick int, w *sim.World, snapByID map[uint32]sim.UnitSnapshot) {
			for id, u := range snapByID {
				if !u.Kind.IsVehicle() {
					continue
				}
				ci, ok := southCross[id]
				if !ok {
					ci = &crossInfo{typeKey: u.TypeKey}
					southCross[id] = ci
				}
				if !ci.crossed && u.Pos.Y >= 166 && u.Pos.X >= 168 && u.Pos.X <= 180 {
					ci.y = u.Pos.Y
					ci.crossed = true
				}
			}
		},
		afterCheck: func(t *testing.T, w *sim.World, groups []sim.PathGauntletGroup) {
			mainGroup := groups[0]
			for _, id := range mainGroup.UnitIDs {
				ci := southCross[id]
				if ci == nil || !ci.crossed {
					t.Errorf("[%s] unit %d never crossed South River meridian x=174", mainGroup.Name, id)
					continue
				}
				if ci.typeKey == "light_tank" && ci.y > 189.0 {
					t.Errorf("[%s] light_tank %d entered Heavy-only ford (y=%.1f) instead of dry bridge (y<=189)", mainGroup.Name, id, ci.y)
				} else if ci.typeKey == "heavy_tank" && ci.y < 188.0 {
					t.Errorf("[%s] heavy_tank %d detoured over bridge (y=%.1f) instead of wading ford (y>=188)", mainGroup.Name, id, ci.y)
				}
			}
		},
	})
}

// TestPathfindingWildGauntlet runs the 512x512 organic rough-terrain proving ground (-scene path_wild)
// with 14 mixed expedition vehicles across 9 waypoints (8 turns) plus 2 opposing convoys.
func TestPathfindingWildGauntlet(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 512x512 wild gauntlet in -short mode")
	}
	t.Parallel()

	runGauntlet(t, gauntletSpec{
		build:        sim.BuildPathWildGauntlet,
		seed:         202,
		minMapSize:   512,
		minMainUnits: 12,
		minMainTurns: 7,
		maxTicks:     28000,
		detTicks:     2400,
	})
}

// TestPathfindingCityGauntlet runs the 512x512 urban proving ground (-scene path_city) with
// rectangular concrete buildings, diagonal motorways, terraced cliffs, and urban water pools.
func TestPathfindingCityGauntlet(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 512x512 city gauntlet in -short mode")
	}
	t.Parallel()

	runGauntlet(t, gauntletSpec{
		build:        sim.BuildPathCityGauntlet,
		seed:         303,
		minMapSize:   512,
		minMainUnits: 14,
		minMainTurns: 9,
		minBuildings: 25,
		maxTicks:     26000,
		detTicks:     2400,
	})
}

// TestPathfindingMazeGauntlet runs the 448x448 cliff-carved 11x11 labyrinth (-scene path_maze)
// where a 6-vehicle crew starts deep inside the maze center and must navigate many tight turns,
// narrow paths, and variable terrain out to the farthest corner without interim waypoints.
func TestPathfindingMazeGauntlet(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		seed int64
	}{
		{name: "DefaultCLISeed", seed: 42 + 122},
		{name: "Seed404", seed: 404},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runGauntlet(t, gauntletSpec{
				build:        sim.BuildPathMazeGauntlet,
				seed:         tc.seed,
				minMapSize:   448,
				minMainUnits: 6,
				minMainTurns: 1,
				maxTicks:     26000,
				detTicks:     2400,
			})
		})
	}
}

// TestPathfindingHugeGauntlet runs the 2048x2048 full-scale RTS proving ground (-scene path_huge)
// with rolling terrain, water crossings (bridges + fords), cliffs, rocks, and buildings,
// routing a 10-vehicle mixed crew through all 4 corners (SW -> SE -> NW -> NE).
func TestPathfindingHugeGauntlet(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 2048x2048 huge gauntlet in -short mode")
	}
	t.Parallel()

	runGauntlet(t, gauntletSpec{
		build:           sim.BuildPathHugeGauntlet,
		seed:            505,
		minMapSize:      2048,
		minMainUnits:    10,
		minMainTurns:    3,
		minBuildings:    12,
		maxTicks:        68000,
		detTicks:        2400,
		checkConnRadius: 16,
	})
}
