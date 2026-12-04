package render

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/vec"
)

// BasisMatrixScaled3 builds a world transform from orthonormal (fwd, up, right) with independent
// (sx, sy, sz) scaling along (fwd, up, right).
func BasisMatrixScaled3(origin, fwd, up, right vec.Vec3, sx, sy, sz float64) rl.Matrix {
	return BasisMatrix(origin, fwd.Scale(sx), up.Scale(sy), right.Scale(sz))
}

// rockPalette returns one of 3 subtle natural stone tints (warm granite, cool slate, weathered grey)
// used with vertexColor.a = 160 in unitLitFS so each rock instance gets organic mineral variation.
func rockPalette(variant uint8) (base [3]float32, accent [3]float32) {
	switch variant % 3 {
	case 0: // Warm weathered granite
		return [3]float32{132.0 / 255.0, 127.0 / 255.0, 118.0 / 255.0},
			[3]float32{148.0 / 255.0, 142.0 / 255.0, 132.0 / 255.0}
	case 1: // Cool blue-grey slate
		return [3]float32{116.0 / 255.0, 121.0 / 255.0, 126.0 / 255.0},
			[3]float32{134.0 / 255.0, 139.0 / 255.0, 144.0 / 255.0}
	default: // Earthy mossy grey stone
		return [3]float32{122.0 / 255.0, 124.0 / 255.0, 112.0 / 255.0},
			[3]float32{140.0 / 255.0, 139.0 / 255.0, 126.0 / 255.0}
	}
}

func stoneShade(brightness uint8) rl.Color {
	return rl.NewColor(brightness, brightness, brightness, 160)
}

// buildFracturedRockMesh builds one of 3 distinct, asymmetric, watertight irregular stone meshes
// normalized to radius ~1.0 and height ~1.0 (bottom planted at Y=-0.16 to sit flush on slopes).
func buildFracturedRockMesh(shape int) rl.Mesh {
	switch shape % 3 {
	case 0:
		return buildRockShapeCrag()
	case 1:
		return buildRockShapeSlab()
	default:
		return buildRockShapeBoulder()
	}
}

// Shape 0: Asymmetric fractured crag with an off-center sloped ridge (no symmetric pyramid peak).
// The widest rocky shoulder sits at Y=0.20..0.28 above a tucked-in base (Y=-0.16) so the crag seats
// naturally into terrain and front-face-culled PCF shadows meet the rock silhouette with zero bright seam.
func buildRockShapeCrag() rl.Mesh {
	// 7-vertex irregular perimeter ordered CCW when viewed from +Y (increasing angle from +X toward -Z!)
	// Note: in raylib (X right, Y up, Z down), CCW from +Y goes (+X) -> (-Z) -> (-X) -> (+Z).
	base2D := []vec.Vec2{
		{X: 1.06, Y: 0.12},
		{X: 0.64, Y: -0.78},
		{X: -0.22, Y: -0.96},
		{X: -1.04, Y: -0.44},
		{X: -0.88, Y: 0.56},
		{X: -0.08, Y: 0.94},
		{X: 0.72, Y: 0.76},
	}
	lowH := []float64{0.20, 0.24, 0.28, 0.26, 0.22, 0.19, 0.20}
	midH := []float64{0.50, 0.65, 0.74, 0.70, 0.58, 0.48, 0.46}
	midScale := []float64{0.76, 0.68, 0.64, 0.70, 0.74, 0.78, 0.74}

	n := len(base2D)
	bot := make([]vec.Vec3, n)
	low := make([]vec.Vec3, n)
	mid := make([]vec.Vec3, n)
	for i := 0; i < n; i++ {
		p := base2D[i]
		bot[i] = vec.V3(p.X*0.80, -0.16, p.Y*0.80)
		low[i] = vec.V3(p.X, lowH[i], p.Y)
		// Slight off-center bias toward NW (-0.10, -0.08) for natural asymmetry
		mp := p.Scale(midScale[i]).Add(vec.V2(-0.10, -0.08))
		mid[i] = vec.V3(mp.X, midH[i], mp.Y)
	}

	// Off-center 2-vertex ridge crest (high NW peak -> lower SE shoulder)
	ridgeA := vec.V3(-0.24, 1.00, -0.20)
	ridgeB := vec.V3(0.28, 0.80, 0.16)
	botC := vec.V3(0, -0.16, 0)

	var mb MeshBuilder
	for i := 0; i < n; i++ {
		j := (i + 1) % n
		// Tucked undercut foot seated into soil
		footShade := uint8(176 + (i*13)%18)
		mb.AddQuad(bot[i], bot[j], low[j], low[i], stoneShade(footShade))
		// Lower weathered crag flanks
		baseShade := uint8(202 + (i*17)%24)
		mb.AddQuad(low[i], low[j], mid[j], mid[i], stoneShade(baseShade))
		// Bottom cap (watertight for front-face-culled shadow pass)
		mb.AddTri(botC, bot[j], bot[i], stoneShade(170))
	}

	// Upper fractured ridge facets connecting mid ring to the 2-vertex ridge (A..B)
	// Split ring cleanly at index 0 (+X) and index 4 (-X/+Z):
	// North/West side (0 -> 1 -> 2 -> 3 -> 4) meets ridgeA/ridgeB; South/East side (4 -> 5 -> 6 -> 0) meets ridgeB/ridgeA.
	mb.AddTri(mid[0], mid[1], ridgeB, stoneShade(232))
	mb.AddTri(mid[1], ridgeA, ridgeB, stoneShade(246))
	mb.AddTri(mid[1], mid[2], ridgeA, stoneShade(252))
	mb.AddTri(mid[2], mid[3], ridgeA, stoneShade(242))
	mb.AddTri(mid[3], mid[4], ridgeA, stoneShade(226))
	mb.AddTri(mid[4], ridgeB, ridgeA, stoneShade(238))
	mb.AddTri(mid[4], mid[5], ridgeB, stoneShade(220))
	mb.AddTri(mid[5], mid[6], ridgeB, stoneShade(228))
	mb.AddTri(mid[6], mid[0], ridgeB, stoneShade(218))

	return mb.Upload()
}

// Shape 1: Cleaved stepped angular slab (flat tilted top ledge + cleaved shoulder over tucked base).
func buildRockShapeSlab() rl.Mesh {
	base2D := []vec.Vec2{
		{X: 1.04, Y: -0.10},
		{X: 0.42, Y: -0.92},
		{X: -0.66, Y: -0.80},
		{X: -1.06, Y: 0.18},
		{X: -0.34, Y: 0.96},
		{X: 0.78, Y: 0.72},
	}
	// Angular outer shoulder sits above terrain (Y=0.22..0.32) over a slightly tucked-in base (0.80),
	// keeping the slab's crisp faceted profile while preventing underground-skirt shadow PCF bleed.
	shoulderH := []float64{0.22, 0.30, 0.32, 0.28, 0.22, 0.20}
	// Broad cleaved plateau higher on the NW (-X,-Z) side and stepped down on the SE (+X,+Z) side
	topH := []float64{0.64, 0.94, 1.00, 0.88, 0.66, 0.58}
	topIn := []float64{0.78, 0.76, 0.74, 0.76, 0.78, 0.80}

	n := len(base2D)
	bot := make([]vec.Vec3, n)
	shoulder := make([]vec.Vec3, n)
	top := make([]vec.Vec3, n)
	for i := 0; i < n; i++ {
		p := base2D[i]
		bot[i] = vec.V3(p.X*0.80, -0.16, p.Y*0.80)
		shoulder[i] = vec.V3(p.X, shoulderH[i], p.Y)
		tp := p.Scale(topIn[i]).Add(vec.V2(-0.06, -0.04))
		top[i] = vec.V3(tp.X, topH[i], tp.Y)
	}
	botC := vec.V3(0, -0.16, 0)

	var mb MeshBuilder
	for i := 0; i < n; i++ {
		j := (i + 1) % n
		footShade := uint8(176 + (i*17)%18)
		mb.AddQuad(bot[i], bot[j], shoulder[j], shoulder[i], stoneShade(footShade))
		sideShade := uint8(198 + (i*23)%26)
		mb.AddQuad(shoulder[i], shoulder[j], top[j], top[i], stoneShade(sideShade))
		mb.AddTri(botC, bot[j], bot[i], stoneShade(170))
	}

	// Cleaved flat-ish angular top split along an asymmetric fracture diagonal (top[1] -> top[4])
	mb.AddTri(top[1], top[2], top[3], stoneShade(252))
	mb.AddTri(top[1], top[3], top[4], stoneShade(244))
	mb.AddTri(top[1], top[4], top[5], stoneShade(230))
	mb.AddTri(top[1], top[5], top[0], stoneShade(224))

	return mb.Upload()
}

// Shape 2: Chunky weathered boulder (broad irregular mid-belly + tilted faceted crown).
func buildRockShapeBoulder() rl.Mesh {
	n := 8
	bot := make([]vec.Vec3, n)
	belly := make([]vec.Vec3, n)
	crown := make([]vec.Vec3, n)

	rBelly := []float64{1.04, 0.92, 1.00, 0.88, 1.06, 0.94, 0.86, 0.98}
	hBelly := []float64{0.42, 0.48, 0.52, 0.46, 0.40, 0.36, 0.44, 0.40}
	rCrown := []float64{0.58, 0.52, 0.56, 0.48, 0.60, 0.54, 0.46, 0.55}
	hCrown := []float64{0.84, 0.92, 0.98, 0.94, 0.86, 0.80, 0.84, 0.82}

	for i := 0; i < n; i++ {
		// Negative angle steps go CCW from +Y above: (+X) -> (-Z) -> (-X) -> (+Z)
		ang := -float64(i) * (2.0 * math.Pi / float64(n))
		ca, sa := math.Cos(ang), math.Sin(ang)
		bot[i] = vec.V3(ca*rBelly[i]*0.86, -0.16, sa*rBelly[i]*0.86)
		belly[i] = vec.V3(ca*rBelly[i], hBelly[i], sa*rBelly[i])
		crown[i] = vec.V3(ca*rCrown[i]+0.06, hCrown[i], sa*rCrown[i]-0.05)
	}
	botC := vec.V3(0, -0.16, 0)
	// Slightly domed asymmetric flat-ish top point (barely above crown so no pointy pyramid!)
	crownC := vec.V3(0.04, 1.00, -0.06)

	var mb MeshBuilder
	for i := 0; i < n; i++ {
		j := (i + 1) % n
		mb.AddQuad(bot[i], bot[j], belly[j], belly[i], stoneShade(uint8(186+(i*19)%24)))
		mb.AddQuad(belly[i], belly[j], crown[j], crown[i], stoneShade(uint8(216+(i*13)%26)))
		mb.AddTri(crownC, crown[i], crown[j], stoneShade(uint8(236+(i*11)%18)))
		mb.AddTri(botC, bot[j], bot[i], stoneShade(172))
	}
	return mb.Upload()
}

// buildRockShardMesh builds a small sharp angular stone/gravel shard for Tier-3 fading stone debris.
func buildRockShardMesh() rl.Mesh {
	base := []vec.Vec3{
		vec.V3(0.95, 0.0, 0.15),
		vec.V3(0.10, 0.0, -0.78),
		vec.V3(-0.88, 0.0, -0.20),
		vec.V3(-0.35, 0.0, 0.80),
		vec.V3(0.55, 0.0, 0.65),
	}
	peakA := vec.V3(-0.18, 0.72, -0.10)
	peakB := vec.V3(0.32, 0.56, 0.22)
	botC := vec.V3(0, 0, 0)

	var mb MeshBuilder
	mb.AddTri(base[0], base[1], peakB, stoneShade(235))
	mb.AddTri(base[1], peakA, peakB, stoneShade(248))
	mb.AddTri(base[1], base[2], peakA, stoneShade(240))
	mb.AddTri(base[2], base[3], peakA, stoneShade(215))
	mb.AddTri(base[3], peakB, peakA, stoneShade(228))
	mb.AddTri(base[3], base[4], peakB, stoneShade(205))
	mb.AddTri(base[4], base[0], peakB, stoneShade(218))
	for i := 0; i < len(base); i++ {
		j := (i + 1) % len(base)
		mb.AddTri(botC, base[j], base[i], stoneShade(180))
	}
	return mb.Upload()
}
