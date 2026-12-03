package render

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/vec"
)

const (
	// ShadowMapResolution is the width/height of the directional shadow depth texture.
	ShadowMapResolution = 2048
)

// ShadowMap manages an offscreen orthographic depth-texture framebuffer rendered from the
// directional sun's point of view, tightly fitted and texel-snapped to the active camera view.
type ShadowMap struct {
	fboID       uint32
	depthTex    rl.Texture2D
	colorTexID  uint32 // optional fallback color attachment if a GL driver rejects depth-only FBOs
	size        int32
	depthShader rl.Shader
	depthMat    rl.Material
	lightVP     rl.Matrix
	texelWorld  float32
	valid       bool
}

// NewShadowMap allocates the depth-texture framebuffer and compiles the depth-only shadow shader.
func NewShadowMap(size int32) *ShadowMap {
	if size <= 0 {
		size = ShadowMapResolution
	}
	sm := &ShadowMap{size: size}

	sm.depthShader = rl.LoadShaderFromMemory(shadowDepthVS, shadowDepthFS)
	sm.depthMat = rl.LoadMaterialDefault()
	sm.depthMat.Shader = sm.depthShader

	fbo := rl.LoadFramebuffer()
	if fbo == 0 {
		return sm
	}
	rl.EnableFramebuffer(fbo)

	depthID := rl.LoadTextureDepth(size, size, false)
	rl.FramebufferAttach(fbo, depthID, rl.AttachmentDepth, rl.AttachmentTexture2d, 0)

	complete := rl.FramebufferComplete(fbo)
	if !complete {
		// Some OpenGL software/compatibility profiles require a color attachment for FBO completeness.
		rl.EnableFramebuffer(fbo)
		blank := rl.GenImageColor(int(size), int(size), rl.Black)
		colTex := rl.LoadTextureFromImage(blank)
		rl.UnloadImage(blank)
		sm.colorTexID = colTex.ID
		rl.FramebufferAttach(fbo, sm.colorTexID, rl.AttachmentColorChannel0, rl.AttachmentTexture2d, 0)
		complete = rl.FramebufferComplete(fbo)
	}
	rl.DisableFramebuffer()

	if !complete {
		rl.UnloadFramebuffer(fbo)
		return sm
	}

	sm.fboID = fbo
	sm.depthTex = rl.Texture2D{
		ID:      depthID,
		Width:   size,
		Height:  size,
		Mipmaps: 1,
		Format:  19, // depth component
	}
	rl.SetTextureFilter(sm.depthTex, rl.FilterPoint)
	rl.SetTextureWrap(sm.depthTex, rl.WrapClamp)
	sm.valid = true
	return sm
}

// Valid reports whether the GPU shadow map FBO initialized cleanly.
func (sm *ShadowMap) Valid() bool {
	return sm != nil && sm.valid && sm.depthTex.ID > 0
}

// DepthTexture returns the GPU depth texture to bind to MapNormal (texture2) in receiving shaders.
func (sm *ShadowMap) DepthTexture() rl.Texture2D {
	if !sm.Valid() {
		return rl.Texture2D{}
	}
	return sm.depthTex
}

// DepthMaterial returns the minimal depth-only material used to draw shadow casters.
func (sm *ShadowMap) DepthMaterial() rl.Material {
	return sm.depthMat
}

// LightVP returns the latest light-space view-projection matrix computed by BeginPass.
func (sm *ShadowMap) LightVP() rl.Matrix {
	return sm.lightVP
}

// Size returns the shadow map resolution in pixels.
func (sm *ShadowMap) Size() int32 {
	return sm.size
}

// TexelWorld returns the world-space size of one shadow-map texel for the latest pass.
func (sm *ShadowMap) TexelWorld() float32 {
	if sm == nil || sm.texelWorld <= 0 {
		return 0.1
	}
	return sm.texelWorld
}

// SetSolidCasterCulling toggles front-face culling during the shadow pass for closed solid
// meshes (tanks, rocks, buildings), eliminating self-shadow acne without Peter Panning.
func (sm *ShadowMap) SetSolidCasterCulling(front bool) {
	rl.DrawRenderBatchActive()
	if front {
		rl.SetCullFace(0) // RL_CULL_FACE_FRONT
	} else {
		rl.SetCullFace(1) // RL_CULL_FACE_BACK
	}
}

// Unload releases GPU FBO, depth texture, and shader resources.
func (sm *ShadowMap) Unload() {
	if sm == nil {
		return
	}
	if sm.fboID > 0 {
		rl.UnloadFramebuffer(sm.fboID)
		sm.fboID = 0
	}
	sm.depthTex = rl.Texture2D{}
	sm.colorTexID = 0
	if sm.depthShader.ID > 0 {
		rl.UnloadShader(sm.depthShader)
		sm.depthShader = rl.Shader{}
	}
	sm.valid = false
}

// BeginPass activates the shadow map FBO, fits and texel-snaps the directional orthographic
// frustum around the visible world rectangle [minX..maxX] x [minY..maxY], and begins 3D rendering
// from the sun's perspective. Callers MUST invoke BeginPass BEFORE BeginTextureMode (for offscreen
// captures) and BEFORE BeginMode3D for the main camera!
//
// sunDir is a unit vector pointing TOWARD the sun in raylib Y-up coordinates (e.g. (-0.65, 0.52, -0.55)).
// Returns the expanded shadow frustum world bounds (sMinX, sMinY, sMaxX, sMaxY) for culling casters.
func (sm *ShadowMap) BeginPass(sunDir vec.Vec3, minX, minY, maxX, maxY, baseY float64) (sMinX, sMinY, sMaxX, sMaxY float64) {
	if !sm.Valid() {
		return minX, minY, maxX, maxY
	}
	sun := sunDir.Norm()

	// Fit square orthographic frustum tightly around visible bounds (with margin for tall cliffs/cast lengths)
	cx := (minX + maxX) * 0.5
	cz := (minY + maxY) * 0.5
	extentX := maxX - minX
	extentZ := maxY - minY
	// Account for diagonal projection of the viewport rectangle onto the angled light plane
	span := math.Hypot(extentX, extentZ)*0.54 + 28.0
	if span < 56.0 {
		span = 56.0
	}
	if span > 460.0 {
		span = 460.0
	}

	// Build stable light camera axes for texel snapping (prevents shadow shimmer while panning)
	worldUp := vec.V3(0, 1, 0)
	if math.Abs(sun.Dot(worldUp)) > 0.98 {
		worldUp = vec.V3(0, 0, -1)
	}
	lightRight := worldUp.Cross(sun).Norm()
	lightUp := sun.Cross(lightRight).Norm()

	texelWorld := (2.0 * span) / float64(sm.size)
	sm.texelWorld = float32(texelWorld)
	rawTarget := vec.V3(cx, baseY, cz)
	u := math.Round(rawTarget.Dot(lightRight)/texelWorld) * texelWorld
	v := math.Round(rawTarget.Dot(lightUp)/texelWorld) * texelWorld
	w := rawTarget.Dot(sun)
	snappedTarget := lightRight.Scale(u).Add(lightUp.Scale(v)).Add(sun.Scale(w))

	const lightDist = 180.0
	lightPos := snappedTarget.Add(sun.Scale(lightDist))

	lightCam := rl.Camera3D{
		Position:   rl.NewVector3(float32(lightPos.X), float32(lightPos.Y), float32(lightPos.Z)),
		Target:     rl.NewVector3(float32(snappedTarget.X), float32(snappedTarget.Y), float32(snappedTarget.Z)),
		Up:         rl.NewVector3(float32(lightUp.X), float32(lightUp.Y), float32(lightUp.Z)),
		Fovy:       float32(span * 2.0),
		Projection: rl.CameraOrthographic,
	}

	// Activate depth FBO through Raylib's RenderTexture2D wrapper so BeginMode3D reads target size properly
	rt := rl.RenderTexture2D{
		ID: sm.fboID,
		Texture: rl.Texture2D{
			ID:     sm.colorTexID,
			Width:  sm.size,
			Height: sm.size,
		},
		Depth: sm.depthTex,
	}
	rl.BeginTextureMode(rt)
	rl.ClearBackground(rl.White)
	rl.DisableColorBlend()
	rl.ColorMask(false, false, false, false)

	// Tight light clip planes cover [10 .. 380] around lightDist=180 (plenty for heightmap + airborne units)
	rl.SetClipPlanes(10.0, 380.0)
	rl.BeginMode3D(lightCam)

	// Capture exact view-projection matrix that Raylib computes for DrawMesh inside BeginMode3D
	lightView := rl.GetMatrixModelview()
	lightProj := rl.GetMatrixProjection()
	sm.lightVP = rl.MatrixMultiply(lightView, lightProj)

	// Expanded caster bounds in world XZ so off-screen cliffs/tall units casting into view aren't culled
	pad := span + 40.0
	return cx - pad, cz - pad, cx + pad, cz + pad
}

// EndPass flushes the shadow depth pass, restores color writes/blending and default clip planes,
// and unbinds the shadow FBO.
func (sm *ShadowMap) EndPass() {
	if !sm.Valid() {
		return
	}
	rl.DrawRenderBatchActive()
	rl.SetCullFace(1) // restore RL_CULL_FACE_BACK
	rl.EndMode3D()
	rl.ColorMask(true, true, true, true)
	rl.EnableColorBlend()
	rl.EndTextureMode()
	// Restore tight main-camera orthographic clip planes immediately
	rl.SetClipPlanes(5.0, 260.0)
}
