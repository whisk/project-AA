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
		DefaultRadius: 8.6,
		Icon: Icon2DSpec{
			HullW:   0.72,
			HullH:   0.72,
			TurretR: 0.24,
		},
		Build: buildHQMeshes,
	})
}

// buildHQMeshes constructs the redesigned +33% linear Command HQ fortress (17.0x17.0u):
// heavy bastion plinth, twin armored command wings, panoramic tactical bridge, rear reactor bunkers,
// elevated spinning radar dish, and wide east rollout bay with animated shutter.
func buildHQMeshes() ModelMeshes {
	var mb MeshBuilder
	padCol := rl.NewColor(74, 78, 86, 0)
	steelDark := rl.NewColor(44, 48, 54, 0)
	steelMid := rl.NewColor(118, 126, 136, 0)
	visorCol := rl.NewColor(20, 26, 36, 0)
	glowCyan := rl.NewColor(84, 224, 255, 0)
	hazardCol := rl.NewColor(238, 192, 42, 0)
	bodyCol := TeamPrimaryColor(255)
	roofCol := TeamAccentColor(255)

	// Monumental reinforced concrete fortress plinth (17.0 x 17.0)
	mb.AddBox(0, 0.40, 0, 17.0, 1.7, 17.0, padCol)
	// Four fortified corner bastions with hazard beacons
	for _, sx := range []float64{-6.6, 6.6} {
		for _, sz := range []float64{-6.6, 6.6} {
			mb.AddBox(sx, 1.55, sz, 2.2, 1.25, 2.2, steelDark)
			mb.AddBox(sx, 2.30, sz, 1.55, 0.28, 1.55, hazardCol)
		}
	}
	// Rollout pad guide chevrons on east apron
	for _, sz := range []float64{-2.2, 0.2, 2.6} {
		mb.AddBox(7.25, 1.28, sz, 1.65, 0.14, 0.62, hazardCol)
	}

	// Main central command fortress core
	mb.AddBox(-0.4, 2.95, 0.2, 10.6, 3.4, 9.8, bodyCol)
	// Twin armored flanking wings (North & South)
	mb.AddBox(-1.2, 2.35, -5.8, 8.6, 2.2, 2.8, steelDark)
	mb.AddBox(-1.2, 3.55, -5.8, 7.6, 0.45, 2.1, roofCol)
	mb.AddBox(-1.2, 2.35, +6.2, 8.6, 2.2, 2.8, steelDark)
	mb.AddBox(-1.2, 3.55, +6.2, 7.6, 0.45, 2.1, roofCol)

	// Panoramic command bridge visors + cyan status trim
	mb.AddBox(-0.4, 3.55, 5.16, 7.4, 0.85, 0.34, visorCol)
	mb.AddBox(-0.4, 3.55, 5.34, 6.6, 0.20, 0.10, glowCyan)
	mb.AddBox(4.96, 3.55, 0.5, 0.32, 0.78, 5.4, visorCol)
	mb.AddBox(-5.76, 3.55, 0.5, 0.32, 0.78, 5.4, visorCol)

	// East (+X) lower vehicle deployment bay alcove + heavy hazard lintel
	mb.AddBox(5.15, 2.10, 0.2, 0.75, 2.15, 4.9, visorCol)
	mb.AddBox(5.28, 3.28, 0.2, 0.72, 0.42, 5.6, hazardCol)
	mb.AddBox(5.22, 2.15, -2.75, 0.90, 2.35, 0.72, steelDark)
	mb.AddBox(5.22, 2.15, +3.15, 0.90, 2.35, 0.72, steelDark)

	// Upper command citadel deck & comms ridge
	mb.AddBox(-0.5, 5.15, -0.1, 7.6, 1.35, 6.8, roofCol)
	mb.AddBox(-0.5, 5.95, 2.1, 5.6, 0.32, 1.15, hazardCol)

	// Twin rear power/reactor armored bunkers (West -X)
	for _, sz := range []float64{-3.6, 3.6} {
		mb.AddBox(-6.35, 2.85, sz, 2.8, 3.1, 2.6, steelDark)
		mb.AddBox(-6.35, 4.55, sz, 2.2, 0.32, 2.0, steelMid)
		mb.AddBox(-6.35, 4.82, sz, 1.5, 0.22, 1.3, visorCol)
	}

	// Tall radar tower pedestal
	mb.AddCylinder(-0.5, 5.7, 7.3, -0.6, 1.25, 0.95, 10, steelDark)
	mb.AddCylinder(-0.5, 7.2, 7.62, -0.6, 1.08, 1.08, 10, hazardCol)
	mb.AddCylinder(-0.5, 7.6, 8.15, -0.6, 0.55, 0.46, 10, steelMid)
	hull := mb.Upload()

	// Spinning radar dish centered at local (0,0,0)
	var rmb MeshBuilder
	dishFace := rl.NewColor(232, 238, 244, 0)
	beaconCol := rl.NewColor(255, 168, 42, 0)
	rmb.AddBox(0, 0.32, 0, 1.15, 0.90, 1.15, steelDark)
	rmb.AddBox(-0.60, 1.25, 0, 0.58, 2.5, 4.5, roofCol)
	rmb.AddBox(-0.24, 1.25, 0, 0.28, 2.0, 3.9, dishFace)
	rmb.AddBox(0.24, 1.25, -2.28, 0.96, 2.2, 0.46, roofCol)
	rmb.AddBox(0.24, 1.25, +2.28, 0.96, 2.2, 0.46, roofCol)
	rmb.AddBox(0.86, 1.25, 0, 1.95, 0.36, 0.36, steelDark)
	rmb.AddBox(1.90, 1.25, 0, 0.60, 0.60, 0.60, beaconCol)
	radar := rmb.Upload()

	// Animated armored bay door shutter on East (+X) bay
	var dmb MeshBuilder
	dmb.AddBox(5.38, 2.10, 0.2, 0.22, 1.98, 4.5, steelMid)
	dmb.AddBox(5.46, 1.42, 0.2, 0.24, 0.32, 4.5, hazardCol)
	door := dmb.Upload()

	// Wreck / breakup fallback slabs when HQ is destroyed
	var wmb MeshBuilder
	wmb.AddBox(0, 0.50, 0, 15.2, 1.55, 15.2, padCol)
	wmb.AddBox(-0.8, 1.85, 0.4, 9.2, 1.75, 8.6, steelDark)
	wreck := wmb.Upload()

	var fmb MeshBuilder
	fmb.AddBox(0, 0.60, 0, 7.2, 1.55, 12.8, padCol)
	fmb.AddBox(0.4, 1.75, 0.2, 4.8, 1.50, 7.8, steelDark)
	wreckFront := fmb.Upload()

	var rmb2 MeshBuilder
	rmb2.AddBox(0, 0.55, 0, 7.0, 1.50, 12.4, padCol)
	rmb2.AddBox(-0.5, 1.65, -0.4, 4.6, 1.40, 7.2, steelDark)
	wreckRear := rmb2.Upload()

	return ModelMeshes{
		HullIntact:     hull,
		HullWreck:      wreck,
		HullFront:      wreckFront,
		HullRear:       wreckRear,
		Radar:          radar,
		RadarOffset:    vec.V3(-0.5, 8.0, -0.6),
		BayDoor:        door,
		BayDoorLiftY:   1.80,
		BayExitOffset:  vec.V2(6.0, 0.2),
		HullLen:        17.0,
		HullW:          17.0,
		StaticBuilding: true,
		NoTracks:       true,
	}
}
