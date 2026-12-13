package models

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
)

const (
	NumFuelTankVariants  = 2
	NumRadioMastVariants = 2
	NumCargoPropVariants = 4
)

func init() {
	Register(Spec{
		Key:           "fuel_tank",
		Title:         "Rusted Fuel Silo (Explosive)",
		Category:      CategoryObstacle,
		DefaultRadius: 2.6,
		DefaultHeight: 5.8,
		Icon:          Icon2DSpec{HullW: 0.52, HullH: 0.52, TurretR: 0.32},
		Build:         buildFuelTankMeshes,
	})
	Register(Spec{
		Key:           "radio_mast",
		Title:         "Abandoned Radio / Radar Mast",
		Category:      CategoryObstacle,
		DefaultRadius: 1.8,
		DefaultHeight: 14.5,
		Icon:          Icon2DSpec{HullW: 0.36, HullH: 0.36, TurretR: 0.18},
		Build:         buildRadioMastMeshes,
	})
	Register(Spec{
		Key:           "cargo_prop",
		Title:         "Industrial Cargo / Barrier Prop",
		Category:      CategoryObstacle,
		DefaultRadius: 3.0,
		DefaultHeight: 2.6,
		Icon:          Icon2DSpec{HullW: 0.64, HullH: 0.38},
		Build:         buildCargoPropMeshes,
	})
}

func buildFuelTankMeshes() ModelMeshes {
	var m ModelMeshes
	m.Variants[0] = buildVerticalFuelSilo()
	m.Variants[1] = buildTwinHorizontalFuelTanks()
	m.HullIntact = buildVerticalFuelSilo()
	m.StaticBuilding = true
	m.NoTracks = true
	return m
}

func buildRadioMastMeshes() ModelMeshes {
	var m ModelMeshes
	m.Variants[0] = buildLatticeRadioTower()
	m.Variants[1] = buildConcreteRadarRelay()
	m.HullIntact = buildLatticeRadioTower()
	m.StaticBuilding = true
	m.NoTracks = true
	return m
}

func buildCargoPropMeshes() ModelMeshes {
	var m ModelMeshes
	m.Variants[0] = buildSingleShippingContainer()
	m.Variants[1] = buildStackedShippingContainers()
	m.Variants[2] = buildRustedCargoTruck()
	m.Variants[3] = buildConcreteRoadBarriers()
	m.HullIntact = buildSingleShippingContainer()
	m.StaticBuilding = true
	m.NoTracks = true
	return m
}

// -------------------------------------------------------------------------
// Fuel Tank / Silo (unit cylinder radius ~0.46, height Y in [0, 1.0])
// -------------------------------------------------------------------------

func buildVerticalFuelSilo() rl.Mesh {
	bund := rl.NewColor(118, 116, 108, 0)
	steelBase := rl.NewColor(156, 152, 144, 0)
	steelRust := rl.NewColor(134, 72, 42, 0)
	hazardRed := rl.NewColor(168, 56, 40, 0)
	hazardWarn := rl.NewColor(196, 146, 54, 0)
	pipeDark := rl.NewColor(74, 70, 66, 0)

	var mb MeshBuilder
	// Concrete containment bund ring
	mb.AddCylinder(0, -0.04, 0.14, 0, 0.50, 0.48, 12, bund)
	// Main weathered cylindrical tank body with oxidized rust & hazard band
	mb.AddCylinder(0, 0.12, 0.46, 0, 0.42, 0.42, 14, steelBase)
	mb.AddCylinder(0, 0.46, 0.58, 0, 0.425, 0.425, 14, hazardRed)
	mb.AddCylinder(0, 0.58, 0.63, 0, 0.425, 0.425, 14, hazardWarn)
	mb.AddCylinder(0, 0.63, 0.88, 0, 0.42, 0.41, 14, steelBase)
	// Domed rusted steel roof cap + pressure vent pipes
	mb.AddCylinder(0, 0.88, 0.96, 0, 0.41, 0.24, 12, steelRust)
	mb.AddCylinder(0, 0.96, 1.00, 0, 0.24, 0.12, 10, pipeDark)
	mb.AddCylinder(0.22, 0.86, 1.02, 0.08, 0.04, 0.035, 6, pipeDark)
	// Side external ladder / riser pipe
	mb.AddBox(0.42, 0.52, 0, 0.06, 0.76, 0.09, steelRust)
	mb.AddBox(-0.34, 0.28, 0.24, 0.14, 0.22, 0.14, colIvyDark)
	return mb.Upload()
}

func buildTwinHorizontalFuelTanks() rl.Mesh {
	bund := rl.NewColor(116, 114, 108, 0)
	pier := rl.NewColor(142, 138, 130, 0)
	tankCol := rl.NewColor(152, 148, 138, 0)
	rustCap := rl.NewColor(136, 70, 40, 0)
	hazardBand := rl.NewColor(178, 62, 42, 0)
	pipeCol := rl.NewColor(72, 68, 64, 0)

	var mb MeshBuilder
	// Concrete containment slab + saddle piers
	mb.AddBox(0, 0.05, 0, 0.96, 0.10, 0.92, bund)
	for _, sx := range [2]float64{-0.26, 0.26} {
		mb.AddBox(sx, 0.20, -0.22, 0.10, 0.22, 0.34, pier)
		mb.AddBox(sx, 0.20, 0.22, 0.10, 0.22, 0.34, pier)
	}
	// Two parallel horizontal pressure vessels (approximated with beveled 8-sided horizontal hulls)
	for _, sz := range [2]float64{-0.22, 0.22} {
		mb.AddBox(0, 0.48, sz, 0.78, 0.36, 0.32, tankCol)
		mb.AddBox(0, 0.67, sz, 0.74, 0.08, 0.22, tankCol)
		mb.AddBox(0, 0.29, sz, 0.74, 0.06, 0.22, rustCap)
		// Red hazard collar + rusted end-caps + top fill dome
		mb.AddBox(0.08, 0.49, sz, 0.14, 0.39, 0.34, hazardBand)
		mb.AddBox(-0.41, 0.48, sz, 0.08, 0.30, 0.26, rustCap)
		mb.AddBox(0.41, 0.48, sz, 0.08, 0.30, 0.26, rustCap)
		mb.AddCylinder(-0.18, 0.68, 0.80, sz, 0.06, 0.05, 8, pipeCol)
	}
	// Cross-connecting manifold pipe
	mb.AddBox(-0.18, 0.76, 0, 0.06, 0.06, 0.48, rustCap)
	mb.AddBox(0.32, 0.16, 0.36, 0.18, 0.14, 0.16, colIvyLight)
	return mb.Upload()
}

// -------------------------------------------------------------------------
// Radio / Radar Mast (unit radius ~0.46, tall Y in [0, 1.0])
// -------------------------------------------------------------------------

func buildLatticeRadioTower() rl.Mesh {
	plinth := rl.NewColor(126, 124, 118, 0)
	rustFrame := rl.NewColor(128, 66, 38, 0)
	rustDark := rl.NewColor(92, 50, 32, 0)
	dishLight := rl.NewColor(174, 172, 166, 0)
	beaconRed := rl.NewColor(186, 58, 42, 0)

	var mb MeshBuilder
	// Concrete equipment plinth & small junction box
	mb.AddBox(0, 0.04, 0, 0.88, 0.08, 0.88, plinth)
	mb.AddBox(0.24, 0.11, 0.22, 0.24, 0.12, 0.20, colConcDark)

	// 4 tapered corner legs rising from base square (r=0.34) to top crown (r=0.07)
	const tiers = 5
	for t := 0; t < tiers; t++ {
		y0 := 0.08 + float64(t)*0.17
		y1 := y0 + 0.17
		r0 := 0.34 - float64(t)*0.054
		r1 := 0.34 - float64(t+1)*0.054
		yMid := 0.5 * (y0 + y1)
		rMid := 0.5 * (r0 + r1)
		col := rustFrame
		if t%2 == 1 {
			col = rustDark
		}
		for _, sx := range [2]float64{-1, 1} {
			for _, sz := range [2]float64{-1, 1} {
				mb.AddBox(sx*rMid, yMid, sz*rMid, 0.055, 0.18, 0.055, col)
			}
		}
		// Horizontal cross-bracing ring at top of each tier
		span := r1 * 2.0
		mb.AddBox(0, y1, -r1, span, 0.035, 0.045, rustDark)
		mb.AddBox(0, y1, r1, span, 0.035, 0.045, rustDark)
		mb.AddBox(-r1, y1, 0, 0.045, 0.035, span, rustDark)
		mb.AddBox(r1, y1, 0, 0.045, 0.035, span, rustDark)
	}
	// Mid-tower maintenance deck & twin microwave relay drums
	mb.AddBox(0, 0.59, 0, 0.44, 0.03, 0.44, rustDark)
	mb.AddCylinder(0.20, 0.64, 0.74, 0, 0.11, 0.09, 8, dishLight)
	mb.AddCylinder(-0.18, 0.72, 0.80, 0.10, 0.09, 0.07, 8, dishLight)
	// Top antenna spire + weathered red aviation beacon
	mb.AddCylinder(0, 0.90, 1.02, 0, 0.03, 0.012, 6, rustFrame)
	mb.AddBox(0, 0.96, 0, 0.08, 0.06, 0.08, beaconRed)
	return mb.Upload()
}

func buildConcreteRadarRelay() rl.Mesh {
	baseCol := rl.NewColor(138, 136, 128, 0)
	darkCol := rl.NewColor(96, 96, 92, 0)
	dishCol := rl.NewColor(168, 166, 158, 0)
	rustCol := rl.NewColor(126, 66, 38, 0)

	var mb MeshBuilder
	mb.AddCylinder(0, -0.03, 0.10, 0, 0.48, 0.46, 8, colConcSlab)
	mb.AddCylinder(0, 0.10, 0.68, 0, 0.34, 0.22, 8, baseCol)
	mb.AddCylinder(0, 0.68, 0.76, 0, 0.36, 0.36, 8, darkCol)
	// Cantilevered radar dish yoke & parabolic drum
	mb.AddBox(0, 0.84, 0, 0.16, 0.18, 0.16, rustCol)
	mb.AddBox(0.08, 0.90, 0, 0.10, 0.24, 0.48, dishCol)
	mb.AddBox(-0.02, 0.90, 0, 0.10, 0.14, 0.34, rustCol)
	mb.AddCylinder(0.22, 0.86, 0.96, 0, 0.025, 0.015, 6, rustCol)
	// Overgrowth at concrete tower base
	for i := 0; i < 3; i++ {
		ang := float64(i) * 2.1
		mb.AddBox(math.Cos(ang)*0.36, 0.14, math.Sin(ang)*0.36, 0.18, 0.16, 0.18, colIvyDark)
	}
	return mb.Upload()
}

// -------------------------------------------------------------------------
// Industrial Yard Micro-Props (unit box X,Z in [-0.5, 0.5], Y in [0, 1.0])
// -------------------------------------------------------------------------

func buildSingleShippingContainer() rl.Mesh {
	body := rl.NewColor(84, 108, 114, 0) // oxidized faded maritime teal-grey
	rib := rl.NewColor(72, 94, 100, 0)
	rust := rl.NewColor(134, 70, 40, 0)

	var mb MeshBuilder
	mb.AddBox(0, 0.48, 0, 0.96, 0.92, 0.92, body)
	// Vertical corrugated side ribs + rusted roof patch
	for _, rx := range [5]float64{-0.36, -0.18, 0.0, 0.18, 0.36} {
		mb.AddBox(rx, 0.48, 0, 0.05, 0.88, 0.96, rib)
	}
	mb.AddBox(-0.18, 0.95, 0.06, 0.34, 0.04, 0.68, rust)
	mb.AddBox(0.47, 0.48, 0, 0.05, 0.86, 0.84, rust) // rusted cargo doors
	return mb.Upload()
}

func buildStackedShippingContainers() rl.Mesh {
	botCol := rl.NewColor(134, 68, 46, 0)  // weathered iron-red container
	topCol := rl.NewColor(94, 108, 122, 0) // faded slate-blue upper container
	rust := rl.NewColor(118, 60, 36, 0)

	var mb MeshBuilder
	// Bottom container
	mb.AddBox(0, 0.26, 0, 0.96, 0.48, 0.90, botCol)
	for _, rx := range [4]float64{-0.32, -0.10, 0.12, 0.34} {
		mb.AddBox(rx, 0.26, 0, 0.05, 0.44, 0.94, rust)
	}
	// Upper slightly-offset container
	mb.AddBox(-0.04, 0.74, 0.03, 0.88, 0.48, 0.86, topCol)
	mb.AddBox(0.18, 0.99, -0.06, 0.28, 0.04, 0.56, rust)
	return mb.Upload()
}

func buildRustedCargoTruck() rl.Mesh {
	rustCab := rl.NewColor(136, 72, 42, 0)
	rustDark := rl.NewColor(96, 52, 34, 0)
	bedWood := rl.NewColor(112, 92, 68, 0)
	glass := rl.NewColor(40, 46, 52, 0)
	tire := rl.NewColor(42, 42, 44, 0)

	var mb MeshBuilder
	// Chassis rails
	mb.AddBox(0, 0.28, 0, 0.92, 0.14, 0.56, rustDark)
	// 4 rubber tires
	for _, wx := range [2]float64{-0.28, 0.30} {
		for _, wz := range [2]float64{-0.36, 0.36} {
			mb.AddBox(wx, 0.20, wz, 0.20, 0.36, 0.14, tire)
		}
	}
	// Front cab (+X) with dark windshield & oxidized hood
	mb.AddBox(0.30, 0.56, 0, 0.28, 0.46, 0.76, rustCab)
	mb.AddBox(0.42, 0.42, 0, 0.14, 0.24, 0.68, rustDark)
	mb.AddBox(0.34, 0.64, 0, 0.24, 0.18, 0.78, glass)
	// Rear flatbed cargo deck with low sideboards + moss tuft
	mb.AddBox(-0.18, 0.44, 0, 0.60, 0.12, 0.84, bedWood)
	mb.AddBox(-0.18, 0.58, -0.39, 0.60, 0.20, 0.06, rustCab)
	mb.AddBox(-0.18, 0.58, 0.39, 0.60, 0.20, 0.06, rustCab)
	mb.AddBox(-0.46, 0.58, 0, 0.06, 0.20, 0.82, rustDark)
	mb.AddBox(-0.14, 0.54, 0.10, 0.24, 0.12, 0.28, colIvyDark)
	return mb.Upload()
}

func buildConcreteRoadBarriers() rl.Mesh {
	concLight := rl.NewColor(164, 162, 154, 0)
	concMid := rl.NewColor(136, 134, 128, 0)
	stripeYel := rl.NewColor(186, 150, 56, 0)
	stripeBlk := rl.NewColor(54, 54, 56, 0)

	var mb MeshBuilder
	// Two slightly offset Jersey barriers with tapered trapezoidal profile
	for _, bx := range [2]float64{-0.25, 0.25} {
		zOff := bx * 0.12
		mb.AddTaperedBox(bx, 0.0, 0.86, zOff, 0.44, 0.76, 0.42, 0.28, concLight)
		mb.AddBox(bx, 0.18, zOff, 0.46, 0.28, 0.82, concMid)
		// Weathered yellow/dark hazard chevron caps
		mb.AddBox(bx-0.08, 0.88, zOff, 0.12, 0.08, 0.30, stripeYel)
		mb.AddBox(bx+0.08, 0.88, zOff, 0.12, 0.08, 0.30, stripeBlk)
	}
	return mb.Upload()
}
