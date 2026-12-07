package models

import (
	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/vec"
)

func init() {
	Register(Spec{
		Key:           "factory",
		Title:         "Vehicle Factory",
		Category:      CategoryStructure,
		DefaultRadius: 4.5,
		Icon: Icon2DSpec{
			HullW: 0.66,
			HullH: 0.58,
		},
		Build: buildFactoryMeshes,
	})
}

func buildFactoryMeshes() ModelMeshes {
	var mb MeshBuilder
	padCol := rl.NewColor(82, 86, 92, 0)
	steelDark := rl.NewColor(42, 46, 52, 0)
	steelMid := rl.NewColor(124, 132, 142, 0)
	bayDark := rl.NewColor(18, 22, 28, 0)
	skylight := rl.NewColor(214, 232, 246, 0)
	hazardCol := rl.NewColor(240, 194, 42, 0)
	bodyCol := TeamPrimaryColor(255)
	roofCol := TeamAccentColor(255)

	mb.AddBox(0, 0.25, 0, 10.4, 1.3, 8.8, padCol)
	for _, sz := range []float64{-2.1, -0.7, 0.7, 2.1} {
		mb.AddBox(4.35, 0.96, sz, 1.2, 0.14, 0.55, hazardCol)
	}

	mb.AddBox(-1.45, 2.35, 0, 6.2, 3.0, 7.4, bodyCol)

	for _, sz := range []float64{-2.25, 0.0, 2.25} {
		mb.AddBox(-1.45, 4.15, sz-0.25, 5.8, 0.70, 1.55, roofCol)
		mb.AddBox(-1.45, 4.60, sz-0.65, 5.6, 0.55, 0.80, roofCol)
		mb.AddBox(-1.45, 4.25, sz+0.55, 5.2, 0.45, 0.34, skylight)
	}

	// Recessed dark vehicle exit tunnel on east (+X) facade
	mb.AddBox(1.85, 2.05, 0, 0.85, 2.35, 4.2, bayDark)
	mb.AddBox(2.05, 2.15, -2.45, 1.1, 2.6, 0.85, steelDark)
	mb.AddBox(2.05, 2.15, +2.45, 1.1, 2.6, 0.85, steelDark)
	mb.AddBox(2.15, 3.55, 0, 1.25, 0.52, 5.8, hazardCol)

	// Overhead gantry crane over rollout pad
	mb.AddBox(3.65, 2.25, -3.55, 0.65, 2.9, 0.65, steelDark)
	mb.AddBox(3.65, 2.25, +3.55, 0.65, 2.9, 0.65, steelDark)
	mb.AddBox(3.65, 3.92, 0, 0.72, 0.55, 7.9, hazardCol)
	mb.AddBox(3.65, 3.45, -0.4, 1.05, 0.65, 1.15, steelMid)

	// Twin tall industrial smokestacks
	for _, sx := range []float64{-3.7, -2.1} {
		mb.AddCylinder(sx, 2.2, 6.4, -3.7, 0.62, 0.48, 8, steelDark)
		mb.AddCylinder(sx, 5.4, 5.9, -3.7, 0.56, 0.56, 8, hazardCol)
		mb.AddCylinder(sx, 6.3, 6.65, -3.7, 0.54, 0.54, 8, steelMid)
	}

	for _, sx := range []float64{-3.1, -1.1, 0.8} {
		mb.AddBox(sx, 2.15, 3.95, 1.3, 1.6, 0.65, steelDark)
		mb.AddBox(sx, 2.15, 4.30, 0.95, 1.1, 0.14, steelMid)
	}
	hull := mb.Upload()

	// Animated rolling steel bay shutter door (lifts into the hazard lintel when DoorOpen -> 1)
	var dmb MeshBuilder
	dmb.AddBox(2.18, 2.10, 0, 0.18, 2.20, 4.0, steelMid)
	dmb.AddBox(2.24, 1.22, 0, 0.22, 0.26, 4.0, hazardCol)
	door := dmb.Upload()

	return ModelMeshes{
		HullIntact:     hull,
		BayDoor:        door,
		BayDoorLiftY:   2.00,
		BayExitOffset:  vec.V2(3.8, 0),
		HullLen:        10.4,
		HullW:          8.8,
		StaticBuilding: true,
		NoTracks:       true,
	}
}
