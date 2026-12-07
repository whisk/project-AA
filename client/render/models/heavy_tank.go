package models

func init() {
	Register(Spec{
		Key:           "heavy_tank",
		Title:         "Assault Tank",
		Category:      CategoryVehicle,
		DefaultRadius: 2.05,
		Icon: Icon2DSpec{
			HullW:   0.53,
			HullH:   0.64,
			TrackW:  0.16,
			TurretR: 0.20,
			GunLen:  0.37,
			TwinGun: true,
		},
		Build: func() ModelMeshes {
			return BuildStandardTankMeshes(TankSpecParams{
				HullLen:      3.95,
				HullW:        2.75,
				HullH:        1.22,
				TrackW:       0.64,
				TurretR:      1.08,
				BarrelLen:    3.20,
				BarrelW:      0.27,
				RecoilStroke: 1.05,
				TwinBarrels:  true,
				TwinSpreadZ:  0.27,
			})
		},
	})
}
