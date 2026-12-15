package sim

import (
	"fmt"
	"math"

	"github.com/whisk/project-aa/sim/phys"
	"github.com/whisk/project-aa/vec"
)

func debrisEntityKind(kind PartKind, tier uint8) EntityKind {
	if tier >= 3 {
		return EntityScrap
	}
	if kind.IsRockPart() {
		return EntityObstacle
	}
	return EntityWreck
}

// drownUnit converts an over-depth flooded living vehicle into an intact dead wreck resting
// on the riverbed (keeping its turret/gun attached since it drowned rather than exploded).
func (w *World) drownUnit(unitID uint32) {
	u, ok := w.units[unitID]
	if !ok || u.Wreck {
		return
	}
	if w.gd.Units.Units[u.TypeKey].Robot {
		// Flooded robots short-circuit into small fading scrap instead of blocking riverbeds.
		w.breakApart(unitID, BreakImpact)
		return
	}
	w.recordUnitLost(u)
	u.Kind = EntityWreck
	u.Wreck = true
	u.Team = -1
	u.PartKind = PartWreckHull
	u.BreakTier = 1
	u.HP = math.Max(45.0, u.MaxHP*0.45)
	u.MaxHP = u.HP
	u.Sinking = false
	u.SinkTimer = 0
	w.clearUnitOrder(u)
	resetUnitSuspension(u)
	w.phys.MarkDrownedWreck(u.BodyID)
}

// stepDebrisTumble integrates 3D pitch/roll tumble for airborne debris and settles grounded
// chunks or gently rocks rolling boulders down slopes.
func stepDebrisTumble(u *Unit, wasAirborne bool, dt float64) {
	if !u.Wreck || u.PartKind == PartWreckHull || u.Static {
		return
	}
	if u.Airborne {
		u.Pitch += u.PitchVel * dt
		u.Roll += u.RollVel * dt
		return
	}
	if wasAirborne {
		// Heavy clatter on touchdown damps tumble spin
		u.PitchVel *= 0.25
		u.RollVel *= 0.25
	}
	// Rolling boulders rock gently with horizontal motion down hills
	if u.PartKind == PartBoulder || u.PartKind == PartRockMedium {
		spd := u.Vel.Len()
		if spd > 1.2 {
			fwd := vec.FromAngle(u.Angle)
			right := fwd.Perp()
			u.Pitch += (u.Vel.Dot(fwd) / math.Max(0.8, u.Radius)) * dt
			u.Roll -= (u.Vel.Dot(right) / math.Max(0.8, u.Radius)) * dt
		} else {
			u.Pitch = settleAngle(u.Pitch, dt*5.0)
			u.Roll = settleAngle(u.Roll, dt*5.0)
		}
	} else {
		u.Pitch = settleAngle(u.Pitch, dt*7.5)
		u.Roll = settleAngle(u.Roll, dt*7.5)
	}
	u.PitchVel *= math.Max(0, 1.0-10.0*dt)
	u.RollVel *= math.Max(0, 1.0-10.0*dt)
}

// spawnDebrisPart spawns a physical detached part (Tier 1), medium chunk (Tier 2), or
// small gradually-fading scrap shard (Tier 3) with 3D launch velocity and tumble spin.
func (w *World) spawnDebrisPart(
	typeKey string,
	kind PartKind,
	parts PartMask,
	tier uint8,
	pos vec.Vec2,
	z float64,
	angle float64,
	vel vec.Vec2,
	angVel float64,
	vz float64,
	pitchVel, rollVel float64,
	radius float64,
	halfExt vec.Vec2,
	mass float64,
	hp float64,
) uint32 {
	margin := radius + 1.5
	pos.X = vec.Clamp(pos.X, margin, float64(w.ter.Width-1)-margin)
	pos.Y = vec.Clamp(pos.Y, margin, float64(w.ter.Height-1)-margin)

	nonBlocking := tier >= 3
	fadeTimer := 0.0
	if tier >= 3 {
		// ONLY Tier-3 small scrap shards gradually disappear (10..16 s lifetime)
		fadeTimer = 10.0 + w.randUnit()*6.0
	}
	bodyH := math.Max(0.75, radius*0.9)
	if tier >= 3 {
		bodyH = 0.45
	}

	shape := phys.ShapeBox
	bodyRadius := radius
	friction := 1.05
	rolling := false
	if kind == PartBoulder || kind == PartRockMedium {
		shape = phys.ShapeCircle
		bodyRadius = radius * 0.90
		friction = 0.65
		rolling = true
	}

	bodyID := w.phys.AddBody(phys.BodySpec{
		Shape:       shape,
		Radius:      bodyRadius,
		HalfExtents: halfExt,
		Mass:        math.Max(1.2, mass),
		Friction:    friction,
		Restitution: 0.08,
		Pos:         pos,
		Angle:       angle,
		Z:           z,
		StartAir:    vz > 0.5 || z > w.ter.HeightAt(pos.X, pos.Y)+0.2,
		BodyHeight:  bodyH,
		Rolling:     rolling,
		NonBlocking: nonBlocking,
	})
	airborne := vz > 0.5 || z > w.ter.HeightAt(pos.X, pos.Y)+0.2
	w.phys.SetBodyMotion(bodyID, vel, angVel, vz, airborne)
	st, _ := w.phys.Body(bodyID)

	id := w.nextUnitID
	w.nextUnitID++
	u := &Unit{
		ID:              id,
		BodyID:          bodyID,
		Kind:            debrisEntityKind(kind, tier),
		TypeKey:         typeKey,
		Team:            -1,
		Wreck:           true,
		PartKind:        kind,
		Parts:           parts,
		BreakTier:       tier,
		FadeTimer:       fadeTimer,
		HP:              hp,
		MaxHP:           hp,
		Mass:            math.Max(1.2, mass),
		Radius:          radius,
		Pos:             st.Pos,
		PrevPos:         st.Pos,
		Z:               st.Z,
		PrevZ:           st.Z,
		Angle:           st.Angle,
		PrevAngle:       st.Angle,
		TurretAngle:     st.Angle,
		PrevTurretAngle: st.Angle,
		PitchVel:        pitchVel,
		RollVel:         rollVel,
		Scale:           1.0,
		PrevScale:       1.0,
		Vel:             st.Vel,
		VZ:              st.VZ,
		Airborne:        st.Airborne,
	}
	w.registerUnit(u)
	return id
}

// splashVelocity computes a physically coherent outward launch velocity for a detached part,
// medium chunk, or scrap shard.
//
// For external explosions (BreakExternalBlast):
//   - Splash direction follows the ray from the exact blast epicenter to the piece's spawn position.
//   - Cone width tightens naturally with distance from the explosion (wide radial scatter at point-blank,
//     focused outward spray at medium/far distance), and pieces outside point-blank radius NEVER fly
//     backward toward the explosion center.
//   - Lighter parts (turrets, guns, tracks, scrap shards) splash noticeably faster & farther than heavy hulls.
//
// For internal cook-offs (BreakInternalCookOff, Milestone 4 hook):
//   - Epicenter is the vehicle's own center, spraying parts 360° radially outward.
func (w *World) splashVelocity(
	parentPos vec.Vec2,
	parentRadius float64,
	hasBlastPos bool,
	blastPos vec.Vec2,
	hitPow float64,
	cause BreakCause,
	piecePos vec.Vec2,
	baseVel vec.Vec2,
	baseVZ float64,
	pieceMass float64,
	liftScale float64,
) (vel vec.Vec2, vz float64) {
	massFactor := vec.Clamp(math.Sqrt(18.0/math.Max(1.5, pieceMass)), 0.45, 2.35)
	pow := vec.Clamp(hitPow, 0.30, 1.0)

	if cause == BreakExternalBlast && hasBlastPos {
		parentDelta := parentPos.Sub(blastPos)
		parentDist := parentDelta.Len()
		var outward vec.Vec2
		if parentDist > 1e-4 {
			outward = parentDelta.Scale(1.0 / parentDist)
		} else {
			outward = w.randDir()
		}

		// Ray from exact blast epicenter to this piece's spawn point
		pieceDelta := piecePos.Sub(blastPos)
		var ray vec.Vec2
		if pieceDelta.LenSq() > 1e-4 {
			ray = pieceDelta.Norm()
		} else {
			ray = outward
		}

		// Distance-dependent cone spread: wide scatter at point-blank, tight jet farther away
		distRatio := parentDist / math.Max(0.8, parentRadius)
		farT := vec.Smoothstep(0.35, 4.5, distRatio)
		halfCone := vec.Lerp(0.60, 0.22, farT) // ~±34° point-blank -> ~±13° far
		dir := ray.Rotate(w.randSigned() * halfCone)

		// Hard outward invariant whenever the explosion isn't dead-center inside the body:
		// never allow a piece to fly backward toward the blast center!
		if distRatio > 0.55 {
			minForward := vec.Lerp(0.25, 0.78, farT)
			if dir.Dot(outward) < minForward {
				lat := outward.Perp()
				sideSign := 1.0
				if dir.Dot(lat) < 0 {
					sideSign = -1.0
				}
				latComp := math.Sqrt(math.Max(0, 1.0-minForward*minForward))
				dir = outward.Scale(minForward).Add(lat.Scale(sideSign * latComp)).Norm()
			}
			// Strip any residual inward velocity (e.g. if the tank was driving toward the blast)
			if inDot := baseVel.Dot(outward); inDot < 0 {
				baseVel = baseVel.Sub(outward.Scale(inDot))
			}
		}

		splashSpd := (3.6 + 5.2*pow) * massFactor * (0.85 + 0.30*w.randUnit())
		vel = baseVel.Scale(0.75).Add(dir.Scale(splashSpd))
		vz = math.Min(15.5, math.Max(baseVZ*0.65, 0)+(4.0+4.8*pow)*liftScale*math.Min(1.45, 0.65+0.38*massFactor)*(0.85+0.30*w.randUnit()))
		return vel, vz
	}

	// Internal ammo cook-off (radial 360° from parentPos) or non-explosive impact breakup
	ray := piecePos.Sub(parentPos)
	var dir vec.Vec2
	if ray.LenSq() > 1e-4 {
		dir = ray.Norm().Rotate(w.randSigned() * 0.45)
	} else {
		dir = w.randDir()
	}
	burstMult := 0.75
	if cause == BreakInternalCookOff {
		burstMult = 1.45
	}
	splashSpd := (3.2 + 4.8*pow) * burstMult * massFactor * (0.8 + 0.4*w.randUnit())
	vel = baseVel.Scale(0.70).Add(dir.Scale(splashSpd))
	vz = math.Max(baseVZ*0.6, 0) + (4.0+5.0*pow)*burstMult*liftScale*(0.8+0.4*w.randUnit())
	return vel, vz
}

// breakApart performs one stage of progressive physical breakup:
//   - Tier 0 (living tank) -> Tier 1 (scorched wreck hull + detached flying turret + optional detached track/gun)
//   - Tier 1 (major part)  -> Tier 2 (medium hull/turret/track chunks + remaining attached parts)
//   - Tier 2 (medium chunk)-> Tier 3 (small fading scrap shards)
func (w *World) breakApart(unitID uint32, cause BreakCause) {
	u, ok := w.units[unitID]
	if !ok {
		return
	}

	uDef := w.gd.Units.Units[u.TypeKey]
	if u.Kind.IsAlive() {
		w.recordUnitLost(u)
		if u.Kind == EntityStructure && uDef.IsDefence && (u.Team == 0 || u.Team == 1) {
			w.emitAlert(SeverityWarn, "defence_destroyed", u.Team, u.ID, u.Pos,
				fmt.Sprintf("%s destroyed", w.unitDisplayName(u.TypeKey)))
		}
	}
	st, hasBody := w.phys.Body(u.BodyID)
	baseVel := u.Vel
	baseAngVel := 0.0
	baseVZ := u.VZ
	if hasBody {
		baseVel = st.Vel
		baseAngVel = st.AngVel
		baseVZ = st.VZ
	}
	parentPos := u.Pos
	parentRadius := u.Radius
	hasBlastPos := u.hasBlastPos
	blastPos := u.lastBlastPos
	hitDir := u.lastHitDir
	if hitDir.LenSq() < 1e-4 {
		hitDir = vec.FromAngle(w.randUnit() * 2 * math.Pi)
	}
	hitPow := math.Max(0.45, u.lastHitStrength)
	fwd := vec.FromAngle(u.Angle)
	right := fwd.Perp()
	scaleR := uDef.Radius / 1.5 // 1.0 for light, 1.33 for med, 2.0 for heavy

	if u.Kind.IsVehicle() && uDef.Robot {
		// Bipedal robots burst directly into small non-blocking fading scrap/limb pieces (no blocking Tier-1 wreck).
		pos := u.Pos
		z := u.Z
		ang := u.Angle
		typeKey := u.TypeKey
		w.removeUnit(unitID)

		scrapKinds := [4]PartKind{PartScrapA, PartScrapB, PartScrapC, PartScrapA}
		for i, sk := range scrapKinds {
			dir := vec.FromAngle(ang + float64(i)*(math.Pi*0.5) + w.randSigned()*0.35)
			pPos := pos.Add(dir.Scale(0.35 + 0.25*w.randUnit()))
			pVel, pVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, pPos, baseVel, baseVZ, 1.5, 0.85)
			w.spawnDebrisPart(
				typeKey, sk, 0, 3,
				pPos, z+0.45+0.35*w.randUnit(),
				w.randUnit()*2*math.Pi,
				pVel, baseAngVel+w.randSigned()*8.5, pVZ,
				w.randSigned()*9.0, w.randSigned()*9.0,
				0.32, vec.V2(0.32, 0.20), 1.4, 10,
			)
		}
		return
	}

	if u.PartKind == PartTree {
		w.fellTree(u, cause, parentPos, hasBlastPos, blastPos)
		return
	}
	if u.PartKind.IsRockPart() || u.PartKind == PartBuilding || u.PartKind == PartRuin ||
		u.PartKind == PartFoundation || u.PartKind == PartBush || u.PartKind == PartReeds ||
		u.PartKind == PartWall || u.PartKind == PartFence || u.PartKind == PartTankTrap ||
		u.PartKind == PartFuelTank || u.PartKind == PartRadioMast || u.PartKind == PartCargoProp ||
		u.Kind == EntityStructure {
		w.breakApartRock(u, cause, baseVel, baseVZ, parentPos, parentRadius, hasBlastPos, blastPos, hitPow)
		return
	}

	switch u.BreakTier {
	case 0:
		// --- TIER 0 -> TIER 1: Living tank breaks into scorched wreck hull + flying turret (+ track/gun) ---
		origParts := u.Parts
		remainingParts := origParts &^ (MaskTurret | MaskGun)
		detachTrack := hitPow > 0.50 && (origParts.Has(MaskTrackLeft) || origParts.Has(MaskTrackRight))
		detachedTrackKind := PartAssembled
		if detachTrack {
			// Rip off the far-side track (pushed outward away from the blast)
			if hitDir.Dot(right) >= 0 && origParts.Has(MaskTrackRight) {
				remainingParts &^= MaskTrackRight
				detachedTrackKind = PartTrackRight
			} else if origParts.Has(MaskTrackLeft) {
				remainingParts &^= MaskTrackLeft
				detachedTrackKind = PartTrackLeft
			}
		}

		// 1. Convert main body into persistent Tier-1 Wreck Hull
		delete(w.bodyToUnit, u.BodyID)
		w.phys.RemoveBody(u.BodyID)

		wreckMass := uDef.Mass * 0.58
		newBody := w.phys.AddBody(phys.BodySpec{
			Shape:       phys.ShapeBox,
			Radius:      uDef.Radius,
			Mass:        wreckMass,
			Friction:    1.10,
			Restitution: 0.06,
			SizeClass:   uDef.Class,
			Pos:         u.Pos,
			Angle:       u.Angle,
			Z:           u.Z,
			StartAir:    u.Airborne,
		})
		hullVel := baseVel
		if cause == BreakExternalBlast && hasBlastPos {
			out := parentPos.Sub(blastPos)
			if out.Len() > parentRadius*0.55 {
				outDir := out.Norm()
				if d := hullVel.Dot(outDir); d < 0 {
					hullVel = hullVel.Sub(outDir.Scale(d))
				}
			}
		}
		w.phys.SetBodyMotion(newBody, hullVel, baseAngVel, baseVZ, u.Airborne)

		u.BodyID = newBody
		u.Kind = EntityWreck
		u.Wreck = true
		u.Team = -1
		u.PartKind = PartWreckHull
		u.Parts = remainingParts
		u.BreakTier = 1
		u.Mass = wreckMass
		u.MaxHP = math.Max(45.0, uDef.HP*0.55)
		u.HP = u.MaxHP
		u.FadeTimer = 0 // persistent!
		w.bodyToUnit[newBody] = u.ID

		// 2. Launch detached Turret (with Gun attached unless point-blank blast snaps the barrel!)
		if origParts.Has(MaskTurret) {
			turParts := MaskTurret
			snapGun := false
			if origParts.Has(MaskGun) {
				if hitPow > 0.84 {
					snapGun = true
				} else {
					turParts |= MaskGun
				}
			}
			turPos := parentPos.Add(hitDir.Scale(0.35))
			turMass := uDef.Mass * 0.24
			// Spawn turret cleanly above the hull's BodyHeight so the 2D overlap solver never
			// ejects it backward off its own parent wreck hull!
			turZ := u.Z + math.Max(1.95, uDef.Radius*1.18)
			turVel, turVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, turPos, baseVel, baseVZ, turMass, 1.35)
			w.spawnDebrisPart(
				u.TypeKey, PartTurret, turParts, 1,
				turPos, turZ, u.TurretAngle,
				turVel, w.randSigned()*5.5, turVZ,
				w.randSigned()*6.5, w.randSigned()*5.5,
				uDef.Radius*0.58, vec.V2(uDef.Radius*0.58, uDef.Radius*0.48),
				turMass, math.Max(30.0, uDef.HP*0.35),
			)
			if snapGun {
				gunPos := parentPos.Add(fwd.Scale(uDef.Radius * 0.70))
				gunMass := uDef.Mass * 0.08
				gunVel, gunVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, gunPos, baseVel, baseVZ, gunMass, 1.15)
				w.spawnDebrisPart(
					u.TypeKey, PartGun, MaskGun, 2,
					gunPos, turZ+0.95, u.TurretAngle,
					gunVel, w.randSigned()*7.0, gunVZ,
					w.randSigned()*8.0, w.randSigned()*6.0,
					uDef.Radius*0.42, vec.V2(uDef.Radius*0.60, 0.22*scaleR),
					gunMass, 22.0,
				)
			}
		}

		// 3. Launch detached Track assembly outward cleanly outside the hull footprint
		if detachedTrackKind != PartAssembled {
			sideSign := 1.0
			tMask := MaskTrackRight
			if detachedTrackKind == PartTrackLeft {
				sideSign = -1.0
				tMask = MaskTrackLeft
			}
			tPos := parentPos.Add(right.Scale(sideSign * (uDef.Radius*0.95 + 0.30*scaleR)))
			tMass := uDef.Mass * 0.14
			tVel, tVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, tPos, baseVel, baseVZ, tMass, 0.90)
			w.spawnDebrisPart(
				u.TypeKey, detachedTrackKind, tMask, 1,
				tPos, u.Z+0.35, u.Angle+sideSign*0.15,
				tVel, w.randSigned()*4.5, tVZ,
				w.randSigned()*5.0, w.randSigned()*6.0,
				uDef.Radius*0.55, vec.V2(uDef.Radius*0.85, 0.22*scaleR),
				tMass, math.Max(22.0, uDef.HP*0.25),
			)
		}

	case 1:
		// --- TIER 1 -> TIER 2: Wreck hull, turret, or track shatters into persistent medium chunks ---
		pos, z, ang, typeKey, kind, parts := u.Pos, u.Z, u.Angle, u.TypeKey, u.PartKind, u.Parts
		w.removeUnit(unitID)

		switch kind {
		case PartWreckHull:
			// Separate front/rear & tracks cleanly so sibling chunks don't overlap-eject backward
			frontPos := pos.Add(fwd.Scale(uDef.Radius * 0.56))
			rearPos := pos.Sub(fwd.Scale(uDef.Radius * 0.56))
			fMass := uDef.Mass * 0.22
			frontVel, frontVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, frontPos, baseVel, baseVZ, fMass, 0.95)
			rearVel, rearVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, rearPos, baseVel, baseVZ, fMass, 0.90)

			w.spawnDebrisPart(
				typeKey, PartHullFront, MaskHull, 2,
				frontPos, z+0.35, ang+w.randSigned()*0.2,
				frontVel, w.randSigned()*5.0, frontVZ,
				w.randSigned()*6.5, w.randSigned()*5.5,
				uDef.Radius*0.52, vec.V2(uDef.Radius*0.44, uDef.Radius*0.56),
				fMass, math.Max(26.0, uDef.HP*0.28),
			)
			w.spawnDebrisPart(
				typeKey, PartHullRear, MaskHull, 2,
				rearPos, z+0.35, ang+w.randSigned()*0.2,
				rearVel, w.randSigned()*5.0, rearVZ,
				w.randSigned()*6.0, w.randSigned()*6.0,
				uDef.Radius*0.52, vec.V2(uDef.Radius*0.44, uDef.Radius*0.56),
				fMass, math.Max(26.0, uDef.HP*0.28),
			)
			if parts.Has(MaskTrackLeft) {
				tlPos := pos.Sub(right.Scale(uDef.Radius*0.92 + 0.25*scaleR))
				tMass := uDef.Mass * 0.12
				tlVel, tlVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, tlPos, baseVel, baseVZ, tMass, 0.85)
				w.spawnDebrisPart(
					typeKey, PartTrackLeft, MaskTrackLeft, 2,
					tlPos, z+0.3, ang-0.15,
					tlVel, w.randSigned()*5.5, tlVZ,
					w.randSigned()*6.0, w.randSigned()*7.0,
					uDef.Radius*0.48, vec.V2(uDef.Radius*0.80, 0.22*scaleR),
					tMass, 22.0,
				)
			}
			if parts.Has(MaskTrackRight) {
				trPos := pos.Add(right.Scale(uDef.Radius*0.92 + 0.25*scaleR))
				tMass := uDef.Mass * 0.12
				trVel, trVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, trPos, baseVel, baseVZ, tMass, 0.85)
				w.spawnDebrisPart(
					typeKey, PartTrackRight, MaskTrackRight, 2,
					trPos, z+0.3, ang+0.15,
					trVel, w.randSigned()*5.5, trVZ,
					w.randSigned()*6.0, w.randSigned()*7.0,
					uDef.Radius*0.48, vec.V2(uDef.Radius*0.80, 0.22*scaleR),
					tMass, 22.0,
				)
			}
			w.spawnScrapBurst(typeKey, parentPos, parentRadius, hasBlastPos, blastPos, z+0.4, baseVel, baseVZ, hitPow, cause, 2, scaleR)

		case PartTurret:
			if parts.Has(MaskGun) {
				gunPos := pos.Add(fwd.Scale(uDef.Radius * 0.55))
				gunMass := uDef.Mass * 0.08
				gunVel, gunVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, gunPos, baseVel, baseVZ, gunMass, 1.15)
				w.spawnDebrisPart(
					typeKey, PartGun, MaskGun, 2,
					gunPos, z+1.0, ang,
					gunVel, w.randSigned()*7.5, gunVZ,
					w.randSigned()*8.0, w.randSigned()*6.0,
					uDef.Radius*0.40, vec.V2(uDef.Radius*0.60, 0.20*scaleR),
					gunMass, 20.0,
				)
			}
			for i := 0; i < 2; i++ {
				side := -1.0
				if i == 1 {
					side = 1.0
				}
				cPos := pos.Add(right.Scale(side * uDef.Radius * 0.42))
				cMass := uDef.Mass * 0.09
				cVel, cVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, cPos, baseVel, baseVZ, cMass, 1.05)
				w.spawnDebrisPart(
					typeKey, PartTurretChunk, MaskTurret, 2,
					cPos, z+0.35, ang+side*0.35,
					cVel, w.randSigned()*6.5, cVZ,
					w.randSigned()*7.5, w.randSigned()*7.5,
					uDef.Radius*0.35, vec.V2(uDef.Radius*0.36, uDef.Radius*0.28),
					cMass, 20.0,
				)
			}
			w.spawnScrapBurst(typeKey, parentPos, parentRadius, hasBlastPos, blastPos, z+0.4, baseVel, baseVZ, hitPow, cause, 1, scaleR)

		case PartTrackLeft, PartTrackRight:
			for i := 0; i < 2; i++ {
				s := -1.0
				if i == 1 {
					s = 1.0
				}
				cPos := pos.Add(fwd.Scale(s * uDef.Radius * 0.50))
				cMass := uDef.Mass * 0.06
				cVel, cVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, cPos, baseVel, baseVZ, cMass, 0.90)
				w.spawnDebrisPart(
					typeKey, PartTrackSegment, MaskTrackLeft, 2,
					cPos, z+0.3, ang+s*0.25,
					cVel, w.randSigned()*6.0, cVZ,
					w.randSigned()*7.0, w.randSigned()*7.0,
					uDef.Radius*0.34, vec.V2(uDef.Radius*0.38, 0.22*scaleR),
					cMass, 18.0,
				)
			}

		default:
			w.spawnScrapBurst(typeKey, parentPos, parentRadius, hasBlastPos, blastPos, z+0.3, baseVel, baseVZ, hitPow, cause, 2, scaleR)
		}

	case 2:
		// --- TIER 2 -> TIER 3: Medium chunks shatter into small scrap shards that gradually disappear ---
		z, typeKey := u.Z, u.TypeKey
		w.removeUnit(unitID)
		count := 2
		if uDef.Radius >= 2.5 {
			count = 3
		}
		w.spawnScrapBurst(typeKey, parentPos, parentRadius, hasBlastPos, blastPos, z+0.25, baseVel, baseVZ, hitPow, cause, count, scaleR)
	}
}

func (w *World) spawnScrapBurst(
	typeKey string,
	parentPos vec.Vec2,
	parentRadius float64,
	hasBlastPos bool,
	blastPos vec.Vec2,
	z float64,
	baseVel vec.Vec2,
	baseVZ float64,
	hitPow float64,
	cause BreakCause,
	count int,
	scaleR float64,
) {
	kinds := [3]PartKind{PartScrapA, PartScrapB, PartScrapC}
	for i := 0; i < count; i++ {
		dir := w.randDir()
		ang := w.randUnit() * 2.0 * math.Pi
		sPos := parentPos.Add(dir.Scale(0.35 + w.randUnit()*0.4))
		sMass := 1.8 + w.randUnit()*1.4
		vel, vz := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, sPos, baseVel, baseVZ, sMass, 1.0)
		r := (0.34 + w.randUnit()*0.18) * math.Min(1.45, 0.85+scaleR*0.28)
		w.spawnDebrisPart(
			typeKey, kinds[int(w.nextRand()%3)], 0, 3,
			sPos, z, ang,
			vel, w.randSigned()*9.0, vz,
			w.randSigned()*10.0, w.randSigned()*10.0,
			r, vec.V2(r*1.1, r*0.75),
			sMass, 12.0,
		)
	}
}

func (w *World) spawnRockPiece(
	kind PartKind,
	tier uint8,
	pos vec.Vec2,
	z float64,
	radius float64,
	height float64,
	vel vec.Vec2,
	angVel float64,
	vz float64,
	mass float64,
	hp float64,
) uint32 {
	id := w.spawnDebrisPart(
		"boulder", kind, 0, tier,
		pos, z, w.randUnit()*2.0*math.Pi,
		vel, angVel, vz,
		w.randSigned()*7.5, w.randSigned()*7.5,
		radius, vec.V2(radius*0.95, radius*0.85),
		mass, hp,
	)
	if u := w.units[id]; u != nil {
		u.ShapeVariant = uint8(w.nextRand() % 3)
		u.Height = height
	}
	return id
}

// breakApartRock performs progressive 3-tier stone breakup using directional blast splash:
//   - Tier 0 (static PartRockOutcrop) -> 3 persistent dynamic PartBoulder chunks + 3 fading gravel shards
//   - Tier 1 (dynamic PartBoulder)    -> 2-3 persistent dynamic PartRockMedium chunks + 2 fading gravel shards
//   - Tier 2 (dynamic PartRockMedium) -> 2-3 small non-blocking Tier-3 PartRockShard gravel (fades out)
// fellTree converts a standing PartTree into a non-blocking falling/felled stump+trunk (PartTreeFallen),
// opening the lane in NavGrid and CanopyOccluder immediately so S/M vehicles and sight pass through.
func (w *World) fellTree(u *Unit, cause BreakCause, parentPos vec.Vec2, hasBlastPos bool, blastPos vec.Vec2) {
	if u.BodyID != 0 {
		delete(w.bodyToUnit, u.BodyID)
		w.phys.RemoveBody(u.BodyID)
		u.BodyID = 0
	}
	var fallDir vec.Vec2
	if cause == BreakExternalBlast && hasBlastPos && parentPos.Dist(blastPos) > 0.1 {
		fallDir = parentPos.Sub(blastPos).Norm()
	} else if u.lastHitDir.LenSq() > 1e-4 {
		fallDir = u.lastHitDir.Norm()
	} else {
		fallDir = w.randDir()
	}
	u.Kind = EntityScrap
	u.Static = false
	u.Wreck = true
	u.PartKind = PartTreeFallen
	u.BreakTier = 3
	u.Angle = fallDir.Angle()
	u.PrevAngle = u.Angle
	u.fallProgress = 0
	u.prevFallProgress = 0
	u.FadeTimer = 45.0
	u.HP = 1
	u.Scale = 1.0
	u.PrevScale = 1.0
	w.onStaticObstacleChanged(parentPos, math.Max(2.5, u.Radius*3.2))
}

func (w *World) breakApartRock(
	u *Unit,
	cause BreakCause,
	baseVel vec.Vec2,
	baseVZ float64,
	parentPos vec.Vec2,
	parentRadius float64,
	hasBlastPos bool,
	blastPos vec.Vec2,
	hitPow float64,
) {
	id := u.ID
	z := u.Z
	origR := math.Max(1.0, u.Radius)
	origH := math.Max(1.0, u.Height)
	origAngle := u.Angle
	origHalfExt := u.HalfExtents
	origVariant := int(u.ShapeVariant)
	kind := u.PartKind
	wasStatic := u.Static
	origPoly := u.Polygon
	if kind == PartRuin || kind == PartBuilding || kind == PartFoundation {
		w.ter.PaintSurfaceFootprint(origPoly, parentPos, origR, "rubble")
	}
	w.removeUnit(id)
	if wasStatic {
		w.onStaticObstacleChanged(parentPos, origR)
	}

	var outward vec.Vec2
	if cause == BreakExternalBlast && hasBlastPos && parentPos.Dist(blastPos) > 0.1 {
		outward = parentPos.Sub(blastPos).Norm()
	} else if cause == BreakImpact && u.lastHitDir.LenSq() > 1e-4 {
		outward = u.lastHitDir.Norm()
	} else {
		outward = w.randDir()
	}
	perp := outward.Perp()

	spawnGravel := func(count int, baseScale float64) {
		for i := 0; i < count; i++ {
			off := outward.Scale(0.2 + w.randUnit()*0.6).Add(perp.Scale(w.randSigned() * origR * 0.55))
			sPos := parentPos.Add(off)
			sMass := 2.0 + w.randUnit()*1.4
			var sVel vec.Vec2
			var sVZ float64
			if cause == BreakImpact {
				sideSign := 1.0
				if i%2 == 1 {
					sideSign = -1.0
				}
				sVel = baseVel.Scale(0.35).Add(perp.Scale(sideSign * (2.6 + w.randUnit()*2.8))).Add(outward.Scale(0.8 + w.randUnit()*1.8))
				sVZ = 1.6 + w.randUnit()*1.6
			} else {
				sVel, sVZ = w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, sPos, baseVel, baseVZ, sMass, 1.05)
			}
			r := (0.35 + w.randUnit()*0.20) * baseScale
			w.spawnRockPiece(PartRockShard, 3, sPos, z+0.35, r, r*1.1, sVel, w.randSigned()*9.5, sVZ, sMass, 12.0)
		}
	}

	switch kind {
	case PartRockOutcrop:
		// Split large anchored outcrop into 3 non-overlapping pushable boulders + 3 gravel shards
		offsets := [3]vec.Vec2{
			outward.Scale(origR * 0.55),
			perp.Scale(origR * 0.62).Add(outward.Scale(origR * 0.12)),
			perp.Scale(-origR * 0.62).Add(outward.Scale(origR * 0.12)),
		}
		for _, off := range offsets {
			cPos := parentPos.Add(off)
			cR := vec.Clamp(origR*(0.42+w.randUnit()*0.10), 1.3, 2.3)
			cH := vec.Clamp(origH*(0.50+w.randUnit()*0.14), 1.6, 3.4)
			cMass := 36.0 + w.randUnit()*18.0
			cVel, cVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, cPos, baseVel, baseVZ, cMass, 0.95)
			w.spawnRockPiece(PartBoulder, 1, cPos, z+0.4, cR, cH, cVel, w.randSigned()*5.0, cVZ, cMass, 165.0)
		}
		spawnGravel(3, 1.15)

	case PartBoulder:
		// Split dynamic boulder into 2-3 persistent medium fractured stones + gravel shards.
		// Under tank crushing (BreakImpact), chunks crumble cleanly off both flanks instead of
		// launching upward or directly back in front of the tank's nose.
		if cause == BreakImpact {
			sideSigns := [2]float64{-1.0, 1.0}
			for _, side := range sideSigns {
				cPos := parentPos.Add(perp.Scale(side * (origR*0.62 + 0.25))).Add(outward.Scale(origR * 0.15))
				cR := vec.Clamp(origR*(0.46+w.randUnit()*0.08), 0.78, 1.25)
				cH := vec.Clamp(origH*(0.50+w.randUnit()*0.12), 0.90, 1.75)
				cMass := 14.0 + w.randUnit()*6.0
				cVel := baseVel.Scale(0.35).Add(perp.Scale(side * (3.4 + w.randUnit()*2.0))).Add(outward.Scale(0.9 + w.randUnit()*1.2))
				cVZ := 1.6 + w.randUnit()*1.4
				w.spawnRockPiece(PartRockMedium, 2, cPos, z+0.3, cR, cH, cVel, w.randSigned()*6.0, cVZ, cMass, 85.0)
			}
			spawnGravel(3, 1.0)
			return
		}
		count := 3
		if origR < 1.6 {
			count = 2
		}
		for i := 0; i < count; i++ {
			ang := float64(i)*(2.0*math.Pi/float64(count)) + w.randSigned()*0.3
			off := outward.Scale(math.Abs(math.Cos(ang))*origR*0.48 + 0.15).Add(perp.Scale(math.Sin(ang) * origR * 0.58))
			cPos := parentPos.Add(off)
			cR := vec.Clamp(origR*(0.48+w.randUnit()*0.10), 0.78, 1.35)
			cH := vec.Clamp(origH*(0.55+w.randUnit()*0.15), 0.95, 1.9)
			cMass := 14.0 + w.randUnit()*8.0
			cVel, cVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, cPos, baseVel, baseVZ, cMass, 1.0)
			w.spawnRockPiece(PartRockMedium, 2, cPos, z+0.35, cR, cH, cVel, w.randSigned()*6.5, cVZ, cMass, 85.0)
		}
		spawnGravel(2, 1.0)

	case PartRockMedium:
		// Split medium stone into 3 small non-blocking gravel shards that gradually fade out
		spawnGravel(3, 0.95)

	case PartBuilding:
		// Stage 0 -> Stage 1: Intact building collapses into its matching Ruin archetype + masonry debris.
		hw, hh := origHalfExt.X, origHalfExt.Y
		if hw < 1.0 || hh < 1.0 {
			hw, hh = origR*0.72, origR*0.62
		}
		w.spawnStaticObstacleWithVariant("ruin", parentPos, origAngle, hw, hh, math.Max(4.5, origH*0.76), origVariant)
		for i := 0; i < 3; i++ {
			ang := float64(i)*(2.0*math.Pi/3.0) + w.randSigned()*0.3
			off := outward.Scale(math.Abs(math.Cos(ang))*origR*0.55 + 0.3).Add(perp.Scale(math.Sin(ang) * origR * 0.65))
			cPos := parentPos.Add(off)
			cR := vec.Clamp(origR*0.22, 0.75, 1.35)
			cH := vec.Clamp(origH*0.18, 0.8, 1.5)
			cMass := 14.0 + w.randUnit()*6.0
			cVel, cVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, cPos, baseVel, baseVZ, cMass, 0.85)
			w.spawnRockPiece(PartRockMedium, 2, cPos, z+0.5, cR, cH, cVel, w.randSigned()*5.5, cVZ, cMass, 85.0)
		}
		spawnGravel(4, 1.15)

	case PartRuin:
		// Stage 1 -> Stage 2: Ruin collapses into its matching low destructible Foundation slab (opens LOS/LOF!).
		hw, hh := origHalfExt.X, origHalfExt.Y
		if hw < 1.0 || hh < 1.0 {
			hw, hh = origR*0.72, origR*0.62
		}
		w.spawnStaticObstacleWithVariant("foundation", parentPos, origAngle, hw, hh, 1.1, origVariant)
		for i := 0; i < 2; i++ {
			ang := float64(i)*math.Pi + w.randSigned()*0.4
			off := outward.Scale(math.Abs(math.Cos(ang))*origR*0.50 + 0.25).Add(perp.Scale(math.Sin(ang) * origR * 0.60))
			cPos := parentPos.Add(off)
			cR := vec.Clamp(origR*0.20, 0.75, 1.25)
			cH := 0.85 + w.randUnit()*0.45
			cMass := 14.0 + w.randUnit()*6.0
			cVel, cVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, cPos, baseVel, baseVZ, cMass, 0.85)
			w.spawnRockPiece(PartRockMedium, 2, cPos, z+0.4, cR, cH, cVel, w.randSigned()*5.5, cVZ, cMass, 80.0)
		}
		spawnGravel(4, 1.05)

	case PartFoundation:
		// Stage 2 -> Cleared rubble: low fundament shatters completely, freeing the NavGrid lane.
		spawnGravel(4, 0.95)

	case PartBush, PartReeds:
		// Crushed or blasted shrub/reeds scatter a couple tiny non-blocking twigs/shards.
		spawnGravel(2, 0.45)

	case PartWall:
		// Concrete wall shatters into 2 medium chunks + gravel shards
		for i := 0; i < 2; i++ {
			side := -1.0
			if i == 1 {
				side = 1.0
			}
			cPos := parentPos.Add(perp.Scale(side * math.Min(origR*0.45, 1.8))).Add(outward.Scale(0.3))
			cR := 0.95 + w.randUnit()*0.25
			cH := 1.1 + w.randUnit()*0.3
			cMass := 15.0 + w.randUnit()*6.0
			cVel, cVZ := w.splashVelocity(parentPos, parentRadius, hasBlastPos, blastPos, hitPow, cause, cPos, baseVel, baseVZ, cMass, 0.9)
			w.spawnRockPiece(PartRockMedium, 2, cPos, z+0.35, cR, cH, cVel, w.randSigned()*6.0, cVZ, cMass, 80.0)
		}
		spawnGravel(3, 1.0)

	case PartFence:
		// Low fence splinters into a few light non-blocking shards
		spawnGravel(2, 0.72)

	case PartTankTrap:
		// Anti-tank trap breaks into metallic/stone debris shards
		spawnGravel(3, 0.95)

	case PartFuelTank:
		// Volatile industrial fuel silo detonates violently on destruction — chain-reacting with nearby tanks & units!
		w.Explode(parentPos, 11.5, 220.0, 0.45, 95.0)
		w.spawnScrapBurst("medium_tank", parentPos, parentRadius, hasBlastPos, blastPos, z+0.6, baseVel, baseVZ, math.Max(hitPow, 1.1), BreakInternalCookOff, 4, 1.1)

	case PartRadioMast:
		// Lattice tower collapses into twisted metal scrap
		w.spawnScrapBurst("light_tank", parentPos, parentRadius, hasBlastPos, blastPos, z+0.8, baseVel, baseVZ, hitPow, cause, 3, 0.9)

	case PartCargoProp:
		// Shipping container / rusted truck / road barrier shatters into metal scrap & rubble
		w.spawnScrapBurst("light_tank", parentPos, parentRadius, hasBlastPos, blastPos, z+0.4, baseVel, baseVZ, hitPow, cause, 3, 0.95)
		spawnGravel(2, 0.8)
	}
}

func settleAngle(a, rate float64) float64 {
	// Wrap to [-pi, pi] and decay smoothly toward 0 (flat resting attitude)
	for a > math.Pi {
		a -= 2 * math.Pi
	}
	for a < -math.Pi {
		a += 2 * math.Pi
	}
	if math.Abs(a) < 0.02 {
		return 0
	}
	return a * math.Max(0, 1.0-rate)
}
