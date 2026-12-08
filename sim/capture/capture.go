package capture

import (
	"math"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// Config holds data-driven capture parameters from economy.json.
type Config struct {
	CaptureRadius  float64 // units from flag center (default 4.0)
	CaptureSeconds float64 // seconds to capture uncontested (default 3.0)
}

// Actor is a minimal read-only projection of a living mobile vehicle participating in flag capture.
type Actor struct {
	Team   int
	Pos    vec.Vec2
	Radius float64 // hull collision radius; any hull overlap with CaptureRadius counts as inside
}

// SectorState holds authoritative ownership and capture progress for one map sector.
type SectorState struct {
	ID            int
	Name          string
	Owner         int     // -1 neutral, 0 player 0, 1 player 1
	HomePlayer    int     // -1 capturable, 0/1 permanent home sector
	HasFlag       bool
	FlagPos       vec.Vec2
	Income        float64
	CapturingTeam int     // -1 if nobody is actively capturing
	Progress      float64 // 0..1 capture progress toward CapturingTeam
	Contested     bool    // true while both teams have living vehicles inside CaptureRadius
}

// FlipEvent reports a sector ownership change produced during a tick.
type FlipEvent struct {
	SectorID int
	OldOwner int
	NewOwner int
}

// Manager deterministically tracks all map sectors and flag capture progress.
type Manager struct {
	cfg     Config
	sectors []SectorState
}

// NewManager initializes capture state from map sector specs and economy config.
func NewManager(specs []mapfmt.SectorSpec, cfg Config) *Manager {
	if cfg.CaptureRadius <= 0 {
		cfg.CaptureRadius = 4.0
	}
	if cfg.CaptureSeconds <= 0 {
		cfg.CaptureSeconds = 3.0
	}
	sectors := make([]SectorState, len(specs))
	for i, s := range specs {
		owner := s.HomePlayer
		sectors[i] = SectorState{
			ID:            s.ID,
			Name:          s.Name,
			Owner:         owner,
			HomePlayer:    s.HomePlayer,
			HasFlag:       s.HasFlag && s.HomePlayer < 0,
			FlagPos:       s.FlagPos,
			Income:        s.Income,
			CapturingTeam: -1,
		}
	}
	return &Manager{cfg: cfg, sectors: sectors}
}

// Owner returns the current owner (-1 neutral, 0 blue, 1 red) of sectorID.
func (m *Manager) Owner(sectorID int) int {
	if m == nil || sectorID < 0 || sectorID >= len(m.sectors) {
		return -1
	}
	return m.sectors[sectorID].Owner
}

// SetOwner sets the authoritative owner (-1 neutral, 0 blue, 1 red) of sectorID (for scenario/sandbox setup).
func (m *Manager) SetOwner(sectorID, owner int) {
	if m == nil || sectorID < 0 || sectorID >= len(m.sectors) {
		return
	}
	m.sectors[sectorID].Owner = owner
	m.sectors[sectorID].CapturingTeam = -1
	m.sectors[sectorID].Progress = 0
}

// Sectors returns a copy of all sector states in deterministic ID order.
func (m *Manager) Sectors() []SectorState {
	if m == nil || len(m.sectors) == 0 {
		return nil
	}
	out := make([]SectorState, len(m.sectors))
	copy(out, m.sectors)
	return out
}

// SectorIncome returns the total per-second resource income for player across all owned sectors,
// along with (ownedCount, capturableOwnedCount, totalSectors, totalCapturable).
func (m *Manager) SectorIncome(player int, homeRate, sectorRate float64) (income float64, owned, total int) {
	if m == nil {
		return 0, 0, 0
	}
	total = len(m.sectors)
	for i := range m.sectors {
		s := &m.sectors[i]
		if s.Owner != player {
			continue
		}
		owned++
		if s.Income > 0 {
			income += s.Income
		} else if s.HomePlayer == player {
			income += homeRate
		} else {
			income += sectorRate
		}
	}
	return income, owned, total
}

// Step advances flag capture timers by dt seconds using living mobile actors.
// Rules (PLAN.md):
//   - Home sectors have no flag and cannot be captured.
//   - Any vehicle within CaptureRadius captures in CaptureSeconds while uncontested.
//   - Contested (both teams inside radius) pauses progress.
//   - Leaving the radius resets progress to 0.
//   - Enemy flags flip straight to the capturing side.
func (m *Manager) Step(dt float64, actors []Actor) []FlipEvent {
	if m == nil || dt <= 0 || len(m.sectors) == 0 {
		return nil
	}
	baseR := m.cfg.CaptureRadius
	rate := dt / math.Max(0.05, m.cfg.CaptureSeconds)
	var flips []FlipEvent

	for i := range m.sectors {
		s := &m.sectors[i]
		if !s.HasFlag || s.HomePlayer >= 0 {
			continue
		}
		var hasBlue, hasRed bool
		for _, a := range actors {
			if a.Team != 0 && a.Team != 1 {
				continue
			}
			effR := baseR
			if a.Radius > 0 {
				effR += a.Radius
			}
			if a.Pos.DistSq(s.FlagPos) <= effR*effR {
				if a.Team == 0 {
					hasBlue = true
				} else {
					hasRed = true
				}
			}
		}

		// Contested: both sides present -> pause progress
		if hasBlue && hasRed {
			s.Contested = true
			continue
		}
		s.Contested = false

		presentTeam := -1
		if hasBlue {
			presentTeam = 0
		} else if hasRed {
			presentTeam = 1
		}

		// Nobody present, or only the current owner is present -> reset capture progress
		if presentTeam < 0 || presentTeam == s.Owner {
			s.CapturingTeam = -1
			s.Progress = 0
			continue
		}

		// Different team started capturing -> reset progress to start fresh for this team
		if s.CapturingTeam != presentTeam {
			s.CapturingTeam = presentTeam
			s.Progress = 0
		}

		s.Progress += rate
		if s.Progress >= 1.0 {
			oldOwner := s.Owner
			s.Owner = presentTeam
			s.CapturingTeam = -1
			s.Progress = 0
			flips = append(flips, FlipEvent{
				SectorID: s.ID,
				OldOwner: oldOwner,
				NewOwner: presentTeam,
			})
		}
	}
	return flips
}
