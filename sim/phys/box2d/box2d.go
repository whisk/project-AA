package box2d

import (
	"math"
	"sort"
	"sync"

	b2 "github.com/neguse/gox2d/box2d"
	"github.com/whisk/project-aa/sim/phys"
	"github.com/whisk/project-aa/vec"
)

// worldPoolMu serializes CreateWorld and DestroyWorld calls against gox2d's global worlds[128] pool
// so independent worlds can be created and stepped safely across parallel goroutines.
var worldPoolMu sync.Mutex

type shapeTag struct {
	isCliff bool
	bodyID  phys.BodyID
	cliffID phys.CliffID
}

type bodyEntry struct {
	bodyID  b2.BodyID
	shapeID b2.ShapeID
	static  bool
}

type contactPair struct {
	a, b phys.BodyID
}

// Adapter implements phys.Backend on top of neguse/gox2d (Box2D v3.1.1 in pure Go, float32 internals).
type Adapter struct {
	worldID       b2.WorldID
	wallBodyID    b2.BodyID
	filter        phys.ContactFilter
	bodies        map[phys.BodyID]bodyEntry
	order         []phys.BodyID
	contacts      []phys.ContactEvent
	preSolveSpeed map[contactPair]float64
}

// New creates a new Box2D v3 backend instance.
func New() phys.Backend {
	def := b2.DefaultWorldDef()
	def.Gravity = b2.Vec2{X: 0, Y: 0}
	def.EnableSleep = false // keep RTS bodies awake for deterministic pushing & immediate response
	def.EnableContinuous = true
	def.RestitutionThreshold = 2.0

	worldPoolMu.Lock()
	wid := b2.CreateWorld(&def)
	worldPoolMu.Unlock()

	a := &Adapter{
		worldID:       wid,
		bodies:        make(map[phys.BodyID]bodyEntry, 256),
		preSolveSpeed: make(map[contactPair]float64, 32),
	}

	bdef := b2.DefaultBodyDef()
	bdef.Type = b2.StaticBody
	wallBody, _ := b2.CreateBody(wid, &bdef)
	a.wallBodyID = wallBody

	_ = b2.World_SetPreSolveCallback(wid, a.preSolve, a)
	return a
}

func (a *Adapter) Name() string { return "box2d" }

func (a *Adapter) SetFilter(f phys.ContactFilter) { a.filter = f }

func (a *Adapter) Destroy() {
	if b2.World_IsValid(a.worldID) {
		worldPoolMu.Lock()
		_ = b2.DestroyWorld(a.worldID)
		worldPoolMu.Unlock()
		a.worldID = b2.WorldID{}
	}
}

func (a *Adapter) AddBounds(width, height float64) {
	w, h := float32(width), float32(height)
	edges := [4][2]b2.Vec2{
		{{X: 0, Y: 0}, {X: w, Y: 0}},
		{{X: w, Y: 0}, {X: w, Y: h}},
		{{X: w, Y: h}, {X: 0, Y: h}},
		{{X: 0, Y: h}, {X: 0, Y: 0}},
	}
	sdef := b2.DefaultShapeDef()
	sdef.Material.Friction = 0.3
	sdef.Material.Restitution = 0.05
	for _, e := range edges {
		seg := b2.Segment{Point1: e[0], Point2: e[1]}
		_, _ = b2.CreateSegmentShape(a.wallBodyID, &sdef, &seg)
	}
}

func (a *Adapter) AddCliff(id phys.CliffID, p1, p2 vec.Vec2) {
	sdef := b2.DefaultShapeDef()
	sdef.Material.Friction = 0.4
	sdef.Material.Restitution = 0.05
	sdef.UserData = shapeTag{isCliff: true, cliffID: id}
	seg := b2.Segment{
		Point1: b2.Vec2{X: float32(p1.X), Y: float32(p1.Y)},
		Point2: b2.Vec2{X: float32(p2.X), Y: float32(p2.Y)},
	}
	_, _ = b2.CreateSegmentShape(a.wallBodyID, &sdef, &seg)
}

func (a *Adapter) AddBody(spec phys.BodySpec) {
	bdef := b2.DefaultBodyDef()
	if spec.Static {
		bdef.Type = b2.StaticBody
	} else {
		bdef.Type = b2.DynamicBody
	}
	bdef.Position = b2.Vec2{X: float32(spec.Pos.X), Y: float32(spec.Pos.Y)}
	bdef.Rotation = b2.MakeRot(float32(spec.Angle))
	bdef.EnableSleep = false
	bdef.LinearDamping = 0.8
	bdef.AngularDamping = 2.5

	bid, err := b2.CreateBody(a.worldID, &bdef)
	if err != nil {
		return
	}

	sdef := b2.DefaultShapeDef()
	sdef.UserData = shapeTag{bodyID: spec.ID}
	sdef.Material.Friction = float32(spec.Friction)
	sdef.Material.Restitution = float32(spec.Restitution)
	if !spec.Static {
		sdef.EnablePreSolveEvents = true
		sdef.EnableContactEvents = true
		sdef.Density = 1.0
	}

	var sid b2.ShapeID
	switch spec.Shape {
	case phys.ShapeBox:
		hx := float32(math.Max(0.2, spec.HalfExtents.X))
		hy := float32(math.Max(0.2, spec.HalfExtents.Y))
		poly := b2.MakeBox(hx, hy)
		sid, _ = b2.CreatePolygonShape(bid, &sdef, &poly)
	case phys.ShapePolygon:
		if len(spec.Polygon) >= 3 {
			n := len(spec.Polygon)
			if n > b2.MaxPolygonVertices {
				n = b2.MaxPolygonVertices
			}
			pts := make([]b2.Vec2, n)
			for i := 0; i < n; i++ {
				pts[i] = b2.Vec2{X: float32(spec.Polygon[i].X), Y: float32(spec.Polygon[i].Y)}
			}
			hull := b2.ComputeHull(pts, n)
			if hull.Count >= 3 {
				poly := b2.MakePolygon(&hull, 0.05)
				sid, _ = b2.CreatePolygonShape(bid, &sdef, &poly)
			}
		}
		if !b2.Shape_IsValid(sid) {
			c := b2.Circle{Radius: float32(math.Max(0.2, spec.Radius))}
			sid, _ = b2.CreateCircleShape(bid, &sdef, &c)
		}
	default:
		c := b2.Circle{Radius: float32(math.Max(0.2, spec.Radius))}
		sid, _ = b2.CreateCircleShape(bid, &sdef, &c)
	}

	if !spec.Static && spec.Mass > 0 {
		r := float32(math.Max(0.3, spec.Radius))
		m := float32(spec.Mass)
		b2.Body_SetMassData(bid, b2.MassData{
			Mass:              m,
			Center:            b2.Vec2{X: 0, Y: 0},
			RotationalInertia: 0.5 * m * r * r,
		})
	}

	a.bodies[spec.ID] = bodyEntry{bodyID: bid, shapeID: sid, static: spec.Static}
	idx := sort.Search(len(a.order), func(i int) bool { return a.order[i] >= spec.ID })
	if idx == len(a.order) || a.order[idx] != spec.ID {
		a.order = append(a.order, 0)
		copy(a.order[idx+1:], a.order[idx:])
		a.order[idx] = spec.ID
	}
}

func (a *Adapter) RemoveBody(id phys.BodyID) {
	ent, ok := a.bodies[id]
	if !ok {
		return
	}
	delete(a.bodies, id)
	idx := sort.Search(len(a.order), func(i int) bool { return a.order[i] >= id })
	if idx < len(a.order) && a.order[idx] == id {
		a.order = append(a.order[:idx], a.order[idx+1:]...)
	}
	b2.DestroyBody(ent.bodyID)
}

func (a *Adapter) ApplyForce(id phys.BodyID, force vec.Vec2) {
	if ent, ok := a.bodies[id]; ok && !ent.static {
		b2.Body_ApplyForceToCenter(ent.bodyID, b2.Vec2{X: float32(force.X), Y: float32(force.Y)}, true)
	}
}

func (a *Adapter) ApplyImpulse(id phys.BodyID, impulse, worldPoint vec.Vec2) {
	if ent, ok := a.bodies[id]; ok && !ent.static {
		b2.Body_ApplyLinearImpulse(
			ent.bodyID,
			b2.Vec2{X: float32(impulse.X), Y: float32(impulse.Y)},
			b2.Vec2{X: float32(worldPoint.X), Y: float32(worldPoint.Y)},
			true,
		)
	}
}

func (a *Adapter) ApplyTorque(id phys.BodyID, torque float64) {
	if ent, ok := a.bodies[id]; ok && !ent.static {
		b2.Body_ApplyTorque(ent.bodyID, float32(torque), true)
	}
}

func (a *Adapter) ApplyAngularImpulse(id phys.BodyID, impulse float64) {
	if ent, ok := a.bodies[id]; ok && !ent.static {
		b2.Body_ApplyAngularImpulse(ent.bodyID, float32(impulse), true)
	}
}

func (a *Adapter) SetDamping(id phys.BodyID, linear, angular float64) {
	if ent, ok := a.bodies[id]; ok && !ent.static {
		b2.Body_SetLinearDamping(ent.bodyID, float32(linear))
		b2.Body_SetAngularDamping(ent.bodyID, float32(angular))
	}
}

func (a *Adapter) SetFriction(id phys.BodyID, friction float64) {
	if ent, ok := a.bodies[id]; ok && b2.Shape_IsValid(ent.shapeID) {
		_ = b2.Shape_SetFriction(ent.shapeID, float32(friction))
	}
}

func (a *Adapter) GetState2D(id phys.BodyID) phys.BodyState2D {
	ent, ok := a.bodies[id]
	if !ok {
		return phys.BodyState2D{}
	}
	p := b2.Body_GetPosition(ent.bodyID)
	v := b2.Body_GetLinearVelocity(ent.bodyID)
	rot := b2.Body_GetRotation(ent.bodyID)
	w := b2.Body_GetAngularVelocity(ent.bodyID)
	return phys.BodyState2D{
		Pos:    vec.V2(float64(p.X), float64(p.Y)),
		Vel:    vec.V2(float64(v.X), float64(v.Y)),
		Angle:  math.Atan2(float64(rot.S), float64(rot.C)),
		AngVel: float64(w),
	}
}

func (a *Adapter) SetState2D(id phys.BodyID, st phys.BodyState2D) {
	ent, ok := a.bodies[id]
	if !ok {
		return
	}
	_ = b2.Body_SetTransform(ent.bodyID, b2.Vec2{X: float32(st.Pos.X), Y: float32(st.Pos.Y)}, b2.MakeRot(float32(st.Angle)))
	if !ent.static {
		b2.Body_SetLinearVelocity(ent.bodyID, b2.Vec2{X: float32(st.Vel.X), Y: float32(st.Vel.Y)})
		b2.Body_SetAngularVelocity(ent.bodyID, float32(st.AngVel))
	}
}

func (a *Adapter) Step(dt float64) {
	a.contacts = a.contacts[:0]
	for k := range a.preSolveSpeed {
		delete(a.preSolveSpeed, k)
	}
	_ = b2.World_Step(a.worldID, float32(dt), 4)

	// Collect active contacts in deterministic sorted pair order, merging pre-solve impact speeds
	// so inelastic collisions report true approach speed instead of post-solve zero difference.
	seen := make(map[contactPair]float64, len(a.preSolveSpeed))
	for p, rel := range a.preSolveSpeed {
		seen[p] = rel
	}
	var buf [8]b2.ContactData
	for _, id := range a.order {
		ent := a.bodies[id]
		if ent.static {
			continue
		}
		capN := b2.Body_GetContactCapacity(ent.bodyID)
		if capN <= 0 {
			continue
		}
		var slice []b2.ContactData
		if capN <= len(buf) {
			slice = buf[:capN]
		} else {
			slice = make([]b2.ContactData, capN)
		}
		n := b2.Body_GetContactData(ent.bodyID, slice, capN)
		for i := 0; i < n; i++ {
			ta, oka := b2.Shape_GetUserData(slice[i].ShapeIDA).(shapeTag)
			tb, okb := b2.Shape_GetUserData(slice[i].ShapeIDB).(shapeTag)
			if !oka || !okb || ta.isCliff || tb.isCliff || ta.bodyID == 0 || tb.bodyID == 0 {
				continue
			}
			id1, id2 := ta.bodyID, tb.bodyID
			if id1 > id2 {
				id1, id2 = id2, id1
			}
			va := b2.Body_GetLinearVelocity(a.bodies[id1].bodyID)
			vb := b2.Body_GetLinearVelocity(a.bodies[id2].bodyID)
			rel := math.Hypot(float64(va.X-vb.X), float64(va.Y-vb.Y))
			p := contactPair{id1, id2}
			if prev, exists := seen[p]; !exists || rel > prev {
				seen[p] = rel
			}
		}
	}
	for p, rel := range seen {
		a.contacts = append(a.contacts, phys.ContactEvent{A: p.a, B: p.b, RelativeSpeed: rel})
	}
	sort.Slice(a.contacts, func(i, j int) bool {
		if a.contacts[i].A != a.contacts[j].A {
			return a.contacts[i].A < a.contacts[j].A
		}
		return a.contacts[i].B < a.contacts[j].B
	})
}

func (a *Adapter) Contacts() []phys.ContactEvent { return a.contacts }

func (a *Adapter) preSolve(shapeIDA, shapeIDB b2.ShapeID, manifold *b2.Manifold, _ any) bool {
	if a.filter == nil {
		return true
	}
	ta, oka := b2.Shape_GetUserData(shapeIDA).(shapeTag)
	tb, okb := b2.Shape_GetUserData(shapeIDB).(shapeTag)
	if !oka || !okb {
		return true // map bounds always collide
	}
	if ta.isCliff && !tb.isCliff {
		return a.filter.AllowBodyCliff(tb.bodyID, ta.cliffID)
	}
	if tb.isCliff && !ta.isCliff {
		return a.filter.AllowBodyCliff(ta.bodyID, tb.cliffID)
	}
	if !ta.isCliff && !tb.isCliff && ta.bodyID != 0 && tb.bodyID != 0 {
		allow := a.filter.AllowBodyBody(ta.bodyID, tb.bodyID)
		if allow {
			id1, id2 := ta.bodyID, tb.bodyID
			if id1 > id2 {
				id1, id2 = id2, id1
			}
			e1, ok1 := a.bodies[id1]
			e2, ok2 := a.bodies[id2]
			if ok1 && ok2 {
				va := b2.Body_GetLinearVelocity(e1.bodyID)
				vb := b2.Body_GetLinearVelocity(e2.bodyID)
				rel := math.Hypot(float64(va.X-vb.X), float64(va.Y-vb.Y))
				p := contactPair{id1, id2}
				if prev, exists := a.preSolveSpeed[p]; !exists || rel > prev {
					a.preSolveSpeed[p] = rel
				}
			}
		}
		return allow
	}
	return true
}
