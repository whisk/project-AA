package sim

import (
	"math"
)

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

	case OrderRepair:
		w.stepEngineerRepairOrder(u)

	case OrderAttackUnit:
		u.repairTargetID = 0
		w.stepAttackUnitBehavior(u, traits, sa)

	case OrderAttackGround:
		u.repairTargetID = 0
		w.stepAttackGroundBehavior(u, traits)

	case OrderMove:
		u.repairTargetID = 0
		w.stepMoveBehavior(u, sa, moveLeash)

	case OrderAttackMove, OrderPatrol:
		u.repairTargetID = 0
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
//     1. Artillery MinRange backoff
//     2. Unseen / out-of-reach attacker evasion (BehaviorKiting within idleLeash)
//     3. Visible threat: engage / LOF sidestep / pursue within idleLeash if able to fight,
//     otherwise BehaviorKiting (unarmed, HoldFire, non-firing artillery, or overwhelmed)
//     4. Capture nearby unowned flag inside idleLeash, then return to guardPos
//     5. Return to guardPos via unified HPA* once excursion finishes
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

	// 6d. Idle Engineer auto-repair: repair/rebuild damaged or collapsed friendly facilities & units inside Idle Leash!
	if w.gd.Units.Units[u.TypeKey].IsEngineer && idleLeash > 0 && !sa.UnderAttack {
		if tgt := w.findIdleEngineerRepairTarget(u, anchor, idleLeash); tgt != nil {
			reach := engineerRepairRange(u, tgt)
			u.excursionActive = true
			u.idleDriveActive = true
			if u.Pos.Dist(tgt.Pos) <= reach {
				w.phys.ClearDrive(u.BodyID)
				u.waypoints = u.waypoints[:0]
				u.behavior = BehaviorRepairing
				u.repairTargetID = tgt.ID
			} else {
				u.repairTargetID = 0
				u.behavior = BehaviorTransit
				w.driveToGoal(u, tgt.Pos, driveOptions{allowDirectShort: true, stopRadius: reach * 0.82})
			}
			return
		}
		u.repairTargetID = 0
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
