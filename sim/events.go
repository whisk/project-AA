package sim

import (
	"fmt"
	"math"

	"github.com/whisk/project-aa/vec"
)

// EventSeverity categorizes simulation events and runtime anomaly alerts.
type EventSeverity string

const (
	SeverityInfo  EventSeverity = "info"
	SeverityWarn  EventSeverity = "warn"
	SeverityError EventSeverity = "error"
)

// SimEvent is a sparse structured simulation event or anomaly alert emitted for telemetry/logging.
// Strictly observational: never affects simulation logic or StateHash.
type SimEvent struct {
	Tick     int64         `json:"tick"`
	Severity EventSeverity `json:"severity"`
	Kind     string        `json:"kind"`
	Team     int           `json:"team"`
	UnitID   uint32        `json:"unitId,omitempty"`
	Pos      vec.Vec2      `json:"pos,omitempty"`
	Detail   string        `json:"detail"`
}

// TickProfile holds purely observational per-subsystem timing and workload counters for one Step().
// Never influences sim logic or StateHash.
type TickProfile struct {
	Tick         int64 `json:"tick"`
	TotalUS      int64 `json:"totalUs"`
	PathUS       int64 `json:"pathUs"`
	PhysUS       int64 `json:"physUs"`
	CombatUS     int64 `json:"combatUs"`
	EconUS       int64 `json:"econUs"`
	NavUpdates   int   `json:"navUpdates"`
	Repaths      int   `json:"repaths"`
	HPAFallbacks int   `json:"hpaFallbacks"`
	LivingUnits  int   `json:"livingUnits"`
	Wrecks       int   `json:"wrecks"`
	Projectiles  int   `json:"projectiles"`
}

// LastTickProfile returns the observational timing/counter breakdown of the most recent Step().
func (w *World) LastTickProfile() TickProfile {
	return w.lastProfile
}

// DrainEvents returns and clears all simulation events and anomaly alerts accumulated since the last drain.
func (w *World) DrainEvents() []SimEvent {
	if len(w.events) == 0 {
		return nil
	}
	out := make([]SimEvent, len(w.events))
	copy(out, w.events)
	w.events = w.events[:0]
	return out
}

// DrainAppliedCommands returns and clears commands applied during recent Step() ticks (each stamped
// with its exact deterministic Tick) for command-stream recording and lossless bug reproduction.
func (w *World) DrainAppliedCommands() []Command {
	if len(w.appliedCmds) == 0 {
		return nil
	}
	out := make([]Command, len(w.appliedCmds))
	copy(out, w.appliedCmds)
	w.appliedCmds = w.appliedCmds[:0]
	return out
}

// DrainAlerts returns and clears gameplay alert events (under_attack, sector_captured,
// sector_lost, defence_destroyed, bridge_destroyed, domination_started, unit_ready) for the
// client alert feed & minimap pings without interfering with telemetry's DrainEvents().
func (w *World) DrainAlerts() []SimEvent {
	if len(w.alertEvents) == 0 {
		return nil
	}
	out := make([]SimEvent, len(w.alertEvents))
	copy(out, w.alertEvents)
	w.alertEvents = w.alertEvents[:0]
	return out
}

func (w *World) emitAlert(sev EventSeverity, kind string, team int, unitID uint32, pos vec.Vec2, detail string) {
	w.emitEvent(sev, kind, team, unitID, pos, detail)
	const maxBufferedAlerts = 128
	if len(w.alertEvents) >= maxBufferedAlerts {
		copy(w.alertEvents, w.alertEvents[1:])
		w.alertEvents = w.alertEvents[:len(w.alertEvents)-1]
	}
	w.alertEvents = append(w.alertEvents, SimEvent{
		Tick:     w.tick,
		Severity: sev,
		Kind:     kind,
		Team:     team,
		UnitID:   unitID,
		Pos:      pos,
		Detail:   detail,
	})
}

func (w *World) emitEvent(sev EventSeverity, kind string, team int, unitID uint32, pos vec.Vec2, detail string) {
	const maxBufferedEvents = 512
	if len(w.events) >= maxBufferedEvents {
		// Drop oldest info event first so anomalies (warn/error) are preserved
		dropIdx := 0
		for i := range w.events {
			if w.events[i].Severity == SeverityInfo {
				dropIdx = i
				break
			}
		}
		copy(w.events[dropIdx:], w.events[dropIdx+1:])
		w.events = w.events[:len(w.events)-1]
	}
	w.events = append(w.events, SimEvent{
		Tick:     w.tick,
		Severity: sev,
		Kind:     kind,
		Team:     team,
		UnitID:   unitID,
		Pos:      pos,
		Detail:   detail,
	})
}

// checkStepAnomalies scans live entities, projectiles, and economy state for conditions that
// should never occur under normal operation (NaN/Inf, out-of-bounds, speed blowups, economy bounds).
func (w *World) checkStepAnomalies() {
	maxW := float64(w.ter.Width)
	maxH := float64(w.ter.Height)

	for _, id := range w.order {
		u := w.units[id]
		if !u.Kind.IsAlive() {
			continue
		}
		if w.tick-u.lastAnomalyTick < 150 && u.lastAnomalyTick > 0 {
			continue
		}
		if math.IsNaN(u.Pos.X) || math.IsNaN(u.Pos.Y) || math.IsInf(u.Pos.X, 0) || math.IsInf(u.Pos.Y, 0) ||
			math.IsNaN(u.Z) || math.IsNaN(u.Vel.X) || math.IsNaN(u.Vel.Y) || math.IsNaN(u.HP) {
			u.lastAnomalyTick = w.tick
			w.emitEvent(SeverityError, "entity_nan", u.Team, u.ID, u.Pos,
				fmt.Sprintf("%s has NaN/Inf state pos=(%.2f,%.2f) z=%.2f vel=(%.2f,%.2f) hp=%.2f",
					u.TypeKey, u.Pos.X, u.Pos.Y, u.Z, u.Vel.X, u.Vel.Y, u.HP))
			continue
		}
		if u.Pos.X < -2 || u.Pos.X > maxW+2 || u.Pos.Y < -2 || u.Pos.Y > maxH+2 {
			u.lastAnomalyTick = w.tick
			w.emitEvent(SeverityError, "entity_oob", u.Team, u.ID, u.Pos,
				fmt.Sprintf("%s escaped map bounds (%.1f,%.1f) map=%dx%d", u.TypeKey, u.Pos.X, u.Pos.Y, w.ter.Width, w.ter.Height))
			continue
		}
		groundZ := w.ter.HeightAt(u.Pos.X, u.Pos.Y)
		if u.Z < groundZ-8.0 || u.Z > 220.0 {
			u.lastAnomalyTick = w.tick
			w.emitEvent(SeverityError, "entity_z_anomaly", u.Team, u.ID, u.Pos,
				fmt.Sprintf("%s abnormal Z=%.2f (ground=%.2f airborne=%v)", u.TypeKey, u.Z, groundZ, u.Airborne))
			continue
		}
		if u.Kind.IsVehicle() && !u.Airborne {
			if spd := u.Vel.Len(); spd > 95.0 {
				u.lastAnomalyTick = w.tick
				w.emitEvent(SeverityError, "speed_blowup", u.Team, u.ID, u.Pos,
					fmt.Sprintf("%s grounded speed %.1f u/s exceeds safe limit", u.TypeKey, spd))
			}
		}
	}

	for _, p := range w.projectiles {
		if math.IsNaN(p.Pos.X) || math.IsNaN(p.Pos.Y) || math.IsNaN(p.Z) || math.IsNaN(p.Vel.X) {
			w.emitEvent(SeverityError, "projectile_nan", p.Team, p.ShooterID, p.Pos,
				fmt.Sprintf("projectile %d (%s) has NaN state", p.ID, p.WeaponKey))
			break
		}
	}

	if w.econ != nil {
		for p := 0; p < 2; p++ {
			ec := w.PlayerEconomy(p)
			if math.IsNaN(ec.Stored) || ec.Stored < -0.05 || ec.Stored > ec.Cap+0.05 {
				w.emitEvent(SeverityError, "econ_invariant", p, 0, vec.Vec2{},
					fmt.Sprintf("player %d stored=%.2f out of [0, %.2f]", p, ec.Stored, ec.Cap))
			}
		}
	}
}
