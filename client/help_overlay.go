package client

import (
	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
)

func drawHelpHintBadge(ctx *ui.Context, showHelp bool) {
	bw := ctx.S(84)
	bh := ctx.S(24)
	r := ui.R(ctx.ScreenW-bw-ctx.S(12), ctx.S(10), bw, bh)
	bg := rl.NewColor(16, 22, 30, 185)
	fg := rl.NewColor(195, 215, 235, 255)
	if showHelp {
		bg = rl.NewColor(54, 128, 196, 225)
		fg = rl.RayWhite
	}
	ctx.Badge(r, "? Help", bg, fg)
}

func drawHelpPanel(ctx *ui.Context, sandbox bool) {
	pw := ctx.S(556)
	ph := ctx.S(492)
	if sandbox {
		ph = ctx.S(600)
	}
	panel := ui.R((ctx.ScreenW-pw)*0.5, (ctx.ScreenH-ph)*0.5, pw, ph)
	ctx.Panel(panel)

	ctx.BoldLabel(panel.X+ctx.S(18), panel.Y+ctx.S(12), "CONTROLS & HOTKEYS", 17, ctx.Style.TextPrimary)
	ctx.Label(panel.X+panel.W-ctx.S(154), panel.Y+ctx.S(15), "[?] or [Esc] to close", 12, ctx.Style.TextMuted)
	rl.DrawLine(int32(panel.X+ctx.S(14)), int32(panel.Y+ctx.S(40)), int32(panel.X+panel.W-ctx.S(14)), int32(panel.Y+ctx.S(40)), ctx.Style.PanelBorder)

	type helpRow struct {
		key  string
		desc string
	}
	drawSection := func(y float32, title string, rows []helpRow) float32 {
		ctx.BoldLabel(panel.X+ctx.S(18), y, title, 13, rl.NewColor(110, 190, 255, 255))
		y += ctx.S(20)
		for _, r := range rows {
			ctx.Label(panel.X+ctx.S(26), y, r.key, 13, rl.NewColor(246, 216, 126, 255))
			ctx.Label(panel.X+ctx.S(204), y, r.desc, 13, ctx.Style.TextPrimary)
			y += ctx.S(19)
		}
		return y + ctx.S(8)
	}

	y := panel.Y + ctx.S(50)
	y = drawSection(y, "SELECTION & ORDERS", []helpRow{
		{"Left-Click / Drag", "Select unit, HQ/Factory, or box-select squad"},
		{"Double-Click Unit", "Select all on-screen units of same type"},
		{"Right-Click", "Move / Attack enemy / Set factory rally point"},
		{"Alt + Right-Click", "Full-speed move (no group speed match)"},
		{"A / P / G / S / H", "Attack-Move / Patrol / Attack-Ground / Stop / Hold"},
		{"B / N", "Build Gun Turret / Build Howitzer"},
		{"F / J", "Cycle Fire Stance / Cycle Move Stance"},
		{".", "Cycle idle factory"},
		{"Ctrl+0..9 / 0..9", "Assign / recall control group (double-tap centers)"},
		{"Alt (hold) / Esc", "Show all HP bars / Cancel or clear selection"},
	})

	y = drawSection(y, "CAMERA, DEBUG & SIMULATION", []helpRow{
		{"Arrow Keys / Edge", "Pan camera (Trackpad: 2-finger scroll / Option+drag)"},
		{"Scroll / + / -", "Zoom around cursor (Trackpad: Option+scroll)"},
		{"V / Q, E / M", "Cycle/tilt camera (60°..80°) / Cycle minimap size"},
		{"I", "Cycle terrain isolines (1x / 2x / Off)"},
		{"Space / ;", "Active Pause / Single-step while paused (Sandbox: .)"},
		{"[ / ]", "Decrease / increase sim speed (0.5x .. 3.0x)"},
		{"F1-F4, F7", "Toggle AI debug overlays (Threat/Tasks/Posture/Plans/Belief)"},
		{"F5 / F6 / F9", "Cycle telemetry / Mouse vs Trackpad / Snapshot (PNG + note)"},
	})

	if sandbox {
		drawSection(y, "SANDBOX TOOLS", []helpRow{
			{"1 / 2 / 3 / 4 / 5", "Light / Med / Heavy / Boulder / Artillery"},
			{"6 / 7 / 8", "Grunt / Rocket Bot / Sniper (bipedal robots)"},
			{"T / X / B", "Toggle team (Blue/Red) / Detonate blast / Brake all"},
			{"C / R", "Clear all units / Reset current scene"},
		})
	}
}
