package sim

// EntityKind classifies an entity inside sim.World so selection, movement, targeting,
// and UI code can distinguish living vehicles, structures, wreckage, rocks, and fading scrap
// without ad-hoc Wreck/PartKind combinations.
type EntityKind uint8

const (
	EntityVehicle   EntityKind = iota // Living mobile vehicle (selectable, commandable, targetable)
	EntityStructure                   // Living static structure (HQ, factory, defence)
	EntityWreck                       // Persistent Tier-1/Tier-2 vehicle wreck hull or detached part
	EntityObstacle                    // Static rock outcrop or dynamic boulder / medium stone chunk
	EntityScrap                       // Tier-3 small non-blocking fading scrap or gravel shard
)

// IsAlive reports whether k is an active living vehicle or structure.
func (k EntityKind) IsAlive() bool {
	return k == EntityVehicle || k == EntityStructure
}

// IsSelectable reports whether k can be selected by a player.
func (k EntityKind) IsSelectable() bool {
	return k == EntityVehicle || k == EntityStructure
}

// IsVehicle reports whether k is a living mobile vehicle.
func (k EntityKind) IsVehicle() bool {
	return k == EntityVehicle
}

// IsObstacle reports whether k is a map rock outcrop, loose boulder, or persistent stone chunk.
func (k EntityKind) IsObstacle() bool {
	return k == EntityObstacle
}

// IsScrap reports whether k is a small non-blocking Tier-3 fading shard.
func (k EntityKind) IsScrap() bool {
	return k == EntityScrap
}

// BreakCause distinguishes external blast splashes (directional away from epicenter) from
// internal ammo cook-offs (radial 360° burst from the vehicle itself, hooked for Milestone 4)
// and non-explosive impact/crushing destruction.
type BreakCause uint8

const (
	BreakImpact BreakCause = iota
	BreakExternalBlast
	BreakInternalCookOff
)

// PartKind identifies either an assembled vehicle or an individual detached vehicle part /
// progressive wreckage chunk / small scrap shard.
type PartKind uint8

const (
	PartAssembled PartKind = iota // Living multi-part vehicle (renders parts selected by PartMask)
	// Tier 1: major detached vehicle parts / scorched wreck hull
	PartWreckHull
	PartTrackLeft
	PartTrackRight
	PartTurret
	PartGun
	// Tier 2: shattered medium wreckage chunks (persistent until blasted further)
	PartHullFront
	PartHullRear
	PartTurretChunk
	PartTrackSegment
	// Tier 3: small scrap shards (ONLY these gradually fade/shrink and disappear)
	PartScrapA
	PartScrapB
	PartScrapC
	// Destructible rocks & dynamic boulders (progressive 3-tier stone breakup)
	PartRockOutcrop // Anchored large map rock formation (Tier 0 static, high HP)
	PartBoulder     // Dynamic pushable/rollable loose boulder or Tier-1 broken stone chunk
	PartRockMedium  // Tier-2 smaller fractured stone chunk (persistent until blasted)
	PartRockShard   // Tier-3 small non-blocking gravel/stone shard (gradually shrinks & disappears)
	// Urban building block (Tier 0 static rectangular concrete structure)
	PartBuilding
	// Phase 2 terrain & urban obstacles
	PartTree       // Standing tree (static trunk blocking S/M; L/XL crush; low shells hit trunk, high-arc clears canopy)
	PartTreeFallen // Felled tree stump + tipping/fallen trunk (non-blocking visual remnant)
	PartRuin       // Static ruin building (blocks movement/shells/vision; collapses to rubble surface)
	PartWall       // High static barrier segment (blocks movement/shells/vision; XL crushes)
	PartFence      // Low static barrier segment (blocks S/M; L/XL crush; shells & vision pass over)
	PartTankTrap   // Low anti-tank obstacle (blocks all vehicles S/M/L/XL; shells & vision pass over)
	PartFoundation // Stage-2 building fundament slab & broken curbs (blocks S/M/L; XS passes; XL crushes; shells/vision pass over)
	PartBush       // Low leafy scrub bush (S-XL vehicles crush/drive through freely; XS robots conceal inside)
	PartReeds      // Waterside cattails/reeds/bulrushes (S-XL vehicles crush/wade through freely; XS robots conceal inside)
	PartFuelTank   // Industrial fuel silo / storage tank (explodes violently on destruction, chain-reacting!)
	PartRadioMast  // Tall skeletal abandoned radio / radar communications mast (L/XL crush; shells/vision pass)
	PartCargoProp  // Industrial yard micro-prop: shipping container, rusted cargo truck, or concrete road barrier (XL crushes)
)

// IsRockPart reports whether k is a rock outcrop, loose boulder, stone chunk, or stone shard.
func (k PartKind) IsRockPart() bool {
	return k == PartRockOutcrop || k == PartBoulder || k == PartRockMedium || k == PartRockShard
}

// IsBoxObstacle reports whether k uses oriented rectangular HalfExtents geometry.
func (k PartKind) IsBoxObstacle() bool {
	return k == PartBuilding || k == PartRuin || k == PartFoundation || k == PartWall || k == PartFence || k == PartCargoProp
}

// BlocksShells reports whether this obstacle part intercepts projectiles (low obstacles like
// fences, foundations, bushes, tank traps, and open lattice masts let shells pass over).
func (k PartKind) BlocksShells() bool {
	switch k {
	case PartFence, PartTankTrap, PartFoundation, PartBush, PartReeds, PartRadioMast, PartTreeFallen, PartScrapA, PartScrapB, PartScrapC, PartRockShard:
		return false
	default:
		return true
	}
}

// BlocksSolidVision reports whether this obstacle part raises SolidOccluder cells.
func (k PartKind) BlocksSolidVision() bool {
	return k == PartRockOutcrop || k == PartBuilding || k == PartRuin || k == PartWall || k == PartFuelTank
}

// PartMask tracks which modular sub-parts are currently attached to a vehicle or detached assembly.
// Tanks consist of 5 explicit parts: Hull, TrackLeft, TrackRight, Turret, and Gun.
type PartMask uint8

const (
	MaskHull PartMask = 1 << iota
	MaskTrackLeft
	MaskTrackRight
	MaskTurret
	MaskGun

	MaskAllTankParts = MaskHull | MaskTrackLeft | MaskTrackRight | MaskTurret | MaskGun
)

// Has reports whether all bits in m are present in pm.
func (pm PartMask) Has(m PartMask) bool {
	return (pm & m) == m
}
