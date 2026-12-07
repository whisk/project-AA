package data

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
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
