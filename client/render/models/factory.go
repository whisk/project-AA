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
		DefaultRadius: 6.7,
		Icon: Icon2DSpec{
			HullW: 0.72,
			HullH: 0.62,
		},
		Build: buildFactoryMeshes,
	})
}

// buildFactoryMeshes constructs the redesigned +33% linear Vehicle Factory (13.8x11.8u):
// broad concrete marshaling apron, 4-bay sawtooth skylight assembly hall, side parts annex,
// heavy yellow double-beam gantry crane, triple industrial smokestacks, and animated east shutter.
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

	// Expanded concrete plinth & rollout apron (13.8 x 11.8)
	mb.AddBox(0, 0.32, 0, 13.8, 1.55, 11.8, padCol)
	for _, sz := range []float64{-2.8, -0.95, 0.95, 2.8} {
		mb.AddBox(5.75, 1.14, sz, 1.55, 0.16, 0.72, hazardCol)
	}

	// Main armored assembly hall
	mb.AddBox(-1.95, 2.95, 0, 8.2, 3.8, 9.6, bodyCol)

	// Four sawtooth industrial skylight bays across roof
	for _, sz := range []float64{-3.3, -1.1, 1.1, 3.3} {
		mb.AddBox(-1.95, 5.20, sz-0.25, 7.6, 0.85, 1.55, roofCol)
		mb.AddBox(-1.95, 5.75, sz-0.65, 7.4, 0.62, 0.85, roofCol)
		mb.AddBox(-1.95, 5.32, sz+0.55, 7.0, 0.52, 0.36, skylight)
	}

	// South-side logistics & parts storage annex + radiator louvers
	for _, sx := range []float64{-4.2, -1.7, 0.8} {
		mb.AddBox(sx, 2.55, 5.15, 1.8, 2.2, 0.95, steelDark)
		mb.AddBox(sx, 2.55, 5.65, 1.35, 1.5, 0.18, steelMid)
	}

	// Wide recessed vehicle rollout tunnel on east (+X) facade
	mb.AddBox(2.45, 2.55, 0, 1.10, 3.05, 5.6, bayDark)
	mb.AddBox(2.72, 2.68, -3.25, 1.45, 3.35, 1.10, steelDark)
	mb.AddBox(2.72, 2.68, +3.25, 1.45, 3.35, 1.10, steelDark)
	mb.AddBox(2.85, 4.50, 0, 1.60, 0.66, 7.6, hazardCol)

	// Heavy overhead double-beam gantry crane spanning the rollout apron
	for _, gx := range []float64{4.55, 5.55} {
		mb.AddBox(gx, 2.85, -4.75, 0.72, 3.75, 0.72, steelDark)
		mb.AddBox(gx, 2.85, +4.75, 0.72, 3.75, 0.72, steelDark)
	}
	mb.AddBox(5.05, 4.98, 0, 1.65, 0.68, 10.4, hazardCol)
	mb.AddBox(5.05, 4.38, -0.5, 1.35, 0.85, 1.55, steelMid)

	// Triple tall banded industrial smokestacks on north flank
	for _, sx := range []float64{-4.9, -3.1, -1.3} {
		mb.AddCylinder(sx, 2.6, 8.2, -4.9, 0.76, 0.58, 10, steelDark)
		mb.AddCylinder(sx, 6.9, 7.5, -4.9, 0.68, 0.68, 10, hazardCol)
		mb.AddCylinder(sx, 8.1, 8.55, -4.9, 0.66, 0.66, 10, steelMid)
	}
	hull := mb.Upload()

	// Animated rolling steel bay shutter door
	var dmb MeshBuilder
	dmb.AddBox(2.90, 2.62, 0, 0.24, 2.85, 5.3, steelMid)
	dmb.AddBox(2.98, 1.52, 0, 0.28, 0.34, 5.3, hazardCol)
	door := dmb.Upload()

	// Collapsed factory rubble shell (repairable by Engineers)
	var wmb MeshBuilder
	wmb.AddBox(0, 0.32, 0, 13.5, 1.40, 11.5, padCol)
	wmb.AddBox(-2.1, 1.75, -0.8, 7.2, 1.85, 7.6, steelDark)
	wmb.AddBox(2.4, 1.35, 1.6, 4.2, 1.15, 3.9, colRubbleTone)
	wmb.AddBox(4.6, 1.45, -3.6, 1.15, 1.50, 1.15, hazardCol)
	wreck := wmb.Upload()

	return ModelMeshes{
		HullIntact:     hull,
		HullWreck:      wreck,
		BayDoor:        door,
		BayDoorLiftY:   2.55,
		BayExitOffset:  vec.V2(5.1, 0),
		HullLen:        13.8,
		HullW:          11.8,
		StaticBuilding: true,
		NoTracks:       true,
	}
}
