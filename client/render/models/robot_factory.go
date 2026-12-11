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
		DefaultRadius: 3.8,
		Icon: Icon2DSpec{
			HullW:   0.56,
			HullH:   0.56,
			TurretR: 0.18,
			Bipedal: true,
		},
		Build: buildRobotFactoryMeshes,
	})
}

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

	// Compact chamfered foundation apron (distinct from wide Vehicle Factory pad)
	mb.AddBox(0, 0.24, 0, 8.2, 1.15, 7.6, padCol)
	for _, sz := range []float64{-1.4, 0.0, 1.4} {
		mb.AddBox(3.45, 0.86, sz, 0.95, 0.12, 0.45, hazardCol)
	}

	// Upright hexagonal-style central robot assembly tower (vertical profile vs flat vehicle hangar)
	mb.AddBox(-1.15, 2.35, 0, 4.9, 3.2, 5.8, bodyCol)
	mb.AddBox(-1.15, 4.25, 0, 4.1, 0.85, 4.9, roofCol)
	// Upper robotics dome & glowing vertical diagnostic light cores
	mb.AddCylinder(-1.15, 4.65, 5.55, 0, 1.55, 1.15, 8, steelDark)
	mb.AddCylinder(-1.15, 5.55, 5.82, 0, 1.15, 0.72, 8, roofCol)
	mb.AddBox(-1.15, 3.05, -2.98, 2.6, 1.8, 0.22, steelDark)
	mb.AddBox(-1.15, 3.05, +2.98, 2.6, 1.8, 0.22, steelDark)
	mb.AddBox(-1.15, 3.15, -3.12, 1.8, 0.36, 0.10, glowCyan)
	mb.AddBox(-1.15, 3.15, +3.12, 1.8, 0.36, 0.10, glowCyan)

	// Illuminated bipedal personnel rollout portal on east (+X) facade
	mb.AddBox(1.42, 2.05, 0, 0.80, 2.35, 3.0, bayDark)
	mb.AddBox(1.58, 2.15, -1.78, 0.95, 2.65, 0.68, steelDark)
	mb.AddBox(1.58, 2.15, +1.78, 0.95, 2.65, 0.68, steelDark)
	mb.AddBox(1.66, 3.55, 0, 1.05, 0.46, 4.35, hazardCol)
	mb.AddBox(1.72, 3.85, 0, 0.85, 0.18, 2.6, glowCyan)

	// Twin side robotics cooling pods (replaces Vehicle Factory's smokestacks)
	for _, sz := range []float64{-2.6, +2.6} {
		mb.AddCylinder(-2.95, 0.85, 3.65, sz, 0.65, 0.56, 8, steelDark)
		mb.AddCylinder(-2.95, 3.65, 4.05, sz, 0.56, 0.42, 8, steelMid)
	}

	hull := mb.Upload()

	// Animated lifting robotics bay shutter
	var dmb MeshBuilder
	dmb.AddBox(1.72, 2.05, 0, 0.16, 2.20, 2.85, steelMid)
	dmb.AddBox(1.78, 1.25, 0, 0.20, 0.24, 2.85, glowCyan)
	door := dmb.Upload()

	// Spinning rooftop telemetry/command array
	var rmb MeshBuilder
	rmb.AddCylinder(0, 0.0, 0.65, 0, 0.14, 0.10, 6, steelDark)
	rmb.AddBox(0.0, 0.72, 0.0, 0.16, 0.24, 1.35, steelMid)
	rmb.AddBox(0.10, 0.72, 0.0, 0.08, 0.12, 0.85, glowCyan)
	radar := rmb.Upload()

	return ModelMeshes{
		HullIntact:     hull,
		BayDoor:        door,
		BayDoorLiftY:   1.95,
		BayExitOffset:  vec.V2(3.0, 0),
		Radar:          radar,
		RadarOffset:    vec.V3(-1.15, 5.80, 0.0),
		HullLen:        8.2,
		HullW:          7.6,
		StaticBuilding: true,
		NoTracks:       true,
	}
}
