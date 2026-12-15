package sim

import (
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim/phys/box2d"
	"github.com/whisk/project-aa/vec"
)

func TestMatchStatsAndUnderAttackThrottle(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	w, _, err := BuildSandboxScene("push", 42, gd, box2d.New)
	if err != nil {
		t.Fatalf("BuildSandboxScene: %v", err)
	}
	defer w.Destroy()

	// Step 1 tick -> tick 0 sample should exist
	w.Step()
	st0 := w.MatchStats()
	if len(st0.Samples) != 1 {
		t.Fatalf("expected 1 initial timeline sample, got %d", len(st0.Samples))
	}

	// Step 5 seconds (150 ticks at 30 Hz) -> should have 2 samples
	for i := 0; i < 150; i++ {
		w.Step()
	}
	st1 := w.MatchStats()
	if len(st1.Samples) < 2 {
		t.Fatalf("expected >=2 timeline samples after 5s, got %d", len(st1.Samples))
	}

	// Spawn a blue tank and simulate rapid repeated enemy attacks at the same cell -> only 1 alert within 8s
	blueID := w.SpawnUnit("light_tank", 0, vec.V2(80, 80), 0, false)
	u := w.units[blueID]
	if u == nil {
		t.Fatalf("expected spawned unit")
	}
	w.DrainAlerts() // clear any prior alerts

	w.maybeEmitUnderAttackAlert(u)
	w.maybeEmitUnderAttackAlert(u)
	w.maybeEmitUnderAttackAlert(u)
	alerts := w.DrainAlerts()
	if len(alerts) != 1 || alerts[0].Kind != "under_attack" {
		t.Fatalf("expected exactly 1 throttled under_attack alert, got %d (%+v)", len(alerts), alerts)
	}

	// Record unit built and lost with enemy attacker attribution
	w.recordUnitBuilt(0, "light_tank")
	u.lastAttackerTeam = 1
	u.lastAttackedTick = w.tick
	w.recordUnitLost(u)

	st2 := w.MatchStats()
	if st2.Players[0].UnitsBuilt["light_tank"] != 1 {
		t.Fatalf("expected blue light_tank built=1, got %d", st2.Players[0].UnitsBuilt["light_tank"])
	}
	if st2.Players[0].UnitsLost["light_tank"] != 1 {
		t.Fatalf("expected blue light_tank lost=1, got %d", st2.Players[0].UnitsLost["light_tank"])
	}
	if st2.Players[0].ValueLost <= 0 || st2.Players[1].ValueDestroyed != st2.Players[0].ValueLost {
		t.Fatalf("expected red ValueDestroyed == blue ValueLost > 0, got red=%.1f blue=%.1f",
			st2.Players[1].ValueDestroyed, st2.Players[0].ValueLost)
	}
}
