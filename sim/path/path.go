package path

import (
	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/vec"
)

// Request represents a queued pathfinding query for a unit or formation group.
type Request struct {
	ID      uint32 // stable unitID or groupID key for deterministic FIFO deduplication
	Class   data.SizeClass
	Wheeled bool
	Start   vec.Vec2
	Goal    vec.Vec2
}

// Result is a completed pathfinding response returned by StepBudget.
type Result struct {
	ID        uint32
	Waypoints []vec.Vec2
	Reachable bool
	Expanded  int  // number of grid/graph nodes expanded (useful for budget telemetry)
	Fallback  bool // true if HPA* had to fall back to full-grid A*
}

// Pathfinder is the swappable pathfinding interface behind sim (HPA* + budgeted A* now;
// flow fields or another solver can be swapped in without touching sim).
type Pathfinder interface {
	Enqueue(req Request)
	Cancel(id uint32)
	QueueLen() int
	StepBudget(maxNodes int) []Result
	FindPathImmediate(class data.SizeClass, start, goal vec.Vec2) ([]vec.Vec2, bool)
	FindPathImmediateNav(navClass int, start, goal vec.Vec2) ([]vec.Vec2, bool)
	InvalidateRect(minX, minY, maxX, maxY float64)
}
