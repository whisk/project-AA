package models

import (
	rl "github.com/gen2brain/raylib-go/raylib"
)

func init() {
	Register(Spec{
		Key:           "grunt_robot",
		Title:         "Grunt",
		Category:      CategoryVehicle,
		DefaultRadius: 0.75,
		Icon: Icon2DSpec{
			HullW:   0.52,
			HullH:   0.32,
			TurretR: 0.16,
			GunLen:  0.34,
			Bipedal: true,
		},
		Build: buildGruntRobotMeshes,
	})
}

func buildBipedalLeg(hipY, thighW, shinW, footL, footW float64, primary, accent, dark, metal rl.Color) rl.Mesh {
	var mb MeshBuilder
	// Hip joint cylinder & upper thigh extending downward from (0, 0, 0)
	mb.AddBox(0.0, -hipY*0.24, 0.0, thighW*1.05, hipY*0.44, thighW, dark)
	// Armored knee guard + lower shin greave
	mb.AddBox(0.06, -hipY*0.48, 0.0, shinW*1.12, hipY*0.18, shinW*1.05, accent)
	mb.AddBox(0.0, -hipY*0.72, 0.0, shinW, hipY*0.42, shinW, primary)
	// Solid foot pad resting cleanly at y = -hipY
	mb.AddBox(footL*0.16, -hipY+0.11, 0.0, footL, 0.22, footW, metal)
	return mb.Upload()
}

func buildGruntRobotMeshes() ModelMeshes {
	primary := TeamPrimaryColor(255)
	primaryDark := TeamPrimaryColor(200)
	accent := TeamAccentColor(255)
	steelDark := rl.NewColor(42, 46, 54, 0)
	steelMid := rl.NewColor(112, 120, 130, 0)
	gunMetal := rl.NewColor(64, 70, 78, 0)
	visorCol := rl.NewColor(255, 224, 96, 0)

	const hipY = 0.86

	legL := buildBipedalLeg(hipY, 0.26, 0.28, 0.50, 0.30, primaryDark, accent, steelDark, steelMid)
	legR := buildBipedalLeg(hipY, 0.26, 0.28, 0.50, 0.30, primaryDark, accent, steelDark, steelMid)

	// Pelvis / waist core centered at hip height
	var hmb MeshBuilder
	hmb.AddBox(0.0, hipY, 0.0, 0.44, 0.26, 0.64, steelDark)
	hmb.AddBox(0.04, hipY+0.02, 0.0, 0.38, 0.16, 0.48, primaryDark)
	hull := hmb.Upload()

	// Upper torso + broad team shoulder pauldrons + backpack + visor head (rotates to TurretAngle)
	var tmb MeshBuilder
	// Armored chest block
	tmb.AddBox(0.04, 0.34, 0.0, 0.56, 0.56, 0.72, primary)
	tmb.AddBox(0.28, 0.38, 0.0, 0.14, 0.36, 0.52, accent)
	// Left & right chunky shoulder pauldrons + upper arms
	tmb.AddBox(0.02, 0.48, -0.46, 0.36, 0.32, 0.24, accent)
	tmb.AddBox(0.02, 0.48, +0.46, 0.36, 0.32, 0.24, accent)
	tmb.AddBox(0.10, 0.26, -0.44, 0.26, 0.24, 0.20, steelDark)
	tmb.AddBox(0.18, 0.26, +0.44, 0.34, 0.22, 0.20, steelDark)
	// Rear compact power backpack
	tmb.AddBox(-0.32, 0.36, 0.0, 0.24, 0.46, 0.48, steelDark)
	tmb.AddBox(-0.42, 0.44, 0.0, 0.10, 0.20, 0.34, steelMid)
	// Chunky Z-style robot helmet & glowing visor strip
	tmb.AddBox(0.04, 0.78, 0.0, 0.42, 0.34, 0.44, primary)
	tmb.AddBox(0.04, 0.96, 0.0, 0.34, 0.08, 0.34, accent)
	tmb.AddBox(0.24, 0.79, 0.0, 0.08, 0.12, 0.34, visorCol)
	turret := tmb.Upload()

	// Assault rifle mounted on right hand/forearm (+Z side), tip at x ~= 1.15
	var gmb MeshBuilder
	gmb.AddBox(0.24, 0.0, 0.44, 0.62, 0.16, 0.14, gunMetal)
	gmb.AddBox(0.68, 0.02, 0.44, 0.46, 0.09, 0.09, steelMid)
	gmb.AddBox(0.22, -0.14, 0.44, 0.14, 0.18, 0.10, steelDark)
	gun := gmb.Upload()

	return ModelMeshes{
		HullIntact:   hull,
		LegLeft:      legL,
		LegRight:     legR,
		Turret:       turret,
		Gun:          gun,
		HullLen:      0.95,
		HullW:        1.10,
		TurretOffX:   0.0,
		TurretOffY:   hipY + 0.10,
		GunOffX:      0.24,
		GunOffY:      0.34,
		BarrelLen:    0.92,
		RecoilStroke: 0.16,
		NoTracks:     true,
		Bipedal:      true,
		HipOffY:      hipY,
		HipOffZ:      0.24,
		StrideRad:    0.58,
		BobAmp:       0.10,
	}
}
