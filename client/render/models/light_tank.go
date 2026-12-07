package models

func init() {
	Register(Spec{
		Key:           "light_tank",
		Title:         "Light Tank",
		Category:      CategoryVehicle,
		DefaultRadius: 1.5,
		Icon: Icon2DSpec{
			HullW:   0.44,
			HullH:   0.56,
			TrackW:  0.13,
			TurretR: 0.16,
			GunLen:  0.34,
		},
		Build: func() ModelMeshes {
			return BuildStandardTankMeshes(TankSpecParams{
				HullLen:      2.7,
				HullW:        1.9,
				HullH:        0.88,
				TrackW:       0.42,
				TurretR:      0.68,
				BarrelLen:    1.85,
				BarrelW:      0.19,
				RecoilStroke: 0.62,
			})
		},
	})
}
