package models

import (
	rl "github.com/gen2brain/raylib-go/raylib"
)

func init() {
	Register(Spec{
		Key:           "rocket_robot",
		Title:         "Rocket Bot",
		Category:      CategoryVehicle,
		DefaultRadius: 0.95,
		Icon: Icon2DSpec{
			HullW:   0.62,
			HullH:   0.38,
			TurretR: 0.18,
			GunLen:  0.40,
			Bipedal: true,
		},
		Build: buildRocketRobotMeshes,
	})
}

func buildRocketRobotMeshes() ModelMeshes {
	primary := TeamPrimaryColor(255)
	primaryDark := TeamPrimaryColor(195)
	accent := TeamAccentColor(255)
	steelDark := rl.NewColor(38, 42, 50, 0)
	steelMid := rl.NewColor(118, 126, 136, 0)
	oliveTube := rl.NewColor(74, 86, 66, 0)
	hazardCol := rl.NewColor(242, 192, 46, 0)
	visorCol := rl.NewColor(255, 118, 64, 0)

	const hipY = 0.94

	legL := buildBipedalLeg(hipY, 0.34, 0.38, 0.62, 0.38, primaryDark, accent, steelDark, steelMid)
	legR := buildBipedalLeg(hipY, 0.34, 0.38, 0.62, 0.38, primaryDark, accent, steelDark, steelMid)

	// Heavy armored pelvis block
	var hmb MeshBuilder
	hmb.AddBox(0.0, hipY, 0.0, 0.56, 0.30, 0.86, steelDark)
	hmb.AddBox(0.06, hipY+0.02, 0.0, 0.48, 0.20, 0.66, primaryDark)
	hull := hmb.Upload()

	// Bulkier broad-shouldered "Tough" torso + twin rocket ammo pack + armored visor dome
	var tmb MeshBuilder
	tmb.AddBox(0.05, 0.38, 0.0, 0.68, 0.64, 0.92, primary)
	tmb.AddBox(0.36, 0.40, 0.0, 0.16, 0.42, 0.66, accent)
	// Broad armored shoulder shields
	tmb.AddBox(0.02, 0.54, -0.58, 0.48, 0.40, 0.30, accent)
	tmb.AddBox(0.02, 0.54, +0.58, 0.48, 0.40, 0.30, accent)
	tmb.AddBox(0.14, 0.28, -0.56, 0.32, 0.26, 0.24, steelDark)
	tmb.AddBox(0.18, 0.34, +0.56, 0.36, 0.28, 0.24, steelDark)
	// Rear twin AT-rocket spare ammo canisters
	tmb.AddBox(-0.42, 0.42, 0.0, 0.32, 0.56, 0.64, steelDark)
	tmb.AddCylinder(-0.48, 0.18, 0.82, -0.18, 0.12, 0.12, 8, oliveTube)
	tmb.AddCylinder(-0.48, 0.18, 0.82, +0.18, 0.12, 0.12, 8, oliveTube)
	tmb.AddCylinder(-0.48, 0.68, 0.78, -0.18, 0.13, 0.13, 8, hazardCol)
	tmb.AddCylinder(-0.48, 0.68, 0.78, +0.18, 0.13, 0.13, 8, hazardCol)
	// Heavy armored head + glowing orange-red targeting visor
	tmb.AddBox(0.06, 0.86, 0.0, 0.48, 0.36, 0.50, primary)
	tmb.AddBox(0.04, 1.05, 0.0, 0.38, 0.08, 0.38, steelMid)
	tmb.AddBox(0.28, 0.86, 0.0, 0.10, 0.14, 0.38, visorCol)
	turret := tmb.Upload()

	// Over-shoulder recoilless AT rocket launcher tube (+Z right shoulder, high and chunky)
	var gmb MeshBuilder
	gmb.AddBox(0.12, 0.0, 0.54, 1.48, 0.26, 0.26, oliveTube)
	// Front muzzle flare + yellow warhead/hazard stripe
	gmb.AddBox(0.76, 0.0, 0.54, 0.20, 0.30, 0.30, hazardCol)
	gmb.AddBox(0.90, 0.0, 0.54, 0.14, 0.28, 0.28, steelDark)
	// Rear exhaust venturi bell
	gmb.AddBox(-0.68, 0.0, 0.54, 0.18, 0.32, 0.32, steelDark)
	// Side optic sight box
	gmb.AddBox(0.32, 0.18, 0.40, 0.22, 0.14, 0.12, steelMid)
	gun := gmb.Upload()

	return ModelMeshes{
		HullIntact:   hull,
		LegLeft:      legL,
		LegRight:     legR,
		Turret:       turret,
		Gun:          gun,
		HullLen:      1.15,
		HullW:        1.36,
		TurretOffX:   0.0,
		TurretOffY:   hipY + 0.12,
		GunOffX:      0.26,
		GunOffY:      0.66,
		BarrelLen:    1.48,
		RecoilStroke: 0.22,
		NoTracks:     true,
		Bipedal:      true,
		HipOffY:      hipY,
		HipOffZ:      0.34,
		StrideRad:    0.46,
		BobAmp:       0.08,
	}
}
