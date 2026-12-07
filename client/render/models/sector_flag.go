package models

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/vec"
)

func init() {
	Register(Spec{
		Key:           "sector_flag",
		Title:         "Sector Capture Flag",
		Category:      CategoryFlag,
		DefaultRadius: 2.2,
		Icon:          Icon2DSpec{HullW: 0.14, HullH: 0.68, TurretR: 0.16},
		Build:         buildSectorFlagMeshes,
	})
}

func buildSectorFlagMeshes() ModelMeshes {
	var pmb MeshBuilder
	padCol := rl.NewColor(84, 88, 96, 0)
	steelDark := rl.NewColor(46, 50, 56, 0)
	poleCol := rl.NewColor(218, 224, 232, 0)
	finialCol := rl.NewColor(246, 204, 62, 0)
	collarCol := TeamAccentColor(255)

	pmb.AddCylinder(0, -0.25, 0.30, 0, 1.05, 0.88, 8, padCol)
	pmb.AddCylinder(0, 0.28, 0.54, 0, 0.72, 0.60, 8, steelDark)
	pmb.AddCylinder(0, 0.52, 0.78, 0, 0.56, 0.48, 8, collarCol)
	pmb.AddCylinder(0, 0.70, 10.8, 0, 0.22, 0.16, 8, poleCol)
	pmb.AddCylinder(0, 10.7, 11.30, 0, 0.34, 0.28, 8, finialCol)

	var bmb MeshBuilder
	bodyCol := TeamPrimaryColor(255)
	accentCol := TeamAccentColor(255)
	trimCol := rl.NewColor(242, 246, 250, 0)
	const (
		segs      = 5
		segLen    = 0.62
		thickness = 0.11
		trimThick = 0.14
	)
	for i := 0; i < segs; i++ {
		t := float64(i) / float64(segs-1)
		cx := 0.16 + (float64(i)+0.5)*segLen
		h := vec.Lerp(2.15, 1.85, t)
		waveZ := 0.18 * math.Sin(t*math.Pi*2.0+0.35)
		waveY := 0.06 * math.Cos(t*math.Pi*2.0)
		col := accentCol
		if i%2 == 1 {
			col = bodyCol
		}
		bmb.AddBox(cx, waveY, waveZ, segLen+0.03, h, thickness, col)
		bmb.AddBox(cx, waveY+h*0.5-0.09, waveZ, segLen+0.03, 0.18, trimThick, trimCol)
	}

	return ModelMeshes{
		HullIntact:     pmb.Upload(),
		Banner:         bmb.Upload(),
		HullLen:        2.2,
		HullW:          2.2,
		StaticBuilding: true,
		NoTracks:       true,
	}
}
