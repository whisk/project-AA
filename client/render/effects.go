package render

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// DrawProjectiles renders all in-flight ballistic shells with glowing cores, tapered tracer
// streaks, and faint ground-projection shadow dots so 3D ballistic arcs read clearly from 90 deg.
func DrawProjectiles(view sim.View, ter *terrain.Terrain, alpha float64, minX, minY, maxX, maxY float64) {
	projs := view.Projectiles()
	if len(projs) == 0 {
		return
	}
	grav := 32.0
	if gd := view.GameData(); gd != nil && gd.Physics.Gravity > 0 {
		grav = gd.Physics.Gravity
	}
	for i := range projs {
		p := &projs[i]
		pos := p.PrevPos.Lerp(p.Pos, alpha)
		cullPad := 6.0
		if p.Kind == "rocket" {
			cullPad = 28.0
		}
		if pos.X+cullPad < minX || pos.X-cullPad > maxX || pos.Y+cullPad < minY || pos.Y-cullPad > maxY {
			continue
		}
		z := vec.Lerp(p.PrevZ, p.Z, alpha)

		// Compute 3D velocity unit vector (in raylib Y-up: X=world.X, Y=world.Z, Z=world.Y)
		spd3 := math.Sqrt(p.Vel.X*p.Vel.X + p.VZ*p.VZ + p.Vel.Y*p.Vel.Y)
		if spd3 < 1e-4 {
			spd3 = 1.0
		}
		dx := p.Vel.X / spd3
		dy := p.VZ / spd3
		dz := p.Vel.Y / spd3

		// Small-arms machinegun bullets & sniper rounds: sleek high-velocity tracer needles
		if p.Kind == "bullet" {
			isSniper := p.WeaponKey == "sniper_rifle"
			tailLen := vec.Clamp(spd3*0.026, 2.2, 6.4)
			if isSniper {
				tailLen = vec.Clamp(spd3*0.042, 6.0, 14.5)
			}
			if traveled := pos.Dist(p.StartPos); traveled < tailLen {
				tailLen = math.Max(0.20, traveled)
			}
			head := rl.NewVector3(float32(pos.X), float32(z), float32(pos.Y))
			mid := rl.NewVector3(
				float32(pos.X-dx*tailLen*0.35),
				float32(z-dy*tailLen*0.35),
				float32(pos.Y-dz*tailLen*0.35),
			)
			tail := rl.NewVector3(
				float32(pos.X-dx*tailLen),
				float32(z-dy*tailLen),
				float32(pos.Y-dz*tailLen),
			)
			if isSniper {
				rl.DrawCylinderEx(tail, mid, 0.018, 0.055, 4, rl.NewColor(136, 232, 255, 175))
				rl.DrawCylinderEx(mid, head, 0.055, 0.080, 4, rl.NewColor(244, 252, 255, 255))
			} else {
				rl.DrawCylinderEx(tail, mid, 0.012, 0.042, 4, rl.NewColor(255, 214, 120, 155))
				rl.DrawCylinderEx(mid, head, 0.042, 0.058, 4, rl.NewColor(255, 246, 210, 245))
			}
			continue
		}

		// MLRS Rockets: crisp warhead+fuselage body, bright yellow-orange exhaust tail cone,
		// and dense world-anchored white-gray exhaust smoke puffs along the curved flight arc.
		if p.Kind == "rocket" {
			drawRocketProjectile(p, ter, pos, z, dx, dy, dz, grav)
			continue
		}

		// Caliber- and speed-scaled shell core & sleek glowing tracer streak,
		// clamped to distance traveled from muzzle so tracers never poke backward through the turret.
		coreR := float32(0.24)
		speedTail := vec.Clamp(spd3*0.052, 2.8, 9.0)
		tailLen := speedTail
		if p.Kind == "artillery" {
			coreR = 0.42
			tailLen = math.Max(4.2, speedTail*1.35)
		} else if p.BlastRadius >= 2.8 {
			coreR = 0.36
			tailLen = speedTail * 1.25
		} else if p.BlastRadius >= 1.8 {
			coreR = 0.29
			tailLen = speedTail * 1.10
		}
		if traveled := pos.Dist(p.StartPos); traveled < tailLen {
			tailLen = math.Max(0.25, traveled)
		}

		head := rl.NewVector3(float32(pos.X), float32(z), float32(pos.Y))
		mid := rl.NewVector3(
			float32(pos.X-dx*tailLen*0.45),
			float32(z-dy*tailLen*0.45),
			float32(pos.Y-dz*tailLen*0.45),
		)
		tail := rl.NewVector3(
			float32(pos.X-dx*tailLen),
			float32(z-dy*tailLen),
			float32(pos.Y-dz*tailLen),
		)

		// Ground shadow dot directly underneath shell to communicate arc altitude at 90 deg pitch
		if ter != nil {
			gz := ter.HeightAt(pos.X, pos.Y)
			if z > gz+0.4 {
				shadowY := float32(math.Max(gz, ter.WaterLevel)) + 0.08
				shR := coreR * float32(vec.Clamp(1.15-(z-gz)*0.03, 0.55, 1.15))
				rl.DrawCylinder(
					rl.NewVector3(float32(pos.X), shadowY, float32(pos.Y)),
					shR, shR, 0.03, 10, rl.NewColor(10, 14, 18, 95),
				)
			}
		}

		// Tapered glowing tracer + bright incandescent core
		rl.DrawCylinderEx(tail, mid, coreR*0.12, coreR*0.55, 6, rl.NewColor(255, 145, 38, 165))
		rl.DrawCylinderEx(mid, head, coreR*0.55, coreR*0.92, 6, rl.NewColor(255, 224, 120, 235))
		rl.DrawSphere(head, coreR, rl.NewColor(255, 250, 220, 255))
	}
}

func drawRocketProjectile(
	p *sim.ProjectileSnapshot,
	ter *terrain.Terrain,
	pos vec.Vec2,
	z, dx, dy, dz, grav float64,
) {
	traveled := pos.Dist(p.StartPos)

	// Ground shadow dot directly underneath rocket to communicate high-arc altitude from top-down
	if ter != nil {
		gz := ter.HeightAt(pos.X, pos.Y)
		if z > gz+0.4 {
			shadowY := float32(math.Max(gz, ter.WaterLevel)) + 0.08
			shR := float32(vec.Clamp(0.50-(z-gz)*0.010, 0.24, 0.50))
			rl.DrawCylinder(
				rl.NewVector3(float32(pos.X), shadowY, float32(pos.Y)),
				shR, shR, 0.03, 10, rl.NewColor(10, 14, 18, 95),
			)
		}
	}

	// Dense world-anchored white-gray exhaust smoke puffs trailing along the exact curved ballistic arc
	horizSpd := p.Vel.Len()
	if horizSpd > 4.0 && traveled > 1.4 {
		const spacing = 2.6
		const maxPuffs = 10
		const maxTrailDist = spacing * maxPuffs
		latestIdx := int(math.Floor(traveled / spacing))
		for k := 0; k < maxPuffs; k++ {
			puffIdx := latestIdx - k
			if puffIdx < 0 {
				break
			}
			distBehind := traveled - float64(puffIdx)*spacing
			if distBehind < 1.3 || distBehind > maxTrailDist {
				continue
			}
			tBack := distBehind / horizSpd
			px := pos.X - p.Vel.X*tBack
			py := pos.Y - p.Vel.Y*tBack
			pz := z - p.VZ*tBack - 0.5*grav*tBack*tBack
			if ter != nil {
				minZ := math.Max(ter.HeightAt(px, py), ter.WaterLevel) + 0.25
				if pz < minZ {
					pz = minZ
				}
			}
			ageFrac := vec.Clamp(distBehind/maxTrailDist, 0.0, 1.0)
			seed := float64(p.ID*31+uint32(puffIdx)*17) * 0.73
			wobble := (0.18 + 0.65*ageFrac)
			px += math.Cos(seed) * wobble
			py += math.Sin(seed*1.3) * wobble
			pz += 0.35 * ageFrac

			puffScale := 1.0
			if p.WeaponKey == "at_rocket" {
				puffScale = 0.62
			}
			puffR := float32((0.36 + 1.05*ageFrac) * puffScale)
			alpha := uint8(vec.Clamp((1.0-ageFrac)*(1.0-ageFrac*0.35)*195.0, 18.0, 205.0))
			shadeR := uint8(vec.Lerp(246, 198, ageFrac))
			shadeG := uint8(vec.Lerp(238, 202, ageFrac))
			shadeB := uint8(vec.Lerp(224, 210, ageFrac))
			rl.DrawSphere(rl.NewVector3(float32(px), float32(pz), float32(py)), puffR, rl.NewColor(shadeR, shadeG, shadeB, alpha))
		}
	}

	// Distinct rocket body (silver-white fuselage + bright red-orange warhead nose cone)
	noseTip := rl.NewVector3(float32(pos.X+dx*0.95), float32(z+dy*0.95), float32(pos.Y+dz*0.95))
	bodyFront := rl.NewVector3(float32(pos.X+dx*0.32), float32(z+dy*0.32), float32(pos.Y+dz*0.32))
	bodyLen := math.Min(1.35, math.Max(0.45, traveled))
	bodyRear := rl.NewVector3(
		float32(pos.X-dx*bodyLen),
		float32(z-dy*bodyLen),
		float32(pos.Y-dz*bodyLen),
	)
	rl.DrawCylinderEx(bodyRear, bodyFront, 0.24, 0.25, 6, rl.NewColor(232, 236, 242, 255))
	rl.DrawCylinderEx(bodyFront, noseTip, 0.25, 0.04, 6, rl.NewColor(242, 82, 38, 255))

	// Flickering glowing yellow-orange exhaust tail cone + white-hot nozzle flare
	flicker := 0.88 + 0.12*math.Sin(traveled*2.1+float64(p.ID)*1.7)
	flameLen := math.Min(4.8*flicker, math.Max(0.35, traveled*0.95))
	flameMid := rl.NewVector3(
		float32(pos.X-dx*(bodyLen+flameLen*0.48)),
		float32(z-dy*(bodyLen+flameLen*0.48)),
		float32(pos.Y-dz*(bodyLen+flameLen*0.48)),
	)
	flameTip := rl.NewVector3(
		float32(pos.X-dx*(bodyLen+flameLen)),
		float32(z-dy*(bodyLen+flameLen)),
		float32(pos.Y-dz*(bodyLen+flameLen)),
	)
	rl.DrawCylinderEx(flameTip, bodyRear, 0.04, 0.44, 7, rl.NewColor(255, 134, 28, 205))
	rl.DrawCylinderEx(flameMid, bodyRear, 0.09, 0.29, 6, rl.NewColor(255, 246, 184, 250))
	rl.DrawSphere(bodyRear, 0.34, rl.NewColor(255, 232, 138, 245))
}

// DrawShots renders short-lived muzzle flashes and expanding gun-smoke puffs for recent shots.
func DrawShots(view sim.View, alpha float64, minX, minY, maxX, maxY float64) {
	shots := view.RecentShots()
	if len(shots) == 0 {
		return
	}
	curTick := float64(view.Tick()) + alpha
	// Note: view.Tick() advances by +1 at the end of the firing tick, so a fresh ShotEvent
	// starts rendering at age = 1.0..2.0. Keep muzzle flash crisp (~1.5 ticks) so it vanishes
	// before a fast 145 u/s shell separates downrange (preventing a visual "double-shot" flash).
	const flashStart = 1.0
	const flashSpan = 1.4
	smokeDur := float64(view.GameData().Physics.TickRate) * 0.28
	if smokeDur < 7.0 {
		smokeDur = 7.0
	}

	for i := range shots {
		s := &shots[i]
		if s.Pos.X+6 < minX || s.Pos.X-6 > maxX || s.Pos.Y+6 < minY || s.Pos.Y-6 > maxY {
			continue
		}
		age := curTick - float64(s.Tick)
		if age < 0 || age > smokeDur {
			continue
		}
		if s.WeaponKey == "mlrs_rockets" {
			// Bright rocket launch ignition flash + fiery rear backblast cone & billowing launch plume
			dir := vec.FromAngle(s.Angle)
			st := vec.Clamp((age-flashStart)/(smokeDur-flashStart), 0, 1)
			// Forward launch flash at pod muzzle
			if age <= flashStart+flashSpan*1.35 {
				ft := vec.Clamp((age-flashStart)/(flashSpan*1.35), 0, 1)
				fa := uint8((1.0 - ft) * 245)
				muzzle := rl.NewVector3(float32(s.Pos.X), float32(s.Z), float32(s.Pos.Y))
				fwdTip := rl.NewVector3(
					float32(s.Pos.X+dir.X*(1.4+0.8*ft)),
					float32(s.Z+0.7+0.4*ft),
					float32(s.Pos.Y+dir.Y*(1.4+0.8*ft)),
				)
				rl.DrawSphere(muzzle, float32(0.55+0.28*ft), rl.NewColor(255, 248, 205, fa))
				rl.DrawCylinderEx(muzzle, fwdTip, 0.36, 0.06, 8, rl.NewColor(255, 168, 48, uint8(float64(fa)*0.85)))

				// Fiery backblast jet venting rearward & downward from the rear of the 36-deg rocket pod
				rearOrigin := rl.NewVector3(
					float32(s.Pos.X-dir.X*2.4),
					float32(math.Max(0.35, s.Z-1.45)),
					float32(s.Pos.Y-dir.Y*2.4),
				)
				rearTip := rl.NewVector3(
					float32(s.Pos.X-dir.X*(4.8+1.8*ft)),
					float32(math.Max(0.15, s.Z-2.55-0.35*ft)),
					float32(s.Pos.Y-dir.Y*(4.8+1.8*ft)),
				)
				rl.DrawCylinderEx(rearOrigin, rearTip, 0.34, 0.78, 8, rl.NewColor(255, 146, 36, uint8(float64(fa)*0.82)))
				rl.DrawSphere(rearOrigin, float32(0.52+0.22*ft), rl.NewColor(255, 236, 152, fa))
			}
			// Billowing white-gray launch & backblast smoke cloud
			sa := uint8(vec.Clamp((1.0-st)*0.82, 0, 1) * 195)
			for k := 0; k < 3; k++ {
				kf := float64(k)
				backDist := 2.4 + kf*1.45 + 2.8*st
				bx := s.Pos.X - dir.X*backDist
				by := s.Pos.Y - dir.Y*backDist
				bz := math.Max(0.30, s.Z-1.4-kf*0.35+1.35*st)
				sr := float32(0.58 + 0.32*kf + 1.15*st)
				rl.DrawSphere(rl.NewVector3(float32(bx), float32(bz), float32(by)), sr, rl.NewColor(224, 224, 226, sa))
			}
			continue
		}
		if s.BlastRadius <= 0.35 {
			// Crisp small-arms MG muzzle spark (no heavy cannon flash or smoke cloud)
			if age <= flashStart+flashSpan*0.65 {
				ft := vec.Clamp((age-flashStart)/(flashSpan*0.65), 0, 1)
				fa := uint8((1.0 - ft) * 225)
				dir := vec.FromAngle(s.Angle)
				base := rl.NewVector3(float32(s.Pos.X), float32(s.Z), float32(s.Pos.Y))
				tip := rl.NewVector3(
					float32(s.Pos.X+dir.X*(0.55+0.25*ft)),
					float32(s.Z+0.02),
					float32(s.Pos.Y+dir.Y*(0.55+0.25*ft)),
				)
				rl.DrawCylinderEx(base, tip, 0.09, 0.015, 5, rl.NewColor(255, 242, 180, fa))
			}
			continue
		}
		caliber := vec.Clamp(s.BlastRadius/2.0, 0.55, 1.6)
		dir := vec.FromAngle(s.Angle)

		// Crisp, short white-gold muzzle flash puff right at barrel tip
		if age <= flashStart+flashSpan {
			ft := vec.Clamp((age-flashStart)/flashSpan, 0, 1)
			fa := uint8((1.0 - ft) * 240)
			base := rl.NewVector3(float32(s.Pos.X), float32(s.Z), float32(s.Pos.Y))
			tip := rl.NewVector3(
				float32(s.Pos.X+dir.X*(0.9+0.4*ft)*caliber),
				float32(s.Z+0.05),
				float32(s.Pos.Y+dir.Y*(0.9+0.4*ft)*caliber),
			)
			rl.DrawSphere(base, float32((0.48+0.18*ft)*caliber), rl.NewColor(255, 250, 215, fa))
			rl.DrawCylinderEx(base, tip, float32(0.32*caliber), 0.04, 8, rl.NewColor(255, 200, 82, uint8(float64(fa)*0.80)))
		}

		// Drifting light-grey gun-smoke puff
		st := vec.Clamp((age-flashStart)/(smokeDur-flashStart), 0, 1)
		sa := uint8(vec.Clamp((1.0-st)*0.65, 0, 1) * 165)
		smokePos := rl.NewVector3(
			float32(s.Pos.X+dir.X*(0.5+2.0*st)*caliber),
			float32(s.Z+0.22+0.85*st),
			float32(s.Pos.Y+dir.Y*(0.5+2.0*st)*caliber),
		)
		rl.DrawSphere(smokePos, float32((0.32+0.70*st)*caliber), rl.NewColor(205, 208, 212, sa))
	}
}

// DrawBlasts renders land fireballs, shockwave rings, rising dark explosion smoke, and water plumes.
func DrawBlasts(view sim.View, alpha float64) {
	blasts := view.RecentBlasts()
	if len(blasts) == 0 {
		return
	}
	curTick := float64(view.Tick()) + alpha
	maxAge := float64(view.GameData().Physics.TickRate) * 0.55
	if maxAge <= 1 {
		maxAge = 16
	}
	for idx, b := range blasts {
		age := curTick - float64(b.Tick)
		dur := maxAge
		if b.InWater {
			dur = maxAge * 1.45
		}
		if age < 0 || age > dur {
			continue
		}
		t := age / dur
		if b.InWater {
			// Water explosion plume or cliff-plunge entry splash: expanding white/cyan surface wave rings + spray column
			surfY := float32(b.Z) + 0.08
			ring1R := float32(0.9 + b.Radius*0.72*t)
			a1 := uint8(vec.Clamp(1.0-t, 0, 1) * 235)
			pos := rl.NewVector3(float32(b.Pos.X), surfY, float32(b.Pos.Y))
			rl.DrawCylinderWires(pos, ring1R, ring1R, 0.08, 28, rl.NewColor(225, 246, 255, a1))
			if t > 0.14 {
				t2 := (t - 0.14) / 0.86
				ring2R := float32(0.7 + b.Radius*0.50*t2)
				a2 := uint8(vec.Clamp(1.0-t2, 0, 1) * 185)
				rl.DrawCylinderWires(pos, ring2R, ring2R, 0.06, 24, rl.NewColor(168, 224, 248, a2))
			}
			plumeEnd := 0.62
			peakH := 5.8
			baseR := 2.4
			if b.SplashOnly {
				plumeEnd = 0.48
				peakH = vec.Clamp(b.Radius*0.55, 1.8, 4.2)
				baseR = vec.Clamp(b.Radius*0.26, 0.9, 1.8)
			}
			if t < plumeEnd {
				u := t / plumeEnd
				arc := 4.0 * u * (1.0 - u)
				colH := float32(math.Max(0.25, peakH*arc))
				colRBot := float32(baseR * (0.65 + 0.55*u))
				colRTop := float32(baseR * (0.28 + 0.45*u))
				pa := uint8(vec.Clamp((1.0-u*0.85)*195, 0, 210))
				rl.DrawCylinder(pos, colRTop, colRBot, colH, 14, rl.NewColor(224, 245, 255, pa))
				capPos := rl.NewVector3(float32(b.Pos.X), surfY+colH, float32(b.Pos.Y))
				rl.DrawSphere(capPos, colRTop*1.25, rl.NewColor(242, 252, 255, uint8(float64(pa)*0.9)))
			}
			continue
		}

		// Land explosion: expanding shockwave ring, bright core flash, orange fireball, and rising dark smoke
		scale := vec.Clamp(b.Radius/4.5, 0.45, 2.2)
		r := float32(0.6*scale + b.Radius*t)
		a := uint8(vec.Clamp(1.0-t, 0, 1) * 230)
		pos := rl.NewVector3(float32(b.Pos.X), float32(b.Z)+0.30, float32(b.Pos.Y))
		rl.DrawCylinderWires(pos, r, r, 0.22, 24, rl.NewColor(255, 195, 75, a))

		if t < 0.22 {
			ca := uint8((1.0 - t/0.22) * 235)
			rl.DrawSphere(pos, float32((0.9+t*3.2)*scale), rl.NewColor(255, 250, 210, ca))
		}
		if t < 0.44 {
			ft := t / 0.44
			fa := uint8((1.0 - ft) * 195)
			fbPos := rl.NewVector3(float32(b.Pos.X), float32(b.Z)+float32(0.4+1.4*ft*scale), float32(b.Pos.Y))
			rl.DrawSphere(fbPos, float32((1.1+2.2*ft)*scale), rl.NewColor(255, 138, 38, fa))
		}
		if t > 0.10 {
			st := (t - 0.10) / 0.90
			sa := uint8(vec.Clamp((1.0-st)*0.82, 0, 1) * 175)
			for k := 0; k < 3; k++ {
				ang := float64(idx*19+k*120) * (math.Pi / 180.0)
				drift := (0.45 + 1.35*st) * scale
				sx := b.Pos.X + math.Cos(ang)*drift*0.65
				sy := b.Pos.Y + math.Sin(ang)*drift*0.65
				sz := b.Z + (0.65+2.6*st+float64(k)*0.35)*scale
				sr := float32((0.65 + 1.45*st) * scale)
				rl.DrawSphere(rl.NewVector3(float32(sx), float32(sz), float32(sy)), sr, rl.NewColor(54, 52, 50, sa))
			}
		}
	}
}
