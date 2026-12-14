package models

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
)

const (
	NumBushVariants = 6

	BushVarClump       = 0
	BushVarSprawling   = 1
	BushVarBramble     = 2
	BushVarFernTuft    = 3
	BushVarAridSage    = 4
	BushVarDesertThorn = 5
)

func init() {
	Register(Spec{
		Key:           "bush",
		Title:         "Wild Scrub Bush",
		Category:      CategoryObstacle,
		DefaultRadius: 1.7,
		DefaultHeight: 1.8,
		Icon:          Icon2DSpec{HullW: 0.42, HullH: 0.42, TurretR: 0.24},
		Build:         buildBushMeshes,
	})
}

func buildBushMeshes() ModelMeshes {
	var m ModelMeshes
	m.Variants[BushVarClump] = buildBushClump()
	m.Variants[BushVarSprawling] = buildBushSprawling()
	m.Variants[BushVarBramble] = buildBushBramble()
	m.Variants[BushVarFernTuft] = buildBushFernTuft()
	m.Variants[BushVarAridSage] = buildBushAridSage()
	m.Variants[BushVarDesertThorn] = buildBushDesertThorn()
	m.HullIntact = buildBushClump()
	m.NoTracks = true
	return m
}

// addBushPuff adds a crisp faceted foliage puff (double frustum bipyramid) with literal RGB (alpha=0).
func addBushPuff(mb *MeshBuilder, cx, yBot, yMid, yTop, cz, rMid, rCap float64, segs int, colBot, colTop rl.Color) {
	mb.AddCylinder(cx, yBot, yMid, cz, rMid*0.60, rMid, segs, colBot)
	mb.AddCylinder(cx, yMid, yTop, cz, rMid, rCap, segs, colTop)
}

// Variant 0: Dense rounded multi-lobe meadow shrub (classic overgrown thicket).
func buildBushClump() rl.Mesh {
	stem := rl.NewColor(74, 54, 34, 0)
	deep := rl.NewColor(44, 82, 36, 0)
	mid := rl.NewColor(60, 102, 44, 0)
	olive := rl.NewColor(76, 118, 52, 0)
	sun := rl.NewColor(92, 134, 60, 0)

	var mb MeshBuilder
	mb.AddCylinder(0, -0.05, 0.28, 0, 0.14, 0.08, 6, stem)
	addBushPuff(&mb, 0.00, 0.14, 0.56, 1.00, 0.00, 0.34, 0.12, 8, deep, sun)
	addBushPuff(&mb, 0.24, 0.04, 0.38, 0.72, 0.14, 0.26, 0.08, 7, deep, olive)
	addBushPuff(&mb, -0.23, 0.06, 0.42, 0.78, 0.16, 0.25, 0.09, 7, deep, mid)
	addBushPuff(&mb, -0.18, 0.04, 0.36, 0.68, -0.22, 0.26, 0.08, 7, deep, olive)
	addBushPuff(&mb, 0.19, 0.08, 0.44, 0.80, -0.18, 0.24, 0.09, 7, mid, sun)
	return mb.Upload()
}

// Variant 1: Low sprawling roadside hedgerow bush (wide asymmetric cluster).
func buildBushSprawling() rl.Mesh {
	stem := rl.NewColor(68, 50, 32, 0)
	deep := rl.NewColor(48, 86, 38, 0)
	mid := rl.NewColor(68, 108, 46, 0)
	warm := rl.NewColor(88, 122, 54, 0)
	tip := rl.NewColor(102, 136, 62, 0)

	var mb MeshBuilder
	mb.AddCylinder(-0.10, -0.05, 0.22, 0.02, 0.12, 0.07, 6, stem)
	mb.AddCylinder(0.16, -0.05, 0.20, -0.05, 0.10, 0.06, 6, stem)
	addBushPuff(&mb, -0.14, 0.06, 0.44, 0.88, 0.04, 0.32, 0.11, 8, deep, warm)
	addBushPuff(&mb, 0.22, 0.04, 0.38, 0.74, -0.08, 0.30, 0.10, 7, deep, tip)
	addBushPuff(&mb, 0.04, 0.02, 0.30, 0.62, 0.26, 0.24, 0.08, 7, deep, mid)
	addBushPuff(&mb, -0.30, 0.02, 0.26, 0.52, -0.14, 0.22, 0.07, 6, deep, mid)
	addBushPuff(&mb, 0.34, 0.02, 0.24, 0.48, 0.16, 0.20, 0.07, 6, mid, warm)
	return mb.Upload()
}

// Variant 2: Wild bramble / ruin-hugging scrub (darker emerald + dry ochre twigs).
func buildBushBramble() rl.Mesh {
	twig := rl.NewColor(84, 62, 38, 0)
	dark := rl.NewColor(38, 74, 34, 0)
	mid := rl.NewColor(56, 94, 42, 0)
	ochre := rl.NewColor(104, 114, 52, 0)

	var mb MeshBuilder
	for i := 0; i < 4; i++ {
		ang := float64(i)*1.57 + 0.35
		bx := math.Cos(ang) * 0.18
		bz := math.Sin(ang) * 0.18
		mb.AddCylinder(bx, -0.04, 0.34, bz, 0.05, 0.025, 5, twig)
	}
	addBushPuff(&mb, -0.04, 0.12, 0.54, 0.96, -0.02, 0.30, 0.10, 7, dark, mid)
	addBushPuff(&mb, 0.24, 0.04, 0.34, 0.66, 0.10, 0.25, 0.08, 7, dark, ochre)
	addBushPuff(&mb, -0.22, 0.05, 0.40, 0.74, -0.14, 0.24, 0.08, 7, dark, mid)
	addBushPuff(&mb, 0.06, 0.03, 0.28, 0.56, -0.24, 0.22, 0.07, 6, dark, ochre)
	addBushPuff(&mb, -0.10, 0.03, 0.30, 0.58, 0.24, 0.21, 0.07, 6, mid, ochre)
	return mb.Upload()
}

// Variant 3: Tall wild fern / concrete-crack weed tuft (spiky upright blades + low cushion).
func buildBushFernTuft() rl.Mesh {
	baseCol := rl.NewColor(48, 84, 36, 0)
	bladeDark := rl.NewColor(58, 102, 42, 0)
	bladeLight := rl.NewColor(86, 130, 54, 0)
	bladeTip := rl.NewColor(108, 144, 64, 0)

	var mb MeshBuilder
	addBushPuff(&mb, 0, -0.02, 0.24, 0.48, 0, 0.34, 0.14, 8, baseCol, bladeDark)
	addBushPuff(&mb, 0.18, 0.00, 0.22, 0.44, 0.14, 0.22, 0.08, 6, baseCol, bladeLight)
	addBushPuff(&mb, -0.18, 0.00, 0.24, 0.46, -0.12, 0.22, 0.08, 6, baseCol, bladeLight)
	// Upright splayed wild grass / sapling shoots
	for i := 0; i < 6; i++ {
		ang := float64(i)*(math.Pi/3.0) + 0.22
		r := 0.16 + float64(i%2)*0.08
		cx := math.Cos(ang) * r
		cz := math.Sin(ang) * r
		topH := 0.76 + float64(i%3)*0.11
		col := bladeLight
		if i%2 == 0 {
			col = bladeTip
		}
		mb.AddTaperedBox(cx, 0.18, topH, cz, 0.14, 0.12, 0.03, 0.03, col)
	}
	return mb.Upload()
}

// Variant 4: Arid sage / steppe scrub cushion (dusty silver-sage & dry olive-ochre tones for low humidity & rocky ridges).
func buildBushAridSage() rl.Mesh {
	wood := rl.NewColor(102, 86, 62, 0)
	sageDark := rl.NewColor(96, 108, 76, 0)
	sageMid := rl.NewColor(124, 134, 98, 0)
	sagePale := rl.NewColor(152, 156, 118, 0)
	ochre := rl.NewColor(160, 142, 92, 0)

	var mb MeshBuilder
	mb.AddCylinder(0, -0.05, 0.24, 0, 0.13, 0.07, 6, wood)
	addBushPuff(&mb, 0.00, 0.12, 0.48, 0.86, 0.00, 0.30, 0.10, 7, sageDark, sagePale)
	addBushPuff(&mb, 0.22, 0.04, 0.32, 0.62, 0.12, 0.24, 0.08, 6, sageDark, sageMid)
	addBushPuff(&mb, -0.20, 0.04, 0.34, 0.66, -0.14, 0.23, 0.08, 6, sageDark, ochre)
	addBushPuff(&mb, -0.14, 0.03, 0.28, 0.56, 0.20, 0.20, 0.07, 6, sageMid, sagePale)
	addBushPuff(&mb, 0.16, 0.03, 0.26, 0.52, -0.18, 0.20, 0.07, 6, sageDark, ochre)
	return mb.Upload()
}

// Variant 5: Sun-bleached desert thorn / tumble-brush (exposed dry woody branches + sparse ochre-tan scrub).
func buildBushDesertThorn() rl.Mesh {
	twigDark := rl.NewColor(96, 78, 52, 0)
	twigPale := rl.NewColor(138, 118, 86, 0)
	scrubDry := rl.NewColor(148, 132, 78, 0)
	scrubSun := rl.NewColor(174, 156, 98, 0)

	var mb MeshBuilder
	for i := 0; i < 6; i++ {
		ang := float64(i)*(math.Pi/3.0) + 0.18
		r := 0.16 + float64(i%2)*0.10
		bx := math.Cos(ang) * r
		bz := math.Sin(ang) * r
		col := twigDark
		if i%2 == 1 {
			col = twigPale
		}
		mb.AddTaperedBox(bx, -0.04, 0.56+float64(i%3)*0.12, bz, 0.07, 0.06, 0.02, 0.02, col)
	}
	addBushPuff(&mb, 0.00, 0.08, 0.34, 0.64, 0.00, 0.26, 0.08, 6, twigDark, scrubDry)
	addBushPuff(&mb, 0.18, 0.04, 0.24, 0.48, -0.10, 0.19, 0.06, 6, scrubDry, scrubSun)
	addBushPuff(&mb, -0.18, 0.04, 0.26, 0.50, 0.12, 0.19, 0.06, 6, twigDark, scrubSun)
	return mb.Upload()
}
