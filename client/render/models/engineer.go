package models

import rl "github.com/gen2brain/raylib-go/raylib"

func init() {
	Register(Spec{
		Key:           "engineer",
		Title:         "Engineer Vehicle",
		Category:      CategoryVehicle,
		DefaultRadius: 1.5,
		Icon: Icon2DSpec{
			HullW:   0.46,
			HullH:   0.56,
			TrackW:  0.13,
			TurretR: 0.14,
			GunLen:  0.0,
		},
		Build: buildEngineerMeshes,
	})
}

func buildEngineerMeshes() ModelMeshes {
	m := BuildStandardTankMeshes(TankSpecParams{
		HullLen:      2.85,
		HullW:        1.95,
		HullH:        0.95,
		TrackW:       0.44,
		TurretR:      0.56,
		BarrelLen:    0,
		BarrelW:      0,
		RecoilStroke: 0,
	})
	// Add hazard-yellow front dozer blade & utility crane boom on the cupola
	hazardCol := rl.NewColor(238, 192, 42, 0)
	steelDark := rl.NewColor(44, 48, 54, 0)

	UnloadMeshSafe(&m.Turret)
	var tub MeshBuilder
	tub.AddBox(-0.15, 0.28, 0, 0.95, 0.52, 0.92, TeamAccentColor(245))
	tub.AddBox(0.55, 0.38, 0, 1.15, 0.22, 0.28, hazardCol)
	tub.AddBox(1.12, 0.28, 0, 0.24, 0.42, 1.45, steelDark)
	m.Turret = tub.Upload()
	return m
}
