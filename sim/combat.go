package sim

import (
	"math"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim/combat"
	"github.com/whisk/project-aa/vec"
)

// unitWeaponDef returns a unit's weapon definition and true if it is an armed living entity.
func (w *World) unitWeaponDef(u *Unit) (data.WeaponDef, string, bool) {
	if u == nil || !u.Kind.IsAlive() || u.HP <= 0 || u.Sinking || u.UnderConstruction {
		return data.WeaponDef{}, "", false
	}
	uDef, ok := w.gd.Units.Units[u.TypeKey]
	if !ok || uDef.Weapon == "" {
		return data.WeaponDef{}, "", false
	}
	wDef, ok := w.gd.Weapons.Weapons[uDef.Weapon]
	if !ok || wDef.Range <= 0 {
		return data.WeaponDef{}, "", false
	}
	return wDef, uDef.Weapon, true
}

func unitTurretTurnRate(uDef data.UnitDef) float64 {
	switch uDef.Class {
	case data.SizeXS:
		return 9.5
	case data.SizeS:
		return 5.2
	case data.SizeM:
		return 3.6
	case data.SizeL:
		return 2.3
	case data.SizeXL:
		return 1.6
	default:
		return 3.4
	}
}

func (w *World) unitMuzzleDims(u *Unit) (tipDist, muzzleH float64) {
	// Matches exact rendered barrel tip geometry in client/render/units.go
	switch u.TypeKey {
	case "grunt_robot":
		return 1.15, 1.32
	case "rocket_robot":
		return 1.30, 1.62
	case "sniper_robot":
		return 1.55, 1.38
	case "heavy_tank":
		return 5.46, 2.12
	case "super_heavy_tank":
		return 7.60, 2.85
	case "artillery":
		return 2.60, 3.68 // rear-mounted 36 deg elevated howitzer muzzle brake tip
	case "long_range_artillery":
		return 3.63, 4.72 // rear-mounted 38 deg elevated extra-long siege cannon muzzle tip
	case "missile_launcher":
		return 1.24, 3.47 // rear-mounted 36 deg elevated 2x2 rocket pod muzzle face
	case "howitzer_turret":
		return 3.86, 4.49 // static bunker 35 deg elevated howitzer muzzle brake tip
	case "medium_tank":
		return 3.71, 1.60
	case "gun_turret":
		return 3.15, 2.05
	case "scout_buggy":
		return 2.10, 1.05
	default: // light_tank
		return 2.60, 1.26
	}
}

// unitMuzzleForAim returns the exact gun barrel tip position along aimAngle (clamped inside
// targetDist*0.55 at point-blank range so shells never spawn behind a touching enemy's center).
// Using the target's aim bearing (and nominal non-bouncing Z) during ballistic solve / LOF breaks
// the turret-angle feedback loop that otherwise causes close-range left/right turret oscillation.
func (w *World) unitMuzzleForAim(u *Unit, aimAngle, targetDist float64, includeSusp bool) (vec.Vec2, float64) {
	dir := vec.FromAngle(aimAngle)
	off, mh := w.unitMuzzleDims(u)
	if targetDist > 0 && off > targetDist*0.55 {
		off = math.Max(0.8, targetDist*0.55)
	}
	z := u.Z + mh
	if includeSusp {
		z += u.SuspZ
	}
	return u.Pos.Add(dir.Scale(off)), z
}

func (w *World) unitMuzzleOrigin(u *Unit) (vec.Vec2, float64) {
	return w.unitMuzzleForAim(u, u.TurretAngle, 0, true)
}

func (w *World) entityHitHeight(u *Unit) float64 {
	if u.Height > 0 {
		return u.Height
	}
	if u.Wreck {
		return math.Max(0.85, u.Radius*0.65)
	}
	switch u.TypeKey {
	case "grunt_robot", "sniper_robot":
		return 1.95
	case "rocket_robot":
		return 2.15
	case "super_heavy_tank":
		return 3.4
	case "heavy_tank", "heavy_cannon", "long_range_artillery", "missile_launcher", "howitzer_turret":
		return 2.4
	case "medium_tank", "artillery", "gun_turret":
		return 1.85
	case "hq":
		return 5.5
	default:
		return 1.45
	}
}

func (w *World) entityPointHit(u *Unit, pos vec.Vec2, z float64) bool {
	return w.entityPointHitForShot(u, pos, z, false)
}

func (w *World) entityPointHitForShot(u *Unit, pos vec.Vec2, z float64, highArc bool) bool {
	if !u.PartKind.BlocksShells() {
		return false
	}
	if u.PartKind == PartTree {
		// High-arc artillery & rockets pass cleanly through tree canopies;
		// low direct-fire shells hit solid trunks for realistic forest-edge cover.
		if highArc {
			return false
		}
		trunkH := math.Min(4.5, math.Max(2.2, u.Height*0.48))
		if z < u.Z-0.35 || z > u.Z+trunkH {
			return false
		}
		r := u.Radius + 0.30
		return pos.DistSq(u.Pos) <= r*r
	}
	h := w.entityHitHeight(u)
	if z < u.Z-0.35 || z > u.Z+h {
		return false
	}
	if u.PartKind.IsBoxObstacle() && u.HalfExtents.X > 0 && u.HalfExtents.Y > 0 {
		rel := pos.Sub(u.Pos)
		c, s := math.Cos(-u.Angle), math.Sin(-u.Angle)
		lx := rel.X*c - rel.Y*s
		ly := rel.X*s + rel.Y*c
		return math.Abs(lx) <= u.HalfExtents.X && math.Abs(ly) <= u.HalfExtents.Y
	}
	return pos.DistSq(u.Pos) <= u.Radius*u.Radius
}

// effectiveWeaponRange computes a unit's effective firing range against target, including the
// high-ground range bonus from weapons.json.
func (w *World) effectiveWeaponRange(shooter, target *Unit) float64 {
	if target == nil {
		return 0
	}
	return w.effectiveGroundWeaponRange(shooter, target.Z)
}

func (w *World) effectiveGroundWeaponRange(shooter *Unit, targetZ float64) float64 {
	wDef, _, ok := w.unitWeaponDef(shooter)
	if !ok {
		return 0
	}
	return combat.EffectiveRange(wDef, shooter.Z, targetZ, w.gd.Weapons)
}

// solveShotToTarget computes a ballistic solution from shooter's aimed muzzle to target's center
// mass and checks whether the trajectory is unobstructed by terrain, rocks, buildings, and wrecks.
// Uses the bearing toward target (independent of current TurretAngle and suspension bounce) so
// aiming converges monotonically without feedback oscillation.
func (w *World) solveShotToTarget(shooter, target *Unit, wDef data.WeaponDef) (combat.BallisticSolution, bool) {
	toT := target.Pos.Sub(shooter.Pos)
	dist := toT.Len()
	aimAngle := shooter.TurretAngle
	if dist > 1e-4 {
		aimAngle = toT.Angle()
	}
	muzzlePos, muzzleZ := w.unitMuzzleForAim(shooter, aimAngle, dist, false)
	aimZ := target.Z + w.entityHitHeight(target)*0.48
	g := combat.WeaponGravity(wDef, w.gd.Physics.Gravity, w.gd.Weapons)
	sol, ok := combat.SolveBallistic(muzzlePos, muzzleZ, target.Pos, aimZ, target.Vel, wDef.ShellSpeed, g, wDef.HighArc)
	if !ok {
		return combat.BallisticSolution{}, false
	}
	// Pre-filter blocking rocks/buildings/wrecks once against the 2D shot segment so
	// CheckLineOfFire only tests the 0..3 nearby blockers instead of scanning the full world at every 0.5u step.
	endPos := muzzlePos.Add(sol.Vel.Scale(sol.FlightTime))
	minX := math.Min(muzzlePos.X, endPos.X)
	maxX := math.Max(muzzlePos.X, endPos.X)
	minY := math.Min(muzzlePos.Y, endPos.Y)
	maxY := math.Max(muzzlePos.Y, endPos.Y)
	seg := endPos.Sub(muzzlePos)
	segLenSq := seg.LenSq()

	var nearBuf [16]*Unit
	near := nearBuf[:0]
	blockers := w.lofBlockers
	if len(blockers) == 0 && len(w.order) > 0 {
		// Fallback when called outside stepCombat (e.g. from orders/tests)
		for _, oid := range w.order {
			o := w.units[oid]
			if !o.Kind.IsScrap() && !o.Kind.IsAlive() {
				blockers = append(blockers, o)
			}
		}
	}
	for _, o := range blockers {
		if o.ID == shooter.ID || o.ID == target.ID || !o.PartKind.BlocksShells() {
			continue
		}
		if wDef.HighArc && o.PartKind == PartTree {
			continue
		}
		br := o.Radius
		if o.PartKind.IsBoxObstacle() {
			if hr := math.Hypot(o.HalfExtents.X, o.HalfExtents.Y); hr > br {
				br = hr
			}
		}
		pad := br + 0.5
		if o.Pos.X < minX-pad || o.Pos.X > maxX+pad || o.Pos.Y < minY-pad || o.Pos.Y > maxY+pad {
			continue
		}
		// Distance from obstacle center to 2D shot segment
		var dSq float64
		if segLenSq < 1e-9 {
			dSq = o.Pos.DistSq(muzzlePos)
		} else {
			t := vec.Clamp(o.Pos.Sub(muzzlePos).Dot(seg)/segLenSq, 0, 1)
			closest := muzzlePos.Add(seg.Scale(t))
			dSq = o.Pos.DistSq(closest)
		}
		if dSq <= pad*pad {
			near = append(near, o)
		}
	}

	blockedAt := func(p vec.Vec2, z float64) bool {
		if z <= w.ter.HeightAt(p.X, p.Y)+0.08 {
			return true
		}
		for _, o := range near {
			if w.entityPointHitForShot(o, p, z, wDef.HighArc) {
				return true
			}
		}
		return false
	}
	// Ensure barrel tip itself isn't poked into a rock/wall right against the hull
	if blockedAt(muzzlePos, muzzleZ) {
		return sol, false
	}
	clearLOF := combat.CheckLineOfFire(muzzlePos, muzzleZ, sol, g, 0.5, blockedAt)
	return sol, clearLOF
}

// hasClearLineOfFireToUnit reports whether shooter can trace an unobstructed ballistic shot to target.
func (w *World) hasClearLineOfFireToUnit(shooter, target *Unit) bool {
	wDef, _, ok := w.unitWeaponDef(shooter)
	if !ok || target == nil {
		return false
	}
	_, clear := w.solveShotToTarget(shooter, target, wDef)
	return clear
}

// hasClearLineOfFireFromPos checks whether shooter could hit target from hypothetical position fromPos
// (accounting for terrain height at fromPos, high-ground range bonus, and all rock/building/wreck blockers).
func (w *World) hasClearLineOfFireFromPos(shooter *Unit, fromPos vec.Vec2, target *Unit) bool {
	wDef, _, ok := w.unitWeaponDef(shooter)
	if !ok || target == nil {
		return false
	}
	probe := *shooter
	probe.Pos = fromPos
	probe.Z = w.ter.HeightAt(fromPos.X, fromPos.Y)
	dist := fromPos.Dist(target.Pos)
	effR := combat.EffectiveRange(wDef, probe.Z, target.Z, w.gd.Weapons)
	if dist > effR || (wDef.MinRange > 0 && dist < wDef.MinRange) {
		return false
	}
	_, clear := w.solveShotToTarget(&probe, target, wDef)
	return clear
}

// isRobotConcealed reports whether u is a living bipedal robot currently hidden under a
// living tree canopy and not recently revealed by firing its weapon.
func (w *World) isRobotConcealed(u *Unit) bool {
	if u == nil || !u.Kind.IsVehicle() || u.HP <= 0 || u.Wreck {
		return false
	}
	if !w.gd.Units.Units[u.TypeKey].Robot {
		return false
	}
	if w.ter == nil || !w.ter.InCanopyAt(u.Pos.X, u.Pos.Y) {
		return false
	}
	cov := w.gd.Weapons.EffectiveCover()
	revealTicks := int64(math.Round(cov.FireRevealSec * float64(math.Max(1, float64(w.gd.Physics.TickRate)))))
	if w.tick-u.lastFiredTick <= revealTicks {
		return false
	}
	return true
}

// coverObstacleClosestPoint returns the nearest point on a cover obstacle's horizontal boundary
// to pos, plus the gap distance (0 when touching/inside).
func coverObstacleClosestPoint(obs *Unit, pos vec.Vec2) (vec.Vec2, float64) {
	if obs.PartKind.IsBoxObstacle() && obs.HalfExtents.X > 0 && obs.HalfExtents.Y > 0 {
		rel := pos.Sub(obs.Pos)
		c, s := math.Cos(-obs.Angle), math.Sin(-obs.Angle)
		lx := rel.X*c - rel.Y*s
		ly := rel.X*s + rel.Y*c
		cx := vec.Clamp(lx, -obs.HalfExtents.X, obs.HalfExtents.X)
		cy := vec.Clamp(ly, -obs.HalfExtents.Y, obs.HalfExtents.Y)
		dx, dy := lx-cx, ly-cy
		// Rotate closest local point back to world space
		wc, ws := math.Cos(obs.Angle), math.Sin(obs.Angle)
		wp := obs.Pos.Add(vec.V2(cx*wc-cy*ws, cx*ws+cy*wc))
		return wp, math.Hypot(dx, dy)
	}
	delta := pos.Sub(obs.Pos)
	d := delta.Len()
	if d <= obs.Radius || d < 1e-6 {
		return obs.Pos, 0
	}
	return obs.Pos.Add(delta.Scale(obs.Radius / d)), d - obs.Radius
}

// robotCoverMultAt computes the directional cover damage multiplier (<= 1.0) for a robot standing
// at pos (with radius) against an incoming threat or blast originating from threatOrigin.
func (w *World) robotCoverMultAt(pos vec.Vec2, radius float64, threatOrigin vec.Vec2) float64 {
	if len(w.coverObstacles) == 0 {
		return 1.0
	}
	toThreat := threatOrigin.Sub(pos)
	if toThreat.LenSq() < 1e-4 {
		return 1.0
	}
	threatDir := toThreat.Norm()
	cov := w.gd.Weapons.EffectiveCover()
	maxGap := radius + cov.CoverRadiusPad
	best := 1.0
	for _, obs := range w.coverObstacles {
		if obs == nil || obs.HP <= 0 {
			continue
		}
		bound := obs.Radius + maxGap + 1.0
		if obs.PartKind.IsBoxObstacle() {
			bound = math.Hypot(obs.HalfExtents.X, obs.HalfExtents.Y) + maxGap + 1.0
		}
		if math.Abs(obs.Pos.X-pos.X) > bound || math.Abs(obs.Pos.Y-pos.Y) > bound {
			continue
		}
		cp, gap := coverObstacleClosestPoint(obs, pos)
		if gap > maxGap {
			continue
		}
		toObs := cp.Sub(pos)
		if toObs.LenSq() < 1e-6 {
			toObs = obs.Pos.Sub(pos)
		}
		if toObs.LenSq() < 1e-6 {
			continue
		}
		if toObs.Norm().Dot(threatDir) < cov.CoverConeCos {
			continue
		}
		m := cov.TreeDamageMult
		if obs.PartKind != PartTree {
			m = cov.WallDamageMult
		}
		if m < best {
			best = m
		}
	}
	return best
}

// robotDirectionalCoverMult returns the directional cover multiplier for target against threatOrigin
// (always 1.0 for non-robot vehicles and structures).
func (w *World) robotDirectionalCoverMult(target *Unit, threatOrigin vec.Vec2) float64 {
	if target == nil || !target.Kind.IsVehicle() || !w.gd.Units.Units[target.TypeKey].Robot {
		return 1.0
	}
	return w.robotCoverMultAt(target.Pos, target.Radius, threatOrigin)
}

// robotHasAnyCover reports whether u is a living robot hugging a nearby standing cover obstacle.
func (w *World) robotHasAnyCover(u *Unit) bool {
	if u == nil || !u.Kind.IsVehicle() || u.HP <= 0 || !w.gd.Units.Units[u.TypeKey].Robot {
		return false
	}
	cov := w.gd.Weapons.EffectiveCover()
	maxGap := u.Radius + cov.CoverRadiusPad
	for _, obs := range w.coverObstacles {
		if obs == nil || obs.HP <= 0 {
			continue
		}
		bound := obs.Radius + maxGap + 1.0
		if obs.PartKind.IsBoxObstacle() {
			bound = math.Hypot(obs.HalfExtents.X, obs.HalfExtents.Y) + maxGap + 1.0
		}
		if math.Abs(obs.Pos.X-u.Pos.X) > bound || math.Abs(obs.Pos.Y-u.Pos.Y) > bound {
			continue
		}
		if _, gap := coverObstacleClosestPoint(obs, u.Pos); gap <= maxGap {
			return true
		}
	}
	return false
}

// expectedShotDamage estimates direct damage shooter's weapon deals to target, accounting for
// anti-soft/armored multiplier, 50/50 hull+turret directional armor, and robot directional cover.
func (w *World) expectedShotDamage(shooter *Unit, wDef data.WeaponDef, target *Unit) float64 {
	if target == nil || wDef.Damage <= 0 {
		return 0
	}
	dmg := wDef.Damage
	tDef := w.gd.Units.Units[target.TypeKey]
	if wDef.ArmoredMult > 0 && !tDef.IsSoftArmor() {
		dmg *= wDef.ArmoredMult
	}
	if target.Kind == EntityVehicle && tDef.DirectionalArmor {
		shotDir := target.Pos.Sub(shooter.Pos)
		if shotDir.LenSq() > 1e-4 {
			dmg *= combat.FacingArmorMultiplier(target.Angle, target.TurretAngle, shotDir, w.gd.Weapons.FacingArmor)
		}
	}
	if tDef.Robot {
		dmg *= w.robotDirectionalCoverMult(target, shooter.Pos)
	}
	return dmg
}

// unitThreatDPS estimates how much effective DPS candidate can deal to victim (0 if unarmed).
func (w *World) unitThreatDPS(candidate, victim *Unit) float64 {
	wDef, _, armed := w.unitWeaponDef(candidate)
	if !armed || wDef.ReloadSec <= 0 {
		return 0
	}
	salvo := wDef.Salvo
	if salvo < 1 {
		salvo = 1
	}
	eff := w.expectedShotDamage(candidate, wDef, victim)
	return eff * float64(salvo) / wDef.ReloadSec
}

func (u *Unit) suspensionInstability() float64 {
	mag := u.SuspZ*u.SuspZ*6.0 + u.SuspPitch*u.SuspPitch*18.0 + u.SuspRoll*u.SuspRoll*18.0
	if mag <= 0 {
		return 0
	}
	if mag > 1.0 {
		return 1.0
	}
	return mag
}

const zeroGroundSentinel uint32 = ^uint32(0)

func (w *World) spawnProjectile(
	shooter *Unit,
	targetID uint32,
	wKey string,
	wDef data.WeaponDef,
	muzzlePos vec.Vec2,
	muzzleZ float64,
	vel vec.Vec2,
	vz float64,
	barrelIdx int,
	recoilScale float64,
) uint32 {
	pid := w.nextProjID
	w.nextProjID++
	p := &combat.Projectile{
		ID:           pid,
		Kind:         wDef.Kind,
		WeaponKey:    wKey,
		ShooterID:    shooter.ID,
		TargetID:     targetID,
		Team:         shooter.Team,
		StartPos:     muzzlePos,
		Pos:          muzzlePos,
		PrevPos:      muzzlePos,
		Z:            muzzleZ,
		PrevZ:        muzzleZ,
		Vel:          vel,
		VZ:           vz,
		Gravity:      combat.WeaponGravity(wDef, w.gd.Physics.Gravity, w.gd.Weapons),
		Damage:       wDef.Damage,
		BlastRadius:  wDef.BlastRadius,
		BlastImpulse: wDef.BlastImpulse,
		MaxAge:       14.0,
	}
	w.projectiles = append(w.projectiles, p)
	shooter.lastFiredTick = w.tick

	aimAngle := vel.Angle()
	switch barrelIdx {
	case 0:
		shooter.Recoil = 1.0
	case 1:
		shooter.Recoil2 = 1.0
	default:
		shooter.Recoil = 1.0
		shooter.Recoil2 = 1.0
	}
	if recoilScale <= 0 {
		recoilScale = 1.0
	}
	w.kickRecoilSuspension(shooter, aimAngle, wDef.BlastImpulse*recoilScale)
	// Physical backward chassis recoil kick into Box2D for cannons/artillery (not small-arms bullets or recoilless rockets; safe-guarded near cliffs/water)
	if wDef.Kind != "bullet" && wDef.Kind != "rocket" && wDef.BlastImpulse >= 10.0 && shooter.Kind.IsVehicle() && !shooter.Static && !shooter.Airborne && shooter.Mass > 0 {
		recoilDir := vec.FromAngle(aimAngle + math.Pi)
		backPt := shooter.Pos.Add(recoilDir.Scale(shooter.Radius + 1.8))
		backSlope := w.ter.SlopeAt(backPt.X, backPt.Y)
		backDepth := w.ter.WaterLevel - w.ter.HeightAt(backPt.X, backPt.Y)
		if backSlope < w.gd.Physics.MaxSlope*0.92 && backDepth < 0.8 {
			impMag := math.Max(30.0, wDef.BlastImpulse*2.85)
			maxImp := shooter.Mass * 3.40 * recoilScale
			if impMag > maxImp {
				impMag = maxImp
			}
			w.phys.ApplyBodyImpulse(shooter.BodyID, recoilDir.Scale(impMag))
		}
	}
	w.shots = append(w.shots, ShotEvent{
		Tick:        w.tick,
		ShooterID:   shooter.ID,
		Team:        shooter.Team,
		WeaponKey:   wKey,
		Pos:         muzzlePos,
		Z:           muzzleZ,
		Angle:       aimAngle,
		BlastRadius: wDef.BlastRadius,
	})
	return pid
}

// stepCombat updates weapon cooldowns, turret aiming, smart target scoring with overkill avoidance,
// ballistic firing, and 60 Hz substep projectile flight + impact explosions.
func (w *World) stepCombat(dt float64) {
	if w.disableCombat {
		return
	}
	// 0. Precompute deterministic per-target in-flight incoming damage for overkill avoidance
	for _, id := range w.order {
		w.units[id].inFlightDmg = 0
	}
	for _, p := range w.projectiles {
		if p.TargetID == 0 {
			continue
		}
		if tu, ok := w.units[p.TargetID]; ok && tu.Kind.IsAlive() && tu.Team != p.Team {
			tu.inFlightDmg += w.effectiveDirectDamage(p, tu)
		}
	}

	// 1. Turret aiming, auto-targeting, and firing across all armed living units in stable ID order
	for _, id := range w.order {
		u := w.units[id]
		if u.Recoil > 0 {
			u.Recoil *= math.Max(0, 1.0-5.0*dt)
			if u.Recoil < 0.01 {
				u.Recoil = 0
			}
		}
		if u.Recoil2 > 0 {
			u.Recoil2 *= math.Max(0, 1.0-5.0*dt)
			if u.Recoil2 < 0.01 {
				u.Recoil2 = 0
			}
		}
		if u.reloadTimer > 0 {
			u.reloadTimer -= dt
			if u.reloadTimer < 0 {
				u.reloadTimer = 0
			}
		}
		if u.salvoTimer > 0 {
			u.salvoTimer -= dt
			if u.salvoTimer < 0 {
				u.salvoTimer = 0
			}
		}
		if u.reloadTimer <= 0 && u.salvoLeft > 0 {
			// New reload cycle resets any leftover staggered barrels cleanly
			u.salvoLeft = 0
		}
		if u.targetScanCD > 0 {
			u.targetScanCD--
		}

		wDef, wKey, armed := w.unitWeaponDef(u)
		if !armed || u.Airborne {
			if u.Kind.IsVehicle() && !armed {
				u.TurretAngle = u.Angle
			}
			continue
		}
		uDef := w.gd.Units.Units[u.TypeKey]
		turnRate := unitTurretTurnRate(uDef)

		// Weapons with SetupSec (e.g. wheeled MLRS) must stop and deploy before firing.
		if wDef.SetupSec > 0 {
			if u.Vel.LenSq() > 0.25 {
				u.deployTimer = 0
				u.salvoLeft = 0
			} else if u.deployTimer < wDef.SetupSec {
				u.deployTimer = math.Min(wDef.SetupSec, u.deployTimer+dt)
			}
		}

		var target *Unit
		var sol combat.BallisticSolution
		canShoot := false
		hasGroundAim := false
		var groundAimPos vec.Vec2

		// Priority 1a: explicit OrderAttackGround (force-fire at ground coordinates regardless of LOF)
		if u.order.Kind == OrderAttackGround {
			hasGroundAim = true
			groundAimPos = u.order.Target
			gZ := w.ter.HeightAt(groundAimPos.X, groundAimPos.Y)
			dist := u.Pos.Dist(groundAimPos)
			effR := combat.EffectiveRange(wDef, u.Z, gZ, w.gd.Weapons)
			if dist <= effR && dist >= wDef.MinRange {
				aimAngle := u.TurretAngle
				if dist > 1e-4 {
					aimAngle = groundAimPos.Sub(u.Pos).Angle()
				}
				muzzlePos, muzzleZ := w.unitMuzzleForAim(u, aimAngle, dist, false)
				g := combat.WeaponGravity(wDef, w.gd.Physics.Gravity, w.gd.Weapons)
				if s, ok := combat.SolveBallistic(muzzlePos, muzzleZ, groundAimPos, gZ+0.6, vec.Vec2{}, wDef.ShellSpeed, g, wDef.HighArc); ok {
					sol = s
					canShoot = true
				}
			}
		}

		// Priority 1b: explicit OrderAttackUnit target
		if !hasGroundAim && u.order.Kind == OrderAttackUnit && u.order.TargetUnitID != 0 {
			if tu, ok := w.units[u.order.TargetUnitID]; ok && tu.Kind.IsAlive() && tu.HP > 0 {
				target = tu
				dist := u.Pos.Dist(tu.Pos)
				effR := combat.EffectiveRange(wDef, u.Z, tu.Z, w.gd.Weapons)
				if dist <= effR && dist >= wDef.MinRange {
					if s, clear := w.solveShotToTarget(u, tu, wDef); clear {
						sol = s
						canShoot = true
					}
				}
			}
		}

		// Priority 2: Smart tactical target scoring with overkill avoidance & fire-stance gating
		if !canShoot && !hasGroundAim {
			autoAllowed := u.fireStance == FireAtWill && !uDef.ManualFireOnly
			if !autoAllowed {
				u.targetID = 0
			} else {
				curDoomed := false
				if u.targetID != 0 {
					if tu, ok := w.units[u.targetID]; ok && tu.Kind.IsAlive() && tu.HP > 0 && tu.Team >= 0 && tu.Team != u.Team &&
						(!w.isRobotConcealed(tu) || w.isUnitSpottedByTeam(u.Team, tu)) {
						dist := u.Pos.Dist(tu.Pos)
						effR := combat.EffectiveRange(wDef, u.Z, tu.Z, w.gd.Weapons)
						if dist <= effR && dist >= wDef.MinRange {
							if s, clear := w.solveShotToTarget(u, tu, wDef); clear {
								target = tu
								sol = s
								canShoot = true
								if tu.HP-tu.inFlightDmg <= 0.5 {
									curDoomed = true
								}
							}
						}
					}
					if !canShoot {
						u.targetID = 0
					}
				}

				needRescan := !canShoot || u.targetScanCD == 0 || curDoomed
				if needRescan && (u.Team == 0 || u.Team == 1) {
					u.targetScanCD = 15 // 0.5 s rescan cadence (preserves zeroing-in stickiness)
					bestScore := -1.0
					var bestUnit *Unit
					var bestSol combat.BallisticSolution
					enemies := w.aliveTeam[1-u.Team]
					isArt := wDef.HighArc || wDef.Kind == "artillery"
					clusterR2 := (wDef.BlastRadius * 1.45) * (wDef.BlastRadius * 1.45)

					for _, o := range enemies {
						if o.ID == u.ID || o.HP <= 0 {
							continue
						}
						if w.isRobotConcealed(o) && !w.isUnitSpottedByTeam(u.Team, o) {
							continue
						}
						dSq := u.Pos.DistSq(o.Pos)
						effR := combat.EffectiveRange(wDef, u.Z, o.Z, w.gd.Weapons)
						if dSq > effR*effR || (wDef.MinRange > 0 && dSq < wDef.MinRange*wDef.MinRange) {
							continue
						}
						effDmg := w.expectedShotDamage(u, wDef, o)
						if effDmg <= 0 {
							continue
						}
						clump := 0
						if isArt && clusterR2 > 0 {
							for _, other := range enemies {
								if other.ID != o.ID && other.HP > 0 && o.Pos.DistSq(other.Pos) <= clusterR2 {
									clump++
								}
							}
						}
						sc := combat.ScoreTarget(combat.TargetScoreInput{
							EffectiveDamage:    effDmg,
							TargetHP:           o.HP,
							TargetMaxHP:        o.MaxHP,
							IncomingDamage:     o.inFlightDmg,
							Dist:               math.Sqrt(dSq),
							MaxRange:           effR,
							ThreatDPS:          w.unitThreatDPS(o, u),
							ClusterCount:       clump,
							IsStructure:        o.Kind == EntityStructure,
							IsCurrentTarget:    o.ID == u.targetID,
							ShooterIsArtillery: isArt,
						})
						if sc <= bestScore+1e-9 {
							continue
						}
						// Check ballistic solution & LOF only when candidate can beat current best score
						if s, clear := w.solveShotToTarget(u, o, wDef); clear {
							bestScore = sc
							bestUnit = o
							bestSol = s
						}
					}
					if bestUnit != nil {
						u.targetID = bestUnit.ID
						target = bestUnit
						sol = bestSol
						canShoot = true
					}
				}
			}
		} else if target != nil {
			u.targetID = target.ID
		}

		// Rotate turret smoothly toward aim point. When no target is active, hold the last turret
		// bearing calmly for ~1.6 s before lazily recentering toward hull heading so turrets never
		// whip back and forth on brief rescans or momentary cover occlusion.
		if target != nil || hasGroundAim {
			u.turretHoldTimer = 1.6
			desiredTurret := u.TurretAngle
			if canShoot {
				desiredTurret = sol.Vel.Angle()
			} else if target != nil {
				toT := target.Pos.Sub(u.Pos)
				if toT.LenSq() > 1e-4 {
					desiredTurret = toT.Angle()
				}
			} else {
				toG := groundAimPos.Sub(u.Pos)
				if toG.LenSq() > 1e-4 {
					desiredTurret = toG.Angle()
				}
			}
			maxStep := turnRate * dt
			diff := wrapAngleSim(desiredTurret - u.TurretAngle)
			if math.Abs(diff) <= maxStep {
				u.TurretAngle = wrapAngleSim(desiredTurret)
			} else if diff > 0 {
				u.TurretAngle = wrapAngleSim(u.TurretAngle + maxStep)
			} else {
				u.TurretAngle = wrapAngleSim(u.TurretAngle - maxStep)
			}
		} else if u.turretHoldTimer > 0 {
			u.turretHoldTimer -= dt
			if u.turretHoldTimer < 0 {
				u.turretHoldTimer = 0
			}
		} else {
			desiredTurret := wrapAngleSim(u.Angle)
			maxStep := turnRate * 0.55 * dt
			diff := wrapAngleSim(desiredTurret - u.TurretAngle)
			if math.Abs(diff) <= maxStep {
				u.TurretAngle = desiredTurret
			} else if diff > 0 {
				u.TurretAngle = wrapAngleSim(u.TurretAngle + maxStep)
			} else {
				u.TurretAngle = wrapAngleSim(u.TurretAngle - maxStep)
			}
		}

		// Fire when reloaded (or next staggered twin barrel is ready), aimed, and clear LOF
		staggerReady := u.salvoLeft > 0 && u.salvoTimer <= 0
		freshReady := u.reloadTimer <= 0
		if canShoot && (staggerReady || freshReady) && math.Abs(wrapAngleSim(sol.Vel.Angle()-u.TurretAngle)) <= 0.14 {
			if uDef.FireWhenStopped && u.Vel.LenSq() > 0.25 {
				continue
			}
			if wDef.SetupSec > 0 && u.deployTimer+1e-6 < wDef.SetupSec {
				continue
			}
			tDist := 0.0
			var zeroID uint32
			var zeroTPos vec.Vec2
			if target != nil {
				tDist = u.Pos.Dist(target.Pos)
				zeroID = target.ID
				zeroTPos = target.Pos
			} else if hasGroundAim {
				tDist = u.Pos.Dist(groundAimPos)
				zeroID = zeroGroundSentinel
				zeroTPos = groundAimPos
			}
			muzzlePos, muzzleZ := w.unitMuzzleForAim(u, u.TurretAngle, tDist, true)

			// Static zeroing-in (bracketing): if both shooter and target stay within ZeroInMoveTolerance
			// of where the streak began, each consecutive shot tightens angular dispersion.
			accCfg := w.gd.Weapons.Accuracy
			moveTol := accCfg.ZeroInMoveTolerance
			if moveTol <= 0 {
				moveTol = 4.0
			}
			if zeroID != 0 &&
				u.zeroTargetID == zeroID &&
				u.Pos.Dist(u.zeroShooterPos) <= moveTol &&
				zeroTPos.Dist(u.zeroTargetPos) <= moveTol {
				// Stay locked on current bracketing streak
			} else if zeroID != 0 {
				u.zeroTargetID = zeroID
				u.zeroShooterPos = u.Pos
				u.zeroTargetPos = zeroTPos
				u.zeroShots = 0
			} else {
				u.zeroTargetID = 0
				u.zeroShots = 0
			}

			baseSpread := wDef.SpreadRad
			if baseSpread <= 0 {
				baseSpread = 0.045
			}
			zeroMult := combat.ZeroInMultiplier(u.zeroShots, accCfg)
			robotBallistic := target != nil && wDef.Kind == "ballistic" && w.gd.Units.Units[target.TypeKey].Robot
			if robotBallistic {
				if minM := accCfg.EffectiveRobotZeroInMinMult(); zeroMult < minM {
					zeroMult = minM
				}
			}
			effSpread := baseSpread * zeroMult
			if robotBallistic {
				effSpread *= accCfg.EffectiveRobotBallisticSpreadMult()
			}
			moveBonus := accCfg.MovingSpreadBonus
			if moveBonus <= 0 {
				moveBonus = 0.65
			}
			moveFrac := 0.0
			if uDef.Speed > 0.1 {
				moveFrac = u.Vel.Len() / uDef.Speed
			}
			instab := u.suspensionInstability()
			if moveFrac > 0.08 || instab > 0.04 {
				effSpread *= 1.0 + moveBonus*vec.Clamp(moveFrac+instab*0.80, 0, 1.5)
			}
			elevRatio := accCfg.ElevationSpreadRatio
			if elevRatio <= 0 {
				elevRatio = 0.45
			}

			salvo := wDef.Salvo
			if salvo < 1 {
				salvo = 1
			}
			barrelSpacing := 0.54 // matches ±0.27u twin-barrel spacing in client/render/models/heavy_tank.go
			if u.TypeKey == "super_heavy_tank" {
				barrelSpacing = 1.20
			} else if u.TypeKey == "missile_launcher" {
				barrelSpacing = 0.56 // 4-tube rocket pod lateral spacing
			}
			perp := vec.FromAngle(u.TurretAngle).Perp()

			var shotTargetID uint32
			if target != nil {
				shotTargetID = target.ID
			}
			recordInFlight := func(shots int) {
				if target != nil && shots > 0 {
					target.inFlightDmg += w.expectedShotDamage(u, wDef, target) * float64(shots)
				}
			}

			if staggerReady {
				// Staggered alternating follow-up barrel: fresh independent aim & dispersion
				bIdx := u.salvoBarrel
				off := (float64(bIdx) - float64(salvo-1)*0.5) * barrelSpacing
				spawnPos := muzzlePos.Add(perp.Scale(off))
				yawNoise := (w.randSigned() + w.randSigned()) * 0.5
				pitchNoise := (w.randSigned() + w.randSigned()) * 0.5
				launchVel, launchVZ := combat.ApplyBallisticSpread(
					sol.Vel, sol.VZ,
					yawNoise*effSpread,
					pitchNoise*effSpread*elevRatio,
				)
				w.spawnProjectile(u, shotTargetID, wKey, wDef, spawnPos, muzzleZ, launchVel, launchVZ, bIdx%2, 1.0)
				recordInFlight(1)
				u.salvoLeft--
				u.salvoBarrel = (bIdx + 1) % salvo
				if u.salvoLeft > 0 {
					u.salvoTimer = wDef.SalvoDelaySec
				}
				if zeroID != 0 {
					u.zeroShots++
				}
			} else if salvo > 1 && wDef.SalvoDelaySec > 0 {
				// Start a staggered alternating twin-barrel burst (barrel 0 now, remaining after SalvoDelaySec)
				off := -float64(salvo-1) * 0.5 * barrelSpacing
				spawnPos := muzzlePos.Add(perp.Scale(off))
				yawNoise := (w.randSigned() + w.randSigned()) * 0.5
				pitchNoise := (w.randSigned() + w.randSigned()) * 0.5
				launchVel, launchVZ := combat.ApplyBallisticSpread(
					sol.Vel, sol.VZ,
					yawNoise*effSpread,
					pitchNoise*effSpread*elevRatio,
				)
				w.spawnProjectile(u, shotTargetID, wKey, wDef, spawnPos, muzzleZ, launchVel, launchVZ, 0, 1.0)
				recordInFlight(1)
				u.salvoLeft = salvo - 1
				u.salvoBarrel = 1 % salvo
				u.salvoTimer = wDef.SalvoDelaySec
				u.reloadTimer = wDef.ReloadSec
				if zeroID != 0 {
					u.zeroShots++
				}
			} else {
				// Single barrel OR simultaneous multi-barrel salvo (salvoDelaySec == 0):
				// share ONE rolled dispersion so simultaneous shells fly strictly parallel!
				yawNoise := (w.randSigned() + w.randSigned()) * 0.5
				pitchNoise := (w.randSigned() + w.randSigned()) * 0.5
				launchVel, launchVZ := combat.ApplyBallisticSpread(
					sol.Vel, sol.VZ,
					yawNoise*effSpread,
					pitchNoise*effSpread*elevRatio,
				)
				recoilScale := 1.0 / float64(salvo)
				for sIdx := 0; sIdx < salvo; sIdx++ {
					spawnPos := muzzlePos
					if salvo > 1 {
						off := (float64(sIdx) - float64(salvo-1)*0.5) * barrelSpacing
						spawnPos = muzzlePos.Add(perp.Scale(off))
					}
					w.spawnProjectile(u, shotTargetID, wKey, wDef, spawnPos, muzzleZ, launchVel, launchVZ, -1, recoilScale)
				}
				recordInFlight(salvo)
				u.reloadTimer = wDef.ReloadSec
				if zeroID != 0 {
					u.zeroShots++
				}
			}
		}
	}

	// 2. Step all in-flight projectiles at physics substep rate (60 Hz)
	if len(w.projectiles) > 0 {
		substeps := w.gd.Physics.Substeps
		if substeps < 1 {
			substeps = 2
		}
		subDt := dt / float64(substeps)
		g := w.gd.Physics.Gravity
		if g <= 0 {
			g = 30.0
		}
		mapW := float64(w.ter.Width - 1)
		mapH := float64(w.ter.Height - 1)
		waterLevel := w.ter.WaterLevel

		active := w.projectiles[:0]
		var nearHitBuf [16]*Unit
		for _, p := range w.projectiles {
			pg := p.Gravity
			if pg <= 0 {
				pg = g
			}
			// Pre-filter hittable entities once against this projectile's 1-tick horizontal AABB
			endX := p.Pos.X + p.Vel.X*dt
			endY := p.Pos.Y + p.Vel.Y*dt
			pMinX := math.Min(p.Pos.X, endX)
			pMaxX := math.Max(p.Pos.X, endX)
			pMinY := math.Min(p.Pos.Y, endY)
			pMaxY := math.Max(p.Pos.Y, endY)
			nearHit := nearHitBuf[:0]
			for _, o := range w.hittableUnits {
				if o.ID == p.ShooterID {
					continue
				}
				br := o.Radius
				if o.PartKind.IsBoxObstacle() {
					if hr := math.Hypot(o.HalfExtents.X, o.HalfExtents.Y); hr > br {
						br = hr
					}
				}
				pad := br + 0.5
				if o.Pos.X < pMinX-pad || o.Pos.X > pMaxX+pad || o.Pos.Y < pMinY-pad || o.Pos.Y > pMaxY+pad {
					continue
				}
				nearHit = append(nearHit, o)
			}
			isHighArcProj := p.Kind == "artillery" || (p.Kind == "rocket" && w.gd.Weapons.Weapons[p.WeaponKey].HighArc)
			entityHitAt := func(pos vec.Vec2, z float64, shooterID uint32, age float64) uint32 {
				for _, o := range nearHit {
					if w.entityPointHitForShot(o, pos, z, isHighArcProj) {
						return o.ID
					}
				}
				return 0
			}

			var hit combat.HitResult
			for s := 0; s < substeps && hit.Kind == combat.HitNone; s++ {
				hit = combat.StepProjectile(p, subDt, pg, mapW, mapH, waterLevel, w.ter.HeightAt, entityHitAt)
			}
			switch hit.Kind {
			case combat.HitNone:
				active = append(active, p)
			case combat.HitEntity, combat.HitTerrain, combat.HitWater:
				w.applyProjectileImpact(p, hit)
			case combat.HitOutOfBounds:
				// Discard silently
			}
		}
		w.projectiles = active
	}

	// 3. Expire short-lived muzzle shot events (> 0.25 s old)
	if len(w.shots) > 0 {
		keep := w.shots[:0]
		maxTicks := int64(w.gd.Physics.TickRate / 4)
		if maxTicks < 4 {
			maxTicks = 4
		}
		for _, sh := range w.shots {
			if w.tick-sh.Tick <= maxTicks {
				keep = append(keep, sh)
			}
		}
		w.shots = keep
	}
}

func (w *World) effectiveDirectDamage(p *combat.Projectile, target *Unit) float64 {
	dmg := p.Damage
	if dmg <= 0 || target == nil {
		return 0
	}
	wDef := w.gd.Weapons.Weapons[p.WeaponKey]
	uDef := w.gd.Units.Units[target.TypeKey]

	// 1. Small-arms / anti-soft weapons deal reduced damage against armored targets (tanks, turrets, structures).
	if wDef.ArmoredMult > 0 && !uDef.IsSoftArmor() {
		dmg *= wDef.ArmoredMult
	}

	// 2. Directional 50/50 hull + turret armor on vehicles with directionalArmor (tanks only; not buggies/artillery/robots).
	if target.Kind == EntityVehicle && uDef.DirectionalArmor && p.Vel.LenSq() > 1e-4 {
		dmg *= combat.FacingArmorMultiplier(target.Angle, target.TurretAngle, p.Vel, w.gd.Weapons.FacingArmor)
	}
	// 3. Directional cover damage reduction for robots hugging trees, walls, ruins, or buildings.
	if uDef.Robot {
		dmg *= w.robotDirectionalCoverMult(target, p.StartPos)
	}
	return dmg
}

func (w *World) recordEnemyAttack(victim *Unit, p *combat.Projectile) {
	if victim == nil || p == nil || !victim.Kind.IsAlive() || p.Team == victim.Team || p.Team < 0 {
		return
	}
	victim.lastAttackedTick = w.tick
	victim.lastAttackerID = p.ShooterID
	victim.lastAttackerTeam = p.Team
	if sh, ok := w.units[p.ShooterID]; ok && sh.Kind.IsAlive() {
		victim.lastAttackerPos = sh.Pos
	} else {
		victim.lastAttackerPos = p.StartPos
	}
	w.maybeEmitUnderAttackAlert(victim)
}

func (w *World) applyProjectileImpact(p *combat.Projectile, hit combat.HitResult) {
	isBullet := p.Kind == "bullet"

	// 1. Direct entity hit takes scaled shell/bullet damage (no double-counting with blast splash)
	var directID uint32
	if hit.Kind == combat.HitEntity && hit.EntityID != 0 {
		directID = hit.EntityID
		if u, ok := w.units[directID]; ok && !u.Indestructible {
			dmg := w.effectiveDirectDamage(p, u)
			w.applyStructureOrUnitDamage(u, dmg)
			w.recordEnemyAttack(u, p)
			u.lastBlastPos = hit.Pos
			u.hasBlastPos = true
			u.lastBreakCause = BreakInternalCookOff
			if p.Vel.LenSq() > 1e-4 {
				u.lastHitDir = p.Vel.Norm()
			} else {
				u.lastHitDir = w.randDir()
			}
			if isBullet {
				u.lastHitStrength = 0.15
			} else {
				u.lastHitStrength = vec.Clamp(p.BlastImpulse/180.0, 0.35, 1.0)
				u.blastKickTick = w.tick
				w.kickBlastSuspension(u, u.lastHitStrength*0.85)
			}
		}
	}

	// Small-arms bullets do not create explosive radial shockwaves or cannon fireballs.
	if isBullet {
		bedZ := w.ter.HeightAt(hit.Pos.X, hit.Pos.Y)
		if hit.Kind == combat.HitWater || bedZ < w.ter.WaterLevel-0.05 {
			w.blasts = append(w.blasts, BlastEvent{
				Tick:       w.tick,
				Pos:        hit.Pos,
				Z:          w.ter.WaterLevel + 0.10,
				Radius:     0.65,
				InWater:    true,
				SplashOnly: true,
			})
		}
		return
	}

	// 2. Radial blast knockback + splash damage (including friendly fire, water damping, terrain occlusion)
	bedZ := w.ter.HeightAt(hit.Pos.X, hit.Pos.Y)
	inWater := hit.Kind == combat.HitWater || bedZ < w.ter.WaterLevel-0.05
	if !inWater && p.BlastRadius >= 4.2 {
		w.ter.PaintSurfaceFootprint(nil, hit.Pos, math.Max(1.6, p.BlastRadius*0.42), "scorched")
	}
	blastZ := hit.Z + 0.35
	radius := math.Max(1.0, p.BlastRadius)
	impulse := p.BlastImpulse
	splashMaxDmg := p.Damage * 0.85
	upwardRatio := 0.58
	if inWater {
		blastZ = w.ter.WaterLevel + 0.15
		impulse *= 0.65
		splashMaxDmg *= 0.72
		upwardRatio *= 1.15
	}

	seed := w.nextRand()
	hits := w.phys.Explode(hit.Pos, blastZ, radius, impulse, upwardRatio, splashMaxDmg, seed)
	w.blasts = append(w.blasts, BlastEvent{
		Tick:    w.tick,
		Pos:     hit.Pos,
		Z:       blastZ,
		Radius:  math.Max(1.6, radius*1.35),
		InWater: inWater,
	})
	// Explosive cannon, rocket, and artillery impacts damage intact 3D bridge segments.
	w.DamageBridgeAt(hit.Pos, math.Max(2.2, radius), p.Damage)

	for _, h := range hits {
		uid, ok := w.bodyToUnit[h.ID]
		if !ok {
			continue
		}
		u, exists := w.units[uid]
		if !exists {
			continue
		}
		if uid != directID && !u.Indestructible {
			splashDmg := h.Damage * w.robotDirectionalCoverMult(u, hit.Pos)
			w.applyStructureOrUnitDamage(u, splashDmg)
			w.recordEnemyAttack(u, p)
			u.lastBlastPos = hit.Pos
			u.hasBlastPos = true
			u.lastBreakCause = BreakExternalBlast
			dir := u.Pos.Sub(hit.Pos)
			if dir.LenSq() > 1e-6 {
				u.lastHitDir = dir.Norm()
			} else {
				u.lastHitDir = w.randDir()
			}
			strength := vec.Clamp(1.0-h.Distance/math.Max(1, radius), 0.15, 1.0)
			u.lastHitStrength = strength
			u.blastKickTick = w.tick
			w.kickBlastSuspension(u, strength*0.75)
		}
	}
}
