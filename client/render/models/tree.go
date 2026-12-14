package models

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
)

func init() {
	Register(Spec{
		Key:           "tree",
		Title:         "Forest Tree",
		Category:      CategoryObstacle,
		DefaultRadius: 0.7,
		DefaultHeight: 10.0,
		Icon: Icon2DSpec{
			HullW:   0.44,
			HullH:   0.44,
			TurretR: 0.30,
		},
		Build: buildTreeMeshes,
	})
}

const (
	NumTreeVariants = 6

	TreeVarPine    = 0
	TreeVarOak     = 1
	TreeVarCypress = 2
	TreeVarWillow  = 3
	TreeVarBirch   = 4
	TreeVarSnag    = 5
)

// TreeVariantFromSpecies maps a mapfmt.TreeSpec.Species string to a mesh variant index.
func TreeVariantFromSpecies(species string, fallbackIdx int) uint8 {
	switch species {
	case "pine":
		return TreeVarPine
	case "oak":
		return TreeVarOak
	case "cypress":
		return TreeVarCypress
	case "willow":
		return TreeVarWillow
	case "birch":
		return TreeVarBirch
	case "snag":
		return TreeVarSnag
	default:
		if fallbackIdx < 0 {
			fallbackIdx = -fallbackIdx
		}
		return uint8(fallbackIdx % 3)
	}
}

func buildTreeMeshes() ModelMeshes {
	var m ModelMeshes
	m.Variants[TreeVarPine] = buildTreePine()
	m.Variants[TreeVarOak] = buildTreeOak()
	m.Variants[TreeVarCypress] = buildTreeCypress()
	m.Variants[TreeVarWillow] = buildTreeWillow()
	m.Variants[TreeVarBirch] = buildTreeBirch()
	m.Variants[TreeVarSnag] = buildTreeSnag()
	m.HullIntact = buildTreePine() // distinct GPU upload for fallback callers
	m.HullWreck = buildTreeStump()
	m.StaticBuilding = true
	m.NoTracks = true
	return m
}

// buildTreePine builds Variant 0: tall layered pine/spruce (3 stacked tapered dark-green conifer tiers
// over a warm brown trunk), normalized to Y in [0, 1.0], trunk r ~ 0.14, canopy r ~ 0.44.
func buildTreePine() rl.Mesh {
	barkCol := rl.NewColor(94, 66, 42, 0)
	barkRoot := rl.NewColor(78, 54, 34, 0)
	pineLow := rl.NewColor(42, 84, 44, 0)
	pineMid := rl.NewColor(52, 98, 50, 0)
	pineTop := rl.NewColor(64, 114, 56, 0)

	var mb MeshBuilder
	// Slightly flared root base and straight warm brown trunk
	mb.AddCylinder(0, -0.04, 0.08, 0, 0.16, 0.14, 6, barkRoot)
	mb.AddCylinder(0, 0.06, 0.36, 0, 0.14, 0.09, 6, barkCol)
	// 3 overlapping tapered conifer foliage tiers
	mb.AddCylinder(0, 0.22, 0.56, 0, 0.44, 0.16, 7, pineLow)
	mb.AddCylinder(0, 0.46, 0.78, 0, 0.35, 0.11, 7, pineMid)
	mb.AddCylinder(0, 0.68, 1.00, 0, 0.24, 0.02, 7, pineTop)
	return mb.Upload()
}

// buildTreeOak builds Variant 1: broadleaf oak/deciduous tree (clustered faceted olive/emerald crown
// volumes over a sturdy trunk), normalized to Y in [0, 1.0], trunk r ~ 0.14, canopy r ~ 0.43.
func buildTreeOak() rl.Mesh {
	barkCol := rl.NewColor(102, 72, 46, 0)
	barkDark := rl.NewColor(82, 58, 36, 0)
	foliageDeep := rl.NewColor(48, 92, 44, 0)
	foliageMid := rl.NewColor(60, 108, 48, 0)
	foliageOlive := rl.NewColor(74, 118, 52, 0)
	foliageSun := rl.NewColor(86, 130, 58, 0)

	var mb MeshBuilder
	// Sturdy flared trunk
	mb.AddCylinder(0, -0.04, 0.10, 0, 0.17, 0.14, 6, barkDark)
	mb.AddCylinder(0, 0.08, 0.48, 0, 0.14, 0.11, 6, barkCol)

	// Helper for a faceted low-poly broadleaf crown lobe (double frustum / bipyramid puff)
	addCrownLobe := func(cx, yBot, yMid, yTop, cz, rMid, rCap float64, colBot, colTop rl.Color) {
		mb.AddCylinder(cx, yBot, yMid, cz, rMid*0.64, rMid, 7, colBot)
		mb.AddCylinder(cx, yMid, yTop, cz, rMid, rCap, 7, colTop)
	}

	// Central upper canopy dome
	addCrownLobe(0.00, 0.48, 0.74, 1.00, 0.00, 0.31, 0.12, foliageMid, foliageSun)
	// Four offset side foliage clusters forming a rich, asymmetric broadleaf silhouette
	addCrownLobe(0.18, 0.38, 0.58, 0.80, 0.10, 0.24, 0.09, foliageDeep, foliageOlive)
	addCrownLobe(-0.17, 0.40, 0.62, 0.84, 0.12, 0.23, 0.09, foliageDeep, foliageMid)
	addCrownLobe(-0.12, 0.36, 0.56, 0.78, -0.17, 0.24, 0.08, foliageDeep, foliageOlive)
	addCrownLobe(0.14, 0.42, 0.64, 0.86, -0.14, 0.22, 0.09, foliageMid, foliageSun)
	return mb.Upload()
}

// buildTreeCypress builds Variant 2: twin-tier cypress/fir (slender dark pine silhouette with
// subtle height asymmetry), normalized to Y in [0, 1.0], trunk r ~ 0.13, canopy r ~ 0.37.
func buildTreeCypress() rl.Mesh {
	barkCol := rl.NewColor(86, 60, 38, 0)
	cypressDark := rl.NewColor(38, 76, 46, 0)
	cypressMid := rl.NewColor(48, 90, 52, 0)
	cypressLight := rl.NewColor(58, 104, 56, 0)

	var mb MeshBuilder
	// Slender dark conifer trunk
	mb.AddCylinder(0, -0.04, 0.30, 0, 0.14, 0.08, 6, barkCol)
	// Primary tall slender twin-tier spire (slightly offset for organic look)
	mb.AddCylinder(-0.03, 0.16, 0.58, -0.02, 0.34, 0.22, 7, cypressDark)
	mb.AddCylinder(-0.03, 0.52, 1.00, -0.02, 0.25, 0.02, 7, cypressMid)
	// Secondary slightly shorter asymmetric side spire
	mb.AddCylinder(0.12, 0.20, 0.50, 0.09, 0.22, 0.14, 6, cypressDark)
	mb.AddCylinder(0.12, 0.46, 0.76, 0.09, 0.15, 0.02, 6, cypressLight)
	return mb.Upload()
}

// buildTreeWillow builds Variant 3: riparian weeping willow (leaning gnarled trunk with
// wide cascading pendulous sage/pale-olive foliage curtains draping toward the water).
func buildTreeWillow() rl.Mesh {
	barkDark := rl.NewColor(84, 64, 42, 0)
	barkMid := rl.NewColor(102, 78, 52, 0)
	drapeDeep := rl.NewColor(64, 102, 54, 0)
	drapeSage := rl.NewColor(88, 126, 68, 0)
	drapeSun := rl.NewColor(110, 144, 78, 0)

	var mb MeshBuilder
	// Flared root buttress & slightly leaning trunk
	mb.AddCylinder(0.0, -0.05, 0.12, 0.0, 0.20, 0.15, 7, barkDark)
	mb.AddCylinder(0.02, 0.10, 0.46, 0.01, 0.15, 0.11, 6, barkMid)
	// Upper spreading crown dome
	mb.AddCylinder(0.03, 0.46, 0.74, 0.02, 0.36, 0.44, 8, drapeDeep)
	mb.AddCylinder(0.03, 0.72, 0.98, 0.02, 0.42, 0.16, 8, drapeSun)
	// 6 cascading pendulous foliage drapes hanging downward around the perimeter
	for i := 0; i < 6; i++ {
		ang := float64(i)*(math.Pi/3.0) + 0.24
		cx := 0.03 + math.Cos(ang)*0.30
		cz := 0.02 + math.Sin(ang)*0.30
		dropBot := 0.18 + float64(i%2)*0.07
		col := drapeSage
		if i%2 == 1 {
			col = drapeDeep
		}
		mb.AddCylinder(cx, dropBot, 0.68, cz, 0.16, 0.13, 6, col)
		mb.AddCylinder(cx, 0.64, 0.84, cz, 0.14, 0.06, 6, drapeSun)
	}
	return mb.Upload()
}

// buildTreeBirch builds Variant 4: silver birch (slender chalk-white trunk with dark horizontal
// bark bands and airy bright yellow-green leaf clusters for woodland edges & clearings).
func buildTreeBirch() rl.Mesh {
	barkWhite := rl.NewColor(214, 212, 202, 0)
	barkBand := rl.NewColor(56, 52, 48, 0)
	leafMid := rl.NewColor(84, 134, 52, 0)
	leafBright := rl.NewColor(112, 156, 62, 0)
	leafSun := rl.NewColor(138, 172, 74, 0)

	var mb MeshBuilder
	// Dark root base + tall slender white trunk with crisp dark lenticel bands
	mb.AddCylinder(0, -0.04, 0.10, 0, 0.14, 0.11, 6, barkBand)
	mb.AddCylinder(0, 0.08, 0.56, 0, 0.105, 0.075, 6, barkWhite)
	mb.AddCylinder(0, 0.22, 0.26, 0, 0.102, 0.100, 6, barkBand)
	mb.AddCylinder(0, 0.39, 0.425, 0, 0.090, 0.088, 6, barkBand)
	// Secondary slim fork
	mb.AddCylinder(0.06, 0.42, 0.70, -0.04, 0.055, 0.035, 5, barkWhite)

	addAiryPuff := func(cx, yBot, yMid, yTop, cz, rMid, rCap float64, cBot, cTop rl.Color) {
		mb.AddCylinder(cx, yBot, yMid, cz, rMid*0.60, rMid, 7, cBot)
		mb.AddCylinder(cx, yMid, yTop, cz, rMid, rCap, 7, cTop)
	}
	addAiryPuff(-0.02, 0.54, 0.78, 1.00, 0.02, 0.26, 0.08, leafMid, leafSun)
	addAiryPuff(0.16, 0.48, 0.68, 0.88, -0.09, 0.21, 0.07, leafMid, leafBright)
	addAiryPuff(-0.15, 0.44, 0.62, 0.80, 0.11, 0.19, 0.07, leafMid, leafBright)
	addAiryPuff(0.08, 0.42, 0.58, 0.74, 0.14, 0.18, 0.06, leafBright, leafSun)
	return mb.Upload()
}

// buildTreeSnag builds Variant 5: weathered leafless dead snag tree (twisted grey-brown trunk
// with bare forked limbs for deep swamps, ancient battlegrounds & dry desert washes).
func buildTreeSnag() rl.Mesh {
	woodDark := rl.NewColor(78, 72, 64, 0)
	woodMid := rl.NewColor(104, 96, 86, 0)
	woodBleach := rl.NewColor(134, 126, 114, 0)

	var mb MeshBuilder
	// Flared dead roots & gnarled leaning main trunk
	mb.AddCylinder(0, -0.05, 0.14, 0, 0.19, 0.13, 6, woodDark)
	mb.AddCylinder(0.01, 0.12, 0.54, -0.01, 0.13, 0.085, 6, woodMid)
	mb.AddCylinder(0.04, 0.50, 0.88, -0.02, 0.085, 0.032, 5, woodBleach)
	// Asymmetric dead forked boughs (angled tapered boxes)
	mb.AddTaperedBox(-0.14, 0.42, 0.74, 0.08, 0.09, 0.08, 0.028, 0.025, woodMid)
	mb.AddTaperedBox(0.16, 0.52, 0.82, -0.09, 0.08, 0.07, 0.024, 0.022, woodBleach)
	mb.AddTaperedBox(-0.07, 0.62, 0.94, -0.13, 0.06, 0.06, 0.020, 0.018, woodBleach)
	mb.AddTaperedBox(0.12, 0.34, 0.52, 0.14, 0.07, 0.07, 0.026, 0.024, woodDark)
	return mb.Upload()
}

// buildTreeStump builds HullWreck: short cut/splintered tree stump (Y in [0, 0.14]) rendered
// at the tree base when felled.
func buildTreeStump() rl.Mesh {
	barkCol := rl.NewColor(90, 62, 40, 0)
	barkDark := rl.NewColor(72, 50, 32, 0)
	heartwood := rl.NewColor(178, 146, 102, 0)
	splinterCol := rl.NewColor(154, 122, 82, 0)

	var mb MeshBuilder
	// Root flare + cut stump body
	mb.AddCylinder(0, -0.03, 0.05, 0, 0.19, 0.15, 7, barkDark)
	mb.AddCylinder(0, 0.04, 0.135, 0, 0.15, 0.13, 7, barkCol)
	// Pale exposed cut heartwood disc
	mb.AddCylinder(0, 0.13, 0.142, 0, 0.11, 0.11, 7, heartwood)
	// Two jagged splinter teeth along one edge of the felled cut
	for i := 0; i < 2; i++ {
		ang := 0.5 + float64(i)*1.1
		sx := math.Cos(ang) * 0.08
		sz := math.Sin(ang) * 0.08
		mb.AddTaperedBox(sx, 0.12, 0.165+float64(i)*0.015, sz, 0.06, 0.05, 0.02, 0.02, splinterCol)
	}
	return mb.Upload()
}
