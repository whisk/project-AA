package combat

import (
	"math"
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/vec"
)

func TestEffectiveRangeHighGroundBonusAndCap(t *testing.T) {
	cfg := data.WeaponsConfig{
		HighGroundRangeBonusPerUnit: 0.015,
		HighGroundRangeBonusCap:     0.30,
	}
	wDef := data.WeaponDef{Range: 26.0}

	if got := EffectiveRange(wDef, 10, 10, cfg); got != 26.0 {
		t.Fatalf("same height expected 26.0, got %.3f", got)
	}
	if got := EffectiveRange(wDef, 4, 14, cfg); got != 26.0 {
		t.Fatalf("low ground should not reduce range, got %.3f", got)
	}
	// +10 units above target -> +15% range = 29.9
	if got := EffectiveRange(wDef, 20, 10, cfg); math.Abs(got-29.9) > 1e-6 {
		t.Fatalf("+10u high ground expected 29.9, got %.4f", got)
	}
	// +40 units above target -> capped at +30% = 33.8
	if got := EffectiveRange(wDef, 50, 10, cfg); math.Abs(got-33.8) > 1e-6 {
		t.Fatalf("+40u high ground should cap at 33.8, got %.4f", got)
	}
}

func TestSolveBallisticAccuracyAndMovingLead(t *testing.T) {
	start := vec.V2(10, 20)
	startZ := 6.0
	target := vec.V2(38, 24)
	targetZ := 4.5
	speed := 44.0
	gravity := 30.0

	sol, ok := SolveBallistic(start, startZ, target, targetZ, vec.Vec2{}, speed, gravity, false)
	if !ok {
		t.Fatalf("expected valid ballistic solution")
	}
	endPos := start.Add(sol.Vel.Scale(sol.FlightTime))
	endZ := startZ + sol.VZ*sol.FlightTime - 0.5*gravity*sol.FlightTime*sol.FlightTime
	if endPos.Dist(target) > 1e-4 || math.Abs(endZ-targetZ) > 1e-4 {
		t.Fatalf("static impact mismatch: got (%v, %.4f), want (%v, %.4f)", endPos, endZ, target, targetZ)
	}

	// Moving target lead: target moves north at 8 u/s
	tVel := vec.V2(0, -8.0)
	solLead, ok := SolveBallistic(start, startZ, target, targetZ, tVel, speed, gravity, false)
	if !ok {
		t.Fatalf("expected valid moving-target lead solution")
	}
	shellPos := start.Add(solLead.Vel.Scale(solLead.FlightTime))
	targetAtImpact := target.Add(tVel.Scale(solLead.FlightTime))
	if errDist := shellPos.Dist(targetAtImpact); errDist > 0.15 {
		t.Fatalf("moving lead error too large: %.3fu (shell=%v, target=%v)", errDist, shellPos, targetAtImpact)
	}
}

func TestCheckLineOfFireBlockedByHillAndClearOverFlat(t *testing.T) {
	start := vec.V2(10, 50)
	target := vec.V2(36, 50)
	sol, ok := SolveBallistic(start, 4.0, target, 4.0, vec.Vec2{}, 44.0, 30.0, false)
	if !ok {
		t.Fatalf("expected valid ballistic solution")
	}

	flat := func(pos vec.Vec2, z float64) bool {
		return z <= 2.5
	}
	if !CheckLineOfFire(start, 4.0, sol, 30.0, 0.5, flat) {
		t.Fatalf("expected clear LOF over flat ground")
	}

	hill := func(pos vec.Vec2, z float64) bool {
		// 9u-tall hill crest at x=23
		h := 2.5
		if math.Abs(pos.X-23.0) < 5.0 {
			h = 9.0
		}
		return z <= h
	}
	if CheckLineOfFire(start, 4.0, sol, 30.0, 0.5, hill) {
		t.Fatalf("expected LOF to be blocked by 9u hill crest")
	}
}

func TestStepProjectileHitsTerrainAndEntity(t *testing.T) {
	start := vec.V2(10, 50)
	target := vec.V2(34, 50)
	sol, ok := SolveBallistic(start, 4.5, target, 4.5, vec.Vec2{}, 44.0, 30.0, false)
	if !ok {
		t.Fatalf("expected valid ballistic solution")
	}

	// 1. Direct hill impact mid-flight
	pHill := &Projectile{
		ID: 1, ShooterID: 10, Team: 0,
		Pos: start, PrevPos: start, Z: 4.5, PrevZ: 4.5,
		Vel: sol.Vel, VZ: sol.VZ, MaxAge: 5.0,
	}
	hillH := func(x, y float64) float64 {
		if math.Abs(x-22.0) < 4.0 {
			return 10.0
		}
		return 3.0
	}
	var hit HitResult
	for i := 0; i < 60 && hit.Kind == HitNone; i++ {
		hit = StepProjectile(pHill, 1.0/60.0, 30.0, 128, 128, 2.0, hillH, nil)
	}
	if hit.Kind != HitTerrain || hit.Pos.X > 26.5 || hit.Pos.X < 17.5 {
		t.Fatalf("expected hill terrain hit near x=22, got kind=%v pos=%v", hit.Kind, hit.Pos)
	}

	// 2. Entity cylinder hit at target
	pEnt := &Projectile{
		ID: 2, ShooterID: 10, Team: 0,
		Pos: start, PrevPos: start, Z: 4.5, PrevZ: 4.5,
		Vel: sol.Vel, VZ: sol.VZ, MaxAge: 5.0,
	}
	flatH := func(x, y float64) float64 { return 3.0 }
	entHit := func(pos vec.Vec2, z float64, shooterID uint32, age float64) uint32 {
		if pos.Dist(target) <= 2.0 && z >= 3.0 && z <= 6.2 {
			return 99
		}
		return 0
	}
	hit = HitResult{}
	for i := 0; i < 60 && hit.Kind == HitNone; i++ {
		hit = StepProjectile(pEnt, 1.0/60.0, 30.0, 128, 128, 2.0, flatH, entHit)
	}
	if hit.Kind != HitEntity || hit.EntityID != 99 {
		t.Fatalf("expected entity 99 hit, got kind=%v eid=%d pos=%v", hit.Kind, hit.EntityID, hit.Pos)
	}
}

func TestZeroInMultiplierAndApplyBallisticSpread(t *testing.T) {
	cfg := data.AccuracyConfig{
		ZeroInMoveTolerance:  4.0,
		ZeroInFactorPerShot:  0.62,
		ZeroInMinMult:        0.14,
		MovingSpreadBonus:    0.65,
		ElevationSpreadRatio: 0.45,
	}
	m0 := ZeroInMultiplier(0, cfg)
	m1 := ZeroInMultiplier(1, cfg)
	m3 := ZeroInMultiplier(3, cfg)
	m8 := ZeroInMultiplier(8, cfg)
	if !(m0 == 1.0 && m1 < m0 && m3 < m1 && m8 == 0.14) {
		t.Fatalf("unexpected zero-in curve: m0=%.3f m1=%.3f m3=%.3f m8=%.3f", m0, m1, m3, m8)
	}

	v0 := vec.V2(140.0, 0)
	vz0 := 6.0
	spd0 := math.Hypot(v0.Len(), vz0)
	v1, vz1 := ApplyBallisticSpread(v0, vz0, 0.05, 0.02)
	spd1 := math.Hypot(v1.Len(), vz1)
	if math.Abs(spd1-spd0) > 1e-6 {
		t.Fatalf("spread must preserve launch speed: %.4f vs %.4f", spd1, spd0)
	}
	if math.Abs(v1.Angle()-0.05) > 1e-6 {
		t.Fatalf("expected yaw angle 0.05 rad, got %.5f", v1.Angle())
	}
}

func TestWeaponGravityScalesHighArcSpeed(t *testing.T) {
	cfg := data.WeaponsConfig{HighGroundRangeBonusCap: 0.30}
	direct := data.WeaponDef{Range: 76, ShellSpeed: 140, HighArc: false}
	if g := WeaponGravity(direct, 30.0, cfg); g != 30.0 {
		t.Fatalf("direct-fire weapon should keep base gravity 30.0, got %.2f", g)
	}

	howitzer := data.WeaponDef{Range: 165, MinRange: 35, ShellSpeed: 105, HighArc: true}
	gArt := WeaponGravity(howitzer, 30.0, cfg)
	if gArt <= 45.0 {
		t.Fatalf("expected scaled artillery gravity > 45, got %.2f", gArt)
	}

	// Verify +30% speed ratio vs base gravity 30.0 at mid-range (100u)
	solOld, okOld := SolveBallistic(vec.V2(0, 0), 3.7, vec.V2(100, 0), 1.0, vec.Vec2{}, howitzer.ShellSpeed, 30.0, true)
	solNew, okNew := SolveBallistic(vec.V2(0, 0), 3.7, vec.V2(100, 0), 1.0, vec.Vec2{}, howitzer.ShellSpeed, gArt, true)
	if !okOld || !okNew {
		t.Fatalf("expected valid mid-range solutions (old=%v new=%v)", okOld, okNew)
	}
	speedRatio := solNew.Vel.Len() / solOld.Vel.Len()
	if math.Abs(speedRatio-1.30) > 0.02 {
		t.Fatalf("expected ~1.30x artillery speed ratio, got %.3fx (tOld=%.2fs tNew=%.2fs)", speedRatio, solOld.FlightTime, solNew.FlightTime)
	}

	// Verify full +30% high-ground range (214.5u) remains solvable
	if _, ok := SolveBallistic(vec.V2(0, 0), 20.0, vec.V2(214.5, 0), 0.0, vec.Vec2{}, howitzer.ShellSpeed, gArt, true); !ok {
		t.Fatalf("expected high-ground max-range artillery shot (214.5u) to remain solvable")
	}
}

func TestFacingArmor5050HullAndTurret(t *testing.T) {
	fa := data.FacingArmorConfig{Front: 0.75, Side: 1.60, Rear: 2.20} // defaults to 150° front, 60°+60° sides, 90° rear
	// Projectile traveling east (+X) strikes a west-facing target (angle=Pi) in the front,
	// a south-facing target (angle=Pi/2) in the side, and an east-facing target (angle=0) in the rear.
	hitVel := vec.V2(120, 0)
	deg := func(d float64) float64 { return d * math.Pi / 180.0 }

	cases := []struct {
		name   string
		hull   float64
		turret float64
		want   float64
	}{
		{"front_hull_and_turret", math.Pi, math.Pi, 0.75},
		{"front_boundary_74deg", math.Pi - deg(74), math.Pi - deg(74), 0.75},
		{"side_boundary_76deg", math.Pi - deg(76), math.Pi - deg(76), 1.60},
		{"side_hull_front_turret", math.Pi * 0.5, math.Pi, 0.5*1.60 + 0.5*0.75},
		{"front_hull_rear_turret", math.Pi, 0.0, 0.5*0.75 + 0.5*2.20},
		{"side_hull_and_turret", math.Pi * 0.5, -math.Pi * 0.5, 1.60},
		{"side_boundary_134deg", math.Pi - deg(134), math.Pi - deg(134), 1.60},
		{"rear_boundary_136deg", math.Pi - deg(136), math.Pi - deg(136), 2.20},
		{"rear_hull_and_turret", 0.0, 0.0, 2.20},
	}
	for _, tc := range cases {
		got := FacingArmorMultiplier(tc.hull, tc.turret, hitVel, fa)
		if math.Abs(got-tc.want) > 1e-6 {
			t.Errorf("%s: FacingArmorMultiplier = %.4f, want %.4f", tc.name, got, tc.want)
		}
	}
}

func TestScoreTargetOverkillFlankAndRolePriority(t *testing.T) {
	// 1. Overkill avoidance: doomed enemy (IncomingDamage >= HP) must lose sharply to fresh target.
	doomed := ScoreTarget(TargetScoreInput{
		EffectiveDamage: 78, TargetHP: 100, TargetMaxHP: 340, IncomingDamage: 120,
		Dist: 40, MaxRange: 84, ThreatDPS: 30, IsCurrentTarget: true,
	})
	fresh := ScoreTarget(TargetScoreInput{
		EffectiveDamage: 78, TargetHP: 340, TargetMaxHP: 340, IncomingDamage: 0,
		Dist: 55, MaxRange: 84, ThreatDPS: 30,
	})
	if doomed >= fresh*0.25 {
		t.Fatalf("expected doomed target (%.1f) to score far below fresh target (%.1f)", doomed, fresh)
	}

	// 2. Exposed flank/rear (higher EffectiveDamage) beats frontal armor on otherwise equal target.
	frontTank := ScoreTarget(TargetScoreInput{
		EffectiveDamage: 42 * 0.75, TargetHP: 340, TargetMaxHP: 340, Dist: 45, MaxRange: 70, ThreatDPS: 32,
	})
	flankTank := ScoreTarget(TargetScoreInput{
		EffectiveDamage: 42 * 1.60, TargetHP: 340, TargetMaxHP: 340, Dist: 52, MaxRange: 70, ThreatDPS: 32,
	})
	if flankTank <= frontTank {
		t.Fatalf("expected exposed flank target (%.1f) to outscore frontal target (%.1f)", flankTank, frontTank)
	}

	// 3. Low-HP finisher beats full-HP twin target.
	fullHP := ScoreTarget(TargetScoreInput{
		EffectiveDamage: 42, TargetHP: 150, TargetMaxHP: 150, Dist: 45, MaxRange: 70, ThreatDPS: 23,
	})
	lowHP := ScoreTarget(TargetScoreInput{
		EffectiveDamage: 42, TargetHP: 35, TargetMaxHP: 150, Dist: 50, MaxRange: 70, ThreatDPS: 23,
	})
	if lowHP <= fullHP*1.5 {
		t.Fatalf("expected one-shot low-HP target (%.1f) to strongly outscore full-HP target (%.1f)", lowHP, fullHP)
	}

	// 4. Buggy MG strongly prefers soft enemy buggy (11 dmg) over armored tank (1.1 dmg).
	softBuggy := ScoreTarget(TargetScoreInput{
		EffectiveDamage: 11, TargetHP: 85, TargetMaxHP: 85, Dist: 42, MaxRange: 52, ThreatDPS: 55,
	})
	armoredTank := ScoreTarget(TargetScoreInput{
		EffectiveDamage: 1.1, TargetHP: 620, TargetMaxHP: 620, Dist: 30, MaxRange: 52, ThreatDPS: 38,
	})
	if softBuggy <= armoredTank*5.0 {
		t.Fatalf("expected buggy MG to overwhelmingly prefer soft buggy (%.1f) over armored tank (%.1f)", softBuggy, armoredTank)
	}
}
