package chipmunk

import (
	"math"
	"sort"
	"sync"

	"github.com/jakecoffman/cp/v2"
	"github.com/whisk/project-aa/sim/phys"
	"github.com/whisk/project-aa/vec"
)

// bodyCreateMu guards cp.NewBody / cp.NewStaticBody against cp's non-atomic debug bodyCur counter
// when independent worlds are constructed concurrently across goroutines.
var bodyCreateMu sync.Mutex

const (
	collTypeBody  cp.CollisionType = 1
	collTypeCliff cp.CollisionType = 2
	collTypeWall  cp.CollisionType = 3
)

type shapeTag struct {
	isCliff bool
	bodyID  phys.BodyID
	cliffID phys.CliffID
}

type cpEntry struct {
	body      *cp.Body
	shape     *cp.Shape
	static    bool
	linDamp   float64
	angDamp   float64
}

// Adapter implements phys.Backend on top of jakecoffman/cp/v2 (Chipmunk2D in pure Go, float64).
type Adapter struct {
	space    *cp.Space
	filter   phys.ContactFilter
	bodies   map[phys.BodyID]*cpEntry
	order    []phys.BodyID
	contacts []phys.ContactEvent
}

// New creates a new Chipmunk2D backend instance.
func New() phys.Backend {
	space := cp.NewSpace()
	space.Iterations = 12
	space.SetGravity(cp.Vector{X: 0, Y: 0})
	space.SetCollisionSlop(0.04)

	a := &Adapter{
		space:  space,
		bodies: make(map[phys.BodyID]*cpEntry, 256),
	}

	// Body-vs-Body pre-solve handler (vertical overlap check + contact recording)
	hBB := space.NewCollisionHandler(collTypeBody, collTypeBody)
	hBB.PreSolveFunc = a.preSolveBodyBody

	// Body-vs-Cliff pre-solve handler (one-way cliff check)
	hBC := space.NewCollisionHandler(collTypeBody, collTypeCliff)
	hBC.PreSolveFunc = a.preSolveBodyCliff

	return a
}

func (a *Adapter) Name() string { return "chipmunk" }

func (a *Adapter) SetFilter(f phys.ContactFilter) { a.filter = f }

func (a *Adapter) Destroy() {
	a.space = nil
	a.bodies = nil
}

func (a *Adapter) AddBounds(width, height float64) {
	corners := [4][2]cp.Vector{
		{{X: 0, Y: 0}, {X: width, Y: 0}},
		{{X: width, Y: 0}, {X: width, Y: height}},
		{{X: width, Y: height}, {X: 0, Y: height}},
		{{X: 0, Y: height}, {X: 0, Y: 0}},
	}
	for _, c := range corners {
		seg := cp.NewSegment(a.space.StaticBody, c[0], c[1], 0.25)
		seg.SetFriction(0.3)
		seg.SetElasticity(0.05)
		seg.SetCollisionType(collTypeWall)
		a.space.AddShape(seg)
	}
}

func (a *Adapter) AddCliff(id phys.CliffID, p1, p2 vec.Vec2) {
	seg := cp.NewSegment(a.space.StaticBody, cp.Vector{X: p1.X, Y: p1.Y}, cp.Vector{X: p2.X, Y: p2.Y}, 0.20)
	seg.SetFriction(0.4)
	seg.SetElasticity(0.05)
	seg.SetCollisionType(collTypeCliff)
	seg.UserData = shapeTag{isCliff: true, cliffID: id}
	a.space.AddShape(seg)
}

func (a *Adapter) AddBody(spec phys.BodySpec) {
	var body *cp.Body
	if spec.Static {
		bodyCreateMu.Lock()
		body = cp.NewStaticBody()
		bodyCreateMu.Unlock()
		body.SetPosition(cp.Vector{X: spec.Pos.X, Y: spec.Pos.Y})
		body.SetAngle(spec.Angle)
		a.space.AddBody(body)
	} else {
		mass := math.Max(1.0, spec.Mass)
		r := math.Max(0.3, spec.Radius)
		moment := 0.5 * mass * r * r
		bodyCreateMu.Lock()
		body = cp.NewBody(mass, moment)
		bodyCreateMu.Unlock()
		body.SetPosition(cp.Vector{X: spec.Pos.X, Y: spec.Pos.Y})
		body.SetAngle(spec.Angle)
		a.space.AddBody(body)
	}

	var shape *cp.Shape
	switch spec.Shape {
	case phys.ShapeBox:
		w := math.Max(0.4, spec.HalfExtents.X*2.0)
		h := math.Max(0.4, spec.HalfExtents.Y*2.0)
		shape = cp.NewBox(body, w, h, 0.05)
	case phys.ShapePolygon:
		if len(spec.Polygon) >= 3 {
			verts := make([]cp.Vector, len(spec.Polygon))
			for i, p := range spec.Polygon {
				verts[i] = cp.Vector{X: p.X, Y: p.Y}
			}
			shape = cp.NewPolyShape(body, len(verts), verts, cp.NewTransformIdentity(), 0.05)
		} else {
			shape = cp.NewCircle(body, math.Max(0.2, spec.Radius), cp.Vector{})
		}
	default:
		shape = cp.NewCircle(body, math.Max(0.2, spec.Radius), cp.Vector{})
	}

	shape.SetFriction(spec.Friction)
	shape.SetElasticity(spec.Restitution)
	shape.SetCollisionType(collTypeBody)
	shape.UserData = shapeTag{bodyID: spec.ID}
	a.space.AddShape(shape)

	ent := &cpEntry{
		body:    body,
		shape:   shape,
		static:  spec.Static,
		linDamp: 0.8,
		angDamp: 2.5,
	}
	if !spec.Static {
		// Custom per-body linear and angular damping inside Chipmunk's velocity integrator
		body.SetVelocityUpdateFunc(func(b *cp.Body, gravity cp.Vector, _ float64, dt float64) {
			ld := math.Exp(-ent.linDamp * dt)
			extraAng := math.Exp(-(ent.angDamp - ent.linDamp) * dt)
			b.UpdateVelocity(gravity, ld, dt)
			b.SetAngularVelocity(b.AngularVelocity() * extraAng)
		})
	}

	a.bodies[spec.ID] = ent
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
	a.space.RemoveShape(ent.shape)
	a.space.RemoveBody(ent.body)
}

func (a *Adapter) ApplyForce(id phys.BodyID, force vec.Vec2) {
	if ent, ok := a.bodies[id]; ok && !ent.static {
		ent.body.SetForce(ent.body.Force().Add(cp.Vector{X: force.X, Y: force.Y}))
	}
}

func (a *Adapter) ApplyImpulse(id phys.BodyID, impulse, worldPoint vec.Vec2) {
	if ent, ok := a.bodies[id]; ok && !ent.static {
		ent.body.ApplyImpulseAtWorldPoint(
			cp.Vector{X: impulse.X, Y: impulse.Y},
			cp.Vector{X: worldPoint.X, Y: worldPoint.Y},
		)
	}
}

func (a *Adapter) ApplyTorque(id phys.BodyID, torque float64) {
	if ent, ok := a.bodies[id]; ok && !ent.static {
		ent.body.SetTorque(ent.body.Torque() + torque)
	}
}

func (a *Adapter) ApplyAngularImpulse(id phys.BodyID, impulse float64) {
	if ent, ok := a.bodies[id]; ok && !ent.static {
		ent.body.SetAngularVelocity(ent.body.AngularVelocity() + impulse/ent.body.Moment())
	}
}

func (a *Adapter) SetDamping(id phys.BodyID, linear, angular float64) {
	if ent, ok := a.bodies[id]; ok && !ent.static {
		ent.linDamp = linear
		ent.angDamp = angular
	}
}

func (a *Adapter) SetFriction(id phys.BodyID, friction float64) {
	if ent, ok := a.bodies[id]; ok {
		ent.shape.SetFriction(friction)
	}
}

func (a *Adapter) GetState2D(id phys.BodyID) phys.BodyState2D {
	ent, ok := a.bodies[id]
	if !ok {
		return phys.BodyState2D{}
	}
	p := ent.body.Position()
	v := ent.body.Velocity()
	return phys.BodyState2D{
		Pos:    vec.V2(p.X, p.Y),
		Vel:    vec.V2(v.X, v.Y),
		Angle:  ent.body.Angle(),
		AngVel: ent.body.AngularVelocity(),
	}
}

func (a *Adapter) SetState2D(id phys.BodyID, st phys.BodyState2D) {
	ent, ok := a.bodies[id]
	if !ok {
		return
	}
	ent.body.SetPosition(cp.Vector{X: st.Pos.X, Y: st.Pos.Y})
	ent.body.SetAngle(st.Angle)
	if !ent.static {
		ent.body.SetVelocity(st.Vel.X, st.Vel.Y)
		ent.body.SetAngularVelocity(st.AngVel)
	}
}

func (a *Adapter) Step(dt float64) {
	a.contacts = a.contacts[:0]
	a.space.Step(dt)

	// Collect active contacts in deterministic sorted order
	type pair struct{ a, b phys.BodyID }
	seen := make(map[pair]float64)
	for _, id := range a.order {
		ent := a.bodies[id]
		if ent.static {
			continue
		}
		ent.body.EachArbiter(func(arb *cp.Arbiter) {
			sa, sb := arb.Shapes()
			ta, oka := sa.UserData.(shapeTag)
			tb, okb := sb.UserData.(shapeTag)
			if !oka || !okb || ta.isCliff || tb.isCliff || ta.bodyID == 0 || tb.bodyID == 0 {
				return
			}
			id1, id2 := ta.bodyID, tb.bodyID
			if id1 > id2 {
				id1, id2 = id2, id1
			}
			va := a.bodies[id1].body.Velocity()
			vb := a.bodies[id2].body.Velocity()
			rel := math.Hypot(va.X-vb.X, va.Y-vb.Y)
			p := pair{id1, id2}
			if prev, exists := seen[p]; !exists || rel > prev {
				seen[p] = rel
			}
		})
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

func (a *Adapter) preSolveBodyBody(arb *cp.Arbiter, _ *cp.Space, _ any) bool {
	if a.filter == nil {
		return true
	}
	sa, sb := arb.Shapes()
	ta, oka := sa.UserData.(shapeTag)
	tb, okb := sb.UserData.(shapeTag)
	if !oka || !okb || ta.bodyID == 0 || tb.bodyID == 0 {
		return true
	}
	return a.filter.AllowBodyBody(ta.bodyID, tb.bodyID)
}

func (a *Adapter) preSolveBodyCliff(arb *cp.Arbiter, _ *cp.Space, _ any) bool {
	if a.filter == nil {
		return true
	}
	sa, sb := arb.Shapes()
	ta, oka := sa.UserData.(shapeTag)
	tb, okb := sb.UserData.(shapeTag)
	if !oka || !okb {
		return true
	}
	if ta.isCliff && !tb.isCliff {
		return a.filter.AllowBodyCliff(tb.bodyID, ta.cliffID)
	}
	if tb.isCliff && !ta.isCliff {
		return a.filter.AllowBodyCliff(ta.bodyID, tb.cliffID)
	}
	return true
}
