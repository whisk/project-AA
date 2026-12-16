package data

import "fmt"

// RGB is an 8-bit colour triple stored in JSON.
type RGB [3]uint8

// MaxSurfaceSpeedCap is the maximum allowed terrain surface speed multiplier
// (> 0.95 is reserved for future special surfaces/boosts).
const MaxSurfaceSpeedCap = 0.95

// SurfaceSpeed holds speed multipliers by ground locomotion type (0 = impassable for that type).
type SurfaceSpeed struct {
	Foot   float64 `json:"foot"`
	Wheels float64 `json:"wheels"`
	Tracks float64 `json:"tracks"`
}

// For returns the speed multiplier for locomotion type loc (0 if impassable or static).
func (sp SurfaceSpeed) For(loc LocomotionType) float64 {
	switch loc {
	case LocomotionFoot:
		return sp.Foot
	case LocomotionWheels:
		return sp.Wheels
	case LocomotionTracks:
		return sp.Tracks
	default:
		return 0
	}
}

// SurfaceDef describes a terrain surface type.
// All surfaces are structurally unified: a surface is passable to a locomotion type iff Speed.For(loc) > 0.
type SurfaceDef struct {
	ID        uint8        `json:"id"`
	Name      string       `json:"name"`
	Friction  float64      `json:"friction"`
	Roughness float64      `json:"roughness"` // 0.0 (glass-smooth) .. 1.0 (heavy rubble)
	DPS       float64      `json:"dps"`
	Speed     SurfaceSpeed `json:"speed"`
}

// SpeedFor returns the terrain speed multiplier for locomotion type loc.
func (s SurfaceDef) SpeedFor(loc LocomotionType) float64 {
	return s.Speed.For(loc)
}

// PassableFor reports whether locomotion type loc has non-zero speed on surface s.
func (s SurfaceDef) PassableFor(loc LocomotionType) bool {
	return s.Speed.For(loc) > 0
}

// AnyPassable reports whether at least one mobile locomotion type can traverse surface s.
func (s SurfaceDef) AnyPassable() bool {
	return s.Speed.Foot > 0 || s.Speed.Wheels > 0 || s.Speed.Tracks > 0
}

// IsDeepWater reports whether surface s represents deep water (surface ID 7 / "deep_water" / legacy "water").
func (s SurfaceDef) IsDeepWater() bool {
	return s.Name == "deep_water" || s.Name == "water"
}

// BiomeDef holds rendering colours and base surface for a biome.
type BiomeDef struct {
	BaseSurface string         `json:"baseSurface"`
	Colors      map[string]RGB `json:"colors"`
	HighTint    RGB            `json:"highTint"`
	CliffEdge   RGB            `json:"cliffEdge"`
	WaterDeep   RGB            `json:"waterDeep"`
}

// SurfacesConfig holds all surface types and biome palettes.
type SurfacesConfig struct {
	Surfaces []SurfaceDef        `json:"surfaces"`
	Biomes   map[string]BiomeDef `json:"biomes"`

	ByName map[string]SurfaceDef `json:"-"`
	ByID   []SurfaceDef          `json:"-"`
}

// SurfaceID returns the numeric surface ID for name, or 0 if unknown.
// Supports legacy "water" lookups transparently as an alias for "deep_water".
func (s *SurfacesConfig) SurfaceID(name string) (uint8, bool) {
	if def, ok := s.ByName[name]; ok {
		return def.ID, true
	}
	if name == "water" {
		if def, ok := s.ByName["deep_water"]; ok {
			return def.ID, true
		}
	}
	return 0, false
}

// Biome returns the biome palette by name, falling back to temperate.
func (s *SurfacesConfig) Biome(name string) BiomeDef {
	if b, ok := s.Biomes[name]; ok {
		return b
	}
	return s.Biomes["temperate"]
}

func (gd *GameData) validateSurfaces() error {
	if len(gd.Surfaces.Surfaces) == 0 {
		return fmt.Errorf("surfaces: empty surface list")
	}
	gd.Surfaces.ByName = make(map[string]SurfaceDef, len(gd.Surfaces.Surfaces)+1)
	maxID := uint8(0)
	for i := range gd.Surfaces.Surfaces {
		s := &gd.Surfaces.Surfaces[i]
		if s.Name == "" {
			return fmt.Errorf("surfaces: surface %d has empty name", s.ID)
		}
		for _, loc := range AllMobileLocomotions {
			v := s.Speed.For(loc)
			if v < 0 || v > MaxSurfaceSpeedCap+1e-9 {
				return fmt.Errorf("surfaces: surface %q %s speed %.3f out of [0, %.2f]", s.Name, loc, v, MaxSurfaceSpeedCap)
			}
		}
		if _, dup := gd.Surfaces.ByName[s.Name]; dup {
			return fmt.Errorf("surfaces: duplicate surface name %q", s.Name)
		}
		gd.Surfaces.ByName[s.Name] = *s
		if s.ID > maxID {
			maxID = s.ID
		}
	}
	// Alias "water" -> "deep_water" in ByName if not separately defined so legacy map/biome lookups remain seamless.
	if dw, ok := gd.Surfaces.ByName["deep_water"]; ok {
		if _, hasWater := gd.Surfaces.ByName["water"]; !hasWater {
			gd.Surfaces.ByName["water"] = dw
		}
	}
	gd.Surfaces.ByID = make([]SurfaceDef, int(maxID)+1)
	seenID := make([]bool, int(maxID)+1)
	for _, s := range gd.Surfaces.Surfaces {
		if seenID[s.ID] {
			return fmt.Errorf("surfaces: duplicate surface id %d", s.ID)
		}
		seenID[s.ID] = true
		gd.Surfaces.ByID[s.ID] = s
	}
	if len(gd.Surfaces.Biomes) == 0 {
		return fmt.Errorf("surfaces: no biomes defined")
	}
	for bName, b := range gd.Surfaces.Biomes {
		if _, ok := gd.Surfaces.ByName[b.BaseSurface]; !ok {
			return fmt.Errorf("biome %q: unknown baseSurface %q", bName, b.BaseSurface)
		}
		// Ensure both "deep_water" and "water" palette keys resolve consistently.
		if dwCol, hasDW := b.Colors["deep_water"]; hasDW {
			if _, hasW := b.Colors["water"]; !hasW {
				b.Colors["water"] = dwCol
			}
		} else if wCol, hasW := b.Colors["water"]; hasW {
			b.Colors["deep_water"] = wCol
		}
		gd.Surfaces.Biomes[bName] = b
	}
	return nil
}
