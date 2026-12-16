package render

import (
	"image"
	"image/color"
	"math"
	"runtime"
	"sync"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

const (
	chunkSize       = 64
	maxAlbedoTexDim = 4096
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

uniform sampler2D texture0; // 2x2/unit high-res albedo RGB + A=lava emissive mask (1.0=normal, <1.0=molten lava)
uniform sampler2D texture1; // R=baked terrain shadow, G=cliff edge/AO, B=water depth, A=shadow ceiling
uniform sampler2D texture2; // real-time directional shadow depth map of 3D objects (bound via MapNormal)

uniform vec3 sunDir;
uniform float contourInterval;
uniform float contourMajorInterval;
uniform float contourStrength;
uniform float heightBandInterval;
uniform float waterLevel;
uniform vec3 highTint;
uniform vec3 cliffEdgeColor;
uniform float shadowEnabled;
uniform float shadowTexelSize;
uniform float uTime;

out vec4 finalColor;
` + glslShadowTapBilinear + `
float hash21(vec2 p) {
    vec3 p3 = fract(vec3(p.xyx) * 0.1031);
    p3 += dot(p3, p3.yzx + 33.33);
    return fract((p3.x + p3.y) * p3.z);
}

float vnoise2(vec2 p) {
    vec2 i = floor(p);
    vec2 f = fract(p);
    vec2 u = f * f * (3.0 - 2.0 * f);
    float a = hash21(i);
    float b = hash21(i + vec2(1.0, 0.0));
    float c = hash21(i + vec2(0.0, 1.0));
    float d = hash21(i + vec2(1.0, 1.0));
    return mix(mix(a, b, u.x), mix(c, d, u.x), u.y);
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
    vec4 albedoSample = texture(texture0, fragTexCoord);
    vec3 albedo = albedoSample.rgb;
    float lavaEmissive = clamp((1.0 - albedoSample.a) * 1.275, 0.0, 1.0);
    vec3 cue = texture(texture1, fragTexCoord).rgb;

    float bakedShadow = cue.r; // 1.0 = sunlit, 0.0 = terrain cast shadow
    float cliffAO = cue.g;     // 1.0 = open, lower = cliff edge / base AO
    float waterMask = cue.b;   // > 0.05 = underwater

    // Resolution-independent world-space procedural micro-detail with Nyquist fwidth distance fade
    vec2 wp = fragWorldPos.xz;
    float fw = max(length(fwidth(wp)), 0.001);
    float fadeMed = 1.0 - smoothstep(0.18, 0.55, fw);
    float fadeFine = 1.0 - smoothstep(0.06, 0.20, fw);
    float nMed = vnoise2(wp * 2.4) - 0.5;
    float nFine = vnoise2(wp * 7.5 + vec2(19.3, 7.1)) - 0.5;
    float dryDetailMask = (1.0 - lavaEmissive) * (1.0 - smoothstep(0.05, 0.45, waterMask));
    float micro = (nMed * 0.065 * fadeMed + nFine * 0.055 * fadeFine) * dryDetailMask;
    albedo = clamp(albedo * (1.0 + micro), 0.0, 1.0);

    vec3 N = normalize(fragNormal);
    vec3 L = normalize(sunDir);

    float h = fragWorldPos.y;
    float relH = max(0.0, h - waterLevel);

    // 1. Height bands: smooth elevation ramp with subtle terrace contrast aligned to relH
    float bandPos = relH / max(1.0, heightBandInterval);
    float bandIdx = floor(bandPos);
    float bandSmooth = bandIdx + smoothstep(0.82, 1.0, fract(bandPos));
    float bandT = clamp(bandSmooth * 0.17, 0.0, 0.56) * (1.0 - lavaEmissive);
    vec3 landCol = mix(albedo, highTint, bandT);
    landCol *= mix(0.90 + clamp(bandSmooth * 0.07, 0.0, 0.24), 1.0, lavaEmissive);

    // 2. Hillshading from NW directional sun + combined real-time object & baked terrain shadows
    float microLit = (nFine - nMed * 0.5) * 0.045 * fadeFine * dryDetailMask;
    float ndotl = clamp(dot(N, L) + microLit, 0.0, 1.0);
    float dynShadow = sampleShadowPCF(fragLightSpace);
    float shadow = min(dynShadow, bakedShadow);

    vec3 ambient = vec3(0.48, 0.52, 0.57);
    vec3 sunLight = vec3(0.76, 0.73, 0.65) * (0.20 + 0.80 * ndotl) * mix(0.32, 1.0, shadow);
    landCol *= (ambient + sunLight);

    // 3. Dashed, semi-transparent terrain-blended isolines (smoothly suppressed on flat ground & cliff faces)
    float slope = length(N.xz) / max(0.05, N.y);
    if (contourInterval > 0.1 && contourStrength > 0.01) {
        // Use exact Euclidean screen-space height gradient so pixel thickness is 100% uniform
        // across 1x/2x modes, all slope steepnesses, and all contour angles.
        float fwH = max(length(vec2(dFdx(relH), dFdy(relH))), 0.0001);

        float hDistMinor = abs(fract(relH / contourInterval + 0.5) - 0.5) * contourInterval;
        float distMinor = hDistMinor / fwH;
        float minorLine = 1.0 - smoothstep(0.42, 1.25, distMinor);
        float aliasMinor = 1.0 - smoothstep(0.24, 0.48, fwH / contourInterval);

        float majInt = max(contourInterval, contourMajorInterval);
        float hDistMajor = abs(fract(relH / majInt + 0.5) - 0.5) * majInt;
        float distMajor = hDistMajor / fwH;
        float majorLine = 1.0 - smoothstep(0.42, 1.25, distMajor);
        float aliasMajor = 1.0 - smoothstep(0.24, 0.48, fwH / majInt);

        // World-space dashing along the isoline tangent using 45-deg diagonal projections
        // so dash spacing stays uniform across all orientations without global coordinate swimming.
        float gradLen = length(N.xz);
        vec2 isoTan = (gradLen > 0.001) ? vec2(-N.z, N.x) / gradLen : vec2(1.0, 0.0);
        float pPlus = (wp.x + wp.y) * 0.70710678;
        float pMinus = (wp.x - wp.y) * 0.70710678;
        float wPlus = smoothstep(-0.12, 0.12, isoTan.x * isoTan.y);

        float dP = smoothstep(-0.14, 0.10, cos(pPlus * 1.40));
        float dM = smoothstep(-0.14, 0.10, cos(pMinus * 1.40));
        float dash = mix(dM, dP, wPlus);

        // Nyquist blend at strategic zoom so dashes never moire-shimmer
        float dashNyq = 1.0 - smoothstep(0.75, 1.65, fw);
        dash = mix(0.58, dash, dashNyq);

        // Suppress isolines on near-flat plains (eliminates flat-ground contour squiggle glitches)
        // and on steep cliff walls (already outlined by cliffAO)
        float slopeFade = smoothstep(0.025, 0.085, slope);
        float steepFade = 1.0 - smoothstep(0.55, 0.92, slope);
        float dryMask = smoothstep(waterLevel + 0.05, waterLevel + 0.35, h);
        float baseMask = slopeFade * steepFade * dryMask * (1.0 - lavaEmissive);

        float minorW = minorLine * aliasMinor * dash * 0.24;
        float majorW = majorLine * aliasMajor * dash * 0.36;
        float isoAlpha = clamp(max(minorW, majorW) * baseMask * contourStrength, 0.0, 0.50);

        // Semi-transparent terrain-blended contour ink (preserves local grass/sand/rock hue)
        vec3 isoTarget = landCol * 0.48 + vec3(0.025, 0.035, 0.025);
        landCol = mix(landCol, isoTarget, isoAlpha);
    }

    // 4. Cliff crest dark outline + darkened base AO band
    float cliffFactor = clamp(1.0 - cliffAO, 0.0, 1.0) * (1.0 - lavaEmissive);
    landCol = mix(landCol, cliffEdgeColor, cliffFactor * 0.75);

    // 5. Damp shoreline darkening & subtle underwater bed attenuation (translucent water plane draws over this)
    float dampShore = (1.0 - smoothstep(0.0, 0.55, abs(h - waterLevel))) * step(h, waterLevel + 0.55) * (1.0 - lavaEmissive);
    landCol *= (1.0 - dampShore * 0.18);
    if (h < waterLevel) {
        float subT = clamp((waterLevel - h) / 2.6, 0.0, 1.0);
        landCol = mix(landCol, landCol * vec3(0.62, 0.74, 0.80), subT);
    }

    // 6. Emissive molten lava glow unaffected by darkness/shadows, with gentle heat pulse
    if (lavaEmissive > 0.005) {
        float pulse = 0.88 + 0.12 * sin(uTime * 2.4 + wp.x * 0.45 - wp.y * 0.38);
        vec3 emissiveCol = albedo * (1.26 * pulse) + vec3(0.18, 0.07, 0.0) * lavaEmissive * pulse;
        landCol = mix(landCol, emissiveCol, lavaEmissive);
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

// ContourMode selects terrain elevation isoline density.
type ContourMode int

const (
	ContourRare  ContourMode = iota // default: rare isolines (1x physics.json interval)
	ContourDense                    // dense isolines (2x frequency / half elevation step)
	ContourNone                     // no isolines
)

// Label returns a short HUD label for the contour density mode.
func (m ContourMode) Label() string {
	switch m {
	case ContourDense:
		return "2x"
	case ContourNone:
		return "Off"
	default:
		return "1x"
	}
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
	albedoImg          *image.RGBA
	albedoScale        int
	albedoTex          rl.Texture2D
	cueTex             rl.Texture2D
	lastSurfaceVersion uint64
	locCueTex          int32
	locSunDir          int32
	locContour         int32
	locContourMajor    int32
	locContourStrength int32
	locBand            int32
	locWaterLevel      int32
	locHighTint        int32
	locCliffEdgeCol    int32
	locLightVP         int32
	locShadowEnabled   int32
	locShadowTexelSize int32
	locTime            int32
	cameraPitchDeg     float64
	baseContour        float64
	baseBand           float64
	contourMode        ContourMode

	VisibleChunks int
	TotalChunks   int
	ActiveLOD     int
}

// ContourMode returns the active isoline density mode.
func (tr *TerrainRenderer) ContourMode() ContourMode {
	if tr == nil {
		return ContourRare
	}
	return tr.contourMode
}

// SetContourMode updates the isoline density mode and pushes shader uniforms.
func (tr *TerrainRenderer) SetContourMode(m ContourMode) {
	if tr == nil {
		return
	}
	if m < ContourRare || m > ContourNone {
		m = ContourRare
	}
	tr.contourMode = m

	var minor, major, strength float32
	switch m {
	case ContourNone:
		minor, major, strength = 0, 0, 0
	case ContourDense:
		// Keep major index contours aligned with height bands and identical line weight;
		// 2x purely adds intermediate half-step minor isolines in between.
		minor = float32(tr.baseContour * 0.5)
		major = float32(tr.baseBand)
		strength = 1.0
	default: // ContourRare
		minor = float32(tr.baseContour)
		major = float32(tr.baseBand)
		strength = 1.0
	}
	rl.SetShaderValue(tr.shader, tr.locContour, []float32{minor}, rl.ShaderUniformFloat)
	rl.SetShaderValue(tr.shader, tr.locContourMajor, []float32{major}, rl.ShaderUniformFloat)
	rl.SetShaderValue(tr.shader, tr.locContourStrength, []float32{strength}, rl.ShaderUniformFloat)
}

// CycleContourMode cycles terrain isolines: 1x (default) -> 2x -> Off -> 1x.
func (tr *TerrainRenderer) CycleContourMode() ContourMode {
	if tr == nil {
		return ContourRare
	}
	next := (tr.contourMode + 1) % 3
	tr.SetContourMode(next)
	return next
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

	tr := &TerrainRenderer{
		ter:            ter,
		cameraPitchDeg: gd.Physics.CameraPitchDeg,
		baseContour:    gd.Physics.ContourInterval,
		baseBand:       gd.Physics.HeightBandInterval,
	}

	// 1. Load GLSL #version 330 terrain shader
	tr.shader = rl.LoadShaderFromMemory(terrainVS, terrainFS)
	tr.locCueTex = rl.GetShaderLocation(tr.shader, "texture1")
	tr.locSunDir = rl.GetShaderLocation(tr.shader, "sunDir")
	tr.locContour = rl.GetShaderLocation(tr.shader, "contourInterval")
	tr.locContourMajor = rl.GetShaderLocation(tr.shader, "contourMajorInterval")
	tr.locContourStrength = rl.GetShaderLocation(tr.shader, "contourStrength")
	tr.locBand = rl.GetShaderLocation(tr.shader, "heightBandInterval")
	tr.locWaterLevel = rl.GetShaderLocation(tr.shader, "waterLevel")
	tr.locHighTint = rl.GetShaderLocation(tr.shader, "highTint")
	tr.locCliffEdgeCol = rl.GetShaderLocation(tr.shader, "cliffEdgeColor")
	tr.locLightVP = rl.GetShaderLocation(tr.shader, "lightVP")
	tr.locShadowEnabled = rl.GetShaderLocation(tr.shader, "shadowEnabled")
	tr.locShadowTexelSize = rl.GetShaderLocation(tr.shader, "shadowTexelSize")
	tr.locTime = rl.GetShaderLocation(tr.shader, "uTime")

	// Set static shader uniforms from physics.json and biome palette
	// Map sim sunDir (X east, Y south, Z up) to raylib (X east, Y up, Z south)
	s := gd.Physics.SunDir
	sunVec := vec.V3(s[0], s[2], s[1]).Norm()
	tr.sunDir = sunVec
	rl.SetShaderValue(tr.shader, tr.locSunDir, []float32{float32(sunVec.X), float32(sunVec.Y), float32(sunVec.Z)}, rl.ShaderUniformVec3)
	rl.SetShaderValue(tr.shader, tr.locBand, []float32{float32(gd.Physics.HeightBandInterval)}, rl.ShaderUniformFloat)
	rl.SetShaderValue(tr.shader, tr.locWaterLevel, []float32{float32(ter.WaterLevel)}, rl.ShaderUniformFloat)
	rl.SetShaderValue(tr.shader, tr.locShadowEnabled, []float32{0.0}, rl.ShaderUniformFloat)
	tr.SetContourMode(ContourRare)

	biome := gd.Surfaces.Biome(ter.Biome)
	rl.SetShaderValue(tr.shader, tr.locHighTint, rgbToFloat3(biome.HighTint), rl.ShaderUniformVec3)
	rl.SetShaderValue(tr.shader, tr.locCliffEdgeCol, rgbToFloat3(biome.CliffEdge), rl.ShaderUniformVec3)

	// 2. Build 4x (2x2/unit) high-res natural terrain albedo texture and 1x1 shadow/cliff-AO/water cue texture
	tr.albedoScale = terrainAlbedoScale(ter.Width, ter.Height)
	tr.albedoImg = buildBaseAlbedoImage(ter, gd)
	cueImg := buildCueImage(ter, gd)

	tr.albedoTex = uploadRGBA(tr.albedoImg)
	tr.cueTex = uploadRGBA(cueImg)
	tr.lastSurfaceVersion = ter.SurfaceVersion
	_, _, _, _, _ = ter.ConsumeDirtySurfaceRect()
	rl.GenTextureMipmaps(&tr.albedoTex)
	rl.SetTextureFilter(tr.albedoTex, rl.FilterTrilinear)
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
		gd := view.GameData()
		minX, minY, maxX, maxY, ok := ter.ConsumeDirtySurfaceRect()
		if ok && tr.albedoImg != nil && tr.albedoScale > 0 {
			subPix, rect := updateBaseAlbedoRect(tr.albedoImg, ter, gd, tr.albedoScale, minX, minY, maxX, maxY)
			if len(subPix) > 0 && rect.Width > 0 && rect.Height > 0 {
				rl.UpdateTextureRec(tr.albedoTex, rect, subPix)
				rl.GenTextureMipmaps(&tr.albedoTex)
			}
		} else {
			tr.albedoScale = terrainAlbedoScale(ter.Width, ter.Height)
			tr.albedoImg = buildBaseAlbedoImage(ter, gd)
			rl.UpdateTexture(tr.albedoTex, tr.albedoImg.Pix)
			rl.GenTextureMipmaps(&tr.albedoTex)
		}
		tr.lastSurfaceVersion = ter.SurfaceVersion
	}
	if tr.locTime >= 0 {
		rl.SetShaderValue(tr.shader, tr.locTime, []float32{float32(timeSec)}, rl.ShaderUniformFloat)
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
			hVal := ter.RawHeightAt(float64(wx), float64(wy))
			n := ter.RawNormalAt(float64(wx), float64(wy))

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

type surfaceKind uint8

const (
	surfGround surfaceKind = iota
	surfRoad
	surfMud
	surfSand
	surfSnow
	surfRock
	surfRubble
	surfWater
	surfLava
	surfGravelRoad
	surfMarsh
	surfConcrete
	surfScorched
	surfSwamp
	surfScree
	surfForestFloor
)

type albedoPalette struct {
	colors      [32][3]float64
	kinds       [32]surfaceKind
	isSlopeBase [32]bool
	isManmade   [32]bool
	baseRGB     [3]float64
	roadRGB     [3]float64
	rockRGB     [3]float64
	sandRGB     [3]float64
	mudRGB      [3]float64
	waterRGB    [3]float64
	waterDeep   [3]float64
	gentleMax   float64
	maxSlope    float64
	waterLevel  float64
	maxID       uint8
}

// terrainAlbedoScale chooses the high-resolution albedo scale (2x2 texels per world unit,
// i.e. 4x total pixels) for all maps up to 2048x2048, capping texture dimensions at 4096.
func terrainAlbedoScale(w, h int) int {
	if w <= 0 || h <= 0 {
		return 1
	}
	if w*2 <= maxAlbedoTexDim && h*2 <= maxAlbedoTexDim {
		return 2
	}
	return 1
}

func surfaceKindFromName(name string) surfaceKind {
	switch name {
	case "road":
		return surfRoad
	case "mud":
		return surfMud
	case "sand":
		return surfSand
	case "snow":
		return surfSnow
	case "rock":
		return surfRock
	case "rubble":
		return surfRubble
	case "water", "deep_water":
		return surfWater
	case "lava":
		return surfLava
	case "gravel_road", "dirt_road":
		return surfGravelRoad
	case "marsh":
		return surfMarsh
	case "concrete":
		return surfConcrete
	case "scorched":
		return surfScorched
	case "swamp":
		return surfSwamp
	case "scree":
		return surfScree
	case "forest_floor":
		return surfForestFloor
	default:
		return surfGround
	}
}

func rgbToF64(c data.RGB) [3]float64 {
	return [3]float64{float64(c[0]), float64(c[1]), float64(c[2])}
}

func buildAlbedoPalette(ter *terrain.Terrain, gd *data.GameData) albedoPalette {
	biome := gd.Surfaces.Biome(ter.Biome)
	baseCol := biome.Colors[biome.BaseSurface]
	if baseCol == (data.RGB{}) {
		baseCol = data.RGB{94, 132, 74}
	}
	pal := albedoPalette{
		baseRGB:    rgbToF64(baseCol),
		gentleMax:  gd.Physics.GentleMaxSlope,
		maxSlope:   gd.Physics.MaxSlope,
		waterLevel: ter.WaterLevel,
	}
	if pal.gentleMax <= 0 {
		pal.gentleMax = 0.35
	}
	if pal.maxSlope <= pal.gentleMax {
		pal.maxSlope = 0.72
	}

	pick := func(name string, fallback [3]float64) [3]float64 {
		if c, ok := biome.Colors[name]; ok && c != (data.RGB{}) {
			return rgbToF64(c)
		}
		return fallback
	}
	pal.roadRGB = pick("road", [3]float64{94, 96, 100})
	pal.rockRGB = pick("rock", pal.baseRGB)
	pal.sandRGB = pick("sand", pal.baseRGB)
	pal.mudRGB = pick("mud", pal.sandRGB)
	pal.waterRGB = pick("water", [3]float64{42, 98, 146})
	if biome.WaterDeep != (data.RGB{}) {
		pal.waterDeep = rgbToF64(biome.WaterDeep)
	} else {
		pal.waterDeep = [3]float64{24, 62, 102}
	}

	for i := range pal.colors {
		pal.colors[i] = pal.baseRGB
		pal.kinds[i] = surfGround
	}

	for id, sDef := range gd.Surfaces.ByID {
		if id >= len(pal.colors) {
			break
		}
		if sDef.Name == "" {
			continue
		}
		k := surfaceKindFromName(sDef.Name)
		pal.kinds[id] = k
		pal.colors[id] = pick(sDef.Name, pal.baseRGB)
		if (sDef.Name == biome.BaseSurface || sDef.Name == "ground") && k != surfRock {
			pal.isSlopeBase[id] = true
		}
		if k == surfRoad || k == surfConcrete {
			pal.isManmade[id] = true
		}
		if uint8(id) > pal.maxID {
			pal.maxID = uint8(id)
		}
	}
	return pal
}

func buildBaseAlbedoImage(ter *terrain.Terrain, gd *data.GameData) *image.RGBA {
	scale := terrainAlbedoScale(ter.Width, ter.Height)
	imgW := ter.Width * scale
	imgH := ter.Height * scale
	img := image.NewRGBA(image.Rect(0, 0, imgW, imgH))
	buildBaseAlbedoRect(img, ter, gd, scale, 0, 0, imgW, imgH)
	return img
}

// updateBaseAlbedoRect recomputes only the texels covering world bounds [minX..maxX] x [minY..maxY]
// into dst, returning a tightly packed RGBA byte slice and raylib Rectangle for rl.UpdateTextureRec.
func updateBaseAlbedoRect(
	dst *image.RGBA,
	ter *terrain.Terrain,
	gd *data.GameData,
	scale int,
	minX, minY, maxX, maxY int,
) ([]byte, rl.Rectangle) {
	if dst == nil || ter == nil || gd == nil || scale <= 0 {
		return nil, rl.Rectangle{}
	}
	imgW := dst.Bounds().Dx()
	imgH := dst.Bounds().Dy()
	tx0 := clampInt(minX*scale, 0, imgW)
	ty0 := clampInt(minY*scale, 0, imgH)
	tx1 := clampInt((maxX+1)*scale, 0, imgW)
	ty1 := clampInt((maxY+1)*scale, 0, imgH)
	if tx1 <= tx0 || ty1 <= ty0 {
		return nil, rl.Rectangle{}
	}

	buildBaseAlbedoRect(dst, ter, gd, scale, tx0, ty0, tx1, ty1)

	subW := tx1 - tx0
	subH := ty1 - ty0
	subPix := make([]byte, subW*subH*4)
	rowBytes := subW * 4
	for row := 0; row < subH; row++ {
		srcOff := (ty0+row)*dst.Stride + tx0*4
		copy(subPix[row*rowBytes:(row+1)*rowBytes], dst.Pix[srcOff:srcOff+rowBytes])
	}
	rect := rl.NewRectangle(float32(tx0), float32(ty0), float32(subW), float32(subH))
	return subPix, rect
}

// buildBaseAlbedoRect renders high-resolution (scale x scale per world unit) terrain albedo into
// dst over the half-open texel rectangle [tx0, tx1) x [ty0, ty1).
func buildBaseAlbedoRect(dst *image.RGBA, ter *terrain.Terrain, gd *data.GameData, scale, tx0, ty0, tx1, ty1 int) {
	if dst == nil || ter == nil || gd == nil || scale <= 0 {
		return
	}
	imgW := dst.Bounds().Dx()
	imgH := dst.Bounds().Dy()
	tx0 = clampInt(tx0, 0, imgW)
	ty0 = clampInt(ty0, 0, imgH)
	tx1 = clampInt(tx1, 0, imgW)
	ty1 = clampInt(ty1, 0, imgH)
	if tx1 <= tx0 || ty1 <= ty0 {
		return
	}

	pal := buildAlbedoPalette(ter, gd)
	invScale := 1.0 / float64(scale)
	rows := ty1 - ty0
	cols := tx1 - tx0

	renderRows := func(yStart, yEnd int) {
		for ty := yStart; ty < yEnd; ty++ {
			wy := (float64(ty) + 0.5) * invScale
			rowOff := ty * dst.Stride
			for tx := tx0; tx < tx1; tx++ {
				wx := (float64(tx) + 0.5) * invScale
				c := evalAlbedoTexel(ter, &pal, tx, ty, wx, wy)
				off := rowOff + tx*4
				dst.Pix[off+0] = c.R
				dst.Pix[off+1] = c.G
				dst.Pix[off+2] = c.B
				dst.Pix[off+3] = c.A
			}
		}
	}

	// Parallelize large full/regional builds across CPU cores while keeping small dirty rects zero-overhead.
	workers := runtime.GOMAXPROCS(0)
	if workers > 1 && rows >= 64 && rows*cols >= 65536 {
		if workers > rows {
			workers = rows
		}
		var wg sync.WaitGroup
		wg.Add(workers)
		for wi := 0; wi < workers; wi++ {
			r0 := ty0 + (rows*wi)/workers
			r1 := ty0 + (rows*(wi+1))/workers
			go func(a, b int) {
				defer wg.Done()
				renderRows(a, b)
			}(r0, r1)
		}
		wg.Wait()
	} else {
		renderRows(ty0, ty1)
	}
}

func evalAlbedoTexel(ter *terrain.Terrain, pal *albedoPalette, tx, ty int, wx, wy float64) color.RGBA {
	const cellSize = float64(mapfmt.SurfaceCellSize)
	const invCell = 1.0 / cellSize

	surfCols := ter.SurfCols
	surfRows := ter.SurfRows
	surfs := ter.Surfaces

	sampleSurfID := func(cx, cy int) uint8 {
		if cx < 0 {
			cx = 0
		} else if cx >= surfCols {
			cx = surfCols - 1
		}
		if cy < 0 {
			cy = 0
		} else if cy >= surfRows {
			cy = surfRows - 1
		}
		id := surfs[cy*surfCols+cx]
		if id > pal.maxID {
			return 0
		}
		return id
	}

	// 1. Check unwarped bilinear man-made weight (road/concrete) so warp reduces smoothly
	// from +/-0.45u on natural terrain to +/-0.12u along crisp paved roads & concrete slabs.
	ugx := wx*invCell - 0.5
	ugy := wy*invCell - 0.5
	ucx0 := int(math.Floor(ugx))
	ucy0 := int(math.Floor(ugy))
	ufx := ugx - float64(ucx0)
	ufy := ugy - float64(ucy0)

	uid00 := sampleSurfID(ucx0, ucy0)
	uid10 := sampleSurfID(ucx0+1, ucy0)
	uid01 := sampleSurfID(ucx0, ucy0+1)
	uid11 := sampleSurfID(ucx0+1, ucy0+1)

	warpAmp := 0.45
	if pal.isManmade[uid00] || pal.isManmade[uid10] || pal.isManmade[uid01] || pal.isManmade[uid11] {
		manmadeW := 0.0
		if pal.isManmade[uid00] {
			manmadeW += (1.0 - ufx) * (1.0 - ufy)
		}
		if pal.isManmade[uid10] {
			manmadeW += ufx * (1.0 - ufy)
		}
		if pal.isManmade[uid01] {
			manmadeW += (1.0 - ufx) * ufy
		}
		if pal.isManmade[uid11] {
			manmadeW += ufx * ufy
		}
		warpAmp = vec.Lerp(0.45, 0.12, vec.Smoothstep(0.0, 0.35, manmadeW))
	}

	// 2. Multi-frequency deterministic domain warp for organic curved transitions
	warpX := (valueNoise2D(wx*0.28, wy*0.28, 11)*0.68 + valueNoise2D(wx*0.72, wy*0.72, 37)*0.32) * warpAmp
	warpY := (valueNoise2D(wx*0.28, wy*0.28, 73)*0.68 + valueNoise2D(wx*0.72, wy*0.72, 109)*0.32) * warpAmp

	swx := wx + warpX
	swy := wy + warpY

	gx := swx*invCell - 0.5
	gy := swy*invCell - 0.5
	cx0 := int(math.Floor(gx))
	cy0 := int(math.Floor(gy))
	fx := gx - float64(cx0)
	fy := gy - float64(cy0)

	id00 := sampleSurfID(cx0, cy0)
	id10 := sampleSurfID(cx0+1, cy0)
	id01 := sampleSurfID(cx0, cy0+1)
	id11 := sampleSurfID(cx0+1, cy0+1)

	hVal := sampleHeightFast(ter.Heights, ter.Width, ter.Height, wx, wy)

	var r, g, b float64
	var lavaEmissive float64
	var roadW, dirtRoadW, concW, lavaW, sandW, rockW float64

	// Fast path when all 4 warped cell corners share the exact same surface ID
	// (skip fast path for surfWater above deep riverbed so shorelines & shallows smoothly inherit
	// the adjacent beach surface via a C1 compact-support kernel with zero cell-grid staircase!).
	allSame := id00 == id10 && id00 == id01 && id00 == id11
	if allSame && !(pal.kinds[id00] == surfWater && hVal >= pal.waterLevel-1.80) {
		k := pal.kinds[id00]
		slope := 0.0
		if k != surfRoad && k != surfConcrete && k != surfLava {
			slope = sampleSlopeFast(ter.Heights, ter.Width, ter.Height, wx, wy)
		}
		r, g, b, lavaEmissive = evalSurfaceColor(pal, id00, k, 1.0, tx, ty, wx, wy, hVal, slope)
		switch k {
		case surfRoad:
			roadW = 1.0
		case surfGravelRoad:
			dirtRoadW = 1.0
		case surfConcrete:
			concW = 1.0
		case surfLava:
			lavaW = 1.0
		case surfSand:
			sandW = 1.0
		case surfRock:
			rockW = 1.0
		case surfScree:
			rockW = 0.85
		}
	} else {
		// Accumulate bilinear weights across up to 4 unique surfaces (zero allocations)
		w00 := (1.0 - fx) * (1.0 - fy)
		w10 := fx * (1.0 - fy)
		w01 := (1.0 - fx) * fy
		w11 := fx * fy

		var uIDs [8]uint8
		var uWts [8]float64
		nUnique := 0
		addCorner := func(id uint8, w float64) {
			if w <= 1e-6 {
				return
			}
			for i := 0; i < nUnique; i++ {
				if uIDs[i] == id {
					uWts[i] += w
					return
				}
			}
			if nUnique < len(uIDs) {
				uIDs[nUnique] = id
				uWts[nUnique] = w
				nUnique++
			}
		}
		addCorner(id00, w00)
		addCorner(id10, w10)
		addCorner(id01, w01)
		addCorner(id11, w11)

		// Across dry ground and shallow water (down to -1.45u below WaterLevel), smoothly inherit
		// adjacent dry shore surfaces using a C1 compact-support radial kernel (radius 2.2 cells,
		// strictly zero before the stencil edge) so sandy/rocky/marshy shorelines NEVER exhibit
		// axis-aligned 2u cell-boundary steps on land OR underwater!
		dryShoreFade := 1.0
		if hVal < pal.waterLevel {
			dryShoreFade = vec.Smoothstep(pal.waterLevel-1.80, pal.waterLevel-0.15, hVal)
		}
		if hVal >= pal.waterLevel-1.80 {
			drySum := 0.0
			hasWater := false
			for i := 0; i < nUnique; i++ {
				if pal.kinds[uIDs[i]] == surfWater {
					hasWater = true
				} else {
					drySum += uWts[i]
				}
			}
			if hasWater {
				for i := 0; i < nUnique; i++ {
					if pal.kinds[uIDs[i]] == surfWater {
						uWts[i] = 0
					}
				}
				// Always evaluate compact C1 kernel when drySum < 0.45 so both dry bank edges and
				// shallow underwater beds transition smoothly with zero cutoff cliff.
				if drySum < 0.45 {
					var nIDs [8]uint8
					var nWts [8]float64
					nDry := 0
					nDrySum := 0.0
					nAllSum := 0.0
					const kernelR = 2.6
					for dy := -2; dy <= 3; dy++ {
						ny := cy0 + dy
						dyF := float64(ny) - gy
						dy2 := dyF * dyF
						if dy2 >= kernelR*kernelR {
							continue
						}
						for dx := -2; dx <= 3; dx++ {
							nx := cx0 + dx
							dxF := float64(nx) - gx
							r2 := dxF*dxF + dy2
							if r2 >= kernelR*kernelR {
								continue
							}
							// Compact C1 radial smoothstep kernel: strictly 0 at r == kernelR with gentle falloff.
							kw := vec.Smoothstep(kernelR, 0.0, math.Sqrt(r2))
							nAllSum += kw
							nid := sampleSurfID(nx, ny)
							if pal.kinds[nid] == surfWater {
								continue
							}
							nDrySum += kw
							found := false
							for j := 0; j < nDry; j++ {
								if nIDs[j] == nid {
									nWts[j] += kw
									found = true
									break
								}
							}
							if !found && nDry < len(nIDs) {
								nIDs[nDry] = nid
								nWts[nDry] = kw
								nDry++
							}
						}
					}
					t2x2 := vec.Smoothstep(0.0, 0.45, drySum)
					if nDrySum > 1e-6 {
						dryFrac := nDrySum / math.Max(nAllSum, 1e-6)
						// On dry ground keep 100% shore surface; underwater blend smoothly with t2x2 so
						// there is zero jump at drySum == 0.45 or at the kernel radius!
						if hVal < pal.waterLevel {
							dryShoreFade *= vec.Lerp(vec.Smoothstep(0.0, 0.42, dryFrac), 1.0, t2x2)
						}
						if drySum > 1e-6 {
							scale2x2 := t2x2 / drySum
							for i := 0; i < nUnique; i++ {
								uWts[i] *= scale2x2
							}
						}
						scaleK := (1.0 - t2x2) / nDrySum
						for j := 0; j < nDry; j++ {
							addCorner(nIDs[j], nWts[j]*scaleK)
						}
					} else {
						dryShoreFade = 0.0
						addCorner(id00, 1.0)
					}
				} else {
					invDry := 1.0 / drySum
					for i := 0; i < nUnique; i++ {
						uWts[i] *= invDry
					}
				}
			}
		}

		needSlope := false
		for i := 0; i < nUnique; i++ {
			if uWts[i] <= 1e-6 {
				continue
			}
			k := pal.kinds[uIDs[i]]
			if k != surfRoad && k != surfConcrete && k != surfLava {
				needSlope = true
				break
			}
		}
		slope := 0.0
		if needSlope {
			slope = sampleSlopeFast(ter.Heights, ter.Width, ter.Height, wx, wy)
		}

		for i := 0; i < nUnique; i++ {
			w := uWts[i]
			if w <= 1e-6 {
				continue
			}
			id := uIDs[i]
			k := pal.kinds[id]
			sr, sg, sb, em := evalSurfaceColor(pal, id, k, w, tx, ty, wx, wy, hVal, slope)
			r += sr * w
			g += sg * w
			b += sb * w
			lavaEmissive += em * w
			switch k {
			case surfRoad:
				roadW += w
			case surfGravelRoad:
				dirtRoadW += w
			case surfConcrete:
				concW += w
			case surfLava:
				lavaW += w
			case surfSand:
				sandW += w
			case surfRock:
				rockW += w
			case surfScree:
				rockW += w * 0.85
			}
		}
		sandW *= dryShoreFade
		rockW *= dryShoreFade
	}

	// 3. Crisp surface-edge shoulders/verges along road, gravel_road, and concrete borders
	if roadW > 0.18 && roadW < 0.72 {
		curb := vec.Smoothstep(0.20, 0.40, roadW) * (1.0 - vec.Smoothstep(0.48, 0.68, roadW))
		gravel := hashNoise(tx, ty)*6.0 + valueNoise2D(wx*1.8, wy*1.8, 211)*4.0
		cr := vec.Lerp(pal.roadRGB[0], 186.0, 0.48) + gravel
		cg := vec.Lerp(pal.roadRGB[1], 182.0, 0.48) + gravel
		cb := vec.Lerp(pal.roadRGB[2], 172.0, 0.48) + gravel*0.85
		mixT := curb * 0.52
		r = vec.Lerp(r, cr, mixT)
		g = vec.Lerp(g, cg, mixT)
		b = vec.Lerp(b, cb, mixT)
	}
	if dirtRoadW > 0.16 && dirtRoadW < 0.72 {
		verge := vec.Smoothstep(0.16, 0.38, dirtRoadW) * (1.0 - vec.Smoothstep(0.48, 0.72, dirtRoadW))
		dust := hashNoise(tx, ty) * 4.0
		r += (13.0 + dust) * verge * 0.65
		g += (11.0 + dust) * verge * 0.65
		b += (6.0 + dust*0.7) * verge * 0.65
	}
	if concW > 0.22 && concW < 0.66 {
		bevel := vec.Smoothstep(0.24, 0.42, concW) * (1.0 - vec.Smoothstep(0.48, 0.66, concW))
		r += 14.0 * bevel * 0.55
		g += 14.0 * bevel * 0.55
		b += 13.0 * bevel * 0.55
	}

	// 4. Smooth underwater riverbed transition below WaterLevel (golden sand off sandy beaches,
	// wet grey cobble stone off rocky beaches, muted earthy silt off grass/marsh/swamp banks).
	if hVal < pal.waterLevel && lavaW < 0.5 {
		subMask := vec.Smoothstep(pal.waterLevel, pal.waterLevel-0.85, hVal) * (1.0 - lavaW)
		br, bg, bb := evalRiverbedColor(pal, tx, ty, wx, wy, hVal, sandW, rockW)
		r = vec.Lerp(r, br, subMask)
		g = vec.Lerp(g, bg, subMask)
		b = vec.Lerp(b, bb, subMask)
		lavaEmissive *= (1.0 - subMask)
	}

	alpha := uint8(255)
	if lavaEmissive > 0.004 {
		alpha = clampByte(255.0 - vec.Clamp(lavaEmissive, 0.0, 1.0)*200.0)
	}

	return color.RGBA{
		R: clampByte(r),
		G: clampByte(g),
		B: clampByte(b),
		A: alpha,
	}
}

func evalRiverbedColor(pal *albedoPalette, tx, ty int, wx, wy, hVal, sandW, rockW float64) (float64, float64, float64) {
	bedT := vec.Clamp((pal.waterLevel-hVal)/2.4, 0.0, 1.0)
	// Shallow bed matches sandy shores where sandW > 0 and cool wet cobble stone where rockW > 0;
	// off grass/marsh/swamp banks it uses neutral damp river-silt (not bright lawn green).
	siltR := pal.rockRGB[0]*0.42 + pal.baseRGB[0]*0.26 + pal.waterDeep[0]*0.22
	siltG := pal.rockRGB[1]*0.42 + pal.baseRGB[1]*0.28 + pal.waterDeep[1]*0.22
	siltB := pal.rockRGB[2]*0.40 + pal.baseRGB[2]*0.24 + pal.waterDeep[2]*0.26

	cobbleR := pal.rockRGB[0]*0.76 + pal.waterDeep[0]*0.12
	cobbleG := pal.rockRGB[1]*0.76 + pal.waterDeep[1]*0.12
	cobbleB := pal.rockRGB[2]*0.78 + pal.waterDeep[2]*0.14

	shallowR := vec.Lerp(siltR, pal.sandRGB[0], vec.Clamp(sandW, 0, 1))
	shallowG := vec.Lerp(siltG, pal.sandRGB[1], vec.Clamp(sandW, 0, 1))
	shallowB := vec.Lerp(siltB, pal.sandRGB[2], vec.Clamp(sandW, 0, 1))
	if rockW > 0 {
		rw := vec.Clamp(rockW, 0, 1)
		shallowR = vec.Lerp(shallowR, cobbleR, rw)
		shallowG = vec.Lerp(shallowG, cobbleG, rw)
		shallowB = vec.Lerp(shallowB, cobbleB, rw)
	}

	deepR := pal.baseRGB[0]*0.26 + pal.waterDeep[0]*0.60
	deepG := pal.baseRGB[1]*0.28 + pal.waterDeep[1]*0.60
	deepB := pal.baseRGB[2]*0.28 + pal.waterDeep[2]*0.60

	r := vec.Lerp(shallowR, deepR, bedT)
	g := vec.Lerp(shallowG, deepG, bedT)
	b := vec.Lerp(shallowB, deepB, bedT)

	// Subtle riverbed pebbles & current ripples
	ripple := valueNoise2D(wx*0.55, wy*0.55, 801)*6.0 + hashNoise(tx, ty)*4.5
	return r + ripple, g + ripple*0.95, b + ripple*0.85
}

func evalRockColor(pal *albedoPalette, base [3]float64, tx, ty int, wx, wy, hVal float64) (float64, float64, float64) {
	// Layered geological cliff strata modulated by elevation + horizontal warp
	strataWarp := valueNoise2D(wx*0.14, wy*0.14, 601)*1.4 + valueNoise2D(wx*0.45, wy*0.45, 602)*0.45
	strata := math.Sin((hVal*1.35 + strataWarp) * 2.2)

	// Dark fractured slate crevices
	crev1 := math.Abs(valueNoise2D(wx*0.65+strataWarp*0.3, wy*0.65, 603))
	crev2 := math.Abs(valueNoise2D(wx*1.45, wy*1.45-strataWarp*0.2, 604))
	crevice := vec.Smoothstep(0.18, 0.02, crev1)*0.65 + vec.Smoothstep(0.14, 0.02, crev2)*0.35

	grain := hashNoise(tx, ty) * 6.5
	r := base[0] + strata*11.0 - crevice*28.0 + grain
	g := base[1] + strata*10.5 - crevice*27.0 + grain
	b := base[2] + strata*9.5 - crevice*25.0 + grain*0.9
	return r, g, b
}

func evalSurfaceColor(
	pal *albedoPalette,
	id uint8,
	k surfaceKind,
	weight float64,
	tx, ty int,
	wx, wy, hVal, slope float64,
) (r, g, b, emissive float64) {
	base := pal.colors[id]
	fine := hashNoise(tx, ty)

	switch k {
	case surfGround:
		// Multi-scale organic meadow mottling: broad 14u tonal patches + medium 4u clover/soil + 0.5u grass tufts
		broad := valueNoise2D(wx*0.072, wy*0.072, 101)
		med := valueNoise2D(wx*0.26, wy*0.26, 102)
		tuft := valueNoise2D(wx*1.85, wy*1.85, 103)
		r = base[0] + broad*10.0 + med*5.5 + tuft*4.0 + fine*4.5
		g = base[1] + broad*12.5 + med*7.0 + tuft*5.5 + fine*5.0
		b = base[2] + broad*4.5 + med*3.0 + tuft*2.5 + fine*3.2

	case surfRoad:
		// Dark paved asphalt aggregate + worn lighter tire tracks + weathered micro-cracks
		agg := fine*5.5 + valueNoise2D(wx*1.65, wy*1.65, 201)*3.5
		macro := valueNoise2D(wx*0.18, wy*0.18, 205) * 5.0
		r = base[0] + agg + macro
		g = base[1] + agg + macro
		b = base[2] + agg*0.95 + macro*0.95

		// Subtle worn lighter tire track band inside roadbed
		if weight > 0.62 {
			trackZone := vec.Smoothstep(0.64, 0.78, weight) * (1.0 - 0.55*vec.Smoothstep(0.92, 1.0, weight))
			trackMod := 0.7 + 0.3*valueNoise2D(wx*0.35, wy*0.35, 204)
			wear := trackZone * trackMod * 9.5
			r += wear
			g += wear
			b += wear * 0.9
		}
		// Subtle weathered asphalt micro-cracks
		crackN := math.Abs(valueNoise2D(wx*0.85, wy*0.85, 203))
		if crackN < 0.085 {
			crack := vec.Smoothstep(0.085, 0.015, crackN) * 15.0
			r -= crack
			g -= crack
			b -= crack * 0.95
		}

	case surfGravelRoad:
		// Weathered crushed-stone gravel track with fine limestone/slate grit, compacted tire lanes,
		// and subtle reclaiming grass tufts sprouting along the center crown & verges (no bare mud/dirt).
		pebA := hash2D(int(math.Floor(wx*2.2)), int(math.Floor(wy*2.2)), 904)
		gravel := fine*6.5 + pebA*5.5 + valueNoise2D(wx*1.5, wy*1.5, 901)*4.8
		broad := valueNoise2D(wx*0.18, wy*0.18, 903) * 6.5
		r = base[0] + gravel + broad
		g = base[1] + gravel*0.98 + broad*0.95
		b = base[2] + gravel*0.92 + broad*0.88

		if weight > 0.62 {
			rutZone := vec.Smoothstep(0.62, 0.76, weight) * (1.0 - vec.Smoothstep(0.88, 0.99, weight))
			rutMod := 0.65 + 0.35*valueNoise2D(wx*0.32, wy*0.32, 902)
			r -= rutZone * rutMod * 11.0
			g -= rutZone * rutMod * 10.5
			b -= rutZone * rutMod * 9.5
			if weight > 0.92 {
				// Subtle reclaiming grass wisps along the weathered center crown of old gravel roads.
				crownTuft := valueNoise2D(wx*1.35, wy*1.35, 905)
				if crownTuft > 0.18 {
					ct := vec.Smoothstep(0.92, 1.0, weight) * vec.Smoothstep(0.18, 0.72, crownTuft) * 0.42
					r = vec.Lerp(r, pal.baseRGB[0]+8.0, ct)
					g = vec.Lerp(g, pal.baseRGB[1]+10.0, ct)
					b = vec.Lerp(b, pal.baseRGB[2]+4.0, ct)
				}
			}
		}

	case surfMud:
		// Rich boggy soil with wet glossy puddle mottling & cool sky reflection tint in hollows
		pool := valueNoise2D(wx*0.24, wy*0.24, 301)*0.65 + valueNoise2D(wx*0.58, wy*0.58, 302)*0.35
		clod := valueNoise2D(wx*1.5, wy*1.5, 303)*4.5 + fine*5.5
		r = base[0] + clod
		g = base[1] + clod*0.88
		b = base[2] + clod*0.75
		if pool < -0.10 {
			wet := vec.Smoothstep(-0.10, -0.55, pool)
			r += -19.0*wet + 2.0*wet
			g += -15.0*wet + 7.0*wet
			b += -9.0*wet + 15.0*wet
		} else if pool > 0.12 {
			dry := vec.Smoothstep(0.12, 0.58, pool)
			r += 11.0 * dry
			g += 9.0 * dry
			b += 5.5 * dry
		}

	case surfMarsh:
		// Soggy olive-green fen meadow with damp sedge grass, brighter reed tufts & light seepage hollows
		bog := valueNoise2D(wx*0.28, wy*0.28, 1001)*0.60 + valueNoise2D(wx*0.72, wy*0.72, 1002)*0.40
		r = base[0] + fine*4.5
		g = base[1] + fine*5.5
		b = base[2] + fine*3.8
		if bog < -0.18 {
			poolT := vec.Smoothstep(-0.18, -0.60, bog) * 0.48
			r = vec.Lerp(r, pal.waterDeep[0]*0.90+12.0, poolT)
			g = vec.Lerp(g, pal.waterDeep[1]*0.92+16.0, poolT)
			b = vec.Lerp(b, pal.waterDeep[2]*0.72+8.0, poolT)
		}
		reed := valueNoise2D(wx*1.85, wy*1.85, 1003)
		if reed > 0.24 && bog > -0.22 {
			tuft := vec.Smoothstep(0.24, 0.74, reed)
			r += 18.0 * tuft
			g += 26.0 * tuft
			b += 8.0 * tuft
		}

	case surfSwamp:
		// Deep dark mossy mire with standing teal-green bog pools, dark peat & lush emerald moss hummocks
		mire := valueNoise2D(wx*0.24, wy*0.24, 1301)*0.62 + valueNoise2D(wx*0.66, wy*0.66, 1302)*0.38
		r = base[0] + fine*4.0
		g = base[1] + fine*4.8
		b = base[2] + fine*3.8
		if mire < 0.04 {
			// Standing dark bog water pockets
			poolT := vec.Smoothstep(0.04, -0.46, mire) * 0.72
			r = vec.Lerp(r, pal.waterDeep[0]*0.78+4.0, poolT)
			g = vec.Lerp(g, pal.waterDeep[1]*0.86+10.0, poolT)
			b = vec.Lerp(b, pal.waterDeep[2]*0.78+6.0, poolT)
		} else {
			// Lush mossy hummocks & cattail/sedge clusters rising out of the swamp
			moss := valueNoise2D(wx*1.45, wy*1.45, 1303)
			if moss > 0.14 {
				tuft := vec.Smoothstep(0.14, 0.72, moss) * vec.Smoothstep(0.04, 0.28, mire)
				r += 10.0 * tuft
				g += 24.0 * tuft
				b += 6.0 * tuft
			}
		}

	case surfSand:
		// Wind-swept directional dune ripples + broad dune sweep + fine bright silica grain
		warp := valueNoise2D(wx*0.18, wy*0.18, 401)
		ripple := math.Sin(wx*0.70 + wy*0.45 + warp*2.2)
		dune := valueNoise2D(wx*0.06, wy*0.06, 402) * 8.0
		glint := 0.0
		if fine > 0.84 {
			glint = 7.5
		}
		r = base[0] + ripple*7.5 + dune + fine*5.5 + glint
		g = base[1] + ripple*6.5 + dune*0.92 + fine*5.0 + glint
		b = base[2] + ripple*4.5 + dune*0.75 + fine*4.2 + glint*0.8

	case surfSnow:
		// Wind-carved sastrugi drift undulations, cool pale-blue shadow hollows & crisp frost highlights
		sw := valueNoise2D(wx*0.16, wy*0.16, 501)
		drift := math.Sin(wx*0.42-wy*0.28+sw*2.4)*0.60 + valueNoise2D(wx*0.35, wy*0.35, 502)*0.40
		r = base[0] + fine*4.0
		g = base[1] + fine*4.0
		b = base[2] + fine*4.5
		if drift < 0 {
			// Cool pale-blue shadow hollows
			r += drift * 15.0
			g += drift * 8.5
			b += drift * 2.0
		} else {
			// Crisp bright frost crests
			r += drift * 9.5
			g += drift * 9.5
			b += drift * 10.5
		}

	case surfRock:
		r, g, b = evalRockColor(pal, base, tx, ty, wx, wy, hVal)

	case surfScree:
		// Loose angular mountain talus, dry gully cobble & stony beach shingle (multi-tone stone pebbles + grit).
		jx := valueNoise2D(wx*0.75, wy*0.75, 1401) * 0.42
		jy := valueNoise2D(wx*0.75, wy*0.75, 1402) * 0.42
		cobA := hash2D(int(math.Floor(wx*1.75+jx)), int(math.Floor(wy*1.75+jy)), 1403)
		cobB := hash2D(int(math.Floor((wx-wy)*1.35)), int(math.Floor((wx+wy)*1.35)), 1404)
		broad := valueNoise2D(wx*0.16, wy*0.16, 1405) * 9.0
		stone := (cobA*0.62 + cobB*0.38) * 20.0
		r = base[0] + broad + stone + fine*7.0
		g = base[1] + broad*0.98 + stone*0.98 + fine*6.8
		b = base[2] + broad*0.94 + stone*0.95 + fine*6.5
		if cobA > 0.60 {
			// Sunlit pale limestone/quartz shingle pebble
			r += 11.0
			g += 10.5
			b += 8.5
		} else if cobB < -0.58 {
			// Cool shadow gap between loose cobbles
			r -= 16.0
			g -= 15.5
			b -= 14.0
		}

	case surfForestFloor:
		// Rich mossy woodland loam, fallen leaf/pine-needle litter & dappled canopy humus.
		canopyShade := valueNoise2D(wx*0.12, wy*0.12, 1501) * 9.5
		humus := valueNoise2D(wx*0.42, wy*0.42, 1502) * 6.5
		litter := valueNoise2D(wx*1.95, wy*1.95, 1503)
		r = base[0] + canopyShade*0.85 + humus*0.95 + fine*4.5
		g = base[1] + canopyShade*1.05 + humus*0.85 + fine*5.0
		b = base[2] + canopyShade*0.65 + humus*0.60 + fine*3.2
		if litter > 0.28 {
			// Warm russet-ochre fallen leaf / pine needle flecks
			lt := vec.Smoothstep(0.28, 0.80, litter)
			r += 15.0 * lt
			g += 7.5 * lt
			b -= 3.0 * lt
		} else if litter < -0.25 {
			// Rich dark-green woodland moss patch
			mt := vec.Smoothstep(-0.25, -0.78, litter)
			r -= 8.0 * mt
			g += 11.0 * mt
			b -= 3.5 * mt
		}

	case surfRubble:
		// High-contrast chunky angular masonry/stone scatter + dusty mortar speckles
		jx := valueNoise2D(wx*0.9, wy*0.9, 701) * 0.35
		jy := valueNoise2D(wx*0.9, wy*0.9, 702) * 0.35
		blockA := hash2D(int(math.Floor(wx*1.15+jx)), int(math.Floor(wy*1.15+jy)), 703)
		blockB := hash2D(int(math.Floor((wx+wy)*0.92)), int(math.Floor((wx-wy)*0.92)), 704)
		chunk := (blockA*0.65 + blockB*0.35) * 26.0
		r = base[0] + chunk + fine*8.5
		g = base[1] + chunk*0.96 + fine*8.0
		b = base[2] + chunk*0.90 + fine*7.5
		if blockA > 0.62 {
			// Broken brick / warm masonry highlight
			r += 11.0
			g += 3.0
			b -= 4.0
		} else if blockB < -0.55 {
			// Deep angular shadow pocket between rubble chunks
			r -= 24.0
			g -= 22.0
			b -= 20.0
		}

	case surfConcrete:
		// Poured industrial concrete slabs with crisp 4.0u expansion joints, per-slab tint & oil weathering
		slabX := int(math.Floor(wx * 0.25))
		slabY := int(math.Floor(wy * 0.25))
		slabTint := hash2D(slabX, slabY, 1101) * 5.5
		lx := wx - float64(slabX)*4.0
		ly := wy - float64(slabY)*4.0
		dJoint := math.Min(math.Min(lx, 4.0-lx), math.Min(ly, 4.0-ly))
		joint := 1.0 - vec.Smoothstep(0.06, 0.22, dJoint)
		stain := valueNoise2D(wx*0.32, wy*0.32, 1102)
		oil := 0.0
		if stain < -0.32 {
			oil = vec.Smoothstep(-0.32, -0.78, stain) * 14.0
		}
		r = base[0] + slabTint - joint*24.0 - oil + fine*3.8
		g = base[1] + slabTint - joint*24.0 - oil*1.05 + fine*3.8
		b = base[2] + slabTint*0.95 - joint*23.0 - oil*1.20 + fine*3.6

	case surfScorched:
		// Deep charred soot-black blast center fading irregularly into ashy umber/charcoal margins
		soot := valueNoise2D(wx*0.45, wy*0.45, 1201)*0.60 + valueNoise2D(wx*1.15, wy*1.15, 1202)*0.40
		charDepth := vec.Smoothstep(0.32, 0.88, weight)
		ash := 0.0
		if soot > 0.26 {
			ash = vec.Smoothstep(0.26, 0.78, soot)
		}
		r = base[0] - charDepth*22.0 + ash*15.0 + fine*6.0
		g = base[1] - charDepth*21.0 + ash*12.0 + fine*5.5
		b = base[2] - charDepth*19.0 + ash*9.0 + fine*5.0

	case surfWater:
		// Real water is rendered by the translucent 3D water plane at WaterLevel;
		// underwater pixels and coarse 2x2 surfWater cells straddling dry banks
		// must render as natural damp shoreline/riverbed (never opaque blue or fake sand).
		if hVal < pal.waterLevel+2.2 {
			r, g, b = evalRiverbedColor(pal, tx, ty, wx, wy, math.Min(hVal, pal.waterLevel), 0.0, 0.0)
		} else {
			ripple := valueNoise2D(wx*0.45, wy*0.45, 802)*9.0 + fine*4.5
			r = base[0] + ripple*0.75
			g = base[1] + ripple*0.95
			b = base[2] + ripple*1.05
		}

	case surfLava:
		// Glowing orange-yellow molten veins coursing between dark cooled basalt crust plates
		lwX := wx*0.32 + valueNoise2D(wx*0.22, wy*0.22, 851)*1.3
		lwY := wy*0.32 + valueNoise2D(wx*0.22, wy*0.22, 852)*1.3
		ridge := 1.0 - math.Abs(valueNoise2D(lwX, lwY, 853))
		vein := vec.Smoothstep(0.38, 0.88, ridge)
		hotCore := vec.Smoothstep(0.76, 0.97, ridge)

		crustGrain := fine*5.0 + valueNoise2D(wx*1.2, wy*1.2, 854)*6.0
		crustR := 60.0 + crustGrain
		crustG := 30.0 + crustGrain*0.6
		crustB := 24.0 + crustGrain*0.5

		moltenR := math.Min(255.0, base[0]*1.05+10.0)
		moltenG := math.Min(255.0, base[1]*1.18+12.0)
		moltenB := math.Min(255.0, base[2]*0.95+4.0)

		r = vec.Lerp(crustR, moltenR, vein)
		g = vec.Lerp(crustG, moltenG, vein)
		b = vec.Lerp(crustB, moltenB, vein)

		r = vec.Lerp(r, 255.0, hotCore)
		g = vec.Lerp(g, 226.0, hotCore)
		b = vec.Lerp(b, 92.0, hotCore)
		emissive = vec.Clamp(vein*0.85+hotCore*0.15, 0.0, 1.0)
	}

	// Continuous slope -> weathered rock transition on steep impassable mountain slopes
	// (keeps rolling passable hills grassy while letting smooth impassable slopes reveal natural rock).
	if k != surfRock && k != surfRoad && k != surfConcrete && k != surfLava {
		var rockT float64
		if pal.isSlopeBase[id] {
			if slope > pal.maxSlope*0.85 {
				rockT = vec.Smoothstep(pal.maxSlope*0.85, pal.maxSlope*1.65, slope)
			}
		} else if slope > pal.maxSlope*1.10 {
			rockT = vec.Smoothstep(pal.maxSlope*1.10, pal.maxSlope*1.85, slope)
		}
		if rockT > 0.001 {
			rr, rg, rb := evalRockColor(pal, pal.rockRGB, tx, ty, wx, wy, hVal)
			r = vec.Lerp(r, rr, rockT*0.88)
			g = vec.Lerp(g, rg, rockT*0.88)
			b = vec.Lerp(b, rb, rockT*0.88)
		}
	}

	return r, g, b, emissive
}

func sampleHeightFast(heights []float32, w, h int, wx, wy float64) float64 {
	if wx < 0 {
		wx = 0
	} else if maxX := float64(w - 1); wx > maxX {
		wx = maxX
	}
	if wy < 0 {
		wy = 0
	} else if maxY := float64(h - 1); wy > maxY {
		wy = maxY
	}
	x0 := int(wx)
	y0 := int(wy)
	x1 := x0 + 1
	if x1 >= w {
		x1 = w - 1
	}
	y1 := y0 + 1
	if y1 >= h {
		y1 = h - 1
	}
	tx := wx - float64(x0)
	ty := wy - float64(y0)
	row0 := y0 * w
	row1 := y1 * w
	h00 := float64(heights[row0+x0])
	h10 := float64(heights[row0+x1])
	h01 := float64(heights[row1+x0])
	h11 := float64(heights[row1+x1])
	hx0 := h00 + (h10-h00)*tx
	hx1 := h01 + (h11-h01)*tx
	return hx0 + (hx1-hx0)*ty
}

func sampleSlopeFast(heights []float32, w, h int, wx, wy float64) float64 {
	const eps = 0.5
	maxX := float64(w - 1)
	maxY := float64(h - 1)
	x0 := wx - eps
	if x0 < 0 {
		x0 = 0
	}
	x1 := wx + eps
	if x1 > maxX {
		x1 = maxX
	}
	y0 := wy - eps
	if y0 < 0 {
		y0 = 0
	}
	y1 := wy + eps
	if y1 > maxY {
		y1 = maxY
	}
	dx := x1 - x0
	dy := y1 - y0
	gx, gy := 0.0, 0.0
	if dx > 1e-6 {
		gx = (sampleHeightFast(heights, w, h, x1, wy) - sampleHeightFast(heights, w, h, x0, wy)) / dx
	}
	if dy > 1e-6 {
		gy = (sampleHeightFast(heights, w, h, wx, y1) - sampleHeightFast(heights, w, h, wx, y0)) / dy
	}
	return math.Sqrt(gx*gx + gy*gy)
}

func hash2D(ix, iy int, seed uint64) float64 {
	h := uint64(ix)*0x9e3779b97f4a7c15 ^ uint64(iy)*0xbf58476d1ce4e5b9 ^ seed*0x94d049bb133111eb
	h = (h ^ (h >> 30)) * 0xbf58476d1ce4e5b9
	h = (h ^ (h >> 27)) * 0x94d049bb133111eb
	h ^= h >> 31
	return (float64(h>>11)/float64(uint64(1)<<53))*2.0 - 1.0
}

func valueNoise2D(x, y float64, seed uint64) float64 {
	ix := int(math.Floor(x))
	iy := int(math.Floor(y))
	fx := x - float64(ix)
	fy := y - float64(iy)
	ux := fx * fx * (3.0 - 2.0*fx)
	uy := fy * fy * (3.0 - 2.0*fy)

	n00 := hash2D(ix, iy, seed)
	n10 := hash2D(ix+1, iy, seed)
	n01 := hash2D(ix, iy+1, seed)
	n11 := hash2D(ix+1, iy+1, seed)

	nx0 := n00 + (n10-n00)*ux
	nx1 := n01 + (n11-n01)*ux
	return nx0 + (nx1-nx0)*uy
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

			// 2. Smooth cliff crest outline + base AO — only sheer rocky cliffs (slope > maxSlope*1.90)
			// darken strongly so smooth impassable mountain slopes (0.66..1.20) shade naturally.
			sl := float64(slopes[y*w+x])
			cliffFace := vec.Smoothstep(maxSlope*1.90, maxSlope*2.75, sl)
			cliffAO := 1.0 - 0.72*cliffFace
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
						if nsl > maxSlope*1.95 && float64(ter.Heights[ny*w+nx]) > h0+1.5 {
							nStrength := vec.Smoothstep(maxSlope*1.95, maxSlope*2.65, nsl)
							dist := math.Hypot(float64(dx), float64(dy))
							if dist <= 3.2 {
								ao := 1.0 - 0.34*nStrength*(1.0-dist/3.2)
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

