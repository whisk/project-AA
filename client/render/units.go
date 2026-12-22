package render

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/render/models"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// UnitKind is kept for cmd/physbench backward compatibility; new callers set ModelKey directly.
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
)

// UnitRenderItem holds the interpolated 3D state needed to render any registered vehicle,
// structure (HQ, Factory, Turret), wreck/detached part, rock/boulder/building, or scrap shard.
type UnitRenderItem struct {
	ID                uint32       // entity ID (used for deterministic per-tree wind phase)
	ModelKey          string       // registered model key in client/render/models (e.g. "light_tank", "hq", "factory")
	Kind              UnitKind     // legacy fallback when ModelKey == "" (used by cmd/physbench)
	Wreck             bool         // true for destroyed/wrecked hulls
	Rusty             bool         // true for decades-old pre-placed abandoned battle wrecks (rusty iron palette)
	Team              int          // 0 = blue, 1 = red, -1 = neutral/wreck
	PartKind          sim.PartKind // PartAssembled for intact units/structures, or specific part / rock / building
	Parts             sim.PartMask // bitmask of attached sub-parts (0 defaults based on Wreck)
	ShapeVariant      uint8        // visual shape/tint variant (0..4 buildings/ruins/foundations, 0..3 bushes, 0..5 rocks)
	Height            float64      // explicit 3D height for rock outcrops, boulders, buildings & obstacles
	HalfExtents       vec.Vec2     // half-width / half-length for rectangular PartBuilding/PartRuin/PartWall/PartFence
	Pos               vec.Vec2
	Z                 float64 // world elevation of bottom
	Angle             float64 // heading in radians (0 = +X east, pi/2 = +Y south)
	TurretAngle       float64 // world turret heading in radians
	Pitch             float64 // extra 3D tumble pitch (radians, for flying detached parts/debris)
	Roll              float64 // extra 3D tumble roll (radians)
	SuspZ             float64 // vertical bounce of sprung hull+turret relative to grounded tracks
	SuspPitch         float64 // pitch rock of sprung hull+turret on suspension springs
	SuspRoll          float64 // roll rock of sprung hull+turret on suspension springs
	Scale             float64 // visual scale (<=0 treated as 1.0; fades 1.0 -> 0.0 for Tier-3 scrap)
	Recoil            float64 // 0..1 primary/left gun barrel recoil kickback after firing
	Recoil2           float64 // 0..1 secondary/right gun barrel recoil kickback (twin cannons)
	WalkPhase         float64 // continuous deterministic gait phase (radians) for bipedal walkers
	WalkBlend         float64 // 0..1 smooth leg-swing amplitude blend (0 = standing, 1 = walking)
	Radius            float64
	VZ                float64
	Airborne          bool
	UnderConstruction bool
	BuildProgress     float64 // 0..1 construction height progress for turrets
	DoorOpen          float64 // 0..1 bay door openness for factories & HQs
	FallProgress      float64 // 0..1 tipping animation progress for felled trees (PartTreeFallen)
}

// UnitRenderer caches GPU-resident low-poly meshes built from the client/render/models registry
// and renders all vehicles, HQs, factories, turrets, flags, rocks, buildings, and breakup debris.
type UnitRenderer struct {
	meshes         map[string]*models.ModelMeshes
	cameraPitchDeg float64
	animTime       float64
	lit            litShader
}

// NewUnitRenderer compiles the unified lit+shadowed shader and builds all registered 3D models.
func NewUnitRenderer(sunDir vec.Vec3) *UnitRenderer {
	specs := models.All()
	mMap := make(map[string]*models.ModelMeshes, len(specs))
	for _, sp := range specs {
		built := sp.Build()
		mMap[sp.Key] = &built
	}
	return &UnitRenderer{
		meshes:         mMap,
		cameraPitchDeg: 65.0,
		lit:            newLitShader(sunDir),
	}
}

// SetCameraPitch updates the camera pitch (degrees) used for building/turret/flag tilt compensation.
func (ur *UnitRenderer) SetCameraPitch(pitchDeg float64) {
	if ur != nil {
		ur.cameraPitchDeg = pitchDeg
	}
}

// SetAnimTime updates the animation clock (seconds) used for spinning HQ radars and waving flags.
func (ur *UnitRenderer) SetAnimTime(timeSec float64) {
	if ur != nil {
		ur.animTime = timeSec
	}
}

// BindTerrainCue binds the terrain's prebaked cliff-shadow volume texture.
func (ur *UnitRenderer) BindTerrainCue(tr *TerrainRenderer) {
	if ur == nil || tr == nil {
		return
	}
	w, h := tr.WorldSize()
	ur.lit.bindTerrainCue(tr.CueTexture(), w, h)
}

// MeshesFor returns the uploaded GPU ModelMeshes for key (falling back to "light_tank").
func (ur *UnitRenderer) MeshesFor(key string) *models.ModelMeshes {
	if ur == nil {
		return nil
	}
	if m, ok := ur.meshes[key]; ok {
		return m
	}
	return ur.meshes["light_tank"]
}

// Unload frees all cached GPU meshes and the lit shader.
func (ur *UnitRenderer) Unload() {
	if ur == nil {
		return
	}
	for _, m := range ur.meshes {
		m.Unload()
	}
	ur.meshes = nil
	ur.lit.unload()
}

// DrawShadowPass renders all visible solid casters (vehicles, HQs, factories, turrets, rocks, buildings, wrecks) into sm.
func (ur *UnitRenderer) DrawShadowPass(sm *ShadowMap, ter *terrain.Terrain, items []UnitRenderItem, minX, minY, maxX, maxY float64) {
	if ur == nil || sm == nil || !sm.Valid() {
		return
	}
	sm.SetSolidCasterCulling(true)
	mat := sm.DepthMaterial()
	for i := range items {
		it := &items[i]
		if it.PartKind == sim.PartScrapA || it.PartKind == sim.PartScrapB || it.PartKind == sim.PartScrapC || it.PartKind == sim.PartRockShard || it.PartKind == sim.PartFence {
			continue
		}
		if it.PartKind == sim.PartTreeFallen && it.FallProgress >= 0.85 {
			continue
		}
		if !itemVisible(it, minX, minY, maxX, maxY) {
			continue
		}
		ur.drawItemMeshes(ter, it, mat)
	}
	sm.SetSolidCasterCulling(false)
}

// Draw renders all visible vehicles, HQs, factories, turrets, obstacles, and debris with lighting and shadows.
func (ur *UnitRenderer) Draw(sm *ShadowMap, ter *terrain.Terrain, items []UnitRenderItem, minX, minY, maxX, maxY float64) {
	if ur == nil {
		return
	}
	ur.lit.bindShadow(sm)
	ur.lit.setAlpha(1.0)

	lastMode := -1
	lastTeam := -999
	lastScorched := false
	lastVariant := uint8(255)
	for i := range items {
		it := &items[i]
		if !itemVisible(it, minX, minY, maxX, maxY) {
			continue
		}
		if it.PartKind.IsRockPart() {
			variant := it.ShapeVariant % models.NumRockVariants
			if lastMode != 1 || variant != lastVariant {
				baseRGB, accentRGB := models.RockPalette(variant)
				ur.lit.setPalette(baseRGB, accentRGB)
				lastMode = 1
				lastVariant = variant
			}
		} else if isLiteralVertexObstacle(it.PartKind) {
			// Buildings, ruins, foundations, bushes, trees, walls, fences, and tank traps carry literal per-vertex RGB (alpha=0).
		} else if it.Rusty {
			if lastMode != 5 {
				hullRGB, accentRGB := RustyPalette()
				ur.lit.setPalette(hullRGB, accentRGB)
				lastMode = 5
			}
		} else {
			scorched := isItemScorched(it)
			mode := 0
			if it.UnderConstruction {
				mode = 4
			}
			if lastMode != mode || it.Team != lastTeam || scorched != lastScorched {
				hullRGB, accentRGB := TeamPalette(it.Team, scorched)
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

// DrawFlags renders non-physical sector capture flags (from models["sector_flag"]) as translucent
// tactical markers AFTER opaque terrain, units, and water so vehicles underneath stay clearly visible.
func (ur *UnitRenderer) DrawFlags(view sim.View, sm *ShadowMap, minX, minY, maxX, maxY, timeSec float64) {
	if ur == nil || view == nil {
		return
	}
	flagMeshes := ur.meshes["sector_flag"]
	if flagMeshes == nil || flagMeshes.HullIntact.VertexCount == 0 {
		return
	}
	ter := view.Terrain()
	ur.lit.bindShadow(sm)
	ur.lit.setAlpha(0.88)
	defer ur.lit.setAlpha(1.0)

	setTeam := func(owner int) {
		hull, accent := TeamPalette(owner, false)
		ur.lit.setPalette(hull, accent)
	}
	secs := view.SectorStates()
	var secByID map[int]sim.SectorSnapshot
	if len(secs) > 0 {
		secByID = make(map[int]sim.SectorSnapshot, len(secs))
		for _, s := range secs {
			secByID[s.ID] = s
		}
	}
	fShear := NorthShearMatrix(FlagShearFactor(ur.cameraPitchDeg))

	for _, sec := range ter.Meta.Sectors {
		if !sec.HasFlag {
			continue
		}
		if sec.FlagPos.X+10 < minX || sec.FlagPos.X-10 > maxX || sec.FlagPos.Y+10 < minY || sec.FlagPos.Y-10 > maxY {
			continue
		}
		y := float32(ter.HeightAt(sec.FlagPos.X, sec.FlagPos.Y))
		owner := view.SectorOwner(sec.ID)
		setTeam(owner)
		fx, fz := float32(sec.FlagPos.X), float32(sec.FlagPos.Y)
		baseMat := rl.MatrixMultiply(fShear, rl.MatrixTranslate(fx, y, fz))
		rl.DrawMesh(flagMeshes.HullIntact, ur.lit.material, baseMat)

		if flagMeshes.Banner.VertexCount > 0 {
			st, hasSt := secByID[sec.ID]
			bannerH, bannerTeam := flagBannerPose(owner, st, hasSt)
			if bannerTeam != owner {
				setTeam(bannerTeam)
			}
			bannerMat := flagBannerMatrix(baseMat, bannerH, timeSec, sec.ID)
			rl.DrawMesh(flagMeshes.Banner, ur.lit.material, bannerMat)
		}

		rc := flagRingColor(owner)
		rc.A = 115
		rl.DrawCylinderWires(rl.NewVector3(fx, y+0.15, fz), 4.0, 4.0, 0.08, 24, rc)
	}
}

func flagBannerPose(fallbackOwner int, st sim.SectorSnapshot, hasSt bool) (heightY float64, displayTeam int) {
	const topY, midY, lowY = 9.35, 4.00, 2.75
	if !hasSt || st.CaptureProgress <= 0.001 || st.CapturingTeam < 0 {
		if hasSt {
			return topY, st.Owner
		}
		return topY, fallbackOwner
	}
	p := vec.Clamp(st.CaptureProgress, 0, 1)
	if st.Owner < 0 {
		return vec.Lerp(midY, topY, p), st.CapturingTeam
	}
	if p < 0.5 {
		return vec.Lerp(topY, lowY, p*2.0), st.Owner
	}
	return vec.Lerp(lowY, topY, (p-0.5)*2.0), st.CapturingTeam
}

func flagBannerMatrix(baseMat rl.Matrix, heightY, timeSec float64, secID int) rl.Matrix {
	phase := float64(secID) * 1.9
	waveYaw := float32(0.24 * math.Sin(timeSec*2.7+phase))
	flutterZ := float32(0.06 * math.Cos(timeSec*3.5+phase*1.3))
	rot := rl.MatrixMultiply(rl.MatrixRotateZ(flutterZ), rl.MatrixRotateY(waveYaw))
	local := rl.MatrixMultiply(rot, rl.MatrixTranslate(0, float32(heightY), 0))
	return rl.MatrixMultiply(local, baseMat)
}

func flagRingColor(player int) rl.Color {
	switch player {
	case 0:
		return rl.NewColor(64, 156, 255, 255)
	case 1:
		return rl.NewColor(242, 76, 72, 255)
	default:
		return rl.NewColor(235, 205, 72, 255)
	}
}

// TeamPalette returns primary hull and bright accent RGB triples for team (0=blue, 1=red, -1=neutral gold, or scorched wreck).
func TeamPalette(team int, scorched bool) (hull [3]float32, accent [3]float32) {
	if scorched {
		return [3]float32{62.0 / 255.0, 58.0 / 255.0, 54.0 / 255.0},
			[3]float32{86.0 / 255.0, 68.0 / 255.0, 56.0 / 255.0}
	}
	switch team {
	case 0:
		return [3]float32{68.0 / 255.0, 138.0 / 255.0, 224.0 / 255.0},
			[3]float32{108.0 / 255.0, 186.0 / 255.0, 255.0 / 255.0}
	case 1:
		return [3]float32{218.0 / 255.0, 72.0 / 255.0, 66.0 / 255.0},
			[3]float32{254.0 / 255.0, 118.0 / 255.0, 104.0 / 255.0}
	default:
		return [3]float32{204.0 / 255.0, 180.0 / 255.0, 82.0 / 255.0},
			[3]float32{240.0 / 255.0, 214.0 / 255.0, 102.0 / 255.0}
	}
}

// RustyPalette returns deep oxidized iron-rust hull and orange-ochre patina accent triples
// for decades-old abandoned battle wrecks (distinct from fresh dark-charcoal combat kills).
func RustyPalette() (hull [3]float32, accent [3]float32) {
	return [3]float32{122.0 / 255.0, 60.0 / 255.0, 34.0 / 255.0},
		[3]float32{168.0 / 255.0, 92.0 / 255.0, 44.0 / 255.0}
}

func isLiteralVertexObstacle(pk sim.PartKind) bool {
	switch pk {
	case sim.PartBuilding, sim.PartRuin, sim.PartFoundation, sim.PartBush, sim.PartReeds,
		sim.PartTree, sim.PartTreeFallen, sim.PartWall, sim.PartFence, sim.PartTankTrap,
		sim.PartFuelTank, sim.PartRadioMast, sim.PartCargoProp:
		return true
	default:
		return false
	}
}

func itemVisible(it *UnitRenderItem, minX, minY, maxX, maxY float64) bool {
	if it.Scale > 0 && it.Scale < 0.02 {
		return false
	}
	pad := math.Max(4.0, it.Radius*2.5)
	if it.PartKind == sim.PartTree || it.PartKind == sim.PartTreeFallen {
		pad = math.Max(pad, math.Max(6.0, it.Height*1.15))
	} else if it.PartKind.IsBoxObstacle() {
		ext := math.Max(it.HalfExtents.X, it.HalfExtents.Y) + 2.0
		if ext > pad {
			pad = ext
		}
	}
	return !(it.Pos.X+pad < minX || it.Pos.X-pad > maxX || it.Pos.Y+pad < minY || it.Pos.Y-pad > maxY)
}

func isItemScorched(it *UnitRenderItem) bool {
	if it.PartKind != sim.PartAssembled {
		return true
	}
	if it.Wreck {
		return true
	}
	return it.Kind == UnitWreckLight || it.Kind == UnitWreckMedium || it.Kind == UnitWreckHeavy || it.Kind == UnitWreckArtillery
}

func resolveModelKey(it *UnitRenderItem) string {
	if it.ModelKey != "" {
		return it.ModelKey
	}
	switch it.Kind {
	case UnitLightTank, UnitWreckLight:
		return "light_tank"
	case UnitMediumTank, UnitWreckMedium:
		return "medium_tank"
	case UnitArtillery, UnitWreckArtillery:
		return "artillery"
	case UnitGunTurret:
		return "gun_turret"
	default:
		return "heavy_tank"
	}
}

func (ur *UnitRenderer) drawItemMeshes(ter *terrain.Terrain, it *UnitRenderItem, mat rl.Material) {
	key := resolveModelKey(it)
	pm := ur.MeshesFor(key)
	if pm == nil {
		return
	}

	scale := it.Scale
	if scale <= 0 {
		scale = 1.0
	}

	partKind := it.PartKind
	parts := it.Parts
	isLegacyWreck := it.Wreck || it.Kind == UnitWreckLight || it.Kind == UnitWreckMedium || it.Kind == UnitWreckHeavy || it.Kind == UnitWreckArtillery
	if partKind == sim.PartAssembled && parts == 0 {
		if isLegacyWreck {
			partKind = sim.PartWreckHull
			parts = sim.MaskHull | sim.MaskTrackLeft | sim.MaskTrackRight
		} else {
			parts = sim.MaskAllTankParts
		}
	}

	switch partKind {
	case sim.PartAssembled, sim.PartWreckHull:
		if pm.StaticBuilding && pm.Turret.VertexCount == 0 {
			// Ground-locked architectural structure (HQ, Factory) with northward shear, spinning radar & bay door!
			y := float32(it.Z)
			if ter != nil {
				y = float32(ter.HeightAt(it.Pos.X, it.Pos.Y))
			}
			bShear := NorthShearMatrix(BuildingShearFactor(ur.cameraPitchDeg))
			baseMat := rl.MatrixMultiply(bShear, rl.MatrixTranslate(float32(it.Pos.X), y, float32(it.Pos.Y)))
			if partKind == sim.PartWreckHull && pm.HullWreck.VertexCount > 0 {
				rl.DrawMesh(pm.HullWreck, mat, baseMat)
				return
			}
			if pm.HullIntact.VertexCount > 0 {
				rl.DrawMesh(pm.HullIntact, mat, baseMat)
			}
			if pm.BayDoor.VertexCount > 0 {
				lift := float32(vec.Clamp(it.DoorOpen, 0, 1) * pm.BayDoorLiftY)
				doorMat := rl.MatrixMultiply(rl.MatrixTranslate(0, lift, 0), baseMat)
				rl.DrawMesh(pm.BayDoor, mat, doorMat)
			}
			if pm.Radar.VertexCount > 0 {
				ang := float32(ur.animTime*1.45 + float64(maxInt0(it.Team))*math.Pi)
				off := pm.RadarOffset
				local := rl.MatrixMultiply(rl.MatrixRotateY(ang), rl.MatrixTranslate(float32(off.X), float32(off.Y), float32(off.Z)))
				rl.DrawMesh(pm.Radar, mat, rl.MatrixMultiply(local, baseMat))
			}
			return
		}

		origin, fwd, up, right := computeChassisPose(ter, it, pm)

		walkBlend := vec.Clamp(it.WalkBlend, 0, 1)
		if pm.Bipedal && partKind == sim.PartAssembled {
			stride := math.Sin(it.WalkPhase) * pm.StrideRad * walkBlend
			bob := math.Abs(math.Sin(it.WalkPhase)) * pm.BobAmp * walkBlend
			hipCenter := origin.Add(up.Scale(pm.HipOffY + bob*0.35))
			if pm.LegLeft.VertexCount > 0 {
				lf, lu, lr := tiltBasis(fwd, up, right, stride, 0)
				lOrig := hipCenter.Sub(right.Scale(pm.HipOffZ))
				rl.DrawMesh(pm.LegLeft, mat, BasisMatrix(lOrig, lf, lu, lr))
			}
			if pm.LegRight.VertexCount > 0 {
				rf, ru, rr := tiltBasis(fwd, up, right, -stride, 0)
				rOrig := hipCenter.Add(right.Scale(pm.HipOffZ))
				rl.DrawMesh(pm.LegRight, mat, BasisMatrix(rOrig, rf, ru, rr))
			}
		} else if !pm.NoTracks && pm.Track.VertexCount > 0 {
			if parts.Has(sim.MaskTrackLeft) {
				lOrig := origin.Sub(right.Scale(pm.TrackOffZ))
				rl.DrawMesh(pm.Track, mat, BasisMatrix(lOrig, fwd, up, right))
			}
			if parts.Has(sim.MaskTrackRight) {
				rOrig := origin.Add(right.Scale(pm.TrackOffZ))
				rl.DrawMesh(pm.Track, mat, BasisMatrix(rOrig, fwd, up, right))
			}
		}

		sOrig := origin
		sFwd, sUp, sRight := fwd, up, right
		if pm.StaticBuilding {
			k := BuildingShearFactor(ur.cameraPitchDeg)
			sUp = up.Add(vec.V3(0, 0, -k))
			if it.UnderConstruction {
				hScale := 0.24 + 0.76*vec.Clamp(it.BuildProgress, 0, 1)
				sUp = sUp.Scale(hScale)
			}
		} else if pm.Bipedal && partKind == sim.PartAssembled {
			bob := math.Abs(math.Sin(it.WalkPhase)) * pm.BobAmp * walkBlend
			sway := math.Cos(it.WalkPhase) * 0.06 * walkBlend
			sOrig = origin.Add(up.Scale(bob))
			sFwd, sUp, sRight = tiltBasis(fwd, up, right, 0.04*walkBlend, sway)
		} else if partKind == sim.PartAssembled && (it.SuspZ != 0 || it.SuspPitch != 0 || it.SuspRoll != 0) {
			sOrig = origin.Add(up.Scale(it.SuspZ))
			sFwd, sUp, sRight = tiltBasis(fwd, up, right, it.SuspPitch, it.SuspRoll)
		}
		hullMat := BasisMatrix(sOrig, sFwd, sUp, sRight)

		if parts.Has(sim.MaskHull) {
			if partKind == sim.PartWreckHull && pm.HullWreck.VertexCount > 0 {
				rl.DrawMesh(pm.HullWreck, mat, hullMat)
			} else if pm.HullIntact.VertexCount > 0 {
				rl.DrawMesh(pm.HullIntact, mat, hullMat)
			}
		}
		if parts.Has(sim.MaskTurret) && pm.Turret.VertexCount > 0 {
			relTur := it.TurretAngle - it.Angle
			cosT, sinT := math.Cos(relTur), math.Sin(relTur)
			tFwd := sFwd.Scale(cosT).Add(sRight.Scale(sinT)).Norm()
			tRight := sRight.Scale(cosT).Sub(sFwd.Scale(sinT)).Norm()
			turOrig := sOrig.Add(sFwd.Scale(pm.TurretOffX)).Add(sUp.Scale(pm.TurretOffY))
			rl.DrawMesh(pm.Turret, mat, BasisMatrix(turOrig, tFwd, sUp, tRight))

			if parts.Has(sim.MaskGun) && pm.Gun.VertexCount > 0 {
				stroke := pm.RecoilStroke
				if stroke <= 0 {
					stroke = 0.95
				}
				gFwd, gUp := tFwd, sUp
				if pm.GunPitch != 0 {
					cp, sp := math.Cos(pm.GunPitch), math.Sin(pm.GunPitch)
					gFwd = tFwd.Scale(cp).Add(sUp.Scale(sp)).Norm()
					gUp = sUp.Scale(cp).Sub(tFwd.Scale(sp)).Norm()
				}
				recoilLeft := it.Recoil * stroke
				gunPivot := turOrig.Add(tFwd.Scale(pm.GunOffX)).Add(sUp.Scale(pm.GunOffY))
				var gunOrig vec.Vec3
				if pm.GunPitch != 0 {
					gunOrig = gunPivot.Add(gFwd.Scale(pm.BarrelLen*0.5 - recoilLeft))
				} else {
					gunOrig = turOrig.Add(tFwd.Scale(pm.GunOffX - recoilLeft)).Add(sUp.Scale(pm.GunOffY))
				}
				rl.DrawMesh(pm.Gun, mat, BasisMatrix(gunOrig, gFwd, gUp, tRight))
				if pm.GunRight.VertexCount > 0 {
					recoilRight := it.Recoil2 * stroke
					gunRightOrig := turOrig.Add(tFwd.Scale(pm.GunOffX - recoilRight)).Add(sUp.Scale(pm.GunOffY))
					rl.DrawMesh(pm.GunRight, mat, BasisMatrix(gunRightOrig, gFwd, gUp, tRight))
				}
			}
		}

	case sim.PartTurret:
		if pm.Turret.VertexCount > 0 {
			origin, fwd, up, right := computeDebrisPose(ter, it)
			rl.DrawMesh(pm.Turret, mat, BasisMatrixScaled(origin, fwd, up, right, scale))
			if parts.Has(sim.MaskGun) && pm.Gun.VertexCount > 0 {
				gunOrig := origin.Add(fwd.Scale(pm.GunOffX * scale)).Add(up.Scale(pm.GunOffY * scale))
				rl.DrawMesh(pm.Gun, mat, BasisMatrixScaled(gunOrig, fwd, up, right, scale))
			}
		}

	case sim.PartTrackLeft, sim.PartTrackRight:
		if pm.Track.VertexCount > 0 {
			origin, fwd, up, right := computeDebrisPose(ter, it)
			rl.DrawMesh(pm.Track, mat, BasisMatrixScaled(origin, fwd, up, right, scale))
		}

	case sim.PartGun:
		if pm.Gun.VertexCount > 0 {
			origin, fwd, up, right := computeDebrisPose(ter, it)
			rl.DrawMesh(pm.Gun, mat, BasisMatrixScaled(origin, fwd, up, right, scale))
		}

	case sim.PartHullFront:
		if pm.HullFront.VertexCount > 0 {
			origin, fwd, up, right := computeDebrisPose(ter, it)
			rl.DrawMesh(pm.HullFront, mat, BasisMatrixScaled(origin, fwd, up, right, scale))
		}

	case sim.PartHullRear:
		if pm.HullRear.VertexCount > 0 {
			origin, fwd, up, right := computeDebrisPose(ter, it)
			rl.DrawMesh(pm.HullRear, mat, BasisMatrixScaled(origin, fwd, up, right, scale))
		}

	case sim.PartTurretChunk:
		if pm.TurretChunk.VertexCount > 0 {
			origin, fwd, up, right := computeDebrisPose(ter, it)
			rl.DrawMesh(pm.TurretChunk, mat, BasisMatrixScaled(origin, fwd, up, right, scale))
		}

	case sim.PartTrackSegment:
		if pm.TrackSegment.VertexCount > 0 {
			origin, fwd, up, right := computeDebrisPose(ter, it)
			rl.DrawMesh(pm.TrackSegment, mat, BasisMatrixScaled(origin, fwd, up, right, scale))
		}

	case sim.PartScrapA, sim.PartScrapB, sim.PartScrapC:
		if scrap := ur.meshes["scrap_debris"]; scrap != nil {
			idx := int(partKind - sim.PartScrapA)
			if idx >= 0 && idx < 3 && scrap.Variants[idx].VertexCount > 0 {
				origin, fwd, up, right := computeDebrisPose(ter, it)
				s := scale * math.Max(0.75, it.Radius*2.2)
				rl.DrawMesh(scrap.Variants[idx], mat, BasisMatrixScaled(origin, fwd, up, right, s))
			}
		}

	case sim.PartRockOutcrop:
		if rock := ur.meshes["rock"]; rock != nil {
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
			v := it.ShapeVariant % models.NumRockVariants
			ax, az := 1.0, 1.0
			switch v {
			case 0:
				ax, az = 1.06, 0.94
			case 1:
				ax, az = 0.95, 1.04
			case 2:
				ax, az = 1.10, 0.90
			case 3:
				ax, az = 1.14, 0.88
			case 5:
				ax, az = 0.94, 1.06
			}
			origin := vec.V3(it.Pos.X, th, it.Pos.Y)
			rl.DrawMesh(rock.Variants[v], mat, BasisMatrixScaled3(origin, fwd, up, right, r*ax, h, r*az))
		}

	case sim.PartBoulder, sim.PartRockMedium:
		if rock := ur.meshes["rock"]; rock != nil {
			origin, fwd, up, right := computeDebrisPose(ter, it)
			r := math.Max(0.55, it.Radius) * scale
			h := it.Height * scale
			if h <= 0.1 {
				h = r * 1.08
			}
			cY := 0.44 * h
			drawOrigin := origin.Add(vec.V3(0, cY, 0)).Sub(up.Scale(cY))
			v := it.ShapeVariant % models.NumRockVariants
			rl.DrawMesh(rock.Variants[v], mat, BasisMatrixScaled3(drawOrigin, fwd, up, right, r, h, r))
		}

	case sim.PartRockShard:
		if rock := ur.meshes["rock"]; rock != nil && rock.HullIntact.VertexCount > 0 {
			origin, fwd, up, right := computeDebrisPose(ter, it)
			r := math.Max(0.35, it.Radius) * scale
			h := it.Height * scale
			if h <= 0.1 {
				h = r * 0.85
			}
			cY := 0.28 * h
			drawOrigin := origin.Add(vec.V3(0, cY, 0)).Sub(up.Scale(cY))
			rl.DrawMesh(rock.HullIntact, mat, BasisMatrixScaled3(drawOrigin, fwd, up, right, r, h, r))
		}

	case sim.PartBuilding, sim.PartRuin, sim.PartFoundation:
		key := "building"
		minH := 2.5
		embed := 0.30
		useShear := true
		switch partKind {
		case sim.PartRuin:
			key = "ruin"
			minH = 2.0
		case sim.PartFoundation:
			key = "foundation"
			minH = 0.6
			embed = 0.16
			useShear = false
		}
		if om := ur.meshes[key]; om != nil {
			mesh := om.Variants[it.ShapeVariant%models.NumBuildingArchetypes]
			if mesh.VertexCount == 0 {
				mesh = om.HullIntact
			}
			if mesh.VertexCount > 0 {
				hx := math.Max(1.0, it.HalfExtents.X) * scale
				hz := math.Max(1.0, it.HalfExtents.Y) * scale
				h := math.Max(minH, it.Height) * scale
				fwd2 := vec.FromAngle(it.Angle)
				right2 := fwd2.Perp()
				th := it.Z
				if ter != nil {
					th = meshSurfaceHeightAt(ter, it.Pos.X, it.Pos.Y)
					for _, sgn := range [4][2]float64{{-0.85, -0.85}, {0.85, -0.85}, {0.85, 0.85}, {-0.85, 0.85}} {
						cp := it.Pos.Add(fwd2.Scale(sgn[0] * hx)).Add(right2.Scale(sgn[1] * hz))
						if ch := meshSurfaceHeightAt(ter, cp.X, cp.Y); ch < th {
							th = ch
						}
					}
				}
				fwd := vec.V3(fwd2.X, 0, fwd2.Y)
				up := vec.V3(0, 1, 0)
				if useShear {
					up.Z = -BuildingShearFactor(ur.cameraPitchDeg)
				}
				right := vec.V3(right2.X, 0, right2.Y)
				origin := vec.V3(it.Pos.X, th-embed, it.Pos.Y)
				rl.DrawMesh(mesh, mat, BasisMatrixScaled3(origin, fwd, up, right, hx*2.0, h+embed, hz*2.0))
			}
		}

	case sim.PartBush:
		if bush := ur.meshes["bush"]; bush != nil {
			mesh := bush.Variants[it.ShapeVariant%models.NumBushVariants]
			if mesh.VertexCount == 0 {
				mesh = bush.HullIntact
			}
			if mesh.VertexCount > 0 {
				r := math.Max(0.8, it.Radius) * scale
				h := it.Height * scale
				if h <= 0.2 {
					h = 1.6 * scale
				}
				th := it.Z
				if ter != nil {
					th = meshSurfaceHeightAt(ter, it.Pos.X, it.Pos.Y)
				}
				fwd2 := vec.FromAngle(it.Angle)
				right2 := fwd2.Perp()
				sway := math.Sin(ur.animTime*1.9+float64(it.ID)*1.1) * 0.035
				fwd := vec.V3(fwd2.X, 0, fwd2.Y)
				up := vec.V3(sway, 1.0, sway*0.6)
				right := vec.V3(right2.X, 0, right2.Y)
				origin := vec.V3(it.Pos.X, th-0.06, it.Pos.Y)
				rl.DrawMesh(mesh, mat, BasisMatrixScaled3(origin, fwd, up, right, r*2.15, h, r*2.15))
			}
		}

	case sim.PartReeds:
		if reeds := ur.meshes["reeds"]; reeds != nil {
			mesh := reeds.Variants[it.ShapeVariant%models.NumReedVariants]
			if mesh.VertexCount == 0 {
				mesh = reeds.HullIntact
			}
			if mesh.VertexCount > 0 {
				r := math.Max(0.8, it.Radius) * scale
				h := it.Height * scale
				if h <= 0.2 {
					h = 2.2 * scale
				}
				th := it.Z
				if ter != nil {
					th = meshSurfaceHeightAt(ter, it.Pos.X, it.Pos.Y)
				}
				fwd2 := vec.FromAngle(it.Angle)
				right2 := fwd2.Perp()
				sway := math.Sin(ur.animTime*2.3+float64(it.ID)*1.3) * 0.055
				fwd := vec.V3(fwd2.X, 0, fwd2.Y)
				up := vec.V3(sway, 1.0, sway*0.7)
				right := vec.V3(right2.X, 0, right2.Y)
				origin := vec.V3(it.Pos.X, th-0.04, it.Pos.Y)
				rl.DrawMesh(mesh, mat, BasisMatrixScaled3(origin, fwd, up, right, r*2.0, h, r*2.0))
			}
		}

	case sim.PartTree:
		if tree := ur.meshes["tree"]; tree != nil {
			mesh := tree.Variants[it.ShapeVariant%models.NumTreeVariants]
			if mesh.VertexCount == 0 {
				mesh = tree.HullIntact
			}
			if mesh.VertexCount > 0 {
				canopyXZ := math.Max(4.2, it.Radius*6.8) * scale
				h := it.Height * scale
				if h <= 0.5 {
					h = 10.0 * scale
				}
				th := it.Z
				if ter != nil {
					th = meshSurfaceHeightAt(ter, it.Pos.X, it.Pos.Y)
				}
				fwd2 := vec.FromAngle(it.Angle)
				right2 := fwd2.Perp()
				sway := math.Sin(ur.animTime*1.3+float64(it.ID)*0.7) * 0.025
				fwd := vec.V3(fwd2.X, 0, fwd2.Y)
				up := vec.V3(sway, 1.0, sway*0.5)
				right := vec.V3(right2.X, 0, right2.Y)
				origin := vec.V3(it.Pos.X, th, it.Pos.Y)
				rl.DrawMesh(mesh, mat, BasisMatrixScaled3(origin, fwd, up, right, canopyXZ, h, canopyXZ))
			}
		}

	case sim.PartTreeFallen:
		if tree := ur.meshes["tree"]; tree != nil {
			canopyXZ := math.Max(4.2, it.Radius*6.8) * scale
			h := it.Height * scale
			if h <= 0.5 {
				h = 10.0 * scale
			}
			th := it.Z
			if ter != nil {
				th = meshSurfaceHeightAt(ter, it.Pos.X, it.Pos.Y)
			}
			fwd2 := vec.FromAngle(it.Angle)
			right2 := fwd2.Perp()
			fwd := vec.V3(fwd2.X, 0, fwd2.Y)
			up0 := vec.V3(0, 1, 0)
			right := vec.V3(right2.X, 0, right2.Y)
			stumpOrig := vec.V3(it.Pos.X, th, it.Pos.Y)
			if tree.HullWreck.VertexCount > 0 {
				rl.DrawMesh(tree.HullWreck, mat, BasisMatrixScaled3(stumpOrig, fwd, up0, right, canopyXZ, h, canopyXZ))
			}
			mesh := tree.Variants[it.ShapeVariant%models.NumTreeVariants]
			if mesh.VertexCount == 0 {
				mesh = tree.HullIntact
			}
			if mesh.VertexCount > 0 {
				tip := vec.Smoothstep(0.0, 1.0, vec.Clamp(it.FallProgress, 0.0, 1.0))
				theta := tip * (math.Pi * 0.5 * 0.96)
				ct, st := math.Cos(theta), math.Sin(theta)
				// Rotate (fwd, up0) around right so local +Y (tree height) tips cleanly along +fwd (fall direction).
				uTip := up0.Scale(ct).Add(fwd.Scale(st))
				fTip := fwd.Scale(ct).Sub(up0.Scale(st))
				hingeY := th + 0.08*h*(1.0-0.5*st) + 0.12*canopyXZ*st
				hinge := vec.V3(it.Pos.X, hingeY, it.Pos.Y).Add(fwd.Scale(0.14 * canopyXZ * st))
				rl.DrawMesh(mesh, mat, BasisMatrixScaled3(hinge, fTip, uTip, right, canopyXZ, h, canopyXZ))
			}
		}

	case sim.PartFuelTank, sim.PartRadioMast:
		key := "fuel_tank"
		numV := models.NumFuelTankVariants
		if partKind == sim.PartRadioMast {
			key = "radio_mast"
			numV = models.NumRadioMastVariants
		}
		if om := ur.meshes[key]; om != nil {
			mesh := om.Variants[int(it.ShapeVariant)%numV]
			if mesh.VertexCount == 0 {
				mesh = om.HullIntact
			}
			if mesh.VertexCount > 0 {
				r := math.Max(1.0, it.Radius) * scale
				h := it.Height * scale
				if h <= 0.2 {
					h = 5.8 * scale
				}
				th := it.Z
				if ter != nil {
					th = meshSurfaceHeightAt(ter, it.Pos.X, it.Pos.Y)
				}
				fwd2 := vec.FromAngle(it.Angle)
				right2 := fwd2.Perp()
				fwd := vec.V3(fwd2.X, 0, fwd2.Y)
				up := vec.V3(0, 1, -BuildingShearFactor(ur.cameraPitchDeg))
				right := vec.V3(right2.X, 0, right2.Y)
				origin := vec.V3(it.Pos.X, th-0.14, it.Pos.Y)
				rl.DrawMesh(mesh, mat, BasisMatrixScaled3(origin, fwd, up, right, r*2.05, h+0.14, r*2.05))
			}
		}

	case sim.PartCargoProp:
		if om := ur.meshes["cargo_prop"]; om != nil {
			mesh := om.Variants[int(it.ShapeVariant)%models.NumCargoPropVariants]
			if mesh.VertexCount == 0 {
				mesh = om.HullIntact
			}
			if mesh.VertexCount > 0 {
				hx := math.Max(0.8, it.HalfExtents.X) * scale
				hz := math.Max(0.6, it.HalfExtents.Y) * scale
				h := it.Height * scale
				if h <= 0.2 {
					h = 2.6 * scale
				}
				fwd2 := vec.FromAngle(it.Angle)
				right2 := fwd2.Perp()
				th := it.Z
				if ter != nil {
					th = meshSurfaceHeightAt(ter, it.Pos.X, it.Pos.Y)
					for _, sgn := range [2]float64{-0.80, 0.80} {
						cp := it.Pos.Add(fwd2.Scale(sgn * hx))
						if ch := meshSurfaceHeightAt(ter, cp.X, cp.Y); ch < th {
							th = ch
						}
					}
				}
				fwd := vec.V3(fwd2.X, 0, fwd2.Y)
				up := vec.V3(0, 1, 0)
				if h >= 2.2 {
					up.Z = -BuildingShearFactor(ur.cameraPitchDeg) * 0.6
				}
				right := vec.V3(right2.X, 0, right2.Y)
				origin := vec.V3(it.Pos.X, th-0.10, it.Pos.Y)
				rl.DrawMesh(mesh, mat, BasisMatrixScaled3(origin, fwd, up, right, hx*2.0, h+0.10, hz*2.0))
			}
		}

	case sim.PartWall, sim.PartFence:
		key := "wall"
		embed := 0.22
		useShear := true
		if partKind == sim.PartFence {
			key = "fence"
			embed = 0.08
			useShear = false
		}
		if om := ur.meshes[key]; om != nil && om.HullIntact.VertexCount > 0 {
			hx := math.Max(0.45, it.HalfExtents.X) * scale
			hz := math.Max(0.25, it.HalfExtents.Y) * scale
			h := it.Height * scale
			if h <= 0.1 {
				if partKind == sim.PartWall {
					h = 4.5 * scale
				} else {
					h = 1.2 * scale
				}
			}
			fwd2 := vec.FromAngle(it.Angle)
			right2 := fwd2.Perp()
			th := it.Z
			if ter != nil {
				th = meshSurfaceHeightAt(ter, it.Pos.X, it.Pos.Y)
				for _, sgn := range [2]float64{-0.85, 0.85} {
					cp := it.Pos.Add(fwd2.Scale(sgn * hx))
					if ch := meshSurfaceHeightAt(ter, cp.X, cp.Y); ch < th {
						th = ch
					}
				}
			}
			fwd := vec.V3(fwd2.X, 0, fwd2.Y)
			up := vec.V3(0, 1, 0)
			if useShear {
				up.Z = -BuildingShearFactor(ur.cameraPitchDeg)
			}
			right := vec.V3(right2.X, 0, right2.Y)
			origin := vec.V3(it.Pos.X, th-embed, it.Pos.Y)
			rl.DrawMesh(om.HullIntact, mat, BasisMatrixScaled3(origin, fwd, up, right, hx*2.0, h+embed, hz*2.0))
		}

	case sim.PartTankTrap:
		if trap := ur.meshes["tank_trap"]; trap != nil {
			mesh := trap.Variants[it.ShapeVariant%3]
			if mesh.VertexCount == 0 {
				mesh = trap.HullIntact
			}
			if mesh.VertexCount > 0 {
				r := math.Max(0.55, it.Radius) * scale
				h := it.Height * scale
				if h <= 0.1 {
					h = 1.4 * scale
				}
				th := it.Z
				if ter != nil {
					th = meshSurfaceHeightAt(ter, it.Pos.X, it.Pos.Y)
				}
				fwd2 := vec.FromAngle(it.Angle)
				right2 := fwd2.Perp()
				fwd := vec.V3(fwd2.X, 0, fwd2.Y)
				up := vec.V3(0, 1, 0)
				right := vec.V3(right2.X, 0, right2.Y)
				origin := vec.V3(it.Pos.X, th, it.Pos.Y)
				rl.DrawMesh(mesh, mat, BasisMatrixScaled3(origin, fwd, up, right, r*2.1, h, r*2.1))
			}
		}
	}
}

func maxInt0(v int) int {
	if v < 0 {
		return 0
	}
	return v
}

func computeChassisPose(ter *terrain.Terrain, it *UnitRenderItem, pm *models.ModelMeshes) (origin, fwd, up, right vec.Vec3) {
	hullLen := math.Max(2.0, pm.HullLen)
	hullW := math.Max(1.4, pm.HullW)
	halfL := hullLen * 0.52
	halfW := hullW*0.5 + pm.TrackW*0.95

	fwd2 := vec.FromAngle(it.Angle)
	right2 := fwd2.Perp()
	if ter == nil {
		fwd, up, right = eulerBasis(fwd2, right2, 0, 0)
		return vec.V3(it.Pos.X, it.Z, it.Pos.Y), fwd, up, right
	}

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
	pitch := it.Pitch
	roll := it.Roll
	if !it.Airborne && ter != nil {
		r := math.Max(0.5, it.Radius*0.8)
		zF := meshSurfaceHeightAt(ter, it.Pos.X+fwd2.X*r, it.Pos.Y+fwd2.Y*r)
		zB := meshSurfaceHeightAt(ter, it.Pos.X-fwd2.X*r, it.Pos.Y-fwd2.Y*r)
		zL := meshSurfaceHeightAt(ter, it.Pos.X-right2.X*r, it.Pos.Y-right2.Y*r)
		zR := meshSurfaceHeightAt(ter, it.Pos.X+right2.X*r, it.Pos.Y+right2.Y*r)
		pitch += vec.Clamp(math.Atan2(zF-zB, 2.0*r), -0.45, 0.45)
		roll += vec.Clamp(math.Atan2(zL-zR, 2.0*r), -0.45, 0.45)
	}
	fwd, up, right = eulerBasisFull(fwd2, right2, pitch, roll)
	th := it.Z
	if ter != nil {
		th = meshSurfaceHeightAt(ter, it.Pos.X, it.Pos.Y)
	}
	y := it.Z
	if !it.Airborne && y < th+0.02 {
		y = th + 0.02
	}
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

func eulerBasisFull(fwd2, right2 vec.Vec2, pitch, roll float64) (fwd, up, right vec.Vec3) {
	x0 := vec.V3(fwd2.X, 0, fwd2.Y)
	y0 := vec.V3(0, 1, 0)
	z0 := vec.V3(right2.X, 0, right2.Y)
	cp, sp := math.Cos(pitch), math.Sin(pitch)
	x1 := x0.Scale(cp).Add(y0.Scale(sp))
	y1 := y0.Scale(cp).Sub(x0.Scale(sp))
	cr, sr := math.Cos(roll), math.Sin(roll)
	right = z0.Scale(cr).Sub(y1.Scale(sr)).Norm()
	up = y1.Scale(cr).Add(z0.Scale(sr)).Norm()
	fwd = x1.Norm()
	return fwd, up, right
}

func meshSurfaceHeightAt(ter *terrain.Terrain, wx, wz float64) float64 {
	if ter == nil {
		return 0
	}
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
	var h float64
	if tx+tz <= 1.0 {
		h = h00 + tx*(h10-h00) + tz*(h01-h00)
	} else {
		h = h11 + (1.0-tx)*(h01-h11) + (1.0-tz)*(h10-h11)
	}
	if len(ter.Bridges) > 0 {
		if deckZ, _, _, _, ok := ter.BridgeDeckAt(wx, wz); ok && deckZ > h {
			return deckZ
		}
	}
	return h
}
