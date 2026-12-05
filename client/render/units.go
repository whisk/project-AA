package render

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// UnitKind identifies the chassis archetype for GPU-meshed low-poly tank/wreck rendering.
type UnitKind uint8

const (
	UnitLightTank UnitKind = iota
	UnitMediumTank
	UnitHeavyTank
	UnitArtillery
	UnitGunTurret
	UnitWreckLight
	UnitWreckMedium
	UnitWreckHeavy
	UnitWreckArtillery
	unitKindCount
)

type chassisClass uint8

const (
	chassisLight chassisClass = iota
	chassisMedium
	chassisHeavy
	chassisArtillery
	chassisGunTurret
	chassisCount
)

// UnitRenderItem holds the interpolated 3D state needed to render one assembled multi-part tank,
// a persistent wreck/detached part, a medium chunk, or a gradually fading small scrap shard.
type UnitRenderItem struct {
	Kind        UnitKind
	Team        int          // 0 = blue, 1 = red, -1 = neutral/wreck
	PartKind     sim.PartKind // PartAssembled for intact tanks, or specific detached part / chunk / scrap / rock
	Parts        sim.PartMask // bitmask of attached sub-parts (0 defaults based on Kind)
	ShapeVariant uint8        // visual shape/tint variant (0..2 for rocks/boulders/buildings)
	Height       float64      // explicit 3D height for rock outcrops, boulders & buildings
	HalfExtents  vec.Vec2     // half-width / half-length for rectangular PartBuilding blocks
	Pos          vec.Vec2
	Z           float64 // world elevation of bottom
	Angle       float64 // heading in radians (0 = +X east, pi/2 = +Y south)
	TurretAngle float64 // world turret heading in radians
	Pitch       float64 // extra 3D tumble pitch (radians, for flying detached parts/debris)
	Roll        float64 // extra 3D tumble roll (radians)
	SuspZ       float64 // vertical bounce of sprung hull+turret relative to grounded tracks
	SuspPitch   float64 // pitch rock of sprung hull+turret on suspension springs
	SuspRoll    float64 // roll rock of sprung hull+turret on suspension springs
	Scale       float64 // visual scale (<=0 treated as 1.0; fades 1.0 -> 0.0 for Tier-3 scrap)
	Recoil      float64 // 0..1 primary/left gun barrel recoil kickback after firing
	Recoil2     float64 // 0..1 secondary/right gun barrel recoil kickback (twin cannons)
	Radius            float64
	VZ                float64 // vertical velocity (used for smooth airborne pitch tilt)
	Airborne          bool
	UnderConstruction bool
	BuildProgress     float64 // 0..1 construction height progress for turrets
}

// tankPartMeshes holds modular GPU meshes for one tank chassis class (5 core parts + breakup tiers).
type tankPartMeshes struct {
	// 5 modular core tank parts (each independently attachable & detachable!)
	hullIntact rl.Mesh
	hullWreck  rl.Mesh
	track      rl.Mesh // centered at local (0, trackH/2, 0); offset ±trackOff when attached
	turret     rl.Mesh // centered at local Y=[0..turH]
	gun        rl.Mesh // primary (or left twin) gun barrel centered at local (0, 0, 0) along X
	gunRight   rl.Mesh // optional right twin gun barrel (for chassisHeavy independent per-barrel recoil)

	// Tier-2 shattered medium wreckage chunks
	hullFront    rl.Mesh
	hullRear     rl.Mesh
	turretChunk  rl.Mesh
	trackSegment rl.Mesh

	// Mounting offsets for assembled vehicles
	trackOffZ  float64
	turretOffX float64
	turretOffY float64
	gunOffX    float64
	gunOffY    float64
	gunPitch   float64 // upward barrel elevation angle (radians; 0 for flat tank guns, ~0.63 rad for artillery)
}

// UnitRenderer caches modular GPU-resident low-poly meshes for all tank parts and breakup debris
// and renders them with unified directional lighting and real-time PCF shadows.
type UnitRenderer struct {
	classes    [chassisCount]tankPartMeshes
	scrapShard [3]rl.Mesh // Tier-3 small jagged scrap shards
	rockShapes  [3]rl.Mesh // 3 irregular fractured stone shapes (crag, slab, weathered boulder)
	rockShard   rl.Mesh    // Tier-3 small angular stone/gravel shard
	buildingBox    rl.Mesh // Rectangular architectural building block with rooftop parapet & HVAC unit
	cameraPitchDeg float64

	lit litShader
}

// SetCameraPitch updates the camera pitch (degrees) used for building/turret tilt compensation.
func (ur *UnitRenderer) SetCameraPitch(pitchDeg float64) {
	if ur != nil {
		ur.cameraPitchDeg = pitchDeg
	}
}

// NewUnitRenderer compiles the unified unit/prop lit+shadowed shader and uploads all modular GPU meshes.
// sunDir points TOWARD the sun in raylib Y-up coordinates (e.g. (-0.65, 0.52, -0.55)).
func NewUnitRenderer(sunDir vec.Vec3) *UnitRenderer {
	ur := &UnitRenderer{
		lit: newLitShader(sunDir),
	}

	for c := chassisClass(0); c < chassisCount; c++ {
		ur.classes[c] = buildChassisPartMeshes(c)
	}
	ur.scrapShard[0] = buildScrapShardMesh(0)
	ur.scrapShard[1] = buildScrapShardMesh(1)
	ur.scrapShard[2] = buildScrapShardMesh(2)
	ur.rockShapes[0] = buildFracturedRockMesh(0)
	ur.rockShapes[1] = buildFracturedRockMesh(1)
	ur.rockShapes[2] = buildFracturedRockMesh(2)
	ur.rockShard = buildRockShardMesh()
	ur.buildingBox = buildBuildingBoxMesh()
	return ur
}

// BindTerrainCue binds the terrain's prebaked cliff-shadow volume texture so units darken
// naturally when entering cliff shadows and brighten when rising above them.
func (ur *UnitRenderer) BindTerrainCue(tr *TerrainRenderer) {
	if ur == nil || tr == nil {
		return
	}
	w, h := tr.WorldSize()
	ur.lit.bindTerrainCue(tr.CueTexture(), w, h)
}

// Unload frees all cached GPU meshes and the unit shader.
func (ur *UnitRenderer) Unload() {
	if ur == nil {
		return
	}
	unloadIfValid := func(m *rl.Mesh) {
		if m.VertexCount > 0 {
			rl.UnloadMesh(m)
		}
	}
	for c := chassisClass(0); c < chassisCount; c++ {
		pm := &ur.classes[c]
		unloadIfValid(&pm.hullIntact)
		unloadIfValid(&pm.hullWreck)
		unloadIfValid(&pm.track)
		unloadIfValid(&pm.turret)
		unloadIfValid(&pm.gun)
		unloadIfValid(&pm.gunRight)
		unloadIfValid(&pm.hullFront)
		unloadIfValid(&pm.hullRear)
		unloadIfValid(&pm.turretChunk)
		unloadIfValid(&pm.trackSegment)
	}
	for i := range ur.scrapShard {
		unloadIfValid(&ur.scrapShard[i])
	}
	for i := range ur.rockShapes {
		unloadIfValid(&ur.rockShapes[i])
	}
	unloadIfValid(&ur.rockShard)
	unloadIfValid(&ur.buildingBox)
	ur.lit.unload()
}

// DrawShadowPass renders all visible vehicles, detached parts, chunks, and scrap into the shadow depth FBO.
func (ur *UnitRenderer) DrawShadowPass(sm *ShadowMap, ter *terrain.Terrain, items []UnitRenderItem, minX, minY, maxX, maxY float64) {
	if ur == nil || sm == nil || !sm.Valid() {
		return
	}
	sm.SetSolidCasterCulling(true)
	mat := sm.DepthMaterial()
	for i := range items {
		it := &items[i]
		if it.PartKind == sim.PartScrapA || it.PartKind == sim.PartScrapB || it.PartKind == sim.PartScrapC || it.PartKind == sim.PartRockShard {
			continue // tiny fading Tier-3 fragments don't need depth-map shadow draws
		}
		if !itemVisible(it, minX, minY, maxX, maxY) {
			continue
		}
		ur.drawItemMeshes(ter, it, mat)
	}
	sm.SetSolidCasterCulling(false)
}

// Draw renders all visible vehicles, detached parts, chunks, and scrap with lighting and shadows.
func (ur *UnitRenderer) Draw(sm *ShadowMap, ter *terrain.Terrain, items []UnitRenderItem, minX, minY, maxX, maxY float64) {
	if ur == nil {
		return
	}
	ur.lit.bindShadow(sm)

	lastMode := -1 // 0 = vehicle/wreck, 1 = stone/rock
	lastTeam := -999
	lastScorched := false
	lastRockVariant := uint8(255)
	for i := range items {
		it := &items[i]
		if !itemVisible(it, minX, minY, maxX, maxY) {
			continue
		}
		if it.PartKind == sim.PartBuilding {
			variant := it.ShapeVariant % 3
			if lastMode != 2 || variant != lastRockVariant {
				baseRGB, accentRGB := buildingPalette(variant)
				ur.lit.setPalette(baseRGB, accentRGB)
				lastMode = 2
				lastRockVariant = variant
			}
		} else if it.PartKind.IsRockPart() {
			variant := it.ShapeVariant % 3
			if lastMode != 1 || variant != lastRockVariant {
				baseRGB, accentRGB := rockPalette(variant)
				ur.lit.setPalette(baseRGB, accentRGB)
				lastMode = 1
				lastRockVariant = variant
			}
		} else {
			scorched := isItemScorched(it)
			mode := 0
			if it.UnderConstruction {
				mode = 4
			}
			if lastMode != mode || it.Team != lastTeam || scorched != lastScorched {
				hullRGB, accentRGB := unitPalette(it.Team, scorched)
				if it.UnderConstruction {
					hullRGB = [3]float32{
						hullRGB[0]*0.55 + 0.25,
						hullRGB[1]*0.55 + 0.36,
						hullRGB[2]*0.55 + 0.42,
					}
					accentRGB = [3]float32{0.42, 0.88, 1.0}
				}
				ur.lit.setPalette(hullRGB, accentRGB)
				lastMode = mode
				lastTeam = it.Team
				lastScorched = scorched
			}
		}
		ur.drawItemMeshes(ter, it, ur.lit.material)
	}
}

func itemVisible(it *UnitRenderItem, minX, minY, maxX, maxY float64) bool {
	if it.Scale > 0 && it.Scale < 0.02 {
		return false
	}
	pad := math.Max(2.0, it.Radius*2.5)
	return !(it.Pos.X+pad < minX || it.Pos.X-pad > maxX || it.Pos.Y+pad < minY || it.Pos.Y-pad > maxY)
}

func isItemScorched(it *UnitRenderItem) bool {
	if it.PartKind != sim.PartAssembled {
		return true
	}
	return it.Kind == UnitWreckLight || it.Kind == UnitWreckMedium || it.Kind == UnitWreckHeavy || it.Kind == UnitWreckArtillery
}

func chassisForKind(kind UnitKind) chassisClass {
	switch kind {
	case UnitLightTank, UnitWreckLight:
		return chassisLight
	case UnitMediumTank, UnitWreckMedium:
		return chassisMedium
	case UnitArtillery, UnitWreckArtillery:
		return chassisArtillery
	case UnitGunTurret:
		return chassisGunTurret
	default:
		return chassisHeavy
	}
}

func (ur *UnitRenderer) drawItemMeshes(ter *terrain.Terrain, it *UnitRenderItem, mat rl.Material) {
	cls := chassisForKind(it.Kind)
	pm := &ur.classes[cls]

	scale := it.Scale
	if scale <= 0 {
		scale = 1.0
	}

	// Determine effective partKind and attached PartMask (preserving physbench backward compatibility)
	partKind := it.PartKind
	parts := it.Parts
	if partKind == sim.PartAssembled && parts == 0 {
		if it.Kind == UnitWreckLight || it.Kind == UnitWreckMedium || it.Kind == UnitWreckHeavy || it.Kind == UnitWreckArtillery {
			partKind = sim.PartWreckHull
			parts = sim.MaskHull | sim.MaskTrackLeft | sim.MaskTrackRight
		} else {
			parts = sim.MaskAllTankParts
		}
	}

	switch partKind {
	case sim.PartAssembled, sim.PartWreckHull:
		origin, fwd, up, right := computeChassisPose(ter, it, cls)

		// Tracks stay planted firmly on the terrain surface (unsprung running gear); static turrets have no tracks
		if cls != chassisGunTurret {
			if parts.Has(sim.MaskTrackLeft) {
				lOrig := origin.Sub(right.Scale(pm.trackOffZ))
				rl.DrawMesh(pm.track, mat, BasisMatrix(lOrig, fwd, up, right))
			}
			if parts.Has(sim.MaskTrackRight) {
				rOrig := origin.Add(right.Scale(pm.trackOffZ))
				rl.DrawMesh(pm.track, mat, BasisMatrix(rOrig, fwd, up, right))
			}
		}

		// Sprung upper body (Hull + Turret + Gun) bounces & rocks on suspension springs!
		sOrig := origin
		sFwd, sUp, sRight := fwd, up, right
		if cls == chassisGunTurret {
			k := BuildingShearFactor(ur.cameraPitchDeg)
			sUp = up.Add(vec.V3(0, 0, -k))
			if it.UnderConstruction {
				hScale := 0.24 + 0.76*vec.Clamp(it.BuildProgress, 0, 1)
				sUp = sUp.Scale(hScale)
			}
		} else if partKind == sim.PartAssembled && (it.SuspZ != 0 || it.SuspPitch != 0 || it.SuspRoll != 0) {
			sOrig = origin.Add(up.Scale(it.SuspZ))
			sFwd, sUp, sRight = tiltBasis(fwd, up, right, it.SuspPitch, it.SuspRoll)
		}
		hullMat := BasisMatrix(sOrig, sFwd, sUp, sRight)

		if parts.Has(sim.MaskHull) {
			if partKind == sim.PartWreckHull {
				rl.DrawMesh(pm.hullWreck, mat, hullMat)
			} else {
				rl.DrawMesh(pm.hullIntact, mat, hullMat)
			}
		}
		if parts.Has(sim.MaskTurret) {
			relTur := it.TurretAngle - it.Angle
			cosT, sinT := math.Cos(relTur), math.Sin(relTur)
			tFwd := sFwd.Scale(cosT).Add(sRight.Scale(sinT)).Norm()
			tRight := sRight.Scale(cosT).Sub(sFwd.Scale(sinT)).Norm()
			turOrig := sOrig.Add(sFwd.Scale(pm.turretOffX)).Add(sUp.Scale(pm.turretOffY))
			rl.DrawMesh(pm.turret, mat, BasisMatrix(turOrig, tFwd, sUp, tRight))
			if parts.Has(sim.MaskGun) {
				var stroke float64
				switch cls {
				case chassisLight:
					stroke = 0.62
				case chassisMedium:
					stroke = 0.95
				case chassisArtillery:
					stroke = 1.15
				default:
					stroke = 1.35
				}
				gFwd, gUp := tFwd, sUp
				if pm.gunPitch != 0 {
					cp, sp := math.Cos(pm.gunPitch), math.Sin(pm.gunPitch)
					gFwd = tFwd.Scale(cp).Add(sUp.Scale(sp)).Norm()
					gUp = sUp.Scale(cp).Sub(tFwd.Scale(sp)).Norm()
				}
				recoilLeft := it.Recoil * stroke
				gunPivot := turOrig.Add(tFwd.Scale(pm.gunOffX)).Add(sUp.Scale(pm.gunOffY))
				var gunOrig vec.Vec3
				if pm.gunPitch != 0 {
					// Elevated howitzer barrel slides along its pitched cradle axis
					_, _, _, _, _, bLen, _ := chassisDims(cls)
					gunOrig = gunPivot.Add(gFwd.Scale(bLen*0.5 - recoilLeft))
				} else {
					gunOrig = turOrig.Add(tFwd.Scale(pm.gunOffX - recoilLeft)).Add(sUp.Scale(pm.gunOffY))
				}
				rl.DrawMesh(pm.gun, mat, BasisMatrix(gunOrig, gFwd, gUp, tRight))
				if pm.gunRight.VertexCount > 0 {
					recoilRight := it.Recoil2 * stroke
					gunRightOrig := turOrig.Add(tFwd.Scale(pm.gunOffX - recoilRight)).Add(sUp.Scale(pm.gunOffY))
					rl.DrawMesh(pm.gunRight, mat, BasisMatrix(gunRightOrig, gFwd, gUp, tRight))
				}
			}
		}

	case sim.PartTurret:
		origin, fwd, up, right := computeDebrisPose(ter, it)
		rl.DrawMesh(pm.turret, mat, BasisMatrixScaled(origin, fwd, up, right, scale))
		if parts.Has(sim.MaskGun) {
			gunOrig := origin.Add(fwd.Scale(pm.gunOffX * scale)).Add(up.Scale(pm.gunOffY * scale))
			rl.DrawMesh(pm.gun, mat, BasisMatrixScaled(gunOrig, fwd, up, right, scale))
		}

	case sim.PartTrackLeft, sim.PartTrackRight:
		origin, fwd, up, right := computeDebrisPose(ter, it)
		rl.DrawMesh(pm.track, mat, BasisMatrixScaled(origin, fwd, up, right, scale))

	case sim.PartGun:
		origin, fwd, up, right := computeDebrisPose(ter, it)
		rl.DrawMesh(pm.gun, mat, BasisMatrixScaled(origin, fwd, up, right, scale))

	case sim.PartHullFront:
		origin, fwd, up, right := computeDebrisPose(ter, it)
		rl.DrawMesh(pm.hullFront, mat, BasisMatrixScaled(origin, fwd, up, right, scale))

	case sim.PartHullRear:
		origin, fwd, up, right := computeDebrisPose(ter, it)
		rl.DrawMesh(pm.hullRear, mat, BasisMatrixScaled(origin, fwd, up, right, scale))

	case sim.PartTurretChunk:
		origin, fwd, up, right := computeDebrisPose(ter, it)
		rl.DrawMesh(pm.turretChunk, mat, BasisMatrixScaled(origin, fwd, up, right, scale))

	case sim.PartTrackSegment:
		origin, fwd, up, right := computeDebrisPose(ter, it)
		rl.DrawMesh(pm.trackSegment, mat, BasisMatrixScaled(origin, fwd, up, right, scale))

	case sim.PartScrapA:
		origin, fwd, up, right := computeDebrisPose(ter, it)
		s := scale * math.Max(0.75, it.Radius*2.2)
		rl.DrawMesh(ur.scrapShard[0], mat, BasisMatrixScaled(origin, fwd, up, right, s))

	case sim.PartScrapB:
		origin, fwd, up, right := computeDebrisPose(ter, it)
		s := scale * math.Max(0.75, it.Radius*2.2)
		rl.DrawMesh(ur.scrapShard[1], mat, BasisMatrixScaled(origin, fwd, up, right, s))

	case sim.PartScrapC:
		origin, fwd, up, right := computeDebrisPose(ter, it)
		s := scale * math.Max(0.75, it.Radius*2.2)
		rl.DrawMesh(ur.scrapShard[2], mat, BasisMatrixScaled(origin, fwd, up, right, s))

	case sim.PartRockOutcrop:
		r := math.Max(0.8, it.Radius) * scale
		h := it.Height * scale
		if h <= 0.1 {
			h = r * 1.15
		}
		th := meshSurfaceHeightAt(ter, it.Pos.X, it.Pos.Y)
		fwd2 := vec.FromAngle(it.Angle)
		right2 := fwd2.Perp()
		fwd := vec.V3(fwd2.X, 0, fwd2.Y)
		up := vec.V3(0, 1, 0)
		right := vec.V3(right2.X, 0, right2.Y)
		// Subtle aspect variation per shape so outcrops read naturally without breaking collision fit
		ax, az := 1.0, 1.0
		switch it.ShapeVariant % 3 {
		case 0:
			ax, az = 1.05, 0.94
		case 1:
			ax, az = 0.96, 1.04
		}
		origin := vec.V3(it.Pos.X, th, it.Pos.Y)
		rl.DrawMesh(ur.rockShapes[it.ShapeVariant%3], mat, BasisMatrixScaled3(origin, fwd, up, right, r*ax, h, r*az))

	case sim.PartBoulder, sim.PartRockMedium:
		origin, fwd, up, right := computeDebrisPose(ter, it)
		r := math.Max(0.55, it.Radius) * scale
		h := it.Height * scale
		if h <= 0.1 {
			h = r * 1.08
		}
		// Pivot rolling/tumbling boulders around their center so rolling 360° stays flush on the terrain
		cY := 0.44 * h
		drawOrigin := origin.Add(vec.V3(0, cY, 0)).Sub(up.Scale(cY))
		rl.DrawMesh(ur.rockShapes[it.ShapeVariant%3], mat, BasisMatrixScaled3(drawOrigin, fwd, up, right, r, h, r))

	case sim.PartRockShard:
		origin, fwd, up, right := computeDebrisPose(ter, it)
		r := math.Max(0.35, it.Radius) * scale
		h := it.Height * scale
		if h <= 0.1 {
			h = r * 0.85
		}
		cY := 0.28 * h
		drawOrigin := origin.Add(vec.V3(0, cY, 0)).Sub(up.Scale(cY))
		rl.DrawMesh(ur.rockShard, mat, BasisMatrixScaled3(drawOrigin, fwd, up, right, r, h, r))

	case sim.PartBuilding:
		hx := math.Max(1.0, it.HalfExtents.X) * scale
		hz := math.Max(1.0, it.HalfExtents.Y) * scale
		h := math.Max(2.5, it.Height) * scale
		// Ground the foundation using the minimum corner elevation so rectangular buildings never float on uneven slopes
		th := meshSurfaceHeightAt(ter, it.Pos.X, it.Pos.Y)
		for _, off := range [4]vec.Vec2{vec.V2(-hx*0.85, -hz*0.85), vec.V2(hx*0.85, -hz*0.85), vec.V2(hx*0.85, hz*0.85), vec.V2(-hx*0.85, hz*0.85)} {
			if ch := meshSurfaceHeightAt(ter, it.Pos.X+off.X, it.Pos.Y+off.Y); ch < th {
				th = ch
			}
		}
		fwd := vec.V3(1, 0, 0)
		up := vec.V3(0, 1, -BuildingShearFactor(ur.cameraPitchDeg))
		right := vec.V3(0, 0, 1)
		origin := vec.V3(it.Pos.X, th-0.35, it.Pos.Y)
		rl.DrawMesh(ur.buildingBox, mat, BasisMatrixScaled3(origin, fwd, up, right, hx, h+0.35, hz))
	}
}

func buildingPalette(variant uint8) (wall [3]float32, roof [3]float32) {
	switch variant % 3 {
	case 0: // Cool concrete urban block
		return [3]float32{146.0 / 255.0, 152.0 / 255.0, 158.0 / 255.0},
			[3]float32{112.0 / 255.0, 118.0 / 255.0, 126.0 / 255.0}
	case 1: // Warm weathered sandstone / plaster block
		return [3]float32{164.0 / 255.0, 152.0 / 255.0, 134.0 / 255.0},
			[3]float32{126.0 / 255.0, 116.0 / 255.0, 102.0 / 255.0}
	default: // Industrial slate-steel warehouse block
		return [3]float32{120.0 / 255.0, 130.0 / 255.0, 140.0 / 255.0},
			[3]float32{88.0 / 255.0, 96.0 / 255.0, 108.0 / 255.0}
	}
}

func buildBuildingBoxMesh() rl.Mesh {
	var mb MeshBuilder
	wallCol := rl.NewColor(232, 232, 232, 128)
	roofCol := rl.NewColor(210, 210, 210, 235)
	trimCol := rl.NewColor(96, 100, 106, 0)
	// Main watertight rectangular building volume: [-1..+1] x [0..0.94] x [-1..+1]
	mb.AddBox(0, 0.47, 0, 2.0, 0.94, 2.0, wallCol)
	// Inset rooftop slab & parapet rim
	mb.AddBox(0, 0.96, 0, 1.84, 0.08, 1.84, roofCol)
	// Rooftop utility penthouse box (gives subtle architectural scale from 90° top-down)
	mb.AddBox(0.28, 1.05, -0.22, 0.54, 0.12, 0.44, trimCol)
	return mb.Upload()
}

func unitPalette(team int, scorched bool) (hull [3]float32, accent [3]float32) {
	if scorched {
		return [3]float32{62.0 / 255.0, 58.0 / 255.0, 54.0 / 255.0},
			[3]float32{86.0 / 255.0, 68.0 / 255.0, 56.0 / 255.0}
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

func chassisDims(cls chassisClass) (hullLen, hullW, hullH, trackW, turR, barrelLen, barrelW float64) {
	switch cls {
	case chassisLight:
		return 2.7, 1.9, 0.88, 0.42, 0.68, 1.85, 0.19
	case chassisMedium:
		return 3.7, 2.6, 1.12, 0.56, 0.96, 2.65, 0.25
	case chassisArtillery:
		return 4.35, 2.35, 0.96, 0.50, 0.92, 3.65, 0.31
	case chassisGunTurret:
		return 3.6, 3.6, 1.32, 0.0, 1.12, 2.30, 0.27
	default:
		return 5.5, 4.1, 1.48, 0.85, 1.46, 3.85, 0.35
	}
}

// buildChassisPartMeshes constructs separate watertight GPU meshes for each of a tank's 5 parts
// (hull, track, turret, gun) plus its Tier-2 shattered medium chunks.
func buildChassisPartMeshes(cls chassisClass) tankPartMeshes {
	hullLen, hullW, hullH, trackW, turR, barrelLen, barrelW := chassisDims(cls)

	trackCol := rl.NewColor(44, 47, 52, 0)
	trackTreadCol := rl.NewColor(34, 36, 40, 0)
	barrelCol := rl.NewColor(48, 52, 58, 0)
	charredCol := rl.NewColor(32, 30, 28, 0)
	hullCol := rl.NewColor(255, 255, 255, 160)
	deckCol := rl.NewColor(232, 232, 232, 240)
	turretCol := rl.NewColor(255, 255, 255, 240)
	mantletCol := rl.NewColor(215, 215, 215, 160)

	var pm tankPartMeshes
	pm.trackOffZ = hullW*0.5 + trackW*0.50

	// 1. Intact Hull (main armored body + raised engine deck; SPG artillery has front cab + rear recoil spade)
	hullBot := hullH * 0.16
	hullTop := hullH * 0.96
	deckH := hullH * 0.18
	deckTop := hullTop + deckH
	pm.turretOffY = deckTop

	var hb MeshBuilder
	if cls == chassisGunTurret {
		// Armored concrete pillbox foundation pad + stepped turret ring pedestal (no tracks)
		concreteCol := rl.NewColor(92, 96, 102, 0)
		rimCol := rl.NewColor(64, 68, 74, 0)
		hb.AddBox(0, 0.25, 0, hullLen*1.04, 1.15, hullW*1.04, concreteCol)
		hb.AddBox(0, 0.95, 0, hullLen*0.78, 0.45, hullW*0.78, rimCol)
		hb.AddCylinder(0, 1.05, 1.48, 0, turR*1.12, turR*1.04, 8, hullCol)
		pm.turretOffY = 1.46
	} else {
		hb.AddBox(0, (hullBot+hullTop)*0.5, 0, hullLen, hullTop-hullBot, hullW, hullCol)
		if cls == chassisArtillery {
			// Forward armored driver/engine cab + recessed rear gun deck + heavy rear recoil spade
			hb.AddBox(hullLen*0.24, hullTop+deckH*0.95, 0, hullLen*0.38, deckH*1.9, hullW*0.86, deckCol)
			hb.AddBox(-hullLen*0.54, hullBot+hullH*0.28, 0, 0.34, hullH*0.52, hullW*0.94, trackCol)
		} else {
			hb.AddBox(-hullLen*0.10, hullTop+deckH*0.5, 0, hullLen*0.64, deckH, hullW*0.74, deckCol)
		}
	}
	pm.hullIntact = hb.Upload()

	// 1b. Scorched Wreck Hull (hull + darkened burnt turret-ring crater)
	var wb MeshBuilder
	wb.AddBox(0, (hullBot+hullTop)*0.5, 0, hullLen, hullTop-hullBot, hullW, hullCol)
	wb.AddBox(-hullLen*0.10, hullTop+deckH*0.5, 0, hullLen*0.64, deckH, hullW*0.74, deckCol)
	wb.AddBox(0, deckTop+0.08, 0, turR*1.12, 0.16, turR*1.12, charredCol)
	pm.hullWreck = wb.Upload()

	// 2. Single Track Assembly (reused for TrackLeft, TrackRight, and detached PartTrackLeft/Right)
	trackH := hullH * 0.72
	var trb MeshBuilder
	trb.AddBox(0, trackH*0.5, 0, hullLen*1.04, trackH, trackW, trackCol)
	// Subtle road-wheel/fender upper strip so detached tracks read unmistakably as caterpillar treads
	trb.AddBox(0, trackH+0.05, 0, hullLen*0.88, 0.10, trackW*0.82, trackTreadCol)
	pm.track = trb.Upload()

	// 3. Turret Housing + Front Gun Mantlet (anchored at local Y = [0..turH])
	turH := hullH * 0.56
	turLen := turR * 1.72
	turW := turR * 1.54
	mantLen := turR * 0.24
	var tub MeshBuilder
	if cls == chassisArtillery {
		// Rear-mounted open-top artillery casemate/shield + dark breech block
		pm.turretOffX = -0.65
		pm.turretOffY = hullTop + deckH*0.4
		turH = hullH * 0.78
		tub.AddBox(0, turH*0.20, 0, turLen*0.92, turH*0.40, turW*1.02, turretCol)
		// Armored side cheek shields leaving open breech top
		tub.AddBox(0.05, turH*0.62, -turW*0.44, turLen*0.78, turH*0.62, 0.22, turretCol)
		tub.AddBox(0.05, turH*0.62, +turW*0.44, turLen*0.78, turH*0.62, 0.22, turretCol)
		// Front trunnion collar & breech block
		tub.AddBox(turLen*0.26, turH*0.55, 0, 0.56, turH*0.58, turW*0.58, charredCol)
	} else {
		tub.AddBox(0, turH*0.5, 0, turLen, turH, turW, turretCol)
		tub.AddBox(turLen*0.5+mantLen*0.5, turH*0.50, 0, mantLen, turH*0.64, turW*0.62, mantletCol)
	}
	pm.turret = tub.Upload()

	// 4. Gun Barrel(s) (centered at local (0, 0, 0) along X so standalone PartGun tumbles around its CoM!)
	pm.gunOffX = turLen*0.5 + mantLen + barrelLen*0.5
	pm.gunOffY = turH * 0.52
	var gb MeshBuilder
	if cls == chassisHeavy {
		// Left barrel (recoils with Recoil) and separate Right barrel (recoils independently with Recoil2)
		gb.AddBox(0, 0, -0.38, barrelLen, barrelW, barrelW, barrelCol)
		gb.AddBox(barrelLen*0.44, 0, -0.38, barrelLen*0.12, barrelW*1.28, barrelW*1.28, charredCol)
		pm.gun = gb.Upload()

		var gbr MeshBuilder
		gbr.AddBox(0, 0, +0.38, barrelLen, barrelW, barrelW, barrelCol)
		gbr.AddBox(barrelLen*0.44, 0, +0.38, barrelLen*0.12, barrelW*1.28, barrelW*1.28, charredCol)
		pm.gunRight = gbr.Upload()
	} else if cls == chassisArtillery {
		// Elevated 36 deg heavy howitzer barrel with breech cylinder, recuperator sleeve, and heavy muzzle brake
		pm.gunPitch = 36.0 * math.Pi / 180.0
		pm.gunOffX = 0.30
		pm.gunOffY = turH * 0.62
		gb.AddBox(-barrelLen*0.30, 0, 0, barrelLen*0.36, barrelW*1.45, barrelW*1.45, charredCol) // thick breech/recuperator
		gb.AddBox(0.10, 0, 0, barrelLen*0.92, barrelW, barrelW, barrelCol)
		gb.AddBox(barrelLen*0.45, 0, 0, barrelLen*0.15, barrelW*1.62, barrelW*1.62, charredCol) // wide slotted muzzle brake
		pm.gun = gb.Upload()
	} else {
		gb.AddBox(0, 0, 0, barrelLen, barrelW, barrelW, barrelCol)
		gb.AddBox(barrelLen*0.44, 0, 0, barrelLen*0.14, barrelW*1.35, barrelW*1.35, charredCol) // muzzle brake
		pm.gun = gb.Upload()
	}

	// 5. Tier-2 Medium Breakup Chunks
	var hf MeshBuilder
	hf.AddBox(0, hullH*0.36, 0, hullLen*0.46, hullH*0.64, hullW*0.88, hullCol)
	hf.AddBox(-hullLen*0.12, hullH*0.72, 0, hullLen*0.22, hullH*0.16, hullW*0.60, charredCol)
	pm.hullFront = hf.Upload()

	var hr MeshBuilder
	hr.AddBox(0, hullH*0.38, 0, hullLen*0.48, hullH*0.68, hullW*0.84, deckCol)
	hr.AddBox(hullLen*0.08, hullH*0.76, 0, hullLen*0.30, hullH*0.16, hullW*0.58, charredCol)
	pm.hullRear = hr.Upload()

	var tc MeshBuilder
	tc.AddBox(0, turH*0.42, 0, turLen*0.58, turH*0.78, turW*0.54, turretCol)
	tc.AddBox(turLen*0.16, turH*0.36, 0, turLen*0.20, turH*0.52, turW*0.42, charredCol)
	pm.turretChunk = tc.Upload()

	var ts MeshBuilder
	ts.AddBox(0, trackH*0.36, 0, hullLen*0.46, trackH*0.65, trackW*0.95, trackCol)
	ts.AddBox(0, trackH*0.70, 0, hullLen*0.36, 0.08, trackW*0.75, charredCol)
	pm.trackSegment = ts.Upload()

	return pm
}

// buildScrapShardMesh builds one of 3 small angular scorched steel scrap shards (Tier 3).
func buildScrapShardMesh(variant int) rl.Mesh {
	var mb MeshBuilder
	colA := rl.NewColor(66, 60, 54, 0)
	colB := rl.NewColor(46, 42, 38, 0)
	switch variant {
	case 0:
		mb.AddBox(0, 0.14, 0, 0.85, 0.24, 0.52, colA)
		mb.AddBox(0.18, 0.24, 0.10, 0.36, 0.18, 0.28, colB)
	case 1:
		mb.AddBox(0, 0.12, 0, 0.95, 0.18, 0.34, colB)
		mb.AddBox(-0.15, 0.20, -0.06, 0.44, 0.16, 0.38, colA)
	default:
		mb.AddBox(0, 0.15, 0, 0.64, 0.26, 0.58, colA)
		mb.AddBox(0.05, 0.26, 0, 0.32, 0.14, 0.32, colB)
	}
	return mb.Upload()
}

// BasisMatrixScaled builds a world transform from orthonormal (fwd, up, right) with uniform scale.
func BasisMatrixScaled(origin, fwd, up, right vec.Vec3, scale float64) rl.Matrix {
	sf := fwd.Scale(scale)
	su := up.Scale(scale)
	sr := right.Scale(scale)
	return BasisMatrix(origin, sf, su, sr)
}

func computeChassisPose(ter *terrain.Terrain, it *UnitRenderItem, cls chassisClass) (origin, fwd, up, right vec.Vec3) {
	hullLen, hullW, _, trackW, _, _, _ := chassisDims(cls)
	halfL := hullLen * 0.52
	halfW := hullW*0.5 + trackW*0.95

	fwd2 := vec.FromAngle(it.Angle)
	right2 := fwd2.Perp()

	flP := it.Pos.Add(fwd2.Scale(halfL)).Sub(right2.Scale(halfW))
	frP := it.Pos.Add(fwd2.Scale(halfL)).Add(right2.Scale(halfW))
	blP := it.Pos.Sub(fwd2.Scale(halfL)).Sub(right2.Scale(halfW))
	brP := it.Pos.Sub(fwd2.Scale(halfL)).Add(right2.Scale(halfW))

	zFL := meshSurfaceHeightAt(ter, flP.X, flP.Y)
	zFR := meshSurfaceHeightAt(ter, frP.X, frP.Y)
	zBL := meshSurfaceHeightAt(ter, blP.X, blP.Y)
	zBR := meshSurfaceHeightAt(ter, brP.X, brP.Y)
	maxCornerGround := math.Max(math.Max(zFL, zFR), math.Max(zBL, zBR))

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

	fwd, up, right = eulerBasis(fwd2, right2, pitch, roll)

	origin = vec.V3(it.Pos.X, it.Z, it.Pos.Y)
	maxLift := 0.0
	fracsL := [5]float64{-1.0, -0.5, 0.0, 0.5, 1.0}
	fracsW := [3]float64{-1.0, 0.0, 1.0}
	for _, fl := range fracsL {
		for _, fw := range fracsW {
			wp := origin.Add(fwd.Scale(fl * halfL)).Add(right.Scale(fw * halfW))
			th := meshSurfaceHeightAt(ter, wp.X, wp.Z)
			if diff := (th + 0.06) - wp.Y; diff > maxLift {
				maxLift = diff
			}
		}
	}
	origin.Y += maxLift
	return origin, fwd, up, right
}

func computeDebrisPose(ter *terrain.Terrain, it *UnitRenderItem) (origin, fwd, up, right vec.Vec3) {
	fwd2 := vec.FromAngle(it.Angle)
	right2 := fwd2.Perp()

	// Combine terrain slope attitude when grounded with true 3D tumble (Pitch/Roll) while flying!
	pitch := it.Pitch
	roll := it.Roll
	if !it.Airborne {
		r := math.Max(0.5, it.Radius*0.8)
		zF := meshSurfaceHeightAt(ter, it.Pos.X+fwd2.X*r, it.Pos.Y+fwd2.Y*r)
		zB := meshSurfaceHeightAt(ter, it.Pos.X-fwd2.X*r, it.Pos.Y-fwd2.Y*r)
		zL := meshSurfaceHeightAt(ter, it.Pos.X-right2.X*r, it.Pos.Y-right2.Y*r)
		zR := meshSurfaceHeightAt(ter, it.Pos.X+right2.X*r, it.Pos.Y+right2.Y*r)
		pitch += vec.Clamp(math.Atan2(zF-zB, 2.0*r), -0.45, 0.45)
		roll += vec.Clamp(math.Atan2(zL-zR, 2.0*r), -0.45, 0.45)
	}

	fwd, up, right = eulerBasisFull(fwd2, right2, pitch, roll)

	th := meshSurfaceHeightAt(ter, it.Pos.X, it.Pos.Y)
	y := it.Z
	if !it.Airborne && y < th+0.02 {
		y = th + 0.02
	}
	// Slight lift when standing PartGun is centered vertically around 0
	if it.PartKind == sim.PartGun {
		y += 0.14
	}
	return vec.V3(it.Pos.X, y, it.Pos.Y), fwd, up, right
}

func eulerBasis(fwd2, right2 vec.Vec2, pitch, roll float64) (fwd, up, right vec.Vec3) {
	cp, sp := math.Cos(pitch), math.Sin(pitch)
	cr, sr := math.Cos(roll), math.Sin(roll)
	fwd = vec.V3(fwd2.X*cp, sp, fwd2.Y*cp).Norm()
	flatRight := vec.V3(right2.X, 0, right2.Y)
	baseUp := flatRight.Cross(fwd).Norm()
	if baseUp.Y < 0 {
		baseUp = baseUp.Scale(-1)
	}
	right = flatRight.Scale(cr).Sub(baseUp.Scale(sr)).Norm()
	up = right.Cross(fwd).Norm()
	if up.Y < 0 {
		up = up.Scale(-1)
	}
	return fwd, up, right
}

// tiltBasis applies local pitch (around right) and roll (around fwd) to an existing orthonormal basis.
func tiltBasis(fwd, up, right vec.Vec3, pitch, roll float64) (nf, nu, nr vec.Vec3) {
	cp, sp := math.Cos(pitch), math.Sin(pitch)
	f1 := fwd.Scale(cp).Add(up.Scale(sp))
	u1 := up.Scale(cp).Sub(fwd.Scale(sp))

	cr, sr := math.Cos(roll), math.Sin(roll)
	nr = right.Scale(cr).Sub(u1.Scale(sr)).Norm()
	nu = u1.Scale(cr).Add(right.Scale(sr)).Norm()
	nf = f1.Norm()
	return nf, nu, nr
}

// eulerBasisFull supports arbitrary 360° 3D tumble pitch & roll without flipping upright.
func eulerBasisFull(fwd2, right2 vec.Vec2, pitch, roll float64) (fwd, up, right vec.Vec3) {
	// Start from yaw-aligned orthonormal frame (X0=fwd, Y0=+Y, Z0=right)
	x0 := vec.V3(fwd2.X, 0, fwd2.Y)
	y0 := vec.V3(0, 1, 0)
	z0 := vec.V3(right2.X, 0, right2.Y)

	// Pitch around z0 (right)
	cp, sp := math.Cos(pitch), math.Sin(pitch)
	x1 := x0.Scale(cp).Add(y0.Scale(sp))
	y1 := y0.Scale(cp).Sub(x0.Scale(sp))

	// Roll around x1 (fwd)
	cr, sr := math.Cos(roll), math.Sin(roll)
	right = z0.Scale(cr).Sub(y1.Scale(sr)).Norm()
	up = y1.Scale(cr).Add(z0.Scale(sr)).Norm()
	fwd = x1.Norm()
	return fwd, up, right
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
		return float64(ter.Heights[iz*ter.Width+ix])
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
