package sim

import (
	"math"

	"github.com/whisk/project-aa/vec"
)

// resetUnitSuspension zeroes all sprung hull/turret displacements and velocities.
func resetUnitSuspension(u *Unit) {
	u.SuspZ, u.SuspVZ = 0, 0
	u.SuspPitch, u.SuspPitchVel = 0, 0
	u.SuspRoll, u.SuspRollVel = 0, 0
}

// kickBlastSuspension compresses a living vehicle's hull down into its tracks and rocks
// the hull+turret away from an explosion shockwave (scaled by suspension compliance).
func (w *World) kickBlastSuspension(u *Unit, strength float64) {
	if !u.Kind.IsVehicle() || w.gd.Units.Units[u.TypeKey].Robot {
		return
	}
	_, _, _, comp := w.unitSuspension(u)
	fwd := vec.FromAngle(u.Angle)
	right := fwd.Perp()
	u.SuspVZ -= (2.8 + 3.4*strength) * comp
	u.SuspPitchVel += u.lastHitDir.Dot(fwd) * (1.8 + 2.4*strength) * comp
	u.SuspRollVel -= u.lastHitDir.Dot(right) * (2.0 + 2.6*strength) * comp
}

// kickLandingSuspension compresses a living vehicle's suspension on ground touchdown.
func (w *World) kickLandingSuspension(u *Unit, impactSpeed float64) {
	if !u.Kind.IsVehicle() || impactSpeed <= 2.0 || w.gd.Units.Units[u.TypeKey].Robot {
		return
	}
	_, _, _, comp := w.unitSuspension(u)
	u.SuspVZ -= vec.Clamp(impactSpeed*0.30, 1.2, 5.5) * comp
	u.SuspPitchVel += w.randSigned() * vec.Clamp(impactSpeed*0.10, 0.3, 1.6) * comp
	u.SuspRollVel += w.randSigned() * vec.Clamp(impactSpeed*0.10, 0.3, 1.6) * comp
}

// kickRecoilSuspension rocks a vehicle's sprung hull backward opposite the fired gun barrel.
func (w *World) kickRecoilSuspension(u *Unit, aimAngle, blastImpulse float64) {
	if !u.Kind.IsVehicle() || w.gd.Units.Units[u.TypeKey].Robot {
		return
	}
	_, _, _, comp := w.unitSuspension(u)
	recoilDir := vec.FromAngle(aimAngle + math.Pi)
	fwd := vec.FromAngle(u.Angle)
	right := fwd.Perp()
	str := vec.Clamp(blastImpulse/70.0, 0.45, 2.5)
	u.SuspVZ -= 0.75 * str * comp
	u.SuspPitchVel += recoilDir.Dot(fwd) * 2.45 * str * comp
	u.SuspRollVel -= recoilDir.Dot(right) * 2.55 * str * comp
}

// stepUnitSuspension advances the damped harmonic suspension for a living vehicle
// (hull + turret bounce & rock over grounded tracks), responding to terrain roughness,
// hill/ramp crests, braking/acceleration, and obstacle bumps.
func (w *World) stepUnitSuspension(u *Unit, prevVel vec.Vec2, dt float64) {
	if !u.Kind.IsVehicle() || w.gd.Units.Units[u.TypeKey].Robot {
		resetUnitSuspension(u)
		return
	}

	stiff, damp, travel, comp := w.unitSuspension(u)
	if !u.Airborne && !u.Sinking {
		fwd := vec.FromAngle(u.Angle)
		right := fwd.Perp()
		speed := u.Vel.Len()

		// (a) Inertial braking, sudden stops, acceleration squat, and obstacle/vehicle bumps
		if u.blastKickTick != w.tick {
			dv := u.Vel.Sub(prevVel)
			dvFwd := dv.Dot(fwd)
			dvLat := dv.Dot(right)

			if math.Abs(dvFwd) > 0.14 {
				// Braking or front bump (dvFwd < 0) pitches nose down (negative pitch);
				// hard acceleration (dvFwd > 0) squats rear (positive pitch).
				u.SuspPitchVel += vec.Clamp(dvFwd, -9.0, 9.0) * 0.44 * comp
				if math.Abs(dvFwd) > 0.65 {
					// Sharp sudden stop or obstacle impact jolts vertical suspension too
					jolt := math.Min(4.5, math.Abs(dvFwd)-0.55)
					u.SuspVZ -= jolt * 0.42 * comp
				}
			}
			if math.Abs(dvLat) > 0.22 {
				u.SuspRollVel -= vec.Clamp(dvLat, -9.0, 9.0) * 0.48 * comp
				if math.Abs(dvLat) > 0.85 {
					jolt := math.Min(4.0, math.Abs(dvLat)-0.75)
					u.SuspVZ -= jolt * 0.34 * comp
				}
			}
		}

		// (b) Rolling terrain roughness (surface roughness in surfaces.json + spatial micro-bumps)
		if speed > 0.35 {
			uDef := w.gd.Units.Units[u.TypeKey]
			surf := w.ter.SurfaceAt(u.Pos.X, u.Pos.Y)
			rough := surf.Roughness
			if rough <= 0 {
				rough = 0.4
			}
			speedFrac := vec.Clamp(speed/math.Max(2.0, uDef.Speed), 0, 1.35)
			halfL := u.Radius * 0.90
			halfW := u.Radius * 0.72

			bFL := terrainRipple(u.Pos.Add(fwd.Scale(halfL)).Sub(right.Scale(halfW)))
			bFR := terrainRipple(u.Pos.Add(fwd.Scale(halfL)).Add(right.Scale(halfW)))
			bBL := terrainRipple(u.Pos.Sub(fwd.Scale(halfL)).Sub(right.Scale(halfW)))
			bBR := terrainRipple(u.Pos.Sub(fwd.Scale(halfL)).Add(right.Scale(halfW)))

			bAvg := 0.25 * (bFL + bFR + bBL + bBR)
			bPitch := 0.5 * ((bFL + bFR) - (bBL + bBR))
			bRoll := 0.5 * ((bFL + bBL) - (bFR + bBR))

			amp := rough * speedFrac * comp
			u.SuspVZ += bAvg * amp * 30.0 * dt
			u.SuspPitchVel += bPitch * amp * 19.0 * dt
			u.SuspRollVel += bRoll * amp * 21.0 * dt
		}

		// (c) Macro heightmap slope/crest transitions (hills, dells, and ramp entries/exits)
		halfL := u.Radius * 0.90
		halfW := u.Radius * 0.72
		zF := w.ter.HeightAt(u.Pos.X+fwd.X*halfL, u.Pos.Y+fwd.Y*halfL)
		zB := w.ter.HeightAt(u.Pos.X-fwd.X*halfL, u.Pos.Y-fwd.Y*halfL)
		zL := w.ter.HeightAt(u.Pos.X-right.X*halfW, u.Pos.Y-right.Y*halfW)
		zR := w.ter.HeightAt(u.Pos.X+right.X*halfW, u.Pos.Y+right.Y*halfW)
		gPitch := math.Atan2(zF-zB, 2.0*halfL)
		gRoll := math.Atan2(zL-zR, 2.0*halfW)
		if u.hasPrevGround && speed > 0.35 {
			dgPitch := vec.Clamp(gPitch-u.prevGroundPitch, -0.35, 0.35)
			dgRoll := vec.Clamp(gRoll-u.prevGroundRoll, -0.35, 0.35)
			if math.Abs(dgPitch) > 0.004 {
				u.SuspPitchVel -= dgPitch * 7.5 * comp
				u.SuspVZ -= dgPitch * 2.8 * comp
			}
			if math.Abs(dgRoll) > 0.004 {
				u.SuspRollVel -= dgRoll * 7.5 * comp
			}
		}
		u.prevGroundPitch = gPitch
		u.prevGroundRoll = gRoll
		u.hasPrevGround = true
	} else {
		u.hasPrevGround = false
	}

	// Exact spring-damper integration parameterized by per-unit (stiffness, damping, travel)
	kZ := 185.0 * stiff
	cZ := 2.0 * damp * math.Sqrt(kZ)
	kRot := 125.0 * stiff
	cRot := 2.0 * damp * math.Sqrt(kRot)

	maxZDown := 0.26 * travel
	maxZUp := 0.34 * travel
	maxAng := 0.24 * travel

	subDt := dt * 0.5
	for s := 0; s < 2; s++ {
		u.SuspVZ += (-kZ*u.SuspZ - cZ*u.SuspVZ) * subDt
		u.SuspZ = vec.Clamp(u.SuspZ+u.SuspVZ*subDt, -maxZDown, maxZUp)

		u.SuspPitchVel += (-kRot*u.SuspPitch - cRot*u.SuspPitchVel) * subDt
		u.SuspPitch = vec.Clamp(u.SuspPitch+u.SuspPitchVel*subDt, -maxAng, maxAng)

		u.SuspRollVel += (-kRot*u.SuspRoll - cRot*u.SuspRollVel) * subDt
		u.SuspRoll = vec.Clamp(u.SuspRoll+u.SuspRollVel*subDt, -maxAng, maxAng)
	}
	if math.Abs(u.SuspZ) < 1e-4 && math.Abs(u.SuspVZ) < 1e-3 {
		u.SuspZ, u.SuspVZ = 0, 0
	}
	if math.Abs(u.SuspPitch) < 1e-4 && math.Abs(u.SuspPitchVel) < 1e-3 {
		u.SuspPitch, u.SuspPitchVel = 0, 0
	}
	if math.Abs(u.SuspRoll) < 1e-4 && math.Abs(u.SuspRollVel) < 1e-3 {
		u.SuspRoll, u.SuspRollVel = 0, 0
	}
}

// unitSuspension returns normalized suspension parameters and impulse compliance (travel/sqrt(stiffness)).
func (w *World) unitSuspension(u *Unit) (stiffness, damping, travel, compliance float64) {
	uDef, ok := w.gd.Units.Units[u.TypeKey]
	if ok && uDef.Suspension.Stiffness > 0 {
		stiffness = uDef.Suspension.Stiffness
		damping = uDef.Suspension.Damping
		travel = uDef.Suspension.Travel
	}
	if stiffness <= 0 {
		stiffness = 1.0
	}
	if damping <= 0 {
		damping = 0.28
	}
	if travel <= 0 {
		travel = 1.0
	}
	compliance = travel / math.Sqrt(stiffness)
	return stiffness, damping, travel, compliance
}

// terrainRipple evaluates a smooth deterministic multi-frequency spatial bump field in [-1, 1]
// so rolling tracks sample physically coherent ground unevenness at their world positions.
func terrainRipple(p vec.Vec2) float64 {
	v1 := math.Sin(p.X*1.35+0.4) * math.Cos(p.Y*1.22-0.7)
	v2 := math.Sin((p.X*0.78+p.Y*0.91)*2.45+1.3) * 0.65
	v3 := math.Cos((p.X*1.12-p.Y*0.64)*3.80-0.5) * 0.35
	return (v1 + v2 + v3) * 0.5
}
