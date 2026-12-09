package sim

import (
	"math"

	"github.com/whisk/project-aa/sim/nav"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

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
//   - Equal spot (ratio 0.95..1.03): ~22-32% probability, speed 25-50% of max speed.
//   - Better spot (ratio > 1.03 -> 1.28+): probability ramps 35-100%, speed ramps 25-100% of max speed
//     (always capped by MaxSpeed forward and MaxReverseSpeed in reverse).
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
