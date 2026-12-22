package sim

import (
	"math"

	"github.com/whisk/project-aa/vec"
)

// RelativeStrength classifies the local combat power balance around a unit.
type RelativeStrength uint8

const (
	StrengthEven RelativeStrength = iota
	StrengthAdvantage
	StrengthDisadvantage
	StrengthOverwhelming
)

// TacticalTraits captures explicit, data-driven unit combat traits so maneuvering scales cleanly
// as new unit archetypes (e.g. engineers, skirmish tanks, missile launchers) are added.
type TacticalTraits struct {
	HeavyFrontArmor bool // tanks: stand/advance cleanly and pivot frontal armor toward highest threat
	FreeStrafe      bool // soft wheeled scouts/buggies: no heavy front armor, free to strafe/weave
	StationaryFire  bool // artillery: FireWhenStopped + MinRange; stays still when firing, backs off when under fire & idle
	Unarmed         bool // no weapon (future engineers): never fires, evades within leash when attacked
	ManualFireOnly  bool // locked to HoldFire (future missile launcher): fires only on explicit orders
}

// SituationAwareness is the deterministic per-tick perception snapshot evaluated before a unit's
// tactical FSM chooses its next behavior.
type SituationAwareness struct {
	UnderAttack       bool
	Attacker          *Unit
	AttackerPos       vec.Vec2
	AttackerVisible   bool // true if attacker is alive and inside shared team sight
	AttackerReachable bool // true if attacker is visible AND reachable within weaponRange + idleLeash

	CanFire     bool
	CanAutoFire bool

	PrimaryThreat  *Unit
	ThreatDist     float64
	ThreatEffRange float64
	ThreatInRange  bool
	ThreatHasLOF   bool

	RelativeStrength RelativeStrength

	HasNearbyFlag bool
	NearbyFlagPos vec.Vec2
	NearbyFlagID  int

	BlockingFriendly bool
	YieldTarget      vec.Vec2
}

func (w *World) unitTacticalTraits(u *Unit) TacticalTraits {
	uDef := w.gd.Units.Units[u.TypeKey]
	unarmed := uDef.Weapon == ""
	return TacticalTraits{
		HeavyFrontArmor: uDef.DirectionalArmor,
		FreeStrafe:      !unarmed && uDef.IsSoftArmor() && !uDef.FireWhenStopped,
		StationaryFire:  uDef.FireWhenStopped,
		Unarmed:         unarmed,
		ManualFireOnly:  uDef.ManualFireOnly,
	}
}

// idleLeash returns the maximum autonomous excursion radius around guardPos:
// MoveHold = 0, MoveManeuver = X (default 24u), MoveRoam = 2X (default 48u).
func (w *World) idleLeash(u *Unit) float64 {
	x := w.gd.Units.EffectiveBaseLeash()
	switch u.moveStance {
	case MoveHold:
		return 0
	case MoveRoam:
		return 2.0 * x
	default:
		return x
	}
}

// movingLeash returns the maximum lateral corridor bias permitted during OrderMove:
// MoveHold = 0, MoveManeuver = 0, MoveRoam = X (default 24u).
func (w *World) movingLeash(u *Unit) float64 {
	if u.moveStance == MoveRoam {
		return w.gd.Units.EffectiveBaseLeash()
	}
	return 0
}

// isSpottedByTeam reports whether pos lies inside the Sight radius of any living friendly unit
// or structure belonging to team, OR inside any active friendly Radar complex sweep ring.
func (w *World) isSpottedByTeam(team int, pos vec.Vec2) bool {
	if team < 0 || team > 1 {
		return false
	}
	if w.isInsideFriendlyRadar(team, pos) {
		return true
	}
	for _, ally := range w.aliveTeam[team] {
		if ally == nil || ally.HP <= 0 || ally.Collapsed {
			continue
		}
		sight := w.gd.Units.Units[ally.TypeKey].Sight
		if sight <= 0 {
			continue
		}
		if ally.Pos.DistSq(pos) <= sight*sight {
			return true
		}
	}
	return false
}

// isUnitSpottedByTeam reports whether target is spotted by team, honoring reduced spotting
// range against robots concealed underneath living tree canopies while Radar penetrates canopy.
func (w *World) isUnitSpottedByTeam(team int, target *Unit) bool {
	if target == nil || team < 0 || team > 1 {
		return false
	}
	if w.isInsideFriendlyRadar(team, target.Pos) {
		return true
	}
	if !w.isRobotConcealed(target) {
		return w.isSpottedByTeam(team, target.Pos)
	}
	cov := w.gd.Weapons.EffectiveCover()
	for _, ally := range w.aliveTeam[team] {
		if ally == nil || ally.HP <= 0 || ally.Collapsed {
			continue
		}
		sight := w.gd.Units.Units[ally.TypeKey].Sight
		if sight <= 0 {
			continue
		}
		effSight := math.Max(cov.CanopyMinSpotDist, sight*cov.CanopySightMult)
		if ally.Pos.DistSq(target.Pos) <= effSight*effSight {
			return true
		}
	}
	return false
}

// assessSituation builds the deterministic SituationAwareness snapshot for u.
func (w *World) assessSituation(u *Unit, traits TacticalTraits, idleLeash, moveLeash float64) SituationAwareness {
	var sa SituationAwareness
	wDef, _, armed := w.unitWeaponDef(u)
	sa.CanFire = armed && !traits.Unarmed
	sa.CanAutoFire = sa.CanFire && u.fireStance == FireAtWill && !traits.ManualFireOnly

	anchor := u.Pos
	if u.hasGuardPos {
		anchor = u.guardPos
	}

	// 1. Under-attack awareness (last 4.5s = 135 ticks)
	if u.lastAttackedTick >= 0 && w.tick-u.lastAttackedTick <= 135 {
		sa.UnderAttack = true
		sa.AttackerPos = u.lastAttackerPos
		if u.lastAttackerID != 0 {
			if att, ok := w.units[u.lastAttackerID]; ok && att.Kind.IsAlive() && att.HP > 0 && att.Team != u.Team {
				sa.Attacker = att
				sa.AttackerPos = att.Pos
				if w.isUnitSpottedByTeam(u.Team, att) {
					sa.AttackerVisible = true
					if sa.CanFire {
						effR := w.effectiveWeaponRange(u, att)
						if u.Pos.Dist(att.Pos) <= effR || att.Pos.Dist(anchor) <= effR+idleLeash {
							sa.AttackerReachable = true
						}
					}
				}
			}
		}
	}

	// 2. Primary spotted threat within acquisition radius
	uDef := w.gd.Units.Units[u.TypeKey]
	if !w.disableCombat && (u.Team == 0 || u.Team == 1) {
		var searchR float64
		switch u.order.Kind {
		case OrderAttackMove, OrderPatrol:
			searchR = math.Max(wDef.Range+math.Max(idleLeash, 16.0), uDef.Sight*0.80)
		case OrderMove:
			if moveLeash > 0 {
				searchR = math.Max(wDef.Range+moveLeash, uDef.Sight*0.75)
			}
		case OrderNone:
			if idleLeash > 0 {
				searchR = math.Max(wDef.Range+idleLeash, uDef.Sight)
			} else if armed {
				searchR = wDef.Range + 2.0
			}
		}

		// Prefer current locked combat target if still valid and spotted
		if u.targetID != 0 {
			if tu, ok := w.units[u.targetID]; ok && tu.Kind.IsAlive() && tu.HP > 0 && tu.Team != u.Team {
				d := u.Pos.Dist(tu.Pos)
				effR := w.effectiveWeaponRange(u, tu)
				if d <= effR && (wDef.MinRange <= 0 || d >= wDef.MinRange) {
					sa.PrimaryThreat = tu
					sa.ThreatDist = d
					sa.ThreatEffRange = effR
					sa.ThreatInRange = true
					sa.ThreatHasLOF = w.hasClearLineOfFireToUnit(u, tu)
				}
			}
		}

		if sa.PrimaryThreat == nil && searchR > 0 {
			bestScore := -1e18
			var bestUnit *Unit
			var bestDist, bestEffR float64
			searchR2 := searchR * searchR
			for _, e := range w.aliveTeam[1-u.Team] {
				if e.ID == u.ID || e.HP <= 0 {
					continue
				}
				d2 := u.Pos.DistSq(e.Pos)
				if d2 > searchR2 {
					continue
				}
				if !w.isUnitSpottedByTeam(u.Team, e) {
					continue
				}
				d := math.Sqrt(d2)
				effR := w.effectiveWeaponRange(u, e)
				// When idle, ignore threats unreachable even from the edge of idleLeash (unless they are attacking us)
				if u.order.Kind == OrderNone && idleLeash > 0 && e.Pos.Dist(anchor) > effR+idleLeash && e != sa.Attacker {
					continue
				}
				sc := -d
				if e == sa.Attacker {
					sc += 25.0
				}
				if effR > 0 && d <= effR {
					sc += 18.0
				}
				if sc > bestScore {
					bestScore = sc
					bestUnit = e
					bestDist = d
					bestEffR = effR
				}
			}
			if bestUnit != nil {
				sa.PrimaryThreat = bestUnit
				sa.ThreatDist = bestDist
				sa.ThreatEffRange = bestEffR
				sa.ThreatInRange = armed && bestEffR > 0 && bestDist <= bestEffR && (wDef.MinRange <= 0 || bestDist >= wDef.MinRange)
				if armed && bestDist <= bestEffR+8.0 {
					sa.ThreatHasLOF = w.hasClearLineOfFireToUnit(u, bestUnit)
				}
			}
		}

		// If under attack by a visible attacker that wasn't already selected, ensure PrimaryThreat reflects it
		if sa.PrimaryThreat == nil && sa.Attacker != nil && sa.AttackerVisible {
			d := u.Pos.Dist(sa.Attacker.Pos)
			effR := w.effectiveWeaponRange(u, sa.Attacker)
			sa.PrimaryThreat = sa.Attacker
			sa.ThreatDist = d
			sa.ThreatEffRange = effR
			sa.ThreatInRange = armed && effR > 0 && d <= effR && (wDef.MinRange <= 0 || d >= wDef.MinRange)
			if armed && d <= effR+8.0 {
				sa.ThreatHasLOF = w.hasClearLineOfFireToUnit(u, sa.Attacker)
			}
		}

		// 3. Relative local combat strength (unit + nearby allies vs spotted enemies near threat)
		if sa.PrimaryThreat != nil {
			sa.RelativeStrength = w.evaluateRelativeStrength(u, sa.PrimaryThreat)
		}
	}

	// 4. Nearby unowned capturable flag within Idle Leash (only when idle & move stance allows)
	if u.order.Kind == OrderNone && idleLeash > 0 && !w.disableCombat && (u.Team == 0 || u.Team == 1) {
		if flagPos, flagID, ok := w.findReachableUnownedFlag(u, anchor, idleLeash); ok {
			sa.HasNearbyFlag = true
			sa.NearbyFlagPos = flagPos
			sa.NearbyFlagID = flagID
		}
	}

	// 5. Blocking a passing friendly vehicle (checked when idle, including MoveHold!)
	if u.order.Kind == OrderNone && (!u.hasTacticalGoal || u.tacticalGoalKind == BehaviorYielding) {
		if yieldPt, ok := w.detectBlockingFriendly(u); ok {
			sa.BlockingFriendly = true
			sa.YieldTarget = yieldPt
		}
	}

	return sa
}

// evaluateRelativeStrength compares local friendly combat power against spotted local enemy power.
func (w *World) evaluateRelativeStrength(u, threat *Unit) RelativeStrength {
	if u.Team < 0 || u.Team > 1 || threat == nil {
		return StrengthEven
	}
	const allySupportR = 24.0
	const enemyGroupR = 32.0
	allyR2 := allySupportR * allySupportR
	enemyR2 := enemyGroupR * enemyGroupR

	var friendlyPower, friendlyDPS float64
	for _, a := range w.aliveTeam[u.Team] {
		if a == nil || a.HP <= 0 || a.Kind != EntityVehicle {
			continue
		}
		if a.ID != u.ID && a.Pos.DistSq(u.Pos) > allyR2 {
			continue
		}
		dps := w.unitThreatDPS(a, threat)
		if a.ID == u.ID {
			friendlyDPS = dps
		}
		friendlyPower += dps * math.Sqrt(math.Max(20.0, a.HP)/100.0)
	}

	var enemyPower, enemyDPS float64
	for _, e := range w.aliveTeam[1-u.Team] {
		if e == nil || e.HP <= 0 {
			continue
		}
		if e.ID != threat.ID && e.Pos.DistSq(threat.Pos) > enemyR2 {
			continue
		}
		if !w.isUnitSpottedByTeam(u.Team, e) {
			continue
		}
		dps := w.unitThreatDPS(e, u)
		enemyDPS += dps
		enemyPower += dps * math.Sqrt(math.Max(20.0, e.HP)/100.0)
	}

	// Unarmed or unable to meaningfully scratch heavy armor (e.g. buggy MG vs Assault tank)
	if friendlyDPS <= 1.0 && enemyDPS >= 8.0 {
		return StrengthOverwhelming
	}
	if friendlyPower <= 0.1 && enemyPower > 0.1 {
		return StrengthOverwhelming
	}
	if enemyPower <= 0.1 {
		return StrengthAdvantage
	}
	ratio := friendlyPower / enemyPower
	switch {
	case ratio < 0.36:
		return StrengthOverwhelming
	case ratio < 0.74:
		return StrengthDisadvantage
	case ratio > 1.35:
		return StrengthAdvantage
	default:
		return StrengthEven
	}
}

func (w *World) findReachableUnownedFlag(u *Unit, anchor vec.Vec2, maxDist float64) (vec.Vec2, int, bool) {
	if w.ter == nil || w.nav == nil {
		return vec.Vec2{}, -1, false
	}
	ci := w.unitNavClass(u)
	ux, uy, okU := w.nav.NearestPassable(ci, u.Pos, 8)
	if !okU {
		return vec.Vec2{}, -1, false
	}
	maxD2 := maxDist * maxDist
	bestD2 := maxD2 + 1.0
	bestID := -1
	var bestPos vec.Vec2
	for _, sec := range w.ter.Meta.Sectors {
		if !sec.HasFlag || sec.HomePlayer >= 0 {
			continue
		}
		if w.SectorOwner(sec.ID) == u.Team {
			continue
		}
		d2 := anchor.DistSq(sec.FlagPos)
		if d2 > maxD2 {
			continue
		}
		fx, fy, okF := w.nav.NearestPassable(ci, sec.FlagPos, 6)
		if !okF || !w.nav.SameComponent(ci, ux, uy, fx, fy) {
			continue
		}
		if bestID < 0 || d2 < bestD2-1e-6 || (math.Abs(d2-bestD2) <= 1e-6 && sec.ID < bestID) {
			bestD2 = d2
			bestID = sec.ID
			bestPos = sec.FlagPos
		}
	}
	if bestID < 0 {
		return vec.Vec2{}, -1, false
	}
	return bestPos, bestID, true
}

// detectBlockingFriendly checks if a moving same-team vehicle is heading straight into stationary u
// and picks a short (3.5..5.0u) passable perpendicular step-aside spot to let it pass cleanly.
func (w *World) detectBlockingFriendly(u *Unit) (vec.Vec2, bool) {
	if w.nav == nil || u.Team < 0 || u.Team > 1 {
		return vec.Vec2{}, false
	}
	ci := w.unitNavClass(u)
	for _, oid := range w.order {
		if oid == u.ID {
			continue
		}
		o := w.units[oid]
		if !o.Kind.IsVehicle() || o.Team != u.Team || o.order.Kind == OrderNone {
			continue
		}
		// Require the ally to actually be trying to move toward us
		var allyDir vec.Vec2
		if o.Vel.LenSq() > 1.44 {
			allyDir = o.Vel.Norm()
		} else if len(o.waypoints) > 0 {
			d := o.waypoints[0].Sub(o.Pos)
			if d.LenSq() < 1.0 {
				continue
			}
			allyDir = d.Norm()
		} else {
			continue
		}
		rel := u.Pos.Sub(o.Pos) // vector from ally to us
		combR := u.Radius + o.Radius
		maxAhead := combR + 5.2
		ahead := rel.Dot(allyDir)
		if ahead <= 0.2 || ahead > maxAhead {
			continue
		}
		right := allyDir.Perp()
		lat := rel.Dot(right)
		if math.Abs(lat) > combR*0.95 {
			continue
		}
		// Pick the clearer perpendicular side away from the ally's path
		preferred := 1.0
		if lat < -0.05 {
			preferred = -1.0
		}
		stepDist := combR + 1.8
		for _, side := range [2]float64{preferred, -preferred} {
			cand := u.Pos.Add(right.Scale(side * stepDist))
			cx, cy := w.nav.WorldToCell(cand)
			if !w.nav.Passable(ci, cx, cy) {
				continue
			}
			if w.ter.SlopeAt(cand.X, cand.Y) > w.gd.Physics.MaxSlope*0.85 {
				continue
			}
			if !w.nav.HasLineOfSight(ci, u.Pos, cand) {
				continue
			}
			return cand, true
		}
	}
	return vec.Vec2{}, false
}
