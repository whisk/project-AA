package ui

import "testing"

func TestVBoxCutTopBottomNeverOverlap(t *testing.T) {
	ctx := NewContext()
	ctx.Scale = 2.0
	ctx.ScreenW = 1280
	ctx.ScreenH = 720

	panel := ctx.ModalRect(680, 540, 16)
	if panel.W > 1280-64 || panel.H > 720-64 {
		t.Fatalf("ModalRect failed to clamp at 200%% scale: %+v", panel)
	}

	v := ctx.VBox(panel.Inset(ctx.S(16)), 8)
	hdr := v.CutTop(28)
	tabs := v.CutTop(30)
	footer := v.CutBottom(40)
	body := v.Remaining()

	if hdr.Overlaps(tabs) || tabs.Overlaps(body) || body.Overlaps(footer) {
		t.Fatalf("VBox cuts overlapped: hdr=%+v tabs=%+v body=%+v footer=%+v", hdr, tabs, body, footer)
	}
	if body.Y < tabs.Y+tabs.H+ctx.S(8) {
		t.Fatalf("expected VBox.Remaining() to preserve gap below CutTop: tabsEnd=%.1f bodyY=%.1f", tabs.Y+tabs.H, body.Y)
	}
	if body.H <= 0 {
		t.Fatalf("expected positive flexible body height, got %.1f", body.H)
	}
}

func TestHBoxSplitColsAndGrid(t *testing.T) {
	ctx := NewContext()
	ctx.Scale = 1.0

	r := R(10, 20, 410, 30)
	hb := ctx.HBox(r, 10)
	left := hb.CutLeft(80)
	right := hb.CutRight(100)
	mid := hb.Remaining()

	if left.W != 80 || right.W != 100 || mid.X != 100 || mid.W != 210 {
		t.Fatalf("unexpected HBox cuts: left=%+v mid=%+v right=%+v", left, mid, right)
	}

	cols := ctx.SplitCols(R(0, 0, 510, 100), 10, 0.5, 0.5)
	if len(cols) != 2 || cols[0].W != 250 || cols[1].X != 260 || cols[1].W != 250 {
		t.Fatalf("unexpected SplitCols: %+v", cols)
	}

	g := ctx.Grid(R(0, 0, 208, 200), 2, 40, 8, 6)
	c0 := g.Next()
	c1 := g.Next()
	c2 := g.Next()
	if c0.W != 100 || c1.X != 108 || c2.Y != 46 || g.UsedHeight() != 86 {
		t.Fatalf("unexpected Grid cells: c0=%+v c1=%+v c2=%+v usedH=%.1f", c0, c1, c2, g.UsedHeight())
	}
}

func TestDockRectAndToolbarHeight(t *testing.T) {
	ctx := NewContext()
	ctx.Scale = 1.0
	ctx.ScreenW = 1280
	ctx.ScreenH = 720

	br := ctx.DockRect(AnchorBottomRight, 240, 44, 12, 12, 34)
	if br.X != 1280-240-12 || br.Y != 720-44-12 {
		t.Fatalf("unexpected DockRect BottomRight: %+v", br)
	}

	h100 := ToolbarHeight(1280, 1.0, 34, 30, 1180)
	h200 := ToolbarHeight(1280, 2.0, 34, 30, 1180)
	if h100 != 34 || h200 != 128 {
		t.Fatalf("unexpected ToolbarHeight: 100%%=%.1f 200%%=%.1f", h100, h200)
	}
}

func TestScrollCacheReset(t *testing.T) {
	ctx := NewContext()
	stA := ctx.getScrollState("setup.proc")
	stA.ScrollY = 120
	stB := ctx.getScrollState("settings.ctrl")
	stB.ScrollY = 80

	ctx.ResetScroll("setup.")
	if stA.ScrollY != 0 {
		t.Fatalf("expected setup.proc scroll reset to 0, got %.1f", stA.ScrollY)
	}
	if stB.ScrollY != 80 {
		t.Fatalf("expected settings.ctrl scroll untouched, got %.1f", stB.ScrollY)
	}
}
