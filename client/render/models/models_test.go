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
	for _, prop := range []string{"sector_flag", "rock", "building", "scrap_debris"} {
		if _, ok := models.Lookup(prop); !ok {
			t.Errorf("core prop %q missing from client/render/models registry", prop)
		}
	}
	if all := models.All(); len(all) < 14 {
		t.Fatalf("expected >=14 registered models, got %d", len(all))
	}
}
