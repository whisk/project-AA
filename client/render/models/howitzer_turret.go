package models

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
)

func init() {
	Register(Spec{
		Key:           "howitzer_turret",
		Title:         "Howitzer Turret",
		Category:      CategoryDefence,
		DefaultRadius: 2.4,
		Icon: Icon2DSpec{
			HullW:   0.56,
			HullH:   0.56,
			TrackW:  0,
			TurretR: 0.24,
			GunLen:  0.46,
		},
		Build: buildHowitzerTurretMeshes,
	})
}

func buildHowitzerTurretMeshes() ModelMeshes {
	const (
		padSize   = 4.40
		turR      = 1.28
		barrelLen = 4.10
		barrelW   = 0.35
		recoil    = 1.25
	)

	concreteCol := rl.NewColor(96, 100, 106, 0)
	concreteDark := rl.NewColor(72, 76, 82, 0)
	sandbagCol := rl.NewColor(158, 144, 114, 0)
	sandbagDark := rl.NewColor(128, 116, 90, 0)
	ammoCol := rl.NewColor(76, 92, 64, 0)
	hazardCol := rl.NewColor(224, 180, 48, 0)
	steelDark := rl.NewColor(44, 48, 54, 0)
	steelMid := rl.NewColor(96, 102, 110, 0)
	barrelCol := rl.NewColor(50, 54, 60, 0)
	charredCol := rl.NewColor(32, 30, 28, 0)
	hullCol := TeamPrimaryColor(255)
	turretCol := TeamAccentColor(255)
	mantletCol := TeamPrimaryColor(215)

	var m ModelMeshes
	m.HullLen = padSize
	m.HullW = padSize
	m.NoTracks = true
	m.StaticBuilding = true
	m.BarrelLen = barrelLen
	m.RecoilStroke = recoil
	m.TurretOffX = 0
	m.TurretOffY = 1.54

	// 1. Heavy Octagonal Concrete Bunker Pad + Sandbag Revetment Collar + Ready Ammo Crates
	var hb MeshBuilder
	// Deeply seated octagonal reinforced concrete pad (extends to -0.32 for clean slope embed)
	hb.AddCylinder(0, -0.32, 0.72, 0, 2.48, 2.34, 8, concreteCol)
	hb.AddCylinder(0, 0.70, 0.86, 0, 2.18, 2.08, 8, concreteDark)

	// Perimeter sandbag / armored revetment collar segments on 4 flanks
	for _, side := range []float64{-1.0, 1.0} {
		// North/South (-Z/+Z) sandbag berms
		hb.AddTaperedBox(0, 0.72, 1.24, side*1.92, 2.35, 0.56, 2.05, 0.36, sandbagCol)
		hb.AddBox(-0.65, 1.00, side*1.92, 0.14, 0.46, 0.48, sandbagDark)
		hb.AddBox(0.65, 1.00, side*1.92, 0.14, 0.46, 0.48, sandbagDark)
		// East/West (+X/-X) shorter revetment blocks
		hb.AddTaperedBox(side*1.92, 0.72, 1.14, 0, 0.54, 1.85, 0.36, 1.55, sandbagCol)
	}

	// Stacked ready-use artillery ammo crates on rear apron
	hb.AddBox(-1.42, 0.96, -1.22, 0.76, 0.44, 0.54, ammoCol)
	hb.AddBox(-1.42, 1.20, -1.22, 0.68, 0.08, 0.48, hazardCol)
	hb.AddBox(-1.42, 0.96, +1.22, 0.76, 0.44, 0.54, ammoCol)
	hb.AddBox(-1.38, 1.32, +1.18, 0.56, 0.32, 0.42, ammoCol)

	// Central armored turret ring pedestal
	hb.AddCylinder(0, 0.78, 1.48, 0, 1.48, 1.38, 8, hullCol)
	hb.AddCylinder(0, 1.46, 1.58, 0, 1.24, 1.24, 8, steelDark)
	m.HullIntact = hb.Upload()

	// 1b. Scorched Cratered Bunker Ruin (HullWreck)
	var wb MeshBuilder
	wb.AddCylinder(0, -0.32, 0.64, 0, 2.46, 2.30, 8, concreteCol)
	wb.AddBox(-1.55, 0.76, -1.35, 0.95, 0.34, 0.58, sandbagDark)
	wb.AddBox(1.45, 0.74, 1.42, 0.88, 0.30, 0.52, sandbagDark)
	wb.AddCylinder(0, 0.62, 1.04, 0, 1.38, 1.24, 8, concreteDark)
	wb.AddCylinder(0, 0.98, 1.18, 0, 1.12, 1.06, 8, charredCol)
	m.HullWreck = wb.Upload()

	// 2. Heavy Rotating Armored Artillery Turret
	turH := 1.05
	turLen := turR * 1.78 // 2.278
	turW := turR * 1.58   // 2.022
	var tub MeshBuilder
	// Main armored casemate body
	tub.AddBox(-0.08, turH*0.36, 0, turLen, turH*0.72, turW, turretCol)
	// Sloped heavy armored roof
	tub.AddTaperedBox(-0.10, turH*0.70, turH*1.04, 0, turLen*0.96, turW*0.96, turLen*0.76, turW*0.78, turretCol)
	// Rear armored counterweight bustle with dark louver vent
	tub.AddBox(-turLen*0.56, turH*0.54, 0, 0.44, turH*0.64, turW*0.84, mantletCol)
	tub.AddBox(-turLen*0.68, turH*0.56, 0, 0.14, turH*0.38, turW*0.56, steelDark)
	// Side cheek armor plates
	for _, side := range []float64{-1.0, 1.0} {
		tub.AddBox(0.04, turH*0.48, side*(turW*0.52), turLen*0.64, turH*0.50, 0.18, mantletCol)
	}
	// Commander cupola & rangefinder optic
	tub.AddCylinder(-0.22, turH*1.00, turH*1.26, -turW*0.24, 0.34, 0.30, 8, mantletCol)
	tub.AddBox(0.32, turH*1.08, turW*0.24, 0.32, 0.22, 0.26, steelDark)
	// Forward recessed elevation mantlet & gun cradle
	tub.AddBox(turLen*0.44, turH*0.54, 0, 0.50, turH*0.68, turW*0.58, mantletCol)
	tub.AddBox(turLen*0.56, turH*0.54, -0.34, 0.40, turH*0.54, 0.18, charredCol)
	tub.AddBox(turLen*0.56, turH*0.54, +0.34, 0.40, turH*0.54, 0.18, charredCol)
	m.Turret = tub.Upload()

	// 3. Elevated 35 deg Heavy Howitzer Barrel with Bore Evacuator & Muzzle Brake
	m.GunPitch = 35.0 * math.Pi / 180.0
	m.GunOffX = 0.50
	m.GunOffY = turH * 0.57 // 0.5985
	var gb MeshBuilder
	halfL := barrelLen * 0.5 // 2.05; local X = -halfL at gunPivot, +halfL at BarrelTip
	// Heavy recuperator / recoil cradle sleeve
	gb.AddBox(-halfL+0.48, 0, 0, 1.24, barrelW*1.60, barrelW*1.60, charredCol)
	gb.AddCylinderX(-halfL+0.10, -halfL+1.20, barrelW*0.56, 0, barrelW*0.35, barrelW*0.32, 8, steelDark)
	// Tapered heavy howitzer tube
	gb.AddCylinderX(-halfL+0.05, halfL-0.28, 0, 0, barrelW*0.56, barrelW*0.46, 8, barrelCol)
	// Mid-barrel bore evacuator bulge
	gb.AddCylinderX(-0.22, 0.42, 0, 0, barrelW*0.74, barrelW*0.74, 8, steelMid)
	// Double-baffle heavy muzzle brake (tip at +halfL = +2.05)
	gb.AddBox(halfL-0.28, 0, 0, 0.16, barrelW*1.72, barrelW*1.82, charredCol)
	gb.AddBox(halfL-0.08, 0, 0, 0.16, barrelW*1.72, barrelW*1.82, charredCol)
	gb.AddBox(halfL-0.18, barrelW*0.76, 0, 0.36, barrelW*0.22, barrelW*1.52, steelDark)
	gb.AddBox(halfL-0.18, -barrelW*0.76, 0, 0.36, barrelW*0.22, barrelW*1.52, steelDark)
	m.Gun = gb.Upload()

	// 4. Distinct Tier-2 Breakup Chunks (each slot uploaded separately so Unload never double-frees)
	var hf MeshBuilder
	hf.AddBox(0, 0.44, 0, padSize*0.46, 0.78, padSize*0.80, concreteCol)
	hf.AddBox(0.35, 0.88, 0, padSize*0.24, 0.34, padSize*0.54, sandbagCol)
	m.HullFront = hf.Upload()

	var hr MeshBuilder
	hr.AddBox(0, 0.42, 0, padSize*0.44, 0.72, padSize*0.76, concreteDark)
	hr.AddBox(-0.25, 0.86, 0.25, 0.72, 0.38, 0.52, ammoCol)
	m.HullRear = hr.Upload()

	var tc MeshBuilder
	tc.AddBox(0, turH*0.42, 0, turLen*0.60, turH*0.78, turW*0.56, turretCol)
	tc.AddBox(0.32, turH*0.36, 0, 0.42, turH*0.52, turW*0.42, charredCol)
	m.TurretChunk = tc.Upload()

	var ts MeshBuilder
	ts.AddTaperedBox(0, 0.0, 0.56, 0, 1.65, 0.64, 1.32, 0.44, sandbagDark)
	ts.AddBox(0.15, 0.24, 0, 0.85, 0.32, 0.56, charredCol)
	m.TrackSegment = ts.Upload()

	return m
}
