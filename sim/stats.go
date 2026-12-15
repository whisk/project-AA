package sim

import (
	"fmt"
	"math"

	"github.com/whisk/project-aa/vec"
)

// PlayerMatchStats holds deterministic end-of-match and live summary statistics for one player.
type PlayerMatchStats struct {
	UnitsBuilt      map[string]int
	UnitsLost       map[string]int
	ValueBuilt      float64
	ValueLost       float64
	ValueDestroyed  float64
	SectorsCaptured int
	SectorsLost     int
	PeakSectors     int
}

// PlayerSample records one player's economy and army snapshot at a single timeline sample point.
type PlayerSample struct {
	Income       float64
	ArmyValue    float64
	SectorsOwned int
}

// MatchStatsSample is one 5-second timeline sample for post-match graphs.
type MatchStatsSample struct {
	TimeSec float64
	Players [2]PlayerSample
}

// MatchStatsSnapshot is a deep-copied read-only snapshot of match statistics and timeline samples.
type MatchStatsSnapshot struct {
	Players   [2]PlayerMatchStats
	Samples   []MatchStatsSample
	WinReason string
}

type matchStatsTracker struct {
	players            [2]PlayerMatchStats
	samples            []MatchStatsSample
	lastSampleTick     int64
	finalSampled       bool
	winReason          string
	underAttackCellCD  [2]map[uint64]int64 // observational throttle: (cellX<<32 | cellY) -> last alert tick
}

func newMatchStatsTracker() matchStatsTracker {
	return matchStatsTracker{
		players: [2]PlayerMatchStats{
			{UnitsBuilt: make(map[string]int), UnitsLost: make(map[string]int)},
			{UnitsBuilt: make(map[string]int), UnitsLost: make(map[string]int)},
		},
		lastSampleTick: -1,
		underAttackCellCD: [2]map[uint64]int64{
			make(map[uint64]int64),
			make(map[uint64]int64),
		},
	}
}

// MatchStats returns a deep-copied read-only snapshot of accumulated match stats and timeline history.
func (w *World) MatchStats() MatchStatsSnapshot {
	var out MatchStatsSnapshot
	out.WinReason = w.stats.winReason
	for p := 0; p < 2; p++ {
		src := &w.stats.players[p]
		dst := &out.Players[p]
		dst.ValueBuilt = src.ValueBuilt
		dst.ValueLost = src.ValueLost
		dst.ValueDestroyed = src.ValueDestroyed
		dst.SectorsCaptured = src.SectorsCaptured
		dst.SectorsLost = src.SectorsLost
		dst.PeakSectors = src.PeakSectors
		dst.UnitsBuilt = make(map[string]int, len(src.UnitsBuilt))
		for k, v := range src.UnitsBuilt {
			dst.UnitsBuilt[k] = v
		}
		dst.UnitsLost = make(map[string]int, len(src.UnitsLost))
		for k, v := range src.UnitsLost {
			dst.UnitsLost[k] = v
		}
	}
	if len(w.stats.samples) > 0 {
		out.Samples = make([]MatchStatsSample, len(w.stats.samples))
		copy(out.Samples, w.stats.samples)
	}
	return out
}

func (w *World) unitCost(typeKey string) float64 {
	if w.gd == nil {
		return 0
	}
	if def, ok := w.gd.Units.Units[typeKey]; ok && def.Cost > 0 {
		return def.Cost
	}
	return 0
}

func (w *World) unitDisplayName(typeKey string) string {
	if w.gd != nil {
		if def, ok := w.gd.Units.Units[typeKey]; ok && def.Name != "" {
			return def.Name
		}
	}
	return typeKey
}

func (w *World) recordUnitBuilt(team int, typeKey string) {
	if team < 0 || team > 1 {
		return
	}
	if w.stats.players[team].UnitsBuilt == nil {
		w.stats.players[team].UnitsBuilt = make(map[string]int)
	}
	w.stats.players[team].UnitsBuilt[typeKey]++
	w.stats.players[team].ValueBuilt += w.unitCost(typeKey)
}

func (w *World) recordUnitLost(u *Unit) {
	if u == nil || !u.Kind.IsAlive() || u.Team < 0 || u.Team > 1 {
		return
	}
	if w.stats.players[u.Team].UnitsLost == nil {
		w.stats.players[u.Team].UnitsLost = make(map[string]int)
	}
	cost := w.unitCost(u.TypeKey)
	w.stats.players[u.Team].UnitsLost[u.TypeKey]++
	w.stats.players[u.Team].ValueLost += cost
	enemy := 1 - u.Team
	if u.lastAttackerTeam == enemy && u.lastAttackedTick > 0 && w.tick-u.lastAttackedTick <= 360 {
		w.stats.players[enemy].ValueDestroyed += cost
	}
}

func (w *World) maybeEmitUnderAttackAlert(victim *Unit) {
	if victim == nil || !victim.Kind.IsAlive() || victim.Team < 0 || victim.Team > 1 {
		return
	}
	const cellSize = 48.0
	cx := uint64(math.Max(0, math.Floor(victim.Pos.X/cellSize)))
	cy := uint64(math.Max(0, math.Floor(victim.Pos.Y/cellSize)))
	key := (cx << 32) | cy

	tickRate := int64(30)
	if w.gd != nil && w.gd.Physics.TickRate > 0 {
		tickRate = int64(w.gd.Physics.TickRate)
	}
	cdTicks := 8 * tickRate

	m := w.stats.underAttackCellCD[victim.Team]
	if m == nil {
		m = make(map[uint64]int64)
		w.stats.underAttackCellCD[victim.Team] = m
	}
	if last, ok := m[key]; ok && w.tick-last < cdTicks {
		return
	}
	m[key] = w.tick

	detail := "Units under attack"
	sev := SeverityInfo
	if w.gd != nil {
		if def, ok := w.gd.Units.Units[victim.TypeKey]; ok {
			switch {
			case def.IsHQ:
				detail = "HQ under attack!"
				sev = SeverityWarn
			case def.IsFactory:
				detail = "Factory under attack!"
				sev = SeverityWarn
			case def.IsDefence:
				detail = fmt.Sprintf("%s under attack", w.unitDisplayName(victim.TypeKey))
				sev = SeverityWarn
			}
		}
	}
	w.emitAlert(sev, "under_attack", victim.Team, victim.ID, victim.Pos, detail)
}

func (w *World) sampleMatchStatsIfDue() {
	tickRate := 30
	if w.gd != nil && w.gd.Physics.TickRate > 0 {
		tickRate = w.gd.Physics.TickRate
	}
	interval := int64(tickRate * 5) // every 5 seconds
	if interval < 1 {
		interval = 150
	}
	isEnd := w.winner >= 0 && !w.stats.finalSampled
	isPeriodic := w.stats.lastSampleTick < 0 || w.tick-w.stats.lastSampleTick >= interval
	if !isPeriodic && !isEnd {
		return
	}
	w.stats.lastSampleTick = w.tick
	if isEnd {
		w.stats.finalSampled = true
	}

	var armyVal [2]float64
	for _, id := range w.order {
		u := w.units[id]
		if !u.Kind.IsAlive() || u.Team < 0 || u.Team > 1 {
			continue
		}
		if u.Kind == EntityVehicle {
			armyVal[u.Team] += w.unitCost(u.TypeKey)
		} else if u.Kind == EntityStructure && !u.UnderConstruction {
			if def, ok := w.gd.Units.Units[u.TypeKey]; ok && def.IsDefence {
				armyVal[u.Team] += w.unitCost(u.TypeKey)
			}
		}
	}

	sample := MatchStatsSample{
		TimeSec: float64(w.tick) / float64(tickRate),
	}
	for p := 0; p < 2; p++ {
		ec := w.PlayerEconomy(p)
		sample.Players[p] = PlayerSample{
			Income:       ec.IncomeRate,
			ArmyValue:    armyVal[p],
			SectorsOwned: ec.SectorsOwned,
		}
		if ec.SectorsOwned > w.stats.players[p].PeakSectors {
			w.stats.players[p].PeakSectors = ec.SectorsOwned
		}
	}
	w.stats.samples = append(w.stats.samples, sample)
}

func teamDisplayName(team int) string {
	switch team {
	case 0:
		return "Blue"
	case 1:
		return "Red"
	default:
		return "Neutral"
	}
}

func (w *World) teamHQOrCenterPos(team int) vec.Vec2 {
	for _, id := range w.order {
		u := w.units[id]
		if u.Kind == EntityStructure && u.Team == team {
			if def, ok := w.gd.Units.Units[u.TypeKey]; ok && def.IsHQ {
				return u.Pos
			}
		}
	}
	if w.ter != nil {
		return vec.V2(float64(w.ter.Width)*0.5, float64(w.ter.Height)*0.5)
	}
	return vec.Vec2{}
}
