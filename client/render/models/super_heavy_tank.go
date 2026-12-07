package models

func init() {
	Register(Spec{
		Key:           "super_heavy_tank",
		Title:         "Super-Heavy Tank",
		Category:      CategoryVehicle,
		DefaultRadius: 5.5,
		Icon: Icon2DSpec{
			HullW:   0.62,
			HullH:   0.74,
			TrackW:  0.18,
			TurretR: 0.24,
			GunLen:  0.40,
			TwinGun: true,
		},
		Build: func() ModelMeshes {
			return BuildStandardTankMeshes(TankSpecParams{
				HullLen:      9.4,
				HullW:        6.8,
				HullH:        2.25,
				TrackW:       1.45,
				TurretR:      2.45,
				BarrelLen:    6.2,
				BarrelW:      0.55,
				RecoilStroke: 1.85,
				TwinBarrels:  true,
				TwinSpreadZ:  0.72,
			})
		},
	})
}
