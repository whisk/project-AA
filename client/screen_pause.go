package client

import (
	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
)

type pauseMenuAction int

const (
	pauseActionNone pauseMenuAction = iota
	pauseActionResume
	pauseActionRestart
	pauseActionSettings
	pauseActionSnapshot
	pauseActionQuitToTitle
	pauseActionQuitGame
)

type pauseMenuState struct {
	open      bool
	wasPaused bool
}

func (pm *pauseMenuState) Open(currentlyPaused bool) {
	if !pm.open {
		pm.open = true
		pm.wasPaused = currentlyPaused
	}
}

func (pm *pauseMenuState) Close() (restorePaused bool) {
	pm.open = false
	return pm.wasPaused
}

// draw renders the in-match Pause Menu modal overlay using declarative ActionStack layout.
func (pm *pauseMenuState) draw(ctx *ui.Context, canRestart, canSnapshot, canQuitToTitle bool) pauseMenuAction {
	if !pm.open {
		return pauseActionNone
	}
	if rl.IsKeyPressed(rl.KeyEscape) {
		return pauseActionResume
	}

	action := pauseActionNone
	accent := ctx.Style.Accent
	items := []ui.ActionSpec{
		{Label: "Resume Match", Primary: true, Accent: accent, OnClick: func() { action = pauseActionResume }},
		{Label: "Restart Match", Accent: accent, Hidden: !canRestart, OnClick: func() { action = pauseActionRestart }},
		{Label: "Settings", Accent: accent, OnClick: func() { action = pauseActionSettings }},
		{Label: "Save Snapshot  (F9)", Accent: accent, Hidden: !canSnapshot, OnClick: func() { action = pauseActionSnapshot }},
		{Label: "Quit to Title", Accent: ctx.Style.Warning, Hidden: !canQuitToTitle, OnClick: func() { action = pauseActionQuitToTitle }},
		{Label: "Quit Game", Accent: ctx.Style.Danger, OnClick: func() { action = pauseActionQuitGame }},
	}

	// Size panel tightly to the exact number of visible buttons
	visCount := 0
	for _, it := range items {
		if !it.Hidden {
			visCount++
		}
	}
	prefH := float32(78 + visCount*43)

	ctx.Backdrop(178)
	_, inner := ctx.ModalPanel(320, prefH, 12, 18)
	col := ctx.VBox(inner, 9)

	ctx.CenteredBoldLabel(col.CutTop(24), "GAME PAUSED", 18, ctx.Style.TextPrimary)
	col.Divider()
	col.ActionStack(ctx.Theme.RowMd, items...)

	return action
}
