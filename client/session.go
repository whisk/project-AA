package client

import (
	"image"
	"math/rand"
	"time"

	"github.com/whisk/project-aa/ai"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/mapgen"
	"github.com/whisk/project-aa/sim"
)

// AppScreen selects the active top-level screen in client.Run.
type AppScreen int

const (
	ScreenMatch AppScreen = iota
	ScreenStart
	ScreenSetup
	ScreenResults
)

// MapSourceKind identifies how a match or preview map is obtained.
type MapSourceKind string

const (
	MapSourceProcedural MapSourceKind = "procedural"
	MapSourceBuiltin    MapSourceKind = "builtin"
	MapSourcePath       MapSourceKind = "path"
)

// MatchLaunchRequest describes all user-selected options for launching a match or loading a preview.
type MatchLaunchRequest struct {
	Source         MapSourceKind
	MapName        string                // built-in map name or filesystem path
	Params         mapgen.GenerateParams // procedural mapgen parameters
	PrebuiltPkg    *mapfmt.MapPackage    // optional pre-generated map from Custom Setup preview
	PlayerSide     int                   // 0=Blue, 1=Red, -1=AI vs AI spectator
	Difficulty     string                // easy | normal | hard | brutal | custom
	Mastery        string                // novice | standard | veteran (used when custom)
	Aggression     string                // coward | calm | aggressive (used when custom)
	Seed           int64
	ReplayCommands []sim.Command // non-empty when launching a deterministic Watch Replay session
}

// MatchSession is the live match bundle returned by AppConfig.StartMatchFn.
type MatchSession struct {
	World            *sim.World
	MapName          string
	MapHash          string
	Seed             int64
	PlayerTeam       int  // 0 or 1
	Spectator        bool // true for AI vs AI or Replay
	IsReplay         bool
	ResetWorld       func() (*sim.World, error)
	OnBeforeStep     func(w *sim.World) float64
	OnReset          func()
	AIDebugProviders []ai.DebugProvider
}

// MapPreviewResult is returned asynchronously by AppConfig.LoadPreviewFn.
type MapPreviewResult struct {
	Pkg      *mapfmt.MapPackage
	Image    *image.RGBA
	Issues   []mapgen.ValidationIssue
	MapName  string
	Fairness string
	Err      error
}

// DifficultyToAI maps a UI difficulty preset into (mastery, aggression) strings for ai.BuildOptions.
func DifficultyToAI(diff, customMastery, customAggression string) (mastery, aggression string) {
	switch diff {
	case "easy":
		return "novice", "coward"
	case "normal":
		return "novice", "calm"
	case "hard":
		return "standard", "aggressive"
	case "brutal":
		return "veteran", "aggressive"
	case "custom":
		m := customMastery
		if m == "" {
			m = "standard"
		}
		a := customAggression
		if a == "" {
			a = "calm"
		}
		return m, a
	default:
		return "novice", "calm"
	}
}

func randomPositiveSeed() int64 {
	r := rand.New(rand.NewSource(time.Now().UnixNano()))
	s := r.Int63n(999_999_999) + 1
	if s <= 0 {
		s = 42
	}
	return s
}
