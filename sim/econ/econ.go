package econ

import (
	"math"
	"sort"
)

// Config holds data-driven flow economy settings from economy.json.
type Config struct {
	NumPlayers  int
	StartStored float64
	StorageCap  float64
}

// Consumer represents one active per-tick resource drain (a factory building a unit, a turret
// under construction, or later an engineer repairing/rebuilding).
type Consumer struct {
	ID         uint64  // stable deterministic consumer ID; grants are applied in ascending ID order
	Player     int     // 0 or 1
	DrawPerSec float64 // requested flow rate (cost / build_time)
	MaxSpend   float64 // remaining cost needed to complete this item
}

// PlayerState holds one player's authoritative flow ledger and HUD telemetry.
type PlayerState struct {
	Stored     float64
	Cap        float64
	IncomeRate float64 // per-second income this tick
	DemandRate float64 // per-second total requested draw this tick
	SpentRate  float64 // per-second actual granted draw this tick
	Efficiency float64 // 0..1 (1.0 when demand <= available or demand == 0)
}

// Manager implements the deterministic Z-style flow economy with proportional slowdown.
type Manager struct {
	players []PlayerState
}

// NewManager creates an economy manager initialized to cfg.StartStored / cfg.StorageCap.
func NewManager(cfg Config) *Manager {
	n := cfg.NumPlayers
	if n <= 0 {
		n = 2
	}
	capVal := cfg.StorageCap
	if capVal <= 0 {
		capVal = 1000
	}
	start := cfg.StartStored
	if start < 0 {
		start = 0
	}
	if start > capVal {
		start = capVal
	}
	players := make([]PlayerState, n)
	for i := range players {
		players[i] = PlayerState{
			Stored:     start,
			Cap:        capVal,
			Efficiency: 1.0,
		}
	}
	return &Manager{players: players}
}

// Player returns a read-only copy of player's current economy state.
func (m *Manager) Player(player int) PlayerState {
	if m == nil || player < 0 || player >= len(m.players) {
		return PlayerState{Efficiency: 1.0}
	}
	return m.players[player]
}

// Step executes one fixed economy tick of duration dt seconds.
// incomePerSec is indexed by player ID. Consumers are sorted in strictly ascending ID order;
// returns a map from Consumer.ID -> actual resources granted during this tick.
//
// Exact rule (PLAN.md):
//
//	available = stored + income
//	demand = sum of draws
//	ratio = min(1, available / demand)
//	Each consumer progresses by draw * ratio, granted in ascending ID order with clamping so
//	total spent never exceeds available, then stored = min(cap, available - spent).
func (m *Manager) Step(dt float64, incomePerSec []float64, consumers []Consumer) map[uint64]float64 {
	if m == nil || dt <= 0 {
		return nil
	}
	grants := make(map[uint64]float64, len(consumers))

	// Group valid consumers per player and sort each player's consumers in ascending ID order.
	perPlayer := make([][]Consumer, len(m.players))
	for _, c := range consumers {
		if c.Player < 0 || c.Player >= len(m.players) || c.DrawPerSec <= 0 || c.MaxSpend <= 0 {
			continue
		}
		perPlayer[c.Player] = append(perPlayer[c.Player], c)
	}

	for p := range m.players {
		st := &m.players[p]
		incRate := 0.0
		if p < len(incomePerSec) && incomePerSec[p] > 0 {
			incRate = incomePerSec[p]
		}
		st.IncomeRate = incRate

		list := perPlayer[p]
		if len(list) > 1 {
			sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
		}

		available := st.Stored + incRate*dt
		demand := 0.0
		demandRate := 0.0
		reqs := make([]float64, len(list))
		for i, c := range list {
			req := math.Min(c.DrawPerSec*dt, c.MaxSpend)
			reqs[i] = req
			demand += req
			demandRate += c.DrawPerSec
		}

		ratio := 1.0
		if demand > 1e-12 && demand > available {
			ratio = available / demand
			if ratio < 0 {
				ratio = 0
			}
		}

		remaining := available
		totalSpent := 0.0
		for i, c := range list {
			grant := reqs[i] * ratio
			if grant > remaining {
				grant = remaining
			}
			if grant > c.MaxSpend {
				grant = c.MaxSpend
			}
			if grant < 0 {
				grant = 0
			}
			grants[c.ID] = grant
			remaining -= grant
			totalSpent += grant
		}

		if remaining < 0 {
			remaining = 0
		}
		if remaining > st.Cap {
			remaining = st.Cap
		}
		st.Stored = remaining
		st.DemandRate = demandRate
		st.SpentRate = totalSpent / dt
		if demand <= 1e-12 {
			st.Efficiency = 1.0
		} else {
			st.Efficiency = ratio
		}
	}
	return grants
}
