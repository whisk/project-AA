package client

import (
	"path/filepath"
	"testing"

	rl "github.com/gen2brain/raylib-go/raylib"
)

func TestSettingsRoundTripPersistence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")

	want := DefaultSettings()
	want.InputMode = InputTrackpad
	want.EdgeScroll = false
	want.PanSpeed = 1.65
	want.UIScale = 1.5
	want.Fullscreen = true
	want.CameraPitchDeg = 64
	want.Isolines = "2x"
	want.RangeCircles = RangeCirclesAlways
	want.HealthBars = HealthBarsAlways
	want.MasterVolume = 0.42
	want.QuickStartPreset = "large"
	want.QuickStartDifficulty = "hard"
	want.Keybinds[ActionAttackMove] = rl.KeyZ

	if err := SaveSettingsTo(path, want); err != nil {
		t.Fatalf("SaveSettingsTo: %v", err)
	}
	got, err := LoadSettingsFrom(path)
	if err != nil {
		t.Fatalf("LoadSettingsFrom: %v", err)
	}
	if got.InputMode != want.InputMode || got.EdgeScroll != want.EdgeScroll || got.UIScale != want.UIScale ||
		got.Fullscreen != want.Fullscreen || got.Isolines != want.Isolines || got.RangeCircles != want.RangeCircles ||
		got.HealthBars != want.HealthBars || got.QuickStartPreset != want.QuickStartPreset ||
		got.QuickStartDifficulty != want.QuickStartDifficulty || got.Keybinds[ActionAttackMove] != rl.KeyZ {
		t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}
}

func TestKeymapConflictDetectionSwapAndForceAssign(t *testing.T) {
	km := NewKeymap(nil)

	// Rebinding AttackMove to KeyG (already used by AttackGround) must report a conflict, NOT silently overwrite.
	conflict, ok := km.TryAssign(ActionAttackMove, rl.KeyG)
	if ok || conflict != ActionAttackGround {
		t.Fatalf("expected conflict with ActionAttackGround, got conflict=%q ok=%v", conflict, ok)
	}
	if km.Key(ActionAttackMove) != rl.KeyA || km.Key(ActionAttackGround) != rl.KeyG {
		t.Fatalf("conflict must not mutate bindings")
	}

	// Swap exchanges the two cleanly.
	km.Swap(ActionAttackMove, ActionAttackGround)
	if km.Key(ActionAttackMove) != rl.KeyG || km.Key(ActionAttackGround) != rl.KeyA {
		t.Fatalf("Swap failed: attack_move=%d attack_ground=%d", km.Key(ActionAttackMove), km.Key(ActionAttackGround))
	}

	// ForceAssign unbinds the previous holder.
	km.ForceAssign(ActionPatrol, rl.KeyG)
	if km.Key(ActionPatrol) != rl.KeyG || km.Key(ActionAttackMove) != 0 {
		t.Fatalf("ForceAssign failed: patrol=%d attack_move=%d", km.Key(ActionPatrol), km.Key(ActionAttackMove))
	}

	// ResetDefaults restores everything cleanly.
	km.ResetDefaults()
	if km.Key(ActionAttackMove) != rl.KeyA || km.Key(ActionPatrol) != rl.KeyP {
		t.Fatalf("ResetDefaults failed")
	}
}
