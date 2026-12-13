package models

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/vec"
)

const NumRockVariants = 6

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
			m.Variants[0] = buildRockGraniteBluff()
			m.Variants[1] = buildRockBasaltCrag()
			m.Variants[2] = buildRockTiltedSlab()
			m.Variants[3] = buildRockTwinRidge()
			m.Variants[4] = buildRockAngularBoulder()
			m.Variants[5] = buildRockErraticMonolith()
			m.HullIntact = buildRockShardMesh() // shard stored in HullIntact for rock debris
			m.NoTracks = true
			return m
		},
	})
}

// RockPalette returns one of 6 natural mineral palettes (granite, slate, mossy limestone,
// weathered sandstone-grey, dark basalt, pale chalky quartz-stone).
func RockPalette(variant uint8) (base [3]float32, accent [3]float32) {
	switch variant % NumRockVariants {
	case 0: // Warm grey granite
		return [3]float32{132.0 / 255.0, 127.0 / 255.0, 118.0 / 255.0},
			[3]float32{152.0 / 255.0, 146.0 / 255.0, 136.0 / 255.0}
	case 1: // Cool blue-grey slate
		return [3]float32{112.0 / 255.0, 118.0 / 255.0, 126.0 / 255.0},
			[3]float32{134.0 / 255.0, 140.0 / 255.0, 148.0 / 255.0}
	case 2: // Mossy olive-tinted limestone
		return [3]float32{120.0 / 255.0, 124.0 / 255.0, 110.0 / 255.0},
			[3]float32{142.0 / 255.0, 144.0 / 255.0, 126.0 / 255.0}
	case 3: // Weathered ochre-brown fieldstone
		return [3]float32{136.0 / 255.0, 122.0 / 255.0, 108.0 / 255.0},
			[3]float32{158.0 / 255.0, 144.0 / 255.0, 128.0 / 255.0}
	case 4: // Dark fractured basalt
		return [3]float32{96.0 / 255.0, 98.0 / 255.0, 102.0 / 255.0},
			[3]float32{118.0 / 255.0, 120.0 / 255.0, 124.0 / 255.0}
	default: // Pale weathered dolomite
		return [3]float32{148.0 / 255.0, 145.0 / 255.0, 138.0 / 255.0},
			[3]float32{168.0 / 255.0, 165.0 / 255.0, 156.0 / 255.0}
	}
}

func stoneShade(brightness uint8) rl.Color {
	return TeamPrimaryColor(brightness)
}

func stoneAccent(brightness uint8) rl.Color {
	return TeamAccentColor(brightness)
}

type rockRingSpec struct {
	yBase   float64
	yAmp    float64
	rScale  float64
	offX    float64
	offZ    float64
	tiltX   float64
	tiltZ   float64
	freqA   float64
	freqB   float64
	phaseA  float64
	phaseB  float64
	jagged  float64
	shadeLo uint8
	shadeHi uint8
}

// buildFacetedRock builds a higher-polygon (16-20 sectors x 4 vertical tiers, ~140-180 crisp flat
// triangles) faceted geological rock formation with deterministic fracture planes and clefts.
func buildFacetedRock(
	sectors int,
	seed float64,
	ellipseX, ellipseZ float64,
	rings []rockRingSpec,
	crestA, crestB vec.Vec3,
	useAccentTop bool,
) rl.Mesh {
	numRings := len(rings)
	pts := make([][]vec.Vec3, numRings)
	for ri, rs := range rings {
		pts[ri] = make([]vec.Vec3, sectors)
		for i := 0; i < sectors; i++ {
			// Negative angle winding keeps outward normals consistent with MeshBuilder.AddQuad.
			ang := -float64(i) * (2.0 * math.Pi / float64(sectors))
			ca, sa := math.Cos(ang), math.Sin(ang)

			// Multi-harmonic angular fracture radius (creates realistic flat rock planes + sharp crevices)
			n1 := math.Sin(ang*rs.freqA + rs.phaseA + seed*1.7)
			n2 := math.Cos(ang*rs.freqB + rs.phaseB - seed*2.3)
			n3 := math.Sin(ang*5.0 + seed*3.1 + float64(ri)*1.1)
			// Flatten peaks slightly for planar geological cleavage facets
			cleave := 1.0 + rs.jagged*(0.52*n1+0.33*n2+0.15*n3)
			if cleave < 0.45 {
				cleave = 0.45
			}
			rx := ca * ellipseX * rs.rScale * cleave
			rz := sa * ellipseZ * rs.rScale * cleave

			y := rs.yBase + rs.yAmp*(0.55*n1-0.30*n2+0.15*n3) + rx*rs.tiltX + rz*rs.tiltZ
			if ri == 0 {
				y = rs.yBase // keep buried skirt level
			}
			pts[ri][i] = vec.V3(rx+rs.offX, y, rz+rs.offZ)
		}
	}

	var mb MeshBuilder
	botC := vec.V3(0, rings[0].yBase, 0)
	// Base cap
	for i := 0; i < sectors; i++ {
		j := (i + 1) % sectors
		mb.AddTri(botC, pts[0][j], pts[0][i], stoneShade(166))
	}

	// Side strata tiers (alternating diagonal split creates crisp natural rock faceting)
	for ri := 0; ri < numRings-1; ri++ {
		lo := rings[ri]
		hi := rings[ri+1]
		span := int(hi.shadeHi) - int(hi.shadeLo)
		if span < 1 {
			span = 1
		}
		for i := 0; i < sectors; i++ {
			j := (i + 1) % sectors
			hash := (i*29 + ri*17 + int(seed*13)) % span
			b1 := uint8(int(hi.shadeLo) + hash)
			b2 := uint8(int(hi.shadeLo) + (hash*7+5)%span)
			c1 := stoneShade(b1)
			c2 := stoneShade(b2)
			if useAccentTop && ri == numRings-2 && (i%3 == 0) {
				c1 = stoneAccent(b1)
			}
			if (i+ri)%2 == 0 {
				mb.AddTri(pts[ri][i], pts[ri][j], pts[ri+1][j], c1)
				mb.AddTri(pts[ri][i], pts[ri+1][j], pts[ri+1][i], c2)
			} else {
				mb.AddTri(pts[ri][i], pts[ri][j], pts[ri+1][i], c1)
				mb.AddTri(pts[ri][j], pts[ri+1][j], pts[ri+1][i], c2)
			}
			_ = lo
		}
	}

	// Top ridge cap connecting top ring to a 2-point asymmetric crest spine
	top := pts[numRings-1]
	splitA := sectors / 2
	topColor := func(idx int, boost uint8) rl.Color {
		b := uint8(224 + (idx*11+int(boost))%28)
		if useAccentTop && idx%2 == 0 {
			return stoneAccent(b)
		}
		return stoneShade(b)
	}
	for i := 0; i < sectors; i++ {
		j := (i + 1) % sectors
		if i < splitA-1 {
			mb.AddTri(top[i], top[j], crestA, topColor(i, 6))
		} else if i == splitA-1 {
			mb.AddTri(top[i], crestB, crestA, topColor(i, 12))
			mb.AddTri(top[i], top[j], crestB, topColor(i, 4))
		} else if i < sectors-1 {
			mb.AddTri(top[i], top[j], crestB, topColor(i, 0))
		} else {
			mb.AddTri(top[i], crestA, crestB, topColor(i, 10))
			mb.AddTri(top[i], top[j], crestA, topColor(i, 6))
		}
	}
	return mb.Upload()
}

// Variant 0: Stratified granite bluff (18 sectors, stepped geological shelves & broad crest).
func buildRockGraniteBluff() rl.Mesh {
	rings := []rockRingSpec{
		{yBase: -0.18, rScale: 0.90, freqA: 3, freqB: 2, phaseA: 0.2, phaseB: 0.8, jagged: 0.14, shadeLo: 168, shadeHi: 184},
		{yBase: 0.22, yAmp: 0.06, rScale: 1.04, freqA: 3, freqB: 2, phaseA: 0.3, phaseB: 0.7, jagged: 0.16, shadeLo: 178, shadeHi: 202},
		{yBase: 0.56, yAmp: 0.08, rScale: 0.82, offX: -0.06, offZ: -0.04, tiltX: 0.08, freqA: 3, freqB: 4, phaseA: 0.5, phaseB: 1.2, jagged: 0.18, shadeLo: 198, shadeHi: 226},
		{yBase: 0.84, yAmp: 0.07, rScale: 0.52, offX: -0.10, offZ: -0.06, tiltX: 0.10, freqA: 2, freqB: 3, phaseA: 0.8, phaseB: 1.6, jagged: 0.16, shadeLo: 218, shadeHi: 244},
	}
	return buildFacetedRock(18, 1.1, 1.06, 0.92, rings, vec.V3(-0.22, 1.00, -0.12), vec.V3(0.18, 0.88, 0.10), true)
}

// Variant 1: Jagged basalt crag (16 sectors, steep angular spire with offset sub-buttress).
func buildRockBasaltCrag() rl.Mesh {
	rings := []rockRingSpec{
		{yBase: -0.18, rScale: 0.88, freqA: 4, freqB: 3, phaseA: 0.9, phaseB: 0.1, jagged: 0.18, shadeLo: 164, shadeHi: 182},
		{yBase: 0.24, yAmp: 0.09, rScale: 1.02, freqA: 4, freqB: 3, phaseA: 1.0, phaseB: 0.2, jagged: 0.22, shadeLo: 176, shadeHi: 206},
		{yBase: 0.62, yAmp: 0.10, rScale: 0.68, offX: -0.12, offZ: -0.08, tiltZ: -0.12, freqA: 3, freqB: 5, phaseA: 1.4, phaseB: 0.6, jagged: 0.22, shadeLo: 196, shadeHi: 230},
		{yBase: 0.88, yAmp: 0.07, rScale: 0.34, offX: -0.16, offZ: -0.10, tiltZ: -0.10, freqA: 3, freqB: 4, phaseA: 1.7, phaseB: 0.9, jagged: 0.20, shadeLo: 222, shadeHi: 250},
	}
	return buildFacetedRock(16, 2.7, 1.04, 0.96, rings, vec.V3(-0.24, 1.04, -0.16), vec.V3(0.14, 0.78, 0.18), false)
}

// Variant 2: Fractured tilted sedimentary slab (18 sectors, oblique flat cleavage face).
func buildRockTiltedSlab() rl.Mesh {
	rings := []rockRingSpec{
		{yBase: -0.18, rScale: 0.92, freqA: 2, freqB: 3, phaseA: 0.4, phaseB: 1.8, jagged: 0.14, shadeLo: 166, shadeHi: 184},
		{yBase: 0.24, yAmp: 0.05, rScale: 1.05, tiltX: -0.14, tiltZ: 0.08, freqA: 2, freqB: 3, phaseA: 0.45, phaseB: 1.85, jagged: 0.15, shadeLo: 184, shadeHi: 210},
		{yBase: 0.58, yAmp: 0.06, rScale: 0.86, offX: -0.08, tiltX: -0.24, tiltZ: 0.12, freqA: 2, freqB: 4, phaseA: 0.6, phaseB: 2.0, jagged: 0.14, shadeLo: 204, shadeHi: 232},
		{yBase: 0.78, yAmp: 0.04, rScale: 0.64, offX: -0.14, tiltX: -0.28, tiltZ: 0.14, freqA: 2, freqB: 3, phaseA: 0.7, phaseB: 2.1, jagged: 0.12, shadeLo: 222, shadeHi: 248},
	}
	return buildFacetedRock(18, 4.3, 1.12, 0.88, rings, vec.V3(-0.30, 0.98, 0.04), vec.V3(0.28, 0.68, -0.08), true)
}

// Variant 3: Twin-ridge outcrop (20 sectors, wide elongated ridge with double peak saddle).
func buildRockTwinRidge() rl.Mesh {
	rings := []rockRingSpec{
		{yBase: -0.18, rScale: 0.92, freqA: 2, freqB: 4, phaseA: 0.0, phaseB: 1.1, jagged: 0.16, shadeLo: 166, shadeHi: 184},
		{yBase: 0.28, yAmp: 0.07, rScale: 1.04, freqA: 2, freqB: 4, phaseA: 0.1, phaseB: 1.2, jagged: 0.19, shadeLo: 182, shadeHi: 212},
		{yBase: 0.60, yAmp: 0.09, rScale: 0.78, offZ: -0.04, freqA: 2, freqB: 5, phaseA: 0.2, phaseB: 1.5, jagged: 0.18, shadeLo: 204, shadeHi: 234},
		{yBase: 0.84, yAmp: 0.06, rScale: 0.46, offZ: -0.06, freqA: 2, freqB: 4, phaseA: 0.3, phaseB: 1.7, jagged: 0.15, shadeLo: 222, shadeHi: 248},
	}
	return buildFacetedRock(20, 6.2, 1.18, 0.84, rings, vec.V3(-0.34, 0.98, -0.08), vec.V3(0.32, 0.92, 0.06), true)
}

// Variant 4: Rounded faceted glacial boulder (18 sectors, broad belly & domed crown).
func buildRockAngularBoulder() rl.Mesh {
	rings := []rockRingSpec{
		{yBase: -0.18, rScale: 0.84, freqA: 3, freqB: 5, phaseA: 1.2, phaseB: 0.4, jagged: 0.10, shadeLo: 170, shadeHi: 188},
		{yBase: 0.34, yAmp: 0.05, rScale: 1.02, freqA: 3, freqB: 4, phaseA: 1.3, phaseB: 0.6, jagged: 0.12, shadeLo: 188, shadeHi: 216},
		{yBase: 0.68, yAmp: 0.05, rScale: 0.78, offX: 0.04, offZ: -0.04, freqA: 3, freqB: 4, phaseA: 1.5, phaseB: 0.9, jagged: 0.11, shadeLo: 210, shadeHi: 236},
		{yBase: 0.90, yAmp: 0.04, rScale: 0.44, offX: 0.06, offZ: -0.05, freqA: 2, freqB: 3, phaseA: 1.6, phaseB: 1.1, jagged: 0.10, shadeLo: 228, shadeHi: 250},
	}
	return buildFacetedRock(18, 8.5, 0.98, 0.96, rings, vec.V3(-0.10, 1.00, -0.08), vec.V3(0.16, 0.96, 0.06), false)
}

// Variant 5: Weathered erratic monolith (16 sectors, overhanging shoulder & sharp bevels).
func buildRockErraticMonolith() rl.Mesh {
	rings := []rockRingSpec{
		{yBase: -0.18, rScale: 0.82, freqA: 3, freqB: 4, phaseA: 2.1, phaseB: 0.5, jagged: 0.15, shadeLo: 164, shadeHi: 182},
		{yBase: 0.26, yAmp: 0.06, rScale: 0.96, offX: 0.06, freqA: 3, freqB: 4, phaseA: 2.2, phaseB: 0.7, jagged: 0.18, shadeLo: 182, shadeHi: 212},
		{yBase: 0.64, yAmp: 0.08, rScale: 0.92, offX: 0.12, offZ: -0.05, tiltX: 0.14, freqA: 3, freqB: 5, phaseA: 2.4, phaseB: 1.0, jagged: 0.20, shadeLo: 204, shadeHi: 234},
		{yBase: 0.90, yAmp: 0.06, rScale: 0.48, offX: 0.06, offZ: -0.04, tiltX: 0.10, freqA: 3, freqB: 4, phaseA: 2.6, phaseB: 1.3, jagged: 0.16, shadeLo: 224, shadeHi: 252},
	}
	return buildFacetedRock(16, 11.4, 0.94, 1.04, rings, vec.V3(0.12, 1.02, -0.12), vec.V3(-0.14, 0.90, 0.14), true)
}

func buildRockShardMesh() rl.Mesh {
	base := []vec.Vec3{
		vec.V3(0.95, 0.0, 0.15),
		vec.V3(0.55, 0.0, -0.62),
		vec.V3(-0.10, 0.0, -0.82),
		vec.V3(-0.88, 0.0, -0.20),
		vec.V3(-0.52, 0.0, 0.68),
		vec.V3(0.28, 0.0, 0.80),
		vec.V3(0.76, 0.0, 0.56),
	}
	peakA := vec.V3(-0.18, 0.74, -0.10)
	peakB := vec.V3(0.32, 0.56, 0.22)
	botC := vec.V3(0, 0, 0)

	var mb MeshBuilder
	n := len(base)
	for i := 0; i < n; i++ {
		j := (i + 1) % n
		mb.AddTri(botC, base[j], base[i], stoneShade(178))
		if i < 3 {
			mb.AddTri(base[i], base[j], peakA, stoneShade(uint8(220+i*10)))
		} else if i == 3 {
			mb.AddTri(base[i], peakB, peakA, stoneShade(234))
			mb.AddTri(base[i], base[j], peakB, stoneShade(212))
		} else if i < n-1 {
			mb.AddTri(base[i], base[j], peakB, stoneShade(uint8(204+(i-4)*12)))
		} else {
			mb.AddTri(base[i], peakA, peakB, stoneShade(230))
			mb.AddTri(base[i], base[j], peakA, stoneShade(218))
		}
	}
	return mb.Upload()
}
