package ui

import "testing"

func TestTextBufferSelectAllCopyPasteAndWordNavigation(t *testing.T) {
	b := NewTextBuffer(64)
	b.SetText("alpha-beta  gamma")

	// Cmd+A + Cmd+C
	handled, copied := b.ApplyKey(KeyEvent{Code: KeySelectAll, Cmd: true}, "")
	if !handled || !b.SelectAll {
		t.Fatalf("expected Cmd+A to select all")
	}
	handled, copied = b.ApplyKey(KeyEvent{Code: KeyCopy, Cmd: true}, "")
	if !handled || copied != "alpha-beta  gamma" {
		t.Fatalf("Cmd+C copied %q, want %q", copied, "alpha-beta  gamma")
	}

	// Paste replaces selection
	b.ApplyKey(KeyEvent{Code: KeyPaste, Cmd: true}, "one two three")
	if b.String() != "one two three" || b.SelectAll {
		t.Fatalf("paste after Cmd+A got %q selectAll=%v", b.String(), b.SelectAll)
	}

	// Alt+Left jumps word-by-word, Cmd+Backspace deletes to start
	b.ApplyKey(KeyEvent{Code: KeyLeft, Alt: true}, "")
	if string(b.Runes[b.Caret:]) != "three" {
		t.Fatalf("Alt+Left tail = %q, want %q", string(b.Runes[b.Caret:]), "three")
	}
	b.ApplyKey(KeyEvent{Code: KeyBackspace, Cmd: true}, "")
	if b.String() != "three" || b.Caret != 0 {
		t.Fatalf("Cmd+Backspace got %q caret=%d", b.String(), b.Caret)
	}
}

func TestComputeTooltipRectClampingAndMinimapAvoidance(t *testing.T) {
	mm := R(1020, 42, 250, 250)
	// Anchor near right edge beside minimap -> tooltip must flip left and never overlap minimap or top bar
	anchor := R(980, 80, 32, 28)
	got := ComputeTooltipRect(anchor, 240, 90, 1280, 720, 34, 8, mm)
	if got.X < 8 || got.Y < 42 || got.X+got.W > 1272 || got.Y+got.H > 712 {
		t.Fatalf("tooltip %+v out of screen/top-bar bounds", got)
	}
	if got.Overlaps(mm) {
		t.Fatalf("tooltip %+v overlaps minimap %+v", got, mm)
	}

	// Anchor at bottom-right corner at 200% scale -> must stay strictly inside screen bounds
	cornerAnchor := R(1200, 680, 70, 30)
	got2 := ComputeTooltipRect(cornerAnchor, 320, 120, 1280, 720, 128, 8, mm)
	if got2.X < 8 || got2.Y < 136 || got2.X+got2.W > 1272 || got2.Y+got2.H > 712 {
		t.Fatalf("bottom-right tooltip %+v out of bounds", got2)
	}
}

func TestConsumeClickPreventsClickThrough(t *testing.T) {
	ctx := NewContext()
	ctx.MousePressed = true
	ctx.RightPressed = true
	ctx.ActiveDragID = "slider_water"
	ctx.ConsumeClick()
	if ctx.MousePressed || ctx.RightPressed || ctx.ActiveDragID != "" || !ctx.ConsumedMouse {
		t.Fatalf("ConsumeClick did not clear state cleanly: %+v", ctx)
	}
}
