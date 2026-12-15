package client

import (
	"testing"

	"github.com/whisk/project-aa/client/ui"
)

func TestSnapshotTextBufferEditing(t *testing.T) {
	b := ui.NewTextBuffer(24)

	for _, r := range "bridge angle" {
		b.InsertRune(r)
	}
	if got := b.String(); got != "bridge angle" {
		t.Fatalf("got %q, want %q", got, "bridge angle")
	}

	// Caret navigation + mid-string insert + backspace + delete
	b.MoveHome()
	b.MoveRight()
	b.MoveRight()
	b.MoveRight()
	b.MoveRight()
	b.MoveRight()
	b.MoveRight()
	b.InsertRune('!')
	if got := b.String(); got != "bridge! angle" {
		t.Fatalf("mid-insert got %q", got)
	}
	b.Backspace()
	if got := b.String(); got != "bridge angle" {
		t.Fatalf("backspace got %q", got)
	}
	b.DeleteForward() // removes space
	if got := b.String(); got != "bridgeangle" {
		t.Fatalf("delete forward got %q", got)
	}
	b.InsertRune(' ')
	b.MoveEnd()

	// Paste normalizes newlines/tabs and respects maxRunes cap (24)
	b.Paste("\n\tbad\r\napproach-1234567890")
	if len([]rune(b.String())) != 24 {
		t.Fatalf("expected capped 24 runes, got %d (%q)", len([]rune(b.String())), b.String())
	}
	if got := b.String(); got != "bridge angle bad approac" {
		t.Fatalf("unexpected pasted text: %q", got)
	}

	// Clear resets buffer and caret cleanly
	b.Clear()
	if b.String() != "" || b.Caret != 0 {
		t.Fatalf("expected empty buffer after Clear, got %q caret=%d", b.String(), b.Caret)
	}

	// UTF-8 runes work cleanly
	b.Paste("мост #1")
	b.Backspace()
	b.InsertRune('2')
	if got := b.String(); got != "мост #2" {
		t.Fatalf("UTF-8 edit got %q, want %q", got, "мост #2")
	}
}

func TestSnapshotTextBufferMacArrowAndWordShortcuts(t *testing.T) {
	b := ui.NewTextBuffer(120)
	b.Paste("alpha-beta  gamma delta")

	// Cmd+Left jumps to line start, Cmd+Right jumps to line end
	b.ApplyKey(ui.KeyEvent{Code: ui.KeyLeft, Cmd: true}, "")
	if b.Caret != 0 {
		t.Fatalf("Cmd+Left caret = %d, want 0", b.Caret)
	}
	b.ApplyKey(ui.KeyEvent{Code: ui.KeyRight, Cmd: true}, "")
	if b.Caret != len([]rune("alpha-beta  gamma delta")) {
		t.Fatalf("Cmd+Right caret = %d, want end", b.Caret)
	}

	// Alt+Left jumps back word by word ("delta" -> "gamma" -> "beta" -> "alpha")
	b.ApplyKey(ui.KeyEvent{Code: ui.KeyLeft, Alt: true}, "")
	if got := string(b.Runes[b.Caret:]); got != "delta" {
		t.Fatalf("1st Alt+Left tail = %q, want %q", got, "delta")
	}
	b.ApplyKey(ui.KeyEvent{Code: ui.KeyLeft, Alt: true}, "")
	if got := string(b.Runes[b.Caret:]); got != "gamma delta" {
		t.Fatalf("2nd Alt+Left tail = %q, want %q", got, "gamma delta")
	}
	b.ApplyKey(ui.KeyEvent{Code: ui.KeyLeft, Alt: true}, "")
	if got := string(b.Runes[b.Caret:]); got != "beta  gamma delta" {
		t.Fatalf("3rd Alt+Left tail = %q, want %q", got, "beta  gamma delta")
	}
	b.ApplyKey(ui.KeyEvent{Code: ui.KeyLeft, Alt: true}, "")
	if b.Caret != 0 {
		t.Fatalf("4th Alt+Left caret = %d, want 0", b.Caret)
	}

	// Alt+Right jumps forward word by word ("alpha" -> "-beta" -> "  gamma" -> " delta")
	b.ApplyKey(ui.KeyEvent{Code: ui.KeyRight, Alt: true}, "")
	if got := string(b.Runes[:b.Caret]); got != "alpha" {
		t.Fatalf("1st Alt+Right head = %q, want %q", got, "alpha")
	}
	b.ApplyKey(ui.KeyEvent{Code: ui.KeyRight, Alt: true}, "")
	if got := string(b.Runes[:b.Caret]); got != "alpha-beta" {
		t.Fatalf("2nd Alt+Right head = %q, want %q", got, "alpha-beta")
	}

	// Alt+Backspace deletes previous word ("beta"), keeping "alpha-"
	b.ApplyKey(ui.KeyEvent{Code: ui.KeyBackspace, Alt: true}, "")
	if got := b.String(); got != "alpha-  gamma delta" {
		t.Fatalf("Alt+Backspace got %q, want %q", got, "alpha-  gamma delta")
	}

	// Alt+Delete deletes next word ("  gamma"), keeping "alpha- delta"
	b.ApplyKey(ui.KeyEvent{Code: ui.KeyDelete, Alt: true}, "")
	if got := b.String(); got != "alpha- delta" {
		t.Fatalf("Alt+Delete got %q, want %q", got, "alpha- delta")
	}

	// Cmd+Backspace deletes from caret to line start, keeping " delta"
	b.ApplyKey(ui.KeyEvent{Code: ui.KeyBackspace, Cmd: true}, "")
	if got := b.String(); got != " delta" || b.Caret != 0 {
		t.Fatalf("Cmd+Backspace got %q caret=%d, want %q caret=0", got, b.Caret, " delta")
	}

	// Cmd+A + Cmd+C copies all, and typing replaces selection
	b.SetText("seed-42")
	b.ApplyKey(ui.KeyEvent{Code: ui.KeySelectAll, Cmd: true}, "")
	if !b.SelectAll {
		t.Fatalf("expected Cmd+A to set SelectAll")
	}
	_, copied := b.ApplyKey(ui.KeyEvent{Code: ui.KeyCopy, Cmd: true}, "")
	if copied != "seed-42" {
		t.Fatalf("Cmd+C copied %q, want %q", copied, "seed-42")
	}
	b.InsertRune('9')
	if got := b.String(); got != "9" || b.SelectAll {
		t.Fatalf("typing after Cmd+A got %q selectAll=%v, want %q false", got, b.SelectAll, "9")
	}
}

func TestSnapshotModalLayoutNoOverlap(t *testing.T) {
	cases := []struct {
		w, h, scale float32
	}{
		{1280, 720, 1.0},
		{1440, 900, 1.0},
		{800, 600, 1.0},
		{1280, 720, 1.25},
	}
	for _, tc := range cases {
		lay := computeSnapshotModalLayout(tc.w, tc.h, tc.scale)
		if lay.panel.X < 0 || lay.panel.Y < 0 || lay.panel.X+lay.panel.W > tc.w || lay.panel.Y+lay.panel.H > tc.h {
			t.Fatalf("%.0fx%.0f@%.2f: panel %+v out of bounds", tc.w, tc.h, tc.scale, lay.panel)
		}
		// Hint line must sit strictly below inputBox and strictly above divider & buttons
		if lay.hintRect.Y <= lay.inputBox.Y+lay.inputBox.H {
			t.Fatalf("%.0fx%.0f@%.2f: hint overlaps inputBox", tc.w, tc.h, tc.scale)
		}
		if lay.hintRect.Y+lay.hintRect.H >= lay.cancelBtn.Y || lay.hintRect.Y+lay.hintRect.H >= lay.saveBtn.Y {
			t.Fatalf("%.0fx%.0f@%.2f: hint row (%v..%v) overlaps buttons (Y=%v)",
				tc.w, tc.h, tc.scale, lay.hintRect.Y, lay.hintRect.Y+lay.hintRect.H, lay.cancelBtn.Y)
		}
		// Shortcut tip must stay strictly left of Cancel button
		if lay.shortcutRect.X+lay.shortcutRect.W > lay.cancelBtn.X {
			t.Fatalf("%.0fx%.0f@%.2f: shortcutRect overlaps cancelBtn", tc.w, tc.h, tc.scale)
		}
		// Cancel and Save buttons must not overlap each other and must stay inside panel
		if lay.cancelBtn.X+lay.cancelBtn.W >= lay.saveBtn.X {
			t.Fatalf("%.0fx%.0f@%.2f: cancelBtn overlaps saveBtn", tc.w, tc.h, tc.scale)
		}
		if lay.saveBtn.X+lay.saveBtn.W > lay.panel.X+lay.panel.W || lay.saveBtn.Y+lay.saveBtn.H > lay.panel.Y+lay.panel.H {
			t.Fatalf("%.0fx%.0f@%.2f: saveBtn overflows panel", tc.w, tc.h, tc.scale)
		}
	}
}

func TestModalTrackpadSameFrameTapRegistersClick(t *testing.T) {
	// Simulate macOS trackpad tap-to-click where Down + Up happen in the same frame so GLFW reports false.
	ev := trackpadTapEvents{
		leftDownCount: 1,
		leftUpCount:   1,
		leftDownX:     760,
		leftDownY:     420,
	}
	click, down, rel := resolveLeftButtonActions(false, false, false, false, ev, false, false)
	if !click {
		t.Fatalf("expected same-frame trackpad tap to register click, got click=%v down=%v rel=%v", click, down, rel)
	}
}
