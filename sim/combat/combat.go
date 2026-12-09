package combat

import (
	"math"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/vec"
)

const highArcTanTheta = 1.18 // ~49.7 deg howitzer elevation

// WeaponGravity returns the ballistic gravity used when solving and stepping projectiles for
// wDef. Direct-fire weapons use baseGravity; high-arc artillery scales effective gravity with
// ShellSpeed so shellSpeed in weapons.json linearly controls flight speed across [minRange..range]
// while preserving the ~50 deg high-arc clearance over hills and cliffs.
func WeaponGravity(wDef data.WeaponDef, baseGravity float64, cfg data.WeaponsConfig) float64 {
	if baseGravity <= 0 {
		baseGravity = 30.0
	}
	if !wDef.HighArc || wDef.Range <= 0 || wDef.ShellSpeed <= 0 {
		return baseGravity
	}
	capBonus := cfg.HighGroundRangeBonusCap
	if capBonus < 0 {
		capBonus = 0
	}
	maxHoriz := wDef.Range * (1.0 + capBonus)
	sin2Theta := (2.0 * highArcTanTheta) / (1.0 + highArcTanTheta*highArcTanTheta)
	gMatch := (wDef.ShellSpeed * wDef.ShellSpeed * sin2Theta) / maxHoriz
	if gMatch > baseGravity {
		return gMatch
	}
	return baseGravity
}

// EffectiveRange computes a weapon's horizontal firing range including the data-driven
// high-ground bonus from weapons.json (capped at HighGroundRangeBonusCap).
func EffectiveRange(wDef data.WeaponDef, shooterZ, targetZ float64, cfg data.WeaponsConfig) float64 {
	if wDef.Range <= 0 {
		return 0
	}
	dh := shooterZ - targetZ
	if dh <= 0 || cfg.HighGroundRangeBonusPerUnit <= 0 {
		return wDef.Range
	}
	bonus := dh * cfg.HighGroundRangeBonusPerUnit
	if cfg.HighGroundRangeBonusCap > 0 && bonus > cfg.HighGroundRangeBonusCap {
		bonus = cfg.HighGroundRangeBonusCap
	}
	return wDef.Range * (1.0 + bonus)
}

// ZeroInMultiplier returns the spread multiplier after consecutiveZeroShots consecutive shots
// where both shooter and target stayed within AccuracyConfig.ZeroInMoveTolerance.
func ZeroInMultiplier(consecutiveZeroShots int, cfg data.AccuracyConfig) float64 {
	if consecutiveZeroShots <= 0 {
		return 1.0
	}
	factor := cfg.ZeroInFactorPerShot
	if factor <= 0 || factor >= 1.0 {
		factor = 0.62
	}
	minMult := cfg.ZeroInMinMult
	if minMult <= 0 || minMult > 1.0 {
		minMult = 0.14
	}
	m := math.Pow(factor, float64(consecutiveZeroShots))
	if m < minMult {
		return minMult
	}
	return m
}

// ApplyBallisticSpread perturbs a launch velocity (vel, vz) by horizontal yawErr (radians) and
// vertical pitchErr (radians) while preserving the projectile's total launch speed.
func ApplyBallisticSpread(vel vec.Vec2, vz, yawErr, pitchErr float64) (vec.Vec2, float64) {
	if yawErr == 0 && pitchErr == 0 {
		return vel, vz
	}
	hSpd := vel.Len()
	totSpd := math.Hypot(hSpd, vz)
	if totSpd < 1e-4 {
		return vel, vz
	}
	var dir vec.Vec2
	if hSpd > 1e-4 {
		dir = vel.Scale(1.0 / hSpd).Rotate(yawErr)
	} else {
		dir = vec.FromAngle(yawErr)
	}
	elev := math.Atan2(vz, hSpd) + pitchErr
	const maxElev = math.Pi*0.5 - 0.05
	if elev > maxElev {
		elev = maxElev
	} else if elev < -maxElev {
		elev = -maxElev
	}
	return dir.Scale(totSpd * math.Cos(elev)), totSpd * math.Sin(elev)
}

// BallisticSolution holds the launch velocity vector and predicted flight duration for a shell.
type BallisticSolution struct {
	Vel        vec.Vec2 // horizontal velocity (world units/s)
	VZ         float64  // initial vertical velocity (world units/s)
	FlightTime float64  // predicted time to reach aim point (seconds)
	AimPos     vec.Vec2 // leaded horizontal aim point
	AimZ       float64  // target vertical aim height
}

// SolveBallistic solves the 3D parabolic trajectory from (startPos, startZ) to a possibly moving
// target at (targetPos, targetZ) with horizontal velocity targetVel, given projectile speed and
// downward gravity (> 0). Uses 2-pass iterative lead prediction and returns (sol, true) when a
// real ballistic solution exists.
func SolveBallistic(
	startPos vec.Vec2,
	startZ float64,
	targetPos vec.Vec2,
	targetZ float64,
	targetVel vec.Vec2,
	speed, gravity float64,
	highArc bool,
) (BallisticSolution, bool) {
	if speed <= 0.1 {
		return BallisticSolution{}, false
	}
	if gravity < 0 {
		gravity = 0
	}

	aimPos := targetPos
	var sol BallisticSolution
	for iter := 0; iter < 3; iter++ {
		s, ok := solveStaticBallistic(startPos, startZ, aimPos, targetZ, speed, gravity, highArc)
		if !ok {
			return BallisticSolution{}, false
		}
		sol = s
		if targetVel.LenSq() < 1e-4 {
			break
		}
		// Predict target horizontal displacement over flight time (clamped to avoid wild lead on long arcs)
		leadT := math.Min(s.FlightTime, 2.5)
		aimPos = targetPos.Add(targetVel.Scale(leadT))
	}
	sol.AimPos = aimPos
	sol.AimZ = targetZ
	return sol, true
}

func solveStaticBallistic(
	startPos vec.Vec2,
	startZ float64,
	targetPos vec.Vec2,
	targetZ float64,
	speed, gravity float64,
	highArc bool,
) (BallisticSolution, bool) {
	delta := targetPos.Sub(startPos)
	horiz := delta.Len()
	dz := targetZ - startZ

	if horiz < 1e-4 {
		if dz >= 0 {
			return BallisticSolution{Vel: vec.Vec2{}, VZ: speed, FlightTime: dz / speed}, true
		}
		return BallisticSolution{Vel: vec.Vec2{}, VZ: -speed, FlightTime: (-dz) / speed}, true
	}

	dir := delta.Scale(1.0 / horiz)
	if gravity <= 1e-6 {
		dist3 := math.Hypot(horiz, dz)
		t := dist3 / speed
		return BallisticSolution{
			Vel:        dir.Scale(horiz / t),
			VZ:         dz / t,
			FlightTime: t,
		}, true
	}

	// High-arc artillery uses variable propellant charge at a ~49-54 deg howitzer elevation so
	// shells cleanly clear hills and cliffs across the full [minRange..range] band without soaring
	// into the top-down camera near-clip plane (falling back to fixed-speed quadratic near max range).
	if highArc {
		tanTheta := highArcTanTheta
		if dz > 2.0 {
			tanTheta = math.Max(tanTheta, dz/horiz+0.75)
		}
		drop := horiz*tanTheta - dz
		if drop > 0.5 {
			t := math.Sqrt(2.0 * drop / gravity)
			vHoriz := horiz / t
			vz := vHoriz * tanTheta
			if math.Hypot(vHoriz, vz) <= speed*1.02 {
				return BallisticSolution{
					Vel:        dir.Scale(vHoriz),
					VZ:         vz,
					FlightTime: t,
				}, true
			}
		}
	}

	// Solve tan(theta) quadratic: (g*x^2 / (2*v^2)) * u^2 - x*u + (dz + g*x^2/(2*v^2)) = 0
	// Simplified via v^4 - g*(g*x^2 + 2*dz*v^2) >= 0
	v2 := speed * speed
	v4 := v2 * v2
	disc := v4 - gravity*(gravity*horiz*horiz+2.0*dz*v2)
	if disc < 0 {
		return BallisticSolution{}, false
	}
	root := math.Sqrt(disc)
	var tanTheta float64
	if highArc {
		tanTheta = (v2 + root) / (gravity * horiz)
	} else {
		tanTheta = (v2 - root) / (gravity * horiz)
	}

	cosTheta := 1.0 / math.Sqrt(1.0+tanTheta*tanTheta)
	sinTheta := tanTheta * cosTheta
	vHoriz := speed * cosTheta
	if vHoriz < 1e-4 {
		return BallisticSolution{}, false
	}
	t := horiz / vHoriz
	return BallisticSolution{
		Vel:        dir.Scale(vHoriz),
		VZ:         speed * sinTheta,
		FlightTime: t,
	}, true
}

// CheckLineOfFire marches a predicted ballistic arc in steps of at most maxStep (clamped to <= 0.5
// world units when maxStep <= 0) and returns true iff blockedAt never returns true along the flight
// path (skipping an initial muzzle-clearance margin and the final target impact margin).
func CheckLineOfFire(
	startPos vec.Vec2,
	startZ float64,
	sol BallisticSolution,
	gravity float64,
	maxStep float64,
	blockedAt func(pos vec.Vec2, z float64) bool,
) bool {
	if blockedAt == nil || sol.FlightTime <= 0 {
		return true
	}
	if maxStep <= 0 || maxStep > 0.5 {
		maxStep = 0.5
	}
	horizDist := sol.Vel.Len() * sol.FlightTime
	steps := int(math.Ceil(horizDist / maxStep))
	if steps < 4 {
		steps = 4
	}
	// Skip the very first step right inside the shooter's muzzle and stop slightly before the
	// target center so the intended target hull itself isn't mistaken for an occluder.
	for i := 1; i < steps; i++ {
		frac := float64(i) / float64(steps)
		t := frac * sol.FlightTime
		p := startPos.Add(sol.Vel.Scale(t))
		z := startZ + sol.VZ*t - 0.5*gravity*t*t
		if blockedAt(p, z) {
			return false
		}
	}
	return true
}

// Projectile represents an in-flight ballistic shell tracked deterministically in sim.
type Projectile struct {
	ID           uint32
	Kind         string // weapon kind ("ballistic", "bullet", "artillery", etc.; extensible for future rockets)
	WeaponKey    string
	ShooterID    uint32
	TargetID     uint32 // intended target entity ID for overkill-avoidance in-flight damage tracking (0 for ground fire)
	Team         int
	StartPos     vec.Vec2
	Pos          vec.Vec2
	PrevPos      vec.Vec2
	Z            float64
	PrevZ        float64
	Vel          vec.Vec2
	VZ           float64
	Gravity      float64
	Damage       float64
	BlastRadius  float64
	BlastImpulse float64
	Age          float64
	MaxAge       float64
}

// HitKind classifies what stopped a projectile in flight.
type HitKind uint8

const (
	HitNone HitKind = iota
	HitTerrain
	HitWater
	HitEntity
	HitOutOfBounds
)

// HitResult describes the first impact along a projectile's swept substep segment.
type HitResult struct {
	Kind     HitKind
	Pos      vec.Vec2
	Z        float64
	EntityID uint32
}

// StepProjectile advances p by dt under downward gravity, sampling the swept 3D segment at
// intervals of at most 0.5 world units against map bounds, terrain height, water surface, and
// entity hit checks. Updates p.Pos, p.Z, p.VZ, and p.Age in place.
func StepProjectile(
	p *Projectile,
	dt, gravity float64,
	mapW, mapH, waterLevel float64,
	heightAt func(x, y float64) float64,
	entityHitAt func(pos vec.Vec2, z float64, shooterID uint32, age float64) uint32,
) HitResult {
	startPos := p.Pos
	startZ := p.Z
	endPos := startPos.Add(p.Vel.Scale(dt))
	endZ := startZ + p.VZ*dt - 0.5*gravity*dt*dt
	endVZ := p.VZ - gravity*dt
	startAge := p.Age
	endAge := startAge + dt

	segLen := math.Hypot(endPos.Dist(startPos), endZ-startZ)
	steps := int(math.Ceil(segLen / 0.45))
	if steps < 1 {
		steps = 1
	}

	for i := 1; i <= steps; i++ {
		frac := float64(i) / float64(steps)
		t := frac * dt
		pos := startPos.Add(p.Vel.Scale(t))
		z := startZ + p.VZ*t - 0.5*gravity*t*t

		if pos.X < 0 || pos.X > mapW || pos.Y < 0 || pos.Y > mapH {
			p.Pos = pos
			p.Z = z
			p.VZ = p.VZ - gravity*t
			p.Age = startAge + t
			return HitResult{Kind: HitOutOfBounds, Pos: pos, Z: z}
		}

		if entityHitAt != nil {
			if eid := entityHitAt(pos, z, p.ShooterID, startAge+t); eid != 0 {
				p.Pos = pos
				p.Z = z
				p.VZ = p.VZ - gravity*t
				p.Age = startAge + t
				return HitResult{Kind: HitEntity, Pos: pos, Z: z, EntityID: eid}
			}
		}

		if heightAt != nil {
			groundZ := heightAt(pos.X, pos.Y)
			if z <= groundZ {
				p.Pos = pos
				p.Z = groundZ
				p.VZ = p.VZ - gravity*t
				p.Age = startAge + t
				if groundZ < waterLevel-0.05 {
					return HitResult{Kind: HitWater, Pos: pos, Z: waterLevel}
				}
				return HitResult{Kind: HitTerrain, Pos: pos, Z: groundZ}
			}
			if waterLevel > 0 && groundZ < waterLevel-0.05 && z <= waterLevel {
				p.Pos = pos
				p.Z = waterLevel
				p.VZ = p.VZ - gravity*t
				p.Age = startAge + t
				return HitResult{Kind: HitWater, Pos: pos, Z: waterLevel}
			}
		}
	}

	p.Pos = endPos
	p.Z = endZ
	p.VZ = endVZ
	p.Age = endAge
	if p.MaxAge > 0 && p.Age >= p.MaxAge {
		return HitResult{Kind: HitOutOfBounds, Pos: endPos, Z: endZ}
	}
	return HitResult{Kind: HitNone}
}

func facingArcMultiplier(facingAngle float64, hitDir vec.Vec2, fa data.FacingArmorConfig) float64 {
	// Incoming projectile velocity points opposite facing forward when striking the frontal arc.
	// Default split: Front 150° (±75°), Sides 60° + 60° (75°..135°), Rear 90° (±45°).
	frontCos := math.Cos(0.5 * fa.EffectiveFrontDeg() * math.Pi / 180.0)
	rearCos := math.Cos(0.5 * fa.EffectiveRearDeg() * math.Pi / 180.0)
	dot := vec.FromAngle(facingAngle).Dot(hitDir)
	switch {
	case dot <= -frontCos:
		return fa.Front
	case dot >= rearCos:
		return fa.Rear
	default:
		return fa.Side
	}
}

// FacingArmorMultiplier computes the 50/50 hull + turret directional armor damage multiplier
// for a vehicle struck by a projectile traveling along hitVel.
func FacingArmorMultiplier(hullAngle, turretAngle float64, hitVel vec.Vec2, fa data.FacingArmorConfig) float64 {
	if fa.Front <= 0 || hitVel.LenSq() <= 1e-6 {
		return 1.0
	}
	hitDir := hitVel.Norm()
	return 0.5*facingArcMultiplier(hullAngle, hitDir, fa) + 0.5*facingArcMultiplier(turretAngle, hitDir, fa)
}
