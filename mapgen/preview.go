package mapgen

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// RenderPreview renders a top-down diagnostic PNG showing height bands, hillshading,
// cliffs, water/lava, roads, forests/trees, ruins, walls/fences, tank traps, rock formations,
// bridges, sector borders, markers, abandoned vehicles, and any validation issues.
func RenderPreview(pkg *mapfmt.MapPackage, issues []ValidationIssue, cfg RefineConfig) *image.RGBA {
	w, h := pkg.Meta.Width, pkg.Meta.Height
	sw, sh := pkg.SurfaceCols(), pkg.SurfaceRows()
	img := image.NewRGBA(image.Rect(0, 0, w, h))

	// North-west directional sun
	sun := vec.V3(-0.65, -0.55, 0.52).Norm()
	maxSlope := cfg.MaxSlope
	if maxSlope <= 0 {
		maxSlope = 0.65
	}

	// Precompute simple ray-marched cast shadow per pixel for clear height readability.
	shadow := make([]float64, w*h)
	stepXY := vec.V2(sun.X, sun.Y).Norm()
	tanSun := sun.Z / math.Max(0.1, math.Hypot(sun.X, sun.Y))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			h0 := float64(pkg.Heights[y*w+x])
			inShadow := 0.0
			for d := 2.0; d <= 42.0; d += 1.5 {
				sx := float64(x) + stepXY.X*d
				sy := float64(y) + stepXY.Y*d
				if sx < 0 || sx >= float64(w-1) || sy < 0 || sy >= float64(h-1) {
					break
				}
				shH := float64(pkg.Heights[int(sy)*w+int(sx)])
				rayH := h0 + tanSun*d
				if shH > rayH+0.35 {
					inShadow = 1.0
					break
				}
			}
			shadow[y*w+x] = inShadow
		}
	}

	for y := 0; y < h; y++ {
		cy := clampInt(y/mapfmt.SurfaceCellSize, 0, sh-1)
		for x := 0; x < w; x++ {
			cx := clampInt(x/mapfmt.SurfaceCellSize, 0, sw-1)
			sIdx := cy*sw + cx
			surf := pkg.Surfaces[sIdx]
			hVal := float64(pkg.Heights[y*w+x])

			var r, g, b float64
			if surf == SurfWater {
				depth := vec.Clamp((pkg.Meta.WaterLevel-hVal)/5.5, 0, 1)
				r = vec.Lerp(46, 24, depth)
				g = vec.Lerp(112, 62, depth)
				b = vec.Lerp(164, 108, depth)
			} else if surf == SurfLava {
				r, g, b = 240, 88, 22
			} else {
				// Surface + biome color + subtle water-relative height bands
				r, g, b = previewSurfaceColor(pkg.Meta.Biome, surf)
				relH := math.Max(0, hVal-pkg.Meta.WaterLevel)
				band := math.Floor(relH / 6.0)
				bandLift := vec.Clamp(band*9.0, 0, 45)
				if surf == SurfRoad || surf == SurfConcrete {
					bandLift *= 0.30
				} else if surf == SurfGravelRoad {
					bandLift *= 0.45
				}
				r += bandLift
				g += bandLift * 0.95
				b += bandLift * 0.78

				// Hillshading from gradient
				x0, x1 := clampInt(x-1, 0, w-1), clampInt(x+1, 0, w-1)
				y0, y1 := clampInt(y-1, 0, h-1), clampInt(y+1, 0, h-1)
				gx := float64(pkg.Heights[y*w+x1]-pkg.Heights[y*w+x0]) / float64(maxInt(1, x1-x0))
				gy := float64(pkg.Heights[y1*w+x]-pkg.Heights[y0*w+x]) / float64(maxInt(1, y1-y0))
				normal := vec.V3(-gx, -gy, 1.0).Norm()
				ndotl := math.Max(0, normal.Dot(sun))
				shade := 0.58 + 0.55*ndotl
				if shadow[y*w+x] > 0.5 {
					shade *= 0.72
				}
				r *= shade
				g *= shade
				b *= shade

				// Contour lines every 3 units above WaterLevel (skip on paved roads, gravel roads, and concrete pads)
				if surf != SurfRoad && surf != SurfGravelRoad && surf != SurfConcrete {
					mod := math.Mod(relH, 3.0)
					if mod < 0.22 {
						r *= 0.86
						g *= 0.86
						b *= 0.86
					}
				}

				// Dark sheer-cliff outline (only truly sheer rock cliffs > maxSlope*1.85; smooth impassable slopes keep natural hillshading)
				slope := math.Hypot(gx, gy)
				if slope > maxSlope*1.85 {
					t := vec.Clamp((slope-maxSlope*1.85)/0.85, 0, 1)
					r = vec.Lerp(r, 38, 0.62*t)
					g = vec.Lerp(g, 36, 0.62*t)
					b = vec.Lerp(b, 34, 0.62*t)
				}
			}

			// Subtle home-sector team tint + sector border lines
			if len(pkg.SectorGrid) == sw*sh {
				sid := pkg.SectorGrid[sIdx]
				if int(sid) >= 0 && int(sid) < len(pkg.Meta.Sectors) {
					hp := pkg.Meta.Sectors[sid].HomePlayer
					if hp == 0 {
						r = vec.Lerp(r, 70, 0.16)
						g = vec.Lerp(g, 140, 0.16)
						b = vec.Lerp(b, 235, 0.16)
					} else if hp == 1 {
						r = vec.Lerp(r, 230, 0.16)
						g = vec.Lerp(g, 75, 0.16)
						b = vec.Lerp(b, 70, 0.16)
					}
				}
				if isSectorBorder(pkg.SectorGrid, sw, sh, cx, cy) {
					r = vec.Lerp(r, 245, 0.35)
					g = vec.Lerp(g, 245, 0.35)
					b = vec.Lerp(b, 220, 0.35)
				}
			}

			img.SetRGBA(x, y, color.RGBA{
				R: clampByte(r),
				G: clampByte(g),
				B: clampByte(b),
				A: 255,
			})
		}
	}

	// Draw bridges over water/lava/ravines (intact decks vs. collapsed ruined pier stubs)
	highwayBridgeCol := color.RGBA{R: 158, G: 156, B: 148, A: 255}
	countryBridgeCol := color.RGBA{R: 162, G: 132, B: 102, A: 255}
	ruinedBridgeCol := color.RGBA{R: 88, G: 76, B: 68, A: 255}
	for _, br := range pkg.Meta.Bridges {
		col := highwayBridgeCol
		if br.Style == "country" {
			col = countryBridgeCol
		}
		for _, seg := range br.Segments {
			halfW := seg.Width * 0.5
			if halfW <= 0 {
				halfW = br.Width * 0.5
			}
			if halfW <= 0 {
				halfW = 3.0
			}
			halfL := seg.Length * 0.5
			if halfL <= 0 {
				halfL = 4.2
			}
			if seg.Destroyed {
				drawDisc(img, seg.Pos.X, seg.Pos.Y, 1.8, ruinedBridgeCol)
				continue
			}
			poly := makeRectPoly(seg.Pos, halfL, halfW, seg.Angle)
			drawFilledPoly(img, poly, col)
		}
	}

	// Draw obstacles differentiated by type
	for _, obs := range pkg.Meta.Obstacles {
		var col color.RGBA
		switch obs.Type {
		case "building":
			col = color.RGBA{R: 172, G: 164, B: 152, A: 255}
		case "ruin":
			col = color.RGBA{R: 146, G: 122, B: 102, A: 255}
		case "foundation":
			col = color.RGBA{R: 124, G: 122, B: 114, A: 255}
		case "bush":
			col = color.RGBA{R: 58, G: 118, B: 46, A: 255}
		case "reeds":
			col = color.RGBA{R: 112, G: 128, B: 64, A: 255}
		case "wall":
			col = color.RGBA{R: 186, G: 184, B: 176, A: 255}
		case "fence":
			col = color.RGBA{R: 172, G: 154, B: 118, A: 255}
		case "tank_trap":
			col = color.RGBA{R: 46, G: 50, B: 58, A: 255}
		case "fuel_tank":
			col = color.RGBA{R: 184, G: 76, B: 48, A: 255}
		case "radio_mast":
			col = color.RGBA{R: 204, G: 112, B: 64, A: 255}
		case "cargo_prop":
			col = color.RGBA{R: 96, G: 118, B: 126, A: 255}
		case "boulder":
			col = color.RGBA{R: 108, G: 98, B: 88, A: 255}
		default: // "rock"
			col = color.RGBA{R: 72, G: 70, B: 66, A: 255}
		}
		drawFilledPoly(img, obs.Polygon, col)
	}

	// Draw burned-out battle wrecks (charred orange-brown hulls)
	for _, bw := range pkg.Meta.BattleWrecks {
		drawRect(img, bw.Pos.X, bw.Pos.Y, 3.0, color.RGBA{56, 36, 28, 255})
		drawRect(img, bw.Pos.X, bw.Pos.Y, 1.8, color.RGBA{148, 78, 42, 255})
	}

	// Draw forest trees (shadowed dark-green canopy discs)
	treeShadowCol := color.RGBA{R: 18, G: 46, B: 22, A: 255}
	treeCanopyCol := color.RGBA{R: 34, G: 98, B: 42, A: 255}
	for _, tr := range pkg.Meta.Trees {
		rad := vec.Clamp(tr.TrunkRadius*4.2, 2.0, 3.8)
		drawDisc(img, tr.Pos.X+1.2, tr.Pos.Y+1.2, rad, treeShadowCol)
		drawDisc(img, tr.Pos.X, tr.Pos.Y, rad, treeCanopyCol)
	}

	// Draw artifact POI spots (purple diamonds)
	for name, pt := range pkg.Meta.Spots {
		if len(name) >= 8 && name[:8] == "artifact" {
			drawDiamond(img, pt.X, pt.Y, 4.4, color.RGBA{42, 18, 58, 255})
			drawDiamond(img, pt.X, pt.Y, 3.0, color.RGBA{196, 112, 255, 255})
		}
	}

	// Draw abandoned vehicles (bright cyan diamonds with dark border)
	for _, veh := range pkg.Meta.AbandonedVehicles {
		drawDiamond(img, veh.Pos.X, veh.Pos.Y, 4.8, color.RGBA{24, 34, 42, 255})
		drawDiamond(img, veh.Pos.X, veh.Pos.Y, 3.4, color.RGBA{72, 232, 224, 255})
	}

	// Draw sectors flags, factories, and HQs
	for _, sec := range pkg.Meta.Sectors {
		if sec.HasFlag {
			drawDisc(img, sec.FlagPos.X, sec.FlagPos.Y, 3.5, color.RGBA{255, 224, 64, 255})
		}
	}
	// Draw multi-building sector facility complexes (Factories, Power Stations, Radars, Repair Facilities)
	for _, fc := range pkg.Meta.ResolvedFacilities() {
		for _, mod := range fc.Modules {
			switch fc.Kind {
			case mapfmt.FacilityPowerStation:
				drawRect(img, mod.Pos.X, mod.Pos.Y, 5.2, color.RGBA{46, 38, 12, 255})
				drawRect(img, mod.Pos.X, mod.Pos.Y, 4.0, color.RGBA{252, 212, 54, 255})
			case mapfmt.FacilityRadar:
				drawDisc(img, mod.Pos.X, mod.Pos.Y, 4.6, color.RGBA{18, 46, 58, 255})
				drawDisc(img, mod.Pos.X, mod.Pos.Y, 3.4, color.RGBA{72, 224, 252, 255})
			case mapfmt.FacilityRepair:
				drawRect(img, mod.Pos.X, mod.Pos.Y, 5.0, color.RGBA{18, 48, 28, 255})
				drawRect(img, mod.Pos.X, mod.Pos.Y, 3.8, color.RGBA{72, 224, 118, 255})
			default: // Vehicle / Robot Factory halls
				drawRect(img, mod.Pos.X, mod.Pos.Y, 5.2, color.RGBA{56, 34, 14, 255})
				drawRect(img, mod.Pos.X, mod.Pos.Y, 4.2, color.RGBA{235, 165, 48, 255})
			}
		}
	}
	for _, hq := range pkg.Meta.HQs {
		col := color.RGBA{64, 155, 255, 255}
		if hq.Player == 1 {
			col = color.RGBA{245, 76, 76, 255}
		}
		drawRect(img, hq.Pos.X, hq.Pos.Y, 6.5, col)
	}

	// Draw validation errors in bright red X
	cellSize := 16
	if csParam, ok := paramInt(pkg.Meta.Parameters, "cellSize"); ok && csParam > 0 {
		cellSize = csParam
	}
	for _, iss := range issues {
		c := cellCenter(iss.SketchCell[0], iss.SketchCell[1], cellSize)
		drawCross(img, c.X, c.Y, 7, color.RGBA{255, 32, 32, 255})
	}

	return img
}

// SavePreviewPNG renders and writes the preview PNG to outPath.
func SavePreviewPNG(outPath string, pkg *mapfmt.MapPackage, issues []ValidationIssue, cfg RefineConfig) error {
	img := RenderPreview(pkg, issues, cfg)
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func previewSurfaceColor(biome string, surf uint8) (float64, float64, float64) {
	switch surf {
	case SurfRoad:
		switch biome {
		case "arctic":
			return 102, 110, 120
		case "volcanic":
			return 98, 92, 88
		case "desert":
			return 108, 102, 94
		case "abandoned_earth":
			return 80, 83, 90
		default:
			return 96, 98, 102
		}
	case SurfGravelRoad:
		switch biome {
		case "arctic":
			return 144, 148, 152
		case "volcanic":
			return 118, 110, 102
		case "desert":
			return 168, 148, 118
		case "abandoned_earth":
			return 156, 152, 140
		default:
			return 152, 146, 132
		}
	case SurfScree:
		switch biome {
		case "desert":
			return 174, 148, 114
		case "arctic":
			return 132, 140, 150
		case "volcanic":
			return 108, 98, 92
		default:
			return 136, 134, 126
		}
	case SurfForestFloor:
		switch biome {
		case "desert":
			return 142, 132, 92
		case "arctic":
			return 112, 134, 132
		case "volcanic":
			return 70, 68, 56
		default:
			return 78, 100, 56
		}
	case SurfMud:
		return 96, 78, 56
	case SurfMarsh:
		switch biome {
		case "desert":
			return 108, 114, 72
		case "arctic":
			return 92, 116, 112
		case "volcanic":
			return 68, 70, 58
		default:
			return 72, 102, 62
		}
	case SurfSwamp:
		switch biome {
		case "desert":
			return 78, 86, 54
		case "arctic":
			return 64, 86, 86
		case "volcanic":
			return 50, 52, 44
		default:
			return 46, 72, 48
		}
	case SurfSand:
		return 204, 184, 134
	case SurfSnow:
		return 226, 234, 242
	case SurfRock:
		if biome == "desert" {
			return 152, 122, 92
		}
		if biome == "volcanic" {
			return 92, 84, 80
		}
		return 116, 118, 112
	case SurfRubble:
		return 128, 120, 112
	case SurfConcrete:
		switch biome {
		case "desert":
			return 172, 162, 144
		case "arctic":
			return 160, 168, 176
		case "volcanic":
			return 130, 126, 122
		default:
			return 158, 158, 152
		}
	case SurfScorched:
		if biome == "volcanic" {
			return 44, 38, 36
		}
		return 60, 54, 48
	}
	switch biome {
	case "desert":
		return 206, 178, 126
	case "arctic":
		return 212, 224, 234
	case "volcanic":
		return 88, 80, 76
	case "zstyle":
		return 112, 142, 74
	default:
		return 102, 138, 82
	}
}

func isSectorBorder(grid []int16, sw, sh, cx, cy int) bool {
	s := grid[cy*sw+cx]
	if cx+1 < sw && grid[cy*sw+cx+1] != s {
		return true
	}
	if cy+1 < sh && grid[(cy+1)*sw+cx] != s {
		return true
	}
	return false
}

func drawFilledPoly(img *image.RGBA, poly []vec.Vec2, col color.RGBA) {
	if len(poly) < 3 {
		return
	}
	b := img.Bounds()
	minX, maxX := b.Max.X, b.Min.X
	minY, maxY := b.Max.Y, b.Min.Y
	for _, p := range poly {
		if int(p.X) < minX {
			minX = int(p.X)
		}
		if int(p.X)+1 > maxX {
			maxX = int(p.X) + 1
		}
		if int(p.Y) < minY {
			minY = int(p.Y)
		}
		if int(p.Y)+1 > maxY {
			maxY = int(p.Y) + 1
		}
	}
	minX = clampInt(minX, b.Min.X, b.Max.X-1)
	maxX = clampInt(maxX, b.Min.X, b.Max.X-1)
	minY = clampInt(minY, b.Min.Y, b.Max.Y-1)
	maxY = clampInt(maxY, b.Min.Y, b.Max.Y-1)
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			if pointInConvexPoly(vec.V2(float64(x)+0.5, float64(y)+0.5), poly) {
				img.SetRGBA(x, y, col)
			}
		}
	}
}

func drawDisc(img *image.RGBA, cx, cy, r float64, col color.RGBA) {
	b := img.Bounds()
	for y := int(cy - r - 1); y <= int(cy + r + 1); y++ {
		for x := int(cx - r - 1); x <= int(cx + r + 1); x++ {
			if x < b.Min.X || x >= b.Max.X || y < b.Min.Y || y >= b.Max.Y {
				continue
			}
			if math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy) <= r {
				img.SetRGBA(x, y, col)
			}
		}
	}
}

func drawDiamond(img *image.RGBA, cx, cy, r float64, col color.RGBA) {
	b := img.Bounds()
	for y := int(cy - r - 1); y <= int(cy + r + 1); y++ {
		for x := int(cx - r - 1); x <= int(cx + r + 1); x++ {
			if x < b.Min.X || x >= b.Max.X || y < b.Min.Y || y >= b.Max.Y {
				continue
			}
			if math.Abs(float64(x)+0.5-cx)+math.Abs(float64(y)+0.5-cy) <= r {
				img.SetRGBA(x, y, col)
			}
		}
	}
}

func drawRect(img *image.RGBA, cx, cy, half float64, col color.RGBA) {
	b := img.Bounds()
	for y := int(cy - half); y <= int(cy + half); y++ {
		for x := int(cx - half); x <= int(cx + half); x++ {
			if x < b.Min.X || x >= b.Max.X || y < b.Min.Y || y >= b.Max.Y {
				continue
			}
			img.SetRGBA(x, y, col)
		}
	}
}

func drawCross(img *image.RGBA, cx, cy float64, size int, col color.RGBA) {
	b := img.Bounds()
	for d := -size; d <= size; d++ {
		pts := [2][2]int{
			{int(cx) + d, int(cy) + d},
			{int(cx) + d, int(cy) - d},
		}
		for _, p := range pts {
			if p[0] >= b.Min.X && p[0] < b.Max.X && p[1] >= b.Min.Y && p[1] < b.Max.Y {
				img.SetRGBA(p[0], p[1], col)
			}
		}
	}
}

func clampByte(v float64) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}
