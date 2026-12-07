package models

import rl "github.com/gen2brain/raylib-go/raylib"

func init() {
	Register(Spec{
		Key:           "building",
		Title:         "Urban Building Block",
		Category:      CategoryObstacle,
		DefaultRadius: 3.5,
		DefaultHeight: 4.5,
		Icon:          Icon2DSpec{HullW: 0.62, HullH: 0.56},
		Build: func() ModelMeshes {
			var mb MeshBuilder
			wallCol := rl.NewColor(232, 232, 232, 128)
			roofCol := rl.NewColor(210, 210, 210, 235)
			trimCol := rl.NewColor(96, 100, 106, 0)
			mb.AddBox(0, 0.47, 0, 2.0, 0.94, 2.0, wallCol)
			mb.AddBox(0, 0.96, 0, 1.84, 0.08, 1.84, roofCol)
			mb.AddBox(0.28, 1.05, -0.22, 0.54, 0.12, 0.44, trimCol)
			return ModelMeshes{
				HullIntact:     mb.Upload(),
				StaticBuilding: true,
				NoTracks:       true,
			}
		},
	})
}

// BuildingPalette returns wall & roof tint triples for architectural building blocks.
func BuildingPalette(variant uint8) (wall [3]float32, roof [3]float32) {
	switch variant % 3 {
	case 0:
		return [3]float32{146.0 / 255.0, 152.0 / 255.0, 158.0 / 255.0},
			[3]float32{112.0 / 255.0, 118.0 / 255.0, 126.0 / 255.0}
	case 1:
		return [3]float32{164.0 / 255.0, 152.0 / 255.0, 134.0 / 255.0},
			[3]float32{126.0 / 255.0, 116.0 / 255.0, 102.0 / 255.0}
	default:
		return [3]float32{120.0 / 255.0, 130.0 / 255.0, 140.0 / 255.0},
			[3]float32{88.0 / 255.0, 96.0 / 255.0, 108.0 / 255.0}
	}
}
