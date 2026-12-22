package client

import (
	"fmt"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
)

func drawHelpHintBadge(ctx *ui.Context, showHelp bool) {
	r := ctx.DockRect(ui.AnchorTopRight, ctx.S(84), ctx.S(24), 12, 10, 0)
	bg := rl.NewColor(16, 22, 30, 185)
	fg := rl.NewColor(195, 215, 235, 255)
	if showHelp {
		bg = rl.NewColor(54, 128, 196, 225)
		fg = rl.RayWhite
	}
	ctx.Badge(r, "? Help", bg, fg)
}

func drawHelpPanel(ctx *ui.Context, sandbox bool, km *Keymap) {
	if km == nil {
		km = NewKeymap(nil)
	}
	prefH := float32(492)
	if sandbox {
		prefH = 596
	}
	_, inner := ctx.ModalPanel(568, prefH, 12, 16)
	root := ctx.VBox(inner, 8)

	// Header row
	hdr := ctx.HBox(root.CutTop(24), 8)
	hintTxt := fmt.Sprintf("[%s] or [Esc] to close", km.Label(ActionHelp))
	hintW := ui.MeasureText(hintTxt, ctx.FontSize(12)).X
	hintR := hdr.CutRightPx(hintW)
	titleR := hdr.Remaining()
	ctx.BoldLabel(titleR.X, titleR.Y, "CONTROLS & HOTKEYS", ctx.Theme.FontHeader, ctx.Style.TextPrimary)
	ctx.Label(hintR.X, hintR.Y+ctx.S(3), hintTxt, ctx.Theme.FontMd, ctx.Style.TextMuted)
	root.Divider()

	type helpRow struct {
		key  string
		desc string
	}
	type helpSection struct {
		title string
		rows  []helpRow
	}
	sections := []helpSection{
		{
			title: "SELECTION & ORDERS",
			rows: []helpRow{
				{"Left-Click / Drag", "Select unit, Facility complex, or box-select squad"},
				{"Double-Click Unit", "Select all on-screen units of same type"},
				{"Right-Click", "Move / Attack / Repair (Engineer) / Set rally"},
				{"Alt + Right-Click", "Full-speed move (no group speed match)"},
				{fmt.Sprintf("%s / %s / %s / %s / %s", km.Label(ActionAttackMove), km.Label(ActionPatrol), km.Label(ActionAttackGround), km.Label(ActionStop), km.Label(ActionHoldPosition)), "Attack-Move / Patrol / Attack-Ground / Stop / Hold"},
				{fmt.Sprintf("%s / %s", km.Label(ActionBuildTurret), km.Label(ActionBuildHowitzer)), "Build Gun Turret / Build Howitzer"},
				{fmt.Sprintf("%s / %s", km.Label(ActionFireStance), km.Label(ActionMoveStance)), "Cycle Fire Stance / Cycle Move Stance"},
				{fmt.Sprintf("%s / %s", km.Label(ActionIdleFactory), km.Label(ActionJumpAlert)), "Cycle idle factory / Jump to latest alert"},
				{"Ctrl+0..9 / 0..9", "Assign / recall control group (double-tap centers)"},
				{"Alt (hold) / Esc", "Show all HP bars / Cancel or Pause Menu"},
			},
		},
		{
			title: "CAMERA, DEBUG & SIMULATION",
			rows: []helpRow{
				{"Arrows / Edge", "Pan camera (Trackpad: 2-finger scroll / Option+drag)"},
				{fmt.Sprintf("Scroll / %s / %s", km.Label(ActionZoomIn), km.Label(ActionZoomOut)), "Zoom around cursor (Trackpad: Option+scroll)"},
				{fmt.Sprintf("%s / %s,%s / %s", km.Label(ActionCyclePitch), km.Label(ActionTiltDown), km.Label(ActionTiltUp), km.Label(ActionCycleMinimap)), "Cycle/tilt camera (60°..80°) / Cycle minimap size"},
				{km.Label(ActionCycleIsolines), "Cycle terrain isolines (1x / 2x / Off)"},
				{fmt.Sprintf("%s / ;", km.Label(ActionPause)), "Active Pause / Single-step while paused (Sandbox: .)"},
				{fmt.Sprintf("%s / %s", km.Label(ActionSpeedDown), km.Label(ActionSpeedUp)), "Decrease / increase sim speed (0.5x .. 3.0x)"},
				{"F1-F4, F7", "Toggle AI debug overlays (Threat/Tasks/Posture/Plans/Belief)"},
				{fmt.Sprintf("%s / %s / %s", km.Label(ActionTelemetry), km.Label(ActionToggleInput), km.Label(ActionSnapshot)), "Cycle telemetry / Mouse vs Trackpad / Snapshot (PNG + note)"},
			},
		},
	}
	if sandbox {
		sections = append(sections, helpSection{
			title: "SANDBOX TOOLS",
			rows: []helpRow{
				{"1 / 2 / 3 / 4 / 5", "Light / Med / Heavy / Boulder / Artillery"},
				{"6 / 7 / 8", "LRA / MLRS / Howitzer turret"},
				{"T / X / B", "Toggle team (Blue/Red) / Detonate blast / Brake all"},
				{"C / R", "Clear all units / Reset current scene"},
			},
		})
	}

	// Auto-measured ScrollBox ensures ? Help scrolls cleanly even at 200% UI scale in 1280x720!
	ctx.ScrollBox("help.body", root.Remaining(), 3, func(col *ui.VBox) {
		keyColW := float32(176)
		for sIdx, sec := range sections {
			if sIdx > 0 {
				col.Space(6)
			}
			tr := col.CutTop(18)
			if ctx.RectVisible(tr) {
				ctx.BoldLabel(tr.X, tr.Y, sec.title, 13, rl.NewColor(110, 190, 255, 255))
			}
			for _, row := range sec.rows {
				rr := col.CutTop(18)
				if !ctx.RectVisible(rr) {
					continue
				}
				hb := ctx.HBox(rr, 8)
				kr := hb.CutLeft(keyColW)
				dr := hb.Remaining()
				ctx.Label(kr.X+ctx.S(6), kr.Y, row.key, 13, rl.NewColor(246, 216, 126, 255))
				ctx.Label(dr.X, dr.Y, row.desc, 13, ctx.Style.TextPrimary)
			}
		}
	})
}
