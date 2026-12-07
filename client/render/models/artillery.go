package models

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
)

func init() {
	Register(Spec{
		Key:           "artillery",
		Title:         "Artillery SPG",
		Category:      CategoryVehicle,
		DefaultRadius: 2.2,
		Icon: Icon2DSpec{
			HullW:   0.46,
			HullH:   0.62,
			TrackW:  0.14,
			TurretR: 0.17,
			GunLen:  0.42,
		},
		Build: buildArtilleryMeshes,
	})
}

func buildArtilleryMeshes() ModelMeshes {
	const (
		hullLen   = 4.35
		hullW     = 2.35
		hullH     = 0.96
		trackW    = 0.50
		turR      = 0.92
		barrelLen = 3.65
		barrelW   = 0.31
	)
	m := BuildStandardTankMeshes(TankSpecParams{
		HullLen:      hullLen,
		HullW:        hullW,
		HullH:        hullH,
		TrackW:       trackW,
		TurretR:      turR,
		BarrelLen:    barrelLen,
		BarrelW:      barrelW,
		RecoilStroke: 1.15,
	})

	trackCol := rl.NewColor(44, 47, 52, 0)
	barrelCol := rl.NewColor(48, 52, 58, 0)
	charredCol := rl.NewColor(32, 30, 28, 0)
	hullCol := TeamPrimaryColor(255)
	deckCol := TeamAccentColor(232)
	turretCol := TeamAccentColor(255)

	hullBot := hullH * 0.16
	hullTop := hullH * 0.96
	deckH := hullH * 0.18

	// Custom SPG hull: forward driver/engine cab + recessed rear gun deck + heavy rear recoil spade
	UnloadMeshSafe(&m.HullIntact)
	var hb MeshBuilder
	hb.AddBox(0, (hullBot+hullTop)*0.5, 0, hullLen, hullTop-hullBot, hullW, hullCol)
	hb.AddBox(hullLen*0.24, hullTop+deckH*0.95, 0, hullLen*0.38, deckH*1.9, hullW*0.86, deckCol)
	hb.AddBox(-hullLen*0.54, hullBot+hullH*0.28, 0, 0.34, hullH*0.52, hullW*0.94, trackCol)
	m.HullIntact = hb.Upload()

	// Rear-mounted open-top artillery casemate/shield + dark breech block
	UnloadMeshSafe(&m.Turret)
	m.TurretOffX = -0.65
	m.TurretOffY = hullTop + deckH*0.4
	turH := hullH * 0.78
	turLen := turR * 1.72
	turW := turR * 1.54
	var tub MeshBuilder
	tub.AddBox(0, turH*0.20, 0, turLen*0.92, turH*0.40, turW*1.02, turretCol)
	tub.AddBox(0.05, turH*0.62, -turW*0.44, turLen*0.78, turH*0.62, 0.22, turretCol)
	tub.AddBox(0.05, turH*0.62, +turW*0.44, turLen*0.78, turH*0.62, 0.22, turretCol)
	tub.AddBox(turLen*0.26, turH*0.55, 0, 0.56, turH*0.58, turW*0.58, charredCol)
	m.Turret = tub.Upload()

	// Elevated 36 deg heavy howitzer barrel with breech cylinder, recuperator sleeve, and muzzle brake
	UnloadMeshSafe(&m.Gun)
	m.GunPitch = 36.0 * math.Pi / 180.0
	m.GunOffX = 0.30
	m.GunOffY = turH * 0.62
	var gb MeshBuilder
	gb.AddBox(-barrelLen*0.30, 0, 0, barrelLen*0.36, barrelW*1.45, barrelW*1.45, charredCol)
	gb.AddBox(0.10, 0, 0, barrelLen*0.92, barrelW, barrelW, barrelCol)
	gb.AddBox(barrelLen*0.45, 0, 0, barrelLen*0.15, barrelW*1.62, barrelW*1.62, charredCol)
	m.Gun = gb.Upload()

	return m
}
