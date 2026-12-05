package render

import (
	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/vec"
)

// Shared GLSL #version 330 shaders and uniform helpers for the directional shadow pass
// and lit/shadowed 3D units & props.

// glslShadowTapBilinear provides bilinear-filtered depth comparison on texture2 (shadowMap)
// shared across terrainFS, unitLitFS, and waterFS.
const glslShadowTapBilinear = `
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
`

const shadowDepthVS = `#version 330

in vec3 vertexPosition;

uniform mat4 mvp;

void main() {
    gl_Position = mvp * vec4(vertexPosition, 1.0);
}
`

const shadowDepthFS = `#version 330

out vec4 finalColor;

void main() {
    finalColor = vec4(1.0);
}
`

const unitLitVS = `#version 330

in vec3 vertexPosition;
in vec3 vertexNormal;
in vec4 vertexColor;

uniform mat4 mvp;
uniform mat4 matModel;
uniform mat4 lightVP;

out vec3 fragWorldPos;
out vec3 fragNormal;
out vec4 fragColor;
out vec4 fragLightSpace;

void main() {
    vec4 wp = matModel * vec4(vertexPosition, 1.0);
    fragWorldPos = wp.xyz;
    fragNormal = normalize(mat3(matModel) * vertexNormal);
    fragColor = vertexColor;
    // Solid casters use front-face culling in the shadow pass, so only a tiny normal offset is needed
    fragLightSpace = lightVP * vec4(wp.xyz + fragNormal * 0.03, 1.0);
    gl_Position = mvp * vec4(vertexPosition, 1.0);
}
`

const unitLitFS = `#version 330

in vec3 fragWorldPos;
in vec3 fragNormal;
in vec4 fragColor;
in vec4 fragLightSpace;

uniform sampler2D texture1; // terrain cue texture: R=baked cliff shadow, A=shadow ceiling height (bound via MapSpecular)
uniform sampler2D texture2; // directional shadow depth map of 3D objects (bound via MapNormal)
uniform vec3 sunDir;
uniform vec3 teamColor;
uniform vec3 teamAccent;
uniform float shadowEnabled;
uniform float shadowTexelSize;
uniform vec2 terrainSize;
uniform float hasTerrainCue;
uniform float alphaMult;

out vec4 finalColor;
` + glslShadowTapBilinear + `
float sampleShadowPCF(vec4 lightPos) {
    if (shadowEnabled < 0.5) return 1.0;
    vec3 proj = lightPos.xyz / max(lightPos.w, 0.0001);
    proj = proj * 0.5 + 0.5;
    if (proj.x <= 0.002 || proj.x >= 0.998 || proj.y <= 0.002 || proj.y >= 0.998 || proj.z > 1.0 || proj.z < 0.0) {
        return 1.0;
    }
    // Front-face-culled solid shadow map needs only a tiny depth bias (~0.10u)
    float cmpZ = proj.z - 0.00028;

    vec2 off = vec2(shadowTexelSize * 0.55);
    float lit = 0.0;
    lit += shadowTapBilinear(proj.xy + vec2(-off.x, -off.y), cmpZ);
    lit += shadowTapBilinear(proj.xy + vec2(+off.x, -off.y), cmpZ);
    lit += shadowTapBilinear(proj.xy + vec2(-off.x, +off.y), cmpZ);
    lit += shadowTapBilinear(proj.xy + vec2(+off.x, +off.y), cmpZ);
    return lit * 0.25;
}

float sampleTerrainCliffShadow(vec3 wp) {
    if (hasTerrainCue < 0.5 || terrainSize.x <= 1.0 || terrainSize.y <= 1.0) return 1.0;
    vec2 uv = clamp(wp.xz / terrainSize, vec2(0.0), vec2(1.0));
    vec4 cue = texture(texture1, uv);
    // cue.a encodes the world elevation of the cliff shadow ceiling (normalized over 0..48u)
    float shadowCeilY = cue.a * 48.0;
    float inHeight = 1.0 - smoothstep(shadowCeilY - 1.5, shadowCeilY + 0.5, wp.y);
    return mix(1.0, cue.r, inHeight);
}

void main() {
    // Decode vertexColor.a team-tint convention:
    //   a < 0.05  -> literal RGB (tracks, barrels, rocks, metallic parts)
    //   a < 0.78  -> primary team hull color modulated by vertexColor.r
    //   a >= 0.78 -> accent team turret/deck color modulated by vertexColor.r
    vec3 albedo;
    if (fragColor.a < 0.05) {
        albedo = fragColor.rgb;
    } else if (fragColor.a < 0.78) {
        albedo = teamColor * fragColor.r;
    } else {
        albedo = teamAccent * fragColor.r;
    }

    vec3 N = normalize(fragNormal);
    vec3 L = normalize(sunDir);
    float rawNdotL = dot(N, L);
    float ndotl = clamp(rawNdotL, 0.0, 1.0);
    // Facets facing away from the sun (rawNdotL <= 0) are the back-faces rendered into the
    // front-face-culled shadow map; geometrically they are already in self-shadow, so forcing
    // objShadow to 0 when rawNdotL <= 0 prevents discrete shadow-texel stair-step acne on shaded flanks!
    float objShadow = (rawNdotL <= 0.0) ? 0.0 : sampleShadowPCF(fragLightSpace) * smoothstep(0.0, 0.06, rawNdotL);
    float cliffShadow = sampleTerrainCliffShadow(fragWorldPos);
    float shadow = min(objShadow, cliffShadow);

    // Match terrain lighting warmth while keeping silhouettes crisp from 90° top-down
    vec3 ambient = vec3(0.46, 0.50, 0.56);
    float hemi = 0.06 * clamp(N.y, 0.0, 1.0);
    vec3 sunLight = vec3(0.76, 0.73, 0.66) * (0.14 + 0.86 * ndotl) * mix(0.36, 1.0, shadow);

    vec3 col = albedo * (ambient + hemi + sunLight);
    finalColor = vec4(clamp(col, 0.0, 1.0), clamp(alphaMult, 0.0, 1.0));
}
`

// Standalone pointer-free uniform scratch buffers (cannot be embedded inside structs holding
// Go pointers or Go 1.24 cgo pointer checks reject passing slices of them to SetShaderValue).
var (
	uniformF1   [1]float32
	uniformVec3 [3]float32
)

// litShader encapsulates a compiled unitLitVS/unitLitFS shader program, its raylib Material,
// and its uniform locations (shared by UnitRenderer and TerrainRenderer static map markers).
type litShader struct {
	shader             rl.Shader
	material           rl.Material
	locLightVP         int32
	locSunDir          int32
	locTeamColor       int32
	locTeamAccent      int32
	locShadowEnabled   int32
	locShadowTexelSize int32
	locTerrainSize     int32
	locHasTerrainCue   int32
	locAlphaMult       int32
}

func newLitShader(sunDir vec.Vec3) litShader {
	sh := rl.LoadShaderFromMemory(unitLitVS, unitLitFS)
	ls := litShader{
		shader:             sh,
		material:           rl.LoadMaterialDefault(),
		locLightVP:         rl.GetShaderLocation(sh, "lightVP"),
		locSunDir:          rl.GetShaderLocation(sh, "sunDir"),
		locTeamColor:       rl.GetShaderLocation(sh, "teamColor"),
		locTeamAccent:      rl.GetShaderLocation(sh, "teamAccent"),
		locShadowEnabled:   rl.GetShaderLocation(sh, "shadowEnabled"),
		locShadowTexelSize: rl.GetShaderLocation(sh, "shadowTexelSize"),
		locTerrainSize:     rl.GetShaderLocation(sh, "terrainSize"),
		locHasTerrainCue:   rl.GetShaderLocation(sh, "hasTerrainCue"),
		locAlphaMult:       rl.GetShaderLocation(sh, "alphaMult"),
	}
	ls.material.Shader = sh
	s := sunDir.Norm()
	rl.SetShaderValue(sh, ls.locSunDir, []float32{float32(s.X), float32(s.Y), float32(s.Z)}, rl.ShaderUniformVec3)
	rl.SetShaderValue(sh, ls.locHasTerrainCue, []float32{0.0}, rl.ShaderUniformFloat)
	rl.SetShaderValue(sh, ls.locAlphaMult, []float32{1.0}, rl.ShaderUniformFloat)
	return ls
}

func (ls *litShader) bindTerrainCue(cueTex rl.Texture2D, worldW, worldH float32) {
	ls.material.GetMap(rl.MapSpecular).Texture = cueTex
	rl.SetShaderValue(ls.shader, ls.locTerrainSize, []float32{worldW, worldH}, rl.ShaderUniformVec2)
	rl.SetShaderValue(ls.shader, ls.locHasTerrainCue, []float32{1.0}, rl.ShaderUniformFloat)
}

func (ls *litShader) bindShadow(sm *ShadowMap) {
	if sm != nil && sm.Valid() {
		ls.material.GetMap(rl.MapNormal).Texture = sm.DepthTexture()
		rl.SetShaderValueMatrix(ls.shader, ls.locLightVP, sm.LightVP())
		uniformF1[0] = 1.0
		rl.SetShaderValue(ls.shader, ls.locShadowEnabled, uniformF1[:], rl.ShaderUniformFloat)
		uniformF1[0] = 1.0 / float32(sm.Size())
		rl.SetShaderValue(ls.shader, ls.locShadowTexelSize, uniformF1[:], rl.ShaderUniformFloat)
	} else {
		ls.material.GetMap(rl.MapNormal).Texture = rl.Texture2D{}
		uniformF1[0] = 0.0
		rl.SetShaderValue(ls.shader, ls.locShadowEnabled, uniformF1[:], rl.ShaderUniformFloat)
	}
}

func (ls *litShader) setPalette(hull, accent [3]float32) {
	uniformVec3 = hull
	rl.SetShaderValue(ls.shader, ls.locTeamColor, uniformVec3[:], rl.ShaderUniformVec3)
	uniformVec3 = accent
	rl.SetShaderValue(ls.shader, ls.locTeamAccent, uniformVec3[:], rl.ShaderUniformVec3)
}

func (ls *litShader) setAlpha(a float32) {
	uniformF1[0] = a
	rl.SetShaderValue(ls.shader, ls.locAlphaMult, uniformF1[:], rl.ShaderUniformFloat)
}

func (ls *litShader) unload() {
	if ls.shader.ID > 0 {
		rl.UnloadShader(ls.shader)
		ls.shader = rl.Shader{}
	}
}
