package ai

import (
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/vec"
)

// DebugLayer is a bitmask of client-toggled AI diagnostic overlays (F1..F4, F7).
type DebugLayer uint8

const (
	LayerThreat    DebugLayer = 1 << 0 // F1: threat / influence heatmap
	LayerTasks     DebugLayer = 1 << 1 // F2: squad tasks, capture targets & attack vectors
	LayerPosture   DebugLayer = 1 << 2 // F3: posture, economy & production mix HUD summary
	LayerLookahead DebugLayer = 1 << 3 // F4: combat lookahead plans & scores
	LayerBelief    DebugLayer = 1 << 4 // F7: AI vision & last-seen belief ghosts
)

// DebugRGBA is an 8-bit RGBA color tuple free of any rendering-library dependency.
type DebugRGBA [4]uint8

// DebugLine represents a world-space vector/segment drawn on the battlefield.
type DebugLine struct {
	From   vec.Vec2
	To     vec.Vec2
	Color  DebugRGBA
	Dashed bool
}

// DebugCircle represents a world-space ring or filled disc (e.g. threat radius, rally zone, ghost).
type DebugCircle struct {
	Center vec.Vec2
	Radius float64
	Color  DebugRGBA
	Filled bool
}

// DebugLabel represents a world-anchored diagnostic text tag.
type DebugLabel struct {
	Pos   vec.Vec2
	Text  string
	Color DebugRGBA
}

// DebugHeatCell represents one tinted world square (e.g. threat/influence grid cell).
type DebugHeatCell struct {
	Center vec.Vec2
	Size   float64
	Color  DebugRGBA
}

// DebugOverlay is a raylib-free frame of diagnostic primitives returned by an AI Player.
// The client renders these generically so AI agents can add rich F1-F4/F7 visualizations
// purely inside ai/* without touching client UI code.
type DebugOverlay struct {
	HUDLines []string
	Lines    []DebugLine
	Circles  []DebugCircle
	Labels   []DebugLabel
	Cells    []DebugHeatCell
}

// DebugProvider is optionally implemented by ai.Player implementations that expose F1-F4/F7 diagnostics.
type DebugProvider interface {
	BuildDebugOverlay(view sim.View, layers DebugLayer) DebugOverlay
}
