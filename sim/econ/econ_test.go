package econ

import (
	"math"
	"testing"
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
