package models

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/vec"
)

func init() {
	Register(Spec{
		Key:           "long_range_artillery",
		Title:         "Long-Range Artillery",
		Category:      CategoryVehicle,
		DefaultRadius: 1.75,
		Icon: Icon2DSpec{
			HullW:   0.50,
			HullH:   0.68,
			TrackW:  0.15,
			TurretR: 0.19,
			GunLen:  0.50,
		},
		Build: buildLongRangeArtilleryMeshes,
	})
}

func buildLongRangeArtilleryMeshes() ModelMeshes {
	const (
		scale     = 1.75 / 2.35 // scaled to Battle tank footprint
		hullLen   = 5.05
		hullW     = 2.70
		hullH     = 1.10
		trackW    = 0.50 // slightly narrower tracks relative to hull
		turR      = 1.04
		barrelLen = 4.90
		barrelW   = 0.36
	)
	m := BuildStandardTankMeshes(TankSpecParams{
		HullLen:      hullLen * scale,
		HullW:        hullW * scale,
		HullH:        hullH * scale,
		TrackW:       trackW * scale,
		TurretR:      turR * scale,
		BarrelLen:    barrelLen * scale,
		BarrelW:      barrelW * scale,
		RecoilStroke: 1.45 * scale,
	})

	trackCol := rl.NewColor(42, 45, 50, 0)
	treadCol := rl.NewColor(32, 34, 38, 0)
	steelDark := rl.NewColor(48, 52, 58, 0)
	steelMid := rl.NewColor(96, 102, 110, 0)
	barrelCol := rl.NewColor(52, 56, 62, 0)
	charredCol := rl.NewColor(30, 29, 28, 0)
	visorCol := rl.NewColor(22, 30, 38, 0)
	stowageCol := rl.NewColor(74, 78, 70, 0)
	hazardCol := rl.NewColor(224, 180, 46, 0)
	hullCol := TeamPrimaryColor(255)
	deckCol := TeamAccentColor(232)
	turretCol := TeamAccentColor(255)
	mantletCol := TeamPrimaryColor(215)

	hullBot := hullH * 0.16
	hullTop := hullH * 0.96
	deckH := hullH * 0.18

	// Heavy long siege tracks with armored upper track skirts and sprocket housings
	UnloadMeshSafe(&m.Track)
	trackH := hullH * 0.74
	var trb MeshBuilder
	trb.AddBox(0, trackH*0.5, 0, hullLen*1.04, trackH, trackW, trackCol)
	trb.AddBox(0, trackH+0.07, 0, hullLen*0.98, 0.14, trackW*0.92, treadCol)
	trb.AddBox(hullLen*0.48, trackH*0.56, 0, 0.44, 0.44, trackW*1.06, steelDark)
	trb.AddBox(-hullLen*0.48, trackH*0.56, 0, 0.44, 0.44, trackW*1.06, steelDark)
	trb.Scale(scale)
	m.Track = trb.Upload()

	// Heavy elongated siege hull: sloped glacis, forward armored cab, side ammo stowage, twin rear recoil spades
	UnloadMeshSafe(&m.HullIntact)
	var hb MeshBuilder
	// Main lower/mid armored hull
	hb.AddBox(0, (hullBot+hullTop)*0.5, 0, hullLen, hullTop-hullBot, hullW, hullCol)
	// Sloped front nose armor plate
	hb.AddTaperedBox(hullLen*0.44, hullBot+0.04, hullTop, 0, 0.85, hullW*0.96, 0.46, hullW*0.88, hullCol)
	// Forward armored driver/engine cab (+X)
	hb.AddBox(hullLen*0.26, hullTop+deckH*1.05, 0, hullLen*0.36, deckH*2.10, hullW*0.86, deckCol)
	hb.AddBox(hullLen*0.43, hullTop+deckH*1.25, -hullW*0.20, 0.18, deckH*0.80, hullW*0.32, visorCol)
	hb.AddBox(hullLen*0.20, hullTop+deckH*2.15, hullW*0.18, 0.92, 0.08, 0.72, steelDark) // engine louver grille
	hb.AddCylinder(hullLen*0.30, hullTop+deckH*2.05, hullTop+deckH*2.32, -hullW*0.20, 0.30, 0.28, 8, hullCol)
	// Left & right side ammo stowage boxes along hull flanks
	for _, side := range []float64{-1.0, 1.0} {
		sz := side * (hullW*0.5 - 0.12)
		hb.AddBox(-0.18, hullTop+0.20, sz, 1.65, 0.42, 0.42, stowageCol)
		hb.AddBox(-0.18, hullTop+0.42, sz, 1.50, 0.06, 0.36, steelDark)
		hb.AddBox(0.32, hullTop+0.22, sz+side*0.21, 0.24, 0.14, 0.04, hazardCol)
	}
	// Heavy twin rear recoil spades anchored to back of hull (-X)
	spadeCrossX := -hullLen*0.50 - 0.16
	hb.AddBox(spadeCrossX, hullBot+0.36, 0, 0.26, 0.26, hullW*0.88, steelDark)
	spadeAxisX := vec.V3(-0.74, -0.67, 0).Norm()
	spadeAxisY := vec.V3(-0.67, 0.74, 0).Norm()
	spadeAxisZ := vec.V3(0, 0, 1)
	for _, side := range []float64{-1.0, 1.0} {
		sz := side * (hullW * 0.32)
		// Twin hydraulic brace struts angled down-rearward
		hb.AddOrientedBox(vec.V3(-hullLen*0.50-0.28, hullBot+0.30, sz), spadeAxisX, spadeAxisY, spadeAxisZ, 0.78, 0.20, 0.26, steelMid)
		// Wide ground-anchoring steel spade blade
		hb.AddBox(-hullLen*0.50-0.52, hullBot+0.12, sz, 0.22, 0.56, 0.76, trackCol)
		hb.AddBox(-hullLen*0.50-0.60, hullBot-0.06, sz, 0.16, 0.22, 0.80, treadCol)
	}
	hb.Scale(scale)
	m.HullIntact = hb.Upload()

	// Matching scorched siege wreck hull with rear spades and blackened turret pit
	UnloadMeshSafe(&m.HullWreck)
	var wb MeshBuilder
	wb.AddBox(0, (hullBot+hullTop)*0.5, 0, hullLen, hullTop-hullBot, hullW, hullCol)
	wb.AddBox(hullLen*0.26, hullTop+deckH*0.85, 0, hullLen*0.36, deckH*1.70, hullW*0.86, deckCol)
	wb.AddBox(-0.78, hullTop+0.16, 0, turR*1.45, 0.24, turR*1.45, charredCol)
	for _, side := range []float64{-1.0, 1.0} {
		sz := side * (hullW * 0.32)
		wb.AddBox(-hullLen*0.50-0.44, hullBot+0.12, sz, 0.22, 0.52, 0.74, charredCol)
	}
	wb.Scale(scale)
	m.HullWreck = wb.Upload()

	// Rear heavy armored siege turret / casemate with bustle overhang and recoil cradle
	UnloadMeshSafe(&m.Turret)
	m.TurretOffX = -0.78 * scale
	m.TurretOffY = (hullTop + deckH*0.35) * scale
	turH := hullH * 0.90
	turLen := turR * 2.05
	turW := turR * 1.82
	var tub MeshBuilder
	// Lower armored turret ring & main box body
	tub.AddBox(-0.08, turH*0.36, 0, turLen*0.96, turH*0.72, turW, turretCol)
	// Tapered upper siege casemate roof
	tub.AddTaperedBox(-0.10, turH*0.70, turH*1.04, 0, turLen*0.92, turW*0.96, turLen*0.74, turW*0.76, turretCol)
	// Rear ammunition bustle overhang
	tub.AddBox(-turLen*0.54, turH*0.58, 0, 0.48, turH*0.64, turW*0.88, mantletCol)
	// Side armored bustle stowage baskets
	for _, side := range []float64{-1.0, 1.0} {
		tub.AddBox(-0.22, turH*0.54, side*(turW*0.52), turLen*0.56, turH*0.38, 0.22, steelDark)
	}
	// Commander cupola & panoramic optic on roof
	tub.AddCylinder(-0.18, turH*1.00, turH*1.26, -turW*0.24, 0.32, 0.28, 8, mantletCol)
	tub.AddBox(0.28, turH*1.08, turW*0.22, 0.30, 0.22, 0.24, steelDark)
	// Heavy forward armored elevation mantlet & recoil cradle cheeks
	tub.AddBox(turLen*0.44, turH*0.54, 0, 0.52, turH*0.68, turW*0.56, mantletCol)
	tub.AddBox(turLen*0.56, turH*0.54, -0.34, 0.44, turH*0.56, 0.18, charredCol)
	tub.AddBox(turLen*0.56, turH*0.54, +0.34, 0.44, turH*0.56, 0.18, charredCol)
	tub.Scale(scale)
	m.Turret = tub.Upload()

	// Extra-long elevated 38 deg siege cannon barrel with recoil sleeve, fume extractor, and slotted muzzle brake
	UnloadMeshSafe(&m.Gun)
	m.GunPitch = 38.0 * math.Pi / 180.0
	m.GunOffX = 0.55 * scale
	m.GunOffY = turH * 0.58 * scale
	var gb MeshBuilder
	halfL := barrelLen * 0.5 // 2.45; local X = -halfL sits at gunPivot, +halfL sits at BarrelTip
	// Heavy breech & recuperator recoil sleigh sleeve
	gb.AddBox(-halfL+0.55, 0, 0, 1.40, barrelW*1.62, barrelW*1.62, charredCol)
	gb.AddCylinderX(-halfL+0.10, -halfL+1.45, barrelW*0.58, 0, barrelW*0.36, barrelW*0.32, 8, steelDark)
	// Extra-long tapered heavy siege barrel tube
	gb.AddCylinderX(-halfL+0.05, halfL-0.28, 0, 0, barrelW*0.54, barrelW*0.44, 8, barrelCol)
	// Prominent mid-barrel fume extractor (bore evacuator)
	gb.AddCylinderX(-0.38, 0.44, 0, 0, barrelW*0.74, barrelW*0.74, 8, steelMid)
	gb.AddCylinderX(-0.46, -0.36, 0, 0, barrelW*0.54, barrelW*0.72, 8, steelDark)
	gb.AddCylinderX(0.42, 0.52, 0, 0, barrelW*0.72, barrelW*0.52, 8, steelDark)
	// Prominent slotted dual-baffle siege muzzle brake (tip cleanly at +halfL = +2.45)
	gb.AddBox(halfL-0.28, 0, 0, 0.16, barrelW*1.75, barrelW*1.85, charredCol)
	gb.AddBox(halfL-0.08, 0, 0, 0.16, barrelW*1.75, barrelW*1.85, charredCol)
	gb.AddBox(halfL-0.18, barrelW*0.78, 0, 0.38, barrelW*0.24, barrelW*1.55, steelDark)
	gb.AddBox(halfL-0.18, -barrelW*0.78, 0, 0.38, barrelW*0.24, barrelW*1.55, steelDark)
	gb.Scale(scale)
	m.Gun = gb.Upload()

	return m
}
