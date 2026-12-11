package models

import (
	rl "github.com/gen2brain/raylib-go/raylib"
)

func init() {
	Register(Spec{
		Key:           "sniper_robot",
		Title:         "Sniper",
		Category:      CategoryVehicle,
		DefaultRadius: 0.75,
		Icon: Icon2DSpec{
			HullW:   0.46,
			HullH:   0.30,
			TurretR: 0.15,
			GunLen:  0.48,
			Bipedal: true,
		},
		Build: buildSniperRobotMeshes,
	})
}

func buildSniperRobotMeshes() ModelMeshes {
	primary := TeamPrimaryColor(255)
	primaryDark := TeamPrimaryColor(190)
	accent := TeamAccentColor(255)
	steelDark := rl.NewColor(36, 40, 48, 0)
	steelMid := rl.NewColor(116, 126, 138, 0)
	gunMetal := rl.NewColor(54, 60, 68, 0)
	cloakCol := rl.NewColor(58, 72, 62, 0) // muted recon mantle/hood trim
	opticCol := rl.NewColor(84, 242, 255, 0)

	const hipY = 0.90

	legL := buildBipedalLeg(hipY, 0.22, 0.24, 0.48, 0.26, primaryDark, steelMid, steelDark, steelMid)
	legR := buildBipedalLeg(hipY, 0.22, 0.24, 0.48, 0.26, primaryDark, steelMid, steelDark, steelMid)

	// Slim agile pelvis
	var hmb MeshBuilder
	hmb.AddBox(0.0, hipY, 0.0, 0.40, 0.22, 0.56, steelDark)
	hmb.AddBox(0.03, hipY+0.02, 0.0, 0.34, 0.14, 0.42, primaryDark)
	hull := hmb.Upload()

	// Sleek recon chest + dark camo mantle/collar + hooded optic head + tall rangefinder antenna
	var tmb MeshBuilder
	tmb.AddBox(0.04, 0.32, 0.0, 0.48, 0.50, 0.62, primary)
	tmb.AddBox(0.02, 0.52, 0.0, 0.56, 0.16, 0.78, cloakCol)
	// Recon pauldrons & forward-reaching support arms
	tmb.AddBox(0.02, 0.46, -0.40, 0.30, 0.24, 0.18, accent)
	tmb.AddBox(0.02, 0.46, +0.40, 0.30, 0.24, 0.18, accent)
	tmb.AddBox(0.22, 0.28, -0.32, 0.36, 0.18, 0.16, steelDark)
	tmb.AddBox(0.18, 0.28, +0.36, 0.32, 0.18, 0.16, steelDark)
	// Slim sensor backpack + thin vertical comms mast
	tmb.AddBox(-0.28, 0.34, 0.0, 0.22, 0.42, 0.40, steelDark)
	tmb.AddCylinder(-0.30, 0.54, 1.32, -0.14, 0.03, 0.02, 6, steelMid)
	tmb.AddBox(-0.30, 1.32, -0.14, 0.08, 0.08, 0.08, opticCol)
	// Hooded sniper helmet with glowing cyan monocular optic lens
	tmb.AddBox(0.04, 0.76, 0.0, 0.38, 0.32, 0.38, cloakCol)
	tmb.AddBox(0.02, 0.88, 0.0, 0.42, 0.12, 0.42, accent)
	tmb.AddBox(0.23, 0.76, 0.06, 0.10, 0.12, 0.16, opticCol)
	turret := tmb.Upload()

	// Extra-long precision rail/sniper rifle with scope & muzzle brake
	var gmb MeshBuilder
	gmb.AddBox(0.22, 0.0, 0.36, 0.72, 0.16, 0.12, gunMetal)
	gmb.AddBox(0.96, 0.02, 0.36, 0.82, 0.07, 0.07, steelMid)
	gmb.AddBox(1.38, 0.02, 0.36, 0.16, 0.11, 0.11, steelDark) // muzzle brake
	gmb.AddBox(0.32, 0.14, 0.36, 0.34, 0.09, 0.09, steelDark) // optic scope
	gmb.AddBox(0.50, 0.14, 0.36, 0.06, 0.08, 0.08, opticCol)  // scope glint
	gun := gmb.Upload()

	return ModelMeshes{
		HullIntact:   hull,
		LegLeft:      legL,
		LegRight:     legR,
		Turret:       turret,
		Gun:          gun,
		HullLen:      0.92,
		HullW:        1.02,
		TurretOffX:   0.0,
		TurretOffY:   hipY + 0.10,
		GunOffX:      0.20,
		GunOffY:      0.34,
		BarrelLen:    1.46,
		RecoilStroke: 0.24,
		NoTracks:     true,
		Bipedal:      true,
		HipOffY:      hipY,
		HipOffZ:      0.22,
		StrideRad:    0.56,
		BobAmp:       0.09,
	}
}
