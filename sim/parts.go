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
)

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
