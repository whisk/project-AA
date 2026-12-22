package models

import rl "github.com/gen2brain/raylib-go/raylib"

// Thirteen non-residential commercial/industrial archetypes shared across all 3 structural stages:
//   0: Precast Concrete Office Block
//   1: Wide-Span Industrial Hangar
//   2: Sawtooth Factory Plant
//   3: Tall Commercial / Research Office Slab
//   4: Construction Yard / Concrete Gantry Frame
//   5: Checkpoint / Guard Booth / Utility Kiosk (very small footprint)
//   6: Long Logistics Warehouse / Freight Hall (elongated footprint)
//   7: L-Shaped Industrial Wing / Admin Complex (L-shaped courtyard footprint)
//   8: Cross-Shaped (+) Research / Command Facility (cruciform footprint)
//   9: Mega Logistics Distribution Hall (large 28u x 16u landmark)
//  10: Heavy Industrial Foundry / Steelworks (large 30u x 19u landmark with twin stacks)
//  11: Twin-Tower Commercial / Research Complex (large 24u x 22u high-rise landmark)
//  12: Courtyard Civic / Administrative Block (large 26u x 24u U-shaped landmark)
//
// Each archetype uses unit-normalized coordinates: X,Z in [-0.5, 0.5], Y in [0, 1.0],
// with literal per-vertex weathered concrete, oxidized steel, dark glass/interior, and green
// ivy/moss colors (alpha = 0) so building -> ruin -> foundation transitions stay seamless.

const NumBuildingArchetypes = 13

func init() {
	Register(Spec{
		Key:           "building",
		Title:         "Abandoned Industrial/Office Building",
		Category:      CategoryObstacle,
		DefaultRadius: 5.5,
		DefaultHeight: 9.0,
		Icon:          Icon2DSpec{HullW: 0.64, HullH: 0.56},
		Build:         func() ModelMeshes { return buildIndustrialStageMeshes(0) },
	})
	Register(Spec{
		Key:           "ruin",
		Title:         "Ruined Industrial/Office Structure",
		Category:      CategoryObstacle,
		DefaultRadius: 5.5,
		DefaultHeight: 7.0,
		Icon:          Icon2DSpec{HullW: 0.62, HullH: 0.54},
		Build:         func() ModelMeshes { return buildIndustrialStageMeshes(1) },
	})
	Register(Spec{
		Key:           "foundation",
		Title:         "Abandoned Concrete Foundation",
		Category:      CategoryObstacle,
		DefaultRadius: 5.5,
		DefaultHeight: 1.1,
		Icon:          Icon2DSpec{HullW: 0.62, HullH: 0.54},
		Build:         func() ModelMeshes { return buildIndustrialStageMeshes(2) },
	})
}

// BuildingPalette returns subtle architectural tint triples (kept for legacy callers).
func BuildingPalette(variant uint8) (wall [3]float32, roof [3]float32) {
	switch variant % 3 {
	case 0:
		return [3]float32{146.0 / 255.0, 152.0 / 255.0, 158.0 / 255.0},
			[3]float32{112.0 / 255.0, 118.0 / 255.0, 126.0 / 255.0}
	case 1:
		return [3]float32{164.0 / 255.0, 152.0 / 255.0, 134.0 / 255.0},
			[3]float32{126.0 / 255.0, 116.0 / 255.0, 102.0 / 255.0}
	default:
		return [3]float32{120.0 / 255.0, 130.0 / 255.0, 140.0 / 255.0},
			[3]float32{88.0 / 255.0, 96.0 / 255.0, 108.0 / 255.0}
	}
}

func buildIndustrialStageMeshes(stage int) ModelMeshes {
	var m ModelMeshes
	for v := 0; v < NumBuildingArchetypes; v++ {
		m.Variants[v] = buildIndustrialArchetype(v, stage)
	}
	m.HullIntact = buildIndustrialArchetype(0, stage)
	if stage < 2 {
		m.HullWreck = buildIndustrialArchetype(0, 2)
	}
	m.StaticBuilding = true
	m.NoTracks = true
	return m
}

// Shared weathered post-collapse industrial palette (literal RGB, alpha = 0).
var (
	colConcLight  = rl.NewColor(168, 166, 158, 0)
	colConcMid    = rl.NewColor(140, 138, 132, 0)
	colConcDark   = rl.NewColor(106, 105, 100, 0)
	colConcSlab   = rl.NewColor(84, 84, 80, 0)
	colRoofTar    = rl.NewColor(74, 76, 78, 0)
	colRoofMetal  = rl.NewColor(116, 122, 126, 0)
	colGlassDark  = rl.NewColor(42, 48, 54, 0)
	colRustSteel  = rl.NewColor(124, 68, 42, 0)
	colRustDark   = rl.NewColor(92, 52, 34, 0)
	colRubbleTone = rl.NewColor(126, 120, 110, 0)
	colIvyDark    = rl.NewColor(52, 92, 44, 0)
	colIvyLight   = rl.NewColor(74, 118, 56, 0)
	colMossPatch  = rl.NewColor(68, 106, 52, 0)
)

func buildIndustrialArchetype(archetype, stage int) rl.Mesh {
	var mb MeshBuilder
	switch archetype % NumBuildingArchetypes {
	case 0:
		addOfficeBlock(&mb, stage)
	case 1:
		addIndustrialHangar(&mb, stage)
	case 2:
		addSawtoothFactory(&mb, stage)
	case 3:
		addTallOfficeSlab(&mb, stage)
	case 4:
		addConstructionYard(&mb, stage)
	case 5:
		addGuardBooth(&mb, stage)
	case 6:
		addLongWarehouse(&mb, stage)
	case 7:
		addLShapedComplex(&mb, stage)
	case 8:
		addCrossShapedFacility(&mb, stage)
	case 9:
		addMegaLogisticsHall(&mb, stage)
	case 10:
		addHeavyFoundry(&mb, stage)
	case 11:
		addTwinTowerComplex(&mb, stage)
	default:
		addCourtyardCivicBlock(&mb, stage)
	}
	return mb.Upload()
}

// addIvyClump stamps small organic layered moss/ivy pads onto walls, ledges, or foundations.
func addIvyClump(mb *MeshBuilder, x, y, z, sx, sy, sz float64) {
	mb.AddBox(x, y, z, sx, sy, sz, colIvyDark)
	mb.AddBox(x+sx*0.18, y+sy*0.16, z-sz*0.12, sx*0.65, sy*0.62, sz*0.70, colIvyLight)
}

func addRubbleHeap(mb *MeshBuilder, x, z, baseW, baseD, h float64, col rl.Color) {
	mb.AddTaperedBox(x, 0.04, 0.04+h, z, baseW, baseD, baseW*0.34, baseD*0.34, col)
	mb.AddBox(x+baseW*0.14, 0.04+h*0.38, z-baseD*0.10, baseW*0.32, h*0.42, baseD*0.30, colConcDark)
}

// -------------------------------------------------------------------------
// Archetype 0: Precast Concrete Office Block (brutalist horizontal bands)
// -------------------------------------------------------------------------
func addOfficeBlock(mb *MeshBuilder, stage int) {
	// Concrete foundation plinth
	mb.AddBox(0, 0.04, 0, 0.98, 0.08, 0.98, colConcSlab)

	switch stage {
	case 0: // Standing abandoned office block
		// Dark recessed glass core slightly inset inside precast concrete floor slabs & corner piers
		mb.AddBox(0, 0.45, 0, 0.88, 0.80, 0.88, colGlassDark)
		// Horizontal precast floor spandrel bands (3 floors)
		for _, fy := range [4]float64{0.12, 0.36, 0.60, 0.84} {
			mb.AddBox(0, fy, 0, 0.94, 0.11, 0.94, colConcLight)
		}
		// Heavy vertical corner & mid concrete pilasters
		for _, sx := range [3]float64{-0.44, 0.0, 0.44} {
			for _, sz := range [2]float64{-0.44, 0.44} {
				mb.AddBox(sx, 0.48, sz, 0.11, 0.84, 0.11, colConcMid)
			}
		}
		// Recessed tar roof + concrete parapet + HVAC / stairwell penthouse
		mb.AddBox(0, 0.89, 0, 0.90, 0.04, 0.90, colRoofTar)
		mb.AddBox(-0.20, 0.96, -0.14, 0.32, 0.10, 0.28, colConcDark)
		mb.AddBox(0.20, 0.94, 0.18, 0.18, 0.06, 0.14, colRustSteel)
		// Reclaiming ivy climbing the SE corner & roof edge
		addIvyClump(mb, 0.44, 0.32, 0.36, 0.09, 0.52, 0.22)
		addIvyClump(mb, 0.32, 0.91, 0.36, 0.26, 0.06, 0.22)

	case 1: // Ruined office block (SE half collapsed, exposed floor slabs & debris)
		// Surviving NW half (2-3 stories)
		mb.AddBox(-0.22, 0.46, -0.22, 0.46, 0.82, 0.46, colGlassDark)
		for _, fy := range [3]float64{0.14, 0.42, 0.72} {
			mb.AddBox(-0.20, fy, -0.20, 0.52, 0.09, 0.52, colConcLight)
		}
		// Jagged surviving North & West perimeter walls
		mb.AddBox(0.18, 0.34, -0.44, 0.46, 0.60, 0.10, colConcMid)
		mb.AddBox(-0.44, 0.38, 0.16, 0.10, 0.68, 0.52, colConcMid)
		// Broken corner columns & exposed rusted rebar beams
		mb.AddBox(0.43, 0.22, 0.43, 0.11, 0.36, 0.11, colConcDark)
		mb.AddBox(0.10, 0.71, -0.18, 0.34, 0.05, 0.06, colRustSteel)
		// Collapsed masonry rubble + ivy overtaking the breach
		addRubbleHeap(mb, 0.18, 0.18, 0.52, 0.48, 0.32, colRubbleTone)
		addIvyClump(mb, -0.42, 0.28, 0.28, 0.10, 0.44, 0.26)
		addIvyClump(mb, 0.24, 0.24, 0.24, 0.22, 0.12, 0.20)

	default: // Stage 2: Concrete foundation / fundament only
		mb.AddBox(0, 0.14, 0, 0.96, 0.24, 0.96, colConcSlab)
		// Low broken perimeter foundation curbs
		mb.AddBox(0, 0.42, -0.44, 0.92, 0.36, 0.10, colConcMid)
		mb.AddBox(-0.44, 0.46, 0.0, 0.10, 0.44, 0.86, colConcDark)
		mb.AddBox(0.44, 0.32, -0.12, 0.10, 0.22, 0.52, colConcDark)
		mb.AddBox(-0.14, 0.30, 0.44, 0.54, 0.20, 0.10, colConcMid)
		// Interior column footings & grass/moss tufts
		for _, sx := range [2]float64{-0.18, 0.18} {
			mb.AddBox(sx, 0.34, 0.0, 0.12, 0.24, 0.12, colConcLight)
		}
		addRubbleHeap(mb, 0.18, 0.18, 0.36, 0.32, 0.34, colRubbleTone)
		addIvyClump(mb, -0.26, 0.28, 0.22, 0.32, 0.14, 0.26)
		addIvyClump(mb, 0.22, 0.28, -0.24, 0.24, 0.12, 0.22)
	}
}

// -------------------------------------------------------------------------
// Archetype 1: Wide-Span Industrial Hangar (arched vaulted roof & bay doors)
// -------------------------------------------------------------------------
func addIndustrialHangar(mb *MeshBuilder, stage int) {
	mb.AddBox(0, 0.04, 0, 0.98, 0.08, 0.98, colConcSlab)

	switch stage {
	case 0: // Standing weathered industrial hangar
		// Heavy side concrete walls with vertical buttress ribs along Z
		mb.AddBox(0, 0.30, -0.43, 0.94, 0.50, 0.11, colConcMid)
		mb.AddBox(0, 0.30, 0.43, 0.94, 0.50, 0.11, colConcMid)
		for _, bx := range [4]float64{-0.42, -0.14, 0.14, 0.42} {
			mb.AddBox(bx, 0.32, -0.46, 0.09, 0.54, 0.06, colConcDark)
			mb.AddBox(bx, 0.32, 0.46, 0.09, 0.54, 0.06, colConcDark)
		}
		// Dark recessed interior cargo bay core + end lintels
		mb.AddBox(0, 0.32, 0, 0.90, 0.52, 0.78, colGlassDark)
		mb.AddBox(-0.46, 0.48, 0, 0.06, 0.18, 0.86, colConcLight)
		mb.AddBox(0.46, 0.48, 0, 0.06, 0.18, 0.86, colConcLight)
		// Segmented vaulted corrugated hangar roof (3 stepped arch tiers + rust steel ribs)
		mb.AddTaperedBox(0, 0.54, 0.76, 0, 0.96, 0.90, 0.96, 0.64, colRoofMetal)
		mb.AddTaperedBox(0, 0.76, 0.94, 0, 0.96, 0.64, 0.96, 0.28, colConcMid)
		mb.AddBox(0, 0.96, 0, 0.96, 0.05, 0.28, colRustSteel)
		for _, rx := range [3]float64{-0.30, 0.0, 0.30} {
			mb.AddBox(rx, 0.78, 0, 0.05, 0.38, 0.72, colRustDark)
		}
		// Moss & ivy creeping along one buttress & roof eave
		addIvyClump(mb, -0.26, 0.56, 0.42, 0.34, 0.14, 0.10)
		addIvyClump(mb, 0.22, 0.20, -0.46, 0.28, 0.30, 0.08)

	case 1: // Ruined hangar (center roof caved in, exposed arched steel ribs & debris)
		// Surviving lower concrete side walls & buttresses
		mb.AddBox(-0.08, 0.28, -0.43, 0.80, 0.46, 0.11, colConcMid)
		mb.AddBox(0.06, 0.22, 0.43, 0.76, 0.34, 0.11, colConcDark)
		// Surviving West end roof shell
		mb.AddTaperedBox(-0.30, 0.50, 0.84, 0, 0.34, 0.88, 0.34, 0.44, colRoofMetal)
		// Exposed rusted structural roof ribs across the collapsed East half
		for _, rx := range [2]float64{0.04, 0.30} {
			mb.AddBox(rx, 0.54, -0.28, 0.06, 0.07, 0.42, colRustSteel)
			mb.AddBox(rx, 0.44, 0.22, 0.06, 0.07, 0.36, colRustDark)
		}
		addRubbleHeap(mb, 0.14, 0.04, 0.50, 0.56, 0.28, colRubbleTone)
		addIvyClump(mb, -0.24, 0.44, 0.42, 0.30, 0.22, 0.12)
		addIvyClump(mb, 0.28, 0.16, -0.34, 0.26, 0.14, 0.22)

	default: // Stage 2: Hangar slab, floor rails & buttress footings
		mb.AddBox(0, 0.13, 0, 0.96, 0.22, 0.96, colConcSlab)
		// Parallel recessed steel hangar floor tracks
		mb.AddBox(0, 0.26, -0.18, 0.90, 0.04, 0.06, colRustDark)
		mb.AddBox(0, 0.26, 0.18, 0.90, 0.04, 0.06, colRustDark)
		// Broken buttress curb stubs on both sides
		for _, bx := range [4]float64{-0.40, -0.12, 0.16, 0.40} {
			mb.AddBox(bx, 0.40, -0.43, 0.12, 0.36, 0.12, colConcMid)
			mb.AddBox(bx, 0.34, 0.43, 0.12, 0.26, 0.12, colConcDark)
		}
		addRubbleHeap(mb, -0.16, 0.02, 0.34, 0.34, 0.30, colRubbleTone)
		addIvyClump(mb, 0.20, 0.28, 0.26, 0.34, 0.14, 0.24)
		addIvyClump(mb, -0.24, 0.28, -0.26, 0.28, 0.14, 0.22)
	}
}

// -------------------------------------------------------------------------
// Archetype 2: Sawtooth Factory Plant (sawtooth skylight bays + exhaust stacks)
// -------------------------------------------------------------------------
func addSawtoothFactory(mb *MeshBuilder, stage int) {
	mb.AddBox(0, 0.04, 0, 0.98, 0.08, 0.98, colConcSlab)

	switch stage {
	case 0: // Standing abandoned factory hall
		// Heavy precast industrial hull + dark high clerestory windows
		mb.AddBox(0, 0.34, 0, 0.92, 0.56, 0.88, colConcMid)
		mb.AddBox(0, 0.46, 0, 0.94, 0.14, 0.72, colGlassDark)
		// Three iconic sawtooth factory roof ridges across X
		for _, rx := range [3]float64{-0.30, 0.0, 0.30} {
			mb.AddTaperedBox(rx, 0.62, 0.84, 0, 0.28, 0.86, 0.08, 0.86, colRoofMetal)
			mb.AddBox(rx-0.09, 0.72, 0, 0.04, 0.18, 0.84, colGlassDark)
		}
		// Twin weathered exhaust stacks on the North-East flank + loading dock canopy
		mb.AddCylinder(0.36, 0.60, 1.00, -0.34, 0.07, 0.055, 8, colRustSteel)
		mb.AddCylinder(0.20, 0.60, 0.94, -0.34, 0.065, 0.05, 8, colRustDark)
		mb.AddBox(-0.18, 0.24, 0.46, 0.46, 0.06, 0.09, colConcDark)
		// Overgrown ivy & moss on roof valley and South wall
		addIvyClump(mb, -0.36, 0.26, 0.44, 0.24, 0.40, 0.08)
		addIvyClump(mb, 0.06, 0.66, 0.34, 0.28, 0.08, 0.20)

	case 1: // Ruined factory plant (half sawtooth roof collapsed, one stack snapped)
		// Surviving West industrial bay + one sawtooth ridge
		mb.AddBox(-0.24, 0.36, 0, 0.44, 0.60, 0.86, colConcMid)
		mb.AddTaperedBox(-0.26, 0.66, 0.86, 0, 0.32, 0.84, 0.10, 0.84, colRoofMetal)
		// Broken East walls + snapped smokestack stub + intact twin stack
		mb.AddBox(0.22, 0.24, -0.42, 0.46, 0.38, 0.10, colConcDark)
		mb.AddBox(0.42, 0.22, 0.04, 0.10, 0.34, 0.78, colConcDark)
		mb.AddCylinder(0.36, 0.36, 0.96, -0.34, 0.07, 0.055, 8, colRustSteel)
		mb.AddCylinder(0.20, 0.36, 0.56, -0.34, 0.065, 0.06, 8, colRustDark)
		// Fallen girder & rubble mound inside East bay
		mb.AddBox(0.18, 0.34, 0.04, 0.44, 0.06, 0.06, colRustSteel)
		addRubbleHeap(mb, 0.18, 0.14, 0.46, 0.52, 0.30, colRubbleTone)
		addIvyClump(mb, -0.44, 0.28, 0.20, 0.09, 0.42, 0.32)
		addIvyClump(mb, 0.24, 0.22, 0.30, 0.24, 0.12, 0.22)

	default: // Stage 2: Factory concrete foundation + machine pit & silo rings
		mb.AddBox(0, 0.13, 0, 0.96, 0.22, 0.96, colConcSlab)
		mb.AddBox(-0.20, 0.28, 0.0, 0.36, 0.12, 0.66, colConcDark)
		mb.AddCylinder(0.34, 0.20, 0.58, -0.32, 0.11, 0.09, 8, colConcMid)
		mb.AddBox(0.0, 0.38, -0.43, 0.86, 0.30, 0.10, colConcMid)
		mb.AddBox(-0.43, 0.36, 0.08, 0.10, 0.28, 0.72, colConcDark)
		addRubbleHeap(mb, 0.16, 0.14, 0.38, 0.36, 0.34, colRubbleTone)
		addIvyClump(mb, -0.24, 0.36, 0.16, 0.30, 0.12, 0.28)
	}
}

// -------------------------------------------------------------------------
// Archetype 3: Tall Commercial / Research Office Slab (vertical concrete fins)
// -------------------------------------------------------------------------
func addTallOfficeSlab(mb *MeshBuilder, stage int) {
	mb.AddBox(0, 0.04, 0, 0.98, 0.08, 0.98, colConcSlab)

	switch stage {
	case 0: // Tall standing commercial/admin tower
		// Wide ground-floor concrete podium
		mb.AddBox(0, 0.18, 0, 0.94, 0.26, 0.94, colConcMid)
		// Taller setback glass-and-concrete main shaft
		mb.AddBox(0, 0.56, 0, 0.78, 0.64, 0.78, colGlassDark)
		// Dense vertical modernist concrete window mullions
		for _, p := range [4]float64{-0.36, -0.12, 0.12, 0.36} {
			mb.AddBox(p, 0.58, -0.39, 0.08, 0.66, 0.06, colConcLight)
			mb.AddBox(p, 0.58, 0.39, 0.08, 0.66, 0.06, colConcLight)
			mb.AddBox(-0.39, 0.58, p, 0.06, 0.66, 0.08, colConcMid)
			mb.AddBox(0.39, 0.58, p, 0.06, 0.66, 0.08, colConcMid)
		}
		// Roof cornice + setback mechanical crown + rusted mast stub
		mb.AddBox(0, 0.89, 0, 0.84, 0.06, 0.84, colConcLight)
		mb.AddBox(0, 0.95, 0, 0.46, 0.09, 0.44, colConcDark)
		mb.AddCylinder(0.10, 0.96, 1.04, -0.08, 0.025, 0.015, 6, colRustSteel)
		// Overgrowth along podium terrace
		addIvyClump(mb, 0.40, 0.33, 0.38, 0.22, 0.12, 0.22)
		addIvyClump(mb, -0.40, 0.33, -0.34, 0.20, 0.10, 0.26)

	case 1: // Ruined office tower (sheared diagonally, exposed elevator core)
		// Surviving podium base
		mb.AddBox(0, 0.16, 0, 0.92, 0.22, 0.92, colConcDark)
		// Tall surviving central elevator/stairwell concrete core
		mb.AddBox(-0.14, 0.52, -0.14, 0.34, 0.86, 0.34, colConcMid)
		// Jagged surviving floor plates jutting from core
		mb.AddBox(0.06, 0.44, -0.10, 0.54, 0.07, 0.52, colConcLight)
		mb.AddBox(-0.08, 0.68, -0.16, 0.46, 0.07, 0.42, colConcLight)
		// Broken vertical facade fins on North/West
		mb.AddBox(-0.38, 0.46, 0.12, 0.08, 0.66, 0.34, colConcLight)
		mb.AddBox(0.22, 0.34, -0.38, 0.30, 0.42, 0.08, colConcMid)
		// Heavy collapsed tower debris + lush overgrowth
		addRubbleHeap(mb, 0.20, 0.20, 0.54, 0.54, 0.34, colRubbleTone)
		addIvyClump(mb, -0.34, 0.32, 0.26, 0.24, 0.26, 0.22)
		addIvyClump(mb, 0.16, 0.48, -0.08, 0.22, 0.08, 0.20)

	default: // Stage 2: Office podium foundation & central elevator shaft curb
		mb.AddBox(0, 0.13, 0, 0.96, 0.22, 0.96, colConcSlab)
		// Central elevator core concrete wall stub
		mb.AddBox(-0.12, 0.42, -0.12, 0.34, 0.46, 0.34, colConcMid)
		mb.AddBox(-0.12, 0.46, -0.12, 0.22, 0.40, 0.22, colGlassDark)
		// Perimeter pillar stubs
		for _, sx := range [2]float64{-0.42, 0.42} {
			for _, sz := range [2]float64{-0.42, 0.42} {
				mb.AddBox(sx, 0.36, sz, 0.12, 0.30, 0.12, colConcLight)
			}
		}
		addRubbleHeap(mb, 0.22, 0.22, 0.38, 0.36, 0.34, colRubbleTone)
		addIvyClump(mb, -0.26, 0.28, 0.28, 0.30, 0.14, 0.24)
	}
}

// -------------------------------------------------------------------------
// Archetype 4: Construction Yard / Reinforced Concrete Gantry Frame
// -------------------------------------------------------------------------
func addConstructionYard(mb *MeshBuilder, stage int) {
	mb.AddBox(0, 0.04, 0, 0.98, 0.08, 0.98, colConcSlab)

	switch stage {
	case 0: // Abandoned construction yard / precast structural frame + overhead crane gantry
		// 6 tall reinforced concrete structural columns
		for _, sx := range [3]float64{-0.42, 0.0, 0.42} {
			for _, sz := range [2]float64{-0.40, 0.40} {
				mb.AddBox(sx, 0.46, sz, 0.12, 0.84, 0.12, colConcLight)
			}
		}
		// Partial unfinished precast floor slab (half covered, half open bay)
		mb.AddBox(-0.21, 0.46, 0, 0.46, 0.08, 0.84, colConcMid)
		// Lower concrete retaining/storage bays along West & North
		mb.AddBox(-0.42, 0.24, 0, 0.10, 0.36, 0.74, colConcDark)
		mb.AddBox(0, 0.22, -0.40, 0.78, 0.32, 0.10, colConcMid)
		// Heavy rusted overhead gantry rails & cross-bridge crane beam
		mb.AddBox(0, 0.86, -0.40, 0.92, 0.09, 0.09, colRustSteel)
		mb.AddBox(0, 0.86, 0.40, 0.92, 0.09, 0.09, colRustSteel)
		mb.AddBox(0.16, 0.93, 0, 0.14, 0.10, 0.88, colRustDark)
		// Stacked precast concrete blocks on the yard floor + weeds
		mb.AddBox(0.22, 0.16, 0.08, 0.24, 0.16, 0.32, colConcLight)
		addIvyClump(mb, -0.34, 0.18, 0.30, 0.24, 0.24, 0.20)
		addIvyClump(mb, 0.28, 0.14, -0.26, 0.24, 0.14, 0.22)

	case 1: // Collapsed construction yard (gantry snapped, columns sheared, slabs tumbled)
		// Surviving columns at uneven sheared heights
		mb.AddBox(-0.42, 0.44, -0.40, 0.12, 0.80, 0.12, colConcLight)
		mb.AddBox(0.00, 0.38, -0.40, 0.12, 0.68, 0.12, colConcMid)
		mb.AddBox(-0.42, 0.32, 0.40, 0.12, 0.56, 0.12, colConcDark)
		mb.AddBox(0.42, 0.20, 0.40, 0.12, 0.32, 0.12, colConcDark)
		// Collapsed tilted gantry steel beam + half retaining wall
		mb.AddBox(-0.20, 0.72, -0.40, 0.48, 0.08, 0.08, colRustSteel)
		mb.AddBox(0.14, 0.22, -0.06, 0.56, 0.08, 0.09, colRustDark)
		mb.AddBox(-0.42, 0.20, -0.08, 0.10, 0.28, 0.62, colConcDark)
		addRubbleHeap(mb, 0.12, 0.12, 0.54, 0.50, 0.30, colRubbleTone)
		addIvyClump(mb, -0.30, 0.18, 0.28, 0.30, 0.18, 0.24)
		addIvyClump(mb, 0.26, 0.18, -0.22, 0.24, 0.16, 0.24)

	default: // Stage 2: Construction yard column footings & slab pit
		mb.AddBox(0, 0.12, 0, 0.96, 0.20, 0.96, colConcSlab)
		for _, sx := range [3]float64{-0.40, 0.0, 0.40} {
			for _, sz := range [2]float64{-0.38, 0.38} {
				mb.AddBox(sx, 0.36, sz, 0.14, 0.34, 0.14, colConcMid)
			}
		}
		mb.AddBox(0.06, 0.26, 0.04, 0.46, 0.08, 0.10, colRustDark)
		addRubbleHeap(mb, -0.18, 0.06, 0.34, 0.32, 0.30, colRubbleTone)
		addIvyClump(mb, 0.22, 0.26, 0.16, 0.30, 0.14, 0.26)
		addIvyClump(mb, -0.20, 0.26, -0.20, 0.26, 0.14, 0.22)
	}
}

// -------------------------------------------------------------------------
// Archetype 5: Checkpoint / Guard Booth / Utility Kiosk (very small footprint)
// -------------------------------------------------------------------------
func addGuardBooth(mb *MeshBuilder, stage int) {
	mb.AddBox(0, 0.05, 0, 0.96, 0.10, 0.96, colConcSlab)

	switch stage {
	case 0: // Compact concrete security kiosk with cantilevered visor roof & wrap-around glass
		mb.AddBox(0, 0.28, 0, 0.78, 0.38, 0.76, colConcMid)
		mb.AddBox(0, 0.60, 0, 0.80, 0.26, 0.78, colGlassDark)
		// Corner steel mullions
		for _, sx := range [2]float64{-0.38, 0.38} {
			for _, sz := range [2]float64{-0.37, 0.37} {
				mb.AddBox(sx, 0.60, sz, 0.09, 0.28, 0.09, colConcLight)
			}
		}
		// Overhanging flat concrete visor roof + rusted roof vent & short aerial
		mb.AddBox(0.04, 0.80, 0, 0.98, 0.14, 0.96, colConcLight)
		mb.AddBox(0.04, 0.88, 0, 0.86, 0.04, 0.84, colRoofTar)
		mb.AddBox(-0.14, 0.94, -0.10, 0.22, 0.10, 0.22, colRustSteel)
		mb.AddCylinder(0.20, 0.86, 1.04, 0.16, 0.025, 0.015, 6, colRustDark)
		addIvyClump(mb, -0.38, 0.26, 0.34, 0.20, 0.28, 0.18)

	case 1: // Smashed guard booth (visor roof collapsed diagonally, shattered walls)
		mb.AddBox(-0.22, 0.34, -0.14, 0.38, 0.50, 0.44, colConcMid)
		mb.AddBox(0.28, 0.20, 0.20, 0.26, 0.24, 0.32, colConcDark)
		mb.AddBox(-0.14, 0.62, -0.12, 0.56, 0.10, 0.54, colConcLight)
		addRubbleHeap(mb, 0.18, 0.14, 0.46, 0.44, 0.34, colRubbleTone)
		addIvyClump(mb, -0.34, 0.26, 0.24, 0.26, 0.20, 0.22)

	default: // Stage 2: Small booth concrete slab pad
		mb.AddBox(0, 0.16, 0, 0.92, 0.26, 0.92, colConcSlab)
		mb.AddBox(-0.34, 0.38, -0.32, 0.18, 0.28, 0.22, colConcMid)
		addRubbleHeap(mb, 0.12, 0.10, 0.42, 0.38, 0.30, colRubbleTone)
		addIvyClump(mb, -0.18, 0.32, 0.22, 0.34, 0.16, 0.28)
	}
}

// -------------------------------------------------------------------------
// Archetype 6: Long Logistics Warehouse / Freight Hall (elongated footprint)
// -------------------------------------------------------------------------
func addLongWarehouse(mb *MeshBuilder, stage int) {
	mb.AddBox(0, 0.04, 0, 0.99, 0.08, 0.96, colConcSlab)

	switch stage {
	case 0: // Long industrial freight depot with 3 recessed loading bays & corrugated roof
		mb.AddBox(0, 0.42, 0, 0.94, 0.70, 0.84, colConcMid)
		// 3 recessed dark freight shutter bays along front (+Z) & rear (-Z)
		for _, bx := range [3]float64{-0.30, 0.0, 0.30} {
			mb.AddBox(bx, 0.28, 0.41, 0.20, 0.42, 0.06, colGlassDark)
			mb.AddBox(bx, 0.54, 0.43, 0.24, 0.07, 0.10, colRustSteel) // loading canopy hood
			mb.AddBox(bx, 0.28, -0.41, 0.18, 0.38, 0.06, colConcDark)
		}
		// Structural precast pilasters between bays
		for _, px := range [4]float64{-0.46, -0.15, 0.15, 0.46} {
			mb.AddBox(px, 0.42, 0, 0.05, 0.74, 0.90, colConcLight)
		}
		// Shallow pitched corrugated weathered metal roof + ridge exhaust vents
		mb.AddTaperedBox(0, 0.76, 0.94, 0, 0.96, 0.88, 0.94, 0.28, colRoofMetal)
		mb.AddBox(0, 0.95, 0, 0.86, 0.05, 0.16, colRustSteel)
		for _, vx := range [3]float64{-0.28, 0.0, 0.28} {
			mb.AddBox(vx, 0.99, 0, 0.08, 0.08, 0.12, colConcDark)
		}
		addIvyClump(mb, -0.46, 0.22, 0.36, 0.14, 0.34, 0.18)
		addIvyClump(mb, 0.44, 0.20, -0.36, 0.16, 0.28, 0.18)

	case 1: // Ruined warehouse (middle roof section caved in, exposed rusted steel trusses)
		// Left & right surviving end bays
		mb.AddBox(-0.34, 0.40, 0, 0.26, 0.66, 0.84, colConcMid)
		mb.AddBox(0.36, 0.34, 0, 0.22, 0.54, 0.84, colConcDark)
		mb.AddTaperedBox(-0.34, 0.72, 0.88, 0, 0.28, 0.86, 0.26, 0.30, colRoofMetal)
		// Broken perimeter walls along middle bay + exposed rusted roof trusses
		mb.AddBox(0.02, 0.24, -0.39, 0.48, 0.34, 0.08, colConcLight)
		mb.AddBox(0.02, 0.18, 0.39, 0.44, 0.22, 0.08, colConcMid)
		for _, tx := range [3]float64{-0.12, 0.04, 0.18} {
			mb.AddBox(tx, 0.64, 0, 0.04, 0.07, 0.82, colRustSteel)
		}
		addRubbleHeap(mb, 0.02, 0.04, 0.44, 0.58, 0.32, colRubbleTone)
		addIvyClump(mb, -0.18, 0.22, 0.34, 0.22, 0.22, 0.18)
		addIvyClump(mb, 0.20, 0.22, -0.32, 0.22, 0.24, 0.18)

	default: // Stage 2: Long strip concrete foundation + loading dock lip
		mb.AddBox(0, 0.12, 0, 0.98, 0.20, 0.90, colConcSlab)
		mb.AddBox(0, 0.26, -0.40, 0.96, 0.22, 0.10, colConcMid)
		mb.AddBox(0, 0.24, 0.40, 0.96, 0.18, 0.10, colConcDark)
		for _, px := range [4]float64{-0.42, -0.14, 0.14, 0.42} {
			mb.AddBox(px, 0.30, 0, 0.06, 0.24, 0.82, colConcLight)
		}
		addRubbleHeap(mb, -0.10, 0.04, 0.34, 0.42, 0.28, colRubbleTone)
		addIvyClump(mb, 0.24, 0.24, 0.14, 0.28, 0.14, 0.32)
		addIvyClump(mb, -0.30, 0.24, -0.14, 0.22, 0.14, 0.28)
	}
}

// -------------------------------------------------------------------------
// Archetype 7: L-Shaped Industrial Wing / Administration Complex
// -------------------------------------------------------------------------
func addLShapedComplex(mb *MeshBuilder, stage int) {
	// L-shaped plinth leaving the (+X, +Z) quadrant open as an inner corner courtyard!
	mb.AddBox(-0.22, 0.04, 0, 0.52, 0.08, 0.96, colConcSlab)
	mb.AddBox(0.22, 0.04, -0.24, 0.48, 0.08, 0.48, colConcSlab)

	switch stage {
	case 0: // Clean L-shaped two-wing concrete office/industrial facility
		// West long wing (-X half, full Z)
		mb.AddBox(-0.22, 0.46, 0, 0.46, 0.80, 0.90, colConcMid)
		mb.AddBox(-0.22, 0.58, 0, 0.48, 0.12, 0.80, colGlassDark)
		mb.AddBox(-0.22, 0.30, 0, 0.48, 0.12, 0.80, colGlassDark)
		mb.AddBox(-0.22, 0.88, 0, 0.48, 0.07, 0.92, colConcLight)
		mb.AddBox(-0.22, 0.92, 0, 0.38, 0.04, 0.82, colRoofTar)

		// North-East perpendicular wing (+X half, -Z half)
		mb.AddBox(0.22, 0.38, -0.24, 0.46, 0.64, 0.44, colConcLight)
		mb.AddBox(0.22, 0.44, -0.24, 0.42, 0.12, 0.46, colGlassDark)
		mb.AddBox(0.22, 0.72, -0.24, 0.48, 0.06, 0.46, colConcMid)
		mb.AddBox(0.22, 0.76, -0.24, 0.38, 0.04, 0.36, colRoofTar)

		// Rooftop mechanical unit + corner ivy & courtyard scrub in (+X, +Z) recess
		mb.AddBox(-0.24, 0.97, -0.22, 0.22, 0.10, 0.24, colConcDark)
		mb.AddBox(0.22, 0.82, -0.24, 0.18, 0.09, 0.18, colRustSteel)
		addIvyClump(mb, 0.04, 0.18, 0.04, 0.22, 0.26, 0.22)
		addIvyClump(mb, 0.24, 0.09, 0.24, 0.34, 0.14, 0.34) // green reclaimed corner courtyard!

	case 1: // Ruined L-shaped complex (NE wing shattered, West wing half-collapsed)
		// Surviving West wing core
		mb.AddBox(-0.22, 0.42, -0.14, 0.46, 0.72, 0.56, colConcMid)
		mb.AddBox(-0.22, 0.80, -0.16, 0.44, 0.06, 0.46, colRoofTar)
		// Broken Southern end of West wing
		mb.AddBox(-0.38, 0.26, 0.28, 0.10, 0.38, 0.32, colConcLight)
		// Half-collapsed NE wing walls + rusted beams
		mb.AddBox(0.22, 0.24, -0.42, 0.44, 0.36, 0.08, colConcLight)
		mb.AddBox(0.42, 0.20, -0.24, 0.08, 0.28, 0.36, colConcDark)
		mb.AddBox(0.18, 0.34, -0.24, 0.38, 0.06, 0.08, colRustSteel)
		addRubbleHeap(mb, 0.20, -0.18, 0.38, 0.36, 0.32, colRubbleTone)
		addRubbleHeap(mb, -0.18, 0.26, 0.36, 0.32, 0.28, colRubbleTone)
		addIvyClump(mb, 0.20, 0.12, 0.20, 0.36, 0.18, 0.36)
		addIvyClump(mb, -0.02, 0.28, -0.02, 0.20, 0.28, 0.20)

	default: // Stage 2: Crisp L-shaped concrete foundation slab
		mb.AddBox(-0.22, 0.13, 0, 0.50, 0.22, 0.94, colConcSlab)
		mb.AddBox(0.22, 0.13, -0.24, 0.46, 0.22, 0.46, colConcSlab)
		mb.AddBox(-0.42, 0.32, 0, 0.08, 0.26, 0.88, colConcMid)
		mb.AddBox(0.02, 0.30, -0.43, 0.82, 0.22, 0.08, colConcLight)
		addRubbleHeap(mb, -0.20, 0.16, 0.32, 0.32, 0.30, colRubbleTone)
		addIvyClump(mb, 0.22, 0.14, 0.22, 0.38, 0.14, 0.38)
		addIvyClump(mb, 0.18, 0.28, -0.22, 0.24, 0.14, 0.24)
	}
}

// -------------------------------------------------------------------------
// Archetype 8: Cross-Shaped (+) Research / Command Facility (cruciform)
// -------------------------------------------------------------------------
func addCrossShapedFacility(mb *MeshBuilder, stage int) {
	// Cruciform foundation arms leaving all 4 diagonal corners open!
	mb.AddBox(0, 0.04, 0, 0.96, 0.08, 0.44, colConcSlab)
	mb.AddBox(0, 0.04, 0, 0.44, 0.08, 0.96, colConcSlab)

	switch stage {
	case 0: // Brutalist cruciform command/research facility with central upper core
		// East-West cross arm
		mb.AddBox(0, 0.38, 0, 0.92, 0.64, 0.38, colConcMid)
		mb.AddBox(0, 0.46, 0, 0.94, 0.12, 0.30, colGlassDark)
		mb.AddBox(0, 0.72, 0, 0.94, 0.06, 0.40, colConcLight)
		// North-South cross arm
		mb.AddBox(0, 0.38, 0, 0.38, 0.64, 0.92, colConcMid)
		mb.AddBox(0, 0.46, 0, 0.30, 0.12, 0.94, colGlassDark)
		mb.AddBox(0, 0.72, 0, 0.40, 0.06, 0.94, colConcLight)
		// Central elevated hexagonal/square command penthouse + dish stub
		mb.AddBox(0, 0.84, 0, 0.44, 0.22, 0.44, colConcDark)
		mb.AddBox(0, 0.96, 0, 0.36, 0.05, 0.36, colRoofTar)
		mb.AddCylinder(0, 0.96, 1.04, 0, 0.08, 0.04, 8, colRustSteel)
		// Reclaimed moss/ivy in the 4 recessed corner alcoves
		addIvyClump(mb, 0.30, 0.10, 0.30, 0.22, 0.16, 0.22)
		addIvyClump(mb, -0.30, 0.10, -0.30, 0.22, 0.16, 0.22)

	case 1: // Ruined cross facility (central core breached, 2 arms partially collapsed)
		// Surviving central core & West/North arms
		mb.AddBox(0, 0.46, 0, 0.42, 0.78, 0.42, colConcDark)
		mb.AddBox(-0.26, 0.36, 0, 0.40, 0.58, 0.38, colConcMid)
		mb.AddBox(0, 0.34, -0.26, 0.38, 0.54, 0.40, colConcLight)
		// Collapsed East & South arm stubs + exposed steel
		mb.AddBox(0.30, 0.18, 0, 0.32, 0.24, 0.36, colConcDark)
		mb.AddBox(0, 0.18, 0.30, 0.36, 0.24, 0.32, colConcDark)
		mb.AddBox(0.18, 0.52, 0.04, 0.32, 0.06, 0.07, colRustSteel)
		addRubbleHeap(mb, 0.24, 0.16, 0.36, 0.36, 0.32, colRubbleTone)
		addIvyClump(mb, -0.28, 0.14, 0.28, 0.26, 0.20, 0.26)
		addIvyClump(mb, 0.26, 0.14, -0.28, 0.26, 0.18, 0.26)

	default: // Stage 2: Crisp cross-shaped (+) concrete foundation
		mb.AddBox(0, 0.13, 0, 0.94, 0.22, 0.42, colConcSlab)
		mb.AddBox(0, 0.13, 0, 0.42, 0.22, 0.94, colConcSlab)
		mb.AddBox(0, 0.34, 0, 0.36, 0.28, 0.36, colConcMid)
		addRubbleHeap(mb, 0.18, -0.06, 0.30, 0.28, 0.28, colRubbleTone)
		addIvyClump(mb, -0.26, 0.18, 0.26, 0.26, 0.14, 0.26)
		addIvyClump(mb, 0.26, 0.18, 0.26, 0.26, 0.14, 0.26)
	}
}

// -------------------------------------------------------------------------
// Archetype 9: Mega Logistics Distribution Hall (large 28u x 16u landmark)
// -------------------------------------------------------------------------
func addMegaLogisticsHall(mb *MeshBuilder, stage int) {
	mb.AddBox(0, 0.04, 0, 0.98, 0.08, 0.98, colConcSlab)

	switch stage {
	case 0:
		// Twin-span freight depot with recessed loading docks along both long sides
		mb.AddBox(0, 0.40, 0, 0.94, 0.68, 0.84, colConcMid)
		// Loading dock bays along north/south facades
		for _, sx := range []float64{-0.36, -0.18, 0.0, 0.18, 0.36} {
			mb.AddBox(sx, 0.26, 0.44, 0.10, 0.36, 0.06, colGlassDark)
			mb.AddBox(sx, 0.26, -0.44, 0.10, 0.36, 0.06, colGlassDark)
		}
		// Double-pitched ribbed metal roof + central clerestory spine + rooftop HVAC banks
		mb.AddBox(0, 0.78, -0.20, 0.92, 0.12, 0.36, colRoofMetal)
		mb.AddBox(0, 0.78, +0.20, 0.92, 0.12, 0.36, colRoofMetal)
		mb.AddBox(0, 0.88, 0, 0.88, 0.14, 0.18, colConcLight)
		for _, sx := range []float64{-0.30, 0.0, 0.30} {
			mb.AddBox(sx, 0.95, 0, 0.12, 0.08, 0.26, colRustSteel)
		}
		// End dispatch office mezzanine
		mb.AddBox(-0.40, 0.56, 0, 0.16, 0.78, 0.88, colConcLight)
		addIvyClump(mb, 0.44, 0.28, 0.38, 0.10, 0.42, 0.18)

	case 1:
		mb.AddBox(-0.22, 0.38, 0, 0.50, 0.64, 0.82, colConcMid)
		mb.AddBox(-0.22, 0.74, -0.18, 0.48, 0.10, 0.36, colRoofMetal)
		mb.AddBox(0.28, 0.20, -0.38, 0.40, 0.32, 0.08, colConcLight)
		mb.AddBox(0.24, 0.42, 0.10, 0.42, 0.06, 0.08, colRustSteel)
		addRubbleHeap(mb, 0.22, 0.08, 0.46, 0.56, 0.32, colRubbleTone)
		addIvyClump(mb, 0.30, 0.18, -0.24, 0.24, 0.20, 0.24)

	default:
		mb.AddBox(0, 0.14, 0, 0.96, 0.22, 0.92, colConcSlab)
		for _, sx := range []float64{-0.36, -0.12, 0.12, 0.36} {
			mb.AddBox(sx, 0.34, -0.38, 0.08, 0.26, 0.08, colConcMid)
			mb.AddBox(sx, 0.34, +0.38, 0.08, 0.26, 0.08, colConcMid)
		}
		addRubbleHeap(mb, 0.12, 0.06, 0.40, 0.42, 0.28, colRubbleTone)
		addIvyClump(mb, -0.28, 0.22, 0.26, 0.24, 0.14, 0.24)
	}
}

// -------------------------------------------------------------------------
// Archetype 10: Heavy Industrial Foundry / Steelworks (large 30u x 19u landmark)
// -------------------------------------------------------------------------
func addHeavyFoundry(mb *MeshBuilder, stage int) {
	mb.AddBox(0, 0.04, 0, 0.98, 0.08, 0.98, colConcSlab)

	switch stage {
	case 0:
		// Massive main furnace hall + stepped side rolling-mill nave
		mb.AddBox(-0.08, 0.38, -0.06, 0.76, 0.66, 0.72, colConcDark)
		mb.AddBox(0.32, 0.28, 0.14, 0.30, 0.46, 0.64, colConcMid)
		// Sawtooth / monitor roof ridges with dark industrial clerestory glazing
		for _, sx := range []float64{-0.32, -0.08, 0.16} {
			mb.AddBox(sx, 0.76, -0.06, 0.18, 0.16, 0.68, colRoofMetal)
			mb.AddBox(sx+0.06, 0.76, -0.06, 0.06, 0.12, 0.66, colGlassDark)
		}
		// Twin tall industrial blast stacks + overhead slag/coal hopper
		mb.AddCylinder(-0.34, 0.30, 1.00, 0.36, 0.075, 0.055, 10, colRustSteel)
		mb.AddCylinder(-0.14, 0.30, 0.96, 0.36, 0.075, 0.055, 10, colRustDark)
		mb.AddBox(0.32, 0.56, 0.14, 0.24, 0.14, 0.52, colRustSteel)
		addIvyClump(mb, -0.44, 0.22, -0.38, 0.12, 0.34, 0.20)

	case 1:
		mb.AddBox(-0.18, 0.36, -0.10, 0.52, 0.60, 0.64, colConcDark)
		mb.AddCylinder(-0.34, 0.25, 0.72, 0.36, 0.075, 0.060, 10, colRustSteel)
		mb.AddBox(0.28, 0.20, 0.16, 0.32, 0.30, 0.52, colConcMid)
		addRubbleHeap(mb, 0.18, -0.12, 0.44, 0.44, 0.34, colRubbleTone)
		addIvyClump(mb, 0.24, 0.16, 0.28, 0.24, 0.20, 0.24)

	default:
		mb.AddBox(0, 0.14, 0, 0.96, 0.22, 0.92, colConcSlab)
		mb.AddBox(-0.22, 0.30, -0.12, 0.42, 0.24, 0.48, colConcDark)
		mb.AddCylinder(-0.34, 0.18, 0.42, 0.36, 0.08, 0.07, 10, colRustDark)
		addRubbleHeap(mb, 0.16, 0.08, 0.42, 0.40, 0.30, colRubbleTone)
	}
}

// -------------------------------------------------------------------------
// Archetype 11: Twin-Tower Commercial / Research Complex (large 24u x 22u high-rise)
// -------------------------------------------------------------------------
func addTwinTowerComplex(mb *MeshBuilder, stage int) {
	mb.AddBox(0, 0.04, 0, 0.98, 0.08, 0.98, colConcSlab)

	switch stage {
	case 0:
		// Shared 2-story brutalist concrete podium uniting twin offset high-rise towers
		mb.AddBox(0, 0.18, 0, 0.92, 0.24, 0.92, colConcMid)
		mb.AddBox(0, 0.24, 0, 0.94, 0.06, 0.94, colConcLight)
		// West taller tower
		mb.AddBox(-0.24, 0.60, -0.06, 0.38, 0.72, 0.68, colGlassDark)
		for _, fy := range []float64{0.34, 0.52, 0.70, 0.88} {
			mb.AddBox(-0.24, fy, -0.06, 0.42, 0.07, 0.72, colConcLight)
		}
		mb.AddBox(-0.24, 0.96, -0.06, 0.34, 0.06, 0.60, colRoofTar)
		// East slightly stepped companion tower + skybridge link
		mb.AddBox(0.24, 0.52, 0.08, 0.38, 0.56, 0.64, colGlassDark)
		for _, fy := range []float64{0.34, 0.52, 0.70} {
			mb.AddBox(0.24, fy, 0.08, 0.42, 0.07, 0.68, colConcLight)
		}
		mb.AddBox(0.24, 0.80, 0.08, 0.34, 0.05, 0.56, colRoofTar)
		// Elevated skybridge connecting both towers!
		mb.AddBox(0.0, 0.56, 0.0, 0.18, 0.12, 0.24, colConcMid)
		addIvyClump(mb, 0.38, 0.22, -0.36, 0.18, 0.24, 0.18)

	case 1:
		mb.AddBox(0, 0.16, 0, 0.92, 0.20, 0.90, colConcMid)
		// Surviving west tower core (top collapsed)
		mb.AddBox(-0.24, 0.48, -0.06, 0.38, 0.52, 0.64, colGlassDark)
		for _, fy := range []float64{0.34, 0.54, 0.70} {
			mb.AddBox(-0.24, fy, -0.06, 0.42, 0.06, 0.68, colConcLight)
		}
		// Collapsed east tower mound + dangling steel girders
		mb.AddBox(0.26, 0.28, 0.08, 0.34, 0.22, 0.52, colConcDark)
		mb.AddBox(0.04, 0.54, 0.0, 0.24, 0.05, 0.12, colRustSteel)
		addRubbleHeap(mb, 0.22, 0.06, 0.44, 0.48, 0.34, colRubbleTone)
		addIvyClump(mb, -0.40, 0.26, 0.30, 0.14, 0.32, 0.20)

	default:
		mb.AddBox(0, 0.14, 0, 0.94, 0.22, 0.94, colConcSlab)
		mb.AddBox(-0.24, 0.30, -0.06, 0.36, 0.22, 0.58, colConcMid)
		addRubbleHeap(mb, 0.20, 0.08, 0.40, 0.42, 0.28, colRubbleTone)
		addIvyClump(mb, 0.24, 0.22, -0.26, 0.24, 0.14, 0.24)
	}
}

// -------------------------------------------------------------------------
// Archetype 12: Courtyard Civic / Administrative Block (large 26u x 24u U-shape)
// -------------------------------------------------------------------------
func addCourtyardCivicBlock(mb *MeshBuilder, stage int) {
	// Grand U-shaped civic plinth enclosing a central open courtyard facing +X!
	mb.AddBox(-0.28, 0.04, 0, 0.42, 0.08, 0.96, colConcSlab)
	mb.AddBox(0.14, 0.04, -0.32, 0.68, 0.08, 0.34, colConcSlab)
	mb.AddBox(0.14, 0.04, +0.32, 0.68, 0.08, 0.34, colConcSlab)

	switch stage {
	case 0:
		// Main West spine (taller 4-story civic hall)
		mb.AddBox(-0.28, 0.46, 0, 0.36, 0.80, 0.92, colConcMid)
		mb.AddBox(-0.28, 0.56, 0, 0.38, 0.14, 0.84, colGlassDark)
		mb.AddBox(-0.28, 0.88, 0, 0.38, 0.06, 0.94, colConcLight)
		mb.AddBox(-0.28, 0.93, 0, 0.30, 0.04, 0.82, colRoofTar)
		// Twin North & South wings enclosing a reclaimed green courtyard
		for _, sz := range []float64{-0.32, +0.32} {
			mb.AddBox(0.14, 0.36, sz, 0.64, 0.60, 0.28, colConcMid)
			mb.AddBox(0.14, 0.42, sz, 0.60, 0.12, 0.30, colGlassDark)
			mb.AddBox(0.14, 0.68, sz, 0.66, 0.06, 0.30, colConcLight)
			mb.AddBox(0.14, 0.73, sz, 0.58, 0.04, 0.22, colRoofTar)
		}
		// Reclaimed overgrown inner courtyard plaza
		addIvyClump(mb, 0.16, 0.09, 0.0, 0.42, 0.14, 0.26)

	case 1:
		// West spine + North wing standing; South wing shattered into rubble
		mb.AddBox(-0.28, 0.44, 0, 0.36, 0.74, 0.88, colConcMid)
		mb.AddBox(0.14, 0.34, -0.32, 0.60, 0.54, 0.28, colConcMid)
		mb.AddBox(0.16, 0.18, 0.32, 0.54, 0.24, 0.26, colConcDark)
		addRubbleHeap(mb, 0.14, 0.28, 0.44, 0.34, 0.30, colRubbleTone)
		addIvyClump(mb, 0.16, 0.12, 0.0, 0.44, 0.18, 0.30)

	default:
		mb.AddBox(-0.28, 0.14, 0, 0.40, 0.22, 0.94, colConcSlab)
		mb.AddBox(0.14, 0.14, -0.32, 0.66, 0.22, 0.32, colConcSlab)
		mb.AddBox(0.14, 0.14, +0.32, 0.66, 0.22, 0.32, colConcSlab)
		addRubbleHeap(mb, -0.22, 0.10, 0.32, 0.38, 0.28, colRubbleTone)
		addIvyClump(mb, 0.16, 0.14, 0.0, 0.44, 0.16, 0.28)
	}
}
