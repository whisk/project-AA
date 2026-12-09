package sim

import (
	"math"

	"github.com/whisk/project-aa/sim/nav"
	"github.com/whisk/project-aa/sim/terrain"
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

	HasNearbyFlag  bool
	NearbyFlagPos  vec.Vec2
	NearbyFlagID   int

	BlockingFriendly bool
	YieldTarget      vec.Vec2
}

func (w *World) unitTacticalTraits(u *Unit) TacticalTraits {
	uDef := w.gd.Units.Units[u.TypeKey]
	unarmed := uDef.Weapon == ""
	return TacticalTraits{
		HeavyFrontArmor: uDef.DirectionalArmor,
		FreeStrafe:      !unarmed && uDef.IsSoftArmor(),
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
// or structure belonging to team (shared team vision).
func (w *World) isSpottedByTeam(team int, pos vec.Vec2) bool {
	if team < 0 || team > 1 {
		return false
	}
	for _, ally := range w.aliveTeam[team] {
		if ally == nil || ally.HP <= 0 {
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
				if w.isSpottedByTeam(u.Team, att.Pos) {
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
				if !w.isSpottedByTeam(u.Team, e.Pos) {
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
		if !w.isSpottedByTeam(u.Team, e.Pos) {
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
	ci := terrain.ClassIndex(w.unitClass(u))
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
	ci := terrain.ClassIndex(w.unitClass(u))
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

// stepUnitBehavior is the explicit Layer-3 tactical FSM executed once per tick for every mobile vehicle.
func (w *World) stepUnitBehavior(u *Unit) {
	if u.Airborne || u.Sinking {
		u.behavior = BehaviorIdle
		return
	}

	traits := w.unitTacticalTraits(u)
	idleLeash := w.idleLeash(u)
	moveLeash := w.movingLeash(u)
	sa := w.assessSituation(u, traits, idleLeash, moveLeash)

	switch u.order.Kind {
	case OrderNone:
		w.stepIdleBehavior(u, traits, sa, idleLeash)

	case OrderAttackUnit:
		w.stepAttackUnitBehavior(u, traits, sa)

	case OrderAttackGround:
		w.stepAttackGroundBehavior(u, traits)

	case OrderMove:
		w.stepMoveBehavior(u, sa, moveLeash)

	case OrderAttackMove, OrderPatrol:
		w.stepAttackMoveOrPatrolBehavior(u, traits, sa, idleLeash)
	}
}

// stepAttackUnitBehavior handles explicit CmdAttack orders (overrides HoldFire).
func (w *World) stepAttackUnitBehavior(u *Unit, traits TacticalTraits, sa SituationAwareness) {
	tu, ok := w.units[u.order.TargetUnitID]
	if !ok || !tu.Kind.IsAlive() || tu.HP <= 0 {
		w.advanceOrClearOrder(u)
		return
	}
	u.order.Target = tu.Pos
	wDef, _, _ := w.unitWeaponDef(u)
	dist := u.Pos.Dist(tu.Pos)

	// Artillery MinRange backoff
	if wDef.MinRange > 0 && dist < wDef.MinRange {
		u.behavior = BehaviorKiting
		w.stepKiteAway(u, tu.Pos, u.Pos, 0)
		return
	}

	effR := w.effectiveWeaponRange(u, tu)
	standoff := w.preferredStandoffRange(u, tu, effR)
	hasLOF := dist <= effR+8.0 && w.hasClearLineOfFireToUnit(u, tu)

	// Range advantage backoff: if we outrange this enemy and are inside/near its shorter range, reverse back while firing!
	if hasLOF && w.shouldBackOffToOutrange(u, tu, dist, effR) {
		if w.stepOutrangeBackoff(u, tu, u.Pos, 0, effR) {
			u.behavior = BehaviorKiting
			return
		}
	}

	if dist <= standoff && hasLOF {
		w.clearTacticalGoal(u)
		u.behavior = BehaviorEngaging
		w.stepCombatManeuver(u, tu, dist, effR, u.Pos, 0)
		return
	}
	// Within range but blocked by terrain/rock/wreck -> smart LOF sidestep
	if dist <= effR && !hasLOF && u.lofProbeCD == 0 && !u.hasTacticalGoal {
		if lofPt, okLOF := w.findClearLOFPosition(u, tu, u.Pos, 20.0); okLOF {
			u.tacticalGoal = lofPt
			u.hasTacticalGoal = true
			u.tacticalGoalKind = BehaviorRepositionLOF
			u.waypoints = u.waypoints[:0]
		}
	}
	if u.hasTacticalGoal && u.tacticalGoalKind == BehaviorRepositionLOF {
		u.behavior = BehaviorRepositionLOF
		if w.driveToGoal(u, u.tacticalGoal, driveOptions{allowDirectShort: true, allowReverse: true, hasThreat: true, threatPos: tu.Pos, stopRadius: 2.2}) {
			u.hasTacticalGoal = false
		}
		return
	}
	u.behavior = BehaviorPursuing
	w.driveToGoal(u, tu.Pos, driveOptions{isStrategic: true, repathDrift: 8.0})
}

// stepAttackGroundBehavior handles explicit CmdAttackGround orders.
func (w *World) stepAttackGroundBehavior(u *Unit, traits TacticalTraits) {
	wDef, _, armed := w.unitWeaponDef(u)
	if !armed {
		w.advanceOrClearOrder(u)
		return
	}
	tz := w.ter.HeightAt(u.order.Target.X, u.order.Target.Y)
	effR := w.effectiveGroundWeaponRange(u, tz)
	standoff := math.Max(u.Radius+4.0, effR*0.92)
	dist := u.Pos.Dist(u.order.Target)
	if dist <= standoff && dist >= wDef.MinRange {
		u.waypoints = u.waypoints[:0]
		u.behavior = BehaviorEngaging
		w.pivotFrontTowardThreat(u, u.order.Target, true)
		return
	}
	u.behavior = BehaviorTransit
	w.driveToGoal(u, u.order.Target, driveOptions{isStrategic: true})
}

// stepMoveBehavior handles OrderMove: strategic priority is reaching the destination without stopping.
// On MoveRoam (Moving Leash = X), the unit may weave closer to weaker enemies or further from stronger
// or firing enemies within X of its corridor while still advancing toward the destination.
func (w *World) stepMoveBehavior(u *Unit, sa SituationAwareness, moveLeash float64) {
	hasQueuedNext := len(u.orderQueue) > 0
	onUnownedFlag := false
	flagPad := 0.5
	if hasQueuedNext {
		flagPad = 2.5
	}
	if _, _, ok := w.unownedFlagAtPoint(u.Team, u.order.Target, flagPad); ok {
		onUnownedFlag = true
	}

	opts := driveOptions{
		isStrategic:   true,
		passThrough:   hasQueuedNext && !onUnownedFlag,
		onUnownedFlag: onUnownedFlag,
	}

	// Moving Leash bias (only active on MoveRoam, movingLeash == X)
	if moveLeash > 0 && sa.PrimaryThreat != nil && !onUnownedFlag {
		delta := sa.PrimaryThreat.Pos.Sub(u.Pos)
		if delta.LenSq() > 1.0 {
			toEnemy := delta.Norm()
			opts.movingLeash = moveLeash
			if sa.UnderAttack || sa.RelativeStrength >= StrengthDisadvantage || !sa.CanAutoFire {
				// Weave away from stronger or actively firing enemy
				opts.biasDir = toEnemy.Neg()
				opts.biasStrength = 0.72
			} else if sa.CanAutoFire && sa.RelativeStrength == StrengthAdvantage {
				// Weave closer to weaker enemy for a passing attack, without stepping into a shorter-range enemy's fire
				enemyR := w.effectiveWeaponRange(sa.PrimaryThreat, u)
				if enemyR <= 0 || sa.ThreatEffRange <= enemyR+2.5 || sa.ThreatDist > enemyR+6.0 {
					opts.biasDir = toEnemy
					opts.biasStrength = 0.68
				}
			}
		}
	}

	u.behavior = BehaviorTransit
	if w.driveToGoal(u, u.order.Target, opts) {
		if onUnownedFlag {
			u.behavior = BehaviorCapturing
			if tp, ok := w.activeThreatPosForUnit(u); ok {
				w.pivotFrontTowardThreat(u, tp, true)
			} else {
				w.phys.ClearDrive(u.BodyID)
			}
			u.stuckTicks = 0
			u.progressPos = u.Pos
			return
		}
		w.advanceOrClearOrder(u)
	}
}

// stepAttackMoveOrPatrolBehavior handles OrderAttackMove and OrderPatrol uniformly:
// engages enemies within weaponRange + leash even if stronger (unless critically overwhelmed),
// sidesteps blocked LOF, honors HoldFire, and resumes the route/loop once clear.
func (w *World) stepAttackMoveOrPatrolBehavior(u *Unit, traits TacticalTraits, sa SituationAwareness, idleLeash float64) {
	wDef, _, armed := w.unitWeaponDef(u)
	isPatrol := u.order.Kind == OrderPatrol
	hasQueuedNext := len(u.orderQueue) > 0 || isPatrol

	// 1. Artillery MinRange backoff
	if armed && wDef.MinRange > 0 {
		if closeEnemy := w.findEnemyInsideMinRange(u, wDef.MinRange); closeEnemy != nil {
			u.behavior = BehaviorKiting
			w.stepKiteAway(u, closeEnemy.Pos, u.Pos, 0)
			return
		}
	}

	engageLeash := math.Max(idleLeash, 16.0)

	// 2. Active engagement when FireStance allows auto-fire and a spotted threat is within range + leash
	if sa.CanAutoFire && sa.PrimaryThreat != nil {
		// Really bad overwhelming situation under heavy fire -> brief survival kite
		reallyBad := sa.UnderAttack && sa.RelativeStrength == StrengthOverwhelming &&
			(!sa.ThreatInRange || traits.StationaryFire || traits.FreeStrafe)
		if reallyBad && idleLeash > 0 {
			u.behavior = BehaviorKiting
			w.stepKiteAway(u, sa.PrimaryThreat.Pos, u.Pos, idleLeash)
			return
		}

		standoff := w.preferredStandoffRange(u, sa.PrimaryThreat, sa.ThreatEffRange)

		// Range advantage backoff: reverse back outside a shorter-range enemy's weapon range while firing
		if sa.ThreatInRange && sa.ThreatHasLOF && w.shouldBackOffToOutrange(u, sa.PrimaryThreat, sa.ThreatDist, sa.ThreatEffRange) {
			if w.stepOutrangeBackoff(u, sa.PrimaryThreat, u.Pos, 0, sa.ThreatEffRange) {
				u.behavior = BehaviorKiting
				return
			}
		}

		// In range with clear LOF -> engage (with tank combat maneuvering when fighting armed foes)!
		if sa.ThreatInRange && sa.ThreatHasLOF && sa.ThreatDist <= standoff {
			w.clearTacticalGoal(u)
			u.behavior = BehaviorEngaging
			w.stepCombatManeuver(u, sa.PrimaryThreat, sa.ThreatDist, sa.ThreatEffRange, u.Pos, 0)
			return
		}

		// In/near range but blocked by terrain/rock/wreck -> sidestep for clear LOF!
		if sa.ThreatDist <= sa.ThreatEffRange+8.0 && !sa.ThreatHasLOF {
			if u.hasTacticalGoal && u.tacticalGoalKind == BehaviorRepositionLOF {
				u.behavior = BehaviorRepositionLOF
				if w.driveToGoal(u, u.tacticalGoal, driveOptions{allowDirectShort: true, allowReverse: true, hasThreat: true, threatPos: sa.PrimaryThreat.Pos, stopRadius: 2.2}) {
					u.hasTacticalGoal = false
				}
				return
			}
			if u.lofProbeCD == 0 {
				if lofPt, ok := w.findClearLOFPosition(u, sa.PrimaryThreat, u.Pos, engageLeash); ok {
					u.tacticalGoal = lofPt
					u.hasTacticalGoal = true
					u.tacticalGoalKind = BehaviorRepositionLOF
					u.waypoints = u.waypoints[:0]
					u.behavior = BehaviorRepositionLOF
					w.driveToGoal(u, lofPt, driveOptions{allowDirectShort: true, allowReverse: true, hasThreat: true, threatPos: sa.PrimaryThreat.Pos, stopRadius: 2.2})
					return
				}
			}
		}

		// Out of standoff range yet within weaponRange + engageLeash -> pursue enemy via unified HPA*!
		if sa.ThreatDist > standoff && sa.ThreatDist <= sa.ThreatEffRange+engageLeash {
			u.behavior = BehaviorPursuing
			u.tacticalGoal = sa.PrimaryThreat.Pos
			u.hasTacticalGoal = true
			u.tacticalGoalKind = BehaviorPursuing
			w.driveToGoal(u, sa.PrimaryThreat.Pos, driveOptions{allowDirectShort: true, repathDrift: 7.0})
			return
		}
	}

	// Clear any completed tactical detour before resuming strategic leg
	if u.hasTacticalGoal {
		w.clearTacticalGoal(u)
	}

	onUnownedFlag := false
	if !isPatrol {
		flagPad := 0.5
		if hasQueuedNext {
			flagPad = 2.5
		}
		if _, _, ok := w.unownedFlagAtPoint(u.Team, u.order.Target, flagPad); ok {
			onUnownedFlag = true
		}
	}

	opts := driveOptions{
		isStrategic:   true,
		passThrough:   hasQueuedNext && !onUnownedFlag,
		onUnownedFlag: onUnownedFlag,
	}
	u.behavior = BehaviorTransit
	if w.driveToGoal(u, u.order.Target, opts) {
		if onUnownedFlag {
			u.behavior = BehaviorCapturing
			if tp, ok := w.activeThreatPosForUnit(u); ok {
				w.pivotFrontTowardThreat(u, tp, true)
			} else {
				w.phys.ClearDrive(u.BodyID)
			}
			u.stuckTicks = 0
			u.progressPos = u.Pos
			return
		}
		w.advanceOrClearOrder(u)
	}
}

// stepIdleBehavior drives autonomous Situation-Awareness behaviors for idle (OrderNone) vehicles:
//   - All stances (including MoveHold): briefly yield to passing friendlies, then return to guardPos.
//   - MoveHold (idleLeash = 0): strictly stationary & locked facing otherwise.
//   - MoveManeuver (idleLeash = X) & MoveRoam (idleLeash = 2X):
//       1. Artillery MinRange backoff
//       2. Unseen / out-of-reach attacker evasion (BehaviorKiting within idleLeash)
//       3. Visible threat: engage / LOF sidestep / pursue within idleLeash if able to fight,
//          otherwise BehaviorKiting (unarmed, HoldFire, non-firing artillery, or overwhelmed)
//       4. Capture nearby unowned flag inside idleLeash, then return to guardPos
//       5. Return to guardPos via unified HPA* once excursion finishes
func (w *World) stepIdleBehavior(u *Unit, traits TacticalTraits, sa SituationAwareness, idleLeash float64) {
	if !u.hasGuardPos {
		u.guardPos = u.Pos
		u.hasGuardPos = true
	}
	anchor := u.guardPos

	// Preserve manual SetUnitDrive in combat-disabled physics sandboxes unless actively yielding.
	if w.disableCombat {
		if !u.hasTacticalGoal && sa.BlockingFriendly {
			u.tacticalGoal = sa.YieldTarget
			u.hasTacticalGoal = true
			u.tacticalGoalKind = BehaviorYielding
			u.excursionActive = true
			u.yieldTimer = 24
		}
		if u.hasTacticalGoal && u.tacticalGoalKind == BehaviorYielding {
			w.stepYielding(u)
			return
		}
		if u.excursionActive && u.Pos.Dist(anchor) > 2.2 {
			u.behavior = BehaviorReturning
			u.idleDriveActive = true
			if w.driveToGoal(u, anchor, driveOptions{allowDirectShort: true, stopRadius: 2.2}) {
				u.excursionActive = false
				u.behavior = BehaviorIdle
				w.phys.ClearDrive(u.BodyID)
				u.idleDriveActive = false
			}
			return
		}
		u.behavior = BehaviorIdle
		return
	}

	// 1. Polite friendly yielding (works across ALL stances, including MoveHold!)
	if u.hasTacticalGoal && u.tacticalGoalKind == BehaviorYielding {
		w.stepYielding(u)
		return
	}
	if !u.hasTacticalGoal && !sa.UnderAttack && (sa.PrimaryThreat == nil || !sa.ThreatInRange) && sa.BlockingFriendly {
		u.tacticalGoal = sa.YieldTarget
		u.hasTacticalGoal = true
		u.tacticalGoalKind = BehaviorYielding
		u.excursionActive = true
		u.yieldTimer = 24
		u.waypoints = u.waypoints[:0]
		w.stepYielding(u)
		return
	}

	// 2. MoveHold (Idle Leash = 0): return to guardPos only after a polite yield; otherwise stay strictly put
	if u.moveStance == MoveHold {
		if u.excursionActive && u.Pos.Dist(anchor) > 2.2 {
			u.behavior = BehaviorReturning
			u.idleDriveActive = true
			if w.driveToGoal(u, anchor, driveOptions{allowDirectShort: true, stopRadius: 2.2}) {
				u.excursionActive = false
				u.behavior = BehaviorIdle
				w.phys.ClearDrive(u.BodyID)
				u.idleDriveActive = false
			}
			return
		}
		u.excursionActive = false
		if u.targetID != 0 {
			u.behavior = BehaviorEngaging
		} else {
			u.behavior = BehaviorIdle
		}
		if u.idleDriveActive {
			w.phys.ClearDrive(u.BodyID)
			u.idleDriveActive = false
		}
		return
	}

	// 3. Artillery MinRange retreat
	wDef, _, armed := w.unitWeaponDef(u)
	if armed && wDef.MinRange > 0 {
		if closeEnemy := w.findEnemyInsideMinRange(u, wDef.MinRange); closeEnemy != nil {
			u.behavior = BehaviorKiting
			u.excursionActive = true
			u.idleDriveActive = true
			w.stepKiteAway(u, closeEnemy.Pos, anchor, idleLeash)
			return
		}
	}

	// 4. Under attack from an invisible OR out-of-reach enemy (e.g. distant artillery):
	//    evade/reposition within Idle Leash via BehaviorKiting to break bracketing!
	if sa.UnderAttack && (!sa.AttackerVisible || !sa.AttackerReachable) {
		u.excursionActive = true
		u.idleDriveActive = true
		u.behavior = BehaviorKiting
		if u.hasTacticalGoal && u.tacticalGoalKind == BehaviorKiting {
			if w.driveToGoal(u, u.tacticalGoal, driveOptions{allowDirectShort: true, allowReverse: true, hasThreat: true, threatPos: sa.AttackerPos, stopRadius: 2.4}) {
				u.hasTacticalGoal = false
				u.kiteProbeCD = 25
			}
			return
		}
		if u.kiteProbeCD == 0 {
			if evPt, ok := w.findKitePosition(u, sa.AttackerPos, anchor, idleLeash, true); ok {
				u.tacticalGoal = evPt
				u.hasTacticalGoal = true
				u.tacticalGoalKind = BehaviorKiting
				u.waypoints = u.waypoints[:0]
				w.driveToGoal(u, evPt, driveOptions{allowDirectShort: true, allowReverse: true, hasThreat: true, threatPos: sa.AttackerPos, stopRadius: 2.4})
				return
			}
		}
		// Keep pivoting toward incoming fire direction while waiting on probe cooldown
		if sa.AttackerPos.X != 0 || sa.AttackerPos.Y != 0 {
			w.pivotFrontTowardThreat(u, sa.AttackerPos, false)
		}
		return
	}

	// 5. Continue an active LOF sidestep cleanly across probe cooldown ticks until LOF clears or arrived
	if u.hasTacticalGoal && u.tacticalGoalKind == BehaviorRepositionLOF {
		if sa.PrimaryThreat != nil && sa.ThreatInRange && sa.ThreatHasLOF {
			w.clearTacticalGoal(u)
		} else {
			u.behavior = BehaviorRepositionLOF
			u.idleDriveActive = true
			opts := driveOptions{allowDirectShort: true, allowReverse: true, stopRadius: 2.2}
			if sa.PrimaryThreat != nil {
				opts.hasThreat = true
				opts.threatPos = sa.PrimaryThreat.Pos
			}
			if w.driveToGoal(u, u.tacticalGoal, opts) {
				w.clearTacticalGoal(u)
			}
			return
		}
	}

	// 6. Visible threat handling (engage, sidestep LOF, pursue within Idle Leash, or kite)
	if sa.PrimaryThreat != nil {
		// Determine whether this unit can and should fight back vs kite/evade:
		//   - Unarmed or HoldFire -> cannot auto-fight -> kite if under attack
		//   - StationaryFire (artillery) -> stays still if able to fire back; backs off if under attack & NOT able to shoot back
		//   - Overwhelming local odds while under attack -> kite within leash
		canFight := sa.CanAutoFire
		if traits.StationaryFire && sa.UnderAttack && (!sa.ThreatInRange || !sa.ThreatHasLOF) {
			canFight = false
		}
		if sa.UnderAttack && sa.RelativeStrength == StrengthOverwhelming {
			canFight = false
		}

		if !canFight {
			if sa.UnderAttack {
				u.excursionActive = true
				u.idleDriveActive = true
				u.behavior = BehaviorKiting
				w.stepKiteAway(u, sa.PrimaryThreat.Pos, anchor, idleLeash)
				return
			}
		} else {
			// 6a. In range with clear LOF -> reverse if outranging a too-close shorter-range enemy,
			//     otherwise engage (with tank combat maneuvering inside Idle Leash)!
			standoff := w.preferredStandoffRange(u, sa.PrimaryThreat, sa.ThreatEffRange)
			if sa.ThreatInRange && sa.ThreatHasLOF {
				if w.shouldBackOffToOutrange(u, sa.PrimaryThreat, sa.ThreatDist, sa.ThreatEffRange) {
					if w.stepOutrangeBackoff(u, sa.PrimaryThreat, anchor, idleLeash, sa.ThreatEffRange) {
						u.excursionActive = true
						u.idleDriveActive = true
						u.behavior = BehaviorKiting
						return
					}
				}
				w.clearTacticalGoal(u)
				u.behavior = BehaviorEngaging
				u.idleDriveActive = true
				w.stepCombatManeuver(u, sa.PrimaryThreat, sa.ThreatDist, sa.ThreatEffRange, anchor, idleLeash)
				return
			}

			// 6b. In/near range but LOF blocked -> smart lateral/high-ground sidestep within Idle Leash
			if sa.ThreatDist <= sa.ThreatEffRange+8.0 && !sa.ThreatHasLOF {
				if u.lofProbeCD == 0 {
					if lofPt, ok := w.findClearLOFPosition(u, sa.PrimaryThreat, anchor, idleLeash); ok {
						u.tacticalGoal = lofPt
						u.hasTacticalGoal = true
						u.tacticalGoalKind = BehaviorRepositionLOF
						u.excursionActive = true
						u.idleDriveActive = true
						u.waypoints = u.waypoints[:0]
						u.behavior = BehaviorRepositionLOF
						w.driveToGoal(u, lofPt, driveOptions{allowDirectShort: true, allowReverse: true, hasThreat: true, threatPos: sa.PrimaryThreat.Pos, stopRadius: 2.2})
						return
					}
				}
			}

			// 6c. Enemy outside standoff range -> advance up to Idle Leash boundary via unified HPA*,
			//     stopping at preferredStandoffRange (never stepping into a shorter-range enemy's fire),
			//     and never chasing overwhelming threats or armored targets with anti-soft weapons.
			tDef := w.gd.Units.Units[sa.PrimaryThreat.TypeKey]
			ineffectiveAgainstArmor := wDef.ArmoredMult > 0 && wDef.ArmoredMult <= 0.25 && !tDef.IsSoftArmor()
			if sa.ThreatDist > standoff && sa.RelativeStrength != StrengthOverwhelming && !ineffectiveAgainstArmor {
				goal, canAdvance := w.computeLeashedPursuitGoal(u, sa.PrimaryThreat.Pos, anchor, idleLeash, sa.ThreatEffRange, standoff)
				if canAdvance {
					u.excursionActive = true
					u.idleDriveActive = true
					u.tacticalGoal = goal
					u.hasTacticalGoal = true
					u.tacticalGoalKind = BehaviorPursuing
					u.behavior = BehaviorPursuing
					w.driveToGoal(u, goal, driveOptions{allowDirectShort: true, repathDrift: 5.0, stopRadius: 2.4})
					return
				}
			}
		}
	}

	// 7. Close unowned flag inside Idle Leash -> capture it, then return to guardPos!
	if sa.HasNearbyFlag && !sa.UnderAttack {
		u.excursionActive = true
		u.idleDriveActive = true
		u.tacticalGoal = sa.NearbyFlagPos
		u.hasTacticalGoal = true
		u.tacticalGoalKind = BehaviorCapturing
		u.behavior = BehaviorCapturing
		arrived := w.driveToGoal(u, sa.NearbyFlagPos, driveOptions{
			allowDirectShort: true,
			onUnownedFlag:    true,
			stopRadius:       math.Max(1.8, w.flagCaptureRadius()*0.72),
		})
		if arrived {
			if tp, ok := w.activeThreatPosForUnit(u); ok {
				w.pivotFrontTowardThreat(u, tp, true)
			} else {
				w.phys.ClearDrive(u.BodyID)
			}
		}
		return
	}

	// Clear stale tactical excursion target (e.g. flag just flipped or pursued enemy died)
	if u.hasTacticalGoal && u.tacticalGoalKind != BehaviorReturning {
		w.clearTacticalGoal(u)
	}

	// 8. Calmly return to guardPos via unified HPA* once out of combat after an autonomous excursion
	if u.excursionActive && u.Pos.Dist(anchor) > 4.0 && !sa.UnderAttack {
		// Brief 2s settle after combat; immediate return after flag capture or yield
		if w.tick-u.lastAttackedTick > 60 {
			u.behavior = BehaviorReturning
			u.tacticalGoal = anchor
			u.hasTacticalGoal = true
			u.tacticalGoalKind = BehaviorReturning
			u.idleDriveActive = true
			if w.driveToGoal(u, anchor, driveOptions{allowDirectShort: true, stopRadius: 3.2}) {
				w.clearTacticalGoal(u)
				u.excursionActive = false
				u.behavior = BehaviorIdle
				w.phys.ClearDrive(u.BodyID)
				u.idleDriveActive = false
			}
			return
		}
	}

	// 9. Idle at post: pivot front armor toward any recent attacker; otherwise rest cleanly
	if tp, ok := w.activeThreatPosForUnit(u); ok {
		u.behavior = BehaviorIdle
		u.idleDriveActive = true
		w.pivotFrontTowardThreat(u, tp, false)
		return
	}
	u.behavior = BehaviorIdle
	if u.idleDriveActive {
		w.phys.ClearDrive(u.BodyID)
		u.idleDriveActive = false
	}
}

func (w *World) stepYielding(u *Unit) {
	u.behavior = BehaviorYielding
	u.idleDriveActive = true
	if w.driveToGoal(u, u.tacticalGoal, driveOptions{allowDirectShort: true, stopRadius: 1.6}) {
		w.phys.ClearDrive(u.BodyID)
		if u.yieldTimer > 0 {
			u.yieldTimer--
			return
		}
		w.clearTacticalGoal(u)
	}
}

// stepKiteAway drives u to a safe passable position away from threatPos (within leash of anchor
// when leash > 0), using the unified locomotion pipeline.
func (w *World) stepKiteAway(u *Unit, threatPos, anchor vec.Vec2, leash float64) {
	if u.hasTacticalGoal && u.tacticalGoalKind == BehaviorKiting {
		if w.driveToGoal(u, u.tacticalGoal, driveOptions{allowDirectShort: true, allowReverse: true, hasThreat: true, threatPos: threatPos, stopRadius: 2.2}) {
			u.hasTacticalGoal = false
			u.kiteProbeCD = 15
		}
		return
	}
	if u.kiteProbeCD == 0 {
		if pt, ok := w.findKitePosition(u, threatPos, anchor, leash, false); ok {
			u.tacticalGoal = pt
			u.hasTacticalGoal = true
			u.tacticalGoalKind = BehaviorKiting
			u.waypoints = u.waypoints[:0]
			w.driveToGoal(u, pt, driveOptions{allowDirectShort: true, allowReverse: true, hasThreat: true, threatPos: threatPos, stopRadius: 2.2})
			return
		}
	}
	// Fallback direct safe retreat if no ring candidate fit
	uDef := w.gd.Units.Units[u.TypeKey]
	ci := terrain.ClassIndex(w.unitClass(u))
	away := u.Pos.Sub(threatPos)
	if away.LenSq() < 1e-4 {
		away = vec.FromAngle(u.Angle + math.Pi)
	} else {
		away = away.Norm()
	}
	subj := w.navSubject(u, ci, false)
	desiredHeading := nav.GuardCliffHeading(w.ter, w.nav, subj, away.Angle(), w.trafficActors)
	if leash > 0 && u.Pos.Add(vec.FromAngle(desiredHeading).Scale(3.0)).Dist(anchor) > leash+1.5 {
		w.phys.ClearDrive(u.BodyID)
		return
	}
	angErr := math.Abs(nav.WrapAngle(desiredHeading - u.Angle))
	if angErr > 2.0 && w.isRearReverseSafe(u, ci, u.Radius+1.8) {
		w.phys.SetDrive(u.BodyID, -uDef.Speed*0.80, u.Angle)
		return
	}
	spd := uDef.Speed
	if angErr > 1.0 {
		spd *= 0.45
	}
	w.phys.SetDrive(u.BodyID, spd, desiredHeading)
}

// findKitePosition chooses a deterministic passable cell inside maxLeash of anchor (if maxLeash > 0)
// that moves away from threatPos (or shifts laterally/away to break unseen artillery zeroing-in).
func (w *World) findKitePosition(u *Unit, threatPos, anchor vec.Vec2, maxLeash float64, unseenShift bool) (vec.Vec2, bool) {
	if w.nav == nil || w.ter == nil {
		return vec.Vec2{}, false
	}
	u.kiteProbeCD = 22
	ci := terrain.ClassIndex(w.unitClass(u))
	ux, uy, okU := w.nav.NearestPassable(ci, u.Pos, 8)
	if !okU {
		return vec.Vec2{}, false
	}

	away := u.Pos.Sub(threatPos)
	var baseAng float64
	if away.LenSq() > 1.0 {
		baseAng = away.Angle()
	} else {
		baseAng = u.Angle + math.Pi
	}

	// For unseen artillery shelling, emphasize lateral shifts (>8u from current zero-in spot)
	// while staying comfortably inside Idle Leash.
	var angOffsets [7]float64
	if unseenShift {
		angOffsets = [7]float64{math.Pi * 0.5, -math.Pi * 0.5, math.Pi * 0.25, -math.Pi * 0.25, 0, math.Pi * 0.75, -math.Pi * 0.75}
	} else {
		angOffsets = [7]float64{0, 0.45, -0.45, 0.95, -0.95, 1.45, -1.45}
	}
	radii := [3]float64{10.0, 16.0, 22.0}
	if maxLeash > 0 && maxLeash < 16.0 {
		radii = [3]float64{maxLeash * 0.5, maxLeash * 0.8, maxLeash * 0.95}
	}

	bestScore := -1e9
	var bestPt vec.Vec2
	found := false
	curThreatDist := u.Pos.Dist(threatPos)
	for _, rad := range radii {
		if maxLeash > 0 && rad > maxLeash*1.6 {
			continue
		}
		for _, off := range angOffsets {
			cand := u.Pos.Add(vec.FromAngle(baseAng + off).Scale(rad))
			if maxLeash > 0 && cand.Dist(anchor) > maxLeash {
				continue
			}
			cx, cy := w.nav.WorldToCell(cand)
			if !w.nav.Passable(ci, cx, cy) || !w.nav.SameComponent(ci, ux, uy, cx, cy) {
				continue
			}
			cellPt := w.nav.CellCenter(cx, cy)
			if maxLeash > 0 && cellPt.Dist(anchor) > maxLeash {
				continue
			}
			if w.ter.SlopeAt(cellPt.X, cellPt.Y) > w.gd.Physics.MaxSlope*0.82 {
				continue
			}
			moveD := u.Pos.Dist(cellPt)
			if moveD < 6.0 {
				continue
			}
			idx := cy*w.nav.Cols + cx
			clr := math.Min(10.0, float64(w.nav.Clearance[ci][idx]))
			gain := cellPt.Dist(threatPos) - curThreatDist
			var score float64
			if unseenShift {
				// Prioritize breaking out of artillery zero-in tolerance (>4u) + safe clearance
				score = math.Min(moveD, 16.0)*1.4 + gain*0.35 + clr*0.4
			} else {
				score = gain*1.5 + clr*0.35 - moveD*0.15
			}
			if score > bestScore {
				bestScore = score
				bestPt = cellPt
				found = true
			}
		}
	}
	return bestPt, found
}

// preferredStandoffRange computes the ideal firing distance against enemy:
// if u outranges an armed enemy, hold comfortably outside the enemy's firing range yet inside u's own range.
func (w *World) preferredStandoffRange(u, enemy *Unit, myEffRange float64) float64 {
	minStandoff := u.Radius + enemy.Radius + 4.5
	if myEffRange <= minStandoff {
		return minStandoff
	}
	base := myEffRange * 0.90
	enemyR := w.effectiveWeaponRange(enemy, u)
	if enemyR > 0 && myEffRange > enemyR+2.0 {
		safeMin := enemyR + 4.0
		safeMax := myEffRange * 0.965
		if safeMin >= safeMax {
			// Tight range advantage (e.g. heavy_tank 96u vs gun_turret 90u): hug the safe band outside enemyR
			return math.Min(myEffRange-1.2, enemyR+math.Max(2.0, (myEffRange-enemyR)*0.55))
		}
		sweet := safeMin + (safeMax-safeMin)*0.55
		if sweet > base {
			return sweet
		}
	}
	return base
}

// enemyDealsMeaningfulDamage reports whether enemy's weapon poses a real damage threat to u
// (filtering out e.g. anti-soft buggy MGs barely scratching armored tanks).
func (w *World) enemyDealsMeaningfulDamage(u, enemy *Unit) bool {
	if enemy == nil {
		return false
	}
	uDef := w.gd.Units.Units[u.TypeKey]
	eWDef, _, eArmed := w.unitWeaponDef(enemy)
	if !eArmed {
		return false
	}
	if eWDef.ArmoredMult > 0 && eWDef.ArmoredMult <= 0.25 && !uDef.IsSoftArmor() {
		return false
	}
	enemyDPS := w.unitThreatDPS(enemy, u)
	if enemyDPS < 8.0 {
		return false
	}
	if u.MaxHP > 0 && enemyDPS/u.MaxHP < 0.03 {
		return false
	}
	return true
}

// shouldBackOffToOutrange reports whether u outranges an armed enemy and is currently inside (or right at)
// the enemy's shorter weapon range, so u should reverse back to exploit its range advantage.
// Skipped if the enemy deals too little damage, is too fast to outrun, or is relatively very weak.
func (w *World) shouldBackOffToOutrange(u, enemy *Unit, dist, myEffRange float64) bool {
	if enemy == nil || u.moveStance == MoveHold {
		return false
	}
	traits := w.unitTacticalTraits(u)
	if traits.StationaryFire {
		return false
	}
	enemyR := w.effectiveWeaponRange(enemy, u)
	if enemyR <= 0 || myEffRange <= enemyR+2.5 {
		return false
	}
	margin := math.Min(3.5, (myEffRange-enemyR)*0.45)
	if dist >= enemyR+margin {
		return false
	}

	// 1. Don't back off from enemies that deal negligible damage to us (e.g. buggy MG vs armored tank)
	if !w.enemyDealsMeaningfulDamage(u, enemy) {
		return false
	}

	// 2. Don't try to reverse-kite an enemy significantly faster than us (it will just run us down)
	uDef := w.gd.Units.Units[u.TypeKey]
	eDef := w.gd.Units.Units[enemy.TypeKey]
	if !eDef.Static && eDef.Speed > uDef.Speed*1.25 {
		return false
	}

	// 3. Don't back off from a relatively very weak enemy or one nearly dead (finish it off!)
	if myWDef, _, myArmed := w.unitWeaponDef(u); myArmed {
		if enemy.HP <= w.expectedShotDamage(u, myWDef, enemy)*1.15 {
			return false
		}
		myPower := w.unitThreatDPS(u, enemy) * math.Sqrt(math.Max(20.0, u.HP)/100.0)
		enemyPower := w.unitThreatDPS(enemy, u) * math.Sqrt(math.Max(20.0, enemy.HP)/100.0)
		if enemyPower <= 0.1 || myPower > enemyPower*2.8 {
			return false
		}
	}
	return true
}

// stepOutrangeBackoff reverses u cleanly away from a shorter-range enemy while keeping frontal armor
// facing the threat and respecting terrain safety, friendly spacing, weapon range, and leash bounds.
func (w *World) stepOutrangeBackoff(u, enemy *Unit, anchor vec.Vec2, leash, myEffRange float64) bool {
	if w.nav == nil || w.ter == nil || u.Airborne || u.Sinking {
		return false
	}
	uDef := w.gd.Units.Units[u.TypeKey]
	ci := terrain.ClassIndex(w.unitClass(u))
	toEnemy := enemy.Pos.Sub(u.Pos)
	if toEnemy.LenSq() < 1.0 {
		return false
	}
	if u.Pos.Dist(enemy.Pos) >= myEffRange*0.965 {
		return false
	}
	threatAng := w.preferredFrontFacingAngle(u, enemy.Pos)
	// Try straight back first, then slightly angled left/right to skirt obstacles cleanly while keeping front armor forward
	for _, off := range [3]float64{0, 0.30, -0.30} {
		hullAng := nav.WrapAngle(threatAng + off)
		backDir := vec.FromAngle(hullAng).Neg()
		probe := u.Pos.Add(backDir.Scale(u.Radius + 4.2))
		if leash > 0 && probe.Dist(anchor) > leash {
			continue
		}
		if !w.isCombatStepSafe(u, ci, probe, true) {
			continue
		}
		w.phys.SetDrive(u.BodyID, -uDef.Speed, hullAng)
		return true
	}
	return false
}

// preferredFrontFacingAngle returns the hull heading that keeps primaryTargetPos strictly inside
// u's 150° (±75°) frontal armor arc while gently biasing within that angular slack toward any
// secondary armed enemies nearby on the same side (never pulling the nose off the primary target).
func (w *World) preferredFrontFacingAngle(u *Unit, primaryTargetPos vec.Vec2) float64 {
	toPrimary := primaryTargetPos.Sub(u.Pos)
	if toPrimary.LenSq() < 1.0 {
		return u.Angle
	}
	primaryAng := toPrimary.Angle()
	if !w.gd.Units.Units[u.TypeKey].DirectionalArmor || (u.Team != 0 && u.Team != 1) {
		return primaryAng
	}
	frontHalfRad := 0.5 * w.gd.Weapons.FacingArmor.EffectiveFrontDeg() * math.Pi / 180.0
	maxSlack := math.Max(0.25, frontHalfRad-0.23) // ~62° slack keeps primary comfortably inside ±75° front arc

	sum := toPrimary.Norm().Scale(1.35)
	for _, e := range w.aliveTeam[1-u.Team] {
		if e == nil || e.HP <= 0 || e.Pos.DistSq(primaryTargetPos) < 4.0 {
			continue
		}
		eR := w.effectiveWeaponRange(e, u)
		if eR <= 0 {
			continue
		}
		d := u.Pos.Dist(e.Pos)
		if d > eR+16.0 || d < 1.0 {
			continue
		}
		if !w.isSpottedByTeam(u.Team, e.Pos) {
			continue
		}
		relAng := math.Abs(nav.WrapAngle(e.Pos.Sub(u.Pos).Angle() - primaryAng))
		// Ignore opposite-side pincer enemies (> 125 deg) so two enemies on opposite flanks never cause oscillation
		if relAng > 2.18 {
			continue
		}
		wgt := vec.Clamp(w.unitThreatDPS(e, u)/30.0, 0.15, 1.0)
		sum = sum.Add(e.Pos.Sub(u.Pos).Scale(wgt / d))
	}
	if sum.LenSq() < 1e-4 {
		return primaryAng
	}
	offset := vec.Clamp(nav.WrapAngle(sum.Angle()-primaryAng), -maxSlack, maxSlack)
	return nav.WrapAngle(primaryAng + offset)
}

// stepCombatManeuver runs periodic tactical repositioning for engaged mobile combat units
// (all armed non-StationaryFire units that are not in MoveHold and are actively attacking):
//   - Scans every ~1.5-2.2s (45..66 ticks).
//   - Units with DirectionalArmor (tanks) restrict moves to angled forward & reverse cones that keep
//     the attacked enemy strictly inside the 150° (±75°) frontal arc, and pivot front armor while holding.
//   - Units without DirectionalArmor (e.g. buggies, future skirmishers) maneuver freely across the full 360°
//     (including lateral broadside strafing; forward or reverse as convenient) and do not hull-pivot in place.
//   - Rejects any worse position (relative quality ratio < 0.95).
//   - Scales both move probability and maneuver speed smoothly with position quality improvement:
//       * Equal spot (ratio 0.95..1.03): ~22-32% probability, speed 25-50% of max speed.
//       * Better spot (ratio > 1.03 -> 1.28+): probability ramps 35-100%, speed ramps 25-100% of max speed
//         (always capped by MaxSpeed forward and MaxReverseSpeed in reverse).
func (w *World) stepCombatManeuver(u, enemy *Unit, dist, myEffRange float64, anchor vec.Vec2, leash float64) {
	uDef := w.gd.Units.Units[u.TypeKey]
	holdPost := func() {
		if uDef.DirectionalArmor && enemy != nil {
			w.pivotFrontTowardThreat(u, enemy.Pos, true)
		} else {
			w.phys.ClearDrive(u.BodyID)
		}
	}

	if enemy == nil || u.moveStance == MoveHold || u.Airborne || u.Sinking {
		u.hasCombatMove = false
		holdPost()
		return
	}
	traits := w.unitTacticalTraits(u)
	_, _, armed := w.unitWeaponDef(u)
	// Must be actively engaged: FireAtWill (!ManualFireOnly), or explicit OrderAttackUnit on this enemy
	explicitAttack := u.order.Kind == OrderAttackUnit && u.order.TargetUnitID == enemy.ID
	canEngage := armed && ((u.fireStance == FireAtWill && !traits.ManualFireOnly) || explicitAttack)
	enemyR := w.effectiveWeaponRange(enemy, u)
	if !canEngage || traits.StationaryFire || enemyR <= 0 || !w.enemyDealsMeaningfulDamage(u, enemy) {
		u.hasCombatMove = false
		holdPost()
		return
	}
	if w.nav == nil || w.ter == nil {
		u.hasCombatMove = false
		holdPost()
		return
	}

	ci := terrain.ClassIndex(w.unitClass(u))
	toEnemy := enemy.Pos.Sub(u.Pos)
	if toEnemy.LenSq() < 1.0 {
		u.hasCombatMove = false
		holdPost()
		return
	}
	primaryAng := toEnemy.Angle()
	frontHalfRad := 0.5 * w.gd.Weapons.FacingArmor.EffectiveFrontDeg() * math.Pi / 180.0
	maxFrontOff := math.Max(0.45, frontHalfRad-0.12) // ~68° keeps enemy safely inside ±75° front arc

	// Pause briefly mid-salvo so multi-barrel bursts land accurately
	if u.salvoLeft > 0 {
		holdPost()
		return
	}

	nextScanDelay := func() int {
		return 45 + int((u.ID*19+uint32(w.tick/15))%22) // 1.50s .. 2.23s at 30 Hz
	}

	// 1. Execute an active tactical reposition
	if u.hasCombatMove {
		if u.combatManeuverTimer > 0 {
			u.combatManeuverTimer--
		}
		toTarget := u.combatMoveTarget.Sub(u.Pos)
		rem := toTarget.Len()
		if rem <= 1.8 || u.combatManeuverTimer <= 0 || (leash > 0 && u.combatMoveTarget.Dist(anchor) > leash+1.0) {
			u.hasCombatMove = false
			u.combatManeuverTimer = nextScanDelay()
			holdPost()
			return
		}
		moveDir := toTarget.Scale(1.0 / rem)
		fwdAng := moveDir.Angle()
		revHullAng := moveDir.Neg().Angle()

		reversing := false
		hullAng := fwdAng
		if uDef.DirectionalArmor {
			// Directional-armor tanks choose forward vs reverse whichever keeps the attacked enemy
			// inside the 150° front arc; abort if drift ever pushes the move broadside (> maxFrontOff).
			fwdOff := math.Abs(nav.WrapAngle(primaryAng - fwdAng))
			revOff := math.Abs(nav.WrapAngle(primaryAng - revHullAng))
			if fwdOff <= maxFrontOff {
				reversing = false
				hullAng = fwdAng
			} else if revOff <= maxFrontOff {
				reversing = true
				hullAng = revHullAng
			} else {
				u.hasCombatMove = false
				u.combatManeuverTimer = nextScanDelay()
				holdPost()
				return
			}
		} else {
			// Non-directional-armor units move freely in 360°, reversing when the short step is behind their current nose.
			if math.Abs(nav.WrapAngle(fwdAng-u.Angle)) > 2.25 && w.isRearReverseSafe(u, ci, u.Radius+1.8) {
				reversing = true
				hullAng = revHullAng
			}
		}

		probeDist := math.Min(rem, u.Radius+3.5)
		probe := u.Pos.Add(moveDir.Scale(probeDist))
		if !w.isCombatStepSafe(u, ci, probe, reversing) {
			u.hasCombatMove = false
			u.combatManeuverTimer = nextScanDelay()
			holdPost()
			return
		}
		speedFrac := vec.Clamp(u.combatMoveSpeedFrac, 0.25, 1.0)
		pace := uDef.Speed * speedFrac
		if reversing {
			w.phys.SetDrive(u.BodyID, -pace, hullAng) // SetDrive caps at -EffectiveReverseSpeed()
		} else {
			w.phys.SetDrive(u.BodyID, pace, hullAng)
		}
		return
	}

	// 2. Between scans, hold steady (directional-armor tanks pivot front armor; others simply hold)
	if u.combatManeuverTimer > 0 {
		u.combatManeuverTimer--
		holdPost()
		return
	}

	// 3. Periodic scan (every ~1.5-2.2s): evaluate clear-LOF positions
	u.combatManeuverTimer = nextScanDelay()
	standoff := w.preferredStandoffRange(u, enemy, myEffRange)
	minSafeDist := math.Max(18.0, math.Max(u.Radius+enemy.Radius+10.0, myEffRange*0.70))
	if myEffRange > enemyR+2.0 {
		minSafeDist = math.Max(minSafeDist, enemyR+math.Min(5.0, (myEffRange-enemyR)*0.65))
	}
	maxSafeDist := math.Max(myEffRange*0.93, math.Min(myEffRange-1.0, enemyR+4.5))

	frontAng := primaryAng
	if uDef.DirectionalArmor {
		frontAng = w.preferredFrontFacingAngle(u, enemy.Pos)
	}
	curQ := w.combatPositionQuality(u, enemy, u.Pos, frontAng, standoff, maxFrontOff)
	if curQ <= 1e-9 {
		curQ = 1e-9
	}

	radii := [2]float64{5.2, 8.6}
	var angOffsets [12]float64
	if uDef.DirectionalArmor {
		// Directional-armor tanks sample strictly inside forward & reverse cones (no 70°..110° broadside moves!)
		angOffsets = [12]float64{
			math.Pi,                        // Straight reverse
			0,                              // Straight forward
			math.Pi + 0.32, math.Pi - 0.32, // Reverse ±18°
			0.32, -0.32, // Forward ±18°
			math.Pi + 0.62, math.Pi - 0.62, // Reverse ±35°
			0.62, -0.62, // Forward ±35°
			math.Pi + 0.96, math.Pi - 0.96, // Reverse ±55° (still well inside ±75° front arc!)
		}
	} else {
		// Non-directional-armor units sample the full 360° freely (including pure ±90° lateral strafing!)
		angOffsets = [12]float64{
			math.Pi * 0.5, -math.Pi * 0.5, // Pure ±90° lateral strafe
			math.Pi / 3, -math.Pi / 3, // ±60° forward flank
			2 * math.Pi / 3, -2 * math.Pi / 3, // ±120° rear flank
			math.Pi / 6, -math.Pi / 6, // ±30° forward
			5 * math.Pi / 6, -5 * math.Pi / 6, // ±150° back
			0, math.Pi, // Straight forward / back
		}
	}

	bestRatio := 0.0
	var bestPt vec.Vec2
	foundBetter := false

	var equalPts [24]vec.Vec2
	var equalRatios [24]float64
	equalCount := 0

	for _, rad := range radii {
		for _, off := range angOffsets {
			travelAng := nav.WrapAngle(frontAng + off)
			cand := u.Pos.Add(vec.FromAngle(travelAng).Scale(rad))
			if leash > 0 && cand.Dist(anchor) > leash {
				continue
			}
			candDist := cand.Dist(enemy.Pos)
			if candDist < minSafeDist || candDist > maxSafeDist {
				continue
			}

			reversing := false
			moveHullAng := travelAng
			if uDef.DirectionalArmor {
				candPrimaryAng := enemy.Pos.Sub(cand).Angle()
				reversing = math.Cos(off) < 0
				if reversing {
					moveHullAng = nav.WrapAngle(travelAng + math.Pi)
				}
				if math.Abs(nav.WrapAngle(primaryAng-moveHullAng)) > maxFrontOff ||
					math.Abs(nav.WrapAngle(candPrimaryAng-moveHullAng)) > maxFrontOff {
					continue
				}
			} else if math.Abs(nav.WrapAngle(travelAng-u.Angle)) > 2.25 {
				reversing = true
				moveHullAng = nav.WrapAngle(travelAng + math.Pi)
			}

			if !w.isCombatStepSafe(u, ci, cand, reversing) {
				continue
			}
			if !w.hasClearLineOfFireFromPos(u, cand, enemy) {
				continue
			}
			candQ := w.combatPositionQuality(u, enemy, cand, moveHullAng, standoff, maxFrontOff)
			ratio := candQ / curQ
			// Never choose a worse position (< 0.95)!
			if ratio < 0.95 {
				continue
			}
			if ratio > 1.03 {
				if !foundBetter || ratio > bestRatio {
					bestRatio = ratio
					bestPt = cand
					foundBetter = true
				}
			} else if equalCount < len(equalPts) {
				equalPts[equalCount] = cand
				equalRatios[equalCount] = ratio
				equalCount++
			}
		}
	}

	h := w.rng*6364136223846793005 ^ uint64(u.ID)*2654435761 ^ uint64(w.tick)*2246822519
	h ^= h >> 33
	h *= 0xff51afd7ed558ccd
	h ^= h >> 33
	roll01 := float64(h%10000) / 10000.0
	jitter01 := float64((h/10000)%10000) / 10000.0

	if foundBetter {
		// Better position (ratio > 1.03 -> 1.28+): probability ramps 35% -> 100%, speed ramps 25% -> 100%
		gainT := vec.Clamp((bestRatio-1.03)/0.25, 0.0, 1.0)
		prob := 0.35 + 0.65*gainT
		if roll01 < prob {
			u.combatMoveTarget = bestPt
			u.hasCombatMove = true
			u.combatMoveSpeedFrac = 0.25 + 0.75*vec.Clamp(0.18+0.82*gainT, 0.0, 1.0)
			u.combatManeuverTimer = 95
			return
		}
	} else if equalCount > 0 {
		// Equal / not-worse spot (ratio 0.95..1.03): ~22-32% probability, speed 25-50% of max speed
		idx := int((h/100000000)+uint64(u.combatManeuverPhase)) % equalCount
		eqRatio := equalRatios[idx]
		eqT := vec.Clamp((eqRatio-0.95)/0.08, 0.0, 1.0)
		prob := 0.22 + 0.10*eqT
		if roll01 < prob {
			u.combatManeuverPhase = (u.combatManeuverPhase + 1) % 4
			u.combatMoveTarget = equalPts[idx]
			u.hasCombatMove = true
			u.combatMoveSpeedFrac = 0.25 + 0.25*(0.5*eqT+0.5*jitter01)
			u.combatManeuverTimer = 95
			return
		}
	}

	holdPost()
}

// combatPositionQuality returns a strictly positive (> 0) tactical quality score for standing at pt
// with hull oriented at hullAng while engaging enemy, so candidateQuality / currentQuality cleanly
// measures relative position quality (>= 0.95 = not worse; > 1.03 = meaningfully better).
func (w *World) combatPositionQuality(u, enemy *Unit, pt vec.Vec2, hullAng, standoff, maxFrontOff float64) float64 {
	toEnemy := enemy.Pos.Sub(pt)
	if toEnemy.LenSq() < 1.0 {
		return 0
	}
	hasDirArmor := w.gd.Units.Units[u.TypeKey].DirectionalArmor
	if hasDirArmor && math.Abs(nav.WrapAngle(toEnemy.Angle()-hullAng)) > maxFrontOff+0.08 {
		return 0
	}
	z := w.ter.HeightAt(pt.X, pt.Y)
	util := 0.22 * z
	util -= 0.012 * math.Abs(toEnemy.Len()-standoff)

	for _, oid := range w.order {
		if oid == u.ID {
			continue
		}
		o := w.units[oid]
		if !o.Kind.IsAlive() || o.HP <= 0 {
			continue
		}
		if o.Kind.IsVehicle() && o.Team == u.Team {
			crowdR := u.Radius + o.Radius + 2.8
			if pt.DistSq(o.Pos) < crowdR*crowdR {
				util -= 0.28
			}
			continue
		}
		if hasDirArmor && o.Team != u.Team && o.ID != enemy.ID && (u.Team == 0 || u.Team == 1) {
			eR := w.effectiveWeaponRange(o, u)
			if eR <= 0 || pt.Dist(o.Pos) > eR+12.0 || !w.isSpottedByTeam(u.Team, o.Pos) {
				continue
			}
			rel := math.Abs(nav.WrapAngle(o.Pos.Sub(pt).Angle() - hullAng))
			frontHalf := 0.5 * w.gd.Weapons.FacingArmor.EffectiveFrontDeg() * math.Pi / 180.0
			rearHalf := 0.5 * w.gd.Weapons.FacingArmor.EffectiveRearDeg() * math.Pi / 180.0
			if rel <= frontHalf {
				util += 0.10
			} else if rel >= math.Pi-rearHalf {
				util -= 0.14
			}
		}
	}
	return math.Exp(util)
}

func (w *World) isCombatStepSafe(u *Unit, ci int, probe vec.Vec2, reversing bool) bool {
	if reversing && !w.isRearReverseSafe(u, ci, u.Radius+1.8) {
		return false
	}
	cx, cy := w.nav.WorldToCell(probe)
	if !w.nav.Passable(ci, cx, cy) {
		return false
	}
	if w.ter.SlopeAt(probe.X, probe.Y) > w.gd.Physics.MaxSlope*0.78 {
		return false
	}
	if !w.nav.HasLineOfSight(ci, u.Pos, probe) {
		return false
	}
	for _, oid := range w.order {
		if oid == u.ID {
			continue
		}
		o := w.units[oid]
		if o.Kind.IsScrap() {
			continue
		}
		minSep := u.Radius + o.Radius + 1.4
		if probe.DistSq(o.Pos) < minSep*minSep {
			return false
		}
	}
	return true
}

// computeLeashedPursuitGoal computes a reachable target point advancing toward threatPos
// up to standoff distance without ever exceeding idleLeash from anchor.
func (w *World) computeLeashedPursuitGoal(u *Unit, threatPos, anchor vec.Vec2, idleLeash, effRange, standoff float64) (vec.Vec2, bool) {
	if idleLeash <= 0 {
		return vec.Vec2{}, false
	}
	if threatPos.Dist(anchor) > effRange+idleLeash {
		return vec.Vec2{}, false
	}
	toThreat := threatPos.Sub(u.Pos)
	dist := toThreat.Len()
	if dist < 1.0 {
		return vec.Vec2{}, false
	}
	if standoff <= 0 || standoff > effRange*0.97 {
		standoff = effRange * 0.88
	}
	needAdvance := dist - standoff
	if needAdvance <= 1.5 {
		return vec.Vec2{}, false
	}
	stepDir := toThreat.Scale(1.0 / dist)
	desired := u.Pos.Add(stepDir.Scale(needAdvance))

	// Clamp desired position cleanly inside the Idle Leash disk centered at anchor
	fromAnchor := desired.Sub(anchor)
	if faLen := fromAnchor.Len(); faLen > idleLeash {
		desired = anchor.Add(fromAnchor.Scale(idleLeash / faLen))
	}
	if desired.Dist(u.Pos) < 2.2 {
		return vec.Vec2{}, false
	}
	if w.nav != nil {
		ci := terrain.ClassIndex(w.unitClass(u))
		ux, uy, okU := w.nav.NearestPassable(ci, u.Pos, 8)
		if !okU {
			return vec.Vec2{}, false
		}
		comp := w.nav.ComponentAt(ci, ux, uy)
		if gx, gy, okG := w.nav.NearestInComponent(ci, desired, comp, 10); okG {
			snapped := w.nav.CellCenter(gx, gy)
			if snapped.Dist(anchor) <= idleLeash+2.0 && snapped.Dist(u.Pos) >= 2.0 {
				return snapped, true
			}
		}
		return vec.Vec2{}, false
	}
	return desired, true
}

func (w *World) findEnemyInsideMinRange(u *Unit, minRange float64) *Unit {
	if minRange <= 0 || u.Team < 0 || u.Team > 1 {
		return nil
	}
	bestD2 := (minRange * 0.92) * (minRange * 0.92)
	var closest *Unit
	for _, e := range w.aliveTeam[1-u.Team] {
		if e == nil || e.ID == u.ID || e.HP <= 0 {
			continue
		}
		if d2 := u.Pos.DistSq(e.Pos); d2 < bestD2 {
			bestD2 = d2
			closest = e
		}
	}
	return closest
}

// activeThreatPosForUnit returns the highest-priority threat position for defensive hull pivoting:
// active combat target first, then recent attacker within the last 6 seconds.
func (w *World) activeThreatPosForUnit(u *Unit) (vec.Vec2, bool) {
	if u.targetID != 0 {
		if tu, ok := w.units[u.targetID]; ok && tu.Kind.IsAlive() && tu.HP > 0 && tu.Team != u.Team {
			return tu.Pos, true
		}
	}
	if u.order.Kind == OrderAttackUnit && u.order.TargetUnitID != 0 {
		if tu, ok := w.units[u.order.TargetUnitID]; ok && tu.Kind.IsAlive() && tu.HP > 0 && tu.Team != u.Team {
			return tu.Pos, true
		}
	}
	if u.lastAttackedTick >= 0 && w.tick-u.lastAttackedTick <= 180 {
		if u.lastAttackerID != 0 {
			if at, ok := w.units[u.lastAttackerID]; ok && at.Kind.IsAlive() && at.HP > 0 && at.Team != u.Team {
				return at.Pos, true
			}
		}
		if u.lastAttackerPos.X != 0 || u.lastAttackerPos.Y != 0 {
			return u.lastAttackerPos, true
		}
	}
	return vec.Vec2{}, false
}

// findClearLOFPosition probes a deterministic ring of nearby passable cells within maxLeash of
// anchor (preferring higher ground first, then shorter sidesteps) for a position with unobstructed
// ballistic line-of-fire to target.
func (w *World) findClearLOFPosition(u, target *Unit, anchor vec.Vec2, maxLeash float64) (vec.Vec2, bool) {
	if w.nav == nil || w.ter == nil || u == nil || target == nil {
		return vec.Vec2{}, false
	}
	u.lofProbeCD = 20
	ci := terrain.ClassIndex(w.unitClass(u))
	ux, uy, okU := w.nav.NearestPassable(ci, u.Pos, 8)
	if !okU {
		return vec.Vec2{}, false
	}
	baseAng := target.Pos.Sub(u.Pos).Angle()
	radii := [3]float64{5.5, 11.0, 17.0}
	angOffsets := [8]float64{
		math.Pi * 0.25, -math.Pi * 0.25,
		math.Pi * 0.50, -math.Pi * 0.50,
		0, math.Pi * 0.75, -math.Pi * 0.75, math.Pi,
	}

	bestScore := -1e9
	var bestPt vec.Vec2
	found := false

	for _, rad := range radii {
		for _, off := range angOffsets {
			dir := vec.FromAngle(baseAng + off)
			cand := u.Pos.Add(dir.Scale(rad))
			if maxLeash > 0 && cand.Dist(anchor) > maxLeash {
				continue
			}
			cx, cy := w.nav.WorldToCell(cand)
			if !w.nav.Passable(ci, cx, cy) || !w.nav.SameComponent(ci, ux, uy, cx, cy) {
				continue
			}
			cellPt := w.nav.CellCenter(cx, cy)
			if maxLeash > 0 && cellPt.Dist(anchor) > maxLeash {
				continue
			}
			if w.ter.SlopeAt(cellPt.X, cellPt.Y) > w.gd.Physics.MaxSlope*0.85 {
				continue
			}
			// Avoid stacking directly onto another living vehicle
			occupied := false
			for i := range w.trafficActors {
				a := &w.trafficActors[i]
				if a.ID == u.ID || !a.IsVehicle {
					continue
				}
				minGap := u.Radius + a.Radius + 0.7
				if cellPt.DistSq(a.Pos) < minGap*minGap {
					occupied = true
					break
				}
			}
			if occupied {
				continue
			}
			if !w.hasClearLineOfFireFromPos(u, cellPt, target) {
				continue
			}
			candZ := w.ter.HeightAt(cellPt.X, cellPt.Y)
			score := (candZ-u.Z)*3.2 - u.Pos.Dist(cellPt)*0.35
			// Directional-armor tanks strongly prefer forward/reverse angled LOF sidesteps over pure 90° broadside moves
			if w.gd.Units.Units[u.TypeKey].DirectionalArmor {
				score -= (1.0 - math.Abs(math.Cos(off))) * 2.2
			}
			if score > bestScore {
				bestScore = score
				bestPt = cellPt
				found = true
			}
		}
	}
	return bestPt, found
}
