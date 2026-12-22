package sim

import (
	"fmt"
	"math"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim/capture"
	"github.com/whisk/project-aa/sim/econ"
	"github.com/whisk/project-aa/sim/phys"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// Phase1BuildableUnits lists the playable mobile unit types in default display order.
var Phase1BuildableUnits = []string{
	"engineer", "grunt_robot", "rocket_robot", "sniper_robot",
	"scout_buggy", "light_tank", "medium_tank", "heavy_tank", "artillery", "long_range_artillery", "missile_launcher",
}

// spawnMapStructures spawns map HQs (destructible, also act as factories) and sector factories
// (indestructible, flip ownership with their sector) from ter.Meta as real static EntityStructures.
func (w *World) spawnMapStructures() {
	if w.ter == nil {
		return
	}
	var spawnedHQ [2]bool
	for _, hq := range w.ter.Meta.HQs {
		uDef, ok := w.gd.Units.Units["hq"]
		if !ok {
			continue
		}
		w.spawnStaticStructure("hq", uDef, hq.Player, hq.Pos, hq.SectorID, false)
		if hq.Player == 0 || hq.Player == 1 {
			spawnedHQ[hq.Player] = true
		}
	}
	w.hasHQs = spawnedHQ[0] && spawnedHQ[1]
	w.hqAlive = spawnedHQ
	isComplexMap := len(w.ter.Meta.Facilities) > 0
	for _, fSpec := range w.ter.Meta.ResolvedFacilities() {
		w.SpawnFacilityComplex(fSpec, isComplexMap)
	}
}

func (w *World) spawnStaticStructure(
	typeKey string,
	uDef data.UnitDef,
	team int,
	pos vec.Vec2,
	sectorID int,
	indestructible bool,
) uint32 {
	margin := uDef.Radius + 2.0
	pos.X = vec.Clamp(pos.X, margin, float64(w.ter.Width-1)-margin)
	pos.Y = vec.Clamp(pos.Y, margin, float64(w.ter.Height-1)-margin)

	bodyID := w.phys.AddBody(phys.BodySpec{
		Static:      true,
		Shape:       phys.ShapeBox,
		Radius:      uDef.Radius,
		Mass:        0,
		Friction:    0.85,
		Restitution: 0.05,
		SizeClass:   uDef.Class,
		Pos:         pos,
		Angle:       0,
		BodyHeight:  math.Max(3.0, uDef.Radius*0.75),
	})
	st, _ := w.phys.Body(bodyID)
	id := w.nextUnitID
	w.nextUnitID++

	u := &Unit{
		ID:             id,
		BodyID:         bodyID,
		Kind:           EntityStructure,
		TypeKey:        typeKey,
		Team:           team,
		Static:         true,
		Indestructible: indestructible,
		SectorID:       sectorID,
		PartKind:       PartAssembled,
		Parts:          MaskAllTankParts,
		HP:             uDef.HP,
		MaxHP:          uDef.HP,
		Radius:         uDef.Radius,
		Pos:            st.Pos,
		PrevPos:        st.Pos,
		Z:              st.Z,
		PrevZ:          st.Z,
		Scale:               1.0,
		PrevScale:           1.0,
		rolloutProgress:     1.0,
		prevRolloutProgress: 1.0,
	}
	if uDef.IsFactory {
		u.hasRally = true
		u.rallyPos = w.defaultRallyPos(st.Pos, uDef.Radius)
	}
	w.registerUnit(u)
	return id
}

func (w *World) defaultRallyPos(pos vec.Vec2, radius float64) vec.Vec2 {
	center := vec.V2(float64(w.ter.Width)*0.5, float64(w.ter.Height)*0.5)
	dir := center.Sub(pos)
	if dir.LenSq() < 1e-4 {
		dir = vec.V2(1, 0)
	} else {
		dir = dir.Norm()
	}
	rally := pos.Add(dir.Scale(radius + 11.0))
	rally.X = vec.Clamp(rally.X, 8, float64(w.ter.Width-9))
	rally.Y = vec.Clamp(rally.Y, 8, float64(w.ter.Height-9))
	if w.nav != nil {
		ci := terrain.ClassIndex(data.SizeM)
		if cx, cy, ok := w.nav.NearestPassable(ci, rally, 12); ok {
			rally = w.nav.CellCenter(cx, cy)
		}
	}
	return rally
}

// SectorStates returns read-only snapshots of every map sector and its flag capture state.
func (w *World) SectorStates() []SectorSnapshot {
	if w.capture == nil {
		return nil
	}
	raw := w.capture.Sectors()
	out := make([]SectorSnapshot, len(raw))
	for i, s := range raw {
		inc := s.Income
		if w.hasPowerStations {
			if s.HomePlayer >= 0 {
				inc = w.gd.Economy.EffectiveHQBaseEnergy()
			} else {
				inc = 0
			}
		}
		out[i] = SectorSnapshot{
			ID:              s.ID,
			Name:            s.Name,
			Owner:           s.Owner,
			HomePlayer:      s.HomePlayer,
			HasFlag:         s.HasFlag,
			FlagPos:         s.FlagPos,
			Income:          inc,
			CapturingTeam:   s.CapturingTeam,
			CaptureProgress: s.Progress,
			Contested:       s.Contested,
		}
	}
	return out
}

// PlayerEconomy returns player's current flow ledger and sector count snapshot.
func (w *World) PlayerEconomy(player int) EconomySnapshot {
	var st econ.PlayerState
	if w.econ != nil {
		st = w.econ.Player(player)
	} else {
		st = econ.PlayerState{Cap: w.gd.Economy.StorageCap, Efficiency: 1.0}
	}
	_, _, homeInc, secInc := effectiveEconomyValues(w.gd, w.ter)
	owned, total := 0, 0
	if w.capture != nil {
		_, owned, total = w.capture.SectorIncome(player, homeInc, secInc)
	}
	incRate := w.playerPowerIncome(player)
	// On tick 0 before the first economy Step runs, report live energy income accurately.
	if w.tick == 0 && st.IncomeRate == 0 {
		st.IncomeRate = incRate
	}
	return EconomySnapshot{
		Stored:       st.Stored,
		Cap:          st.Cap,
		IncomeRate:   st.IncomeRate,
		DemandRate:   st.DemandRate,
		SpentRate:    st.SpentRate,
		Efficiency:   st.Efficiency,
		SectorsOwned: owned,
		TotalSectors: total,
	}
}

// CanPlaceDefence validates whether player can place a defence structure (e.g. "gun_turret") at pos.
// Used both by sim on CmdBuildDefence and by the client placement ghost so rules never diverge.
func (w *World) CanPlaceDefence(player int, typeKey string, pos vec.Vec2) (bool, string) {
	if player < 0 || player > 1 {
		return false, "Invalid player"
	}
	uDef, ok := w.gd.Units.Units[typeKey]
	if !ok || !uDef.IsDefence {
		return false, "Unknown defence"
	}
	margin := uDef.Radius + 3.0
	if pos.X < margin || pos.X > float64(w.ter.Width-1)-margin ||
		pos.Y < margin || pos.Y > float64(w.ter.Height-1)-margin {
		return false, "Out of bounds"
	}

	// 1. Passable non-damaging ground (not deep water, lava, cliff, or steep slope)
	surf := w.ter.SurfaceAt(pos.X, pos.Y)
	if !surf.AnyPassable() || surf.DPS > 0 {
		return false, "Impassable terrain"
	}
	if w.ter.HeightAt(pos.X, pos.Y) < w.ter.WaterLevel-0.05 {
		return false, "Cannot build in water"
	}
	if w.ter.SlopeClassAt(pos.X, pos.Y) != terrain.SlopeGentle {
		return false, "Slope too steep"
	}

	// 2. Must be inside a sector owned by player
	sid := w.ter.SectorAt(pos.X, pos.Y)
	if sid < 0 || w.SectorOwner(sid) != player {
		return false, "Sector not owned"
	}

	// 3. Outside flag no-build radius
	noBuildR := w.gd.Economy.FlagNoBuildRadius
	if noBuildR <= 0 {
		noBuildR = 8.0
	}
	for _, s := range w.ter.Meta.Sectors {
		if !s.HasFlag {
			continue
		}
		if pos.Dist(s.FlagPos) < noBuildR+uDef.Radius {
			return false, "Too close to flag"
		}
	}

	// 4. Max friendly defences per sector (default 3)
	maxDef := w.gd.Economy.MaxDefencesPerSector
	if maxDef <= 0 {
		maxDef = 3
	}
	secCount := 0
	for _, id := range w.order {
		u := w.units[id]
		if u.Kind != EntityStructure || u.Team != player {
			continue
		}
		if def, exists := w.gd.Units.Units[u.TypeKey]; exists && def.IsDefence {
			if w.ter.SectorAt(u.Pos.X, u.Pos.Y) == sid {
				secCount++
			}
		}
	}
	if secCount >= maxDef {
		return false, fmt.Sprintf("Max %d turrets in sector", maxDef)
	}

	// 5. No overlap with living units, buildings, wrecks, or rocks; also keep away from enemy units
	const enemyClearDist = 12.0
	for _, id := range w.order {
		u := w.units[id]
		if u.Kind.IsScrap() {
			continue
		}
		d := pos.Dist(u.Pos)
		minClear := u.Radius + uDef.Radius + 1.2
		if u.Kind == EntityStructure {
			if sDef, exists := w.gd.Units.Units[u.TypeKey]; exists && sDef.IsFactory {
				// Keep factory/HQ rollout aprons clear enough for Assault tanks to exit cleanly
				minClear = u.Radius + uDef.Radius + 4.5
			}
		}
		if d < minClear {
			return false, "Space blocked"
		}
		if u.Kind.IsAlive() && u.Team >= 0 && u.Team != player && d < enemyClearDist+u.Radius {
			return false, "Enemy too close"
		}
	}
	return true, ""
}

func (w *World) applyStructureCommand(cmd Command) {
	switch cmd.Kind {
	case CmdQueueUnit:
		maxQ := w.gd.Economy.FactoryMaxQueue
		if maxQ <= 0 {
			maxQ = 5
		}
		// Pick the least busy selected factory (deduplicating sibling modules of the same FacilityComplex!).
		const complexCandBit uint32 = 1 << 31
		seenFac := make(map[int]bool, 4)
		var cands []econ.FactoryCandidate
		for _, id := range cmd.UnitIDs {
			u, exists := w.units[id]
			if !exists || u.Kind != EntityStructure || u.Team < 0 {
				continue
			}
			if cmd.Player >= 0 && u.Team != cmd.Player {
				continue
			}
			if u.FacilityID > 0 {
				if seenFac[u.FacilityID] {
					continue
				}
				seenFac[u.FacilityID] = true
				fc := w.facilityByID[u.FacilityID]
				if fc == nil || !fc.IsFactory() {
					continue
				}
				if !w.factoryComplexCanProduce(fc, cmd.Arg) {
					continue
				}
				if ok, _, _ := w.CanBuildUnit(fc.Team, cmd.Arg); !ok {
					continue
				}
				cands = append(cands, econ.FactoryCandidate{
					ID:       complexCandBit | uint32(fc.ID),
					QueueLen: len(fc.BuildQueue),
				})
				continue
			}
			fDef := w.gd.Units.Units[u.TypeKey]
			if !fDef.IsFactory {
				continue
			}
			if !w.factoryCanProduce(u.TypeKey, cmd.Arg) {
				continue
			}
			if ok, _, _ := w.CanBuildUnit(u.Team, cmd.Arg); !ok {
				continue
			}
			cands = append(cands, econ.FactoryCandidate{ID: u.ID, QueueLen: len(u.buildQueue)})
		}
		if pickedID, ok := econ.PickLeastBusyFactory(cands, maxQ); ok {
			if pickedID&complexCandBit != 0 {
				if fc := w.facilityByID[int(pickedID & ^complexCandBit)]; fc != nil {
					fc.BuildQueue = append(fc.BuildQueue, cmd.Arg)
				}
			} else if best := w.units[pickedID]; best != nil {
				best.buildQueue = append(best.buildQueue, cmd.Arg)
			}
		}

	case CmdDequeueUnit:
		if len(cmd.UnitIDs) == 0 {
			return
		}
		u, exists := w.units[cmd.UnitIDs[0]]
		if !exists || u.Kind != EntityStructure {
			return
		}
		if cmd.Player >= 0 && u.Team != cmd.Player {
			return
		}
		if u.FacilityID > 0 {
			fc := w.facilityByID[u.FacilityID]
			if fc == nil || len(fc.BuildQueue) == 0 {
				return
			}
			slot := int(math.Round(cmd.Value))
			if slot < 0 || slot >= len(fc.BuildQueue) {
				slot = len(fc.BuildQueue) - 1
			}
			fc.BuildQueue = append(fc.BuildQueue[:slot], fc.BuildQueue[slot+1:]...)
			if slot == 0 {
				fc.BuildSpent = 0
			}
			return
		}
		if len(u.buildQueue) == 0 {
			return
		}
		slot := int(math.Round(cmd.Value))
		if slot < 0 || slot >= len(u.buildQueue) {
			slot = len(u.buildQueue) - 1
		}
		u.buildQueue = append(u.buildQueue[:slot], u.buildQueue[slot+1:]...)
		if slot == 0 {
			u.buildSpent = 0
		}

	case CmdSetRally:
		target := cmd.Target
		target.X = vec.Clamp(target.X, 4, float64(w.ter.Width-5))
		target.Y = vec.Clamp(target.Y, 4, float64(w.ter.Height-5))
		seenFac := make(map[int]bool, 4)
		for _, id := range cmd.UnitIDs {
			u, exists := w.units[id]
			if !exists || u.Kind != EntityStructure {
				continue
			}
			if cmd.Player >= 0 && u.Team != cmd.Player {
				continue
			}
			if u.FacilityID > 0 {
				if seenFac[u.FacilityID] {
					continue
				}
				seenFac[u.FacilityID] = true
				if fc := w.facilityByID[u.FacilityID]; fc != nil && fc.IsFactory() {
					fc.RallyPos = target
					fc.HasRally = true
				}
				continue
			}
			if fDef := w.gd.Units.Units[u.TypeKey]; fDef.IsFactory {
				u.rallyPos = target
				u.hasRally = true
			}
		}

	case CmdToggleRepeat:
		// If any selected factory has repeat off, enable for all; otherwise turn off for all.
		var facs []*Unit
		var complexes []*FacilityComplex
		seenFac := make(map[int]bool, 4)
		anyOff := false
		for _, id := range cmd.UnitIDs {
			u, exists := w.units[id]
			if !exists || u.Kind != EntityStructure {
				continue
			}
			if cmd.Player >= 0 && u.Team != cmd.Player {
				continue
			}
			if u.FacilityID > 0 {
				if seenFac[u.FacilityID] {
					continue
				}
				seenFac[u.FacilityID] = true
				if fc := w.facilityByID[u.FacilityID]; fc != nil && fc.IsFactory() {
					complexes = append(complexes, fc)
					if !fc.RepeatQueue {
						anyOff = true
					}
				}
				continue
			}
			if fDef := w.gd.Units.Units[u.TypeKey]; fDef.IsFactory {
				facs = append(facs, u)
				if !u.repeatQueue {
					anyOff = true
				}
			}
		}
		for _, f := range facs {
			f.repeatQueue = anyOff
		}
		for _, fc := range complexes {
			fc.RepeatQueue = anyOff
		}

	case CmdBuildDefence:
		typeKey := cmd.Arg
		if typeKey == "" {
			typeKey = "gun_turret"
		}
		player := cmd.Player
		if player < 0 {
			player = 0
		}
		if ok, reason := w.CanPlaceDefence(player, typeKey, cmd.Target); !ok {
			w.emitEvent(SeverityWarn, "defence_rejected", player, 0, cmd.Target,
				fmt.Sprintf("rejected %s at (%.1f,%.1f): %s", typeKey, cmd.Target.X, cmd.Target.Y, reason))
			return
		}
		uDef := w.gd.Units.Units[typeKey]
		startFrac := w.gd.Economy.BuildStartHPFraction
		if startFrac <= 0 || startFrac >= 1 {
			startFrac = 0.1
		}
		id := w.SpawnUnit(typeKey, player, cmd.Target, 0, false)
		if u, ok := w.units[id]; ok {
			u.UnderConstruction = true
			u.buildCost = uDef.Cost
			u.buildSpent = 0
			u.HP = math.Max(1.0, u.MaxHP*startFrac)
			u.SectorID = w.ter.SectorAt(u.Pos.X, u.Pos.Y)
			w.onStaticObstacleChanged(u.Pos, u.Radius)
			w.emitEvent(SeverityInfo, "turret_started", player, id, u.Pos,
				fmt.Sprintf("%s started in sector %d", typeKey, u.SectorID))
		}
	}
}

// applyStructureOrUnitDamage applies damage to u. Under-construction defences have exposed
// scaffolding (1.5x incoming damage) and stall construction/flow draw for 2.5s when hit so
// active construction can never out-heal incoming tank fire.
func (w *World) applyStructureOrUnitDamage(u *Unit, dmg float64) {
	if u == nil || u.Indestructible || dmg <= 0 {
		return
	}
	adjDmg, newStall := econ.ConstructionDamage(dmg, u.buildStallTimer, u.UnderConstruction)
	u.buildStallTimer = newStall
	u.HP -= adjDmg
}

func (w *World) stepCaptureAndEconomy(dt float64) {
	if w.capture == nil && w.econ == nil {
		return
	}

	// 1. Flag capture using living mobile vehicles
	if w.capture != nil {
		actors := make([]capture.Actor, 0, 32)
		for _, id := range w.order {
			u := w.units[id]
			if u.Kind == EntityVehicle && !u.Sinking && (u.Team == 0 || u.Team == 1) {
				actors = append(actors, capture.Actor{Team: u.Team, Pos: u.Pos, Radius: u.Radius})
			}
		}
		flips := w.capture.Step(dt, actors)
		for _, fl := range flips {
			var fPos vec.Vec2
			secName := fmt.Sprintf("Sector %d", fl.SectorID+1)
			for _, sec := range w.ter.Meta.Sectors {
				if sec.ID == fl.SectorID {
					fPos = sec.FlagPos
					if sec.Name != "" {
						secName = sec.Name
					}
					break
				}
			}
			w.emitEvent(SeverityInfo, "sector_flip", fl.NewOwner, 0, fPos,
				fmt.Sprintf("sector %d flipped %d -> %d", fl.SectorID, fl.OldOwner, fl.NewOwner))
			if fl.NewOwner == 0 || fl.NewOwner == 1 {
				w.stats.players[fl.NewOwner].SectorsCaptured++
				w.emitAlert(SeverityInfo, "sector_captured", fl.NewOwner, 0, fPos,
					fmt.Sprintf("Captured %s", secName))
			}
			if fl.OldOwner == 0 || fl.OldOwner == 1 {
				w.stats.players[fl.OldOwner].SectorsLost++
				w.emitAlert(SeverityWarn, "sector_lost", fl.OldOwner, 0, fPos,
					fmt.Sprintf("Lost %s", secName))
			}
			// Flip all facility complexes in the captured sector (preserving active in-progress factory build!);
			// turrets keep their owner.
			w.flipSectorFacilities(fl.SectorID, fl.NewOwner)
			for _, id := range w.order {
				u := w.units[id]
				if u.Kind != EntityStructure || u.SectorID != fl.SectorID || u.FacilityID > 0 {
					continue
				}
				fDef := w.gd.Units.Units[u.TypeKey]
				if fDef.IsFactory && !fDef.IsHQ {
					u.Team = fl.NewOwner
					if len(u.buildQueue) > 1 {
						u.buildQueue = u.buildQueue[:1]
					}
					u.repeatQueue = false
					u.rallyPos = w.defaultRallyPos(u.Pos, u.Radius)
					u.hasRally = true
				}
			}
		}
	}

	if w.econ == nil {
		return
	}

	// 2. Gather per-player energy income (Power Stations + HQ baseline, or legacy sectorIncome fallback)
	incomes := make([]float64, 2)
	for p := 0; p < 2; p++ {
		incomes[p] = w.playerPowerIncome(p)
	}

	// 3. Collect all active flow consumers in deterministic order (HQ/turrets, facility complexes, engineers)
	var consumers []econ.Consumer
	for _, id := range w.order {
		u := w.units[id]
		u.buildDrawRate = 0
		if u.Kind != EntityStructure || u.FacilityID > 0 {
			continue
		}
		// Animate standalone HQ bay doors smoothly before & during unit rollout
		w.updateFactoryBayDoor(u, dt)
		if u.Team < 0 || u.Team > 1 {
			continue
		}
		if u.UnderConstruction && u.buildCost > 0 {
			if u.buildStallTimer > 0 {
				u.buildStallTimer = math.Max(0, u.buildStallTimer-dt)
				continue
			}
			uDef := w.gd.Units.Units[u.TypeKey]
			if c, ok := econ.TurretConsumer(u.ID, u.Team, u.buildCost, u.buildSpent, uDef.BuildSec, u.buildStallTimer); ok {
				consumers = append(consumers, c)
			}
			continue
		}
		if len(u.buildQueue) > 0 {
			itemDef, ok := w.gd.Units.Units[u.buildQueue[0]]
			if !ok || itemDef.Cost <= 0 || itemDef.BuildSec <= 0 {
				u.buildQueue = u.buildQueue[1:]
				u.buildSpent = 0
				continue
			}
			if c, ok := econ.FactoryConsumer(u.ID, u.Team, itemDef, u.buildSpent); ok {
				consumers = append(consumers, c)
			}
		}
	}
	consumers = w.collectFacilityFactoryConsumers(consumers, dt)
	var engCostPerHP map[uint32]float64
	consumers, engCostPerHP = w.collectEngineerRepairConsumers(consumers)

	// 4. Execute deterministic flow tick with proportional slowdown
	grants := w.econ.Step(dt, incomes, consumers)

	// 5. Apply grants to under-construction turrets, HQ queues, multi-building factory complexes, and engineers
	startFrac := w.gd.Economy.BuildStartHPFraction
	maxQ := w.gd.Economy.FactoryMaxQueue
	type spawnReq struct {
		factory *Unit
		typeKey string
	}
	var finished []spawnReq

	for _, id := range w.order {
		u := w.units[id]
		if u.FacilityID > 0 {
			continue
		}
		grant := grants[uint64(u.ID)]
		if grant <= 0 {
			continue
		}
		u.buildDrawRate = grant / dt

		if u.UnderConstruction && u.buildCost > 0 {
			newSpent, newHP, done := econ.ApplyTurretGrant(u.buildSpent, u.buildCost, grant, u.HP, u.MaxHP, startFrac)
			u.buildSpent = newSpent
			u.HP = newHP
			if done {
				u.UnderConstruction = false
				w.recordUnitBuilt(u.Team, u.TypeKey)
				w.emitEvent(SeverityInfo, "turret_complete", u.Team, u.ID, u.Pos,
					fmt.Sprintf("%s completed in sector %d", u.TypeKey, u.SectorID))
			}
			continue
		}

		if len(u.buildQueue) > 0 {
			itemDef := w.gd.Units.Units[u.buildQueue[0]]
			newSpent, newQ, doneKey := econ.ApplyFactoryGrant(u.buildSpent, itemDef.Cost, grant, u.buildQueue, u.repeatQueue, maxQ)
			u.buildSpent = newSpent
			u.buildQueue = newQ
			if doneKey != "" {
				u.doorOpen = 1.0
				u.doorHoldTimer = 0.90
				finished = append(finished, spawnReq{factory: u, typeKey: doneKey})
			}
		}
	}

	// Spawn completed standalone HQ units outside the main unit-order iteration
	for _, req := range finished {
		w.spawnProducedUnit(req.factory, req.typeKey)
	}
	// Advance multi-building factory complexes & engineer repairs/rebuilds
	w.applyFacilityFactoryGrants(grants, dt)
	w.applyEngineerRepairGrants(grants, engCostPerHP)
}

func (w *World) spawnProducedUnit(fac *Unit, typeKey string) {
	uDef, ok := w.gd.Units.Units[typeKey]
	if !ok {
		return
	}
	rally := fac.rallyPos
	if !fac.hasRally {
		rally = w.defaultRallyPos(fac.Pos, fac.Radius)
	}
	dir := rally.Sub(fac.Pos)
	if dir.LenSq() < 1e-4 {
		dir = vec.V2(1, 0)
	} else {
		dir = dir.Norm()
	}

	spawnDist := fac.Radius + uDef.Radius + 2.4
	baseAngle := dir.Angle()
	spawnPos := fac.Pos.Add(dir.Scale(spawnDist))

	// Fan angles around the exit direction to find a clear, passable spawn spot connected
	// to the factory's rally component (so large Assault tanks never spawn inside isolated pockets).
	ci := terrain.UnitNavClass(uDef)
	var rallyComp int32
	if w.nav != nil {
		if rx, ry, okR := w.nav.NearestPassable(ci, rally, 24); okR {
			rallyComp = w.nav.ComponentAt(ci, rx, ry)
		}
	}
	found := false
	for ring := 0; ring < 3 && !found; ring++ {
		d := spawnDist + float64(ring)*3.0
		for step := 0; step < 12; step++ {
			off := 0.0
			if step > 0 {
				sign := 1.0
				if step%2 == 0 {
					sign = -1.0
				}
				off = sign * float64((step+1)/2) * (math.Pi / 6.0)
			}
			cand := fac.Pos.Add(vec.FromAngle(baseAngle + off).Scale(d))
			if cand.X < uDef.Radius+2 || cand.X > float64(w.ter.Width-3)-uDef.Radius ||
				cand.Y < uDef.Radius+2 || cand.Y > float64(w.ter.Height-3)-uDef.Radius {
				continue
			}
			if w.nav != nil {
				cx, cy := w.nav.WorldToCell(cand)
				if !w.nav.Passable(ci, cx, cy) {
					continue
				}
				if rallyComp > 0 && w.nav.ComponentAt(ci, cx, cy) != rallyComp {
					continue
				}
			}
			blocked := false
			for _, id := range w.order {
				o := w.units[id]
				if o.Kind.IsScrap() {
					continue
				}
				if cand.Dist(o.Pos) < o.Radius+uDef.Radius+0.6 {
					blocked = true
					break
				}
			}
			if !blocked {
				spawnPos = cand
				found = true
				break
			}
		}
	}
	if !found && w.nav != nil {
		if rallyComp > 0 {
			if cx, cy, ok := w.nav.NearestInComponent(ci, spawnPos, rallyComp, 20); ok {
				spawnPos = w.nav.CellCenter(cx, cy)
				found = true
			}
		}
		if !found {
			if cx, cy, ok := w.nav.NearestPassable(ci, spawnPos, 14); ok {
				spawnPos = w.nav.CellCenter(cx, cy)
			}
		}
	}

	uid := w.SpawnUnit(typeKey, fac.Team, spawnPos, baseAngle, false)
	w.recordUnitBuilt(fac.Team, typeKey)
	w.emitAlert(SeverityInfo, "unit_ready", fac.Team, uid, spawnPos,
		fmt.Sprintf("%s ready", w.unitDisplayName(typeKey)))
	if spawned := w.units[uid]; spawned != nil {
		spawned.rolloutProgress = 0.0
		spawned.prevRolloutProgress = 0.0
		spawned.rolloutOrigin = fac.Pos
	}
	if rally.Dist(spawnPos) > 2.5 {
		w.issueOrderCommand(Command{
			Kind:    CmdMove,
			Player:  fac.Team,
			UnitIDs: []uint32{uid},
			Target:  rally,
		})
	}
}

func (w *World) updateFactoryBayDoor(fac *Unit, dt float64) {
	targetOpen := 0.0
	if fac.doorHoldTimer > 0 {
		fac.doorHoldTimer = math.Max(0, fac.doorHoldTimer-dt)
		targetOpen = 1.0
	} else if len(fac.buildQueue) > 0 {
		if itemDef, ok := w.gd.Units.Units[fac.buildQueue[0]]; ok && itemDef.Cost > 0 {
			prog := fac.buildSpent / itemDef.Cost
			if prog >= 0.82 {
				targetOpen = vec.Clamp((prog-0.82)/0.18, 0, 1)
			}
		}
	}
	rate := 2.8 * dt
	if fac.doorOpen < targetOpen {
		fac.doorOpen = math.Min(targetOpen, fac.doorOpen+rate)
	} else if fac.doorOpen > targetOpen {
		fac.doorOpen = math.Max(targetOpen, fac.doorOpen-rate*0.75)
	}
}
