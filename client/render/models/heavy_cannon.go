package models

func init() {
	Register(Spec{
		Key:           "heavy_cannon",
		Title:         "Heavy Cannon Turret",
		Category:      CategoryDefence,
		DefaultRadius: 3.0,
		Icon: Icon2DSpec{
			HullW:   0.60,
			HullH:   0.60,
			TrackW:  0,
			TurretR: 0.26,
			GunLen:  0.42,
		},
		Build: func() ModelMeshes {
			return buildDefenceTurretMeshes(5.4, 1.65, 3.85, 0.38, 1.35)
		},
	})
}
