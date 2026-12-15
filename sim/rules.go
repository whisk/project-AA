package sim

import (
	"fmt"
	"math"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim/econ"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

func effectiveEconomyValues(gd *data.GameData, ter *terrain.Terrain) (startStored, storageCap, homeInc, secInc float64) {
	startStored = gd.Economy.StartStored
	storageCap = gd.Economy.StorageCap
	homeInc = gd.Economy.HomeSectorIncome
	secInc = gd.Economy.SectorIncome
	if ter != nil && ter.Meta.Rules != nil {
		r := ter.Meta.Rules
		if r.StartStored != nil && *r.StartStored >= 0 {
			startStored = *r.StartStored
		}
		if r.StorageCap != nil && *r.StorageCap > 0 {
			storageCap = *r.StorageCap
		}
		if r.HomeSectorIncome != nil && *r.HomeSectorIncome >= 0 {
			homeInc = *r.HomeSectorIncome
		}
		if r.SectorIncome != nil && *r.SectorIncome >= 0 {
			secInc = *r.SectorIncome
		}
	}
	return startStored, storageCap, homeInc, secInc
}

func rosterRulesFor(gd *data.GameData, ter *terrain.Terrain) econ.RosterRules {
	rr := econ.RosterRules{
		DefaultOrder:     Phase1BuildableUnits,
		EnableEscalation: gd.Economy.EnableEscalation,
	}
	if ter != nil && ter.Meta.Rules != nil {
		r := ter.Meta.Rules
		rr.AllowedUnits = r.AllowedUnits
		rr.DisabledUnits = r.DisabledUnits
		rr.UnlockOverrides = r.UnlockOverrides
		if r.EnableEscalation != nil {
			rr.EnableEscalation = *r.EnableEscalation
		}
	}
	return rr
}

// BuildableUnits returns the ordered list of mobile units buildable on this map.
func (w *World) BuildableUnits() []string {
	return econ.BuildableRoster(w.gd.Units, rosterRulesFor(w.gd, w.ter))
}

// BuildableUnitsForFactory returns the ordered list of mobile units that a specific factory
// structure (e.g. "hq", "factory", "robot_factory") can produce on this map.
func (w *World) BuildableUnitsForFactory(factoryTypeKey string) []string {
	mapRoster := w.BuildableUnits()
	fDef, ok := w.gd.Units.Units[factoryTypeKey]
	if !ok || !fDef.IsFactory || len(fDef.Produces) == 0 {
		return mapRoster
	}
	allowed := make(map[string]bool, len(mapRoster))
	for _, k := range mapRoster {
		allowed[k] = true
	}
	out := make([]string, 0, len(fDef.Produces))
	for _, k := range fDef.Produces {
		if allowed[k] {
			out = append(out, k)
		}
	}
	return out
}

func (w *World) factoryCanProduce(factoryTypeKey, unitKey string) bool {
	for _, k := range w.BuildableUnitsForFactory(factoryTypeKey) {
		if k == unitKey {
			return true
		}
	}
	return false
}

// CanBuildUnit reports whether player can queue typeKey right now, along with any remaining
// escalation unlock seconds (0 when unlocked) and a short status reason.
func (w *World) CanBuildUnit(player int, typeKey string) (bool, float64, string) {
	matchSec := float64(w.tick) / math.Max(1.0, float64(w.gd.Physics.TickRate))
	count := 0
	for _, id := range w.order {
		u := w.units[id]
		if u.Team != player {
			continue
		}
		if u.Kind == EntityVehicle && u.TypeKey == typeKey {
			count++
		} else if u.Kind == EntityStructure {
			for _, qk := range u.buildQueue {
				if qk == typeKey {
					count++
				}
			}
		}
	}
	return econ.CanProduceUnit(w.gd.Units, typeKey, matchSec, count, rosterRulesFor(w.gd, w.ter))
}

// SpawnStarterSquads spawns any map-authored abandoned vehicles plus either per-map scenario/asymmetric
// StartUnits (when ter.Meta.Rules specifies StartUnits or NoDefaultSquad) or the standard symmetric
// Blue/Red starter squads anchored near each HQ.
func (w *World) SpawnStarterSquads() {
	if w.ter == nil {
		return
	}

	// 1. Spawn any map-defined neutral/abandoned vehicles (claimable by first player to approach)
	for _, av := range w.ter.Meta.AbandonedVehicles {
		if _, ok := w.gd.Units.Units[av.Type]; !ok {
			continue
		}
		p := w.snapSpawnToNav(av.Type, av.Pos)
		w.SpawnUnit(av.Type, -1, p, av.Angle, false)
	}

	rules := w.ter.Meta.Rules
	wCenter := vec.V2(float64(w.ter.Width)*0.5, float64(w.ter.Height)*0.5)

	// 2. Per-map custom / asymmetric StartUnits override
	if rules != nil && (rules.NoDefaultSquad || len(rules.StartUnits) > 0) {
		hqByPlayer := make(map[int]vec.Vec2, len(w.ter.Meta.HQs))
		for _, hq := range w.ter.Meta.HQs {
			hqByPlayer[hq.Player] = hq.Pos
		}
		for _, su := range rules.StartUnits {
			if _, ok := w.gd.Units.Units[su.Type]; !ok {
				continue
			}
			var pos vec.Vec2
			heading := su.Angle
			if su.UsePos || (su.Pos.X != 0 || su.Pos.Y != 0) {
				pos = su.Pos
			} else if anchor, hasHQ := hqByPlayer[su.Player]; hasHQ {
				dir := wCenter.Sub(anchor)
				if dir.LenSq() < 1e-4 {
					dir = vec.V2(1, 0)
				} else {
					dir = dir.Norm()
				}
				pos = anchor.Add(dir.Scale(su.Along)).Add(dir.Perp().Scale(su.Side))
				heading = dir.Angle()
			} else {
				pos = wCenter
			}
			pos = w.snapSpawnToNav(su.Type, pos)
			w.SpawnUnit(su.Type, su.Player, pos, heading, false)
		}
		return
	}

	// 3. Default symmetric starter squads near each HQ (or opposing flanks if HQs absent)
	spawnAt := func(team int, anchor vec.Vec2) {
		dir := wCenter.Sub(anchor)
		if dir.LenSq() < 1e-4 {
			dir = vec.V2(1, 0)
		} else {
			dir = dir.Norm()
		}
		perp := dir.Perp()
		heading := dir.Angle()

		type spec struct {
			key   string
			along float64
			side  float64
		}
		var layout []spec
		if _, hasGrunt := w.gd.Units.Units["grunt_robot"]; hasGrunt {
			layout = []spec{
				{"grunt_robot", 24.0, -3.2},
				{"grunt_robot", 24.0, +3.2},
				{"scout_buggy", 21.0, +7.0},
				{"light_tank", 17.5, -5.5},
			}
		} else {
			isHuge := w.ter.Width >= 900 || w.ter.Height >= 900
			if isHuge {
				layout = []spec{
					{"scout_buggy", 23.0, -5.5},
					{"scout_buggy", 23.0, +5.5},
					{"light_tank", 16.5, 0.0},
				}
			} else {
				layout = []spec{
					{"scout_buggy", 22.5, +4.0},
					{"light_tank", 17.0, -4.0},
				}
			}
		}
		for _, s := range layout {
			p := anchor.Add(dir.Scale(s.along)).Add(perp.Scale(s.side))
			p = w.snapSpawnToNav(s.key, p)
			w.SpawnUnit(s.key, team, p, heading, false)
		}

		// Spawn a starter Gun Turret guarding the HQ with comfortable Class-L Assault tank clearance
		if _, hasTurret := w.gd.Units.Units["gun_turret"]; hasTurret {
			cands := []vec.Vec2{
				anchor.Add(dir.Scale(15.5)).Add(perp.Scale(-12.5)),
				anchor.Add(dir.Scale(15.5)).Add(perp.Scale(+12.5)),
				anchor.Add(dir.Scale(17.0)),
			}
			turPos := cands[0]
			found := false
			for _, c := range cands {
				if ok, _ := w.CanPlaceDefence(team, "gun_turret", c); ok {
					turPos = c
					found = true
					break
				}
			}
			if !found {
				turPos = w.snapSpawnToNav("gun_turret", turPos)
			}
			tid := w.SpawnUnit("gun_turret", team, turPos, heading, false)
			if tu, ok := w.units[tid]; ok {
				tu.SectorID = w.ter.SectorAt(tu.Pos.X, tu.Pos.Y)
				w.onStaticObstacleChanged(tu.Pos, tu.Radius)
			}
		}
	}

	if len(w.ter.Meta.HQs) >= 2 {
		for _, hq := range w.ter.Meta.HQs {
			if hq.Player == 0 || hq.Player == 1 {
				spawnAt(hq.Player, hq.Pos)
			}
		}
		return
	}
	spawnAt(0, vec.V2(float64(w.ter.Width)*0.22, float64(w.ter.Height)*0.5))
	spawnAt(1, vec.V2(float64(w.ter.Width)*0.78, float64(w.ter.Height)*0.5))
}

func (w *World) snapSpawnToNav(typeKey string, p vec.Vec2) vec.Vec2 {
	if w.nav == nil {
		return p
	}
	uDef, ok := w.gd.Units.Units[typeKey]
	if !ok {
		return p
	}
	ci := terrain.UnitNavClass(uDef)
	if cx, cy, ok := w.nav.NearestPassable(ci, p, 14); ok {
		return w.nav.CellCenter(cx, cy)
	}
	return p
}

// stepAbandonedVehicleClaims flips neutral (Team == -1) mobile vehicles to the first player whose
// living vehicle comes within boarding range (unless enemies contest within the same radius).
func (w *World) stepAbandonedVehicleClaims() {
	for _, id := range w.order {
		u := w.units[id]
		if u.Kind != EntityVehicle || u.Team != -1 || u.Sinking || u.HP <= 0 {
			continue
		}
		claimR := u.Radius + 4.0
		var near [2]bool
		for _, oid := range w.order {
			o := w.units[oid]
			if o.Kind != EntityVehicle || (o.Team != 0 && o.Team != 1) || o.Sinking || o.HP <= 0 {
				continue
			}
			if u.Pos.Dist(o.Pos) <= claimR+o.Radius {
				near[o.Team] = true
			}
		}
		if near[0] && !near[1] {
			u.Team = 0
			w.emitEvent(SeverityInfo, "vehicle_claimed", 0, u.ID, u.Pos, fmt.Sprintf("%s claimed by team 0", u.TypeKey))
		} else if near[1] && !near[0] {
			u.Team = 1
			w.emitEvent(SeverityInfo, "vehicle_claimed", 1, u.ID, u.Pos, fmt.Sprintf("%s claimed by team 1", u.TypeKey))
		}
	}
}

func (w *World) effectiveWinConditions() []mapfmt.WinConditionSpec {
	if w.ter != nil && w.ter.Meta.Rules != nil && len(w.ter.Meta.Rules.WinConditions) > 0 {
		return w.ter.Meta.Rules.WinConditions
	}
	return []mapfmt.WinConditionSpec{
		{Mode: mapfmt.WinHQDestroy},
		{Mode: mapfmt.WinDomination},
	}
}

// Domination returns the active domination/sector-hold countdown status for HUD display.
func (w *World) Domination() DominationStatus {
	conds := w.effectiveWinConditions()
	for idx, wc := range conds {
		if wc.Mode != mapfmt.WinDomination && wc.Mode != mapfmt.WinSectorHold {
			continue
		}
		if idx >= len(w.ruleHoldSec) {
			continue
		}
		holdReq := wc.HoldSec
		if holdReq <= 0 {
			holdReq = w.gd.Economy.DominationSeconds
			if holdReq <= 0 {
				holdReq = 60.0
			}
		}
		for p := 0; p < 2; p++ {
			held := w.ruleHoldSec[idx][p]
			if held > 0 {
				rem := math.Max(0, holdReq-held)
				return DominationStatus{
					Active:       true,
					Team:         p,
					RemainingSec: rem,
					TotalSec:     holdReq,
				}
			}
		}
	}
	return DominationStatus{Team: -1}
}

func (w *World) updateMatchWinner(dt float64) {
	if w.winner >= 0 {
		return
	}

	// Always refresh HQ alive flags first
	var hqAlive [2]bool
	var vehCount [2]int
	for _, id := range w.order {
		u := w.units[id]
		if u.HP <= 0 || (u.Team != 0 && u.Team != 1) {
			continue
		}
		if u.Kind == EntityStructure {
			if uDef, ok := w.gd.Units.Units[u.TypeKey]; ok && uDef.IsHQ {
				hqAlive[u.Team] = true
			}
		} else if u.Kind == EntityVehicle && !u.Sinking {
			vehCount[u.Team]++
		}
	}
	if w.hasHQs {
		w.hqAlive = hqAlive
	}

	conds := w.effectiveWinConditions()
	if len(w.ruleHoldSec) < len(conds) {
		next := make([][2]float64, len(conds))
		copy(next, w.ruleHoldSec)
		w.ruleHoldSec = next
	}

	matchSec := float64(w.tick+1) * dt
	winReason := ""

	for idx, wc := range conds {
		switch wc.Mode {
		case mapfmt.WinHQDestroy:
			if !w.hasHQs {
				continue
			}
			switch {
			case !hqAlive[0] && !hqAlive[1]:
				w.winner = 2
			case !hqAlive[1]:
				w.winner = 0
			case !hqAlive[0]:
				w.winner = 1
			}
			if w.winner >= 0 {
				winReason = "hq_destroy"
			}

		case mapfmt.WinEliminateAll:
			a0 := vehCount[0] > 0 || (w.hasHQs && hqAlive[0])
			a1 := vehCount[1] > 0 || (w.hasHQs && hqAlive[1])
			switch {
			case !a0 && !a1:
				w.winner = 2
			case !a1 && a0:
				w.winner = 0
			case !a0 && a1:
				w.winner = 1
			}
			if w.winner >= 0 {
				winReason = "eliminate_all"
			}

		case mapfmt.WinDomination, mapfmt.WinSectorHold:
			if w.capture == nil {
				continue
			}
			secs := w.capture.Sectors()
			if len(secs) == 0 {
				continue
			}
			holdReq := wc.HoldSec
			if holdReq <= 0 && wc.Mode == mapfmt.WinDomination {
				holdReq = w.gd.Economy.DominationSeconds
				if holdReq <= 0 {
					holdReq = 60.0
				}
			}
			for p := 0; p < 2; p++ {
				owned := 0
				domRequired := 0
				for _, s := range secs {
					if s.Owner == p {
						owned++
					}
					if s.HomePlayer != (1 - p) {
						domRequired++
					}
				}
				req := wc.TargetSectors
				if wc.Mode == mapfmt.WinDomination && req <= 0 {
					req = domRequired
				}
				if req > 0 && owned >= req {
					prevHold := w.ruleHoldSec[idx][p]
					w.ruleHoldSec[idx][p] += dt
					if prevHold == 0 && w.ruleHoldSec[idx][p] > 0 {
						w.emitAlert(SeverityWarn, "domination_started", p, 0, w.teamHQOrCenterPos(1-p),
							fmt.Sprintf("%s domination countdown started!", teamDisplayName(p)))
					}
					if w.ruleHoldSec[idx][p]+1e-6 >= holdReq {
						w.winner = p
						winReason = string(wc.Mode)
						break
					}
				} else {
					w.ruleHoldSec[idx][p] = 0
				}
			}

		case mapfmt.WinSurvive:
			def := wc.DefenderPlayer
			if def != 0 && def != 1 {
				def = 0
			}
			defAlive := vehCount[def] > 0 || (w.hasHQs && hqAlive[def])
			if !defAlive {
				w.winner = 1 - def
				winReason = "survive_failed"
			} else if wc.HoldSec > 0 && matchSec+1e-6 >= wc.HoldSec {
				w.winner = def
				winReason = "survive"
			}
		}
		if w.winner >= 0 {
			break
		}
	}

	if w.winner >= 0 {
		w.stats.winReason = winReason
		w.emitEvent(SeverityInfo, "match_end", w.winner, 0, vec.Vec2{},
			fmt.Sprintf("match ended winner=%d mode=%s", w.winner, winReason))
	}
}
