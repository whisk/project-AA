package models

import rl "github.com/gen2brain/raylib-go/raylib"

func init() {
	Register(Spec{
		Key:           "scrap_debris",
		Title:         "Scorched Scrap Shards",
		Category:      CategoryDebris,
		DefaultRadius: 1.0,
		Icon:          Icon2DSpec{HullW: 0.44, HullH: 0.30},
		Build: func() ModelMeshes {
			var m ModelMeshes
			m.Variants[0] = buildScrapShardMesh(0)
			m.Variants[1] = buildScrapShardMesh(1)
			m.Variants[2] = buildScrapShardMesh(2)
			m.NoTracks = true
			return m
		},
	})
}

func buildScrapShardMesh(variant int) rl.Mesh {
	var mb MeshBuilder
	colA := rl.NewColor(66, 60, 54, 0)
	colB := rl.NewColor(46, 42, 38, 0)
	switch variant {
	case 0:
		mb.AddBox(0, 0.14, 0, 0.85, 0.24, 0.52, colA)
		mb.AddBox(0.18, 0.24, 0.10, 0.36, 0.18, 0.28, colB)
	case 1:
		mb.AddBox(0, 0.12, 0, 0.95, 0.18, 0.34, colB)
		mb.AddBox(-0.15, 0.20, -0.06, 0.44, 0.16, 0.38, colA)
	default:
		mb.AddBox(0, 0.15, 0, 0.64, 0.26, 0.58, colA)
		mb.AddBox(0.05, 0.26, 0, 0.32, 0.14, 0.32, colB)
	}
	return mb.Upload()
}
