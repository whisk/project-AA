package models

import rl "github.com/gen2brain/raylib-go/raylib"

func init() {
	Register(Spec{
		Key:           "gun_turret",
		Title:         "Gun Turret",
		Category:      CategoryDefence,
		DefaultRadius: 2.0,
		Icon: Icon2DSpec{
			HullW:   0.52,
			HullH:   0.52,
			TrackW:  0,
			TurretR: 0.22,
			GunLen:  0.36,
		},
		Build: func() ModelMeshes {
			return buildDefenceTurretMeshes(3.6, 1.12, 2.30, 0.27, 0.95)
		},
	})
}

func buildDefenceTurretMeshes(padSize, turR, barrelLen, barrelW, recoil float64) ModelMeshes {
	concreteCol := rl.NewColor(92, 96, 102, 0)
	rimCol := rl.NewColor(64, 68, 74, 0)
	barrelCol := rl.NewColor(48, 52, 58, 0)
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
	m.TurretOffY = 1.46

	var hb MeshBuilder
	hb.AddBox(0, 0.25, 0, padSize*1.04, 1.15, padSize*1.04, concreteCol)
	hb.AddBox(0, 0.95, 0, padSize*0.78, 0.45, padSize*0.78, rimCol)
	hb.AddCylinder(0, 1.05, 1.48, 0, turR*1.12, turR*1.04, 8, hullCol)
	m.HullIntact = hb.Upload()

	var wb MeshBuilder
	wb.AddBox(0, 0.25, 0, padSize*1.04, 1.05, padSize*1.04, concreteCol)
	wb.AddBox(0, 0.90, 0, turR*1.12, 0.24, turR*1.12, charredCol)
	m.HullWreck = wb.Upload()

	turH := 0.74 * (turR / 1.12)
	turLen := turR * 1.72
	turW := turR * 1.54
	mantLen := turR * 0.24
	var tub MeshBuilder
	tub.AddBox(0, turH*0.5, 0, turLen, turH, turW, turretCol)
	tub.AddBox(turLen*0.5+mantLen*0.5, turH*0.50, 0, mantLen, turH*0.64, turW*0.62, mantletCol)
	m.Turret = tub.Upload()

	m.GunOffX = turLen*0.5 + mantLen + barrelLen*0.5
	m.GunOffY = turH * 0.52
	var gb MeshBuilder
	gb.AddBox(0, 0, 0, barrelLen, barrelW, barrelW, barrelCol)
	gb.AddBox(barrelLen*0.44, 0, 0, barrelLen*0.14, barrelW*1.35, barrelW*1.35, charredCol)
	m.Gun = gb.Upload()

	var hf MeshBuilder
	hf.AddBox(0, 0.45, 0, padSize*0.48, 0.75, padSize*0.84, concreteCol)
	m.HullFront = hf.Upload()

	var hr MeshBuilder
	hr.AddBox(0, 0.42, 0, padSize*0.46, 0.70, padSize*0.80, rimCol)
	m.HullRear = hr.Upload()

	var tc MeshBuilder
	tc.AddBox(0, turH*0.42, 0, turLen*0.58, turH*0.78, turW*0.54, turretCol)
	m.TurretChunk = tc.Upload()

	return m
}
