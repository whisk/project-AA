package combat

import (
	"math"

	"github.com/whisk/project-aa/vec"
)

// TargetScoreInput describes one visible, in-range enemy with clear LOF evaluated by ScoreTarget.
type TargetScoreInput struct {
	EffectiveDamage    float64 // expected direct hit damage (includes armoredMult & 50/50 facing armor)
	TargetHP           float64
	TargetMaxHP        float64
	IncomingDamage     float64 // sum of in-flight friendly damage already aimed at this target
	Dist               float64
	MaxRange           float64
	ThreatDPS          float64 // approximate threat DPS target poses to shooter (0 if unarmed)
	ClusterCount       int     // number of other enemies inside splash blast radius (artillery)
	IsStructure        bool    // true for HQ or defence turret
	IsCurrentTarget    bool    // true if this is shooter's active target (preserves zeroing-in)
	ShooterIsArtillery bool
}

// ScoreTarget computes a deterministic tactical priority score for one enemy candidate.
// Higher score wins. Incorporates effective armor/anti-soft damage, low-HP finisher bonus,
// incoming-damage overkill avoidance, threat/proximity, artillery clump bonus, and stickiness.
func ScoreTarget(in TargetScoreInput) float64 {
	if in.EffectiveDamage <= 0 || in.TargetHP <= 0 {
		return 0
	}
	maxHP := in.TargetMaxHP
	if maxHP <= 0 {
		maxHP = in.TargetHP
	}
	remHP := in.TargetHP - math.Max(0, in.IncomingDamage)

	// Base value scales with actual effective damage (naturally favors soft targets for MGs
	// and exposed side/rear armor for tank cannons).
	score := in.EffectiveDamage

	// Overkill avoidance: strongly deprioritize targets already doomed by in-flight shells,
	// while keeping a small residual score so units still finish it if no other target exists.
	if remHP <= 0.5 {
		return score * 0.06
	}

	// Low-HP finisher bonus + crisp one-shot-kill pop.
	missingFrac := 1.0 - vec.Clamp(remHP/maxHP, 0, 1)
	finisher := 1.0 + 0.85*missingFrac
	if remHP <= in.EffectiveDamage*1.15 {
		finisher += 0.35
	}
	score *= finisher

	// Threat & proximity bias (armed threats that can shoot back matter more; closer breaks ties).
	threatFactor := 1.0 + vec.Clamp(in.ThreatDPS/55.0, 0, 0.85)
	proxFrac := 0.0
	if in.MaxRange > 1e-3 {
		proxFrac = 1.0 - vec.Clamp(in.Dist/in.MaxRange, 0, 1)
	}
	score *= threatFactor * (1.0 + 0.25*proxFrac)

	// Artillery splash clump & static structure bonus.
	if in.ShooterIsArtillery {
		clump := in.ClusterCount
		if clump > 4 {
			clump = 4
		}
		if clump > 0 {
			score *= 1.0 + 0.28*float64(clump)
		}
		if in.IsStructure {
			score *= 1.25
		}
	}

	// Stickiness preserves zeroing-in bracketing streaks unless a much better target appears.
	if in.IsCurrentTarget {
		score *= 1.28
	}
	return score
}
