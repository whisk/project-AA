package sim

import (
	"math"

	"github.com/whisk/project-aa/sim/phys"
	"github.com/whisk/project-aa/vec"
)

// polyLocalHalfExtents computes oriented box half-extents of poly around center rotated by angle.
func polyLocalHalfExtents(center vec.Vec2, angle float64, poly []vec.Vec2, fallbackScale float64) vec.Vec2 {
	if len(poly) < 3 {
		s := math.Max(0.8, fallbackScale)
		return vec.V2(s, s)
	}
	c, s := math.Cos(-angle), math.Sin(-angle)
	minX, maxX := 1e9, -1e9
	minY, maxY := 1e9, -1e9
	for _, p := range poly {
		rel := p.Sub(center)
		lx := rel.X*c - rel.Y*s
		ly := rel.X*s + rel.Y*c
		if lx < minX {
			minX = lx
		}
		if lx > maxX {
			maxX = lx
		}
		if ly < minY {
			minY = ly
		}
		if ly > maxY {
			maxY = ly
		}
	}
	return vec.V2(math.Max(0.45, (maxX-minX)*0.5), math.Max(0.45, (maxY-minY)*0.5))
}

// spawnMapObstacles populates map rock formations, boulders, buildings, ruins, walls, fences,
// tank traps, and standing trees from ter.Meta as real destructible simulation entities.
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
		switch obs.Type {
		case "rock", "boulder", "building", "ruin", "foundation", "bush", "reeds", "wall", "fence", "tank_trap", "fuel_tank", "radio_mast", "cargo_prop":
		default:
			continue
		}
		if len(obs.Polygon) < 3 && obs.Type != "tank_trap" && obs.Type != "bush" && obs.Type != "reeds" && obs.Type != "fuel_tank" && obs.Type != "radio_mast" {
			continue
		}
		local := make([]vec.Vec2, len(obs.Polygon))
		worldPoly := make([]vec.Vec2, len(obs.Polygon))
		maxR := obs.Scale
		if maxR < 0.8 {
			maxR = 1.0
		}
		for i, p := range obs.Polygon {
			worldPoly[i] = p
			rel := p.Sub(obs.Pos)
			local[i] = rel
			if d := rel.Len(); d > maxR {
				maxR = d
			}
		}

		if obs.Type == "bush" || obs.Type == "reeds" {
			oDef := w.gd.Obstacles.Obstacles[obs.Type]
			h := obs.Height
			if h <= 0 {
				h = oDef.Height
				if h <= 0 {
					if obs.Type == "reeds" {
						h = 2.2
					} else {
						h = 1.8
					}
				}
			}
			hp := oDef.HP
			if hp <= 0 {
				if obs.Type == "reeds" {
					hp = 14
				} else {
					hp = 18
				}
			}
			r := obs.Scale
			if r <= 0.4 {
				r = 1.65
			}
			variant := uint8(obs.ID % 4)
			partKind := PartBush
			if obs.Type == "reeds" {
				variant = uint8(obs.ID % 3)
				partKind = PartReeds
			}
			if obs.Variant > 0 {
				variant = uint8(obs.Variant)
			}
			z := w.ter.HeightAt(obs.Pos.X, obs.Pos.Y)
			id := w.nextUnitID
			w.nextUnitID++
			u := &Unit{
				ID:           id,
				BodyID:       0, // zero rigid collision: all vehicles S-XL drive through & crush freely!
				Kind:         EntityObstacle,
				TypeKey:      obs.Type,
				Team:         -1,
				Wreck:        true,
				Static:       true,
				PartKind:     partKind,
				BreakTier:    0,
				ShapeVariant: variant,
				Height:       h,
				HP:           hp,
				MaxHP:        hp,
				Mass:         40,
				Radius:       r,
				Pos:          obs.Pos,
				PrevPos:      obs.Pos,
				Z:            z,
				PrevZ:        z,
				Angle:        obs.Rotation,
				PrevAngle:    obs.Rotation,
				Scale:        1.0,
				PrevScale:    1.0,
			}
			w.registerUnit(u)
			continue
		}

		if obs.Type == "building" || obs.Type == "ruin" || obs.Type == "foundation" || obs.Type == "wall" || obs.Type == "fence" || obs.Type == "cargo_prop" {
			halfExt := polyLocalHalfExtents(obs.Pos, obs.Rotation, obs.Polygon, obs.Scale)
			oDef := w.gd.Obstacles.Obstacles[obs.Type]
			h := obs.Height
			if h <= 0 {
				if oDef.Height > 0 {
					h = oDef.Height
				} else {
					h = 7.5
				}
			}
			hp := oDef.HP
			if hp <= 0 {
				switch obs.Type {
				case "building":
					hp = 1800
				case "ruin":
					hp = 750
				case "foundation":
					hp = 320
				case "wall":
					hp = 450
				case "fence":
					hp = 60
				case "cargo_prop":
					hp = 220
				}
			}
			// Scale tiny guard booth / kiosk HP proportionally so small booths break much faster than full factories.
			if (obs.Type == "building" || obs.Type == "ruin") && halfExt.X <= 3.2 && halfExt.Y <= 3.2 {
				hp *= 0.30
			}
			var pk PartKind
			passFoot := false
			switch obs.Type {
			case "building":
				pk = PartBuilding
			case "ruin":
				pk = PartRuin
			case "foundation":
				pk = PartFoundation
				passFoot = true
			case "wall":
				pk = PartWall
			case "fence":
				pk = PartFence
			case "cargo_prop":
				pk = PartCargoProp
			}
			variant := uint8(obs.ID % 9)
			if obs.Type == "cargo_prop" {
				variant = uint8(obs.Variant % 4)
			} else if obs.Variant > 0 {
				variant = uint8(obs.Variant)
			}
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
				PassByFoot:  passFoot,
			})
			st, _ := w.phys.Body(bodyID)
			id := w.nextUnitID
			w.nextUnitID++
			u := &Unit{
				ID:           id,
				BodyID:       bodyID,
				Kind:         EntityObstacle,
				TypeKey:      obs.Type,
				Team:         -1,
				Wreck:        true,
				Static:       true,
				PartKind:     pk,
				BreakTier:    0,
				ShapeVariant: variant,
				Height:       h,
				HalfExtents:  halfExt,
				Polygon:      worldPoly,
				HP:           hp,
				MaxHP:        hp,
				Mass:         5000,
				Radius:       maxR,
				Pos:          st.Pos,
				PrevPos:      st.Pos,
				Z:            st.Z,
				PrevZ:        st.Z,
				Angle:        obs.Rotation,
				PrevAngle:    obs.Rotation,
				Scale:        1.0,
				PrevScale:    1.0,
			}
			w.registerUnit(u)
			continue
		}

		if obs.Type == "fuel_tank" || obs.Type == "radio_mast" {
			oDef := w.gd.Obstacles.Obstacles[obs.Type]
			h := obs.Height
			if h <= 0 {
				h = oDef.Height
			}
			hp := oDef.HP
			pk := PartFuelTank
			r := obs.Scale
			if obs.Type == "radio_mast" {
				pk = PartRadioMast
				if h <= 0 {
					h = 14.5
				}
				if hp <= 0 {
					hp = 180
				}
				if r <= 0.4 {
					r = 1.8
				}
			} else {
				if h <= 0 {
					h = 5.8
				}
				if hp <= 0 {
					hp = 140
				}
				if r <= 0.4 {
					r = 2.6
				}
			}
			bodyID := w.phys.AddBody(phys.BodySpec{
				Static:      true,
				Shape:       phys.ShapeCircle,
				Radius:      r,
				Pos:         obs.Pos,
				Angle:       obs.Rotation,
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
				TypeKey:      obs.Type,
				Team:         -1,
				Wreck:        true,
				Static:       true,
				PartKind:     pk,
				BreakTier:    0,
				ShapeVariant: uint8(obs.Variant % 2),
				Height:       h,
				Polygon:      worldPoly,
				HP:           hp,
				MaxHP:        hp,
				Mass:         3000,
				Radius:       r,
				Pos:          st.Pos,
				PrevPos:      st.Pos,
				Z:            st.Z,
				PrevZ:        st.Z,
				Angle:        obs.Rotation,
				PrevAngle:    obs.Rotation,
				Scale:        1.0,
				PrevScale:    1.0,
			}
			w.registerUnit(u)
			continue
		}

		if obs.Type == "tank_trap" {
			oDef := w.gd.Obstacles.Obstacles["tank_trap"]
			h := obs.Height
			if h <= 0 {
				h = oDef.Height
				if h <= 0 {
					h = 1.4
				}
			}
			hp := oDef.HP
			if hp <= 0 {
				hp = 250
			}
			r := obs.Scale
			if r <= 0.4 {
				r = 1.25
			}
			bodyID := w.phys.AddBody(phys.BodySpec{
				Static:      true,
				Shape:       phys.ShapeCircle,
				Radius:      r,
				Pos:         obs.Pos,
				Angle:       obs.Rotation,
				BodyHeight:  h,
				Friction:    0.90,
				Restitution: 0.05,
				PassByFoot:  true,
			})
			st, _ := w.phys.Body(bodyID)
			id := w.nextUnitID
			w.nextUnitID++
			u := &Unit{
				ID:           id,
				BodyID:       bodyID,
				Kind:         EntityObstacle,
				TypeKey:      "tank_trap",
				Team:         -1,
				Wreck:        true,
				Static:       true,
				PartKind:     PartTankTrap,
				BreakTier:    0,
				ShapeVariant: uint8(obs.ID % 3),
				Height:       h,
				Polygon:      worldPoly,
				HP:           hp,
				MaxHP:        hp,
				Mass:         2000,
				Radius:       r,
				Pos:          st.Pos,
				PrevPos:      st.Pos,
				Z:            st.Z,
				PrevZ:        st.Z,
				Angle:        obs.Rotation,
				PrevAngle:    obs.Rotation,
				Scale:        1.0,
				PrevScale:    1.0,
			}
			w.registerUnit(u)
			continue
		}

		isLooseBoulder := obs.Type == "boulder" || obs.Scale <= 2.4
		ang := float64((obs.ID*37)%360) * 0.0174532925
		variant := uint8(obs.ID % 6)
		if obs.Variant > 0 {
			variant = uint8(obs.Variant)
		}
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

	// Spawn standing trees from ter.Meta.Trees (blocking S/M, crushable by L/XL, trunk cover vs direct fire)
	treeDef := w.gd.Obstacles.Obstacles["tree"]
	baseTreeHP := treeDef.HP
	if baseTreeHP <= 0 {
		baseTreeHP = 40
	}
	for i, tr := range w.ter.Meta.Trees {
		r := tr.TrunkRadius
		if r < 0.4 {
			r = 0.65
		}
		h := tr.CanopyHeight
		if h <= 0 {
			h = 10.0
		}
		ang := float64((tr.ID*53+i*19)%360) * 0.0174532925
		bodyID := w.phys.AddBody(phys.BodySpec{
			Static:      true,
			Shape:       phys.ShapeCircle,
			Radius:      r,
			Pos:         tr.Pos,
			Angle:       ang,
			BodyHeight:  h,
			Friction:    0.6,
			Restitution: 0.05,
		})
		st, _ := w.phys.Body(bodyID)
		id := w.nextUnitID
		w.nextUnitID++
		u := &Unit{
			ID:           id,
			BodyID:       bodyID,
			Kind:         EntityObstacle,
			TypeKey:      "tree",
			Team:         -1,
			Wreck:        true,
			Static:       true,
			PartKind:     PartTree,
			BreakTier:    0,
			ShapeVariant: treeSpeciesVariant(tr.Species, tr.ID+i),
			Height:       h,
			HP:           baseTreeHP,
			MaxHP:        baseTreeHP,
			Mass:         200,
			Radius:       r,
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

	// Spawn pre-existing destructible battle wrecks (heavily rusted hulls from wars long ago)
	for _, bw := range w.ter.Meta.BattleWrecks {
		if _, ok := w.gd.Units.Units[bw.Type]; !ok {
			continue
		}
		wid := w.SpawnUnit(bw.Type, -1, bw.Pos, bw.Angle, true)
		if wu := w.units[wid]; wu != nil {
			wu.Rusty = true
		}
	}
}

// SpawnTree spawns a standing tree at pos (used by sandbox scenes & tests).
func (w *World) SpawnTree(pos vec.Vec2, trunkRadius, canopyHeight float64) uint32 {
	if trunkRadius <= 0 {
		trunkRadius = 0.65
	}
	if canopyHeight <= 0 {
		canopyHeight = 10.0
	}
	treeDef := w.gd.Obstacles.Obstacles["tree"]
	hp := treeDef.HP
	if hp <= 0 {
		hp = 40
	}
	ang := w.randUnit() * 2.0 * math.Pi
	bodyID := w.phys.AddBody(phys.BodySpec{
		Static:      true,
		Shape:       phys.ShapeCircle,
		Radius:      trunkRadius,
		Pos:         pos,
		Angle:       ang,
		BodyHeight:  canopyHeight,
		Friction:    0.6,
		Restitution: 0.05,
	})
	st, _ := w.phys.Body(bodyID)
	id := w.nextUnitID
	w.nextUnitID++
	u := &Unit{
		ID:           id,
		BodyID:       bodyID,
		Kind:         EntityObstacle,
		TypeKey:      "tree",
		Team:         -1,
		Wreck:        true,
		Static:       true,
		PartKind:     PartTree,
		BreakTier:    0,
		ShapeVariant: uint8(id % 3),
		Height:       canopyHeight,
		HP:           hp,
		MaxHP:        hp,
		Mass:         200,
		Radius:       trunkRadius,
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
	w.onStaticObstacleChanged(u.Pos, math.Max(2.5, trunkRadius*3.2))
	return id
}

// SpawnStaticObstacle spawns a building, ruin, foundation, wall, fence, or tank_trap obstacle dynamically.
func (w *World) SpawnStaticObstacle(obsType string, pos vec.Vec2, angle, halfW, halfH, height float64) uint32 {
	return w.spawnStaticObstacleWithVariant(obsType, pos, angle, halfW, halfH, height, -1)
}

func (w *World) spawnStaticObstacleWithVariant(obsType string, pos vec.Vec2, angle, halfW, halfH, height float64, explicitVariant int) uint32 {
	oDef := w.gd.Obstacles.Obstacles[obsType]
	if height <= 0 {
		height = oDef.Height
		if height <= 0 {
			height = 4.0
		}
	}
	hp := oDef.HP
	if hp <= 0 {
		hp = 400
	}
	var pk PartKind
	passFoot := false
	switch obsType {
	case "ruin":
		pk = PartRuin
	case "foundation":
		pk = PartFoundation
		passFoot = true
	case "wall":
		pk = PartWall
	case "fence":
		pk = PartFence
	case "tank_trap":
		pk = PartTankTrap
		passFoot = true
	default:
		pk = PartBuilding
	}
	id := w.nextUnitID
	w.nextUnitID++
	variant := uint8(id % 5)
	if explicitVariant >= 0 {
		variant = uint8(explicitVariant)
	}

	if pk == PartTankTrap {
		r := math.Max(0.8, halfW)
		bodyID := w.phys.AddBody(phys.BodySpec{
			Static:      true,
			Shape:       phys.ShapeCircle,
			Radius:      r,
			Pos:         pos,
			Angle:       angle,
			BodyHeight:  height,
			Friction:    0.90,
			Restitution: 0.05,
			PassByFoot:  true,
		})
		st, _ := w.phys.Body(bodyID)
		u := &Unit{
			ID:           id,
			BodyID:       bodyID,
			Kind:         EntityObstacle,
			TypeKey:      obsType,
			Team:         -1,
			Wreck:        true,
			Static:       true,
			PartKind:     pk,
			ShapeVariant: uint8(id % 3),
			Height:       height,
			HP:           hp,
			MaxHP:        hp,
			Mass:         2000,
			Radius:       r,
			Pos:          st.Pos,
			PrevPos:      st.Pos,
			Z:            st.Z,
			PrevZ:        st.Z,
			Angle:        angle,
			PrevAngle:    angle,
			Scale:        1.0,
			PrevScale:    1.0,
		}
		w.registerUnit(u)
		w.onStaticObstacleChanged(u.Pos, u.Radius)
		return id
	}

	c, s := math.Cos(angle), math.Sin(angle)
	corners := [4]vec.Vec2{
		vec.V2(-halfW, -halfH),
		vec.V2(halfW, -halfH),
		vec.V2(halfW, halfH),
		vec.V2(-halfW, halfH),
	}
	local := make([]vec.Vec2, 4)
	worldPoly := make([]vec.Vec2, 4)
	for i, lc := range corners {
		rx := lc.X*c - lc.Y*s
		ry := lc.X*s + lc.Y*c
		local[i] = vec.V2(rx, ry)
		worldPoly[i] = pos.Add(local[i])
	}
	maxR := math.Hypot(halfW, halfH)
	bodyID := w.phys.AddBody(phys.BodySpec{
		Static:      true,
		Shape:       phys.ShapePolygon,
		Radius:      maxR,
		Polygon:     local,
		Pos:         pos,
		Angle:       0,
		BodyHeight:  height,
		Friction:    0.85,
		Restitution: 0.05,
		PassByFoot:  passFoot,
	})
	st, _ := w.phys.Body(bodyID)
	u := &Unit{
		ID:           id,
		BodyID:       bodyID,
		Kind:         EntityObstacle,
		TypeKey:      obsType,
		Team:         -1,
		Wreck:        true,
		Static:       true,
		PartKind:     pk,
		ShapeVariant: variant,
		Height:       height,
		HalfExtents:  vec.V2(halfW, halfH),
		Polygon:      worldPoly,
		HP:           hp,
		MaxHP:        hp,
		Mass:         5000,
		Radius:       maxR,
		Pos:          st.Pos,
		PrevPos:      st.Pos,
		Z:            st.Z,
		PrevZ:        st.Z,
		Angle:        angle,
		PrevAngle:    angle,
		Scale:        1.0,
		PrevScale:    1.0,
	}
	w.registerUnit(u)
	w.onStaticObstacleChanged(u.Pos, u.Radius)
	return id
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

// stepObstacleCrushing lets heavy vehicles (L/XL for trees & fences, XL for walls, driven by
// obstacles.json crushClasses) knock down and crush static obstacles on contact with a brief
// momentum dip, opening lanes in NavGrid and occluders for smaller vehicles to follow.
func (w *World) stepObstacleCrushing() {
	var crushables []*Unit
	for _, id := range w.order {
		u := w.units[id]
		if !u.Static || !u.Kind.IsObstacle() {
			continue
		}
		if u.PartKind == PartTree || u.PartKind == PartFence || u.PartKind == PartWall ||
			u.PartKind == PartFoundation || u.PartKind == PartBush || u.PartKind == PartReeds {
			crushables = append(crushables, u)
		}
	}
	if len(crushables) == 0 {
		return
	}

	var crushed []uint32
	for _, vid := range w.order {
		veh := w.units[vid]
		if !veh.Kind.IsVehicle() || veh.Airborne || veh.Sinking || veh.HP <= 0 {
			continue
		}
		uDef := w.gd.Units.Units[veh.TypeKey]
		if uDef.Robot {
			continue // XS robots walk cleanly through trees/bushes/foundations without crushing them
		}
		// Require forward/active motion or drive command so a parked unit doesn't crush things behind it
		st, ok := w.phys.Body(veh.BodyID)
		if !ok || (!st.HasDrive && veh.Vel.LenSq() < 0.25) {
			continue
		}
		for _, obs := range crushables {
			if obs.HP <= 0 {
				continue
			}
			// Only tracked L/XL crush trees/fences/walls/foundations; ALL vehicles S..XL (incl. wheeled) crush bushes & reeds!
			if obs.PartKind != PartBush && obs.PartKind != PartReeds && (uDef.IsWheeled() || (uDef.Class != "L" && uDef.Class != "XL")) {
				continue
			}
			oDef, hasDef := w.gd.Obstacles.Obstacles[obs.TypeKey]
			if !hasDef || len(oDef.CrushClasses) == 0 {
				continue
			}
			canCrush := false
			for _, cc := range oDef.CrushClasses {
				if cc == uDef.Class {
					canCrush = true
					break
				}
			}
			if !canCrush {
				continue
			}

			hit := false
			if obs.PartKind.IsBoxObstacle() && obs.HalfExtents.X > 0 && obs.HalfExtents.Y > 0 {
				// Quick bounding reject then exact oriented-box distance check
				maxR := veh.Radius + obs.Radius + 0.6
				if veh.Pos.DistSq(obs.Pos) <= maxR*maxR {
					rel := veh.Pos.Sub(obs.Pos)
					c, s := math.Cos(-obs.Angle), math.Sin(-obs.Angle)
					lx := rel.X*c - rel.Y*s
					ly := rel.X*s + rel.Y*c
					dx := math.Max(0, math.Abs(lx)-obs.HalfExtents.X)
					dy := math.Max(0, math.Abs(ly)-obs.HalfExtents.Y)
					hit = dx*dx+dy*dy <= (veh.Radius+0.42)*(veh.Radius+0.42)
				}
			} else {
				reach := veh.Radius + obs.Radius + 0.45
				hit = veh.Pos.DistSq(obs.Pos) <= reach*reach
			}
			if !hit {
				continue
			}

			pushDir := obs.Pos.Sub(veh.Pos)
			if pushDir.LenSq() < 1e-4 {
				pushDir = vec.FromAngle(veh.Angle)
			} else {
				pushDir = pushDir.Norm()
			}
			obs.HP = 0
			obs.lastBreakCause = BreakImpact
			obs.lastHitDir = pushDir
			obs.lastHitStrength = 0.55
			crushed = append(crushed, obs.ID)

			// Apply subtle realistic momentum dip + suspension bump on the crushing vehicle
			damp := 0.10
			if obs.PartKind == PartWall || obs.PartKind == PartFoundation {
				damp = 0.20
			} else if obs.PartKind == PartBush || obs.PartKind == PartReeds {
				damp = 0.015
			}
			if veh.Vel.LenSq() > 0.25 {
				w.phys.ApplyBodyImpulse(veh.BodyID, veh.Vel.Scale(-veh.Mass*damp))
			}
			if obs.PartKind != PartBush && obs.PartKind != PartReeds {
				w.kickRecoilSuspension(veh, veh.Angle, 18.0)
			}
		}
	}

	for _, oid := range crushed {
		if obs := w.units[oid]; obs != nil && obs.Static {
			w.breakApart(oid, BreakImpact)
		}
	}
}

func treeSpeciesVariant(species string, fallbackIdx int) uint8 {
	switch species {
	case "pine":
		return 0
	case "oak":
		return 1
	case "cypress":
		return 2
	case "willow":
		return 3
	case "birch":
		return 4
	case "snag":
		return 5
	default:
		if fallbackIdx < 0 {
			fallbackIdx = -fallbackIdx
		}
		return uint8(fallbackIdx % 3)
	}
}
