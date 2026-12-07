package econ

import (
	"math"

	"github.com/whisk/project-aa/data"
)

const (
	// ExposedConstructionDamageMult scales incoming damage against under-construction defences.
	ExposedConstructionDamageMult = 1.5
	// ConstructionHitStallSec pauses construction flow draw after an incomplete defence takes fire.
	ConstructionHitStallSec = 2.5
)

// RosterRules holds global and per-map roster, escalation, and unlock rules evaluated by sim/econ.
type RosterRules struct {
	DefaultOrder     []string
	AllowedUnits     []string
	DisabledUnits    []string
	EnableEscalation bool
	UnlockOverrides  map[string]float64
}

// BuildableRoster returns the ordered list of mobile producible unit keys permitted by rules.
func BuildableRoster(units data.UnitsConfig, rules RosterRules) []string {
	candidates := rules.DefaultOrder
	if len( rules.AllowedUnits ) > 0 {
		candidates = rules.AllowedUnits
	}
	disabled := make(map[string]bool, len(rules.DisabledUnits))
	for _, k := range rules.DisabledUnits {
		disabled[k] = true
	}
	seen := make(map[string]bool, len(candidates))
	out := make([]string, 0, len(candidates))
	for _, k := range candidates {
		if seen[k] || disabled[k] {
			continue
		}
		uDef, ok := units.Units[k]
		if !ok || uDef.Static || uDef.IsDefence || uDef.Cost <= 0 || uDef.BuildSec <= 0 {
			continue
		}
		seen[k] = true
		out = append(out, k)
	}
	return out
}

// CanProduceUnit checks whether player is allowed to queue or build typeKey at matchTimeSec,
// accounting for roster whitelist/blacklist, escalation unlock timers, and per-player active/queued caps.
func CanProduceUnit(
	units data.UnitsConfig,
	typeKey string,
	matchTimeSec float64,
	activeAndQueued int,
	rules RosterRules,
) (ok bool, unlockRemSec float64, reason string) {
	uDef, exists := units.Units[typeKey]
	if !exists || uDef.Static || uDef.IsDefence || uDef.Cost <= 0 || uDef.BuildSec <= 0 {
		return false, 0, "Not producible"
	}
	for _, dis := range rules.DisabledUnits {
		if dis == typeKey {
			return false, 0, "Disabled on map"
		}
	}
	if len(rules.AllowedUnits) > 0 {
		allowed := false
		for _, a := range rules.AllowedUnits {
			if a == typeKey {
				allowed = true
				break
			}
		}
		if !allowed {
			return false, 0, "Not in map roster"
		}
	}

	unlockSec := 0.0
	if rules.EnableEscalation {
		unlockSec = uDef.UnlockSec
	}
	if rules.UnlockOverrides != nil {
		if ov, has := rules.UnlockOverrides[typeKey]; has {
			unlockSec = ov
		}
	}
	if unlockSec > 0 && matchTimeSec+1e-6 < unlockSec {
		return false, unlockSec - matchTimeSec, "Locked"
	}
	if uDef.MaxPerPlayer > 0 && activeAndQueued >= uDef.MaxPerPlayer {
		return false, 0, "Max cap reached"
	}
	return true, 0, ""
}

// FactoryCandidate describes one selected friendly factory considered for multi-factory queueing.
type FactoryCandidate struct {
	ID       uint32
	QueueLen int
}

// PickLeastBusyFactory implements the multi-factory queueing rule: choose the factory with the
// shortest queue (under maxQueue), breaking ties deterministically by ascending UnitID.
func PickLeastBusyFactory(cands []FactoryCandidate, maxQueue int) (uint32, bool) {
	if maxQueue <= 0 {
		maxQueue = 5
	}
	var bestID uint32
	bestLen := maxQueue + 1
	found := false
	for _, c := range cands {
		if c.QueueLen >= maxQueue {
			continue
		}
		if !found || c.QueueLen < bestLen || (c.QueueLen == bestLen && c.ID < bestID) {
			bestID = c.ID
			bestLen = c.QueueLen
			found = true
		}
	}
	return bestID, found
}

// TurretConsumer constructs the per-tick economy Consumer for an under-construction defence,
// returning false if stalled by incoming fire or already paid in full.
func TurretConsumer(id uint32, player int, cost, spent, buildSec, stallTimer float64) (Consumer, bool) {
	if cost <= 0 || stallTimer > 0 {
		return Consumer{}, false
	}
	rem := math.Max(0, cost-spent)
	if rem <= 1e-6 {
		return Consumer{}, false
	}
	sec := math.Max(0.5, buildSec)
	return Consumer{
		ID:         uint64(id),
		Player:     player,
		DrawPerSec: cost / sec,
		MaxSpend:   rem,
	}, true
}

// FactoryConsumer constructs the per-tick economy Consumer for a factory's active head-of-queue unit.
func FactoryConsumer(id uint32, player int, itemDef data.UnitDef, spent float64) (Consumer, bool) {
	if itemDef.Cost <= 0 || itemDef.BuildSec <= 0 {
		return Consumer{}, false
	}
	rem := math.Max(0, itemDef.Cost-spent)
	if rem <= 1e-6 {
		return Consumer{}, false
	}
	return Consumer{
		ID:         uint64(id),
		Player:     player,
		DrawPerSec: itemDef.Cost / itemDef.BuildSec,
		MaxSpend:   rem,
	}, true
}

// ApplyTurretGrant invests granted flow into an under-construction defence, scaling its HP
// proportionally from startFrac*maxHP toward maxHP and reporting completion.
func ApplyTurretGrant(spent, cost, grant, hp, maxHP, startFrac float64) (newSpent, newHP float64, completed bool) {
	if cost <= 0 || grant <= 0 {
		return spent, hp, false
	}
	if startFrac <= 0 || startFrac >= 1 {
		startFrac = 0.1
	}
	newSpent = spent + grant
	newHP = hp + (grant/cost)*(1.0-startFrac)*maxHP
	if newHP > maxHP {
		newHP = maxHP
	}
	if newSpent >= cost-1e-6 {
		newSpent = cost
		completed = true
	}
	return newSpent, newHP, completed
}

// ApplyFactoryGrant invests granted flow into a factory's active queue head, popping (and
// optionally re-appending when repeat is enabled) once itemCost is reached.
func ApplyFactoryGrant(
	spent, itemCost, grant float64,
	queue []string,
	repeat bool,
	maxQueue int,
) (newSpent float64, newQueue []string, completedKey string) {
	if len(queue) == 0 || itemCost <= 0 || grant <= 0 {
		return spent, queue, ""
	}
	if maxQueue <= 0 {
		maxQueue = 5
	}
	newSpent = spent + grant
	if newSpent < itemCost-1e-6 {
		return newSpent, queue, ""
	}
	completedKey = queue[0]
	newQueue = queue[1:]
	if repeat && len(newQueue) < maxQueue {
		newQueue = append(newQueue, completedKey)
	}
	return 0, newQueue, completedKey
}

// ConstructionDamage returns adjusted incoming damage and updated build-stall timer for structures.
func ConstructionDamage(rawDmg, currentStall float64, underConstruction bool) (effectiveDmg, newStall float64) {
	if rawDmg <= 0 {
		return 0, currentStall
	}
	if !underConstruction {
		return rawDmg, currentStall
	}
	newStall = currentStall
	if newStall < ConstructionHitStallSec {
		newStall = ConstructionHitStallSec
	}
	return rawDmg * ExposedConstructionDamageMult, newStall
}
