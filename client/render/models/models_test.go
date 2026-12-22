package models_test

import (
	"testing"

	"github.com/whisk/project-aa/client/render/models"
	"github.com/whisk/project-aa/data"
)

func TestAllDataUnitsAndCorePropsHaveRegisteredModels(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	for uKey, uDef := range gd.Units.Units {
		mKey := uDef.EffectiveModelKey(uKey)
		if _, ok := models.Lookup(mKey); !ok {
			t.Errorf("unit %q (modelKey=%q) has no registered 3D model in client/render/models", uKey, mKey)
		}
	}
	for _, prop := range []string{"sector_flag", "rock", "building", "scrap_debris", "tree", "ruin", "foundation", "bush", "reeds", "wall", "fence", "tank_trap", "fuel_tank", "radio_mast", "cargo_prop"} {
		if _, ok := models.Lookup(prop); !ok {
			t.Errorf("core prop %q missing from client/render/models registry", prop)
		}
	}
	if all := models.All(); len(all) < 25 {
		t.Fatalf("expected >=25 registered models, got %d", len(all))
	}
}

func TestNewArtilleryAndObstacleSpecsRegistered(t *testing.T) {
	want := []struct {
		key           string
		category      models.Category
		minRadius     float64
		needHeight    bool
		expectWheeled bool
	}{
		{key: "long_range_artillery", category: models.CategoryVehicle, minRadius: 1.7},
		{key: "missile_launcher", category: models.CategoryVehicle, minRadius: 1.7, expectWheeled: true},
		{key: "howitzer_turret", category: models.CategoryDefence, minRadius: 2.0},
		{key: "tree", category: models.CategoryObstacle, minRadius: 0.5, needHeight: true},
		{key: "ruin", category: models.CategoryObstacle, minRadius: 3.0, needHeight: true},
		{key: "foundation", category: models.CategoryObstacle, minRadius: 3.0, needHeight: true},
		{key: "bush", category: models.CategoryObstacle, minRadius: 1.0, needHeight: true},
		{key: "reeds", category: models.CategoryObstacle, minRadius: 1.0, needHeight: true},
		{key: "fuel_tank", category: models.CategoryObstacle, minRadius: 2.0, needHeight: true},
		{key: "radio_mast", category: models.CategoryObstacle, minRadius: 1.2, needHeight: true},
		{key: "cargo_prop", category: models.CategoryObstacle, minRadius: 2.0, needHeight: true},
		{key: "wall", category: models.CategoryObstacle, minRadius: 3.0, needHeight: true},
		{key: "fence", category: models.CategoryObstacle, minRadius: 3.0, needHeight: true},
		{key: "tank_trap", category: models.CategoryObstacle, minRadius: 1.0, needHeight: true},
		{key: "power_generator", category: models.CategoryStructure, minRadius: 5.0},
		{key: "power_cooling_tower", category: models.CategoryStructure, minRadius: 4.8},
		{key: "radar_array", category: models.CategoryStructure, minRadius: 4.2},
		{key: "radar_control", category: models.CategoryStructure, minRadius: 4.5},
		{key: "repair_bay", category: models.CategoryStructure, minRadius: 4.8},
	}

	for _, tc := range want {
		sp, ok := models.Lookup(tc.key)
		if !ok {
			t.Errorf("expected model %q to be registered", tc.key)
			continue
		}
		if sp.Title == "" {
			t.Errorf("model %q has empty Title", tc.key)
		}
		if sp.Category != tc.category {
			t.Errorf("model %q category = %v, want %v", tc.key, sp.Category, tc.category)
		}
		if sp.DefaultRadius < tc.minRadius {
			t.Errorf("model %q DefaultRadius = %.2f, want >= %.2f", tc.key, sp.DefaultRadius, tc.minRadius)
		}
		if tc.needHeight && sp.DefaultHeight <= 0 {
			t.Errorf("obstacle model %q must set positive DefaultHeight, got %.2f", tc.key, sp.DefaultHeight)
		}
		if sp.Icon.HullW <= 0 || sp.Icon.HullH <= 0 {
			t.Errorf("model %q has invalid Icon2DSpec: %+v", tc.key, sp.Icon)
		}
		if tc.expectWheeled && !sp.Icon.Wheeled {
			t.Errorf("model %q expected Icon.Wheeled=true", tc.key)
		}
		if sp.Build == nil {
			t.Errorf("model %q has nil Build func", tc.key)
		}
	}
}
