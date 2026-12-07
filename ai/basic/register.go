package basic

import (
	"fmt"

	"github.com/whisk/project-aa/ai"
	"github.com/whisk/project-aa/sim"
)

func init() {
	ai.Register("basic", func(opts ai.BuildOptions) (ai.Player, error) {
		prof := DefaultMatchProfile
		if opts.AIvsAI {
			prof = DefaultAIvsAIProfile
		}
		if opts.Mastery != "" {
			m, err := ParseMastery(opts.Mastery)
			if err != nil {
				return nil, err
			}
			prof.Mastery = m
		}
		if opts.Aggression != "" {
			ag, err := ParseAggression(opts.Aggression)
			if err != nil {
				return nil, err
			}
			prof.Aggression = ag
		}
		return NewWithProfile(opts.Team, opts.Seed, prof), nil
	})
}

// BuildDebugOverlay implements ai.DebugProvider for F2 (tasks/wave target) and F3 (posture/production HUD).
func (b *AI) BuildDebugOverlay(view sim.View, layers ai.DebugLayer) ai.DebugOverlay {
	var out ai.DebugOverlay
	if view == nil {
		return out
	}
	col := ai.DebugRGBA{252, 106, 96, 225}
	if b.team == 0 {
		col = ai.DebugRGBA{92, 184, 255, 225}
	}

	if layers&ai.LayerPosture != 0 {
		ec := view.PlayerEconomy(b.team)
		waveState := "massing"
		if b.attackWaveActive {
			waveState = fmt.Sprintf("ATTACKING (flank=%d sec=%d)", b.waveFlank, b.waveTargetSector)
		}
		out.HUDLines = append(out.HUDLines,
			fmt.Sprintf("P%d %s | stored=%.0f eff=%.0f%% secs=%d/%d | %s",
				b.team, b.Name(), ec.Stored, ec.Efficiency*100, ec.SectorsOwned, ec.TotalSectors, waveState),
		)
	}

	if layers&ai.LayerTasks != 0 {
		for _, u := range view.Units() {
			if u.Team != b.team || u.Kind != sim.EntityVehicle || u.Order.Kind == sim.OrderNone {
				continue
			}
			out.Lines = append(out.Lines, ai.DebugLine{
				From:   u.Pos,
				To:     u.Order.Target,
				Color:  col,
				Dashed: true,
			})
		}
		if b.attackWaveActive && b.waveTargetSector >= 0 {
			for _, sec := range view.SectorStates() {
				if sec.ID == b.waveTargetSector && sec.HasFlag {
					out.Circles = append(out.Circles, ai.DebugCircle{
						Center: sec.FlagPos,
						Radius: 12.0,
						Color:  col,
					})
					out.Labels = append(out.Labels, ai.DebugLabel{
						Pos:   sec.FlagPos,
						Text:  fmt.Sprintf("P%d WAVE TARGET", b.team),
						Color: col,
					})
				}
			}
		}
	}
	return out
}
