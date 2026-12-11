package data

import "fmt"

// RGB is an 8-bit colour triple stored in JSON.
type RGB [3]uint8

// SurfaceSpeed holds speed multipliers by size class and wheeled modifier.
type SurfaceSpeed struct {
	XS      float64 `json:"XS,omitempty"`
	S       float64 `json:"S"`
	M       float64 `json:"M"`
	L       float64 `json:"L"`
	XL      float64 `json:"XL"`
	Wheeled float64 `json:"wheeled"`
}

// SurfaceDef describes a terrain surface type.
type SurfaceDef struct {
	ID        uint8        `json:"id"`
	Name      string       `json:"name"`
	Passable  bool         `json:"passable"`
	Friction  float64      `json:"friction"`
	Roughness float64      `json:"roughness"` // 0.0 (glass-smooth) .. 1.0 (heavy rubble)
	DPS       float64      `json:"dps"`
	Speed     SurfaceSpeed `json:"speed"`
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
func (s *SurfacesConfig) SurfaceID(name string) (uint8, bool) {
	def, ok := s.ByName[name]
	return def.ID, ok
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
	gd.Surfaces.ByName = make(map[string]SurfaceDef, len(gd.Surfaces.Surfaces))
	maxID := uint8(0)
	for i := range gd.Surfaces.Surfaces {
		s := &gd.Surfaces.Surfaces[i]
		if s.Name == "" {
			return fmt.Errorf("surfaces: surface %d has empty name", s.ID)
		}
		if s.Passable && s.Speed.XS <= 0 {
			s.Speed.XS = s.Speed.S
		}
		if _, dup := gd.Surfaces.ByName[s.Name]; dup {
			return fmt.Errorf("surfaces: duplicate surface name %q", s.Name)
		}
		gd.Surfaces.ByName[s.Name] = *s
		if s.ID > maxID {
			maxID = s.ID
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
	}
	return nil
}
