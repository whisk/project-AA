package models

import (
	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/vec"
)

func init() {
	Register(Spec{
		Key:           "robot_factory",
		Title:         "Robot Factory",
		Category:      CategoryStructure,
		DefaultRadius: 5.6,
		Icon: Icon2DSpec{
			HullW:   0.62,
			HullH:   0.62,
			TurretR: 0.20,
			Bipedal: true,
		},
		Build: buildRobotFactoryMeshes,
	})
}

// buildRobotFactoryMeshes constructs the redesigned +33% linear Robot Factory (11.0x10.2u):
// reinforced hex-styled robotics foundry, multi-tier assembly dome, twin glowing cyan diagnostic
// bays, 4 corner cooling pylons, illuminated east rollout gantry, and rooftop telemetry array.
func buildRobotFactoryMeshes() ModelMeshes {
	var mb MeshBuilder
	padCol := rl.NewColor(78, 84, 92, 0)
	steelDark := rl.NewColor(38, 44, 52, 0)
	steelMid := rl.NewColor(126, 136, 148, 0)
	bayDark := rl.NewColor(16, 20, 26, 0)
	glowCyan := rl.NewColor(102, 232, 255, 0)
	hazardCol := rl.NewColor(240, 194, 42, 0)
	bodyCol := TeamPrimaryColor(255)
	roofCol := TeamAccentColor(255)

	// Reinforced foundation apron (11.0 x 10.2)
	mb.AddBox(0, 0.30, 0, 11.0, 1.40, 10.2, padCol)
	for _, sz := range []float64{-1.9, 0.0, 1.9} {
		mb.AddBox(4.55, 1.04, sz, 1.25, 0.14, 0.56, hazardCol)
	}
	mb.AddBox(3.45, 1.04, -3.2, 2.2, 0.12, 0.22, glowCyan)
	mb.AddBox(3.45, 1.04, +3.2, 2.2, 0.12, 0.22, glowCyan)

	// Multi-tier robotics assembly core
	mb.AddBox(-1.55, 2.95, 0, 6.5, 4.1, 7.6, bodyCol)
	mb.AddBox(-1.55, 5.45, 0, 5.4, 1.10, 6.4, roofCol)
	// Upper robotics reactor dome & glowing diagnostic light cores
	mb.AddCylinder(-1.55, 5.95, 7.15, 0, 2.05, 1.52, 10, steelDark)
	mb.AddCylinder(-1.55, 7.15, 7.55, 0, 1.52, 0.96, 10, roofCol)
	for _, sz := range []float64{-3.92, 3.92} {
		mb.AddBox(-1.55, 3.85, sz, 3.6, 2.3, 0.32, steelDark)
		sign := 1.0
		if sz < 0 {
			sign = -1.0
		}
		mb.AddBox(-1.55, 4.05, sz+sign*0.20, 2.6, 0.44, 0.14, glowCyan)
		mb.AddBox(-1.55, 3.25, sz+sign*0.20, 2.6, 0.26, 0.14, glowCyan)
	}

	// Illuminated bipedal rollout portal on east (+X) facade
	mb.AddBox(1.88, 2.55, 0, 1.05, 3.05, 4.0, bayDark)
	mb.AddBox(2.12, 2.68, -2.35, 1.25, 3.40, 0.88, steelDark)
	mb.AddBox(2.12, 2.68, +2.35, 1.25, 3.40, 0.88, steelDark)
	mb.AddBox(2.22, 4.55, 0, 1.40, 0.58, 5.75, hazardCol)
	mb.AddBox(2.30, 4.95, 0, 1.15, 0.22, 3.5, glowCyan)

	// Four corner robotics cooling pylons
	for _, sx := range []float64{-3.95, 0.65} {
		for _, sz := range []float64{-3.8, +3.8} {
			mb.AddCylinder(sx, 1.0, 4.75, sz, 0.82, 0.70, 8, steelDark)
			mb.AddCylinder(sx, 4.75, 5.25, sz, 0.70, 0.52, 8, steelMid)
		}
	}

	hull := mb.Upload()

	// Animated lifting robotics bay shutter
	var dmb MeshBuilder
	dmb.AddBox(2.30, 2.58, 0, 0.22, 2.85, 3.8, steelMid)
	dmb.AddBox(2.38, 1.55, 0, 0.26, 0.30, 3.8, glowCyan)
	door := dmb.Upload()

	// Spinning rooftop telemetry/command array
	var rmb MeshBuilder
	rmb.AddCylinder(0, 0.0, 0.85, 0, 0.18, 0.14, 8, steelDark)
	rmb.AddBox(0.0, 0.95, 0.0, 0.22, 0.32, 1.85, steelMid)
	rmb.AddBox(0.14, 0.95, 0.0, 0.12, 0.16, 1.15, glowCyan)
	radar := rmb.Upload()

	// Collapsed robot factory rubble shell (repairable by Engineers)
	var wmb MeshBuilder
	wmb.AddBox(0, 0.30, 0, 10.6, 1.30, 9.8, padCol)
	wmb.AddBox(-1.45, 1.80, 0, 5.8, 1.95, 6.6, steelDark)
	wmb.AddBox(1.85, 1.30, 1.0, 3.4, 1.10, 3.6, colRubbleTone)
	wreck := wmb.Upload()

	return ModelMeshes{
		HullIntact:     hull,
		HullWreck:      wreck,
		BayDoor:        door,
		BayDoorLiftY:   2.50,
		BayExitOffset:  vec.V2(4.0, 0),
		Radar:          radar,
		RadarOffset:    vec.V3(-1.55, 7.50, 0.0),
		HullLen:        11.0,
		HullW:          10.2,
		StaticBuilding: true,
		NoTracks:       true,
	}
}
