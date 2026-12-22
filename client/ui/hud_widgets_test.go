package ui

import (
	"testing"

	rl "github.com/gen2brain/raylib-go/raylib"
)

func TestMeasureVStackMatchesRowsAndGaps(t *testing.T) {
	got := MeasureVStack(10, 6, 22, 5, 104, 14, 34, 14)
	// 2*10 pad + 6 rows (sum 193) + 5 gaps * 6 (30) = 243
	const want float32 = 243
	if got != want {
		t.Fatalf("MeasureVStack = %.1f, want %.1f", got, want)
	}
	if gotZero := MeasureVStack(8, 4, 20, 0, 30); gotZero != 70 {
		t.Fatalf("MeasureVStack ignoring zero height = %.1f, want 70", gotZero)
	}
}

func TestAutoCardFooterPillsAndMultiScaleClamping(t *testing.T) {
	scales := []float32{1.0, 1.5, 2.0}
	resolutions := [][2]float32{{1280, 720}, {1920, 1080}}

	for _, res := range resolutions {
		for _, sc := range scales {
			ctx := NewContext()
			ctx.ScreenW = res[0]
			ctx.ScreenH = res[1]
			ctx.Scale = sc

			base := AutoCardSpec{
				Title:   "Battle Tank",
				Badge:   "BLUE",
				ShowBar: true,
				BarFrac: 0.75,
				Lines: []AutoCardLine{
					{Text: "HP 240 / 320  •  Speed 8.0", Size: 12},
					{Text: "Cannon 65 / 2.2s", Size: 11},
				},
				MinW:     190,
				MaxWFrac: 0.46,
			}
			withPills := base
			withPills.FooterPills = []FooterPillSpec{
				{Label: "[J] Maneuver", Accent: ctx.Style.Info},
				{Label: "[F] Fire at Will", Accent: ctx.Style.Good},
			}

			w0, h0 := ctx.MeasureAutoCard(base)
			w1, h1 := ctx.MeasureAutoCard(withPills)
			if h1 <= h0 {
				t.Errorf("res=%.0fx%.0f scale=%.1f: FooterPills must increase card height (%.1f <= %.1f)", res[0], res[1], sc, h1, h0)
			}
			if w1 < w0 {
				t.Errorf("res=%.0fx%.0f scale=%.1f: FooterPills must not shrink card width (%.1f < %.1f)", res[0], res[1], sc, w1, w0)
			}
			dock := ctx.DockRect(AnchorBottomLeft, w1, h1, 12, 12, ToolbarHeight(res[0], sc, 34, 30, 1180))
			if dock.X < 0 || dock.Y < 0 || dock.X+dock.W > res[0] || dock.Y+dock.H > res[1] {
				t.Errorf("res=%.0fx%.0f scale=%.1f: docked AutoCard out of viewport: %+v", res[0], res[1], sc, dock)
			}
		}
	}
}

func TestMeasureMonoPanelScalesAndClamps(t *testing.T) {
	rows := [][]MonoSegment{
		{
			{Text: "FPS  60 (16.6ms)"},
			{Text: "| Tick  12345 [ 1.0x]"},
			{Text: "| U: 42 W:  8"},
			{Text: "| chipmunk LOD0"},
		},
		{
			{Text: "Sim avg:1.20 p95:2.10 max:4.5[phys  ] | path:0.20 phys:0.60 comb:0.25 econ:0.15", Size: 12},
		},
	}

	ctx1 := NewContext()
	ctx1.ScreenW, ctx1.ScreenH, ctx1.Scale = 1280, 720, 1.0
	w1, h1 := ctx1.MeasureMonoPanel(rows, 0)

	ctx2 := NewContext()
	ctx2.ScreenW, ctx2.ScreenH, ctx2.Scale = 1280, 720, 2.0
	w2, h2 := ctx2.MeasureMonoPanel(rows, 0)

	if h2 <= h1 {
		t.Errorf("expected 200%% scale MonoPanel height > 100%% (%.1f <= %.1f)", h2, h1)
	}
	if maxW := ctx2.ScreenW - ctx2.S(20); w2 > maxW+1 {
		t.Errorf("expected 200%% scale MonoPanel width clamped to <= %.1f, got %.1f", maxW, w2)
	}
	if w1 <= 0 || h1 <= 0 {
		t.Errorf("expected positive dimensions, got %.1fx%.1f", w1, h1)
	}
}

func TestDefaultStyleSemanticTokensNonZero(t *testing.T) {
	st := DefaultStyle()
	checks := map[string]rl.Color{
		"DockBg":       st.DockBg,
		"ToastBg":      st.ToastBg,
		"FooterBg":     st.FooterBg,
		"Divider":      st.Divider,
		"SubtleBorder": st.SubtleBorder,
		"Info":         st.Info,
		"Repair":       st.Repair,
		"Rebuild":      st.Rebuild,
		"Deploy":       st.Deploy,
	}
	for name, col := range checks {
		if col.A == 0 {
			t.Errorf("DefaultStyle().%s has zero alpha", name)
		}
	}
}
