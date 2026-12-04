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
// cliffs, water, rock formations, sector borders, markers, and any validation issues.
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
				depth := vec.Clamp((pkg.Meta.WaterLevel-hVal)/2.0, 0, 1)
				r = vec.Lerp(46, 24, depth)
				g = vec.Lerp(112, 62, depth)
				b = vec.Lerp(164, 108, depth)
			} else {
				// Base biome color + subtle height bands
				r, g, b = previewSurfaceColor(pkg.Meta.Biome, surf)
				band := math.Floor(hVal / 6.0)
				bandLift := vec.Clamp(band*10.0, 0, 50)
				r += bandLift
				g += bandLift * 0.95
				b += bandLift * 0.75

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

				// Contour lines every 3 units
				mod := math.Mod(hVal, 3.0)
				if mod < 0.22 {
					r *= 0.86
					g *= 0.86
					b *= 0.86
				}

				// Dark cliff outline
				slope := math.Hypot(gx, gy)
				if slope > maxSlope {
					t := vec.Clamp((slope-maxSlope)/0.6, 0, 1)
					r = vec.Lerp(r, 38, 0.65*t)
					g = vec.Lerp(g, 36, 0.65*t)
					b = vec.Lerp(b, 34, 0.65*t)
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

	// Draw rock formations
	rockCol := color.RGBA{R: 72, G: 70, B: 66, A: 255}
	for _, obs := range pkg.Meta.Obstacles {
		drawFilledPoly(img, obs.Polygon, rockCol)
	}

	// Draw sectors flags, factories, and HQs
	for _, sec := range pkg.Meta.Sectors {
		if sec.HasFlag {
			drawDisc(img, sec.FlagPos.X, sec.FlagPos.Y, 3.5, color.RGBA{255, 224, 64, 255})
		}
	}
	for _, fac := range pkg.Meta.Factories {
		drawRect(img, fac.Pos.X, fac.Pos.Y, 4.5, color.RGBA{235, 165, 48, 255})
	}
	for _, hq := range pkg.Meta.HQs {
		col := color.RGBA{64, 155, 255, 255}
		if hq.Player == 1 {
			col = color.RGBA{245, 76, 76, 255}
		}
		drawRect(img, hq.Pos.X, hq.Pos.Y, 6.0, col)
	}

	// Draw validation errors in bright red X
	cellSize := 16
	if csParam, ok := pkg.Meta.Parameters["cellSize"].(int); ok && csParam > 0 {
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
	if surf == SurfRock {
		return 116, 118, 112
	}
	switch biome {
	case "desert":
		return 206, 178, 126
	case "arctic":
		return 212, 224, 234
	case "volcanic":
		return 88, 80, 76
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
