package sim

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
)

// IsRockPart reports whether k is a rock outcrop, loose boulder, stone chunk, or stone shard.
func (k PartKind) IsRockPart() bool {
	return k == PartRockOutcrop || k == PartBoulder || k == PartRockMedium || k == PartRockShard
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
