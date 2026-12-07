package models

func init() {
	Register(Spec{
		Key:           "medium_tank",
		Title:         "Battle Tank",
		Category:      CategoryVehicle,
		DefaultRadius: 1.75,
		Icon: Icon2DSpec{
			HullW:   0.47,
			HullH:   0.60,
			TrackW:  0.14,
			TurretR: 0.18,
			GunLen:  0.38,
		},
		Build: func() ModelMeshes {
			return BuildStandardTankMeshes(TankSpecParams{
				HullLen:      3.35,
				HullW:        2.25,
				HullH:        1.02,
				TrackW:       0.50,
				TurretR:      0.86,
				BarrelLen:    2.95,
				BarrelW:      0.25,
				RecoilStroke: 0.90,
			})
		},
	})
}
