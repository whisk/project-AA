package data

import "testing"

func TestLoadEmbedded(t *testing.T) {
	gd, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded failed: %v", err)
	}
	if gd.Physics.TickRate != 30 || gd.Physics.Substeps != 2 {
		t.Fatalf("unexpected tick/substeps: %+v", gd.Physics)
	}
	if _, ok := gd.Surfaces.ByName["deep_water"]; !ok {
		t.Fatalf("missing deep_water surface")
	}
	if _, ok := gd.Surfaces.SurfaceID("water"); !ok {
		t.Fatalf("expected legacy water SurfaceID lookup alias to resolve to deep_water")
	}
	if _, ok := gd.Surfaces.ByName["rock"]; !ok {
		t.Fatalf("missing rock surface")
	}
	if _, ok := gd.Obstacles.Obstacles["rock"]; !ok {
		t.Fatalf("missing rock obstacle")
	}
	if len(gd.Units.Units) < 8 {
		t.Fatalf("expected 8 unit/building defs, got %d", len(gd.Units.Units))
	}
	if gd.Economy.MaxDefencesPerSector != 3 {
		t.Fatalf("unexpected max defences: %d", gd.Economy.MaxDefencesPerSector)
	}
	maps := ListEmbeddedMaps()
	if len(maps) < 3 || !HasEmbeddedMap("phase1_huge") || !HasEmbeddedMap("phase1_main") {
		t.Fatalf("expected auto-discovered built-in maps, got %v", maps)
	}
	if sketches := ListEmbeddedSketches(); len(sketches) < 3 {
		t.Fatalf("expected auto-discovered built-in sketches, got %v", sketches)
	}
	if frozen, err := LoadFrozenFixture(); err != nil || len(frozen.Units.Units) < 10 {
		t.Fatalf("LoadFrozenFixture failed: %v", err)
	}
}

// TestDataSchemaInvariants enforces strict cross-file referential integrity and physical sanity
// across units.json, weapons.json, surfaces.json, obstacles.json, and physics.json.
func TestDataSchemaInvariants(t *testing.T) {
	gd, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded failed: %v", err)
	}

	// 1. Physics sanity
	if gd.Physics.Gravity <= 0 || gd.Physics.GentleMaxSlope <= 0 || gd.Physics.MaxSlope <= gd.Physics.GentleMaxSlope {
		t.Fatalf("invalid physics slope/gravity config: %+v", gd.Physics)
	}
	if gd.Physics.MaxSlopeFor(LocomotionWheels) >= gd.Physics.MaxSlopeFor(LocomotionTracks) ||
		gd.Physics.MaxSlopeFor(LocomotionTracks) >= gd.Physics.MaxSlopeFor(LocomotionFoot) {
		t.Fatalf("expected maxSlope ordering wheels < tracks < foot, got %+v", gd.Physics.Locomotion)
	}
	if gd.Physics.WaterLevel <= 0 || gd.Physics.WaterSinkSeconds <= 0 {
		t.Fatalf("invalid water config: %+v", gd.Physics)
	}

	// 2. Weapons invariants
	if gd.Weapons.FacingArmor.Front <= 0 || gd.Weapons.FacingArmor.Side < gd.Weapons.FacingArmor.Front || gd.Weapons.FacingArmor.Rear < gd.Weapons.FacingArmor.Side {
		t.Fatalf("expected directional armor Front <= Side <= Rear, got %+v", gd.Weapons.FacingArmor)
	}
	if gd.Weapons.HighGroundRangeBonusPerUnit < 0 || gd.Weapons.HighGroundRangeBonusCap < 0 {
		t.Fatalf("invalid high-ground range bonus config: perUnit=%.4f cap=%.4f",
			gd.Weapons.HighGroundRangeBonusPerUnit, gd.Weapons.HighGroundRangeBonusCap)
	}
	acc := gd.Weapons.Accuracy
	if acc.ZeroInFactorPerShot <= 0 || acc.ZeroInFactorPerShot >= 1.0 || acc.ZeroInMinMult <= 0 || acc.ZeroInMinMult > 1.0 {
		t.Fatalf("invalid accuracy zero-in config: %+v", acc)
	}
	for key, w := range gd.Weapons.Weapons {
		if w.Range <= 0 || w.MinRange < 0 || w.Range <= w.MinRange {
			t.Errorf("weapon %q invalid range=%.2f minRange=%.2f", key, w.Range, w.MinRange)
		}
		if w.Damage <= 0 || w.ReloadSec <= 0 || w.ShellSpeed <= 0 {
			t.Errorf("weapon %q requires positive damage/reloadSec/shellSpeed, got %+v", key, w)
		}
		if w.SpreadRad < 0 || w.BlastRadius < 0 || w.BlastImpulse < 0 || w.SalvoDelaySec < 0 {
			t.Errorf("weapon %q has negative spread/blast/salvoDelay: %+v", key, w)
		}
		if w.Salvo > 1 && w.SalvoDelaySec > 0 && float64(w.Salvo-1)*w.SalvoDelaySec >= w.ReloadSec {
			t.Errorf("weapon %q staggered salvo duration (%.2fs) must be < reloadSec (%.2fs)",
				key, float64(w.Salvo-1)*w.SalvoDelaySec, w.ReloadSec)
		}
	}

	// 3. Units invariants & weapon cross-references
	validClass := map[SizeClass]bool{SizeXS: true, SizeS: true, SizeM: true, SizeL: true, SizeXL: true}
	wheeledCount := 0
	for key, u := range gd.Units.Units {
		if !validClass[u.Class] {
			t.Errorf("unit %q has unknown class %q", key, u.Class)
		}
		if u.HP <= 0 || u.Radius <= 0 || u.Sight <= 0 {
			t.Errorf("unit %q requires positive HP/Radius/Sight, got %+v", key, u)
		}
		if u.Weapon != "" {
			if _, ok := gd.Weapons.Weapons[u.Weapon]; !ok {
				t.Errorf("unit %q references missing weapon %q", key, u.Weapon)
			}
		}
		if u.IsWheeled() {
			wheeledCount++
			if key != "scout_buggy" {
				t.Errorf("expected only scout_buggy on wheels, got %q", key)
			}
		}
		if !u.Static {
			if u.Locomotion != LocomotionFoot && u.Locomotion != LocomotionWheels && u.Locomotion != LocomotionTracks {
				t.Errorf("mobile unit %q has invalid locomotion %q", key, u.Locomotion)
			}
			if u.Mass <= 0 || u.Speed <= 0 || u.Accel <= 0 || u.Brake <= 0 || u.TurnRate <= 0 {
				t.Errorf("mobile unit %q requires positive mass/speed/accel/brake/turnRate, got %+v", key, u)
			}
			if u.WadeDepth <= 0 {
				t.Errorf("mobile unit %q requires positive wadeDepth", key)
			}
			if !u.IsFoot() && (u.Suspension.Stiffness <= 0 || u.Suspension.Damping <= 0 || u.Suspension.Travel <= 0) {
				t.Errorf("mobile vehicle %q requires valid suspension config, got %+v", key, u.Suspension)
			}
		} else if u.Locomotion != LocomotionStatic {
			t.Errorf("static unit %q must have locomotion=static, got %q", key, u.Locomotion)
		}
	}
	if wheeledCount != 1 {
		t.Errorf("expected exactly 1 wheeled unit (scout_buggy), got %d", wheeledCount)
	}

	// 4. Surfaces invariants
	for _, s := range gd.Surfaces.Surfaces {
		if s.Name == "" || s.Friction <= 0 || s.Roughness < 0 || s.Roughness > 1.0 {
			t.Errorf("surface %q invalid friction/roughness: %+v", s.Name, s)
		}
		for _, loc := range AllMobileLocomotions {
			sp := s.SpeedFor(loc)
			if sp < 0 || sp > MaxSurfaceSpeedCap {
				t.Errorf("surface %q %s speed %.3f exceeds [0, %.2f]", s.Name, loc, sp, MaxSurfaceSpeedCap)
			}
		}
		switch s.Name {
		case "deep_water":
			if s.AnyPassable() {
				t.Errorf("deep_water must have 0 speed for all locomotions: %+v", s.Speed)
			}
		case "swamp":
			if s.PassableFor(LocomotionWheels) || !s.PassableFor(LocomotionFoot) || !s.PassableFor(LocomotionTracks) {
				t.Errorf("swamp must block wheels (0) and allow foot/tracks (>0): %+v", s.Speed)
			}
		case "lava":
			if s.DPS <= 0 || !s.PassableFor(LocomotionFoot) || !s.PassableFor(LocomotionWheels) || !s.PassableFor(LocomotionTracks) {
				t.Errorf("lava must be slow (>0 speed) and damaging (DPS>0): %+v", s)
			}
		case "road", "concrete":
			if s.Speed.Foot != 0.95 || s.Speed.Wheels != 0.95 || s.Speed.Tracks != 0.95 {
				t.Errorf("%s expected 0.95 speed across all locomotions, got %+v", s.Name, s.Speed)
			}
		}
	}
}
