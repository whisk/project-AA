package render

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// UnitKind identifies the visual archetype for GPU-meshed low-poly tank/wreck rendering.
type UnitKind uint8

const (
	UnitLightTank UnitKind = iota
	UnitMediumTank
	UnitHeavyTank
	UnitWreckLight
	UnitWreckMedium
	UnitWreckHeavy
	unitKindCount
)

// UnitRenderItem holds the interpolated 3D state needed to render one tank or wreck.
type UnitRenderItem struct {
	Kind        UnitKind
	Team        int     // 0 = blue, 1 = red, -1 = neutral/wreck
	Pos         vec.Vec2
	Z           float64 // world elevation of hull bottom
	Angle       float64 // hull heading in radians (0 = +X east, pi/2 = +Y south)
	TurretAngle float64 // world turret heading in radians
	Radius      float64
	VZ          float64 // vertical velocity (used for smooth airborne pitch tilt)
	Airborne    bool
}

// UnitRenderer caches GPU-resident low-poly meshes for all unit archetypes and renders them
// with unified directional lighting and real-time PCF shadows.
type UnitRenderer struct {
	hullMeshes   [unitKindCount]rl.Mesh
	turretMeshes [unitKindCount]rl.Mesh
	turretOffY   [unitKindCount]float64

	shader              rl.Shader
	material            rl.Material
	locLightVP          int32
	locSunDir           int32
	locTeamColor        int32
	locTeamAccent       int32
	locShadowEnabled    int32
	locShadowTexelSize  int32
	locTerrainSize      int32
	locHasTerrainCue    int32
}

// NewUnitRenderer compiles the unified unit/prop lit+shadowed shader and uploads cached GPU meshes.
// sunDir points TOWARD the sun in raylib Y-up coordinates (e.g. (-0.65, 0.52, -0.55)).
func NewUnitRenderer(sunDir vec.Vec3) *UnitRenderer {
	ur := &UnitRenderer{}
	ur.shader = rl.LoadShaderFromMemory(unitLitVS, unitLitFS)
	ur.locLightVP = rl.GetShaderLocation(ur.shader, "lightVP")
	ur.locSunDir = rl.GetShaderLocation(ur.shader, "sunDir")
	ur.locTeamColor = rl.GetShaderLocation(ur.shader, "teamColor")
	ur.locTeamAccent = rl.GetShaderLocation(ur.shader, "teamAccent")
	ur.locShadowEnabled = rl.GetShaderLocation(ur.shader, "shadowEnabled")
	ur.locShadowTexelSize = rl.GetShaderLocation(ur.shader, "shadowTexelSize")
	ur.locTerrainSize = rl.GetShaderLocation(ur.shader, "terrainSize")
	ur.locHasTerrainCue = rl.GetShaderLocation(ur.shader, "hasTerrainCue")

	s := sunDir.Norm()
	rl.SetShaderValue(ur.shader, ur.locSunDir, []float32{float32(s.X), float32(s.Y), float32(s.Z)}, rl.ShaderUniformVec3)
	rl.SetShaderValue(ur.shader, ur.locHasTerrainCue, []float32{0.0}, rl.ShaderUniformFloat)

	ur.material = rl.LoadMaterialDefault()
	ur.material.Shader = ur.shader

	for k := UnitKind(0); k < unitKindCount; k++ {
		ur.hullMeshes[k], ur.turretMeshes[k], ur.turretOffY[k] = buildTankArchetype(k)
	}
	return ur
}

// BindTerrainCue binds the terrain's prebaked cliff-shadow volume texture so units darken
// naturally when entering cliff shadows and brighten when rising above them.
func (ur *UnitRenderer) BindTerrainCue(tr *TerrainRenderer) {
	if ur == nil || tr == nil {
		return
	}
	w, h := tr.WorldSize()
	ur.material.GetMap(rl.MapSpecular).Texture = tr.CueTexture()
	rl.SetShaderValue(ur.shader, ur.locTerrainSize, []float32{w, h}, rl.ShaderUniformVec2)
	rl.SetShaderValue(ur.shader, ur.locHasTerrainCue, []float32{1.0}, rl.ShaderUniformFloat)
}

// Unload frees all cached GPU meshes and the unit shader.
func (ur *UnitRenderer) Unload() {
	if ur == nil {
		return
	}
	for k := UnitKind(0); k < unitKindCount; k++ {
		if ur.hullMeshes[k].VertexCount > 0 {
			rl.UnloadMesh(&ur.hullMeshes[k])
		}
		if ur.turretMeshes[k].VertexCount > 0 {
			rl.UnloadMesh(&ur.turretMeshes[k])
		}
	}
	if ur.shader.ID > 0 {
		rl.UnloadShader(ur.shader)
		ur.shader = rl.Shader{}
	}
}

// DrawShadowPass renders all visible unit hulls and turrets into the active shadow depth FBO.
func (ur *UnitRenderer) DrawShadowPass(sm *ShadowMap, ter *terrain.Terrain, items []UnitRenderItem, minX, minY, maxX, maxY float64) {
	if ur == nil || sm == nil || !sm.Valid() {
		return
	}
	sm.SetSolidCasterCulling(true)
	mat := sm.DepthMaterial()
	for i := range items {
		it := &items[i]
		if it.Pos.X+it.Radius*2.5 < minX || it.Pos.X-it.Radius*2.5 > maxX ||
			it.Pos.Y+it.Radius*2.5 < minY || it.Pos.Y-it.Radius*2.5 > maxY {
			continue
		}
		if it.Kind >= unitKindCount {
			continue
		}
		hullMat, turMat, hasTur := computeUnitMatrices(ter, it, ur.turretOffY[it.Kind])
		if ur.hullMeshes[it.Kind].VertexCount > 0 {
			rl.DrawMesh(ur.hullMeshes[it.Kind], mat, hullMat)
		}
		if hasTur && ur.turretMeshes[it.Kind].VertexCount > 0 {
			rl.DrawMesh(ur.turretMeshes[it.Kind], mat, turMat)
		}
	}
	sm.SetSolidCasterCulling(false)
}

// Draw renders all visible 3D tanks and wrecks with directional lighting and PCF shadow receiving.
func (ur *UnitRenderer) Draw(sm *ShadowMap, ter *terrain.Terrain, items []UnitRenderItem, minX, minY, maxX, maxY float64) {
	if ur == nil {
		return
	}
	ur.bindShadowUniforms(sm)

	lastTeam := -999
	lastWreck := false
	for i := range items {
		it := &items[i]
		if it.Pos.X+it.Radius*2.5 < minX || it.Pos.X-it.Radius*2.5 > maxX ||
			it.Pos.Y+it.Radius*2.5 < minY || it.Pos.Y-it.Radius*2.5 > maxY {
			continue
		}
		if it.Kind >= unitKindCount {
			continue
		}
		isWreck := it.Kind == UnitWreckLight || it.Kind == UnitWreckMedium || it.Kind == UnitWreckHeavy
		if it.Team != lastTeam || isWreck != lastWreck {
			hullRGB, accentRGB := unitPalette(it.Team, isWreck)
			rl.SetShaderValue(ur.shader, ur.locTeamColor, hullRGB[:], rl.ShaderUniformVec3)
			rl.SetShaderValue(ur.shader, ur.locTeamAccent, accentRGB[:], rl.ShaderUniformVec3)
			lastTeam = it.Team
			lastWreck = isWreck
		}

		hullMat, turMat, hasTur := computeUnitMatrices(ter, it, ur.turretOffY[it.Kind])
		if ur.hullMeshes[it.Kind].VertexCount > 0 {
			rl.DrawMesh(ur.hullMeshes[it.Kind], ur.material, hullMat)
		}
		if hasTur && ur.turretMeshes[it.Kind].VertexCount > 0 {
			rl.DrawMesh(ur.turretMeshes[it.Kind], ur.material, turMat)
		}
	}
}

func (ur *UnitRenderer) bindShadowUniforms(sm *ShadowMap) {
	if sm != nil && sm.Valid() {
		ur.material.GetMap(rl.MapNormal).Texture = sm.DepthTexture()
		rl.SetShaderValueMatrix(ur.shader, ur.locLightVP, sm.LightVP())
		rl.SetShaderValue(ur.shader, ur.locShadowEnabled, []float32{1.0}, rl.ShaderUniformFloat)
		rl.SetShaderValue(ur.shader, ur.locShadowTexelSize, []float32{1.0 / float32(sm.Size())}, rl.ShaderUniformFloat)
	} else {
		ur.material.GetMap(rl.MapNormal).Texture = rl.Texture2D{}
		rl.SetShaderValue(ur.shader, ur.locShadowEnabled, []float32{0.0}, rl.ShaderUniformFloat)
	}
}

func unitPalette(team int, isWreck bool) (hull [3]float32, accent [3]float32) {
	if isWreck {
		return [3]float32{64.0 / 255.0, 60.0 / 255.0, 56.0 / 255.0},
			[3]float32{88.0 / 255.0, 68.0 / 255.0, 54.0 / 255.0}
	}
	switch team {
	case 0: // Blue
		return [3]float32{68.0 / 255.0, 134.0 / 255.0, 216.0 / 255.0},
			[3]float32{108.0 / 255.0, 184.0 / 255.0, 255.0 / 255.0}
	case 1: // Red
		return [3]float32{214.0 / 255.0, 72.0 / 255.0, 66.0 / 255.0},
			[3]float32{252.0 / 255.0, 118.0 / 255.0, 104.0 / 255.0}
	default: // Neutral
		return [3]float32{172.0 / 255.0, 166.0 / 255.0, 132.0 / 255.0},
			[3]float32{216.0 / 255.0, 206.0 / 255.0, 152.0 / 255.0}
	}
}

// buildTankArchetype constructs watertight, non-overlapping GPU meshes for a tank hull and turret.
func buildTankArchetype(kind UnitKind) (hullMesh, turretMesh rl.Mesh, turretOffY float64) {
	isWreck := kind == UnitWreckLight || kind == UnitWreckMedium || kind == UnitWreckHeavy

	var hullLen, hullW, hullH, trackW, turR, barrelLen, barrelW float64
	switch kind {
	case UnitLightTank, UnitWreckLight:
		hullLen, hullW, hullH = 2.7, 1.9, 0.88
		trackW = 0.42
		turR, barrelLen, barrelW = 0.68, 1.85, 0.19
	case UnitMediumTank, UnitWreckMedium:
		hullLen, hullW, hullH = 3.7, 2.6, 1.12
		trackW = 0.56
		turR, barrelLen, barrelW = 0.96, 2.65, 0.25
	default: // Heavy
		hullLen, hullW, hullH = 5.5, 4.1, 1.48
		trackW = 0.85
		turR, barrelLen, barrelW = 1.46, 3.85, 0.35
	}

	// Color convention for unitLitFS:
	//   A=0   -> literal RGB (tracks, gun barrels, dark trim)
	//   A=160 -> primary teamColor * (R/255)
	//   A=240 -> bright teamAccent * (R/255)
	trackCol := rl.NewColor(44, 47, 52, 0)
	barrelCol := rl.NewColor(48, 52, 58, 0)
	hullCol := rl.NewColor(255, 255, 255, 160)
	deckCol := rl.NewColor(232, 232, 232, 240)
	turretCol := rl.NewColor(255, 255, 255, 240)
	mantletCol := rl.NewColor(215, 215, 215, 160)
	if isWreck {
		trackCol = rl.NewColor(34, 32, 30, 0)
		deckCol = rl.NewColor(190, 190, 190, 240)
	}

	var hb MeshBuilder
	// 1. Left (-Z) and right (+Z) tracks resting on Y=0, flush outside the armored hull
	trackOff := hullW*0.5 + trackW*0.50
	trackH := hullH * 0.72
	hb.AddBox(0, trackH*0.5, -trackOff, hullLen*1.04, trackH, trackW, trackCol)
	hb.AddBox(0, trackH*0.5, +trackOff, hullLen*1.04, trackH, trackW, trackCol)

	// 2. Main armored hull body spanning Y = [0.16*hullH .. 0.96*hullH]
	hullBot := hullH * 0.16
	hullTop := hullH * 0.96
	hb.AddBox(0, (hullBot+hullTop)*0.5, 0, hullLen, hullTop-hullBot, hullW, hullCol)

	// 3. Raised rear engine deck sitting cleanly on top of hullTop (distinct non-coplanar step)
	deckH := hullH * 0.18
	deckTop := hullTop + deckH
	hb.AddBox(-hullLen*0.10, hullTop+deckH*0.5, 0, hullLen*0.64, deckH, hullW*0.74, deckCol)

	if isWreck {
		// Scorched turret-ring crater sitting cleanly atop deckTop
		capH := 0.16
		hb.AddBox(0, deckTop+capH*0.5, 0, turR*1.15, capH, turR*1.15, trackCol)
		return hb.Upload(), rl.Mesh{}, deckTop
	}

	// 4. Separate Turret + Gun Barrel mesh anchored at local Y=0 (= world deckTop)
	var tb MeshBuilder
	turH := hullH * 0.56
	turLen := turR * 1.72
	turW := turR * 1.54
	tb.AddBox(0, turH*0.5, 0, turLen, turH, turW, turretCol)

	// Front armored gun mantlet flush against turret front (+X)
	mantLen := turR * 0.24
	tb.AddBox(turLen*0.5+mantLen*0.5, turH*0.50, 0, mantLen, turH*0.64, turW*0.62, mantletCol)

	barrelX := turLen*0.5 + mantLen + barrelLen*0.5
	if kind == UnitHeavyTank {
		tb.AddBox(barrelX, turH*0.52, -0.38, barrelLen, barrelW, barrelW, barrelCol)
		tb.AddBox(barrelX, turH*0.52, +0.38, barrelLen, barrelW, barrelW, barrelCol)
	} else {
		tb.AddBox(barrelX, turH*0.52, 0, barrelLen, barrelW, barrelW, barrelCol)
	}

	return hb.Upload(), tb.Upload(), deckTop
}

func hullDimensions(kind UnitKind) (hullLen, hullW, hullH, trackW float64) {
	switch kind {
	case UnitLightTank, UnitWreckLight:
		return 2.7, 1.9, 0.88, 0.42
	case UnitMediumTank, UnitWreckMedium:
		return 3.7, 2.6, 1.12, 0.56
	default:
		return 5.5, 4.1, 1.48, 0.85
	}
}

// computeUnitMatrices returns identical world transforms for both the shadow pass and lit draw pass.
func computeUnitMatrices(ter *terrain.Terrain, it *UnitRenderItem, turretOffY float64) (hullMat, turMat rl.Matrix, hasTurret bool) {
	hullLen, hullW, _, trackW := hullDimensions(it.Kind)
	halfL := hullLen * 0.52
	halfW := hullW*0.5 + trackW*0.95

	fwd2 := vec.FromAngle(it.Angle)
	right2 := fwd2.Perp() // starboard (+Z when heading +X)

	flP := it.Pos.Add(fwd2.Scale(halfL)).Sub(right2.Scale(halfW))
	frP := it.Pos.Add(fwd2.Scale(halfL)).Add(right2.Scale(halfW))
	blP := it.Pos.Sub(fwd2.Scale(halfL)).Sub(right2.Scale(halfW))
	brP := it.Pos.Sub(fwd2.Scale(halfL)).Add(right2.Scale(halfW))

	zFL := meshSurfaceHeightAt(ter, flP.X, flP.Y)
	zFR := meshSurfaceHeightAt(ter, frP.X, frP.Y)
	zBL := meshSurfaceHeightAt(ter, blP.X, blP.Y)
	zBR := meshSurfaceHeightAt(ter, brP.X, brP.Y)
	maxCornerGround := math.Max(math.Max(zFL, zFR), math.Max(zBL, zBR))

	// Moderate pitch/roll keeps 90° top-down silhouettes crisp while showing slopes and cliff tips
	cornerPitch := vec.Clamp(math.Atan2(0.5*(zFL+zFR)-0.5*(zBL+zBR), 2.0*halfL), -0.36, 0.34)
	cornerRoll := vec.Clamp(math.Atan2(0.5*(zFL+zBL)-0.5*(zFR+zBR), 2.0*halfW), -0.28, 0.28)

	var pitch, roll float64
	if it.Airborne {
		velPitch := vec.Clamp(it.VZ*0.022, -0.36, 0.30)
		clearAboveCorners := it.Z - maxCornerGround
		blend := vec.Smoothstep(0.3, 2.4, clearAboveCorners)
		pitch = vec.Lerp(cornerPitch, velPitch, blend)
		roll = vec.Lerp(cornerRoll, 0, blend)
	} else {
		pitch = cornerPitch
		roll = cornerRoll
	}

	cp, sp := math.Cos(pitch), math.Sin(pitch)
	cr, sr := math.Cos(roll), math.Sin(roll)

	fwd := vec.V3(fwd2.X*cp, sp, fwd2.Y*cp).Norm()
	flatRight := vec.V3(right2.X, 0, right2.Y)
	baseUp := flatRight.Cross(fwd).Norm() // right-handed: fwd(+X) x up(+Y) = right(+Z) => right x fwd = +up
	if baseUp.Y < 0 {
		baseUp = baseUp.Scale(-1)
	}
	right := flatRight.Scale(cr).Sub(baseUp.Scale(sr)).Norm()
	up := right.Cross(fwd).Norm()
	if up.Y < 0 {
		up = up.Scale(-1)
	}

	origin := vec.V3(it.Pos.X, it.Z, it.Pos.Y)
	// Exact rendered-triangle clearance check across 5x3 hull footprint absorbs diagonal/brink
	// differences between bilinear HeightAt and the chunk triangle mesh.
	maxLift := 0.0
	fracsL := [5]float64{-1.0, -0.5, 0.0, 0.5, 1.0}
	fracsW := [3]float64{-1.0, 0.0, 1.0}
	for _, fl := range fracsL {
		for _, fw := range fracsW {
			wp := origin.Add(fwd.Scale(fl * halfL)).Add(right.Scale(fw * halfW))
			th := meshSurfaceHeightAt(ter, wp.X, wp.Z)
			if !it.Airborne && th < ter.WaterLevel && it.Z >= ter.WaterLevel-0.2 {
				th = ter.WaterLevel
			}
			if diff := (th + 0.08) - wp.Y; diff > maxLift {
				maxLift = diff
			}
		}
	}
	origin.Y += maxLift

	hullMat = BasisMatrix(origin, fwd, up, right)

	isWreck := it.Kind == UnitWreckLight || it.Kind == UnitWreckMedium || it.Kind == UnitWreckHeavy
	if isWreck {
		return hullMat, rl.MatrixIdentity(), false
	}

	relTur := it.TurretAngle - it.Angle
	cosT, sinT := math.Cos(relTur), math.Sin(relTur)
	tFwd := fwd.Scale(cosT).Add(right.Scale(sinT)).Norm()
	tRight := right.Scale(cosT).Sub(fwd.Scale(sinT)).Norm()
	turOrigin := origin.Add(up.Scale(turretOffY))
	turMat = BasisMatrix(turOrigin, tFwd, up, tRight)
	return hullMat, turMat, true
}

// meshSurfaceHeightAt returns the exact Y height of the rendered terrain triangle at (wx, wz),
// matching buildChunkMesh's (i0,i2,i1) / (i1,i2,i3) diagonal split.
func meshSurfaceHeightAt(ter *terrain.Terrain, wx, wz float64) float64 {
	fx := vec.Clamp(wx, 0, float64(ter.Width-1))
	fz := vec.Clamp(wz, 0, float64(ter.Height-1))
	x0 := int(math.Floor(fx))
	z0 := int(math.Floor(fz))
	x1 := x0 + 1
	z1 := z0 + 1
	if x1 >= ter.Width {
		x1 = ter.Width - 1
	}
	if z1 >= ter.Height {
		z1 = ter.Height - 1
	}
	tx := fx - float64(x0)
	tz := fz - float64(z0)

	vSample := func(ix, iz int) float64 {
		h := float64(ter.Heights[iz*ter.Width+ix])
		if h < ter.WaterLevel {
			h = ter.WaterLevel
		}
		return h
	}
	h00 := vSample(x0, z0)
	h10 := vSample(x1, z0)
	h01 := vSample(x0, z1)
	h11 := vSample(x1, z1)

	if tx+tz <= 1.0 {
		return h00 + tx*(h10-h00) + tz*(h01-h00)
	}
	return h11 + (1.0-tx)*(h01-h11) + (1.0-tz)*(h10-h11)
}
