package models

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
)

func init() {
	Register(Spec{
		Key:           "missile_launcher",
		Title:         "MLRS Missile Launcher",
		Category:      CategoryVehicle,
		DefaultRadius: 1.75,
		Icon: Icon2DSpec{
			HullW:   0.48,
			HullH:   0.66,
			TrackW:  0.13,
			Wheeled: true,
			TurretR: 0.21,
			GunLen:  0.34,
			TwinGun: true,
		},
		Build: buildMissileLauncherMeshes,
	})
}

func buildMissileLauncherMeshes() ModelMeshes {
	const (
		scale     = 1.75 / 2.30 // scaled to Battle tank footprint
		hullLen   = 4.90
		hullW     = 2.45
		hullH     = 1.05
		wheelW    = 0.40
		podLen    = 2.95
		podRecoil = 0.18
	)

	tireCol := rl.NewColor(32, 35, 40, 0)
	hubCol := rl.NewColor(88, 94, 102, 0)
	steelDark := rl.NewColor(44, 48, 54, 0)
	steelMid := rl.NewColor(96, 104, 114, 0)
	charredCol := rl.NewColor(30, 29, 28, 0)
	boreDark := rl.NewColor(18, 20, 24, 0)
	visorCol := rl.NewColor(26, 40, 56, 0)
	hazardCol := rl.NewColor(232, 186, 42, 0)
	warheadCol := rl.NewColor(236, 78, 34, 0)
	hullCol := TeamPrimaryColor(255)
	deckCol := TeamAccentColor(236)
	turretCol := TeamAccentColor(255)
	podTrimCol := TeamPrimaryColor(220)

	var m ModelMeshes
	m.HullLen = hullLen * scale
	m.HullW = hullW * scale
	m.TrackW = wheelW * scale
	m.TrackOffZ = 1.28 * scale // left/right 4-wheel bogies tucked cleanly beneath fender arches
	m.BarrelLen = podLen * scale
	m.RecoilStroke = podRecoil * scale

	// 1. Running Gear: 8x8 wheeled bogie pod (4 dark rubberized wheels + metallic hubs + axle rail per side)
	wheelXs := [4]float64{1.72, 0.62, -0.58, -1.68}
	const wheelR = 0.44
	var trb MeshBuilder
	for _, wx := range wheelXs {
		trb.AddCylinderZ(wx, wheelR, -wheelW*0.5, wheelW*0.5, wheelR, wheelR, 10, tireCol)
		trb.AddCylinderZ(wx, wheelR, -wheelW*0.54, wheelW*0.54, wheelR*0.48, wheelR*0.48, 8, hubCol)
	}
	trb.AddBox(0.02, wheelR+0.12, 0, hullLen*0.82, 0.14, wheelW*0.55, steelDark)
	trb.Scale(scale)
	m.Track = trb.Upload()

	// 2. Armored 8x8 Truck Hull: recessed inner frame, wheel-arch fenders, armored forward cab, rear outriggers
	var hb MeshBuilder
	// Inner armored chassis tub (narrow enough between wheels so tires sit in clean wheel wells)
	hb.AddBox(0, 0.68, 0, hullLen*0.98, 0.56, 1.96, hullCol)
	// Upper flatbed deck & full-width wheel-arch fender skirts above the 4 wheel pairs
	hb.AddBox(0, 1.00, 0, hullLen*0.98, 0.18, hullW, deckCol)
	// Heavy front armored bumper & tow hooks
	hb.AddBox(hullLen*0.50+0.06, 0.62, 0, 0.24, 0.36, hullW*0.94, steelDark)
	hb.AddBox(hullLen*0.50+0.14, 0.72, -hullW*0.32, 0.12, 0.12, 0.24, hazardCol)
	hb.AddBox(hullLen*0.50+0.14, 0.72, +hullW*0.32, 0.12, 0.12, 0.24, hazardCol)

	// Armored forward cab (+X: x in [0.85, 2.40])
	hb.AddBox(1.58, 1.42, 0, 1.56, 0.76, hullW*0.92, hullCol)
	// Sloped armored cab roof
	hb.AddTaperedBox(1.52, 1.78, 1.98, 0, 1.48, hullW*0.88, 1.18, hullW*0.78, deckCol)
	// Armored split windshield visor & side cab windows
	hb.AddBox(2.36, 1.54, 0, 0.12, 0.34, hullW*0.76, visorCol)
	hb.AddBox(2.38, 1.54, 0, 0.14, 0.36, 0.12, hullCol) // central armored windshield mullion
	for _, side := range []float64{-1.0, 1.0} {
		hb.AddBox(1.88, 1.54, side*(hullW*0.46), 0.58, 0.30, 0.08, visorCol)
	}
	// Roof hatch & blast-deflector bulkhead behind cab
	hb.AddBox(1.42, 2.02, -0.34, 0.44, 0.10, 0.44, steelDark)
	hb.AddBox(0.68, 1.42, 0, 0.16, 0.74, hullW*0.88, steelDark)

	// Side equipment lockers between front and rear wheel pairs
	for _, side := range []float64{-1.0, 1.0} {
		hb.AddBox(0.02, 0.68, side*1.12, 0.56, 0.42, 0.28, steelMid)
	}

	// Rear stabilizing outrigger jacks (left & right at rear corners)
	for _, side := range []float64{-1.0, 1.0} {
		sz := side * (hullW*0.5 + 0.08)
		hb.AddBox(-hullLen*0.46, 0.64, sz, 0.34, 0.92, 0.28, steelDark)
		hb.AddBox(-hullLen*0.46, 1.12, sz, 0.36, 0.12, 0.30, hazardCol)
		hb.AddBox(-hullLen*0.46, 0.14, sz+side*0.04, 0.46, 0.12, 0.42, steelMid)
	}
	hb.Scale(scale)
	m.HullIntact = hb.Upload()

	// 2b. Wreck Hull
	var wb MeshBuilder
	wb.AddBox(0, 0.68, 0, hullLen*0.98, 0.54, 1.96, hullCol)
	wb.AddBox(0, 0.98, 0, hullLen*0.98, 0.16, hullW, deckCol)
	wb.AddBox(1.58, 1.36, 0, 1.50, 0.66, hullW*0.90, hullCol)
	wb.AddBox(-0.70, 1.14, 0, 1.48, 0.22, 1.48, charredCol)
	wb.Scale(scale)
	m.HullWreck = wb.Upload()

	// 3. Rotating Rear Armored Turret Pedestal & Elevation Trunnion Cradle
	m.TurretOffX = -0.70 * scale
	m.TurretOffY = 1.08 * scale
	var tub MeshBuilder
	tub.AddCylinder(0, 0.0, 0.32, 0, 0.88, 0.82, 8, podTrimCol)
	tub.AddBox(0, 0.44, 0, 1.34, 0.28, 1.56, turretCol)
	// Twin armored trunnion side-arms rising cleanly into the launcher box flanks
	for _, side := range []float64{-1.0, 1.0} {
		tub.AddBox(-0.08, 0.84, side*0.78, 0.72, 0.72, 0.20, turretCol)
		tub.AddCylinderZ(-0.08, 1.06, side*0.66, side*0.92, 0.16, 0.16, 8, steelDark)
	}
	// Central hydraulic elevation ram housing
	tub.AddBox(0.28, 0.72, 0, 0.36, 0.48, 0.46, steelDark)
	tub.Scale(scale)
	m.Turret = tub.Upload()

	// 4. Elevated 36 deg 4-Tube Boxed Rocket Launcher Pod (2x2 bank with visible red/orange warhead nose cones)
	m.GunPitch = 36.0 * math.Pi / 180.0
	m.GunOffX = -0.45 * scale
	m.GunOffY = 0.66 * scale
	var gb MeshBuilder
	halfL := podLen * 0.5 // 1.475; local X in [-1.475, +1.475]
	// Main armored boxed launcher housing
	gb.AddBox(-0.08, 0, 0, podLen-0.22, 1.06, 1.42, turretCol)
	// Armored reinforcement ribs & side rails
	gb.AddBox(-0.62, 0, 0, 0.22, 1.14, 1.50, podTrimCol)
	gb.AddBox(0.46, 0, 0, 0.22, 1.14, 1.50, podTrimCol)
	// Front armored muzzle bezel collar & rear exhaust blast frame
	gb.AddBox(halfL-0.14, 0, 0, 0.20, 1.12, 1.48, steelDark)
	gb.AddBox(-halfL+0.08, 0, 0, 0.16, 1.12, 1.48, steelDark)
	gb.AddBox(-halfL+0.12, 0.58, 0, 0.24, 0.08, 1.44, hazardCol)
	// 2x2 bank of 4 octagonal launch tubes + recessed dark bores + peeking red/orange warhead nose tips
	tubeYs := [2]float64{-0.25, 0.25}
	tubeZs := [2]float64{-0.35, 0.35}
	for _, ty := range tubeYs {
		for _, tz := range tubeZs {
			// Outer launch tube sleeve protruding slightly from front bezel
			gb.AddCylinderX(halfL-0.28, halfL+0.02, ty, tz, 0.21, 0.21, 8, steelMid)
			// Dark bore collar
			gb.AddCylinderX(halfL-0.06, halfL+0.04, ty, tz, 0.165, 0.165, 8, boreDark)
			// Visible red/orange warhead nose cone peeking out of each launch tube
			gb.AddCylinderX(halfL-0.12, halfL+0.06, ty, tz, 0.125, 0.025, 8, warheadCol)
			// Rear exhaust vent ring
			gb.AddCylinderX(-halfL-0.04, -halfL+0.10, ty, tz, 0.19, 0.19, 8, boreDark)
		}
	}
	gb.Scale(scale)
	m.Gun = gb.Upload()

	// 5. Distinct Tier-2 Breakup Chunks (every slot distinctly uploaded)
	var hf MeshBuilder
	hf.AddBox(0, 0.56, 0, 1.95, 0.92, hullW*0.86, hullCol)
	hf.AddBox(0.45, 0.96, 0, 0.72, 0.32, hullW*0.72, visorCol)
	hf.Scale(scale)
	m.HullFront = hf.Upload()

	var hr MeshBuilder
	hr.AddBox(0, 0.44, 0, 2.20, 0.68, hullW*0.88, deckCol)
	hr.AddBox(-0.35, 0.80, 0, 1.15, 0.18, hullW*0.64, charredCol)
	hr.Scale(scale)
	m.HullRear = hr.Upload()

	var tc MeshBuilder
	tc.AddBox(0, 0.48, 0, 1.85, 0.88, 1.24, turretCol)
	tc.AddBox(0.75, 0.48, -0.32, 0.45, 0.30, 0.30, charredCol)
	tc.AddBox(0.75, 0.48, +0.32, 0.45, 0.30, 0.30, charredCol)
	tc.Scale(scale)
	m.TurretChunk = tc.Upload()

	var ts MeshBuilder
	ts.AddCylinderZ(-0.52, wheelR, -wheelW*0.5, wheelW*0.5, wheelR, wheelR, 8, tireCol)
	ts.AddCylinderZ(+0.52, wheelR, -wheelW*0.5, wheelW*0.5, wheelR, wheelR, 8, tireCol)
	ts.AddBox(0, wheelR, 0, 1.20, 0.16, wheelW*0.55, charredCol)
	ts.Scale(scale)
	m.TrackSegment = ts.Upload()

	return m
}
