package models

import (
	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/vec"
)

func init() {
	Register(Spec{
		Key:           "power_generator",
		Title:         "Power Turbine Hall",
		Category:      CategoryStructure,
		DefaultRadius: 7.3,
		Icon: Icon2DSpec{
			HullW: 0.72,
			HullH: 0.60,
		},
		Build: buildPowerGeneratorMeshes,
	})
	Register(Spec{
		Key:           "power_cooling_tower",
		Title:         "Power Cooling Tower",
		Category:      CategoryStructure,
		DefaultRadius: 7.0,
		Icon: Icon2DSpec{
			HullW:   0.66,
			HullH:   0.66,
			TurretR: 0.40,
		},
		Build: buildPowerCoolingTowerMeshes,
	})
	Register(Spec{
		Key:           "radar_array",
		Title:         "Radar Station",
		Category:      CategoryStructure,
		DefaultRadius: 6.2,
		Icon: Icon2DSpec{
			HullW:   0.58,
			HullH:   0.58,
			TurretR: 0.36,
		},
		Build: buildRadarArrayMeshes,
	})
	Register(Spec{
		Key:           "radar_control",
		Title:         "Radar Sensor Bunker",
		Category:      CategoryStructure,
		DefaultRadius: 6.4,
		Icon: Icon2DSpec{
			HullW:   0.64,
			HullH:   0.54,
			TurretR: 0.20,
		},
		Build: buildRadarControlMeshes,
	})
	Register(Spec{
		Key:           "repair_bay",
		Title:         "Repair Facility",
		Category:      CategoryStructure,
		DefaultRadius: 7.0,
		Icon: Icon2DSpec{
			HullW: 0.70,
			HullH: 0.66,
		},
		Build: buildRepairBayMeshes,
	})
}

// -------------------------------------------------------------------------
// Power Turbine Hall (power_generator): +33% linear (15.4x12.5u) heavy dynamo hall + transformer yard
// -------------------------------------------------------------------------
func buildPowerGeneratorMeshes() ModelMeshes {
	padCol := rl.NewColor(80, 84, 90, 0)
	steelDark := rl.NewColor(42, 46, 52, 0)
	steelMid := rl.NewColor(124, 130, 138, 0)
	copperCol := rl.NewColor(186, 118, 56, 0)
	energyGlow := rl.NewColor(255, 214, 68, 0)
	bodyCol := TeamPrimaryColor(255)
	roofCol := TeamAccentColor(255)

	var mb MeshBuilder
	// Reinforced concrete foundation plinth (15.4 x 12.5)
	mb.AddBox(0, 0.36, 0, 15.4, 1.65, 12.5, padCol)
	// Main twin-turbine dynamo hall body
	mb.AddBox(-1.15, 3.25, 0, 10.8, 4.2, 9.0, bodyCol)
	// Raised ribbed clerestory roof ridge + 4 glowing dynamo vents
	mb.AddBox(-1.15, 5.65, 0, 10.0, 0.92, 5.6, roofCol)
	for _, sx := range []float64{-4.6, -2.3, 0.0, 2.3} {
		mb.AddCylinder(sx, 6.10, 7.05, 0, 1.05, 0.86, 12, steelDark)
		mb.AddCylinder(sx, 7.05, 7.35, 0, 0.88, 0.74, 12, energyGlow)
	}
	// Exposed heavy copper/steel induction coils along south & north walls
	for _, sx := range []float64{-4.6, -2.3, 0.0, 2.3} {
		mb.AddBox(sx, 3.00, 4.85, 1.35, 2.8, 0.95, steelDark)
		mb.AddBox(sx, 3.20, 5.34, 1.00, 1.9, 0.28, copperCol)
		mb.AddBox(sx, 3.00, -4.85, 1.35, 2.8, 0.95, steelDark)
		mb.AddBox(sx, 3.20, -5.34, 1.00, 1.9, 0.28, copperCol)
	}
	// East-side outdoor high-voltage transformer substation + glowing energy busbars
	mb.AddBox(5.75, 2.35, -2.85, 2.4, 2.5, 2.9, steelMid)
	mb.AddBox(5.75, 2.35, +2.85, 2.4, 2.5, 2.9, steelMid)
	for _, sz := range []float64{-3.6, -2.1, 2.1, 3.6} {
		mb.AddCylinder(5.75, 3.60, 5.55, sz, 0.36, 0.24, 8, copperCol)
		mb.AddCylinder(5.75, 5.55, 5.90, sz, 0.44, 0.44, 8, energyGlow)
	}
	// Connecting overhead power conduit bridge & side switchgear box
	mb.AddBox(4.95, 4.95, 0, 0.58, 0.40, 8.2, steelDark)
	mb.AddBox(4.95, 5.20, 0, 0.28, 0.18, 7.8, energyGlow)
	mb.AddBox(5.65, 1.85, 0, 1.6, 1.5, 2.0, steelDark)
	hull := mb.Upload()

	// Collapsed rubble shell (repairable by Engineers)
	var wb MeshBuilder
	wb.AddBox(0, 0.36, 0, 15.1, 1.45, 12.2, padCol)
	wb.AddBox(-3.1, 1.85, -1.5, 5.6, 2.0, 5.0, steelDark)
	wb.AddBox(1.8, 1.45, 1.8, 4.8, 1.3, 4.2, colRubbleTone)
	wb.AddBox(5.4, 1.40, -2.4, 2.2, 1.1, 2.6, steelMid)
	wb.AddBox(-0.5, 2.15, 0.6, 6.4, 0.32, 0.45, copperCol)
	wreck := wb.Upload()

	return ModelMeshes{
		HullIntact:     hull,
		HullWreck:      wreck,
		HullLen:        15.4,
		HullW:          12.5,
		StaticBuilding: true,
		NoTracks:       true,
	}
}

// -------------------------------------------------------------------------
// Power Cooling Tower (power_cooling_tower): +33% linear (14.0x14.0u) hyperboloid thermal stack
// -------------------------------------------------------------------------
func buildPowerCoolingTowerMeshes() ModelMeshes {
	padCol := rl.NewColor(78, 82, 88, 0)
	concMain := rl.NewColor(156, 154, 148, 0)
	concDark := rl.NewColor(102, 104, 108, 0)
	steelDark := rl.NewColor(42, 46, 52, 0)
	energyGlow := rl.NewColor(255, 214, 68, 0)
	bodyCol := TeamPrimaryColor(255)
	roofCol := TeamAccentColor(255)

	var mb MeshBuilder
	// Large reinforced square cooling basin plinth (14.0 x 14.0)
	mb.AddBox(0, 0.38, 0, 14.0, 1.65, 14.0, padCol)
	// Lower intake strut collar (team-accented base band)
	mb.AddCylinder(-0.6, 1.15, 2.95, 0, 5.65, 4.90, 18, bodyCol)
	// Hyperboloid tapered concrete tower body (pinch then subtle flare!)
	mb.AddCylinder(-0.6, 2.95, 8.00, 0, 4.90, 3.55, 18, concMain)
	mb.AddCylinder(-0.6, 8.00, 11.10, 0, 3.55, 3.95, 18, concMain)
	// Team-colored hazard band + dark interior exhaust shaft at crown
	mb.AddCylinder(-0.6, 10.60, 11.15, 0, 3.98, 4.02, 18, roofCol)
	mb.AddCylinder(-0.6, 10.85, 11.20, 0, 3.30, 3.30, 18, steelDark)
	// East-side condenser pump hall + twin glowing yellow power conduits
	mb.AddBox(4.95, 2.35, 0, 3.1, 2.6, 6.0, concDark)
	mb.AddBox(4.95, 3.80, -1.5, 2.4, 0.44, 1.1, energyGlow)
	mb.AddBox(4.95, 3.80, +1.5, 2.4, 0.44, 1.1, energyGlow)
	hull := mb.Upload()

	// Collapsed cooling tower rubble shell
	var wb MeshBuilder
	wb.AddBox(0, 0.36, 0, 13.7, 1.45, 13.7, padCol)
	wb.AddCylinder(-0.6, 1.10, 3.25, 0, 5.50, 4.65, 16, concDark)
	wb.AddBox(-1.8, 1.80, 1.6, 4.6, 1.5, 4.4, colRubbleTone)
	wb.AddBox(4.8, 1.65, 0, 2.9, 1.25, 5.2, steelDark)
	wreck := wb.Upload()

	return ModelMeshes{
		HullIntact:     hull,
		HullWreck:      wreck,
		HullLen:        14.0,
		HullW:          14.0,
		StaticBuilding: true,
		NoTracks:       true,
	}
}

// -------------------------------------------------------------------------
// Unified Radar Station (radar_array): +33% linear (12.4x12.4u) armored ops bunker + giant dish
// -------------------------------------------------------------------------
func buildRadarArrayMeshes() ModelMeshes {
	padCol := rl.NewColor(76, 82, 88, 0)
	steelDark := rl.NewColor(42, 46, 54, 0)
	steelMid := rl.NewColor(126, 134, 144, 0)
	visorCol := rl.NewColor(20, 28, 36, 0)
	dishFace := rl.NewColor(232, 240, 248, 0)
	glowCyan := rl.NewColor(82, 224, 255, 0)
	bodyCol := TeamPrimaryColor(255)
	roofCol := TeamAccentColor(255)

	var mb MeshBuilder
	// Armored square compound plinth (12.4 x 12.4)
	mb.AddBox(0, 0.36, 0, 12.4, 1.60, 12.4, padCol)
	// Integrated lower sensor operations bunker with glowing cyan visor strip
	mb.AddBox(0, 2.25, 0, 9.4, 2.5, 9.2, bodyCol)
	mb.AddBox(4.78, 2.35, 0, 0.30, 0.85, 5.4, visorCol)
	mb.AddBox(4.92, 2.35, 0, 0.14, 0.24, 4.6, glowCyan)
	// Four heavy corner stabilizer buttresses
	for _, sx := range []float64{-4.3, 4.3} {
		for _, sz := range []float64{-4.3, 4.3} {
			mb.AddBox(sx, 2.05, sz, 1.75, 2.25, 1.75, steelDark)
		}
	}
	// Secondary radome & telemetry mast on west corner of roof
	mb.AddCylinder(-2.9, 3.50, 4.75, -2.6, 1.45, 1.15, 10, steelMid)
	mb.AddCylinder(-2.9, 4.75, 5.35, -2.6, 1.15, 0.65, 10, dishFace)
	mb.AddCylinder(-3.2, 3.50, 7.60, +2.8, 0.26, 0.14, 8, steelDark)
	mb.AddBox(-3.2, 6.85, +2.8, 0.24, 0.24, 2.2, glowCyan)

	// Central tapered dish turret pedestal + glowing cyan azimuth collar
	mb.AddTaperedBox(0.5, 3.50, 6.10, 0, 5.6, 5.6, 3.6, 3.6, roofCol)
	mb.AddCylinder(0.5, 6.10, 7.10, 0, 2.25, 1.80, 14, steelDark)
	mb.AddCylinder(0.5, 7.10, 7.45, 0, 1.95, 1.95, 14, glowCyan)
	mb.AddCylinder(0.5, 7.45, 8.25, 0, 1.05, 0.88, 12, steelMid)
	hull := mb.Upload()

	// Large spinning parabolic radar dish (mounted at RadarOffset)
	var rmb MeshBuilder
	rmb.AddBox(0, 0.45, 0, 1.65, 1.35, 1.65, steelDark)
	rmb.AddBox(-0.95, 2.05, 0, 0.80, 3.9, 7.4, roofCol)
	rmb.AddBox(-0.45, 2.05, 0, 0.36, 3.2, 6.5, dishFace)
	rmb.AddBox(0.36, 2.05, -3.75, 1.45, 3.4, 0.56, roofCol)
	rmb.AddBox(0.36, 2.05, +3.75, 1.45, 3.4, 0.56, roofCol)
	rmb.AddBox(1.42, 2.05, 0, 3.05, 0.45, 0.45, steelDark)
	rmb.AddBox(3.05, 2.05, 0, 0.86, 0.86, 0.86, glowCyan)
	radar := rmb.Upload()

	// Collapsed radar station rubble shell
	var wb MeshBuilder
	wb.AddBox(0, 0.36, 0, 12.1, 1.45, 12.1, padCol)
	wb.AddTaperedBox(0.3, 1.05, 2.85, 0, 7.6, 7.6, 5.0, 5.0, steelDark)
	wb.AddBox(1.6, 1.85, 1.1, 4.2, 0.85, 5.4, colRubbleTone)
	wreck := wb.Upload()

	return ModelMeshes{
		HullIntact:     hull,
		HullWreck:      wreck,
		Radar:          radar,
		RadarOffset:    vec.V3(0.5, 8.20, 0),
		HullLen:        12.4,
		HullW:          12.4,
		StaticBuilding: true,
		NoTracks:       true,
	}
}

// -------------------------------------------------------------------------
// Radar Sensor Bunker (radar_control): legacy compatibility model (scaled +33%)
// -------------------------------------------------------------------------
func buildRadarControlMeshes() ModelMeshes {
	padCol := rl.NewColor(76, 82, 88, 0)
	steelDark := rl.NewColor(42, 46, 54, 0)
	steelMid := rl.NewColor(126, 134, 144, 0)
	visorCol := rl.NewColor(20, 28, 36, 0)
	glowCyan := rl.NewColor(82, 224, 255, 0)
	bodyCol := TeamPrimaryColor(255)
	roofCol := TeamAccentColor(255)

	var mb MeshBuilder
	mb.AddBox(0, 0.36, 0, 13.6, 1.55, 11.6, padCol)
	mb.AddBox(0, 2.75, 0, 10.2, 3.3, 8.4, bodyCol)
	mb.AddBox(0, 4.65, 0, 8.4, 0.90, 6.6, roofCol)
	mb.AddBox(5.18, 2.95, 0, 0.34, 0.95, 5.8, visorCol)
	mb.AddBox(5.32, 2.95, 0, 0.16, 0.28, 5.0, glowCyan)
	mb.AddCylinder(-2.1, 5.10, 6.65, 0, 2.15, 1.75, 10, steelMid)
	mb.AddCylinder(-2.1, 6.65, 7.45, 0, 1.75, 0.96, 10, rl.NewColor(224, 232, 240, 0))
	mb.AddCylinder(2.4, 5.10, 9.20, -1.6, 0.30, 0.16, 8, steelDark)
	mb.AddBox(2.4, 8.40, -1.6, 0.28, 0.28, 2.9, glowCyan)
	hull := mb.Upload()

	var wb MeshBuilder
	wb.AddBox(0, 0.36, 0, 13.3, 1.40, 11.3, padCol)
	wb.AddBox(-1.6, 1.80, 0.5, 6.2, 1.75, 5.8, steelDark)
	wb.AddBox(2.3, 1.45, -1.0, 4.2, 1.15, 4.2, colRubbleTone)
	wreck := wb.Upload()

	return ModelMeshes{
		HullIntact:     hull,
		HullWreck:      wreck,
		HullLen:        13.6,
		HullW:          11.6,
		StaticBuilding: true,
		NoTracks:       true,
	}
}

// -------------------------------------------------------------------------
// Twin-Lane Repair Facility (repair_bay): +33% linear (14.4x13.6u) 2-bay drive-in gantry depot
// -------------------------------------------------------------------------
func buildRepairBayMeshes() ModelMeshes {
	padCol := rl.NewColor(84, 88, 94, 0)
	steelDark := rl.NewColor(42, 46, 52, 0)
	steelMid := rl.NewColor(126, 134, 142, 0)
	hazardCol := rl.NewColor(240, 194, 42, 0)
	repairGreen := rl.NewColor(68, 214, 118, 0)
	bodyCol := TeamPrimaryColor(255)
	roofCol := TeamAccentColor(255)

	var mb MeshBuilder
	// Expansive twin-lane concrete repair deck (14.4 x 13.6)
	mb.AddBox(0, 0.34, 0, 14.4, 1.50, 13.6, padCol)
	// TWO parallel drive-in repair lane cross emblems (North & South lanes for 2 simultaneous vehicles!)
	for _, laneZ := range []float64{-2.9, +2.9} {
		mb.AddBox(2.0, 1.12, laneZ, 4.0, 0.14, 1.15, repairGreen)
		mb.AddBox(2.0, 1.12, laneZ, 1.15, 0.14, 4.0, repairGreen)
	}
	for _, sz := range []float64{-5.6, 0.0, +5.6} {
		mb.AddBox(5.75, 1.12, sz, 2.0, 0.14, 0.72, hazardCol)
	}
	// Rear armored workshop building (west -X side) with twin roll-up service doors
	mb.AddBox(-4.35, 2.85, 0, 4.6, 3.7, 11.2, bodyCol)
	mb.AddBox(-4.35, 4.95, 0, 4.1, 0.72, 10.2, roofCol)
	mb.AddBox(-2.00, 2.65, -2.9, 0.40, 2.1, 3.4, steelDark)
	mb.AddBox(-2.00, 2.65, +2.9, 0.40, 2.1, 3.4, steelDark)
	// Twin heavy steel overhead gantry arches straddling BOTH repair lanes
	for _, gx := range []float64{0.35, 4.55} {
		mb.AddBox(gx, 3.25, -5.85, 1.05, 4.6, 1.05, steelDark)
		mb.AddBox(gx, 3.25, +5.85, 1.05, 4.6, 1.05, steelDark)
		mb.AddBox(gx, 5.75, 0, 1.12, 0.78, 12.8, hazardCol)
	}
	// Dual longitudinal crane rails + articulated green welding arms over each lane
	for _, laneZ := range []float64{-2.9, +2.9} {
		mb.AddBox(2.45, 6.22, laneZ, 5.6, 0.50, 0.70, steelMid)
		mb.AddBox(2.45, 5.20, laneZ, 1.10, 1.45, 1.10, repairGreen)
	}
	hull := mb.Upload()

	// Collapsed repair facility rubble shell
	var wb MeshBuilder
	wb.AddBox(0, 0.34, 0, 14.1, 1.35, 13.3, padCol)
	wb.AddBox(-4.2, 1.80, 0, 4.4, 1.75, 10.0, steelDark)
	wb.AddBox(1.4, 1.45, -3.2, 5.0, 0.85, 1.8, hazardCol)
	wb.AddBox(1.8, 1.35, 2.5, 4.2, 1.10, 3.4, colRubbleTone)
	wreck := wb.Upload()

	return ModelMeshes{
		HullIntact:     hull,
		HullWreck:      wreck,
		HullLen:        14.4,
		HullW:          13.6,
		StaticBuilding: true,
		NoTracks:       true,
	}
}
