package models

import (
	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/vec"
)

func init() {
	Register(Spec{
		Key:           "hq",
		Title:         "Command HQ",
		Category:      CategoryStructure,
		DefaultRadius: 6.0,
		Icon: Icon2DSpec{
			HullW:   0.68,
			HullH:   0.68,
			TurretR: 0.22,
		},
		Build: buildHQMeshes,
	})
}

func buildHQMeshes() ModelMeshes {
	var mb MeshBuilder
	padCol := rl.NewColor(74, 78, 86, 0)
	steelDark := rl.NewColor(44, 48, 54, 0)
	steelMid := rl.NewColor(116, 124, 134, 0)
	visorCol := rl.NewColor(22, 28, 36, 0)
	hazardCol := rl.NewColor(238, 192, 42, 0)
	bodyCol := TeamPrimaryColor(255)
	roofCol := TeamAccentColor(255)

	mb.AddBox(0, 0.35, 0, 11.6, 1.5, 11.6, padCol)
	for _, sx := range []float64{-4.9, 4.9} {
		for _, sz := range []float64{-4.9, 4.9} {
			mb.AddBox(sx, 1.25, sz, 1.5, 0.9, 1.5, steelDark)
			mb.AddBox(sx, 1.78, sz, 1.1, 0.22, 1.1, hazardCol)
		}
	}

	mb.AddBox(0, 2.35, 0.2, 8.2, 2.6, 7.6, bodyCol)
	mb.AddBox(0, 2.75, 4.02, 5.8, 0.65, 0.30, visorCol)
	mb.AddBox(4.12, 2.75, 0.5, 0.28, 0.60, 4.2, visorCol)
	mb.AddBox(-4.12, 2.75, 0.5, 0.28, 0.60, 4.2, visorCol)
	// East (+X) lower vehicle deployment bay alcove + lintel
	mb.AddBox(4.12, 1.65, 0.2, 0.36, 1.55, 3.6, visorCol)
	mb.AddBox(4.20, 2.52, 0.2, 0.44, 0.28, 4.0, hazardCol)

	mb.AddBox(0, 4.10, -0.1, 5.8, 1.0, 5.2, roofCol)
	mb.AddBox(0, 4.68, 1.65, 4.2, 0.26, 0.85, hazardCol)

	for _, sx := range []float64{-3.3, 3.3} {
		mb.AddBox(sx, 2.45, -3.9, 2.2, 2.4, 1.9, steelDark)
		mb.AddBox(sx, 3.72, -3.9, 1.7, 0.24, 1.4, steelMid)
		mb.AddBox(sx, 3.92, -3.9, 1.2, 0.18, 0.9, visorCol)
	}

	mb.AddCylinder(0, 4.4, 5.6, -0.5, 0.95, 0.72, 8, steelDark)
	mb.AddCylinder(0, 5.5, 5.85, -0.5, 0.82, 0.82, 8, hazardCol)
	mb.AddCylinder(0, 5.8, 6.25, -0.5, 0.42, 0.36, 8, steelMid)
	hull := mb.Upload()

	// Spinning radar dish centered at local (0,0,0)
	var rmb MeshBuilder
	dishFace := rl.NewColor(232, 238, 244, 0)
	beaconCol := rl.NewColor(255, 168, 42, 0)
	rmb.AddBox(0, 0.25, 0, 0.9, 0.7, 0.9, steelDark)
	rmb.AddBox(-0.45, 0.95, 0, 0.45, 1.9, 3.4, roofCol)
	rmb.AddBox(-0.18, 0.95, 0, 0.22, 1.5, 2.9, dishFace)
	rmb.AddBox(0.18, 0.95, -1.72, 0.75, 1.7, 0.36, roofCol)
	rmb.AddBox(0.18, 0.95, +1.72, 0.75, 1.7, 0.36, roofCol)
	rmb.AddBox(0.65, 0.95, 0, 1.5, 0.28, 0.28, steelDark)
	rmb.AddBox(1.45, 0.95, 0, 0.46, 0.46, 0.46, beaconCol)
	radar := rmb.Upload()

	// Animated armored bay door shutter on East (+X) bay (lifts upward when DoorOpen > 0)
	var dmb MeshBuilder
	dmb.AddBox(4.24, 1.65, 0.2, 0.18, 1.45, 3.3, steelMid)
	dmb.AddBox(4.30, 1.15, 0.2, 0.20, 0.24, 3.3, hazardCol)
	door := dmb.Upload()

	// Wreck / breakup fallback slabs when HQ is destroyed (separate GPU meshes per breakup slot)
	var wmb MeshBuilder
	wmb.AddBox(0, 0.45, 0, 11.2, 1.4, 11.2, padCol)
	wmb.AddBox(-0.6, 1.55, 0.3, 6.8, 1.4, 6.4, steelDark)
	wreck := wmb.Upload()

	var fmb MeshBuilder
	fmb.AddBox(0, 0.55, 0, 5.4, 1.35, 9.6, padCol)
	fmb.AddBox(0.3, 1.45, 0.2, 3.6, 1.25, 5.8, steelDark)
	wreckFront := fmb.Upload()

	var rmb2 MeshBuilder
	rmb2.AddBox(0, 0.50, 0, 5.2, 1.30, 9.4, padCol)
	rmb2.AddBox(-0.4, 1.40, -0.3, 3.4, 1.15, 5.4, steelDark)
	wreckRear := rmb2.Upload()

	return ModelMeshes{
		HullIntact:     hull,
		HullWreck:      wreck,
		HullFront:      wreckFront,
		HullRear:       wreckRear,
		Radar:          radar,
		RadarOffset:    vec.V3(0, 6.1, -0.5),
		BayDoor:        door,
		BayDoorLiftY:   1.35,
		BayExitOffset:  vec.V2(4.5, 0.2),
		HullLen:        11.6,
		HullW:          11.6,
		StaticBuilding: true,
		NoTracks:       true,
	}
}
