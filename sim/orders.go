package sim

import (
	"math"
	"sort"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/sim/nav"
	"github.com/whisk/project-aa/sim/path"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

const (
	// pathNodesPerTick caps total A*/HPA* node expansions per sim tick so burst repathing on
	// 1024x1024..2048x2048 maps stays comfortably inside the 5 ms tick budget.
	pathNodesPerTick = 2800

	// groupPathBaseID namespaces shared group path requests above normal unit IDs.
	groupPathBaseID uint32 = 1 << 30
)

type pendingGroupPath struct {
	navClass  int
	class     data.SizeClass
	wheeled   bool
	unitIDs   []uint32
	offsets   []vec.Vec2
	goal      vec.Vec2
	orderKind OrderKind
}

func (w *World) initNavigation() {
	activeStatic := w.collectStaticObstacleFootprints()
	w.nav = terrain.NewNavGrid(w.ter, activeStatic)
	hp := path.NewHPAStar(w.nav)
	hp.Prebuild()
	w.pathfinder = hp
	w.pendingGroups = make(map[uint32]*pendingGroupPath, 16)
	w.nextGroupReqID = groupPathBaseID + 1
	w.refreshDynamicNavCosts()
}

// NavGrid returns the live 2-unit navigation clearance grid (read-only for inspection/tests).
func (w *World) NavGrid() *terrain.NavGrid {
	return w.nav
}

func (w *World) collectStaticObstacleFootprints() []terrain.ObstacleFootprint {
	var out []terrain.ObstacleFootprint
	for _, id := range w.order {
		u := w.units[id]
		if !u.Static || (!u.Kind.IsObstacle() && u.Kind != EntityStructure) || u.PartKind == PartBush || u.PartKind == PartReeds {
			continue
		}
		mask := terrain.AllClassMask
		if u.Kind.IsObstacle() {
			if oDef, ok := w.gd.Obstacles.Obstacles[u.TypeKey]; ok {
				mask = terrain.ClassMaskForObstacle(oDef.CrushClasses, oDef.PassClasses)
			}
		}
		out = append(out, terrain.ObstacleFootprint{
			Pos:            u.Pos,
			Radius:         u.Radius,
			Polygon:        u.Polygon,
			BlockClassMask: mask,
		})
	}
	return out
}

func (w *World) collectLiveOccluders() ([]terrain.SolidOccluderSpec, []terrain.CanopyOccluderSpec) {
	var solids []terrain.SolidOccluderSpec
	var canopies []terrain.CanopyOccluderSpec
	for _, id := range w.order {
		u := w.units[id]
		if !u.Static || !u.Kind.IsObstacle() {
			continue
		}
		if u.PartKind == PartTree {
			if u.ShapeVariant != 5 { // Dead snag has no leafy canopy stealth
				canopies = append(canopies, terrain.CanopyOccluderSpec{
					Pos:          u.Pos,
					CanopyRadius: math.Max(2.2, u.Radius*3.2),
					CanopyHeight: math.Max(6.0, u.Height),
				})
			}
		} else if u.PartKind == PartBush || u.PartKind == PartReeds {
			canopies = append(canopies, terrain.CanopyOccluderSpec{
				Pos:          u.Pos,
				CanopyRadius: math.Max(1.9, u.Radius*1.35),
				CanopyHeight: math.Max(2.0, u.Height),
			})
		} else if u.PartKind.BlocksSolidVision() {
			solids = append(solids, terrain.SolidOccluderSpec{
				Pos:     u.Pos,
				Radius:  u.Radius,
				Height:  math.Max(2.0, u.Height),
				Polygon: u.Polygon,
			})
		}
	}
	return solids, canopies
}

// onStaticObstacleChanged updates the clearance map, occluder rasters, and HPA* clusters locally
// whenever a static rock outcrop, tree, ruin, wall, fence, tank trap, or structure is destroyed or placed.
func (w *World) onStaticObstacleChanged(pos vec.Vec2, radius float64) {
	w.tickNavUpdates++
	pad := radius + 4.0
	if w.ter != nil {
		solids, canopies := w.collectLiveOccluders()
		w.ter.UpdateOccludersRect(pos.X-pad, pos.Y-pad, pos.X+pad, pos.Y+pad, solids, canopies)
	}
	if w.nav == nil {
		return
	}
	activeStatic := w.collectStaticObstacleFootprints()
	w.nav.UpdateStaticObstacles(pos.X-pad, pos.Y-pad, pos.X+pad, pos.Y+pad, activeStatic)
	if w.pathfinder != nil {
		w.pathfinder.InvalidateRect(pos.X-pad, pos.Y-pad, pos.X+pad, pos.Y+pad)
	}
}

func (w *World) refreshDynamicNavCosts() {
	if w.nav == nil {
		return
	}
	var wrecks []terrain.WreckFootprint
	var idleUnits []terrain.WreckFootprint
	for _, id := range w.order {
		u := w.units[id]
		if u.Static || u.Kind.IsScrap() || u.Radius < 0.9 {
			continue
		}
		if u.Kind.IsAlive() {
			if u.Kind.IsVehicle() && u.order.Kind == OrderNone && !u.hasTacticalGoal {
				idleUnits = append(idleUnits, terrain.WreckFootprint{
					Pos:    u.Pos,
					Radius: u.Radius,
					Mass:   u.Mass,
				})
			}
			continue
		}
		wrecks = append(wrecks, terrain.WreckFootprint{
			Pos:    u.Pos,
			Radius: u.Radius,
			Mass:   u.Mass,
		})
	}
	w.nav.SetWreckFootprints(wrecks)
	w.nav.SetIdleUnitFootprints(idleUnits)
}

// issueOrderCommand handles strategic unit orders and stance updates:
// CmdMove, CmdAttackMove, CmdPatrol, CmdAttack, CmdAttackGround, CmdStop, CmdHoldPosition,
// CmdSetFireStance, and CmdSetMoveStance.
func (w *World) issueOrderCommand(cmd Command) {
	targets := w.resolveCommandVehicles(cmd)
	if len(targets) == 0 {
		return
	}

	switch cmd.Kind {
	case CmdStop:
		for _, u := range targets {
			w.clearUnitOrder(u)
			u.guardPos = u.Pos
			u.hasGuardPos = true
			u.behavior = BehaviorIdle
		}
		return

	case CmdHoldPosition:
		// Unified Hold: stops active orders, pins guardPos here, and switches MoveStance to MoveHold.
		for _, u := range targets {
			w.clearUnitOrder(u)
			u.moveStance = MoveHold
			u.guardPos = u.Pos
			u.hasGuardPos = true
			u.behavior = BehaviorIdle
		}
		return

	case CmdSetFireStance:
		st := FireStance(int(math.Round(cmd.Value)))
		if st > HoldFire {
			st = FireAtWill
		}
		for _, u := range targets {
			uDef := w.gd.Units.Units[u.TypeKey]
			if uDef.ManualFireOnly {
				u.fireStance = HoldFire
				u.targetID = 0
				continue
			}
			u.fireStance = st
			if st == HoldFire {
				u.targetID = 0
			}
		}
		return

	case CmdSetMoveStance:
		st := MoveStance(int(math.Round(cmd.Value)))
		if st > MoveRoam {
			st = MoveManeuver
		}
		for _, u := range targets {
			u.moveStance = st
			if u.order.Kind == OrderNone {
				u.guardPos = u.Pos
				u.hasGuardPos = true
				if st == MoveHold {
					w.clearTacticalGoal(u)
					u.excursionActive = false
					u.behavior = BehaviorIdle
					u.idleDriveActive = false
					w.phys.ClearDrive(u.BodyID)
				}
			}
		}
		return

	case CmdAttack:
		ord := Order{
			Kind:         OrderAttackUnit,
			Target:       cmd.Target,
			TargetUnitID: cmd.TargetUnitID,
		}
		if tu, ok := w.units[cmd.TargetUnitID]; ok && tu.Kind.IsAlive() {
			ord.Target = tu.Pos
		}
		for _, u := range targets {
			if cmd.Queue && u.order.Kind != OrderNone {
				u.orderQueue = append(u.orderQueue, ord)
				continue
			}
			u.orderQueue = u.orderQueue[:0]
			u.patrolRoute = u.patrolRoute[:0]
			u.patrolIdx = 0
			w.startUnitOrder(u, ord, ord.Target, false)
		}
		return

	case CmdAttackGround:
		ord := Order{
			Kind:   OrderAttackGround,
			Target: cmd.Target,
		}
		for _, u := range targets {
			if cmd.Queue && u.order.Kind != OrderNone {
				u.orderQueue = append(u.orderQueue, ord)
				continue
			}
			u.orderQueue = u.orderQueue[:0]
			u.patrolRoute = u.patrolRoute[:0]
			u.patrolIdx = 0
			w.startUnitOrder(u, ord, ord.Target, false)
		}
		return

	case CmdRepair:
		for _, u := range targets {
			if !w.gd.Units.Units[u.TypeKey].IsEngineer {
				continue
			}
			tid := cmd.TargetUnitID
			var tgt *Unit
			if tid != 0 {
				if cand := w.units[tid]; w.isValidEngineerRepairTarget(u, cand) {
					tgt = cand
				}
			}
			if tgt == nil {
				// Fallback: pick nearest valid repair target within 18u of click position.
				bestD := 18.0 * 18.0
				for _, oid := range w.order {
					cand := w.units[oid]
					if !w.isValidEngineerRepairTarget(u, cand) {
						continue
					}
					if dSq := cand.Pos.DistSq(cmd.Target); dSq < bestD {
						bestD = dSq
						tgt = cand
					}
				}
			}
			if tgt == nil {
				continue
			}
			ord := Order{
				Kind:         OrderRepair,
				Target:       tgt.Pos,
				TargetUnitID: tgt.ID,
			}
			if cmd.Queue && u.order.Kind != OrderNone {
				u.orderQueue = append(u.orderQueue, ord)
				continue
			}
			u.orderQueue = u.orderQueue[:0]
			u.patrolRoute = u.patrolRoute[:0]
			u.patrolIdx = 0
			w.startUnitOrder(u, ord, tgt.Pos, false)
		}
		return

	case CmdPatrol:
		w.issueGroupPatrolOrder(targets, cmd.Target, cmd.Queue, cmd.FullSpeed)
		return

	case CmdMove, CmdAttackMove:
		ordKind := OrderMove
		if cmd.Kind == CmdAttackMove {
			ordKind = OrderAttackMove
		}
		w.issueGroupMoveOrder(targets, ordKind, cmd.Target, cmd.Queue, cmd.FullSpeed)
	}
}

func (w *World) resolveCommandVehicles(cmd Command) []*Unit {
	var targets []*Unit
	if len(cmd.UnitIDs) > 0 {
		seen := make(map[uint32]bool, len(cmd.UnitIDs))
		for _, uid := range cmd.UnitIDs {
			if seen[uid] {
				continue
			}
			seen[uid] = true
			if u, ok := w.units[uid]; ok && u.Kind.IsVehicle() {
				if cmd.Player < 0 || u.Team == cmd.Player {
					targets = append(targets, u)
				}
			}
		}
		sort.Slice(targets, func(i, j int) bool { return targets[i].ID < targets[j].ID })
		return targets
	}
	for _, id := range w.order {
		if u := w.units[id]; u.Kind.IsVehicle() && (cmd.Player < 0 || u.Team == cmd.Player) {
			targets = append(targets, u)
		}
	}
	return targets
}

func (w *World) flagCaptureRadius() float64 {
	if w.gd != nil && w.gd.Economy.FlagCaptureRadius > 0 {
		return w.gd.Economy.FlagCaptureRadius
	}
	return 4.0
}

// unownedFlagAtPoint returns the closest capturable flag not currently owned by team whose
// FlagPos lies within flagCaptureRadius + pad of p.
func (w *World) unownedFlagAtPoint(team int, p vec.Vec2, pad float64) (vec.Vec2, int, bool) {
	if w.ter == nil || (team != 0 && team != 1) {
		return vec.Vec2{}, -1, false
	}
	maxD := w.flagCaptureRadius() + pad
	maxD2 := maxD * maxD
	bestD2 := maxD2 + 1.0
	bestID := -1
	var bestPos vec.Vec2
	for _, sec := range w.ter.Meta.Sectors {
		if !sec.HasFlag || sec.HomePlayer >= 0 {
			continue
		}
		if w.SectorOwner(sec.ID) == team {
			continue
		}
		d2 := p.DistSq(sec.FlagPos)
		if d2 <= maxD2 && (bestID < 0 || d2 < bestD2-1e-6 || (math.Abs(d2-bestD2) <= 1e-6 && sec.ID < bestID)) {
			bestD2 = d2
			bestID = sec.ID
			bestPos = sec.FlagPos
		}
	}
	if bestID < 0 {
		return vec.Vec2{}, -1, false
	}
	return bestPos, bestID, true
}

// issueGroupPatrolOrder starts a looping Patrol route (origin -> dest -> origin) for targets,
func (w *World) groupSpeedCap(targets []*Unit, fullSpeed bool) float64 {
	if fullSpeed || len(targets) < 2 {
		return 0
	}
	minSpd := 0.0
	for _, u := range targets {
		uDef, ok := w.gd.Units.Units[u.TypeKey]
		if !ok || uDef.Speed <= 0 {
			continue
		}
		if minSpd == 0 || uDef.Speed < minSpd {
			minSpd = uDef.Speed
		}
	}
	return minSpd
}

// or appends additional loop waypoints when Shift-queued on units already patrolling.
func (w *World) issueGroupPatrolOrder(targets []*Unit, dest vec.Vec2, queue, fullSpeed bool) {
	sort.Slice(targets, func(i, j int) bool {
		ci := terrain.ClassIndex(w.unitClass(targets[i]))
		cj := terrain.ClassIndex(w.unitClass(targets[j]))
		if ci != cj {
			return ci > cj
		}
		return targets[i].ID < targets[j].ID
	})

	members := make([]nav.FormationMember, len(targets))
	for i, u := range targets {
		anchor := u.Pos
		if queue && u.order.Kind == OrderPatrol && len(u.patrolRoute) > 0 {
			anchor = u.patrolRoute[len(u.patrolRoute)-1]
		} else if queue && u.order.Kind != OrderNone {
			if len(u.orderQueue) > 0 {
				anchor = u.orderQueue[len(u.orderQueue)-1].Target
			} else {
				anchor = u.order.Target
			}
		}
		members[i] = nav.FormationMember{Anchor: anchor, Radius: u.Radius}
	}
	allOffsets := nav.ComputeFormationOffsets(members, dest)
	for i := range allOffsets {
		allOffsets[i] = nav.FitFormationOffsetToRoad(w.nav, dest, allOffsets[i])
	}
	spdCap := w.groupSpeedCap(targets, fullSpeed)

	for i, u := range targets {
		ci := w.unitNavClass(u)
		slot := dest
		if len(targets) > 1 {
			slot = nav.SnapFormationSlot(w.nav, ci, u.Pos, dest.Add(allOffsets[i]))
		}
		if queue && u.order.Kind == OrderPatrol && len(u.patrolRoute) >= 2 {
			// Append another waypoint to the active looping patrol circuit (A -> B -> C -> A)
			u.patrolRoute = append(u.patrolRoute, slot)
			continue
		}
		if queue && u.order.Kind != OrderNone {
			u.orderQueue = append(u.orderQueue, Order{Kind: OrderPatrol, Target: slot, FullSpeed: fullSpeed, SpeedCap: spdCap})
			continue
		}
		u.orderQueue = u.orderQueue[:0]
		u.patrolRoute = []vec.Vec2{u.Pos, slot}
		u.patrolIdx = 1
		w.startUnitOrder(u, Order{Kind: OrderPatrol, Target: slot, FullSpeed: fullSpeed, SpeedCap: spdCap}, slot, len(targets) > 1)
	}
}

// issueGroupMoveOrder assigns class-ordered formation slots via sim/nav (L/XL front, M middle, S rear),
// matches group cruise speed to the slowest member (unless Alt+right-click FullSpeed is set),
// and shares one HPA* path per size class when the group is cohesive.
func (w *World) issueGroupMoveOrder(targets []*Unit, ordKind OrderKind, dest vec.Vec2, queue, fullSpeed bool) {
	sort.Slice(targets, func(i, j int) bool {
		ci := terrain.ClassIndex(w.unitClass(targets[i]))
		cj := terrain.ClassIndex(w.unitClass(targets[j]))
		if ci != cj {
			return ci > cj
		}
		return targets[i].ID < targets[j].ID
	})

	// Snap Move / Attack-Move clicks near an unowned flag directly onto the flag center, and place
	// the closest member of a multi-unit group dead-center on the flag so it always captures cleanly.
	snappedToFlag := false
	if len(targets) > 0 {
		if flagPos, _, ok := w.unownedFlagAtPoint(targets[0].Team, dest, 3.0); ok {
			dest = flagPos
			snappedToFlag = true
		}
	}

	members := make([]nav.FormationMember, len(targets))
	for i, u := range targets {
		anchor := u.Pos
		if queue && u.order.Kind != OrderNone {
			if len(u.orderQueue) > 0 {
				anchor = u.orderQueue[len(u.orderQueue)-1].Target
			} else {
				anchor = u.order.Target
			}
		}
		members[i] = nav.FormationMember{Anchor: anchor, Radius: u.Radius}
	}
	allOffsets := nav.ComputeFormationOffsets(members, dest)
	for i := range allOffsets {
		allOffsets[i] = nav.FitFormationOffsetToRoad(w.nav, dest, allOffsets[i])
	}
	if snappedToFlag && len(targets) > 1 {
		bestIdx := 0
		bestD2 := members[0].Anchor.DistSq(dest)
		for i := 1; i < len(members); i++ {
			if d2 := members[i].Anchor.DistSq(dest); d2 < bestD2 {
				bestD2 = d2
				bestIdx = i
			}
		}
		allOffsets[bestIdx] = vec.Vec2{}
	}

	spdCap := w.groupSpeedCap(targets, fullSpeed)
	var immediate []*Unit
	var offsets []vec.Vec2
	for i, u := range targets {
		if queue && u.order.Kind != OrderNone {
			ci := w.unitNavClass(u)
			slot := dest
			if len(targets) > 1 {
				slot = nav.SnapFormationSlot(w.nav, ci, u.Pos, dest.Add(allOffsets[i]))
			}
			u.orderQueue = append(u.orderQueue, Order{Kind: ordKind, Target: slot, FullSpeed: fullSpeed, SpeedCap: spdCap})
		} else {
			u.orderQueue = u.orderQueue[:0]
			u.patrolRoute = u.patrolRoute[:0]
			u.patrolIdx = 0
			immediate = append(immediate, u)
			offsets = append(offsets, allOffsets[i])
		}
	}
	if len(immediate) == 0 {
		return
	}
	if len(immediate) == 1 {
		u := immediate[0]
		w.startUnitOrder(u, Order{Kind: ordKind, Target: dest, FullSpeed: fullSpeed, SpeedCap: spdCap}, dest, false)
		return
	}

	var byClass [terrain.NumNavClasses][]int
	for i, u := range immediate {
		ci := w.unitNavClass(u)
		byClass[ci] = append(byClass[ci], i)
	}

	for ci := 0; ci < terrain.NumNavClasses; ci++ {
		idxs := byClass[ci]
		if len(idxs) == 0 {
			continue
		}
		if len(idxs) == 1 {
			idx := idxs[0]
			u := immediate[idx]
			slot := nav.SnapFormationSlot(w.nav, ci, u.Pos, dest.Add(offsets[idx]))
			w.startUnitOrder(u, Order{Kind: ordKind, Target: slot, FullSpeed: fullSpeed, SpeedCap: spdCap}, slot, true)
			continue
		}

		var subCentroid vec.Vec2
		for _, idx := range idxs {
			subCentroid = subCentroid.Add(immediate[idx].Pos)
		}
		subCentroid = subCentroid.Scale(1.0 / float64(len(idxs)))

		maxSpread := 0.0
		for _, idx := range idxs {
			if d := immediate[idx].Pos.Dist(subCentroid); d > maxSpread {
				maxSpread = d
			}
		}
		if maxSpread > 32.0 {
			for _, idx := range idxs {
				u := immediate[idx]
				slot := nav.SnapFormationSlot(w.nav, ci, u.Pos, dest.Add(offsets[idx]))
				w.startUnitOrder(u, Order{Kind: ordKind, Target: slot, FullSpeed: fullSpeed, SpeedCap: spdCap}, slot, true)
			}
			continue
		}

		reqID := w.nextGroupReqID
		w.nextGroupReqID++
		if w.nextGroupReqID < groupPathBaseID {
			w.nextGroupReqID = groupPathBaseID + 1
		}

		cls := terrain.NavBaseSizeClass(ci)
		wheeled := terrain.IsWheeledNavClass(ci)
		gp := &pendingGroupPath{
			navClass:  ci,
			class:     cls,
			wheeled:   wheeled,
			unitIDs:   make([]uint32, len(idxs)),
			offsets:   make([]vec.Vec2, len(idxs)),
			goal:      dest,
			orderKind: ordKind,
		}
		for k, idx := range idxs {
			u := immediate[idx]
			slot := nav.SnapFormationSlot(w.nav, ci, u.Pos, dest.Add(offsets[idx]))
			gp.unitIDs[k] = u.ID
			gp.offsets[k] = offsets[idx]

			u.order = Order{Kind: ordKind, Target: slot, FullSpeed: fullSpeed, SpeedCap: spdCap}
			u.cohortSpeedCap = spdCap
			u.behavior = BehaviorTransit
			u.waypoints = u.waypoints[:0]
			u.pathGoal = slot
			u.hasPathGoal = true
			u.segStart = u.Pos
			u.pathPending = true
			u.repathForced = true
			u.inFormation = true
			u.stuckTicks = 0
			u.waitTicks = 0
			u.unwedgeTicks = 0
			u.hasUnwedgeBypass = false
			u.hasTacticalGoal = false
			u.tacticalGoalKind = BehaviorIdle
			u.excursionActive = false
			u.idleDriveActive = false
			u.repathCooldown = 0
			u.progressPos = u.Pos
			u.progressBestDist = 0
			u.lastPathTick = w.tick
			w.pathfinder.Cancel(u.ID)
		}
		w.pendingGroups[reqID] = gp
		w.pathfinder.Enqueue(path.Request{
			ID:      reqID,
			Class:   cls,
			Wheeled: wheeled,
			Start:   subCentroid,
			Goal:    dest,
		})
	}
}

func (w *World) startUnitOrder(u *Unit, ord Order, dest vec.Vec2, inFormation bool) {
	u.order = ord
	u.cohortSpeedCap = ord.SpeedCap
	u.behavior = BehaviorTransit
	u.waypoints = u.waypoints[:0]
	u.segStart = u.Pos
	u.pathPending = true
	u.repathForced = true
	u.inFormation = inFormation
	u.stuckTicks = 0
	u.consecutiveStucks = 0
	u.waitTicks = 0
	u.unwedgeTicks = 0
	u.hasUnwedgeBypass = false
	u.hasTacticalGoal = false
	u.tacticalGoalKind = BehaviorIdle
	u.hasCombatMove = false
	u.repairTargetID = 0
	u.excursionActive = false
	u.idleDriveActive = false
	u.repathCooldown = 0
	u.progressPos = u.Pos
	u.progressBestDist = 0
	u.lastPathTick = w.tick
	u.pathGoal = dest
	u.hasPathGoal = true
	w.pathfinder.Enqueue(path.Request{
		ID:      u.ID,
		Class:   w.unitClass(u),
		Wheeled: w.unitWheeled(u),
		Start:   u.Pos,
		Goal:    dest,
	})
}

func (w *World) clearTacticalGoal(u *Unit) {
	wasTactical := u.hasTacticalGoal
	u.hasTacticalGoal = false
	u.tacticalGoalKind = BehaviorIdle
	if wasTactical {
		u.hasCombatMove = false
	}
	u.yieldTimer = 0
	if wasTactical || u.order.Kind == OrderNone {
		u.waypoints = u.waypoints[:0]
		u.hasPathGoal = false
		u.pathPending = false
		if w.pathfinder != nil {
			w.pathfinder.Cancel(u.ID)
		}
	}
}

func (w *World) clearUnitOrder(u *Unit) {
	u.order = Order{}
	u.orderQueue = u.orderQueue[:0]
	u.patrolRoute = u.patrolRoute[:0]
	u.patrolIdx = 0
	u.waypoints = u.waypoints[:0]
	u.hasPathGoal = false
	u.pathPending = false
	u.repathForced = false
	u.inFormation = false
	u.cohortSpeedCap = 0
	u.stuckTicks = 0
	u.consecutiveStucks = 0
	u.waitTicks = 0
	u.unwedgeTicks = 0
	u.hasUnwedgeBypass = false
	u.hasTacticalGoal = false
	u.tacticalGoalKind = BehaviorIdle
	u.hasCombatMove = false
	u.repairTargetID = 0
	u.excursionActive = false
	u.yieldTimer = 0
	u.idleDriveActive = false
	u.behavior = BehaviorIdle
	if w.pathfinder != nil {
		w.pathfinder.Cancel(u.ID)
	}
	w.phys.ClearDrive(u.BodyID)
}

func (w *World) advanceOrClearOrder(u *Unit) {
	// Active Patrol loops continuously through patrolRoute until superseded by a new command.
	if u.order.Kind == OrderPatrol && len(u.patrolRoute) >= 2 {
		u.patrolIdx = (u.patrolIdx + 1) % len(u.patrolRoute)
		nextDest := u.patrolRoute[u.patrolIdx]
		w.startUnitOrder(u, Order{Kind: OrderPatrol, Target: nextDest, FullSpeed: u.order.FullSpeed, SpeedCap: u.order.SpeedCap}, nextDest, u.inFormation)
		return
	}
	if len(u.orderQueue) > 0 {
		next := u.orderQueue[0]
		copy(u.orderQueue, u.orderQueue[1:])
		u.orderQueue = u.orderQueue[:len(u.orderQueue)-1]
		if next.Kind == OrderPatrol {
			u.patrolRoute = []vec.Vec2{u.Pos, next.Target}
			u.patrolIdx = 1
		}
		w.startUnitOrder(u, next, next.Target, false)
		return
	}
	w.clearUnitOrder(u)
	u.guardPos = u.Pos
	u.hasGuardPos = true
}
