package basic_test

import (
	"testing"

	"github.com/whisk/project-aa/ai"
	"github.com/whisk/project-aa/ai/basic"
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/phys/box2d"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

func loadTestTerrain(t *testing.T, mapName string) (*terrain.Terrain, *data.GameData) {
	t.Helper()
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadFrozenFixture: %v", err)
	}
	live, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	gd.AI = live.AI
	pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/"+mapName)
	if err != nil {
		t.Fatalf("ReadPackageFS(%s): %v", mapName, err)
	}
	return terrain.New(pkg, gd), gd
}

func runMatch(ter *terrain.Terrain, gd *data.GameData, seed int64, players []ai.Player, maxTicks int, checkEvery int) (winner int, finalTick int64, hashes []string) {
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: seed, PhysFactory: box2d.New})
	defer w.Destroy()
	w.SpawnStarterSquads()

	for t := 0; t < maxTicks && w.Winner() < 0; t++ {
		for _, p := range players {
			for _, cmd := range p.Step(w) {
				w.Enqueue(cmd)
			}
		}
		w.Step()
		if checkEvery > 0 && w.Tick()%int64(checkEvery) == 0 {
			hashes = append(hashes, w.StateHash())
		}
	}
	hashes = append(hashes, w.StateHash())
	return w.Winner(), w.Tick(), hashes
}

// TestBasicAIProducesCapturesAndBuildsTurrets verifies the scripted baseline AI queues units,
// expands to neutral flags, and places valid turrets using only sim.Command.
func TestBasicAIProducesCapturesAndBuildsTurrets(t *testing.T) {
	ter, gd := loadTestTerrain(t, "phase1_main")
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7, PhysFactory: box2d.New})
	defer w.Destroy()
	w.SpawnStarterSquads()

	bot := basic.New(0, 7)

	queuedUnits := 0
	moveOrders := 0
	turretCmds := 0

	// Run 6000 ticks (200 seconds of match time) with Blue AI expanding freely from 2 starter units + HQ turret.
	for tick := 0; tick < 6000; tick++ {
		cmds := bot.Step(w)
		for _, c := range cmds {
			if c.Player != 0 {
				t.Fatalf("bot emitted command for wrong player %d", c.Player)
			}
			switch c.Kind {
			case sim.CmdQueueUnit:
				queuedUnits++
			case sim.CmdAttackMove, sim.CmdMove, sim.CmdAttack:
				moveOrders++
			case sim.CmdBuildDefence:
				turretCmds++
			}
			w.Enqueue(c)
		}
		w.Step()
	}

	if queuedUnits < 3 {
		t.Fatalf("expected Basic AI to queue multiple units, got %d", queuedUnits)
	}
	if moveOrders < 2 {
		t.Fatalf("expected Basic AI to issue army capture/movement commands, got %d", moveOrders)
	}
	ec0 := w.PlayerEconomy(0)
	if ec0.SectorsOwned <= 1 {
		t.Fatalf("expected Basic AI to capture at least one neutral sector, still owns %d/%d", ec0.SectorsOwned, ec0.TotalSectors)
	}
	if turretCmds < 1 {
		t.Fatalf("expected Basic AI to place at least one gun turret once economy allowed, got %d (econ=%+v)", turretCmds, ec0)
	}
}

// TestHeadlessAIvsAIDeterminism verifies PLAN.md Phase 1 acceptance:
// two headless AI-vs-AI runs with the same seed produce bit-identical StateHash every 100 ticks.
func TestHeadlessAIvsAIDeterminism(t *testing.T) {
	ter, gd := loadTestTerrain(t, "phase1_main")

	const seed int64 = 42
	const ticks = 1500 // 50 s of full AI-vs-AI combat, production, capture & turret building

	w1, t1, h1 := runMatch(ter, gd, seed, []ai.Player{basic.New(0, seed), basic.New(1, seed)}, ticks, 100)
	w2, t2, h2 := runMatch(ter, gd, seed, []ai.Player{basic.New(0, seed), basic.New(1, seed)}, ticks, 100)

	if w1 != w2 || t1 != t2 || len(h1) != len(h2) {
		t.Fatalf("determinism mismatch: run1=(win=%d tick=%d n=%d) run2=(win=%d tick=%d n=%d)", w1, t1, len(h1), w2, t2, len(h2))
	}
	for i := range h1 {
		if h1[i] != h2[i] {
			t.Fatalf("state hash diverged at checkpoint %d (tick %d): %s != %s", i, (i+1)*100, h1[i], h2[i])
		}
	}
}

// TestHeadlessScriptedCommandDeterminism verifies PLAN.md Phase 1 acceptance:
// two headless runs with the same seed and ScriptPlayer command stream give identical hashes every 100 ticks.
func TestHeadlessScriptedCommandDeterminism(t *testing.T) {
	ter, gd := loadTestTerrain(t, "phase1_main")

	buildScript := func() ([]ai.Player, int64) {
		var hq0Pos, flagPos vec.Vec2
		if len(ter.Meta.HQs) > 0 {
			hq0Pos = ter.Meta.HQs[0].Pos
		}
		for _, s := range ter.Meta.Sectors {
			if s.HasFlag && s.HomePlayer < 0 {
				flagPos = s.FlagPos
				break
			}
		}
		// Discover deterministic starter unit & HQ IDs via a throwaway tick-0 probe
		probe := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 99, PhysFactory: box2d.New})
		probe.SpawnStarterSquads()
		var hq0ID uint32
		var blueUnits []uint32
		for _, u := range probe.Units() {
			if u.Team == 0 && u.IsHQ {
				hq0ID = u.ID
			} else if u.Team == 0 && u.Kind == sim.EntityVehicle {
				blueUnits = append(blueUnits, u.ID)
			}
		}
		probe.Destroy()

		p0Cmds := []sim.Command{
			{Tick: 1, Player: 0, Kind: sim.CmdQueueUnit, UnitIDs: []uint32{hq0ID}, Arg: "light_tank"},
			{Tick: 2, Player: 0, Kind: sim.CmdAttackMove, UnitIDs: blueUnits, Target: flagPos},
			{Tick: 120, Player: 0, Kind: sim.CmdQueueUnit, UnitIDs: []uint32{hq0ID}, Arg: "medium_tank"},
			{Tick: 240, Player: 0, Kind: sim.CmdBuildDefence, Arg: "gun_turret", Target: hq0Pos.Add(vec.V2(20, 0))},
		}
		return []ai.Player{
			ai.NewScriptPlayer("script-blue", 0, p0Cmds),
			basic.New(1, 99),
		}, 99
	}

	pA, seed := buildScript()
	pB, _ := buildScript()

	_, tA, hA := runMatch(ter, gd, seed, pA, 1200, 100)
	_, tB, hB := runMatch(ter, gd, seed, pB, 1200, 100)

	if tA != tB || len(hA) != len(hB) {
		t.Fatalf("scripted run length mismatch: %d vs %d", tA, tB)
	}
	for i := range hA {
		if hA[i] != hB[i] {
			t.Fatalf("scripted state hash diverged at checkpoint %d: %s != %s", i, hA[i], hB[i])
		}
	}
}

// TestAIvsAIMatchFinishesBeforeTimeout verifies that headless AI-vs-AI finishes with an HQ-destruction
// winner well before the 54,000-tick (30 min) timeout on the Phase 1 match map.
func TestAIvsAIMatchFinishesBeforeTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping full-map AI-vs-AI match completion test in -short mode")
	}
	ter, gd := loadTestTerrain(t, "phase1_huge")
	const seed int64 = 1
	winner, finalTick, _ := runMatch(ter, gd, seed, []ai.Player{basic.New(0, seed), basic.New(1, seed)}, 54000, 0)
	if winner < 0 {
		t.Fatalf("expected AI-vs-AI on phase1_huge (seed %d) to finish before 54000 ticks, timed out at %d", seed, finalTick)
	}
	t.Logf("phase1_huge seed=%d finished: winner=%d tick=%d (%.1f min)", seed, winner, finalTick, float64(finalTick)/1800.0)
}

// TestBasicAICowardAggression verifies coward AI respects opening delay, expands only up to 50%
// of zones closest to its HQ, never captures enemy sectors, and never attacks the enemy HQ.
func TestBasicAICowardAggression(t *testing.T) {
	ter, gd := loadTestTerrain(t, "phase1_main")
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 11, PhysFactory: box2d.New})
	defer w.Destroy()
	w.SpawnStarterSquads()

	coward := basic.NewWithProfile(0, 11, basic.Profile{
		Mastery:    basic.MasteryStandard,
		Aggression: basic.AggressionCoward,
	})

	startDelayTicks := int64(gd.AI.Basic.Aggression["coward"].StartDelaySec * float64(gd.Physics.TickRate))
	var enemyHQPos vec.Vec2
	if len(ter.Meta.HQs) >= 2 {
		enemyHQPos = ter.Meta.HQs[1].Pos
	}

	// Run 6000 ticks (200s) with passive Red so Coward Blue has plenty of time to expand & build.
	for tick := 0; tick < 6000; tick++ {
		cmds := coward.Step(w)
		if int64(tick) < startDelayTicks && len(cmds) > 0 {
			t.Fatalf("coward AI emitted %d commands at tick %d before startDelay (%d)", len(cmds), tick, startDelayTicks)
		}
		for _, c := range cmds {
			if c.Kind == sim.CmdAttack || c.Kind == sim.CmdAttackMove {
				if enemyHQPos.LenSq() > 0 && c.Target.Dist(enemyHQPos) < 120.0 {
					t.Fatalf("coward AI issued attack command near enemy HQ at tick %d: %+v", tick, c)
				}
			}
			w.Enqueue(c)
		}
		w.Step()
	}

	ec0 := w.PlayerEconomy(0)
	maxAllowed := ec0.TotalSectors / 2
	if ec0.SectorsOwned > maxAllowed {
		t.Fatalf("coward AI exceeded 50%% sector limit: owns %d/%d", ec0.SectorsOwned, ec0.TotalSectors)
	}
	if ec0.SectorsOwned < 2 {
		t.Fatalf("expected coward AI to expand slowly into its own half, owns only %d/%d", ec0.SectorsOwned, ec0.TotalSectors)
	}
	if w.Winner() >= 0 {
		t.Fatalf("coward AI should never push to destroy enemy HQ, got winner=%d", w.Winner())
	}
}

// TestBasicAIMasteryAndCalmProfiles verifies opening delay (calm vs aggressive) and mastery
// scaling (veteran vs novice under identical coward posture so combat losses don't confound value).
func TestBasicAIMasteryAndCalmProfiles(t *testing.T) {
	ter, gd := loadTestTerrain(t, "phase1_main")

	runProbe := func(prof basic.Profile, ticks int) (earlyCmds int, decisionTicks int, turrets int, heavyArt int) {
		w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 21, PhysFactory: box2d.New})
		defer w.Destroy()
		w.SpawnStarterSquads()
		bot := basic.NewWithProfile(0, 21, prof)
		for tick := 0; tick < ticks; tick++ {
			cmds := bot.Step(w)
			if len(cmds) > 0 {
				decisionTicks++
			}
			if tick < 250 {
				earlyCmds += len(cmds)
			}
			for _, c := range cmds {
				w.Enqueue(c)
			}
			w.Step()
		}
		for _, u := range w.Units() {
			if u.Team != 0 || !u.Kind.IsAlive() {
				continue
			}
			if gd.Units.Units[u.TypeKey].IsDefence {
				turrets++
			}
			if u.TypeKey == "heavy_tank" || u.TypeKey == "artillery" {
				heavyArt++
			}
		}
		return earlyCmds, decisionTicks, turrets, heavyArt
	}

	calmEarly, _, _, _ := runProbe(basic.Profile{Mastery: basic.MasteryNovice, Aggression: basic.AggressionCalm}, 400)
	aggEarly, _, _, _ := runProbe(basic.Profile{Mastery: basic.MasteryVeteran, Aggression: basic.AggressionAggressive}, 400)
	if calmEarly != 0 {
		t.Fatalf("expected calm AI to emit 0 commands during 10s opening delay (first 250 ticks), got %d", calmEarly)
	}
	if aggEarly == 0 {
		t.Fatalf("expected aggressive AI to act immediately on tick 0, got 0 early commands")
	}

	_, noviceActTicks, noviceTurrets, noviceHeavy := runProbe(basic.Profile{Mastery: basic.MasteryNovice, Aggression: basic.AggressionCoward}, 6500)
	_, vetActTicks, vetTurrets, vetHeavy := runProbe(basic.Profile{Mastery: basic.MasteryVeteran, Aggression: basic.AggressionCoward}, 6500)
	if noviceActTicks == 0 || vetActTicks == 0 {
		t.Fatalf("expected both novice (%d) and veteran (%d) to make active decisions", noviceActTicks, vetActTicks)
	}
	if noviceTurrets > 1 {
		t.Fatalf("expected novice mastery to cap turrets at 1, got %d", noviceTurrets)
	}
	if vetHeavy < noviceHeavy || vetTurrets < noviceTurrets {
		t.Fatalf("expected veteran mastery (heavy+art=%d, turrets=%d) >= novice (heavy+art=%d, turrets=%d)",
			vetHeavy, vetTurrets, noviceHeavy, noviceTurrets)
	}
}

// TestBasicAILiveEconomyScoutAndBuildableRoster verifies Basic AI on live embedded data:
// 1. Sends starter scout_buggy to capture flags promptly.
// 2. Respects map BuildableUnits restrictions (never queues disallowed units).
// 3. Keeps production healthy without choking efficiency on 1-sector income.
func TestBasicAILiveEconomyScoutAndBuildableRoster(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/phase1_main")
	if err != nil {
		t.Fatalf("ReadPackageFS(phase1_main): %v", err)
	}
	ter := terrain.New(pkg, gd)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 31, PhysFactory: box2d.New})
	defer w.Destroy()
	w.SpawnStarterSquads()

	bot := basic.New(0, 31)

	// Verify starter squad includes scout_buggy and tick-0 orders dispatch it to capture a flag.
	var scoutID uint32
	for _, u := range w.Units() {
		if u.Team == 0 && u.Kind == sim.EntityVehicle && u.TypeKey == "scout_buggy" {
			scoutID = u.ID
			break
		}
	}
	if scoutID == 0 {
		t.Fatalf("expected default starter squad to include scout_buggy")
	}

	allowed := make(map[string]bool)
	for _, k := range w.BuildableUnits() {
		allowed[k] = true
	}

	scoutOrderedTick0 := false
	queued := 0
	for tick := 0; tick < 2400; tick++ {
		cmds := bot.Step(w)
		for _, c := range cmds {
			if tick == 0 && (c.Kind == sim.CmdAttackMove || c.Kind == sim.CmdMove) {
				for _, id := range c.UnitIDs {
					if id == scoutID {
						scoutOrderedTick0 = true
					}
				}
			}
			if c.Kind == sim.CmdQueueUnit {
				if !allowed[c.Arg] {
					t.Fatalf("AI queued non-buildable unit %q (allowed=%v)", c.Arg, w.BuildableUnits())
				}
				queued++
			}
			w.Enqueue(c)
		}
		w.Step()
	}

	if !scoutOrderedTick0 {
		t.Fatalf("expected AI to immediately dispatch starter scout_buggy on tick 0")
	}
	if queued < 1 {
		t.Fatalf("expected AI to queue units under live tight economy, got %d", queued)
	}
	ec0 := w.PlayerEconomy(0)
	if ec0.SectorsOwned <= 1 {
		t.Fatalf("expected AI to capture sectors under live economy, still owns %d/%d", ec0.SectorsOwned, ec0.TotalSectors)
	}
}
