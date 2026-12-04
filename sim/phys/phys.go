package phys

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"sort"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// BodyID uniquely identifies a body in the physics world (monotonically increasing for determinism).
type BodyID uint32

// CliffID identifies a static one-way cliff segment in the backend.
type CliffID uint32

// ShapeKind selects the 2D horizontal collision footprint.
type ShapeKind uint8

const (
	ShapeCircle ShapeKind = iota
	ShapeBox
	ShapePolygon
)

// BodySpec defines a new body added to the physics world.
type BodySpec struct {
	ID          BodyID
	Static      bool
	Shape       ShapeKind
	Radius      float64    // for ShapeCircle, and bounding radius for boxes/polygons
	HalfExtents vec.Vec2   // for ShapeBox (X = half-length along heading, Y = half-width)
	Polygon     []vec.Vec2 // local CCW vertices for ShapePolygon
	Pos         vec.Vec2
	Angle       float64
	Z           float64 // initial world Z (if 0 and Grounded, snapped to terrain)
	StartAir    bool
	BodyHeight  float64 // vertical extent for airborne overlap check (default ~2.2)
	Mass        float64
	Friction    float64
	Restitution float64
	SizeClass   data.SizeClass
	MaxSpeed    float64
	MaxAccel    float64 // max drive acceleration (u/s^2)
	TurnRate    float64 // max turn rate (rad/s)
	Wheeled     bool
	Rolling     bool // roundish boulders & stone chunks use lower isotropic rolling resistance
	NonBlocking bool // tiny Tier-3 scrap shards do not collide with living vehicles
}

// BodyState2D is the horizontal kinematic state owned by the 2D physics backend.
type BodyState2D struct {
	Pos    vec.Vec2
	Vel    vec.Vec2
	Angle  float64
	AngVel float64
}

// BodyState is the full 3D hybrid state of a body exposed to sim and client.
type BodyState struct {
	ID         BodyID
	Spec       BodySpec
	Pos        vec.Vec2
	Vel        vec.Vec2
	Angle      float64
	AngVel     float64
	Z          float64 // world elevation of body bottom
	VZ         float64 // vertical velocity (u/s)
	Airborne   bool
	Sinking    bool
	SinkTimer  float64
	Sunk       bool // true once submerged >= WaterSinkSeconds
	DriveSpeed float64
	DesiredDir float64
	HasDrive   bool
}

// ContactEvent reports an active collision between two bodies during a substep.
type ContactEvent struct {
	A, B          BodyID // always ordered A < B
	RelativeSpeed float64
}

// LandingEvent reports an airborne body hitting the ground.
type LandingEvent struct {
	ID          BodyID
	ImpactSpeed float64
}

// BlastHit reports damage dealt to a body by an explosion.
type BlastHit struct {
	ID       BodyID
	Damage   float64
	Distance float64
}

// ContactFilter determines whether a 2D contact is allowed to resolve this substep.
type ContactFilter interface {
	AllowBodyBody(a, b BodyID) bool
	AllowBodyCliff(body BodyID, cliff CliffID) bool
}

// Backend is the narrow interface implemented by 2D physics libraries (Box2D v3, Chipmunk).
// No backend-specific types ever cross this boundary.
type Backend interface {
	Name() string
	SetFilter(f ContactFilter)
	AddBounds(width, height float64)
	AddCliff(id CliffID, a, b vec.Vec2)
	AddBody(spec BodySpec)
	RemoveBody(id BodyID)
	ApplyForce(id BodyID, force vec.Vec2)
	ApplyImpulse(id BodyID, impulse, worldPoint vec.Vec2)
	ApplyTorque(id BodyID, torque float64)
	ApplyAngularImpulse(id BodyID, impulse float64)
	SetDamping(id BodyID, linear, angular float64)
	SetFriction(id BodyID, friction float64)
	GetState2D(id BodyID) BodyState2D
	SetState2D(id BodyID, st BodyState2D)
	Step(dt float64)
	Contacts() []ContactEvent
	Destroy()
}

// Factory constructs a fresh empty Backend instance.
type Factory func() Backend

// World combines a 2D Backend with the custom vertical terrain/cliff/airborne layer.
type World struct {
	backend  Backend
	ter      *terrain.Terrain
	gd       *data.GameData
	bodies   map[BodyID]*BodyState
	order    []BodyID // kept sorted in ascending BodyID order; never iterate Go maps in logic!
	cliffs   []terrain.CliffSegment
	nextID   BodyID
	landings []LandingEvent
	contacts []ContactEvent
}

// NewWorld creates a hybrid physics World over ter using backend, pre-registering all map obstacles.
func NewWorld(backend Backend, ter *terrain.Terrain, gd *data.GameData) *World {
	return NewWorldWithOptions(backend, ter, gd, true)
}

// NewWorldWithOptions creates a hybrid physics World; set registerMapObstacles=false when sim.World
// manages map rocks/boulders directly as destructible entities.
func NewWorldWithOptions(backend Backend, ter *terrain.Terrain, gd *data.GameData, registerMapObstacles bool) *World {
	w := &World{
		backend: backend,
		ter:     ter,
		gd:      gd,
		bodies:  make(map[BodyID]*BodyState, 256),
		nextID:  1,
	}
	backend.SetFilter(w)
	backend.AddBounds(float64(ter.Width), float64(ter.Height))

	if registerMapObstacles {
		// Register static rock formations from map metadata in deterministic slice order.
		for _, obs := range ter.Meta.Obstacles {
			if len(obs.Polygon) < 3 {
				continue
			}
			local := make([]vec.Vec2, len(obs.Polygon))
			maxR := 1.0
			for i, p := range obs.Polygon {
				rel := p.Sub(obs.Pos)
				local[i] = rel
				if d := rel.Len(); d > maxR {
					maxR = d
				}
			}
			w.AddBody(BodySpec{
				Static:      true,
				Shape:       ShapePolygon,
				Radius:      maxR,
				Polygon:     local,
				Pos:         obs.Pos,
				BodyHeight:  obs.Height,
				Friction:    0.8,
				Restitution: 0.05,
			})
		}
	}

	// Register traced one-way cliff segments in deterministic slice order.
	w.cliffs = append([]terrain.CliffSegment(nil), ter.CliffSegments...)
	for i, seg := range w.cliffs {
		backend.AddCliff(CliffID(i+1), seg.A, seg.B)
	}
	return w
}

// Destroy releases backend resources.
func (w *World) Destroy() {
	if w.backend != nil {
		w.backend.Destroy()
	}
}

// BackendName returns the active backend's identifier.
func (w *World) BackendName() string { return w.backend.Name() }

// Terrain returns the underlying terrain.
func (w *World) Terrain() *terrain.Terrain { return w.ter }

// AddBody inserts a body and returns its assigned deterministic BodyID.
func (w *World) AddBody(spec BodySpec) BodyID {
	if spec.ID == 0 {
		spec.ID = w.nextID
	}
	if spec.ID >= w.nextID {
		w.nextID = spec.ID + 1
	}
	if spec.BodyHeight <= 0 {
		spec.BodyHeight = math.Max(1.8, spec.Radius*1.1)
	}
	if spec.Friction <= 0 {
		spec.Friction = 0.6
	}
	if !spec.Static && spec.Mass <= 0 {
		spec.Mass = 10.0
	}
	if spec.Shape == ShapeBox && (spec.HalfExtents.X <= 0 || spec.HalfExtents.Y <= 0) {
		// Default tank hull proportions: slightly longer than wide, inscribed inside footprint Radius.
		spec.HalfExtents = vec.V2(spec.Radius*0.92, spec.Radius*0.72)
	}

	groundZ := w.ter.HeightAt(spec.Pos.X, spec.Pos.Y)
	z := groundZ
	air := false
	if spec.StartAir && spec.Z > groundZ+0.05 {
		z = spec.Z
		air = true
	} else if spec.Z > groundZ+w.gd.Physics.StepHeight {
		z = spec.Z
		air = true
	}

	st := &BodyState{
		ID:       spec.ID,
		Spec:     spec,
		Pos:      spec.Pos,
		Angle:    spec.Angle,
		Z:        z,
		Airborne: air,
	}
	w.bodies[spec.ID] = st
	w.insertIDSorted(spec.ID)
	w.backend.AddBody(spec)
	return spec.ID
}

// RemoveBody removes a body from both the vertical layer and the 2D backend.
func (w *World) RemoveBody(id BodyID) {
	if _, ok := w.bodies[id]; !ok {
		return
	}
	delete(w.bodies, id)
	idx := sort.Search(len(w.order), func(i int) bool { return w.order[i] >= id })
	if idx < len(w.order) && w.order[idx] == id {
		w.order = append(w.order[:idx], w.order[idx+1:]...)
	}
	w.backend.RemoveBody(id)
}

// SetDrive sets desired forward speed and world heading for a dynamic unit.
// Drive is applied as physical traction forces and steering torque, never a velocity override.
func (w *World) SetDrive(id BodyID, speed, desiredHeading float64) {
	b, ok := w.bodies[id]
	if !ok || b.Spec.Static {
		return
	}
	b.DriveSpeed = speed
	b.DesiredDir = desiredHeading
	b.HasDrive = true
}

// ClearDrive stops active driving forces on a body (e.g. wrecks or idle units).
func (w *World) ClearDrive(id BodyID) {
	if b, ok := w.bodies[id]; ok {
		b.HasDrive = false
		b.DriveSpeed = 0
	}
}

// SetBodyMotion updates the 3D velocity and airborne state of an existing body (e.g. preserving
// momentum when a living tank converts into a tumbling wreck).
func (w *World) SetBodyMotion(id BodyID, vel vec.Vec2, angVel, vz float64, airborne bool) {
	b, ok := w.bodies[id]
	if !ok || b.Spec.Static {
		return
	}
	b.Vel = vel
	b.AngVel = angVel
	b.VZ = vz
	b.Airborne = airborne
	w.backend.SetState2D(id, BodyState2D{
		Pos:    b.Pos,
		Vel:    vel,
		Angle:  b.Angle,
		AngVel: angVel,
	})
}

// Body returns a read-only copy of a body's state.
func (w *World) Body(id BodyID) (BodyState, bool) {
	b, ok := w.bodies[id]
	if !ok {
		return BodyState{}, false
	}
	return *b, true
}

// Bodies returns snapshots of all bodies in deterministic ascending ID order.
func (w *World) Bodies() []BodyState {
	out := make([]BodyState, 0, len(w.order))
	for _, id := range w.order {
		out = append(out, *w.bodies[id])
	}
	return out
}

// DynamicBodyCount returns the number of non-static bodies.
func (w *World) DynamicBodyCount() int {
	n := 0
	for _, id := range w.order {
		if !w.bodies[id].Spec.Static {
			n++
		}
	}
	return n
}

// LastLandings returns landing impact events from the latest StepTick.
func (w *World) LastLandings() []LandingEvent { return w.landings }

// LastContacts returns sorted contact events from the latest StepTick.
func (w *World) LastContacts() []ContactEvent { return w.contacts }

// AllowBodyBody implements ContactFilter: bodies collide when their vertical extents overlap.
// Blast-launched bodies high above terrain fly freely over grounded neighbours; bodies near the
// ground on slopes or cliff brinks use a sloped clearance window so shoving tanks never phase
// through each other mid-brink while high-plateau vs low-valley units stay independent.
func (w *World) AllowBodyBody(idA, idB BodyID) bool {
	a, okA := w.bodies[idA]
	b, okB := w.bodies[idB]
	if !okA || !okB {
		return false
	}
	if a.Spec.NonBlocking || b.Spec.NonBlocking {
		return false
	}
	topA := a.Z + a.Spec.BodyHeight
	topB := b.Z + b.Spec.BodyHeight
	if a.Z < topB && b.Z < topA {
		return true
	}
	// If either body is flying well above the terrain, only collide on true 3D vertical overlap.
	aHigh := a.Airborne && a.Z > w.ter.HeightAt(a.Pos.X, a.Pos.Y)+1.8
	bHigh := b.Airborne && b.Z > w.ter.HeightAt(b.Pos.X, b.Pos.Y)+1.8
	if aHigh || bHigh {
		return false
	}
	// Both are close to the ground (e.g., on a ramp or tipping over a cliff brink together):
	// prevent horizontal phasing across moderate elevation differences (< 5.2u), while still
	// keeping plateau-top (Z~14) and valley-floor (Z~2) units separated.
	slopeTol := math.Max(a.Spec.BodyHeight+b.Spec.BodyHeight, 5.2)
	return math.Abs(a.Z-b.Z) < slopeTol
}

// footprintClearZ returns the minimum world Z that keeps a body's hull above the terrain
// (accounting for up to ~24° pitch/roll tilt) so large hulls never sink into a steep cliff face.
func (w *World) footprintClearZ(b *BodyState) float64 {
	centerZ := w.ter.HeightAt(b.Pos.X, b.Pos.Y)
	if b.Spec.Static {
		return centerZ
	}
	halfL := b.Spec.HalfExtents.X
	halfW := b.Spec.HalfExtents.Y
	if halfL <= 0 {
		halfL = b.Spec.Radius
		halfW = b.Spec.Radius
	}
	fwd := vec.FromAngle(b.Angle)
	right := fwd.Perp()
	// Maximum vertical relief a hull corner can accommodate via ~22° pitch/roll without clipping
	pitchSlack := halfL * 0.40
	rollSlack := halfW * 0.34
	best := centerZ
	for _, sl := range [2]float64{-1, 1} {
		for _, sw := range [2]float64{-1, 1} {
			p := b.Pos.Add(fwd.Scale(sl * halfL)).Add(right.Scale(sw * halfW))
			h := w.ter.HeightAt(p.X, p.Y)
			req := h - pitchSlack - rollSlack*0.35
			if req > best {
				best = req
			}
		}
	}
	return best
}

// AllowBodyCliff implements ContactFilter: oriented one-way cliffs block low-side uphill approaches
// while allowing high-ground bodies and downhill-falling airborne bodies to pass over cleanly.
func (w *World) AllowBodyCliff(bodyID BodyID, cliffID CliffID) bool {
	b, ok := w.bodies[bodyID]
	if !ok || b.Spec.Static {
		return false
	}
	idx := int(cliffID) - 1
	if idx < 0 || idx >= len(w.cliffs) {
		return false
	}
	seg := w.cliffs[idx]

	// 1. Bodies at or above the cliff top (within stepHeight) can freely drive or be pushed off.
	if b.Z+w.gd.Physics.StepHeight >= seg.TopHeight {
		return false
	}

	// 2. Airborne bodies moving downhill must never snag on the cliff face mid-fall.
	if b.Airborne && b.Vel.Dot(seg.DownhillNormal) >= -0.5 {
		return false
	}

	// 3. Only block bodies positioned on the downhill side pushing against the downhill normal.
	mid := seg.A.Lerp(seg.B, 0.5)
	rel := b.Pos.Sub(mid).Dot(seg.DownhillNormal)
	if rel < -b.Spec.Radius*0.65 {
		// Body centre is already behind the brink on the high side; don't eject backwards.
		return false
	}
	return true
}

// StepTick advances the world by one simulation tick (splitting into Physics.Substeps).
func (w *World) StepTick() {
	substeps := w.gd.Physics.Substeps
	if substeps < 1 {
		substeps = 1
	}
	dt := 1.0 / float64(w.gd.Physics.TickRate*substeps)
	w.landings = w.landings[:0]
	w.contacts = w.contacts[:0]

	for s := 0; s < substeps; s++ {
		w.stepSub(dt)
	}
}

func (w *World) stepSub(dt float64) {
	grav := w.gd.Physics.Gravity
	maxSlope := w.gd.Physics.MaxSlope
	stepH := w.gd.Physics.StepHeight

	// Sync latest 2D states before applying forces
	for _, id := range w.order {
		b := w.bodies[id]
		if b.Spec.Static {
			continue
		}
		s2 := w.backend.GetState2D(id)
		b.Pos = s2.Pos
		b.Vel = s2.Vel
		b.Angle = s2.Angle
		b.AngVel = s2.AngVel
	}

	// Substep stages 1 & 2: Drive + Slopes & Surfaces
	for _, id := range w.order {
		b := w.bodies[id]
		if b.Spec.Static {
			continue
		}

		surf := w.ter.SurfaceAt(b.Pos.X, b.Pos.Y)
		grad := w.ter.GradientAt(b.Pos.X, b.Pos.Y)
		slope := grad.Len()

		if b.Airborne {
			// Minimal air drag while airborne; no ground traction or steering!
			w.backend.SetDamping(id, 0.08, 0.15)
			continue
		}

		// Water sinking rule (3s to sink)
		if surf.Name == "water" || b.Z < w.ter.WaterLevel-0.25 {
			b.Sinking = true
			b.SinkTimer += dt
			if b.SinkTimer >= w.gd.Physics.WaterSinkSeconds {
				b.Sunk = true
			}
			w.backend.SetDamping(id, 4.5, 4.0)
			continue
		}
		b.Sinking = false
		b.SinkTimer = 0

		// Surface friction & passive ground damping
		fric := math.Max(0.05, surf.Friction)
		w.backend.SetFriction(id, fric*b.Spec.Friction)
		if b.HasDrive {
			w.backend.SetDamping(id, 0.35*fric, 2.2)
		} else {
			// Modest viscous damping paired with real Coulomb dry ground friction below
			w.backend.SetDamping(id, 0.55*fric, 2.6)
		}

		// Stage 2: Downhill component of gravity as 2D force: -m * g * grad / sqrt(1 + |grad|^2)
		if slope > 0.02 {
			denom := math.Sqrt(1.0 + slope*slope)
			slopeScale := 1.0
			if slope > maxSlope {
				// Stronger downhill slide on slopes steeper than maxSlope
				slopeScale = 1.35
			}
			fSlope := grad.Scale(-b.Spec.Mass * grav * slopeScale / denom)
			w.backend.ApplyForce(id, fSlope)
		}

		// Stage 2b: Simple anisotropic dry ground friction for grounded non-driving bodies.
		// Intact tracked/wheeled vehicles roll much more freely along their heading (forward/back)
		// than sideways across their treads/tires; dead wrecks and metal debris scrape isotropically.
		if !b.HasDrive && slope <= maxSlope*1.05 {
			fwd := vec.FromAngle(b.Angle)
			lat := fwd.Perp()
			vFwd := b.Vel.Dot(fwd)
			vLat := b.Vel.Dot(lat)

			var muFwd, muLat, angMu float64
			if b.Spec.Rolling {
				// Roundish loose boulders & stone chunks roll isotropically with low rolling resistance
				// (heavy/medium tanks can shove them, light tanks bounce off, steep slopes make them roll)
				muFwd = 0.28 * fric
				muLat = 0.28 * fric
				angMu = 0.50 * fric
			} else if b.Spec.Friction >= 0.90 {
				// Dead wrecks and detached metal chunks scrape heavily in every direction
				muFwd = 1.10 * fric
				muLat = 1.25 * fric
				angMu = 1.25 * fric
			} else if b.Spec.Wheeled {
				// Wheeled vehicles roll fairly easily along wheel axis, resist sideways skidding strongly
				muFwd = 0.28 * fric
				muLat = 1.55 * fric
				angMu = 0.95 * fric
			} else {
				// Tracked tanks roll along treads much easier than sliding broadside
				muFwd = 0.42 * fric
				muLat = 1.75 * fric
				angMu = 1.05 * fric
			}

			maxDecelFwd := muFwd * grav
			maxDecelLat := muLat * grav

			accFwd := vec.Clamp(-vFwd/dt, -maxDecelFwd, maxDecelFwd)
			accLat := vec.Clamp(-vLat/dt, -maxDecelLat, maxDecelLat)
			fricForce := fwd.Scale(b.Spec.Mass * accFwd).Add(lat.Scale(b.Spec.Mass * accLat))
			w.backend.ApplyForce(id, fricForce)

			// Rotational Coulomb ground friction stops spinning hulls/debris crisply
			maxAngDecel := 9.5 * angMu
			angAcc := vec.Clamp(-b.AngVel/dt, -maxAngDecel, maxAngDecel)
			inertia := 0.5 * b.Spec.Mass * b.Spec.Radius * b.Spec.Radius
			w.backend.ApplyTorque(id, inertia*angAcc)
		}

		// Stage 1: Drive force & steering torque (grounded non-sinking units only)
		if b.HasDrive && slope <= maxSlope*1.05 {
			speedMult := surfaceSpeedMult(surf, b.Spec.SizeClass, b.Spec.Wheeled)
			targetSpeed := b.DriveSpeed * speedMult
			fwd := vec.FromAngle(b.Angle)
			lat := fwd.Perp()

			curFwd := b.Vel.Dot(fwd)
			curLat := b.Vel.Dot(lat)

			maxAcc := b.Spec.MaxAccel
			if maxAcc <= 0 {
				maxAcc = 18.0
			}
			// Traction-limited longitudinal force
			accCmd := vec.Clamp((targetSpeed-curFwd)*5.5, -maxAcc, maxAcc) * fric
			// Lateral track/tire grip resists sideways skidding (scaled by surface friction!)
			latGrip := vec.Clamp(-curLat*7.5*fric, -maxAcc*1.2, maxAcc*1.2)

			driveForce := fwd.Scale(b.Spec.Mass * accCmd).Add(lat.Scale(b.Spec.Mass * latGrip))
			w.backend.ApplyForce(id, driveForce)

			// PD steering controller toward DesiredDir
			turnRate := b.Spec.TurnRate
			if turnRate <= 0 {
				turnRate = 2.8
			}
			angErr := wrapAngle(b.DesiredDir - b.Angle)
			desiredW := vec.Clamp(angErr*5.0, -turnRate, turnRate)
			angAcc := (desiredW - b.AngVel) * 14.0
			// Approximate rotational inertia ~ 0.5 * m * r^2
			inertia := 0.5 * b.Spec.Mass * b.Spec.Radius * b.Spec.Radius
			w.backend.ApplyTorque(id, inertia*angAcc)
		}
	}

	// Stage 3: Backend 2D horizontal step
	w.backend.Step(dt)

	// Stage 4: Vertical update (falling, landing, driving/pushed off ledges)
	for _, id := range w.order {
		b := w.bodies[id]
		if b.Spec.Static {
			continue
		}
		s2 := w.backend.GetState2D(id)
		b.Pos = s2.Pos
		b.Vel = s2.Vel
		b.Angle = s2.Angle
		b.AngVel = s2.AngVel

		groundZ := w.ter.HeightAt(b.Pos.X, b.Pos.Y)
		clearZ := w.footprintClearZ(b)
		if b.Sinking {
			// Gradually submerge below water surface
			b.Z -= 1.2 * dt
			continue
		}

		if b.Airborne {
			b.VZ -= grav * dt
			b.Z += b.VZ * dt
			if b.Z <= clearZ {
				impact := -b.VZ
				grad := w.ter.GradientAt(b.Pos.X, b.Pos.Y)
				slope := grad.Len()
				if slope > maxSlope {
					// Never stick or clip into a sheer cliff face: deflect briskly downhill so
					// falling hulls (including heavies) clear the cliff wall cleanly onto flat ground.
					downhill := grad.Norm().Neg()
					outSpeed := math.Max(math.Max(7.8, b.Spec.Radius*3.1), impact*0.48)
					curDown := b.Vel.Dot(downhill)
					if curDown < outSpeed {
						b.Vel = b.Vel.Add(downhill.Scale(outSpeed - curDown))
						w.backend.SetState2D(id, BodyState2D{
							Pos: b.Pos, Vel: b.Vel, Angle: b.Angle, AngVel: b.AngVel,
						})
					}
					b.Z = clearZ + 0.20
					b.VZ = math.Max(1.8, impact*0.18)
					// Stay airborne until clear of the cliff wall
				} else if b.Z <= groundZ {
					b.Z = groundZ
					b.VZ = 0
					b.Airborne = false
					// Heavy ground touchdown absorbs part of horizontal skid & spin immediately
					if impact > 2.5 {
						damp := vec.Clamp(1.0-impact*0.024, 0.48, 0.85)
						b.Vel = b.Vel.Scale(damp)
						b.AngVel *= 0.62
						w.backend.SetState2D(id, BodyState2D{
							Pos: b.Pos, Vel: b.Vel, Angle: b.Angle, AngVel: b.AngVel,
						})
					}
					if impact > 6.0 {
						w.landings = append(w.landings, LandingEvent{ID: id, ImpactSpeed: impact})
					}
				} else {
					// Rear corner still brushing cliff base while center is already over flat ground:
					// nudge forward gently and keep Z above the brink until tail clears.
					b.Z = clearZ
				}
			}
			// If an airborne body is descending onto another body's footprint, separate both
			// horizontally before their vertical extents meet so neither clips on touchdown.
			for _, otherID := range w.order {
				if otherID == id {
					continue
				}
				o := w.bodies[otherID]
				if o.Spec.Static || o.Sunk {
					continue
				}
				if b.Z > o.Z+o.Spec.BodyHeight+2.5 || b.Z+b.Spec.BodyHeight < o.Z {
					continue
				}
				minSep := (b.Spec.Radius + o.Spec.Radius) * 1.05
				delta := b.Pos.Sub(o.Pos)
				dist := delta.Len()
				if dist < minSep {
					var pushDir vec.Vec2
					if dist > 1e-4 {
						pushDir = delta.Scale(1.0 / dist)
					} else {
						pushDir = vec.V2(1, 0)
					}
					overlapFrac := (minSep - dist) / minSep
					impulse := 16.0 * dt * (0.4 + overlapFrac)
					b.Vel = b.Vel.Add(pushDir.Scale(impulse))
					w.backend.SetState2D(id, BodyState2D{
						Pos: b.Pos, Vel: b.Vel, Angle: b.Angle, AngVel: b.AngVel,
					})
					if !o.Spec.Static {
						o.Vel = o.Vel.Sub(pushDir.Scale(impulse * (b.Spec.Mass / (b.Spec.Mass + o.Spec.Mass))))
						w.backend.SetState2D(otherID, BodyState2D{
							Pos: o.Pos, Vel: o.Vel, Angle: o.Angle, AngVel: o.AngVel,
						})
					}
				}
			}
		} else {
			drop := b.Z - groundZ
			grad := w.ter.GradientAt(b.Pos.X, b.Pos.Y)
			slope := grad.Len()
			// Any body whose centre is on a cliff face (slope > maxSlope) must slide/launch off
			// into the valley rather than stalling halfway down the cliff wall.
			goingOffBrink := slope > maxSlope
			if drop > stepH || goingOffBrink {
				b.Airborne = true
				if slope > maxSlope {
					downhill := grad.Norm().Neg()
					launchSpeed := math.Max(7.2, b.Spec.Radius*2.8)
					if b.Vel.Dot(downhill) < launchSpeed {
						b.Vel = b.Vel.Add(downhill.Scale(launchSpeed - b.Vel.Dot(downhill)))
						w.backend.SetState2D(id, BodyState2D{
							Pos: b.Pos, Vel: b.Vel, Angle: b.Angle, AngVel: b.AngVel,
						})
					}
				}
				b.VZ = math.Max(-1.5, math.Min(0, grad.Dot(b.Vel)*0.12))
				b.VZ -= grav * dt
				b.Z += b.VZ * dt
				if b.Z < clearZ {
					b.Z = clearZ
				}
				if b.Z <= groundZ && slope <= maxSlope {
					b.Z = groundZ
					b.VZ = 0
					b.Airborne = false
				}
			} else {
				b.Z = math.Max(groundZ, clearZ)
				b.VZ = 0
			}
		}
	}

	// Stage 5: Collect contact events in deterministic order
	evs := w.backend.Contacts()
	w.contacts = append(w.contacts, evs...)
}

// Explode applies a physical blast at world (pos.X, pos.Y, blastZ) with linear distance falloff,
// terrain line-of-sight occlusion, off-centre yaw kick, and upward vertical lift.
func (w *World) Explode(pos vec.Vec2, blastZ, radius, maxImpulse, upwardRatio, maxDamage float64, rngSeed uint64) []BlastHit {
	if radius <= 0 {
		return nil
	}
	if blastZ <= 0 {
		blastZ = w.ter.HeightAt(pos.X, pos.Y) + 0.8
	}
	var hits []BlastHit

	for _, id := range w.order {
		b := w.bodies[id]
		bodyCenterZ := b.Z + b.Spec.BodyHeight*0.5
		dx := b.Pos.X - pos.X
		dy := b.Pos.Y - pos.Y
		dz := bodyCenterZ - blastZ
		rawDist := math.Sqrt(dx*dx + dy*dy + dz*dz)
		// Measure blast distance to outer surface for wide static outcrops so blasts right beside them hit hard
		dist := rawDist
		if b.Spec.Static {
			dist = math.Max(0, rawDist-b.Spec.Radius*0.55)
		}
		if dist >= radius {
			continue
		}

		// Terrain occlusion check: march from blast to body centre (skip for very close hits)
		if dist > 2.0 && w.blastBlockedByTerrain(pos, blastZ, b.Pos, bodyCenterZ) {
			continue
		}

		falloff := 1.0 - dist/radius

		// Static destructible obstacles (rock outcrops, walls, ruins) take blast damage without moving
		if b.Spec.Static {
			if maxDamage > 0 {
				hits = append(hits, BlastHit{ID: id, Damage: maxDamage * falloff, Distance: dist})
			}
			continue
		}
		horiz := vec.V2(dx, dy)
		var dir2D vec.Vec2
		if horiz.LenSq() > 1e-6 {
			dir2D = horiz.Norm()
		} else {
			// Deterministic fallback direction if blast is dead-centre
			ang := deterministicSpin(rngSeed, uint64(id)) * math.Pi
			dir2D = vec.FromAngle(ang)
		}

		impMag := maxImpulse * falloff
		imp2D := dir2D.Scale(impMag)

		// Apply slightly off-centre on box bodies (or angular impulse on circles) so blasts spin tanks!
		spin := deterministicSpin(rngSeed^0x5bf03635, uint64(id))
		if b.Spec.Shape == ShapeBox {
			perp := dir2D.Perp()
			hitPt := b.Pos.Add(perp.Scale(spin * b.Spec.Radius * 0.45))
			w.backend.ApplyImpulse(id, imp2D, hitPt)
		} else {
			w.backend.ApplyImpulse(id, imp2D, b.Pos)
			w.backend.ApplyAngularImpulse(id, spin*impMag*0.25)
		}

		// Vertical upward impulse: velocity change = impulse / mass
		dvz := (impMag * upwardRatio) / b.Spec.Mass
		if dvz > 0.5 {
			b.VZ += dvz
			if b.VZ > 2.2 {
				b.Airborne = true
			}
		}

		// Sync 2D velocity snapshot immediately so subsequent queries in the same tick see the kick
		s2 := w.backend.GetState2D(id)
		b.Vel = s2.Vel
		b.AngVel = s2.AngVel

		if maxDamage > 0 {
			dmg := maxDamage * falloff
			hits = append(hits, BlastHit{ID: id, Damage: dmg, Distance: dist})
		}
	}
	return hits
}

func (w *World) blastBlockedByTerrain(p0 vec.Vec2, z0 float64, p1 vec.Vec2, z1 float64) bool {
	d := p0.Dist(p1)
	if d < 1.0 {
		return false
	}
	steps := int(math.Ceil(d / 0.75))
	for i := 1; i < steps; i++ {
		t := float64(i) / float64(steps)
		p := p0.Lerp(p1, t)
		z := vec.Lerp(z0, z1, t)
		if w.ter.HeightAt(p.X, p.Y) > z+0.25 {
			return true
		}
	}
	return false
}

// StateHash returns a bit-exact SHA-256 hex digest of all dynamic body states in ID order.
func (w *World) StateHash() string {
	h := sha256.New()
	var buf [8]byte
	writeF64 := func(v float64) {
		// Normalize -0.0 to +0.0 so IEEE sign bit on zero never causes spurious hash diffs
		if v == 0 {
			v = 0
		}
		binary.LittleEndian.PutUint64(buf[:], math.Float64bits(v))
		h.Write(buf[:])
	}
	for _, id := range w.order {
		b := w.bodies[id]
		if b.Spec.Static {
			continue
		}
		binary.LittleEndian.PutUint32(buf[:4], uint32(b.ID))
		h.Write(buf[:4])
		writeF64(b.Pos.X)
		writeF64(b.Pos.Y)
		writeF64(b.Vel.X)
		writeF64(b.Vel.Y)
		writeF64(b.Angle)
		writeF64(b.AngVel)
		writeF64(b.Z)
		writeF64(b.VZ)
		var flags uint8
		if b.Airborne {
			flags |= 1
		}
		if b.Sinking {
			flags |= 2
		}
		if b.Sunk {
			flags |= 4
		}
		h.Write([]byte{flags})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (w *World) insertIDSorted(id BodyID) {
	idx := sort.Search(len(w.order), func(i int) bool { return w.order[i] >= id })
	if idx < len(w.order) && w.order[idx] == id {
		return
	}
	w.order = append(w.order, 0)
	copy(w.order[idx+1:], w.order[idx:])
	w.order[idx] = id
}

func surfaceSpeedMult(s data.SurfaceDef, sc data.SizeClass, wheeled bool) float64 {
	if wheeled && s.Speed.Wheeled > 0 {
		return s.Speed.Wheeled
	}
	switch sc {
	case data.SizeS:
		return s.Speed.S
	case data.SizeM:
		return s.Speed.M
	case data.SizeL:
		return s.Speed.L
	case data.SizeXL:
		return s.Speed.XL
	default:
		return 1.0
	}
}

func wrapAngle(a float64) float64 {
	for a > math.Pi {
		a -= 2 * math.Pi
	}
	for a < -math.Pi {
		a += 2 * math.Pi
	}
	return a
}

func deterministicSpin(seed, id uint64) float64 {
	x := seed ^ (id * 0x9e3779b97f4a7c15)
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	x ^= x >> 31
	return (float64(x>>11)/float64(uint64(1)<<53))*2.0 - 1.0
}
