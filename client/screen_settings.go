package client

import (
	"fmt"
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
)

type settingsScreenState struct {
	tab             int // 0=Controls, 1=Display & HUD, 2=Keybindings, 3=Audio
	capturingAction ActionID

	// Conflict resolution prompt when rebinding a key already assigned to another action
	hasConflict    bool
	conflictTarget ActionID
	conflictOther  ActionID
	conflictKey    int32

	statusMsg   string
	statusTimer float64
}

func (st *settingsScreenState) resetTransient() {
	st.capturingAction = ""
	st.hasConflict = false
	setNativeModalActive(false)
}

func (st *settingsScreenState) isCapturing() bool {
	return st.capturingAction != ""
}

// draw renders the 4-tab Settings modal using VBox/HBox cuts and auto-measured ScrollBoxes.
// Returns (closed, settingsChanged).
func (st *settingsScreenState) draw(ctx *ui.Context, s *Settings, km *Keymap, dt float64) (closed bool, changed bool) {
	if st.statusTimer > 0 {
		st.statusTimer -= dt
		if st.statusTimer <= 0 {
			st.statusTimer = 0
			st.statusMsg = ""
		}
	}

	// Capture mode: suspend macOS modal text-key swallowing so arrows/backspace can be bound cleanly.
	if st.capturingAction != "" {
		setNativeModalActive(false)
		k, canceled, ok := CaptureBindableKey()
		if canceled {
			st.capturingAction = ""
		} else if ok {
			if other, assigned := km.TryAssign(st.capturingAction, k); assigned {
				s.Keybinds = km.Binds
				changed = true
				st.statusMsg = fmt.Sprintf("Bound %s to [%s]", ActionLabel(st.capturingAction), KeyCodeLabel(k))
				st.statusTimer = 2.4
				st.capturingAction = ""
				st.hasConflict = false
			} else {
				st.hasConflict = true
				st.conflictTarget = st.capturingAction
				st.conflictOther = other
				st.conflictKey = k
				st.capturingAction = ""
			}
		}
	} else if rl.IsKeyPressed(rl.KeyEscape) {
		if st.hasConflict {
			st.hasConflict = false
		} else {
			st.resetTransient()
			return true, false
		}
	}

	ctx.Backdrop(180)
	panel, inner := ctx.ModalPanel(680, 540, 16, 16)
	accent := rl.NewColor(84, 178, 246, 255)
	rl.DrawRectangle(int32(panel.X), int32(panel.Y), int32(panel.W), 3, accent)

	root := ctx.VBox(inner, 10)

	// Header row: SETTINGS ... [Back]
	hdr := ctx.HBox(root.CutTop(28), 8)
	if ctx.Button(hdr.CutRight(76), "Back", false, accent) {
		ctx.ConsumeClick()
		st.resetTransient()
		return true, changed
	}
	titleR := hdr.Remaining()
	ctx.BoldLabel(titleR.X, titleR.Y+ctx.S(3), "SETTINGS", 18, accent)

	// Tabs
	tabLabels := []string{"Controls", "Display & HUD", "Keybindings", "Audio"}
	if newTab, tabChg := ctx.Segmented(root.CutTop(30), tabLabels, st.tab, accent); tabChg {
		st.tab = newTab
		st.capturingAction = ""
		st.hasConflict = false
	}

	// Carve pinned footer BEFORE body so body and footer can never overlap
	footerR := root.CutBottom(38)
	bodyR := root.Remaining()

	switch st.tab {
	case 0:
		changed = st.drawControlsTab(ctx, bodyR, s, accent) || changed
	case 1:
		changed = st.drawDisplayTab(ctx, bodyR, s, accent) || changed
	case 2:
		changed = st.drawKeybindingsTab(ctx, bodyR, s, km, accent) || changed
	case 3:
		changed = st.drawAudioTab(ctx, bodyR, s, accent) || changed
	}

	// Opaque footer strip & divider
	divY := footerR.Y - ctx.S(6)
	rl.DrawRectangle(int32(panel.X+1), int32(divY), int32(panel.W-2), int32(panel.Y+panel.H-divY-1), rl.NewColor(14, 18, 25, 250))
	rl.DrawLine(int32(inner.X), int32(divY), int32(inner.X+inner.W), int32(divY), rl.NewColor(54, 68, 86, 185))

	fhb := ctx.HBox(ui.R(footerR.X, footerR.Y+ctx.S(4), footerR.W, ctx.S(30)), 10)
	if ctx.Button(fhb.CutLeft(136), "Reset Defaults", false, rl.NewColor(232, 168, 72, 255)) {
		*s = DefaultSettings()
		km.ResetDefaults()
		s.Keybinds = km.Binds
		st.hasConflict = false
		st.capturingAction = ""
		st.statusMsg = "Restored default settings"
		st.statusTimer = 2.4
		changed = true
	}
	if ctx.Button(fhb.CutRight(112), "Save & Close", true, accent) {
		ctx.ConsumeClick()
		st.resetTransient()
		return true, true
	}
	if st.statusMsg != "" {
		msgR := fhb.Remaining()
		if msgR.W > ctx.S(60) {
			ctx.PushScissor(msgR)
			ctx.Label(msgR.X, msgR.Y+ctx.S(6), st.statusMsg, 12, ctx.Style.Good)
			ctx.PopScissor()
		}
	}

	return false, changed
}

func (st *settingsScreenState) drawControlsTab(ctx *ui.Context, r ui.Rect, s *Settings, accent rl.Color) bool {
	changed := false
	ctx.ScrollBox("settings.controls", r, 10, func(col *ui.VBox) {
		lr := col.CutTop(16)
		if ctx.RectVisible(lr) {
			ctx.Label(lr.X, lr.Y, "Input Mode (also toggleable in-game with F6)", 12, ctx.Style.TextMuted)
		}
		inModes := []InputMode{InputAuto, InputMouse, InputTrackpad}
		selIdx := 0
		for i, m := range inModes {
			if s.InputMode == m {
				selIdx = i
			}
		}
		if idx, chg := ctx.Segmented(col.CutTop(30), []string{"Auto", "Mouse", "Trackpad"}, selIdx, accent); chg {
			s.InputMode = inModes[idx]
			changed = true
		}

		if v, chg := ctx.Toggle(col.CutTop(34), "Edge Scrolling (pan near window edges)", s.EdgeScroll, accent); chg {
			s.EdgeScroll = v
			changed = true
		}

		if chg, _ := col.Sliders(accent,
			ui.SliderSpec{ID: "set_edge_spd", Label: "Edge Scroll Speed", Value: &s.EdgeScrollSpeed, Min: 0.4, Max: 2.2, Step: 0.05, Format: "%.2fx", RowH: 38},
			ui.SliderSpec{ID: "set_pan_spd", Label: "Keyboard / Trackpad Pan Speed", Value: &s.PanSpeed, Min: 0.5, Max: 2.5, Step: 0.05, Format: "%.2fx", RowH: 38},
			ui.SliderSpec{ID: "set_zoom_spd", Label: "Zoom Sensitivity", Value: &s.ZoomSpeed, Min: 0.05, Max: 0.25, Step: 0.01, Format: "%.2f", RowH: 38},
		); chg {
			changed = true
		}
	})
	return changed
}

func (st *settingsScreenState) drawDisplayTab(ctx *ui.Context, r ui.Rect, s *Settings, accent rl.Color) bool {
	changed := false
	ctx.ScrollBox("settings.display", r, 9, func(col *ui.VBox) {
		scalePct := float64(s.UIScale) * 100.0
		if v, chg, _ := ctx.Slider("set_ui_scale", col.CutTop(38), "UI Scale (75% - 200%)", scalePct, 75, 200, 5, "%.0f%%", accent); chg {
			s.UIScale = float32(math.Round(v)) / 100.0
			changed = true
		}

		if v, chg := ctx.Toggle(col.CutTop(34), "Fullscreen Window", s.Fullscreen, accent); chg {
			s.Fullscreen = v
			changed = true
		}

		if chg, _ := col.Sliders(accent,
			ui.SliderSpec{ID: "set_pitch", Label: "Default Camera Pitch", Value: &s.CameraPitchDeg, Min: MinCameraPitchDeg, Max: MaxCameraPitchDeg, Step: 1, Format: "%.0f°", RowH: 38},
		); chg {
			changed = true
		}

		isoVals := []string{"1x", "2x", "off"}
		lr1 := col.CutTop(14)
		if ctx.RectVisible(lr1) {
			ctx.Label(lr1.X, lr1.Y, "Terrain Isolines Density", 12, ctx.Style.TextMuted)
		}
		if idx, chg := ctx.Segmented(col.CutTop(28), []string{"1x (Rare)", "2x (Dense)", "Off"}, indexOfString(isoVals, s.Isolines, 0), accent); chg {
			s.Isolines = isoVals[idx]
			changed = true
		}

		rcVals := []RangeCircleMode{RangeCirclesSelected, RangeCirclesAlways, RangeCirclesNever}
		rcIdx := 0
		for i, rv := range rcVals {
			if s.RangeCircles == rv {
				rcIdx = i
			}
		}
		lr2 := col.CutTop(14)
		if ctx.RectVisible(lr2) {
			ctx.Label(lr2.X, lr2.Y, "Weapon Range Circles", 12, ctx.Style.TextMuted)
		}
		if idx, chg := ctx.Segmented(col.CutTop(28), []string{"Selected Only", "Always", "Never"}, rcIdx, accent); chg {
			s.RangeCircles = rcVals[idx]
			changed = true
		}

		hbVals := []HealthBarMode{HealthBarsDamagedOrSelected, HealthBarsSelected, HealthBarsAlways}
		hbIdx := 0
		for i, hv := range hbVals {
			if s.HealthBars == hv {
				hbIdx = i
			}
		}
		lr3 := col.CutTop(14)
		if ctx.RectVisible(lr3) {
			ctx.Label(lr3.X, lr3.Y, "Unit Health Bars", 12, ctx.Style.TextMuted)
		}
		if idx, chg := ctx.Segmented(col.CutTop(28), []string{"Damaged / Sel", "Selected Only", "Always"}, hbIdx, accent); chg {
			s.HealthBars = hbVals[idx]
			changed = true
		}

		col.Space(4)
		ahR := col.CutTop(16)
		if ctx.RectVisible(ahR) {
			ctx.BoldLabel(ahR.X, ahR.Y, "Alert Feed Categories", 12, accent)
		}
		alertRows := []struct {
			label string
			val   *bool
		}{
			{"Under Attack Alerts & Pings", &s.Alerts.UnderAttack},
			{"Sector Captured / Lost", &s.Alerts.Sectors},
			{"Defence / Bridge Destroyed", &s.Alerts.Structures},
			{"Domination Countdown Started", &s.Alerts.Domination},
			{"Unit Ready Notifications", &s.Alerts.UnitReady},
		}
		for _, ar := range alertRows {
			if v, chg := ctx.Toggle(col.CutTop(30), ar.label, *ar.val, accent); chg {
				*ar.val = v
				changed = true
			}
		}
	})
	return changed
}

func (st *settingsScreenState) drawKeybindingsTab(ctx *ui.Context, r ui.Rect, s *Settings, km *Keymap, accent rl.Color) bool {
	changed := false
	tabBox := ctx.VBox(r, 8)

	// Conflict resolution banner pinned cleanly above the scroll list
	if st.hasConflict {
		banR := tabBox.CutTop(64)
		rl.DrawRectangle(int32(banR.X), int32(banR.Y), int32(banR.W), int32(banR.H), rl.NewColor(54, 30, 18, 240))
		rl.DrawRectangleLines(int32(banR.X), int32(banR.Y), int32(banR.W), int32(banR.H), ctx.Style.Warning)
		bv := ctx.VBox(banR.InsetXY(ctx.S(10), ctx.S(6)), 6)
		msg := fmt.Sprintf("[%s] is already bound to %q — choose how to resolve:", KeyCodeLabel(st.conflictKey), ActionLabel(st.conflictOther))
		mr := bv.CutTop(16)
		ctx.BoldLabel(mr.X, mr.Y, msg, 12, ctx.Style.Warning)
		ctx.ActionRow(bv.CutTop(26), 8,
			ui.ActionSpec{Label: "Swap Keys", Primary: true, Accent: accent, OnClick: func() {
				km.Swap(st.conflictTarget, st.conflictOther)
				s.Keybinds = km.Binds
				st.hasConflict = false
				st.statusMsg = fmt.Sprintf("Swapped %s <-> %s", ActionLabel(st.conflictTarget), ActionLabel(st.conflictOther))
				st.statusTimer = 2.4
				changed = true
			}},
			ui.ActionSpec{Label: "Replace (Unbind)", Accent: ctx.Style.Danger, OnClick: func() {
				km.ForceAssign(st.conflictTarget, st.conflictKey)
				s.Keybinds = km.Binds
				st.hasConflict = false
				st.statusMsg = fmt.Sprintf("Rebound %s to [%s]", ActionLabel(st.conflictTarget), KeyCodeLabel(st.conflictKey))
				st.statusTimer = 2.4
				changed = true
			}},
			ui.ActionSpec{Label: "Cancel", Accent: ctx.Style.PanelBorder, OnClick: func() {
				st.hasConflict = false
			}},
		)
	}

	ctx.ScrollBox("settings.keys", tabBox.Remaining(), 4, func(col *ui.VBox) {
		prevCat := ""
		for _, a := range AllActions {
			if a.Category != prevCat {
				if prevCat != "" {
					col.Space(4)
				}
				cr := col.CutTop(22)
				if ctx.RectVisible(cr) {
					ctx.BoldLabel(cr.X+ctx.S(2), cr.Y+ctx.S(3), a.Category, 12, accent)
				}
				prevCat = a.Category
			}
			rowR := col.CutTop(30)
			if !ctx.RectVisible(rowR) {
				continue
			}
			rl.DrawRectangle(int32(rowR.X), int32(rowR.Y), int32(rowR.W), int32(rowR.H), ctx.Style.CardBg)
			rl.DrawRectangleLines(int32(rowR.X), int32(rowR.Y), int32(rowR.W), int32(rowR.H), rl.NewColor(44, 56, 72, 180))

			rhb := ctx.HBox(rowR.InsetXY(ctx.S(6), ctx.S(3)), 8)
			btnR := rhb.CutRight(126)
			lblR := rhb.Remaining()
			ctx.Label(lblR.X+ctx.S(4), lblR.Y+ctx.S(4), a.Label, 12, ctx.Style.TextPrimary)

			isCap := st.capturingAction == a.ID
			btnLbl := km.Label(a.ID)
			btnAccent := accent
			if isCap {
				btnLbl = "Press key..."
				btnAccent = ctx.Style.Warning
			}
			if ctx.Button(btnR, btnLbl, isCap, btnAccent) {
				if isCap {
					st.capturingAction = ""
				} else {
					st.capturingAction = a.ID
					st.hasConflict = false
				}
			}
		}
	})
	return changed
}

func (st *settingsScreenState) drawAudioTab(ctx *ui.Context, r ui.Rect, s *Settings, accent rl.Color) bool {
	changed := false
	ctx.ScrollBox("settings.audio", r, 10, func(col *ui.VBox) {
		nr := col.CutTop(18)
		if ctx.RectVisible(nr) {
			ctx.Label(nr.X, nr.Y, "Audio volume preferences are saved now and will activate once audio effects are added.", 12, ctx.Style.TextMuted)
		}
		if chg, _ := col.Sliders(accent,
			ui.SliderSpec{ID: "set_vol_master", Label: "Master Volume", Value: &s.MasterVolume, Min: 0, Max: 100, Step: 1, Scale: 100, Format: "%.0f%%", RowH: 38},
			ui.SliderSpec{ID: "set_vol_sfx", Label: "Sound Effects Volume", Value: &s.SFXVolume, Min: 0, Max: 100, Step: 1, Scale: 100, Format: "%.0f%%", RowH: 38},
			ui.SliderSpec{ID: "set_vol_ui", Label: "UI & Alert Volume", Value: &s.UIVolume, Min: 0, Max: 100, Step: 1, Scale: 100, Format: "%.0f%%", RowH: 38},
		); chg {
			changed = true
		}
	})
	return changed
}
