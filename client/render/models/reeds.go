package models

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
)

const NumReedVariants = 3

func init() {
	Register(Spec{
		Key:           "reeds",
		Title:         "Waterside Reeds & Cattails",
		Category:      CategoryObstacle,
		DefaultRadius: 1.5,
		DefaultHeight: 2.3,
		Icon:          Icon2DSpec{HullW: 0.36, HullH: 0.36, TurretR: 0.20},
		Build:         buildReedMeshes,
	})
}

func buildReedMeshes() ModelMeshes {
	var m ModelMeshes
	m.Variants[0] = buildReedCattails()
	m.Variants[1] = buildReedSedgeStand()
	m.Variants[2] = buildReedBulrush()
	m.HullIntact = buildReedCattails()
	m.NoTracks = true
	return m
}

// Variant 0: Dense waterside cattail clump (tall olive-green & golden-tan stalks with brown cattail heads).
func buildReedCattails() rl.Mesh {
	stemDark := rl.NewColor(58, 92, 42, 0)
	stemMid := rl.NewColor(78, 114, 48, 0)
	stemDry := rl.NewColor(134, 132, 68, 0)
	cattailCol := rl.NewColor(88, 52, 28, 0)
	cattailTip := rl.NewColor(112, 74, 42, 0)

	var mb MeshBuilder
	// Low marsh grass base tuft
	mb.AddCylinder(0, -0.08, 0.24, 0, 0.36, 0.22, 7, stemDark)
	// 7 tall upright cattail stalks arranged organically
	stalks := [][4]float64{
		{0.00, 0.00, 0.96, 1.0},
		{0.18, 0.09, 0.88, 1.0},
		{-0.16, 0.12, 0.84, 1.0},
		{0.11, -0.17, 0.90, 1.0},
		{-0.18, -0.11, 0.78, 0.0},
		{0.25, -0.06, 0.72, 0.0},
		{-0.05, 0.23, 0.82, 1.0},
	}
	for i, s := range stalks {
		col := stemMid
		if i%3 == 1 {
			col = stemDry
		}
		mb.AddCylinder(s[0], -0.06, s[2], s[1], 0.036, 0.020, 5, col)
		if s[3] > 0.5 {
			// Cylindrical brown cattail seed head near top of stalk
			headBot := s[2] - 0.22
			headTop := s[2] - 0.04
			mb.AddCylinder(s[0], headBot, headTop, s[1], 0.056, 0.054, 6, cattailCol)
			mb.AddCylinder(s[0], headTop, s[2]+0.03, s[1], 0.022, 0.008, 5, cattailTip)
		}
	}
	// Splayed outer marsh sedge blades
	for i := 0; i < 6; i++ {
		ang := float64(i)*(math.Pi/3.0) + 0.30
		cx := math.Cos(ang) * 0.26
		cz := math.Sin(ang) * 0.26
		col := stemMid
		if i%2 == 1 {
			col = stemDry
		}
		mb.AddTaperedBox(cx, -0.04, 0.62+float64(i%3)*0.09, cz, 0.11, 0.09, 0.022, 0.022, col)
	}
	return mb.Upload()
}

// Variant 1: Tall splayed marsh sedge & reed grass stand (dense wind-bent coastal blades).
func buildReedSedgeStand() rl.Mesh {
	baseCol := rl.NewColor(54, 86, 40, 0)
	bladeGreen := rl.NewColor(74, 112, 48, 0)
	bladeOlive := rl.NewColor(96, 126, 56, 0)
	bladeTan := rl.NewColor(148, 140, 78, 0)

	var mb MeshBuilder
	mb.AddCylinder(0, -0.08, 0.20, 0, 0.40, 0.26, 7, baseCol)
	for i := 0; i < 11; i++ {
		ang := float64(i)*2.39996 + 0.15 // golden-angle spiral
		r := 0.07 + 0.25*math.Sqrt(float64(i)/11.0)
		cx := math.Cos(ang) * r
		cz := math.Sin(ang) * r
		topH := 0.68 + float64((i*7)%5)*0.08
		col := bladeGreen
		switch i % 3 {
		case 1:
			col = bladeOlive
		case 2:
			col = bladeTan
		}
		mb.AddTaperedBox(cx, -0.05, topH, cz, 0.10, 0.08, 0.024, 0.024, col)
	}
	return mb.Upload()
}

// Variant 2: Shallow-water emergent bulrush cluster (extends slightly below Y=0 to root in submerged mud/silt).
func buildReedBulrush() rl.Mesh {
	stemDeep := rl.NewColor(48, 82, 44, 0)
	stemLight := rl.NewColor(72, 108, 52, 0)
	plumeCol := rl.NewColor(156, 144, 96, 0)

	var mb MeshBuilder
	for i := 0; i < 9; i++ {
		ang := float64(i)*2.39996 + 0.52
		r := 0.05 + 0.27*math.Sqrt(float64(i)/9.0)
		cx := math.Cos(ang) * r
		cz := math.Sin(ang) * r
		topH := 0.72 + float64((i*5)%4)*0.085
		col := stemDeep
		if i%2 == 0 {
			col = stemLight
		}
		mb.AddCylinder(cx, -0.22, topH, cz, 0.036, 0.018, 5, col)
		if i%2 == 0 {
			mb.AddCylinder(cx, topH-0.12, topH+0.04, cz, 0.048, 0.016, 5, plumeCol)
		}
	}
	return mb.Upload()
}
