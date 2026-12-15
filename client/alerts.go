package client

import (
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/vec"
)

const (
	alertFeedMaxVisible = 4
	alertFeedMaxAge     = 6.0
	alertHistoryMax     = 12
	alertHistoryMaxAge  = 30.0
	minimapPingMaxAge   = 2.6
)

type alertItem struct {
	Kind   string
	Text   string
	Pos    vec.Vec2
	Color  rl.Color
	Age    float64
	MaxAge float64
}

type minimapPing struct {
	Pos    vec.Vec2
	Color  rl.Color
	Age    float64
	MaxAge float64
}

// alertManager receives filtered gameplay alerts from sim, renders the top-left fading clickable
// feed, manages expanding minimap ping rings, and powers [Tab] jump-to-alert camera cycling.
type alertManager struct {
	feed       []alertItem
	history    []alertItem // newest first, kept up to alertHistoryMaxAge for Tab jump
	pings      []minimapPing
	jumpCursor int
}

func (am *alertManager) Reset() {
	am.feed = am.feed[:0]
	am.history = am.history[:0]
	am.pings = am.pings[:0]
	am.jumpCursor = 0
}

// Ingest processes newly drained sim gameplay alerts for playerTeam (or both teams in spectator).
func (am *alertManager) Ingest(events []sim.SimEvent, playerTeam int, spectator bool, filter AlertSettings) {
	for _, ev := range events {
		if !alertAllowedByFilter(ev.Kind, filter) {
			continue
		}
		if !spectator && ev.Team >= 0 && ev.Team != playerTeam && ev.Kind != "domination_started" && ev.Kind != "bridge_destroyed" {
			continue
		}
		col := alertColorFor(ev, playerTeam)
		item := alertItem{
			Kind:   ev.Kind,
			Text:   ev.Detail,
			Pos:    ev.Pos,
			Color:  col,
			Age:    0,
			MaxAge: alertFeedMaxAge,
		}
		// Prepend newest alert
		am.feed = append([]alertItem{item}, am.feed...)
		if len(am.feed) > alertFeedMaxVisible {
			am.feed = am.feed[:alertFeedMaxVisible]
		}
		if ev.Pos.X != 0 || ev.Pos.Y != 0 {
			histItem := item
			histItem.MaxAge = alertHistoryMaxAge
			am.history = append([]alertItem{histItem}, am.history...)
			if len(am.history) > alertHistoryMax {
				am.history = am.history[:alertHistoryMax]
			}
			am.jumpCursor = 0
			am.pings = append(am.pings, minimapPing{
				Pos:    ev.Pos,
				Color:  col,
				Age:    0,
				MaxAge: minimapPingMaxAge,
			})
			if len(am.pings) > 16 {
				am.pings = am.pings[len(am.pings)-16:]
			}
		}
	}
}

func alertAllowedByFilter(kind string, f AlertSettings) bool {
	switch kind {
	case "under_attack":
		return f.UnderAttack
	case "sector_captured", "sector_lost":
		return f.Sectors
	case "defence_destroyed", "bridge_destroyed":
		return f.Structures
	case "domination_started":
		return f.Domination
	case "unit_ready":
		return f.UnitReady
	default:
		return false
	}
}

func alertColorFor(ev sim.SimEvent, playerTeam int) rl.Color {
	switch ev.Kind {
	case "under_attack":
		return rl.NewColor(246, 86, 78, 255)
	case "sector_captured":
		return rl.NewColor(84, 224, 142, 255)
	case "sector_lost":
		return rl.NewColor(248, 166, 62, 255)
	case "defence_destroyed", "bridge_destroyed":
		return rl.NewColor(250, 128, 66, 255)
	case "domination_started":
		if ev.Team == playerTeam {
			return rl.NewColor(96, 226, 248, 255)
		}
		return rl.NewColor(246, 86, 78, 255)
	case "unit_ready":
		return rl.NewColor(126, 206, 255, 255)
	default:
		return rl.NewColor(210, 224, 240, 255)
	}
}

// Update ages active alerts, history entries, and minimap pings.
func (am *alertManager) Update(dt float64) {
	if dt <= 0 {
		return
	}
	keepFeed := am.feed[:0]
	for _, a := range am.feed {
		a.Age += dt
		if a.Age < a.MaxAge {
			keepFeed = append(keepFeed, a)
		}
	}
	am.feed = keepFeed

	keepHist := am.history[:0]
	for _, a := range am.history {
		a.Age += dt
		if a.Age < a.MaxAge {
			keepHist = append(keepHist, a)
		}
	}
	am.history = keepHist
	if am.jumpCursor >= len(am.history) {
		am.jumpCursor = 0
	}

	keepPings := am.pings[:0]
	for _, p := range am.pings {
		p.Age += dt
		if p.Age < p.MaxAge {
			keepPings = append(keepPings, p)
		}
	}
	am.pings = keepPings
}

// JumpToNext centers cam on the next recent alert in history (cycling backward via Tab).
func (am *alertManager) JumpToNext(cam *Camera) bool {
	if len(am.history) == 0 || cam == nil {
		return false
	}
	if am.jumpCursor < 0 || am.jumpCursor >= len(am.history) {
		am.jumpCursor = 0
	}
	target := am.history[am.jumpCursor]
	am.jumpCursor = (am.jumpCursor + 1) % len(am.history)
	cam.X = target.Pos.X
	cam.Y = target.Pos.Y
	cam.Clamp()
	am.pings = append(am.pings, minimapPing{
		Pos:    target.Pos,
		Color:  target.Color,
		Age:    0,
		MaxAge: 1.4,
	})
	return true
}

func (am *alertManager) ActivePings() []minimapPing {
	return am.pings
}

// DrawFeed renders up to 4 compact fading alert banners in the top-left corner below topY.
// Clicking any alert jumps the camera to its world position.
func (am *alertManager) DrawFeed(ctx *ui.Context, cam *Camera, topY float32) {
	if ctx == nil || len(am.feed) == 0 {
		return
	}
	maxW := float32(math.Min(float64(ctx.S(276)), float64(ctx.ScreenW*0.42)))
	area := ctx.DockRect(ui.AnchorTopLeft, maxW, ctx.S(120), 12, 8, topY)
	col := ctx.VBox(area, 4)

	for i := range am.feed {
		a := &am.feed[i]
		alphaFrac := 1.0
		if rem := a.MaxAge - a.Age; rem < 1.2 {
			alphaFrac = vec.Clamp(rem/1.2, 0, 1)
		}
		alpha := uint8(math.Round(228 * alphaFrac))
		if alpha < 12 {
			continue
		}
		txtW := ui.MeasureTextBold(a.Text, ctx.FontSize(12)).X
		w := txtW + ctx.S(26)
		if w > maxW {
			w = maxW
		}
		if w < ctx.S(120) {
			w = ctx.S(120)
		}
		row := col.CutTop(24)
		r := ui.R(row.X, row.Y, w, row.H)
		hover := r.Contains(ctx.MouseX, ctx.MouseY)
		if hover {
			ctx.ConsumedMouse = true
			alpha = 246
		}
		bg := rl.NewColor(14, 20, 28, alpha)
		if hover {
			bg = rl.NewColor(26, 38, 52, alpha)
		}
		barCol := rl.NewColor(a.Color.R, a.Color.G, a.Color.B, alpha)
		border := rl.NewColor(a.Color.R, a.Color.G, a.Color.B, uint8(math.Round(float64(alpha)*0.75)))
		rl.DrawRectangle(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), bg)
		rl.DrawRectangle(int32(r.X), int32(r.Y), int32(ctx.S(4)), int32(r.H), barCol)
		rl.DrawRectangleLines(int32(r.X), int32(r.Y), int32(r.W), int32(r.H), border)

		txtCol := rl.NewColor(238, 244, 252, alpha)
		ctx.BoldLabel(r.X+ctx.S(10), r.Y+ctx.S(5), a.Text, 12, txtCol)

		if hover && ctx.MousePressed && cam != nil && (a.Pos.X != 0 || a.Pos.Y != 0) {
			cam.X = a.Pos.X
			cam.Y = a.Pos.Y
			cam.Clamp()
			ctx.ConsumeClick()
		}
	}
}
