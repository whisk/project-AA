package models

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/vec"
)

func init() {
	Register(Spec{
		Key:           "rock",
		Title:         "Rock Outcrop & Boulder",
		Category:      CategoryObstacle,
		DefaultRadius: 3.2,
		DefaultHeight: 3.6,
		Icon:          Icon2DSpec{HullW: 0.54, HullH: 0.50, TurretR: 0.22},
		Build: func() ModelMeshes {
			var m ModelMeshes
			m.Variants[0] = buildRockShapeCrag()
			m.Variants[1] = buildRockShapeSlab()
			m.Variants[2] = buildRockShapeBoulder()
			m.HullIntact = buildRockShardMesh() // shard stored in HullIntact for rock debris
			m.NoTracks = true
			return m
		},
	})
}

// RockPalette returns one of 3 natural mineral palettes (warm granite, cool slate, mossy stone).
func RockPalette(variant uint8) (base [3]float32, accent [3]float32) {
	switch variant % 3 {
	case 0:
		return [3]float32{132.0 / 255.0, 127.0 / 255.0, 118.0 / 255.0},
			[3]float32{148.0 / 255.0, 142.0 / 255.0, 132.0 / 255.0}
	case 1:
		return [3]float32{116.0 / 255.0, 121.0 / 255.0, 126.0 / 255.0},
			[3]float32{134.0 / 255.0, 139.0 / 255.0, 144.0 / 255.0}
	default:
		return [3]float32{122.0 / 255.0, 124.0 / 255.0, 112.0 / 255.0},
			[3]float32{140.0 / 255.0, 139.0 / 255.0, 126.0 / 255.0}
	}
}

func stoneShade(brightness uint8) rl.Color {
	return TeamPrimaryColor(brightness)
}

func buildRockShapeCrag() rl.Mesh {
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
		mp := p.Scale(midScale[i]).Add(vec.V2(-0.10, -0.08))
		mid[i] = vec.V3(mp.X, midH[i], mp.Y)
	}

	ridgeA := vec.V3(-0.24, 1.00, -0.20)
	ridgeB := vec.V3(0.28, 0.80, 0.16)
	botC := vec.V3(0, -0.16, 0)

	var mb MeshBuilder
	for i := 0; i < n; i++ {
		j := (i + 1) % n
		mb.AddQuad(bot[i], bot[j], low[j], low[i], stoneShade(uint8(176+(i*13)%18)))
		mb.AddQuad(low[i], low[j], mid[j], mid[i], stoneShade(uint8(202+(i*17)%24)))
		mb.AddTri(botC, bot[j], bot[i], stoneShade(170))
	}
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

func buildRockShapeSlab() rl.Mesh {
	base2D := []vec.Vec2{
		{X: 1.04, Y: -0.10},
		{X: 0.42, Y: -0.92},
		{X: -0.66, Y: -0.80},
		{X: -1.06, Y: 0.18},
		{X: -0.34, Y: 0.96},
		{X: 0.78, Y: 0.72},
	}
	shoulderH := []float64{0.22, 0.30, 0.32, 0.28, 0.22, 0.20}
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
		mb.AddQuad(bot[i], bot[j], shoulder[j], shoulder[i], stoneShade(uint8(176+(i*17)%18)))
		mb.AddQuad(shoulder[i], shoulder[j], top[j], top[i], stoneShade(uint8(198+(i*23)%26)))
		mb.AddTri(botC, bot[j], bot[i], stoneShade(170))
	}
	mb.AddTri(top[1], top[2], top[3], stoneShade(252))
	mb.AddTri(top[1], top[3], top[4], stoneShade(244))
	mb.AddTri(top[1], top[4], top[5], stoneShade(230))
	mb.AddTri(top[1], top[5], top[0], stoneShade(224))
	return mb.Upload()
}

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
		ang := -float64(i) * (2.0 * math.Pi / float64(n))
		ca, sa := math.Cos(ang), math.Sin(ang)
		bot[i] = vec.V3(ca*rBelly[i]*0.86, -0.16, sa*rBelly[i]*0.86)
		belly[i] = vec.V3(ca*rBelly[i], hBelly[i], sa*rBelly[i])
		crown[i] = vec.V3(ca*rCrown[i]+0.06, hCrown[i], sa*rCrown[i]-0.05)
	}
	botC := vec.V3(0, -0.16, 0)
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
