package sim

import (
	"math"

	"github.com/whisk/project-aa/sim/phys"
	"github.com/whisk/project-aa/vec"
)

// spawnMapObstacles populates map rock formations and loose boulders from ter.Meta.Obstacles
// as real destructible simulation entities (large outcrops static & high-HP; smaller stones
// dynamic, pushable, and rollable).
func (w *World) spawnMapObstacles() {
	rockDef := w.gd.Obstacles.Obstacles["rock"]
	boulderDef := w.gd.Obstacles.Obstacles["boulder"]
	baseRockHP := rockDef.HP
	if baseRockHP <= 0 {
		baseRockHP = 600
	}
	baseBoulderHP := boulderDef.HP
	if baseBoulderHP <= 0 {
		baseBoulderHP = 250
	}
	baseBoulderMass := boulderDef.Mass
	if baseBoulderMass <= 0 {
		baseBoulderMass = 85
	}

	for _, obs := range w.ter.Meta.Obstacles {
		if obs.Type != "rock" && obs.Type != "boulder" && obs.Type != "building" {
			continue
		}
		if len(obs.Polygon) < 3 {
			continue
		}
		local := make([]vec.Vec2, len(obs.Polygon))
		worldPoly := make([]vec.Vec2, len(obs.Polygon))
		maxR := obs.Scale
		if maxR < 0.8 {
			maxR = 1.0
		}
		minLX, maxLX := 1e9, -1e9
		minLY, maxLY := 1e9, -1e9
		for i, p := range obs.Polygon {
			worldPoly[i] = p
			rel := p.Sub(obs.Pos)
			local[i] = rel
			if rel.X < minLX {
				minLX = rel.X
			}
			if rel.X > maxLX {
				maxLX = rel.X
			}
			if rel.Y < minLY {
				minLY = rel.Y
			}
			if rel.Y > maxLY {
				maxLY = rel.Y
			}
			if d := rel.Len(); d > maxR {
				maxR = d
			}
		}

		if obs.Type == "building" {
			halfW := math.Max(1.0, (maxLX-minLX)*0.5)
			halfH := math.Max(1.0, (maxLY-minLY)*0.5)
			h := obs.Height
			if h <= 0 {
				h = 7.5
			}
			variant := uint8(obs.ID % 3)
			bodyID := w.phys.AddBody(phys.BodySpec{
				Static:      true,
				Shape:       phys.ShapePolygon,
				Radius:      maxR,
				Polygon:     local,
				Pos:         obs.Pos,
				Angle:       0,
				BodyHeight:  h,
				Friction:    0.85,
				Restitution: 0.05,
			})
			st, _ := w.phys.Body(bodyID)
			id := w.nextUnitID
			w.nextUnitID++
			u := &Unit{
				ID:           id,
				BodyID:       bodyID,
				Kind:         EntityObstacle,
				TypeKey:      "building",
				Team:         -1,
				Wreck:        true,
				Static:       true,
				PartKind:     PartBuilding,
				BreakTier:    0,
				ShapeVariant: variant,
				Height:       h,
				HalfExtents:  vec.V2(halfW, halfH),
				Polygon:      worldPoly,
				HP:           2500,
				MaxHP:        2500,
				Mass:         5000,
				Radius:       maxR,
				Pos:          st.Pos,
				PrevPos:      st.Pos,
				Z:            st.Z,
				PrevZ:        st.Z,
				Scale:        1.0,
				PrevScale:    1.0,
			}
			w.registerUnit(u)
			continue
		}

		isLooseBoulder := obs.Type == "boulder" || obs.Scale <= 2.4
		ang := float64((obs.ID*37)%360) * 0.0174532925
		variant := uint8(obs.ID % 3)
		h := obs.Height
		if h <= 0 {
			h = maxR * 1.15
		}

		if isLooseBoulder {
			scaleFrac := vec.Clamp(obs.Scale/2.2, 0.55, 1.35)
			mass := baseBoulderMass * scaleFrac
			hp := baseBoulderHP * vec.Clamp(obs.Scale/2.2, 0.70, 1.25)
			bodyID := w.phys.AddBody(phys.BodySpec{
				Static:      false,
				Shape:       phys.ShapeCircle,
				Radius:      maxR * 0.88,
				Pos:         obs.Pos,
				Angle:       ang,
				BodyHeight:  h,
				Mass:        mass,
				Friction:    0.65,
				Restitution: 0.08,
				Rolling:     true,
			})
			st, _ := w.phys.Body(bodyID)
			id := w.nextUnitID
			w.nextUnitID++
			u := &Unit{
				ID:           id,
				BodyID:       bodyID,
				Kind:         EntityObstacle,
				TypeKey:      "boulder",
				Team:         -1,
				Wreck:        true,
				Static:       false,
				PartKind:     PartBoulder,
				BreakTier:    1,
				ShapeVariant: variant,
				Height:       h,
				Polygon:      worldPoly,
				HP:           hp,
				MaxHP:        hp,
				Mass:         mass,
				Radius:       maxR,
				Pos:          st.Pos,
				PrevPos:      st.Pos,
				Z:            st.Z,
				PrevZ:        st.Z,
				Angle:        st.Angle,
				PrevAngle:    st.Angle,
				Scale:        1.0,
				PrevScale:    1.0,
			}
			w.registerUnit(u)
		} else {
			hp := baseRockHP * vec.Clamp(obs.Scale/4.0, 0.70, 1.45)
			bodyID := w.phys.AddBody(phys.BodySpec{
				Static:      true,
				Shape:       phys.ShapePolygon,
				Radius:      maxR,
				Polygon:     local,
				Pos:         obs.Pos,
				Angle:       0,
				BodyHeight:  h,
				Friction:    0.85,
				Restitution: 0.05,
			})
			st, _ := w.phys.Body(bodyID)
			id := w.nextUnitID
			w.nextUnitID++
			u := &Unit{
				ID:           id,
				BodyID:       bodyID,
				Kind:         EntityObstacle,
				TypeKey:      "rock",
				Team:         -1,
				Wreck:        true,
				Static:       true,
				PartKind:     PartRockOutcrop,
				BreakTier:    0,
				ShapeVariant: variant,
				Height:       h,
				Polygon:      worldPoly,
				HP:           hp,
				MaxHP:        hp,
				Mass:         1000,
				Radius:       maxR,
				Pos:          st.Pos,
				PrevPos:      st.Pos,
				Z:            st.Z,
				PrevZ:        st.Z,
				Angle:        ang,
				PrevAngle:    ang,
				Scale:        1.0,
				PrevScale:    1.0,
			}
			w.registerUnit(u)
		}
	}
}

// SpawnBoulder spawns a dynamic, pushable, destructible loose boulder at pos.
func (w *World) SpawnBoulder(pos vec.Vec2, radius, height float64) uint32 {
	if radius <= 0 {
		radius = 2.0 + w.randUnit()*0.65
	}
	if height <= 0 {
		height = radius * (1.05 + w.randUnit()*0.30)
	}
	margin := radius + 2.0
	pos.X = vec.Clamp(pos.X, margin, float64(w.ter.Width-1)-margin)
	pos.Y = vec.Clamp(pos.Y, margin, float64(w.ter.Height-1)-margin)

	boulderDef := w.gd.Obstacles.Obstacles["boulder"]
	baseHP := boulderDef.HP
	if baseHP <= 0 {
		baseHP = 250
	}
	baseMass := boulderDef.Mass
	if baseMass <= 0 {
		baseMass = 85
	}
	scaleFrac := vec.Clamp(radius/2.2, 0.55, 1.4)
	mass := baseMass * scaleFrac
	hp := baseHP * scaleFrac
	ang := w.randUnit() * 2.0 * math.Pi
	variant := uint8(w.nextRand() % 3)

	bodyID := w.phys.AddBody(phys.BodySpec{
		Static:      false,
		Shape:       phys.ShapeCircle,
		Radius:      radius * 0.90,
		Pos:         pos,
		Angle:       ang,
		BodyHeight:  height,
		Mass:        mass,
		Friction:    0.65,
		Restitution: 0.08,
		Rolling:     true,
	})
	st, _ := w.phys.Body(bodyID)
	id := w.nextUnitID
	w.nextUnitID++
	u := &Unit{
		ID:           id,
		BodyID:       bodyID,
		Kind:         EntityObstacle,
		TypeKey:      "boulder",
		Team:         -1,
		Wreck:        true,
		Static:       false,
		PartKind:     PartBoulder,
		BreakTier:    1,
		ShapeVariant: variant,
		Height:       height,
		HP:           hp,
		MaxHP:        hp,
		Mass:         mass,
		Radius:       radius,
		Pos:          st.Pos,
		PrevPos:      st.Pos,
		Z:            st.Z,
		PrevZ:        st.Z,
		Angle:        st.Angle,
		PrevAngle:    st.Angle,
		Scale:        1.0,
		PrevScale:    1.0,
	}
	w.registerUnit(u)
	return id
}
