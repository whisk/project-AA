package render

import (
	"runtime"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

const waterMaxCueDepth = 5.8

const waterVS = `#version 330

in vec3 vertexPosition;
in vec2 vertexTexCoord;

uniform mat4 mvp;
uniform mat4 matModel;
uniform mat4 lightVP;

out vec3 fragWorldPos;
out vec2 fragTexCoord;
out vec4 fragLightSpace;

void main() {
    vec4 wp = matModel * vec4(vertexPosition, 1.0);
    fragWorldPos = wp.xyz;
    fragTexCoord = vertexTexCoord;
    fragLightSpace = lightVP * wp;
    gl_Position = mvp * vec4(vertexPosition, 1.0);
}
`

const waterFS = `#version 330

in vec3 fragWorldPos;
in vec2 fragTexCoord;
in vec4 fragLightSpace;

uniform sampler2D texture1; // cueTex: R=baked terrain shadow, B=waterDepth/5.8
uniform sampler2D texture2; // dynamic object shadow depth map (bound via MapNormal)

uniform vec3 sunDir;
uniform vec3 camPos;
uniform vec3 waterShallow;
uniform vec3 waterDeep;
uniform float uTime;
uniform float shadowEnabled;
uniform float shadowTexelSize;

out vec4 finalColor;
` + glslShadowTapBilinear + `
float sampleWaterShadow(vec4 lightPos) {
    if (shadowEnabled < 0.5) return 1.0;
    vec3 proj = lightPos.xyz / max(lightPos.w, 0.0001);
    proj = proj * 0.5 + 0.5;
    if (proj.x <= 0.0 || proj.x >= 1.0 || proj.y <= 0.0 || proj.y >= 1.0 || proj.z > 1.0 || proj.z < 0.0) {
        return 1.0;
    }
    float edge = min(min(proj.x, 1.0 - proj.x), min(proj.y, 1.0 - proj.y));
    float borderFade = smoothstep(0.0, 0.04, edge);
    float cmpZ = proj.z + 0.00010;

    vec2 off = vec2(shadowTexelSize * 0.55);
    float lit = 0.0;
    lit += shadowTapBilinear(proj.xy + vec2(-off.x, -off.y), cmpZ);
    lit += shadowTapBilinear(proj.xy + vec2(+off.x, -off.y), cmpZ);
    lit += shadowTapBilinear(proj.xy + vec2(-off.x, +off.y), cmpZ);
    lit += shadowTapBilinear(proj.xy + vec2(+off.x, +off.y), cmpZ);
    return mix(1.0, lit * 0.25, borderFade);
}

void main() {
    vec4 cue = texture(texture1, fragTexCoord);
    float depth = cue.b * 5.8;
    if (depth <= 0.008) {
        discard;
    }

    // Smooth shoreline feathering eliminates jagged edge staircasing against sloped banks
    float edgeAlpha = smoothstep(0.008, 0.11, depth);

    // Domain-warped multi-angle ripples avoid repeating grid dots while reading clearly from overhead
    vec2 p = fragWorldPos.xz;
    vec2 warp = vec2(
        sin(p.y * 0.21 + uTime * 0.55) * 1.4 + cos(p.x * 0.17 - uTime * 0.42) * 0.9,
        cos(p.x * 0.23 - uTime * 0.48) * 1.4 + sin(p.y * 0.19 + uTime * 0.37) * 0.9
    );
    vec2 wp = p + warp;
    float w1 = sin(wp.x * 0.52 + wp.y * 0.31 + uTime * 1.25);
    float w2 = sin(wp.x * -0.37 + wp.y * 0.61 - uTime * 0.95);
    float w3 = sin(wp.x * 0.88 - wp.y * 0.74 + uTime * 1.65);
    float w4 = cos(wp.x * 0.64 + wp.y * 1.07 - uTime * 1.35);

    float dx = (w1 * 0.42 + w2 * -0.34 + w3 * 0.24) * 0.08;
    float dz = (w1 * 0.28 + w2 * 0.46 + w4 * 0.26) * 0.08;
    vec3 N = normalize(vec3(dx, 1.0, dz));
    vec3 L = normalize(sunDir);
    vec3 V = normalize(camPos - fragWorldPos);
    vec3 H = normalize(L + V);

    // Shadows from nearby cliffs (cue.r) and 3D objects/wading tanks (texture2)
    float dynShadow = sampleWaterShadow(fragLightSpace);
    float shadow = min(dynShadow, cue.r);

    // Depth-based water absorption: clear shallow teal-blue -> deep navy channel (0..4.2m)
    float dT = clamp(depth / 4.2, 0.0, 1.0);
    vec3 clearTint = mix(waterShallow * 1.24, vec3(0.32, 0.66, 0.76), 0.28);
    vec3 waterCol = mix(clearTint, waterDeep, smoothstep(0.0, 1.0, pow(dT, 0.85)));

    // Organic gentle water-surface wave variation + directional lighting
    float waveBand = (w1 * 0.45 + w2 * 0.35 + w3 * 0.20);
    float rippleTint = 0.94 + 0.06 * waveBand;
    float ndotl = clamp(dot(N, L), 0.0, 1.0);
    vec3 light = vec3(0.46, 0.52, 0.58) + vec3(0.74, 0.72, 0.68) * (0.25 + 0.75 * ndotl) * mix(0.40, 1.0, shadow);
    waterCol *= light * rippleTint;

    // Soft sun specular glints across wave facets (muted in shadows)
    float spec = pow(max(dot(N, H), 0.0), 42.0) * shadow;
    waterCol += vec3(0.94, 0.98, 1.0) * spec * 0.46;

    // Soft animated shoreline foam where shallow water laps onto the bank
    float shoreZone = 1.0 - smoothstep(0.02, 0.34, depth);
    float lapWave = 0.5 + 0.5 * sin(depth * 24.0 - uTime * 2.4 + (w1 + w2) * 1.2);
    float foam = shoreZone * (0.35 + 0.65 * lapWave) * smoothstep(0.008, 0.05, depth);
    vec3 foamCol = vec3(0.86, 0.93, 0.95) * mix(0.58, 1.0, shadow);
    waterCol = mix(waterCol, foamCol, foam * 0.52);

    // Subtle animated domain-warped riffle shimmer in fordable wading shallows (0.12..0.55u)
    // using the warped organic waves (no polka-dot grid) so passable creeks & fords read clearly.
    float fordBand = smoothstep(0.09, 0.22, depth) * (1.0 - smoothstep(0.46, 0.74, depth));
    float riffleWave = 0.5 + 0.5 * sin(wp.x * 0.95 + wp.y * 0.55 + uTime * 2.2 + w1 * 1.6 - w2 * 1.1);
    float riffleWave2 = 0.5 + 0.5 * cos(wp.x * -0.62 + wp.y * 1.08 - uTime * 1.7 + w3 * 1.2);
    float rifflePat = smoothstep(0.58, 0.92, riffleWave * 0.62 + riffleWave2 * 0.38);
    float riffle = fordBand * rifflePat * 0.32;
    waterCol = mix(waterCol, foamCol, riffle);

    // Depth-based translucency: clearer in fordable shallows (see riverbed/fords), opaque-ish in deep channels
    float bodyAlpha = mix(0.25, 0.90, smoothstep(0.0, 1.0, pow(dT, 0.76)));
    float alpha = clamp(edgeAlpha * (bodyAlpha + foam * 0.24 + riffle * 0.16 + spec * 0.20), 0.0, 0.94);

    finalColor = vec4(clamp(waterCol, 0.0, 1.0), alpha);
}
`

type waterChunk struct {
	minX, minY float64
	maxX, maxY float64
	mesh       rl.Mesh
}

type waterRenderer struct {
	chunks          []waterChunk
	shader          rl.Shader
	material        rl.Material
	locLightVP      int32
	locSunDir       int32
	locCamPos       int32
	locWaterShallow int32
	locWaterDeep    int32
	locTime         int32
	locShadowOn     int32
	locShadowTexel  int32
}

func newWaterRenderer(ter *terrain.Terrain, gd *data.GameData, sunDir vec.Vec3, albedoTex, cueTex rl.Texture2D) *waterRenderer {
	wr := &waterRenderer{}
	wr.shader = rl.LoadShaderFromMemory(waterVS, waterFS)
	wr.locLightVP = rl.GetShaderLocation(wr.shader, "lightVP")
	wr.locSunDir = rl.GetShaderLocation(wr.shader, "sunDir")
	wr.locCamPos = rl.GetShaderLocation(wr.shader, "camPos")
	wr.locWaterShallow = rl.GetShaderLocation(wr.shader, "waterShallow")
	wr.locWaterDeep = rl.GetShaderLocation(wr.shader, "waterDeep")
	wr.locTime = rl.GetShaderLocation(wr.shader, "uTime")
	wr.locShadowOn = rl.GetShaderLocation(wr.shader, "shadowEnabled")
	wr.locShadowTexel = rl.GetShaderLocation(wr.shader, "shadowTexelSize")

	rl.SetShaderValue(wr.shader, wr.locSunDir, []float32{float32(sunDir.X), float32(sunDir.Y), float32(sunDir.Z)}, rl.ShaderUniformVec3)

	biome := gd.Surfaces.Biome(ter.Biome)
	shallowRGB, ok := biome.Colors["water"]
	if !ok {
		shallowRGB = data.RGB{42, 98, 146}
	}
	deepRGB := biome.WaterDeep
	if deepRGB == (data.RGB{}) {
		deepRGB = data.RGB{22, 60, 102}
	}
	rl.SetShaderValue(wr.shader, wr.locWaterShallow, rgbToFloat3(shallowRGB), rl.ShaderUniformVec3)
	rl.SetShaderValue(wr.shader, wr.locWaterDeep, rgbToFloat3(deepRGB), rl.ShaderUniformVec3)
	rl.SetShaderValue(wr.shader, wr.locShadowOn, []float32{0.0}, rl.ShaderUniformFloat)

	wr.material = rl.LoadMaterialDefault()
	wr.material.Shader = wr.shader
	wr.material.GetMap(rl.MapDiffuse).Texture = albedoTex
	wr.material.GetMap(rl.MapSpecular).Texture = cueTex

	// Only allocate flat water quads on chunks that actually dip below WaterLevel
	invW := 1.0 / float64(ter.Width-1)
	invH := 1.0 / float64(ter.Height-1)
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
			if !chunkHasWater(ter, cx, cy, x1, y1) {
				continue
			}
			wr.chunks = append(wr.chunks, waterChunk{
				minX: float64(cx),
				minY: float64(cy),
				maxX: float64(x1),
				maxY: float64(y1),
				mesh: buildWaterQuadMesh(cx, cy, x1, y1, ter.WaterLevel, invW, invH),
			})
		}
	}
	return wr
}

func (wr *waterRenderer) unload() {
	if wr == nil {
		return
	}
	for i := range wr.chunks {
		if wr.chunks[i].mesh.VertexCount > 0 {
			rl.UnloadMesh(&wr.chunks[i].mesh)
		}
	}
	wr.chunks = nil
	if wr.shader.ID > 0 {
		rl.UnloadShader(wr.shader)
		wr.shader = rl.Shader{}
	}
}

func (wr *waterRenderer) draw(sm *ShadowMap, camPos rl.Vector3, minX, minY, maxX, maxY, timeSec float64) {
	if wr == nil || len(wr.chunks) == 0 {
		return
	}
	rl.SetShaderValue(wr.shader, wr.locTime, []float32{float32(timeSec)}, rl.ShaderUniformFloat)
	rl.SetShaderValue(wr.shader, wr.locCamPos, []float32{camPos.X, camPos.Y, camPos.Z}, rl.ShaderUniformVec3)

	if sm != nil && sm.Valid() {
		texel := float32(1.0 / float64(sm.Size()))
		wr.material.GetMap(rl.MapNormal).Texture = sm.DepthTexture()
		rl.SetShaderValueMatrix(wr.shader, wr.locLightVP, sm.LightVP())
		rl.SetShaderValue(wr.shader, wr.locShadowOn, []float32{1.0}, rl.ShaderUniformFloat)
		rl.SetShaderValue(wr.shader, wr.locShadowTexel, []float32{texel}, rl.ShaderUniformFloat)
	} else {
		wr.material.GetMap(rl.MapNormal).Texture = rl.Texture2D{}
		rl.SetShaderValue(wr.shader, wr.locShadowOn, []float32{0.0}, rl.ShaderUniformFloat)
	}

	ident := rl.MatrixIdentity()
	rl.DrawRenderBatchActive()
	rl.BeginBlendMode(rl.BlendAlpha)
	rl.DisableDepthMask()
	for i := range wr.chunks {
		ch := &wr.chunks[i]
		if ch.maxX < minX || ch.minX > maxX || ch.maxY < minY || ch.minY > maxY {
			continue
		}
		rl.DrawMesh(ch.mesh, wr.material, ident)
	}
	rl.DrawRenderBatchActive()
	rl.EnableDepthMask()
	rl.EndBlendMode()
}

func chunkHasWater(ter *terrain.Terrain, x0, y0, x1, y1 int) bool {
	thresh := float32(ter.WaterLevel + 0.15)
	for y := y0; y <= y1; y++ {
		row := y * ter.Width
		for x := x0; x <= x1; x++ {
			if ter.Heights[row+x] < thresh {
				return true
			}
		}
	}
	return false
}

func buildWaterQuadMesh(x0, y0, x1, y1 int, waterLevel, invW, invH float64) rl.Mesh {
	fx0, fy0 := float32(x0), float32(y0)
	fx1, fy1 := float32(x1), float32(y1)
	wy := float32(waterLevel)

	u0, v0 := float32(float64(x0)*invW), float32(float64(y0)*invH)
	u1, v1 := float32(float64(x1)*invW), float32(float64(y1)*invH)

	// Two CCW triangles facing +Y up (+X east, +Z south)
	verts := []float32{
		fx0, wy, fy0,
		fx0, wy, fy1,
		fx1, wy, fy0,

		fx1, wy, fy0,
		fx0, wy, fy1,
		fx1, wy, fy1,
	}
	uvs := []float32{
		u0, v0,
		u0, v1,
		u1, v0,

		u1, v0,
		u0, v1,
		u1, v1,
	}

	m := rl.Mesh{
		VertexCount:   6,
		TriangleCount: 2,
		Vertices:      &verts[0],
		Texcoords:     &uvs[0],
	}
	var pinner runtime.Pinner
	pinner.Pin(&verts[0])
	pinner.Pin(&uvs[0])
	rl.UploadMesh(&m, false)
	pinner.Unpin()

	m.Vertices = nil
	m.Texcoords = nil
	return m
}
