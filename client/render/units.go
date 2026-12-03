package render

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// UnitKind Visual archetype for procedural low-poly tank/wreck rendering.
type UnitKind uint8

const (
	UnitLightTank UnitKind = iota
	UnitMediumTank
	UnitHeavyTank
	UnitWreckLight
	UnitWreckMedium
	UnitWreckHeavy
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

// DrawUnits renders procedural flat-shaded low-poly 3D tanks and wrecks, each casting an
// altitude-offset blob shadow onto the terrain so airborne bodies read unmistakably from 90° above.
func DrawUnits(ter *terrain.Terrain, items []UnitRenderItem, minX, minY, maxX, maxY float64) {
	// Sun vector in raylib Y-up coordinates (key light from north-west: -X, +Y, -Z)
	sun := vec.V3(-0.65, 0.52, -0.55).Norm()

	for i := range items {
		it := &items[i]
		if it.Pos.X+it.Radius*2 < minX || it.Pos.X-it.Radius*2 > maxX ||
			it.Pos.Y+it.Radius*2 < minY || it.Pos.Y-it.Radius*2 > maxY {
			continue
		}

		groundZ := ter.HeightAt(it.Pos.X, it.Pos.Y)
		if groundZ < ter.WaterLevel && !it.Airborne && it.Z >= ter.WaterLevel-0.2 {
			groundZ = ter.WaterLevel
		}
		alt := math.Max(0, it.Z-groundZ)

		// 1. Blob shadow on terrain, offset away from NW sun (+X, +Z) in proportion to altitude!
		shadowX := it.Pos.X + 0.5 + alt*0.78
		shadowY := it.Pos.Y + 0.45 + alt*0.66
		shadowGround := math.Max(ter.HeightAt(shadowX, shadowY), ter.WaterLevel)
		shadowAlpha := uint8(vec.Clamp(135.0-alt*3.5, 45, 135))
		shadowRadius := float32(it.Radius * (1.05 + math.Min(0.25, alt*0.015)))
		rl.DrawCylinder(
			rl.NewVector3(float32(shadowX), float32(shadowGround)+0.12, float32(shadowY)),
			shadowRadius, shadowRadius, 0.08, 12,
			rl.NewColor(12, 16, 20, shadowAlpha),
		)

		// 2. Build local-to-world basis aligned to hull heading and (when grounded) terrain normal
		fwd2 := vec.FromAngle(it.Angle)
		right2 := fwd2.Perp() // points starboard (+Y when Angle=0)

		var up, fwd, right vec.Vec3
		if it.Airborne {
			// Pitch gently with vertical velocity (nose up on launch, nose down while falling)
			// instead of snapping stiffly flat.
			pitch := vec.Clamp(it.VZ*0.028, -0.45, 0.35)
			cp, sp := math.Cos(pitch), math.Sin(pitch)
			fwd = vec.V3(fwd2.X*cp, sp, fwd2.Y*cp).Norm()
			right = vec.V3(right2.X, 0, right2.Y).Norm()
			up = fwd.Cross(right).Norm()
			if up.Y < 0 {
				up = up.Scale(-1)
			}
		} else {
			tn := ter.NormalAt(it.Pos.X, it.Pos.Y)
			// Clamp visual terrain tilt to ~26 degrees so hulls never twist vertically into cliff walls.
			const maxHoriz = 0.44
			horiz := math.Hypot(tn.X, tn.Y)
			nx, ny, nz := tn.X, tn.Y, tn.Z
			if horiz > maxHoriz {
				scale := maxHoriz / horiz
				nx *= scale
				ny *= scale
				nz = math.Sqrt(math.Max(0.1, 1.0-maxHoriz*maxHoriz))
			}
			// Convert sim normal (X, Y, Z_up) -> raylib (X, Z_up, Y)
			up = vec.V3(nx, nz, ny).Norm()
			rawFwd := vec.V3(fwd2.X, 0, fwd2.Y)
			fwd = rawFwd.Sub(up.Scale(rawFwd.Dot(up))).Norm()
			right = up.Cross(fwd).Norm()
			if right.X*right2.X+right.Z*right2.Y < 0 {
				right = right.Scale(-1)
			}
		}

		origin := vec.V3(it.Pos.X, it.Z, it.Pos.Y)
		drawTankMesh(origin, fwd, up, right, it, sun)
	}
}

func drawTankMesh(origin, fwd, up, right vec.Vec3, it *UnitRenderItem, sun vec.Vec3) {
	isWreck := it.Kind == UnitWreckLight || it.Kind == UnitWreckMedium || it.Kind == UnitWreckHeavy

	var hullLen, hullW, hullH, trackW, turR, barrelLen, barrelW float64
	switch it.Kind {
	case UnitLightTank, UnitWreckLight:
		hullLen, hullW, hullH = 2.7, 1.9, 0.85
		trackW = 0.42
		turR, barrelLen, barrelW = 0.68, 1.8, 0.18
	case UnitMediumTank, UnitWreckMedium:
		hullLen, hullW, hullH = 3.7, 2.6, 1.10
		trackW = 0.56
		turR, barrelLen, barrelW = 0.95, 2.6, 0.24
	case UnitHeavyTank, UnitWreckHeavy:
		hullLen, hullW, hullH = 5.5, 4.1, 1.45
		trackW = 0.85
		turR, barrelLen, barrelW = 1.45, 3.8, 0.34
	}

	var hullRGB, accentRGB, trackRGB [3]float64
	if isWreck {
		hullRGB = [3]float64{62, 58, 54}
		accentRGB = [3]float64{82, 64, 52}
		trackRGB = [3]float64{38, 36, 34}
	} else {
		trackRGB = [3]float64{46, 48, 52}
		if it.Team == 0 {
			hullRGB = [3]float64{72, 134, 214}
			accentRGB = [3]float64{110, 182, 255}
		} else if it.Team == 1 {
			hullRGB = [3]float64{212, 74, 68}
			accentRGB = [3]float64{252, 118, 104}
		} else {
			hullRGB = [3]float64{164, 158, 128}
			accentRGB = [3]float64{208, 198, 146}
		}
	}

	// Left & right caterpillar tracks
	trackOff := hullW*0.5 + trackW*0.32
	drawOrientedBox(origin, fwd, up, right, 0, hullH*0.36, -trackOff, hullLen*1.04, hullH*0.72, trackW, sun, trackRGB)
	drawOrientedBox(origin, fwd, up, right, 0, hullH*0.36, +trackOff, hullLen*1.04, hullH*0.72, trackW, sun, trackRGB)

	// Main armored hull body
	drawOrientedBox(origin, fwd, up, right, 0, hullH*0.58, 0, hullLen, hullH*0.82, hullW, sun, hullRGB)
	// Team-colored upper deck / glacis stripe
	drawOrientedBox(origin, fwd, up, right, -hullLen*0.08, hullH*1.02, 0, hullLen*0.68, hullH*0.18, hullW*0.76, sun, accentRGB)

	if isWreck {
		// Dark scorched turret-ring crater on wrecks
		drawOrientedBox(origin, fwd, up, right, 0, hullH*1.08, 0, turR*1.1, 0.14, turR*1.1, sun, trackRGB)
		return
	}

	// Turret basis (rotates independently around 'up' by TurretAngle - Angle)
	relTur := it.TurretAngle - it.Angle
	cosT, sinT := math.Cos(relTur), math.Sin(relTur)
	tFwd := fwd.Scale(cosT).Add(right.Scale(sinT)).Norm()
	tRight := right.Scale(cosT).Sub(fwd.Scale(sinT)).Norm()

	turBase := origin.Add(up.Scale(hullH * 1.05))
	turH := hullH * 0.58
	drawOrientedBox(turBase, tFwd, up, tRight, 0, turH*0.5, 0, turR*1.75, turH, turR*1.55, sun, accentRGB)
	// Gun barrel ( twin barrels on heavy tank for immediate silhouette distinction! )
	if it.Kind == UnitHeavyTank {
		drawOrientedBox(turBase, tFwd, up, tRight, turR*0.8+barrelLen*0.45, turH*0.52, -0.36, barrelLen, barrelW, barrelW, sun, trackRGB)
		drawOrientedBox(turBase, tFwd, up, tRight, turR*0.8+barrelLen*0.45, turH*0.52, +0.36, barrelLen, barrelW, barrelW, sun, trackRGB)
	} else {
		drawOrientedBox(turBase, tFwd, up, tRight, turR*0.75+barrelLen*0.45, turH*0.52, 0, barrelLen, barrelW, barrelW, sun, trackRGB)
	}
}

// drawOrientedBox draws a flat-shaded 3D box centred at origin + fwd*ox + up*oy + right*oz
// with full lengths (lx, ly, lz) along (fwd, up, right).
func drawOrientedBox(origin, fwd, up, right vec.Vec3, ox, oy, oz, lx, ly, lz float64, sun vec.Vec3, rgb [3]float64) {
	c := origin.Add(fwd.Scale(ox)).Add(up.Scale(oy)).Add(right.Scale(oz))
	hx := fwd.Scale(lx * 0.5)
	hy := up.Scale(ly * 0.5)
	hz := right.Scale(lz * 0.5)

	toRL := func(v vec.Vec3) rl.Vector3 {
		return rl.NewVector3(float32(v.X), float32(v.Y), float32(v.Z))
	}
	faceColor := func(normal vec.Vec3) rl.Color {
		ndotl := math.Max(0, normal.Dot(sun))
		s := 0.50 + 0.58*ndotl
		return rl.NewColor(clampByte(rgb[0]*s), clampByte(rgb[1]*s), clampByte(rgb[2]*s), 255)
	}

	// 8 corners: sX in {-1,+1}, sY in {-1,+1}, sZ in {-1,+1}
	p000 := toRL(c.Sub(hx).Sub(hy).Sub(hz))
	p001 := toRL(c.Sub(hx).Sub(hy).Add(hz))
	p010 := toRL(c.Sub(hx).Add(hy).Sub(hz))
	p011 := toRL(c.Sub(hx).Add(hy).Add(hz))
	p100 := toRL(c.Add(hx).Sub(hy).Sub(hz))
	p101 := toRL(c.Add(hx).Sub(hy).Add(hz))
	p110 := toRL(c.Add(hx).Add(hy).Sub(hz))
	p111 := toRL(c.Add(hx).Add(hy).Add(hz))

	// Note: (fwd, up, right) is left-handed because right = starboard (+Z when fwd = +X, up = +Y):
	// fwd x up = (1,0,0) x (0,1,0) = (0,0,1) = +right, so up x right = -fwd!
	// Draw both windings or exact outward CCW triangles:
	quad := func(a, b, d, e rl.Vector3, col rl.Color) {
		rl.DrawTriangle3D(a, b, d, col)
		rl.DrawTriangle3D(a, d, e, col)
	}

	// Top (+up): viewed from +up, +fwd is right, +right is down -> CCW is p010 -> p011 -> p111 -> p110
	quad(p010, p011, p111, p110, faceColor(up))
	// Front (+fwd): viewed from +fwd, +up is up, +right is left -> CCW is p100 -> p110 -> p111 -> p101
	quad(p100, p110, p111, p101, faceColor(fwd))
	// Rear (-fwd): CCW is p001 -> p011 -> p010 -> p000
	quad(p001, p011, p010, p000, faceColor(fwd.Scale(-1)))
	// Starboard (+right): CCW is p101 -> p111 -> p011 -> p001
	quad(p101, p111, p011, p001, faceColor(right))
	// Port (-right): CCW is p000 -> p010 -> p110 -> p100
	quad(p000, p010, p110, p100, faceColor(right.Scale(-1)))
}
