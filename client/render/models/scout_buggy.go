package models

func init() {
	Register(Spec{
		Key:           "scout_buggy",
		Title:         "Scout Buggy",
		Category:      CategoryVehicle,
		DefaultRadius: 1.2,
		Icon: Icon2DSpec{
			HullW:   0.38,
			HullH:   0.52,
			TrackW:  0.11,
			Wheeled: true,
			TurretR: 0.13,
			GunLen:  0.30,
		},
		Build: func() ModelMeshes {
			return BuildStandardTankMeshes(TankSpecParams{
				HullLen:      2.35,
				HullW:        1.35,
				HullH:        0.72,
				TrackW:       0.34,
				TurretR:      0.48,
				BarrelLen:    1.35,
				BarrelW:      0.13,
				RecoilStroke: 0.35,
				Wheeled:      true,
			})
		},
	})
}
