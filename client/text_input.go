package client

import (
	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
)

// textInputState holds the unified Mac-native editing state (buffer, scroll, blink, and
// cross-platform repeat timers) shared by every single-line text input across all screens
// and modals (F9 snapshot comment, Setup seed input, Setup custom map path, etc.).
type textInputState struct {
	Buf            ui.TextBuffer
	ScrollX        float32
	BlinkTime      float64
	bsHoldTime     float64
	bsRepeatAccum  float64
	delHoldTime    float64
	delRepeatAcc   float64
	leftHoldTime   float64
	leftRepeatAcc  float64
	rightHoldTime  float64
	rightRepeatAcc float64
}

func newTextInputState(maxRunes int) textInputState {
	return textInputState{
		Buf: ui.NewTextBuffer(maxRunes),
	}
}

func (t *textInputState) ResetTimers() {
	t.BlinkTime = 0
	t.bsHoldTime = 0
	t.bsRepeatAccum = 0
	t.delHoldTime = 0
	t.delRepeatAcc = 0
	t.leftHoldTime = 0
	t.leftRepeatAcc = 0
	t.rightHoldTime = 0
	t.rightRepeatAcc = 0
}

func (t *textInputState) Clear() {
	t.Buf.Clear()
	t.ScrollX = 0
	t.ResetTimers()
}

func (t *textInputState) SetText(s string) {
	t.Buf.SetText(s)
	t.ScrollX = 0
	t.ResetTimers()
}

// StepInput processes one frame of keyboard input for a focused text field.
// On macOS, native -[NSApplication sendEvent:] capture (setNativeModalActive(true)) delivers
// Cmd/Alt+Arrow, Cmd/Alt+Backspace/Delete, Cmd+A/C/V, and OS key-repeat reliably without beeps.
// Returns (submitted, canceled, changed).
func (t *textInputState) StepInput(dt float64) (submitted, canceled, changed bool) {
	t.BlinkTime += dt

	if rl.IsKeyPressed(rl.KeyEscape) {
		drainModalKeyEvents()
		return false, true, false
	}
	if rl.IsKeyPressed(rl.KeyEnter) || rl.IsKeyPressed(rl.KeyKpEnter) {
		drainModalKeyEvents()
		return true, false, false
	}

	mods := currentModifiers()
	shortcutMod := mods.cmd || mods.ctrl

	// Always drain queued Unicode characters so buffered input never leaks across frames.
	for ch := rl.GetCharPressed(); ch != 0; ch = rl.GetCharPressed() {
		if !shortcutMod {
			prevLen := len(t.Buf.Runes)
			t.Buf.InsertRune(ch)
			t.BlinkTime = 0
			if len(t.Buf.Runes) != prevLen || t.Buf.SelectAll {
				changed = true
			}
		}
	}

	applyEvent := func(ev ui.KeyEvent) {
		clip := ""
		if ev.Code == ui.KeyPaste {
			clip = rl.GetClipboardText()
		}
		prev := t.Buf.String()
		handled, copyText := t.Buf.ApplyKey(ev, clip)
		if copyText != "" {
			rl.SetClipboardText(copyText)
		}
		if handled {
			t.BlinkTime = 0
			if t.Buf.String() != prev {
				changed = true
			}
		}
	}

	if hasNativeModalKeys() {
		for _, ev := range drainModalKeyEvents() {
			applyEvent(ev)
		}
		return false, false, changed
	}

	// Cross-platform fallback (Linux / Windows): raylib key polling with hold-to-repeat.
	if shortcutMod && rl.IsKeyPressed(rl.KeyV) {
		applyEvent(ui.KeyEvent{Code: ui.KeyPaste, Cmd: mods.cmd, Ctrl: mods.ctrl})
		return false, false, changed
	}
	if shortcutMod && rl.IsKeyPressed(rl.KeyC) {
		applyEvent(ui.KeyEvent{Code: ui.KeyCopy, Cmd: mods.cmd, Ctrl: mods.ctrl})
		return false, false, changed
	}
	if mods.cmd && rl.IsKeyPressed(rl.KeyA) {
		applyEvent(ui.KeyEvent{Code: ui.KeySelectAll, Cmd: true})
		return false, false, changed
	}
	if shortcutMod && rl.IsKeyPressed(rl.KeyU) {
		applyEvent(ui.KeyEvent{Code: ui.KeyClearLine, Cmd: mods.cmd, Ctrl: mods.ctrl})
		return false, false, changed
	}
	if mods.ctrl && !mods.cmd {
		switch {
		case rl.IsKeyPressed(rl.KeyA):
			applyEvent(ui.KeyEvent{Code: ui.KeyLineStart, Ctrl: true})
		case rl.IsKeyPressed(rl.KeyE):
			applyEvent(ui.KeyEvent{Code: ui.KeyLineEnd, Ctrl: true})
		case rl.IsKeyPressed(rl.KeyK):
			applyEvent(ui.KeyEvent{Code: ui.KeyKillEnd, Ctrl: true})
		case rl.IsKeyPressed(rl.KeyW):
			applyEvent(ui.KeyEvent{Code: ui.KeyDelWord, Ctrl: true})
		}
	}

	stepRepeat := func(key int32, holdTime, repeatAcc *float64, code ui.KeyCode) {
		ev := ui.KeyEvent{Code: code, Shift: mods.shift, Alt: mods.alt, Ctrl: mods.ctrl, Cmd: mods.cmd}
		if rl.IsKeyPressed(key) {
			applyEvent(ev)
			*holdTime = 0
			*repeatAcc = 0
		} else if rl.IsKeyDown(key) && !mods.cmd {
			*holdTime += dt
			if *holdTime >= 0.35 {
				*repeatAcc += dt
				interval := 0.04
				if (code == ui.KeyLeft || code == ui.KeyRight) && (mods.alt || mods.ctrl) {
					interval = 0.08
				}
				for *repeatAcc >= interval {
					*repeatAcc -= interval
					applyEvent(ev)
				}
			}
		} else {
			*holdTime = 0
			*repeatAcc = 0
		}
	}

	stepRepeat(rl.KeyBackspace, &t.bsHoldTime, &t.bsRepeatAccum, ui.KeyBackspace)
	stepRepeat(rl.KeyDelete, &t.delHoldTime, &t.delRepeatAcc, ui.KeyDelete)
	stepRepeat(rl.KeyLeft, &t.leftHoldTime, &t.leftRepeatAcc, ui.KeyLeft)
	stepRepeat(rl.KeyRight, &t.rightHoldTime, &t.rightRepeatAcc, ui.KeyRight)

	if rl.IsKeyPressed(rl.KeyHome) || rl.IsKeyPressed(rl.KeyUp) {
		applyEvent(ui.KeyEvent{Code: ui.KeyHome})
	}
	if rl.IsKeyPressed(rl.KeyEnd) || rl.IsKeyPressed(rl.KeyDown) {
		applyEvent(ui.KeyEvent{Code: ui.KeyEnd})
	}

	return false, false, changed
}
