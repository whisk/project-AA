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

// Bilinear-filtered shadow comparison removes nearest-neighbor staircase artifacts on shadow edges.
float shadowTapBilinear(vec2 uv, float cmpZ) {
    vec2 texPos = uv / shadowTexelSize - vec2(0.5);
    vec2 f = fract(texPos);
    vec2 baseUV = (floor(texPos) + vec2(0.5)) * shadowTexelSize;

    float d00 = texture(texture2, baseUV).r;
    float d10 = texture(texture2, baseUV + vec2(shadowTexelSize, 0.0)).r;
    float d01 = texture(texture2, baseUV + vec2(0.0, shadowTexelSize)).r;
    float d11 = texture(texture2, baseUV + vec2(shadowTexelSize, shadowTexelSize)).r;

    float s00 = (cmpZ <= d00) ? 1.0 : 0.0;
    float s10 = (cmpZ <= d10) ? 1.0 : 0.0;
    float s01 = (cmpZ <= d01) ? 1.0 : 0.0;
    float s11 = (cmpZ <= d11) ? 1.0 : 0.0;

    return mix(mix(s00, s10, f.x), mix(s01, s11, f.x), f.y);
}

float sampleShadowPCF(vec4 lightPos) {
    if (shadowEnabled < 0.5) return 1.0;
    vec3 proj = lightPos.xyz / max(lightPos.w, 0.0001);
    proj = proj * 0.5 + 0.5;
    if (proj.x <= 0.0 || proj.x >= 1.0 || proj.y <= 0.0 || proj.y >= 1.0 || proj.z > 1.0 || proj.z < 0.0) {
        return 1.0;
    }
    float edge = min(min(proj.x, 1.0 - proj.x), min(proj.y, 1.0 - proj.y));
    float borderFade = smoothstep(0.0, 0.04, edge);

    // Since terrain chunks are excluded from the dynamic shadow map, terrain never self-shadows:
    // ultra-tight bias (~0.04u) completely eliminates Peter Panning / hovering stone gaps!
    float cmpZ = proj.z - 0.00012;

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
        waterCol *= mix(0.66, 1.0, shadow);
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
	lod1       meshBuf // 2-unit step (zoomed out)
	lod2       meshBuf // 4-unit step (full-map strategic zoom on 1024-2048 maps)
}

// TerrainRenderer renders the chunked 3D heightmap terrain with all height cues,
// GPU-meshed rock formations, and shadowed map markers.
type TerrainRenderer struct {
	ter    *terrain.Terrain
	sunDir vec.Vec3 // unit vector toward sun in raylib Y-up coordinates

	chunks        []terrainChunk
	sectorBorders []sectorPolyline

	// Baked static GPU prop meshes (single rock batch + shared HQ/factory/flag archetypes)
	rockMesh    rl.Mesh
	hqMesh      rl.Mesh
	factoryMesh rl.Mesh
	flagMesh    rl.Mesh

	shader             rl.Shader
	material           rl.Material
	albedoTex          rl.Texture2D
	cueTex             rl.Texture2D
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

	// Lit + shadowed shader for static props (rocks, HQs, factories, flags)
	propShader             rl.Shader
	propMat                rl.Material
	propLocLightVP         int32
	propLocSunDir          int32
	propLocTeamColor       int32
	propLocTeamAccent      int32
	propLocShadowOn        int32
	propLocShadowTexel     int32
	propLocTerrainSize     int32
	propLocHasTerrainCue   int32

	VisibleChunks int
	TotalChunks   int
	ActiveLOD     int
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

	// 1b. Load unified lit/shadowed prop shader for rocks, HQs, factories, flags
	tr.propShader = rl.LoadShaderFromMemory(unitLitVS, unitLitFS)
	tr.propLocLightVP = rl.GetShaderLocation(tr.propShader, "lightVP")
	tr.propLocSunDir = rl.GetShaderLocation(tr.propShader, "sunDir")
	tr.propLocTeamColor = rl.GetShaderLocation(tr.propShader, "teamColor")
	tr.propLocTeamAccent = rl.GetShaderLocation(tr.propShader, "teamAccent")
	tr.propLocShadowOn = rl.GetShaderLocation(tr.propShader, "shadowEnabled")
	tr.propLocShadowTexel = rl.GetShaderLocation(tr.propShader, "shadowTexelSize")
	tr.propLocTerrainSize = rl.GetShaderLocation(tr.propShader, "terrainSize")
	tr.propLocHasTerrainCue = rl.GetShaderLocation(tr.propShader, "hasTerrainCue")
	rl.SetShaderValue(tr.propShader, tr.propLocSunDir, []float32{float32(sunVec.X), float32(sunVec.Y), float32(sunVec.Z)}, rl.ShaderUniformVec3)
	rl.SetShaderValue(tr.propShader, tr.propLocTerrainSize, []float32{float32(ter.Width - 1), float32(ter.Height - 1)}, rl.ShaderUniformVec2)
	rl.SetShaderValue(tr.propShader, tr.propLocHasTerrainCue, []float32{1.0}, rl.ShaderUniformFloat)
	tr.propMat = rl.LoadMaterialDefault()
	tr.propMat.Shader = tr.propShader

	// 2. Build albedo/sector texture and shadow/cliff-AO/water cue texture
	albedoImg := buildAlbedoImage(view)
	cueImg := buildCueImage(ter, gd)

	tr.albedoTex = uploadRGBA(albedoImg)
	tr.cueTex = uploadRGBA(cueImg)
	rl.SetTextureFilter(tr.albedoTex, rl.FilterBilinear)
	rl.SetTextureWrap(tr.albedoTex, rl.WrapClamp)
	rl.SetTextureFilter(tr.cueTex, rl.FilterBilinear)
	rl.SetTextureWrap(tr.cueTex, rl.WrapClamp)

	tr.propMat.GetMap(rl.MapSpecular).Texture = tr.cueTex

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
	tr.sectorBorders = buildSectorBorderPolylines(ter)

	// 4. Bake static rock formations & building archetypes into GPU meshes
	tr.rockMesh = buildRockBatchMesh(ter)
	tr.hqMesh = buildHQMesh()
	tr.factoryMesh = buildFactoryMesh()
	tr.flagMesh = buildFlagMesh()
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
	if tr.rockMesh.VertexCount > 0 {
		rl.UnloadMesh(&tr.rockMesh)
	}
	if tr.hqMesh.VertexCount > 0 {
		rl.UnloadMesh(&tr.hqMesh)
	}
	if tr.factoryMesh.VertexCount > 0 {
		rl.UnloadMesh(&tr.factoryMesh)
	}
	if tr.flagMesh.VertexCount > 0 {
		rl.UnloadMesh(&tr.flagMesh)
	}
	rl.UnloadTexture(tr.albedoTex)
	rl.UnloadTexture(tr.cueTex)
	rl.UnloadShader(tr.shader)
	if tr.propShader.ID > 0 {
		rl.UnloadShader(tr.propShader)
	}
}

// DrawShadowPass renders solid 3D map props (rocks, HQs, factories, flags) into the active shadow FBO.
// Terrain chunks are intentionally excluded because terrain-onto-terrain shadows are prebaked cleanly
// in cueTex.r — keeping terrain out of the depth map eliminates all slope acne AND Peter Panning!
func (tr *TerrainRenderer) DrawShadowPass(sm *ShadowMap, minX, minY, maxX, maxY, orthoHeight float64) {
	if tr == nil || sm == nil || !sm.Valid() {
		return
	}
	ident := rl.MatrixIdentity()
	mat := sm.DepthMaterial()
	_ = orthoHeight

	// Watertight solid props use front-face culling in the shadow pass so sun-facing facets never self-shadow!
	sm.SetSolidCasterCulling(true)
	if tr.rockMesh.VertexCount > 0 {
		rl.DrawMesh(tr.rockMesh, mat, ident)
	}
	ter := tr.ter
	for _, hq := range ter.Meta.HQs {
		if hq.Pos.X+12 < minX || hq.Pos.X-12 > maxX || hq.Pos.Y+12 < minY || hq.Pos.Y-12 > maxY {
			continue
		}
		y := ter.HeightAt(hq.Pos.X, hq.Pos.Y)
		rl.DrawMesh(tr.hqMesh, mat, rl.MatrixTranslate(float32(hq.Pos.X), float32(y), float32(hq.Pos.Y)))
	}
	for _, fac := range ter.Meta.Factories {
		if fac.Pos.X+10 < minX || fac.Pos.X-10 > maxX || fac.Pos.Y+10 < minY || fac.Pos.Y-10 > maxY {
			continue
		}
		y := ter.HeightAt(fac.Pos.X, fac.Pos.Y)
		rl.DrawMesh(tr.factoryMesh, mat, rl.MatrixTranslate(float32(fac.Pos.X), float32(y), float32(fac.Pos.Y)))
	}
	for _, sec := range ter.Meta.Sectors {
		if !sec.HasFlag {
			continue
		}
		if sec.FlagPos.X+8 < minX || sec.FlagPos.X-8 > maxX || sec.FlagPos.Y+8 < minY || sec.FlagPos.Y-8 > maxY {
			continue
		}
		y := ter.HeightAt(sec.FlagPos.X, sec.FlagPos.Y)
		rl.DrawMesh(tr.flagMesh, mat, rl.MatrixTranslate(float32(sec.FlagPos.X), float32(y), float32(sec.FlagPos.Y)))
	}
	sm.SetSolidCasterCulling(false)
}

// Draw renders visible terrain chunks, sector borders, shadowed rock formations, and map markers
// inside an active BeginMode3D block.
func (tr *TerrainRenderer) Draw(view sim.View, sm *ShadowMap, minX, minY, maxX, maxY, orthoHeight float64) {
	ter := view.Terrain()
	ident := rl.MatrixIdentity()

	if sm != nil && sm.Valid() {
		texel := float32(1.0 / float64(sm.Size()))
		tr.material.GetMap(rl.MapNormal).Texture = sm.DepthTexture()
		rl.SetShaderValueMatrix(tr.shader, tr.locLightVP, sm.LightVP())
		rl.SetShaderValue(tr.shader, tr.locShadowEnabled, []float32{1.0}, rl.ShaderUniformFloat)
		rl.SetShaderValue(tr.shader, tr.locShadowTexelSize, []float32{texel}, rl.ShaderUniformFloat)

		tr.propMat.GetMap(rl.MapNormal).Texture = sm.DepthTexture()
		rl.SetShaderValueMatrix(tr.propShader, tr.propLocLightVP, sm.LightVP())
		rl.SetShaderValue(tr.propShader, tr.propLocShadowOn, []float32{1.0}, rl.ShaderUniformFloat)
		rl.SetShaderValue(tr.propShader, tr.propLocShadowTexel, []float32{texel}, rl.ShaderUniformFloat)
	} else {
		tr.material.GetMap(rl.MapNormal).Texture = rl.Texture2D{}
		rl.SetShaderValue(tr.shader, tr.locShadowEnabled, []float32{0.0}, rl.ShaderUniformFloat)

		tr.propMat.GetMap(rl.MapNormal).Texture = rl.Texture2D{}
		rl.SetShaderValue(tr.propShader, tr.propLocShadowOn, []float32{0.0}, rl.ShaderUniformFloat)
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

	// Draw thin vector sector border polylines draped over terrain
	drawSectorBorders(tr.sectorBorders, minX, minY, maxX, maxY)

	// Draw baked GPU rock formations (1 draw call, full directional lighting + shadow receiving)
	if tr.rockMesh.VertexCount > 0 {
		rl.DrawMesh(tr.rockMesh, tr.propMat, ident)
	}

	// Draw HQs, factories, and sector flags using GPU meshes + shadow shader
	tr.drawMapMarkers(view, minX, minY, maxX, maxY)
	_ = ter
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

			// 3. Water depth mask
			waterMask := 0.0
			if surf.Name == "water" || h0 < ter.WaterLevel {
				waterMask = vec.Clamp((ter.WaterLevel-h0)/2.0+0.12, 0.12, 1.0)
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

// buildRockBatchMesh bakes all static map rock obstacles into a single GPU-resident flat-shaded mesh.
func buildRockBatchMesh(ter *terrain.Terrain) rl.Mesh {
	var mb MeshBuilder
	for _, obs := range ter.Meta.Obstacles {
		if obs.Type != "rock" || len(obs.Polygon) < 3 {
			continue
		}
		baseY := ter.HeightAt(obs.Pos.X, obs.Pos.Y) - 0.5
		topY := baseY + obs.Height
		n := len(obs.Polygon)

		// Ensure polygon winds CCW in (X, Z) when viewed from +Y so side normals point outward
		signedArea := 0.0
		for i := 0; i < n; i++ {
			a := obs.Polygon[i]
			b := obs.Polygon[(i+1)%n]
			signedArea += a.X*b.Y - b.X*a.Y
		}
		pts := make([]vec.Vec2, n)
		if signedArea > 0 {
			// In raylib (X right, Z down), clockwise in screen-down (X,Y) is CCW from +Y above;
			// flip order if signedArea > 0 so bot[i]->top[i]->top[j]->bot[j] faces outward!
			for i := 0; i < n; i++ {
				pts[i] = obs.Polygon[n-1-i]
			}
		} else {
			copy(pts, obs.Polygon)
		}

		botRing := make([]vec.Vec3, n)
		topRing := make([]vec.Vec3, n)
		for i, p := range pts {
			botRing[i] = vec.V3(p.X, baseY, p.Y)
			tp := obs.Pos.Lerp(p, 0.62)
			topRing[i] = vec.V3(tp.X, topY, tp.Y)
		}
		topCenter := vec.V3(obs.Pos.X, topY+0.6, obs.Pos.Y)
		botCenter := vec.V3(obs.Pos.X, baseY, obs.Pos.Y)

		tint := hashNoise(obs.ID*17, obs.ID*31) * 14.0
		sideCol := rl.NewColor(clampByte(122+tint), clampByte(119+tint*0.95), clampByte(112+tint*0.8), 0)
		topCol := rl.NewColor(clampByte(138+tint), clampByte(135+tint*0.95), clampByte(126+tint*0.8), 0)

		for i := 0; i < n; i++ {
			j := (i + 1) % n
			// Side quad outward normal
			mb.AddQuad(botRing[i], botRing[j], topRing[j], topRing[i], sideCol)
			// Top facet facing +Y
			mb.AddTri(topCenter, topRing[i], topRing[j], topCol)
			// Bottom cap facing -Y (makes rock watertight for front-face-culled shadow casting)
			mb.AddTri(botCenter, botRing[j], botRing[i], sideCol)
		}
	}
	return mb.Upload()
}

func buildHQMesh() rl.Mesh {
	var mb MeshBuilder
	padCol := rl.NewColor(72, 76, 84, 0)
	bodyCol := rl.NewColor(255, 255, 255, 160)
	roofCol := rl.NewColor(255, 255, 255, 240)
	// Base pad extends -0.4 below Y=0 so it sits firmly planted on gentle slopes with zero shadow gap
	mb.AddBox(0, 0.35, 0, 11.2, 1.5, 11.2, padCol)
	mb.AddBox(0, 2.25, 0, 7.4, 2.3, 7.4, bodyCol)
	mb.AddBox(0, 3.65, 0, 4.4, 0.5, 4.4, roofCol)
	return mb.Upload()
}

func buildFactoryMesh() rl.Mesh {
	var mb MeshBuilder
	padCol := rl.NewColor(86, 88, 92, 0)
	bayCol := rl.NewColor(255, 255, 255, 160)
	roofCol := rl.NewColor(255, 255, 255, 240)
	mb.AddBox(0, 0.25, 0, 8.6, 1.3, 7.2, padCol)
	mb.AddBox(-1.6, 1.85, 0, 3.6, 1.9, 5.4, bayCol)
	mb.AddBox(-1.6, 2.95, 0, 2.6, 0.3, 4.4, roofCol)
	return mb.Upload()
}

func buildFlagMesh() rl.Mesh {
	var mb MeshBuilder
	poleCol := rl.NewColor(210, 216, 224, 0)
	pennantCol := rl.NewColor(255, 255, 255, 240)
	mb.AddCylinder(0, 0, 6.5, 0, 0.28, 0.24, 6, poleCol)
	mb.AddBox(1.55, 5.4, 0, 2.9, 1.6, 0.32, pennantCol)
	return mb.Upload()
}

func (tr *TerrainRenderer) drawMapMarkers(view sim.View, minX, minY, maxX, maxY float64) {
	ter := view.Terrain()
	setTeam := func(owner int) {
		hull, accent := markerPalette(owner)
		rl.SetShaderValue(tr.propShader, tr.propLocTeamColor, hull[:], rl.ShaderUniformVec3)
		rl.SetShaderValue(tr.propShader, tr.propLocTeamAccent, accent[:], rl.ShaderUniformVec3)
	}

	for _, hq := range ter.Meta.HQs {
		if hq.Pos.X+12 < minX || hq.Pos.X-12 > maxX || hq.Pos.Y+12 < minY || hq.Pos.Y-12 > maxY {
			continue
		}
		y := float32(ter.HeightAt(hq.Pos.X, hq.Pos.Y))
		setTeam(hq.Player)
		rl.DrawMesh(tr.hqMesh, tr.propMat, rl.MatrixTranslate(float32(hq.Pos.X), y, float32(hq.Pos.Y)))
	}

	for _, fac := range ter.Meta.Factories {
		if fac.Pos.X+10 < minX || fac.Pos.X-10 > maxX || fac.Pos.Y+10 < minY || fac.Pos.Y-10 > maxY {
			continue
		}
		y := float32(ter.HeightAt(fac.Pos.X, fac.Pos.Y))
		setTeam(view.SectorOwner(fac.SectorID))
		rl.DrawMesh(tr.factoryMesh, tr.propMat, rl.MatrixTranslate(float32(fac.Pos.X), y, float32(fac.Pos.Y)))
	}

	for _, sec := range ter.Meta.Sectors {
		if !sec.HasFlag {
			continue
		}
		if sec.FlagPos.X+8 < minX || sec.FlagPos.X-8 > maxX || sec.FlagPos.Y+8 < minY || sec.FlagPos.Y-8 > maxY {
			continue
		}
		y := float32(ter.HeightAt(sec.FlagPos.X, sec.FlagPos.Y))
		owner := view.SectorOwner(sec.ID)
		setTeam(owner)
		fx, fz := float32(sec.FlagPos.X), float32(sec.FlagPos.Y)
		rl.DrawMesh(tr.flagMesh, tr.propMat, rl.MatrixTranslate(fx, y, fz))
		// Crisp capture radius ring (4 units)
		rl.DrawCylinderWires(rl.NewVector3(fx, y+0.15, fz), 4.0, 4.0, 0.08, 24, teamColor(owner))
	}
}

func markerPalette(player int) (hull [3]float32, accent [3]float32) {
	switch player {
	case 0:
		return [3]float32{64.0 / 255.0, 146.0 / 255.0, 236.0 / 255.0},
			[3]float32{106.0 / 255.0, 186.0 / 255.0, 255.0 / 255.0}
	case 1:
		return [3]float32{224.0 / 255.0, 72.0 / 255.0, 68.0 / 255.0},
			[3]float32{255.0 / 255.0, 114.0 / 255.0, 102.0 / 255.0}
	default:
		return [3]float32{210.0 / 255.0, 182.0 / 255.0, 68.0 / 255.0},
			[3]float32{242.0 / 255.0, 214.0 / 255.0, 88.0 / 255.0}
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

