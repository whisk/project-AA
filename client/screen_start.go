package client

import (
	"fmt"
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/mapgen"
)

type startScreenAction int

const (
	startActionNone startScreenAction = iota
	startActionQuickStart
	startActionCustomMatch
	startActionSettings
	startActionQuit
)

type startScreenState struct {
	generating  bool
	genReqID    int
	genAnimTime float64
	genErr      string
	pendingCh   chan asyncMatchResult
}

type asyncMatchResult struct {
	reqID   int
	req     MatchLaunchRequest
	session *MatchSession
	err     error
}

func (st *startScreenState) beginQuickStart(
	settings Settings,
	startFn func(MatchLaunchRequest) (*MatchSession, error),
) {
	if startFn == nil || st.generating {
		return
	}
	seed := randomPositiveSeed()
	preset := settings.QuickStartPreset
	if preset == "" {
		preset = "medium"
	}
	diff := settings.QuickStartDifficulty
	if diff == "" {
		diff = "normal"
	}
	params := mapgen.DefaultGenerateParams(preset, "abandoned_earth", seed)
	params.CandidateBudget = 1
	req := MatchLaunchRequest{
		Source:     MapSourceProcedural,
		Params:     params,
		PlayerSide: 0,
		Difficulty: diff,
		Seed:       seed,
	}
	st.generating = true
	st.genReqID++
	st.genAnimTime = 0
	st.genErr = ""
	reqID := st.genReqID
	ch := make(chan asyncMatchResult, 1)
	st.pendingCh = ch
	go func() {
		sess, err := startFn(req)
		ch <- asyncMatchResult{reqID: reqID, req: req, session: sess, err: err}
	}()
}

// pollAsync checks whether a background Quick Start map generation job has finished.
func (st *startScreenState) pollAsync() (*MatchSession, MatchLaunchRequest, bool) {
	if !st.generating || st.pendingCh == nil {
		return nil, MatchLaunchRequest{}, false
	}
	select {
	case res := <-st.pendingCh:
		st.generating = false
		st.pendingCh = nil
		if res.reqID != st.genReqID {
			if res.session != nil && res.session.World != nil {
				res.session.World.Destroy()
			}
			return nil, MatchLaunchRequest{}, false
		}
		if res.err != nil {
			st.genErr = res.err.Error()
			return nil, MatchLaunchRequest{}, false
		}
		return res.session, res.req, true
	default:
		return nil, MatchLaunchRequest{}, false
	}
}

func (st *startScreenState) cancelGeneration() {
	if st.generating {
		st.genReqID++
		st.generating = false
	}
}

// draw renders the Title / Start Screen centered over the live 3D battlefield backdrop.
// Returns (action, settingsChanged).
func (st *startScreenState) draw(ctx *ui.Context, settings *Settings, dt float64, canQuickStart bool) (startScreenAction, bool) {
	st.genAnimTime += dt
	settingsChanged := false
	action := startActionNone
	accent := ctx.Style.Accent

	ctx.Backdrop(155)
	_, inner := ctx.ModalPanel(468, 424, 12, 20)
	col := ctx.VBox(inner, 8)

	// Header
	ctx.CenteredBoldLabel(col.CutTop(26), "PROJECT AA", ctx.Theme.FontHero, ctx.Style.TextPrimary)
	ctx.CenteredLabel(col.CutTop(16), "Tactical 3D Vehicle RTS", ctx.Theme.FontMd, ctx.Style.TextMuted)
	col.Divider()

	if st.generating {
		// Pin Cancel button at bottom and center status in remaining area
		cancelRow := col.CutBottom(32)
		rem := col.Remaining()
		mid := ctx.VBox(rem.InsetXY(ctx.S(12), ctx.S(36)), 10)
		dots := int(st.genAnimTime*3.0) % 4
		ctx.CenteredBoldLabel(mid.CutTop(24), "Generating random battlefield"+"..."[:dots], 15, accent)
		ctx.CenteredLabel(mid.CutTop(18),
			fmt.Sprintf("Size: %s   •   Difficulty: %s", titleWord(settings.QuickStartPreset), titleWord(settings.QuickStartDifficulty)),
			ctx.Theme.FontMd, ctx.Style.TextMuted)
		mid.Space(8)
		barR := mid.CutTop(8)
		rl.DrawRectangle(int32(barR.X), int32(barR.Y), int32(barR.W), int32(barR.H), ctx.Style.BarBg)
		shimmerFrac := float32(0.5 + 0.5*math.Sin(st.genAnimTime*3.2))
		segW := barR.W * 0.34
		rl.DrawRectangle(int32(barR.X+(barR.W-segW)*shimmerFrac), int32(barR.Y), int32(segW), int32(barR.H), accent)
		rl.DrawRectangleLines(int32(barR.X), int32(barR.Y), int32(barR.W), int32(barR.H), ctx.Style.PanelBorder)

		cancelBtn := ui.R(cancelRow.X+(cancelRow.W-ctx.S(130))*0.5, cancelRow.Y, ctx.S(130), cancelRow.H)
		if ctx.Button(cancelBtn, "Cancel", false, ctx.Style.Danger) || rl.IsKeyPressed(rl.KeyEscape) {
			st.cancelGeneration()
		}
		return startActionNone, false
	}

	// Pin bottom status/hint line
	footerR := col.CutBottom(18)

	// Primary action: Quick Start (Random Map)
	col.ActionStack(ctx.Theme.RowLg, ui.ActionSpec{
		Label:    "Quick Start  (Random Map)",
		Primary:  true,
		Accent:   accent,
		Disabled: !canQuickStart,
		OnClick:  func() { action = startActionQuickStart },
	})
	if canQuickStart && rl.IsKeyPressed(rl.KeyEnter) {
		action = startActionQuickStart
	}

	// Inline Quick Start pills (Map Size + Difficulty)
	presets := []string{"small", "medium", "large", "huge"}
	presetLabels := []string{"Small", "Medium", "Large", "Huge"}
	curPreset := indexOfString(presets, settings.QuickStartPreset, 1)
	col.FormRow("Map Size", 26, func(r ui.Rect) {
		if idx, ch := ctx.Segmented(r, presetLabels, curPreset, accent); ch {
			settings.QuickStartPreset = presets[idx]
			settingsChanged = true
		}
	})

	diffs := []string{"easy", "normal", "hard", "brutal"}
	diffLabels := []string{"Easy", "Normal", "Hard", "Brutal"}
	curDiff := indexOfString(diffs, settings.QuickStartDifficulty, 1)
	col.FormRow("Difficulty", 26, func(r ui.Rect) {
		if idx, ch := ctx.Segmented(r, diffLabels, curDiff, accent); ch {
			settings.QuickStartDifficulty = diffs[idx]
			settingsChanged = true
		}
	})

	col.Divider()

	// Secondary navigation actions
	col.ActionStack(ctx.Theme.RowMd, ui.ActionSpec{
		Label:   "Custom Match & Map Generator",
		Accent:  accent,
		OnClick: func() { action = startActionCustomMatch },
	})
	ctx.ActionRow(col.CutTop(ctx.Theme.RowMd), ctx.Theme.GapMd,
		ui.ActionSpec{Label: "Settings", Accent: accent, OnClick: func() { action = startActionSettings }},
		ui.ActionSpec{Label: "Quit", Accent: ctx.Style.Danger, OnClick: func() { action = startActionQuit }},
	)

	if st.genErr != "" {
		ctx.CenteredLabel(footerR, "Error: "+st.genErr, ctx.Theme.FontSm, ctx.Style.Danger)
	} else {
		ctx.CenteredLabel(footerR, "Enter: Quick Start  •  Click Custom Match for all mapgen sliders & preview", ctx.Theme.FontSm, ctx.Style.TextMuted)
	}

	return action, settingsChanged
}

func titleWord(s string) string {
	if s == "" {
		return ""
	}
	b := []byte(s)
	if b[0] >= 'a' && b[0] <= 'z' {
		b[0] -= 'a' - 'A'
	}
	return string(b)
}

func indexOfString(items []string, val string, fallback int) int {
	for i, s := range items {
		if s == val {
			return i
		}
	}
	return fallback
}
