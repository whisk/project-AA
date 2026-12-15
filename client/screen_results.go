package client

import (
	"fmt"
	"math"
	"sort"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/whisk/project-aa/client/ui"
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim"
)

type resultsScreenAction int

const (
	resultsActionNone resultsScreenAction = iota
	resultsActionRestart
	resultsActionReplay
	resultsActionNewMatch
	resultsActionMainMenu
)

type resultsScreenState struct {
	tab        int // 0 = Summary & Unit Breakdown, 1 = Timeline Graphs
	inspecting bool
}

func (st *resultsScreenState) Reset() {
	st.tab = 0
	st.inspecting = false
}

// draw renders the full post-match Results & Analytics screen (or a compact floating
// "Return to Results" pill while inspecting the battlefield).
func (st *resultsScreenState) draw(
	ctx *ui.Context,
	view sim.View,
	stats sim.MatchStatsSnapshot,
	winner int,
	playerTeam int,
	spectator bool,
	mapName string,
	seed int64,
	canRestart bool,
	canReplay bool,
	canMenu bool,
	topOffset float32,
) resultsScreenAction {
	if ctx == nil || view == nil {
		return resultsActionNone
	}

	accent := ctx.Style.Accent
	// Compact floating return pill while inspecting the live battlefield wreckage
	if st.inspecting {
		pr := ctx.DockRect(ui.AnchorTopCenter, ctx.S(186), ctx.S(30), 0, 10, topOffset)
		if ctx.Button(pr, "Return to Results", true, accent) || rl.IsKeyPressed(rl.KeyEscape) {
			st.inspecting = false
		}
		return resultsActionNone
	}

	ctx.Backdrop(185)
	panel, inner := ctx.ModalPanel(760, 570, 16, 16)
	root := ctx.VBox(inner, 8)

	// 1. Outcome Banner
	title := "DRAW"
	bannerCol := ctx.Style.Warning
	if spectator {
		switch winner {
		case 0:
			title = "BLUE VICTORY"
			bannerCol = ui.TeamAccent(0)
		case 1:
			title = "RED VICTORY"
			bannerCol = ui.TeamAccent(1)
		}
	} else {
		switch {
		case winner == playerTeam:
			title = "VICTORY"
			bannerCol = rl.NewColor(84, 232, 142, 255)
		case winner == 1-playerTeam:
			title = "DEFEAT"
			bannerCol = ctx.Style.Danger
		}
	}

	ctx.CenteredBoldLabel(root.CutTop(28), title, ctx.Theme.FontHero, bannerCol)

	tickRate := 30.0
	if gd := view.GameData(); gd != nil && gd.Physics.TickRate > 0 {
		tickRate = float64(gd.Physics.TickRate)
	}
	matchSec := int(math.Floor(float64(view.Tick()) / tickRate))
	clockStr := fmt.Sprintf("%d:%02d", matchSec/60, matchSec%60)
	metaLine := fmt.Sprintf("%s   •   Duration %s   •   Map: %s (seed %d)",
		prettyWinReason(stats.WinReason), clockStr, mapName, seed)
	ctx.CenteredLabel(root.CutTop(16), metaLine, 12, ctx.Style.TextMuted)

	// 2. Tabs
	if nt, ch := ctx.Segmented(root.CutTop(28), []string{"Summary & Unit Breakdown", "Timeline Graphs"}, st.tab, bannerCol); ch {
		st.tab = nt
	}

	// Carve pinned footer BEFORE body so tabs never overlap footer buttons
	footerR := root.CutBottom(38)
	bodyR := root.Remaining()

	if st.tab == 0 {
		st.drawSummaryTab(ctx, view.GameData(), stats, bodyR)
	} else {
		st.drawTimelineTab(ctx, stats, bodyR)
	}

	// 3. Footer actions (opaque strip + divider + equal-width declarative ActionRow)
	divY := footerR.Y - ctx.S(4)
	rl.DrawRectangle(int32(panel.X+1), int32(divY), int32(panel.W-2), int32(panel.Y+panel.H-divY-1), rl.NewColor(14, 18, 25, 250))
	rl.DrawLine(int32(inner.X), int32(divY), int32(inner.X+inner.W), int32(divY), ctx.Style.PanelBorder)

	action := resultsActionNone
	ctx.ActionRow(ui.R(footerR.X, footerR.Y+ctx.S(3), footerR.W, ctx.S(32)), 8,
		ui.ActionSpec{Label: "Inspect", Accent: accent, OnClick: func() { st.inspecting = true }},
		ui.ActionSpec{Label: "Restart [R]", Primary: true, Accent: accent, Hidden: !canRestart, OnClick: func() { action = resultsActionRestart }},
		ui.ActionSpec{Label: "Watch Replay", Accent: rl.NewColor(96, 226, 248, 255), Hidden: !canReplay, OnClick: func() { action = resultsActionReplay }},
		ui.ActionSpec{Label: "New Match", Accent: accent, Hidden: !canMenu, OnClick: func() { action = resultsActionNewMatch }},
		ui.ActionSpec{Label: "Main Menu", Accent: ctx.Style.Warning, Hidden: !canMenu, OnClick: func() { action = resultsActionMainMenu }},
	)

	if action == resultsActionNone && canRestart && rl.IsKeyPressed(rl.KeyR) {
		return resultsActionRestart
	}
	return action
}

func (st *resultsScreenState) drawSummaryTab(ctx *ui.Context, gd *data.GameData, stats sim.MatchStatsSnapshot, viewR ui.Rect) {
	seen := make(map[string]bool)
	for p := 0; p < 2; p++ {
		for k := range stats.Players[p].UnitsBuilt {
			seen[k] = true
		}
		for k := range stats.Players[p].UnitsLost {
			seen[k] = true
		}
	}
	var keys []string
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		ci, cj := 0.0, 0.0
		if gd != nil {
			ci = gd.Units.Units[keys[i]].Cost
			cj = gd.Units.Units[keys[j]].Cost
		}
		if ci != cj {
			return ci < cj
		}
		return keys[i] < keys[j]
	})

	accent := ctx.Style.Accent
	ctx.ScrollBox("results.summary", viewR, 6, func(col *ui.VBox) {
		// Side-by-side Blue vs Red summary stat cards
		cardCols := ctx.SplitCols(col.CutTop(ui.KeyValueCardHeight(5)), 10, 1, 1)
		for p := 0; p < 2; p++ {
			ps := stats.Players[p]
			teamLbl := "BLUE FORCES"
			if p == 1 {
				teamLbl = "RED FORCES"
			}
			eff := "—"
			if ps.ValueLost > 0 {
				eff = fmt.Sprintf("%.2fx", ps.ValueDestroyed/ps.ValueLost)
			} else if ps.ValueDestroyed > 0 {
				eff = "∞"
			}
			ctx.DrawKeyValueCard(cardCols[p], teamLbl, ui.TeamAccent(p), [][2]string{
				{"Value Built", fmt.Sprintf("%.0f", ps.ValueBuilt)},
				{"Value Destroyed", fmt.Sprintf("%.0f", ps.ValueDestroyed)},
				{"Value Lost", fmt.Sprintf("%.0f", ps.ValueLost)},
				{"Kill/Loss Efficiency", eff},
				{"Sectors Cap / Peak", ui.FormatCountPair(ps.SectorsCaptured, ps.PeakSectors)},
			})
		}

		col.Space(6)
		tr := col.CutTop(16)
		if ctx.RectVisible(tr) {
			ctx.BoldLabel(tr.X, tr.Y, "UNIT PRODUCTION & LOSSES", 12, accent)
		}

		// Table header using SplitCols
		hdrCols := ctx.SplitCols(col.CutTop(16), 8, 0.54, 0.23, 0.23)
		if ctx.RectVisible(hdrCols[0]) {
			ctx.Label(hdrCols[0].X+ctx.S(30), hdrCols[0].Y, "Unit", 11, ctx.Style.TextMuted)
			ctx.BoldLabel(hdrCols[1].X, hdrCols[1].Y, "Blue Built / Lost", 11, ui.TeamAccent(0))
			ctx.BoldLabel(hdrCols[2].X, hdrCols[2].Y, "Red Built / Lost", 11, ui.TeamAccent(1))
		}
		col.Divider()

		if len(keys) == 0 {
			nr := col.CutTop(20)
			if ctx.RectVisible(nr) {
				ctx.Label(nr.X+ctx.S(8), nr.Y, "No units produced or lost in this match.", 12, ctx.Style.TextMuted)
			}
			return
		}
		for idx, k := range keys {
			rr := col.CutTop(26)
			if !ctx.RectVisible(rr) {
				continue
			}
			if idx%2 == 1 {
				rl.DrawRectangle(int32(rr.X), int32(rr.Y), int32(rr.W), int32(rr.H), rl.NewColor(20, 28, 38, 130))
			}
			cells := ctx.SplitCols(rr, 8, 0.54, 0.23, 0.23)
			ctx.UnitIcon(ui.R(cells[0].X+ctx.S(3), cells[0].Y+ctx.S(2), ctx.S(22), ctx.S(22)), k, accent)
			name := k
			if gd != nil {
				if def, ok := gd.Units.Units[k]; ok && def.Name != "" {
					name = def.Name
				}
			}
			ctx.Label(cells[0].X+ctx.S(30), cells[0].Y+ctx.S(6), name, 12, ctx.Style.TextPrimary)
			ctx.BoldLabel(cells[1].X, cells[1].Y+ctx.S(6), ui.FormatCountPair(stats.Players[0].UnitsBuilt[k], stats.Players[0].UnitsLost[k]), 12, ctx.Style.TextPrimary)
			ctx.BoldLabel(cells[2].X, cells[2].Y+ctx.S(6), ui.FormatCountPair(stats.Players[1].UnitsBuilt[k], stats.Players[1].UnitsLost[k]), 12, ctx.Style.TextPrimary)
		}
	})
}

func (st *resultsScreenState) drawTimelineTab(ctx *ui.Context, stats sim.MatchStatsSnapshot, viewR ui.Rect) {
	n := len(stats.Samples)
	xs := make([]float64, n)
	incB, incR := make([]float64, n), make([]float64, n)
	armyB, armyR := make([]float64, n), make([]float64, n)
	secB, secR := make([]float64, n), make([]float64, n)
	for i, s := range stats.Samples {
		xs[i] = s.TimeSec
		incB[i] = s.Players[0].Income
		incR[i] = s.Players[1].Income
		armyB[i] = s.Players[0].ArmyValue
		armyR[i] = s.Players[1].ArmyValue
		secB[i] = float64(s.Players[0].SectorsOwned)
		secR[i] = float64(s.Players[1].SectorsOwned)
	}

	ctx.ScrollBox("results.timeline", viewR, 12, func(col *ui.VBox) {
		ctx.DrawLineChart(col.CutTop(146), "Income Rate (res/s)", xs, []ui.LineChartSeries{
			{Label: "Blue", Color: ui.TeamAccent(0), Values: incB},
			{Label: "Red", Color: ui.TeamAccent(1), Values: incR},
		}, "/s")

		ctx.DrawLineChart(col.CutTop(146), "Active Army Value", xs, []ui.LineChartSeries{
			{Label: "Blue", Color: ui.TeamAccent(0), Values: armyB},
			{Label: "Red", Color: ui.TeamAccent(1), Values: armyR},
		}, "")

		ctx.DrawLineChart(col.CutTop(146), "Sectors Controlled", xs, []ui.LineChartSeries{
			{Label: "Blue", Color: ui.TeamAccent(0), Values: secB},
			{Label: "Red", Color: ui.TeamAccent(1), Values: secR},
		}, "")
	})
}

func prettyWinReason(reason string) string {
	switch reason {
	case "hq_destroy":
		return "HQ Destroyed"
	case "domination":
		return "Sector Domination"
	case "sector_hold":
		return "Sector Hold Victory"
	case "eliminate_all":
		return "All Enemy Forces Eliminated"
	case "survive":
		return "Defense Survived"
	case "survive_failed":
		return "Defense Overrun"
	default:
		return "Match Concluded"
	}
}
