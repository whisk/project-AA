package data

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
)

//go:embed files
var embeddedFiles embed.FS

// EmbeddedFS exposes the embedded data/files filesystem (JSON definitions and auto-discovered maps).
func EmbeddedFS() fs.FS {
	sub, err := fs.Sub(embeddedFiles, "files")
	if err != nil {
		return embeddedFiles
	}
	return sub
}

// GameData bundles all read-only game configuration files.
type GameData struct {
	Physics   PhysicsConfig
	Surfaces  SurfacesConfig
	Obstacles ObstaclesConfig
	Units     UnitsConfig
	Weapons   WeaponsConfig
	Economy   EconomyConfig
	AI        AIConfig
}

// LoadEmbedded loads and validates the embedded data/files/*.json dataset.
func LoadEmbedded() (*GameData, error) {
	return LoadFS(embeddedFiles, "files")
}

// LoadDir loads and validates all data JSON files from a filesystem directory on disk.
func LoadDir(dir string) (*GameData, error) {
	return LoadFS(os.DirFS(dir), ".")
}

// LoadFS loads and validates all data JSON files from fsys under dir.
func LoadFS(fsys fs.FS, dir string) (*GameData, error) {
	gd := &GameData{}
	if err := readJSON(fsys, path.Join(dir, "physics.json"), &gd.Physics); err != nil {
		return nil, err
	}
	if err := readJSON(fsys, path.Join(dir, "surfaces.json"), &gd.Surfaces); err != nil {
		return nil, err
	}
	if err := readJSON(fsys, path.Join(dir, "obstacles.json"), &gd.Obstacles); err != nil {
		return nil, err
	}
	if err := readJSON(fsys, path.Join(dir, "units.json"), &gd.Units); err != nil {
		return nil, err
	}
	if err := readJSON(fsys, path.Join(dir, "weapons.json"), &gd.Weapons); err != nil {
		return nil, err
	}
	if err := readJSON(fsys, path.Join(dir, "economy.json"), &gd.Economy); err != nil {
		return nil, err
	}
	if err := readJSON(fsys, path.Join(dir, "ai.json"), &gd.AI); err != nil {
		return nil, err
	}
	if err := gd.validate(); err != nil {
		return nil, err
	}
	return gd, nil
}

func readJSON(fsys fs.FS, filePath string, dst any) error {
	raw, err := fs.ReadFile(fsys, filePath)
	if err != nil {
		return fmt.Errorf("read %s: %w", filePath, err)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("parse %s: %w", filePath, err)
	}
	return nil
}

func (gd *GameData) validate() error {
	if err := gd.validatePhysics(); err != nil {
		return err
	}
	if err := gd.validateSurfaces(); err != nil {
		return err
	}
	if err := gd.validateUnits(); err != nil {
		return err
	}
	if err := gd.validateEconomy(); err != nil {
		return err
	}
	if err := gd.validateAI(); err != nil {
		return err
	}
	return nil
}

// Revalidate re-runs all physics, surface, unit, economy, and AI validation and recomputes
// derived surface speeds and lookup tables after in-memory mutations to gd.
func (gd *GameData) Revalidate() error {
	if gd == nil {
		return fmt.Errorf("nil GameData")
	}
	return gd.validate()
}

// Clone returns an isolated deep copy of gd suitable for mutating unit, surface, physics,
// obstacle, or economy parameters in tests and benchmarks without affecting other callers.
func (gd *GameData) Clone() *GameData {
	if gd == nil {
		return nil
	}
	cp := &GameData{
		Physics: gd.Physics,
		Economy: gd.Economy,
		AI:      gd.AI,
	}

	// Deep-copy Surfaces while preserving explicitSpeed / derivedSpeed state.
	if len(gd.Surfaces.Surfaces) > 0 {
		cp.Surfaces.Surfaces = make([]SurfaceDef, len(gd.Surfaces.Surfaces))
		copy(cp.Surfaces.Surfaces, gd.Surfaces.Surfaces)
	}
	if len(gd.Surfaces.Biomes) > 0 {
		cp.Surfaces.Biomes = make(map[string]BiomeDef, len(gd.Surfaces.Biomes))
		for k, b := range gd.Surfaces.Biomes {
			nb := BiomeDef{
				BaseSurface: b.BaseSurface,
				HighTint:    b.HighTint,
				CliffEdge:   b.CliffEdge,
				WaterDeep:   b.WaterDeep,
			}
			if len(b.Colors) > 0 {
				nb.Colors = make(map[string]RGB, len(b.Colors))
				for ck, cv := range b.Colors {
					nb.Colors[ck] = cv
				}
			}
			cp.Surfaces.Biomes[k] = nb
		}
	}

	// Deep-copy Obstacles.
	if len(gd.Obstacles.Obstacles) > 0 {
		cp.Obstacles.Obstacles = make(map[string]ObstacleDef, len(gd.Obstacles.Obstacles))
		for k, o := range gd.Obstacles.Obstacles {
			no := o
			if len(o.CrushClasses) > 0 {
				no.CrushClasses = append([]SizeClass(nil), o.CrushClasses...)
			}
			if len(o.PushClasses) > 0 {
				no.PushClasses = append([]SizeClass(nil), o.PushClasses...)
			}
			if len(o.PassClasses) > 0 {
				no.PassClasses = append([]SizeClass(nil), o.PassClasses...)
			}
			cp.Obstacles.Obstacles[k] = no
		}
	}

	// Deep-copy Units.
	cp.Units.BaseLeash = gd.Units.BaseLeash
	if len(gd.Units.SizeClasses) > 0 {
		cp.Units.SizeClasses = make(map[SizeClass]float64, len(gd.Units.SizeClasses))
		for k, v := range gd.Units.SizeClasses {
			cp.Units.SizeClasses[k] = v
		}
	}
	if len(gd.Units.Units) > 0 {
		cp.Units.Units = make(map[string]UnitDef, len(gd.Units.Units))
		for k, u := range gd.Units.Units {
			nu := u
			if len(u.Produces) > 0 {
				nu.Produces = append([]string(nil), u.Produces...)
			}
			cp.Units.Units[k] = nu
		}
	}

	// Deep-copy Weapons.
	cp.Weapons = gd.Weapons
	if len(gd.Weapons.Weapons) > 0 {
		cp.Weapons.Weapons = make(map[string]WeaponDef, len(gd.Weapons.Weapons))
		for k, w := range gd.Weapons.Weapons {
			cp.Weapons.Weapons[k] = w
		}
	}

	_ = cp.Revalidate()
	return cp
}
