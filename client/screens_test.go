package client

import (
	"testing"

	"github.com/whisk/project-aa/client/ui"
)

func TestDifficultyToAI(t *testing.T) {
	cases := []struct {
		diff, cm, ca   string
		wantM, wantAgg string
	}{
		{"easy", "", "", "novice", "coward"},
		{"normal", "", "", "novice", "calm"},
		{"hard", "", "", "standard", "aggressive"},
		{"brutal", "", "", "veteran", "aggressive"},
		{"custom", "veteran", "coward", "veteran", "coward"},
		{"custom", "", "", "standard", "calm"},
	}
	for _, tc := range cases {
		m, a := DifficultyToAI(tc.diff, tc.cm, tc.ca)
		if m != tc.wantM || a != tc.wantAgg {
			t.Errorf("DifficultyToAI(%q,%q,%q) = (%q,%q), want (%q,%q)",
				tc.diff, tc.cm, tc.ca, m, a, tc.wantM, tc.wantAgg)
		}
	}
}

func TestTopBarHeightResponsiveAt200Percent(t *testing.T) {
	h100 := topBarHeightFor(1280, 1.0)
	if h100 != 34 {
		t.Fatalf("expected 1-row top bar 34px at 1280/100%%, got %.1f", h100)
	}
	h200 := topBarHeightFor(1280, 2.0)
	if h200 < 120 {
		t.Fatalf("expected 2-row wrapped top bar >=120px at 1280/200%%, got %.1f", h200)
	}
}

func TestMacOSTrackpadTapAndNoClickThrough(t *testing.T) {
	ctx := ui.NewContext()
	ctx.BeginFrame(1.0)
	// Simulate a 1-frame macOS trackpad tap: pressed + released on the exact same frame
	ctx.SyncInputFull(120, 80, true, false, false, true, 0, 1.0/60.0)
	if !ctx.MousePressed || !ctx.MouseReleased {
		t.Fatalf("expected same-frame MousePressed and MouseReleased for trackpad tap")
	}
	// First widget consumes the click; overlapping widget underneath must NOT see MousePressed
	ctx.ConsumeClick()
	if ctx.MousePressed {
		t.Fatalf("expected ConsumeClick to prevent click-through")
	}
	if !ctx.ConsumedMouse {
		t.Fatalf("expected ConsumedMouse to remain true after ConsumeClick")
	}
}

func TestSetupScreenLaunchRequest(t *testing.T) {
	var st setupScreenState
	cfg := AppConfig{
		Seed:        777,
		BuiltinMaps: []string{"phase2_main", "phase2_flagship"},
	}
	settings := DefaultSettings()
	st.init(cfg, settings)

	// Procedural tab
	st.sourceTab = 0
	st.params.WaterAmount = 0.85
	st.params.ZoneCount = 14
	st.playerSide = 1
	st.difficulty = "hard"
	req := st.buildLaunchRequest()
	if req.Source != MapSourceProcedural || req.Params.WaterAmount != 0.85 || req.Params.ZoneCount != 14 || req.PlayerSide != 1 || req.Difficulty != "hard" {
		t.Fatalf("unexpected procedural launch request: %+v", req)
	}

	// Built-in tab
	st.sourceTab = 1
	st.builtinIdx = 1
	st.playerSide = -1
	req2 := st.buildLaunchRequest()
	if req2.Source != MapSourceBuiltin || req2.MapName != "phase2_flagship" || req2.PlayerSide != -1 {
		t.Fatalf("unexpected builtin launch request: %+v", req2)
	}

	// Custom path tab
	st.sourceTab = 2
	st.pathInput.SetText("  maps/custom_arena.txt  ")
	req3 := st.buildLaunchRequest()
	if req3.Source != MapSourcePath || req3.MapName != "maps/custom_arena.txt" {
		t.Fatalf("unexpected path launch request: %+v", req3)
	}
}
