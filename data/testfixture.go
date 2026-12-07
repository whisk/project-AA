package data

import "embed"

//go:embed fixture/*.json
var frozenFixtureFiles embed.FS

// LoadFrozenFixture returns a fresh, validated baseline GameData snapshot decoupled from live
// Balance edits in data/files/*.json. Engine, physics, pathfinding, and rendering unit tests
// use this fixture so Balance agents can tune live unit/weapon/economy stats freely without
// breaking mechanical regression tests.
func LoadFrozenFixture() (*GameData, error) {
	return LoadFS(frozenFixtureFiles, "fixture")
}
