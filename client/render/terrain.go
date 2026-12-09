package render

import (
	"image"
	"image/color"
	"math"
	"runtime"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/data"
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
uniform mat4 lightVP;

out vec3 fragWorldPos;
out vec2 fragTexCoord;
out vec3 fragNormal;
out vec4 fragLightSpace;

void main() {
    vec4 wp = matModel * vec4(vertexPosition, 1.0);
    fragWorldPos = wp.xyz;
    fragTexCoord = vertexTexCoord;
    fragNormal = normalize(mat3(matModel) * vertexNormal);
    // Terrain is not rendered into the dynamic object shadow map (terrain self-shadow comes from
    // prebaked cueTex.r), so zero normal offset keeps rock/unit/HQ shadows anchored flush to the ground!
    fragLightSpace = lightVP * wp;
    gl_Position = mvp * vec4(vertexPosition, 1.0);
}
`

const terrainFS = `#version 330

in vec3 fragWorldPos;
in vec2 fragTexCoord;
in vec3 fragNormal;
in vec4 fragLightSpace;

uniform sampler2D texture0; // albedo + biome grain + sector tint
uniform sampler2D texture1; // R=baked terrain shadow, G=cliff edge/AO, B=water depth, A=shadow ceiling
uniform sampler2D texture2; // real-time directional shadow depth map of 3D objects (bound via MapNormal)

uniform vec3 sunDir;
uniform float contourInterval;
uniform float heightBandInterval;
uniform float waterLevel;
uniform vec3 highTint;
uniform vec3 cliffEdgeColor;
uniform float shadowEnabled;
uniform float shadowTexelSize;

out vec4 finalColor;
` + glslShadowTapBilinear + `
float sampleShadowPCF(vec4 lightPos) {
    if (shadowEnabled < 0.5) return 1.0;
    vec3 proj = lightPos.xyz / max(lightPos.w, 0.0001);
    proj = proj * 0.5 + 0.5;
    if (proj.x <= 0.0 || proj.x >= 1.0 || proj.y <= 0.0 || proj.y >= 1.0 || proj.z > 1.0 || proj.z < 0.0) {
        return 1.0;
    }
    float edge = min(min(proj.x, 1.0 - proj.x), min(proj.y, 1.0 - proj.y));
    float borderFade = smoothstep(0.0, 0.04, edge);

    // Since terrain chunks are excluded from the dynamic shadow map, terrain never self-shadows.
    // A tiny positive bias (+0.00018, ~6 cm) pulls front-face-culled object shadows flush into
    // steep/wide bases (such as rock slabs) with zero bright ground-seam hairline!
    float cmpZ = proj.z + 0.00018;

    vec2 off = vec2(shadowTexelSize * 0.55);
    float lit = 0.0;
    lit += shadowTapBilinear(proj.xy + vec2(-off.x, -off.y), cmpZ);
    lit += shadowTapBilinear(proj.xy + vec2(+off.x, -off.y), cmpZ);
    lit += shadowTapBilinear(proj.xy + vec2(-off.x, +off.y), cmpZ);
    lit += shadowTapBilinear(proj.xy + vec2(+off.x, +off.y), cmpZ);
    float pcf = lit * 0.25;
    return mix(1.0, pcf, borderFade);
}

void main() {
    vec3 albedo = texture(texture0, fragTexCoord).rgb;
    vec3 cue = texture(texture1, fragTexCoord).rgb;

    float bakedShadow = cue.r; // 1.0 = sunlit, 0.0 = terrain cast shadow
    float cliffAO = cue.g;     // 1.0 = open, lower = cliff edge / base AO
    float waterMask = cue.b;   // > 0.05 = underwater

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

    // 2. Hillshading from NW directional sun + combined real-time object & baked terrain shadows
    float ndotl = clamp(dot(N, L), 0.0, 1.0);
    float dynShadow = sampleShadowPCF(fragLightSpace);
    float shadow = min(dynShadow, bakedShadow);

    vec3 ambient = vec3(0.48, 0.52, 0.57);
    vec3 sunLight = vec3(0.76, 0.73, 0.65) * (0.20 + 0.80 * ndotl) * mix(0.32, 1.0, shadow);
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
        float dryMask = smoothstep(waterLevel + 0.05, waterLevel + 0.35, h);
        landCol *= 1.0 - minorLine * 0.085 * flatMask * dryMask;
        landCol *= 1.0 - majorLine * 0.14 * flatMask * dryMask;
    }

    // 4. Cliff crest dark outline + darkened base AO band
    float cliffFactor = clamp(1.0 - cliffAO, 0.0, 1.0);
    landCol = mix(landCol, cliffEdgeColor, cliffFactor * 0.75);

    // 5. Damp shoreline darkening & subtle underwater bed attenuation (translucent water plane draws over this)
    float dampShore = (1.0 - smoothstep(0.0, 0.55, abs(h - waterLevel))) * step(h, waterLevel + 0.55);
    landCol *= (1.0 - dampShore * 0.18);
    if (h < waterLevel) {
        float subT = clamp((waterLevel - h) / 2.6, 0.0, 1.0);
        landCol = mix(landCol, landCol * vec3(0.62, 0.74, 0.80), subT);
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
	lod1       meshBuf // 2-unit step (zoomed out)
	lod2       meshBuf // 4-unit step (full-map strategic zoom on 1024-2048 maps)
}

// TerrainRenderer renders the chunked 3D heightmap terrain with all height cues,
// GPU-meshed rock formations, and shadowed map markers.
type TerrainRenderer struct {
	ter    *terrain.Terrain
	sunDir vec.Vec3 // unit vector toward sun in raylib Y-up coordinates

	chunks        []terrainChunk
	sectorBorders []sectorBorderStrip
	borderMat     rl.Material
	water         *waterRenderer

	shader             rl.Shader
	material           rl.Material
	albedoTex          rl.Texture2D
	cueTex             rl.Texture2D
	lastSurfaceVersion uint64
	locCueTex          int32
	locSunDir          int32
	locContour         int32
	locBand            int32
	locWaterLevel      int32
	locHighTint        int32
	locCliffEdgeCol    int32
	locLightVP         int32
	locShadowEnabled   int32
	locShadowTexelSize int32
	cameraPitchDeg     float64

	VisibleChunks int
	TotalChunks   int
	ActiveLOD     int
}

// SetCameraPitch updates the active camera pitch (degrees) used for building & flag tilt compensation.
func (tr *TerrainRenderer) SetCameraPitch(pitchDeg float64) {
	if tr != nil {
		tr.cameraPitchDeg = pitchDeg
	}
}

// SunDir returns the normalized sun direction vector in raylib Y-up coordinates.
func (tr *TerrainRenderer) SunDir() vec.Vec3 {
	return tr.sunDir
}

// CueTexture returns the prebaked terrain shadow/cliff-AO/water cue texture for unit cliff shadowing.
func (tr *TerrainRenderer) CueTexture() rl.Texture2D {
	return tr.cueTex
}

// WorldSize returns the terrain width and height in world units (X, Z).
func (tr *TerrainRenderer) WorldSize() (float32, float32) {
	return float32(tr.ter.Width - 1), float32(tr.ter.Height - 1)
}

// NewTerrainRenderer builds chunked meshes, baked GPU rock/marker meshes, cue textures, and GLSL 330 shaders.
func NewTerrainRenderer(view sim.View) *TerrainRenderer {
	ter := view.Terrain()
	gd := view.GameData()

	tr := &TerrainRenderer{ter: ter, cameraPitchDeg: gd.Physics.CameraPitchDeg}

	// 1. Load GLSL #version 330 terrain shader
	tr.shader = rl.LoadShaderFromMemory(terrainVS, terrainFS)
	tr.locCueTex = rl.GetShaderLocation(tr.shader, "texture1")
	tr.locSunDir = rl.GetShaderLocation(tr.shader, "sunDir")
	tr.locContour = rl.GetShaderLocation(tr.shader, "contourInterval")
	tr.locBand = rl.GetShaderLocation(tr.shader, "heightBandInterval")
	tr.locWaterLevel = rl.GetShaderLocation(tr.shader, "waterLevel")
	tr.locHighTint = rl.GetShaderLocation(tr.shader, "highTint")
	tr.locCliffEdgeCol = rl.GetShaderLocation(tr.shader, "cliffEdgeColor")
	tr.locLightVP = rl.GetShaderLocation(tr.shader, "lightVP")
	tr.locShadowEnabled = rl.GetShaderLocation(tr.shader, "shadowEnabled")
	tr.locShadowTexelSize = rl.GetShaderLocation(tr.shader, "shadowTexelSize")

	// Set static shader uniforms from physics.json and biome palette
	// Map sim sunDir (X east, Y south, Z up) to raylib (X east, Y up, Z south)
	s := gd.Physics.SunDir
	sunVec := vec.V3(s[0], s[2], s[1]).Norm()
	tr.sunDir = sunVec
	rl.SetShaderValue(tr.shader, tr.locSunDir, []float32{float32(sunVec.X), float32(sunVec.Y), float32(sunVec.Z)}, rl.ShaderUniformVec3)
	rl.SetShaderValue(tr.shader, tr.locContour, []float32{float32(gd.Physics.ContourInterval)}, rl.ShaderUniformFloat)
	rl.SetShaderValue(tr.shader, tr.locBand, []float32{float32(gd.Physics.HeightBandInterval)}, rl.ShaderUniformFloat)
	rl.SetShaderValue(tr.shader, tr.locWaterLevel, []float32{float32(ter.WaterLevel)}, rl.ShaderUniformFloat)
	rl.SetShaderValue(tr.shader, tr.locShadowEnabled, []float32{0.0}, rl.ShaderUniformFloat)

	biome := gd.Surfaces.Biome(ter.Biome)
	rl.SetShaderValue(tr.shader, tr.locHighTint, rgbToFloat3(biome.HighTint), rl.ShaderUniformVec3)
	rl.SetShaderValue(tr.shader, tr.locCliffEdgeCol, rgbToFloat3(biome.CliffEdge), rl.ShaderUniformVec3)

	// 2. Build natural terrain albedo texture (no sector color tinting) and shadow/cliff-AO/water cue texture
	albedoImg := buildBaseAlbedoImage(ter, gd)
	cueImg := buildCueImage(ter, gd)

	tr.albedoTex = uploadRGBA(albedoImg)
	tr.cueTex = uploadRGBA(cueImg)
	tr.lastSurfaceVersion = ter.SurfaceVersion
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
				lod2: buildChunkMesh(ter, cx, cy, x1, y1, 4),
			}
			tr.chunks = append(tr.chunks, ch)
		}
	}
	tr.TotalChunks = len(tr.chunks)
	tr.sectorBorders = buildSectorBorderStrips(ter)
	tr.borderMat = rl.LoadMaterialDefault()

	// 4. Build translucent animated water plane chunks over submerged basins
	tr.water = newWaterRenderer(ter, gd, sunVec, tr.albedoTex, tr.cueTex)
	return tr
}

// Unload frees GPU meshes, textures, and shaders.
func (tr *TerrainRenderer) Unload() {
	for i := range tr.chunks {
		tr.chunks[i].lod0.unload()
		tr.chunks[i].lod1.unload()
		tr.chunks[i].lod2.unload()
	}
	tr.chunks = nil
	for i := range tr.sectorBorders {
		tr.sectorBorders[i].unload()
	}
	tr.sectorBorders = nil
	if tr.water != nil {
		tr.water.unload()
		tr.water = nil
	}
	rl.UnloadTexture(tr.albedoTex)
	rl.UnloadTexture(tr.cueTex)
	rl.UnloadShader(tr.shader)
}

// DrawShadowPass is retained as a no-op hook (terrain-onto-terrain shadows are prebaked in cueTex.r,
// and all 3D models including HQs, factories, vehicles, and rocks cast shadows via UnitRenderer).
func (tr *TerrainRenderer) DrawShadowPass(_ sim.View, _ *ShadowMap, _, _, _, _, _, _ float64) {}

// Draw renders visible terrain chunks, sector borders, shadowed rock formations, and animated map markers
// inside an active BeginMode3D block.
func (tr *TerrainRenderer) Draw(view sim.View, sm *ShadowMap, minX, minY, maxX, maxY, orthoHeight, timeSec float64) {
	ter := view.Terrain()
	if ter != nil && ter.SurfaceVersion != tr.lastSurfaceVersion {
		albedoImg := buildBaseAlbedoImage(ter, view.GameData())
		rl.UpdateTexture(tr.albedoTex, albedoImg.Pix)
		tr.lastSurfaceVersion = ter.SurfaceVersion
	}
	ident := rl.MatrixIdentity()

	if sm != nil && sm.Valid() {
		texel := float32(1.0 / float64(sm.Size()))
		tr.material.GetMap(rl.MapNormal).Texture = sm.DepthTexture()
		rl.SetShaderValueMatrix(tr.shader, tr.locLightVP, sm.LightVP())
		rl.SetShaderValue(tr.shader, tr.locShadowEnabled, []float32{1.0}, rl.ShaderUniformFloat)
		rl.SetShaderValue(tr.shader, tr.locShadowTexelSize, []float32{texel}, rl.ShaderUniformFloat)
	} else {
		tr.material.GetMap(rl.MapNormal).Texture = rl.Texture2D{}
		rl.SetShaderValue(tr.shader, tr.locShadowEnabled, []float32{0.0}, rl.ShaderUniformFloat)
	}

	lod := 0
	if orthoHeight > 720.0 {
		lod = 2
	} else if orthoHeight > 320.0 {
		lod = 1
	}
	tr.ActiveLOD = lod

	vis := 0
	for i := range tr.chunks {
		ch := &tr.chunks[i]
		if ch.maxX < minX || ch.minX > maxX || ch.maxY < minY || ch.minY > maxY {
			continue
		}
		switch lod {
		case 2:
			rl.DrawMesh(ch.lod2.mesh, tr.material, ident)
		case 1:
			rl.DrawMesh(ch.lod1.mesh, tr.material, ident)
		default:
			rl.DrawMesh(ch.lod0.mesh, tr.material, ident)
		}
		vis++
	}
	tr.VisibleChunks = vis

	// Draw alternating border-post striped sector boundaries draped tightly onto terrain
	drawSectorBorders(tr.sectorBorders, tr.borderMat, view, minX, minY, maxX, maxY)
	_ = ter
}

// DrawWater renders the translucent animated water plane at WaterLevel AFTER opaque terrain and
// units/wrecks/boulders have been drawn, so shallow beds, wading tracks, and sunken wrecks show through.
func (tr *TerrainRenderer) DrawWater(sm *ShadowMap, camPos rl.Vector3, minX, minY, maxX, maxY, timeSec float64) {
	if tr == nil || tr.water == nil {
		return
	}
	tr.water.draw(sm, camPos, minX, minY, maxX, maxY, timeSec)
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

func buildBaseAlbedoImage(ter *terrain.Terrain, gd *data.GameData) *image.RGBA {
	biome := gd.Surfaces.Biome(ter.Biome)
	w, h := ter.Width, ter.Height
	img := image.NewRGBA(image.Rect(0, 0, w, h))

	baseRGB := biome.Colors[biome.BaseSurface]
	rockRGB, hasRock := biome.Colors["rock"]
	if !hasRock {
		rockRGB = baseRGB
	}
	sandRGB, hasSand := biome.Colors["sand"]
	if !hasSand {
		sandRGB = baseRGB
	}
	mudRGB, hasMud := biome.Colors["mud"]
	if !hasMud {
		mudRGB = sandRGB
	}

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			sDef := ter.SurfaceAt(float64(x), float64(y))
			hVal := float64(ter.Heights[y*w+x])

			var r, g, b float64
			if sDef.Name == "water" || hVal < ter.WaterLevel {
				// Paint natural sandy-to-silty riverbed underneath the translucent water plane
				bedT := vec.Clamp((ter.WaterLevel-hVal)/2.4, 0.0, 1.0)
				r = vec.Lerp(float64(sandRGB[0]), float64(mudRGB[0]), bedT)
				g = vec.Lerp(float64(sandRGB[1]), float64(mudRGB[1]), bedT)
				b = vec.Lerp(float64(sandRGB[2]), float64(mudRGB[2]), bedT)
			} else if sDef.Name == biome.BaseSurface || sDef.Name == "rock" || sDef.Name == "ground" {
				// Blend grass/base -> rock smoothly per pixel from continuous slope rather than
				// snapping to discrete 2x2 surface-grid cells along ramps and cliffs.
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

			// Subtle deterministic organic grain on land & riverbed so surfaces feel tactile, not plastic
			if sDef.Name != "lava" {
				grain := hashNoise(x, y) * 7.0
				r += grain
				g += grain
				b += grain * 0.8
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

			// 1. Cast shadow raymarch toward NW sun (0.5-unit bilinear steps avoid dotted trails).
			// Also record the exact 3D elevation of the shadow ceiling (stored in cue.A) so airborne
			// units or tall peaks rising above a cliff's shadow naturally catch full sunlight.
			baseH := math.Max(h0, ter.WaterLevel)
			shadowVal := 1.0
			shadowCeil := baseH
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
					if c := shH - tanElev*d; c > shadowCeil {
						shadowCeil = c
					}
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

			// 3. Exact continuous water depth encoded in cue.B (normalized over 0..waterMaxCueDepth)
			waterMask := 0.0
			if h0 < ter.WaterLevel {
				waterMask = vec.Clamp((ter.WaterLevel-h0)/waterMaxCueDepth, 0.0, 1.0)
			}

			img.SetRGBA(x, y, color.RGBA{
				R: clampByte(shadowVal * 255.0),
				G: clampByte(cliffAO * 255.0),
				B: clampByte(waterMask * 255.0),
				A: clampByte((shadowCeil / 48.0) * 255.0),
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

