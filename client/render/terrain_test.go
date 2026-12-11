package render

import (
	"math"
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

func makeTestTerrain(t *testing.T, w, h int, biome string, waterLevel, baseHeight float64, surfID uint8, gd *data.GameData) *terrain.Terrain {
	t.Helper()
	sw := (w + mapfmt.SurfaceCellSize - 1) / mapfmt.SurfaceCellSize
	sh := (h + mapfmt.SurfaceCellSize - 1) / mapfmt.SurfaceCellSize
	heights := make([]float32, w*h)
	for i := range heights {
		heights[i] = float32(baseHeight)
	}
	surfs := make([]uint8, sw*sh)
	for i := range surfs {
		surfs[i] = surfID
	}
	sectors := make([]int16, sw*sh)
	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Width:      w,
			Height:     h,
			WaterLevel: waterLevel,
			MaxHeight:  64.0,
			Biome:      biome,
		},
		Heights:    heights,
		Surfaces:   surfs,
		SectorGrid: sectors,
	}
	return terrain.New(pkg, gd)
}

func TestBuildBaseAlbedoImageDimensions(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded failed: %v", err)
	}

	// Verify scaling table caps at 4096 while giving 2x2 (4x pixels) up to 2048x2048.
	scaleCases := []struct {
		w, h      int
		wantScale int
	}{
		{128, 128, 2},
		{1024, 1024, 2},
		{1536, 1536, 2},
		{2048, 2048, 2},
		{2049, 2049, 1},
		{3072, 3072, 1},
	}
	for _, tc := range scaleCases {
		got := terrainAlbedoScale(tc.w, tc.h)
		if got != tc.wantScale {
			t.Errorf("terrainAlbedoScale(%d, %d) = %d, want %d", tc.w, tc.h, got, tc.wantScale)
		}
		if tc.w*got > maxAlbedoTexDim || tc.h*got > maxAlbedoTexDim {
			t.Errorf("scaled dimensions (%d x %d) exceed cap %d", tc.w*got, tc.h*got, maxAlbedoTexDim)
		}
	}

	// Verify actual built albedo images on 128x128 and 1024x1024 maps have 4x total pixels (2W x 2H).
	for _, dim := range []int{128, 1024} {
		ter := makeTestTerrain(t, dim, dim, "temperate", 1.0, 4.0, 0, gd)
		img := buildBaseAlbedoImage(ter, gd)
		wantW, wantH := dim*2, dim*2
		if img.Bounds().Dx() != wantW || img.Bounds().Dy() != wantH {
			t.Fatalf("%dx%d map albedo size = %dx%d, want %dx%d",
				dim, dim, img.Bounds().Dx(), img.Bounds().Dy(), wantW, wantH)
		}
		if gotPix, wantPix := img.Bounds().Dx()*img.Bounds().Dy(), dim*dim*4; gotPix != wantPix {
			t.Fatalf("%dx%d map pixel count = %d, want %d (4x)", dim, dim, gotPix, wantPix)
		}
	}
}

func TestSmoothOrganicSurfaceTransitions(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded failed: %v", err)
	}
	groundID, ok := gd.Surfaces.SurfaceID("ground")
	if !ok {
		t.Fatal("missing ground surface")
	}

	for _, targetName := range []string{"road", "sand", "concrete"} {
		targetID, ok := gd.Surfaces.SurfaceID(targetName)
		if !ok {
			t.Fatalf("missing %s surface", targetName)
		}

		const mapW, mapH = 64, 64
		ter := makeTestTerrain(t, mapW, mapH, "temperate", 0.0, 4.0, groundID, gd)
		splitCell := ter.SurfCols / 2 // cell 16 -> world boundary at wx = 32.0
		for cy := 0; cy < ter.SurfRows; cy++ {
			for cx := splitCell; cx < ter.SurfCols; cx++ {
				ter.Surfaces[cy*ter.SurfCols+cx] = targetID
			}
		}

		img := buildBaseAlbedoImage(ter, gd)
		scale := terrainAlbedoScale(mapW, mapH)
		if scale != 2 {
			t.Fatalf("expected scale=2, got %d", scale)
		}

		// Average RGB well inside ground (wx ~ 20..24) and well inside target surface (wx ~ 40..44).
		sampleAvg := func(tx0, tx1 int) [3]float64 {
			var sum [3]float64
			cnt := 0.0
			for ty := 20; ty < 108; ty++ {
				for tx := tx0; tx < tx1; tx++ {
					c := img.RGBAAt(tx, ty)
					sum[0] += float64(c.R)
					sum[1] += float64(c.G)
					sum[2] += float64(c.B)
					cnt++
				}
			}
			return [3]float64{sum[0] / cnt, sum[1] / cnt, sum[2] / cnt}
		}

		leftAvg := sampleAvg(36, 48)
		rightAvg := sampleAvg(80, 92)
		endDist := rgbDist(leftAvg, rightAvg)
		if endDist < 15.0 {
			t.Fatalf("%s vs ground average color separation too small: %.2f (left=%v right=%v)",
				targetName, endDist, leftAvg, rightAvg)
		}

		// Measure projection onto the left->right color axis across boundary texels tx = 60..68 (wx = 30..34).
		// A hard binary 2u step would jump from ~0 directly to ~1 in a single texel with zero intermediate values.
		dx := rightAvg[0] - leftAvg[0]
		dy := rightAvg[1] - leftAvg[1]
		dz := rightAvg[2] - leftAvg[2]
		lenSq := dx*dx + dy*dy + dz*dz

		intermediateCount := 0
		for tx := 60; tx <= 68; tx++ {
			col := sampleAvg(tx, tx+1)
			proj := ((col[0]-leftAvg[0])*dx + (col[1]-leftAvg[1])*dy + (col[2]-leftAvg[2])*dz) / lenSq
			if proj > 0.15 && proj < 0.85 {
				intermediateCount++
			}
		}
		if intermediateCount < 2 {
			t.Errorf("ground->%s boundary appears too binary: only %d intermediate blended columns across 2u border",
				targetName, intermediateCount)
		}

		// Verify organic domain warp shifts the 50% crossing point along Y rather than staying a rigid vertical line.
		if targetName == "sand" {
			minCross, maxCross := 1e9, -1e9
			for ty := 16; ty < 112; ty++ {
				for tx := 56; tx <= 72; tx++ {
					c := img.RGBAAt(tx, ty)
					proj := ((float64(c.R)-leftAvg[0])*dx + (float64(c.G)-leftAvg[1])*dy + (float64(c.B)-leftAvg[2])*dz) / lenSq
					if proj >= 0.5 {
						if float64(tx) < minCross {
							minCross = float64(tx)
						}
						if float64(tx) > maxCross {
							maxCross = float64(tx)
						}
						break
					}
				}
			}
			if maxCross-minCross < 1.0 {
				t.Errorf("sand boundary shows no organic domain-warp curvature along Y (crossing span=%.2f texels)", maxCross-minCross)
			}
		}
	}
}

func TestAll13SurfacesDistinctAndTactile(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded failed: %v", err)
	}

	surfaceNames := []string{
		"ground",
		"road",
		"dirt_road",
		"mud",
		"marsh",
		"sand",
		"snow",
		"rock",
		"rubble",
		"concrete",
		"scorched",
		"water",
		"lava",
	}

	type swatchStats struct {
		name      string
		mean      [3]float64
		stddev    float64
		minAlpha  uint8
		maxAlpha  uint8
	}
	stats := make([]swatchStats, 0, len(surfaceNames))

	for _, name := range surfaceNames {
		id, ok := gd.Surfaces.SurfaceID(name)
		if !ok {
			t.Fatalf("surface %q not found in embedded surfaces.json", name)
		}
		ter := makeTestTerrain(t, 32, 32, "temperate", 1.0, 4.0, id, gd)
		img := buildBaseAlbedoImage(ter, gd)

		var sum [3]float64
		var sumSq [3]float64
		minA := uint8(255)
		maxA := uint8(0)
		cnt := 0.0
		for ty := 4; ty < 60; ty++ {
			for tx := 4; tx < 60; tx++ {
				c := img.RGBAAt(tx, ty)
				r, g, b := float64(c.R), float64(c.G), float64(c.B)
				sum[0] += r
				sum[1] += g
				sum[2] += b
				sumSq[0] += r * r
				sumSq[1] += g * g
				sumSq[2] += b * b
				if c.A < minA {
					minA = c.A
				}
				if c.A > maxA {
					maxA = c.A
				}
				cnt++
			}
		}
		mean := [3]float64{sum[0] / cnt, sum[1] / cnt, sum[2] / cnt}
		varR := math.Max(0, sumSq[0]/cnt-mean[0]*mean[0])
		varG := math.Max(0, sumSq[1]/cnt-mean[1]*mean[1])
		varB := math.Max(0, sumSq[2]/cnt-mean[2]*mean[2])
		stddev := math.Sqrt((varR + varG + varB) / 3.0)

		// Check non-degenerate color
		if mean[0]+mean[1]+mean[2] < 30.0 {
			t.Errorf("surface %q rendered near-black degenerate RGB: %v", name, mean)
		}
		// Check visible tactile variance across texels
		if stddev < 2.0 {
			t.Errorf("surface %q lacks tactile pixel variance: stddev=%.2f (mean=%v)", name, stddev, mean)
		}
		// Check alpha convention: lava has emissive mask (<255), all others opaque (255)
		if name == "lava" {
			if minA >= 200 {
				t.Errorf("lava expected emissive alpha < 200 on molten veins, got minA=%d", minA)
			}
		} else {
			if minA != 255 || maxA != 255 {
				t.Errorf("non-lava surface %q expected opaque alpha 255, got [%d..%d]", name, minA, maxA)
			}
		}

		stats = append(stats, swatchStats{
			name:     name,
			mean:     mean,
			stddev:   stddev,
			minAlpha: minA,
			maxAlpha: maxA,
		})
	}

	// Verify all 13 surfaces are pairwise distinct in RGB.
	for i := 0; i < len(stats); i++ {
		for j := i + 1; j < len(stats); j++ {
			d := rgbDist(stats[i].mean, stats[j].mean)
			if d < 6.0 {
				t.Errorf("surfaces %q (%.1f,%.1f,%.1f) and %q (%.1f,%.1f,%.1f) are too close in RGB: dist=%.2f",
					stats[i].name, stats[i].mean[0], stats[i].mean[1], stats[i].mean[2],
					stats[j].name, stats[j].mean[0], stats[j].mean[1], stats[j].mean[2], d)
			}
		}
	}
}

func TestUpdateBaseAlbedoRectMatchesFullRebuild(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded failed: %v", err)
	}

	groundID, _ := gd.Surfaces.SurfaceID("ground")
	roadID, _ := gd.Surfaces.SurfaceID("road")
	sandID, _ := gd.Surfaces.SurfaceID("sand")

	const w, h = 64, 64
	ter := makeTestTerrain(t, w, h, "temperate", 1.0, 4.0, groundID, gd)

	// Add varied terrain elevation and mixed initial surfaces so slope-rock & transitions are exercised.
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			ter.Heights[y*w+x] = float32(4.0 + 3.0*math.Sin(float64(x)*0.12)*math.Cos(float64(y)*0.12))
		}
	}
	for cy := 0; cy < ter.SurfRows; cy++ {
		ter.Surfaces[cy*ter.SurfCols+14] = roadID
		ter.Surfaces[cy*ter.SurfCols+15] = roadID
		for cx := 20; cx < 26; cx++ {
			ter.Surfaces[cy*ter.SurfCols+cx] = sandID
		}
	}

	scale := terrainAlbedoScale(w, h)
	img := buildBaseAlbedoImage(ter, gd)

	// Simulate dynamic combat damage: artillery blast -> scorched + collapsed ruin -> rubble
	ter.PaintSurfaceFootprint(nil, vec.V2(30, 32), 5.5, "scorched")
	ter.PaintSurfaceFootprint(nil, vec.V2(38, 28), 4.0, "rubble")

	minX, minY, maxX, maxY, ok := ter.ConsumeDirtySurfaceRect()
	if !ok {
		t.Fatal("expected ConsumeDirtySurfaceRect() ok=true after PaintSurfaceFootprint")
	}

	subPix, rect := updateBaseAlbedoRect(img, ter, gd, scale, minX, minY, maxX, maxY)
	if len(subPix) == 0 || rect.Width <= 0 || rect.Height <= 0 {
		t.Fatalf("updateBaseAlbedoRect returned empty rect: %+v, bytes=%d", rect, len(subPix))
	}

	full := buildBaseAlbedoImage(ter, gd)

	// 1. Verify subPix matches full rebuild byte-for-byte inside rect.
	tx0 := int(rect.X)
	ty0 := int(rect.Y)
	subW := int(rect.Width)
	subH := int(rect.Height)
	for row := 0; row < subH; row++ {
		for col := 0; col < subW; col++ {
			tx := tx0 + col
			ty := ty0 + row
			want := full.RGBAAt(tx, ty)
			gotImg := img.RGBAAt(tx, ty)
			if gotImg != want {
				t.Fatalf("img mismatch inside dirty rect at (%d,%d): got %v, want %v", tx, ty, gotImg, want)
			}
			off := (row*subW + col) * 4
			gotSub := [4]uint8{subPix[off], subPix[off+1], subPix[off+2], subPix[off+3]}
			wantSub := [4]uint8{want.R, want.G, want.B, want.A}
			if gotSub != wantSub {
				t.Fatalf("subPix mismatch at (%d,%d): got %v, want %v", tx, ty, gotSub, wantSub)
			}
		}
	}

	// 2. Verify entire image matches full rebuild (dirty-rect padding covers all blended neighbors).
	mismatches := 0
	for ty := 0; ty < full.Bounds().Dy(); ty++ {
		for tx := 0; tx < full.Bounds().Dx(); tx++ {
			if img.RGBAAt(tx, ty) != full.RGBAAt(tx, ty) {
				mismatches++
			}
		}
	}
	if mismatches != 0 {
		t.Fatalf("full-image parity check found %d mismatched pixels outside dirty rect", mismatches)
	}
}

func rgbDist(a, b [3]float64) float64 {
	dr := a[0] - b[0]
	dg := a[1] - b[1]
	db := a[2] - b[2]
	return math.Sqrt(dr*dr + dg*dg + db*db)
}
