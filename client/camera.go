package client

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// Camera manages the north-up orthographic RTS camera (adjustable pitch 60..80 deg) and world picking.
type Camera struct {
	X, Y           float64 // look-at point in sim world units (X east, Y south)
	OrthoHeight    float64 // visible world height in units (smaller = zoomed in)
	PitchDeg       float64 // 60..80 supported (default 70)
	TargetPitchDeg float64 // smooth pitch target when cycling presets
	MinZoom        float64
	MaxZoom        float64
	MapW, MapH     float64
}

const (
	MinCameraPitchDeg = 60.0
	MaxCameraPitchDeg = 80.0
)

// NewCamera constructs a camera centred on the map at a sensible default zoom.
func NewCamera(mapW, mapH int, pitchDeg float64) *Camera {
	if pitchDeg < MinCameraPitchDeg || pitchDeg > MaxCameraPitchDeg {
		pitchDeg = 70.0
	}
	fw, fh := float64(mapW), float64(mapH)
	// Default zoom shows ~180-220 world units vertically (or whole map if smaller than 200).
	defaultZoom := math.Min(math.Max(fw, fh), 210.0)
	if fh < defaultZoom {
		defaultZoom = fh * 1.05
	}
	maxZoom := math.Max(fw, fh) * 1.15
	if maxZoom < 140 {
		maxZoom = 140
	}
	return &Camera{
		X:              fw * 0.5,
		Y:              fh * 0.5,
		OrthoHeight:    defaultZoom,
		PitchDeg:       pitchDeg,
		TargetPitchDeg: pitchDeg,
		MinZoom:        36.0,
		MaxZoom:        maxZoom,
		MapW:           fw,
		MapH:           fh,
	}
}

// DefaultHQCameraPos returns the initial camera focus for the given player's HQ,
// nudged slightly inward toward the map center. It matches by HQ.Player rather than
// assuming slice index 0 belongs to player 0, falling back to HQs[0] only if needed.
func DefaultHQCameraPos(ter *terrain.Terrain, player int) (vec.Vec2, bool) {
	if ter == nil || len(ter.Meta.HQs) == 0 {
		return vec.Vec2{}, false
	}
	hqPos := ter.Meta.HQs[0].Pos
	for _, hq := range ter.Meta.HQs {
		if hq.Player == player {
			hqPos = hq.Pos
			break
		}
	}
	inwardX := float64(ter.Width)*0.5 - hqPos.X
	inwardY := float64(ter.Height)*0.5 - hqPos.Y
	if d := math.Hypot(inwardX, inwardY); d > 1.0 {
		inwardX = inwardX / d * 14.0
		inwardY = inwardY / d * 14.0
	} else {
		inwardX, inwardY = 14.0, 0
	}
	return vec.V2(hqPos.X+inwardX, hqPos.Y+inwardY), true
}

// Clamp keeps camera target inside map bounds, zoom in [MinZoom, MaxZoom], and pitch in [60, 80].
func (c *Camera) Clamp() {
	c.OrthoHeight = vec.Clamp(c.OrthoHeight, c.MinZoom, c.MaxZoom)
	c.PitchDeg = vec.Clamp(c.PitchDeg, MinCameraPitchDeg, MaxCameraPitchDeg)
	c.TargetPitchDeg = vec.Clamp(c.TargetPitchDeg, MinCameraPitchDeg, MaxCameraPitchDeg)
	c.X = vec.Clamp(c.X, 0, c.MapW)
	c.Y = vec.Clamp(c.Y, 0, c.MapH)
}

// StepPitch smoothly interpolates PitchDeg toward TargetPitchDeg.
func (c *Camera) StepPitch(dt float64) {
	if math.Abs(c.TargetPitchDeg-c.PitchDeg) < 0.05 {
		c.PitchDeg = c.TargetPitchDeg
		return
	}
	alpha := 1.0 - math.Exp(-12.0*dt)
	c.PitchDeg = vec.Lerp(c.PitchDeg, c.TargetPitchDeg, alpha)
	c.Clamp()
}

// CyclePitch steps TargetPitchDeg through crisp presets: 70 -> 60 -> 80 -> 70.
func (c *Camera) CyclePitch() {
	presets := []float64{70.0, 60.0, 80.0}
	cur := c.TargetPitchDeg
	bestIdx := 0
	bestDiff := 1e9
	for i, p := range presets {
		if d := math.Abs(cur - p); d < bestDiff {
			bestDiff = d
			bestIdx = i
		}
	}
	c.TargetPitchDeg = presets[(bestIdx+1)%len(presets)]
}

func (c *Camera) camDist() float64 {
	return math.Max(160.0, c.OrthoHeight*0.95)
}

// Pan shifts the camera target in world units.
func (c *Camera) Pan(dx, dy float64) {
	c.X += dx
	c.Y += dy
	c.Clamp()
}

// ZoomAt scales the orthographic view around the normalized viewport point (nx, ny) in [0,1]x[0,1].
func (c *Camera) ZoomAt(factor, nx, ny, aspect float64) {
	oldH := c.OrthoHeight
	oldW := oldH * aspect
	newH := vec.Clamp(oldH*factor, c.MinZoom, c.MaxZoom)
	newW := newH * aspect

	sinP := math.Max(0.5, math.Sin(c.PitchDeg*math.Pi/180.0))
	// Keep the ground point under (nx, ny) stationary as zoom changes (accounting for pitch foreshortening).
	c.X += (nx - 0.5) * (oldW - newW)
	c.Y += (ny - 0.5) * (oldH - newH) / sinP
	c.OrthoHeight = newH
	c.Clamp()
}

// RaylibCamera returns the raylib Camera3D (mapping sim X->X, Z->Y up, Y->Z south).
func (c *Camera) RaylibCamera() rl.Camera3D {
	camDist := c.camDist()
	pitchRad := c.PitchDeg * math.Pi / 180.0
	elev := camDist * math.Sin(pitchRad)
	southOffset := camDist * math.Cos(pitchRad)

	up := rl.NewVector3(0, 1, 0)
	if c.PitchDeg >= 89.5 {
		up = rl.NewVector3(0, 0, -1) // Straight-down singularity guard: North (-Z) is screen up
	}

	return rl.Camera3D{
		Position:   rl.NewVector3(float32(c.X), float32(elev), float32(c.Y+southOffset)),
		Target:     rl.NewVector3(float32(c.X), 0, float32(c.Y)),
		Up:         up,
		Fovy:       float32(c.OrthoHeight),
		Projection: rl.CameraOrthographic,
	}
}

// Begin3D sets orthographic clip planes scaled to camDist (preventing near/far clipping at 60..90 deg)
// and begins 3D rendering with this camera.
func (c *Camera) Begin3D() {
	far := c.camDist() * 2.8
	rl.SetClipPlanes(1.0, far)
	rl.BeginMode3D(c.RaylibCamera())
}

// End3D ends the 3D camera rendering block.
func (c *Camera) End3D() {
	rl.EndMode3D()
}

// VisibleBounds returns the approximate world AABB [minX, minY, maxX, maxY] visible on screen
// with a safety margin for height parallax and frustum culling.
func (c *Camera) VisibleBounds(aspect float64) (minX, minY, maxX, maxY float64) {
	halfH := c.OrthoHeight * 0.5
	halfW := halfH * aspect
	margin := 24.0
	if c.PitchDeg < 89.5 {
		margin += 64.0 / math.Max(0.2, math.Tan(c.PitchDeg*math.Pi/180.0))
	}
	return c.X - halfW - margin, c.Y - halfH - margin, c.X + halfW + margin, c.Y + halfH + margin
}

// ScreenToFramebuffer converts logical screen coordinates to Retina framebuffer coordinates.
func ScreenToFramebuffer(mouseX, mouseY, scaleX, scaleY float64) (fbX, fbY float64) {
	if scaleX <= 0 {
		scaleX = 1
	}
	if scaleY <= 0 {
		scaleY = 1
	}
	return mouseX * scaleX, mouseY * scaleY
}

// PickTerrain maps a framebuffer pixel (fbX, fbY) within a framebuffer of size (fbW, fbH)
// to a world point on the terrain.
// At 90 degrees pitch it unprojects directly; for tilted pitches it ray-marches the heightmap.
func (c *Camera) PickTerrain(fbX, fbY, fbW, fbH float64, ter *terrain.Terrain) (vec.Vec3, bool) {
	if fbW <= 0 || fbH <= 0 || ter == nil {
		return vec.Vec3{}, false
	}
	nx := fbX / fbW
	ny := fbY / fbH
	aspect := fbW / fbH

	viewW := c.OrthoHeight * aspect
	viewH := c.OrthoHeight

	// Offset from camera centre in camera-right (+X) and camera-down (+Y) plane.
	offRight := (nx - 0.5) * viewW
	offDown := (ny - 0.5) * viewH

	if math.Abs(c.PitchDeg-90.0) < 0.05 {
		wx := c.X + offRight
		wy := c.Y + offDown
		if wx < 0 || wx > float64(ter.Width) || wy < 0 || wy > float64(ter.Height) {
			return vec.Vec3{}, false
		}
		return vec.V3(wx, wy, ter.HeightAt(wx, wy)), true
	}

	// General orthographic ray for pitch < 90 degrees in sim Z-up coordinates.
	camDist := c.camDist()
	pitchRad := c.PitchDeg * math.Pi / 180.0
	sinP, cosP := math.Sin(pitchRad), math.Cos(pitchRad)

	// Camera forward (unit) points north (-Y) and down (-Z)
	forward := vec.V3(0, -cosP, -sinP)
	right := vec.V3(1, 0, 0)
	// Screen-down vector orthogonal to forward and right
	screenDown := vec.V3(0, sinP, -cosP)

	camCenter := vec.V3(c.X, c.Y+camDist*cosP, camDist*sinP)
	origin := camCenter.Add(right.Scale(offRight)).Add(screenDown.Scale(offDown))
	return ter.Raycast(origin, forward, camDist*2.6)
}
