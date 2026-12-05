package ai

import "github.com/whisk/project-aa/sim"

// Player is the swappable interface implemented by all AI controllers (basic, strong)
// and deterministic command-script / replay players.
// Implementations must only read sim.View and emit sim.Command values.
type Player interface {
	Name() string
	Team() int
	Step(view sim.View) []sim.Command
	Reset(seed int64)
}

// ScriptPlayer replays a pre-recorded or scripted list of commands at their scheduled ticks.
// Commands are emitted when view.Tick() matches cmd.Tick.
type ScriptPlayer struct {
	name   string
	team   int
	script []sim.Command
	cursor int
}

// NewScriptPlayer creates a deterministic command-script Player for team.
// The provided commands should be sorted by ascending Tick.
func NewScriptPlayer(name string, team int, cmds []sim.Command) *ScriptPlayer {
	cp := make([]sim.Command, len(cmds))
	copy(cp, cmds)
	return &ScriptPlayer{
		name:   name,
		team:   team,
		script: cp,
	}
}

func (p *ScriptPlayer) Name() string { return p.name }
func (p *ScriptPlayer) Team() int    { return p.team }

func (p *ScriptPlayer) Reset(_ int64) {
	p.cursor = 0
}

func (p *ScriptPlayer) Step(view sim.View) []sim.Command {
	if view == nil || p.cursor >= len(p.script) {
		return nil
	}
	tick := view.Tick()
	var out []sim.Command
	for p.cursor < len(p.script) && p.script[p.cursor].Tick <= tick {
		cmd := p.script[p.cursor]
		p.cursor++
		if cmd.Tick == tick {
			cmd.Player = p.team
			out = append(out, cmd)
		}
	}
	return out
}
