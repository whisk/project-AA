package models

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/vec"
)

func init() {
	Register(Spec{
		Key:           "ruin",
		Title:         "Ruined Structure",
		Category:      CategoryObstacle,
		DefaultRadius: 4.0,
		DefaultHeight: 7.0,
		Icon:          Icon2DSpec{HullW: 0.60, HullH: 0.54},
		Build:         buildRuinMeshes,
	})
	Register(Spec{
		Key:           "wall",
		Title:         "Defensive Wall",
		Category:      CategoryObstacle,
		DefaultRadius: 4.5,
		DefaultHeight: 4.5,
		Icon:          Icon2DSpec{HullW: 0.72, HullH: 0.24},
		Build:         buildWallMeshes,
	})
	Register(Spec{
		Key:           "fence",
		Title:         "Perimeter Fence",
		Category:      CategoryObstacle,
		DefaultRadius: 4.0,
		DefaultHeight: 1.2,
		Icon:          Icon2DSpec{HullW: 0.72, HullH: 0.14},
		Build:         buildFenceMeshes,
	})
	Register(Spec{
		Key:           "tank_trap",
		Title:         "Anti-Tank Obstacle",
		Category:      CategoryObstacle,
		DefaultRadius: 1.3,
		DefaultHeight: 1.4,
		Icon:          Icon2DSpec{HullW: 0.46, HullH: 0.46, TurretR: 0.16},
		Build:         buildTankTrapMeshes,
	})
}

// --- 1. RUIN (unit footprint X,Z in [-0.5, 0.5], Y in [0, 1.0]) ---

func buildRuinMeshes() ModelMeshes {
	var m ModelMeshes
	m.Variants[0] = buildRuinCornerConcrete()
	m.Variants[1] = buildRuinBrickFacade()
	m.Variants[2] = buildRuinIndustrialShell()
	m.HullIntact = buildRuinCornerConcrete() // distinct upload for fallback callers
	m.HullWreck = buildRuinRubbleWreck()
	m.StaticBuilding = true
	m.NoTracks = true
	return m
}

func buildRuinCornerConcrete() rl.Mesh {
	floorDark := rl.NewColor(54, 52, 50, 0)
	concLight := rl.NewColor(156, 152, 146, 0)
	concMid := rl.NewColor(128, 124, 120, 0)
	concDark := rl.NewColor(96, 92, 88, 0)
	rubbleCol := rl.NewColor(112, 108, 102, 0)

	var mb MeshBuilder
	// Recessed dark charred interior floor slab
	mb.AddBox(0, 0.03, 0, 0.96, 0.06, 0.96, floorDark)

	// Tall weathered North (-Z) wall with jagged broken parapet steps and window openings
	mb.AddBox(-0.34, 0.50, -0.44, 0.32, 1.00, 0.12, concLight)
	mb.AddBox(-0.02, 0.38, -0.44, 0.32, 0.76, 0.12, concMid)
	mb.AddBox(0.28, 0.24, -0.44, 0.28, 0.48, 0.12, concLight)
	mb.AddBox(0.45, 0.13, -0.44, 0.10, 0.26, 0.12, concDark)
	// Exposed concrete floor ledge / lintel on inner wall
	mb.AddBox(-0.20, 0.52, -0.35, 0.54, 0.07, 0.10, concDark)

	// Tall West (-X) corner wall stepping down toward South (+Z)
	mb.AddBox(-0.44, 0.47, -0.22, 0.12, 0.94, 0.34, concLight)
	mb.AddBox(-0.44, 0.33, 0.08, 0.12, 0.66, 0.26, concMid)
	mb.AddBox(-0.44, 0.19, 0.32, 0.12, 0.38, 0.24, concDark)

	// Crumbled low East & South perimeter wall stubs
	mb.AddBox(0.44, 0.11, 0.18, 0.12, 0.22, 0.48, concDark)
	mb.AddBox(0.12, 0.10, 0.44, 0.54, 0.20, 0.12, concMid)

	// Fallen rubble piles heaped inside and at the breached South-East corner
	mb.AddTaperedBox(0.12, 0.04, 0.24, 0.14, 0.44, 0.40, 0.16, 0.14, rubbleCol)
	mb.AddTaperedBox(-0.18, 0.04, 0.19, 0.26, 0.34, 0.28, 0.12, 0.10, concDark)
	mb.AddBox(0.26, 0.10, -0.14, 0.20, 0.12, 0.18, concMid)
	return mb.Upload()
}

func buildRuinBrickFacade() rl.Mesh {
	floorDark := rl.NewColor(50, 46, 44, 0)
	brickMain := rl.NewColor(148, 92, 74, 0)
	brickDark := rl.NewColor(116, 72, 58, 0)
	trimCol := rl.NewColor(144, 140, 134, 0)
	rubbleCol := rl.NewColor(126, 82, 68, 0)

	var mb MeshBuilder
	// Dark recessed interior floor
	mb.AddBox(0, 0.03, 0, 0.96, 0.06, 0.96, floorDark)

	// Back North (-Z) brick wall with broken roofline & window pier gaps
	mb.AddBox(-0.36, 0.46, -0.44, 0.28, 0.92, 0.12, brickMain)
	mb.AddBox(0.00, 0.20, -0.44, 0.44, 0.40, 0.12, brickDark) // sill below blown window
	mb.AddBox(0.00, 0.50, -0.44, 0.14, 0.66, 0.12, brickMain) // center window pier
	mb.AddBox(0.36, 0.50, -0.44, 0.28, 1.00, 0.12, brickMain)
	// Concrete belt course trim along top of surviving piers
	mb.AddBox(-0.36, 0.94, -0.44, 0.30, 0.06, 0.14, trimCol)
	mb.AddBox(0.36, 0.97, -0.44, 0.30, 0.06, 0.14, trimCol)

	// East (+X) brick side wall tapering down to jagged breach
	mb.AddBox(0.44, 0.42, -0.16, 0.12, 0.84, 0.46, brickMain)
	mb.AddBox(0.44, 0.22, 0.24, 0.12, 0.44, 0.34, brickDark)

	// West (-X) partial brick corner + interior partition stub
	mb.AddBox(-0.44, 0.34, -0.18, 0.12, 0.68, 0.42, brickDark)
	mb.AddBox(-0.10, 0.24, -0.12, 0.10, 0.48, 0.52, brickDark)

	// Fallen brick & concrete rubble mound spilling across the blown-out front (+Z)
	mb.AddTaperedBox(-0.08, 0.04, 0.26, 0.26, 0.64, 0.38, 0.26, 0.14, rubbleCol)
	mb.AddTaperedBox(0.24, 0.04, 0.20, 0.22, 0.34, 0.32, 0.12, 0.12, trimCol)
	return mb.Upload()
}

func buildRuinIndustrialShell() rl.Mesh {
	floorDark := rl.NewColor(56, 58, 60, 0)
	concMid := rl.NewColor(134, 136, 140, 0)
	concDark := rl.NewColor(98, 100, 104, 0)
	steelRust := rl.NewColor(84, 70, 62, 0)
	rubbleCol := rl.NewColor(116, 114, 110, 0)

	var mb MeshBuilder
	// Concrete foundation floor slab
	mb.AddBox(0, 0.035, 0, 0.98, 0.07, 0.98, floorDark)

	// 4 reinforced concrete corner columns at varying surviving heights
	mb.AddBox(-0.42, 0.50, -0.42, 0.16, 1.00, 0.16, concMid)
	mb.AddBox(0.42, 0.46, -0.42, 0.16, 0.92, 0.16, concMid)
	mb.AddBox(-0.42, 0.38, 0.42, 0.16, 0.76, 0.16, concDark)
	mb.AddBox(0.42, 0.24, 0.42, 0.16, 0.48, 0.16, concDark)

	// Partial lower concrete curtain walls between columns
	mb.AddBox(0.00, 0.34, -0.43, 0.72, 0.68, 0.10, concDark)
	mb.AddBox(-0.43, 0.26, 0.00, 0.10, 0.52, 0.72, concMid)
	mb.AddBox(0.43, 0.16, -0.06, 0.10, 0.32, 0.62, concDark)
	mb.AddBox(-0.14, 0.14, 0.43, 0.44, 0.28, 0.10, concDark)

	// Exposed dark-rust steel roof girders spanning the surviving North bay
	mb.AddBox(0.00, 0.88, -0.42, 0.82, 0.08, 0.08, steelRust)
	mb.AddBox(-0.18, 0.74, -0.18, 0.07, 0.07, 0.46, steelRust)
	mb.AddBox(0.18, 0.78, -0.22, 0.07, 0.07, 0.38, steelRust)

	// Scattered concrete rubble blocks on the interior floor
	mb.AddTaperedBox(0.10, 0.05, 0.22, 0.12, 0.42, 0.38, 0.18, 0.14, rubbleCol)
	mb.AddBox(-0.18, 0.11, 0.14, 0.22, 0.12, 0.20, concMid)
	return mb.Upload()
}

func buildRuinRubbleWreck() rl.Mesh {
	floorDark := rl.NewColor(52, 50, 48, 0)
	concDark := rl.NewColor(98, 96, 92, 0)
	rubbleCol := rl.NewColor(122, 118, 112, 0)

	var mb MeshBuilder
	mb.AddBox(0, 0.03, 0, 0.96, 0.06, 0.96, floorDark)
	mb.AddTaperedBox(-0.10, 0.04, 0.26, -0.08, 0.68, 0.62, 0.26, 0.22, rubbleCol)
	mb.AddTaperedBox(0.20, 0.04, 0.20, 0.18, 0.46, 0.44, 0.16, 0.16, concDark)
	return mb.Upload()
}

// --- 2. WALL (unit-scaled X,Z in [-0.5, 0.5], Y in [0, 1.0]) ---

func buildWallMeshes() ModelMeshes {
	concDark := rl.NewColor(106, 108, 114, 0)
	concMain := rl.NewColor(148, 150, 154, 0)
	concTrim := rl.NewColor(124, 126, 132, 0)
	concCap := rl.NewColor(168, 170, 174, 0)
	rebarDark := rl.NewColor(58, 54, 52, 0)

	// Intact reinforced concrete defensive wall segment
	var hb MeshBuilder
	// Sloped base footing
	hb.AddTaperedBox(0, 0.0, 0.22, 0, 1.00, 1.00, 0.98, 0.78, concDark)
	// Main vertical concrete curtain wall
	hb.AddBox(0, 0.54, 0, 0.98, 0.68, 0.62, concMain)
	// Three structural vertical buttresses / pilasters (ends + center)
	for _, bx := range []float64{-0.42, 0.0, 0.42} {
		hb.AddBox(bx, 0.54, 0, 0.16, 0.76, 0.92, concTrim)
	}
	// Beveled top concrete coping cap
	hb.AddTaperedBox(0, 0.88, 1.00, 0, 1.00, 0.86, 0.96, 0.70, concCap)

	// Breached low rubble mound (HullWreck)
	var wb MeshBuilder
	wb.AddTaperedBox(0, 0.0, 0.22, 0, 0.96, 0.96, 0.56, 0.42, concDark)
	// Surviving broken wall stubs at both ends
	wb.AddBox(-0.42, 0.18, 0, 0.16, 0.36, 0.74, concTrim)
	wb.AddBox(0.42, 0.15, 0, 0.16, 0.30, 0.72, concTrim)
	// Fallen concrete chunks & exposed dark rebar across breach
	wb.AddBox(-0.10, 0.14, 0.08, 0.24, 0.18, 0.30, concMain)
	wb.AddBox(0.14, 0.12, -0.06, 0.22, 0.14, 0.28, concMain)
	wb.AddBox(0.02, 0.23, 0, 0.36, 0.05, 0.10, rebarDark)

	return ModelMeshes{
		HullIntact:     hb.Upload(),
		HullWreck:      wb.Upload(),
		StaticBuilding: true,
		NoTracks:       true,
	}
}

// --- 3. FENCE (unit-scaled X,Z in [-0.5, 0.5], Y in [0, 1.0]) ---

func buildFenceMeshes() ModelMeshes {
	postCol := rl.NewColor(92, 78, 62, 0)
	capCol := rl.NewColor(54, 58, 64, 0)
	railCol := rl.NewColor(132, 116, 94, 0)
	footCol := rl.NewColor(122, 124, 128, 0)

	// Intact low perimeter fence segment with end/center posts and horizontal rails
	var hb MeshBuilder
	for _, px := range []float64{-0.45, 0.0, 0.45} {
		// Concrete post footing
		hb.AddBox(px, 0.07, 0, 0.13, 0.14, 0.94, footCol)
		// Sturdy vertical steel/timber post
		hb.AddBox(px, 0.50, 0, 0.09, 0.88, 0.72, postCol)
		// Top steel post cap
		hb.AddBox(px, 0.97, 0, 0.11, 0.06, 0.78, capCol)
	}
	// Two sturdy horizontal rails spanning full length
	hb.AddBox(0, 0.36, 0, 0.96, 0.14, 0.44, railCol)
	hb.AddBox(0, 0.74, 0, 0.96, 0.14, 0.44, railCol)
	// Intermediate vertical brace pickets for crisp top-down silhouette
	for _, mx := range []float64{-0.225, 0.225} {
		hb.AddBox(mx, 0.54, 0, 0.055, 0.68, 0.34, railCol)
	}

	// Crushed/snapped fence stub wreck
	var wb MeshBuilder
	for _, px := range []float64{-0.45, 0.0, 0.45} {
		wb.AddBox(px, 0.10, 0, 0.12, 0.20, 0.84, footCol)
	}
	wb.AddBox(-0.18, 0.08, 0.12, 0.44, 0.10, 0.34, postCol)
	wb.AddBox(0.20, 0.09, -0.10, 0.42, 0.10, 0.34, railCol)

	return ModelMeshes{
		HullIntact:     hb.Upload(),
		HullWreck:      wb.Upload(),
		StaticBuilding: true,
		NoTracks:       true,
	}
}

// --- 4. TANK_TRAP (unit-scaled X,Z in [-0.5, 0.5], Y in [0, 1.0]) ---

func buildTankTrapMeshes() ModelMeshes {
	steelDark := rl.NewColor(56, 60, 66, 0)
	steelFlange := rl.NewColor(84, 88, 94, 0)
	rustDark := rl.NewColor(74, 62, 54, 0)
	rustFlange := rl.NewColor(104, 86, 72, 0)

	var m ModelMeshes
	m.Variants[0] = buildDragonsTooth()
	m.Variants[1] = buildCzechHedgehog(0.0, steelDark, steelFlange)
	m.Variants[2] = buildCzechHedgehog(0.55, rustDark, rustFlange)
	m.HullIntact = buildCzechHedgehog(0.0, steelDark, steelFlange) // distinct GPU upload
	m.HullWreck = buildTankTrapWreck()
	m.StaticBuilding = true
	m.NoTracks = true
	return m
}

// buildDragonsTooth builds a reinforced concrete dragon's tooth anti-tank pyramid in X,Z in [-0.5, 0.5], Y in [0, 1.0].
func buildDragonsTooth() rl.Mesh {
	concDark := rl.NewColor(102, 106, 112, 0)
	concMain := rl.NewColor(150, 152, 156, 0)
	concLight := rl.NewColor(172, 174, 178, 0)
	steelDark := rl.NewColor(58, 62, 68, 0)

	var mb MeshBuilder
	// Heavy concrete foundation plinth
	mb.AddBox(0, 0.07, 0, 0.96, 0.14, 0.96, concDark)
	// Chunky reinforced concrete truncated pyramid
	mb.AddTaperedBox(0, 0.14, 0.92, 0, 0.90, 0.90, 0.22, 0.22, concMain)
	// Chamfered apex cap
	mb.AddTaperedBox(0, 0.92, 1.00, 0, 0.22, 0.22, 0.10, 0.10, concLight)
	// Steel lifting eye collar at apex
	mb.AddBox(0, 0.96, 0, 0.16, 0.06, 0.06, steelDark)
	return mb.Upload()
}

// buildCzechHedgehog builds 3 mutually-orthogonal intersecting angled steel I-beams with a bolted
// center gusset plate, normalized cleanly inside X,Z in [-0.5, 0.5], Y in [0, 1.0].
func buildCzechHedgehog(rotYaw float64, webCol, flangeCol rl.Color) rl.Mesh {
	boltCol := rl.NewColor(112, 116, 122, 0)
	center := vec.V3(0, 0.50, 0)
	const beamLen = 1.18

	var mb MeshBuilder
	// Construct 3 mutually orthogonal unit beam axes whose sum points straight along +Y:
	// e_k = (sqrt(2/3)*cos(ang_k), 1/sqrt(3), sqrt(2/3)*sin(ang_k)) for k = 0, 1, 2
	hComp := math.Sqrt(2.0 / 3.0)
	yComp := 1.0 / math.Sqrt(3.0)
	var axes [3]vec.Vec3
	for k := 0; k < 3; k++ {
		ang := rotYaw + float64(k)*(2.0*math.Pi/3.0)
		axes[k] = vec.V3(hComp*math.Cos(ang), yComp, hComp*math.Sin(ang)).Norm()
	}

	// Emit each beam as a crisp steel I-beam (central web + 2 wider perpendicular flanges)
	for k := 0; k < 3; k++ {
		xAx := axes[k]
		yAx := axes[(k+1)%3]
		zAx := axes[(k+2)%3]
		// Central I-beam web
		mb.AddOrientedBox(center, xAx, yAx, zAx, beamLen, 0.13, 0.07, webCol)
		// Top & bottom flanges of the I-beam
		flangeOff := yAx.Scale(0.065)
		mb.AddOrientedBox(center.Add(flangeOff), xAx, yAx, zAx, beamLen, 0.04, 0.16, flangeCol)
		mb.AddOrientedBox(center.Sub(flangeOff), xAx, yAx, zAx, beamLen, 0.04, 0.16, flangeCol)

		// Ground anchor footpad at the lower leg tip (x = -beamLen*0.44)
		footPos := center.Sub(xAx.Scale(beamLen * 0.44))
		mb.AddBox(footPos.X, 0.05, footPos.Z, 0.18, 0.10, 0.18, webCol)
	}

	// Heavy bolted center gusset plate tying all 3 intersecting girders together
	mb.AddBox(0, 0.50, 0, 0.26, 0.26, 0.26, flangeCol)
	mb.AddBox(0, 0.50, 0, 0.30, 0.12, 0.12, boltCol)
	mb.AddBox(0, 0.50, 0, 0.12, 0.12, 0.30, boltCol)
	return mb.Upload()
}

func buildTankTrapWreck() rl.Mesh {
	steelDark := rl.NewColor(54, 56, 60, 0)
	concDark := rl.NewColor(98, 100, 104, 0)

	var mb MeshBuilder
	mb.AddTaperedBox(0, 0.0, 0.20, 0, 0.86, 0.86, 0.34, 0.34, concDark)
	mb.AddBox(0.04, 0.14, 0, 0.82, 0.10, 0.14, steelDark)
	mb.AddBox(-0.04, 0.18, 0.04, 0.14, 0.10, 0.78, steelDark)
	return mb.Upload()
}
