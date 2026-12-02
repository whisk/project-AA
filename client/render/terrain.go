package render

import (
	"image"
	"image/color"
	"math"
	"runtime"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

const (
	chunkSize = 64
)

const terrainVS = `#version 330

in vec3 vertexPosition;
in vec2 vertexTexCoord;
in vec3 vertexNormal;

uniform mat4 mvp;
uniform mat4 matModel;

out vec3 fragWorldPos;
out vec2 fragTexCoord;
out vec3 fragNormal;

void main() {
    vec4 wp = matModel * vec4(vertexPosition, 1.0);
    fragWorldPos = wp.xyz;
    fragTexCoord = vertexTexCoord;
    fragNormal = normalize(mat3(matModel) * vertexNormal);
    gl_Position = mvp * vec4(vertexPosition, 1.0);
}
`

const terrainFS = `#version 330

in vec3 fragWorldPos;
in vec2 fragTexCoord;
in vec3 fragNormal;

uniform sampler2D texture0; // albedo + biome grain + sector tint/borders
uniform sampler2D texture1; // R=cast shadow, G=cliff edge/AO, B=water depth

uniform vec3 sunDir;
uniform float contourInterval;
uniform float heightBandInterval;
uniform float waterLevel;
uniform vec3 highTint;
uniform vec3 cliffEdgeColor;

out vec4 finalColor;

void main() {
    vec3 albedo = texture(texture0, fragTexCoord).rgb;
    vec3 cue = texture(texture1, fragTexCoord).rgb;

    float shadow = cue.r;     // 1.0 = sunlit, 0.0 = cast shadow
    float cliffAO = cue.g;    // 1.0 = open, lower = cliff edge / base AO
    float waterMask = cue.b;  // > 0.05 = underwater

    vec3 N = normalize(fragNormal);
    vec3 L = normalize(sunDir);

    float h = fragWorldPos.y;
    float relH = max(0.0, h - waterLevel);

    // 1. Height bands: smooth elevation ramp with subtle terrace contrast aligned to relH
    float bandPos = relH / max(1.0, heightBandInterval);
    float bandIdx = floor(bandPos);
    float bandSmooth = bandIdx + smoothstep(0.82, 1.0, fract(bandPos));
    float bandT = clamp(bandSmooth * 0.17, 0.0, 0.56);
    vec3 landCol = mix(albedo, highTint, bandT);
    landCol *= (0.90 + clamp(bandSmooth * 0.07, 0.0, 0.24));

    // 2. Hillshading from NW directional sun + cast shadows
    float ndotl = clamp(dot(N, L), 0.0, 1.0);
    vec3 ambient = vec3(0.48, 0.52, 0.57);
    vec3 sunLight = vec3(0.76, 0.73, 0.65) * (0.20 + 0.80 * ndotl) * mix(0.30, 1.0, shadow);
    landCol *= (ambient + sunLight);

    // 3. Anti-aliased contour lines aligned with height bands (using screen-space derivatives)
    float slope = length(N.xz) / max(0.05, N.y);
    if (contourInterval > 0.1) {
        float cCoord = relH / contourInterval;
        float distMinor = abs(fract(cCoord + 0.5) - 0.5) / max(fwidth(cCoord), 0.0001);
        float minorLine = 1.0 - smoothstep(0.45, 1.30, distMinor);

        float mCoord = relH / max(1.0, heightBandInterval);
        float distMajor = abs(fract(mCoord + 0.5) - 0.5) / max(fwidth(mCoord), 0.0001);
        float majorLine = 1.0 - smoothstep(0.55, 1.45, distMajor);

        float flatMask = 1.0 - smoothstep(0.42, 0.75, slope);
        float dryMask = 1.0 - smoothstep(0.02, 0.14, waterMask);
        landCol *= 1.0 - minorLine * 0.085 * flatMask * dryMask;
        landCol *= 1.0 - majorLine * 0.14 * flatMask * dryMask;
    }

    // 4. Cliff crest dark outline + darkened base AO band
    float cliffFactor = clamp(1.0 - cliffAO, 0.0, 1.0);
    landCol = mix(landCol, cliffEdgeColor, cliffFactor * 0.75);

    // 5. Smooth land-to-water shoreline blend (no hard cutoff hairline)
    float waterBlend = smoothstep(0.04, 0.20, waterMask);
    if (waterBlend > 0.001) {
        float depth = clamp((waterMask - 0.08) / 0.92, 0.0, 1.0);
        vec3 shallowCol = albedo * 1.08;
        vec3 deepCol = albedo * 0.48;
        vec3 waterCol = mix(shallowCol, deepCol, depth);
        float shoreRipple = smoothstep(0.28, 0.04, depth) * smoothstep(0.0, 0.18, waterBlend);
        waterCol = mix(waterCol, shallowCol * 1.18, shoreRipple * 0.28);
        waterCol *= mix(0.68, 1.0, shadow);
        landCol = mix(landCol, waterCol, waterBlend);
    }

    finalColor = vec4(clamp(landCol, 0.0, 1.0), 1.0);
}
`

type meshBuf struct {
	mesh rl.Mesh
}

func (mb *meshBuf) unload() {
	rl.UnloadMesh(&mb.mesh)
}

type terrainChunk struct {
	minX, minY float64
	maxX, maxY float64
	lod0       meshBuf // 1-unit step
	lod1       meshBuf // 2-unit step (when zoomed out)
}

// TerrainRenderer renders the chunked 3D heightmap terrain with all height cues,
// rock formations, and map markers.
type TerrainRenderer struct {
	ter *terrain.Terrain

	chunks        []terrainChunk
	sectorBorders []sectorPolyline

	shader          rl.Shader
	material        rl.Material
	albedoTex       rl.Texture2D
	cueTex          rl.Texture2D
	locCueTex       int32
	locSunDir       int32
	locContour      int32
	locBand         int32
	locWaterLevel   int32
	locHighTint     int32
	locCliffEdgeCol int32

	VisibleChunks int
	TotalChunks   int
	ActiveLOD     int
}

// NewTerrainRenderer builds chunked meshes, precomputed shadow/cue textures, and the GLSL 330 shader.
func NewTerrainRenderer(view sim.View) *TerrainRenderer {
	ter := view.Terrain()
	gd := view.GameData()

	tr := &TerrainRenderer{ter: ter}

	// 1. Load GLSL #version 330 terrain shader
	tr.shader = rl.LoadShaderFromMemory(terrainVS, terrainFS)
	tr.locCueTex = rl.GetShaderLocation(tr.shader, "texture1")
	tr.locSunDir = rl.GetShaderLocation(tr.shader, "sunDir")
	tr.locContour = rl.GetShaderLocation(tr.shader, "contourInterval")
	tr.locBand = rl.GetShaderLocation(tr.shader, "heightBandInterval")
	tr.locWaterLevel = rl.GetShaderLocation(tr.shader, "waterLevel")
	tr.locHighTint = rl.GetShaderLocation(tr.shader, "highTint")
	tr.locCliffEdgeCol = rl.GetShaderLocation(tr.shader, "cliffEdgeColor")

	// Set static shader uniforms from physics.json and biome palette
	// Map sim sunDir (X east, Y south, Z up) to raylib (X east, Y up, Z south)
	s := gd.Physics.SunDir
	// Sun direction points TOWARD the light source (north-west and up: -X, +Y_up, -Z_north)
	sunVec := vec.V3(s[0], s[2], s[1]).Norm()
	rl.SetShaderValue(tr.shader, tr.locSunDir, []float32{float32(sunVec.X), float32(sunVec.Y), float32(sunVec.Z)}, rl.ShaderUniformVec3)
	rl.SetShaderValue(tr.shader, tr.locContour, []float32{float32(gd.Physics.ContourInterval)}, rl.ShaderUniformFloat)
	rl.SetShaderValue(tr.shader, tr.locBand, []float32{float32(gd.Physics.HeightBandInterval)}, rl.ShaderUniformFloat)
	rl.SetShaderValue(tr.shader, tr.locWaterLevel, []float32{float32(ter.WaterLevel)}, rl.ShaderUniformFloat)

	biome := gd.Surfaces.Biome(ter.Biome)
	rl.SetShaderValue(tr.shader, tr.locHighTint, rgbToFloat3(biome.HighTint), rl.ShaderUniformVec3)
	rl.SetShaderValue(tr.shader, tr.locCliffEdgeCol, rgbToFloat3(biome.CliffEdge), rl.ShaderUniformVec3)

	// 2. Build albedo/sector texture and shadow/cliff-AO/water cue texture
	albedoImg := buildAlbedoImage(view)
	cueImg := buildCueImage(ter, gd)

	tr.albedoTex = uploadRGBA(albedoImg)
	tr.cueTex = uploadRGBA(cueImg)
	rl.SetTextureFilter(tr.albedoTex, rl.FilterBilinear)
	rl.SetTextureWrap(tr.albedoTex, rl.WrapClamp)
	rl.SetTextureFilter(tr.cueTex, rl.FilterBilinear)
	rl.SetTextureWrap(tr.cueTex, rl.WrapClamp)

	tr.material = rl.LoadMaterialDefault()
	tr.material.Shader = tr.shader
	tr.material.GetMap(rl.MapDiffuse).Texture = tr.albedoTex
	tr.material.GetMap(rl.MapSpecular).Texture = tr.cueTex

	// 3. Build 64x64 chunked meshes with LOD 0 (1u) and LOD 1 (2u)
	for cy := 0; cy < ter.Height-1; cy += chunkSize {
		y1 := cy + chunkSize
		if y1 > ter.Height-1 {
			y1 = ter.Height - 1
		}
		for cx := 0; cx < ter.Width-1; cx += chunkSize {
			x1 := cx + chunkSize
			if x1 > ter.Width-1 {
				x1 = ter.Width - 1
			}
			ch := terrainChunk{
				minX: float64(cx),
				minY: float64(cy),
				maxX: float64(x1),
				maxY: float64(y1),
				lod0: buildChunkMesh(ter, cx, cy, x1, y1, 1),
				lod1: buildChunkMesh(ter, cx, cy, x1, y1, 2),
			}
			tr.chunks = append(tr.chunks, ch)
		}
	}
	tr.TotalChunks = len(tr.chunks)
	tr.sectorBorders = buildSectorBorderPolylines(ter)
	return tr
}

// Unload frees GPU meshes, textures, and shader.
func (tr *TerrainRenderer) Unload() {
	for i := range tr.chunks {
		tr.chunks[i].lod0.unload()
		tr.chunks[i].lod1.unload()
	}
	tr.chunks = nil
	rl.UnloadTexture(tr.albedoTex)
	rl.UnloadTexture(tr.cueTex)
	rl.UnloadShader(tr.shader)
}

// Draw renders visible terrain chunks, rock formations, and map markers inside an active BeginMode3D block.
func (tr *TerrainRenderer) Draw(view sim.View, minX, minY, maxX, maxY, orthoHeight float64) {
	ter := view.Terrain()
	ident := rl.MatrixIdentity()

	useLOD1 := orthoHeight > 320.0
	if useLOD1 {
		tr.ActiveLOD = 1
	} else {
		tr.ActiveLOD = 0
	}

	vis := 0
	for i := range tr.chunks {
		ch := &tr.chunks[i]
		if ch.maxX < minX || ch.minX > maxX || ch.maxY < minY || ch.minY > maxY {
			continue
		}
		if useLOD1 {
			rl.DrawMesh(ch.lod1.mesh, tr.material, ident)
		} else {
			rl.DrawMesh(ch.lod0.mesh, tr.material, ident)
		}
		vis++
	}
	tr.VisibleChunks = vis

	// Draw thin vector sector border polylines draped over terrain
	drawSectorBorders(tr.sectorBorders, minX, minY, maxX, maxY)

	// Draw rock formations (flat-shaded tapered low-poly prisms)
	drawRockFormations(ter, minX, minY, maxX, maxY)

	// Draw HQs, factories, and sector flags
	drawMapMarkers(view, minX, minY, maxX, maxY)
}

func buildChunkMesh(ter *terrain.Terrain, x0, y0, x1, y1, step int) meshBuf {
	cols := (x1-x0+step-1)/step + 1
	rows := (y1-y0+step-1)/step + 1
	gridCount := cols * rows

	gridPos := make([][3]float32, gridCount)
	gridNorm := make([][3]float32, gridCount)
	gridUV := make([][2]float32, gridCount)

	invW := 1.0 / float64(ter.Width-1)
	invH := 1.0 / float64(ter.Height-1)

	gi := 0
	for r := 0; r < rows; r++ {
		wy := y0 + r*step
		if wy > y1 {
			wy = y1
		}
		for c := 0; c < cols; c++ {
			wx := x0 + c*step
			if wx > x1 {
				wx = x1
			}
			hVal := ter.HeightAt(float64(wx), float64(wy))
			if hVal < ter.WaterLevel {
				hVal = ter.WaterLevel
			}
			n := ter.NormalAt(float64(wx), float64(wy))

			// Sim (X, Y, Z_up) -> Raylib (X, Y_up=Z, Z=Y)
			gridPos[gi] = [3]float32{float32(wx), float32(hVal), float32(wy)}
			gridNorm[gi] = [3]float32{float32(n.X), float32(n.Z), float32(n.Y)}
			gridUV[gi] = [2]float32{float32(float64(wx) * invW), float32(float64(wy) * invH)}
			gi++
		}
	}

	// Build non-indexed triangle buffers so raylib uploads VBOs cleanly and no Go pointers
	// remain inside rl.Mesh after UploadMesh.
	tCount := (cols - 1) * (rows - 1) * 2
	vCount := tCount * 3
	verts := make([]float32, vCount*3)
	norms := make([]float32, vCount*3)
	uvs := make([]float32, vCount*2)

	vi := 0
	emit := func(idx int) {
		p := gridPos[idx]
		n := gridNorm[idx]
		u := gridUV[idx]
		verts[vi*3+0], verts[vi*3+1], verts[vi*3+2] = p[0], p[1], p[2]
		norms[vi*3+0], norms[vi*3+1], norms[vi*3+2] = n[0], n[1], n[2]
		uvs[vi*2+0], uvs[vi*2+1] = u[0], u[1]
		vi++
	}

	for r := 0; r < rows-1; r++ {
		for c := 0; c < cols-1; c++ {
			i0 := r*cols + c
			i1 := r*cols + c + 1
			i2 := (r+1)*cols + c
			i3 := (r+1)*cols + c + 1

			// CCW winding facing +Y up (+X east, +Z south)
			emit(i0)
			emit(i2)
			emit(i1)

			emit(i1)
			emit(i2)
			emit(i3)
		}
	}

	m := rl.Mesh{
		VertexCount:   int32(vCount),
		TriangleCount: int32(tCount),
		Vertices:      &verts[0],
		Normals:       &norms[0],
		Texcoords:     &uvs[0],
	}

	var pinner runtime.Pinner
	pinner.Pin(&verts[0])
	pinner.Pin(&norms[0])
	pinner.Pin(&uvs[0])
	rl.UploadMesh(&m, false)
	pinner.Unpin()

	// VBOs are now resident on the GPU; nil Go-owned pointers so DrawMesh/UnloadMesh stay cgo-safe.
	m.Vertices = nil
	m.Normals = nil
	m.Texcoords = nil

	return meshBuf{mesh: m}
}

func buildAlbedoImage(view sim.View) *image.RGBA {
	ter := view.Terrain()
	gd := view.GameData()
	biome := gd.Surfaces.Biome(ter.Biome)
	w, h := ter.Width, ter.Height
	sw, sh := ter.SurfCols, ter.SurfRows
	img := image.NewRGBA(image.Rect(0, 0, w, h))

	baseRGB := biome.Colors[biome.BaseSurface]
	rockRGB, hasRock := biome.Colors["rock"]
	if !hasRock {
		rockRGB = baseRGB
	}

	for y := 0; y < h; y++ {
		cy := clampInt(y/mapfmt.SurfaceCellSize, 0, sh-1)
		for x := 0; x < w; x++ {
			cx := clampInt(x/mapfmt.SurfaceCellSize, 0, sw-1)
			sDef := ter.SurfaceAt(float64(x), float64(y))

			var r, g, b float64
			// Blend grass/base -> rock smoothly per pixel from continuous slope rather than
			// snapping to discrete 2x2 surface-grid cells along ramps and cliffs.
			if sDef.Name == biome.BaseSurface || sDef.Name == "rock" || sDef.Name == "ground" {
				sl := ter.SlopeAt(float64(x), float64(y))
				rockT := vec.Smoothstep(gd.Physics.GentleMaxSlope*1.10, gd.Physics.MaxSlope*1.05, sl)
				r = vec.Lerp(float64(baseRGB[0]), float64(rockRGB[0]), rockT)
				g = vec.Lerp(float64(baseRGB[1]), float64(rockRGB[1]), rockT)
				b = vec.Lerp(float64(baseRGB[2]), float64(rockRGB[2]), rockT)
			} else {
				rgb, ok := biome.Colors[sDef.Name]
				if !ok {
					rgb = baseRGB
				}
				r, g, b = float64(rgb[0]), float64(rgb[1]), float64(rgb[2])
			}

			// Subtle deterministic organic grain on land so surfaces feel tactile, not plastic
			if sDef.Name != "water" && sDef.Name != "lava" {
				grain := hashNoise(x, y) * 7.0
				r += grain
				g += grain
				b += grain * 0.8
			}

			// Z-style sector ownership tint (borders are drawn separately as thin vector polylines)
			if len(ter.SectorGrid) == sw*sh {
				sid := int(ter.SectorGrid[cy*sw+cx])
				owner := view.SectorOwner(sid)
				if owner == 0 {
					r = vec.Lerp(r, 64, 0.16)
					g = vec.Lerp(g, 148, 0.16)
					b = vec.Lerp(b, 240, 0.16)
				} else if owner == 1 {
					r = vec.Lerp(r, 236, 0.16)
					g = vec.Lerp(g, 74, 0.16)
					b = vec.Lerp(b, 70, 0.16)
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
	return img
}

// buildCueImage precomputes:
//   - R: directional cast shadow (marched along NW sun vector)
//   - G: cliff crest dark outline + cliff base ambient occlusion
//   - B: water depth mask
func buildCueImage(ter *terrain.Terrain, gd *data.GameData) *image.RGBA {
	w, h := ter.Width, ter.Height
	img := image.NewRGBA(image.Rect(0, 0, w, h))

	s := gd.Physics.SunDir
	// In sim coordinates: sun is toward (s[0], s[1], s[2]) with s[2] > 0
	stepXY := vec.V2(s[0], s[1]).Norm()
	horiz := math.Hypot(s[0], s[1])
	tanElev := s[2] / math.Max(0.1, horiz)
	maxSlope := gd.Physics.MaxSlope

	// Precompute per-pixel slope for cliff crest / base AO detection
	slopes := make([]float32, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			slopes[y*w+x] = float32(ter.SlopeAt(float64(x), float64(y)))
		}
	}

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			h0 := float64(ter.Heights[y*w+x])
			surf := ter.SurfaceAt(float64(x), float64(y))

			// 1. Cast shadow raymarch toward NW sun (0.5-unit bilinear steps avoid dotted trails)
			baseH := math.Max(h0, ter.WaterLevel)
			shadowVal := 1.0
			for d := 0.75; d <= 52.0; d += 0.5 {
				sx := float64(x) + stepXY.X*d
				sy := float64(y) + stepXY.Y*d
				if sx < 0 || sx >= float64(w-1) || sy < 0 || sy >= float64(h-1) {
					break
				}
				shH := ter.HeightAt(sx, sy)
				rayH := baseH + tanElev*d
				if shH > rayH+0.25 {
					shadowVal = 0.0
					break
				}
			}

			// 2. Smooth cliff crest outline + base AO (continuous in slope so cliff cheeks taper cleanly)
			sl := float64(slopes[y*w+x])
			cliffFace := vec.Smoothstep(maxSlope*0.88, maxSlope*1.65, sl)
			cliffAO := 1.0 - 0.78*cliffFace
			if cliffFace < 0.6 {
				for dy := -3; dy <= 3; dy++ {
					ny := y + dy
					if ny < 0 || ny >= h {
						continue
					}
					for dx := -3; dx <= 3; dx++ {
						nx := x + dx
						if nx < 0 || nx >= w {
							continue
						}
						nsl := float64(slopes[ny*w+nx])
						if nsl > maxSlope*0.95 && float64(ter.Heights[ny*w+nx]) > h0+1.2 {
							nStrength := vec.Smoothstep(maxSlope*0.95, maxSlope*1.45, nsl)
							dist := math.Hypot(float64(dx), float64(dy))
							if dist <= 3.2 {
								ao := 1.0 - 0.38*nStrength*(1.0-dist/3.2)
								if ao < cliffAO {
									cliffAO = ao
								}
							}
						}
					}
				}
			}

			// 3. Water depth mask
			waterMask := 0.0
			if surf.Name == "water" || h0 < ter.WaterLevel {
				waterMask = vec.Clamp((ter.WaterLevel-h0)/2.0+0.12, 0.12, 1.0)
			}

			img.SetRGBA(x, y, color.RGBA{
				R: clampByte(shadowVal * 255.0),
				G: clampByte(cliffAO * 255.0),
				B: clampByte(waterMask * 255.0),
				A: 255,
			})
		}
	}

	// Soften cast shadows (R) and cliff AO (G) with a 1-px box blur so transitions stay smooth
	softR := make([]uint8, w*h)
	softG := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			sumR, sumG, cnt := 0, 0, 0
			for dy := -1; dy <= 1; dy++ {
				ny := clampInt(y+dy, 0, h-1)
				for dx := -1; dx <= 1; dx++ {
					nx := clampInt(x+dx, 0, w-1)
					px := img.RGBAAt(nx, ny)
					sumR += int(px.R)
					sumG += int(px.G)
					cnt++
				}
			}
			softR[y*w+x] = uint8(sumR / cnt)
			softG[y*w+x] = uint8(sumG / cnt)
		}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := img.RGBAAt(x, y)
			c.R = softR[y*w+x]
			c.G = softG[y*w+x]
			img.SetRGBA(x, y, c)
		}
	}

	return img
}

func uploadRGBA(img *image.RGBA) rl.Texture2D {
	w := int32(img.Bounds().Dx())
	h := int32(img.Bounds().Dy())
	blank := rl.GenImageColor(int(w), int(h), rl.White)
	tex := rl.LoadTextureFromImage(blank)
	rl.UnloadImage(blank)
	rl.UpdateTexture(tex, img.Pix)
	return tex
}

func drawRockFormations(ter *terrain.Terrain, minX, minY, maxX, maxY float64) {
	sun := vec.V3(-0.65, 0.52, -0.55).Norm() // raylib Y-up
	for _, obs := range ter.Meta.Obstacles {
		if obs.Type != "rock" || len(obs.Polygon) < 3 {
			continue
		}
		if obs.Pos.X+obs.Scale*2 < minX || obs.Pos.X-obs.Scale*2 > maxX ||
			obs.Pos.Y+obs.Scale*2 < minY || obs.Pos.Y-obs.Scale*2 > maxY {
			continue
		}
		baseY := float32(ter.HeightAt(obs.Pos.X, obs.Pos.Y)) - 0.5
		topY := baseY + float32(obs.Height)
		cx, cz := float32(obs.Pos.X), float32(obs.Pos.Y)

		// Soft blob shadow offset away from NW sun (+X, +Z)
		rl.DrawCylinder(
			rl.NewVector3(cx+float32(obs.Height)*0.32, baseY+0.6, cz+float32(obs.Height)*0.28),
			float32(obs.Scale)*0.95, float32(obs.Scale)*0.95, 0.1, 8,
			rl.NewColor(18, 22, 24, 95),
		)

		// Tapered prism: top ring inset 38% toward center for clean flat-shaded facets
		n := len(obs.Polygon)
		topRing := make([]rl.Vector3, n)
		botRing := make([]rl.Vector3, n)
		for i, p := range obs.Polygon {
			botRing[i] = rl.NewVector3(float32(p.X), baseY, float32(p.Y))
			tp := obs.Pos.Lerp(p, 0.62)
			topRing[i] = rl.NewVector3(float32(tp.X), topY, float32(tp.Y))
		}

		topCenter := rl.NewVector3(cx, topY+0.6, cz)
		// Subtle per-stone colour variation so outcrops and scattered stones look natural
		tint := hashNoise(obs.ID*17, obs.ID*31) * 14.0
		baseR, baseG, baseB := 118.0+tint, 115.0+tint*0.95, 108.0+tint*0.8
		for i := 0; i < n; i++ {
			j := (i + 1) % n
			// Side quad (two triangles) with flat-shaded directional lighting
			a, b, c, d := botRing[i], botRing[j], topRing[j], topRing[i]
			colSide := shadeFlat(a, b, c, sun, baseR, baseG, baseB)
			rl.DrawTriangle3D(a, c, b, colSide)
			rl.DrawTriangle3D(a, d, c, colSide)

			// Top facet
			colTop := shadeFlat(topCenter, topRing[i], topRing[j], sun, baseR+16, baseG+16, baseB+14)
			rl.DrawTriangle3D(topCenter, topRing[j], topRing[i], colTop)
		}
	}
}

func drawMapMarkers(view sim.View, minX, minY, maxX, maxY float64) {
	ter := view.Terrain()

	// HQs: fortified team-colored command bases
	for _, hq := range ter.Meta.HQs {
		if hq.Pos.X+12 < minX || hq.Pos.X-12 > maxX || hq.Pos.Y+12 < minY || hq.Pos.Y-12 > maxY {
			continue
		}
		y := float32(ter.HeightAt(hq.Pos.X, hq.Pos.Y))
		pos := rl.NewVector3(float32(hq.Pos.X), y+1.2, float32(hq.Pos.Y))
		teamCol := teamColor(hq.Player)
		rl.DrawCube(rl.NewVector3(pos.X, y+0.5, pos.Z), 11.0, 1.2, 11.0, rl.NewColor(68, 72, 78, 255))
		rl.DrawCube(rl.NewVector3(pos.X, y+2.0, pos.Z), 7.2, 2.4, 7.2, teamCol)
		rl.DrawCubeWires(rl.NewVector3(pos.X, y+2.0, pos.Z), 7.2, 2.4, 7.2, rl.NewColor(25, 28, 32, 255))
	}

	// Factories: industrial pads
	for _, fac := range ter.Meta.Factories {
		if fac.Pos.X+10 < minX || fac.Pos.X-10 > maxX || fac.Pos.Y+10 < minY || fac.Pos.Y-10 > maxY {
			continue
		}
		y := float32(ter.HeightAt(fac.Pos.X, fac.Pos.Y))
		owner := view.SectorOwner(fac.SectorID)
		accent := teamColor(owner)
		rl.DrawCube(rl.NewVector3(float32(fac.Pos.X), y+0.4, float32(fac.Pos.Y)), 8.5, 0.9, 7.0, rl.NewColor(84, 86, 88, 255))
		rl.DrawCube(rl.NewVector3(float32(fac.Pos.X)-1.5, y+1.6, float32(fac.Pos.Y)), 3.5, 2.0, 5.2, accent)
		rl.DrawCubeWires(rl.NewVector3(float32(fac.Pos.X), y+0.4, float32(fac.Pos.Y)), 8.5, 0.9, 7.0, rl.NewColor(32, 34, 38, 255))
	}

	// Sector flags: pole + pennant + capture ring
	for _, sec := range ter.Meta.Sectors {
		if !sec.HasFlag {
			continue
		}
		if sec.FlagPos.X+8 < minX || sec.FlagPos.X-8 > maxX || sec.FlagPos.Y+8 < minY || sec.FlagPos.Y-8 > maxY {
			continue
		}
		y := float32(ter.HeightAt(sec.FlagPos.X, sec.FlagPos.Y))
		owner := view.SectorOwner(sec.ID)
		col := teamColor(owner)
		fx, fz := float32(sec.FlagPos.X), float32(sec.FlagPos.Y)

		// Capture radius ring (4 units)
		rl.DrawCylinderWires(rl.NewVector3(fx, y+0.15, fz), 4.0, 4.0, 0.1, 20, col)
		// Pole + pennant
		rl.DrawCylinder(rl.NewVector3(fx, y, fz), 0.3, 0.3, 6.5, 6, rl.NewColor(220, 224, 230, 255))
		rl.DrawCube(rl.NewVector3(fx+1.5, y+5.3, fz), 2.8, 1.6, 0.35, col)
	}
}

func teamColor(player int) rl.Color {
	switch player {
	case 0:
		return rl.NewColor(64, 156, 255, 255)
	case 1:
		return rl.NewColor(242, 76, 72, 255)
	default:
		return rl.NewColor(235, 205, 72, 255)
	}
}

func shadeFlat(a, b, c rl.Vector3, sun vec.Vec3, r, g, bl float64) rl.Color {
	u := vec.V3(float64(b.X-a.X), float64(b.Y-a.Y), float64(b.Z-a.Z))
	v := vec.V3(float64(c.X-a.X), float64(c.Y-a.Y), float64(c.Z-a.Z))
	n := u.Cross(v).Norm()
	if n.Y < 0 {
		n = n.Scale(-1)
	}
	ndotl := math.Max(0, n.Dot(sun))
	s := 0.52 + 0.55*ndotl
	return rl.NewColor(clampByte(r*s), clampByte(g*s), clampByte(bl*s), 255)
}

func rgbToFloat3(c data.RGB) []float32 {
	return []float32{float32(c[0]) / 255.0, float32(c[1]) / 255.0, float32(c[2]) / 255.0}
}

func hashNoise(x, y int) float64 {
	h := uint64(x)*0x9e3779b97f4a7c15 ^ uint64(y)*0xbf58476d1ce4e5b9
	h = (h ^ (h >> 30)) * 0xbf58476d1ce4e5b9
	h = (h ^ (h >> 27)) * 0x94d049bb133111eb
	h ^= h >> 31
	return (float64(h>>11)/float64(uint64(1)<<53))*2.0 - 1.0
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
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

