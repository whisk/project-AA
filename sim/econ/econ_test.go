package econ

import (
	"math"
	"testing"

	"github.com/whisk/project-aa/data"
)

func TestFlowEconomyCapAndProportionalSlowdown(t *testing.T) {
	m := NewManager(Config{NumPlayers: 2, StartStored: 300, StorageCap: 1000})

	// 1. Income caps cleanly at 1000 when no consumers draw
	for i := 0; i < 100; i++ {
		m.Step(1.0, []float64{12, 8}, nil)
	}
	if st := m.Player(0); st.Stored != 1000 || st.Efficiency != 1.0 {
		t.Fatalf("expected capped 1000 @ 100%% eff, got %+v", st)
	}

	// 2. Proportional slowdown when stored=0 and demand = 2x income
	m2 := NewManager(Config{NumPlayers: 2, StartStored: 0, StorageCap: 1000})
	// Income = 10/s, two consumers asking 10/s each -> demand 20/s -> ratio = 0.50
	grants := m2.Step(1.0, []float64{10, 0}, []Consumer{
		{ID: 20, Player: 0, DrawPerSec: 10, MaxSpend: 100},
		{ID: 10, Player: 0, DrawPerSec: 10, MaxSpend: 100},
	})
	st := m2.Player(0)
	if math.Abs(st.Efficiency-0.5) > 1e-6 {
		t.Fatalf("expected 50%% efficiency, got %.4f", st.Efficiency)
	}
	if math.Abs(grants[10]-5.0) > 1e-6 || math.Abs(grants[20]-5.0) > 1e-6 {
		t.Fatalf("expected 5.0 granted to each consumer, got %+v", grants)
	}
	if st.Stored < 0 || st.Stored > 1e-6 {
		t.Fatalf("expected stored=0 after full proportional draw, got %.6f", st.Stored)
	}

	// 3. Stored buffer absorbs deficit until exhausted, never goes negative
	m3 := NewManager(Config{NumPlayers: 2, StartStored: 15, StorageCap: 1000})
	// Tick 1 (dt=1s): available = 15 + 10 = 25, demand = 20 -> 100% eff, stored = 5
	g1 := m3.Step(1.0, []float64{10, 0}, []Consumer{{ID: 1, Player: 0, DrawPerSec: 20, MaxSpend: 100}})
	if math.Abs(g1[1]-20.0) > 1e-6 || math.Abs(m3.Player(0).Stored-5.0) > 1e-6 || m3.Player(0).Efficiency != 1.0 {
		t.Fatalf("tick 1 unexpected: grant=%.2f st=%+v", g1[1], m3.Player(0))
	}
	// Tick 2 (dt=1s): available = 5 + 10 = 15, demand = 20 -> 75% eff, grant=15, stored=0
	g2 := m3.Step(1.0, []float64{10, 0}, []Consumer{{ID: 1, Player: 0, DrawPerSec: 20, MaxSpend: 100}})
	if math.Abs(g2[1]-15.0) > 1e-6 || m3.Player(0).Stored != 0 || math.Abs(m3.Player(0).Efficiency-0.75) > 1e-6 {
		t.Fatalf("tick 2 unexpected: grant=%.2f st=%+v", g2[1], m3.Player(0))
	}
}

func TestProductionRosterEscalationAndGrants(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadFrozenFixture: %v", err)
	}

	rules := RosterRules{
		DefaultOrder:     []string{"light_tank", "medium_tank", "heavy_tank", "artillery"},
		DisabledUnits:    []string{"artillery"},
		EnableEscalation: true,
		UnlockOverrides:  map[string]float64{"medium_tank": 60.0},
	}
	roster := BuildableRoster(gd.Units, rules)
	if len(roster) != 3 || roster[2] != "heavy_tank" {
		t.Fatalf("expected 3 buildable units without artillery, got %v", roster)
	}

	// Disabled unit rejected
	if ok, _, _ := CanProduceUnit(gd.Units, "artillery", 500, 0, rules); ok {
		t.Fatalf("expected disabled artillery to be rejected")
	}
	// Escalation + override check
	if ok, rem, _ := CanProduceUnit(gd.Units, "medium_tank", 20, 0, rules); ok || math.Abs(rem-40) > 1e-6 {
		t.Fatalf("expected medium_tank locked with 40s remaining, got ok=%v rem=%.1f", ok, rem)
	}
	if ok, _, _ := CanProduceUnit(gd.Units, "medium_tank", 60, 0, rules); !ok {
		t.Fatalf("expected medium_tank unlocked at 60s")
	}
	// MaxPerPlayer check (synthetic cap on heavy_tank)
	cappedDef := gd.Units.Units["heavy_tank"]
	cappedDef.MaxPerPlayer = 2
	cappedDefs := data.UnitsConfig{
		SizeClasses: gd.Units.SizeClasses,
		Units:       map[string]data.UnitDef{"heavy_tank": cappedDef},
	}
	capRules := RosterRules{DefaultOrder: []string{"heavy_tank"}, EnableEscalation: false}
	if ok, _, _ := CanProduceUnit(cappedDefs, "heavy_tank", 0, 2, capRules); ok {
		t.Fatalf("expected capped unit rejected at cap=2")
	}

	// Multi-factory least-busy tie-break
	id, ok := PickLeastBusyFactory([]FactoryCandidate{
		{ID: 15, QueueLen: 2},
		{ID: 9, QueueLen: 1},
		{ID: 4, QueueLen: 1},
	}, 5)
	if !ok || id != 4 {
		t.Fatalf("expected factory ID 4 picked, got id=%d ok=%v", id, ok)
	}

	// Repeat queue completion
	sp, nq, done := ApplyFactoryGrant(55, 60, 10, []string{"light_tank", "medium_tank"}, true, 5)
	if done != "light_tank" || sp != 0 || len(nq) != 2 || nq[0] != "medium_tank" || nq[1] != "light_tank" {
		t.Fatalf("unexpected repeat factory grant result: sp=%.1f q=%v done=%q", sp, nq, done)
	}

	// Exposed construction damage & stall
	dmg, stall := ConstructionDamage(20, 0, true)
	if math.Abs(dmg-30) > 1e-6 || math.Abs(stall-ConstructionHitStallSec) > 1e-6 {
		t.Fatalf("expected 30 dmg and %.1fs stall, got dmg=%.1f stall=%.1f", ConstructionHitStallSec, dmg, stall)
	}
}
